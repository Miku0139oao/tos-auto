package auth

import (
	"crypto/subtle"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// MaxPasskeysPerUser 限制單一帳號最多綁定的 Passkey 數量。
const MaxPasskeysPerUser = 20

// ErrTooManyPasskeys 表示帳號綁定的 Passkey 已達上限。
var ErrTooManyPasskeys = errors.New("auth: Passkey 數量已達上限")

var webAuthnHandlePrefix = [8]byte{'t', 'o', 's', '-', 'u', 'v', '1', 0}

// PasskeyInfo 是給帳號中心／匯出用的公開 Passkey 中繼資料（不含公鑰以外的私密狀態）。
type PasskeyInfo struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Transport  string `json:"transport,omitempty"`
	CreatedAt  string `json:"created_at"`
	LastUsedAt string `json:"last_used_at,omitempty"`
}

// WebAuthnUser 實作 go-webauthn 的 webauthn.User 介面。
type WebAuthnUser struct {
	User        User
	Credentials []webauthn.Credential
}

// WebAuthnID 回傳 16 位元組不透明 user handle。
func (u WebAuthnUser) WebAuthnID() []byte {
	return EncodeWebAuthnUserID(u.User.ID)
}

// WebAuthnName 回傳使用者名稱。
func (u WebAuthnUser) WebAuthnName() string {
	if s := strings.TrimSpace(u.User.Username); s != "" {
		return s
	}
	return fmt.Sprintf("user-%d", u.User.ID)
}

// WebAuthnDisplayName 回傳顯示名稱。
func (u WebAuthnUser) WebAuthnDisplayName() string {
	return u.WebAuthnName()
}

// WebAuthnCredentials 回傳此帳號全部已登記憑證。
func (u WebAuthnUser) WebAuthnCredentials() []webauthn.Credential {
	return u.Credentials
}

// EncodeWebAuthnUserID 產生穩定的 16 位元組不透明 WebAuthn user handle。
func EncodeWebAuthnUserID(userID int64) []byte {
	var buf [16]byte
	copy(buf[:8], webAuthnHandlePrefix[:])
	binary.BigEndian.PutUint64(buf[8:], uint64(userID))
	return buf[:]
}

// DecodeWebAuthnUserID 解析 EncodeWebAuthnUserID 產生的 handle。
func DecodeWebAuthnUserID(b []byte) (int64, bool) {
	if len(b) != 16 || subtle.ConstantTimeCompare(b[:8], webAuthnHandlePrefix[:]) != 1 {
		return 0, false
	}
	v := binary.BigEndian.Uint64(b[8:])
	if v == 0 || v > 1<<62 {
		return 0, false
	}
	return int64(v), true
}

func sanitizePasskeyName(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return "Passkey"
	}
	if utf8.RuneCountInString(s) > 64 {
		runes := []rune(s)
		return strings.TrimSpace(string(runes[:64]))
	}
	return s
}

func joinTransports(ts []protocol.AuthenticatorTransport) string {
	if len(ts) == 0 {
		return ""
	}
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		if s := strings.TrimSpace(string(t)); s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, ",")
}

func splitTransports(raw string) []protocol.AuthenticatorTransport {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]protocol.AuthenticatorTransport, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, protocol.AuthenticatorTransport(p))
		}
	}
	return out
}

func encodeCredentialFields(cred *webauthn.Credential) (flagsJSON, authJSON, credJSON string, err error) {
	fb, err := json.Marshal(cred.Flags)
	if err != nil {
		return "", "", "", fmt.Errorf("編碼 passkey flags 失敗: %w", err)
	}
	ab, err := json.Marshal(cred.Authenticator)
	if err != nil {
		return "", "", "", fmt.Errorf("編碼 passkey authenticator 失敗: %w", err)
	}
	cb, err := json.Marshal(cred)
	if err != nil {
		return "", "", "", fmt.Errorf("編碼 passkey 憑證失敗: %w", err)
	}
	return string(fb), string(ab), string(cb), nil
}

func decodeCredentialRow(credID, pubKey []byte, attType, transports, flagsJSON, authJSON, credJSON string) (webauthn.Credential, error) {
	if s := strings.TrimSpace(credJSON); s != "" && s != "{}" {
		var c webauthn.Credential
		if err := json.Unmarshal([]byte(s), &c); err == nil && len(c.ID) > 0 {
			if len(c.PublicKey) == 0 && len(pubKey) > 0 {
				c.PublicKey = pubKey
			}
			return c, nil
		}
	}
	c := webauthn.Credential{
		ID:              credID,
		PublicKey:       pubKey,
		AttestationType: attType,
		Transport:       splitTransports(transports),
	}
	if s := strings.TrimSpace(flagsJSON); s != "" && s != "{}" {
		if err := json.Unmarshal([]byte(s), &c.Flags); err != nil {
			return webauthn.Credential{}, fmt.Errorf("解析 passkey flags 失敗: %w", err)
		}
	}
	if s := strings.TrimSpace(authJSON); s != "" && s != "{}" {
		if err := json.Unmarshal([]byte(s), &c.Authenticator); err != nil {
			return webauthn.Credential{}, fmt.Errorf("解析 passkey authenticator 失敗: %w", err)
		}
	}
	return c, nil
}

// AddPasskey 新增一筆 Passkey 憑證給指定帳號。
func (m *Manager) AddPasskey(userID int64, name string, cred *webauthn.Credential) (int64, error) {
	if userID <= 0 || cred == nil || len(cred.ID) == 0 || len(cred.PublicKey) == 0 {
		return 0, fmt.Errorf("auth: 無效的 passkey 參數")
	}
	flagsJSON, authJSON, credJSON, err := encodeCredentialFields(cred)
	if err != nil {
		return 0, err
	}
	cleanName := sanitizePasskeyName(name)
	transport := joinTransports(cred.Transport)
	now := stamp()

	var insertedID int64
	err = m.d.Tx(func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM passkeys WHERE user_id = ?`, userID).Scan(&count); err != nil {
			return err
		}
		if count >= MaxPasskeysPerUser {
			return ErrTooManyPasskeys
		}
		res, err := tx.Exec(`INSERT INTO passkeys(
			user_id, name, credential_id, public_key, attestation_type, transport,
			flags_json, authenticator_json, credential_json, created_at, last_used_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '')`,
			userID, cleanName, cred.ID, cred.PublicKey, cred.AttestationType, transport,
			flagsJSON, authJSON, credJSON, now)
		if err != nil {
			return fmt.Errorf("auth: 寫入 passkey 失敗: %w", err)
		}
		insertedID, err = res.LastInsertId()
		return err
	})
	return insertedID, err
}

// ListPasskeys 列出使用者的所有 Passkey 中繼資料（最新在前）。
func (m *Manager) ListPasskeys(userID int64) ([]PasskeyInfo, error) {
	rows, err := m.d.SQL().Query(
		`SELECT id, name, transport, created_at, last_used_at FROM passkeys WHERE user_id = ? ORDER BY id DESC`,
		userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PasskeyInfo
	for rows.Next() {
		var p PasskeyInfo
		if err := rows.Scan(&p.ID, &p.Name, &p.Transport, &p.CreatedAt, &p.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// LoadWebAuthnUser 載入使用者及其全部已登記的 WebAuthn 憑證。
func (m *Manager) LoadWebAuthnUser(u User) (WebAuthnUser, error) {
	rows, err := m.d.SQL().Query(
		`SELECT credential_id, public_key, attestation_type, transport, flags_json, authenticator_json, credential_json
		 FROM passkeys WHERE user_id = ? ORDER BY id`, u.ID)
	if err != nil {
		return WebAuthnUser{}, err
	}
	defer rows.Close()

	var creds []webauthn.Credential
	for rows.Next() {
		var credID, pubKey []byte
		var attType, transport, flagsJSON, authJSON, credJSON string
		if err := rows.Scan(&credID, &pubKey, &attType, &transport, &flagsJSON, &authJSON, &credJSON); err != nil {
			return WebAuthnUser{}, err
		}
		c, err := decodeCredentialRow(credID, pubKey, attType, transport, flagsJSON, authJSON, credJSON)
		if err != nil {
			return WebAuthnUser{}, err
		}
		creds = append(creds, c)
	}
	if err := rows.Err(); err != nil {
		return WebAuthnUser{}, err
	}
	return WebAuthnUser{User: u, Credentials: creds}, nil
}

// FindUserByPasskey 依 credential_id（及可選 userHandle）反查啟用中的帳號與憑證，供 Discoverable Passkey 登入使用。
func (m *Manager) FindUserByPasskey(rawID, userHandle []byte) (webauthn.User, error) {
	if len(rawID) == 0 {
		return nil, ErrNotFound
	}
	var userID int64
	err := m.d.SQL().QueryRow(`SELECT user_id FROM passkeys WHERE credential_id = ?`, rawID).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u, err := m.FindUserByID(userID)
	if err != nil {
		return nil, err
	}
	if u.Status != "active" {
		return nil, ErrUserDisabled
	}
	if len(userHandle) > 0 && subtle.ConstantTimeCompare(userHandle, EncodeWebAuthnUserID(u.ID)) != 1 {
		return nil, ErrNotFound
	}
	wu, err := m.LoadWebAuthnUser(u)
	if err != nil {
		return nil, err
	}
	return wu, nil
}

// UpdatePasskeyCredential 在 Passkey 登入完成後回寫最新 flags／authenticator 計數器與 last_used_at。
func (m *Manager) UpdatePasskeyCredential(userID int64, cred *webauthn.Credential) error {
	if userID <= 0 || cred == nil || len(cred.ID) == 0 {
		return fmt.Errorf("auth: 無效的 passkey 更新參數")
	}
	flagsJSON, authJSON, credJSON, err := encodeCredentialFields(cred)
	if err != nil {
		return err
	}
	res, err := m.d.SQL().Exec(
		`UPDATE passkeys SET flags_json = ?, authenticator_json = ?, credential_json = ?, last_used_at = ?
		 WHERE user_id = ? AND credential_id = ?`,
		flagsJSON, authJSON, credJSON, stamp(), userID, cred.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeletePasskey 刪除使用者名下的一筆 Passkey。
func (m *Manager) DeletePasskey(userID, passkeyID int64) error {
	res, err := m.d.SQL().Exec(`DELETE FROM passkeys WHERE id = ? AND user_id = ?`, passkeyID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
