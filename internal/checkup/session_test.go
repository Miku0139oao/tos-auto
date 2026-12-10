package checkup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSessionRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TOS_CONFIG_DIR", dir)
	if _, err := LoadSession(); !os.IsNotExist(err) {
		t.Fatalf("初次載入應為不存在，得到 %v", err)
	}
	s := &Session{UID: 347037565, Token: "secret-token", Note: "本帳"}
	if err := SaveSession(s); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	path, err := SessionPath()
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, "checkup.json") {
		t.Errorf("SessionPath = %q", path)
	}
	got, err := LoadSession()
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if got.UID != s.UID || got.Token != s.Token || got.Note != s.Note || got.SavedAt == "" {
		t.Fatalf("載入結果 = %+v", got)
	}
	if err := ClearSession(); err != nil {
		t.Fatalf("ClearSession: %v", err)
	}
	if _, err := LoadSession(); !os.IsNotExist(err) {
		t.Fatalf("登出後應為不存在，得到 %v", err)
	}
	// 重複登出不算錯誤。
	if err := ClearSession(); err != nil {
		t.Fatalf("重複 ClearSession: %v", err)
	}
}

func TestSaveSessionRejectsEmptyToken(t *testing.T) {
	t.Setenv("TOS_CONFIG_DIR", t.TempDir())
	if err := SaveSession(&Session{UID: 1}); err == nil {
		t.Fatal("空 token 應被拒絕")
	}
	if err := SaveSession(nil); err == nil {
		t.Fatal("nil session 應被拒絕")
	}
}

func TestLoadSessionCorruptFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TOS_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "checkup.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSession(); err == nil {
		t.Fatal("損壞的檔案應回錯誤")
	}
}
