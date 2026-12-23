//go:build windows

package render

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// fileLock 是以 LockFileEx 持有的獨占鎖；行程死亡時由核心自動釋放，
// 不依賴 mtime 判斷殘留鎖，因此沒有「先 Stat 再依路徑刪除」的 TOCTOU。
type fileLock struct {
	f    *os.File
	h    windows.Handle
	path string
}

// lockRegionOffset 是鎖定的位元組位移：刻意鎖在檔案內容之後的保留區，
// 讓診斷用的 pid/token 內容仍可被其他行程讀取（LockFileEx 會擋住鎖定範圍內的讀寫）。
const lockRegionOffset = 1 << 30

func newLockOverlapped() windows.Overlapped {
	return windows.Overlapped{Offset: lockRegionOffset}
}

func isTransientLockErr(err error) bool {
	return errors.Is(err, windows.ERROR_LOCK_VIOLATION) ||
		errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_DELETE_PENDING) ||
		errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

// acquireFileLock 以共享刪除權限開啟（讓持有鎖時可安全移除鎖檔）並嘗試非阻塞 LockFileEx。
func acquireFileLock(path string) (*fileLock, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		if fi, serr := os.Stat(path); serr == nil && fi.IsDir() {
			return nil, errors.New("鎖檔路徑是目錄")
		}
		if isTransientLockErr(err) {
			return nil, errLockBusy
		}
		return nil, err
	}
	ol := newLockOverlapped()
	if err := windows.LockFileEx(h,
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol); err != nil {
		windows.CloseHandle(h)
		if isTransientLockErr(err) {
			return nil, errLockBusy
		}
		return nil, err
	}
	f := os.NewFile(uintptr(h), path)
	// 取得鎖後確認 path 仍指向同一個檔案；不同代表鎖到的是已被移除／替換的舊檔。
	fi, ferr := f.Stat()
	pi, perr := os.Stat(path)
	if ferr != nil || perr != nil || !os.SameFile(fi, pi) {
		_ = windows.UnlockFileEx(h, 0, 1, 0, &ol)
		_ = f.Close()
		return nil, errLockRetry
	}
	return &fileLock{f: f, h: h, path: path}, nil
}

// release 先確認路徑仍指向自己鎖住的檔案再刪除鎖檔（FILE_SHARE_DELETE 下
// 關閉 handle 時才真正移除），最後解鎖關閉。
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
	ol := newLockOverlapped()
	_ = windows.UnlockFileEx(l.h, 0, 1, 0, &ol)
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
