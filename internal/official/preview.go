package official

// 本檔是「官方波次資料線」：以裝置帳號登入遊戲主 API，逐關抓 v2/floor/preview，
// 取得每關的 enemyInfo（每波敵人：monsterId／level／isBoss／waveStart／waveEnd／
// characteristicList／attack／hp／defense／attackDuration／initAttackDuration）
// 與 waveSkillInfo（waveStart→skillId 的波次敵技）。
//
// 儲存：official_assets 的保留表名 floorPreview（每關一列，idx＝row_id＝floorId，
// data 為 {enemyInfo, waveSkillInfo} 原文 JSON）。與 floorScript／floorIndex 同屬
// 地板線保留表，不參與 gameAsset 索引／missing 判定。
//
// 樓層清單以已存的 floorIndex 為準（floor_scripts 階段先行）；預覽沒有 md5 可比對，
// 每輪全量重抓（節流＋單輪上限），失敗記入 preview_pending 下輪優先重試。
// respond 3「Invalid floor」的樓層是純劇情關（永久性），記入 preview_invalid，
// 與記錄當下的樓層索引 SHA 綁定；索引一變（遊戲改版）就整批重查。
//
// 索引之外再併入 missionEvent 佈告任務發現的進行中活動樓層（見 discover.go）：
// 官方索引更新較慢，版本內新開的活動關（例如 2026-12-13 的 floor 17247「千變
// 萬化的贋造魔女」）只能這樣照到；活動樓層不寫入 preview_invalid 基線（基線
// 語義綁索引 SHA），失敗或 Invalid 每輪重試、成本可忽略。
//
// 關卡調整偵測：官方偶爾會在版本號不變時臨時調整關卡（例如把兩波的敵技對調），
// 這種調整不會反映在熱修檔案上，只有重抓預覽才看得到。每次匯入前以正規化 JSON
// 的 SHA-256 與上次內容比對（floor_preview_state），變更的樓層寫入
// floor_preview_changes 並產生一句話摘要（見 previewdiff.go）。調整紀錄同時
// 存下佈告任務解析的關卡名（stage_title），關卡詳情據以對回維基關卡。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// FloorPreviewTable 是波次預覽的保留表名。
const FloorPreviewTable = db.OfficialFloorPreviewTable

const (
	// maxPreviewFloorsPerRun 是單輪最多抓幾關（防呆）。索引現有 5137 關（id 至
	// 17170），上限必須高於實際關數，否則排序尾段的樓層每輪都被截掉、永遠抓不到。
	maxPreviewFloorsPerRun = 20000
	previewPendingConfig   = "preview_pending"
	previewInvalidConfig   = "preview_invalid"   // 已確認的非戰鬥樓層 floorId 清單
	previewIndexSHAConfig  = "preview_index_sha" // 記錄 invalid 時的樓層索引 SHA-256
	previewAtConfig        = "preview_at"
	// previewChangeRetention 是關卡調整紀錄（floor_preview_changes）的保留期：
	// 調整罕見、單筆只有數 KB，留一年足夠回溯「這關什麼時候被官方改過」。
	previewChangeRetention = 365 * 24 * time.Hour
)

// FloorPreviewOptions 是一次波次預覽抓取的設定；零值可用。
type FloorPreviewOptions struct {
	Client     *http.Client
	APIURL     string // loginConfigs.apiUrl
	Version    string // head version
	VersionKey string // head versionKey
	// GameConfig 是遊戲 API 金鑰設定；nil＝LoadGameAPIConfig()（僅 env）。
	// 呼叫端應以 LoadGameAPIConfigWith(database) 載入，讓自動抽取的 DB 金鑰生效。
	GameConfig *GameAPIConfig
	Floors     []int // 目標樓層（來自已存 floorindex）
	// Extra 是 floorIndex 尚未收錄、由 missionEvent 發現的進行中活動樓層
	// （floorId→關卡名）；一律併入本輪抓取，不進 pending／invalid 基線。
	Extra map[int]string
	// Titles 是 floorId→關卡名（含索引內活動樓層），供調整紀錄標註 stage_title。
	Titles  map[int]string
	Pending []int // 上輪失敗、本輪優先重試的 floorId
	Invalid []int // 已確認的非戰鬥樓層（跳過；索引變更後由呼叫端清空）
	Delay   time.Duration
	Limit   int // >0 時本輪最多抓幾關（除錯用）
	Logf    func(format string, args ...any)
}

// FloorPreviewResult 是單關的抓取結果（Payload 只在成功時保留）。
type FloorPreviewResult struct {
	FloorID int
	Bytes   int
	Payload []byte
}

// FloorPreviewFetchResult 是一次波次預覽抓取的結果；全程零 DB 寫入。
type FloorPreviewFetchResult struct {
	Version string
	// IndexSHA 是匯入時要與 invalid 清單一起記錄的樓層索引 SHA-256；
	// 由呼叫端設定（空值＝非全索引模式，匯入時不動 pending／invalid／表狀態）。
	IndexSHA string
	// IndexFloors 是樓層索引規模（寫入表的 index_rows）；Total 是本輪目標數
	// （已排除無效樓層與截斷）。--floor 除錯模式不落表狀態，兩者皆僅供輸出。
	IndexFloors    int
	Total          int
	Previews       []FloorPreviewResult
	Failed         int
	PendingFailed  []int
	Invalid        []int // 本輪新確認的非戰鬥樓層
	NextPending    []int
	NextInvalid    []int // 合併後（既有＋新確認）的無效清單
	SkippedInvalid int   // 因已知無效而略過的樓層數
	// Extra 是本輪併入的活動樓層數（索引未收錄）；ExtraInvalid 是其回
	// Invalid floor 的關數（不計入全域無效基線）。
	Extra        int
	ExtraInvalid int
	// ExtraTitles 是 floorId→關卡名（missionEvent 解析），Import 寫調整紀錄用。
	ExtraTitles  map[int]string
	Partial      bool
	LimitSkipped int
	// Changes 是本輪偵測到的關卡調整數（floor_preview_changes 寫入筆數）。
	Changes   int
	FetchedAt time.Time
}

// PreviewPendingFromDB 讀取上輪待重試清單。
func PreviewPendingFromDB(database *db.DB) []int {
	var pending []int
	if v, ok, _ := database.GetOfficialConfig(previewPendingConfig); ok && v != "" {
		_ = json.Unmarshal([]byte(v), &pending)
	}
	return pending
}

// PreviewInvalidFromDB 讀取已確認的非戰鬥樓層清單。
func PreviewInvalidFromDB(database *db.DB) []int {
	var invalid []int
	if v, ok, _ := database.GetOfficialConfig(previewInvalidConfig); ok && v != "" {
		_ = json.Unmarshal([]byte(v), &invalid)
	}
	return invalid
}

// PreviewInvalidSkip 回傳本輪可跳過的非戰鬥樓層。只有記錄時的樓層索引 SHA-256
// 與目前索引一致時才可信：索引變更（遊戲改版）時樓層可能變成戰鬥關，全部重試；
// force 為 true 時亦不套用。
func PreviewInvalidSkip(database *db.DB, indexSHA string, force bool) []int {
	if force || strings.TrimSpace(indexSHA) == "" {
		return nil
	}
	recorded, ok, _ := database.GetOfficialConfig(previewIndexSHAConfig)
	if !ok || recorded != indexSHA {
		return nil
	}
	return PreviewInvalidFromDB(database)
}

// FetchFloorPreviews 登入並逐關抓取波次預覽。登入失敗屬階段層級錯誤；
// 單關失敗不中斷整批（記入 PendingFailed）。
func FetchFloorPreviews(ctx context.Context, opts FloorPreviewOptions) (*FloorPreviewFetchResult, error) {
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	cfg := opts.GameConfig
	if cfg == nil {
		var err error
		cfg, err = LoadGameAPIConfig()
		if err != nil {
			return nil, err
		}
	}
	client := NewGameAPIClient(opts.APIURL, cfg, GameAPIOptions{
		Client: opts.Client,
		Delay:  opts.Delay,
		Logf:   logf,
	})
	client.SetVersion(opts.Version, opts.VersionKey)
	sess, err := client.Login(ctx)
	if err != nil {
		return nil, fmt.Errorf("裝置帳號登入: %w", err)
	}
	logf("official preview：登入成功（uid %d，%s）", sess.UID, sess.Name)

	byID := make(map[int]bool, len(opts.Floors)+len(opts.Extra))
	for _, id := range opts.Floors {
		if id > 0 {
			byID[id] = true
		}
	}
	indexCount := len(byID)
	// 活動樓層（索引未收錄）排在索引樓層之後抓；單獨記入 extraSet，不進
	// pending／invalid 基線——那些語義綁索引，活動樓層每輪自然重抓即可。
	var extraIDs []int
	extraSet := make(map[int]bool, len(opts.Extra))
	for id := range opts.Extra {
		if id > 0 && !byID[id] {
			extraIDs = append(extraIDs, id)
			extraSet[id] = true
			byID[id] = true
		}
	}
	sort.Ints(extraIDs)
	// 已知非戰鬥樓層：只跳過仍在目前索引裡的（索引已移除的自然消失）。
	skip := make(map[int]bool, len(opts.Invalid))
	for _, id := range opts.Invalid {
		if byID[id] {
			skip[id] = true
		}
	}
	// pending 中仍在目前樓層索引裡的優先補抓（排最前面，--limit 除錯輪才補得到）。
	var pend []int
	queued := make(map[int]bool, len(opts.Floors)+len(opts.Pending)+len(extraIDs))
	for _, id := range opts.Pending {
		if byID[id] && !queued[id] && !skip[id] {
			pend = append(pend, id)
			queued[id] = true
		}
	}
	sort.Ints(pend)
	targets := pend
	for _, id := range sortIntsCopy(opts.Floors) {
		if id > 0 && !queued[id] && !skip[id] {
			targets = append(targets, id)
			queued[id] = true
		}
	}
	for _, id := range extraIDs {
		if !queued[id] && !skip[id] {
			targets = append(targets, id)
			queued[id] = true
		}
	}

	res := &FloorPreviewFetchResult{
		Version: opts.Version, IndexFloors: indexCount, Total: len(targets),
		Extra: len(extraIDs), ExtraTitles: opts.Titles,
		SkippedInvalid: len(skip), FetchedAt: time.Now().UTC(),
	}
	if opts.Limit > 0 && len(targets) > opts.Limit {
		res.LimitSkipped = len(targets) - opts.Limit
		res.Partial = true
		targets = targets[:opts.Limit]
	}
	if len(targets) > maxPreviewFloorsPerRun {
		res.LimitSkipped += len(targets) - maxPreviewFloorsPerRun
		res.Partial = true
		targets = targets[:maxPreviewFloorsPerRun]
	}

	attempted := make(map[int]bool, len(targets))
	for i, id := range targets {
		attempted[id] = true
		pv, perr := client.Preview(ctx, sess, id)
		switch {
		case perr == nil:
			payload := pv.RawData()
			res.Previews = append(res.Previews, FloorPreviewResult{FloorID: id, Bytes: len(payload), Payload: payload})
		case errors.Is(perr, ErrInvalidFloor):
			if extraSet[id] {
				// 活動樓層的 Invalid 不進全域基線（基線綁索引 SHA），每輪自然重試。
				res.ExtraInvalid++
				logf("official preview：活動樓層 floor %d 非戰鬥關（Invalid floor），略過", id)
				break
			}
			// 純劇情關等非戰鬥樓層：永久性狀態，記入 invalid、不進待重試。
			res.Invalid = append(res.Invalid, id)
			logf("official preview：floor %d 非戰鬥樓層（Invalid floor）", id)
		default:
			res.Failed++
			res.PendingFailed = append(res.PendingFailed, id)
			logf("official preview：floor %d 抓取失敗：%v（下次重試）", id, perr)
		}
		// 最後一關後不睡：避免 ctx 在收尾 sleep 到期、整輪成果被丟棄。
		if i < len(targets)-1 {
			if err := sleepCtx(ctx, client.delay); err != nil {
				return nil, err
			}
		}
	}

	// nextPending：本輪失敗＋既有 pending 中本輪未嘗試且仍在索引裡者
	// （Limit／上限截斷時不能把沒試過的待重試樓層清掉）。活動樓層不入
	// pending：它們每輪都會被重抓，記進清單只會混淆索引語義。
	out := make([]int, 0, len(res.PendingFailed))
	seen := make(map[int]bool, len(res.PendingFailed))
	for _, id := range res.PendingFailed {
		if extraSet[id] {
			continue
		}
		out = append(out, id)
		seen[id] = true
	}
	for _, id := range opts.Pending {
		if attempted[id] || seen[id] || !byID[id] || skip[id] || extraSet[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Ints(out)
	res.NextPending = out

	// nextInvalid：既有無效清單（仍在本輪索引內）＋本輪新確認。
	// 樓層索引變更時呼叫端傳入的 Invalid 為空，等於整批重建。
	outInvalid := make([]int, 0, len(opts.Invalid)+len(res.Invalid))
	invSeen := make(map[int]bool, cap(outInvalid))
	for _, id := range opts.Invalid {
		if byID[id] && !invSeen[id] {
			invSeen[id] = true
			outInvalid = append(outInvalid, id)
		}
	}
	for _, id := range res.Invalid {
		if !invSeen[id] {
			invSeen[id] = true
			outInvalid = append(outInvalid, id)
		}
	}
	sort.Ints(outInvalid)
	res.NextInvalid = outInvalid
	return res, nil
}

// ImportFloorPreviews 把 FetchFloorPreviews 結果匯入 official_* 表（短交易、不清空既有列）。
// 全索引模式（res.IndexSHA 非空）才更新全域狀態（pending／invalid／preview_at／表狀態）；
// --floor 除錯跑只寫資料列，不覆寫重試清單、同步時間，也不洗掉 failed 狀態。
func ImportFloorPreviews(ctx context.Context, database *db.DB, res *FloorPreviewFetchResult, logf func(string, ...any)) (int, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	_ = ctx // 交易很短；ctx 保留給未來可取消的長匯入
	now := time.Now().UTC().Format(time.RFC3339)
	fullIndex := res.IndexSHA != ""
	// 只有完整（未截斷）的全索引掃描才可信到能覆寫 invalid 基線與同步時間。
	complete := fullIndex && !res.Partial

	var totalBytes int64
	if len(res.Previews) > 0 {
		// 關卡調整偵測：先與上次入庫內容比對（此時舊資料還沒被覆蓋），變更寫入
		// floor_preview_changes；偵測失敗只記日誌、不擋匯入。
		changed, cerr := noteFloorPreviewChanges(database, res.Previews, res.ExtraTitles, now, logf)
		if cerr != nil {
			logf("official preview：關卡調整偵測失敗：%v（不影響匯入）", cerr)
		}
		res.Changes = changed
		rows := make([]db.OfficialRow, len(res.Previews))
		for i, p := range res.Previews {
			rows[i] = db.OfficialRow{TableName: FloorPreviewTable, Idx: p.FloorID, RowID: int64(p.FloorID), Data: string(p.Payload)}
			totalBytes += int64(p.Bytes)
		}
		if fullIndex {
			idxRows := res.IndexFloors
			if idxRows <= 0 {
				idxRows = res.Total
			}
			t := db.OfficialTable{
				TableName: FloorPreviewTable, Kind: floorKind, Bytes: int(totalBytes),
				Version: res.Version, FetchedAt: now, State: db.OfficialStateOK, IndexRows: idxRows,
			}
			if err := database.UpsertOfficialRows(t, rows); err != nil {
				return 0, err
			}
		} else if err := database.UpsertOfficialRowsOnly(FloorPreviewTable, rows); err != nil {
			return 0, err
		}
	}
	if fullIndex {
		stored, cerr := database.CountOfficialRows(FloorPreviewTable)
		if cerr != nil {
			stored = len(res.Previews)
		}
		idxRows := res.IndexFloors
		if idxRows <= 0 {
			idxRows = res.Total
		}
		t := db.OfficialTable{
			TableName: FloorPreviewTable, Kind: floorKind, Rows: stored,
			Version: res.Version, State: db.OfficialStateOK, IndexRows: idxRows,
		}
		if len(res.Previews) == 0 {
			t.SkippedAt = now
		}
		if err := database.TouchOfficialTable(t); err != nil {
			return 0, err
		}
		// 本輪有嘗試、卻全數失敗：把表狀態標成 failed（保留舊資料），讓 status／
		// 健康檢查看得出波次線停擺（單關零星失敗只記 pending）。
		if res.Failed > 0 && len(res.Previews) == 0 {
			sample := res.PendingFailed
			if len(sample) > 5 {
				sample = sample[:5]
			}
			msg := fmt.Sprintf("%d 關本輪全部抓取失敗（例：%v），已記錄待重試", res.Failed, sample)
			if err := database.SetOfficialTableError(FloorPreviewTable, msg); err != nil {
				return 0, err
			}
		}

		pending := res.NextPending
		pendingJSON := "[]"
		if len(pending) > 0 {
			if b, err := json.Marshal(pending); err == nil {
				pendingJSON = string(b)
			}
		}
		if err := database.SetOfficialConfig(previewPendingConfig, pendingJSON); err != nil {
			return 0, err
		}
	}
	// 非戰鬥樓層基線只在「完整」全索引掃描後更新：--floor 除錯或 --limit 截斷
	// 的一輪看到的 invalid 不代表全域，覆寫會讓下一輪把 1268 個劇情關重抓一遍。
	if complete {
		invalidJSON := "[]"
		if len(res.NextInvalid) > 0 {
			if b, err := json.Marshal(res.NextInvalid); err == nil {
				invalidJSON = string(b)
			}
		}
		if err := database.SetOfficialConfig(previewInvalidConfig, invalidJSON); err != nil {
			return 0, err
		}
		if err := database.SetOfficialConfig(previewIndexSHAConfig, res.IndexSHA); err != nil {
			return 0, err
		}
		if err := database.SetOfficialConfig(previewAtConfig, now); err != nil {
			return 0, err
		}
	}
	if res.Failed > 0 {
		logf("official preview：%d/%d 關失敗（保留舊資料、已記錄待重試）", res.Failed, res.Total)
	}
	if len(res.Invalid) > 0 {
		if complete {
			logf("official preview：%d 關為非戰鬥樓層（Invalid floor），已記錄、索引變更前不再重試", len(res.Invalid))
		} else {
			logf("official preview：%d 關為非戰鬥樓層（Invalid floor）；非完整掃描，未更新無效清單", len(res.Invalid))
		}
	}
	if res.SkippedInvalid > 0 {
		logf("official preview：%d 關已知非戰鬥樓層，略過", res.SkippedInvalid)
	}
	if res.LimitSkipped > 0 {
		logf("official preview：%d 關因單輪上限延後到下一輪", res.LimitSkipped)
	}
	logf("official preview：索引 %d 關、活動樓層 %d 關、本次更新 %d 關（%d bytes）、失敗 %d、無效 %d",
		res.IndexFloors, res.Extra, len(res.Previews), totalBytes, res.Failed, len(res.Invalid))
	return len(res.Previews), nil
}

// noteFloorPreviewChanges 比對本輪抓到的波次預覽與上次入庫內容：以正規化 JSON
// 的 SHA-256 判斷是否變更，變更的樓層寫入 floor_preview_changes（逐欄位差異＋
// 新舊原文）並更新 floor_preview_state。必須在官方資料列 upsert 之前呼叫
// （舊內容此時還讀得到）。titles 是 floorId→關卡名（missionEvent 解析），寫入
// 調整紀錄的 stage_title 供關卡詳情對回維基關卡。
//
// 基線語義：
//   - 狀態表為空（本功能剛上線）時，把既有 floorPreview 列當作「上次內容」做
//     首輪比對——上線前後發生的官方調整不會漏接；
//   - 之後只為狀態存在且 SHA 不同的樓層載入舊內容（正常輪次為零，控制尖峰
//     記憶體）；狀態缺漏的新樓層只建基線、不算調整。
func noteFloorPreviewChanges(database *db.DB, previews []FloorPreviewResult, titles map[int]string, now string, logf func(string, ...any)) (int, error) {
	states, err := database.FloorPreviewStates()
	if err != nil {
		return 0, err
	}
	// legacyBaseline＝狀態表完全空白：既有資料列視為第一輪的比較基準。
	legacyBaseline := len(states) == 0
	type changedFloor struct {
		floorID int
		oldSHA  string
		newSHA  string
		payload []byte
	}
	var updates []db.FloorPreviewState
	var changed []changedFloor
	for _, p := range previews {
		canonical, cerr := CanonicalPreviewJSON(p.Payload)
		if cerr != nil {
			logf("official preview：floor %d payload 無法正規化：%v（略過比對）", p.FloorID, cerr)
			continue
		}
		sha := PreviewPayloadSHA256(canonical)
		st := states[p.FloorID]
		updates = append(updates, db.FloorPreviewState{FloorID: p.FloorID, SHA256: sha, CheckedAt: now})
		switch {
		case st.SHA256 != "" && st.SHA256 != sha:
			changed = append(changed, changedFloor{floorID: p.FloorID, oldSHA: st.SHA256, newSHA: sha, payload: p.Payload})
		case st.SHA256 == "" && legacyBaseline:
			// 首輪：舊列存在才會有差異，載入後再判斷（見下）。
			changed = append(changed, changedFloor{floorID: p.FloorID, newSHA: sha, payload: p.Payload})
		}
	}
	var events []db.FloorPreviewChange
	if len(changed) > 0 {
		ids := make([]int, len(changed))
		for i, cf := range changed {
			ids[i] = cf.floorID
		}
		oldRows, rerr := database.FloorPreviewRows(ids)
		if rerr != nil {
			return 0, rerr
		}
		// 敵技名稱解析延後到第一次真的需要時（整表查詢不便宜）。
		var skillNames map[string]string
		resolveSkill := func(id string) string {
			if skillNames == nil {
				m, merr := database.EnemyNameBySrcID()
				if merr != nil {
					m = map[string]string{}
				}
				skillNames = m
			}
			if n := skillNames[id]; n != "" {
				return n
			}
			return skillNames["ES"+id]
		}
		updateByID := make(map[int]int, len(updates))
		for i := range updates {
			updateByID[updates[i].FloorID] = i
		}
		for _, cf := range changed {
			old := oldRows[cf.floorID]
			if strings.TrimSpace(old) == "" {
				// 沒有舊列（新樓層或首次匯入）：建基線，不算調整。
				continue
			}
			oldSHA := cf.oldSHA
			if oldSHA == "" {
				// 首輪比對：補算舊內容 SHA；與新內容相同就只建基線。
				if oldCanonical, oerr := CanonicalPreviewJSON([]byte(old)); oerr == nil {
					oldSHA = PreviewPayloadSHA256(oldCanonical)
					if oldSHA == cf.newSHA {
						continue
					}
				}
			}
			diff := DiffFloorPreview([]byte(old), cf.payload, resolveSkill)
			if diff.Headline == "內容無差異" {
				continue
			}
			diffJSON, _ := json.Marshal(diff)
			events = append(events, db.FloorPreviewChange{
				FloorID: cf.floorID, StageTitle: titles[cf.floorID], DetectedAt: now, OldSHA: oldSHA, NewSHA: cf.newSHA,
				Headline: diff.Headline, DiffJSON: string(diffJSON),
				OldData: old, NewData: string(cf.payload),
			})
			if i, ok := updateByID[cf.floorID]; ok {
				updates[i].ChangedAt = now
				updates[i].ChangeCount = 1
			}
		}
	}
	if len(updates) == 0 {
		return 0, nil
	}
	if err := database.RecordFloorPreviewSnapshot(updates, events); err != nil {
		return 0, err
	}
	if len(events) > 0 {
		cutoff := time.Now().UTC().Add(-previewChangeRetention).Format(time.RFC3339)
		if n, perr := database.PruneFloorPreviewChanges(cutoff); perr != nil {
			logf("official preview：清理舊調整紀錄失敗：%v", perr)
		} else if n > 0 {
			logf("official preview：清理 %d 筆過期調整紀錄", n)
		}
		for _, e := range events {
			if e.StageTitle != "" {
				logf("official preview：floor %d（%s）偵測到官方關卡調整：%s", e.FloorID, e.StageTitle, e.Headline)
			} else {
				logf("official preview：floor %d 偵測到官方關卡調整：%s", e.FloorID, e.Headline)
			}
		}
	}
	return len(events), nil
}

// sortIntsCopy 回傳排序後副本（避免動到呼叫端切片）。
func sortIntsCopy(in []int) []int {
	out := append([]int(nil), in...)
	sort.Ints(out)
	return out
}

// PreviewFloorIDs 把 floorindex 的樓層 map 轉成排序後的 id 清單。
func PreviewFloorIDs(floors map[int]string) []int {
	ids := make([]int, 0, len(floors))
	for id := range floors {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids
}
