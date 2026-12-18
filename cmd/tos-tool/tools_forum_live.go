// 巴哈即時查詢：agent「不清楚的時候直接去巴哈抓」。
//
// tos_forum_search／tos_forum_get 帶 live=true（CLI：tos-tool forum search|thread --live）
// 時直接呼叫巴哈站內搜尋（公開 JSON API /forum/v2/search.php：附命中摘要、
// 標題與回文都會命中）或即時抓取討論串
// （手機版 C.php，第一樓＋回文），結果不寫入站內資料庫；與 tos_official_news 的
// live 模式相同：同 key 快取 60 秒、所有 live 呼叫序列化並維持最小間隔（預設 700ms，
// 與論壇爬取相同的禮貌延遲），避免使用者連續查詢對巴哈造成壓力。
//
// 排隊有上限：序列化以容量 1 的 channel 當 semaphore，等太久（forumLiveAcquireTimeout）
// 或呼叫端 ctx 取消（MCP 工具逾時、client 斷線）就回忙碌／取消，不會無限期堆積；
// 同一個 live client 例項跨呼叫共用，巴哈 429 設定的冷卻（Retry-After）對後續請求
// 一樣有效。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/forum"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

const (
	// forumLiveSearchMaxQueryRunes 是站內搜尋關鍵字長度上限（巴哈查詢過長也無意義）。
	forumLiveSearchMaxQueryRunes = 80
	// forumLiveSearchMaxPages 是單次 live 搜尋最多翻幾頁（每頁 20 筆；limit 上限 50 → 3 頁）。
	forumLiveSearchMaxPages = 3
	// forumLiveThreadMaxPages 是單次 live 讀串最多抓幾頁回文（每頁 20 樓；與 FetchThread 上限一致）。
	forumLiveThreadMaxPages    = 30
	forumLiveDefaultMaxChars   = 6000
	forumLiveMaxChars          = 20000
	forumLiveDefaultReplyChars = 20000
	forumLiveMaxReplyChars     = 60000
)

// 以下 var 供測試覆寫：逾時、排隊上限、結果快取 TTL、兩次 live 呼叫的最小間隔、時鐘。
var (
	forumLiveTimeout        = 20 * time.Second
	forumLiveGetTimeout     = 60 * time.Second
	forumLiveAcquireTimeout = 20 * time.Second
	forumLiveCacheTTL       = 60 * time.Second
	forumLiveMinGap         = 700 * time.Millisecond
	forumLiveNow            = time.Now
	// forumLiveCacheMaxEntries 是 live 結果快取最多保留幾筆（超過時淘汰最舊的）。
	forumLiveCacheMaxEntries = 64
)

// forumLiveTZ 是回應時間欄位用的時區（台灣時間 UTC+8；與官方消息一致，免依賴系統 tzdata）。
var forumLiveTZ = time.FixedZone("UTC+8", 8*3600)

// forumLiveKey 是 live 快取的鍵：只放影響「抓什麼」的參數（輸出的 type／limit／
// max_chars 等在地化裁切，不進鍵）——同一個查詢不同 type／limit 可共用一次抓取。
type forumLiveKey struct {
	kind       string // "search" | "thread"
	query      string
	threadID   int64
	allReplies bool
	pages      int
}

type forumLiveCacheEntry struct {
	resp     any
	expires  time.Time
	storedAt time.Time
}

var (
	forumLiveMu       sync.Mutex
	forumLiveSem      = make(chan struct{}, 1) // 序列化所有 live 上游請求（容量 1）
	forumLiveCache    = map[forumLiveKey]forumLiveCacheEntry{}
	forumLiveLastCall time.Time

	forumLiveClientMu   sync.Mutex
	forumLiveClientInst *forum.Client
)

func resetSharedForumLiveClient() {
	forumLiveClientMu.Lock()
	forumLiveClientInst = nil
	forumLiveClientMu.Unlock()
}

// sharedForumLiveClient 回傳跨 live 呼叫共用的巴哈 client：在同一個例項上累積
// 禮貌間隔與 429 冷卻（Retry-After／ErrThrottled），下一個 live 呼叫不會在巴哈要求
// 退避時又立刻打上去。live 呼叫由 forumLiveSem 序列化，不會並行使用同一個 client。
func sharedForumLiveClient() *forum.Client {
	forumLiveClientMu.Lock()
	defer forumLiveClientMu.Unlock()
	if forumLiveClientInst == nil {
		forumLiveClientInst = newForumClient()
	}
	return forumLiveClientInst
}

// forumLiveAcquire 取得 live 上游請求的執行權：排隊最多等 forumLiveAcquireTimeout，
// 或隨 ctx 取消（MCP 工具逾時／client 斷線）放棄，避免一個慢請求讓其他呼叫無限堆積。
func forumLiveAcquire(ctx context.Context) error {
	select {
	case forumLiveSem <- struct{}{}:
		return nil
	default:
	}
	waitCtx := ctx
	var cancel context.CancelFunc
	if forumLiveAcquireTimeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, forumLiveAcquireTimeout)
		defer cancel()
	}
	select {
	case forumLiveSem <- struct{}{}:
		return nil
	case <-waitCtx.Done():
		if err := ctx.Err(); err != nil {
			return err
		}
		return fmt.Errorf("巴哈即時查詢目前有其他請求在進行中，請稍後再試")
	}
}

func forumLiveRelease() { <-forumLiveSem }

// forumLiveDo 執行一次 live 查詢：同 key 在快取 TTL 內直接回上次結果、不重複打巴哈；
// 所有 live 呼叫序列化並維持最小間隔，避免連續呼叫造成巴哈壓力。
// fn 取得的 ctx 已扣掉排隊時間，且帶呼叫端 ctx（可取消）；回傳的資料會在 TTL 內快取
// （呼叫端每次再依自己的參數組裝回應）。錯誤不快取。
func forumLiveDo(ctx context.Context, key forumLiveKey, fn func(context.Context) (any, error)) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := forumLiveNow()
	forumLiveMu.Lock()
	if e, ok := forumLiveCache[key]; ok && now.Before(e.expires) {
		resp := e.resp
		forumLiveMu.Unlock()
		return resp, nil
	}
	forumLiveMu.Unlock()

	if err := forumLiveAcquire(ctx); err != nil {
		return nil, err
	}
	defer forumLiveRelease()

	now = forumLiveNow()
	forumLiveMu.Lock()
	if e, ok := forumLiveCache[key]; ok && now.Before(e.expires) {
		resp := e.resp
		forumLiveMu.Unlock()
		return resp, nil
	}
	wait := forumLiveMinGap - now.Sub(forumLiveLastCall)
	forumLiveMu.Unlock()
	if wait > 0 {
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resp, err := fn(ctx)
	now = forumLiveNow()
	forumLiveMu.Lock()
	forumLiveLastCall = now
	// 無論成敗都順手清掉過期項目（巴哈失敗時也不會讓舊資料一直佔著快取）。
	for k, e := range forumLiveCache {
		if !now.Before(e.expires) {
			delete(forumLiveCache, k)
		}
	}
	if err == nil && forumLiveCacheTTL > 0 {
		if forumLiveCacheMaxEntries > 0 {
			for len(forumLiveCache) >= forumLiveCacheMaxEntries {
				var oldestKey forumLiveKey
				var oldest time.Time
				first := true
				for k, e := range forumLiveCache {
					if first || e.storedAt.Before(oldest) {
						oldestKey, oldest, first = k, e.storedAt, false
					}
				}
				delete(forumLiveCache, oldestKey)
			}
		}
		forumLiveCache[key] = forumLiveCacheEntry{resp: resp, expires: now.Add(forumLiveCacheTTL), storedAt: now}
	}
	forumLiveMu.Unlock()
	return resp, err
}

// liveSearchData 是 live 搜尋的快取內容：未過濾的原始命中（前 pages 頁）與總筆數。
type liveSearchData struct {
	Query     string
	Total     int
	Hits      []forum.SearchHit
	Pages     int
	Partial   bool
	FetchedAt time.Time
}

// liveForumSearch 即時呼叫巴哈站內搜尋（公開 JSON API /forum/v2/search.php，
// 見 internal/forum/websearch.go）。
// 回傳與 MCP tos_forum_search 一致的 map：live、query、total（巴哈主結果總筆數）、
// count（過濾後回傳筆數，含 related 命中）、hits、fetched_at（台灣時間）、
// fetched_at_utc、note。
// type 以子板名稱「包含」比對（巴哈站內搜尋 API 只提供子板名稱，沒有本機 DB 的
// 文章類型）；帶 type 時最多翻 forumLiveSearchMaxPages 頁找符合的結果，避免只
// 掃第一頁就回空。
func liveForumSearch(ctx context.Context, query, typ string, limit int) (map[string]any, error) {
	query = strings.Join(strings.Fields(query), " ")
	if query == "" {
		return nil, fmt.Errorf("query 不可為空")
	}
	if utf8.RuneCountInString(query) > forumLiveSearchMaxQueryRunes {
		return nil, fmt.Errorf("query 過長（上限 %d 字）", forumLiveSearchMaxQueryRunes)
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	typ = strings.TrimSpace(typ)
	pages := (limit + forum.WebSearchPageSize - 1) / forum.WebSearchPageSize
	if typ != "" {
		// 子板過濾是抓回來才比對，第一頁可能沒有足夠命中 → 一律抓到上限頁數。
		pages = forumLiveSearchMaxPages
	}
	if pages < 1 {
		pages = 1
	}
	if pages > forumLiveSearchMaxPages {
		pages = forumLiveSearchMaxPages
	}
	key := forumLiveKey{kind: "search", query: query, pages: pages}
	resp, err := forumLiveDo(ctx, key, func(ctx context.Context) (any, error) {
		ctx, cancel := context.WithTimeout(ctx, forumLiveTimeout)
		defer cancel()
		client := sharedForumLiveClient()
		data := &liveSearchData{Query: query, Hits: []forum.SearchHit{}}
		for page := 1; page <= pages; page++ {
			hits, total, err := client.SearchWeb(ctx, query, page)
			if err != nil {
				if len(data.Hits) > 0 {
					// 已取得前幾頁結果：保留並停止翻頁（部分結果仍可用）。
					data.Partial = true
					break
				}
				return nil, fmt.Errorf("即時查詢巴哈站內搜尋失敗：%w", err)
			}
			data.Total = total
			data.Pages = page
			data.Hits = append(data.Hits, hits...)
			if len(hits) == 0 || page*forum.WebSearchPageSize >= total {
				break
			}
		}
		data.FetchedAt = forumLiveNow().UTC()
		return data, nil
	})
	if err != nil {
		return nil, err
	}
	d := resp.(*liveSearchData)
	hits := make([]forum.SearchHit, 0, len(d.Hits))
	for _, h := range d.Hits {
		if typ != "" && !strings.Contains(h.SubBoard, typ) {
			continue
		}
		hits = append(hits, h)
		if len(hits) >= limit {
			break
		}
	}
	tw := d.FetchedAt.In(forumLiveTZ).Format("2006-01-02 15:04")
	out := map[string]any{
		"live":           true,
		"query":          d.Query,
		"total":          d.Total,
		"count":          len(hits),
		"hits":           hits,
		"fetched_at":     tw,
		"fetched_at_utc": d.FetchedAt.Format(time.RFC3339),
	}
	var note string
	if d.Total == 0 {
		note = fmt.Sprintf("此為即時查詢巴哈神魔板站內搜尋（%s，尚未寫入站內資料庫）：查無「%s」的結果（total=0）。可嘗試拆成更短的關鍵字、換同義詞或只搜其中一兩詞再帶 live=true；仍查無時據實告知使用者巴哈也查不到，不要自行臆測對應。", tw, d.Query)
	} else {
		note = fmt.Sprintf("此為即時查詢巴哈神魔板站內搜尋（%s，尚未寫入站內資料庫）的結果；摘要為巴哈原始片段，命中關鍵字以【】標記。巴哈站內搜尋的標題與回文都會命中（article_type=reply 時 floor 為樓層）；related=true 是巴哈標示的同串其他命中，total 只計主結果。需要全文（含回文）用 tos_forum_get（thread=編號，live=true）即時讀取。", tw)
	}
	if d.Partial {
		note += "（部分頁面抓取失敗，僅回傳已取得的前幾頁結果。）"
	}
	if typ != "" {
		out["type_filter"] = typ
		note += " type 以巴哈子板名稱包含比對（total 為未過濾前的總筆數）。"
	}
	// 單次 MCP 輸出上限 64KiB：超過時從尾端修剪 hits，count 與 note 如實反映。
	trimmed := false
	if mcpResultSoftBytes > 0 {
		for len(hits) > 0 {
			raw, merr := json.Marshal(out)
			if merr != nil || len(raw) <= mcpResultSoftBytes {
				break
			}
			hits = hits[:len(hits)-1]
			out["hits"] = hits
			out["count"] = len(hits)
			trimmed = true
		}
	}
	if trimmed {
		note += fmt.Sprintf("（受單次輸出大小上限，僅回傳前 %d 筆；可縮小 limit 或縮短 query。）", len(hits))
	}
	out["note"] = note
	return out, nil
}

// liveThreadData 是 live 讀串的快取內容（原始抓取結果；截斷等加工在每次呼叫時做）。
type liveThreadData struct {
	Thread    *forum.Thread
	FetchedAt time.Time
}

// liveThreadOpts 是 live 讀串的輸出參數。
type liveThreadOpts struct {
	MaxChars      int
	MaxReplyChars int
	AllReplies    bool
	MaxPages      int
}

// liveThreadView 是 live 讀串的回應形狀：與 db.ForumThread 相同的 JSON 欄位，
// 另加 live=true 與 note（時間等時效說明）。
type liveThreadView struct {
	*db.ForumThread
	Live bool   `json:"live"`
	Note string `json:"note,omitempty"`
}

// liveForumThread 即時從巴哈抓取一篇討論串（第一樓＋回文；不寫入站內資料庫）。
// 回傳值嵌在 db.ForumThread 上，JSON 欄位與站內讀取一致，另附 live=true 與 note。
func liveForumThread(ctx context.Context, ident string, opts liveThreadOpts) (*liveThreadView, error) {
	id, ok := parseForumThreadIdent(ident)
	if !ok {
		return nil, fmt.Errorf("live=true 需以討論串編號或巴哈網址（snA=…）指定；可先用 tos_forum_search（live=true）找到討論串編號")
	}
	maxChars := opts.MaxChars
	if maxChars <= 0 {
		maxChars = forumLiveDefaultMaxChars
	}
	if maxChars > forumLiveMaxChars {
		maxChars = forumLiveMaxChars
	}
	maxReplyChars := opts.MaxReplyChars
	if maxReplyChars <= 0 {
		maxReplyChars = forumLiveDefaultReplyChars
	}
	if maxReplyChars > forumLiveMaxReplyChars {
		maxReplyChars = forumLiveMaxReplyChars
	}
	maxPages := opts.MaxPages
	if maxPages <= 0 {
		// 0 與 30 等價（FetchThread 預設上限 30 頁）；正規化讓兩者共用快取。
		maxPages = forumLiveThreadMaxPages
	}
	if maxPages > forumLiveThreadMaxPages {
		maxPages = forumLiveThreadMaxPages
	}
	// max_pages>1 即隱含逐頁抓取：FetchThread 對非「彙整」串在 AllReplies=false 時
	// 完全忽略 MaxPages，只帶 max_pages 卻仍只拿到第一頁會讓模型誤判成整串。
	allReplies := opts.AllReplies || opts.MaxPages > 1
	key := forumLiveKey{kind: "thread", threadID: id, allReplies: allReplies, pages: maxPages}
	resp, err := forumLiveDo(ctx, key, func(ctx context.Context) (any, error) {
		ctx, cancel := context.WithTimeout(ctx, forumLiveGetTimeout)
		defer cancel()
		thr, err := sharedForumLiveClient().FetchThread(ctx, id, forum.ThreadOptions{
			AllReplies: allReplies,
			MaxPages:   maxPages,
		})
		if err != nil {
			return nil, fmt.Errorf("即時抓取巴哈討論串 %d 失敗：%w", id, err)
		}
		return &liveThreadData{Thread: thr, FetchedAt: forumLiveNow().UTC()}, nil
	})
	if err != nil {
		return nil, err
	}
	d := resp.(*liveThreadData)
	thr := d.Thread
	art := thr.Article
	totalReplies := len(thr.Replies)
	th := &db.ForumThread{
		ThreadID:       id,
		Title:          art.Title,
		Author:         art.Author,
		PostedAt:       art.PostedAt,
		GP:             art.GP,
		Replies:        totalReplies,
		Body:           art.Body,
		BodyLen:        utf8.RuneCountInString(art.Body),
		URL:            forum.ThreadURL(id),
		FetchedAt:      d.FetchedAt.Format(time.RFC3339),
		ReplyPosts:     forum.ToDBReplies(thr.Replies),
		RepliesStored:  totalReplies,
		RepliesPartial: !thr.Complete && (totalReplies > 0 || thr.TotalPages > 1),
	}
	if n := utf8.RuneCountInString(th.Body); n > maxChars {
		th.Body = string([]rune(th.Body)[:maxChars]) + "\n……（內文過長已截斷，完整內容見 url）"
	}
	// full＝FetchThread 是否逐頁抓取（標題含「彙整」一律逐頁）。
	full := allReplies || strings.Contains(art.Title, "彙整")
	// partialNote 說明「本次只抓到部分回文」：整串共幾頁、本次已取得幾則。
	partialNote := ""
	if !thr.Complete {
		if thr.TotalPages > 1 {
			partialNote = fmt.Sprintf("回文共 %d 頁，本次僅抓到部分（已取得 %d 則）", thr.TotalPages, totalReplies)
		} else {
			partialNote = fmt.Sprintf("本次僅抓到部分回文（已取得 %d 則）", totalReplies)
		}
	}
	cut, kept := trimLiveReplies(th, maxReplyChars)
	const replyCharsTip = "（受 max_reply_chars 字數上限，可用 max_reply_chars 調整）。"
	switch {
	case totalReplies == 0 && thr.TotalPages <= 1:
		th.RepliesHint = "此串沒有回文（或站方未回傳回文）。"
	case cut && kept < totalReplies:
		// 已抓到的回文連前 k 則都放不下（max_reply_chars 太小）。
		if partialNote != "" {
			th.RepliesHint = fmt.Sprintf("%s，已回傳前 %d 則%s", partialNote, kept, replyCharsTip)
		} else {
			th.RepliesHint = fmt.Sprintf("回文共 %d 則，已回傳前 %d 則%s", totalReplies, kept, replyCharsTip)
		}
	case cut:
		if partialNote != "" {
			th.RepliesHint = fmt.Sprintf("%s，最後一則因 max_reply_chars 字數上限截斷%s", partialNote, replyCharsTip)
		} else {
			th.RepliesHint = fmt.Sprintf("回文共 %d 則，最後一則因 max_reply_chars 字數上限截斷%s", totalReplies, replyCharsTip)
		}
	case !thr.Complete:
		// 依實際原因給可行的補救方式：non-full（非彙整且沒開 all_replies）時
		// max_pages 無效，只能建議 all_replies=true；被頁數上限擋住才建議加大 max_pages。
		switch {
		case !full:
			th.RepliesHint = partialNote + "；非「彙整」討論串預設只抓回文第一頁，要更多頁請設 all_replies=true（可搭配 max_pages，上限 30）。"
		case maxPages < thr.TotalPages:
			th.RepliesHint = fmt.Sprintf("%s；可加大 max_pages（目前 %d，上限 %d，每頁 20 樓）抓更多頁。", partialNote, maxPages, forumLiveThreadMaxPages)
		default:
			th.RepliesHint = partialNote + "；逐頁抓取中途失敗或站方未回傳新樓層，可稍後重試，或直接讀原網址。"
		}
	default:
		th.RepliesHint = fmt.Sprintf("已即時抓取回文 %d 則。", totalReplies)
	}
	if mcpResultSoftBytes > 0 {
		// 外層 JSON 另含 live／note 欄位，留一點餘裕；超過時 TrimRepliesToBytes 會改寫
		// RepliesHint 如實反映回傳筆數（總數用 RepliesStored＝實際抓到的回文總數）。
		toolapi.TrimRepliesToBytes(th, mcpResultSoftBytes-1024)
	}
	note := fmt.Sprintf("live=true 為即時抓取自巴哈神魔板（%s，未寫入站內資料庫，站內頁面可能還查不到）。", d.FetchedAt.In(forumLiveTZ).Format("2006-01-02 15:04"))
	return &liveThreadView{ForumThread: th, Live: true, Note: note}, nil
}

// trimLiveReplies 依總字數上限截斷 th.ReplyPosts（與 toolapi 的 DB 截斷規則一致：
// 超過時最後一則可截斷保留，剩餘 < 50 字則不收）；回傳是否有截斷與保留筆數。
func trimLiveReplies(th *db.ForumThread, max int) (cut bool, kept int) {
	if max <= 0 || len(th.ReplyPosts) == 0 {
		return false, len(th.ReplyPosts)
	}
	const ellipsis = "……"
	used := 0
	out := make([]db.ForumReply, 0, len(th.ReplyPosts))
	for _, r := range th.ReplyPosts {
		rn := utf8.RuneCountInString(r.Body)
		if used+rn > max {
			if remain := max - used - utf8.RuneCountInString(ellipsis); remain >= 50 {
				r.Body = string([]rune(r.Body)[:remain]) + ellipsis
				out = append(out, r)
			}
			cut = true
			break
		}
		out = append(out, r)
		used += rn
	}
	th.ReplyPosts = out
	return cut, len(out)
}
