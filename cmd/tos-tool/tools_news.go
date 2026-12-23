// 官方網站消息 MCP 工具（tos_official_news）：查詢神魔之塔官網公告／新聞稿／
// 版本更新等官方消息（含每週「慶祝活動」）。
// 預設讀站內資料庫（不連外網）；帶 live:true 時直接呼叫官方公開 API（列表／單篇
// 各 1 個請求，60 秒快取＋最小間隔節流），由模型自行判斷何時需要最新資料。
// 回應會讓 agent 知道資料更新時間：站內資料庫回應附資料庫最後同步時間
// （data_synced_at／data_synced_ago／data_synced_age_minutes／data_full_synced_at，
// 取自 meta official_news_sync_at／full_at），live 回應附即時查詢時間（fetched_at）；
// note 也寫明同一時間，讓模型據此判斷要不要改帶 live:true。
// 註冊於 tools.go 的 mcpTools（append officialNewsMCPTools(api)），本檔可獨立測試。
package main

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/officialnews"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

const (
	officialNewsDefaultLimit = 8
	officialNewsMaxLimit     = 30
	officialNewsMaxTextRunes = 12000
)

// officialNewsTZ 是官方網站公告使用的時區（台灣時間 UTC+8；用 FixedZone
// 免依賴系統 tzdata，台灣時區（SGT）換日）。
var officialNewsTZ = time.FixedZone("UTC+8", 8*3600)

const officialNewsDescription = "神魔之塔官方網站（towerofsaviors.com）的官方消息：公告（含每週「慶祝活動」）、新聞稿、版本更新、遊戲新聞、綜合公告等全部官方分類，2008 年至今約 3,400 篇。" +
	"預設讀站內資料庫（不連外網；背景依官方發佈時段排程同步，每週 diff 對帳一次），回應會附站內資料庫最後同步時間（data_synced_at 台灣時間、data_synced_ago 距今多久；完整對帳時間 data_full_synced_at）。" +
	"不帶 id 時列出最新消息（可用 category、query、since、limit 篩選／搜尋）；帶 id 回傳單篇全文（純文字，過長會截斷）。" +
	"live=true 會直接呼叫官方網站公開 API 即時取得最新資料（單次查詢 1 個請求、60 秒快取、自動節流；回應附即時查詢時間 fetched_at）——當 data_synced_ago 已明顯過時（例如距上次同步數小時、可能已過官方發佈時段）、使用者問「剛剛／今天」發佈的消息、或站內查不到最新一篇時才用，平常不要帶。" +
	"使用者問本週慶祝活動、最新版本更新內容、新角色／新關卡／合作活動公告、維護或系統公告時先查這裡；回答時可用 data_synced_at／data_synced_ago（即時查詢用 fetched_at）說明資料時效；" +
	"引用時務必附上原文 url（官網連結）並說明內容出自官網公告；日期時間為台灣時間（UTC+8）。"

// officialNewsNoteBody 是站內資料庫回應 note 的固定說明；實際 note 前面會再接上
// 資料庫最後同步時間（見 officialNewsDBNote），讓 agent 知道資料更新時間。
const officialNewsNoteBody = "資料來自神魔之塔官方網站（https://towerofsaviors.com/）公告；站內資料庫依官方發佈時段排程增量同步（週四 17:00 新聞稿、週五 18:00 前後慶祝活動等，平日亦會檢查）、每週完整對帳一次，最新文章可能尚未入庫——需要最新資料時可帶 live=true 即時查詢官方。日期時間為台灣時間（UTC+8）。引用時務必附上 url 原文連結。"

// officialNewsLiveNoteBody 是即時查詢回應 note 的固定說明；實際 note 前面會再接上
// 即時查詢時間（見 officialNewsLiveNote）。
const officialNewsLiveNoteBody = "此為即時查詢神魔之塔官方網站公開 API 的結果（尚未寫入站內資料庫，站內頁面可能還查不到）。日期時間為台灣時間（UTC+8）。引用時務必附上 url 原文連結。"

// officialNewsLiveOpts 是 live 查詢用的 officialnews.Options（測試覆寫 BaseURL）。
var officialNewsLiveOpts = officialnews.Options{}

// 以下 var 供測試覆寫：live 查詢逾時、結果快取 TTL、兩次 live 呼叫的最小間隔、
// 排隊等待上限、時鐘。
var (
	officialNewsLiveTimeout        = 30 * time.Second
	officialNewsLiveCacheTTL       = 60 * time.Second
	officialNewsLiveMinGap         = 500 * time.Millisecond
	officialNewsLiveAcquireTimeout = 20 * time.Second
	officialNewsLiveNow            = time.Now
)

// officialNewsNow 是站內資料庫資料時效（data_synced_ago／data_synced_age_minutes／
// 同步說明句）計算用的時鐘；測試可覆寫。
var officialNewsNow = time.Now

type officialNewsLiveCacheEntry struct {
	resp    any
	expires time.Time
}

var (
	officialNewsLiveMu       sync.Mutex
	officialNewsLiveSem      = make(chan struct{}, 1) // 序列化所有 live 上游請求（容量 1）
	officialNewsLiveCache    = map[string]officialNewsLiveCacheEntry{}
	officialNewsLiveLastCall time.Time
)

// officialNewsMCPTools 回傳官方網站消息的 MCP 工具。
func officialNewsMCPTools(api *toolapi.API) []mcp.Tool {
	return []mcp.Tool{
		{
			Name:        "tos_official_news",
			ReadOnly:    true,
			Description: officialNewsDescription,
			InputSchema: obj(map[string]any{
				"id":       intProp("官方消息 id（WordPress post ID）；提供時回傳該篇全文，忽略其他篩選"),
				"query":    strProp("關鍵字搜尋標題與內文（可多詞，全部需命中）"),
				"category": strProp("分類篩選：慶祝活動｜公告｜新聞稿｜版本更新｜遊戲新聞｜綜合公告｜特別公告｜系統公告｜十萬個為神魔｜故事｜公會任務排行榜…"),
				"since":    strProp("只列此日期之後發佈的消息（YYYY-MM-DD，台灣時間；或 RFC3339）"),
				"limit":    intProp("回傳筆數（預設 8，上限 30）"),
				"live":     boolProp("是否即時呼叫官方網站 API（預設 false：讀站內資料庫，不連外網）。只在需要比資料庫更新的內容時才設 true；每次呼叫 1 個請求，結果快取 60 秒。"),
			}),
			// 用 ContextHandler 才能把 MCP 逾時／client 斷線傳進 live 查詢與排隊等待（可取消）。
			ContextHandler: func(ctx context.Context, args map[string]any) (any, error) {
				return mcpOfficialNews(ctx, api, args)
			},
		},
	}
}

// officialNewsDate 把 UTC RFC3339 轉成台灣時間「YYYY-MM-DD HH:MM」。
func officialNewsDate(utc string) string {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(utc))
	if err != nil {
		return utc
	}
	return t.In(officialNewsTZ).Format("2006-01-02 15:04")
}

// parseOfficialNewsSince 解析 since 參數：YYYY-MM-DD（台灣時間當日 00:00）或
// RFC3339；回傳 UTC RFC3339（給 DB 的 published_at >= 比較用）。
func parseOfficialNewsSince(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, officialNewsTZ); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	return "", fmt.Errorf("since 需為 YYYY-MM-DD 或 RFC3339（收到 %q）", s)
}

// parseOfficialNewsID 嚴格解析 id 參數：未提供（或 nil／空字串）回 (0, false, nil)；
// 有提供就必須是正整數（整數或純數字字串），否則回錯——不可靜默落入列表模式。
func parseOfficialNewsID(args map[string]any) (int64, bool, error) {
	raw, ok := args["id"]
	if !ok || raw == nil {
		return 0, false, nil
	}
	bad := func() (int64, bool, error) {
		return 0, true, fmt.Errorf("id 需為正整數（收到 %v）；不帶 id 才會列出最新消息", raw)
	}
	var n int64
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) || v < 0 || v > math.MaxInt64 {
			return bad()
		}
		n = int64(v)
	case int:
		n = int64(v)
	case int64:
		n = v
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, false, nil
		}
		p, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return bad()
		}
		n = p
	default:
		return bad()
	}
	if n <= 0 {
		return bad()
	}
	return n, true, nil
}

// officialNewsLiveAcquire 取得 live 上游請求的執行權：排隊最多等
// officialNewsLiveAcquireTimeout，或隨 ctx 取消（MCP 工具逾時／client 斷線）放棄，
// 避免一個慢請求讓其他呼叫無限堆積（比照 forumLiveAcquire）。
func officialNewsLiveAcquire(ctx context.Context) error {
	select {
	case officialNewsLiveSem <- struct{}{}:
		return nil
	default:
	}
	waitCtx := ctx
	var cancel context.CancelFunc
	if officialNewsLiveAcquireTimeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, officialNewsLiveAcquireTimeout)
		defer cancel()
	}
	select {
	case officialNewsLiveSem <- struct{}{}:
		return nil
	case <-waitCtx.Done():
		if err := ctx.Err(); err != nil {
			return err
		}
		return fmt.Errorf("官方消息即時查詢目前有其他請求在進行中，請稍後再試")
	}
}

func officialNewsLiveRelease() { <-officialNewsLiveSem }

// officialNewsLiveDo 執行一次 live 查詢：同 key 在快取 TTL（60 秒）內直接回上次結果、
// 不重複打官方 API；所有 live 呼叫序列化並維持最小間隔，避免連續呼叫造成官方壓力。
// fn 取得的 ctx 帶呼叫端 ctx（可取消，逾時另由 fn 加 officialNewsLiveTimeout）；
// 排隊、節流等待都會隨 ctx 取消而立即返回。錯誤不快取。
func officialNewsLiveDo(ctx context.Context, key string, fn func(context.Context) (any, error)) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := officialNewsLiveNow()
	officialNewsLiveMu.Lock()
	if e, ok := officialNewsLiveCache[key]; ok && now.Before(e.expires) {
		resp := e.resp
		officialNewsLiveMu.Unlock()
		return resp, nil
	}
	officialNewsLiveMu.Unlock()

	if err := officialNewsLiveAcquire(ctx); err != nil {
		return nil, err
	}
	defer officialNewsLiveRelease()

	now = officialNewsLiveNow()
	officialNewsLiveMu.Lock()
	if e, ok := officialNewsLiveCache[key]; ok && now.Before(e.expires) {
		resp := e.resp
		officialNewsLiveMu.Unlock()
		return resp, nil
	}
	wait := officialNewsLiveMinGap - now.Sub(officialNewsLiveLastCall)
	officialNewsLiveMu.Unlock()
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
	now = officialNewsLiveNow()
	officialNewsLiveMu.Lock()
	officialNewsLiveLastCall = now
	if err == nil {
		for k, e := range officialNewsLiveCache {
			if !now.Before(e.expires) {
				delete(officialNewsLiveCache, k)
			}
		}
		if officialNewsLiveCacheTTL > 0 {
			officialNewsLiveCache[key] = officialNewsLiveCacheEntry{resp: resp, expires: now.Add(officialNewsLiveCacheTTL)}
		}
	}
	officialNewsLiveMu.Unlock()
	return resp, err
}

func mcpOfficialNews(ctx context.Context, api *toolapi.API, args map[string]any) (any, error) {
	id, hasID, err := parseOfficialNewsID(args)
	if err != nil {
		return nil, err
	}
	live := argBool(args, "live")
	if hasID {
		if live {
			return officialNewsLiveGet(ctx, id)
		}
		return officialNewsDBGet(api, id)
	}
	category := strings.TrimSpace(argStr(args, "category"))
	query := strings.TrimSpace(argStr(args, "query"))
	sinceRaw := strings.TrimSpace(argStr(args, "since"))
	since, err := parseOfficialNewsSince(sinceRaw)
	if err != nil {
		return nil, err
	}
	limit := argInt(args, "limit", officialNewsDefaultLimit)
	if limit <= 0 {
		limit = officialNewsDefaultLimit
	}
	if limit > officialNewsMaxLimit {
		limit = officialNewsMaxLimit
	}
	if live {
		return officialNewsLiveList(ctx, api, category, query, since, limit)
	}
	return officialNewsDBList(api, category, query, since, limit)
}

// officialNewsSyncMeta 讀取站內資料庫官方消息的同步時間（meta official_news_sync_at／
// official_news_full_at，UTC RFC3339）。api 為 nil 或沒有紀錄時回空字串。
func officialNewsSyncMeta(api *toolapi.API) (syncAt, fullAt string) {
	if api == nil || api.DB == nil {
		return "", ""
	}
	syncAt, _, _ = api.DB.GetMeta(officialnews.MetaSyncAt)
	fullAt, _, _ = api.DB.GetMeta(officialnews.MetaFullAt)
	return strings.TrimSpace(syncAt), strings.TrimSpace(fullAt)
}

// officialNewsAgo 把距今時間轉成「剛剛／N 分鐘前／N 小時前／N 天前」。
func officialNewsAgo(d time.Duration) string {
	if d < time.Minute {
		return "剛剛"
	}
	if d < time.Hour {
		return fmt.Sprintf("%d 分鐘前", int(d/time.Minute))
	}
	if d < 48*time.Hour {
		return fmt.Sprintf("%d 小時前", int(d/time.Hour))
	}
	return fmt.Sprintf("%d 天前", int(d/(24*time.Hour)))
}

// officialNewsNowParts 把時間拆成台灣時間「YYYY-MM-DD HH:MM」與 UTC RFC3339。
func officialNewsNowParts(now time.Time) (tw, utc string) {
	return now.In(officialNewsTZ).Format("2006-01-02 15:04"), now.UTC().Format(time.RFC3339)
}

// officialNewsDBSnapshot 是站內資料庫單一回應的時效快照：meta（最後同步／完整對帳
// 時間）與現在時間都只讀一次，note 的說明句與 data_synced_* 欄位同源，避免同一份
// 回應裡 note 說「5 小時前」而 data_synced_ago 說「剛剛」（例如 cron 剛好在兩次讀取
// 之間提交 meta，或兩次讀時鐘跨過分鐘／天界線）。
type officialNewsDBSnapshot struct {
	syncAt, fullAt string
	syncParsed     bool // syncAt 可解析為 RFC3339（才計算距今）
	age            time.Duration
}

func officialNewsDBSnapshotNow(api *toolapi.API) officialNewsDBSnapshot {
	syncAt, fullAt := officialNewsSyncMeta(api)
	s := officialNewsDBSnapshot{syncAt: syncAt, fullAt: fullAt}
	if syncAt != "" {
		if t, err := time.Parse(time.RFC3339, syncAt); err == nil {
			s.syncParsed = true
			age := officialNewsNow().Sub(t)
			if age < 0 {
				age = 0
			}
			s.age = age
		}
	}
	return s
}

// freshness 回傳站內資料庫回應的資料更新時間欄位（沒有紀錄時回空 map）：
//
//	data_synced_at          站內資料庫最後同步時間（台灣時間 YYYY-MM-DD HH:MM）
//	data_synced_at_utc      同上（UTC RFC3339，meta 原值）
//	data_synced_ago         距今（剛剛／N 分鐘前／N 小時前／N 天前）
//	data_synced_age_minutes 距今分鐘數（整數，>=0）
//	data_full_synced_at     最近一次完整對帳時間（台灣時間）
func (s officialNewsDBSnapshot) freshness() map[string]any {
	out := map[string]any{}
	if s.syncAt != "" {
		out["data_synced_at"] = officialNewsDate(s.syncAt)
		out["data_synced_at_utc"] = s.syncAt
		if s.syncParsed {
			out["data_synced_ago"] = officialNewsAgo(s.age)
			out["data_synced_age_minutes"] = int(s.age / time.Minute)
		}
	}
	if s.fullAt != "" {
		out["data_full_synced_at"] = officialNewsDate(s.fullAt)
	}
	return out
}

// sentence 是 note 開頭的資料更新時間說明（給 agent 判斷資料時效）。
func (s officialNewsDBSnapshot) sentence() string {
	if s.syncAt == "" {
		if s.fullAt != "" {
			return fmt.Sprintf("站內資料庫缺少最後同步時間紀錄（最近一次完整對帳：%s 台灣時間）。", officialNewsDate(s.fullAt))
		}
		return "站內資料庫尚無同步紀錄（可能尚未同步過）。"
	}
	var b strings.Builder
	if s.syncParsed {
		fmt.Fprintf(&b, "站內資料庫最後同步：%s（台灣時間，%s）", officialNewsDate(s.syncAt), officialNewsAgo(s.age))
	} else {
		fmt.Fprintf(&b, "站內資料庫最後同步：%s", s.syncAt)
	}
	if s.fullAt != "" {
		fmt.Fprintf(&b, "；最近一次完整對帳：%s（台灣時間）", officialNewsDate(s.fullAt))
	}
	b.WriteString("。")
	return b.String()
}

// note 是站內資料庫回應的 note：資料更新時間＋固定說明。
func (s officialNewsDBSnapshot) note() string { return s.sentence() + officialNewsNoteBody }

// noteEmpty 是站內資料庫查無資料時的 note。
func (s officialNewsDBSnapshot) noteEmpty() string {
	return "查無符合的官方消息：可放寬 category／since／query，或先不帶篩選列出最新消息。" + s.note()
}

// officialNewsFreshness／officialNewsSyncSentence／officialNewsDBNote／
// officialNewsDBNoteEmpty 是單次呼叫用的便利包裝（各自取一次快照）；會同時輸出
// note 與 data_synced_* 欄位的回應必須改用 officialNewsDBSnapshotNow 取同一份快照。
func officialNewsFreshness(api *toolapi.API) map[string]any {
	return officialNewsDBSnapshotNow(api).freshness()
}

func officialNewsSyncSentence(api *toolapi.API) string {
	return officialNewsDBSnapshotNow(api).sentence()
}

func officialNewsDBNote(api *toolapi.API) string {
	return officialNewsDBSnapshotNow(api).note()
}

func officialNewsDBNoteEmpty(api *toolapi.API) string {
	return officialNewsDBSnapshotNow(api).noteEmpty()
}

// officialNewsLiveNote 是即時查詢回應的 note；fetchedTW 為即時查詢時間（台灣時間）。
func officialNewsLiveNote(fetchedTW string) string {
	if fetchedTW == "" {
		return officialNewsLiveNoteBody
	}
	return "即時查詢時間：" + fetchedTW + "（台灣時間）。" + officialNewsLiveNoteBody
}

// officialNewsLiveNoteEmpty 是即時查詢查無資料時的 note。
func officialNewsLiveNoteEmpty(fetchedTW string) string {
	return "查無符合的官方消息：可放寬 category／since／query，或先不帶篩選列出最新消息。" + officialNewsLiveNote(fetchedTW)
}

// addOfficialNewsLiveFields 在即時查詢回應加上 live 標記與查詢時間（fetched_at，
// 台灣時間；fetched_at_utc 為 UTC RFC3339），回傳台灣時間字串供 note 使用。
func addOfficialNewsLiveFields(out map[string]any, now time.Time) (fetchedTW string) {
	fetchedTW, utc := officialNewsNowParts(now)
	out["live"] = true
	out["fetched_at"] = fetchedTW
	out["fetched_at_utc"] = utc
	return fetchedTW
}

func officialNewsItemPayload(n db.OfficialNews) map[string]any {
	return map[string]any{
		"id":         n.ID,
		"title":      n.Title,
		"date":       officialNewsDate(n.PublishedAt),
		"category":   n.Category,
		"categories": n.Categories,
		"summary":    n.Summary,
		"url":        n.URL,
	}
}

// officialNewsDetailPayload 組出單篇全文的回傳 payload；note 由呼叫端依資料來源
// （站內資料庫／即時查詢）傳入；live=true 時截斷說明用即時查詢版本（文章可能尚未
// 入庫，不給站內連結），live 標記與 fetched_at 由呼叫端補上。
func officialNewsDetailPayload(n db.OfficialNews, live bool, note string) map[string]any {
	text := n.ContentText
	rs := []rune(text)
	truncated := false
	if len(rs) > officialNewsMaxTextRunes {
		text = string(rs[:officialNewsMaxTextRunes])
		truncated = true
	}
	out := map[string]any{
		"found":        true,
		"id":           n.ID,
		"title":        n.Title,
		"date":         officialNewsDate(n.PublishedAt),
		"modified":     officialNewsDate(n.ModifiedAt),
		"category":     n.Category,
		"categories":   n.Categories,
		"summary":      n.Summary,
		"url":          n.URL,
		"content_text": text,
		"image_count":  len(n.Images),
		"note":         note,
	}
	if live {
		out["live"] = true
	}
	if n.Author != "" {
		out["author"] = n.Author
	}
	if truncated {
		out["truncated"] = true
		if live {
			out["note"] = fmt.Sprintf("全文超過 %d 字已截斷；完整內容（含圖片）請見 url（即時查詢結果尚未入庫，站內頁面可能還查不到）。%s", officialNewsMaxTextRunes, note)
		} else {
			out["note"] = fmt.Sprintf("全文超過 %d 字已截斷；完整內容（含圖片）請見 url，或到 https://tos-ai.app/news/post?id=%d 閱讀。%s", officialNewsMaxTextRunes, n.ID, note)
		}
	} else if text == "" {
		out["note"] = "此篇官方消息沒有文字內容（可能是純圖片公告）；請以 url 查看官網原文。" + note
	}
	return out
}

func officialNewsDBGet(api *toolapi.API, id int64) (any, error) {
	n, ok, err := api.DB.GetOfficialNews(id)
	if err != nil {
		return nil, err
	}
	snap := officialNewsDBSnapshotNow(api) // 一次快照：note 與時效欄位同源
	if !ok {
		out := map[string]any{
			"found": false,
			"id":    id,
			"note":  snap.sentence() + fmt.Sprintf("找不到官方消息 #%d（可能尚未同步或已下架）；可先不帶 id 列出最新消息，或用 query 關鍵字搜尋；需要最新資料時可帶 live=true 即時查詢官方。", id),
		}
		for k, v := range snap.freshness() {
			out[k] = v
		}
		return out, nil
	}
	out := officialNewsDetailPayload(n, false, snap.note())
	for k, v := range snap.freshness() {
		out[k] = v
	}
	return out, nil
}

func officialNewsLiveGet(ctx context.Context, id int64) (any, error) {
	key := fmt.Sprintf("get:%d", id)
	return officialNewsLiveDo(ctx, key, func(ctx context.Context) (any, error) {
		ctx, cancel := context.WithTimeout(ctx, officialNewsLiveTimeout)
		defer cancel()
		n, ok, err := officialnews.LivePost(ctx, officialNewsLiveOpts, id)
		if err != nil {
			return nil, fmt.Errorf("即時查詢官方網站失敗（#%d）：%w；可改用不帶 live 的站內資料庫查詢", id, err)
		}
		now := officialNewsLiveNow()
		tw, _ := officialNewsNowParts(now)
		if !ok {
			out := map[string]any{
				"found": false,
				"id":    id,
				"note":  fmt.Sprintf("官方網站查無官方消息 #%d（可能已下架或 id 有誤）；可先不帶 id 列出最新消息（可帶 live=true），或用 query 關鍵字搜尋。", id) + officialNewsLiveNote(tw),
			}
			addOfficialNewsLiveFields(out, now)
			return out, nil
		}
		out := officialNewsDetailPayload(n, true, officialNewsLiveNote(tw))
		addOfficialNewsLiveFields(out, now)
		return out, nil
	})
}

func officialNewsDBList(api *toolapi.API, category, query, since string, limit int) (any, error) {
	rows, total, err := api.DB.ListOfficialNews(db.OfficialNewsFilter{
		Category: category,
		Query:    query,
		Since:    since,
		Limit:    limit,
	})
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(rows))
	for _, n := range rows {
		items = append(items, officialNewsItemPayload(n))
	}
	snap := officialNewsDBSnapshotNow(api) // 一次快照：note 與時效欄位同源
	out := map[string]any{
		"count": len(items),
		"total": total,
		"items": items,
		"note":  snap.note(),
	}
	for k, v := range snap.freshness() {
		out[k] = v
	}
	if len(items) == 0 {
		out["note"] = snap.noteEmpty()
	}
	if category == "" && query == "" && since == "" {
		if cats, cerr := api.DB.OfficialNewsCategories(); cerr == nil && len(cats) > 0 {
			names := make([]string, 0, len(cats))
			for _, c := range cats {
				names = append(names, fmt.Sprintf("%s(%d)", c.Name, c.Count))
			}
			out["categories"] = names
		}
	}
	return out, nil
}

func officialNewsLiveList(ctx context.Context, api *toolapi.API, category, query, since string, limit int) (any, error) {
	key := fmt.Sprintf("list:c=%s|q=%s|s=%s|l=%d", category, strings.ToLower(query), since, limit)
	return officialNewsLiveDo(ctx, key, func(ctx context.Context) (any, error) {
		ctx, cancel := context.WithTimeout(ctx, officialNewsLiveTimeout)
		defer cancel()
		res, err := officialnews.LiveList(ctx, officialNewsLiveOpts, officialnews.LiveQuery{
			Category: category,
			Query:    query,
			Since:    since,
			Limit:    limit,
		})
		if err != nil {
			return nil, fmt.Errorf("即時查詢官方網站失敗：%w；可改用不帶 live 的站內資料庫查詢", err)
		}
		now := officialNewsLiveNow()
		tw, _ := officialNewsNowParts(now)
		items := make([]map[string]any, 0, len(res.Items))
		for _, n := range res.Items {
			items = append(items, officialNewsItemPayload(n))
		}
		out := map[string]any{
			"count": len(items),
			"total": res.Found,
			"items": items,
			"note":  officialNewsLiveNote(tw),
		}
		addOfficialNewsLiveFields(out, now)
		if len(items) == 0 {
			out["note"] = officialNewsLiveNoteEmpty(tw)
		}
		if category == "" && query == "" && since == "" && api != nil {
			if cats, cerr := api.DB.OfficialNewsCategories(); cerr == nil && len(cats) > 0 {
				names := make([]string, 0, len(cats))
				for _, c := range cats {
					names = append(names, fmt.Sprintf("%s(%d)", c.Name, c.Count))
				}
				out["categories"] = names
			}
		}
		return out, nil
	})
}
