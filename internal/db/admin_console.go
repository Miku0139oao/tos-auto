// Admin Console（schema v19，設計規範 §3／§4／§6.1）的查詢與寫入。
//
// 隱私底線（§2）：任何 admin 查詢都不回傳 agent_notes 的 title/body（本庫為 kind/key/text），
// 只回筆記數量；checkup 只回 UID／暱稱／張數與同步狀態，不回 token 密文。
// 稽核查詢另立 ListUserLogsFiltered；既有 ListUserLogs 行為不變（account.go 三處依賴）。
package db

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// 每日配額的合理上限（避免表單誤輸入天文數字；-1 另代表無限制）。
const maxDailyQuota = 1_000_000

// sgtZone 與 httpapi 的 SGT 日界一致（security_events.hour 以 SGT 逐小時聚合）。
var sgtZone = time.FixedZone("SGT", 8*3600)

// userLogWindowDays 是 user_logs 的保留期（同 PruneUsageBefore）；查詢一律夾在窗內。
const userLogWindowDays = 30

// ───────────────────────── 配額模型（§4） ─────────────────────────

// ResolveQuota 解析單一使用者的有效 MCP 每日配額：
// override=-1 → 無限制；override>0 → override；否則 plan 預設（pro/free）；
// 方案預設缺失（0）時回 0，呼叫端可 fallback 靜態設定。
func ResolveQuota(override int64, plan string, freeDefault, proDefault int64) int64 {
	switch {
	case override == -1:
		return -1
	case override > 0:
		return override
	case strings.EqualFold(strings.TrimSpace(plan), "pro"):
		return proDefault
	default:
		return freeDefault
	}
}

// metaInt 讀取整數 meta；缺鍵或非數字回 0（視同未設）。
func (d *DB) metaInt(key string) (int64, error) {
	v, ok, err := d.GetMeta(key)
	if err != nil || !ok {
		return 0, err
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return 0, nil
	}
	return n, nil
}

// PlanDefaults 回傳方案預設每日配額（meta plan.free.daily／plan.pro.daily）。
func (d *DB) PlanDefaults() (free, pro int64, err error) {
	if free, err = d.metaInt("plan.free.daily"); err != nil {
		return 0, 0, err
	}
	if pro, err = d.metaInt("plan.pro.daily"); err != nil {
		return 0, 0, err
	}
	return free, pro, nil
}

// SetPlanDefaults 更新方案預設每日配額（admin「方案預設配額」編輯卡）。
func (d *DB) SetPlanDefaults(free, pro int64) error {
	if free < 1 || free > maxDailyQuota || pro < 1 || pro > maxDailyQuota {
		return fmt.Errorf("db: 方案預設配額需介於 1–%d", maxDailyQuota)
	}
	return d.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO meta(key, value) VALUES('plan.free.daily', ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, strconv.FormatInt(free, 10)); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO meta(key, value) VALUES('plan.pro.daily', ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, strconv.FormatInt(pro, 10))
		return err
	})
}

// UserPlanAndChatQuota 回傳使用者的方案（""＝free、pro）與 chat 配額覆寫值
// （0＝交回 go-agent 預設、-1＝無限制、>0＝每日上限；§7.2）。
func (d *DB) UserPlanAndChatQuota(userID int64) (plan string, chatQuota int64, err error) {
	err = d.sql.QueryRow(`SELECT COALESCE(plan, ''), COALESCE(daily_quota_override, 0)
		FROM users WHERE id = ?`, userID).Scan(&plan, &chatQuota)
	return plan, chatQuota, err
}

// EffectiveQuota 解析使用者目前的 MCP 每日配額：三層 override → plan → meta 預設。
// 回 -1 表示無限制；回 0 表示 meta 也缺（呼叫端 fallback 靜態設定）。
func (d *DB) EffectiveQuota(userID int64) (int64, error) {
	plan, override, err := d.UserPlanAndChatQuota(userID)
	if err != nil {
		return 0, err
	}
	free, pro, err := d.PlanDefaults()
	if err != nil {
		return 0, err
	}
	return ResolveQuota(override, plan, free, pro), nil
}

// SetQuotaOverride 設定單一使用者的每日配額覆寫（-1＝無限制、0＝清除、>0＝上限）。
func (d *DB) SetQuotaOverride(userID, value int64) error {
	if value < -1 || value > maxDailyQuota {
		return fmt.Errorf("db: 配額覆寫需為 -1 或 0–%d", maxDailyQuota)
	}
	res, err := d.sql.Exec(`UPDATE users SET daily_quota_override = ?, updated_at = ? WHERE id = ?`,
		value, nowStamp(), userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetPlan 設定使用者方案（""／"free" → free、儲存空字串；"pro" → pro）。
func (d *DB) SetPlan(userID int64, plan string) error {
	normalized, err := normalizePlan(plan)
	if err != nil {
		return err
	}
	res, err := d.sql.Exec(`UPDATE users SET plan = ?, updated_at = ? WHERE id = ?`,
		normalized, nowStamp(), userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func normalizePlan(plan string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(plan)) {
	case "", "free":
		return "", nil
	case "pro":
		return "pro", nil
	default:
		return "", fmt.Errorf("db: 無效的方案 %q（free|pro）", plan)
	}
}

// SetAdminNote 寫入管理員備註（僅 admin 可見；截斷至 2000 字）。
func (d *DB) SetAdminNote(userID int64, note string) error {
	res, err := d.sql.Exec(`UPDATE users SET admin_note = ?, updated_at = ? WHERE id = ?`,
		clampRunes(note, 2000), nowStamp(), userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ───────────────────────── 用量歷史與重置（§5 詳情頁） ─────────────────────────

// AdminUsageHistory 回傳使用者近 days 天（含 today、SGT 日曆日）的每日 MCP 呼叫，
// 無呼叫日補零，最新日期在前；供 admin 詳情頁用量卡使用。查詢帶 day<=today 上界：
// 時鐘倒退可能留下「未來日期」的列，不能讓它們佔用名額擠掉視窗最舊一天。
func (d *DB) AdminUsageHistory(userID int64, today string, days int) ([]UsageDailyRow, error) {
	if days <= 0 || days > 90 {
		days = 14
	}
	end, err := time.Parse("2006-01-02", today)
	if err != nil {
		return nil, fmt.Errorf("db: 無效的日期 %q", today)
	}
	since := end.AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	rows, err := d.sql.Query(`SELECT day, mcp_calls FROM usage_daily
		WHERE user_id = ? AND day >= ? AND day <= ? ORDER BY day DESC LIMIT ?`,
		userID, since, today, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byDay := make(map[string]int64, days)
	for rows.Next() {
		var day string
		var calls int64
		if err := rows.Scan(&day, &calls); err != nil {
			return nil, err
		}
		byDay[day] = calls
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]UsageDailyRow, 0, days)
	for i := 0; i < days; i++ {
		day := end.AddDate(0, 0, -i).Format("2006-01-02")
		out = append(out, UsageDailyRow{Day: day, Calls: byDay[day]})
	}
	return out, nil
}

// ResetUsageToday 將使用者當日 MCP 用量歸零（admin 重置今日用量），回傳先前的
// 呼叫數。只清 usage_daily 當日列，不影響稽核日誌、配額設定與其他日期；
// 重置後才計數的請求自 1 重新累加。
func (d *DB) ResetUsageToday(userID int64, day string) (int64, error) {
	var was int64
	err := d.Tx(func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT mcp_calls FROM usage_daily WHERE user_id = ? AND day = ?`,
			userID, day).Scan(&was); err != nil && err != sql.ErrNoRows {
			return err
		}
		_, err := tx.Exec(`DELETE FROM usage_daily WHERE user_id = ? AND day = ?`, userID, day)
		return err
	})
	return was, err
}

// ───────────────────────── 使用者概況／詳情（§5、§6.2） ─────────────────────────

// AdminUserInfo 是 /admin/users 一列與 /admin/users/{id} 基本資料所需的欄位。
// 絕不含密碼雜湊、token 明碼或筆記內容。
type AdminUserInfo struct {
	ID             int64
	Username       string
	Email          string
	Role           string
	Status         string
	Plan           string // ""＝free | pro
	QuotaOverride  int64  // 0＝未設 | -1＝無限制 | >0＝上限
	EffectiveQuota int64  // 解析後的有效每日配額（-1＝無限制）
	CreatedAt      string
	DiscordLinked  bool
	TodayCalls     int64
	NoteCount      int64
	ActiveTokens   int
	PasskeyCount   int
	LastActivity   string
	LastIP         string
	CheckupBound   bool
	CheckupSync    string
	AdminNote      string
	DiscordAvatar  string // Discord 頭像 hash（v20；顯示經 /admin/users/{id}/avatar 代理）
}

const adminUserCols = `
	u.id, u.username, u.email, u.role, u.status,
	COALESCE(u.plan, ''), COALESCE(u.daily_quota_override, 0), u.created_at,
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
	COALESCE((SELECT cb.last_sync_at FROM checkup_bindings cb WHERE cb.user_id = u.id), ''),
	COALESCE(u.admin_note, ''),
	COALESCE(u.discord_avatar, '')`

func scanAdminUser(row interface{ Scan(...any) error }) (AdminUserInfo, error) {
	var u AdminUserInfo
	err := row.Scan(&u.ID, &u.Username, &u.Email, &u.Role, &u.Status,
		&u.Plan, &u.QuotaOverride, &u.CreatedAt, &u.DiscordLinked,
		&u.TodayCalls, &u.NoteCount, &u.ActiveTokens, &u.PasskeyCount,
		&u.LastActivity, &u.LastIP, &u.CheckupBound, &u.CheckupSync, &u.AdminNote,
		&u.DiscordAvatar)
	return u, err
}

// AdminListUsers 列出全部使用者的概況（今日用量、筆記數、token/passkey 數、
// 最近活動與來源 IP），並以三層模型解析有效配額。day 為 SGT 日期（YYYY-MM-DD）。
func (d *DB) AdminListUsers(day string) ([]AdminUserInfo, error) {
	free, pro, err := d.PlanDefaults()
	if err != nil {
		return nil, err
	}
	rows, err := d.sql.Query(`SELECT `+adminUserCols+`
		FROM users u ORDER BY u.id`, day, nowStamp())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AdminUserInfo
	for rows.Next() {
		u, err := scanAdminUser(rows)
		if err != nil {
			return nil, err
		}
		u.EffectiveQuota = ResolveQuota(u.QuotaOverride, u.Plan, free, pro)
		out = append(out, u)
	}
	return out, rows.Err()
}

// AdminTokenInfo 是管理員視角的 token 列（prefix＋last_ip；永不回雜湊或明碼）。
type AdminTokenInfo struct {
	ID         int64
	Name       string
	Prefix     string
	CreatedAt  string
	ExpiresAt  string
	LastUsedAt string
	LastIP     string
	RevokedAt  string
}

// AdminPasskeyInfo 是管理員視角的 passkey 列（不含公鑰／credential 明細）。
type AdminPasskeyInfo struct {
	ID         int64
	Name       string
	Transport  string
	CreatedAt  string
	LastUsedAt string
}

// AdminCheckupInfo 是使用者的健檢綁定狀態（UID／暱稱／張數；§6.2 允許範圍）。
type AdminCheckupInfo struct {
	UID        int64
	Nickname   string
	State      string // ok | expired
	BoundAt    string
	LastSyncAt string
	CardKinds  int64 // checkup_cards：去重後種類數
	Copies     int64 // checkup_card_copies：背包總張數
}

// AdminUserDetail 是 /admin/users/{id} 的完整資料（筆記只回數量，不含內容）。
type AdminUserDetail struct {
	Info     AdminUserInfo
	Tokens   []AdminTokenInfo
	Passkeys []AdminPasskeyInfo
	Checkup  *AdminCheckupInfo
	Logs     []UserLog
}

// AdminUserDetail 查詢單一使用者的詳情；day 為 SGT 日期（今日用量），
// 找不到使用者回 sql.ErrNoRows。
func (d *DB) AdminUserDetail(userID int64, day string) (*AdminUserDetail, error) {
	free, pro, err := d.PlanDefaults()
	if err != nil {
		return nil, err
	}
	row := d.sql.QueryRow(`SELECT `+adminUserCols+` FROM users u WHERE u.id = ?`,
		day, nowStamp(), userID)
	info, err := scanAdminUser(row)
	if err != nil {
		return nil, err
	}
	info.EffectiveQuota = ResolveQuota(info.QuotaOverride, info.Plan, free, pro)
	detail := &AdminUserDetail{Info: info}

	tokens, err := d.sql.Query(`SELECT id, name, prefix, created_at,
		COALESCE(expires_at, ''), COALESCE(last_used_at, ''), COALESCE(last_ip, ''), COALESCE(revoked_at, '')
		FROM api_tokens WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	for tokens.Next() {
		var t AdminTokenInfo
		if err := tokens.Scan(&t.ID, &t.Name, &t.Prefix, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.LastIP, &t.RevokedAt); err != nil {
			tokens.Close()
			return nil, err
		}
		detail.Tokens = append(detail.Tokens, t)
	}
	if err := tokens.Err(); err != nil {
		tokens.Close()
		return nil, err
	}
	tokens.Close()

	passkeys, err := d.sql.Query(`SELECT id, name, COALESCE(transport, ''), created_at, COALESCE(last_used_at, '')
		FROM passkeys WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	for passkeys.Next() {
		var p AdminPasskeyInfo
		if err := passkeys.Scan(&p.ID, &p.Name, &p.Transport, &p.CreatedAt, &p.LastUsedAt); err != nil {
			passkeys.Close()
			return nil, err
		}
		detail.Passkeys = append(detail.Passkeys, p)
	}
	if err := passkeys.Err(); err != nil {
		passkeys.Close()
		return nil, err
	}
	passkeys.Close()

	var ck AdminCheckupInfo
	err = d.sql.QueryRow(`SELECT cb.uid, cb.token_state, cb.bound_at, COALESCE(cb.last_sync_at, ''),
		COALESCE(cp.nickname, '')
		FROM checkup_bindings cb LEFT JOIN checkup_players cp ON cp.uid = cb.uid
		WHERE cb.user_id = ?`, userID).
		Scan(&ck.UID, &ck.State, &ck.BoundAt, &ck.LastSyncAt, &ck.Nickname)
	switch {
	case err == nil:
		_ = d.sql.QueryRow(`SELECT COUNT(*) FROM checkup_cards WHERE uid = ?`, ck.UID).Scan(&ck.CardKinds)
		_ = d.sql.QueryRow(`SELECT COUNT(*) FROM checkup_card_copies WHERE uid = ?`, ck.UID).Scan(&ck.Copies)
		detail.Checkup = &ck
	case err == sql.ErrNoRows:
		// 未綁定
	default:
		return nil, err
	}

	logs, err := d.ListUserLogs(userID, "", 100)
	if err != nil {
		return nil, err
	}
	detail.Logs = logs
	return detail, nil
}

// ───────────────────────── 稽核查詢（§6.1） ─────────────────────────

// clampLogWindow 將時間窗夾在保留期（30 天）內；from/to 為零值時給合理預設。
func clampLogWindow(from, to time.Time) (time.Time, time.Time) {
	now := time.Now().UTC()
	earliest := now.AddDate(0, 0, -userLogWindowDays)
	if to.IsZero() || to.After(now) {
		to = now
	}
	if from.IsZero() {
		from = earliest
	}
	if from.Before(earliest) {
		from = earliest
	}
	return from.UTC(), to.UTC()
}

// escapeLike 轉義 LIKE 的萬用字元（配合 ESCAPE '\'）。
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// userLogWhere 組出 admin 稽核的六維度條件（使用者／kind／action 前綴／status／IP／時間窗）。
func userLogWhere(userID int64, kind, actionPrefix, status, ip string, from, to time.Time) (string, []any) {
	conds := []string{"l.ts >= ?", "l.ts <= ?"}
	args := []any{from.Format(time.RFC3339), to.Format(time.RFC3339)}
	if userID > 0 {
		conds = append(conds, "l.user_id = ?")
		args = append(args, userID)
	}
	if kind = strings.TrimSpace(kind); kind != "" && kind != "all" {
		conds = append(conds, "l.kind = ?")
		args = append(args, kind)
	}
	if status = strings.TrimSpace(status); status == "ok" || status == "err" || status == "denied" {
		conds = append(conds, "l.status = ?")
		args = append(args, status)
	}
	if ip = strings.TrimSpace(ip); ip != "" {
		conds = append(conds, "l.ip = ?")
		args = append(args, ip)
	}
	if prefix := strings.TrimSpace(actionPrefix); prefix != "" {
		conds = append(conds, `l.action LIKE ? ESCAPE '\'`)
		args = append(args, escapeLike(prefix)+"%")
	}
	return "WHERE " + strings.Join(conds, " AND "), args
}

const userLogSelect = `SELECT l.id, l.user_id, COALESCE(u.username, ''), l.ts, l.kind, l.action,
	l.detail, l.ip, l.user_agent, l.status, l.latency_ms, l.token_id
	FROM user_logs l LEFT JOIN users u ON u.id = l.user_id `

func scanFilteredUserLog(rows *sql.Rows) (UserLog, error) {
	var r UserLog
	err := rows.Scan(&r.ID, &r.UserID, &r.Username, &r.TS, &r.Kind, &r.Action,
		&r.Detail, &r.IP, &r.UserAgent, &r.Status, &r.LatencyMS, &r.TokenID)
	return r, err
}

// ListUserLogsFiltered 是 admin 稽核的六維度查詢：id DESC、cursor＝beforeID、
// limit 預設 100（上限 500）、查詢一律夾在 30 天保留窗內。
// 既有 ListUserLogs 不動（account.go 依賴其行為）。
func (d *DB) ListUserLogsFiltered(userID int64, kind, actionPrefix, status, ip string,
	from, to time.Time, beforeID, limit int64) ([]UserLog, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	from, to = clampLogWindow(from, to)
	where, args := userLogWhere(userID, kind, actionPrefix, status, ip, from, to)
	if beforeID > 0 {
		where += " AND l.id < ?"
		args = append(args, beforeID)
	}
	args = append(args, limit)
	rows, err := d.sql.Query(userLogSelect+where+` ORDER BY l.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserLog
	for rows.Next() {
		r, err := scanFilteredUserLog(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CountUserLogsFiltered 回傳同條件下的總列數（供 CSV 先算是否會被 10 萬列上限截斷）。
func (d *DB) CountUserLogsFiltered(userID int64, kind, actionPrefix, status, ip string,
	from, to time.Time) (int64, error) {
	from, to = clampLogWindow(from, to)
	where, args := userLogWhere(userID, kind, actionPrefix, status, ip, from, to)
	var n int64
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM user_logs l `+where, args...).Scan(&n)
	return n, err
}

// StreamUserLogsFiltered 以 Rows() 串流同條件的日誌（CSV 匯出用，預設上限 10 萬列）。
// maxRows<=0 時採 100000；回傳已輸出列數與是否被上限截斷。
func (d *DB) StreamUserLogsFiltered(userID int64, kind, actionPrefix, status, ip string,
	from, to time.Time, maxRows int, fn func(UserLog) error) (count int, truncated bool, err error) {
	if maxRows <= 0 || maxRows > 100000 {
		maxRows = 100000
	}
	from, to = clampLogWindow(from, to)
	where, args := userLogWhere(userID, kind, actionPrefix, status, ip, from, to)
	args = append(args, maxRows+1)
	rows, err := d.sql.Query(userLogSelect+where+` ORDER BY l.id DESC LIMIT ?`, args...)
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	for rows.Next() {
		if count >= maxRows {
			truncated = true
			break
		}
		r, err := scanFilteredUserLog(rows)
		if err != nil {
			return count, false, err
		}
		if err := fn(r); err != nil {
			return count, false, err
		}
		count++
	}
	return count, truncated, rows.Err()
}

// ───────────────────────── 站內通知（§6.9；P1 只提供表與基本函式） ─────────────────────────

// Notification 是一則站內通知（帳號中心鈴鐺；觸發器於 P2/P3）。
type Notification struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Kind      string `json:"kind"` // quota | recovery | account | announcement
	Title     string `json:"title"`
	Body      string `json:"body,omitempty"`
	Link      string `json:"link,omitempty"`
	CreatedAt string `json:"created_at"`
	ReadAt    string `json:"read_at,omitempty"`
}

// AddNotification 建立一則通知。
func (d *DB) AddNotification(userID int64, kind, title, body, link string) error {
	if userID <= 0 {
		return fmt.Errorf("db: 無效的 user id %d", userID)
	}
	kind = strings.TrimSpace(kind)
	title = strings.TrimSpace(title)
	if kind == "" || title == "" {
		return fmt.Errorf("db: 通知需要 kind 與 title")
	}
	_, err := d.sql.Exec(`INSERT INTO notifications(user_id, kind, title, body, link, created_at)
		VALUES(?, ?, ?, ?, ?, ?)`,
		userID, clampRunes(kind, 24), clampRunes(title, 120), clampRunes(body, 2000),
		clampRunes(link, 200), nowStamp())
	return err
}

// ListNotifications 列出使用者的通知（最新在前）；unreadOnly 只回未讀。
func (d *DB) ListNotifications(userID int64, unreadOnly bool, limit int) ([]Notification, error) {
	if userID <= 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id, user_id, kind, title, body, link, created_at, COALESCE(read_at, '')
		FROM notifications WHERE user_id = ?`
	if unreadOnly {
		q += ` AND read_at IS NULL`
	}
	q += ` ORDER BY id DESC LIMIT ?`
	rows, err := d.sql.Query(q, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Notification
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.UserID, &n.Kind, &n.Title, &n.Body, &n.Link, &n.CreatedAt, &n.ReadAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// MarkNotificationRead 標記一則通知已讀（冪等；已讀或不存在皆不報錯）。
func (d *DB) MarkNotificationRead(userID, id int64) error {
	if userID <= 0 || id <= 0 {
		return nil
	}
	_, err := d.sql.Exec(`UPDATE notifications SET read_at = ?
		WHERE id = ? AND user_id = ? AND read_at IS NULL`, nowStamp(), id, userID)
	return err
}

// CountUnreadNotifications 回傳未讀通知數（帳號中心鈴鐺 badge；P3 接線）。
func (d *DB) CountUnreadNotifications(userID int64) (int64, error) {
	if userID <= 0 {
		return 0, nil
	}
	var n int64
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id = ? AND read_at IS NULL`, userID).Scan(&n)
	return n, err
}

// ───────────────────────── 總覽（§5 /admin/overview；P1 基本計數） ─────────────────────────

// AdminIPCount 是 Top IP 的一列。
type AdminIPCount struct {
	IP    string
	Count int64
}

// AdminOverview 是管理總覽的基本計數（趨勢圖與 5 分鐘快取屬 P2）。
type AdminOverview struct {
	TotalUsers    int64
	ActiveUsers   int64
	DisabledUsers int64
	AdminUsers    int64
	ActiveTokens  int64
	TodayCalls    int64 // SGT 當日 usage_daily 合計
	Calls24h      int64 // kind=mcp、近 24h
	Errors24h     int64
	Denied24h     int64
	ErrorRatePct  int
	TopTools      []ActionCount
	TopIPs        []AdminIPCount
}

// AdminOverviewStats 計算 /admin/overview 的基本計數與近 24h Top 工具／IP。
func (d *DB) AdminOverviewStats(day string) (*AdminOverview, error) {
	o := &AdminOverview{}
	err := d.sql.QueryRow(`SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN status = 'active' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status = 'disabled' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN role = 'admin' THEN 1 ELSE 0 END), 0)
		FROM users`).Scan(&o.TotalUsers, &o.ActiveUsers, &o.DisabledUsers, &o.AdminUsers)
	if err != nil {
		return nil, err
	}
	now := nowStamp()
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM api_tokens
		WHERE revoked_at IS NULL AND (expires_at IS NULL OR expires_at = '' OR expires_at > ?)`,
		now).Scan(&o.ActiveTokens); err != nil {
		return nil, err
	}
	if err := d.sql.QueryRow(`SELECT COALESCE(SUM(mcp_calls), 0) FROM usage_daily WHERE day = ?`,
		day).Scan(&o.TodayCalls); err != nil {
		return nil, err
	}
	since := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	if err := d.sql.QueryRow(`SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN status = 'err' THEN 1 ELSE 0 END), 0)
		FROM user_logs WHERE kind = 'mcp' AND ts >= ?`, since).
		Scan(&o.Calls24h, &o.Errors24h); err != nil {
		return nil, err
	}
	// 限流拒絕（429）依設計不逐筆進 user_logs（§9），來源為 security_events 的
	// ratelimit_denied 逐小時聚合（P2 alert middleware 寫入；P1 尚無寫入者＝0）。
	hourSince := time.Now().In(sgtZone).Add(-24 * time.Hour).Format("2006-01-02T15")
	if err := d.sql.QueryRow(`SELECT COALESCE(SUM(count), 0) FROM security_events
		WHERE kind = 'ratelimit_denied' AND hour >= ?`, hourSince).Scan(&o.Denied24h); err != nil {
		return nil, err
	}
	// 拒絕的請求不進 user_logs，因此分母併入 Denied24h＝實際嘗試量（calls+denied）。
	if attempts := o.Calls24h + o.Denied24h; attempts > 0 {
		o.ErrorRatePct = int((o.Errors24h + o.Denied24h) * 100 / attempts)
	}
	if o.TopTools, err = d.topActionsSince("mcp", since, 10); err != nil {
		return nil, err
	}
	rows, err := d.sql.Query(`SELECT ip, COUNT(*) AS n FROM user_logs
		WHERE kind = 'mcp' AND ip != '' AND ts >= ?
		GROUP BY ip ORDER BY n DESC, ip LIMIT 10`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r AdminIPCount
		if err := rows.Scan(&r.IP, &r.Count); err != nil {
			return nil, err
		}
		o.TopIPs = append(o.TopIPs, r)
	}
	return o, rows.Err()
}

func (d *DB) topActionsSince(kind, since string, limit int) ([]ActionCount, error) {
	rows, err := d.sql.Query(`SELECT action, COUNT(*) AS n FROM user_logs
		WHERE kind = ? AND ts >= ?
		GROUP BY action ORDER BY n DESC, action LIMIT ?`, kind, since, limit)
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
