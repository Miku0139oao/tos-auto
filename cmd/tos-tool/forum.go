// 巴哈社群知識子命令：文章爬取、檢索、匯出與術語表管理。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/forum"
)

// cmdForum 處理「巴哈社群文章」：crawl|search|thread|list|stats|backfill|seed-terms|export。
func cmdForum(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：tos-tool forum crawl|search|thread|list|stats|backfill|seed-terms|export ...")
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
	case "backfill":
		return cmdForumBackfill(rest)
	case "seed-terms":
		return cmdForumSeedTerms(rest)
	case "export":
		return cmdForumExport(rest)
	default:
		return fmt.Errorf("未知 forum 子命令：%s（可用 crawl / search / thread / list / stats / backfill / seed-terms / export）", sub)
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
	// 與 cron／其他刷新共用資料庫層防重入鎖，避免兩行程同時寫入論壇資料。
	dbFile := resolveRefreshDBPath(*dbPath)
	releaseLock, err := acquireForumRefreshLock(dbFile)
	if err != nil {
		return err
	}
	defer releaseLock()
	d, err := openAPIWrite(dbFile)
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
	live := fs.Bool("live", false, "即時查巴哈站內搜尋（不讀站內資料庫；type 以子板名稱包含比對）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	q := strings.Join(fs.Args(), " ")
	if strings.TrimSpace(q) == "" {
		return fmt.Errorf("用法：tos-tool forum search <關鍵字...>")
	}
	if *live {
		out, err := liveForumSearch(context.Background(), q, *typ, *limit)
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJSON(out)
		}
		hits, _ := out["hits"].([]forum.SearchHit)
		fmt.Printf("即時查詢巴哈站內搜尋（%v）：共 %v 筆，回傳 %d 筆\n", out["fetched_at"], out["total"], len(hits))
		for _, h := range hits {
			tag := dash(h.SubBoard)
			if h.ArticleType == "reply" && h.Floor > 0 {
				tag += fmt.Sprintf(" #%d 樓", h.Floor)
			}
			if h.Related {
				tag += "・同串相關"
			}
			fmt.Printf("[%s] %s（GP %d・%s・%s）\n  %s\n  %s\n",
				tag, h.Title, h.GP, dash(h.Date), dash(h.Author), h.Snippet, h.URL)
		}
		if len(hits) == 0 {
			fmt.Println(out["note"])
		}
		return nil
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	hits, expanded, err := api.ForumSearch(q, *typ, *limit)
	if err != nil {
		return err
	}
	if *jsonOut {
		out := map[string]any{"count": len(hits), "hits": hits}
		if len(expanded) > 0 {
			out["expanded_card_ids"] = expanded
		}
		return printJSON(out)
	}
	for _, h := range hits {
		fmt.Printf("[%s] %s（GP %d・回覆 %d・%s）\n  %s\n  %s\n",
			dash(h.Type), h.Title, h.GP, h.Replies, dash(h.PostedAt), h.Snippet, h.URL)
		if h.ReplyFloor > 0 {
			fmt.Printf("  ↳ #%d：%s\n", h.ReplyFloor, h.ReplySnippet)
		}
	}
	if len(expanded) > 0 {
		for _, ex := range expanded {
			fmt.Printf("（已將「%s」展開為卡片編號 %d 一併檢索）\n", ex.Name, ex.ID)
		}
	}
	if len(hits) == 0 {
		fmt.Println("查無結果（可用 tos-tool forum crawl 或 MCP tos_forum_refresh 抓取文章）")
	}
	return nil
}

func cmdForumThread(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("forum thread")
	maxChars := fs.Int("max-chars", 8000, "第一樓最多輸出的字數")
	maxReplyChars := fs.Int("max-reply-chars", 20000, "回文總字數上限")
	fetch := fs.Bool("fetch", false, "先從巴哈即時抓取（第一樓＋全部回文）再輸出")
	live := fs.Bool("live", false, "即時從巴哈抓取（第一樓＋回文；不寫入資料庫；需討論串編號或網址）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ident := strings.Join(fs.Args(), " ")
	if strings.TrimSpace(ident) == "" {
		return fmt.Errorf("用法：tos-tool forum thread <編號|網址|標題關鍵字> [--fetch|--live]")
	}
	if *live {
		if *fetch {
			return fmt.Errorf("--live 與 --fetch 只能擇一（--fetch 會寫入站內資料庫）")
		}
		lt, err := liveForumThread(context.Background(), ident, liveThreadOpts{
			MaxChars:      *maxChars,
			MaxReplyChars: *maxReplyChars,
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJSON(lt)
		}
		printForumThread(lt.ForumThread)
		fmt.Printf("\n%s\n", lt.Note)
		return nil
	}
	if *fetch {
		id, ok := parseForumThreadIdent(ident)
		if !ok {
			return fmt.Errorf("--fetch 需要討論串編號或巴哈網址（snA=…），不能用標題關鍵字")
		}
		// 與 cron／其他刷新共用資料庫層防重入鎖，避免兩行程同時寫入論壇資料。
		dbFile := resolveRefreshDBPath(*dbPath)
		releaseLock, err := acquireForumRefreshLock(dbFile)
		if err != nil {
			return err
		}
		defer releaseLock()
		d, err := openAPIWrite(dbFile)
		if err != nil {
			return err
		}
		defer d.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		im := &forum.Importer{DB: d, Client: forum.NewClient()}
		th, err := im.ImportOne(ctx, id)
		if err != nil {
			return err
		}
		th.Body = truncateRunesText(th.Body, *maxChars)
		truncateReplyPosts(th, *maxReplyChars)
		if th.RepliesPartial {
			th.RepliesHint = strings.TrimSpace(th.RepliesHint + " 回文抓取中途失敗，只收錄部分回文；可稍後重試。")
		}
		if *jsonOut {
			return printJSON(th)
		}
		printForumThread(th)
		return nil
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	th, err := api.ForumThread(ident, *maxChars, *maxReplyChars)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(th)
	}
	printForumThread(th)
	return nil
}

// truncateReplyPosts 依總字數上限截斷 th.ReplyPosts 並在截斷時補上提示
// （--fetch 模式與 API 路徑的 max_reply_chars 行為一致）。
func truncateReplyPosts(th *db.ForumThread, max int) {
	if max <= 0 || len(th.ReplyPosts) == 0 {
		return
	}
	total := len(th.ReplyPosts)
	used := 0
	kept := make([]db.ForumReply, 0, total)
	cut := false
	for _, r := range th.ReplyPosts {
		rn := utf8.RuneCountInString(r.Body)
		if used+rn > max {
			if remain := max - used; remain >= 50 {
				r.Body = truncateRunesText(r.Body, remain)
				kept = append(kept, r)
			}
			cut = true
			break
		}
		kept = append(kept, r)
		used += rn
	}
	th.ReplyPosts = kept
	if cut {
		th.RepliesHint = strings.TrimSpace(th.RepliesHint + fmt.Sprintf(" 回文共 %d 則，已輸出前 %d 則（受 --max-reply-chars 字數上限）。", total, len(kept)))
	}
}

// printForumThread 輸出單篇討論串（第一樓＋回文）。
func printForumThread(th *db.ForumThread) {
	fmt.Printf("%s\n%s｜%s｜GP %d・回覆 %d｜%s\n%s\n\n%s\n",
		th.Title, dash(th.Type), dash(th.SubBoard), th.GP, th.Replies, dash(th.PostedAt), th.URL, th.Body)
	for _, r := range th.ReplyPosts {
		fmt.Printf("\n#%d %s（%s）\n%s", r.Floor, dash(r.Author), dash(r.PostedAt), r.Body)
	}
	if th.RepliesHint != "" {
		fmt.Printf("\n%s\n", th.RepliesHint)
	}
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
	fmt.Printf("社群文章 %d 篇（有內文 %d、共 %d 字、回文 %d 則）、術語 %d 筆、最近爬取 %s\n",
		st.Threads, st.WithBody, st.BodyChars, st.Replies, st.Terms, dash(st.LastCrawl))
	for typ, n := range st.ByType {
		fmt.Printf("  %s：%d\n", typ, n)
	}
	return nil
}

// cmdForumBackfill 為已收錄的討論串補抓回文（預設只補標題含「彙整」的串）。
func cmdForumBackfill(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("forum backfill")
	filter := fs.String("filter", "彙整", "只補標題含此字串的討論串（空字串＝全部）")
	limit := fs.Int("limit", 300, "最多補幾串（0＝全部）")
	maxPages := fs.Int("max-pages", 30, "每串最多抓幾頁回文")
	delay := fs.Duration("delay", 700*time.Millisecond, "兩次請求的最小間隔（禮貌延遲）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	// 與 cron／其他刷新共用資料庫層防重入鎖，避免兩行程同時寫入論壇資料。
	dbFile := resolveRefreshDBPath(*dbPath)
	releaseLock, err := acquireForumRefreshLock(dbFile)
	if err != nil {
		return err
	}
	defer releaseLock()
	d, err := openAPIWrite(dbFile)
	if err != nil {
		return err
	}
	defer d.Close()
	threads, err := d.ForumThreadsMatchingTitle(*filter, *limit)
	if err != nil {
		return err
	}
	if len(threads) == 0 {
		return fmt.Errorf("沒有符合的已收錄討論串（先執行 forum crawl）")
	}
	client := forum.NewClient()
	client.MinInterval = *delay
	progress := func(msg string) { fmt.Fprintln(os.Stderr, msg) }
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	var done, replies, failed, partial int
	var errs []string
	aborted := ""
	for i, th := range threads {
		if ctx.Err() != nil {
			aborted = "逾時（40 分鐘）"
			break
		}
		thr, err := client.FetchThread(ctx, th.ThreadID, forum.ThreadOptions{AllReplies: true, MaxPages: *maxPages})
		if err != nil {
			failed++
			if len(errs) < 20 {
				errs = append(errs, fmt.Sprintf("%d %s：%v", th.ThreadID, th.Title, err))
			}
			if errors.Is(err, forum.ErrThrottled) {
				aborted = "巴哈限流"
				break
			}
			continue
		}
		n, err := d.UpsertForumReplies(th.ThreadID, forum.ToDBReplies(thr.Replies), thr.Complete)
		if err != nil {
			failed++
			if len(errs) < 20 {
				errs = append(errs, fmt.Sprintf("%d %s：寫入回文: %v", th.ThreadID, th.Title, err))
			}
			continue
		}
		done++
		replies += n
		if !thr.Complete {
			partial++
		}
		if (i+1)%20 == 0 {
			progress(fmt.Sprintf("進度 %d/%d（回文 %d 則）…", i+1, len(threads), replies))
		}
	}
	if *jsonOut {
		out := map[string]any{
			"threads": len(threads), "done": done, "replies": replies,
			"partial": partial, "failed": failed, "errors": errs,
		}
		if aborted != "" {
			out["aborted"] = aborted
		}
		return printJSON(out)
	}
	msg := fmt.Sprintf("回文補抓完成：%d/%d 串、回文 %d 則、失敗 %d", done, len(threads), replies, failed)
	if partial > 0 {
		msg += fmt.Sprintf("、部分抓取 %d 串（分頁中斷，回文可能缺漏）", partial)
	}
	fmt.Println(msg)
	if aborted != "" {
		fmt.Printf("中止原因：%s（尚有 %d 串未處理）\n", aborted, len(threads)-done-failed)
	}
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, "  "+e)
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
