package forum

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientRetriesOn429(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		io.WriteString(w, "ok")
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	body, err := c.get(context.Background(), srv.URL+"/x", "")
	if err != nil {
		t.Fatalf("429 後重試應成功: %v", err)
	}
	if string(body) != "ok" || atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("body=%q calls=%d", body, calls)
	}
}

func TestClientGivesUpAfterThrottling(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	_, err := c.get(context.Background(), srv.URL+"/x", "")
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("持續限流應回 429 錯誤：%v", err)
	}
	// 初次 + 兩次退避重試 = 3 次請求，之後放棄（不硬攻）。
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Fatalf("429 請求次數 = %d，預期 3（退避兩次後放棄）", got)
	}
}

func TestRetryAfterDelay(t *testing.T) {
	cases := []struct {
		header string
		n      int
		want   time.Duration
	}{
		{"7", 1, 7 * time.Second},
		{"0", 2, 0},
		{"999", 1, 120 * time.Second},
		{"", 1, 5 * time.Second},
		{"", 2, 15 * time.Second},
		{"不是數字", 2, 15 * time.Second},
	}
	for _, c := range cases {
		if got := retryAfterDelay(c.header, c.n); got != c.want {
			t.Errorf("retryAfterDelay(%q, %d) = %v，預期 %v", c.header, c.n, got, c.want)
		}
	}
}
