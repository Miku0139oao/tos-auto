//go:build windows

package refresh

// pidAlive 在 Windows 只能確認 pid 合理；鎖的回收仰賴 lockStaleAfter
// （正式環境為 Linux，pid 檢查在 Unix 生效）。
func pidAlive(pid int) bool { return pid > 0 }
