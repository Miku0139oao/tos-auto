// 巴哈社群知識子命令：文章爬取、檢索、匯出與術語表管理。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/forum"
)

// cmdForum 處理「巴哈社群文章」：crawl|search|thread|list|stats|seed-terms|export。
func cmdForum(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：tos-tool forum crawl|search|thread|list|stats|seed-terms|export ...")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "crawl":
		return cmdForumCrawl(rest)
	case "search":
		return cmdForumSearch(rest)
	case "thread":
		return cmdForumThread(rest)
	case "list":
		return cmdForumList(rest)
	case "stats":
		return cmdForumStats(rest)
	case "seed-terms":
		return cmdForumSeedTerms(rest)
	case "export":
		return cmdForumExport(rest)
	default:
		return fmt.Errorf("未知 forum 子命令：%s（可用 crawl / search / thread / list / stats / seed-terms / export）", sub)
	}
}

// splitComma 切分逗號分隔清單，去除空白元素。
func splitComma(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func cmdForumCrawl(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("forum crawl")
	keywords := fs.String("keywords", "", "逗號分隔的搜尋關鍵字（例：術語,新手,組隊,轉珠）")
	latestPages := fs.Int("latest-pages", 15, "掃描看板最新文章幾頁（0＝不掃）")
	maxPages := fs.Int("max-pages", 4, "每個關鍵字最多翻幾頁搜尋結果")
	maxThreads := fs.Int("max-threads", 400, "本次最多抓幾串文章（0＝預設 400）")
	refresh := fs.Bool("refresh", false, "已收錄的討論串也重新抓取（更新內文與 GP／回覆數）")
	delay := fs.Duration("delay", 700*time.Millisecond, "兩次請求的最小間隔（禮貌延遲）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	d, err := openAPIWrite(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	client := forum.NewClient()
	client.MinInterval = *delay
	im := &forum.Importer{DB: d, Client: client}
	progress := func(msg string) { fmt.Fprintln(os.Stderr, msg) }
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	sum, err := im.Crawl(ctx, forum.Options{
		Keywords:           splitComma(*keywords),
		MaxPagesPerKeyword: *maxPages,
		LatestPages:        *latestPages,
		MaxThreads:         *maxThreads,
		Refresh:            *refresh,
		Progress:           progress,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(sum)
	}
	fmt.Printf("論壇匯入完成：命中 %d 串、新抓 %d、跳過既有 %d、失敗 %d\n", sum.ListingRefs, sum.Stored, sum.Skipped, sum.Failed)
	if len(sum.Errors) > 0 {
		fmt.Fprintln(os.Stderr, "前幾筆錯誤：")
		for _, e := range sum.Errors {
			fmt.Fprintln(os.Stderr, "  "+e)
		}
	}
	return nil
}

func cmdForumSearch(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("forum search")
	typ := fs.String("type", "", "文章類型（攻略／心得／密技／討論…）")
	limit := fs.Int("limit", 10, "筆數")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	q := strings.Join(fs.Args(), " ")
	if strings.TrimSpace(q) == "" {
		return fmt.Errorf("用法：tos-tool forum search <關鍵字...>")
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	hits, err := api.ForumSearch(q, *typ, *limit)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(hits)
	}
	for _, h := range hits {
		fmt.Printf("[%s] %s（GP %d・回覆 %d・%s）\n  %s\n  %s\n",
			dash(h.Type), h.Title, h.GP, h.Replies, dash(h.PostedAt), h.Snippet, h.URL)
	}
	if len(hits) == 0 {
		fmt.Println("查無結果（可用 tos-tool forum crawl 或 MCP tos_forum_refresh 抓取文章）")
	}
	return nil
}

func cmdForumThread(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("forum thread")
	maxChars := fs.Int("max-chars", 8000, "內文最多輸出的字數")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ident := strings.Join(fs.Args(), " ")
	if strings.TrimSpace(ident) == "" {
		return fmt.Errorf("用法：tos-tool forum thread <編號|網址|標題關鍵字>")
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	th, err := api.ForumThread(ident, *maxChars)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(th)
	}
	fmt.Printf("%s\n%s｜%s｜GP %d・回覆 %d｜%s\n%s\n\n%s\n",
		th.Title, dash(th.Type), dash(th.SubBoard), th.GP, th.Replies, dash(th.PostedAt), th.URL, th.Body)
	return nil
}

func cmdForumList(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("forum list")
	typ := fs.String("type", "", "文章類型（攻略／心得／密技／討論…）")
	limit := fs.Int("limit", 50, "筆數")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	threads, err := api.DB.ListForumThreads(*typ, *limit)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(threads)
	}
	for _, t := range threads {
		pin := ""
		if t.Pinned {
			pin = "📌"
		}
		fmt.Printf("%s%d [%s] %s（GP %d・回覆 %d・%s）\n", pin, t.ThreadID, dash(t.Type), t.Title, t.GP, t.Replies, dash(t.PostedAt))
	}
	if len(threads) == 0 {
		fmt.Println("尚未收錄文章（先執行 tos-tool forum crawl）")
	}
	return nil
}

func cmdForumStats(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("forum stats")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	st, err := api.DB.ForumStats()
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(st)
	}
	fmt.Printf("社群文章 %d 篇（有內文 %d、共 %d 字）、術語 %d 筆、最近爬取 %s\n",
		st.Threads, st.WithBody, st.BodyChars, st.Terms, dash(st.LastCrawl))
	for typ, n := range st.ByType {
		fmt.Printf("  %s：%d\n", typ, n)
	}
	return nil
}

func cmdForumSeedTerms(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("forum seed-terms")
	file := fs.String("file", "", "術語表 JSON（頂層陣列，或 {\"terms\":[...]}）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("用法：tos-tool forum seed-terms --file community-terms.json")
	}
	raw, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	var terms []db.CommunityTerm
	var wrapper struct {
		Terms []db.CommunityTerm `json:"terms"`
	}
	if err := json.Unmarshal(raw, &terms); err != nil {
		if err2 := json.Unmarshal(raw, &wrapper); err2 != nil {
			return fmt.Errorf("解析術語表 %s: %v", *file, err2)
		}
		terms = wrapper.Terms
	}
	// 欄位名打錯（例如把 term 寫成 name）會解碼成零值；先剔除並要求至少一筆有效條目。
	valid := terms[:0]
	invalid := 0
	for _, t := range terms {
		if strings.TrimSpace(t.Term) == "" || strings.TrimSpace(t.Meaning) == "" {
			invalid++
			continue
		}
		valid = append(valid, t)
	}
	if len(valid) == 0 {
		return fmt.Errorf("術語表 %s 沒有有效條目（term 與 meaning 不可為空；欄位名是否寫錯？）", *file)
	}
	terms = valid
	d, err := openAPIWrite(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	n, err := d.ReplaceCommunityTerms(terms)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(map[string]any{"imported": n, "invalid_skipped": invalid, "file": *file})
	}
	fmt.Printf("已匯入 %d 筆社群術語（來源：%s；略過 %d 筆無效條目）\n", n, *file, invalid)
	return nil
}

func cmdForumExport(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("forum export")
	outDir := fs.String("out", filepath.Join("data", "forum-export"), "輸出目錄")
	batch := fs.Int("batch", 20, "每批幾篇")
	maxChars := fs.Int("max-chars", 3000, "每篇內文最多字元（0＝全文）")
	limit := fs.Int("limit", 0, "最多匯出幾篇（0＝全部）")
	minChars := fs.Int("min-chars", 80, "內文字數下限（過短的文章不匯出）")
	exclude := fs.String("exclude-types", "閒聊,問題", "排除的文章類型（逗號分隔；空字串＝不排除）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *batch <= 0 {
		*batch = 20
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	threads, err := api.DB.ForumThreadsForExport(0) // 先取全部，過濾後再套 --limit
	if err != nil {
		return err
	}
	// 排除低知識密度的文章（閒聊、問題）與過短內文，避免抽取階段浪費在雜訊上。
	excluded := map[string]bool{}
	for _, typ := range splitComma(*exclude) {
		excluded[typ] = true
	}
	filtered := threads[:0]
	for _, t := range threads {
		if excluded[t.Type] {
			continue
		}
		if t.BodyLen < *minChars {
			continue
		}
		filtered = append(filtered, t)
	}
	threads = filtered
	if *limit > 0 && len(threads) > *limit {
		threads = threads[:*limit]
	}
	if len(threads) == 0 {
		return fmt.Errorf("過濾後沒有可匯出的文章（先執行 tos-tool forum crawl，或放寬 --min-chars／--exclude-types）")
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return err
	}
	// 清掉上一次匯出留下的批次檔，避免重跑後舊批次混進語料來源。
	if olds, err := filepath.Glob(filepath.Join(*outDir, "batch_*.md")); err == nil {
		for _, p := range olds {
			_ = os.Remove(p)
		}
	}
	written := 0
	files := []string{}
	for i := 0; i < len(threads); i += *batch {
		end := i + *batch
		if end > len(threads) {
			end = len(threads)
		}
		name := fmt.Sprintf("batch_%03d.md", i / *batch + 1)
		f, err := os.Create(filepath.Join(*outDir, name))
		if err != nil {
			return err
		}
		w := bufio.NewWriter(f)
		cut := "全文輸出"
		if *maxChars > 0 {
			cut = fmt.Sprintf("全文截斷至 %d 字", *maxChars)
		}
		fmt.Fprintf(w, "# 巴哈神魔板語料・批次 %d（本批 %d 篇；%s）\n\n",
			i / *batch + 1, end-i, cut)
		for _, t := range threads[i:end] {
			body := t.Body
			if *maxChars > 0 {
				body = truncateRunesText(body, *maxChars)
			}
			fmt.Fprintf(w, "## [%d] %s\n", t.ThreadID, t.Title)
			fmt.Fprintf(w, "- 類型：%s｜子板：%s｜GP：%d｜回覆：%d｜發文：%s\n",
				dash(t.Type), dash(t.SubBoard), t.GP, t.Replies, dash(t.PostedAt))
			fmt.Fprintf(w, "- 網址：%s\n\n%s\n\n---\n\n", t.URL, body)
		}
		if err := w.Flush(); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		files = append(files, name)
		written = end
	}
	if *jsonOut {
		return printJSON(map[string]any{"exported": written, "batches": len(files), "out_dir": *outDir, "files": files})
	}
	fmt.Printf("已匯出 %d 篇到 %s（%d 批，每批 %d 篇）\n", written, *outDir, len(files), *batch)
	return nil
}

func truncateRunesText(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max]) + "……（截斷）"
}

// cmdTerm 查詢社群術語表。
func cmdTerm(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("term")
	category := fs.String("category", "", "分類（轉珠／組隊／養成／關卡／資源／卡片／社群…）")
	limit := fs.Int("limit", 20, "筆數")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	q := strings.Join(fs.Args(), " ")
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	terms, err := api.Terms(q, *category, *limit)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(terms)
	}
	for _, t := range terms {
		era := ""
		if t.Era != "" && t.Era != "現行" {
			era = "（" + t.Era + "）"
		}
		fmt.Printf("%s［%s］%s%s\n", t.Term, dash(t.Category), era, t.Meaning)
		if len(t.Aliases) > 0 {
			fmt.Printf("  別名：%s\n", strings.Join(t.Aliases, "、"))
		}
		if t.Examples != "" {
			fmt.Printf("  例：%s\n", t.Examples)
		}
		if t.Source != "" {
			fmt.Printf("  出處：%s\n", t.Source)
		}
	}
	if len(terms) == 0 {
		fmt.Println("查無術語（可用 tos-tool forum seed-terms 匯入術語表）")
	}
	return nil
}
