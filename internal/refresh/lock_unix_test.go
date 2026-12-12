//go:build unix

package refresh

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestLockDeadPidReclaimed 驗證鎖檔的 pid 已消失時可立即回收
// （不必等 lockStaleAfter，cron 開機補跑才不會被崩潰遺留的鎖卡住）。
func TestLockDeadPidReclaimed(t *testing.T) {
	cmd := exec.Command("sh", "-c", "exit 0")
	if err := cmd.Run(); err != nil {
		t.Fatalf("起子行程: %v", err)
	}
	deadPID := cmd.Process.Pid

	lock := filepath.Join(t.TempDir(), "refresh.lock")
	if err := os.WriteFile(lock, []byte(fmt.Sprintf("pid=%d token=dead started=now\n", deadPID)), 0o644); err != nil {
		t.Fatal(err)
	}
	release, err := AcquireLock(lock)
	if err != nil {
		t.Fatalf("pid 已消失的鎖應可回收: %v", err)
	}
	release()
}
