package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/officialnews"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

func TestOfficialNewsToolShape(t *testing.T) {
	tools := officialNewsMCPTools(nil)
	if len(tools) != 1 {
		t.Fatalf("應只有 1 個工具，實得 %d", len(tools))
	}
	tool := tools[0]
	if tool.Name != "tos_official_news" || !tool.ReadOnly || tool.AdminOnly || tool.ServerDisabled || tool.V1Disabled {
		t.Fatalf("工具旗標不符：%+v", tool)
	}
	if req, ok := tool.InputSchema["required"]; ok {
		t.Errorf("tos_official_news 沒有必填參數，實得 required=%v", req)
	}
	props := tool.InputSchema["properties"].(map[string]any)
	for _, key := range []string{"id", "query", "category", "since", "limit", "live"} {
		if _, ok := props[key]; !ok {
			t.Errorf("InputSchema 缺少 %s", key)
		}
	}
	if !strings.Contains(tool.Description, "towerofsaviors.com") || !strings.Contains(tool.Description, "慶祝活動") || !strings.Contains(tool.Description, "url") {
		t.Errorf("Description 應說明來源、分類與附連結：%q", tool.Description)
	}
	// 非管理員的可見工具集應包含它（go-agent guest allow-list 需要 ReadOnly）。
	visible := false
	for _, v := range mcp.FilterVisible(tools, false) {
		if v.Name == "tos_official_news" {
			visible = true
		}
	}
	if !visible {
		t.Error("非管理員應可見 tos_official_news")
	}
}

// seedOfficialNews 在暫存 DB 預置官方消息，回傳唯讀 API（MCP server 實際使用的連線）。
func seedOfficialNews(t *testing.T, items []db.OfficialNews) *toolapi.API {
	t.Helper()
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	if _, _, err := w.UpsertOfficialNews(items); err != nil {
		w.Close()
		t.Fatalf("UpsertOfficialNews: %v", err)
	}
	w.Close()
	return api
}

func newsRow(id int64, title, pub, cat string, cats []string, summary, text, author string, images ...string) db.OfficialNews {
	if images == nil {
		images = []string{}
	}
	if cats == nil {
		cats = []string{}
	}
	return db.OfficialNews{
		ID: id, Title: title, URL: fmt.Sprintf("https://towerofsaviors.com/%d/", id),
		PublishedAt: pub, ModifiedAt: pub, Category: cat, Categories: cats,
		Summary: summary, ContentHTML: "", ContentText: text, Images: images,
		Author: author, FetchedAt: "2026-12-17T00:00:00Z",
	}
}

func sampleNews() []db.OfficialNews {
	return []db.OfficialNews{
		newsRow(70236, "慶祝活動 2026.12.14~12.20", "2026-12-16T16:30:00Z", "慶祝活動", []string{"公告"},
			"★ 第一彈", "慶祝活動 2026.12.14~12.20\n★ 第一彈：登入送魔法石 折扣 50%", "", "https://i0.wp.com/a.png", "https://i0.wp.com/b.png"),
		newsRow(70376, "新聞稿 – 新角色登場", "2026-12-16T15:30:00Z", "新聞稿", []string{"新聞稿", "遊戲新聞"},
			"全新角色", "全新角色 登場", "小編"),
		newsRow(70251, "公告 系統維護", "2026-12-10T01:00:00Z", "公告", []string{"公告"},
			"維護時間", "", ""),
		newsRow(70999, "長文", "2026-12-01T00:00:00Z", "故事", []string{"故事"},
			"很長", strings.Repeat("字", 13000), ""),
	}
}

func TestOfficialNewsToolList(t *testing.T) {
	api := seedOfficialNews(t, sampleNews())
	// 也透過工具註冊的 ContextHandler 呼叫一次（端到端）。
	tools := officialNewsMCPTools(api)
	raw, err := tools[0].ContextHandler(context.Background(), map[string]any{})
	if err != nil {
		t.Fatalf("ContextHandler: %v", err)
	}
	out, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("回傳型別 = %T", raw)
	}
	if out["count"] != 4 || out["total"] != int64(4) {
		t.Errorf("count=%v total=%v（%T）", out["count"], out["total"], out["total"])
	}
	items, _ := out["items"].([]map[string]any)
	if len(items) != 4 {
		t.Fatalf("items = %d，期望 4", len(items))
	}
	if items[0]["id"] != int64(70236) || items[1]["id"] != int64(70376) || items[2]["id"] != int64(70251) || items[3]["id"] != int64(70999) {
		t.Errorf("排序不符：%v %v %v %v", items[0]["id"], items[1]["id"], items[2]["id"], items[3]["id"])
	}
	first := items[0]
	if first["title"] != "慶祝活動 2026.12.14~12.20" || first["date"] != "2026-12-17 00:30" ||
		first["category"] != "慶祝活動" || first["summary"] != "★ 第一彈" ||
		first["url"] != "https://towerofsaviors.com/70236/" {
		t.Errorf("第一筆 = %v", first)
	}
	if cats, _ := first["categories"].([]string); len(cats) != 1 || cats[0] != "公告" {
		t.Errorf("categories = %v", first["categories"])
	}
	// 列表項目不帶全文。
	if _, ok := first["content_text"]; ok {
		t.Error("列表項目不應含 content_text")
	}
	if out["note"] != officialNewsDBNote(api) {
		t.Errorf("note = %v", out["note"])
	}
	if !strings.Contains(out["note"].(string), "站內資料庫尚無同步紀錄") {
		t.Errorf("沒有同步 meta 時 note 應註明：%v", out["note"])
	}
	if _, ok := out["data_synced_at"]; ok {
		t.Error("沒有同步 meta 時不應出現 data_synced_at")
	}
	// 無篩選時附分類統計（數量多到少、同量依名稱）。
	catNames, _ := out["categories"].([]string)
	wantCats := []string{"公告(2)", "慶祝活動(1)", "故事(1)", "新聞稿(1)", "遊戲新聞(1)"}
	if fmt.Sprint(catNames) != fmt.Sprint(wantCats) {
		t.Errorf("categories = %v，期望 %v", catNames, wantCats)
	}
}

func TestOfficialNewsToolFilters(t *testing.T) {
	api := seedOfficialNews(t, sampleNews())
	ids := func(out map[string]any) []int64 {
		items, _ := out["items"].([]map[string]any)
		var got []int64
		for _, it := range items {
			got = append(got, it["id"].(int64))
		}
		return got
	}
	cases := []struct {
		name  string
		args  map[string]any
		want  []int64
		total int // 0＝與 len(want) 相同
	}{
		{"分類 慶祝活動", map[string]any{"category": "慶祝活動"}, []int64{70236}, 0},
		{"分類 遊戲新聞（官方分類）", map[string]any{"category": "遊戲新聞"}, []int64{70376}, 0},
		{"分類 公告（含 json_each）", map[string]any{"category": "公告"}, []int64{70236, 70251}, 0},
		{"關鍵字", map[string]any{"query": "魔法石"}, []int64{70236}, 0},
		{"關鍵字多詞", map[string]any{"query": "慶祝 50%"}, []int64{70236}, 0},
		{"LIKE 跳脫", map[string]any{"query": "50%"}, []int64{70236}, 0},
		{"since 台灣時間日界線（含 00:30）", map[string]any{"since": "2026-12-17"}, []int64{70236}, 0},
		{"since 前一日含 23:30", map[string]any{"since": "2026-12-16"}, []int64{70236, 70376}, 0},
		{"since RFC3339 含邊界", map[string]any{"since": "2026-12-16T15:30:00Z"}, []int64{70236, 70376}, 0},
		{"since RFC3339 邊界後 1 秒", map[string]any{"since": "2026-12-16T15:30:01Z"}, []int64{70236}, 0},
		{"since +08:00", map[string]any{"since": "2026-12-16T23:30:00+08:00"}, []int64{70236, 70376}, 0},
		{"分類＋since", map[string]any{"category": "公告", "since": "2026-12-15"}, []int64{70236}, 0},
		{"limit 2", map[string]any{"limit": 2}, []int64{70236, 70376}, 4},
		{"limit 0 用預設", map[string]any{"limit": 0}, []int64{70236, 70376, 70251, 70999}, 4},
		{"limit 負數用預設", map[string]any{"limit": -5}, []int64{70236, 70376, 70251, 70999}, 4},
	}
	for _, c := range cases {
		out, err := mcpOfficialNews(context.Background(), api, c.args)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		m := out.(map[string]any)
		wantTotal := c.total
		if wantTotal == 0 {
			wantTotal = len(c.want)
		}
		if got := ids(m); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: ids=%v，期望 %v", c.name, got, c.want)
		}
		if int(m["count"].(int)) != len(c.want) || int(m["total"].(int64)) != wantTotal {
			t.Errorf("%s: count=%v total=%v，期望 %d／%d", c.name, m["count"], m["total"], len(c.want), wantTotal)
		}
		_, hasCat := c.args["category"]
		_, hasQuery := c.args["query"]
		_, hasSince := c.args["since"]
		_, gotCats := m["categories"]
		if (hasCat || hasQuery || hasSince) && gotCats {
			t.Errorf("%s: 有篩選時不應附分類統計", c.name)
		}
		if !hasCat && !hasQuery && !hasSince && !gotCats {
			t.Errorf("%s: 無篩選時應附分類統計", c.name)
		}
	}

	// 查無資料：count 0、items 空、note 提示放寬條件。
	out, err := mcpOfficialNews(context.Background(), api, map[string]any{"category": "不存在"})
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	if m["count"] != 0 || m["total"] != int64(0) || len(m["items"].([]map[string]any)) != 0 {
		t.Errorf("查無資料 = %v", m)
	}
	if note, _ := m["note"].(string); !strings.Contains(note, "查無符合") || !strings.Contains(note, officialNewsNoteBody) {
		t.Errorf("查無資料 note = %q", note)
	}

	// 非法 since → 錯誤。
	if _, err := mcpOfficialNews(context.Background(), api, map[string]any{"since": "2026/12/17"}); err == nil || !strings.Contains(err.Error(), "since") {
		t.Errorf("非法 since err = %v", err)
	}
}

func TestOfficialNewsToolLimitClamp(t *testing.T) {
	var items []db.OfficialNews
	for i := 1; i <= 35; i++ {
		pub := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC).Add(time.Duration(i-1) * time.Hour).Format(time.RFC3339)
		items = append(items, newsRow(int64(i), fmt.Sprintf("文章 %02d", i), pub, "公告", []string{"公告"}, "摘要", "內文", ""))
	}
	api := seedOfficialNews(t, items)
	out, err := mcpOfficialNews(context.Background(), api, map[string]any{"limit": 100})
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	if m["count"] != 30 || m["total"] != int64(35) || len(m["items"].([]map[string]any)) != 30 {
		t.Errorf("limit=100 應夾為 30：count=%v total=%v", m["count"], m["total"])
	}
	if first := m["items"].([]map[string]any)[0]; first["id"] != int64(35) {
		t.Errorf("第一筆應為最新（35），實得 %v", first["id"])
	}
	// 預設 8 筆。
	out, _ = mcpOfficialNews(context.Background(), api, map[string]any{})
	if m := out.(map[string]any); m["count"] != 8 {
		t.Errorf("預設 limit 應為 8，實得 %v", m["count"])
	}
}

func TestOfficialNewsToolGet(t *testing.T) {
	api := seedOfficialNews(t, sampleNews())

	out, err := mcpOfficialNews(context.Background(), api, map[string]any{"id": 70236})
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	if m["found"] != true || m["id"] != int64(70236) || m["title"] != "慶祝活動 2026.12.14~12.20" ||
		m["date"] != "2026-12-17 00:30" || m["modified"] != "2026-12-17 00:30" || m["category"] != "慶祝活動" ||
		m["summary"] != "★ 第一彈" || m["url"] != "https://towerofsaviors.com/70236/" ||
		m["image_count"] != 2 || m["note"] != officialNewsDBNote(api) {
		t.Errorf("get 70236 = %v", m)
	}
	if ct, _ := m["content_text"].(string); !strings.Contains(ct, "★ 第一彈：登入送魔法石") {
		t.Errorf("content_text = %q", ct)
	}
	if _, ok := m["truncated"]; ok {
		t.Error("未截斷不應出現 truncated")
	}
	if _, ok := m["author"]; ok {
		t.Error("無作者不應出現 author")
	}
	// 提供 id 時忽略其他篩選。
	out, err = mcpOfficialNews(context.Background(), api, map[string]any{"id": float64(70376), "category": "不存在", "query": "zzz"})
	if err != nil {
		t.Fatal(err)
	}
	m = out.(map[string]any)
	if m["found"] != true || m["author"] != "小編" {
		t.Errorf("get 70376（float id）= %v", m)
	}
	if cats, _ := m["categories"].([]string); len(cats) != 2 || cats[0] != "新聞稿" || cats[1] != "遊戲新聞" {
		t.Errorf("70376 categories = %v", m["categories"])
	}

	// 純圖片公告（無文字）→ 提示以 url 查看。
	out, _ = mcpOfficialNews(context.Background(), api, map[string]any{"id": 70251})
	m = out.(map[string]any)
	if m["content_text"] != "" || m["image_count"] != 0 || !strings.Contains(m["note"].(string), "沒有文字內容") {
		t.Errorf("get 70251 = %v", m)
	}

	// 超長全文截斷為 12000 字並提示。
	out, _ = mcpOfficialNews(context.Background(), api, map[string]any{"id": 70999})
	m = out.(map[string]any)
	ct := m["content_text"].(string)
	if m["truncated"] != true || utf8.RuneCountInString(ct) != officialNewsMaxTextRunes {
		t.Errorf("截斷：truncated=%v len=%d", m["truncated"], utf8.RuneCountInString(ct))
	}
	if note, _ := m["note"].(string); !strings.Contains(note, "12000") || !strings.Contains(note, "https://tos-ai.app/news/post?id=70999") {
		t.Errorf("截斷 note = %q", note)
	}

	// 找不到。
	out, err = mcpOfficialNews(context.Background(), api, map[string]any{"id": 999999})
	if err != nil {
		t.Fatal(err)
	}
	m = out.(map[string]any)
	if m["found"] != false || m["id"] != int64(999999) || !strings.Contains(m["note"].(string), "找不到官方消息 #999999") {
		t.Errorf("找不到 = %v", m)
	}
	if _, ok := m["content_text"]; ok {
		t.Error("找不到時不應含 content_text")
	}

	// 數字字串 id 可接受。
	out, err = mcpOfficialNews(context.Background(), api, map[string]any{"id": "70376"})
	if err != nil {
		t.Fatal(err)
	}
	if m := out.(map[string]any); m["found"] != true || m["id"] != int64(70376) {
		t.Errorf("字串 id = %v", m)
	}
	// 空字串 id 視為未提供 → 列表。
	out, err = mcpOfficialNews(context.Background(), api, map[string]any{"id": ""})
	if err != nil {
		t.Fatal(err)
	}
	if m := out.(map[string]any); m["count"] != 4 {
		t.Errorf("空字串 id 應落入列表：%v", m["count"])
	}

	// 非法 id（負數、非數字字串、bool、小數、0）一律回錯，不得靜默落入列表模式。
	for _, bad := range []any{-1, 0, "70236a", "abc", "1.5", true, 70236.9, "-7"} {
		if _, err := mcpOfficialNews(context.Background(), api, map[string]any{"id": bad}); err == nil || !strings.Contains(err.Error(), "id 需為正整數") {
			t.Errorf("非法 id %#v 應回錯，實得 %v", bad, err)
		}
	}
}

func TestOfficialNewsDateHelpers(t *testing.T) {
	if got := officialNewsDate("2026-12-16T16:30:00Z"); got != "2026-12-17 00:30" {
		t.Errorf("officialNewsDate = %q", got)
	}
	if got := officialNewsDate("2026-12-17T09:00:00Z"); got != "2026-12-17 17:00" {
		t.Errorf("officialNewsDate = %q", got)
	}
	if got := officialNewsDate("bad"); got != "bad" {
		t.Errorf("無法解析應原樣回傳：%q", got)
	}

	sinceCases := map[string]string{
		"":                          "",
		"  ":                        "",
		"2026-12-17":                "2026-12-16T16:00:00Z",
		"2026-12-16T23:30:00+08:00": "2026-12-16T15:30:00Z",
		"2026-12-17T00:00:00Z":      "2026-12-17T00:00:00Z",
		" 2026-01-01 ":              "2025-12-31T16:00:00Z",
	}
	for in, want := range sinceCases {
		got, err := parseOfficialNewsSince(in)
		if err != nil || got != want {
			t.Errorf("parseOfficialNewsSince(%q) = (%q, %v)，期望 %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"2026/12/17", "17-12-2026", "2026-13-01", "昨天"} {
		if _, err := parseOfficialNewsSince(bad); err == nil {
			t.Errorf("parseOfficialNewsSince(%q) 應回錯", bad)
		}
	}
}

// ───────────────────────── live:true（即時查詢官方 API）─────────────────────────

type fakeLivePost struct {
	ID       int64
	Date     string
	Modified string
	Title    string
	Content  string
	URL      string
	Cats     []string
}

// fakeLiveAPI 模擬官方 WordPress.com 公開 API（/posts 列表與 /posts/{id} 單篇）。
type fakeLiveAPI struct {
	mu       sync.Mutex
	posts    []fakeLivePost
	found    int // >0 時覆寫列表 found
	listHits int
	postHits int
	failCode int // 非 0 時所有請求回此狀態碼
	lastList url.Values
	lastPost url.Values
}

func (f *fakeLiveAPI) postJSON(p fakeLivePost) map[string]any {
	cats := map[string]any{}
	for i, c := range p.Cats {
		cats[c] = map[string]any{"ID": i + 1, "name": c}
	}
	return map[string]any{
		"ID": p.ID, "date": p.Date, "modified": p.Modified, "title": p.Title,
		"content": p.Content, "URL": p.URL, "categories": cats,
	}
}

func (f *fakeLiveAPI) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		q := r.URL.Query()
		if strings.HasPrefix(r.URL.Path, "/posts/") {
			f.postHits++
			f.lastPost = q
		} else if r.URL.Path == "/posts" {
			f.listHits++
			f.lastList = q
		}
		if f.failCode != 0 {
			http.Error(w, "boom", f.failCode)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/posts/") {
			id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/posts/"), 10, 64)
			for _, p := range f.posts {
				if p.ID == id {
					_ = json.NewEncoder(w).Encode(f.postJSON(p))
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"unknown_post","message":"Unknown post"}`))
			return
		}
		if r.URL.Path != "/posts" {
			http.NotFound(w, r)
			return
		}
		var out []fakeLivePost
		for _, p := range f.posts {
			if cat := q.Get("category"); cat != "" {
				ok := false
				for _, c := range p.Cats {
					if c == cat {
						ok = true
					}
				}
				if !ok {
					continue
				}
			}
			if search := strings.ToLower(strings.TrimSpace(q.Get("search"))); search != "" {
				hay := strings.ToLower(p.Title + "\n" + strings.ToLower(p.Content))
				ok := true
				for _, term := range strings.Fields(search) {
					if !strings.Contains(hay, term) {
						ok = false
						break
					}
				}
				if !ok {
					continue
				}
			}
			if after := q.Get("after"); after != "" {
				at, _ := time.Parse(time.RFC3339, after)
				dt, err := time.Parse(time.RFC3339, p.Date)
				if err != nil || !dt.After(at) {
					continue
				}
			}
			out = append(out, p)
		}
		found := len(out)
		if f.found > 0 {
			found = f.found
		}
		number, _ := strconv.Atoi(q.Get("number"))
		page, _ := strconv.Atoi(q.Get("page"))
		if number <= 0 {
			number = 100
		}
		if page <= 0 {
			page = 1
		}
		start := (page - 1) * number
		if start > len(out) {
			start = len(out)
		}
		end := start + number
		if end > len(out) {
			end = len(out)
		}
		posts := make([]map[string]any, 0, end-start)
		for _, p := range out[start:end] {
			posts = append(posts, f.postJSON(p))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"found": found, "posts": posts})
	})
}

func livePosts() []fakeLivePost {
	return []fakeLivePost{
		{ID: 80001, Date: "2026-12-17T09:00:00Z", Modified: "2026-12-17T09:00:00Z", Title: "慶祝活動 2026.12.14~12.20", URL: "https://towerofsaviors.com/80001/",
			Content: `<p>★ 第一彈：登入送魔法石</p>`, Cats: []string{"公告"}},
		{ID: 80002, Date: "2026-12-16T09:00:00Z", Modified: "2026-12-16T09:00:00Z", Title: "新聞稿 新角色", URL: "https://towerofsaviors.com/80002/",
			Content: `<p>合作活動 開跑</p>`, Cats: []string{"新聞稿"}},
		{ID: 80003, Date: "2026-12-10T09:00:00Z", Modified: "2026-12-10T09:00:00Z", Title: "版本更新", URL: "https://towerofsaviors.com/80003/",
			Content: `<p>更新說明</p>`, Cats: []string{"版本更新"}},
	}
}

// setupLive 起一個 fake 官方 API、指向它並清空 live 快取／節流狀態（測試結束還原）。
func setupLive(t *testing.T, posts []fakeLivePost) (*fakeLiveAPI, *toolapi.API) {
	t.Helper()
	f := &fakeLiveAPI{posts: posts}
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)

	oldOpts, oldGap, oldTTL, oldNow := officialNewsLiveOpts, officialNewsLiveMinGap, officialNewsLiveCacheTTL, officialNewsLiveNow
	officialNewsLiveOpts = officialnews.Options{BaseURL: srv.URL}
	officialNewsLiveMinGap = 0
	officialNewsLiveNow = time.Now
	officialNewsLiveMu.Lock()
	officialNewsLiveCache = map[string]officialNewsLiveCacheEntry{}
	officialNewsLiveLastCall = time.Time{}
	officialNewsLiveMu.Unlock()
	t.Cleanup(func() {
		officialNewsLiveOpts, officialNewsLiveMinGap, officialNewsLiveCacheTTL, officialNewsLiveNow = oldOpts, oldGap, oldTTL, oldNow
		officialNewsLiveMu.Lock()
		officialNewsLiveCache = map[string]officialNewsLiveCacheEntry{}
		officialNewsLiveLastCall = time.Time{}
		officialNewsLiveMu.Unlock()
	})
	api := seedOfficialNews(t, sampleNews())
	return f, api
}

func TestOfficialNewsToolLiveList(t *testing.T) {
	f, api := setupLive(t, livePosts())
	fixed := time.Date(2026, 12, 17, 2, 30, 0, 0, time.UTC) // 台灣時間 10:30
	officialNewsLiveNow = func() time.Time { return fixed }

	// live:true → 直接打官方 API，回傳比 DB 更新的文章；標記 live、附即時查詢時間、note 用即時版本。
	raw, err := mcpOfficialNews(context.Background(), api, map[string]any{"live": true})
	if err != nil {
		t.Fatalf("live list: %v", err)
	}
	m := raw.(map[string]any)
	if m["live"] != true || m["count"] != 3 || m["total"] != 3 || m["note"] != officialNewsLiveNote("2026-12-17 10:30") ||
		m["fetched_at"] != "2026-12-17 10:30" || m["fetched_at_utc"] != "2026-12-17T02:30:00Z" {
		t.Fatalf("live list 回應 = %v", m)
	}
	if _, ok := m["data_synced_at"]; ok {
		t.Error("live 回應不應帶 DB 的 data_synced_at")
	}
	items := m["items"].([]map[string]any)
	if items[0]["id"] != int64(80001) || items[0]["title"] != "慶祝活動 2026.12.14~12.20" || items[0]["date"] != "2026-12-17 17:00" ||
		items[0]["category"] != "慶祝活動" || items[0]["summary"] != "★ 第一彈：登入送魔法石" || items[0]["url"] != "https://towerofsaviors.com/80001/" {
		t.Errorf("第一筆 = %v", items[0])
	}
	if _, ok := items[0]["content_text"]; ok {
		t.Error("live 列表項目不應含 content_text")
	}
	// 無篩選時仍附站內 DB 的分類統計（若有）。
	if cats, _ := m["categories"].([]string); len(cats) == 0 {
		t.Errorf("無篩選 live 列表應附分類統計：%v", m["categories"])
	}
	if f.listHits != 1 || f.postHits != 0 {
		t.Errorf("請求數 list=%d post=%d，期望 1/0", f.listHits, f.postHits)
	}
	if q := f.lastList; q.Get("order_by") != "date" || q.Get("order") != "DESC" || q.Get("number") != "8" || !strings.Contains(q.Get("fields"), "content") {
		t.Errorf("官方 API 參數 = %v", q)
	}
	if strings.Contains(f.lastList.Get("fields"), "content_text") {
		t.Errorf("fields = %q", f.lastList.Get("fields"))
	}

	// 同參數 60 秒內回快取 → 不再打官方 API，fetched_at 仍是當初查詢時間。
	officialNewsLiveNow = func() time.Time { return fixed.Add(30 * time.Second) }
	raw2, err := mcpOfficialNews(context.Background(), api, map[string]any{"live": true})
	if err != nil {
		t.Fatal(err)
	}
	if m2 := raw2.(map[string]any); m2["count"] != 3 || m2["fetched_at"] != "2026-12-17 10:30" || m2["fetched_at_utc"] != "2026-12-17T02:30:00Z" {
		t.Errorf("快取回應 = %v", m2)
	}
	if f.listHits != 1 {
		t.Errorf("快取命中不應再打官方 API：listHits=%d", f.listHits)
	}

	// 不同參數 → 新請求；category、query、since、limit 有傳給官方 API。
	if _, err := mcpOfficialNews(context.Background(), api, map[string]any{"live": true, "category": "公告", "limit": 5}); err != nil {
		t.Fatal(err)
	}
	if f.listHits != 2 || f.lastList.Get("category") != "公告" || f.lastList.Get("number") != "5" {
		t.Errorf("category 查詢：hits=%d params=%v", f.listHits, f.lastList)
	}
	if _, err := mcpOfficialNews(context.Background(), api, map[string]any{"live": true, "query": "合作", "since": "2026-12-01", "limit": 5}); err != nil {
		t.Fatal(err)
	}
	if f.listHits != 3 || f.lastList.Get("search") != "合作" || f.lastList.Get("after") != "2026-11-30T16:00:00Z" || f.lastList.Get("number") != "20" {
		t.Errorf("query/since 查詢：hits=%d params=%v", f.listHits, f.lastList)
	}

	// live:false（或字串 "false"）→ 讀 DB，不打官方 API。
	before := f.listHits
	out, err := mcpOfficialNews(context.Background(), api, map[string]any{"live": false})
	if err != nil {
		t.Fatal(err)
	}
	if dm := out.(map[string]any); dm["count"] != 4 || dm["total"] != int64(4) || dm["note"] != officialNewsDBNote(api) || dm["live"] != nil {
		t.Errorf("DB 列表 = %v", dm)
	}
	if dm := out.(map[string]any); dm["fetched_at"] != nil {
		t.Errorf("DB 列表不應帶 fetched_at：%v", dm)
	}
	out, _ = mcpOfficialNews(context.Background(), api, map[string]any{"live": "false"})
	if f.listHits != before {
		t.Errorf("live:false 不應打官方 API")
	}
	if dm := out.(map[string]any); dm["count"] != 4 {
		t.Errorf("live:\"false\" 應讀 DB：%v", dm["count"])
	}
}

func TestOfficialNewsToolLiveGet(t *testing.T) {
	f, api := setupLive(t, livePosts())
	fixed := time.Date(2026, 12, 17, 2, 30, 0, 0, time.UTC) // 台灣時間 10:30
	officialNewsLiveNow = func() time.Time { return fixed }

	out, err := mcpOfficialNews(context.Background(), api, map[string]any{"id": 80001, "live": true})
	if err != nil {
		t.Fatalf("live get: %v", err)
	}
	m := out.(map[string]any)
	if m["found"] != true || m["live"] != true || m["id"] != int64(80001) || m["title"] != "慶祝活動 2026.12.14~12.20" ||
		m["date"] != "2026-12-17 17:00" || m["content_text"] != "★ 第一彈：登入送魔法石" ||
		m["note"] != officialNewsLiveNote("2026-12-17 10:30") ||
		m["fetched_at"] != "2026-12-17 10:30" || m["fetched_at_utc"] != "2026-12-17T02:30:00Z" {
		t.Errorf("live get 80001 = %v", m)
	}
	if f.postHits != 1 || f.listHits != 0 {
		t.Errorf("請求數 post=%d list=%d，期望 1/0", f.postHits, f.listHits)
	}

	// 同 id 再次查詢 → 快取。
	out, err = mcpOfficialNews(context.Background(), api, map[string]any{"id": float64(80001), "live": true})
	if err != nil {
		t.Fatal(err)
	}
	if got := out.(map[string]any); got["found"] != true {
		t.Errorf("快取 get = %v", got)
	}
	if f.postHits != 1 {
		t.Errorf("快取命中不應再打官方 API：postHits=%d", f.postHits)
	}

	// 官方查無此 id。
	out, err = mcpOfficialNews(context.Background(), api, map[string]any{"id": 999999, "live": true})
	if err != nil {
		t.Fatal(err)
	}
	m = out.(map[string]any)
	if m["found"] != false || m["live"] != true || m["id"] != int64(999999) || m["fetched_at"] != "2026-12-17 10:30" ||
		!strings.Contains(m["note"].(string), "官方網站查無官方消息 #999999") ||
		!strings.Contains(m["note"].(string), "即時查詢時間：2026-12-17 10:30（台灣時間）") {
		t.Errorf("live 找不到 = %v", m)
	}
	if _, ok := m["content_text"]; ok {
		t.Error("找不到時不應含 content_text")
	}

	// 站內 DB 的 id 也可 live 查（即時結果優先於 DB）。
	out, _ = mcpOfficialNews(context.Background(), api, map[string]any{"id": 70236, "live": true})
	if m := out.(map[string]any); m["found"] != false || m["live"] != true {
		t.Errorf("DB 有但官方沒有 → 應以官方即時結果為準：%v", m)
	}
	if f.postHits != 3 {
		t.Errorf("postHits=%d，期望 3", f.postHits)
	}
}

func TestOfficialNewsToolLiveError(t *testing.T) {
	f, api := setupLive(t, livePosts())
	f.failCode = http.StatusBadRequest // 不可重試的狀態碼（不拖慢測試）

	// 列表失敗 → 回錯並提示可改讀 DB；錯誤不進快取。
	if _, err := mcpOfficialNews(context.Background(), api, map[string]any{"live": true}); err == nil ||
		!strings.Contains(err.Error(), "即時查詢官方網站失敗") || !strings.Contains(err.Error(), "HTTP 400") {
		t.Errorf("live 列表錯誤 = %v", err)
	}
	if _, err := mcpOfficialNews(context.Background(), api, map[string]any{"live": true}); err == nil {
		t.Error("錯誤不應被快取")
	}
	if f.listHits != 2 {
		t.Errorf("錯誤不應被快取：listHits=%d，期望 2", f.listHits)
	}
	if _, err := mcpOfficialNews(context.Background(), api, map[string]any{"id": 80001, "live": true}); err == nil ||
		!strings.Contains(err.Error(), "即時查詢官方網站失敗（#80001）") {
		t.Errorf("live 單篇錯誤 = %v", err)
	}
	// DB 路徑不受影響。
	f.failCode = 0
	out, err := mcpOfficialNews(context.Background(), api, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if m := out.(map[string]any); m["count"] != 4 {
		t.Errorf("DB 列表應正常：%v", m["count"])
	}
}

func TestOfficialNewsToolLiveThrottle(t *testing.T) {
	f, api := setupLive(t, livePosts())
	officialNewsLiveMinGap = 60 * time.Millisecond
	start := time.Now()
	if _, err := mcpOfficialNews(context.Background(), api, map[string]any{"live": true, "limit": 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := mcpOfficialNews(context.Background(), api, map[string]any{"live": true, "limit": 2}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 50*time.Millisecond {
		t.Errorf("兩次 live 呼叫應至少間隔 60ms，實得 %v", elapsed)
	}
	if f.listHits != 2 {
		t.Errorf("listHits = %d，期望 2", f.listHits)
	}
	// 快取命中不觸發節流等待。
	officialNewsLiveCacheTTL = 60 * time.Second
	if _, err := mcpOfficialNews(context.Background(), api, map[string]any{"live": true, "limit": 2}); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if _, err := mcpOfficialNews(context.Background(), api, map[string]any{"live": true, "limit": 2}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed >= 40*time.Millisecond {
		t.Errorf("快取命中不應等待：%v", elapsed)
	}
	if f.listHits != 2 {
		t.Errorf("快取命中不應打 API：listHits=%d", f.listHits)
	}
}

// ───────────────────────── 資料更新時間（資料時效）─────────────────────────

// seedOfficialNewsWithMeta 預置官方消息並寫入同步 meta（syncAt／fullAt 為 UTC RFC3339）。
func seedOfficialNewsWithMeta(t *testing.T, items []db.OfficialNews, syncAt, fullAt string) *toolapi.API {
	t.Helper()
	api := seedOfficialNews(t, items)
	w, err := db.Open(api.DB.Path())
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	defer w.Close()
	if syncAt != "" {
		if err := w.SetMeta(officialnews.MetaSyncAt, syncAt); err != nil {
			t.Fatalf("SetMeta sync: %v", err)
		}
	}
	if fullAt != "" {
		if err := w.SetMeta(officialnews.MetaFullAt, fullAt); err != nil {
			t.Fatalf("SetMeta full: %v", err)
		}
	}
	return api
}

func TestOfficialNewsToolFreshness(t *testing.T) {
	api := seedOfficialNewsWithMeta(t, sampleNews(), "2026-12-17T02:05:00Z", "2026-12-16T16:07:36Z")
	oldNow := officialNewsNow
	officialNewsNow = func() time.Time { return time.Date(2026, 12, 17, 4, 47, 0, 0, time.UTC) } // 台灣 12:47
	t.Cleanup(func() { officialNewsNow = oldNow })

	// 列表：附 DB 最後同步時間（台灣時間）、距今、完整對帳時間；note 也寫明。
	out, err := mcpOfficialNews(context.Background(), api, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	if m["data_synced_at"] != "2026-12-17 10:05" || m["data_synced_at_utc"] != "2026-12-17T02:05:00Z" ||
		m["data_synced_ago"] != "2 小時前" || m["data_synced_age_minutes"] != 162 ||
		m["data_full_synced_at"] != "2026-12-17 00:07" {
		t.Errorf("list 時效欄位 = %v", m)
	}
	note, _ := m["note"].(string)
	if !strings.Contains(note, "站內資料庫最後同步：2026-12-17 10:05（台灣時間，2 小時前）") ||
		!strings.Contains(note, "最近一次完整對帳：2026-12-17 00:07（台灣時間）") ||
		!strings.Contains(note, officialNewsNoteBody) {
		t.Errorf("list note = %q", note)
	}

	// 單篇：同樣帶時效欄位與 note。
	out, err = mcpOfficialNews(context.Background(), api, map[string]any{"id": 70236})
	if err != nil {
		t.Fatal(err)
	}
	m = out.(map[string]any)
	if m["data_synced_at"] != "2026-12-17 10:05" || m["data_synced_ago"] != "2 小時前" ||
		m["data_synced_age_minutes"] != 162 || m["data_full_synced_at"] != "2026-12-17 00:07" {
		t.Errorf("get 時效欄位 = %v", m)
	}
	if note, _ := m["note"].(string); !strings.Contains(note, "站內資料庫最後同步：2026-12-17 10:05") {
		t.Errorf("get note = %q", note)
	}

	// 純圖片公告的 note 也要保留時效說明。
	out, _ = mcpOfficialNews(context.Background(), api, map[string]any{"id": 70251})
	if note, _ := out.(map[string]any)["note"].(string); !strings.Contains(note, "沒有文字內容") || !strings.Contains(note, "站內資料庫最後同步：2026-12-17 10:05") {
		t.Errorf("純圖片 note = %q", note)
	}

	// 找不到：附時效欄位，note 先講同步時間再講找不到。
	out, _ = mcpOfficialNews(context.Background(), api, map[string]any{"id": 999999})
	m = out.(map[string]any)
	if m["found"] != false || m["data_synced_at"] != "2026-12-17 10:05" || m["data_synced_ago"] != "2 小時前" {
		t.Errorf("找不到時效欄位 = %v", m)
	}
	if note, _ := m["note"].(string); !strings.Contains(note, "站內資料庫最後同步：2026-12-17 10:05") || !strings.Contains(note, "找不到官方消息 #999999") {
		t.Errorf("找不到 note = %q", note)
	}

	// 查無資料（空清單）：附時效欄位與同步說明。
	out, _ = mcpOfficialNews(context.Background(), api, map[string]any{"category": "不存在"})
	m = out.(map[string]any)
	if m["count"] != 0 || m["data_synced_at"] != "2026-12-17 10:05" {
		t.Errorf("空清單時效 = %v", m)
	}
	if note, _ := m["note"].(string); !strings.Contains(note, "查無符合") || !strings.Contains(note, "站內資料庫最後同步：2026-12-17 10:05") {
		t.Errorf("空清單 note = %q", note)
	}

	// 只有 full_at、沒有 sync_at：仍提供完整對帳時間，note 說明缺少最後同步紀錄。
	api2 := seedOfficialNewsWithMeta(t, sampleNews(), "", "2026-12-16T16:07:36Z")
	out, _ = mcpOfficialNews(context.Background(), api2, map[string]any{})
	m = out.(map[string]any)
	if _, ok := m["data_synced_at"]; ok {
		t.Error("沒有 sync_at 時不應出現 data_synced_at")
	}
	if m["data_full_synced_at"] != "2026-12-17 00:07" {
		t.Errorf("full_at 欄位 = %v", m["data_full_synced_at"])
	}
	if note, _ := m["note"].(string); !strings.Contains(note, "缺少最後同步時間紀錄") || !strings.Contains(note, "2026-12-17 00:07") {
		t.Errorf("只有 full_at 的 note = %q", note)
	}

	// 無法解析的 sync_at：原樣呈現、不計算距今、不 panic。
	api3 := seedOfficialNewsWithMeta(t, sampleNews(), "not-a-time", "")
	out, _ = mcpOfficialNews(context.Background(), api3, map[string]any{})
	m = out.(map[string]any)
	if m["data_synced_at"] != "not-a-time" {
		t.Errorf("無法解析的 sync_at = %v", m["data_synced_at"])
	}
	if _, ok := m["data_synced_ago"]; ok {
		t.Error("無法解析的 sync_at 不應有 data_synced_ago")
	}
	if note, _ := m["note"].(string); !strings.Contains(note, "站內資料庫最後同步：not-a-time。") {
		t.Errorf("無法解析 sync_at 的 note = %q", note)
	}
}

func TestOfficialNewsAgo(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-time.Minute, "剛剛"},
		{0, "剛剛"},
		{59 * time.Second, "剛剛"},
		{time.Minute, "1 分鐘前"},
		{59 * time.Minute, "59 分鐘前"},
		{time.Hour, "1 小時前"},
		{2*time.Hour + 42*time.Minute, "2 小時前"},
		{47 * time.Hour, "47 小時前"},
		{48 * time.Hour, "2 天前"},
		{24*24*time.Hour + 5*time.Hour, "24 天前"},
	}
	for _, c := range cases {
		if got := officialNewsAgo(c.d); got != c.want {
			t.Errorf("officialNewsAgo(%v) = %q，期望 %q", c.d, got, c.want)
		}
	}
}

// TestOfficialNewsDBResponseSingleSnapshot 回歸測試：同一份站內資料庫回應的 note
// 與 data_synced_* 欄位必須來自同一次快照（一次 meta 讀取＋一次時鐘讀取）。
// 舊寫法各自呼叫 officialNewsDBNote／officialNewsFreshness，會各讀一次時鐘與 meta：
// 若其間 cron 提交了新同步時間或跨過分鐘／天界線，note 與欄位會互相矛盾。
func TestOfficialNewsDBResponseSingleSnapshot(t *testing.T) {
	api := seedOfficialNewsWithMeta(t, sampleNews(), "2026-12-17T02:05:00Z", "2026-12-16T16:07:36Z")
	oldNow := officialNewsNow
	t.Cleanup(func() { officialNewsNow = oldNow })
	base := time.Date(2026, 12, 17, 4, 47, 0, 0, time.UTC) // 距 syncAt 162 分鐘＝2 小時前

	calls := 0
	officialNewsNow = func() time.Time {
		// 每次讀時鐘都往後跳 2 小時：若同一回應讀兩次，第二次會得到「4 小時前」（466 分）。
		n := calls
		calls++
		return base.Add(time.Duration(n) * 2 * time.Hour)
	}
	check := func(name string, m map[string]any) {
		t.Helper()
		note, _ := m["note"].(string)
		if m["data_synced_ago"] != "2 小時前" || m["data_synced_age_minutes"] != 162 {
			t.Errorf("%s：時效欄位 = %v（note=%q）", name, m, note)
		}
		if !strings.Contains(note, "站內資料庫最後同步：2026-12-17 10:05（台灣時間，2 小時前）") {
			t.Errorf("%s：note 與欄位不一致：%q", name, note)
		}
		if calls != 1 {
			t.Errorf("%s：officialNewsNow 被呼叫 %d 次，預期 1 次", name, calls)
		}
	}

	cases := []struct {
		name string
		args map[string]any
	}{
		{"list", map[string]any{}},
		{"get", map[string]any{"id": 70236}},
		{"not-found", map[string]any{"id": 999999}},
		{"empty", map[string]any{"category": "不存在"}},
	}
	for _, tc := range cases {
		calls = 0
		out, err := mcpOfficialNews(context.Background(), api, tc.args)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		check(tc.name, out.(map[string]any))
	}
}
