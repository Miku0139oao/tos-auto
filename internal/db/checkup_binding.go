package db

import "database/sql"

// CheckupBinding 是帳號中心健檢綁定：token 只以 AES-GCM 密文保存（token_enc），
// 明文 token 不落庫、不進日誌、不出現在任何 UI。
type CheckupBinding struct {
	UserID     int64
	UID        int64
	TokenEnc   []byte
	TokenState string // ok | expired
	LastError  string
	BoundAt    string
	LastSyncAt string
}

// GetCheckupBinding 取得使用者的綁定；未綁定回傳 sql.ErrNoRows。
func (d *DB) GetCheckupBinding(userID int64) (*CheckupBinding, error) {
	if userID <= 0 {
		return nil, sql.ErrNoRows
	}
	var b CheckupBinding
	err := d.sql.QueryRow(`SELECT user_id, uid, token_enc, token_state, last_error, bound_at, COALESCE(last_sync_at, '')
		FROM checkup_bindings WHERE user_id = ?`, userID).
		Scan(&b.UserID, &b.UID, &b.TokenEnc, &b.TokenState, &b.LastError, &b.BoundAt, &b.LastSyncAt)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// CheckupBindingUID 回傳使用者綁定的健檢 UID；未綁定回 (0, false)。
func (d *DB) CheckupBindingUID(userID int64) (int64, bool) {
	var uid int64
	err := d.sql.QueryRow(`SELECT uid FROM checkup_bindings WHERE user_id = ?`, userID).Scan(&uid)
	return uid, err == nil && uid > 0
}

// SaveCheckupBinding 建立或覆寫使用者的綁定（重新綁定即修改 UID 與 token）。
func (d *DB) SaveCheckupBinding(userID, uid int64, tokenEnc []byte, boundAt, lastSyncAt string) error {
	_, err := d.sql.Exec(`INSERT INTO checkup_bindings(user_id, uid, token_enc, token_state, last_error, bound_at, last_sync_at)
		VALUES(?, ?, ?, 'ok', '', ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET
			uid = excluded.uid,
			token_enc = excluded.token_enc,
			token_state = 'ok',
			last_error = '',
			bound_at = excluded.bound_at,
			last_sync_at = excluded.last_sync_at`,
		userID, uid, tokenEnc, boundAt, lastSyncAt)
	return err
}

// MarkCheckupSyncOK 記錄一次成功同步（可同時更新換發後的 token 密文）。
func (d *DB) MarkCheckupSyncOK(userID int64, tokenEnc []byte, lastSyncAt string) error {
	if len(tokenEnc) == 0 {
		_, err := d.sql.Exec(`UPDATE checkup_bindings SET token_state = 'ok', last_error = '', last_sync_at = ?
			WHERE user_id = ?`, lastSyncAt, userID)
		return err
	}
	_, err := d.sql.Exec(`UPDATE checkup_bindings SET token_enc = ?, token_state = 'ok', last_error = '',
		last_sync_at = ? WHERE user_id = ?`, tokenEnc, lastSyncAt, userID)
	return err
}

// MarkCheckupExpired 標記 token 已失效（保留快照與綁定資料）。
func (d *DB) MarkCheckupExpired(userID int64, lastError string) error {
	_, err := d.sql.Exec(`UPDATE checkup_bindings SET token_state = 'expired', last_error = ?
		WHERE user_id = ?`, clampRunes(lastError, 180), userID)
	return err
}

// DeleteCheckupBinding 刪除綁定並回傳原 UID（呼叫端可據此決定是否清除背包快照）。
func (d *DB) DeleteCheckupBinding(userID int64) (int64, error) {
	var uid int64
	err := d.sql.QueryRow(`SELECT uid FROM checkup_bindings WHERE user_id = ?`, userID).Scan(&uid)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if _, err := d.sql.Exec(`DELETE FROM checkup_bindings WHERE user_id = ?`, userID); err != nil {
		return 0, err
	}
	return uid, nil
}

// DeleteCheckupBindingsForUser 刪除帳號時連帶移除綁定；回傳原 UID（未綁定為 0）。
func (d *DB) DeleteCheckupBindingsForUser(userID int64) (int64, error) {
	return d.DeleteCheckupBinding(userID)
}

// CountCheckupBindingsForUID 計算還有幾個帳號綁定同一 UID。
func (d *DB) CountCheckupBindingsForUID(uid int64) (int, error) {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM checkup_bindings WHERE uid = ?`, uid).Scan(&n)
	return n, err
}

// DeleteCheckupSnapshot 刪除某 UID 的背包快照（最後一個綁定移除時呼叫）。
func (d *DB) DeleteCheckupSnapshot(uid int64) error {
	if _, err := d.sql.Exec(`DELETE FROM checkup_cards WHERE uid = ?`, uid); err != nil {
		return err
	}
	_, err := d.sql.Exec(`DELETE FROM checkup_players WHERE uid = ?`, uid)
	return err
}
