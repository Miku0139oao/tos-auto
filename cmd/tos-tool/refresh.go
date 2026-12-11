// refresh 子命令（每週資料刷新）與 cron 子命令（長駐排程器）。
// 契約見 docs/tos-ai-mcp/integration-spec.md §6：
//   - `tos-tool refresh weekly`：維基增量 → 官方 gameAsset → 隊伍技 → 論壇；flags 依 §6；
//   - `tos-tool cron`：robfig/cron v3 長駐排程——每週日 04:30 刷新、每日 05:15 官方
//     gameAsset 增量（有變更時自動比對）、每日 06:30 巴哈 canary（失敗 → Discord
//     webhook）、開機補跑（上次成功刷新超過 7 天即立即執行）；systemd 只需
//     Type=simple＋Restart=always；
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
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/official"
	"github.com/Miku0139oao/tos-auto/internal/refresh"
)

// cmdRefresh 是每週資料刷新的進入點（由 `tos-tool cron` 的 04:30 排程觸發，
// 也可手動執行）。用法：tos-tool refresh weekly [flags]。
func cmdRefresh(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("refresh weekly")
	forumPages := fs.Int("forum-pages", 3, "論壇最新文章掃描頁數（0＝預設 3；負值＝跳過）")
	skipCards := fs.Bool("skip-cards", false, "跳過維基卡片／技能／敵技")
	skipStages := fs.Bool("skip-stages", false, "跳過維基關卡")
	skipForum := fs.Bool("skip-forum", false, "跳過論壇")
	skipTeam := fs.Bool("skip-team", false, "跳過 tos-tools 隊伍技")
	skipOfficial := fs.Bool("skip-official", false, "跳過官方 gameAsset 第二來源")
	officialSource := fs.String("official-source", "", "官方資料來源（loginConfigs URL／索引 URL／快照目錄；預設用版本化 URL）")
	officialVersion := fs.String("official-version", "", "官方遊戲版本（預設 TOS_OFFICIAL_VERSION → official_config）")
	officialVersionKey := fs.String("official-version-key", "", "官方版本金鑰（預設 TOS_OFFICIAL_VERSION_KEY → official_config）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if rest := fs.Args(); len(rest) > 0 {
		if rest[0] != "weekly" {
			return fmt.Errorf("refresh 只支援 weekly（收到 %q）", rest[0])
		}
	}

	path := resolveRefreshDBPath(*dbPath)
	if path == "" {
		return fmt.Errorf("找不到資料庫路徑：請以 --db 或環境變數 TOS_DB 指定")
	}
	progress := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}

	// 每週刷新上限 3 小時（含論壇節流）；逾時視為失敗並觸發告警。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
	defer cancel()
	start := time.Now()
	sum, err := refresh.RunWeekly(ctx, refresh.Options{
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

	if *jsonOut {
		if jerr := printJSON(sum); jerr != nil {
			return jerr
		}
		return err
	}

	fmt.Printf("refresh：%s（耗時 %.1f 秒）\n", path, time.Since(start).Seconds())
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
	fmt.Println("結果：成功，已寫入 meta.refresh_ok_at")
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

	runWeekly := func(trigger string) {
		logf("cron：開始每週刷新（%s）", trigger)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
		defer cancel()
		sum, err := refresh.RunWeekly(ctx, refresh.Options{DBPath: path, Logf: logf})
		if err != nil {
			// 鎖被占用（另一輪還在跑或手動執行中）不是故障，只記日誌。
			if strings.Contains(err.Error(), "已在執行中") {
				logf("cron：略過本輪刷新（%v）", err)
				return
			}
			alert("tos-ai 每週刷新失敗（" + trigger + "）：" + err.Error())
			return
		}
		ok := 0
		for _, st := range sum.Stages {
			if !st.Skipped {
				ok++
			}
		}
		logf("cron：每週刷新完成（%d 階段，OK=%v）", ok, sum.OK)
	}
	runCanary := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		res, err := refresh.Canary(ctx)
		if err != nil {
			alert("tos-ai 巴哈 canary 失敗：" + err.Error())
			return
		}
		logf("cron：canary OK（%d 筆，%d ms）", res.Refs, res.Ms)
	}
	runOfficial := func(trigger string) {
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
				return
			}
			alert("tos-ai 官方資料更新失敗（" + trigger + "）：" + err.Error())
			return
		}
		logf("cron：官方資料更新完成（OK=%v）", sum.OK)
	}

	c := cron.New(cron.WithLocation(time.Local))
	if _, err := c.AddFunc("30 4 * * 0", func() { runWeekly("排程 04:30") }); err != nil {
		return err
	}
	if _, err := c.AddFunc("15 5 * * *", func() { runOfficial("排程 05:15") }); err != nil {
		return err
	}
	if _, err := c.AddFunc("30 6 * * *", runCanary); err != nil {
		return err
	}

	// 開機補跑：上次成功刷新（refresh_ok_at，退回 scrape_inc_at）超過
	// 7 天或從未成功 → 立即跑一次（背景執行，不擋排程啟動）。
	go func() {
		last, ok := lastRefreshAt(path)
		if ok && time.Since(last) <= 7*24*time.Hour {
			return
		}
		if ok {
			logf("cron：上次成功刷新於 %s，超過 7 天，開機補跑", last.Format(time.RFC3339))
		} else {
			logf("cron：查無成功刷新記錄，開機補跑")
		}
		runWeekly("開機補跑")
	}()

	c.Start()
	logf("cron：排程已啟動（每週日 04:30 刷新、每日 05:15 官方更新、每日 06:30 canary；時區 %s）", time.Local)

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

// lastRefreshAt 讀取最近一次成功刷新時間（唯讀；不觸發 schema 遷移）。
// ok=false 代表資料庫不可讀或缺記錄。
func lastRefreshAt(dbPath string) (time.Time, bool) {
	d, err := db.OpenQuery(dbPath)
	if err != nil {
		return time.Time{}, false
	}
	defer d.Close()
	var last time.Time
	ok := false
	for _, key := range []string{"refresh_ok_at", "scrape_inc_at"} {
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
func sendDiscord(webhookURL, msg string, logf func(string, ...any)) {
	if webhookURL == "" {
		return
	}
	if len(msg) > 1800 {
		msg = msg[:1800] + "…"
	}
	payload, err := json.Marshal(map[string]string{"content": msg})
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
