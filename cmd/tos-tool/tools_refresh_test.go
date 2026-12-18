package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/refresh"
)

func resetRefreshMCPForTest(t *testing.T) {
	t.Helper()
	refreshMCPMu.Lock()
	refreshMCPStatus = refreshMCPState{}
	oldRunner := refreshMCPRunner
	refreshMCPMu.Unlock()
	t.Cleanup(func() {
		refreshMCPMu.Lock()
		refreshMCPStatus = refreshMCPState{}
		refreshMCPRunner = oldRunner
		refreshMCPMu.Unlock()
	})
}

func waitRefreshIdle(t *testing.T) refreshMCPState {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := refreshMCPStatusSnapshot()
		if !st.Running && st.Job != "" {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("刷新作業未在時限內結束：%+v", refreshMCPStatusSnapshot())
	return refreshMCPState{}
}

func TestMCPRefreshToolLocalAndStatus(t *testing.T) {
	resetRefreshMCPForTest(t)
	api, _ := testQueryAPI(t)
	tool := findTool(mcpTools(api), "tos_refresh")
	if tool == nil {
		t.Fatal("本機 mcpTools 應包含 tos_refresh")
	}
	out, err := tool.Handler(map[string]any{"action": "status"})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if m := out.(map[string]any); m["running"] != false {
		t.Fatalf("初始 status 應為 running=false：%+v", m)
	}
	if _, err := tool.Handler(map[string]any{"job": "bogus"}); err == nil {
		t.Fatal("不支援的 job 應回錯")
	}
}

func TestMCPRefreshStartsBackgroundJobAndReportsBusy(t *testing.T) {
	resetRefreshMCPForTest(t)
	api := testWritableAPI(t)
	gate := make(chan struct{})
	var (
		mu     sync.Mutex
		gotJob string
		gotDB  string
	)
	refreshMCPRunner = func(ctx context.Context, job, dbPath string, logf func(string, ...any)) (refresh.Summary, error) {
		mu.Lock()
		gotJob, gotDB = job, dbPath
		mu.Unlock()
		<-gate
		return refresh.Summary{OK: true, Stages: []refresh.Stage{{Name: "wiki", Rows: 3, Ms: 7}}}, nil
	}
	tool := findTool(mcpTools(api), "tos_refresh")
	if tool == nil {
		t.Fatal("找不到 tos_refresh")
	}
	out, err := tool.Handler(map[string]any{"job": "delta"})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	m := out.(map[string]any)
	if m["started"] != true || m["running"] != true {
		t.Fatalf("start 回應不符：%+v", m)
	}
	// 已在執行時第二次啟動不另起作業，回報 started=false。
	out2, err := tool.Handler(map[string]any{"job": "official"})
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	if m2 := out2.(map[string]any); m2["started"] != false || !strings.Contains(m2["message"].(string), "正在執行") {
		t.Fatalf("忙碌時回應不符：%+v", m2)
	}
	close(gate)
	st := waitRefreshIdle(t)
	if !st.OK || st.Job != "delta" || st.Label != "維基增量" || len(st.Stages) != 1 {
		t.Fatalf("完成狀態不符：%+v", st)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotJob != "delta" || gotDB != api.DB.Path() {
		t.Fatalf("runner 收到 job=%q db=%q", gotJob, gotDB)
	}
}

func TestMCPRefreshReportsRunnerError(t *testing.T) {
	resetRefreshMCPForTest(t)
	api := testWritableAPI(t)
	refreshMCPRunner = func(ctx context.Context, job, dbPath string, logf func(string, ...any)) (refresh.Summary, error) {
		return refresh.Summary{}, context.DeadlineExceeded
	}
	tool := findTool(mcpTools(api), "tos_refresh")
	if _, err := tool.Handler(map[string]any{"job": "news"}); err != nil {
		t.Fatalf("start: %v", err)
	}
	st := waitRefreshIdle(t)
	if st.OK || st.Error == "" {
		t.Fatalf("失敗狀態應有 error：%+v", st)
	}
	out, err := tool.Handler(map[string]any{"action": "status"})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if m := out.(map[string]any); m["error"] == "" {
		t.Fatalf("status 應回報錯誤：%+v", m)
	}
}
