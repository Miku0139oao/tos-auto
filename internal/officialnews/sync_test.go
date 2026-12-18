package officialnews

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func testDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// fastRetry 把重試退避改成 0（測試不必真的等 1s、4s）。
func fastRetry(t *testing.T) {
	t.Helper()
	old := wpRetryBackoff
	wpRetryBackoff = func(int) time.Duration { return 0 }
	t.Cleanup(func() { wpRetryBackoff = old })
}

// fakeWP 模擬 WordPress.com API：/posts（依 query 過濾、排序、分頁）與 /posts/{id}。
type fakeWP struct {
	mu           sync.Mutex
	posts        []wpPost
	found        int            // >0 時覆寫列表回報的 found
	hideFromList map[int64]bool // 列表時略過（模擬分頁期間位移）
	failN        int            // 接下來 N 個請求回錯誤（重試測試）
	failStatus   int            // failN 的狀態碼（0＝500）
	failPage     int            // 指定頁碼回錯誤（分頁中途失敗測試）
	failPageN    int            // failPage 還失敗幾次
	requests     []url.Values   // /posts 列表請求
	postReqs     []int64        // /posts/{id} 單篇請求
}

func (f *fakeWP) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		fail := func(code int) {
			if code == 0 {
				code = http.StatusInternalServerError
			}
			http.Error(w, "boom", code)
		}
		if strings.HasPrefix(r.URL.Path, "/posts/") {
			id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/posts/"), 10, 64)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			f.postReqs = append(f.postReqs, id)
			if f.failN > 0 {
				f.failN--
				fail(f.failStatus)
				return
			}
			for _, p := range f.posts {
				if p.ID == id {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(p)
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"unknown_post","message":"Unknown post"}`))
			return
		}
		if r.URL.Path != "/posts" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		f.requests = append(f.requests, q)
		if f.failN > 0 {
			f.failN--
			fail(f.failStatus)
			return
		}
		if f.failPage > 0 && q.Get("page") == strconv.Itoa(f.failPage) && f.failPageN > 0 {
			f.failPageN--
			fail(f.failStatus)
			return
		}
		posts := make([]wpPost, 0, len(f.posts))
		for _, p := range f.posts {
			if f.hideFromList[p.ID] {
				continue
			}
			posts = append(posts, p)
		}
		if since := q.Get("modified_after"); since != "" {
			t, _ := time.Parse(time.RFC3339, since)
			var keep []wpPost
			for _, p := range posts {
				mt, err := time.Parse(time.RFC3339, p.Modified)
				if err == nil && mt.After(t) {
					keep = append(keep, p)
				}
			}
			posts = keep
		}
		if after := q.Get("after"); after != "" {
			t, _ := time.Parse(time.RFC3339, after)
			var keep []wpPost
			for _, p := range posts {
				dt, err := time.Parse(time.RFC3339, p.Date)
				if err == nil && dt.After(t) {
					keep = append(keep, p)
				}
			}
			posts = keep
		}
		if cat := q.Get("category"); cat != "" {
			var keep []wpPost
			for _, p := range posts {
				if _, ok := p.Categories[cat]; ok {
					keep = append(keep, p)
				}
			}
			posts = keep
		}
		if search := strings.ToLower(strings.TrimSpace(q.Get("search"))); search != "" {
			terms := strings.Fields(search)
			var keep []wpPost
			for _, p := range posts {
				hay := strings.ToLower(p.Title + "\n" + p.Content)
				ok := true
				for _, term := range terms {
					if !strings.Contains(hay, term) {
						ok = false
						break
					}
				}
				if ok {
					keep = append(keep, p)
				}
			}
			posts = keep
		}
		if q.Get("order_by") == "modified" {
			sort.SliceStable(posts, func(i, j int) bool { return posts[i].Modified < posts[j].Modified })
		} else {
			sort.SliceStable(posts, func(i, j int) bool { return posts[i].Date > posts[j].Date })
		}
		found := len(posts)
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
		end := start + number
		if start > len(posts) {
			start = len(posts)
		}
		if end > len(posts) {
			end = len(posts)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(wpPage{Found: found, Posts: posts[start:end]})
	})
}

func (f *fakeWP) reqs() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.requests...)
}

func (f *fakeWP) singleReqs() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int64(nil), f.postReqs...)
}

func (f *fakeWP) resetReqs() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests, f.postReqs = nil, nil
}

func (f *fakeWP) setPosts(posts ...wpPost) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts = posts
}

func newFakeWP(t *testing.T, posts ...wpPost) (*fakeWP, *httptest.Server) {
	t.Helper()
	f := &fakeWP{posts: posts}
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)
	return f, srv
}

func mkPost(id int64, date, modified, title, content string, cats ...string) wpPost {
	p := wpPost{
		ID:       id,
		Date:     date,
		Modified: modified,
		Title:    title,
		URL:      "https://towerofsaviors.com/" + strconv.FormatInt(id, 10) + "/",
		Content:  content,
	}
	if len(cats) > 0 {
		p.Categories = map[string]struct {
			ID   int64  `json:"ID"`
			Name string `json:"name"`
		}{}
		for i, c := range cats {
			p.Categories[c] = struct {
				ID   int64  `json:"ID"`
				Name string `json:"name"`
			}{ID: int64(i + 1), Name: c}
		}
	}
	return p
}

func TestSyncInitialFullThenIncremental(t *testing.T) {
	fastRetry(t)
	f, srv := newFakeWP(t,
		mkPost(101, "2026-12-10T18:00:00+08:00", "2026-12-10T18:00:00+08:00", "慶祝活動 2026.12.07~12.13", `<p>慶祝活動 2026.12.07~12.13</p><p>★ 第一彈：登入送魔法石</p>`, "公告"),
		mkPost(102, "2026-12-11T17:00:00+08:00", "2026-12-11T17:00:00+08:00", "新聞稿 &#8211; 新角色登場", `<h1>新聞稿</h1><p>內容 &amp; 更多</p>`, "新聞稿", "遊戲新聞"),
		mkPost(103, "2026-12-12T18:00:00+08:00", "2026-12-12T18:00:00+08:00", "版本更新 2026.12", `<p>維護時間</p>`, "版本更新"),
	)
	d := testDB(t)
	opts := Options{BaseURL: srv.URL, PageSize: 2}

	res, err := Sync(context.Background(), d, opts)
	if err != nil {
		t.Fatalf("第一次 Sync: %v", err)
	}
	if !res.Full || res.Inserted != 3 || res.Updated != 0 || res.Deleted != 0 || res.Fetched != 3 || res.Total != 3 || res.Pages != 2 || res.Found != 3 {
		t.Fatalf("第一次結果 = %+v", res)
	}
	// 首次全量：order_by=date DESC、fields 含全部欄位（含內文）。
	reqs := f.reqs()
	if len(reqs) != 2 {
		t.Fatalf("全量請求數 = %d，期望 2（分頁）", len(reqs))
	}
	for i, q := range reqs {
		if q.Get("order_by") != "date" || q.Get("order") != "DESC" || q.Get("number") != "2" || q.Get("page") != strconv.Itoa(i+1) {
			t.Errorf("第 %d 個請求參數不符：%v", i+1, q)
		}
		if !strings.Contains(q.Get("fields"), "content") || !strings.Contains(q.Get("fields"), "categories") {
			t.Errorf("fields = %q", q.Get("fields"))
		}
		if q.Get("modified_after") != "" {
			t.Errorf("全量不應帶 modified_after：%v", q)
		}
	}
	if got := f.singleReqs(); len(got) != 0 {
		t.Errorf("首次全量不應逐篇抓：%v", got)
	}
	wantWM := "2026-12-12T10:00:00Z" // 18:00+08 → UTC
	if res.Watermark != wantWM {
		t.Errorf("Watermark = %q，期望 %q", res.Watermark, wantWM)
	}
	if got, _, _ := d.GetMeta(MetaWatermark); got != wantWM {
		t.Errorf("DB watermark = %q，期望 %q", got, wantWM)
	}
	if v, ok, _ := d.GetMeta(MetaFullAt); !ok || v == "" {
		t.Errorf("全量後應寫 %s", MetaFullAt)
	}
	if v, ok, _ := d.GetMeta(MetaSyncAt); !ok || v == "" {
		t.Errorf("同步後應寫 %s", MetaSyncAt)
	}

	// 資料內容。
	n, ok, err := d.GetOfficialNews(101)
	if err != nil || !ok {
		t.Fatalf("GetOfficialNews(101) ok=%v err=%v", ok, err)
	}
	if n.Title != "慶祝活動 2026.12.07~12.13" || n.Category != CelebrationCategory || n.PublishedAt != "2026-12-10T10:00:00Z" {
		t.Errorf("101 = %+v", n)
	}
	if n.Summary != "★ 第一彈：登入送魔法石" {
		t.Errorf("101 summary = %q", n.Summary)
	}
	if n.ContentText != "慶祝活動 2026.12.07~12.13\n★ 第一彈：登入送魔法石" {
		t.Errorf("101 text = %q", n.ContentText)
	}
	if len(n.Categories) != 1 || n.Categories[0] != "公告" {
		t.Errorf("101 categories = %v", n.Categories)
	}
	n, _, _ = d.GetOfficialNews(102)
	if n.Title != "新聞稿 – 新角色登場" || n.Category != "新聞稿" || len(n.Categories) != 2 || n.Categories[0] != "新聞稿" || n.Categories[1] != "遊戲新聞" {
		t.Errorf("102 = %+v", n)
	}
	if n.Summary != "新聞稿\n內容 & 更多" {
		t.Errorf("102 summary = %q", n.Summary)
	}

	// 第二次：無變更 → 增量、1 個請求、modified_after = watermark - 1 分鐘。
	// （watermark-1 分鐘的重疊讓剛好落在 watermark 的那篇會被冪等重抓一次。）
	f.resetReqs()
	res, err = Sync(context.Background(), d, opts)
	if err != nil {
		t.Fatalf("第二次 Sync: %v", err)
	}
	if res.Full || res.Fetched != 1 || res.Inserted != 0 || res.Updated != 1 || res.Deleted != 0 || res.Total != 3 || res.Pages != 1 || res.Found != 1 {
		t.Fatalf("第二次結果 = %+v", res)
	}
	if res.Watermark != wantWM {
		t.Errorf("無變更時 watermark 不應改變：%q", res.Watermark)
	}
	reqs = f.reqs()
	if len(reqs) != 1 {
		t.Fatalf("增量請求數 = %d，期望 1", len(reqs))
	}
	if q := reqs[0]; q.Get("order_by") != "modified" || q.Get("order") != "ASC" || q.Get("modified_after") != "2026-12-12T09:59:00Z" {
		t.Errorf("增量請求參數不符：%v", q)
	}

	// 第三次：102 被官方修改 → 增量抓到 2 篇（102 + watermark 那篇 103）並更新。
	f.mu.Lock()
	f.posts[1].Modified = "2026-12-13T09:00:00+08:00"
	f.posts[1].Content = `<p>更正後的內容</p>`
	f.mu.Unlock()
	f.resetReqs()
	res, err = Sync(context.Background(), d, opts)
	if err != nil {
		t.Fatalf("第三次 Sync: %v", err)
	}
	if res.Full || res.Fetched != 2 || res.Inserted != 0 || res.Updated != 2 || res.Total != 3 || res.Pages != 1 || res.Found != 2 {
		t.Fatalf("第三次結果 = %+v", res)
	}
	wantWM2 := "2026-12-13T01:00:00Z"
	if res.Watermark != wantWM2 {
		t.Errorf("Watermark = %q，期望 %q", res.Watermark, wantWM2)
	}
	if v, _, _ := d.GetMeta(MetaWatermark); v != wantWM2 {
		t.Errorf("DB watermark = %q，期望 %q", v, wantWM2)
	}
	n, _, _ = d.GetOfficialNews(102)
	if n.ContentText != "更正後的內容" || n.Summary != "更正後的內容" || n.ModifiedAt != wantWM2 {
		t.Errorf("102 更新後 = %+v", n)
	}
}

func TestSyncIncrementalPagination(t *testing.T) {
	fastRetry(t)
	f, srv := newFakeWP(t, mkPost(1, "2026-12-01T10:00:00Z", "2026-12-01T10:00:00Z", "起點", "<p>a</p>", "公告"))
	d := testDB(t)
	opts := Options{BaseURL: srv.URL, PageSize: 2}
	if _, err := Sync(context.Background(), d, opts); err != nil {
		t.Fatalf("初始全量: %v", err)
	}
	f.mu.Lock()
	f.posts = append(f.posts,
		mkPost(2, "2026-12-02T10:00:00Z", "2026-12-02T10:00:00Z", "二", "<p>b</p>", "公告"),
		mkPost(5, "2026-12-05T10:00:00Z", "2026-12-05T10:00:00Z", "五", "<p>e</p>", "公告"),
		mkPost(3, "2026-12-03T10:00:00Z", "2026-12-03T10:00:00Z", "三", "<p>c</p>", "公告"),
		mkPost(6, "2026-12-06T10:00:00Z", "2026-12-06T10:00:00Z", "六", "<p>f</p>", "公告"),
		mkPost(4, "2026-12-04T10:00:00Z", "2026-12-04T10:00:00Z", "四", "<p>d</p>", "公告"),
	)
	f.requests = nil
	f.mu.Unlock()
	res, err := Sync(context.Background(), d, opts)
	if err != nil {
		t.Fatalf("增量 Sync: %v", err)
	}
	// 6 篇符合（含 watermark 那篇被重抓）→ 每個非空頁 2 篇 ×3 頁。
	if res.Full || res.Inserted != 5 || res.Updated != 1 || res.Fetched != 6 || res.Pages != 3 || res.Found != 6 || res.Total != 6 {
		t.Fatalf("增量分頁結果 = %+v", res)
	}
	if res.Watermark != "2026-12-06T10:00:00Z" {
		t.Errorf("Watermark = %q", res.Watermark)
	}
	// 第 3 頁剛好滿（6 篇，頁大小 2）→ 多打第 4 個請求確認到底回空。
	if got := len(f.reqs()); got != 4 {
		t.Errorf("請求數 = %d，期望 4（3 個非空頁＋1 個確認到底的空頁）", got)
	}
}

func TestSyncFullReconcilesDeletionsAndWeeklySchedule(t *testing.T) {
	fastRetry(t)
	posts := []wpPost{
		mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "甲", "<p>a</p>", "公告"),
		mkPost(102, "2026-12-11T10:00:00Z", "2026-12-11T10:00:00Z", "乙", "<p>b</p>", "公告"),
		mkPost(103, "2026-12-12T10:00:00Z", "2026-12-12T10:00:00Z", "丙", "<p>c</p>", "公告"),
	}
	f, srv := newFakeWP(t, posts...)
	d := testDB(t)
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	opts := Options{BaseURL: srv.URL, PageSize: 2, Now: func() time.Time { return now }}
	if res, err := Sync(context.Background(), d, opts); err != nil || !res.Full || res.Inserted != 3 {
		t.Fatalf("初始全量 res=%+v err=%v", res, err)
	}
	fullAt1, _, _ := d.GetMeta(MetaFullAt)

	// 3 天後：仍是增量（< 7 天）。
	now = now.Add(72 * time.Hour)
	f.resetReqs()
	if res, err := Sync(context.Background(), d, opts); err != nil || res.Full {
		t.Fatalf("3 天後應為增量 res=%+v err=%v", res, err)
	}
	for _, q := range f.reqs() {
		if q.Get("order_by") != "modified" {
			t.Errorf("未滿 7 天不應走對帳列表：%v", q)
		}
	}

	// 官方刪掉 103、新增 104；5 天後自動全量對帳（diff）：只列 ID＋modified，
	// 只重抓新增的 104，並向官方確認 103 已消失後刪除。
	f.mu.Lock()
	f.posts = []wpPost{
		mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "甲", "<p>a</p>", "公告"),
		mkPost(102, "2026-12-11T10:00:00Z", "2026-12-11T10:00:00Z", "乙", "<p>b</p>", "公告"),
		mkPost(104, "2026-12-14T10:00:00Z", "2026-12-14T10:00:00Z", "丁", "<p>d</p>", "公告"),
	}
	f.mu.Unlock()
	f.resetReqs()
	now = now.Add(5 * 24 * time.Hour)
	res, err := Sync(context.Background(), d, opts)
	if err != nil {
		t.Fatalf("全量對帳: %v", err)
	}
	if !res.Full || res.Inserted != 1 || res.Updated != 0 || res.Fetched != 1 || res.Deleted != 1 || res.Total != 3 || res.Found != 3 || res.Pages != 2 {
		t.Fatalf("全量對帳結果 = %+v", res)
	}
	// 列表只帶輕量欄位（不含內文）；只逐篇抓 104（新增）與 103（確認已下架）。
	for _, q := range f.reqs() {
		if q.Get("fields") != apiLightFields {
			t.Errorf("diff 對帳列表應只取輕量欄位 %q，實得 %q", apiLightFields, q.Get("fields"))
		}
		if q.Get("order_by") != "date" || q.Get("order") != "DESC" {
			t.Errorf("diff 對帳列表參數不符：%v", q)
		}
	}
	if got := fmt.Sprint(f.singleReqs()); got != "[104 103]" {
		t.Errorf("單篇請求 = %s，期望 [104 103]（先抓新增／修改，再確認要刪的）", got)
	}
	if _, ok, _ := d.GetOfficialNews(103); ok {
		t.Error("103 應已被刪除")
	}
	if n, ok, _ := d.GetOfficialNews(104); !ok || n.ContentText != "d" {
		t.Errorf("104 應已入庫：ok=%v n=%+v", ok, n)
	}
	fullAt2, _, _ := d.GetMeta(MetaFullAt)
	if fullAt2 == fullAt1 || fullAt2 == "" {
		t.Errorf("全量對帳後 %s 應更新：%q → %q", MetaFullAt, fullAt1, fullAt2)
	}

	// 再過 1 小時 Full:true 強制對帳、但沒有任何變更 → 0 篇抓取、0 篇刪除、0 個單篇請求。
	now = now.Add(time.Hour)
	forced := opts
	forced.Full = true
	f.resetReqs()
	res, err = Sync(context.Background(), d, forced)
	if err != nil || !res.Full {
		t.Fatalf("Full:true 應強制對帳 res=%+v err=%v", res, err)
	}
	if res.Fetched != 0 || res.Inserted != 0 || res.Updated != 0 || res.Deleted != 0 || res.Total != 3 || res.Pages != 2 || res.Found != 3 {
		t.Errorf("無變更對帳結果 = %+v", res)
	}
	if got := f.singleReqs(); len(got) != 0 {
		t.Errorf("無變更對帳不應逐篇抓：%v", got)
	}
	if got := len(f.reqs()); got != 2 {
		t.Errorf("對帳列表請求數 = %d，期望 2", got)
	}
}

func TestSyncFullDiffOnlyFetchesChanged(t *testing.T) {
	fastRetry(t)
	f, srv := newFakeWP(t,
		mkPost(101, "2026-12-01T10:00:00Z", "2026-12-01T10:00:00Z", "一", "<p>a</p>", "公告"),
		mkPost(102, "2026-12-02T10:00:00Z", "2026-12-02T10:00:00Z", "二", "<p>b</p>", "公告"),
		mkPost(103, "2026-12-03T10:00:00Z", "2026-12-03T10:00:00Z", "三", "<p>c</p>", "公告"),
		mkPost(104, "2026-12-04T10:00:00Z", "2026-12-04T10:00:00Z", "四", "<p>d</p>", "公告"),
	)
	d := testDB(t)
	opts := Options{BaseURL: srv.URL, PageSize: 2}
	if res, err := Sync(context.Background(), d, opts); err != nil || res.Inserted != 4 {
		t.Fatalf("初始全量 res=%+v err=%v", res, err)
	}
	// 官方修改 102（modified 變新）並新增 105；101、103、104 不變。
	f.mu.Lock()
	f.posts[1].Modified = "2026-12-05T10:00:00Z"
	f.posts[1].Content = `<p>更正 b</p>`
	f.posts = append(f.posts, mkPost(105, "2026-12-06T10:00:00Z", "2026-12-06T10:00:00Z", "五", "<p>e</p>", "公告"))
	f.mu.Unlock()
	f.resetReqs()
	forced := opts
	forced.Full = true
	res, err := Sync(context.Background(), d, forced)
	if err != nil {
		t.Fatalf("diff 對帳: %v", err)
	}
	if !res.Full || res.Inserted != 1 || res.Updated != 1 || res.Fetched != 2 || res.Deleted != 0 || res.Total != 5 || res.Found != 5 || res.Pages != 3 {
		t.Fatalf("res = %+v", res)
	}
	if got := fmt.Sprint(f.singleReqs()); got != "[102 105]" {
		t.Errorf("只應抓修改的 102 與新增的 105：%s", got)
	}
	if res.Watermark != "2026-12-06T10:00:00Z" {
		t.Errorf("Watermark = %q", res.Watermark)
	}
	if n, _, _ := d.GetOfficialNews(102); n.ContentText != "更正 b" || n.ModifiedAt != "2026-12-05T10:00:00Z" {
		t.Errorf("102 更新後 = %+v", n)
	}
	if n, ok, _ := d.GetOfficialNews(105); !ok || n.ContentText != "e" {
		t.Errorf("105 = %+v ok=%v", n, ok)
	}
}

func TestSyncFullDiffBulkFallbackWhenManyChanged(t *testing.T) {
	fastRetry(t)
	f, srv := newFakeWP(t,
		mkPost(101, "2026-12-01T10:00:00Z", "2026-12-01T10:00:00Z", "一", "<p>a</p>", "公告"),
		mkPost(102, "2026-12-02T10:00:00Z", "2026-12-02T10:00:00Z", "二", "<p>b</p>", "公告"),
		mkPost(103, "2026-12-03T10:00:00Z", "2026-12-03T10:00:00Z", "三", "<p>c</p>", "公告"),
	)
	d := testDB(t)
	opts := Options{BaseURL: srv.URL, PageSize: 2}
	if _, err := Sync(context.Background(), d, opts); err != nil {
		t.Fatalf("初始全量: %v", err)
	}
	// 三篇都被修改 → 需重抓 3 篇 > MaxDiffFetches=1 → 退回整頁全量下載（不逐篇抓）。
	f.mu.Lock()
	for i := range f.posts {
		f.posts[i].Modified = "2026-12-08T10:00:00Z"
		f.posts[i].Content = fmt.Sprintf("<p>改 %d</p>", f.posts[i].ID)
	}
	f.mu.Unlock()
	f.resetReqs()
	forced := opts
	forced.Full = true
	forced.MaxDiffFetches = 1
	res, err := Sync(context.Background(), d, forced)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if !res.Full || res.Updated != 3 || res.Inserted != 0 || res.Fetched != 3 || res.Deleted != 0 || res.Total != 3 || res.Pages != 2 || res.Found != 3 {
		t.Fatalf("res = %+v", res)
	}
	if got := f.singleReqs(); len(got) != 0 {
		t.Errorf("退回整頁全量時不應逐篇抓：%v", got)
	}
	// 第 1、2 個請求是 diff 列表（輕量欄位，3 篇分兩頁），接下來 2 個是整頁全量（含內文）。
	reqs := f.reqs()
	if len(reqs) != 4 {
		t.Fatalf("請求數 = %d，期望 4（2 次列表＋2 頁全量）", len(reqs))
	}
	if reqs[0].Get("fields") != apiLightFields || reqs[1].Get("fields") != apiLightFields || !strings.Contains(reqs[2].Get("fields"), "content") || !strings.Contains(reqs[3].Get("fields"), "content") {
		t.Errorf("請求順序／欄位不符：%q / %q / %q / %q", reqs[0].Get("fields"), reqs[1].Get("fields"), reqs[2].Get("fields"), reqs[3].Get("fields"))
	}
	if n, _, _ := d.GetOfficialNews(102); n.ContentText != "改 102" {
		t.Errorf("102 = %q", n.ContentText)
	}
}

func TestSyncReconcileDeleteVerifiesAliveBeforeDeleting(t *testing.T) {
	fastRetry(t)
	f, srv := newFakeWP(t,
		mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "甲", "<p>a</p>", "公告"),
		mkPost(102, "2026-12-11T10:00:00Z", "2026-12-11T10:00:00Z", "乙", "<p>b</p>", "公告"),
		mkPost(103, "2026-12-12T10:00:00Z", "2026-12-12T10:00:00Z", "丙", "<p>c</p>", "公告"),
	)
	d := testDB(t)
	opts := Options{BaseURL: srv.URL, PageSize: 10}
	if _, err := Sync(context.Background(), d, opts); err != nil {
		t.Fatalf("初始全量: %v", err)
	}
	// 模擬分頁期間位移：清單漏了還活著的 101（但 /posts/101 仍抓得到），103 真的下架。
	f.mu.Lock()
	f.posts = []wpPost{
		mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "甲", "<p>a 新版</p>", "公告"),
		mkPost(102, "2026-12-11T10:00:00Z", "2026-12-11T10:00:00Z", "乙", "<p>b</p>", "公告"),
	}
	f.hideFromList = map[int64]bool{101: true}
	f.mu.Unlock()
	f.resetReqs()
	forced := opts
	forced.Full = true
	res, err := Sync(context.Background(), d, forced)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	// 清單只看到 102（found=1）→ 101、103 不在 seen：逐篇確認 → 101 還活著（保留並更新）、103 404（刪除）。
	if res.Deleted != 1 || res.Updated != 1 || res.Fetched != 1 || res.Total != 2 || res.Found != 1 || res.Pages != 1 || res.Inserted != 0 {
		t.Fatalf("res = %+v", res)
	}
	if _, ok, _ := d.GetOfficialNews(101); !ok {
		t.Error("101 仍存在於官方，不應被誤刪")
	}
	if n, _, _ := d.GetOfficialNews(101); n.ContentText != "a 新版" {
		t.Errorf("101 應順手更新為新版內容：%q", n.ContentText)
	}
	if _, ok, _ := d.GetOfficialNews(103); ok {
		t.Error("103 真的下架，應被刪除")
	}
	if got := fmt.Sprint(f.singleReqs()); got != "[101 103]" {
		t.Errorf("單篇確認 = %s，期望 [101 103]", got)
	}
}

func TestSyncFullSkipsDeleteWhenCountMismatch(t *testing.T) {
	fastRetry(t)
	f, srv := newFakeWP(t,
		mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "甲", "<p>a</p>", "公告"),
		mkPost(102, "2026-12-11T10:00:00Z", "2026-12-11T10:00:00Z", "乙", "<p>b</p>", "公告"),
		mkPost(103, "2026-12-12T10:00:00Z", "2026-12-12T10:00:00Z", "丙", "<p>c</p>", "公告"),
	)
	d := testDB(t)
	opts := Options{BaseURL: srv.URL, PageSize: 2}
	if _, err := Sync(context.Background(), d, opts); err != nil {
		t.Fatalf("初始全量: %v", err)
	}
	fullAt, _, _ := d.GetMeta(MetaFullAt)

	// 分頁期間官方又發了新文章：API found=5 但這輪只拿到 2 篇 → 不做刪除、不更新 full_at。
	f.mu.Lock()
	f.posts = f.posts[:2]
	f.found = 5
	f.mu.Unlock()
	forced := opts
	forced.Full = true
	var logs []string
	forced.Logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	res, err := Sync(context.Background(), d, forced)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if !res.Full || res.Deleted != 0 || res.Total != 3 || res.Found != 5 || res.Pages != 1 || res.Updated != 0 || res.Fetched != 0 {
		t.Fatalf("不符預期 = %+v", res)
	}
	if n, _ := d.CountOfficialNews(); n != 3 {
		t.Errorf("不該刪任何文章，DB 剩 %d 篇", n)
	}
	if got, _, _ := d.GetMeta(MetaFullAt); got != fullAt {
		t.Errorf("數量對不上時不應更新 %s：%q → %q", MetaFullAt, fullAt, got)
	}
	if len(logs) == 0 || !strings.Contains(logs[0], "不做刪除對帳") {
		t.Errorf("應記錄不刪除的原因，logs=%v", logs)
	}
}

func TestSyncFoundZeroIsErrorAndKeepsRows(t *testing.T) {
	fastRetry(t)
	d := testDB(t)
	f, srv := newFakeWP(t, mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "甲", "<p>a</p>", "公告"))
	if _, err := Sync(context.Background(), d, Options{BaseURL: srv.URL}); err != nil {
		t.Fatalf("初始全量: %v", err)
	}
	// 來源異常回 0 篇：回錯、不刪任何東西。
	f.setPosts()
	res, err := Sync(context.Background(), d, Options{BaseURL: srv.URL, Full: true})
	if err == nil || !strings.Contains(err.Error(), "0 篇") {
		t.Fatalf("found=0 應回錯，實得 err=%v", err)
	}
	if res.Deleted != 0 {
		t.Errorf("found=0 不得刪除：%+v", res)
	}
	if n, _ := d.CountOfficialNews(); n != 1 {
		t.Errorf("既有文章應保留，DB 有 %d 篇", n)
	}
	if res.Full != true || res.Fetched != 0 {
		t.Errorf("res = %+v", res)
	}
}

func TestSyncFoundPositiveButNoPostsIsError(t *testing.T) {
	fastRetry(t)
	// 來源異常回 {found:3400, posts:[]}：不可靜默成功（不寫 sync_at／full_at／watermark），也不能刪任何資料。
	f, srv := newFakeWP(t)
	f.found = 3400
	d := testDB(t)
	res, err := Sync(context.Background(), d, Options{BaseURL: srv.URL})
	if err == nil || !strings.Contains(err.Error(), "取得 0 篇") {
		t.Fatalf("首次全量應回錯，實得 err=%v res=%+v", err, res)
	}
	if res.Inserted != 0 || res.Fetched != 0 || res.Found != 3400 {
		t.Errorf("res = %+v", res)
	}
	for _, k := range []string{MetaSyncAt, MetaFullAt, MetaWatermark} {
		if v, ok, _ := d.GetMeta(k); ok && v != "" {
			t.Errorf("失敗時不應寫 %s：%q", k, v)
		}
	}

	// 有資料的 DB：diff 對帳時回 {found:5, posts:[]} → 回錯、不刪。
	f2, srv2 := newFakeWP(t, mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "甲", "<p>a</p>", "公告"))
	d2 := testDB(t)
	if _, err := Sync(context.Background(), d2, Options{BaseURL: srv2.URL}); err != nil {
		t.Fatalf("初始全量: %v", err)
	}
	fullAt, _, _ := d2.GetMeta(MetaFullAt)
	f2.mu.Lock()
	f2.posts = nil
	f2.found = 5
	f2.mu.Unlock()
	if _, err := Sync(context.Background(), d2, Options{BaseURL: srv2.URL, Full: true}); err == nil || !strings.Contains(err.Error(), "取得 0 篇") {
		t.Fatalf("diff 對帳應回錯，實得 %v", err)
	}
	if n, _ := d2.CountOfficialNews(); n != 1 {
		t.Errorf("不應刪除任何文章，DB 有 %d 篇", n)
	}
	if got, _, _ := d2.GetMeta(MetaFullAt); got != fullAt {
		t.Errorf("失敗時不應更新 full_at：%q → %q", fullAt, got)
	}

	// 增量：found>0 但第 1 頁回空 → 回錯、不推進 watermark。
	f2.mu.Lock()
	f2.posts = []wpPost{mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "甲", "<p>a</p>", "公告")}
	f2.found = 0
	f2.mu.Unlock()
	// 讓 found 只在增量查詢時 >0：直接用自訂 handler 太麻煩，改成 found 固定 1、posts 被 hide。
	f2.mu.Lock()
	f2.found = 1
	f2.hideFromList = map[int64]bool{101: true}
	f2.mu.Unlock()
	if _, err := Sync(context.Background(), d2, Options{BaseURL: srv2.URL}); err == nil || !strings.Contains(err.Error(), "增量查詢回報 1 篇但取得 0 篇") {
		t.Fatalf("增量不一致應回錯，實得 %v", err)
	}
	if v, _, _ := d2.GetMeta(MetaWatermark); v != "2026-12-10T10:00:00Z" {
		t.Errorf("失敗時 watermark 不應改變：%q", v)
	}
}

func TestSyncFullAllUnparseableFails(t *testing.T) {
	fastRetry(t)
	_, srv := newFakeWP(t, wpPost{ID: 201, Date: "not-a-date", Title: "壞日期", Content: "<p>x</p>"})
	d := testDB(t)
	res, err := Sync(context.Background(), d, Options{BaseURL: srv.URL})
	if err == nil || !strings.Contains(err.Error(), "未取得任何可入庫") {
		t.Fatalf("全數無法解析應回錯，實得 err=%v res=%+v", err, res)
	}
	if n, _ := d.CountOfficialNews(); n != 0 {
		t.Errorf("DB 應為空，實得 %d", n)
	}
	if got, ok, _ := d.GetMeta(MetaFullAt); ok && got != "" {
		t.Errorf("失敗時不應寫 %s：%q", MetaFullAt, got)
	}
	if got, ok, _ := d.GetMeta(MetaSyncAt); ok && got != "" {
		t.Errorf("失敗時不應寫 %s：%q", MetaSyncAt, got)
	}
}

func TestSyncSkipsUnparseablePosts(t *testing.T) {
	fastRetry(t)
	_, srv := newFakeWP(t,
		wpPost{ID: 201, Date: "not-a-date", Title: "壞日期", Content: "<p>x</p>"},
		mkPost(202, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "好的", "<p>ok</p>", "公告"),
	)
	d := testDB(t)
	var logs []string
	res, err := Sync(context.Background(), d, Options{
		BaseURL: srv.URL, PageSize: 10,
		Logf: func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
	})
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if res.Fetched != 1 || res.Inserted != 1 || res.Total != 1 || res.Found != 2 {
		t.Fatalf("res = %+v", res)
	}
	if len(logs) == 0 || !strings.Contains(logs[0], "略過 1 篇") {
		t.Errorf("應記錄略過原因，logs=%v", logs)
	}
	if _, ok, _ := d.GetOfficialNews(201); ok {
		t.Error("無法解析的文章不應入庫")
	}
	if _, ok, _ := d.GetOfficialNews(202); !ok {
		t.Error("正常文章應入庫")
	}
}

func TestSyncMaxPagesBound(t *testing.T) {
	fastRetry(t)
	var posts []wpPost
	for i := int64(1); i <= 5; i++ {
		day := "2026-12-0" + strconv.FormatInt(i, 10) + "T10:00:00Z"
		posts = append(posts, mkPost(i, day, day, "文章", "<p>x</p>", "公告"))
	}
	_, srv := newFakeWP(t, posts...)
	d := testDB(t)
	res, err := Sync(context.Background(), d, Options{BaseURL: srv.URL, PageSize: 1, MaxPages: 2})
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if !res.Full || res.Pages != 2 || res.Inserted != 2 || res.Deleted != 0 || res.Total != 2 || res.Found != 5 {
		t.Fatalf("res = %+v", res)
	}
}

func TestSyncRetriesTransient500(t *testing.T) {
	fastRetry(t)
	f, srv := newFakeWP(t, mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "甲", "<p>a</p>", "公告"))
	f.failN = 1
	d := testDB(t)
	res, err := Sync(context.Background(), d, Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("一次 500 應重試成功: %v", err)
	}
	if res.Inserted != 1 || res.Total != 1 {
		t.Fatalf("res = %+v", res)
	}
	if got := len(f.reqs()); got != 2 {
		t.Errorf("請求數 = %d，期望 2（1 次失敗＋1 次成功）", got)
	}
}

func TestSyncRetriesExhausted(t *testing.T) {
	fastRetry(t)
	for _, status := range []int{500, 429} {
		f, srv := newFakeWP(t, mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "甲", "<p>a</p>", "公告"))
		f.failN = 10
		f.failStatus = status
		d := testDB(t)
		_, err := Sync(context.Background(), d, Options{BaseURL: srv.URL})
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", status)) {
			t.Errorf("status=%d：持續失敗應回錯，實得 %v", status, err)
		}
		if got := len(f.reqs()); got != wpRetries {
			t.Errorf("status=%d：請求數 = %d，期望重試 %d 次", status, got, wpRetries)
		}
		if n, _ := d.CountOfficialNews(); n != 0 {
			t.Errorf("status=%d：失敗時不應寫入", status)
		}
	}
}

func TestSyncRetriesSinglePost(t *testing.T) {
	fastRetry(t)
	f, srv := newFakeWP(t, mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "甲", "<p>a</p>", "公告"))
	f.failN = 1
	if _, ok, err := newWPClient(Options{BaseURL: srv.URL}).post(context.Background(), 101); err != nil || !ok {
		t.Fatalf("單篇請求一次 500 應重試成功：ok=%v err=%v", ok, err)
	}
	if got := len(f.singleReqs()); got != 2 {
		t.Errorf("單篇請求數 = %d，期望 2", got)
	}
	// 404 不重試、回 found=false 而非錯誤。
	if _, ok, err := newWPClient(Options{BaseURL: srv.URL}).post(context.Background(), 999); err != nil || ok {
		t.Fatalf("404 應回 found=false、無錯誤：ok=%v err=%v", ok, err)
	}
	if got := len(f.singleReqs()); got != 3 {
		t.Errorf("404 不應重試，單篇請求數 = %d，期望 3", got)
	}
}

func TestSyncNonRetryableHTTPError(t *testing.T) {
	fastRetry(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "nope", http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)
	d := testDB(t)
	_, err := Sync(context.Background(), d, Options{BaseURL: srv.URL})
	if err == nil || !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("400 應直接回錯，實得 %v", err)
	}
	if hits.Load() != 1 {
		t.Errorf("非重試狀態碼不應重試，請求數 = %d", hits.Load())
	}
	if n, _ := d.CountOfficialNews(); n != 0 {
		t.Errorf("錯誤時不應寫入，DB 有 %d 篇", n)
	}
	if _, ok, _ := d.GetMeta(MetaSyncAt); ok {
		t.Error("錯誤時不應更新 sync_at")
	}
}

func TestSyncPartialFailureMidPagination(t *testing.T) {
	fastRetry(t)
	// 首次全量第 2 頁連續失敗（重試耗盡）：第 1 頁已寫入但 sync_at／full_at／watermark 不寫，回錯。
	f, srv := newFakeWP(t,
		mkPost(103, "2026-12-12T10:00:00Z", "2026-12-12T10:00:00Z", "三", "<p>c</p>", "公告"),
		mkPost(102, "2026-12-11T10:00:00Z", "2026-12-11T10:00:00Z", "二", "<p>b</p>", "公告"),
		mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "一", "<p>a</p>", "公告"),
	)
	f.failPage = 2
	f.failPageN = 10
	d := testDB(t)
	res, err := Sync(context.Background(), d, Options{BaseURL: srv.URL, PageSize: 2})
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("第 2 頁失敗應回錯，實得 err=%v res=%+v", err, res)
	}
	if res.Pages != 1 || res.Fetched != 2 || res.Inserted != 2 {
		t.Errorf("已完成階段 = %+v，期望第 1 頁 2 篇", res)
	}
	if n, _ := d.CountOfficialNews(); n != 2 {
		t.Errorf("第 1 頁應已入庫（2 篇），實得 %d", n)
	}
	if _, ok, _ := d.GetMeta(MetaSyncAt); ok {
		t.Error("中途失敗不應寫 sync_at")
	}
	if _, ok, _ := d.GetMeta(MetaFullAt); ok {
		t.Error("中途失敗不應寫 full_at")
	}
	if _, ok, _ := d.GetMeta(MetaWatermark); ok {
		t.Error("中途失敗不應寫 watermark")
	}
	// 頁 1 的 1 次 + 頁 2 重試 3 次 = 4 個請求。
	if got := len(f.reqs()); got != 4 {
		t.Errorf("請求數 = %d，期望 4（第 1 頁＋第 2 頁重試 3 次）", got)
	}
	// 修好後重跑：DB 有資料但沒有 watermark → 仍是整頁全量 → 補齊 3 篇。
	f.mu.Lock()
	f.failPageN = 0
	f.mu.Unlock()
	res, err = Sync(context.Background(), d, Options{BaseURL: srv.URL, PageSize: 2})
	if err != nil {
		t.Fatalf("重跑: %v", err)
	}
	if !res.Full || res.Total != 3 || res.Pages != 2 {
		t.Errorf("重跑結果 = %+v", res)
	}
}

func TestSyncContextCanceled(t *testing.T) {
	fastRetry(t)
	_, srv := newFakeWP(t, mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "甲", "<p>a</p>", "公告"))
	d := testDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Sync(ctx, d, Options{BaseURL: srv.URL}); err == nil {
		t.Fatal("已取消的 context 應回錯")
	}
	if n, _ := d.CountOfficialNews(); n != 0 {
		t.Errorf("取消後不應寫入，DB 有 %d 篇", n)
	}
}

func TestStatus(t *testing.T) {
	fastRetry(t)
	_, srv := newFakeWP(t,
		mkPost(101, "2026-12-10T10:00:00Z", "2026-12-10T10:00:00Z", "慶祝活動 一", "<p>a</p>", "公告"),
		mkPost(102, "2026-12-12T10:00:00Z", "2026-12-12T10:00:00Z", "新聞稿", "<p>b</p>", "新聞稿", "遊戲新聞"),
	)
	d := testDB(t)
	if _, err := Sync(context.Background(), d, Options{BaseURL: srv.URL}); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	info, err := Status(d)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if info.Total != 2 || info.OldestPublished != "2026-12-10T10:00:00Z" || info.LatestPublished != "2026-12-12T10:00:00Z" {
		t.Errorf("info = %+v", info)
	}
	if info.LastSyncAt == "" || info.LastFullAt == "" || info.Watermark != "2026-12-12T10:00:00Z" {
		t.Errorf("meta 欄位 = %+v", info)
	}
	got := map[string]int64{}
	for _, c := range info.Categories {
		got[c.Name] = c.Count
	}
	if got[CelebrationCategory] != 1 || got["公告"] != 1 || got["新聞稿"] != 1 || got["遊戲新聞"] != 1 {
		t.Errorf("分類統計 = %v", got)
	}
}

func TestConvertPost(t *testing.T) {
	mod := struct {
		Name string `json:"name"`
	}{Name: "  小編  "}
	p := wpPost{
		ID:            77,
		Date:          "2026-12-17T17:00:00+08:00",
		Title:         "標題 &amp; <br>副標",
		Content:       `<p>內文<script>x</script></p>`,
		FeaturedImage: "http://towerofsaviors.com/wp-content/uploads/f.jpg",
		PostThumbnail: &wpThumb{URL: "https://i1.wp.com/towerofsaviors.com/wp-content/uploads/t.png"},
		Categories: map[string]struct {
			ID   int64  `json:"ID"`
			Name string `json:"name"`
		}{
			"遊戲新聞": {ID: 1, Name: "遊戲新聞"},
			"":     {ID: 2, Name: "公告"},
		},
		Author: &mod,
	}
	got, err := convertPost(p, "2026-12-17T10:00:00Z")
	if err != nil {
		t.Fatalf("convertPost: %v", err)
	}
	if got.ID != 77 || got.Title != "標題 & 副標" || got.URL != "https://towerofsaviors.com/?p=77" {
		t.Errorf("got = %+v", got)
	}
	if got.PublishedAt != "2026-12-17T09:00:00Z" || got.ModifiedAt != "2026-12-17T09:00:00Z" {
		t.Errorf("時間 = %q / %q", got.PublishedAt, got.ModifiedAt)
	}
	// 封面優先用 post_thumbnail（w=640），fallback featured_image。
	if got.CoverURL != "https://i0.wp.com/towerofsaviors.com/wp-content/uploads/t.png?ssl=1&w=640" {
		t.Errorf("CoverURL = %q", got.CoverURL)
	}
	if got.Author != "小編" || got.FetchedAt != "2026-12-17T10:00:00Z" {
		t.Errorf("Author=%q FetchedAt=%q", got.Author, got.FetchedAt)
	}
	if len(got.Categories) != 2 || got.Categories[0] != "公告" || got.Categories[1] != "遊戲新聞" {
		t.Errorf("Categories = %v", got.Categories)
	}
	if got.Category != "公告" {
		t.Errorf("Category = %q", got.Category)
	}
	if got.ContentHTML != "<p>內文</p>" || got.ContentText != "內文" {
		t.Errorf("內容 = %q / %q", got.ContentHTML, got.ContentText)
	}

	p.PostThumbnail = nil
	p.Categories = nil
	p.Author = nil
	got, err = convertPost(p, "x")
	if err != nil {
		t.Fatalf("convertPost: %v", err)
	}
	if got.CoverURL != "https://i0.wp.com/towerofsaviors.com/wp-content/uploads/f.jpg?ssl=1&w=640" {
		t.Errorf("fallback cover = %q", got.CoverURL)
	}
	if got.Category != OtherCategory || len(got.Categories) != 0 || got.Author != "" {
		t.Errorf("got = %+v", got)
	}
	if got.Categories == nil || got.Images == nil {
		t.Errorf("Categories/Images 應為空切片不是 nil：%#v %#v", got.Categories, got.Images)
	}

	// 無標題 → 佔位標題；Modified 缺值 → 用發佈時間。
	p.Title = ""
	p.Modified = ""
	got, err = convertPost(p, "x")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "（無標題 #77）" || got.ModifiedAt != got.PublishedAt {
		t.Errorf("got = %+v", got)
	}

	if _, err := convertPost(wpPost{ID: 0}, "x"); err == nil {
		t.Error("缺 ID 應回錯")
	}
	if _, err := convertPost(wpPost{ID: 5, Date: "bad"}, "x"); err == nil {
		t.Error("壞日期應回錯")
	}
}

func TestPostModifiedUTC(t *testing.T) {
	if got := postModifiedUTC(wpPost{Date: "2026-12-10T10:00:00Z", Modified: "2026-12-11T01:00:00+08:00"}); got != "2026-12-10T17:00:00Z" {
		t.Errorf("modified = %q", got)
	}
	if got := postModifiedUTC(wpPost{Date: "2026-12-10T10:00:00Z", Modified: "bad"}); got != "2026-12-10T10:00:00Z" {
		t.Errorf("fallback = %q", got)
	}
	if got := postModifiedUTC(wpPost{}); got != "" {
		t.Errorf("空 = %q", got)
	}
}
