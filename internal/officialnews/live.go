package officialnews

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// 本檔是「即時查詢」官方 API 的路徑（MCP 工具 tos_official_news 的 live:true）：
// 不讀寫本機 official_news 表，直接呼叫官方 WordPress.com 公開 API——
// 列表 1 個請求（GET /posts）、單篇 1 個請求（GET /posts/{id}）。
// 呼叫端的快取／節流在 MCP 工具層（cmd/tos-tool/tools_news.go）。

const (
	liveDefaultLimit = 20
	liveMaxLimit     = 100
	// liveFilterOverfetch 是帶 query／since 時多抓幾倍再於本機精確過濾
	// （官方 search 是概略比對、after 邊界也可能誤差）。
	liveFilterOverfetch = 4
	liveMinFilterFetch  = 20
)

// LiveQuery 是即時查詢官方 API 的條件（不讀寫本機 DB）。
// ID > 0 時由 LivePost 取單篇（不使用本結構）。
type LiveQuery struct {
	Category string // 分類名稱（交給官方 API 的 category 參數）
	Query    string // 關鍵字（先交官方 search，再於本機要求全部詞都命中標題或內文）
	Since    string // 只回 published_at >= 此時間（UTC RFC3339，可空）
	Limit    int    // <=0 或 >100 時用 20
}

// LiveResult 是即時查詢的結果。
type LiveResult struct {
	Items []db.OfficialNews
	Found int // 官方 API 回報的符合文章總數（關鍵字搜尋時為官方搜尋的概略數）
}

func liveFetchedAt(opts Options) string {
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	return now().UTC().Format(time.RFC3339)
}

// LivePost 直接呼叫官方 API 取單篇文章（不讀寫本機 DB）；文章不存在回 found=false。
func LivePost(ctx context.Context, opts Options, id int64) (db.OfficialNews, bool, error) {
	if id <= 0 {
		return db.OfficialNews{}, false, nil
	}
	client := newWPClient(opts)
	p, ok, err := client.post(ctx, id)
	if err != nil || !ok {
		return db.OfficialNews{}, false, err
	}
	item, cerr := convertPost(p, liveFetchedAt(opts))
	if cerr != nil {
		return db.OfficialNews{}, false, cerr
	}
	return item, true, nil
}

// LiveList 直接呼叫官方 API 列出最新消息（不讀寫本機 DB）。
func LiveList(ctx context.Context, opts Options, q LiveQuery) (LiveResult, error) {
	var out LiveResult
	limit := q.Limit
	if limit <= 0 || limit > liveMaxLimit {
		limit = liveDefaultLimit
	}
	category := strings.TrimSpace(q.Category)
	query := strings.TrimSpace(q.Query)
	sinceUTC := ""
	if s := strings.TrimSpace(q.Since); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			sinceUTC = t.UTC().Format(time.RFC3339)
		} else {
			sinceUTC = s
		}
	}

	params := url.Values{}
	params.Set("order_by", "date")
	params.Set("order", "DESC")
	params.Set("page", "1")
	params.Set("fields", apiFields)
	number := limit
	if query != "" || sinceUTC != "" {
		number = limit * liveFilterOverfetch
		if number < liveMinFilterFetch {
			number = liveMinFilterFetch
		}
		if number > liveMaxLimit {
			number = liveMaxLimit
		}
	}
	params.Set("number", strconv.Itoa(number))
	if category != "" {
		params.Set("category", category)
	}
	if query != "" {
		params.Set("search", query)
	}
	if sinceUTC != "" {
		params.Set("after", sinceUTC)
	}

	client := newWPClient(opts)
	wp, err := client.page(ctx, params)
	if err != nil {
		return out, err
	}
	out.Found = wp.Found
	fetchedAt := liveFetchedAt(opts)
	terms := strings.Fields(strings.ToLower(query))
	for _, p := range wp.Posts {
		item, cerr := convertPost(p, fetchedAt)
		if cerr != nil {
			continue
		}
		if sinceUTC != "" && item.PublishedAt < sinceUTC {
			continue
		}
		if len(terms) > 0 {
			hay := strings.ToLower(item.Title + "\n" + item.ContentText)
			match := true
			for _, term := range terms {
				if !strings.Contains(hay, term) {
					match = false
					break
				}
			}
			if !match {
				continue
			}
		}
		out.Items = append(out.Items, item)
		if len(out.Items) >= limit {
			break
		}
	}
	return out, nil
}
