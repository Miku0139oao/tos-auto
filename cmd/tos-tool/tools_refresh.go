// tos_refresh：強制觸發站內資料刷新（背景執行，與 cron 共用 refresh 子行程與
// 檔案鎖）。MCP 請求有 90 秒上限，而 official／weekly 等作業可能跑數分鐘到
// 數小時，因此工具只啟動作業並立即回傳狀態，呼叫端以 action=status 輪詢。
package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/refresh"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// refreshJobLabels 是 tos_refresh 可觸發的作業與顯示名稱（與 Admin Console 一致）。
var refreshJobLabels = map[string]string{
	"delta":    "維基增量",
	"official": "官方 gameAsset 更新",
	"news":     "官方消息同步",
	"weekly":   "完整刷新",
}

// refreshMCPState 是最近一次（或執行中）MCP 觸發的刷新狀態。
type refreshMCPState struct {
	Job        string          `json:"job"`
	Label      string          `json:"label"`
	Running    bool            `json:"running"`
	StartedAt  string          `json:"started_at,omitempty"`
	FinishedAt string          `json:"finished_at,omitempty"`
	OK         bool            `json:"ok"`
	Error      string          `json:"error,omitempty"`
	Stages     []refresh.Stage `json:"stages,omitempty"`
}

var (
	refreshMCPMu     sync.Mutex
	refreshMCPStatus refreshMCPState
	// refreshMCPRunner 可被測試注入；正式路徑執行 tos-tool refresh 子行程。
	refreshMCPRunner = refresh.RunJobSubprocess
)

// 背景刷新作業的生命週期：共用的可取消 context 與 WaitGroup。
// 程序關閉流程（stdio MCP 結束、serve 收到 SIGTERM）應在關閉 DB 前呼叫
// refreshMCPShutdown，取消並等待子行程（refresh.RunJobSubprocess 以
// exec.CommandContext 執行，ctx 取消即終止子行程），避免父行程結束後子行程
// 成為孤兒、繼續持有 DB 寫鎖與 .refresh.lock。
var (
	refreshMCPJobsMu     sync.Mutex
	refreshMCPJobsCtx    context.Context
	refreshMCPJobsCancel context.CancelFunc
	refreshMCPJobsWG     sync.WaitGroup
)

// refreshMCPJobContext 回傳目前背景刷新作業共用的 lifetime context；
// 上次已被取消（關閉過）時建立新的，讓同一行程後續仍可啟動刷新。
func refreshMCPJobContext() context.Context {
	refreshMCPJobsMu.Lock()
	defer refreshMCPJobsMu.Unlock()
	if refreshMCPJobsCtx == nil || refreshMCPJobsCtx.Err() != nil {
		refreshMCPJobsCtx, refreshMCPJobsCancel = context.WithCancel(context.Background())
	}
	return refreshMCPJobsCtx
}

// refreshMCPShutdown 取消所有進行中的背景刷新並等待其子行程結束（最多等到 ctx 結束）。
// 程序關閉流程（stdio MCP 結束、serve 收到 SIGTERM）應在關閉 DB 前呼叫。
func refreshMCPShutdown(ctx context.Context) error {
	refreshMCPJobsMu.Lock()
	if refreshMCPJobsCancel != nil {
		refreshMCPJobsCancel()
	}
	refreshMCPJobsMu.Unlock()
	done := make(chan struct{})
	go func() {
		refreshMCPJobsWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// refreshMCPTools 回傳資料刷新相關的 MCP 工具。
func refreshMCPTools(api *toolapi.API) []mcp.Tool {
	return []mcp.Tool{
		{
			Name: "tos_refresh",
			Description: "強制觸發站內資料庫刷新（背景執行，立即回傳狀態；遠端 hosted 模式僅管理員可用）。" +
				"job：delta＝維基增量（卡片／技能／關卡最近變更；最快）、official＝官方 gameAsset 更新（官方關卡與數值，可能數分鐘）、" +
				"news＝官方網站消息同步、weekly＝完整刷新（維基增量＋官方＋隊伍技＋論壇，可能數十分鐘到數小時）。" +
				"當使用者指出資料過時／有誤、官方剛公告改版、或要求立即更新資料時使用；站內 cron 平時已排程更新（維基增量每 2 小時、官方／公告／完整刷新每日）。" +
				"啟動後以 action=status 輪詢進度；背景作業與 cron 共用防重入鎖，若剛好有背景刷新在跑會回報已在執行中。" +
				"注意：刷新只能取得來源（維基／官方）現有內容；若來源本身尚未更新或官方表沒有文字資料，刷新不會產生新文字，需另以 tos_remember 記錄更正或回報使用者。",
			InputSchema: obj(map[string]any{
				"action": strProp("start（預設：啟動作業）或 status（查詢最近一次作業進度）"),
				"job":    strProp("delta（預設）| official | news | weekly"),
			}),
			Handler: func(args map[string]any) (any, error) {
				return mcpRefresh(api, args)
			},
		},
	}
}

func mcpRefresh(api *toolapi.API, args map[string]any) (any, error) {
	action := strings.ToLower(strings.TrimSpace(argStr(args, "action")))
	if action == "" {
		action = "start"
	}
	switch action {
	case "status":
		st := refreshMCPStatusSnapshot()
		out := refreshStateMap(st)
		if st.Job == "" {
			out["message"] = "尚未透過 MCP 觸發過資料刷新；可帶 action=start 與 job=delta/official/news/weekly 啟動。"
		} else if st.Running {
			out["message"] = "資料刷新執行中（" + st.Label + "），請稍後再查詢 status。"
		} else if st.OK {
			out["message"] = "最近一次資料刷新已完成（" + st.Label + "）。"
		} else {
			out["message"] = "最近一次資料刷新失敗（" + st.Label + "）：" + st.Error
		}
		return out, nil
	case "start":
		job := strings.ToLower(strings.TrimSpace(argStr(args, "job")))
		if job == "" {
			job = "delta"
		}
		label, ok := refreshJobLabels[job]
		if !ok {
			return nil, fmt.Errorf("job 需為 delta、official、news 或 weekly（收到 %q）", job)
		}
		dbPath := api.DB.Path()
		if strings.TrimSpace(dbPath) == "" {
			return nil, fmt.Errorf("目前資料庫沒有可使用檔案路徑，無法啟動刷新子行程")
		}
		refreshMCPMu.Lock()
		if refreshMCPStatus.Running {
			st := refreshMCPStatus
			refreshMCPMu.Unlock()
			out := refreshStateMap(st)
			out["started"] = false
			out["message"] = "已有資料刷新作業正在執行（" + st.Label + "），請等它結束後再查詢 status。"
			return out, nil
		}
		startedAt := time.Now().UTC().Format(time.RFC3339)
		refreshMCPStatus = refreshMCPState{Job: job, Label: label, Running: true, StartedAt: startedAt}
		st := refreshMCPStatus
		refreshMCPMu.Unlock()

		jobCtx := refreshMCPJobContext()
		refreshMCPJobsWG.Add(1)
		go func() {
			defer refreshMCPJobsWG.Done()
			res := runRefreshMCPJob(jobCtx, job, label, startedAt, dbPath)
			refreshMCPMu.Lock()
			refreshMCPStatus = res
			refreshMCPMu.Unlock()
		}()

		out := refreshStateMap(st)
		out["started"] = true
		out["message"] = "已啟動資料刷新（" + label + "），背景執行中；請用 action=status 查詢進度。"
		return out, nil
	default:
		return nil, fmt.Errorf("action 只能是 start 或 status")
	}
}

// runRefreshMCPJob 執行單一刷新作業並把 panic 收斂成錯誤狀態。
// parent 是背景作業的 lifetime context（關閉時取消）；逾時上限依 job 另加。
func runRefreshMCPJob(parent context.Context, job, label, startedAt, dbPath string) (res refreshMCPState) {
	res = refreshMCPState{Job: job, Label: label, StartedAt: startedAt}
	defer func() {
		if p := recover(); p != nil {
			res.OK = false
			res.Error = fmt.Sprintf("內部錯誤：%v", p)
		}
		res.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	}()
	ctx, cancel := context.WithTimeout(parent, refresh.JobTimeout(job))
	defer cancel()
	sum, err := refreshMCPRunner(ctx, job, dbPath, nil)
	res.Stages = sum.Stages
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.OK = sum.OK
	if !res.OK && res.Error == "" {
		res.Error = "刷新作業回報失敗"
	}
	return res
}

func refreshMCPStatusSnapshot() refreshMCPState {
	refreshMCPMu.Lock()
	defer refreshMCPMu.Unlock()
	return refreshMCPStatus
}

func refreshStateMap(st refreshMCPState) map[string]any {
	out := map[string]any{
		"job":     st.Job,
		"label":   st.Label,
		"running": st.Running,
		"ok":      st.OK,
	}
	if st.StartedAt != "" {
		out["started_at"] = st.StartedAt
	}
	if st.FinishedAt != "" {
		out["finished_at"] = st.FinishedAt
	}
	if st.Error != "" {
		out["error"] = st.Error
	}
	if len(st.Stages) > 0 {
		out["stages"] = st.Stages
	}
	return out
}
