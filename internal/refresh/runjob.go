package refresh

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// JobTimeout 依刷新作業類型給 ctx 逾時（與 cron 的上限一致）。
func JobTimeout(job string) time.Duration {
	switch job {
	case "delta":
		return 10 * time.Minute
	case "weekly":
		return 3 * time.Hour
	case "news":
		return 15 * time.Minute
	default: // official
		return 30 * time.Minute
	}
}

// jobTailBuffer 只保留最後 limit bytes 的輸出（子行程 stderr 可能很長）。
type jobTailBuffer struct {
	limit int
	buf   []byte
}

func (b *jobTailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if b.limit > 0 && len(b.buf) > b.limit {
		b.buf = b.buf[len(b.buf)-b.limit:]
	}
	return len(p), nil
}

func (b *jobTailBuffer) lastLine() string {
	s := strings.TrimSpace(string(b.buf))
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}

// RunJobSubprocess 以子行程執行 `tos-tool refresh <job> --db … --json`：
// 記憶體尖峰（官方表解密、完整抓取的敵技全量／論壇）留在子行程，cgroup
// 壓力下被 OOM 的會是子行程而非對外的 daemon；GOMEMLIMIT 與 cron 服務一致
// （192MiB）。ctx 逾時由 CommandContext 終止子行程；撞 flock 時子行程以
// 含「已在執行中」的錯誤退出，這裡原樣回報。
//
// 子行程必須是同一支 tos-tool（os.Executable()）：MCP
// 工具與 `tos-tool mcp` 本機模式都靠同一個執行檔的 refresh 子命令。
func RunJobSubprocess(ctx context.Context, job, dbPath string, logf func(string, ...any)) (Summary, error) {
	var sum Summary
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return sum, fmt.Errorf("找不到自身執行檔，無法啟動刷新子行程: %v", err)
	}
	cmd := exec.CommandContext(ctx, exe, "refresh", job, "--db", dbPath, "--json")
	// 子行程若留下孫程序持有 stdout/stderr 管線，cmd.Run 在 Kill 後仍可能卡住；
	// 給 WaitDelay 讓 Wait 在短時間後關閉管線返回（程序關閉流程可如期結束）。
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), "GOMEMLIMIT=192MiB")
	var stdout bytes.Buffer
	stderr := &jobTailBuffer{limit: 8 << 10}
	cmd.Stdout = &stdout
	cmd.Stderr = stderr
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return sum, fmt.Errorf("刷新作業逾時（%s）", JobTimeout(job))
	}
	if runErr != nil && logf != nil {
		logf("refresh %s：子行程結束（%v）：%s", job, runErr, stderr.lastLine())
	}
	if jerr := json.Unmarshal(stdout.Bytes(), &sum); jerr != nil {
		if msg := stderr.lastLine(); msg != "" {
			return sum, fmt.Errorf("刷新子行程失敗：%v（%s）", runErr, msg)
		}
		return sum, fmt.Errorf("解析刷新子行程輸出：%w", jerr)
	}
	if len(sum.Stages) == 0 && !sum.OK {
		// 例如：refresh／匯入已在執行中（flock），或 DB 路徑錯誤。
		msg := stderr.lastLine()
		if msg == "" && runErr != nil {
			msg = runErr.Error()
		}
		if msg == "" {
			msg = "子行程未產生階段結果"
		}
		return sum, fmt.Errorf("刷新作業未能執行：%s", msg)
	}
	if !sum.OK {
		for _, st := range sum.Stages {
			if st.Err != "" {
				return sum, fmt.Errorf("%s: %s", st.Name, st.Err)
			}
		}
		return sum, fmt.Errorf("刷新作業回報失敗")
	}
	return sum, nil
}
