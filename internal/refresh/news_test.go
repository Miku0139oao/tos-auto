package refresh

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/officialnews"
)

func fakeNewsServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/posts" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"found":2,"posts":[
			{"ID":1,"date":"2026-12-10T18:00:00+08:00","modified":"2026-12-10T18:00:00+08:00","title":"慶祝活動 測試","URL":"https://towerofsaviors.com/1/","content":"<p>慶祝活動 測試</p><p>★ 第一彈</p>","categories":{"公告":{"ID":1,"name":"公告"}}},
			{"ID":2,"date":"2026-12-11T10:00:00Z","modified":"2026-12-11T10:00:00Z","title":"公告","URL":"https://towerofsaviors.com/2/","content":"<p>維護</p>"}
		]}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRunNewsSyncsAndRecordsStage(t *testing.T) {
	srv := fakeNewsServer(t)
	path := filepath.Join(t.TempDir(), "tos.db")
	var logs []string
	opts := Options{
		DBPath: path,
		Logf:   func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
		News:   officialnews.Options{BaseURL: srv.URL, Delay: time.Millisecond},
	}
	sum, err := RunNews(context.Background(), opts)
	if err != nil {
		t.Fatalf("RunNews: %v", err)
	}
	if !sum.OK || sum.StartedAt == "" || sum.FinishedAt == "" || len(sum.Stages) != 1 {
		t.Fatalf("Summary = %+v", sum)
	}
	st := sum.Stages[0]
	if st.Name != "official_news" || st.Rows != 2 || st.Err != "" || st.Skipped {
		t.Fatalf("Stage = %+v", st)
	}
	if len(logs) == 0 || !strings.Contains(logs[len(logs)-1], "全量同步完成") {
		t.Errorf("logs = %v", logs)
	}

	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := d.CountOfficialNews(); n != 2 {
		t.Fatalf("DB 文章數 = %d，期望 2", n)
	}
	n, ok, err := d.GetOfficialNews(1)
	if err != nil || !ok || n.Category != officialnews.CelebrationCategory || n.ContentText == "" {
		t.Errorf("文章 1 = %+v ok=%v err=%v", n, ok, err)
	}
	if v, _, _ := d.GetMeta(officialnews.MetaSyncAt); v == "" {
		t.Error("應寫入 sync_at")
	}
	d.Close()
	// 鎖檔在結束後已釋放。
	release, err := AcquireLock(path + ".refresh.lock")
	if err != nil {
		t.Fatalf("RunNews 結束後鎖應已釋放: %v", err)
	}
	release()

	// 第二次：改走增量（假伺服器不篩 modified_after，會把兩篇都回傳並冪等更新）。
	sum, err = RunNews(context.Background(), opts)
	if err != nil {
		t.Fatalf("第二次 RunNews: %v", err)
	}
	if !sum.OK || sum.Stages[0].Rows != 2 || sum.Stages[0].Err != "" {
		t.Errorf("第二次 Stage = %+v", sum.Stages[0])
	}
	if !strings.Contains(logs[len(logs)-1], "增量同步完成") {
		t.Errorf("第二次 log = %q", logs[len(logs)-1])
	}
}

func TestRunNewsLockAndErrors(t *testing.T) {
	srv := fakeNewsServer(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "tos.db")

	// 缺 DBPath。
	if _, err := RunNews(context.Background(), Options{}); err == nil || !strings.Contains(err.Error(), "DBPath") {
		t.Errorf("缺 DBPath err = %v", err)
	}

	// 撞鎖：回「已在執行中」，不應動 DB。
	release, err := AcquireLock(path + ".refresh.lock")
	if err != nil {
		t.Fatal(err)
	}
	_, err = RunNews(context.Background(), Options{DBPath: path, News: officialnews.Options{BaseURL: srv.URL}})
	release()
	if err == nil || !strings.Contains(err.Error(), "已在執行中") {
		t.Fatalf("撞鎖 err = %v", err)
	}

	// 自訂 LockPath。
	lockPath := filepath.Join(dir, "custom.lock")
	release, err = AcquireLock(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = RunNews(context.Background(), Options{DBPath: path, LockPath: lockPath, News: officialnews.Options{BaseURL: srv.URL}})
	release()
	if err == nil || !strings.Contains(err.Error(), "已在執行中") {
		t.Fatalf("自訂 LockPath 撞鎖 err = %v", err)
	}

	// 來源錯誤：Summary 記錄階段錯誤並回錯。
	bad := httptest.NewServer(http.NotFoundHandler())
	defer bad.Close()
	sum, err := RunNews(context.Background(), Options{DBPath: path, News: officialnews.Options{BaseURL: bad.URL}})
	if err == nil || !strings.Contains(err.Error(), "official_news") {
		t.Fatalf("來源 404 err = %v", err)
	}
	if sum.OK || len(sum.Stages) != 1 || sum.Stages[0].Err == "" || sum.Stages[0].Name != "official_news" {
		t.Errorf("Summary = %+v", sum)
	}
}
