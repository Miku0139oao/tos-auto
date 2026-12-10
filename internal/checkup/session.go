// 登入狀態（token）的本機保存。
//
// token 只存在使用者設定目錄（Windows：%AppData%\tos-auto\checkup.json，
// Linux：~/.config/tos-auto/checkup.json），Unix 權限 0600；不寫入資料庫、
// 不寫入日誌。遊戲內「活動驗證碼」任何情況下都不落地。
package checkup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Session 是保存的登入狀態。
type Session struct {
	UID     int64  `json:"uid"`
	Token   string `json:"token"`
	SavedAt string `json:"saved_at"`
	// Note 保留給使用者自行註記（例如這是哪個帳號的驗證）。
	Note string `json:"note,omitempty"`
}

// configBase 回傳設定目錄：TOS_CONFIG_DIR（測試或可攜使用）優先，
// 否則為 os.UserConfigDir()/tos-auto。
func configBase() (string, error) {
	if v := strings.TrimSpace(os.Getenv("TOS_CONFIG_DIR")); v != "" {
		return v, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("取得使用者設定目錄: %w", err)
	}
	return filepath.Join(base, "tos-auto"), nil
}

// SessionPath 回傳登入狀態檔路徑。
func SessionPath() (string, error) {
	base, err := configBase()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "checkup.json"), nil
}

// LoadSession 讀取已保存的登入狀態；檔案不存在時回傳 os.ErrNotExist 包裝的錯誤。
func LoadSession() (*Session, error) {
	path, err := SessionPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Session
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("解析登入狀態 %s: %w", path, err)
	}
	if strings.TrimSpace(s.Token) == "" {
		return nil, fmt.Errorf("登入狀態 %s 缺少 token，請重新登入", path)
	}
	return &s, nil
}

// SaveSession 以 0600 權限原子性寫入登入狀態。
func SaveSession(s *Session) error {
	if s == nil || strings.TrimSpace(s.Token) == "" {
		return fmt.Errorf("拒絕保存空的 token")
	}
	if s.SavedAt == "" {
		s.SavedAt = time.Now().UTC().Format(time.RFC3339)
	}
	path, err := SessionPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("建立設定目錄: %w", err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".checkup-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// ClearSession 刪除登入狀態（登出）；檔案不存在不算錯誤。
func ClearSession() error {
	path, err := SessionPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
