// refresh 子命令（資料刷新）與 cron 子命令（長駐排程器）。
// 契約見 docs/tos-ai-mcp/integration-spec.md §6：
//   - `tos-tool refresh weekly`：完整刷新——維基增量 → 官方 gameAsset → 隊伍技 →
//     論壇；flags 依 §6；寫入 meta.refresh_ok_at；
//   - `tos-tool refresh delta`：高頻維基增量（卡片／技能／敵技／關卡），起點為
//     meta.wiki_delta_at 往前 6 小時（重疊吸收複寫延遲），敵技不做全量刷新；
//     只更新 meta.wiki_delta_at，不寫 refresh_ok_at；
//   - `tos-tool refresh preview`：波次預覽專項掃描（只重抓官方 v2/floor/preview
//     並比對內容差異，偵測版本號不變時的官方關卡調整）；
//   - `tos-tool refresh events`：活動樓層快掃（只抓 missionEvent 佈告任務發現的
//     進行中活動樓層，十餘關、數秒；新開活動關幾分鐘內入庫）；
//   - `tos-tool refresh forum-hot`：彙整串快掃（只掃看板最新列表中的「通關隊長
//     彙整」討論串，列表回覆數有增加的才以增量只補抓尾端頁面；數秒；快掃後
//     冪等重建社群時光牌簡稱 timecard_nicknames）；
//   - `tos-tool refresh nicknames`：只讀既有 forum_replies 語料重建社群時光牌
//     簡稱（timecard_nicknames；不發網路請求、數毫秒；完整刷新與論壇快掃也會
//     自動執行）；
//   - `tos-tool refresh extreme-hot`：極限通關彙整快掃（從已收錄的彙整串挑出
//     新開串／有新回文／上次失敗或未對位／超過 24 小時未刷新的，重抓第一樓
//     連結的 Google 試算表重建 extreme_*；無候選串時不發網路請求）；
//   - `tos-tool refresh news`：官方網站消息同步（official_news），以官網
//     WordPress.com 公開 API 做 modified_after 增量（每次 1 個請求）；第一次／
//     DB 為空整頁全量下載（約 34 頁、3,400 篇），之後每 7 天自動 diff 全量對帳
//     （只列 ID＋modified，只重抓新增／修改的文章）；
//   - `tos-tool cron`：robfig/cron v3 長駐排程——每日 04:30 完整刷新、每 2 小時
//     維基增量、每日 00:05＋05:15 官方 gameAsset 增量（遊戲 00:00 SGT 換日／
//     熱更新，00:05 先抓一次；有變更時自動比對）、每日 10:30／16:30／22:30
//     波次預覽掃描（關卡調整偵測；有調整 → Discord webhook）、每日 22:00／
//     00:00 起每 5 分鐘活動樓層快掃（活動關常在這兩個時間開，開關後幾分鐘內就
//     有資料）、整日每 5 分鐘彙整串快掃（新開活動關的彙整回文幾分鐘內入庫）、
//     每 5 分鐘（錯開 2 分鐘）極限通關彙整快掃（新回文後重抓 Google 試算表）、
//     官方網站消息依發佈時段同步（newsSlots：週四 17:05、週五 18:05／18:35／
//     19:05、週一 09:55／11:50／12:05／13:05、平日 10:05／15:05、每日 21:05；
//     每週 25 次增量、失敗告警）、
//     每日 06:30 巴哈 canary＋官方版本檢查（失敗／改版 → Discord webhook）、
//     開機補跑（完整刷新超過 26 小時或增量超過 3 小時即立即補跑）；所有排程
//     工作經行程內 serialQueue 序列化（同時觸發時排隊依序跑、同名排隊合併，
//     不再靠分鐘錯開或撞鎖略過），檔案鎖仍擋手動 CLI／Admin Console 子行程；
//     systemd 只需 Type=simple＋Restart=always；
//   - 不入互動輸入；憑證（webhook）一律經環境變數注入。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/official"
	"github.com/Miku0139oao/tos-auto/internal/officialnews"
	"github.com/Miku0139oao/tos-auto/internal/refresh"
)

// cmdRefresh 是資料刷新的進入點（由 `tos-tool cron` 排程觸發，也可手動執行）。
// 用法：tos-tool refresh weekly [flags]｜tos-tool refresh delta [flags]。
func cmdRefresh(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("refresh")
	forumPages := fs.Int("forum-pages", 3, "論壇最新文章掃描頁數（0＝預設 3；負值＝跳過）")
	skipCards := fs.Bool("skip-cards", false, "跳過維基卡片／技能／敵技")
	skipStages := fs.Bool("skip-stages", false, "跳過維基關卡")
	skipForum := fs.Bool("skip-forum", false, "跳過論壇")
	skipTeam := fs.Bool("skip-team", false, "跳過 tos-tools 隊伍技")
	skipOfficial := fs.Bool("skip-official", false, "跳過官方 gameAsset 第二來源")
	deltaDays := fs.Int("days", 0, "delta：回溯天數上限（<=0 時用 8；起點仍以 wiki_delta_at 為準）")
	officialSource := fs.String("official-source", "", "官方資料來源（loginConfigs URL／索引 URL／快照目錄；預設用版本化 URL）")
	officialVersion := fs.String("official-version", "", "官方遊戲版本（預設 TOS_OFFICIAL_VERSION → official_config）")
	officialVersionKey := fs.String("official-version-key", "", "官方版本金鑰（預設 TOS_OFFICIAL_VERSION_KEY → official_config）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	mode := "weekly"
	if rest := fs.Args(); len(rest) > 0 {
		switch rest[0] {
		case "weekly", "delta", "official", "preview", "events", "forum-hot", "extreme-hot", "news", "nicknames":
			mode = rest[0]
		default:
			return fmt.Errorf("refresh 只支援 weekly、delta、official、preview、events、forum-hot、extreme-hot、news、nicknames（收到 %q）", rest[0])
		}
	}

	path := resolveRefreshDBPath(*dbPath)
	if path == "" {
		return fmt.Errorf("找不到資料庫路徑：請以 --db 或環境變數 TOS_DB 指定")
	}
	progress := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}

	start := time.Now()
	var sum refresh.Summary
	var err error
	if mode == "delta" {
		// 高頻增量上限 10 分鐘（單趟只有變更頁；超時視為失敗並告警）。
		// 刻意遠短於完整刷新前的空檔，避免 delta 拖過 04:30 的完整刷新排程。
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		sum, err = refresh.RunDelta(ctx, refresh.Options{
			DBPath: path,
			Days:   *deltaDays,
			Logf:   progress,
		})
	} else if mode == "official" {
		// 官方 gameAsset 更新（與 cron 00:05／05:15 同路徑；Admin Console 的
		// 「立即執行」也是呼叫這個子命令）。
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		sum, err = refresh.RunOfficial(ctx, refresh.Options{
			DBPath:       path,
			SkipOfficial: *skipOfficial,
			Official: official.Options{
				Source:     *officialSource,
				Version:    *officialVersion,
				VersionKey: *officialVersionKey,
			},
			Logf: progress,
		})
	} else if mode == "preview" {
		// 波次預覽專項掃描（與 cron 10:30／16:30／22:30 同路徑）：全量重抓約
		// 5137 關、節流 250ms，上限 90 分鐘。
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
		defer cancel()
		sum, err = refresh.RunPreview(ctx, refresh.Options{
			DBPath:       path,
			SkipOfficial: *skipOfficial,
			Official: official.Options{
				Source:     *officialSource,
				Version:    *officialVersion,
				VersionKey: *officialVersionKey,
			},
			Logf: progress,
		})
	} else if mode == "events" {
		// 活動樓層快掃（與 cron 22:00／00:00 起的每 5 分鐘排程同路徑）：只抓
		// missionEvent 發現的進行中活動樓層，十餘關、數秒，上限 10 分鐘。
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		sum, err = refresh.RunEvents(ctx, refresh.Options{
			DBPath:       path,
			SkipOfficial: *skipOfficial,
			Official: official.Options{
				Source:     *officialSource,
				Version:    *officialVersion,
				VersionKey: *officialVersionKey,
			},
			Logf: progress,
		})
	} else if mode == "forum-hot" {
		// 彙整串快掃（與 cron 整日每 5 分鐘排程同路徑）：只掃最新列表中的
		// 「通關隊長彙整」串，有新增回文的才增量補抓尾端頁面，數秒、上限 5 分鐘。
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		sum, err = refresh.RunForumHot(ctx, refresh.Options{
			DBPath: path,
			Logf:   progress,
		})
	} else if mode == "nicknames" {
		// 社群時光牌簡稱學習（與論壇快掃／完整刷新附帶執行同路徑）：只讀既有
		// forum_replies 語料重建 timecard_nicknames，不發網路請求，上限 1 分鐘。
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		sum, err = refresh.RunNicknames(ctx, refresh.Options{
			DBPath: path,
			Logf:   progress,
		})
	} else if mode == "extreme-hot" {
		// 極限通關彙整快掃（與 cron 每 5 分鐘排程同路徑）：只重抓需要刷新的
		// 彙整串之 Google 試算表（含多分頁 CSV），上限 10 分鐘。
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		sum, err = refresh.RunExtremeHot(ctx, refresh.Options{
			DBPath: path,
			Logf:   progress,
		})
	} else if mode == "news" {
		// 官方網站消息同步（與 cron 依發佈時段增量、每週 diff 全量對帳同路徑）；
		// 首次全量約 34 頁，上限 15 分鐘。
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		sum, err = refresh.RunNews(ctx, refresh.Options{
			DBPath: path,
			Logf:   progress,
		})
	} else {
		// 完整刷新上限 3 小時（含論壇節流）；逾時視為失敗並觸發告警。
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
		defer cancel()
		sum, err = refresh.RunWeekly(ctx, refresh.Options{
			DBPath:       path,
			ForumPages:   *forumPages,
			SkipCards:    *skipCards,
			SkipStages:   *skipStages,
			SkipForum:    *skipForum,
			SkipTeam:     *skipTeam,
			SkipOfficial: *skipOfficial,
			Official: official.Options{
				Source:     *officialSource,
				Version:    *officialVersion,
				VersionKey: *officialVersionKey,
			},
			Logf: progress,
		})
	}

	if *jsonOut {
		if jerr := printJSON(sum); jerr != nil {
			return jerr
		}
		return err
	}

	fmt.Printf("refresh %s：%s（耗時 %.1f 秒）\n", mode, path, time.Since(start).Seconds())
	for _, st := range sum.Stages {
		switch {
		case st.Skipped:
			fmt.Printf("  %-12s 跳過\n", st.Name)
		case st.Err != "":
			fmt.Printf("  %-12s %8d 列 %7d ms  錯誤：%s\n", st.Name, st.Rows, st.Ms, st.Err)
		default:
			fmt.Printf("  %-12s %8d 列 %7d ms\n", st.Name, st.Rows, st.Ms)
		}
	}
	if err != nil {
		fmt.Println("結果：失敗（告警詳見上方各階段錯誤）")
		return err
	}
	switch mode {
	case "delta":
		fmt.Println("結果：成功，已寫入 meta.wiki_delta_at")
	case "official":
		fmt.Println("結果：成功，已更新官方資料（official_config／official_*）")
	case "preview":
		fmt.Println("結果：成功，已更新波次預覽（official_assets／floor_preview_state；調整紀錄見 official adjustments）")
	case "events":
		fmt.Println("結果：成功，已更新活動樓層波次預覽（official_assets／floor_preview_state）")
	case "forum-hot":
		fmt.Println("結果：成功，已刷新彙整串回文（forum_threads／forum_replies）")
	case "extreme-hot":
		fmt.Println("結果：成功，已更新極限通關彙整（extreme_threads／extreme_tabs／extreme_teams／extreme_card_stats）")
	case "news":
		fmt.Println("結果：成功，已同步官方網站消息（official_news；全量對帳每 7 天自動一次）")
	case "nicknames":
		fmt.Println("結果：成功，已重建社群時光牌簡稱（timecard_nicknames）")
	default:
		fmt.Println("結果：成功，已寫入 meta.refresh_ok_at")
	}
	return nil
}

// resolveRefreshDBPath 依 --db → TOS_DB → 預設路徑決定資料庫。
// 與查詢子命令不同（不要求檔案已存在）：資料庫不存在時 refresh 會建立。
func resolveRefreshDBPath(flagPath string) string {
	if flagPath != "" {
		return flagPath
	}
	if v := os.Getenv("TOS_DB"); v != "" {
		return v
	}
	return "data/tos.db"
}

// extractAndApplyKeys 呼叫私有工具 tos-keys（APK 拆包／抽取，不隨公開 repo
// 發布）取得金鑰候選，再以官方線上端點驗證並套用（official.ApplyCandidates）。
func extractAndApplyKeys(ctx context.Context, dbPath string, logf func(string, ...any)) (*official.AutoKeysResult, error) {
	bin := strings.TrimSpace(os.Getenv(official.KeysBinEnv))
	if bin == "" {
		bin = official.DefaultKeysBin
	}
	if _, err := os.Stat(bin); err != nil {
		return nil, fmt.Errorf("找不到金鑰抽取工具 %s（可用 %s 覆寫）: %w", bin, official.KeysBinEnv, err)
	}
	tmp, err := os.CreateTemp("", "tos-keys-*.json")
	if err != nil {
		return nil, fmt.Errorf("建立候選檔: %w", err)
	}
	candPath := tmp.Name()
	tmp.Close()
	_ = os.Remove(candPath) // 由 tos-keys 以 0600 重新建立
	defer os.Remove(candPath)

	cmd := exec.CommandContext(ctx, bin, "extract", "--out", candPath)
	out, err := cmd.CombinedOutput()
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.TrimSpace(line) != "" {
			logf("cron：tos-keys：%s", line)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("tos-keys extract 失敗: %w", err)
	}
	return official.ApplyCandidates(ctx, official.ApplyCandidatesOptions{
		DBPath: dbPath, CandidatesPath: candPath, Logf: logf,
	})
}

// serialQueue 把排程觸發的刷新工作序列化在單一工作者鏈上：同一時間只跑一項，
// 忙碌時新觸發排進佇列等前一項結束，而不是像只靠檔案鎖那樣回「已在執行中」被
// 略過整輪（先前 22:00／00:00 的活動快掃和維基增量同秒觸發，撞鎖的增量被丟掉
// 兩輪、wiki 增量斷了 6 小時）。同名工作已在佇列等待時合併成一次，長時間工作
// （完整刷新、全量波次掃描）擋住時不會堆出一串重複趟次。檔案鎖仍保留，用來擋
// 手動 CLI／Admin Console 子行程等其他行程。
type serialQueue struct {
	mu      sync.Mutex
	queue   []serialTask
	queued  map[string]bool
	running bool
	logf    func(string, ...any)
}

type serialTask struct {
	name string
	run  func()
}

// submit 排入一項工作：閒置時立刻另起 goroutine 執行，忙碌時排到佇列尾端。
// 不阻塞呼叫端（robfig/cron 的觸發 goroutine 立即返回）。
func (q *serialQueue) submit(name string, run func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.running {
		if q.queued[name] {
			if q.logf != nil {
				q.logf("cron：%s 已在佇列等待，本次觸發合併", name)
			}
			return
		}
		if q.queued == nil {
			q.queued = make(map[string]bool)
		}
		q.queued[name] = true
		q.queue = append(q.queue, serialTask{name: name, run: run})
		if q.logf != nil {
			q.logf("cron：%s 排隊等待前一項工作結束（佇列 %d 項）", name, len(q.queue))
		}
		return
	}
	q.running = true
	go q.runNext(serialTask{name: name, run: run})
}

// runNext 執行一項工作，結束後接著跑佇列裡的下一項；佇列清空後才放掉 running，
// 期間新觸發的都會排進佇列。
func (q *serialQueue) runNext(t serialTask) {
	t.run()
	q.mu.Lock()
	if len(q.queue) > 0 {
		next := q.queue[0]
		q.queue = q.queue[1:]
		delete(q.queued, next.name)
		q.mu.Unlock()
		go q.runNext(next)
		return
	}
	q.running = false
	q.mu.Unlock()
}

// cmdCron 是長駐排程器（integration-spec §6 v0.3.1）。
// 時區跟隨系統；systemd unit 可用 Environment=TZ=Asia/Taipei 指定。
func cmdCron(args []string) error {
	fs, dbPath, _ := newFlagSet("cron")
	skipOfficial := fs.Bool("skip-official", false, "全域關閉每日官方 gameAsset 更新")
	officialSource := fs.String("official-source", "", "官方資料來源（loginConfigs URL／索引 URL／快照目錄）")
	officialVersion := fs.String("official-version", "", "官方遊戲版本（預設 TOS_OFFICIAL_VERSION → official_config）")
	officialVersionKey := fs.String("official-version-key", "", "官方版本金鑰（預設 TOS_OFFICIAL_VERSION_KEY → official_config）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	path := resolveRefreshDBPath(*dbPath)

	logf := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, time.Now().Format("2006-01-02 15:04:05 ")+format+"\n", args...)
	}
	webhook := strings.TrimSpace(os.Getenv("TOS_DISCORD_WEBHOOK"))
	if webhook == "" {
		logf("cron：未設定 TOS_DISCORD_WEBHOOK，告警只寫入日誌")
	}
	alert := func(msg string) {
		logf("cron：告警：%s", msg)
		sendDiscord(webhook, msg, logf)
	}

	// 排程工作全部經 serialQueue 序列化：同時觸發（如 22:00 的活動快掃與維基
	// 增量）時排隊依序執行，不再因撞鎖被丟掉整輪。
	q := &serialQueue{logf: logf}

	// runWeekly 是完整刷新；allowRetry 只給排程／開機補跑用——鎖被外部行程
	// （手動 CLI／Admin Console）佔用時延後 20 分鐘重試一次，避免整天靜默跳過。
	var runWeekly func(trigger string, allowRetry bool)
	runWeekly = func(trigger string, allowRetry bool) {
		logf("cron：開始完整刷新（%s）", trigger)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
		defer cancel()
		sum, err := refresh.RunWeekly(ctx, refresh.Options{
			DBPath:       path,
			SkipOfficial: *skipOfficial,
			Official: official.Options{
				Source:     *officialSource,
				Version:    *officialVersion,
				VersionKey: *officialVersionKey,
			},
			Logf: logf,
		})
		if err != nil {
			// 同行程的工作已由 serialQueue 排隊，不會撞鎖；這裡只可能是外部行程。
			if strings.Contains(err.Error(), "已在執行中") {
				logf("cron：略過本輪完整刷新（%v）", err)
				if allowRetry {
					logf("cron：20 分鐘後重試完整刷新")
					time.AfterFunc(20*time.Minute, func() {
						q.submit("weekly", func() { runWeekly(trigger+" 重試", false) })
					})
				}
				return
			}
			alert("tos-ai 完整刷新失敗（" + trigger + "）：" + err.Error())
			return
		}
		ok := 0
		for _, st := range sum.Stages {
			if !st.Skipped {
				ok++
			}
		}
		logf("cron：完整刷新完成（%d 階段，OK=%v）", ok, sum.OK)
		// 完整刷新含波次線；關卡調整的告警統一在這裡回報。
		reportPreviewAdjustments(path, trigger, alert, logf)
	}
	runDelta := func(trigger string) {
		logf("cron：開始維基增量（%s）", trigger)
		// 10 分鐘上限：單趟只有變更頁（正常數秒），且必須在 04:30 完整刷新前排空。
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		sum, err := refresh.RunDelta(ctx, refresh.Options{DBPath: path, Logf: logf})
		if err != nil {
			// 鎖被外部行程（手動 CLI／Admin Console）占用不是故障，只記日誌。
			if strings.Contains(err.Error(), "已在執行中") {
				logf("cron：略過本輪維基增量（%v）", err)
				return
			}
			alert("tos-ai 維基增量失敗（" + trigger + "）：" + err.Error())
			return
		}
		logf("cron：維基增量完成（OK=%v）", sum.OK)
	}
	// checkVersion 探測公開商店頁的最新版本並與設定版本比對：商店較新就告警並
	// 自動從新 APK 抽取金鑰（TOS_OFFICIAL_KEYS_AUTO=0 可停用）、套用後立即執行
	// 官方資料更新；商店頁抓不到不算故障（不告警）。
	// runOfficial 先宣告（下方才賦值）：checkVersion 在排程觸發時才執行，
	// 屆時已賦值。
	var runOfficial func(trigger string, allowRetry bool)
	checkVersion := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		vres, err := official.ProbeLatestVersion(ctx, nil)
		cancel()
		if err != nil {
			logf("cron：版本檢查失敗：%v（不影響資料線）", err)
			return
		}
		var stored official.VersionRecord
		// 需要寫入 latest_version／version_check_at 給 `official status` 顯示，
		// 因此用可寫的 db.Open（與 recordCanaryMeta 同法），不用唯讀的 OpenQuery。
		if d, derr := db.Open(path); derr == nil {
			if v, ok := getStoredVersion(d, path); ok {
				stored = v
			}
			if serr := d.SetOfficialConfig(official.LatestVersionConfig, vres.Latest); serr != nil {
				logf("cron：寫入 %s 失敗：%v", official.LatestVersionConfig, serr)
			}
			if serr := d.SetOfficialConfig(official.VersionCheckedAtConfig, vres.CheckedAt.Format(time.RFC3339)); serr != nil {
				logf("cron：寫入 %s 失敗：%v", official.VersionCheckedAtConfig, serr)
			}
			d.Close()
		}
		configured, _, _ := official.ResolveVersion("", "", stored, false)
		switch {
		case configured == "":
			logf("cron：版本檢查：商店最新 %s（未設定官方版本，略過比對）", vres.Latest)
		case official.CompareVersions(vres.Latest, configured) > 0:
			alert("神魔官方已更新：商店最新 " + vres.Latest + "、目前設定 " + configured + "。開始自動從新 APK 抽取金鑰。")
			if strings.TrimSpace(os.Getenv(official.KeysAutoEnv)) == "0" {
				alert("金鑰自動抽取已停用（" + official.KeysAutoEnv + "=0）；舊版設定檔下架後官方資料線會中斷，請以 tos-keys extract 抽候選、再執行 tos-tool official keys apply --candidates <file> 或人工更新金鑰。")
				return
			}
			kctx, kcancel := context.WithTimeout(context.Background(), 25*time.Minute)
			res, kerr := extractAndApplyKeys(kctx, path, logf)
			kcancel()
			if kerr != nil {
				alert("金鑰自動抽取失敗：" + kerr.Error() +
					"。舊版設定檔下架後官方資料線（gameAsset／地板／波次）會中斷；請人工處理（tos-keys extract --out c.json；tos-tool official keys apply --candidates c.json）。")
				return
			}
			switch {
			case res.UpToDate:
				logf("cron：APK 尚未更新（APK 版本 %s ≤ 設定 %s；官方下載點可能尚未換檔），下輪再試", res.Version, res.PreviousVersion)
			case res.Applied:
				msg := "金鑰已自動套用：版本 " + res.Version + "（versionKey／assetKey 已驗證"
				if res.FloorKeySet {
					msg += "、floorKey 已驗證"
				}
				if res.GameKeysSet {
					msg += "、遊戲 API 金鑰已驗證"
				} else if res.GameDeferred {
					msg += "、遊戲 API 金鑰待伺服器接受新版本"
				}
				msg += "）。立即執行官方資料更新。"
				alert(msg)
				if len(res.Warnings) > 0 {
					logf("cron：金鑰警告：%s", strings.Join(res.Warnings, "；"))
				}
				// runCanary 本身已在 serialQueue 的工作者內，這裡直接同步呼叫
				// （排隊結果一樣是接在 canary 之後，直接跑少一次轉手）。
				runOfficial("金鑰自動更新", true)
			default:
				alert("金鑰驗證完成但未套用（APK 版本 " + res.Version + "）；請檢查 cron 日誌。")
			}
		default:
			logf("cron：版本檢查 OK（設定 %s、商店最新 %s）", configured, vres.Latest)
		}
	}
	runCanary := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		res, err := refresh.Canary(ctx)
		if err != nil {
			recordCanaryMeta(path, "canary_fail_at")
			alert("tos-ai 巴哈 canary 失敗：" + err.Error())
		} else {
			recordCanaryMeta(path, "canary_ok_at")
			logf("cron：canary OK（%d 筆，%d ms）", res.Refs, res.Ms)
		}
		checkVersion()
	}
	// runOfficial 是官方 gameAsset 更新；allowRetry 只給排程用——外部行程
	// （手動 CLI／Admin Console）占鎖時延後 20 分鐘重試一次，避免專門對準
	// 遊戲 00:00 SGT 換日的時段被靜默跳過。來自排程的呼叫都經過 serialQueue，
	// 與 delta／events 同時觸發時也會排隊而不是撞鎖。
	runOfficial = func(trigger string, allowRetry bool) {
		logf("cron：開始官方 gameAsset 更新（%s）", trigger)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		sum, err := refresh.RunOfficial(ctx, refresh.Options{
			DBPath:       path,
			SkipOfficial: *skipOfficial,
			Official: official.Options{
				Source:     *officialSource,
				Version:    *officialVersion,
				VersionKey: *officialVersionKey,
			},
			Logf: logf,
		})
		if err != nil {
			if strings.Contains(err.Error(), "已在執行中") {
				logf("cron：略過本輪官方更新（%v）", err)
				if allowRetry {
					logf("cron：20 分鐘後重試官方更新")
					time.AfterFunc(20*time.Minute, func() {
						q.submit("official", func() { runOfficial(trigger+" 重試", false) })
					})
				}
				return
			}
			alert("tos-ai 官方資料更新失敗（" + trigger + "）：" + err.Error())
			return
		}
		logf("cron：官方資料更新完成（OK=%v）", sum.OK)
	}

	// runPreview 是波次預覽專項掃描：官方偶爾在版本號不變時臨時調整關卡
	// （例如公告後把兩波敵技對調），完整刷新的波次線一天只跑一次、偵測太慢，
	// 排程加抽 10:30／16:30／22:30 三趟；偵測結果寫入 floor_preview_changes，
	// 由 reportPreviewAdjustments 統一回報。
	runPreview := func(trigger string) {
		logf("cron：開始波次預覽掃描（%s）", trigger)
		// 全量重抓約 5137 關、節流 250ms；90 分鐘上限留足失敗重試與慢關。
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
		defer cancel()
		sum, err := refresh.RunPreview(ctx, refresh.Options{
			DBPath:       path,
			SkipOfficial: *skipOfficial,
			Official: official.Options{
				Source:     *officialSource,
				Version:    *officialVersion,
				VersionKey: *officialVersionKey,
			},
			Logf: logf,
		})
		if err != nil {
			if strings.Contains(err.Error(), "已在執行中") {
				logf("cron：略過本輪波次掃描（%v）", err)
				return
			}
			alert("tos-ai 波次預覽掃描失敗（" + trigger + "）：" + err.Error())
			return
		}
		if len(sum.Stages) == 1 && sum.Stages[0].Skipped {
			logf("cron：波次預覽掃描跳過（官方資料線未設定）")
			return
		}
		logf("cron：波次預覽掃描完成（OK=%v）", sum.OK)
		reportPreviewAdjustments(path, trigger, alert, logf)
	}

	// runEvents 是活動樓層快掃：只抓 missionEvent 佈告任務發現的進行中活動
	// 樓層（十餘關、數秒）。TOS 活動關常在 22:00／00:00（SGT）開，整點起每
	// 5 分鐘跑一小時，開關後幾分鐘內就有波次資料；偵測到的調整照樣交由
	// reportPreviewAdjustments 回報。與其他排程工作經 serialQueue 排隊執行，
	// 只有外部行程（手動 CLI／Admin Console）占鎖時才略過。
	runEvents := func(trigger string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		sum, err := refresh.RunEvents(ctx, refresh.Options{
			DBPath:       path,
			SkipOfficial: *skipOfficial,
			Official: official.Options{
				Source:     *officialSource,
				Version:    *officialVersion,
				VersionKey: *officialVersionKey,
			},
			Logf: logf,
		})
		if err != nil {
			if strings.Contains(err.Error(), "已在執行中") {
				logf("cron：略過本輪活動樓層快掃（%v）", err)
				return
			}
			alert("tos-ai 活動樓層快掃失敗（" + trigger + "）：" + err.Error())
			return
		}
		if len(sum.Stages) == 1 && sum.Stages[0].Skipped {
			logf("cron：活動樓層快掃跳過（官方資料線未設定）")
			return
		}
		logf("cron：活動樓層快掃完成（OK=%v）", sum.OK)
		reportPreviewAdjustments(path, trigger, alert, logf)
	}

	// runForumHot 是彙整串快掃：看板最新列表中的「通關隊長彙整」串只要回覆數比
	// 已收錄多就補抓（已收錄的以增量只抓尾端頁面）。整日每 5 分鐘一趟，新開活動
	// 關的彙整回文幾分鐘內入庫，tos_forum_search／tos_forum_get 不會再看到整天
	// 前的舊回文；沒有變化的趟次只有 2 個列表請求。與其他排程工作經 serialQueue
	// 排隊（排隊中再次觸發會合併），只有外部行程占鎖時才略過。
	runForumHot := func(trigger string) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		sum, err := refresh.RunForumHot(ctx, refresh.Options{DBPath: path, Logf: logf})
		if err != nil {
			if strings.Contains(err.Error(), "已在執行中") {
				logf("cron：略過本輪彙整快掃（%v）", err)
				return
			}
			alert("tos-ai 彙整快掃失敗（" + trigger + "）：" + err.Error())
			return
		}
		logf("cron：彙整快掃完成（OK=%v）", sum.OK)
	}

	// runExtremeHot 是極限通關彙整快掃：從已收錄的「彙整」串中挑出新開串／有新回文
	// （論壇 fetched_at 晚於 extreme 上次匯入）／上次失敗或 no_stage 待重試／超過
	// 24 小時未刷新的，重抓第一樓連結的 Google 試算表（含多分頁 CSV）重建 extreme_*；
	// 沒有候選串時只查資料庫、不發請求。排在 forum-hot 後 2 分鐘觸發，讓新回文先
	// 進 forum_threads 再觸發試算表重抓；與其他排程工作經 serialQueue 排隊。
	runExtremeHot := func(trigger string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		sum, err := refresh.RunExtremeHot(ctx, refresh.Options{DBPath: path, Logf: logf})
		if err != nil {
			if strings.Contains(err.Error(), "已在執行中") {
				logf("cron：略過本輪極限通關快掃（%v）", err)
				return
			}
			alert("tos-ai 極限通關快掃失敗（" + trigger + "）：" + err.Error())
			return
		}
		logf("cron：極限通關快掃完成（OK=%v）", sum.OK)
	}

	// runNews 是官方網站消息同步（official_news）：依官方發佈時段（newsSlots）
	// 以 modified_after 增量（每次 1 個請求；無變更時仍會冪等重抓最新 1 篇）；
	// 第一次整頁全量下載（約 34 頁、3,400 篇），之後每 7 天自動 diff 全量對帳
	// （只列 ID＋modified、只重抓新增／修改的文章，並向官方逐篇確認後刪除已下架
	// 的文章）。與其他排程工作經 serialQueue 排隊。
	runNews := func(trigger string) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		sum, err := refresh.RunNews(ctx, refresh.Options{DBPath: path, Logf: logf})
		if err != nil {
			if strings.Contains(err.Error(), "已在執行中") {
				logf("cron：略過本輪官方消息同步（%v）", err)
				return
			}
			alert("tos-ai 官方消息同步失敗（" + trigger + "）：" + err.Error())
			return
		}
		logf("cron：官方消息同步完成（OK=%v）", sum.OK)
	}

	// 所有排程工作都經 q.submit 進入 serialQueue：同一時間只跑一項，同時觸發
	// （例如 22:00／00:00 的活動快掃＋維基增量、整點的官方更新）會排隊依序
	// 執行，不再像以前那樣同秒搶鎖把後到的那輪直接略過；排程時間因此不需要
	// 互相錯開分鐘。
	c := cron.New(cron.WithLocation(time.Local))
	if _, err := c.AddFunc("0 */2 * * *", func() { q.submit("delta", func() { runDelta("排程 每 2 小時") }) }); err != nil {
		return err
	}
	if _, err := c.AddFunc("30 4 * * *", func() { q.submit("weekly", func() { runWeekly("排程 04:30", true) }) }); err != nil {
		return err
	}
	// 官方更新 00:05（遊戲 00:00 SGT 換日／熱更新後先抓一次）。
	if _, err := c.AddFunc("5 0 * * *", func() { q.submit("official", func() { runOfficial("排程 00:05", true) }) }); err != nil {
		return err
	}
	if _, err := c.AddFunc("15 5 * * *", func() { q.submit("official", func() { runOfficial("排程 05:15", true) }) }); err != nil {
		return err
	}
	if _, err := c.AddFunc("30 6 * * *", func() { q.submit("canary", runCanary) }); err != nil {
		return err
	}
	// 關卡調整偵測：波次預覽高頻熱抽（完整刷新 04:30 已含一趟，其餘三趟拉近偵測延遲）。
	if _, err := c.AddFunc("30 10 * * *", func() { q.submit("preview", func() { runPreview("排程 10:30") }) }); err != nil {
		return err
	}
	if _, err := c.AddFunc("30 16 * * *", func() { q.submit("preview", func() { runPreview("排程 16:30") }) }); err != nil {
		return err
	}
	if _, err := c.AddFunc("30 22 * * *", func() { q.submit("preview", func() { runPreview("排程 22:30") }) }); err != nil {
		return err
	}
	// 活動樓層快掃：TOS 活動關常在 22:00／00:00（SGT）開放；整點起每 5 分鐘跑
	// 一小時（到 :25），開關後幾分鐘內入庫最新波次；全量掃描仍在 10:30／16:30／
	// 22:30 比對全索引。
	if _, err := c.AddFunc("0,5,10,15,20,25 22 * * *", func() { q.submit("events", func() { runEvents("排程 22 點活動快掃") }) }); err != nil {
		return err
	}
	if _, err := c.AddFunc("0,5,10,15,20,25 0 * * *", func() { q.submit("events", func() { runEvents("排程 00 點活動快掃") }) }); err != nil {
		return err
	}
	// 彙整串快掃：整日每 5 分鐘，有新增回文的彙整串約 2 個請求即補齊。
	if _, err := c.AddFunc("*/5 * * * *", func() { q.submit("forum-hot", func() { runForumHot("排程 每 5 分鐘") }) }); err != nil {
		return err
	}
	// 極限通關彙整快掃：錯開 2 分鐘（每小時的 :02、:07…），剛好在 forum-hot 把新回文
	// 入庫之後觸發試算表重抓；沒有變化的趟次只查 DB（無網路請求）。
	if _, err := c.AddFunc("2-59/5 * * * *", func() { q.submit("extreme-hot", func() { runExtremeHot("排程 每 5 分鐘（錯開）") }) }); err != nil {
		return err
	}
	// 官方網站消息同步：依官網發佈時段（見 news_schedule.go 的 newsSlots：週四
	// 17:00 新聞稿、週五 18:00 前後慶祝活動、週一白天故事／版本更新等；週末幾乎
	// 不發文），每週 25 次、每次增量 1 個請求。
	if err := registerNewsSlots(c, func(trigger string) { q.submit("news", func() { runNews(trigger) }) }); err != nil {
		return err
	}

	// 開機補跑（背景執行，不擋排程啟動）：維基增量超過 3 小時先補一趟
	// 增量（快、先讓新關卡／新敵技進來），完整刷新超過 26 小時再補完整刷新。
	// 同樣經 serialQueue 排隊，不會和剛啟動後的排程觸發撞鎖。
	go func() {
		if last, ok := lastMetaAt(path, "wiki_delta_at"); !ok || time.Since(last) > 3*time.Hour {
			if ok {
				logf("cron：上次維基增量於 %s，超過 3 小時，開機補跑", last.Format(time.RFC3339))
			} else {
				logf("cron：查無維基增量記錄，開機補跑")
			}
			q.submit("delta", func() { runDelta("開機補跑") })
		}
		if last, ok := lastMetaAt(path, "refresh_ok_at"); !ok || time.Since(last) > 26*time.Hour {
			if ok {
				logf("cron：上次完整刷新於 %s，超過 26 小時，開機補跑", last.Format(time.RFC3339))
			} else {
				logf("cron：查無完整刷新記錄，開機補跑")
			}
			q.submit("weekly", func() { runWeekly("開機補跑", true) })
		}
		if last, ok := lastMetaAt(path, officialnews.MetaSyncAt); !ok || time.Since(last) > 2*time.Hour {
			if ok {
				logf("cron：上次官方消息同步於 %s，超過 2 小時，開機補跑", last.Format(time.RFC3339))
			} else {
				logf("cron：查無官方消息同步記錄，開機補跑")
			}
			q.submit("news", func() { runNews("開機補跑") })
		}
	}()

	c.Start()
	logf("cron：排程已啟動（工作經佇列依序執行；每 2 小時維基增量、每日 04:30 完整刷新、每日 00:05＋05:15 官方更新、每日 10:30／16:30／22:30 波次預覽掃描〔關卡調整偵測〕、每日 22:00／00:00 起每 5 分鐘活動樓層快掃〔新開活動關即時更新〕、整日每 5 分鐘彙整串快掃〔通關隊長彙整回文即時更新〕、每 5 分鐘錯開 2 分鐘極限通關彙整快掃〔新回文後重抓 Google 試算表〕、%s、每日 06:30 canary＋版本檢查〔改版自動抽取金鑰〕；時區 %s）", newsSlotsDescription(), time.Local)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	s := <-sig
	logf("cron：收到 %v，停止排程…", s)
	done := c.Stop()
	select {
	case <-done.Done():
		logf("cron：執行中的工作已結束")
	case <-time.After(30 * time.Second):
		logf("cron：仍有工作在執行，直接結束（由 systemd 收尾）")
	}
	return nil
}

// lastMetaAt 讀取指定 meta 鍵中最新的時間（唯讀；不觸發 schema 遷移）。
// ok=false 代表資料庫不可讀或所有鍵都缺記錄。
func lastMetaAt(dbPath string, keys ...string) (time.Time, bool) {
	d, err := db.OpenQuery(dbPath)
	if err != nil {
		return time.Time{}, false
	}
	defer d.Close()
	var last time.Time
	ok := false
	for _, key := range keys {
		var v string
		if err := d.SQL().QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v); err != nil {
			continue
		}
		if t, err := time.Parse(time.RFC3339, v); err == nil && (!ok || t.After(last)) {
			last, ok = t, true
		}
	}
	return last, ok
}

// sendDiscord 以 webhook 發送告警（best-effort：失敗只記日誌）。
// allowed_mentions.parse=[] 停用 Discord 的提及解析：告警內容可能含使用者
// 暱稱或投稿文字（@everyone、@here、<@id> 等），不得讓它們觸發 ping。
func sendDiscord(webhookURL, msg string, logf func(string, ...any)) {
	if webhookURL == "" {
		return
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if len(msg) > 1800 {
		msg = msg[:1800] + "…"
	}
	payload, err := json.Marshal(map[string]any{
		"content":          msg,
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
	if err != nil {
		logf("cron：組裝 Discord 訊息失敗：%v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(payload))
	if err != nil {
		logf("cron：建立 Discord 請求失敗：%v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		logf("cron：Discord 告警失敗：%v", err)
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 300 {
		logf("cron：Discord 告警 HTTP %d", resp.StatusCode)
	}
}

func recordCanaryMeta(dbPath, key string) {
	if _, err := os.Stat(dbPath); err != nil {
		return
	}
	d, err := db.Open(dbPath)
	if err != nil {
		return
	}
	defer d.Close()
	_ = d.SetMeta(key, time.Now().UTC().Format(time.RFC3339))
}

// previewAlertMetaKey／previewAlertIDMetaKey 記錄關卡調整告警回報到的複合游標
// (detected_at, id)：preview_alert_at 存最後回報的 detected_at（UTC RFC3339），
// preview_alert_id 存同時間戳最後回報的列 id。單次掃描（同一個 detected_at）可能
// 寫入超過一頁的調整紀錄，只推進時間游標會讓同時間戳的剩餘紀錄永遠查不到。
const (
	previewAlertMetaKey   = "preview_alert_at"
	previewAlertIDMetaKey = "preview_alert_id"
)

// previewChangesAfterWhere 回傳游標之後紀錄的 WHERE 子句與參數：sinceID > 0 用
// (detected_at, id) 複合游標；舊版只存時間（sinceID == 0）沿用嚴格
// detected_at > since，避免升級後重報已回報批次的同時間戳紀錄。
func previewChangesAfterWhere(since string, sinceID int64) (string, []any) {
	if sinceID > 0 {
		return `(detected_at > ? OR (detected_at = ? AND id > ?))`, []any{since, since, sinceID}
	}
	return `detected_at > ?`, []any{since}
}

// reportPreviewAdjustments 把上次回報之後新偵測到的關卡調整（floor_preview_changes）
// 以 Discord 告警回報。波次掃描在完整刷新與 preview 專項兩條路徑都會寫紀錄，
// 統一依 meta.preview_alert_at／preview_alert_id 游標回報，避免重複或遺漏；首次
// 部署只建立游標、不回報歷史。
func reportPreviewAdjustments(dbPath, trigger string, alert func(string), logf func(string, ...any)) {
	if _, err := os.Stat(dbPath); err != nil {
		return
	}
	d, err := db.Open(dbPath)
	if err != nil {
		logf("cron：關卡調整回報開啟資料庫失敗：%v", err)
		return
	}
	defer d.Close()
	since := ""
	if v, ok, _ := d.GetMeta(previewAlertMetaKey); ok && v != "" {
		if t, terr := time.Parse(time.RFC3339, v); terr == nil {
			since = t.Format(time.RFC3339)
		}
	}
	if since == "" {
		// 首次部署：建立游標，不回報歷史（此刻之前沒有紀錄要補）。
		_ = d.SetMeta(previewAlertMetaKey, time.Now().UTC().Format(time.RFC3339))
		return
	}
	var sinceID int64
	if v, ok, _ := d.GetMeta(previewAlertIDMetaKey); ok {
		if n, perr := strconv.ParseInt(strings.TrimSpace(v), 10, 64); perr == nil && n > 0 {
			sinceID = n
		}
	}
	where, args := previewChangesAfterWhere(since, sinceID)
	var total int
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM floor_preview_changes WHERE `+where, args...).Scan(&total); err != nil {
		logf("cron：讀取關卡調整紀錄失敗：%v", err)
		return
	}
	if total == 0 {
		return
	}
	const maxLines = 8
	rows, err := d.SQL().Query(`SELECT floor_id, stage_title, headline FROM floor_preview_changes WHERE `+where+
		` ORDER BY detected_at, id LIMIT ?`, append(append([]any{}, args...), maxLines)...)
	if err != nil {
		logf("cron：讀取關卡調整紀錄失敗：%v", err)
		return
	}
	type previewAdjustment struct {
		floorID    int
		stageTitle string
		headline   string
	}
	var shown []previewAdjustment
	for rows.Next() {
		var a previewAdjustment
		if err := rows.Scan(&a.floorID, &a.stageTitle, &a.headline); err != nil {
			rows.Close()
			logf("cron：讀取關卡調整紀錄失敗：%v", err)
			return
		}
		shown = append(shown, a)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		logf("cron：讀取關卡調整紀錄失敗：%v", err)
		return
	}
	rows.Close()
	var latestAt string
	var latestID int64
	if err := d.SQL().QueryRow(`SELECT detected_at, id FROM floor_preview_changes WHERE `+where+
		` ORDER BY detected_at DESC, id DESC LIMIT 1`, args...).Scan(&latestAt, &latestID); err != nil {
		logf("cron：讀取關卡調整最新紀錄失敗：%v", err)
		return
	}
	lines := []string{fmt.Sprintf("神魔關卡調整偵測（%s）：%d 關內容變更", trigger, total)}
	for _, a := range shown {
		if a.stageTitle != "" {
			lines = append(lines, fmt.Sprintf("floor %d（%s）：%s", a.floorID, a.stageTitle, a.headline))
		} else {
			lines = append(lines, fmt.Sprintf("floor %d：%s", a.floorID, a.headline))
		}
	}
	if total > maxLines {
		lines = append(lines, fmt.Sprintf("…另有 %d 關（tos-tool official adjustments 查詢）", total-maxLines))
	}
	alert(strings.Join(lines, "\n"))
	// 游標推進到本批最新一筆的 (detected_at, id)；同一次掃描的紀錄共用 detected_at，
	// 複合游標確保超過一頁的同時間戳紀錄不會被嚴格 > 排掉。
	if err := d.SetMeta(previewAlertMetaKey, latestAt); err != nil {
		logf("cron：更新 %s 失敗：%v", previewAlertMetaKey, err)
	}
	if err := d.SetMeta(previewAlertIDMetaKey, strconv.FormatInt(latestID, 10)); err != nil {
		logf("cron：更新 %s 失敗：%v", previewAlertIDMetaKey, err)
	}
	logf("cron：關卡調整告警已回報（%d 關）", total)
}
