// 每週更新的防重入鎖：以 OS 層檔案鎖（Unix flock／Windows LockFileEx）持有鎖檔，
// 行程結束或崩潰時由核心自動釋放；不再以「Stat 判定過期 → rename 認領 → 刪除」
// 回收殘留鎖，避免兩個行程同時回收而把對方剛建立的新鎖改名刪掉的 TOCTOU。
// 鎖檔路徑與內容格式（pid/token/started）維持相容，並在成功取得鎖後寫回本次持有人。
package refresh

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// lockStaleAfter 是鎖檔的過期時間；每週更新的單次執行時間遠低於此值。
// 目前鎖以 OS 層級持有（行程死亡自動釋放），保留此常數供舊鎖檔相容判斷與測試。
const lockStaleAfter = 6 * time.Hour

// AcquireLock 建立 refresh 防重入鎖；成功回傳釋放函式（僅在鎖仍屬於自己時刪除）。
// 供 RunWeekly／RunOfficial 與 `tos-tool official fetch --import` 共用同一把鎖。
func AcquireLock(path string) (func(), error) {
	for attempt := 0; attempt < 3; attempt++ {
		preInfo, preErr := os.Stat(path)
		lf, err := acquireLockFile(path)
		if err == nil {
			// 舊版本行程以 O_EXCL 鎖檔持有（不帶 OS 鎖）時，OS 鎖會意外成功；
			// 維持相容：鎖檔在取得前已存在、仍是同一檔案且非過期，就視為使用中。
			if preErr == nil {
				if fi, ferr := lf.f.Stat(); ferr == nil && os.SameFile(preInfo, fi) && !lockStale(path) {
					lf.unlock()
					return nil, fmt.Errorf("refresh 已在執行中（鎖檔：%s）", path)
				}
			}
			token := newLockToken()
			lf.writeInfo(fmt.Sprintf("pid=%d token=%s started=%s\n",
				os.Getpid(), token, time.Now().UTC().Format(time.RFC3339)))
			return func() { lf.release() }, nil
		}
		if errors.Is(err, errLockBusy) {
			return nil, fmt.Errorf("refresh 已在執行中（鎖檔：%s）", path)
		}
		if errors.Is(err, errLockRetry) {
			continue // 鎖檔在開啟與鎖定之間被替換，立即重試
		}
		return nil, fmt.Errorf("建立鎖檔 %s: %w", path, err)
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

// lockStale 判斷既有鎖檔是否已不屬於活動行程（超過 lockStaleAfter 或同機 pid 已不存在）。
// 檔案不存在（剛被釋放）或讀取錯誤時回傳 false，不再把任何 stat 錯誤都當成可回收，
// 避免在舊鎖移除與新鎖建立的空窗誤判而偷走新鎖。
func lockStale(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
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
