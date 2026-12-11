// Bootstrap 與 serve 啟動 guard（schema v11 多租戶）。
//
// 背景：v10 的 agent_notes 沒有租戶欄位，舊庫的所有筆記在 ALTER 後都會是
// user_id=0——而 v11 語義中 user_id=0 是「共用知識層（全體可讀）」。若未經
// 認領就直接對外服務，私有筆記會變成公開資料。因此：
//
//  1. 上線初始化只能透過 BootstrapAdmin 的單一交易完成（建立第一位管理員、
//     把既有筆記全數認領給該管理員、寫入 notes_bootstrap 標記）。
//  2. serve 啟動時呼叫 CheckServeReadiness：沒有使用者、或存在 user_id=0
//     筆記卻沒有 notes_bootstrap 標記（典型：被新版 binary 開過、欄位已補
//     但未經 bootstrap 的舊種子）→ 拒絕啟動。
//
// 本地單機模式（stdio MCP／CLI）不套用上述 guard；user_id=0 即唯一使用者。
package db

import (
	"database/sql"
	"fmt"
	"strings"
)

// notesBootstrapKey 是「既有筆記已認領」的 meta 鍵；值為 claimed:<admin user id>。
const notesBootstrapKey = "notes_bootstrap"

// metaTx 在交易中讀取 meta；不存在時 ok=false。
func metaTx(tx *sql.Tx, key string) (string, bool, error) {
	var v string
	err := tx.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// BootstrapParams 描述第一位管理員的建立參數。
// PasswordHash 為 argon2id 編碼字串，由呼叫端（auth）產生；db 套件不依賴雜湊實作。
type BootstrapParams struct {
	Username     string
	Email        string
	PasswordHash string
}

// BootstrapAdmin 執行一次性上線初始化（單一交易）：
// 建立第一位管理員（role=admin）→ 把既有 user_id=0 筆記全數認領給該管理員 →
// 寫入 meta notes_bootstrap=claimed:<id>。
// 資料庫已有任何使用者或已存在標記時回傳錯誤（bootstrap 僅能執行一次）。
func (d *DB) BootstrapAdmin(p BootstrapParams) (adminID, claimed int64, err error) {
	username := strings.TrimSpace(p.Username)
	email := strings.TrimSpace(p.Email)
	if username == "" || email == "" {
		return 0, 0, fmt.Errorf("bootstrap 需要 username 與 email")
	}
	err = d.Tx(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
			return fmt.Errorf("檢查 users: %w", err)
		}
		if n > 0 {
			return fmt.Errorf("資料庫已有使用者（%d 位），bootstrap 僅能執行一次；新增帳號請用 admin user create", n)
		}
		if _, ok, err := metaTx(tx, notesBootstrapKey); err != nil {
			return err
		} else if ok {
			return fmt.Errorf("notes_bootstrap 標記已存在，bootstrap 僅能執行一次")
		}

		now := nowStamp()
		res, err := tx.Exec(`INSERT INTO users(username, email, password_hash, role, status, created_at, updated_at)
			VALUES(?, ?, ?, 'admin', 'active', ?, ?)`,
			username, email, p.PasswordHash, now, now)
		if err != nil {
			return fmt.Errorf("建立管理員: %w", err)
		}
		adminID, err = res.LastInsertId()
		if err != nil {
			return fmt.Errorf("取得管理員 id: %w", err)
		}

		claimed, err = claimLegacyNotesTx(tx, adminID)
		return err
	})
	if err != nil {
		return 0, 0, err
	}
	return adminID, claimed, nil
}

// claimLegacyNotesTx 把全部 user_id=0 的既有筆記認領給 adminID 並寫入標記。
// 必須與管理員建立同處一個交易（由 BootstrapAdmin 呼叫）。
func claimLegacyNotesTx(tx *sql.Tx, adminID int64) (int64, error) {
	res, err := tx.Exec(`UPDATE agent_notes SET user_id = ? WHERE user_id = 0`, adminID)
	if err != nil {
		return 0, fmt.Errorf("認領既有筆記: %w", err)
	}
	claimed, _ := res.RowsAffected()
	if _, err := tx.Exec(`INSERT INTO meta(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		notesBootstrapKey, fmt.Sprintf("claimed:%d", adminID)); err != nil {
		return 0, fmt.Errorf("寫入 notes_bootstrap 標記: %w", err)
	}
	return claimed, nil
}

// CheckServeReadiness 驗證資料庫可對外服務（serve 啟動時呼叫）。
//   - 必須已有使用者（bootstrap 完成），且至少一位啟用中的 admin；
//   - 若存在 user_id=0 筆記，必須已有 notes_bootstrap 標記——否則視為
//     「未認領的舊種子」（私有筆記可能落入共用層），拒絕啟動。
func (d *DB) CheckServeReadiness() error {
	var users int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		return fmt.Errorf("檢查使用者: %w", err)
	}
	if users == 0 {
		return fmt.Errorf("尚未完成 bootstrap（沒有任何使用者）；請先執行 tos-tool admin bootstrap")
	}
	var admins int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin' AND status = 'active'`).Scan(&admins); err != nil {
		return fmt.Errorf("檢查管理員: %w", err)
	}
	if admins == 0 {
		return fmt.Errorf("沒有啟用中的管理員帳號，拒絕啟動")
	}
	if _, ok, err := d.GetMeta(notesBootstrapKey); err != nil {
		return fmt.Errorf("讀取 notes_bootstrap: %w", err)
	} else if !ok {
		var legacy int
		if err := d.sql.QueryRow(`SELECT COUNT(*) FROM agent_notes WHERE user_id = 0`).Scan(&legacy); err != nil {
			return fmt.Errorf("檢查未認領筆記: %w", err)
		}
		if legacy > 0 {
			return fmt.Errorf("偵測到 %d 則 user_id=0 筆記且無 notes_bootstrap 標記——可能是被新版 binary 開過、未經 bootstrap 的舊種子；拒絕啟動。請改用純淨 v10 種子重新部署並執行 bootstrap", legacy)
		}
	}
	return nil
}
