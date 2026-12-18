package official

// 本檔是「地板劇情腳本線」（loginConfigs.floorScriptsNewUrl）：
//   - 索引 floorindex 是 ChaCha20 密文（原始二進位、非 base64；nonce＝int32 LE(密文長度)＋4 零位元組），
//     金鑰獨立於 gameAsset，金鑰字面值隨版本更換，不提供內建預設；
//   - 解密後 JSON：{lastUpdatedAt, baseUrl, floorScripts:[{floorId, md5}]}；
//   - 單關腳本 {baseUrl}/{md5}-{floorId}.json 為明文 JSON（劇情對話腳本；不含戰鬥波次／敵人）。
//
// 儲存：official_assets 的保留表名 floorIndex（解密後索引原文，idx=0）與
// floorScript（每關一列，idx＝row_id＝floorId）。與 gameAsset 表線共用 official_* 表，
// 但不參與 gameAsset 的索引／missing 判定（見 db.OfficialKnownState）。

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"golang.org/x/crypto/chacha20"
)

// 地板腳本線的保留表名：不得與 gameAsset 索引中的表名相同（assetNameRe 允許本字串，
// 但官方 225 張表實測無此名）。parseIndex 會拒絕這兩個名稱，避免 gameAsset 匯入
// 以整表替換清掉地板資料。
const (
	FloorScriptTable = db.OfficialFloorScriptTable
	FloorIndexTable  = db.OfficialFloorIndexTable
	floorKind        = "floor"
)

// FloorKeyEnv 是地板索引金鑰的環境變數名稱。
const FloorKeyEnv = "TOS_OFFICIAL_FLOOR_KEY"

// ErrFloorKeyMissing 表示地板金鑰未設定：floor_scripts 階段據此 skip（不算錯誤）。
var ErrFloorKeyMissing = errors.New("官方地板索引金鑰未設定（設 TOS_OFFICIAL_FLOOR_KEY、official_config.floor_key 或 official floors fetch --floor-key）")

const (
	maxFloorIndexBytes  int64 = 8 << 20 // 實際約 535 KB 密文
	maxFloorScriptBytes int64 = 4 << 20 // 單關腳本多為數 KB
)

// maxFloorRoundBytes 是單輪抓取腳本 payload 的累計預算：超過即把其餘關卡延後
// （記入 pending、下輪優先重試），避免首輪全量把數百 MB 留在記憶體後被 cgroup
// OOM kill（cron 服務 MemoryMax=256M；payload 匯入時還會再複製一份成 string）。
// 目前全量約 10-50 MB，一般一輪完成；超量時自然分批、多輪補齊。
var maxFloorRoundBytes int64 = 48 << 20

var md5HexRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// FloorIndexEntry 是索引中的一關。
type FloorIndexEntry struct {
	FloorID int    `json:"floorId"`
	MD5     string `json:"md5"`
}

// FloorIndex 是解密後的 floorindex。
type FloorIndex struct {
	LastUpdatedAt string            `json:"lastUpdatedAt"`
	BaseURL       string            `json:"baseUrl"`
	FloorScripts  []FloorIndexEntry `json:"floorScripts"`
}

// FloorState 是上次同步的狀態（official_config／official_assets 的快照）。
type FloorState struct {
	IndexSHA256 string         // 上次成功解密的索引明文 SHA-256
	UpdatedAt   string         // 索引 lastUpdatedAt
	BaseURL     string         // 索引 baseUrl
	Floors      map[int]string // floorId → md5（來自已存索引）
	Pending     []int          // 上輪抓取失敗、本輪要重試的 floorId
	KeyEncoded  string         // official_config floor_key（原始 base64）
}

// ResolveFloorKey 依序取 flag > TOS_OFFICIAL_FLOOR_KEY > 已存值（official_config floor_key）。
// encoded 回傳原始 base64 字串（供落庫）；解碼後必須是 32-byte 金鑰。
func ResolveFloorKey(flag, stored string) (key []byte, encoded, source string, err error) {
	switch {
	case strings.TrimSpace(flag) != "":
		encoded, source = strings.TrimSpace(flag), "flag"
	case envOr(FloorKeyEnv) != "":
		encoded, source = envOr(FloorKeyEnv), "env"
	case strings.TrimSpace(stored) != "":
		encoded, source = strings.TrimSpace(stored), "db"
	default:
		return nil, "", "", ErrFloorKeyMissing
	}
	key, derr := base64.StdEncoding.DecodeString(encoded)
	if derr != nil {
		return nil, encoded, source, fmt.Errorf("解析地板索引金鑰（來源 %s）: %w", source, derr)
	}
	if len(key) != chacha20.KeySize {
		return nil, encoded, source, fmt.Errorf("地板索引金鑰長度 %d != %d（來源 %s）", len(key), chacha20.KeySize, source)
	}
	return key, encoded, source, nil
}

// DecryptFloorIndex 解密 floorindex 密文。方案與 gameAsset 表相同（原始 DJB ChaCha20、
// 8-byte nonce＝int32 LE(密文長度)＋4 零、counter 0），但金鑰不同。
func DecryptFloorIndex(key, ciphertext []byte) ([]byte, error) {
	return DecryptGameAsset(key, ciphertext)
}

// ParseFloorIndex 驗證並解析解密後的索引 JSON。
func ParseFloorIndex(body []byte) (*FloorIndex, error) {
	var idx FloorIndex
	if err := json.Unmarshal(body, &idx); err != nil {
		return nil, fmt.Errorf("解析 floorindex: %w", err)
	}
	u, err := url.Parse(idx.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("floorindex baseUrl 不合法: %q", idx.BaseURL)
	}
	if len(idx.FloorScripts) == 0 {
		return nil, fmt.Errorf("floorindex 沒有 floorScripts 條目")
	}
	seen := make(map[int]struct{}, len(idx.FloorScripts))
	for _, e := range idx.FloorScripts {
		if e.FloorID <= 0 || !md5HexRe.MatchString(e.MD5) {
			return nil, fmt.Errorf("floorindex 條目不合法: floorId=%d md5=%q", e.FloorID, e.MD5)
		}
		if _, dup := seen[e.FloorID]; dup {
			return nil, fmt.Errorf("floorindex 含重複 floorId %d", e.FloorID)
		}
		seen[e.FloorID] = struct{}{}
	}
	return &idx, nil
}

// FloorStateFromDB 讀取上次同步狀態；任何欄位缺失都不算錯誤（視為首次同步）。
func FloorStateFromDB(database *db.DB) FloorState {
	st := FloorState{Floors: map[int]string{}}
	if v, ok, _ := database.GetOfficialConfig("floor_index_sha256"); ok {
		st.IndexSHA256 = v
	}
	if v, ok, _ := database.GetOfficialConfig("floor_key"); ok {
		st.KeyEncoded = v
	}
	if v, ok, _ := database.GetOfficialConfig("floor_pending"); ok && strings.TrimSpace(v) != "" {
		_ = json.Unmarshal([]byte(v), &st.Pending)
	}
	if data, err := database.OfficialRowData(FloorIndexTable); err == nil && len(data) > 0 {
		idx, perr := ParseFloorIndex([]byte(data[0]))
		if perr == nil {
			st.UpdatedAt, st.BaseURL = idx.LastUpdatedAt, idx.BaseURL
			for _, e := range idx.FloorScripts {
				st.Floors[e.FloorID] = e.MD5
			}
		} else {
			// 索引列損毀／格式變更：丟棄 config 的 SHA，讓下一輪視為「索引有變更」
			// 並以官方索引重建（否則 md5 比對基準為空會每輪全量重抓、索引永不落地）。
			st.IndexSHA256 = ""
		}
	} else if st.IndexSHA256 != "" {
		// 索引列缺失但 SHA 還在：同上，強制下一輪重建索引列。
		st.IndexSHA256 = ""
	}
	return st
}

// FloorOptions 是一次地板腳本抓取的設定；零值可用。
type FloorOptions struct {
	Client   *http.Client
	FloorKey string // 旗標值（空＝env → DB）
	Known    FloorState
	Force    bool  // 忽略索引 SHA 與 md5 差異，全部重抓
	Only     []int // 非空時只抓這些 floorId（除錯用；仍會驗證存在於索引）
	Limit    int   // >0 時本次最多抓幾關（除錯用）
	Delay    time.Duration
	Logf     func(format string, args ...any)
}

// FloorScriptResult 是單關腳本的抓取結果（Payload 只在成功時保留）。
type FloorScriptResult struct {
	FloorID int
	MD5     string
	Bytes   int
	Payload []byte
}

// FloorFetchResult 是一次地板腳本抓取的結果；FetchFloors 全程零 DB 寫入。
type FloorFetchResult struct {
	Version       string
	IndexURL      string
	IndexSHA256   string
	UpdatedAt     string
	BaseURL       string
	Total         int // 索引中的關卡數
	IndexChanged  bool
	IndexPayload  []byte // 解密後索引原文（IndexChanged 時保留，供匯入）
	Scripts       []FloorScriptResult
	Unchanged     int // 已是最新、未重抓的關數
	Failed        int
	Deferred      int   // 因單輪下載預算（maxFloorRoundBytes）延後、未嘗試的關數
	PendingFailed []int // 本輪失敗（含預算延後）的 floorId
	// NextPending 是匯入後應寫入 floor_pending 的完整清單：
	// 本輪失敗＋延後者，併回「既有 pending 中本輪未嘗試且仍在索引裡」的關卡
	// （Only／Limit 部分抓取時，絕不能把沒試過的待重試關卡清掉）。
	NextPending []int
	// Partial 表示本次是除錯模式的部分抓取（Only 指定或 Limit 截斷）：
	// 匯入端不前進索引，確保未抓的變更關卡下次仍會被比對出來。
	Partial         bool
	LimitSkipped    int // 被 Limit 截掉、本次未抓的關數
	FloorKeyFP      string
	FloorKeyEncoded string // 非空時由匯入端落庫
	FloorKeySource  string // flag|env|db
	FetchedAt       time.Time
}

// FetchFloors 下載並解密 floorindex，再增量抓取有變更（或待重試）的單關腳本。
// 單關失敗不中斷整批（記入 PendingFailed），索引／金鑰層級的錯誤才回傳 error。
func FetchFloors(ctx context.Context, opts FloorOptions, indexURL string) (*FloorFetchResult, error) {
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	key, encoded, source, err := ResolveFloorKey(opts.FloorKey, opts.Known.KeyEncoded)
	if err != nil {
		return nil, err
	}
	client := NewClient(Options{Client: opts.Client, Delay: opts.Delay, Logf: logf})
	raw, err := client.get(ctx, indexURL, maxFloorIndexBytes)
	if err != nil {
		return nil, fmt.Errorf("抓取 floorindex: %w", err)
	}
	plain, err := DecryptFloorIndex(key, raw)
	if err != nil {
		return nil, fmt.Errorf("解密 floorindex（金鑰來源 %s）: %w", source, err)
	}
	idx, err := ParseFloorIndex(plain)
	if err != nil {
		return nil, err
	}
	res := &FloorFetchResult{
		IndexURL:        indexURL,
		IndexSHA256:     sha256Hex(plain),
		UpdatedAt:       idx.LastUpdatedAt,
		BaseURL:         idx.BaseURL,
		Total:           len(idx.FloorScripts),
		FloorKeyFP:      assetKeyFingerprint(key),
		FloorKeyEncoded: encoded,
		FloorKeySource:  source,
		FetchedAt:       time.Now().UTC(),
	}
	res.IndexChanged = opts.Force || res.IndexSHA256 != opts.Known.IndexSHA256
	if res.IndexChanged {
		res.IndexPayload = plain
	}
	logf("official floors：索引 %d 關（lastUpdatedAt=%s，金鑰來源 %s，%s）",
		res.Total, idx.LastUpdatedAt, source, map[bool]string{true: "有變更", false: "未變"}[res.IndexChanged])

	byID := make(map[int]FloorIndexEntry, len(idx.FloorScripts))
	for _, e := range idx.FloorScripts {
		byID[e.FloorID] = e
	}
	var targets []FloorIndexEntry
	if len(opts.Only) > 0 {
		res.Partial = true
		for _, id := range opts.Only {
			e, ok := byID[id]
			if !ok {
				return nil, fmt.Errorf("floorindex 沒有 floorId %d", id)
			}
			targets = append(targets, e)
		}
	} else {
		queued := make(map[int]bool, len(idx.FloorScripts))
		for _, e := range idx.FloorScripts {
			if opts.Force || opts.Known.Floors[e.FloorID] != e.MD5 {
				targets = append(targets, e)
				queued[e.FloorID] = true
			}
		}
		pending := append([]int(nil), opts.Known.Pending...)
		sort.Ints(pending)
		for _, id := range pending {
			if queued[id] {
				continue
			}
			if e, ok := byID[id]; ok {
				targets = append(targets, e)
			}
		}
	}
	res.Unchanged = res.Total - len(targets)
	if opts.Limit > 0 && len(targets) > opts.Limit {
		res.LimitSkipped = len(targets) - opts.Limit
		res.Partial = true
		res.Unchanged += res.LimitSkipped
		targets = targets[:opts.Limit]
	}

	// nextPending 併回既有 pending 中本輪未嘗試、且仍在索引裡的關卡：
	// Only／Limit／下載預算等未嘗試者必須留在清單裡，否則它們的索引 md5
	// 已等於已存索引，之後的 md5 比對永遠不會再選中（腳本永久缺漏）。
	attempted := make(map[int]bool, len(targets))
	nextPending := func() []int {
		out := append([]int(nil), res.PendingFailed...)
		seen := make(map[int]bool, len(out))
		for _, id := range out {
			seen[id] = true
		}
		for _, id := range opts.Known.Pending {
			if attempted[id] || seen[id] {
				continue
			}
			if _, ok := byID[id]; ok {
				seen[id] = true
				out = append(out, id)
			}
		}
		sort.Ints(out)
		return out
	}
	if len(targets) == 0 {
		res.NextPending = nextPending()
		return res, nil
	}

	base := strings.TrimRight(idx.BaseURL, "/")
	var fetchedBytes int64
	for i, e := range targets {
		if fetchedBytes >= maxFloorRoundBytes {
			// 單輪下載預算已滿：其餘關卡延後（記入 pending 下輪重試，不算失敗）。
			rest := targets[i:]
			for _, d := range rest {
				res.PendingFailed = append(res.PendingFailed, d.FloorID)
			}
			res.Deferred = len(rest)
			logf("official floors：本輪下載量達預算 %d bytes，%d 關延後到下一輪（已記錄待重試）",
				maxFloorRoundBytes, len(rest))
			break
		}
		attempted[e.FloorID] = true
		scriptURL := base + "/" + e.MD5 + "-" + strconv.Itoa(e.FloorID) + ".json"
		body, gerr := client.get(ctx, scriptURL, maxFloorScriptBytes)
		if gerr == nil {
			var probe struct {
				FloorID int `json:"floorId"`
			}
			if jerr := json.Unmarshal(body, &probe); jerr != nil {
				gerr = fmt.Errorf("解析腳本 JSON: %w", jerr)
			} else if probe.FloorID != e.FloorID {
				gerr = fmt.Errorf("腳本 floorId %d != 索引 %d", probe.FloorID, e.FloorID)
			}
		}
		if gerr != nil {
			res.Failed++
			res.PendingFailed = append(res.PendingFailed, e.FloorID)
			logf("official floors：floor %d 抓取失敗：%v（下次重試）", e.FloorID, gerr)
		} else {
			fetchedBytes += int64(len(body))
			res.Scripts = append(res.Scripts, FloorScriptResult{
				FloorID: e.FloorID, MD5: e.MD5, Bytes: len(body), Payload: body,
			})
		}
		if err := sleepCtx(ctx, client.delay); err != nil {
			return nil, err
		}
	}
	res.NextPending = nextPending()
	return res, nil
}

// FloorImportStats 是一次地板腳本匯入的統計。
type FloorImportStats struct {
	IndexChanged bool
	Scripts      int   // 本次 upsert 的關數
	Bytes        int64 // 腳本位元組合計
	Failed       int
	Pending      int
	Total        int
}

// ImportFloors 把 FetchFloors 結果匯入 official_* 表（短交易、不清空既有列）。
// 索引前進與否與單關失敗無關：失敗用 floor_pending 記錄、下輪優先重試。
func ImportFloors(ctx context.Context, database *db.DB, res *FloorFetchResult, logf func(string, ...any)) (FloorImportStats, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	stats := FloorImportStats{IndexChanged: res.IndexChanged, Failed: res.Failed, Pending: len(res.PendingFailed), Total: res.Total}
	now := time.Now().UTC().Format(time.RFC3339)
	_ = ctx // 交易很短；ctx 保留給未來可取消的長匯入

	// 金鑰（flag／env 來源才覆寫 DB；DB 來源不重寫）。
	if res.FloorKeyEncoded != "" && res.FloorKeySource != "" && res.FloorKeySource != "db" {
		if err := database.SetOfficialConfig("floor_key", res.FloorKeyEncoded); err != nil {
			return stats, err
		}
	}
	if res.FloorKeyFP != "" {
		if err := database.SetOfficialConfig("floor_key_fp", res.FloorKeyFP); err != nil {
			return stats, err
		}
	}

	if len(res.Scripts) > 0 {
		rows := make([]db.OfficialRow, len(res.Scripts))
		for i, s := range res.Scripts {
			rows[i] = db.OfficialRow{TableName: FloorScriptTable, Idx: s.FloorID, RowID: int64(s.FloorID), Data: string(s.Payload)}
			stats.Bytes += int64(s.Bytes)
		}
		t := db.OfficialTable{
			TableName: FloorScriptTable, Kind: floorKind, Bytes: int(stats.Bytes),
			SHA256: res.IndexSHA256, Version: res.Version, FetchedAt: now,
			State: db.OfficialStateOK, IndexRows: res.Total,
		}
		if err := database.UpsertOfficialRows(t, rows); err != nil {
			return stats, err
		}
		stats.Scripts = len(rows)
	}
	// 列數以實際 COUNT 校正：res.Total-res.Failed 在 Limit／部分抓取時會虛報。
	stored := res.Total - res.Failed
	if n, cerr := database.CountOfficialRows(FloorScriptTable); cerr == nil {
		stored = n
	}
	if res.IndexSHA256 != "" {
		t := db.OfficialTable{
			TableName: FloorScriptTable, Kind: floorKind, Rows: stored,
			SHA256: res.IndexSHA256, Version: res.Version,
			State: db.OfficialStateOK, IndexRows: res.Total,
		}
		if len(res.Scripts) == 0 {
			t.SkippedAt = now
		}
		if err := database.TouchOfficialTable(t); err != nil {
			return stats, err
		}
	}
	// 本輪有抓取、卻全數失敗：把表狀態標成 failed（保留舊資料），讓
	// floors status／健康檢查看得出地板線停擺（單關零星失敗只記 pending）。
	if res.Failed > 0 && len(res.Scripts) == 0 {
		sample := res.PendingFailed
		if len(sample) > 5 {
			sample = sample[:5]
		}
		msg := fmt.Sprintf("%d 關本輪全部抓取失敗（例：%v），已記錄待重試", res.Failed, sample)
		if err := database.SetOfficialTableError(FloorScriptTable, msg); err != nil {
			return stats, err
		}
	}

	// floor_pending 先於索引前進落地：若此後行程死亡，最壞是索引未前進、
	// 下輪重抓（幂等）；反之索引先前進會遺失失敗清單，失敗關卡的 md5 已與
	// 已存索引相同，之後的 md5 比對永遠不會再選中它（腳本永久缺漏）。
	pending := res.NextPending
	if pending == nil {
		pending = res.PendingFailed
	}
	stats.Pending = len(pending)
	pendingJSON := "[]"
	if len(pending) > 0 {
		if b, err := json.Marshal(pending); err == nil {
			pendingJSON = string(b)
		}
	}
	if err := database.SetOfficialConfig("floor_pending", pendingJSON); err != nil {
		return stats, err
	}

	advance := res.IndexChanged && !res.Partial && res.IndexSHA256 != "" && len(res.IndexPayload) > 0
	if res.Partial && res.IndexChanged {
		logf("official floors：部分抓取（--floor／--limit 除錯模式），索引不前進；下次執行會重新比對")
	}
	if advance {
		ti := db.OfficialTable{
			TableName: FloorIndexTable, Kind: floorKind, Rows: 1, Bytes: len(res.IndexPayload),
			SHA256: res.IndexSHA256, Version: res.Version, FetchedAt: now,
			State: db.OfficialStateOK, IndexRows: 1,
		}
		rows := []db.OfficialRow{{TableName: FloorIndexTable, Idx: 0, RowID: 0, Data: string(res.IndexPayload)}}
		if err := database.ReplaceOfficialTable(ti, rows); err != nil {
			return stats, err
		}
		configs := [][2]string{
			{"floor_index_sha256", res.IndexSHA256},
			{"floor_updated_at", res.UpdatedAt},
			{"floor_base_url", res.BaseURL},
			{"floor_count", strconv.Itoa(res.Total)},
		}
		for _, kv := range configs {
			if kv[1] == "" {
				continue
			}
			if err := database.SetOfficialConfig(kv[0], kv[1]); err != nil {
				return stats, err
			}
		}
	}

	if err := database.SetOfficialConfig("floor_scripts_at", now); err != nil {
		return stats, err
	}
	if res.Failed > 0 {
		logf("official floors：%d/%d 關失敗（保留舊腳本、已記錄待重試）", res.Failed, res.Total)
	}
	if res.Deferred > 0 {
		logf("official floors：%d 關因本輪下載預算延後（已記錄待重試）", res.Deferred)
	}
	logf("official floors：索引 %d 關、本次更新 %d 關（%d bytes）、未變 %d、失敗 %d",
		res.Total, stats.Scripts, stats.Bytes, res.Unchanged, res.Failed)
	return stats, nil
}
