package officialnews

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

func liveTestPosts() []wpPost {
	return []wpPost{
		mkPost(301, "2026-12-15T18:00:00+08:00", "2026-12-15T18:00:00+08:00", "慶祝活動 2026.12.15~12.21", "<p>合作活動 開跑</p>", "公告"),
		mkPost(302, "2026-12-10T17:00:00+08:00", "2026-12-10T17:00:00+08:00", "新聞稿 新角色登場", "<p>只有活動</p>", "新聞稿"),
		mkPost(303, "2026-12-05T10:00:00+08:00", "2026-12-05T10:00:00+08:00", "版本更新 2026.12", "<p>合作</p><script>活動 不該算</script>", "版本更新"),
		mkPost(304, "2026-11-20T10:00:00+08:00", "2026-11-20T10:00:00+08:00", "舊公告", "<p>合作 活動 舊</p>", "公告"),
	}
}

func TestLivePost(t *testing.T) {
	fastRetry(t)
	f, srv := newFakeWP(t, liveTestPosts()...)
	opts := Options{BaseURL: srv.URL, Now: func() time.Time { return time.Date(2026, 12, 17, 1, 2, 3, 0, time.UTC) }}

	n, ok, err := LivePost(context.Background(), opts, 301)
	if err != nil || !ok {
		t.Fatalf("LivePost(301) ok=%v err=%v", ok, err)
	}
	if n.ID != 301 || n.Title != "慶祝活動 2026.12.15~12.21" || n.Category != CelebrationCategory {
		t.Errorf("n = %+v", n)
	}
	if n.PublishedAt != "2026-12-15T10:00:00Z" || n.FetchedAt != "2026-12-17T01:02:03Z" {
		t.Errorf("時間 = %q / %q", n.PublishedAt, n.FetchedAt)
	}
	if n.ContentText != "合作活動 開跑" || n.ContentHTML != "<p>合作活動 開跑</p>" {
		t.Errorf("內文 = %q / %q", n.ContentText, n.ContentHTML)
	}
	// 請求是 /posts/301?fields=...（含內文）。
	reqs := f.singleReqs()
	if len(reqs) != 1 || reqs[0] != 301 {
		t.Errorf("單篇請求 = %v", reqs)
	}
	if len(f.reqs()) != 0 {
		t.Errorf("不應打列表端點：%v", f.reqs())
	}

	// 不存在 → found=false、無錯誤；id<=0 也不打 API。
	if _, ok, err := LivePost(context.Background(), opts, 999); err != nil || ok {
		t.Errorf("不存在 ok=%v err=%v", ok, err)
	}
	if _, ok, err := LivePost(context.Background(), opts, 0); err != nil || ok {
		t.Errorf("id=0 ok=%v err=%v", ok, err)
	}
	if got := len(f.singleReqs()); got != 2 {
		t.Errorf("單篇請求數 = %d，期望 2（999 一次；0 不打）", got)
	}

	// 無法解析日期的貼文 → 錯誤。
	f.mu.Lock()
	f.posts = append(f.posts, wpPost{ID: 305, Date: "bad-date", Title: "壞", Content: "<p>x</p>"})
	f.mu.Unlock()
	if _, _, err := LivePost(context.Background(), opts, 305); err == nil {
		t.Error("壞日期應回錯")
	}

	// 400 不重試、直接錯誤。
	f.mu.Lock()
	f.failN, f.failStatus = 5, 400
	f.mu.Unlock()
	if _, _, err := LivePost(context.Background(), opts, 301); err == nil || !strings.Contains(err.Error(), "HTTP 400") {
		t.Errorf("400 err = %v", err)
	}
	if got := len(f.singleReqs()); got != 4 {
		t.Errorf("400 不應重試：單篇請求數 = %d，期望 4", got)
	}
}

func TestLiveList(t *testing.T) {
	fastRetry(t)
	f, srv := newFakeWP(t, liveTestPosts()...)
	opts := Options{BaseURL: srv.URL, Now: func() time.Time { return time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC) }}

	// 無篩選：1 個請求、order_by=date DESC、number=limit。
	res, err := LiveList(context.Background(), opts, LiveQuery{Limit: 2})
	if err != nil {
		t.Fatalf("LiveList: %v", err)
	}
	if len(res.Items) != 2 || res.Found != 4 {
		t.Fatalf("res = %d items, found %d", len(res.Items), res.Found)
	}
	if res.Items[0].ID != 301 || res.Items[1].ID != 302 {
		t.Errorf("順序 = %d, %d", res.Items[0].ID, res.Items[1].ID)
	}
	if res.Items[0].FetchedAt != "2026-12-17T00:00:00Z" {
		t.Errorf("FetchedAt = %q", res.Items[0].FetchedAt)
	}
	reqs := f.reqs()
	if len(reqs) != 1 {
		t.Fatalf("請求數 = %d，期望 1", len(reqs))
	}
	q := reqs[0]
	if q.Get("order_by") != "date" || q.Get("order") != "DESC" || q.Get("page") != "1" || q.Get("number") != "2" || q.Get("fields") != apiFields {
		t.Errorf("請求參數 = %v", q)
	}
	for _, k := range []string{"search", "after", "category"} {
		if q.Get(k) != "" {
			t.Errorf("無篩選不應帶 %s：%v", k, q)
		}
	}

	// limit 夾限：<=0 或 >100 → 20。
	f.resetReqs()
	if _, err := LiveList(context.Background(), opts, LiveQuery{Limit: 150}); err != nil {
		t.Fatal(err)
	}
	if _, err := LiveList(context.Background(), opts, LiveQuery{Limit: -3}); err != nil {
		t.Fatal(err)
	}
	reqs = f.reqs()
	if len(reqs) != 2 || reqs[0].Get("number") != "20" || reqs[1].Get("number") != "20" {
		t.Errorf("limit 夾限：number = %q, %q", reqs[0].Get("number"), reqs[1].Get("number"))
	}

	// category 交給官方 API 的 category 參數。
	f.resetReqs()
	res, err = LiveList(context.Background(), opts, LiveQuery{Category: "公告", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if q := f.reqs()[0]; q.Get("category") != "公告" {
		t.Errorf("category 參數 = %q", q.Get("category"))
	}
	for _, it := range res.Items {
		if it.ID != 301 && it.ID != 304 {
			t.Errorf("category=公告 不應含 %d", it.ID)
		}
	}

	// query：多詞 AND、在清理後文字比對（script 裡的詞不算）、先交官方 search、
	// number = clamp(limit*4, 20, 100)。
	f.resetReqs()
	res, err = LiveList(context.Background(), opts, LiveQuery{Query: "合作 活動", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	q = f.reqs()[0]
	if q.Get("search") != "合作 活動" {
		t.Errorf("search = %q", q.Get("search"))
	}
	if q.Get("number") != "40" {
		t.Errorf("帶 query 的 number = %q，期望 40", q.Get("number"))
	}
	ids := make([]int64, 0, len(res.Items))
	for _, it := range res.Items {
		ids = append(ids, it.ID)
	}
	// 303 的「活動」只在 <script> 裡 → 清理後文字不含，不算命中。
	if len(ids) != 2 || ids[0] != 301 || ids[1] != 304 {
		t.Errorf("query=合作 活動 命中 = %v，期望 [301 304]", ids)
	}
	// 大小寫不敏感的 query 也可能來自官方 search 的概略比對 → 以本機為準。
	if res.Found == 0 {
		t.Errorf("Found 應保留官方回報值")
	}

	// since：帶 after、多抓再本機過濾 published_at >= since。
	f.resetReqs()
	res, err = LiveList(context.Background(), opts, LiveQuery{Since: "2026-12-10T08:00:00Z", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	q = f.reqs()[0]
	if q.Get("after") != "2026-12-10T08:00:00Z" {
		t.Errorf("after = %q", q.Get("after"))
	}
	if q.Get("number") != "40" {
		t.Errorf("帶 since 的 number = %q，期望 40", q.Get("number"))
	}
	for _, it := range res.Items {
		if it.ID != 301 && it.ID != 302 {
			t.Errorf("since 後不應含 %d（published %s）", it.ID, it.PublishedAt)
		}
	}
	if len(res.Items) != 2 {
		t.Errorf("since 命中 %d 篇，期望 2", len(res.Items))
	}

	// 錯誤：400 不重試、直接回錯；500 重試耗盡回錯。
	f.mu.Lock()
	f.failN, f.failStatus = 5, 400
	f.mu.Unlock()
	f.resetReqs()
	if _, err := LiveList(context.Background(), opts, LiveQuery{Limit: 1}); err == nil || !strings.Contains(err.Error(), "HTTP 400") {
		t.Errorf("400 err = %v", err)
	}
	if got := len(f.reqs()); got != 1 {
		t.Errorf("400 不應重試：請求數 = %d", got)
	}
	f.mu.Lock()
	f.failN, f.failStatus = 10, 500
	f.mu.Unlock()
	f.resetReqs()
	if _, err := LiveList(context.Background(), opts, LiveQuery{Limit: 1}); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("500 err = %v", err)
	}
	if got := len(f.reqs()); got != wpRetries {
		t.Errorf("500 重試耗盡：請求數 = %d，期望 %d", got, wpRetries)
	}

	// 壞日期的貼文略過、不讓整個列表失敗。
	f.mu.Lock()
	f.failN, f.failStatus = 0, 0
	f.posts = append(f.posts, wpPost{ID: 306, Date: "bad-date", Title: "壞", Content: "<p>x</p>"})
	f.mu.Unlock()
	res, err = LiveList(context.Background(), opts, LiveQuery{Limit: 10})
	if err != nil || len(res.Items) != 4 {
		t.Errorf("壞日期應略過：len=%d err=%v", len(res.Items), err)
	}
}

func TestLiveListNoFilterRequestShape(t *testing.T) {
	fastRetry(t)
	f, srv := newFakeWP(t, liveTestPosts()...)
	// Limit 0 → 20；無 query/since → number=20（不 overfetch）；查無資料回空切片。
	res, err := LiveList(context.Background(), Options{BaseURL: srv.URL}, LiveQuery{Category: "不存在的分類"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 0 {
		t.Errorf("items = %v", res.Items)
	}
	q := f.reqs()[0]
	if q.Get("number") != strconv.Itoa(liveDefaultLimit) {
		t.Errorf("number = %q", q.Get("number"))
	}
	if q.Get("category") != "不存在的分類" {
		t.Errorf("category = %q", q.Get("category"))
	}
	// query 的 overfetch 上限 100。
	f.resetReqs()
	if _, err := LiveList(context.Background(), Options{BaseURL: srv.URL}, LiveQuery{Query: "合作", Limit: 30}); err != nil {
		t.Fatal(err)
	}
	if got := f.reqs()[0].Get("number"); got != "100" {
		t.Errorf("limit30×4=120 應夾成 100，實得 %s", got)
	}
	// 多詞 query 的小寫／空白正規化。
	f.resetReqs()
	if _, err := LiveList(context.Background(), Options{BaseURL: srv.URL}, LiveQuery{Query: "  合作   活動  ", Limit: 5}); err != nil {
		t.Fatal(err)
	}
	if got := f.reqs()[0].Get("search"); got != "合作   活動" {
		t.Errorf("search = %q", got)
	}
}
