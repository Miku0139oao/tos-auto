// 巴哈社群知識 MCP 工具：文章檢索／單篇全文、即時刷新與術語表。
// 註冊於 tools.go 的 mcpTools（append forumMCPTools(api)），本檔可獨立測試。
package main

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/forum"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/refresh"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// newForumClient 可被測試替換，指向假的巴哈站台。
var newForumClient = forum.NewClient

// forumRefreshMu 讓 tos_forum_refresh 單飛：並行刷新會各自建 Client 與可寫連線，
// 實際請求速率加倍且互相搶寫入，違背巴哈的禮貌延遲。
var forumRefreshMu sync.Mutex

// mcpResultSoftBytes 是 tos_forum_get 的序列化預算：MCP 單次輸出上限 64 KiB，
// 留 8 KiB 給 JSON 包絡；超過時先自行修剪回文並更新 replies_hint，
// 避免 transport 在 hint 計算後才把陣列砍到 50 筆（見 toolapi.ForumThreadBounded）。
const mcpResultSoftBytes = 56 * 1024

// forumMCPTools 回傳巴哈社群知識相關的 MCP 工具。
func forumMCPTools(api *toolapi.API) []mcp.Tool {
	return []mcp.Tool{
		{
			Name:     "tos_forum_search",
			ReadOnly: true,
			Description: "檢索巴哈神魔板社群文章：遊戲術語與黑話、轉珠與組隊技巧、玩法與隊伍類型、活動攻略心得、" +
				"以及「通關隊長彙整」串的回文（回文以卡片編號記載通關紀錄，例如「11201/54/1 排行」）。" +
				"預設查站內已收錄的文章（不連外網；DB 模式：先 AND 精確、無結果才 OR，查詢含角色名時會自動以對應卡片編號再檢索一次，expanded_card_ids 列出展開結果）；" +
				"回傳標題、類型、作者、時間、GP、回覆數與摘要（命中在回文時附 reply_floor／reply_snippet）；需要全文時再用 tos_forum_get。" +
				"站內查無結果、使用者提到沒收錄的新詞／新簡稱／新卡／新活動／剛發的文，或不確定社群怎麼說時，帶 live=true 直接呼叫巴哈站內搜尋即時查詢" +
				"（直接把原關鍵字送巴哈、不展開卡片編號、沒有 expanded_card_ids；多詞由站方以較寬鬆方式比對（任一字詞命中即列入、結果放大），建議用單一關鍵字；query 上限 80 字；單次查詢 1–3 個請求、結果快取 60 秒、自動節流；" +
				"回傳巴哈原始摘要，命中關鍵字以【】標記，附子板、日期、GP、作者與總筆數 total；標題與回文都會命中：article_type=reply 時 floor 為樓層，related=true 是巴哈標示的同串其他命中（total 只計主結果）；不寫入站內資料庫），" +
				"找到討論串後用 tos_forum_get（thread=編號，live=true）即時讀該串——live 是即時網路查詢，平常不要帶。",
			InputSchema: obj(map[string]any{
				"query": strProp("關鍵字（可多詞）。DB 模式先 AND 精確、無結果才 OR，角色名自動展開為卡片編號；live=true 時原字串直接送巴哈站內搜尋（不展開卡號、無 OR 退回；多詞由站方寬鬆比對，任一詞命中即列入），上限 80 字"),
				"type":  strProp("只查某種文章類型（攻略／心得／密技／討論／情報…）。DB 模式為文章類型精確比對；live=true 時改以巴哈子板名稱包含比對，最多掃前 3 頁（每頁 20 筆主結果，另含 related 同串命中），total 為未過濾前總筆數、count 為過濾後回傳筆數"),
				"limit": intProp("回傳筆數（預設 10，上限 50）"),
				"live":  boolProp("是否即時呼叫巴哈站內搜尋（預設 false：查站內資料庫，不連外網）。只在站內查無結果、使用者提到站內未收錄的新詞／新簡稱／新文章、或需要最新資料時才設 true；每次查詢 1–3 個請求（每頁 20 筆），結果快取 60 秒、自動節流。"),
			}, "query"),
			// 用 ContextHandler 才能把 MCP 逾時／client 斷線傳進 live 查詢（可取消）。
			ContextHandler: func(ctx context.Context, args map[string]any) (any, error) {
				return mcpForumSearch(ctx, api, args)
			},
		},
		{
			Name:     "tos_forum_get",
			ReadOnly: true,
			Description: "讀取一篇巴哈討論串：第一樓全文＋已收錄回文（reply_posts，floor 為樓層）。" +
				"預設讀站內已收錄的資料；「通關隊長彙整」串的通關紀錄在回文裡、以卡片編號記載（如「11201/54/1 排行」），reply_posts 會一併回傳；" +
				"reply_posts 為空但 replies>0 時，用 tos_forum_refresh（thread=<編號>）補抓（遠端站台為管理員權限）。" +
				"live=true 時直接從巴哈即時抓取該討論串（第一樓＋回文，不寫入站內資料庫，所有使用者可用；結果快取 60 秒）：" +
				"適合讀 live 搜尋找到的新串、站內尚未收錄的串，或站內回文還不齊的串——需以討論串編號或巴哈網址（snA=…）指定；" +
				"回文預設只含第一頁（約 20 樓）並標 replies_partial=true，標題含「彙整」或 all_replies=true（或 max_pages>1）才逐頁抓（上限 30 頁，每頁 20 樓），" +
				"未抓齊時 replies_hint 會說明可行做法。" +
				"（max_chars／max_reply_chars 截斷說明同上；DB 模式另接受標題關鍵字。）",
			InputSchema: obj(map[string]any{
				"thread":          strProp("討論串編號、巴哈網址或標題關鍵字"),
				"max_chars":       intProp("第一樓最多回傳幾個字（預設 6000，上限 20000）"),
				"max_reply_chars": intProp("回文總字數上限（預設 20000，上限 60000；回文最多回傳 1000 則；MCP 單次輸出 64KiB，超過時自動減少並在 replies_hint 說明）"),
				"live":            boolProp("是否即時從巴哈抓取（預設 false：讀站內資料庫）。不寫入站內資料庫；結果快取 60 秒；需以討論串編號或巴哈網址指定。"),
				"all_replies":     boolProp("僅 live=true 有效：逐頁抓取回文（預設 false：非「彙整」討論串只抓回文第一頁；標題含「彙整」一律逐頁）"),
				"max_pages":       intProp("僅 live=true 有效：回文最多抓幾頁（預設／上限 30，每頁 20 樓；只抓第一頁可設 1）。設 >1 會隱含逐頁抓取（等同 all_replies=true）；惟頁數超過 30 一律只抓到 30 頁"),
			}, "thread"),
			ContextHandler: func(ctx context.Context, args map[string]any) (any, error) {
				return mcpForumGet(ctx, api, args)
			},
		},
		{
			Name: "tos_forum_refresh",
			Description: "即時抓取巴哈神魔板文章並更新本機資料庫（網路請求、會節流，每串約 0.6 秒）。" +
				"給 thread 時只刷新該串（第一樓＋全部回文，含彙整串每一頁）；" +
				"否則預設抓最新 5 頁列表的新文章，給 keywords 時加抓關鍵字搜尋結果（逗號分隔）。" +
				"完成後用 tos_forum_search／tos_forum_get 查詢；summary.errors 為個別失敗原因。",
			InputSchema: obj(map[string]any{
				"thread":       strProp("只刷新單一討論串（編號或巴哈網址；抓全部回文）"),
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

func mcpForumSearch(ctx context.Context, api *toolapi.API, args map[string]any) (any, error) {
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
	typ := strings.TrimSpace(argStr(args, "type"))
	if argBool(args, "live") {
		return liveForumSearch(ctx, query, typ, limit)
	}
	hits, expanded, err := api.ForumSearch(query, typ, limit)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"count": len(hits),
		"hits":  hits,
		"note":  "內文為摘要片段；全文（含回文）用 tos_forum_get（thread=編號）。",
	}
	if len(expanded) > 0 {
		out["expanded_card_ids"] = expanded
		out["note"] = "查詢含角色名，已同時以卡片編號檢索（通關隊長彙整的回文只寫編號，如「11201/54/1 排行」）；主結果已滿 limit 時展開結果可能僅部分併入。內文為摘要片段；全文（含回文）用 tos_forum_get（thread=編號）。"
	}
	if len(hits) == 0 {
		out["note"] = "站內資料庫查無結果；若這是站內尚未收錄的新詞／新簡稱／新文章，或想確認社群最近的說法，可帶 live=true 即時查巴哈站內搜尋。內文為摘要片段；全文（含回文）用 tos_forum_get（thread=編號）。"
	}
	return out, nil
}

func mcpForumGet(ctx context.Context, api *toolapi.API, args map[string]any) (any, error) {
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
	if argBool(args, "live") {
		return liveForumThread(ctx, ident, liveThreadOpts{
			MaxChars:      argInt(args, "max_chars", 6000),
			MaxReplyChars: argInt(args, "max_reply_chars", 20000),
			AllReplies:    argBool(args, "all_replies"),
			MaxPages:      argInt(args, "max_pages", 0),
		})
	}
	th, err := api.ForumThreadBounded(ident, argInt(args, "max_chars", 6000), argInt(args, "max_reply_chars", 20000), mcpResultSoftBytes)
	if err != nil {
		if _, ok := parseForumThreadIdent(ident); ok {
			return nil, fmt.Errorf("%w；若該串尚未收錄，可帶 live=true 即時從巴哈讀取", err)
		}
		return nil, err
	}
	return th, nil
}

// forumSnARe 從巴哈網址取討論串編號。
var forumSnARe = regexp.MustCompile(`snA=(\d+)`)

// parseForumThreadIdent 解析討論串編號或巴哈網址（snA=…）。
func parseForumThreadIdent(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
		return n, true
	}
	if m := forumSnARe.FindStringSubmatch(s); len(m) > 1 {
		if n, _ := strconv.ParseInt(m[1], 10, 64); n > 0 {
			return n, true
		}
	}
	return 0, false
}

// forumThreadIDArg 解析 tos_forum_refresh 的 thread 參數（編號或網址）；未提供時 ok=false。
// 有提供但型別不是字串／數字（例如 bool、object）時 bad=true——不可靜默當成
// 「沒給 thread」而改跑最新頁全量 crawl。
func forumThreadIDArg(args map[string]any) (id int64, ok bool, bad bool) {
	var s string
	if v, exists := args["thread"]; exists && v != nil {
		switch t := v.(type) {
		case string:
			s = strings.TrimSpace(t)
		case float64:
			s = strconv.FormatInt(int64(t), 10)
		case int:
			s = strconv.Itoa(t)
		default:
			return 0, false, true
		}
	}
	if s == "" {
		return 0, false, false
	}
	if id, ok := parseForumThreadIdent(s); ok {
		return id, true, false
	}
	return 0, false, true
}

func mcpForumRefresh(parent context.Context, api *toolapi.API, args map[string]any) (any, error) {
	threadID, single, bad := forumThreadIDArg(args)
	if bad {
		return nil, fmt.Errorf("thread 需為討論串編號或巴哈網址（snA=…）")
	}
	forumRefreshMu.Lock()
	defer forumRefreshMu.Unlock()
	// 與 cron（RunWeekly／RunForumHot）及 CLI 的其他刷新共用同一把資料庫層防重入鎖：
	// 背景刷新正在匯入時不要再開第二個可寫連線一起抓網路、互搶 SQLite 交易。
	releaseLock, lerr := acquireForumRefreshLock(api.DB.Path())
	if lerr != nil {
		return nil, lerr
	}
	defer releaseLock()
	d, err := db.Open(api.DB.Path())
	if err != nil {
		return nil, fmt.Errorf("開啟資料庫（可寫）: %w", err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	im := &forum.Importer{DB: d, Client: newForumClient()}
	if single {
		th, err := im.ImportOne(ctx, threadID)
		if err != nil {
			return nil, err
		}
		note := fmt.Sprintf("已刷新討論串（第一樓＋回文 %d 則）並更新本機資料庫；用 tos_forum_get 讀取。", th.RepliesStored)
		if th.RepliesPartial {
			note = fmt.Sprintf("已刷新討論串，但回文抓取中途失敗，只收錄部分回文（已存 %d 則，其餘樓層可能缺漏；可稍後再試）。用 tos_forum_get 讀取。", th.RepliesStored)
		}
		return map[string]any{
			"thread": th,
			"note":   note,
		}, nil
	}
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

// acquireForumRefreshLock 取得與 cron／CLI 其他刷新共用的資料庫層防重入鎖
// （比照 mcpExtremeRefresh）；鎖檔 busy 時回友善訊息，其他錯誤保留原始原因。
func acquireForumRefreshLock(dbPath string) (func(), error) {
	releaseLock, lerr := refresh.AcquireLock(dbPath + ".refresh.lock")
	if lerr != nil {
		if strings.Contains(lerr.Error(), "已在執行中") || strings.Contains(lerr.Error(), "鎖檔競爭") {
			return nil, fmt.Errorf("已有背景刷新（排程）或其他重新整理正在執行，請稍後再試")
		}
		return nil, fmt.Errorf("無法取得刷新鎖：%w", lerr)
	}
	return releaseLock, nil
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
