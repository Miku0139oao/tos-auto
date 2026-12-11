// 巴哈社群知識 MCP 工具：文章檢索／單篇全文、即時刷新與術語表。
// 註冊於 tools.go 的 mcpTools（append forumMCPTools(api)），本檔可獨立測試。
package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/forum"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// newForumClient 可被測試替換，指向假的巴哈站台。
var newForumClient = forum.NewClient

// forumMCPTools 回傳巴哈社群知識相關的 MCP 工具。
func forumMCPTools(api *toolapi.API) []mcp.Tool {
	return []mcp.Tool{
		{
			Name:     "tos_forum_search",
			ReadOnly: true,
			Description: "檢索本機收錄的巴哈神魔板社群文章：遊戲術語與黑話、轉珠與組隊技巧、玩法與隊伍類型、活動攻略心得。" +
				"回傳標題、類型、作者、時間、GP、回覆數與內文摘要；需要全文時再用 tos_forum_get。" +
				"板上新文章尚未收錄時，先用 tos_forum_refresh 抓取。",
			InputSchema: obj(map[string]any{
				"query": strProp("關鍵字（可多詞；先 AND 精確、無結果才 OR）"),
				"type":  strProp("只查某種文章類型（攻略／心得／密技／討論／情報…）"),
				"limit": intProp("回傳筆數（預設 10，上限 50）"),
			}, "query"),
			Handler: func(args map[string]any) (any, error) {
				return mcpForumSearch(api, args)
			},
		},
		{
			Name:     "tos_forum_get",
			ReadOnly: true,
			Description: "讀取一篇已收錄的巴哈討論串第一樓全文（攻略、教學、整理文）。" +
				"以討論串編號、巴哈網址（snA=…）或標題關鍵字指定；內文過長會截斷（max_chars 可調）。" +
				"尚未收錄時，先用 tos_forum_refresh 以關鍵字或最新頁抓取（刷新工具沒有單串模式）。",
			InputSchema: obj(map[string]any{
				"thread":    strProp("討論串編號、巴哈網址或標題關鍵字"),
				"max_chars": intProp("內文最多回傳幾個字（預設 6000，上限 20000）"),
			}, "thread"),
			Handler: func(args map[string]any) (any, error) {
				return mcpForumGet(api, args)
			},
		},
		{
			Name: "tos_forum_refresh",
			Description: "即時抓取巴哈神魔板文章並更新本機資料庫（網路請求、會節流，每串約 0.6 秒）。" +
				"預設抓最新 5 頁列表的新文章；給 keywords 時加抓關鍵字搜尋結果（逗號分隔）。" +
				"完成後用 tos_forum_search／tos_forum_get 查詢；summary.errors 為個別失敗原因。",
			InputSchema: obj(map[string]any{
				"keywords":     strProp("逗號分隔的搜尋關鍵字（可略）"),
				"latest_pages": intProp("從看板最新文章往回翻幾頁（預設 5，上限 40）"),
				"max_pages":    intProp("每個關鍵字最多翻幾頁搜尋結果（預設 3，上限 20）"),
				"max_threads":  intProp("本次最多抓幾串新文章（預設 40，上限 300）"),
			}),
			// 長時網路工作：走 ContextHandler，client 取消（notifications/cancelled）時中止。
			ContextHandler: func(ctx context.Context, args map[string]any) (any, error) {
				return mcpForumRefresh(ctx, api, args)
			},
		},
		{
			Name:     "tos_terms",
			ReadOnly: true,
			Description: "查詢社群術語表：論壇整理出的黑話、簡稱、玩法與隊伍類型用語（詞義、分類、別名、出處）。" +
				"使用者用了不熟悉的遊戲黑話時先查這裡，再用 tos_forum_search 找更多上下文。",
			InputSchema: obj(map[string]any{
				"query":    strProp("術語或關鍵字（可略；省略時列出分類下所有術語）"),
				"category": strProp("分類（轉珠／組隊／養成／關卡／活動／資源／卡片／社群…）"),
				"limit":    intProp("筆數（預設 20，上限 100）"),
			}),
			Handler: func(args map[string]any) (any, error) {
				return mcpForumTerms(api, args)
			},
		},
	}
}

func mcpForumSearch(api *toolapi.API, args map[string]any) (any, error) {
	query := strings.TrimSpace(argStr(args, "query"))
	if query == "" {
		return nil, fmt.Errorf("query 不可為空")
	}
	limit := argInt(args, "limit", 10)
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	hits, err := api.ForumSearch(query, strings.TrimSpace(argStr(args, "type")), limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"count": len(hits),
		"hits":  hits,
		"note":  "內文為摘要片段；全文用 tos_forum_get（thread=編號）。",
	}, nil
}

func mcpForumGet(api *toolapi.API, args map[string]any) (any, error) {
	ident := strings.TrimSpace(argStr(args, "thread"))
	if ident == "" {
		// LLM 常把編號以 JSON 數字傳入。
		switch v := args["thread"].(type) {
		case float64:
			ident = strconv.FormatInt(int64(v), 10)
		case int:
			ident = strconv.Itoa(v)
		}
	}
	if ident == "" {
		return nil, fmt.Errorf("請提供討論串編號、網址或標題關鍵字")
	}
	th, err := api.ForumThread(ident, argInt(args, "max_chars", 6000))
	if err != nil {
		return nil, err
	}
	return th, nil
}

func mcpForumRefresh(parent context.Context, api *toolapi.API, args map[string]any) (any, error) {
	latestPages := argInt(args, "latest_pages", 5)
	if latestPages < 0 {
		latestPages = 0
	}
	if latestPages > 40 {
		latestPages = 40
	}
	maxPages := argInt(args, "max_pages", 3)
	if maxPages <= 0 {
		maxPages = 3
	}
	if maxPages > 20 {
		maxPages = 20
	}
	maxThreads := argInt(args, "max_threads", 40)
	if maxThreads <= 0 {
		maxThreads = 40
	}
	if maxThreads > 300 {
		maxThreads = 300
	}
	keywords := splitComma(argStr(args, "keywords"))
	if latestPages == 0 && len(keywords) == 0 {
		latestPages = 5 // 全部省略時給一個合理的預設刷新範圍
	}
	d, err := db.Open(api.DB.Path())
	if err != nil {
		return nil, fmt.Errorf("開啟資料庫（可寫）: %w", err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	im := &forum.Importer{DB: d, Client: newForumClient()}
	sum, err := im.Crawl(ctx, forum.Options{
		Keywords:           keywords,
		MaxPagesPerKeyword: maxPages,
		LatestPages:        latestPages,
		MaxThreads:         maxThreads,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"summary": sum,
		"note":    "已更新本機資料庫；用 tos_forum_search／tos_forum_get 查詢。",
	}, nil
}

func mcpForumTerms(api *toolapi.API, args map[string]any) (any, error) {
	limit := argInt(args, "limit", 20)
	terms, err := api.Terms(strings.TrimSpace(argStr(args, "query")),
		strings.TrimSpace(argStr(args, "category")), limit)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"count": len(terms), "terms": terms}
	if len(terms) == 0 {
		out["note"] = "術語表為空或查無此詞；可用 tos_forum_search 搜尋文章，或先以 tos-tool forum seed-terms 匯入術語表。"
	}
	return out, nil
}
