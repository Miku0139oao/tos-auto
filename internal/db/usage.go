package db

import "database/sql"

// 每日用量統計（usage_daily／usage_ip_daily）：per-user 與 per-IP 的 MCP 呼叫配額。
// IP 只存 HMAC 雜湊，不存明文；day 為 Asia/Singapore 的 YYYY-MM-DD。

// BumpUsageDaily 累加某使用者當日 MCP 呼叫次數。
func (d *DB) BumpUsageDaily(userID int64, day string) error {
	_, err := d.sql.Exec(`INSERT INTO usage_daily(user_id, day, mcp_calls) VALUES(?, ?, 1)
		ON CONFLICT(user_id, day) DO UPDATE SET mcp_calls = mcp_calls + 1`, userID, day)
	return err
}

// BumpUsageIPDaily 累加某 IP 雜湊當日 MCP 呼叫次數。
func (d *DB) BumpUsageIPDaily(ipHash, day string) error {
	_, err := d.sql.Exec(`INSERT INTO usage_ip_daily(ip_hash, day, calls) VALUES(?, ?, 1)
		ON CONFLICT(ip_hash, day) DO UPDATE SET calls = calls + 1`, ipHash, day)
	return err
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

// PruneUsageBefore 清除早於指定日期（YYYY-MM-DD）的每日用量列（cron 維護用）。
func (d *DB) PruneUsageBefore(day string) error {
	if _, err := d.sql.Exec(`DELETE FROM usage_daily WHERE day < ?`, day); err != nil {
		return err
	}
	_, err := d.sql.Exec(`DELETE FROM usage_ip_daily WHERE day < ?`, day)
	return err
}
