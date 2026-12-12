package db

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 配額解析（§4）：override → plan → meta 預設；-1＝無限制；預設缺鍵回 0（fallback）。
func TestResolveQuota(t *testing.T) {
	cases := []struct {
		name     string
		override int64
		plan     string
		free     int64
		pro      int64
		want     int64
	}{
		{"override -1 無限制", -1, "pro", 200, 3000, -1},
		{"override 正數優先於 plan", 55, "pro", 200, 3000, 55},
		{"plan pro 用 pro 預設", 0, "pro", 200, 3000, 3000},
		{"plan 空字串視同 free", 0, "", 200, 3000, 200},
		{"plan free 用 free 預設", 0, "free", 200, 3000, 200},
		{"plan 大小寫與空白容忍", 0, " PRO ", 200, 3000, 3000},
		{"meta 缺鍵回 0 供 fallback", 0, "free", 0, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ResolveQuota(c.override, c.plan, c.free, c.pro); got != c.want {
				t.Fatalf("ResolveQuota(%d,%q,%d,%d) = %d，want %d",
					c.override, c.plan, c.free, c.pro, got, c.want)
			}
		})
	}
}

// EffectiveQuota 以真實 DB 走完三層：預設種子、計劃、override、-1 與清除。
func TestEffectiveQuotaAndPlanDefaults(t *testing.T) {
	d := testDB(t)
	free, pro, err := d.PlanDefaults()
	if err != nil {
		t.Fatalf("PlanDefaults: %v", err)
	}
	if free != 200 || pro != 3000 {
		t.Fatalf("meta 種子 = %d/%d，want 200/3000", free, pro)
	}

	insertTestUser(t, d, 1, "free-user")
	if q, err := d.EffectiveQuota(1); err != nil || q != 200 {
		t.Fatalf("free 使用者 EffectiveQuota = %d（err=%v），want 200", q, err)
	}

	if err := d.SetPlan(1, "pro"); err != nil {
		t.Fatalf("SetPlan: %v", err)
	}
	if q, _ := d.EffectiveQuota(1); q != 3000 {
		t.Fatalf("pro 使用者 EffectiveQuota = %d，want 3000", q)
	}
	if err := d.SetPlan(1, "enterprise"); err == nil {
		t.Fatal("無效方案應報錯")
	}

	if err := d.SetQuotaOverride(1, 7); err != nil {
		t.Fatalf("SetQuotaOverride: %v", err)
	}
	if q, _ := d.EffectiveQuota(1); q != 7 {
		t.Fatalf("override=7 → %d", q)
	}
	if err := d.SetQuotaOverride(1, -1); err != nil {
		t.Fatalf("SetQuotaOverride(-1): %v", err)
	}
	if q, _ := d.EffectiveQuota(1); q != -1 {
		t.Fatalf("override=-1 → %d，want -1", q)
	}
	if err := d.SetQuotaOverride(1, 0); err != nil {
		t.Fatalf("清除 override: %v", err)
	}
	if q, _ := d.EffectiveQuota(1); q != 3000 {
		t.Fatalf("清除後應回 plan 值 3000，得 %d", q)
	}
	if err := d.SetQuotaOverride(1, -2); err == nil {
		t.Fatal("override=-2 應報錯")
	}

	// 方案預設可調；合法範圍 1–1,000,000。
	if err := d.SetPlanDefaults(150, 2500); err != nil {
		t.Fatalf("SetPlanDefaults: %v", err)
	}
	if free, pro, _ := d.PlanDefaults(); free != 150 || pro != 2500 {
		t.Fatalf("更新後預設 = %d/%d", free, pro)
	}
	if q, _ := d.EffectiveQuota(1); q != 2500 {
		t.Fatalf("pro 使用者套新預設 = %d，want 2500", q)
	}
	if err := d.SetPlanDefaults(0, 2500); err == nil {
		t.Fatal("free=0 應報錯")
	}
	// 重開 DB 不得被 schema 種子覆寫回 200（INSERT OR IGNORE）。
	path := d.Path()
	d.Close()
	d2, err := Open(path)
	if err != nil {
		t.Fatalf("重開: %v", err)
	}
	defer d2.Close()
	if free, _, _ := d2.PlanDefaults(); free != 150 {
		t.Fatalf("重開後 free 預設被覆寫為 %d，want 150", free)
	}
}

func seedFilterLogs(t *testing.T, d *DB) {
	t.Helper()
	insertTestUser(t, d, 11, "filter-user")
	insertTestUser(t, d, 12, "other-user")
	now := time.Now().UTC()
	seed := []struct {
		uid    int64
		age    time.Duration
		kind   string
		action string
		status string
		ip     string
	}{
		{11, 1 * time.Hour, "mcp", "tools/call:search", "ok", "198.51.100.7"},
		{11, 2 * time.Hour, "auth", "login:password", "err", "198.51.100.7"},
		{11, 3 * time.Hour, "token", "token:create", "ok", "203.0.113.9"},
		{12, 4 * time.Hour, "mcp", "tools/call:lookup", "denied", "192.0.2.55"},
		{11, 40 * 24 * time.Hour, "mcp", "out-of-window", "ok", "198.51.100.7"},
	}
	for _, s := range seed {
		if err := d.AddUserLog(UserLog{
			UserID: s.uid, TS: now.Add(-s.age).Format(time.RFC3339),
			Kind: s.kind, Action: s.action, Status: s.status, IP: s.ip,
		}); err != nil {
			t.Fatalf("AddUserLog(%s): %v", s.action, err)
		}
	}
}

// 六維度與 cursor 分頁；30 天窗；LIKE 前綴轉義。
func TestListUserLogsFilteredDimensions(t *testing.T) {
	d := testDB(t)
	seedFilterLogs(t, d)
	var zero time.Time

	// 全量（30 天窗）：4 筆；id DESC。
	all, err := d.ListUserLogsFiltered(0, "", "", "", "", zero, zero, 0, 100)
	if err != nil {
		t.Fatalf("全部: %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("30 天內應 4 筆，得 %d", len(all))
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].ID <= all[i].ID {
			t.Fatalf("排序應為 id DESC：%d → %d", all[i-1].ID, all[i].ID)
		}
	}

	check := func(name string, got []UserLog, wantActions ...string) {
		t.Helper()
		if len(got) != len(wantActions) {
			t.Fatalf("%s：得 %d 筆，want %d（%+v）", name, len(got), len(wantActions), got)
		}
		seen := map[string]bool{}
		for _, l := range got {
			seen[l.Action] = true
		}
		for _, a := range wantActions {
			if !seen[a] {
				t.Fatalf("%s：缺少 action %q（得 %v）", name, a, seen)
			}
		}
	}

	mcp, _ := d.ListUserLogsFiltered(0, "mcp", "", "", "", zero, zero, 0, 100)
	check("kind=mcp", mcp, "tools/call:search", "tools/call:lookup")

	byUser, _ := d.ListUserLogsFiltered(12, "", "", "", "", zero, zero, 0, 100)
	check("user=12", byUser, "tools/call:lookup")

	prefix, _ := d.ListUserLogsFiltered(11, "auth", "login:", "", "", zero, zero, 0, 100)
	check("action prefix login:", prefix, "login:password")

	errOnly, _ := d.ListUserLogsFiltered(0, "", "", "err", "", zero, zero, 0, 100)
	check("status=err", errOnly, "login:password")

	byIP, _ := d.ListUserLogsFiltered(0, "", "", "", "198.51.100.7", zero, zero, 0, 100)
	check("ip 精確", byIP, "tools/call:search", "login:password")

	now := time.Now().UTC()
	narrow, _ := d.ListUserLogsFiltered(0, "", "", "", "",
		now.Add(-150*time.Minute), now.Add(-90*time.Minute), 0, 100)
	check("時間窗", narrow, "login:password")

	// LIKE 萬用字元必須被轉義：前綴含 % 也不得變成全匹配。
	if err := d.AddUserLog(UserLog{UserID: 11, Kind: "account", Action: "100%_safe:x", Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	pct, _ := d.ListUserLogsFiltered(11, "account", "100%_", "", "", zero, zero, 0, 100)
	check("前綴轉義", pct, "100%_safe:x")
	literal, _ := d.ListUserLogsFiltered(11, "account", "100Z", "", "", zero, zero, 0, 100)
	if len(literal) != 0 {
		t.Fatalf("前綴 100Z 不應匹配任何列，得 %d", len(literal))
	}

	// cursor：limit=2 → 第一頁 2 筆，before=末筆 → 第二頁 2 筆且不重複。
	page1, _ := d.ListUserLogsFiltered(0, "", "", "", "", zero, zero, 0, 2)
	if len(page1) != 2 {
		t.Fatalf("第一頁 = %d 筆", len(page1))
	}
	page2, _ := d.ListUserLogsFiltered(0, "", "", "", "", zero, zero, page1[len(page1)-1].ID, 2)
	if len(page2) != 2 || page2[0].ID >= page1[len(page1)-1].ID {
		t.Fatalf("cursor 分頁錯誤：page2=%+v", page2)
	}
	// limit 上限 500、<=0 預設 100（不報錯）：先補到 500 筆以上再驗證夾取。
	tsNow := time.Now().UTC().Format(time.RFC3339)
	for i := 0; i < 600; i++ {
		if err := d.AddUserLog(UserLog{UserID: 11, TS: tsNow, Kind: "mcp", Action: fmt.Sprintf("bulk-%03d", i)}); err != nil {
			t.Fatalf("bulk seed %d: %v", i, err)
		}
	}
	if got, err := d.ListUserLogsFiltered(0, "", "", "", "", zero, zero, 0, 10000); err != nil || len(got) != 500 {
		t.Fatalf("limit 超界應夾到 500：got=%d（err=%v）", len(got), err)
	}
	if got, err := d.ListUserLogsFiltered(0, "", "", "", "", zero, zero, 0, 0); err != nil || len(got) != 100 {
		t.Fatalf("limit=0 應預設 100：got=%d（err=%v）", len(got), err)
	}
}

// 舊 ListUserLogs 行為不變（account.go 三處依賴）：30 天窗、kind 篩選、id DESC、limit 夾取。
func TestListUserLogsUnchanged(t *testing.T) {
	d := testDB(t)
	seedFilterLogs(t, d)

	logs, err := d.ListUserLogs(11, "", 100)
	if err != nil {
		t.Fatalf("ListUserLogs: %v", err)
	}
	if len(logs) != 3 { // 過期那筆被 30 天窗排除
		t.Fatalf("ListUserLogs = %d 筆，want 3", len(logs))
	}
	mcp, _ := d.ListUserLogs(11, "mcp", 100)
	if len(mcp) != 1 || mcp[0].Action != "tools/call:search" {
		t.Fatalf("kind 篩選行為改變：%+v", mcp)
	}
	if mcp[0].TokenID != 0 {
		t.Fatalf("舊查詢不應帶 token_id（得 %d）", mcp[0].TokenID)
	}
	limited, _ := d.ListUserLogs(0, "", 2)
	if len(limited) != 2 {
		t.Fatalf("limit=2 得 %d 筆", len(limited))
	}
}

// 串流 CSV：count 與上限截斷。
func TestCountAndStreamUserLogsFiltered(t *testing.T) {
	d := testDB(t)
	seedFilterLogs(t, d)
	var zero time.Time

	n, err := d.CountUserLogsFiltered(11, "", "", "", "", zero, zero)
	if err != nil || n != 3 {
		t.Fatalf("Count = %d（err=%v），want 3", n, err)
	}
	var seen []string
	count, truncated, err := d.StreamUserLogsFiltered(0, "", "", "", "", zero, zero, 3,
		func(l UserLog) error { seen = append(seen, l.Action); return nil })
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if count != 3 || !truncated || len(seen) != 3 {
		t.Fatalf("上限截斷 = count %d truncated %v seen %d", count, truncated, len(seen))
	}
	count, truncated, _ = d.StreamUserLogsFiltered(0, "", "", "", "", zero, zero, 10,
		func(l UserLog) error { return nil })
	if count != 4 || truncated {
		t.Fatalf("未達上限 = count %d truncated %v，want 4/false", count, truncated)
	}
}

// 使用者詳情：筆記只回數量、不回 title/body；token 帶 last_ip；checkup 只回 UID／暱稱／張數。
func TestAdminUserDetailPrivacy(t *testing.T) {
	d := testDB(t)
	insertTestUser(t, d, 21, "detail-user")
	const secret = "極機密筆記內容-不可外洩-7f3a"
	if _, err := d.SaveAgentNoteFor(21, AgentNote{Kind: "秘密分類", Key: "secret-key", Text: secret, Source: "secret-source"}); err != nil {
		t.Fatalf("SaveAgentNoteFor: %v", err)
	}
	now := nowStamp()
	if _, err := d.SQL().Exec(`INSERT INTO api_tokens(user_id, name, token_hash, prefix, created_at, last_ip)
		VALUES(21, 'cli', 'hash-21', 'tos_abc123…', ?, '203.0.113.77')`, now); err != nil {
		t.Fatalf("insert token: %v", err)
	}
	if err := d.SaveCheckupBinding(21, 998877, []byte("enc"), now, now); err != nil {
		t.Fatalf("SaveCheckupBinding: %v", err)
	}
	if err := d.SaveCheckupProfile(&CheckupPlayer{UID: 998877, Nickname: "神魔玩家", CardsUpdatedAt: now},
		[]CheckupCard{{CardID: 101}, {CardID: 102}},
		[]CheckupCardCopy{{Index: 1, CardID: 101}, {Index: 2, CardID: 101}, {Index: 3, CardID: 102}},
		"{}"); err != nil {
		t.Fatalf("SaveCheckupProfile: %v", err)
	}
	if err := d.AddUserLog(UserLog{UserID: 21, Kind: "auth", Action: "login:password", Status: "ok"}); err != nil {
		t.Fatal(err)
	}

	detail, err := d.AdminUserDetail(21, time.Now().In(sgtForTest()).Format("2006-01-02"))
	if err != nil {
		t.Fatalf("AdminUserDetail: %v", err)
	}
	if detail.Info.NoteCount != 1 {
		t.Fatalf("筆記數 = %d，want 1", detail.Info.NoteCount)
	}
	if len(detail.Tokens) != 1 || detail.Tokens[0].LastIP != "203.0.113.77" {
		t.Fatalf("token last_ip 未帶出：%+v", detail.Tokens)
	}
	if len(detail.Logs) != 1 {
		t.Fatalf("最近日誌 = %d，want 1", len(detail.Logs))
	}
	if detail.Checkup == nil || detail.Checkup.UID != 998877 || detail.Checkup.Nickname != "神魔玩家" ||
		detail.Checkup.CardKinds != 2 || detail.Checkup.Copies != 3 {
		t.Fatalf("checkup = %+v", detail.Checkup)
	}
	blob, _ := json.Marshal(detail)
	for _, banned := range []string{secret, "秘密分類", "secret-key", "secret-source", "enc"} {
		if strings.Contains(string(blob), banned) {
			t.Fatalf("詳情不得含筆記/密文內容 %q：%s", banned, blob)
		}
	}

	// 不存在的使用者。
	if _, err := d.AdminUserDetail(9999, "2026-12-12"); err == nil {
		t.Fatal("不存在的使用者應回錯誤")
	}
}

// 概況列表：plan／override／有效配額；總覽基本計數。
func TestAdminListUsersAndOverview(t *testing.T) {
	d := testDB(t)
	insertTestUser(t, d, 31, "pro-user")
	insertTestUser(t, d, 32, "free-user")
	if err := d.SetPlan(31, "pro"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetQuotaOverride(32, -1); err != nil {
		t.Fatal(err)
	}
	day := time.Now().In(sgtForTest()).Format("2006-01-02")
	if err := d.BumpUsageDaily(31, day); err != nil {
		t.Fatal(err)
	}
	if err := d.AddUserLog(UserLog{UserID: 31, Kind: "mcp", Action: "tool:a", Status: "ok", IP: "198.51.100.1", LatencyMS: 10}); err != nil {
		t.Fatal(err)
	}
	if err := d.AddUserLog(UserLog{UserID: 32, Kind: "mcp", Action: "tool:b", Status: "err", IP: "198.51.100.1", LatencyMS: 20}); err != nil {
		t.Fatal(err)
	}
	// token／筆記／LastIP 欄位來源（adminUserCols 子查詢）。
	if _, err := d.SQL().Exec(`INSERT INTO api_tokens(user_id, name, token_hash, prefix, created_at)
		VALUES(31, 'cli', 'hash-31', 'tos_h31…', ?)`, nowStamp()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveAgentNoteFor(31, AgentNote{Kind: "機制", Key: "k31", Text: "t31"}); err != nil {
		t.Fatal(err)
	}

	users, err := d.AdminListUsers(day)
	if err != nil {
		t.Fatalf("AdminListUsers: %v", err)
	}
	if len(users) != 2 {
		t.Fatalf("使用者數 = %d", len(users))
	}
	byID := map[int64]AdminUserInfo{}
	for _, u := range users {
		byID[u.ID] = u
	}
	if u := byID[31]; u.Plan != "pro" || u.EffectiveQuota != 3000 || u.TodayCalls != 1 {
		t.Fatalf("pro 使用者 = %+v", u)
	}
	if u := byID[31]; u.ActiveTokens != 1 || u.NoteCount != 1 || u.LastIP != "198.51.100.1" || u.CheckupBound {
		t.Fatalf("使用者欄位 = %+v", u)
	}
	if u := byID[32]; u.QuotaOverride != -1 || u.EffectiveQuota != -1 {
		t.Fatalf("override=-1 使用者 = %+v", u)
	}

	ov, err := d.AdminOverviewStats(day)
	if err != nil {
		t.Fatalf("AdminOverviewStats: %v", err)
	}
	if ov.TotalUsers != 2 || ov.ActiveUsers != 2 || ov.TodayCalls != 1 {
		t.Fatalf("總覽基本數 = %+v", ov)
	}
	if ov.Calls24h != 2 || ov.Errors24h != 1 {
		t.Fatalf("近 24h 呼叫/錯誤 = %+v", ov)
	}
	// 429 來源＝security_events 的 ratelimit_denied 聚合（P2 middleware 寫入）。
	hour := time.Now().In(sgtForTest()).Format("2006-01-02T15")
	if _, err := d.SQL().Exec(`INSERT INTO security_events(hour, kind, ip, count, first_ts, last_ts)
		VALUES(?, 'ratelimit_denied', '203.0.113.5', 7, ?, ?)`, hour, nowStamp(), nowStamp()); err != nil {
		t.Fatal(err)
	}
	ov, err = d.AdminOverviewStats(day)
	if err != nil {
		t.Fatalf("AdminOverviewStats(2): %v", err)
	}
	if ov.Denied24h != 7 {
		t.Fatalf("Denied24h = %d，want 7（security_events 聚合）", ov.Denied24h)
	}
	if ov.Calls24h != 2 || ov.Errors24h != 1 || ov.ErrorRatePct != 88 {
		t.Fatalf("24h 統計 = %+v", ov) // (1 err + 7 denied) / (2 calls + 7 denied)
	}
	if len(ov.TopTools) == 0 || ov.TopTools[0].Action != "tool:a" && ov.TopTools[0].Action != "tool:b" {
		t.Fatalf("TopTools = %+v", ov.TopTools)
	}
	foundIP := false
	for _, ip := range ov.TopIPs {
		if ip.IP == "198.51.100.1" && ip.Count == 2 {
			foundIP = true
		}
	}
	if !foundIP {
		t.Fatalf("TopIPs 缺少 198.51.100.1：%+v", ov.TopIPs)
	}
}

// 站內通知基本函式。
func TestNotificationsRoundTrip(t *testing.T) {
	d := testDB(t)
	insertTestUser(t, d, 41, "notify-user")
	if err := d.AddNotification(41, "account", "帳號已停用", "測試內容", "/account"); err != nil {
		t.Fatalf("AddNotification: %v", err)
	}
	if err := d.AddNotification(0, "account", "x", "", ""); err == nil {
		t.Fatal("user_id=0 應報錯")
	}
	list, err := d.ListNotifications(41, true, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("未讀列表 = %d（err=%v）", len(list), err)
	}
	if n, _ := d.CountUnreadNotifications(41); n != 1 {
		t.Fatalf("未讀數 = %d", n)
	}
	if err := d.MarkNotificationRead(41, list[0].ID); err != nil {
		t.Fatalf("MarkNotificationRead: %v", err)
	}
	// 冪等：再標一次不報錯；他人不可標（列不動、未讀數不變）。
	if err := d.MarkNotificationRead(41, list[0].ID); err != nil {
		t.Fatalf("重複標已讀: %v", err)
	}
	insertTestUser(t, d, 42, "notify-other")
	if err := d.AddNotification(41, "account", "第二則", "", ""); err != nil {
		t.Fatal(err)
	}
	unread, _ := d.ListNotifications(41, true, 10)
	if len(unread) != 1 {
		t.Fatalf("未讀列表 = %d", len(unread))
	}
	if err := d.MarkNotificationRead(42, unread[0].ID); err != nil {
		t.Fatalf("他人標已讀不應報錯（WHERE user_id 過濾）：%v", err)
	}
	if n, _ := d.CountUnreadNotifications(41); n != 1 {
		t.Fatalf("他人不可標：未讀數 = %d，want 1", n)
	}
	if err := d.MarkNotificationRead(41, unread[0].ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.CountUnreadNotifications(41); n != 0 {
		t.Fatalf("已讀後未讀數 = %d", n)
	}
	if unread, _ := d.ListNotifications(41, true, 10); len(unread) != 0 {
		t.Fatalf("已讀後 unreadOnly 應為空，得 %d", len(unread))
	}
}

// schema v19：第二次 Open 不報錯（columnMigrations 冪等）、新表／欄位／種子齊全。
func TestSchemaV19Idempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v19.db")
	d1, err := Open(path)
	if err != nil {
		t.Fatalf("第一次 Open: %v", err)
	}
	d1.Close()

	d2, err := Open(path)
	if err != nil {
		t.Fatalf("第二次 Open（columnMigrations 冪等）: %v", err)
	}
	defer d2.Close()

	var v string
	if err := d2.SQL().QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != "22" || v != strconv.Itoa(schemaVersion) {
		t.Fatalf("schema_version = %q，want 22", v)
	}
	for _, col := range []struct{ table, column string }{
		{"users", "plan"}, {"users", "daily_quota_override"}, {"users", "admin_note"},
		{"user_logs", "token_id"}, {"api_tokens", "last_ip"},
	} {
		has, err := d2.hasColumn(col.table, col.column)
		if err != nil || !has {
			t.Fatalf("缺少欄位 %s.%s（err=%v）", col.table, col.column, err)
		}
	}
	for _, table := range []string{
		"notifications", "security_events", "alert_rules", "alert_events",
		"ip_blocks", "audit_digests", "chat_feedback", "chat_questions",
	} {
		var n int
		if err := d2.SQL().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("缺少表 %s（n=%d err=%v）", table, n, err)
		}
	}
	for key, want := range map[string]string{
		"plan.free.daily": "200", "plan.pro.daily": "3000", "alert.enabled": "1",
	} {
		if got, ok, err := d2.GetMeta(key); err != nil || !ok || got != want {
			t.Fatalf("meta %s = %q（ok=%v err=%v），want %q", key, got, ok, err, want)
		}
	}

	// 第三次 Open：確認 columnMigrations 真的冪等（不因欄位已存在而失敗）。
	if err := d2.SetMeta("plan.free.daily", "321"); err != nil {
		t.Fatal(err)
	}
	d2.Close()
	d3, err := Open(path)
	if err != nil {
		t.Fatalf("第三次 Open: %v", err)
	}
	defer d3.Close()
	if v, _, _ := d3.GetMeta("plan.free.daily"); v != "321" {
		t.Fatalf("重開後 meta 被覆寫為 %q，want 321", v)
	}
}

// sgtForTest 與 httpapi 的 sgt 相同（UTC+8）；db 套件不引用 httpapi。
func sgtForTest() *time.Location { return time.FixedZone("SGT", 8*3600) }

// 用量歷史補零與今日重置（§5 詳情頁用量卡）。
func TestAdminUsageHistoryAndReset(t *testing.T) {
	d := testDB(t)
	insertTestUser(t, d, 7, "usage-user")
	today := "2026-12-12"
	for day, calls := range map[string]int{"2026-12-12": 5, "2026-12-10": 3, "2026-11-01": 9} {
		for i := 0; i < calls; i++ {
			if err := d.BumpUsageDaily(7, day); err != nil {
				t.Fatalf("BumpUsageDaily(%s): %v", day, err)
			}
		}
	}

	hist, err := d.AdminUsageHistory(7, today, 14)
	if err != nil {
		t.Fatalf("AdminUsageHistory: %v", err)
	}
	if len(hist) != 14 {
		t.Fatalf("history 長度 = %d，want 14", len(hist))
	}
	if hist[0].Day != "2026-12-12" || hist[0].Calls != 5 {
		t.Fatalf("hist[0] = %+v，want 2026-12-12 × 5", hist[0])
	}
	if hist[2].Day != "2026-12-10" || hist[2].Calls != 3 {
		t.Fatalf("hist[2] = %+v，want 2026-12-10 × 3", hist[2])
	}
	if hist[3].Calls != 0 {
		t.Fatalf("無呼叫日應補零，hist[3] = %+v", hist[3])
	}
	if hist[13].Day != "2026-11-29" {
		t.Fatalf("hist[13].Day = %q，want 2026-11-29", hist[13].Day)
	}
	for _, h := range hist {
		if h.Day == "2026-11-01" {
			t.Fatal("視窗外日期（2026-11-01）不應出現")
		}
	}
	if _, err := d.AdminUsageHistory(7, "not-a-day", 14); err == nil {
		t.Fatal("無效日期應回錯誤")
	}

	// 重置今日：回傳先前呼叫數、當日列刪除、其他日期保留。
	was, err := d.ResetUsageToday(7, today)
	if err != nil || was != 5 {
		t.Fatalf("ResetUsageToday = (%d, %v)，want (5, nil)", was, err)
	}
	if n, _ := d.UsageDailyCount(7, today); n != 0 {
		t.Fatalf("重置後今日 = %d，want 0", n)
	}
	if n, _ := d.UsageDailyCount(7, "2026-12-10"); n != 3 {
		t.Fatalf("其他日期被波及：%d，want 3", n)
	}
	// 重複重置（當日已無列）：was=0、不報錯。
	if was, err := d.ResetUsageToday(7, today); err != nil || was != 0 {
		t.Fatalf("重複重置 = (%d, %v)，want (0, nil)", was, err)
	}
}
