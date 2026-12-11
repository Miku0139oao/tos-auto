package db

import (
	"database/sql"
	"strings"
	"time"
	"unicode/utf8"
)

// 每日用量統計與使用者活動日誌：
//   - usage_daily／usage_ip_daily：per-user 與 per-IP 的 MCP 呼叫配額（IP 只存 HMAC 雜湊）。
//   - user_logs：帳號安全事件、Passkey／Token 管理與 MCP 工具呼叫日誌（含 client IP 與 UA）。

// UsageDailyRow 表示單日 MCP 呼叫計數。
type UsageDailyRow struct {
	Day   string `json:"day"`
	Calls int64  `json:"calls"`
}

// UserLog 表示一筆使用者活動或 MCP 呼叫紀錄。
type UserLog struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username,omitempty"`
	TS        string `json:"ts"`
	Kind      string `json:"kind"` // mcp | auth | passkey | token | account | admin
	Action    string `json:"action"`
	Detail    string `json:"detail,omitempty"`
	IP        string `json:"ip,omitempty"`
	UserAgent string `json:"user_agent,omitempty"`
	Status    string `json:"status"` // ok | err | denied
	LatencyMS int64  `json:"latency_ms,omitempty"`
	TokenID   int64  `json:"token_id,omitempty"` // v19：0＝session／短效／匿名
}

// AdminUserSummary 供管理員總覽每位使用者的配額、資產與最後來源 IP。
type AdminUserSummary struct {
	ID            int64
	Username      string
	Email         string
	Role          string
	Status        string
	CreatedAt     string
	DiscordLinked bool
	TodayCalls    int64
	NoteCount     int64
	ActiveTokens  int
	PasskeyCount  int
	LastActivity  string
	LastIP        string
	CheckupBound  bool
	CheckupSync   string
}

func isBusyErr(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "sqlite_busy") || strings.Contains(s, "database is locked")
}

func execWithBusyRetry(d *DB, query string, args ...any) error {
	var err error
	for i := 0; i < 6; i++ {
		if _, err = d.sql.Exec(query, args...); err == nil || !isBusyErr(err) {
			return err
		}
		time.Sleep(time.Duration(25*(i+1)) * time.Millisecond)
	}
	return err
}

func clampRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if s == "" || max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	if max > 1 {
		return string(runes[:max-1]) + "…"
	}
	return string(runes[:max])
}

// BumpUsageDaily 累加某使用者當日 MCP 呼叫次數。
func (d *DB) BumpUsageDaily(userID int64, day string) error {
	return execWithBusyRetry(d, `INSERT INTO usage_daily(user_id, day, mcp_calls) VALUES(?, ?, 1)
		ON CONFLICT(user_id, day) DO UPDATE SET mcp_calls = mcp_calls + 1`, userID, day)
}

// BumpUsageIPDaily 累加某 IP 雜湊當日 MCP 呼叫次數。
func (d *DB) BumpUsageIPDaily(ipHash, day string) error {
	return execWithBusyRetry(d, `INSERT INTO usage_ip_daily(ip_hash, day, calls) VALUES(?, ?, 1)
		ON CONFLICT(ip_hash, day) DO UPDATE SET calls = calls + 1`, ipHash, day)
}

// UsageDailyCount 讀取某使用者當日累計（無資料回 0）。
func (d *DB) UsageDailyCount(userID int64, day string) (int64, error) {
	var n int64
	err := d.sql.QueryRow(`SELECT mcp_calls FROM usage_daily WHERE user_id = ? AND day = ?`, userID, day).Scan(&n)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return 0, err
	}
	return n, nil
}

// ListUsageDaily 列出使用者自 sinceDay（含）起、最多 limit 筆的每日 MCP 呼叫量
// （最新日期在前）。sinceDay 為 SGT 日期字串（YYYY-MM-DD）；空字串代表不設下限。
func (d *DB) ListUsageDaily(userID int64, sinceDay string, limit int) ([]UsageDailyRow, error) {
	if limit <= 0 || limit > 90 {
		limit = 14
	}
	q := `SELECT day, mcp_calls FROM usage_daily WHERE user_id = ?`
	args := []any{userID}
	if sinceDay != "" {
		q += ` AND day >= ?`
		args = append(args, sinceDay)
	}
	q += ` ORDER BY day DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UsageDailyRow
	for rows.Next() {
		var r UsageDailyRow
		if err := rows.Scan(&r.Day, &r.Calls); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UsageIPCount 讀取某 IP 雜湊當日累計（無資料回 0）。
func (d *DB) UsageIPCount(ipHash, day string) (int64, error) {
	var n int64
	err := d.sql.QueryRow(`SELECT calls FROM usage_ip_daily WHERE ip_hash = ? AND day = ?`, ipHash, day).Scan(&n)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return 0, err
	}
	return n, nil
}

// AddUserLog 寫入一筆使用紀錄（自動截短長字串與重試 SQLITE_BUSY）。
func (d *DB) AddUserLog(e UserLog) error {
	if e.UserID <= 0 {
		return nil
	}
	ts := strings.TrimSpace(e.TS)
	if ts == "" {
		ts = time.Now().UTC().Format(time.RFC3339)
	}
	status := e.Status
	if status != "ok" && status != "err" && status != "denied" {
		status = "ok"
	}
	if e.LatencyMS < 0 {
		e.LatencyMS = 0
	}
	return execWithBusyRetry(d,
		`INSERT INTO user_logs(user_id, ts, kind, action, detail, ip, user_agent, status, latency_ms, token_id)
		 SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
		 WHERE EXISTS(SELECT 1 FROM users WHERE id = ?)`,
		e.UserID, ts, clampRunes(e.Kind, 24), clampRunes(e.Action, 64),
		clampRunes(e.Detail, 180), clampRunes(e.IP, 64), clampRunes(e.UserAgent, 120),
		status, e.LatencyMS, e.TokenID, e.UserID)
}

// ListUserLogs 查詢使用紀錄；userID==0 表示全部使用者（管理員視角），kind 可篩選分類。
func (d *DB) ListUserLogs(userID int64, kind string, limit int) ([]UserLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var conds []string
	var args []any
	// 保留期 30 天：即使修剪 job 尚未執行，查詢也不回傳更舊的紀錄（/account/logs 的承諾）。
	conds = append(conds, "l.ts >= ?")
	args = append(args, time.Now().UTC().AddDate(0, 0, -30).Format(time.RFC3339))
	if userID > 0 {
		conds = append(conds, "l.user_id = ?")
		args = append(args, userID)
	}
	kind = strings.TrimSpace(kind)
	if kind != "" && kind != "all" {
		conds = append(conds, "l.kind = ?")
		args = append(args, kind)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, limit)
	q := `SELECT l.id, l.user_id, COALESCE(u.username, ''), l.ts, l.kind, l.action, l.detail, l.ip, l.user_agent, l.status, l.latency_ms
	      FROM user_logs l LEFT JOIN users u ON u.id = l.user_id ` + where + ` ORDER BY l.id DESC LIMIT ?`
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserLog
	for rows.Next() {
		var r UserLog
		if err := rows.Scan(&r.ID, &r.UserID, &r.Username, &r.TS, &r.Kind, &r.Action, &r.Detail, &r.IP, &r.UserAgent, &r.Status, &r.LatencyMS); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ActionCount 是某類日誌中 action 的次數統計。
type ActionCount struct {
	Action string `json:"action"`
	Count  int64  `json:"count"`
}

// UserHasMCPCalls 回報使用者是否曾有過 kind=mcp 的呼叫紀錄（onboarding 用）。
func (d *DB) UserHasMCPCalls(userID int64) (bool, error) {
	if userID <= 0 {
		return false, nil
	}
	var n int
	err := d.sql.QueryRow(`SELECT EXISTS(SELECT 1 FROM user_logs WHERE user_id = ? AND kind = 'mcp')`, userID).Scan(&n)
	return n == 1, err
}

// MCPStat 是某段時間內 MCP 呼叫的彙總（總數、成功數、平均延遲）。
type MCPStat struct {
	Total int64
	OK    int64
	AvgMS int64
}

// MCPStatsFor 統計使用者自 since（RFC3339）以來 kind=mcp 的呼叫表現。
func (d *DB) MCPStatsFor(userID int64, since string) (MCPStat, error) {
	var st MCPStat
	if userID <= 0 {
		return st, nil
	}
	err := d.sql.QueryRow(`SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN status = 'ok' THEN 1 ELSE 0 END), 0),
		COALESCE(CAST(AVG(latency_ms) AS INTEGER), 0)
		FROM user_logs WHERE user_id = ? AND kind = 'mcp' AND ts >= ?`, userID, since).
		Scan(&st.Total, &st.OK, &st.AvgMS)
	return st, err
}

// TopUserActions 統計使用者自 since（RFC3339）以來某類日誌的 action 次數（多→少）。
func (d *DB) TopUserActions(userID int64, kind, since string, limit int) ([]ActionCount, error) {
	if userID <= 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 8
	}
	rows, err := d.sql.Query(`SELECT action, COUNT(*) AS n FROM user_logs
		WHERE user_id = ? AND kind = ? AND ts >= ?
		GROUP BY action ORDER BY n DESC, action LIMIT ?`, userID, kind, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ActionCount
	for rows.Next() {
		var a ActionCount
		if err := rows.Scan(&a.Action, &a.Count); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AdminUserSummaries 查詢全部使用者的當日呼叫量、筆記數、憑證數與最近活動／IP。
func (d *DB) AdminUserSummaries(day string) ([]AdminUserSummary, error) {
	rows, err := d.sql.Query(`
		SELECT
			u.id, u.username, u.email, u.role, u.status, u.created_at,
			COALESCE(u.discord_id, '') != '',
			COALESCE((SELECT ud.mcp_calls FROM usage_daily ud WHERE ud.user_id = u.id AND ud.day = ?), 0),
			(SELECT COUNT(*) FROM agent_notes n WHERE n.user_id = u.id),
			(SELECT COUNT(*) FROM api_tokens t WHERE t.user_id = u.id AND t.revoked_at IS NULL
			   AND (t.expires_at IS NULL OR t.expires_at = '' OR t.expires_at > ?)),
			(SELECT COUNT(*) FROM passkeys p WHERE p.user_id = u.id),
			COALESCE((SELECT l.ts FROM user_logs l WHERE l.user_id = u.id ORDER BY l.id DESC LIMIT 1), ''),
			COALESCE((SELECT l.ip FROM user_logs l WHERE l.user_id = u.id AND l.ip != '' ORDER BY l.id DESC LIMIT 1),
			         COALESCE((SELECT s.ip FROM sessions s WHERE s.user_id = u.id AND s.ip != '' ORDER BY s.created_at DESC LIMIT 1), '')),
			EXISTS(SELECT 1 FROM checkup_bindings cb WHERE cb.user_id = u.id),
			COALESCE((SELECT cb.last_sync_at FROM checkup_bindings cb WHERE cb.user_id = u.id), '')
		FROM users u
		ORDER BY u.id`, day, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AdminUserSummary
	for rows.Next() {
		var r AdminUserSummary
		if err := rows.Scan(&r.ID, &r.Username, &r.Email, &r.Role, &r.Status, &r.CreatedAt,
			&r.DiscordLinked, &r.TodayCalls, &r.NoteCount, &r.ActiveTokens, &r.PasskeyCount,
			&r.LastActivity, &r.LastIP, &r.CheckupBound, &r.CheckupSync); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PruneUserLogsBefore 清除早於指定 RFC3339 時間戳的使用者日誌。
func (d *DB) PruneUserLogsBefore(cutoffTS string) error {
	return execWithBusyRetry(d, `DELETE FROM user_logs WHERE ts < ?`, cutoffTS)
}

// PruneUsageBefore 清除早於指定日期（YYYY-MM-DD）的每日用量與超過 30 天之日誌。
func (d *DB) PruneUsageBefore(day string) error {
	if err := execWithBusyRetry(d, `DELETE FROM usage_daily WHERE day < ?`, day); err != nil {
		return err
	}
	if err := execWithBusyRetry(d, `DELETE FROM usage_ip_daily WHERE day < ?`, day); err != nil {
		return err
	}
	return execWithBusyRetry(d, `DELETE FROM user_logs WHERE ts < ?`, day+"T00:00:00Z")
}
