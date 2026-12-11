// 每週更新的防重入鎖：以鎖檔（O_CREATE|O_EXCL 建立）避免 cron 與手動執行
// 同時寫庫。過期鎖（行程崩潰遺留）會在超過 6 小時、或同機行程已不存在時
// 自動回收；回收採 rename 認領，避免兩個行程同時判定過期而誤刪新鎖。
package refresh

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// lockStaleAfter 是鎖檔的過期時間；每週更新的單次執行時間遠低於此值。
const lockStaleAfter = 6 * time.Hour

// AcquireLock 建立 refresh 防重入鎖檔；成功回傳釋放函式（僅在鎖仍屬於自己時刪除）。
// 供 RunWeekly／RunOfficial 與 `tos-tool official fetch --import` 共用同一把鎖。
func AcquireLock(path string) (func(), error) {
	token := newLockToken()
	for attempt := 0; attempt < 3; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, "pid=%d token=%s started=%s\n",
				os.Getpid(), token, time.Now().UTC().Format(time.RFC3339))
			f.Close()
			return func() { releaseLock(path, token) }, nil
		}
		if !os.IsExist(err) {
			return nil, fmt.Errorf("建立鎖檔 %s: %w", path, err)
		}
		if !lockStale(path) {
			return nil, fmt.Errorf("refresh 已在執行中（鎖檔：%s）", path)
		}
		// rename 認領後刪除：兩個行程同時判定過期時只有一個 rename 會成功，
		// 另一方不會誤刪對方剛建立的新鎖。
		claim := fmt.Sprintf("%s.stale.%d.%s", path, os.Getpid(), token)
		if err := os.Rename(path, claim); err == nil {
			_ = os.Remove(claim)
		}
	}
	return nil, fmt.Errorf("refresh 鎖檔競爭失敗（%s）", path)
}

// releaseLock 刪除鎖檔，但先確認內容仍屬於本次執行（token 相符），
// 避免鎖被當成過期回收後，誤刪別的行程重新建立的鎖。
func releaseLock(path, token string) {
	if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), "token="+token) {
		_ = os.Remove(path)
	}
}

// lockStale 判斷既有鎖是否可回收：鎖檔已不存在（剛被移除）、
// 超過 lockStaleAfter、或同機行程已不存在（pid 存活檢查）。
func lockStale(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return true
	}
	if time.Since(info.ModTime()) > lockStaleAfter {
		return true
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, field := range strings.Fields(string(data)) {
		if v, ok := strings.CutPrefix(field, "pid="); ok {
			if pid, err := strconv.Atoi(v); err == nil && pid > 0 && !pidAlive(pid) {
				return true
			}
			return false
		}
	}
	return false
}

func newLockToken() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}
