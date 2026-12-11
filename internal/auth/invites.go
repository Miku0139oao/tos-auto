// 邀請碼、恢復碼與帳號刪除。
package auth

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// RecoveryCodeCount 是每次生成的恢復碼數量（design-spec §4.4）。
const RecoveryCodeCount = 8

// codeLength 是邀請碼與恢復碼的長度（Crockford Base32，12 字元 ≈ 60 bit）。
const codeLength = 12

// CreateInvite 產生邀請碼（明碼僅此一次回傳）。maxUses：0＝無上限；ttl≤0＝不過期。
func (m *Manager) CreateInvite(createdBy int64, maxUses int, ttl time.Duration, note string) (raw string, err error) {
	if maxUses < 0 {
		maxUses = 0
	}
	code, err := randomCrockford(codeLength)
	if err != nil {
		return "", err
	}
	var expires any
	if ttl > 0 {
		expires = time.Now().UTC().Add(ttl).Format(time.RFC3339)
	}
	_, err = m.d.SQL().Exec(`INSERT INTO invite_codes(code_hash, created_by, max_uses, expires_at, note, created_at)
		VALUES(?, ?, ?, ?, ?, ?)`,
		hashSecret(code), createdBy, maxUses, expires, strings.TrimSpace(note), stamp())
	if err != nil {
		return "", err
	}
	return code, nil
}

// ConsumeInvite 消耗邀請碼（獨立交易）。
func (m *Manager) ConsumeInvite(raw string, userID int64) error {
	return m.d.Tx(func(tx *sql.Tx) error {
		return ConsumeInviteTx(tx, raw, userID)
	})
}

// ConsumeInviteTx 在既有交易中原子消耗邀請碼：檢查使用次數與到期時間，
// 成功時 uses+1 並記錄 last_user。註冊流程必須在「建立使用者」的同一交易呼叫。
func ConsumeInviteTx(tx *sql.Tx, raw string, userID int64) error {
	code := normalizeCode(raw)
	if code == "" {
		return ErrInvalidInvite
	}
	res, err := tx.Exec(`UPDATE invite_codes SET uses = uses + 1, last_user = ?
		WHERE code_hash = ? AND (max_uses = 0 OR uses < max_uses)
		AND (expires_at IS NULL OR expires_at > ?)`,
		userID, hashSecret(code), stamp())
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return ErrInvalidInvite
	}
	return nil
}

// GenerateRecoveryCodes 重新產生使用者的 8 組恢復碼（舊碼全部作廢）。
// 回傳明碼，僅此一次可見。
// GenerateRecoveryCodes 重新產生 8 組一次性恢復碼（舊碼全部作廢）。
func (m *Manager) GenerateRecoveryCodes(userID int64) ([]string, error) {
	var codes []string
	err := m.d.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
			return err
		}
		now := stamp()
		for i := 0; i < RecoveryCodeCount; i++ {
			c, err := randomCrockford(codeLength)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO recovery_codes(user_id, code_hash, created_at) VALUES(?, ?, ?)`,
				userID, hashSecret(c), now); err != nil {
				return err
			}
			codes = append(codes, c)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// RecoveryRemaining 回傳尚未使用的恢復碼數量。
func (m *Manager) RecoveryRemaining(userID int64) (int, error) {
	var n int
	err := m.d.SQL().QueryRow(`SELECT COUNT(*) FROM recovery_codes
		WHERE user_id = ? AND used_at IS NULL`, userID).Scan(&n)
	return n, err
}

// ResetPasswordWithRecovery 以「使用者名稱或 email＋恢復碼」重設密碼。
// 同一交易內：標記恢復碼已用、更新密碼、撤銷全部 session 與 token（design-spec §4.4）。
func (m *Manager) ResetPasswordWithRecovery(login, code, newPassword string) error {
	if err := ValidatePassword(newPassword); err != nil {
		return err
	}
	u, err := m.FindUserByLogin(login)
	if err != nil {
		return err
	}
	// 停用帳號不得以恢復碼重設密碼（否則等同繞過停用）。
	if u.Status != "active" {
		return ErrUserDisabled
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	codeHash := hashSecret(normalizeCode(code))
	return m.d.Tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE recovery_codes SET used_at = ?
			WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`, stamp(), u.ID, codeHash)
		if err != nil {
			return err
		}
		if rows, _ := res.RowsAffected(); rows == 0 {
			return ErrInvalidRecoveryCode
		}
		if err := updatePasswordTx(tx, u.ID, hash); err != nil {
			return err
		}
		return invalidateCredentialsTx(tx, u.ID)
	})
}

// AdminResetPassword 由管理員重設密碼；同樣撤銷全部 session 與 token。
func (m *Manager) AdminResetPassword(userID int64, newPassword string) error {
	if err := ValidatePassword(newPassword); err != nil {
		return err
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	return m.d.Tx(func(tx *sql.Tx) error {
		if err := updatePasswordTx(tx, userID, hash); err != nil {
			return err
		}
		return invalidateCredentialsTx(tx, userID)
	})
}

// SetPassword 由已登入使用者設定或變更密碼（不強制撤銷 API token）。
func (m *Manager) SetPassword(userID int64, newPassword string) error {
	if err := ValidatePassword(newPassword); err != nil {
		return err
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	return m.d.Tx(func(tx *sql.Tx) error {
		return updatePasswordTx(tx, userID, hash)
	})
}

func updatePasswordTx(tx *sql.Tx, userID int64, hash string) error {
	res, err := tx.Exec(`UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, hash, stamp(), userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAccount 硬刪除帳號與其全部資料（design-spec §13）：
// sessions／api_tokens／passkeys／user_logs／recovery_codes／usage_daily／
// agent_notes（僅該使用者的列）／notifications 與使用者本身；
// chat_feedback 依 §6.8 匿名化（user_id=0，保留聚合價值）。
// 共用知識層（user_id=0）絕不會被觸及。
func (m *Manager) DeleteAccount(userID int64) error {
	if userID <= 0 {
		return fmt.Errorf("auth: 無效的 user id %d", userID)
	}
	return m.d.Tx(func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM sessions WHERE user_id = ?`,
			`DELETE FROM api_tokens WHERE user_id = ?`,
			`DELETE FROM passkeys WHERE user_id = ?`,
			`DELETE FROM user_logs WHERE user_id = ?`,
			`DELETE FROM recovery_codes WHERE user_id = ?`,
			`DELETE FROM usage_daily WHERE user_id = ?`,
			`DELETE FROM agent_notes WHERE user_id = ?`,
			`DELETE FROM notifications WHERE user_id = ?`,
			`UPDATE chat_feedback SET user_id = 0 WHERE user_id = ?`,
		} {
			if _, err := tx.Exec(q, userID); err != nil {
				return err
			}
		}
		res, err := tx.Exec(`DELETE FROM users WHERE id = ?`, userID)
		if err != nil {
			return err
		}
		if rows, _ := res.RowsAffected(); rows == 0 {
			return ErrNotFound
		}
		return nil
	})
}
