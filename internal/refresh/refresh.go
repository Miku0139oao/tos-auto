// Package refresh 提供資料更新的程式入口（tos-tool cron 子程序與
// `refresh weekly` 子命令共用）：
//   - RunWeekly：維基增量 → 官方 gameAsset → 隊伍技 → 論壇，各階段獨立、失敗不互相中斷；
//   - RunOfficial：每日官方 gameAsset 增量更新（有變更時附帶 wiki 差異比對）；
//   - Canary：唯讀的每日巴哈連線檢查（不寫 DB）。
//
// 契約（docs/tos-ai-mcp/integration-spec.md §6）：
//   - 寫入只涉及遊戲與論壇表（agent_notes 一律不碰）；
//   - 寫交易保持短小（爬蟲逐批 commit），不跨網路請求持有交易；
//   - 以鎖檔防止重入；失敗資訊放在 Summary 供告警使用。
package refresh

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/extreme"
	"github.com/Miku0139oao/tos-auto/internal/forum"
	"github.com/Miku0139oao/tos-auto/internal/official"
	"github.com/Miku0139oao/tos-auto/internal/officialnews"
	"github.com/Miku0139oao/tos-auto/internal/scraper"
	"github.com/Miku0139oao/tos-auto/internal/teamskill"
)

// Options 是一次每日／每週更新的設定；零值即可用（DBPath 必填）。
type Options struct {
	// DBPath 是資料庫路徑（必填）。
	DBPath string
	// LockPath 是防重入鎖檔路徑；空值＝DBPath+".refresh.lock"。
	LockPath string
	// Days 是維基增量回溯天數（<=0 時用 8）。
	Days int
	// ForumPages 是論壇最新文章掃描頁數（<=0 時用 3；負值＝跳過論壇）。
	ForumPages int
	// SkipCards 跳過維基卡片／技能／敵技；SkipStages 跳過維基關卡；
	// SkipForum 跳過論壇（等同 ForumPages < 0）。
	SkipCards  bool
	SkipStages bool
	SkipForum  bool
	// SkipTeam 跳過 tos-tools 隊伍技（預設會更新；契約旗標之外的自選項）。
	SkipTeam bool
	// SkipOfficial 跳過官方 gameAsset 第二來源（預設會嘗試更新）。
	SkipOfficial bool
	// Official 是官方資料的來源設定；Version／VersionKey 空白時依 env → official_config
	// 決定，仍未設定則該階段 skip（不算錯誤、不告警）。
	Official official.Options
	// ForumMaxThreads 是論壇單次最多嘗試抓取的串數（<=0 時用 400）。
	ForumMaxThreads int
	// Delay 是外部請求的最小間隔（<=0 時用站方預設：維基 250ms、論壇 700ms）。
	Delay time.Duration
	// News 是官方消息同步（RunNews）的設定；零值即可用（測試可覆寫 BaseURL／Client）。
	News officialnews.Options
	// Logf 接收進度訊息（可為 nil）。
	Logf func(format string, args ...any)
}

// Stage 是單一階段的結果。
type Stage struct {
	Name    string `json:"name"`
	Rows    int64  `json:"rows"`
	Ms      int64  `json:"ms"`
	Skipped bool   `json:"skipped,omitempty"`
	Err     string `json:"error,omitempty"`
}

// Summary 是一次 RunWeekly 的完整結果（--json 直接輸出此結構）。
type Summary struct {
	StartedAt  string  `json:"started_at"`
	FinishedAt string  `json:"finished_at"`
	OK         bool    `json:"ok"`
	Stages     []Stage `json:"stages"`
}

// RunWeekly 執行每週更新：維基增量、官方 gameAsset、隊伍技、論壇（皆可跳過）。
// 單一階段失敗不影響其他階段；回傳值包含各階段筆數與錯誤。
func RunWeekly(ctx context.Context, opts Options) (Summary, error) {
	var sum Summary
	sum.StartedAt = time.Now().UTC().Format(time.RFC3339)
	logf := func(format string, args ...any) {
		if opts.Logf != nil {
			opts.Logf(format, args...)
		}
	}

	if strings.TrimSpace(opts.DBPath) == "" {
		return sum, fmt.Errorf("refresh: 缺少 DBPath")
	}
	lockPath := opts.LockPath
	if lockPath == "" {
		lockPath = opts.DBPath + ".refresh.lock"
	}
	release, err := AcquireLock(lockPath)
	if err != nil {
		return sum, err
	}
	defer release()

	database, err := db.Open(opts.DBPath)
	if err != nil {
		return sum, fmt.Errorf("refresh: 開啟資料庫: %w", err)
	}
	defer database.Close()

	var firstErr error
	runStage := func(name string, fn func(context.Context) (int64, error)) {
		start := time.Now()
		rows, err := fn(ctx)
		st := Stage{Name: name, Rows: rows, Ms: time.Since(start).Milliseconds()}
		if err != nil {
			st.Err = err.Error()
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", name, err)
			}
		}
		sum.Stages = append(sum.Stages, st)
		logf("refresh %s：%d 列，%d ms%s", name, rows, st.Ms, errText(st.Err))
	}
	skipStage := func(name, reason string) {
		sum.Stages = append(sum.Stages, Stage{Name: name, Skipped: true})
		logf("refresh %s：跳過（%s）", name, reason)
	}

	// 1) 維基增量（卡片／技能／敵技、關卡）。
	if kinds, skip := wikiKinds(opts); skip {
		skipStage("wiki", "skip-cards 與 skip-stages 皆為 true")
	} else {
		runStage("wiki", func(ctx context.Context) (int64, error) {
			res, err := scraper.New(database, scraper.Options{
				Only:  kinds,
				Days:  opts.Days,
				Delay: opts.Delay,
				Logf:  logf,
			}).RunIncremental(ctx)
			return int64(res.Cards + res.Skills + res.Enemies + res.Stages), err
		})
	}

	// 2) 官方遊戲資料（gameAsset 第二來源；只寫 official_* 表與 meta.official_* 鍵）。
	officialVer, officialVK := officialStageVersion(opts, database)
	if opts.SkipOfficial {
		skipStage("official", "skip-official")
	} else if (officialVer == "" || officialVK == "") && official.ConfiguredSource(opts.Official.Source) == "" {
		skipStage("official", "未設定官方資料版本（設 TOS_OFFICIAL_VERSION／TOS_OFFICIAL_VERSION_KEY，或先執行 tos-tool official fetch）")
	} else {
		runStage("official", func(ctx context.Context) (int64, error) {
			o := opts.Official
			o.Version, o.VersionKey = officialVer, officialVK
			o.StoredAssetKey = official.StoredAssetKeyFromDB(database)
			o.Logf = logf
			if o.Delay == 0 {
				o.Delay = opts.Delay
			}
			o.Known = official.KnownFromDB(database)
			res, err := official.Fetch(ctx, o)
			if err != nil {
				return 0, err
			}
			if res.Unchanged {
				logf("official：資料無變更（版本 %s）", res.Version)
				return 0, nil
			}
			stats, err := official.Import(ctx, database, res, logf)
			if err != nil {
				return 0, err
			}
			logf("official：版本 %s，%d 表更新／%d 表未變／%d 表失敗；空表 %d、排除 %d、索引已無 %d，共 %d 列",
				stats.Version, stats.TablesChanged, stats.TablesSkipped, stats.TablesFailed,
				stats.TablesEmpty, stats.TablesExcluded, stats.TablesMissing, stats.Rows)
			// 遊戲資料表有變更時同步做 wiki 差異比對（asset 表與空表狀態變更不觸發）。
			cardsChanged := false
			for _, tr := range res.Tables {
				if tr.Changed && tr.State == official.TableStateOK && tr.Kind != "asset" {
					cardsChanged = true
					break
				}
			}
			if cardsChanged {
				if cr, cerr := official.Compare(database, official.CompareOptions{Version: res.Version, Logf: logf}); cerr != nil {
					logf("official：差異比對失敗：%v（官方資料已匯入）", cerr)
				} else {
					logf("official：差異比對 run %d：error %d／info %d", cr.RunID, cr.Errors, cr.Infos)
				}
			}
			return int64(stats.Rows), nil
		})
	}

	// 2b) 官方地板劇情腳本（floorScriptsNewUrl；獨立於 gameAsset 表，金鑰未設定時 skip）。
	switch {
	case opts.SkipOfficial:
		skipStage("floor_scripts", "skip-official")
	case officialVer == "" || officialVK == "":
		skipStage("floor_scripts", "未設定官方資料版本")
	case official.ConfiguredSource(opts.Official.Source) != "":
		skipStage("floor_scripts", "來源為離線快照／指定 URL（Source 模式不抓地板線）")
	case floorKeyUnset(opts, database):
		skipStage("floor_scripts", "未設定地板索引金鑰（TOS_OFFICIAL_FLOOR_KEY／official_config.floor_key）")
	default:
		runStage("floor_scripts", func(ctx context.Context) (int64, error) {
			return syncFloorScripts(ctx, database, opts, officialVer, officialVK, logf)
		})
	}

	// 2c) 官方波次資料（遊戲主 API v2/floor/preview；需裝置帳號與金鑰，未設定時 skip）。
	// 樓層清單沿用已存 floorindex，因此必須排在 floor_scripts 之後。
	switch {
	case opts.SkipOfficial:
		skipStage("floor_preview", "skip-official")
	case officialVer == "" || officialVK == "":
		skipStage("floor_preview", "未設定官方資料版本")
	case official.ConfiguredSource(opts.Official.Source) != "":
		skipStage("floor_preview", "來源為離線快照／指定 URL（Source 模式不抓波次線）")
	default:
		if err := official.GameAPIConfiguredWith(database); err != nil {
			skipStage("floor_preview", err.Error())
		} else if len(official.FloorStateFromDB(database).Floors) == 0 {
			// 與 floor_scripts 的 skip 語義一致：沒有樓層索引（地板金鑰未設或
			// 尚未成功同步）時 skip，不能讓每日完整刷新因此整天失敗、誤發告警。
			skipStage("floor_preview", "沒有樓層索引（floor_scripts 尚未成功或未設定地板金鑰）")
		} else {
			runStage("floor_preview", func(ctx context.Context) (int64, error) {
				return syncFloorPreview(ctx, database, opts, officialVer, officialVK, logf)
			})
		}
	}

	// 3) 隊伍技（tos-tools monsterData.tsx）。
	if opts.SkipTeam {
		skipStage("team_skills", "skip-team")
	} else {
		runStage("team_skills", func(ctx context.Context) (int64, error) {
			res, err := teamskill.Fetch(ctx, teamskill.FetchOptions{})
			if err != nil {
				return 0, err
			}
			n, err := teamskill.Import(database, res.Cards)
			return int64(n), err
		})
	}

	// 4) 論壇（巴哈社群文章）。
	if opts.SkipForum || opts.ForumPages < 0 {
		skipStage("forum", "skip-forum")
	} else {
		runStage("forum", func(ctx context.Context) (int64, error) {
			pages := opts.ForumPages
			if pages == 0 {
				pages = 3
			}
			client := forum.NewClient()
			if opts.Delay > 0 {
				client.MinInterval = opts.Delay
			}
			im := &forum.Importer{DB: database, Client: client}
			fsum, err := im.Crawl(ctx, forum.Options{
				LatestPages: pages,
				MaxThreads:  opts.ForumMaxThreads,
				Refresh:     true,
				Progress:    func(msg string) { logf("forum: %s", msg) },
			})
			if err != nil {
				// 中途取消或巴哈限流時，Crawl 仍可能已把先前回文寫入（fsum != nil）：
				// 先把已入庫的語料重建簡稱表，再回報原本的錯誤。
				var rows int64
				if fsum != nil && fsum.Stored > 0 {
					rows = int64(fsum.Stored)
					lctx, lcancel := context.WithTimeout(context.Background(), 30*time.Second)
					lres, lerr := RefreshTimeCardNicknamesContext(lctx, database)
					lcancel()
					if lerr != nil {
						logf("forum：中斷後重建時光牌簡稱失敗：%v", lerr)
					} else {
						logf("forum：回文 %d 則已入庫後中斷（%v）；已重建時光牌簡稱：回文語料 %d 則、學到 %d 個", fsum.Stored, err, lres.Replies, lres.Learned)
					}
				}
				return rows, err
			}
			// Crawl 對個別串的失敗是回 (summary, nil)；整批失敗或清單解析
			// 0 筆必須當成階段錯誤，否則 RunWeekly 會誤報成功並寫入
			// refresh_ok_at（integration-spec §6：0 筆即告警）。
			if fsum.ListingRefs == 0 {
				return int64(fsum.Stored), fmt.Errorf("列表解析 0 筆，版面可能已變更")
			}
			if fsum.Stored == 0 && fsum.Failed > 0 {
				return 0, fmt.Errorf("%d 串全部抓取失敗（例：%s）", fsum.Failed, firstError(fsum.Errors))
			}
			if fsum.Failed > 0 {
				logf("forum：%d 串失敗（例：%s）", fsum.Failed, firstError(fsum.Errors))
			}
			// 論壇回文更新後重建社群時光牌簡稱（幂等、只讀本機語料）。
			lres, lerr := RefreshTimeCardNicknamesContext(ctx, database)
			if lerr != nil {
				return int64(fsum.Stored), fmt.Errorf("時光牌簡稱學習: %w", lerr)
			}
			logf("時光牌簡稱：回文語料 %d 則、學到 %d 個簡稱", lres.Replies, lres.Learned)
			return int64(fsum.Stored), nil
		})
	}

	if firstErr == nil {
		if err := database.SetMeta("refresh_ok_at", time.Now().UTC().Format(time.RFC3339)); err != nil {
			firstErr = fmt.Errorf("meta: 寫入 refresh_ok_at: %w", err)
		}
	}
	sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	sum.OK = firstErr == nil
	return sum, firstErr
}

func errText(s string) string {
	if s == "" {
		return ""
	}
	return "（錯誤：" + s + "）"
}

// firstError 取錯誤清單的第一筆用於訊息；空清單給預設描述。
func firstError(errs []string) string {
	if len(errs) == 0 {
		return "原因未記錄"
	}
	return errs[0]
}

// wikiKinds 依 skip 旗標推導維基增量要處理的類別。
// kinds 為 nil 代表全部；skip 為 true 代表整個維基階段都跳過。
func wikiKinds(opts Options) (kinds map[string]bool, skip bool) {
	switch {
	case opts.SkipCards && opts.SkipStages:
		return nil, true
	case opts.SkipCards:
		return map[string]bool{"stages": true}, false
	case opts.SkipStages:
		return map[string]bool{"cards": true, "skills": true, "enemies": true}, false
	default:
		return nil, false
	}
}

// officialStageVersion 解析 refresh 階段可用的版本：flag（Options.Official）> env >
// official_config；刻意不含內建預設（未設定即 skip，不每週誤告警）。
func officialStageVersion(opts Options, database *db.DB) (version, versionKey string) {
	var stored official.VersionRecord
	if v, ok, _ := database.GetOfficialConfig("version"); ok {
		stored.Version = v
	}
	if k, ok, _ := database.GetOfficialConfig("version_key"); ok {
		stored.VersionKey = k
	}
	ver, vk, _ := official.ResolveVersion(opts.Official.Version, opts.Official.VersionKey, stored, false)
	return ver, vk
}

// floorKeyUnset 判斷地板索引金鑰是否「完全未設定」（skip 語義）；
// 有設定但格式錯誤回 false，讓階段以錯誤呈現（設定錯誤值得告警）。
func floorKeyUnset(opts Options, database *db.DB) bool {
	known := official.FloorStateFromDB(database)
	_, _, _, err := official.ResolveFloorKey(opts.Official.FloorKey, known.KeyEncoded)
	return errors.Is(err, official.ErrFloorKeyMissing)
}

// syncFloorScripts 執行一次地板劇情腳本線：loginConfigs（取 floorScriptsNewUrl）→
// 解密索引 → 增量抓取單關腳本 → 匯入 official_* 表。回傳本次更新的關數。
func syncFloorScripts(ctx context.Context, database *db.DB, opts Options, ver, vk string, logf func(string, ...any)) (int64, error) {
	o := opts.Official
	if o.Delay == 0 {
		o.Delay = opts.Delay
	}
	client := official.NewClient(o)
	lc, err := client.FetchLoginConfigs(ctx, ver, vk)
	if err != nil {
		return 0, err
	}
	if lc.ID != "" && lc.ID != ver {
		return 0, fmt.Errorf("%w：遠端 %q、設定 %q（地板腳本線沿用同一版本）", official.ErrVersionMismatch, lc.ID, ver)
	}
	if strings.TrimSpace(lc.FloorScriptsNewURL) == "" {
		return 0, fmt.Errorf("loginConfigs 缺少 floorScriptsNewUrl")
	}
	fres, err := official.FetchFloors(ctx, official.FloorOptions{
		Client:   o.Client,
		FloorKey: o.FloorKey,
		Known:    official.FloorStateFromDB(database),
		Delay:    o.Delay,
		Logf:     logf,
	}, lc.FloorScriptsNewURL)
	if err != nil {
		return 0, err
	}
	fres.Version = ver
	stats, err := official.ImportFloors(ctx, database, fres, logf)
	if err != nil {
		return 0, err
	}
	// 與論壇階段同一契約（integration-spec §6）：本輪有抓取卻全數失敗，代表
	// CDN／URL 規則整體失效；必須回錯讓 cron／admin 告警，不能只留下
	// floor_pending 而讓階段看起來成功（floorScript 狀態已由 ImportFloors 標 failed）。
	if len(fres.Scripts) == 0 && fres.Failed > 0 {
		return 0, fmt.Errorf("%d 關全部抓取失敗（已記錄待重試）", fres.Failed)
	}
	if fres.Deferred > 0 {
		logf("official floors：%d 關因本輪下載預算延後，下一輪重試", fres.Deferred)
	}
	return int64(stats.Scripts), nil
}

// formatExtraFloors 把 missionEvent 發現的活動樓層格式化進日誌（最多列 6 筆）。
func formatExtraFloors(extra map[int]string) string {
	ids := make([]int, 0, len(extra))
	for id := range extra {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	var b strings.Builder
	for i, id := range ids {
		if i == 6 {
			fmt.Fprintf(&b, "…共 %d 關", len(ids))
			break
		}
		if i > 0 {
			b.WriteString("、")
		}
		if t := extra[id]; t != "" {
			fmt.Fprintf(&b, "%d %s", id, t)
		} else {
			fmt.Fprintf(&b, "%d", id)
		}
	}
	return b.String()
}

// syncFloorPreview 執行一次官方波次資料線：loginConfigs（取 apiUrl）→ 以已存
// floorindex 的樓層清單逐關抓 v2/floor/preview → 匯入 official_* 表。
// 樓層清單依賴 floor_scripts 階段先行完成；未設定帳號／金鑰時由呼叫端 skip。
func syncFloorPreview(ctx context.Context, database *db.DB, opts Options, ver, vk string, logf func(string, ...any)) (int64, error) {
	o := opts.Official
	if o.Delay == 0 {
		o.Delay = opts.Delay
	}
	client := official.NewClient(o)
	lc, err := client.FetchLoginConfigs(ctx, ver, vk)
	if err != nil {
		return 0, err
	}
	if lc.ID != "" && lc.ID != ver {
		return 0, fmt.Errorf("%w：遠端 %q、設定 %q（波次線沿用同一版本）", official.ErrVersionMismatch, lc.ID, ver)
	}
	if strings.TrimSpace(lc.APIURL) == "" {
		return 0, fmt.Errorf("loginConfigs 缺少 apiUrl")
	}
	known := official.FloorStateFromDB(database)
	floors := official.PreviewFloorIDs(known.Floors)
	if len(floors) == 0 {
		return 0, fmt.Errorf("沒有樓層索引（floor_scripts 尚未成功或未設定地板金鑰），無法列舉波次樓層")
	}
	// 索引外的新活動樓層：由 missionEvent 佈告任務發現（官方索引更新較慢，
	// 版本內新開的活動關只能靠這條線；見 internal/official/discover.go）。
	// titles 含索引內活動樓層，供調整紀錄標註關卡名。
	extra := map[int]string{}
	titles := map[int]string{}
	if events, eerr := official.MissionEventFloors(database, time.Now()); eerr != nil {
		logf("official preview：讀取 missionEvent 失敗：%v（本輪只掃索引樓層）", eerr)
	} else {
		knownSet := make(map[int]bool, len(floors))
		for _, id := range floors {
			knownSet[id] = true
		}
		for _, ev := range events {
			if ev.Title != "" {
				titles[ev.FloorID] = ev.Title
			}
			if !knownSet[ev.FloorID] {
				extra[ev.FloorID] = ev.Title
			}
		}
		if len(extra) > 0 {
			logf("official preview：missionEvent 發現 %d 個索引外活動樓層（%s）", len(extra), formatExtraFloors(extra))
		}
	}
	cfg, cerr := official.LoadGameAPIConfigWith(database)
	if cerr != nil {
		return 0, cerr
	}
	pres, err := official.FetchFloorPreviews(ctx, official.FloorPreviewOptions{
		Client:     o.Client,
		APIURL:     lc.APIURL,
		Version:    ver,
		VersionKey: vk,
		GameConfig: cfg,
		Floors:     floors,
		Extra:      extra,
		Titles:     titles,
		Pending:    official.PreviewPendingFromDB(database),
		Invalid:    official.PreviewInvalidSkip(database, known.IndexSHA256, false),
		Delay:      o.Delay,
		Logf:       logf,
	})
	if err != nil {
		return 0, err
	}
	pres.Version = ver
	pres.IndexSHA = known.IndexSHA256
	n, err := official.ImportFloorPreviews(ctx, database, pres, logf)
	if err != nil {
		return 0, err
	}
	// 與地板腳本線同一契約：本輪有嘗試卻全數失敗，必須回錯讓 cron／admin 告警
	// （preview 表狀態已由 ImportFloorPreviews 標 failed）。
	if len(pres.Previews) == 0 && pres.Failed > 0 {
		return 0, fmt.Errorf("%d 關全部抓取失敗（已記錄待重試）", pres.Failed)
	}
	return int64(n), nil
}

// RunOfficial 執行每日官方 gameAsset 更新：抓取 → 匯入 → 遊戲資料表有變更時做
// wiki 差異比對。與 RunWeekly 共用防重入鎖；不寫 meta.refresh_ok_at
// （避免每日官方更新掩蓋 wiki 資料的新鮮度）。版本未設定時為 Skipped，不算錯誤。
func RunOfficial(ctx context.Context, opts Options) (Summary, error) {
	var sum Summary
	sum.StartedAt = time.Now().UTC().Format(time.RFC3339)
	logf := func(format string, args ...any) {
		if opts.Logf != nil {
			opts.Logf(format, args...)
		}
	}
	if strings.TrimSpace(opts.DBPath) == "" {
		return sum, fmt.Errorf("refresh: 缺少 DBPath")
	}
	lockPath := opts.LockPath
	if lockPath == "" {
		lockPath = opts.DBPath + ".refresh.lock"
	}
	release, err := AcquireLock(lockPath)
	if err != nil {
		return sum, err
	}
	defer release()

	database, err := db.Open(opts.DBPath)
	if err != nil {
		return sum, fmt.Errorf("refresh: 開啟資料庫: %w", err)
	}
	defer database.Close()

	start := time.Now()
	stage := Stage{Name: "official"}
	var firstErr error
	fail := func(err error) {
		stage.Err = err.Error()
		if firstErr == nil {
			firstErr = fmt.Errorf("official: %w", err)
		}
	}

	ver, vk := officialStageVersion(opts, database)
	sourceMode := official.ConfiguredSource(opts.Official.Source) != ""
	switch {
	case opts.SkipOfficial:
		stage.Skipped = true
		logf("refresh official：跳過（skip-official）")
	case (ver == "" || vk == "") && !sourceMode:
		stage.Skipped = true
		logf("refresh official：跳過（未設定官方資料版本）")
	default:
		o := opts.Official
		o.Version, o.VersionKey = ver, vk
		o.StoredAssetKey = official.StoredAssetKeyFromDB(database)
		o.Logf = logf
		if o.Delay == 0 {
			o.Delay = opts.Delay
		}
		o.Known = official.KnownFromDB(database)
		res, err := official.Fetch(ctx, o)
		if err != nil {
			fail(err)
			break
		}
		stats, err := official.Import(ctx, database, res, logf)
		if err != nil {
			fail(err)
			break
		}
		stage.Rows = int64(stats.Rows)
		if res.Unchanged {
			logf("official：資料無變更（版本 %s）", res.Version)
			break
		}
		logf("official：版本 %s，%d 表更新／%d 表未變／%d 表失敗；空表 %d、排除 %d、索引已無 %d，共 %d 列",
			stats.Version, stats.TablesChanged, stats.TablesSkipped, stats.TablesFailed,
			stats.TablesEmpty, stats.TablesExcluded, stats.TablesMissing, stats.Rows)
		// 有遊戲資料表變更才比對（patchInfo 等 asset 表與空表狀態變更不觸發）。
		cardsChanged := false
		for _, tr := range res.Tables {
			if tr.Changed && tr.State == official.TableStateOK && tr.Kind != "asset" {
				cardsChanged = true
				break
			}
		}
		if cardsChanged {
			cr, cerr := official.Compare(database, official.CompareOptions{Version: res.Version, Logf: logf})
			if cerr != nil {
				logf("official：差異比對失敗：%v（官方資料已匯入）", cerr)
			} else {
				logf("official：差異比對 run %d：error %d／info %d",
					cr.RunID, cr.Errors, cr.Infos)
			}
		}
	}
	stage.Ms = time.Since(start).Milliseconds()
	sum.Stages = append(sum.Stages, stage)

	// 地板劇情腳本線（floorScriptsNewUrl）：與 gameAsset 表線獨立，金鑰未設定時 skip。
	fstart := time.Now()
	fstage := Stage{Name: "floor_scripts"}
	switch {
	case opts.SkipOfficial:
		fstage.Skipped = true
		logf("refresh floor_scripts：跳過（skip-official）")
	case ver == "" || vk == "":
		fstage.Skipped = true
		logf("refresh floor_scripts：跳過（未設定官方資料版本）")
	case sourceMode:
		fstage.Skipped = true
		logf("refresh floor_scripts：跳過（Source 模式不抓地板線）")
	case floorKeyUnset(opts, database):
		fstage.Skipped = true
		logf("refresh floor_scripts：跳過（未設定地板索引金鑰）")
	default:
		rows, ferr := syncFloorScripts(ctx, database, opts, ver, vk, logf)
		fstage.Rows = rows
		if ferr != nil {
			fstage.Err = ferr.Error()
			if firstErr == nil {
				firstErr = fmt.Errorf("floor_scripts: %w", ferr)
			}
		}
	}
	fstage.Ms = time.Since(fstart).Milliseconds()
	sum.Stages = append(sum.Stages, fstage)

	sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	sum.OK = firstErr == nil
	return sum, firstErr
}

// RunPreview 執行一次波次預覽專項掃描：只重抓官方 v2/floor/preview 並比對內容
// （不碰 wiki、gameAsset、隊伍技或論壇）。官方偶爾會在版本號不變時臨時調整關卡
// （例如把兩波敵技對調），熱修檔案不會變，只有重抓預覽才看得到；cron 每日多次
// 熱抽本模式，讓調整在數小時內被偵測、寫入 floor_preview_changes 並告警。
// 與其他 refresh 模式共用防重入鎖；未設定官方版本／帳號或沒有樓層索引時
// 為 Skipped（不算錯誤、不告警）。
func RunPreview(ctx context.Context, opts Options) (Summary, error) {
	var sum Summary
	sum.StartedAt = time.Now().UTC().Format(time.RFC3339)
	logf := func(format string, args ...any) {
		if opts.Logf != nil {
			opts.Logf(format, args...)
		}
	}
	if strings.TrimSpace(opts.DBPath) == "" {
		return sum, fmt.Errorf("refresh: 缺少 DBPath")
	}
	lockPath := opts.LockPath
	if lockPath == "" {
		lockPath = opts.DBPath + ".refresh.lock"
	}
	release, err := AcquireLock(lockPath)
	if err != nil {
		return sum, err
	}
	defer release()

	database, err := db.Open(opts.DBPath)
	if err != nil {
		return sum, fmt.Errorf("refresh: 開啟資料庫: %w", err)
	}
	defer database.Close()

	start := time.Now()
	stage := Stage{Name: "floor_preview"}
	var firstErr error
	ver, vk := officialStageVersion(opts, database)
	switch {
	case opts.SkipOfficial:
		stage.Skipped = true
		logf("refresh floor_preview：跳過（skip-official）")
	case official.ConfiguredSource(opts.Official.Source) != "":
		stage.Skipped = true
		logf("refresh floor_preview：跳過（Source 模式不抓波次線）")
	case ver == "" || vk == "":
		stage.Skipped = true
		logf("refresh floor_preview：跳過（未設定官方資料版本）")
	default:
		if gerr := official.GameAPIConfiguredWith(database); gerr != nil {
			stage.Skipped = true
			logf("refresh floor_preview：跳過（%v）", gerr)
			break
		}
		if len(official.FloorStateFromDB(database).Floors) == 0 {
			stage.Skipped = true
			logf("refresh floor_preview：跳過（沒有樓層索引）")
			break
		}
		rows, perr := syncFloorPreview(ctx, database, opts, ver, vk, logf)
		stage.Rows = rows
		if perr != nil {
			stage.Err = perr.Error()
			firstErr = fmt.Errorf("floor_preview: %w", perr)
		}
	}
	stage.Ms = time.Since(start).Milliseconds()
	sum.Stages = append(sum.Stages, stage)
	sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	sum.OK = firstErr == nil
	return sum, firstErr
}

// RunEvents 執行一次「活動樓層快掃」：只抓 missionEvent 佈告任務發現的進行中
// 活動樓層（十餘關、數秒），不碰 floorIndex 全量。TOS 活動關卡常在 22:00／
// 00:00（SGT）開放，cron 在整點起每 5 分鐘快掃一小時，讓新開活動關在幾分鐘內
// 就有波次資料（與調整偵測基線）；全量掃描（10:30／16:30／22:30）照常比對
// 全索引。與其他 refresh 模式共用防重入鎖；未設定官方版本／帳號或目前沒有
// 進行中活動樓層時為 Skipped（不算錯誤、不告警）。
func RunEvents(ctx context.Context, opts Options) (Summary, error) {
	var sum Summary
	sum.StartedAt = time.Now().UTC().Format(time.RFC3339)
	logf := func(format string, args ...any) {
		if opts.Logf != nil {
			opts.Logf(format, args...)
		}
	}
	if strings.TrimSpace(opts.DBPath) == "" {
		return sum, fmt.Errorf("refresh: 缺少 DBPath")
	}
	lockPath := opts.LockPath
	if lockPath == "" {
		lockPath = opts.DBPath + ".refresh.lock"
	}
	release, err := AcquireLock(lockPath)
	if err != nil {
		return sum, err
	}
	defer release()

	database, err := db.Open(opts.DBPath)
	if err != nil {
		return sum, fmt.Errorf("refresh: 開啟資料庫: %w", err)
	}
	defer database.Close()

	start := time.Now()
	stage := Stage{Name: "events"}
	var firstErr error
	ver, vk := officialStageVersion(opts, database)
	switch {
	case opts.SkipOfficial:
		stage.Skipped = true
		logf("refresh events：跳過（skip-official）")
	case official.ConfiguredSource(opts.Official.Source) != "":
		stage.Skipped = true
		logf("refresh events：跳過（Source 模式不抓波次線）")
	case ver == "" || vk == "":
		stage.Skipped = true
		logf("refresh events：跳過（未設定官方資料版本）")
	default:
		if gerr := official.GameAPIConfiguredWith(database); gerr != nil {
			stage.Skipped = true
			logf("refresh events：跳過（%v）", gerr)
			break
		}
		rows, eerr := syncEventFloors(ctx, database, opts, ver, vk, logf)
		stage.Rows = rows
		if eerr != nil {
			stage.Err = eerr.Error()
			firstErr = fmt.Errorf("events: %w", eerr)
		}
	}
	stage.Ms = time.Since(start).Milliseconds()
	sum.Stages = append(sum.Stages, stage)
	sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	sum.OK = firstErr == nil
	return sum, firstErr
}

// syncEventFloors 只抓 missionEvent 發現的進行中活動樓層：loginConfigs（取
// apiUrl）→ 以 Extra 帶入全部活動樓層（Titles 供調整紀錄標註關卡名）逐關抓
// v2/floor/preview → 匯入。非全索引模式：只寫資料列與調整紀錄，不動
// pending／invalid 基線（那些語義綁 floorIndex）。沒有活動樓層時直接略過。
func syncEventFloors(ctx context.Context, database *db.DB, opts Options, ver, vk string, logf func(string, ...any)) (int64, error) {
	o := opts.Official
	if o.Delay == 0 {
		o.Delay = opts.Delay
	}
	events, err := official.MissionEventFloors(database, time.Now())
	if err != nil {
		return 0, fmt.Errorf("讀取 missionEvent: %w", err)
	}
	if len(events) == 0 {
		logf("official events：沒有進行中的佈告任務樓層，略過")
		return 0, nil
	}
	client := official.NewClient(o)
	lc, err := client.FetchLoginConfigs(ctx, ver, vk)
	if err != nil {
		return 0, err
	}
	if lc.ID != "" && lc.ID != ver {
		return 0, fmt.Errorf("%w：遠端 %q、設定 %q（活動快掃沿用同一版本）", official.ErrVersionMismatch, lc.ID, ver)
	}
	if strings.TrimSpace(lc.APIURL) == "" {
		return 0, fmt.Errorf("loginConfigs 缺少 apiUrl")
	}
	extra := make(map[int]string, len(events))
	titles := make(map[int]string, len(events))
	for _, ev := range events {
		extra[ev.FloorID] = ev.Title
		if ev.Title != "" {
			titles[ev.FloorID] = ev.Title
		}
	}
	logf("official events：活動樓層 %d 關（%s）", len(events), formatExtraFloors(extra))
	cfg, cerr := official.LoadGameAPIConfigWith(database)
	if cerr != nil {
		return 0, cerr
	}
	pres, err := official.FetchFloorPreviews(ctx, official.FloorPreviewOptions{
		Client:     o.Client,
		APIURL:     lc.APIURL,
		Version:    ver,
		VersionKey: vk,
		GameConfig: cfg,
		Extra:      extra,
		Titles:     titles,
		Delay:      o.Delay,
		Logf:       logf,
	})
	if err != nil {
		return 0, err
	}
	pres.Version = ver
	n, err := official.ImportFloorPreviews(ctx, database, pres, logf)
	if err != nil {
		return 0, err
	}
	if len(pres.Previews) == 0 && pres.Failed > 0 {
		return 0, fmt.Errorf("%d 個活動樓層全部抓取失敗", pres.Failed)
	}
	return int64(n), nil
}

// newForumClient 供 RunForumHot 建立巴哈 client（測試替換成指向 httptest 的 client）。
var newForumClient = forum.NewClient

// RunForumHot 執行一次高頻的「彙整串」回文快掃：只掃看板最新列表（2 頁）中
// 標題含「彙整」的討論串，列表回覆數比已收錄多（或尚未收錄）的才抓；已收錄者
// 只補抓尾端頁面。每趟 2 個列表請求＋有變化的串各約 2 個請求，數秒完成。
// TOS 活動關常在 22:00／00:00 開放，通關隊長彙整串的回文在開關後幾分鐘內開始
// 湧入；cron 整日每 5 分鐘跑一趟，讓 tos_forum_search／tos_forum_get 幾乎即時
// 看到新回文（原本只隨每日 04:30 完整刷新更新）。與其他 refresh 模式共用
// 防重入鎖；不寫 refresh_ok_at／wiki_delta_at（只有實際刷新到串時才更新
// meta.forum_last_crawl_at）。
func RunForumHot(ctx context.Context, opts Options) (Summary, error) {
	var sum Summary
	sum.StartedAt = time.Now().UTC().Format(time.RFC3339)
	logf := func(format string, args ...any) {
		if opts.Logf != nil {
			opts.Logf(format, args...)
		}
	}
	if strings.TrimSpace(opts.DBPath) == "" {
		return sum, fmt.Errorf("refresh: 缺少 DBPath")
	}
	lockPath := opts.LockPath
	if lockPath == "" {
		lockPath = opts.DBPath + ".refresh.lock"
	}
	release, err := AcquireLock(lockPath)
	if err != nil {
		return sum, err
	}
	defer release()

	database, err := db.Open(opts.DBPath)
	if err != nil {
		return sum, fmt.Errorf("refresh: 開啟資料庫: %w", err)
	}
	defer database.Close()

	start := time.Now()
	stage := Stage{Name: "forum_hot"}
	var firstErr error
	client := newForumClient()
	if opts.Delay > 0 {
		client.MinInterval = opts.Delay
	}
	im := &forum.Importer{DB: database, Client: client}
	res, herr := im.RefreshHot(ctx, forum.HotOptions{
		Progress: func(msg string) { logf("forum_hot：%s", msg) },
	})
	if res != nil {
		stage.Rows = int64(res.NewReplies)
		logf("forum_hot：列表 %d 串、彙整串 %d 串；刷新 %d（新收 %d）、略過 %d、新回文 %d 則、失敗 %d",
			res.ListingRefs, res.Candidates, res.Refreshed, res.NewThreads, res.Skipped, res.NewReplies, res.Failed)
		// 最新列表解析 0 筆（HTTP 200 維護頁／反爬挑戰頁等）不能當成成功，
		// 否則 cron 不告警、高頻回文快掃會靜默停擺；與 RunWeekly 的 0 筆守衛一致。
		if res.ListingRefs == 0 {
			stage.Err = "列表解析 0 筆，版面可能已變更"
			firstErr = fmt.Errorf("forum_hot: %s", stage.Err)
		}
		if res.Failed > 0 {
			logf("forum_hot：%d 串失敗（例：%s）", res.Failed, firstError(res.Errors))
			if res.Refreshed == 0 && res.Skipped == 0 {
				// 有候選串卻全部失敗（版面改版、連續 5xx 等）：回錯讓 cron 告警。
				stage.Err = fmt.Sprintf("%d 串全部抓取失敗（例：%s）", res.Failed, firstError(res.Errors))
				firstErr = fmt.Errorf("forum_hot: %s", stage.Err)
			}
		}
		// 新回文可能帶來新的社群時光牌簡稱：即使本批中途限流／取消（herr != nil），
		// 已入庫的回文仍要重建 timecard_nicknames（幂等、只讀本機語料、數毫秒）。
		// 重建用獨立 context，避免原 ctx 已取消時連重建也失敗。
		lctx, lcancel := context.WithTimeout(context.Background(), 30*time.Second)
		lres, lerr := RefreshTimeCardNicknamesContext(lctx, database)
		lcancel()
		if lerr != nil {
			logf("forum_hot：時光牌簡稱學習失敗：%v", lerr)
			if firstErr == nil {
				stage.Err = "時光牌簡稱學習: " + lerr.Error()
				firstErr = fmt.Errorf("forum_hot: 時光牌簡稱學習: %w", lerr)
			}
		} else if res.NewReplies > 0 || herr != nil {
			// 有新回文或本批有錯誤（部分刷新）才記日誌，避免每 5 分鐘洗版。
			logf("forum_hot：時光牌簡稱：回文語料 %d 則、學到 %d 個簡稱", lres.Replies, lres.Learned)
		}
	}
	if herr != nil {
		logf("forum_hot：%v", herr)
		if firstErr == nil {
			stage.Err = herr.Error()
			firstErr = fmt.Errorf("forum_hot: %w", herr)
		}
	}
	stage.Ms = time.Since(start).Milliseconds()
	sum.Stages = append(sum.Stages, stage)
	sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	sum.OK = firstErr == nil
	return sum, firstErr
}

// newExtremeClient 供 RunExtremeHot 建立巴哈／Google 試算表 client（測試替換用）。
var newExtremeClient = extreme.NewClient

// RunExtremeHot 執行一次極限通關彙整快掃：從 forum_threads 已收錄的「通關隊長彙整」串中
// 挑出活躍且需要重抓的（新開串尚未匯入、論壇有新回文晚於上次 extreme 匯入、
// 上次匯入失敗或 no_stage 待重試、或超過 24 小時未刷新），重抓第一樓連結的
// Google 試算表並重建 extreme_threads／extreme_tabs／extreme_teams／extreme_card_stats。
// 沒有候選串時只查資料庫、不發任何網路請求。與其他 refresh 模式共用防重入鎖。
func RunExtremeHot(ctx context.Context, opts Options) (Summary, error) {
	var sum Summary
	sum.StartedAt = time.Now().UTC().Format(time.RFC3339)
	logf := func(format string, args ...any) {
		if opts.Logf != nil {
			opts.Logf(format, args...)
		}
	}
	if strings.TrimSpace(opts.DBPath) == "" {
		return sum, fmt.Errorf("refresh: 缺少 DBPath")
	}
	lockPath := opts.LockPath
	if lockPath == "" {
		lockPath = opts.DBPath + ".refresh.lock"
	}
	release, err := AcquireLock(lockPath)
	if err != nil {
		return sum, err
	}
	defer release()

	database, err := db.Open(opts.DBPath)
	if err != nil {
		return sum, fmt.Errorf("refresh: 開啟資料庫: %w", err)
	}
	defer database.Close()

	start := time.Now()
	stage := Stage{Name: "extreme_hot"}
	links, err := database.ExtremeForumLinks()
	if err != nil {
		stage.Err = err.Error()
		sum.Stages = append(sum.Stages, stage)
		sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return sum, fmt.Errorf("extreme_hot: %w", err)
	}
	// priorFailed 記錄本輪之前就已失敗／未完成的串（extreme_threads 留有 error
	// 或非 ok 狀態）。重試仍失敗時不重複回錯告警，避免壞串每 15 分鐘洗版；
	// 同一輪裡只要有「新」候選串失敗就照常告警。
	priorFailed := make(map[int64]bool, len(links))
	for _, l := range links {
		if l.Extreme != nil && (l.Extreme.Error != "" || l.Extreme.Status != "ok") {
			priorFailed[l.ThreadID] = true
		}
	}
	ids := extreme.SelectHotThreads(links, extreme.HotSelection{})
	if len(ids) == 0 {
		stage.Ms = time.Since(start).Milliseconds()
		logf("extreme_hot：彙整串 %d 篇，本輪沒有需要刷新的串（無網路請求）", len(links))
		sum.Stages = append(sum.Stages, stage)
		sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		sum.OK = true
		return sum, nil
	}
	logf("extreme_hot：本輪刷新 %d 串：%v", len(ids), ids)
	client := newExtremeClient()
	if opts.Delay > 0 {
		client.MinInterval = opts.Delay
	}
	im := &extreme.Importer{DB: database, Client: client}
	res, ierr := im.ImportThreads(ctx, ids)
	if ierr != nil {
		stage.Err = ierr.Error()
		stage.Ms = time.Since(start).Milliseconds()
		sum.Stages = append(sum.Stages, stage)
		sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return sum, fmt.Errorf("extreme_hot: %w", ierr)
	}
	stage.Rows = int64(res.Teams)
	logf("extreme_hot：討論串 %d、試算表 %d、分頁 %d、隊伍 %d、統計 %d、未對位 %d、錯誤 %d",
		res.Threads, res.Sheets, res.Tabs, res.Teams, res.Stats, res.Unresolved, len(res.Errors))
	for i, msg := range res.Errors {
		if i >= 5 {
			break
		}
		logf("extreme_hot：錯誤：%s", msg)
	}
	var firstErr error
	// 整輪沒有任何分頁成功匯入（討論串頁或試算表全部失敗；含 htmlview 成功但
	// 所有分頁 CSV 都失敗的情況——此時 Sheets>0、Tabs=0）才算失敗。
	failed := len(res.Errors) > 0 && (res.Sheets == 0 || res.Tabs == 0)
	if failed {
		stage.Err = fmt.Sprintf("全部失敗（%d 個錯誤，例：%s）", len(res.Errors), firstError(res.Errors))
		newFailure := false
		for _, id := range ids {
			if !priorFailed[id] {
				newFailure = true
				break
			}
		}
		if newFailure {
			// 有新的候選串失敗：回錯讓 cron 告警，下一輪會重試。
			firstErr = fmt.Errorf("extreme_hot: %s", stage.Err)
		} else {
			// 全部都是先前已失敗過的串重試仍失敗：只記日誌與 stage.Err，不重複告警。
			logf("extreme_hot：先前已失敗的串重試仍失敗（不重複告警）：%s", stage.Err)
			stage.Err += "（先前已告警，重試中）"
		}
	}
	stage.Ms = time.Since(start).Milliseconds()
	sum.Stages = append(sum.Stages, stage)
	sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	sum.OK = firstErr == nil && stage.Err == ""
	return sum, firstErr
}

// deltaOverlap 是 RunDelta 回溯上次成功點的寬裕量：吸收維基
// recentchanges 的複寫延遲與排程抖動；重複處理變更頁是幂等的。
const deltaOverlap = 6 * time.Hour

// runDeltaMetaKey 記錄 RunDelta 最近一次成功時間（與 refresh_ok_at 分開，
// 避免高頻增量掩蓋「完整刷新」的新鮮度判定）。
const runDeltaMetaKey = "wiki_delta_at"

// RunDelta 執行高頻維基增量（卡片／技能／敵技／關卡）：起點為上次成功的
// wiki_delta_at 往前 deltaOverlap，從未成功或間隔過久則回退 Days 天窗。
// 敵技只 upsert 變更頁（不做全量刷新，全量由 RunWeekly 保底）；不寫
// meta.refresh_ok_at，成功時只更新 meta.wiki_delta_at。與 RunWeekly 共用
// 防重入鎖，鎖被占用時回傳含「已在執行中」的錯誤，供排程器視為略過。
func RunDelta(ctx context.Context, opts Options) (Summary, error) {
	var sum Summary
	sum.StartedAt = time.Now().UTC().Format(time.RFC3339)
	logf := func(format string, args ...any) {
		if opts.Logf != nil {
			opts.Logf(format, args...)
		}
	}
	if strings.TrimSpace(opts.DBPath) == "" {
		return sum, fmt.Errorf("refresh: 缺少 DBPath")
	}
	lockPath := opts.LockPath
	if lockPath == "" {
		lockPath = opts.DBPath + ".refresh.lock"
	}
	release, err := AcquireLock(lockPath)
	if err != nil {
		return sum, err
	}
	defer release()

	database, err := db.Open(opts.DBPath)
	if err != nil {
		return sum, fmt.Errorf("refresh: 開啟資料庫: %w", err)
	}
	defer database.Close()

	var last time.Time
	if v, ok, _ := database.GetMeta(runDeltaMetaKey); ok && v != "" {
		if t, perr := time.Parse(time.RFC3339, v); perr == nil {
			last = t
		}
	}
	since := deltaSince(last, time.Now(), opts.Days, deltaOverlap)
	logf("refresh wiki_delta：起點 %s", since.Format(time.RFC3339))

	start := time.Now()
	res, err := scraper.New(database, scraper.Options{
		Days:               opts.Days,
		Since:              since,
		EnemiesIncremental: true,
		SkipScrapeMeta:     true, // 別讓圖卡資料版本（DataVersion／頁尾）每 2 小時失效
		Delay:              opts.Delay,
		Logf:               logf,
	}).RunIncremental(ctx)
	stage := Stage{Name: "wiki_delta", Rows: int64(res.Cards + res.Skills + res.Enemies + res.Stages), Ms: time.Since(start).Milliseconds()}
	if err != nil {
		stage.Err = err.Error()
		sum.Stages = append(sum.Stages, stage)
		sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return sum, fmt.Errorf("wiki_delta: %w", err)
	}
	if merr := database.SetMeta(runDeltaMetaKey, time.Now().UTC().Format(time.RFC3339)); merr != nil {
		stage.Err = "meta: 寫入 " + runDeltaMetaKey + ": " + merr.Error()
		sum.Stages = append(sum.Stages, stage)
		sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return sum, fmt.Errorf("wiki_delta: %s", stage.Err)
	}
	sum.Stages = append(sum.Stages, stage)
	sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	sum.OK = true
	logf("refresh wiki_delta：%d 列，%d ms", stage.Rows, stage.Ms)
	return sum, nil
}

// deltaSince 計算增量起點：last 往前 overlap，但不早於 now-days 天、
// 也不晚於 now；last 為零值（從未成功）時用 now-days 天窗。
func deltaSince(last, now time.Time, days int, overlap time.Duration) time.Time {
	if days <= 0 {
		days = 8
	}
	floor := now.AddDate(0, 0, -days)
	if last.IsZero() {
		return floor
	}
	since := last.Add(-overlap)
	if since.Before(floor) {
		return floor
	}
	if since.After(now) {
		return now
	}
	return since
}
