package forum

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const cancelThreadPage1 = `<html><head><title>【討論】測試彙整 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>
<div class="cbox_man"><a href="home.php?owner=tester">作者</a><span>2026-12-01 10:00:00</span><span class="cbox_man-floor">#1</span></div>
<article class="cbox_txt" id="cf1">第一樓內容</article>
<div class="cbox_man"><a href="home.php?owner=a">作者二</a><span>2026-12-01 10:01:00</span><span class="cbox_man-floor">#2</span></div>
<article class="cbox_txt" id="cf2">回文二</article>
<select><option value="1">1 頁 / 2 頁</option><option value="2">2 頁 / 2 頁</option></select>
</body></html>`

// F57：逐頁抓取途中 context 到期／取消必須回傳錯誤，不能吞掉後回傳部分結果
// （否則會被 live 快取保存或當成功寫入 DB）。
func TestFetchThreadContextDeadlineReturnsError(t *testing.T) {
	release := make(chan struct{})
	entered2 := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			select {
			case entered2 <- struct{}{}:
			default:
			}
			<-release
			return
		}
		io.WriteString(w, cancelThreadPage1)
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	th, err := c.FetchThread(ctx, 732325, ThreadOptions{AllReplies: true})
	close(release)
	if err == nil {
		t.Fatalf("context 到期應回錯，卻回傳 partial thread：%+v", th)
	}
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		t.Fatalf("錯誤應為 context 到期／取消，got %v", err)
	}
	select {
	case <-entered2:
	default:
		t.Fatal("未進入第 2 頁請求（測試未觸及逾時路徑）")
	}
}

func TestFetchThreadContextCanceledReturnsError(t *testing.T) {
	release := make(chan struct{})
	entered2 := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			select {
			case entered2 <- struct{}{}:
			default:
			}
			<-release
			return
		}
		io.WriteString(w, cancelThreadPage1)
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-entered2
		cancel()
	}()
	th, err := c.FetchThread(ctx, 732325, ThreadOptions{AllReplies: true})
	close(release)
	if err == nil {
		t.Fatalf("context 取消應回錯，卻回傳 partial thread：%+v", th)
	}
	if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("錯誤應為 context 取消，got %v", err)
	}
}
