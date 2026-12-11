package db

import (
	"testing"
	"time"
)

func insertTestUser(t *testing.T, d *DB, id int64, name string) {
	t.Helper()
	now := nowStamp()
	if _, err := d.SQL().Exec(`INSERT INTO users(id, username, email, password_hash, role, status, created_at, updated_at)
		VALUES(?, ?, ?, '', 'member', 'active', ?, ?)`, id, name, name+"@example.com", now, now); err != nil {
		t.Fatalf("insert user %d: %v", id, err)
	}
}

// user_logs：寫入已刪除使用者會被 EXISTS 守衛擋下（不留孤兒）；查詢與修剪遵守 30 天保留期。
func TestUserLogsOrphanGuardAndRetention(t *testing.T) {
	d := testDB(t)
	insertTestUser(t, d, 7, "u7")

	oldTS := time.Now().UTC().AddDate(0, 0, -40).Format(time.RFC3339)
	if err := d.AddUserLog(UserLog{UserID: 7, TS: oldTS, Kind: "auth", Action: "login", IP: "203.0.113.9", Status: "ok"}); err != nil {
		t.Fatalf("AddUserLog(old): %v", err)
	}
	if err := d.AddUserLog(UserLog{UserID: 7, Kind: "mcp", Action: "find_card", Detail: "query=妲己", Status: "ok"}); err != nil {
		t.Fatalf("AddUserLog(new): %v", err)
	}
	// 已不存在（或從未存在）的使用者：不得留下含 IP/UA 的孤兒列。
	if err := d.AddUserLog(UserLog{UserID: 999, Kind: "mcp", Action: "ghost", IP: "198.51.100.7", Status: "ok"}); err != nil {
		t.Fatalf("AddUserLog(orphan): %v", err)
	}

	logs, err := d.ListUserLogs(7, "", 100)
	if err != nil {
		t.Fatalf("ListUserLogs: %v", err)
	}
	if len(logs) != 1 || logs[0].Action != "find_card" {
		t.Fatalf("只應回傳 30 天內的一筆，得到 %+v", logs)
	}
	all, err := d.ListUserLogs(0, "", 100)
	if err != nil {
		t.Fatalf("ListUserLogs(all): %v", err)
	}
	for _, l := range all {
		if l.UserID == 999 {
			t.Fatalf("孤兒日誌不應寫入：%+v", l)
		}
	}

	var oldCount int
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM user_logs WHERE user_id = 7 AND ts = ?`, oldTS).Scan(&oldCount); err != nil {
		t.Fatal(err)
	}
	if oldCount != 1 {
		t.Fatalf("40 天前的列應先存在於表中（由修剪 job 負責），得到 %d", oldCount)
	}
	if err := d.PruneUsageBefore(time.Now().UTC().AddDate(0, 0, -30).Format("2006-01-02")); err != nil {
		t.Fatalf("PruneUsageBefore: %v", err)
	}
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM user_logs WHERE user_id = 7 AND ts = ?`, oldTS).Scan(&oldCount); err != nil {
		t.Fatal(err)
	}
	if oldCount != 0 {
		t.Fatalf("修剪後 40 天前的列應被刪除，剩 %d", oldCount)
	}
}

// AdminUserSummaries 的 ActiveTokens 必須與 /account 一致：排除已撤銷與已過期的 token。
func TestAdminSummariesActiveTokenCount(t *testing.T) {
	d := testDB(t)
	insertTestUser(t, d, 3, "u3")
	now := time.Now().UTC()
	rows := []struct {
		hash    string
		expires any
		revoked any
	}{
		{"h-expired", now.Add(-time.Hour).Format(time.RFC3339), nil},
		{"h-valid", now.Add(24 * time.Hour).Format(time.RFC3339), nil},
		{"h-forever", nil, nil},
		{"h-revoked", now.Add(24 * time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)},
	}
	for _, r := range rows {
		if _, err := d.SQL().Exec(`INSERT INTO api_tokens(user_id, name, token_hash, prefix, created_at, expires_at, revoked_at)
			VALUES(3, 'test', ?, 'tos_test', ?, ?, ?)`, r.hash, now.Format(time.RFC3339), r.expires, r.revoked); err != nil {
			t.Fatalf("insert token %s: %v", r.hash, err)
		}
	}
	sums, err := d.AdminUserSummaries("2026-01-01")
	if err != nil {
		t.Fatalf("AdminUserSummaries: %v", err)
	}
	for _, s := range sums {
		if s.ID == 3 {
			if s.ActiveTokens != 2 {
				t.Fatalf("有效 token 應為 2（未過期＋永久），得到 %d", s.ActiveTokens)
			}
			return
		}
	}
	t.Fatal("找不到 user 3 的摘要")
}

// ListUsageDaily 的 sinceDay 必須真正限制在近 N 個日曆日內（不得列出更早的稀疏紀錄）。
func TestListUsageDailyWindow(t *testing.T) {
	d := testDB(t)
	insertTestUser(t, d, 5, "u5")
	for _, day := range []string{"2026-12-11", "2026-12-05", "2026-11-01"} {
		if err := d.BumpUsageDaily(5, day); err != nil {
			t.Fatalf("BumpUsageDaily(%s): %v", day, err)
		}
	}
	rows, err := d.ListUsageDaily(5, "2026-11-29", 14)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Day != "2026-12-11" || rows[1].Day != "2026-12-05" {
		t.Fatalf("視窗內應只有 12-11 與 12-05 兩筆，得到 %+v", rows)
	}
}
