//go:build unix

package refresh

import "syscall"

// pidAlive 回報同機行程是否仍在執行（signal 0；EPERM 代表存在但無權限）。
func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
