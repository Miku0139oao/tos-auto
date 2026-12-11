package db

import (
	"path/filepath"
	"testing"
)

func TestBootstrapAdminClaimsLegacyNotes(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// 空庫未 bootstrap：serve 必須拒絕。
	if err := d.CheckServeReadiness(); err == nil {
		t.Fatal("空庫未 bootstrap 應拒絕 serve")
	}

	// 寫入兩則「既有」筆記（user_id 預設 0）。
	for _, text := range []string{"既有筆記一", "既有筆記二"} {
		if _, err := d.SaveAgentNote(AgentNote{Kind: "機制", Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	// 有 user_id=0 筆記、無使用者、無標記 → 拒絕。
	if err := d.CheckServeReadiness(); err == nil {
		t.Fatal("未認領筆記應拒絕 serve")
	}

	adminID, claimed, err := d.BootstrapAdmin(BootstrapParams{
		Username: "miku0139", Email: "a@example.com", PasswordHash: "x",
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed != 2 {
		t.Fatalf("claimed = %d，期望 2", claimed)
	}

	var legacy int
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM agent_notes WHERE user_id = 0`).Scan(&legacy); err != nil || legacy != 0 {
		t.Fatalf("user_id=0 筆記應為 0，got %d (%v)", legacy, err)
	}
	var owner int64
	if err := d.SQL().QueryRow(`SELECT user_id FROM agent_notes LIMIT 1`).Scan(&owner); err != nil || owner != adminID {
		t.Fatalf("筆記 user_id = %d，期望 %d (%v)", owner, adminID, err)
	}
	if v, ok, err := d.GetMeta(notesBootstrapKey); err != nil || !ok || v == "" {
		t.Fatalf("notes_bootstrap 標記缺失: %q %v %v", v, ok, err)
	}
	if err := d.CheckServeReadiness(); err != nil {
		t.Fatalf("bootstrap 後應可 serve: %v", err)
	}

	// 二次 bootstrap 必須失敗（單次性）。
	if _, _, err := d.BootstrapAdmin(BootstrapParams{Username: "again", Email: "b@example.com"}); err == nil {
		t.Fatal("二次 bootstrap 應失敗")
	}
}

func TestServeReadinessRejectsContaminatedSeed(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// 模擬「被新版 binary 開過、未經 bootstrap」的種子：有 admin、有
	// user_id=0 筆記、但沒有 notes_bootstrap 標記。
	now := nowStamp()
	if _, err := d.SQL().Exec(`INSERT INTO users(username, email, password_hash, role, status, created_at, updated_at)
		VALUES('admin', 'a@example.com', '', 'admin', 'active', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveAgentNote(AgentNote{Kind: "機制", Text: "種子污染"}); err != nil {
		t.Fatal(err)
	}
	if err := d.CheckServeReadiness(); err == nil {
		t.Fatal("未認領的 user_id=0 筆記應拒絕 serve")
	}
}

func TestServeReadinessAllowsClaimedSharedNotes(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if _, _, err := d.BootstrapAdmin(BootstrapParams{Username: "admin", Email: "a@example.com"}); err != nil {
		t.Fatal(err)
	}
	// bootstrap 後寫入的 user_id=0 筆記即合法的共用知識層。
	if _, err := d.SaveAgentNote(AgentNote{Kind: "機制", Text: "共用筆記"}); err != nil {
		t.Fatal(err)
	}
	if err := d.CheckServeReadiness(); err != nil {
		t.Fatalf("合法共用筆記不應影響 readiness: %v", err)
	}
}
