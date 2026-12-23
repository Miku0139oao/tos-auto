package wiki

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

// F56/F86：排隊中的呼叫者 context 到期待即刻返回，不能卡在序列化閘門上。
func TestGetOnceQueuedCallerHonorsContext(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		io.WriteString(w, `{"query":{"pages":[]}}`)
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), MinInterval: 0, MaxRetries: 0, UserAgent: "test"}
	done := make(chan error, 1)
	go func() {
		_, err := c.GetPagesContent(context.Background(), []string{"A"})
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("第一個請求未抵達伺服器")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.GetPagesContent(ctx, []string{"B"})
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("排隊者應回 context.DeadlineExceeded，got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("排隊者等待過久：%v（應隨 ctx 到期立刻返回）", elapsed)
	}

	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("第一個請求應成功：%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("第一個請求未結束")
	}
}

// F86：被取消的請求不得推進節流時鐘，讓下一個正常請求白等 MinInterval。
func TestGetOnceCancelDoesNotAdvanceThrottle(t *testing.T) {
	var mu sync.Mutex
	first := true
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		f := first
		mu.Unlock()
		if f {
			<-release
			return
		}
		io.WriteString(w, `{"query":{"pages":[]}}`)
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), MinInterval: 300 * time.Millisecond, MaxRetries: 0, UserAgent: "test"}
	ctx1, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	if _, err := c.GetPagesContent(ctx1, []string{"A"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消的請求應回 context.Canceled，got %v", err)
	}
	close(release)

	mu.Lock()
	first = false
	mu.Unlock()
	start := time.Now()
	if _, err := c.GetPagesContent(context.Background(), []string{"B"}); err != nil {
		t.Fatalf("第二個請求失敗：%v", err)
	}
	if elapsed := time.Since(start); elapsed >= 200*time.Millisecond {
		t.Fatalf("取消的請求推進了 last，下一請求白等 %v", elapsed)
	}
}

// F56：正常請求仍須維持 MinInterval 禮貌節流（且序列化）。
func TestGetOnceKeepsMinInterval(t *testing.T) {
	var mu sync.Mutex
	var at []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		at = append(at, time.Now())
		mu.Unlock()
		io.WriteString(w, `{"query":{"pages":[]}}`)
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), MinInterval: 80 * time.Millisecond, MaxRetries: 0, UserAgent: "test"}
	if _, err := c.GetPagesContent(context.Background(), []string{"A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetPagesContent(context.Background(), []string{"B"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(at) != 2 {
		t.Fatalf("請求數 = %d，want 2", len(at))
	}
	if gap := at[1].Sub(at[0]); gap < 60*time.Millisecond {
		t.Fatalf("兩次請求間隔 %v 小於 MinInterval 80ms", gap)
	}
}

// F61：ListRecentChangesSince 須查詢 log 類型與 loginfo 並解析移動／刪除欄位。
func TestListRecentChangesSinceIncludesLogs(t *testing.T) {
	var form url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		form = r.PostForm
		io.WriteString(w, `{"query":{"recentchanges":[
			{"type":"edit","ns":10,"title":"Template:999","timestamp":"2026-12-20T00:00:00Z"},
			{"type":"log","ns":0,"title":"舊關卡","timestamp":"2026-12-20T01:00:00Z","logtype":"move","logaction":"move","logparams":{"target_ns":0,"target_title":"新關卡"}},
			{"type":"log","ns":0,"title":"已刪關卡","timestamp":"2026-12-20T02:00:00Z","logtype":"delete","logaction":"delete","logparams":{}}
		]}}`)
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), MinInterval: 0, MaxRetries: 0, UserAgent: "test"}
	changes, err := c.ListRecentChangesSince(context.Background(), time.Now().Add(-time.Hour), []int{0, 10})
	if err != nil {
		t.Fatalf("ListRecentChangesSince: %v", err)
	}
	if got := form.Get("rctype"); got != "edit|new|log" {
		t.Fatalf("rctype = %q，want edit|new|log", got)
	}
	if prop := form.Get("rcprop"); prop != "title|timestamp|loginfo" {
		t.Fatalf("rcprop = %q，want title|timestamp|loginfo", prop)
	}
	if len(changes) != 3 {
		t.Fatalf("changes = %d，want 3", len(changes))
	}
	mv := changes[1]
	if mv.Type != "log" || mv.LogType != "move" || mv.LogAction != "move" || mv.LogParams.TargetTitle != "新關卡" {
		t.Fatalf("移動日誌解析錯誤：%+v", mv)
	}
	del := changes[2]
	if del.LogType != "delete" || del.LogAction != "delete" || del.Title != "已刪關卡" {
		t.Fatalf("刪除日誌解析錯誤：%+v", del)
	}
}
