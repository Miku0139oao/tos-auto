package forum

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func newTestImporter(t *testing.T, srv *httptest.Server) (*Importer, *db.DB) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "forum.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return &Importer{DB: d, Client: &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}}, d
}

// 伺服器要求長時間冷卻時：不等待、不重試，直接回 ErrThrottled，且冷卻期間不再送出請求。
func TestClientLongRetryAfterAbortsAndCoolsDown(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Retry-After", "999")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	if _, err := c.get(context.Background(), srv.URL+"/x", ""); !errors.Is(err, ErrThrottled) {
		t.Fatalf("長 Retry-After 應回 ErrThrottled：%v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("請求次數 = %d，預期 1（不得在冷卻期內重試）", got)
	}
	if _, err := c.get(context.Background(), srv.URL+"/y", ""); !errors.Is(err, ErrThrottled) {
		t.Fatalf("冷卻期間應回 ErrThrottled：%v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("冷卻期間又送出請求：calls = %d", got)
	}
}

// 短暫限流退避兩次後放棄，並設定冷卻：同一 client 的後續請求不再打伺服器。
func TestClientCooldownAfterGiveUp(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	if _, err := c.get(context.Background(), srv.URL+"/x", ""); !errors.Is(err, ErrThrottled) {
		t.Fatalf("退避後仍限流應回 ErrThrottled：%v", err)
	}
	first := atomic.LoadInt32(&calls)
	if first != 3 {
		t.Fatalf("初次+兩次退避 = 3 次請求，實際 %d", first)
	}
	if _, err := c.get(context.Background(), srv.URL+"/y", ""); !errors.Is(err, ErrThrottled) {
		t.Fatalf("冷卻期間應回 ErrThrottled：%v", err)
	}
	if got := atomic.LoadInt32(&calls); got != first {
		t.Fatalf("冷卻期間又送出請求：calls = %d", got)
	}
}

// Crawl 遇到限流要中止整批，不是換下一串繼續打。
func TestCrawlAbortsOnThrottle(t *testing.T) {
	var articleHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/ajax/MB_B_2k14.php") {
			fmt.Fprint(w, listPage(101, "【攻略】A ・攻略心得")+listPage(102, "【攻略】B ・攻略心得")+listPage(103, "【攻略】C ・攻略心得"))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/forum/C.php") {
			atomic.AddInt32(&articleHits, 1)
			w.Header().Set("Retry-After", "999")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	im, _ := newTestImporter(t, srv)
	sum, err := im.Crawl(context.Background(), Options{LatestPages: 1, MaxThreads: 10})
	if err == nil || !errors.Is(err, ErrThrottled) {
		t.Fatalf("應回傳 ErrThrottled 中止整批：err=%v", err)
	}
	if sum == nil || sum.Attempted != 1 || sum.Failed != 1 {
		t.Fatalf("summary = %+v，預期只嘗試 1 串且失敗 1", sum)
	}
	if got := atomic.LoadInt32(&articleHits); got != 1 {
		t.Fatalf("限流後仍繼續抓取：文章請求 %d 次", got)
	}
}

// MaxThreads 以嘗試次數計：文章端點持續 5xx 時也要停在上限。
func TestCrawlMaxThreadsCountsAttempts(t *testing.T) {
	var articleHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/ajax/MB_B_2k14.php") {
			for id := int64(101); id <= 105; id++ {
				fmt.Fprint(w, listPage(id, "【攻略】X ・攻略心得"))
			}
			return
		}
		if strings.HasPrefix(r.URL.Path, "/forum/C.php") {
			atomic.AddInt32(&articleHits, 1)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	im, _ := newTestImporter(t, srv)
	sum, err := im.Crawl(context.Background(), Options{LatestPages: 1, MaxThreads: 2})
	if err != nil {
		t.Fatalf("Crawl: %v", err)
	}
	if sum.Attempted != 2 || sum.Failed != 2 {
		t.Fatalf("summary = %+v，預期嘗試 2 串、失敗 2", sum)
	}
	// 每個失敗的串會重試一次 HTTP。
	if got := atomic.LoadInt32(&articleHits); got != 4 {
		t.Fatalf("文章請求 %d 次，預期 4（2 串 × 重試 1 次）", got)
	}
}

// 既有列若內文為空（先前解析失敗），Refresh=false 也要重抓。
func TestCrawlRefetchesEmptyBodyThread(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/ajax/MB_B_2k14.php") {
			fmt.Fprint(w, listPage(101, "【攻略】舊標題 ・攻略心得"))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/forum/C.php") {
			id, _ := strconv.ParseInt(r.URL.Query().Get("snA"), 10, 64)
			fmt.Fprint(w, articlePage(id, "新標題", "內文提到轉珠與排珠技巧。"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	im, d := newTestImporter(t, srv)
	if err := d.UpsertForumThread(&db.ForumThread{ThreadID: 101, Title: "舊標題", Body: ""}); err != nil {
		t.Fatalf("預置空內文列: %v", err)
	}
	sum, err := im.Crawl(context.Background(), Options{LatestPages: 1, MaxThreads: 5})
	if err != nil {
		t.Fatalf("Crawl: %v", err)
	}
	if sum.Stored != 1 || sum.Skipped != 0 {
		t.Fatalf("summary = %+v，空內文列應重抓而非跳過", sum)
	}
	th, err := d.GetForumThread(101)
	if err != nil {
		t.Fatalf("GetForumThread: %v", err)
	}
	if !strings.Contains(th.Body, "排珠技巧") {
		t.Fatalf("內文未補回：%q", th.Body)
	}
}

// 第一樓的 class 可能是「cbox_txt editor1」。
func TestParseArticleAcceptsEditorClass(t *testing.T) {
	page := strings.Replace(articlePage(7, "標題", "內文內容"), `class="cbox_txt"`, `class="cbox_txt editor1"`, 1)
	art, err := ParseArticle(7, page)
	if err != nil {
		t.Fatalf("ParseArticle: %v", err)
	}
	if !strings.Contains(art.Body, "內文內容") {
		t.Fatalf("Body = %q", art.Body)
	}
}

// 非文章頁（維修頁、看板頁）即使有 <title> 也要拒絕。
func TestParseArticleRejectsNonArticlePage(t *testing.T) {
	page := `<html><head><title>巴哈姆特電玩資訊站 -- 系統維修中</title></head><body>維護中</body></html>`
	if _, err := ParseArticle(8, page); err == nil {
		t.Fatal("非文章頁應回錯誤")
	}
	// 有 article 區塊但內文全為空白，也視為失敗。
	blank := `<html><head><title>標題 - 巴哈姆特</title></head><body><article class="cbox_txt">   </article></body></html>`
	if _, err := ParseArticle(9, blank); err == nil {
		t.Fatal("空內文應回錯誤")
	}
}
