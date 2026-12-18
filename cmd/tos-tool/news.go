// 官方網站消息 CLI：同步（fetch）、狀態（status）、列表（list）與單篇（get）。
// 資料來源與清理規則見 internal/officialnews。cron 依官方發佈時段排程增量同步
// （週四 17:00 新聞稿、週五 18:00 前後慶祝活動、週一白天故事／版本更新等）、
// 每週 diff 全量對帳（`tos-tool refresh news` 為同一路徑的子行程入口）。
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/officialnews"
	"github.com/Miku0139oao/tos-auto/internal/refresh"
)

func cmdNews(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：tos-tool news fetch|status|list|get ...")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "fetch":
		return cmdNewsFetch(rest)
	case "status":
		return cmdNewsStatus(rest)
	case "list":
		return cmdNewsList(rest)
	case "get":
		return cmdNewsGet(rest)
	default:
		return fmt.Errorf("未知 news 子命令：%s（可用 fetch / status / list / get）", sub)
	}
}

// newsTableHint 把「舊版 DB 還沒有 official_news 表」的原始 SQLite 錯誤轉成可行動訊息。
func newsTableHint(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "no such table: official_news") {
		return errors.New("資料庫尚未建立 official_news 表（舊版 schema）：請先執行 `tos-tool news fetch` 或 `tos-tool refresh news`（或啟動 tos-tool serve）完成 schema 升級")
	}
	return err
}

func cmdNewsFetch(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("news fetch")
	full := fs.Bool("full", false, "強制全量對帳（否則第一次或距上次全量超過 7 天才全量）")
	delay := fs.Duration("delay", 150*time.Millisecond, "每頁之間的節流")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	path := resolveRefreshDBPath(*dbPath)
	// 與 cron／Admin refresh 共用同一把 refresh 鎖：同時執行會被擋下（避免兩個 Sync 互相覆蓋）。
	release, err := refresh.AcquireLock(path + ".refresh.lock")
	if err != nil {
		return err
	}
	defer release()
	d, err := openAPIWrite(path)
	if err != nil {
		return err
	}
	defer d.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	res, err := officialnews.Sync(ctx, d, officialnews.Options{
		Full:  *full,
		Delay: *delay,
		Logf:  func(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) },
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(res)
	}
	mode := "增量"
	if res.Full {
		mode = "全量"
	}
	fmt.Printf("官方消息同步（%s）：處理 %d 篇（新 %d、更新 %d、刪除 %d），資料庫共 %d 篇（API 回報 %d 篇），%d 頁，耗時 %dms\n",
		mode, res.Fetched, res.Inserted, res.Updated, res.Deleted, res.Total, res.Found, res.Pages, res.Ms)
	return nil
}

func cmdNewsStatus(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("news status")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	st, err := officialnews.Status(api.DB)
	if err != nil {
		return newsTableHint(err)
	}
	if *jsonOut {
		return printJSON(st)
	}
	fmt.Printf("官方消息：%d 篇（%s ~ %s）\n", st.Total, dash(st.OldestPublished), dash(st.LatestPublished))
	fmt.Printf("  上次同步：%s　上次全量：%s　水位：%s\n", dash(st.LastSyncAt), dash(st.LastFullAt), dash(st.Watermark))
	line := "  分類："
	for i, c := range st.Categories {
		if i > 0 {
			line += "、"
		}
		line += fmt.Sprintf("%s %d", c.Name, c.Count)
		if i >= 11 && len(st.Categories) > 13 {
			line += fmt.Sprintf(" …等 %d 類", len(st.Categories))
			break
		}
	}
	fmt.Println(line)
	return nil
}

func cmdNewsList(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("news list")
	category := fs.String("category", "", "分類名稱（慶祝活動、公告、新聞稿、版本更新、遊戲新聞…）")
	query := fs.String("q", "", "關鍵字（空白分隔多詞全部需命中）")
	since := fs.String("since", "", "只列此日期之後發佈（YYYY-MM-DD 台灣時間或 RFC3339）")
	limit := fs.Int("limit", 20, "筆數（1–100）")
	page := fs.Int("page", 1, "頁碼（從 1 起）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	sinceUTC, err := parseOfficialNewsSince(*since)
	if err != nil {
		return err
	}
	// limit 的生效值與 db.ListOfficialNews 一致（<=0 或 >100 → 20），offset 依生效值計算。
	effLimit := *limit
	if effLimit <= 0 || effLimit > 100 {
		effLimit = 20
	}
	pageNo := *page
	if pageNo < 1 {
		pageNo = 1
	}
	const maxPage = 1_000_000
	if pageNo > maxPage {
		pageNo = maxPage
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	rows, total, err := api.DB.ListOfficialNews(db.OfficialNewsFilter{
		Category: *category,
		Query:    *query,
		Since:    sinceUTC,
		Limit:    effLimit,
		Offset:   (pageNo - 1) * effLimit,
	})
	if err != nil {
		return newsTableHint(err)
	}
	if *jsonOut {
		return printJSON(map[string]any{"total": total, "page": pageNo, "limit": effLimit, "since": sinceUTC, "items": rows})
	}
	fmt.Printf("官方消息 %d 筆（顯示第 %d 頁、%d 筆；時間為台灣時間 UTC+8）\n", total, pageNo, len(rows))
	for _, n := range rows {
		fmt.Printf("  %6d  %s  [%s]  %s\n          %s\n", n.ID, officialNewsDate(n.PublishedAt), n.Category, n.Title, n.URL)
	}
	return nil
}

func cmdNewsGet(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("news get")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("用法：tos-tool news get <id> [--json]")
	}
	id, err := strconv.ParseInt(fs.Arg(0), 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("官方消息 id 需為正整數（收到 %q）", fs.Arg(0))
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	n, ok, err := api.DB.GetOfficialNews(id)
	if err != nil {
		return newsTableHint(err)
	}
	if !ok {
		return fmt.Errorf("找不到官方消息 #%d", id)
	}
	if *jsonOut {
		return printJSON(n)
	}
	fmt.Printf("#%d %s\n", n.ID, n.Title)
	fmt.Printf("發佈：%s　修改：%s　分類：%s（官方分類：%s）\n", officialNewsDate(n.PublishedAt), officialNewsDate(n.ModifiedAt), n.Category, joinComma(n.Categories))
	fmt.Printf("原文：%s\n", n.URL)
	if n.Summary != "" {
		fmt.Printf("摘要：%s\n", n.Summary)
	}
	fmt.Println()
	fmt.Println(n.ContentText)
	return nil
}

func joinComma(items []string) string {
	out := ""
	for i, s := range items {
		if i > 0 {
			out += "、"
		}
		out += s
	}
	if out == "" {
		return "—"
	}
	return out
}
