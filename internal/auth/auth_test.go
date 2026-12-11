package auth

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func newTestManager(t *testing.T) (*Manager, *db.DB) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return New(d), d
}

func mustCreateUser(t *testing.T, m *Manager, username, email, password string) User {
	t.Helper()
	hash := ""
	if password != "" {
		h, err := HashPassword(password)
		if err != nil {
			t.Fatal(err)
		}
		hash = h
	}
	u, err := m.CreateUser(CreateUserParams{Username: username, Email: email, PasswordHash: hash})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestPasswordHashVerify(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatalf("encoded = %q", hash)
	}
	ok, err := VerifyPassword(hash, "correct horse battery")
	if err != nil || !ok {
		t.Fatalf("verify ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword(hash, "wrong password!!")
	if err != nil || ok {
		t.Fatalf("wrong password 應失敗: ok=%v err=%v", ok, err)
	}
	if err := ValidatePassword("short"); err == nil {
		t.Fatal("短密碼應被拒")
	}
	if err := ValidatePassword("long enough 123"); err != nil {
		t.Fatal(err)
	}
}

func TestCreateUserDuplicates(t *testing.T) {
	m, _ := newTestManager(t)
	mustCreateUser(t, m, "Alice", "alice@example.com", "password12345")

	if _, err := m.CreateUser(CreateUserParams{Username: "alice", Email: "x@example.com"}); err != ErrUsernameTaken {
		t.Fatalf("重複使用者名稱 err = %v", err)
	}
	if _, err := m.CreateUser(CreateUserParams{Username: "bob", Email: "ALICE@example.com"}); err != ErrEmailTaken {
		t.Fatalf("重複 email（大小寫不敏感）err = %v", err)
	}
	if u, err := m.FindUserByLogin("ALICE"); err != nil || u.Username != "Alice" {
		t.Fatalf("登入查找: %+v %v", u, err)
	}
	if _, err := m.FindUserByLogin("alice@example.com"); err != nil {
		t.Fatal(err)
	}
}

func TestTokenLifecycle(t *testing.T) {
	m, d := newTestManager(t)
	u := mustCreateUser(t, m, "user1", "u1@example.com", "")

	raw, tokenID, err := m.CreateToken(u.ID, "cli", 0) // 0 → 預設 90 天
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, "tos_") {
		t.Fatalf("raw = %q", raw)
	}
	got, gotTokenID, err := m.VerifyToken(raw)
	if err != nil || got.ID != u.ID || gotTokenID != tokenID {
		t.Fatalf("verify: %+v %d %v", got, gotTokenID, err)
	}
	if _, _, err := m.VerifyToken("tos_bogus"); err != ErrInvalidToken {
		t.Fatalf("亂數 token err = %v", err)
	}
	if err := m.TouchToken(tokenID); err != nil {
		t.Fatal(err)
	}
	if err := m.RevokeToken(u.ID, tokenID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.VerifyToken(raw); err != ErrInvalidToken {
		t.Fatalf("已撤銷 err = %v", err)
	}
	if err := m.RevokeToken(u.ID, tokenID); err != ErrNotFound {
		t.Fatalf("重複撤銷 err = %v", err)
	}

	// 過期
	raw2, id2, err := m.CreateToken(u.ID, "old", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.SQL().Exec(`UPDATE api_tokens SET expires_at = ? WHERE id = ?`,
		time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), id2); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.VerifyToken(raw2); err != ErrTokenExpired {
		t.Fatalf("過期 err = %v", err)
	}

	// 停用帳號 → 全部 token 立即撤銷
	raw3, _, err := m.CreateToken(u.ID, "third", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetStatus(u.ID, "disabled"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.VerifyToken(raw3); err != ErrInvalidToken {
		t.Fatalf("停用後 err = %v", err)
	}
}

func TestSessionLifecycle(t *testing.T) {
	m, d := newTestManager(t)
	u := mustCreateUser(t, m, "sess", "s@example.com", "")

	raw, err := m.CreateSession(u.ID, "ua", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.ResolveSession(raw)
	if err != nil || got.ID != u.ID {
		t.Fatalf("resolve: %+v %v", got, err)
	}
	if _, err := d.SQL().Exec(`UPDATE sessions SET expires_at = ? WHERE user_id = ?`,
		time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ResolveSession(raw); err != ErrInvalidSession {
		t.Fatalf("過期 session err = %v", err)
	}
	if err := m.DeleteSession(raw); err != nil {
		t.Fatal(err)
	}
}

func TestInviteLifecycle(t *testing.T) {
	m, d := newTestManager(t)
	admin := mustCreateUser(t, m, "admin", "admin@example.com", "")
	u := mustCreateUser(t, m, "invitee", "i@example.com", "")

	code, err := m.CreateInvite(admin.ID, 1, 0, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ConsumeInvite(code, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.ConsumeInvite(code, u.ID); err != ErrInvalidInvite {
		t.Fatalf("重複使用 err = %v", err)
	}

	// 大小寫與混淆字元正規化
	code2, err := m.CreateInvite(admin.ID, 0, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ConsumeInvite(strings.ToLower(code2), u.ID); err != nil {
		t.Fatalf("正規化消耗: %v", err)
	}

	// 過期
	code3, err := m.CreateInvite(admin.ID, 1, time.Hour, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.SQL().Exec(`UPDATE invite_codes SET expires_at = ? WHERE code_hash = ?`,
		time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), hashSecret(normalizeCode(code3))); err != nil {
		t.Fatal(err)
	}
	if err := m.ConsumeInvite(code3, u.ID); err != ErrInvalidInvite {
		t.Fatalf("過期邀請碼 err = %v", err)
	}
}

func TestRecoveryResetRevokesCredentials(t *testing.T) {
	m, _ := newTestManager(t)
	u := mustCreateUser(t, m, "rec", "rec@example.com", "oldpassword1")

	raw, _, err := m.CreateToken(u.ID, "t", 0)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := m.CreateSession(u.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	codes, err := m.GenerateRecoveryCodes(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != RecoveryCodeCount {
		t.Fatalf("恢復碼數量 = %d", len(codes))
	}

	if err := m.ResetPasswordWithRecovery("rec", codes[0], "newpassword1"); err != nil {
		t.Fatal(err)
	}
	fresh, err := m.FindUserByID(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPassword(fresh.PasswordHash, "newpassword1"); err != nil || !ok {
		t.Fatalf("新密碼驗證: ok=%v err=%v", ok, err)
	}
	// 舊 token 與 session 都要失效
	if _, _, err := m.VerifyToken(raw); err != ErrInvalidToken {
		t.Fatalf("重設後舊 token err = %v", err)
	}
	if _, err := m.ResolveSession(sess); err != ErrInvalidSession {
		t.Fatalf("重設後舊 session err = %v", err)
	}
	// 恢復碼一次性
	if err := m.ResetPasswordWithRecovery("rec", codes[0], "anotherpass1"); err != ErrInvalidRecoveryCode {
		t.Fatalf("重用恢復碼 err = %v", err)
	}
	// 其他恢復碼仍有效（小寫輸入）
	if err := m.ResetPasswordWithRecovery("rec", strings.ToLower(codes[1]), "thirdpassword1"); err != nil {
		t.Fatalf("第二組恢復碼: %v", err)
	}
}

func TestDeleteAccount(t *testing.T) {
	m, d := newTestManager(t)
	u := mustCreateUser(t, m, "del", "del@example.com", "")
	other := mustCreateUser(t, m, "keep", "keep@example.com", "")

	// 兩則筆記：一則屬於 u、一則屬於 other；另有一則共用筆記。
	for _, setup := range []struct {
		text  string
		owner int64
	}{{"u 的筆記", u.ID}, {"other 的筆記", other.ID}, {"共用筆記", 0}} {
		if _, err := d.SaveAgentNote(db.AgentNote{Kind: "機制", Text: setup.text}); err != nil {
			t.Fatal(err)
		}
		if setup.owner > 0 {
			if _, err := d.SQL().Exec(`UPDATE agent_notes SET user_id = ? WHERE text = ?`, setup.owner, setup.text); err != nil {
				t.Fatal(err)
			}
		}
	}
	// v19：通知硬刪除、chat_feedback 匿名化（spec §10），其他使用者資料不動。
	if err := d.AddNotification(u.ID, "account", "u 的通知", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := d.AddNotification(other.ID, "account", "other 的通知", "", ""); err != nil {
		t.Fatal(err)
	}
	for _, fb := range []struct {
		uid     int64
		excerpt string
	}{{u.ID, "u 的問題"}, {other.ID, "other 的問題"}} {
		if _, err := d.SQL().Exec(`INSERT INTO chat_feedback(ts, user_id, rating, question_excerpt) VALUES(?,?,?,?)`,
			time.Now().UTC().Format(time.RFC3339), fb.uid, 1, fb.excerpt); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := m.CreateToken(u.ID, "t", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateSession(u.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.GenerateRecoveryCodes(u.ID); err != nil {
		t.Fatal(err)
	}

	if err := m.DeleteAccount(u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.FindUserByID(u.ID); err != ErrNotFound {
		t.Fatalf("使用者應已刪除 err = %v", err)
	}
	var n int
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM agent_notes WHERE user_id = ?`, u.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("u 的筆記未刪: %d (%v)", n, err)
	}
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM agent_notes WHERE user_id = ?`, other.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("other 的筆記不應被動到: %d (%v)", n, err)
	}
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM agent_notes WHERE user_id = 0`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("共用筆記不應被動到: %d (%v)", n, err)
	}
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id = ?`, u.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("u 的通知未刪: %d (%v)", n, err)
	}
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id = ?`, other.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("other 的通知不應被動到: %d (%v)", n, err)
	}
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM chat_feedback WHERE user_id = 0 AND question_excerpt = 'u 的問題'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("u 的 feedback 應匿名化: %d (%v)", n, err)
	}
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM chat_feedback WHERE user_id = ?`, other.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("other 的 feedback 不應被動到: %d (%v)", n, err)
	}
}
