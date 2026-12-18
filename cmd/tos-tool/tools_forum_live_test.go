// 巴哈即時查詢（tos_forum_search／tos_forum_get 的 live=true）測試。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/forum"
)

// resetForumLive 重置 live 快取、節流與共用 client 狀態，並在測試結束還原。
// 本檔測試不可 t.Parallel（會覆寫套件層級的 forumLive* 變數與 newForumClient）。
func resetForumLive(t *testing.T) {
	t.Helper()
	oldGap, oldTTL, oldNow := forumLiveMinGap, forumLiveCacheTTL, forumLiveNow
	oldTimeout, oldGetTimeout, oldAcquire := forumLiveTimeout, forumLiveGetTimeout, forumLiveAcquireTimeout
	oldMaxEntries := forumLiveCacheMaxEntries
	forumLiveMinGap = 0
	forumLiveNow = time.Now
	forumLiveMu.Lock()
	forumLiveCache = map[forumLiveKey]forumLiveCacheEntry{}
	forumLiveLastCall = time.Time{}
	forumLiveMu.Unlock()
	resetSharedForumLiveClient()
	t.Cleanup(func() {
		forumLiveMinGap, forumLiveCacheTTL, forumLiveNow = oldGap, oldTTL, oldNow
		forumLiveTimeout, forumLiveGetTimeout, forumLiveAcquireTimeout = oldTimeout, oldGetTimeout, oldAcquire
		forumLiveCacheMaxEntries = oldMaxEntries
		forumLiveMu.Lock()
		forumLiveCache = map[forumLiveKey]forumLiveCacheEntry{}
		forumLiveLastCall = time.Time{}
		forumLiveMu.Unlock()
		resetSharedForumLiveClient()
	})
}

// useForumLiveServer 把 newForumClient 指到測試站台（桌面版搜尋與手機版文章共用同一個 srv）。
func useForumLiveServer(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	old := newForumClient
	newForumClient = func() *forum.Client {
		return &forum.Client{HTTP: srv.Client(), Base: srv.URL, APIBase: srv.URL, MinInterval: 0}
	}
	// 共用 client 例項必須重建，才會拿到指向測試站台的新 newForumClient。
	resetSharedForumLiveClient()
	t.Cleanup(func() {
		newForumClient = old
		resetSharedForumLiveClient()
	})
}

// apiSearchItemJSON 產生一筆巴哈站內搜尋 API 的主結果（第一樓）。
func apiSearchItemJSON(id int64, sub string) string {
	html := fmt.Sprintf(`摘要 <span class="search-result_keyword">拉普牌</span> %d`, id)
	return fmt.Sprintf(`{"sn":%d,"snA":%d,"title":"標題 %d","content":"摘要 拉普牌 %d","contentHtml":%q,"author":"u%d","subbtitle":%q,"time":"2026-12-08","gp":2,"floor":1,"articleType":"firstFloor","related":[]}`,
		id, id, id, id, html, id, sub)
}

// webSearchPageJSON 產生一頁巴哈站內搜尋 API 回應（count 筆，主結果總筆數 total，snA 從 idBase 起）。
// sub 決定每筆的子板名稱（nil＝攻略心得）。
func webSearchPageJSON(total, count int, idBase int64, sub func(i int) string) string {
	if sub == nil {
		sub = func(int) string { return "攻略心得" }
	}
	var b strings.Builder
	fmt.Fprintf(&b, `{"data":{"result":[`)
	for i := 0; i < count; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(apiSearchItemJSON(idBase+int64(i), sub(i)))
	}
	fmt.Fprintf(&b, `],"total":%d,"totalPage":%d,"currentPage":1,"keyword":"q","bsn":23805}}`, total, (total+forum.WebSearchPageSize-1)/forum.WebSearchPageSize)
	return b.String()
}

// webSearchPageLongJSON 產生 count 筆超長標題／摘要的搜尋結果頁（測輸出大小預算）。
func webSearchPageLongJSON(total, count int, idBase int64) string {
	var b strings.Builder
	title := strings.Repeat("題", 250)
	snippet := strings.Repeat("測", 500)
	fmt.Fprintf(&b, `{"data":{"result":[`)
	for i := 0; i < count; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		id := idBase + int64(i)
		fmt.Fprintf(&b, `{"sn":%d,"snA":%d,"title":%q,"contentHtml":%q,"author":"u%d","subbtitle":"攻略心得","time":"2026-12-08","gp":2,"floor":1,"articleType":"firstFloor","related":[]}`,
			id, id, fmt.Sprintf("%s %d", title, id), snippet, id)
	}
	fmt.Fprintf(&b, `],"total":%d,"totalPage":%d,"currentPage":1,"keyword":"q","bsn":23805}}`, total, (total+forum.WebSearchPageSize-1)/forum.WebSearchPageSize)
	return b.String()
}

func TestForumLiveSearchTool(t *testing.T) {
	resetForumLive(t)
	api, _ := testQueryAPI(t)
	current := time.Date(2026, 12, 18, 3, 30, 0, 0, time.UTC) // 台灣時間 11:30
	forumLiveNow = func() time.Time { return current }

	var mu sync.Mutex
	searchReqs := [][2]string{}
	reqCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(searchReqs)
	}
	useForumLiveServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/forum/v2/search.php" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query().Get("q")
		page := r.URL.Query().Get("page")
		mu.Lock()
		searchReqs = append(searchReqs, [2]string{q, page})
		mu.Unlock()
		switch q {
		case "拉普牌 時光牌":
			if page == "1" {
				fmt.Fprint(w, webSearchPageJSON(25, 20, 8000, nil))
			} else {
				fmt.Fprint(w, webSearchPageJSON(25, 5, 9000, nil))
			}
		case "莎士比亞牌":
			// 兩個回文主結果（floor 59、131）＋第一筆的同串相關命中（floor 93）→ 共 3 筆、total 2。
			fmt.Fprint(w, `{"data":{"total":2,"totalPage":1,"currentPage":1,"keyword":"莎士比亞牌","bsn":23805,"result":[`+
				`{"sn":4252107,"snA":732464,"title":"RE:【討論】彙整","content":"莎士比亞牌好強","contentHtml":"<span class=\"search-result_keyword\">莎士比亞牌</span>好強 可以減傷90%","author":"HongRenChen","subbtitle":"綜合討論","time":"2026-12-15","gp":3,"floor":59,"articleType":"reply","related":[`+
				`{"sn":4252260,"snA":732464,"title":"RE:【討論】彙整","content":"11263火城之內 59莎士比亞牌 1排行榜","contentHtml":"11263火城之內 59<span class=\"search-result_keyword\">莎士比亞牌</span> 1排行榜","author":"daniel88314","subbtitle":"綜合討論","time":"2026-12-17","gp":5,"floor":93,"articleType":"reply","related":[]}]},`+
				`{"sn":4252108,"snA":730958,"title":"RE:【討論】命運","content":"莎士比亞牌真的好強","contentHtml":"<span class=\"search-result_keyword\">莎士比亞牌</span>真的好強","author":"HongRenChen","subbtitle":"綜合討論","time":"2026-07-17","gp":7,"floor":131,"articleType":"reply","related":[]}]}}`)
		case "查無此簡稱":
			fmt.Fprint(w, `{"data":{"result":[],"total":0,"totalPage":0,"currentPage":1,"keyword":"查無此簡稱","bsn":23805}}`)
		case "混合":
			// 第 1 頁：前 10 筆「討論」、後 10 筆「攻略心得」；第 2 頁：前 5 筆「討論」、後 15 筆「攻略心得」。
			if page == "1" {
				fmt.Fprint(w, webSearchPageJSON(40, 20, 8100, func(i int) string {
					if i < 10 {
						return "討論"
					}
					return "攻略心得"
				}))
			} else {
				fmt.Fprint(w, webSearchPageJSON(40, 20, 8200, func(i int) string {
					if i < 5 {
						return "討論"
					}
					return "攻略心得"
				}))
			}
		case "第二頁失敗":
			if page == "1" {
				fmt.Fprint(w, webSearchPageJSON(40, 20, 8300, nil))
			} else {
				http.Error(w, "boom", http.StatusInternalServerError)
			}
		case "很長":
			switch page {
			case "1":
				fmt.Fprint(w, webSearchPageLongJSON(50, 20, 8400))
			case "2":
				fmt.Fprint(w, webSearchPageLongJSON(50, 20, 8500))
			default:
				fmt.Fprint(w, webSearchPageLongJSON(50, 10, 8600))
			}
		default:
			http.NotFound(w, r)
		}
	})
	tools := forumMCPTools(api)
	search := findForumTool(tools, "tos_forum_search")

	// limit 25 → 抓 2 頁（每頁 20 筆），合計 25 筆；live 標記、總筆數、時間與 note。
	raw, err := callForumCtx(t, search, context.Background(), map[string]any{"query": "拉普牌 時光牌", "live": true, "limit": float64(25)})
	if err != nil {
		t.Fatalf("live search: %v", err)
	}
	m := raw.(map[string]any)
	if m["live"] != true || m["total"] != 25 || m["count"] != 25 || m["fetched_at"] != "2026-12-18 11:30" || m["fetched_at_utc"] != "2026-12-18T03:30:00Z" {
		t.Fatalf("live search 回應 = %v", m)
	}
	if !strings.Contains(m["note"].(string), "即時查詢巴哈") {
		t.Errorf("note = %q", m["note"])
	}
	hits := m["hits"].([]forum.SearchHit)
	if len(hits) != 25 || hits[0].ThreadID != 8000 || hits[0].Snippet != "摘要 【拉普牌】 8000" || hits[0].SubBoard != "攻略心得" {
		t.Fatalf("hits[0] = %+v（共 %d 筆）", hits[0], len(hits))
	}
	if hits[24].ThreadID != 9004 {
		t.Errorf("第二頁最後一筆 = %+v", hits[24])
	}
	mu.Lock()
	if len(searchReqs) != 2 || searchReqs[0] != [2]string{"拉普牌 時光牌", "1"} || searchReqs[1] != [2]string{"拉普牌 時光牌", "2"} {
		t.Fatalf("請求紀錄 = %v", searchReqs)
	}
	mu.Unlock()

	// 同參數 60 秒內回快取 → 不再打巴哈，fetched_at 仍是當初查詢時間。
	current = current.Add(30 * time.Second)
	raw2, err := callForumCtx(t, search, context.Background(), map[string]any{"query": "拉普牌 時光牌", "live": true, "limit": float64(25)})
	if err != nil {
		t.Fatal(err)
	}
	if m2 := raw2.(map[string]any); m2["count"] != 25 || m2["fetched_at"] != "2026-12-18 11:30" {
		t.Errorf("快取回應 = %v", m2)
	}
	if n := reqCount(); n != 2 {
		t.Fatalf("快取命中不應再打巴哈：請求數 %d", n)
	}

	// TTL（60 秒）到期 → 重新抓取，fetched_at 更新。
	current = time.Date(2026, 12, 18, 3, 31, 30, 0, time.UTC) // 11:31（距上次 90 秒）
	raw3, err := callForumCtx(t, search, context.Background(), map[string]any{"query": "拉普牌 時光牌", "live": true, "limit": float64(25)})
	if err != nil {
		t.Fatal(err)
	}
	if m3 := raw3.(map[string]any); m3["fetched_at"] != "2026-12-18 11:31" || m3["fetched_at_utc"] != "2026-12-18T03:31:30Z" {
		t.Errorf("TTL 到期後應重新查詢：%v", m3)
	}
	if n := reqCount(); n != 4 {
		t.Fatalf("TTL 到期應再抓 2 頁：請求數 %d", n)
	}

	// 回文命中＋related：主結果 2 筆（都是 reply、帶 floor）、巴哈標示的同串相關命中 1 筆
	// （related=true，排在主結果後）；total 只計主結果（2）、count 為回傳筆數（3）。
	before := reqCount()
	raw, err = callForumCtx(t, search, context.Background(), map[string]any{"query": "莎士比亞牌", "live": true})
	if err != nil {
		t.Fatal(err)
	}
	ms := raw.(map[string]any)
	if ms["total"] != 2 || ms["count"] != 3 {
		t.Fatalf("莎士比亞牌 total/count = %v/%v，預期 2/3", ms["total"], ms["count"])
	}
	sh := ms["hits"].([]forum.SearchHit)
	if sh[0].ThreadID != 732464 || sh[0].ArticleType != "reply" || sh[0].Floor != 59 || sh[0].Related || sh[0].Snippet != "【莎士比亞牌】好強 可以減傷90%" {
		t.Errorf("莎士比亞牌 hits[0] = %+v", sh[0])
	}
	if sh[1].ThreadID != 730958 || sh[1].Floor != 131 || sh[1].Related {
		t.Errorf("莎士比亞牌 hits[1] = %+v", sh[1])
	}
	if sh[2].ThreadID != 732464 || sh[2].Floor != 93 || !sh[2].Related || !strings.Contains(sh[2].Snippet, "59【莎士比亞牌】 1排行榜") {
		t.Errorf("莎士比亞牌 related = %+v", sh[2])
	}
	if !strings.Contains(ms["note"].(string), "related=true") || !strings.Contains(ms["note"].(string), "回文") {
		t.Errorf("note 應說明回文命中與 related：%q", ms["note"])
	}
	if reqCount() != before+1 {
		t.Errorf("莎士比亞牌 total 2 只應抓 1 頁：請求數 %d → %d", before, reqCount())
	}

	// 0 筆：total=0、hits 為空、note 提醒不要自行臆測；0 筆結果也會快取。
	raw, err = callForumCtx(t, search, context.Background(), map[string]any{"query": "查無此簡稱", "live": true})
	if err != nil {
		t.Fatal(err)
	}
	mz := raw.(map[string]any)
	if mz["live"] != true || mz["total"] != 0 || mz["count"] != 0 || len(mz["hits"].([]forum.SearchHit)) != 0 {
		t.Fatalf("0 筆回應 = %v", mz)
	}
	if !strings.Contains(mz["note"].(string), "查無") || !strings.Contains(mz["note"].(string), "不要自行臆測") {
		t.Errorf("0 筆 note = %q", mz["note"])
	}
	before = reqCount()
	if _, err := callForumCtx(t, search, context.Background(), map[string]any{"query": "查無此簡稱", "live": true}); err != nil {
		t.Fatal(err)
	}
	if reqCount() != before {
		t.Errorf("0 筆結果應快取：請求數 %d → %d", before, reqCount())
	}

	// type 過濾：預設 limit 10 仍會翻到第 2 頁找符合子板的命中（不是只看第一頁）。
	before = reqCount()
	raw, err = callForumCtx(t, search, context.Background(), map[string]any{"query": "混合", "live": true, "type": "討論"})
	if err != nil {
		t.Fatal(err)
	}
	mt := raw.(map[string]any)
	if mt["total"] != 40 || mt["count"] != 10 || mt["type_filter"] != "討論" {
		t.Fatalf("type 過濾回應 = total=%v count=%v filter=%v", mt["total"], mt["count"], mt["type_filter"])
	}
	if got := reqCount() - before; got != 2 {
		t.Errorf("type 過濾應翻 2 頁（total 40）：請求數 %d", got)
	}
	mh := mt["hits"].([]forum.SearchHit)
	if len(mh) != 10 || mh[0].SubBoard != "討論" || mh[9].SubBoard != "討論" {
		t.Errorf("type 過濾結果子板不符：%+v", mh)
	}
	// 快取鍵不含 type／limit：同 query 換 type、換 limit（仍落在同頁數）共用快取，不新增請求。
	afterMixed := reqCount()
	raw, err = callForumCtx(t, search, context.Background(), map[string]any{"query": "混合", "live": true, "type": "攻略心得", "limit": float64(10)})
	if err != nil {
		t.Fatal(err)
	}
	if mg := raw.(map[string]any); mg["total"] != 40 || mg["count"] != 10 {
		t.Errorf("type=攻略心得 回應 = total=%v count=%v", mg["total"], mg["count"])
	}
	if gh := raw.(map[string]any)["hits"].([]forum.SearchHit); gh[0].SubBoard != "攻略心得" {
		t.Errorf("type=攻略心得 第一筆 = %+v", gh[0])
	}
	raw, err = callForumCtx(t, search, context.Background(), map[string]any{"query": "混合", "live": true, "type": "討論", "limit": float64(5)})
	if err != nil {
		t.Fatal(err)
	}
	if m5 := raw.(map[string]any); m5["count"] != 5 {
		t.Errorf("limit 5 應只回 5 筆：%v", m5["count"])
	}
	if reqCount() != afterMixed {
		t.Errorf("同 query 換 type／limit 應共用快取：請求數 %d → %d", afterMixed, reqCount())
	}

	// 第 2 頁失敗：保留第 1 頁結果、標記 partial 並在 note 說明。
	raw, err = callForumCtx(t, search, context.Background(), map[string]any{"query": "第二頁失敗", "live": true, "limit": float64(25)})
	if err != nil {
		t.Fatalf("第 2 頁失敗應回部分結果：%v", err)
	}
	mp := raw.(map[string]any)
	if mp["total"] != 40 || mp["count"] != 20 || !strings.Contains(mp["note"].(string), "部分頁面抓取失敗") {
		t.Errorf("部分結果回應 = total=%v count=%v note=%q", mp["total"], mp["count"], mp["note"])
	}

	// 輸出大小預算：50 筆超長標題／摘要會被裁到 64KiB 預算內，count 與 note 如實反映。
	raw, err = callForumCtx(t, search, context.Background(), map[string]any{"query": "很長", "live": true, "limit": float64(50)})
	if err != nil {
		t.Fatal(err)
	}
	ml := raw.(map[string]any)
	lh := ml["hits"].([]forum.SearchHit)
	if len(lh) == 0 || len(lh) >= 50 || ml["count"] != len(lh) {
		t.Fatalf("輸出預算裁切：count=%v len=%d", ml["count"], len(lh))
	}
	if rawJSON, _ := json.Marshal(ml); len(rawJSON) > mcpResultSoftBytes {
		t.Errorf("序列化後 %d bytes 超過預算 %d", len(rawJSON), mcpResultSoftBytes)
	}
	if !strings.Contains(ml["note"].(string), "單次輸出大小上限") {
		t.Errorf("裁切 note = %q", ml["note"])
	}
	if n := utf8.RuneCountInString(lh[0].Title); n > 201 {
		t.Errorf("標題應裁到 200 字內：%d", n)
	}
	if n := utf8.RuneCountInString(lh[0].Snippet); n > 401 {
		t.Errorf("摘要應裁到 400 字內：%d", n)
	}

	// live:false（或字串 "false"）→ 讀站內 DB，不打巴哈；查無結果的 note 提示可帶 live=true。
	before = reqCount()
	out, err := callForumCtx(t, search, context.Background(), map[string]any{"query": "查無此詞", "live": false})
	if err != nil {
		t.Fatal(err)
	}
	if dm := out.(map[string]any); dm["live"] != nil || !strings.Contains(dm["note"].(string), "live=true") {
		t.Errorf("DB 查無結果回應 = %v", dm)
	}
	if _, err := callForumCtx(t, search, context.Background(), map[string]any{"query": "查無此詞", "live": "false"}); err != nil {
		t.Fatal(err)
	}
	if reqCount() != before {
		t.Errorf("live:false 不應打巴哈")
	}

	// 過長 query 直接拒絕。
	if _, err := callForumCtx(t, search, context.Background(), map[string]any{"query": strings.Repeat("字", 81), "live": true}); err == nil {
		t.Error("過長 query 應回錯誤")
	}
}

func TestForumLiveSearchErrorNotCached(t *testing.T) {
	resetForumLive(t)
	api, _ := testQueryAPI(t)
	var calls int32
	var failing int32 = 1
	useForumLiveServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") == "失敗一次" {
			atomic.AddInt32(&calls, 1)
			if atomic.LoadInt32(&failing) == 1 {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
		}
		fmt.Fprint(w, webSearchPageJSON(1, 1, 8700, nil))
	})
	tools := forumMCPTools(api)
	search := findForumTool(tools, "tos_forum_search")
	_, err := callForumCtx(t, search, context.Background(), map[string]any{"query": "失敗一次", "live": true})
	if err == nil || !strings.Contains(err.Error(), "即時查詢巴哈站內搜尋失敗") {
		t.Fatalf("第 1 頁失敗應回錯：%v", err)
	}
	// c.get 對 5xx 同一次呼叫內會重試一次（兩次都失敗才回錯）。
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("5xx 重試一次：請求數 = %d，預期 2", got)
	}
	// 錯誤不快取 → 第二次呼叫會重新打巴哈並成功。
	atomic.StoreInt32(&failing, 0)
	raw, err := callForumCtx(t, search, context.Background(), map[string]any{"query": "失敗一次", "live": true})
	if err != nil {
		t.Fatalf("重試應成功：%v", err)
	}
	if m := raw.(map[string]any); m["count"] != 1 {
		t.Errorf("重試結果 = %v", m)
	}
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Errorf("失敗 2 次＋成功 1 次 = 請求數 3，實得 %d", got)
	}

	// total>0 但 API 回傳空 result（例如分頁邊界或站方資料異常）：count=0、total 仍照實回報。
	useForumLiveServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":{"result":[],"total":5,"totalPage":1,"currentPage":1,"bsn":23805}}`)
	})
	raw, err = callForumCtx(t, search, context.Background(), map[string]any{"query": "版面改動", "live": true})
	if err != nil {
		t.Fatal(err)
	}
	if m := raw.(map[string]any); m["total"] != 5 || m["count"] != 0 {
		t.Errorf("total>0 hits=0 回應 = total=%v count=%v", m["total"], m["count"])
	}
}

func TestForumLiveSearchNilAPI(t *testing.T) {
	resetForumLive(t)
	useForumLiveServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, webSearchPageJSON(1, 1, 8200, nil))
	})
	// live 路徑不碰 api：api 為 nil 也能用（例如 CLI 直接呼叫）。
	tools := forumMCPTools(nil)
	search := findForumTool(tools, "tos_forum_search")
	raw, err := callForumCtx(t, search, context.Background(), map[string]any{"query": "  拉普牌   時光牌 ", "live": true, "limit": float64(5)})
	if err != nil {
		t.Fatal(err)
	}
	if m := raw.(map[string]any); m["query"] != "拉普牌 時光牌" || m["count"] != 1 {
		t.Errorf("查詢字串應正規化空白：%v", m)
	}
}

func TestForumLiveSearchBusyAndContext(t *testing.T) {
	resetForumLive(t)
	api, _ := testQueryAPI(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseFn() // 測試提早失敗時也要放行 handler，否則 httptest.Server.Close 會卡住
	var once sync.Once
	var slowReqs int32
	useForumLiveServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&slowReqs, 1)
		if r.URL.Query().Get("q") == "慢" {
			once.Do(func() { close(started) })
			<-release
		}
		fmt.Fprint(w, webSearchPageJSON(1, 1, 8250, nil))
	})
	tools := forumMCPTools(api)
	search := findForumTool(tools, "tos_forum_search")
	forumLiveAcquireTimeout = 100 * time.Millisecond

	// 先把唯一的執行權佔住（模擬一個慢的 live 抓取）。
	slowErr := make(chan error, 1)
	go func() {
		_, err := search.ContextHandler(context.Background(), map[string]any{"query": "慢", "live": true})
		slowErr <- err
	}()
	<-started

	// 排隊超過 forumLiveAcquireTimeout → 立刻回「有其他請求在進行中」，不無限堆積。
	_, err := search.ContextHandler(context.Background(), map[string]any{"query": "急", "live": true})
	if err == nil || !strings.Contains(err.Error(), "進行中") || !strings.Contains(err.Error(), "請稍後再試") {
		t.Fatalf("排隊逾時應回忙碌錯誤：%v", err)
	}

	// 呼叫端 ctx 取消（MCP 逾時／client 斷線）→ 排隊中的請求立刻放棄。
	cctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	forumLiveAcquireTimeout = 5 * time.Second
	if _, err := search.ContextHandler(cctx, map[string]any{"query": "取消中", "live": true}); err == nil || !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Fatalf("ctx 取消應回 deadline exceeded：%v", err)
	}

	// 已取消的 ctx 不打上游。
	canceled, cancel2 := context.WithCancel(context.Background())
	cancel2()
	before := atomic.LoadInt32(&slowReqs)
	if _, err := search.ContextHandler(canceled, map[string]any{"query": "已取消", "live": true}); err == nil || !strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("已取消 ctx 應立刻回錯誤：%v", err)
	}
	if got := atomic.LoadInt32(&slowReqs); got != before {
		t.Errorf("已取消 ctx 不應打上游：請求數 %d → %d", before, got)
	}

	// 放行慢請求 → 成功，且執行權釋放後下一個請求正常。
	releaseFn()
	if err := <-slowErr; err != nil {
		t.Fatalf("慢請求應成功：%v", err)
	}
	if _, err := search.ContextHandler(context.Background(), map[string]any{"query": "快", "live": true}); err != nil {
		t.Fatalf("執行權釋放後應可查詢：%v", err)
	}
}

func TestForumLiveSearchThrottleAndConcurrency(t *testing.T) {
	resetForumLive(t)
	api, _ := testQueryAPI(t)
	var mu sync.Mutex
	starts := map[string][]time.Time{}
	var burstReqs int32
	useForumLiveServer(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		mu.Lock()
		starts[q] = append(starts[q], time.Now())
		mu.Unlock()
		if q == "併發" {
			atomic.AddInt32(&burstReqs, 1)
			time.Sleep(30 * time.Millisecond)
		}
		fmt.Fprint(w, webSearchPageJSON(1, 1, 8260, nil))
	})
	tools := forumMCPTools(api)
	search := findForumTool(tools, "tos_forum_search")
	forumLiveMinGap = 120 * time.Millisecond

	// 兩次不同查詢之間至少間隔 forumLiveMinGap（以實際請求時間戳判定，不看總耗時）。
	if _, err := search.ContextHandler(context.Background(), map[string]any{"query": "甲", "live": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := search.ContextHandler(context.Background(), map[string]any{"query": "乙", "live": true}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	tA, tB := starts["甲"][0], starts["乙"][0]
	mu.Unlock()
	if gap := tB.Sub(tA); gap < 110*time.Millisecond {
		t.Errorf("兩次 live 請求間隔 = %v，應至少約 120ms", gap)
	}

	// 併發同鍵查詢：序列化＋第二層快取檢查 → 只打 1 次上游，全部拿到結果。
	var wg sync.WaitGroup
	errs := make(chan error, 5)
	counts := make(chan int, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := search.ContextHandler(context.Background(), map[string]any{"query": "併發", "live": true})
			if err != nil {
				errs <- err
				return
			}
			counts <- out.(map[string]any)["count"].(int)
		}()
	}
	wg.Wait()
	close(errs)
	close(counts)
	for err := range errs {
		t.Errorf("併發查詢失敗：%v", err)
	}
	if got := atomic.LoadInt32(&burstReqs); got != 1 {
		t.Errorf("同鍵併發應只打 1 次上游：%d", got)
	}
	n := 0
	for c := range counts {
		n++
		if c != 1 {
			t.Errorf("併發結果 count = %d", c)
		}
	}
	if n != 5 {
		t.Errorf("應有 5 個成功結果，實得 %d", n)
	}
}

func TestForumLiveCacheLimits(t *testing.T) {
	resetForumLive(t)
	api, _ := testQueryAPI(t)
	current := time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC)
	forumLiveNow = func() time.Time { return current }
	var mu sync.Mutex
	reqs := map[string]int{}
	useForumLiveServer(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		mu.Lock()
		reqs[q]++
		mu.Unlock()
		if q == "錯" {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, webSearchPageJSON(1, 1, 8270, nil))
	})
	tools := forumMCPTools(api)
	search := findForumTool(tools, "tos_forum_search")
	forumLiveCacheMaxEntries = 3

	call := func(q string) {
		t.Helper()
		if _, err := search.ContextHandler(context.Background(), map[string]any{"query": q, "live": true}); err != nil {
			t.Fatalf("query %s: %v", q, err)
		}
	}
	reqOf := func(q string) int {
		mu.Lock()
		defer mu.Unlock()
		return reqs[q]
	}
	call("q1")
	current = current.Add(time.Second)
	call("q2")
	current = current.Add(time.Second)
	call("q3")
	if got := len(forumLiveCache); got != 3 {
		t.Fatalf("快取筆數 = %d，預期 3", got)
	}
	// 命中不算新請求。
	call("q1")
	if got := reqOf("q1"); got != 1 {
		t.Errorf("q1 快取命中應只打 1 次：%d", got)
	}
	// 第 4 筆進來 → 淘汰最舊的 q1；之後 q1 要重新抓。
	current = current.Add(time.Second)
	call("q4")
	if got := len(forumLiveCache); got != 3 {
		t.Errorf("超過上限後快取筆數 = %d，預期 3", got)
	}
	current = current.Add(time.Second)
	call("q1")
	if got := reqOf("q1"); got != 2 {
		t.Errorf("最舊的 q1 應被淘汰並重新抓取：請求數 %d", got)
	}

	// 失敗時也會清掉過期項目（不讓舊資料一直佔著快取）。
	resetForumLive(t)
	forumLiveNow = func() time.Time { return current }
	forumLiveMu.Lock()
	forumLiveCache[forumLiveKey{kind: "search", query: "舊", pages: 1}] = forumLiveCacheEntry{resp: &liveSearchData{}, expires: current.Add(-time.Minute)}
	forumLiveMu.Unlock()
	if _, err := search.ContextHandler(context.Background(), map[string]any{"query": "錯", "live": true}); err == nil {
		t.Fatal("錯誤 query 應回錯")
	}
	forumLiveMu.Lock()
	left := len(forumLiveCache)
	forumLiveMu.Unlock()
	if left != 0 {
		t.Errorf("失敗時仍應清掉過期快取：剩 %d 筆", left)
	}
}

const liveThreadArticle = `<html><head><title>【討論】十二月挑戰 LV.10 通關隊長彙整 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>` +
	`<div class="cbox_man "><a href="home.php?owner=op">op</a><span>2026-11-30 12:00:00</span><span class="cbox_man-floor">#1</span></div>` +
	`<article class="cbox_txt" id="cf1">彙整串收錄規則。</article>` +
	`<div class="cbox_man "><a href="home.php?owner=a1">a1</a><span>2026-12-04 13:46:20</span><span class="cbox_man-floor">#48</span></div>` +
	`<article class="cbox_txt" id="cf48">11201/54/1 排行</article></body></html>`

func threadReplyHTML(floor int, body string) string {
	return fmt.Sprintf(`<div class="cbox_man "><a href="home.php?owner=a%d">a%d</a><span>2026-12-04 13:46:20</span><span class="cbox_man-floor">#%d</span></div><article class="cbox_txt" id="cf%d">%s</article>`,
		floor, floor, floor, floor, body)
}

// liveThreadHTML 產生討論串頁面：page=1 含標題與第一樓，totalPages>1 時附頁碼選單。
func liveThreadHTML(title, opBody string, floors []int, body func(floor int) string, totalPages int) string {
	var b strings.Builder
	b.WriteString(`<html><head><title>` + title + ` @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>`)
	b.WriteString(`<div class="cbox_man "><a href="home.php?owner=op">op</a><span>2026-11-30 12:00:00</span><span class="cbox_man-floor">#1</span></div><article class="cbox_txt" id="cf1">` + opBody + `</article>`)
	for _, fl := range floors {
		b.WriteString(threadReplyHTML(fl, body(fl)))
	}
	if totalPages > 1 {
		fmt.Fprintf(&b, `<select><option value="1" selected>1 頁 / %d 頁</option></select>`, totalPages)
	}
	b.WriteString(`</body></html>`)
	return b.String()
}

func TestForumLiveThreadTool(t *testing.T) {
	resetForumLive(t)
	api, _ := testQueryAPI(t)
	fixed := time.Date(2026, 12, 18, 3, 30, 0, 0, time.UTC)
	forumLiveNow = func() time.Time { return fixed }

	var mu sync.Mutex
	reqs := 0
	useForumLiveServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqs++
		mu.Unlock()
		if r.URL.Path != "/forum/C.php" || r.URL.Query().Get("snA") != "911" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, liveThreadArticle)
	})
	tools := forumMCPTools(api)
	get := findForumTool(tools, "tos_forum_get")

	raw, err := callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(911), "live": true})
	if err != nil {
		t.Fatalf("live get: %v", err)
	}
	lt, ok := raw.(*liveThreadView)
	if !ok {
		t.Fatalf("live get 回傳型別 = %T", raw)
	}
	th := lt.ForumThread
	if !lt.Live || lt.Note == "" {
		t.Errorf("live 標記／note = %+v", lt)
	}
	if th.ThreadID != 911 || !strings.Contains(th.Title, "通關隊長彙整") || th.Author != "op" || th.PostedAt != "2026-11-30 12:00:00" {
		t.Errorf("第一樓欄位 = %+v", th)
	}
	if !strings.Contains(th.Body, "彙整串收錄規則") || len(th.ReplyPosts) != 1 || th.ReplyPosts[0].Floor != 48 || th.ReplyPosts[0].Author != "a1" {
		t.Errorf("內容 = %q / %+v", th.Body, th.ReplyPosts)
	}
	if th.RepliesPartial || th.RepliesStored != 1 || th.Replies != 1 || th.RepliesHint != "已即時抓取回文 1 則。" || th.FetchedAt != "2026-12-18T03:30:00Z" {
		t.Errorf("回文資訊 = partial=%v stored=%d hint=%q fetched=%q", th.RepliesPartial, th.RepliesStored, th.RepliesHint, th.FetchedAt)
	}
	// 不寫入站內資料庫。
	if exists, err := api.DB.ForumThreadExists(911); err != nil || exists {
		t.Errorf("live 讀取不應寫入 DB：exists=%v err=%v", exists, err)
	}
	// 同串快取：同參數與等價網址都不再打巴哈。
	if _, err := callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(911), "live": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := callForumCtx(t, get, context.Background(), map[string]any{"thread": "https://forum.gamer.com.tw/C.php?bsn=23805&snA=911", "live": true}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if reqs != 1 {
		t.Errorf("快取命中不應再打巴哈：reqs=%d", reqs)
	}
	mu.Unlock()

	// max_chars／max_reply_chars 截斷（快取原始資料，依呼叫參數重新裁切）；
	// RepliesStored 是實際抓到的回文總數（1），不是本次回傳的筆數（0）。
	raw, err = callForumCtx(t, get, context.Background(), map[string]any{"thread": "911", "live": true, "max_chars": float64(4), "max_reply_chars": float64(5)})
	if err != nil {
		t.Fatal(err)
	}
	lt2 := raw.(*liveThreadView)
	if !strings.HasPrefix(lt2.Body, "彙整串收") || !strings.Contains(lt2.Body, "內文過長已截斷") {
		t.Errorf("max_chars 截斷 = %q", lt2.Body)
	}
	if len(lt2.ReplyPosts) != 0 || lt2.RepliesStored != 1 || !strings.Contains(lt2.RepliesHint, "max_reply_chars") || !strings.Contains(lt2.RepliesHint, "已回傳前 0 則") {
		t.Errorf("max_reply_chars 截斷 = %+v / %q", lt2.ReplyPosts, lt2.RepliesHint)
	}
	mu.Lock()
	if reqs != 1 {
		t.Errorf("不同截斷參數應共用快取：reqs=%d", reqs)
	}
	mu.Unlock()

	// live=true 只接受編號或巴哈網址；標題關鍵字不行。
	if _, err := callForumCtx(t, get, context.Background(), map[string]any{"thread": "通關隊長彙整", "live": true}); err == nil {
		t.Error("live=true 以標題關鍵字指定應回錯誤")
	}
	// live=false 且 DB 查無此串：錯誤訊息提示可帶 live=true。
	if _, err := callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(912)}); err == nil || !strings.Contains(err.Error(), "live=true") {
		t.Errorf("DB 查無此串錯誤 = %v", err)
	}
}

func TestForumLiveThreadPagingAndAllReplies(t *testing.T) {
	resetForumLive(t)
	api, _ := testQueryAPI(t)
	body := func(floor int) string { return fmt.Sprintf("第 %d 樓內容", floor) }
	var mu sync.Mutex
	var pages []string
	useForumLiveServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/forum/C.php" {
			http.NotFound(w, r)
			return
		}
		page := r.URL.Query().Get("page")
		mu.Lock()
		pages = append(pages, page)
		mu.Unlock()
		switch r.URL.Query().Get("snA") {
		case "920":
			switch page {
			case "":
				fmt.Fprint(w, liveThreadHTML("【討論】普通長串", "開場", []int{2, 3}, body, 3))
			case "2":
				fmt.Fprint(w, threadReplyHTML(4, body(4))+threadReplyHTML(5, body(5)))
			case "3":
				fmt.Fprint(w, threadReplyHTML(6, body(6)))
			default:
				http.NotFound(w, r)
			}
		case "921":
			if page == "" {
				fmt.Fprint(w, liveThreadHTML("【討論】第二頁壞掉彙整", "開場", []int{2}, body, 2))
				return
			}
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	})
	tools := forumMCPTools(api)
	get := findForumTool(tools, "tos_forum_get")
	takePages := func() []string {
		mu.Lock()
		defer mu.Unlock()
		p := pages
		pages = nil
		return p
	}

	// all_replies=true：逐頁抓齊（page 1/2/3），Complete、回文依樓層排序。
	raw, err := callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(920), "live": true, "all_replies": true})
	if err != nil {
		t.Fatalf("live get all_replies: %v", err)
	}
	v := raw.(*liveThreadView)
	if v.RepliesPartial || v.RepliesStored != 5 || v.RepliesHint != "已即時抓取回文 5 則。" {
		t.Errorf("all_replies 結果 = partial=%v stored=%d hint=%q", v.RepliesPartial, v.RepliesStored, v.RepliesHint)
	}
	floors := []int{}
	for _, r := range v.ReplyPosts {
		floors = append(floors, r.Floor)
	}
	if fmt.Sprint(floors) != "[2 3 4 5 6]" {
		t.Errorf("樓層 = %v", floors)
	}
	if got := takePages(); fmt.Sprint(got) != "[ 2 3]" {
		t.Errorf("all_replies 抓取頁序 = %v", got)
	}
	// 同參數快取命中。
	if _, err := callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(920), "live": true, "all_replies": true}); err != nil {
		t.Fatal(err)
	}
	if got := takePages(); len(got) != 0 {
		t.Errorf("快取命中不應再抓取：%v", got)
	}

	// all_replies=false：只抓第一頁（標題不含「彙整」）→ 部分、部分回文。
	raw, err = callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(920), "live": true})
	if err != nil {
		t.Fatal(err)
	}
	v = raw.(*liveThreadView)
	if !v.RepliesPartial || v.RepliesStored != 2 || !strings.Contains(v.RepliesHint, "僅抓到部分") || !strings.Contains(v.RepliesHint, "共 3 頁") || !strings.Contains(v.RepliesHint, "all_replies=true") {
		t.Errorf("單頁結果 = partial=%v stored=%d hint=%q", v.RepliesPartial, v.RepliesStored, v.RepliesHint)
	}
	if got := takePages(); len(got) != 1 || got[0] != "" {
		t.Errorf("單頁模式頁序 = %v", got)
	}

	// max_pages=2：只抓 page 1/2 → 部分；hint 依實際原因建議加大 max_pages。
	raw, err = callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(920), "live": true, "all_replies": true, "max_pages": float64(2)})
	if err != nil {
		t.Fatal(err)
	}
	v = raw.(*liveThreadView)
	if !v.RepliesPartial || v.RepliesStored != 4 || !strings.Contains(v.RepliesHint, "僅抓到部分") || !strings.Contains(v.RepliesHint, "可加大 max_pages") {
		t.Errorf("max_pages=2 結果 = partial=%v stored=%d hint=%q", v.RepliesPartial, v.RepliesStored, v.RepliesHint)
	}
	if got := takePages(); fmt.Sprint(got) != "[ 2]" {
		t.Errorf("max_pages=2 頁序 = %v", got)
	}

	// max_pages=2 單獨使用（不帶 all_replies）也隱含逐頁抓取，且與 all_replies=true 同鍵 → 快取命中。
	raw, err = callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(920), "live": true, "max_pages": float64(2)})
	if err != nil {
		t.Fatal(err)
	}
	if v := raw.(*liveThreadView); v.RepliesStored != 4 || !v.RepliesPartial {
		t.Errorf("單獨 max_pages=2 結果 = partial=%v stored=%d", v.RepliesPartial, v.RepliesStored)
	}
	if got := takePages(); len(got) != 0 {
		t.Errorf("單獨 max_pages=2 應與 all_replies=true,max_pages=2 同鍵（快取命中）：%v", got)
	}

	// max_pages 超界夾到 30，正規化後與預設（0→30）是同一個快取鍵，
	// 所以這裡直接命中前面 all_replies=true（預設 max_pages=0）的快取、不再抓取。
	raw, err = callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(920), "live": true, "all_replies": true, "max_pages": float64(99)})
	if err != nil {
		t.Fatal(err)
	}
	if v := raw.(*liveThreadView); v.RepliesStored != 5 {
		t.Errorf("max_pages=99 應夾到 30：stored=%d", v.RepliesStored)
	}
	if got := takePages(); len(got) != 0 {
		t.Errorf("max_pages=99 夾到 30 應與預設呼叫共用快取，不應再抓取：%v", got)
	}
	if _, err := callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(920), "live": true, "all_replies": true, "max_pages": float64(30)}); err != nil {
		t.Fatal(err)
	}
	if got := takePages(); len(got) != 0 {
		t.Errorf("max_pages=30 也應共用同一個快取鍵：%v", got)
	}

	// max_pages=1 且 all_replies=true：只抓第一頁。
	raw, err = callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(920), "live": true, "all_replies": true, "max_pages": float64(1)})
	if err != nil {
		t.Fatal(err)
	}
	if v := raw.(*liveThreadView); !v.RepliesPartial || v.RepliesStored != 2 {
		t.Errorf("max_pages=1 結果 = partial=%v stored=%d", v.RepliesPartial, v.RepliesStored)
	}
	if got := takePages(); len(got) != 1 || got[0] != "" {
		t.Errorf("max_pages=1 頁序 = %v", got)
	}

	// 單獨 max_pages=1（不帶 all_replies）是另一個快取鍵（allReplies=false）→ 再抓一次第一頁。
	raw, err = callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(920), "live": true, "max_pages": float64(1)})
	if err != nil {
		t.Fatal(err)
	}
	if v := raw.(*liveThreadView); !v.RepliesPartial || v.RepliesStored != 2 || !strings.Contains(v.RepliesHint, "all_replies=true") {
		t.Errorf("單獨 max_pages=1 結果 = partial=%v stored=%d hint=%q", v.RepliesPartial, v.RepliesStored, v.RepliesHint)
	}
	if got := takePages(); len(got) != 1 || got[0] != "" {
		t.Errorf("單獨 max_pages=1 頁序 = %v", got)
	}

	// 第 2 頁 HTTP 500（c.get 內重試一次）：保留第一頁回文、標記部分、不整體失敗。
	raw, err = callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(921), "live": true, "all_replies": true})
	if err != nil {
		t.Fatalf("第 2 頁失敗應回部分結果：%v", err)
	}
	v = raw.(*liveThreadView)
	if !v.RepliesPartial || v.RepliesStored != 1 || !strings.Contains(v.RepliesHint, "僅抓到部分") || !strings.Contains(v.RepliesHint, "逐頁抓取中途失敗") {
		t.Errorf("第 2 頁失敗結果 = partial=%v stored=%d hint=%q", v.RepliesPartial, v.RepliesStored, v.RepliesHint)
	}
	if got := takePages(); fmt.Sprint(got) != "[ 2 2]" {
		t.Errorf("第 2 頁失敗（含重試）頁序 = %v", got)
	}
}

func TestForumLiveThreadThrottleCooldownShared(t *testing.T) {
	resetForumLive(t)
	api, _ := testQueryAPI(t)
	var reqs int32
	useForumLiveServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&reqs, 1)
		w.Header().Set("Retry-After", "600")
		http.Error(w, "too many", http.StatusTooManyRequests)
	})
	tools := forumMCPTools(api)
	get := findForumTool(tools, "tos_forum_get")
	if _, err := callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(930), "live": true}); err == nil || !strings.Contains(err.Error(), "限流") {
		t.Fatalf("429 應回限流錯誤：%v", err)
	}
	// 錯誤不快取；但共用 client 已記住巴哈的冷卻（Retry-After 600 秒），
	// 下一個 live 請求（不同串）不會再打上游，而是直接回限流錯誤。
	if _, err := callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(931), "live": true}); err == nil || !strings.Contains(err.Error(), "限流") {
		t.Fatalf("冷卻期間應直接回限流錯誤：%v", err)
	}
	if got := atomic.LoadInt32(&reqs); got != 1 {
		t.Errorf("冷卻期間不應再打巴哈：請求數 %d", got)
	}
}

func TestForumLiveThreadByteBudget(t *testing.T) {
	resetForumLive(t)
	api, _ := testQueryAPI(t)
	long := strings.Repeat("字", 1200)
	floorsFor := func(page int) []int {
		out := []int{}
		start := 2 + (page-1)*20
		for i := 0; i < 20; i++ {
			out = append(out, start+i)
		}
		return out
	}
	useForumLiveServer(t, func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		switch page {
		case "":
			fmt.Fprint(w, liveThreadHTML("【討論】長回文彙整", "開場", floorsFor(1), func(int) string { return long }, 3))
		case "2":
			var b strings.Builder
			for _, fl := range floorsFor(2) {
				b.WriteString(threadReplyHTML(fl, long))
			}
			fmt.Fprint(w, b.String())
		case "3":
			var b strings.Builder
			for _, fl := range floorsFor(3) {
				b.WriteString(threadReplyHTML(fl, long))
			}
			fmt.Fprint(w, b.String())
		default:
			http.NotFound(w, r)
		}
	})
	tools := forumMCPTools(api)
	get := findForumTool(tools, "tos_forum_get")
	raw, err := callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(940), "live": true})
	if err != nil {
		t.Fatalf("live get: %v", err)
	}
	v := raw.(*liveThreadView)
	if v.RepliesStored != 60 {
		t.Fatalf("RepliesStored = %d，預期 60（實際抓到的回文總數）", v.RepliesStored)
	}
	if len(v.ReplyPosts) == 0 || len(v.ReplyPosts) >= 17 {
		t.Fatalf("byte 預算應再修剪字數截斷後的 17 則：實得 %d 則", len(v.ReplyPosts))
	}
	if !strings.Contains(v.RepliesHint, "回文共 60 則") || !strings.Contains(v.RepliesHint, "已回傳前") || !strings.Contains(v.RepliesHint, "MCP") {
		t.Errorf("byte 修剪 hint = %q", v.RepliesHint)
	}
	if rawJSON, _ := json.Marshal(v); len(rawJSON) > mcpResultSoftBytes {
		t.Errorf("序列化後 %d bytes 超過預算 %d", len(rawJSON), mcpResultSoftBytes)
	}
}

func TestTrimLiveReplies(t *testing.T) {
	mk := func(sizes ...int) *db.ForumThread {
		th := &db.ForumThread{}
		for i, n := range sizes {
			th.ReplyPosts = append(th.ReplyPosts, db.ForumReply{Floor: 2 + i, Body: strings.Repeat(string(rune(0x4e00+i)), n)})
		}
		return th
	}
	// 兩則 40＋200 字＝總計 240 字；上限 240 恰等於總和 → 不截斷。
	th := mk(40, 200)
	if cut, kept := trimLiveReplies(th, 240); cut || kept != 2 {
		t.Errorf("總和恰等於上限不應截斷：cut=%v kept=%d", cut, kept)
	}
	// remain = max - 第一則(40) - 省略號(2)：< 50 丟最後一則；= 50 保留 50 字＋……；51 → 53 字。
	for _, tc := range []struct {
		max     int
		wantCut bool
		wantN   int
		wantLen int // 最後一則 rune 數（0＝未保留）
	}{
		{80, true, 1, 0},  // remain 38
		{91, true, 1, 0},  // remain 49（邊界下）
		{92, true, 2, 52}, // remain 50（邊界上）
		{93, true, 2, 53}, // remain 51
	} {
		th := mk(40, 200)
		cut, kept := trimLiveReplies(th, tc.max)
		if cut != tc.wantCut || kept != tc.wantN {
			t.Errorf("max=%d：cut=%v kept=%d，預期 cut=%v kept=%d", tc.max, cut, kept, tc.wantCut, tc.wantN)
			continue
		}
		if tc.wantLen == 0 {
			if len(th.ReplyPosts) != 1 || utf8.RuneCountInString(th.ReplyPosts[0].Body) != 40 || strings.HasSuffix(th.ReplyPosts[0].Body, "…") {
				t.Errorf("max=%d 第一則應原樣保留：%+v", tc.max, th.ReplyPosts)
			}
		} else {
			if len(th.ReplyPosts) != 2 || utf8.RuneCountInString(th.ReplyPosts[1].Body) != tc.wantLen || !strings.HasSuffix(th.ReplyPosts[1].Body, "……") {
				t.Errorf("max=%d 最後一則 = %q（rune %d），預期 %d rune＋……", tc.max, th.ReplyPosts[len(th.ReplyPosts)-1].Body, utf8.RuneCountInString(th.ReplyPosts[len(th.ReplyPosts)-1].Body), tc.wantLen)
			}
		}
	}
	// 第一則即超過上限：丟棄、kept=0。
	th = mk(40)
	if cut, kept := trimLiveReplies(th, 10); !cut || kept != 0 || len(th.ReplyPosts) != 0 {
		t.Errorf("第一則超限：cut=%v kept=%d posts=%d", cut, kept, len(th.ReplyPosts))
	}
	// max<=0 或空回文：不截斷。
	th = mk(40, 200)
	if cut, kept := trimLiveReplies(th, 0); cut || kept != 2 {
		t.Errorf("max=0 不應截斷：cut=%v kept=%d", cut, kept)
	}
	th = &db.ForumThread{}
	if cut, kept := trimLiveReplies(th, 100); cut || kept != 0 {
		t.Errorf("空回文：cut=%v kept=%d", cut, kept)
	}
}
