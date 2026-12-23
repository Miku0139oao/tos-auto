//go:build unix

package render

import (
	"errors"
	"os"
	"syscall"
)

// fileLock 是以 OS 層 flock 持有的獨占鎖；行程死亡時由核心自動釋放，
// 不依賴 mtime 判斷殘留鎖，因此沒有「先 Stat 再依路徑刪除」的 TOCTOU。
type fileLock struct {
	f    *os.File
	path string
}

// acquireFileLock 以 O_CREATE|O_RDWR 開啟（不存在則建立）並嘗試非阻塞 flock。
func acquireFileLock(path string) (*fileLock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		if fi, serr := os.Stat(path); serr == nil && fi.IsDir() {
			return nil, errors.New("鎖檔路徑是目錄")
		}
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, errLockBusy
		}
		return nil, err
	}
	// 取得鎖後確認 path 仍指向同一 inode：前一位持有者可能已移除舊鎖檔，
	// 若我們鎖到的是被移除的舊 inode，就不能進入臨界區。
	fi, ferr := f.Stat()
	pi, perr := os.Stat(path)
	if ferr != nil || perr != nil || !os.SameFile(fi, pi) {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
		return nil, errLockRetry
	}
	return &fileLock{f: f, path: path}, nil
}

// release 先確認路徑仍指向自己鎖住的檔案再刪除鎖檔，最後解鎖關閉；
// 刪除在持有 flock 時進行，不會刪到別的行程新建的鎖。
func (l *fileLock) release() {
	if l == nil || l.f == nil {
		return
	}
	if fi, err := l.f.Stat(); err == nil {
		if pi, err := os.Stat(l.path); err == nil && os.SameFile(fi, pi) {
			_ = os.Remove(l.path)
		}
	}
	l.unlock()
}

// unlock 只解除 OS 鎖並關閉檔案，不刪除路徑（用於保留既有鎖檔）。
func (l *fileLock) unlock() {
	if l == nil || l.f == nil {
		return
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}

// writeInfo 寫入診斷用持有人資訊（pid/token/時間）；內容不參與鎖判定。
func (l *fileLock) writeInfo(s string) {
	if l == nil || l.f == nil {
		return
	}
	_ = l.f.Truncate(0)
	if _, err := l.f.Seek(0, 0); err == nil {
		_, _ = l.f.WriteString(s)
	}
}
