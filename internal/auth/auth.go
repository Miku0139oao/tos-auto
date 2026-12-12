// Package auth 提供多租戶 MCP 服務的認證與帳號領域邏輯：
// argon2id 密碼雜湊、tos_ API token、web session、邀請碼、恢復碼與使用者資料存取。
// 所有憑證明碼（token／session／邀請碼／恢復碼）只在建立當下回傳一次，資料庫僅存雜湊。
//
// email 在 v1 不驗證（不寄信）：不得作為登入依據，僅作找回錨點；Discord 自動
// email 比對登入僅適用「沒有密碼的帳號」（password_hash 為空＝由 Discord 建立且
// 尚未設備援密碼），以免未驗證 email 被用來接管帳密建立的帳號（design-spec §4.3）。
package auth

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// 憑證有效期預設值。
const (
	SessionTTL = 14 * 24 * time.Hour
	TokenTTL   = 90 * 24 * time.Hour
)

// 領域錯誤（供上層映射 HTTP 狀態碼）。
var (
	ErrInvalidToken        = errors.New("auth: 無效的 API token")
	ErrTokenExpired        = errors.New("auth: API token 已過期")
	ErrInvalidSession      = errors.New("auth: 無效或已過期的 session")
	ErrInvalidInvite       = errors.New("auth: 邀請碼無效、已用盡或過期")
	ErrInvalidRecoveryCode = errors.New("auth: 恢復碼無效或已使用")
	ErrUsernameTaken       = errors.New("auth: 使用者名稱已被使用")
	ErrEmailTaken          = errors.New("auth: email 已被使用")
	ErrUserDisabled        = errors.New("auth: 帳號已停用")
	ErrNotFound            = errors.New("auth: 找不到資料")
)

// User 是一個帳號。
type User struct {
	ID            int64  `json:"id"`
	Username      string `json:"username"`
	Email         string `json:"email"`
	PasswordHash  string `json:"-"`
	DiscordID     string `json:"discord_id,omitempty"`
	DiscordAvatar string `json:"discord_avatar,omitempty"`
	Role          string `json:"role"`
	Status        string `json:"status"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// TokenInfo 是 API token 的列表資訊（不含雜湊與明碼）。
type TokenInfo struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	CreatedAt  string `json:"created_at"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	LastUsedAt string `json:"last_used_at,omitempty"`
	RevokedAt  string `json:"revoked_at,omitempty"`
}

// Manager 是認證領域的入口，持有 db 連線。
type Manager struct {
	d *db.DB
}

// New 建立 Manager。
func New(d *db.DB) *Manager { return &Manager{d: d} }

// stamp 回傳 UTC RFC3339 時戳（與 users/api_tokens/sessions 等表的字串格式一致）。
func stamp() string { return time.Now().UTC().Format(time.RFC3339) }

const userCols = `id, username, email, COALESCE(password_hash, ''), COALESCE(discord_id, ''),
	COALESCE(discord_avatar, ''), role, status, created_at, updated_at`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.DiscordID, &u.DiscordAvatar,
		&u.Role, &u.Status, &u.CreatedAt, &u.UpdatedAt)
	if err == sql.ErrNoRows {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	return u, nil
}

// FindUserByID 依 id 取使用者。
func (m *Manager) FindUserByID(id int64) (User, error) {
	return scanUser(m.d.SQL().QueryRow(`SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// FindUserByUsername 依使用者名稱取使用者（大小寫不敏感，欄位為 NOCASE）。
func (m *Manager) FindUserByUsername(username string) (User, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return User{}, ErrNotFound
	}
	return scanUser(m.d.SQL().QueryRow(`SELECT `+userCols+` FROM users WHERE username = ?`, username))
}

// FindUserByEmail 依 email 取使用者（大小寫不敏感）。
func (m *Manager) FindUserByEmail(email string) (User, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return User{}, ErrNotFound
	}
	return scanUser(m.d.SQL().QueryRow(`SELECT `+userCols+` FROM users WHERE email = ?`, email))
}

// FindUserByLogin 以「使用者名稱或 email」取使用者（登入表單）。
func (m *Manager) FindUserByLogin(login string) (User, error) {
	login = strings.TrimSpace(login)
	if login == "" {
		return User{}, ErrNotFound
	}
	return scanUser(m.d.SQL().QueryRow(`SELECT `+userCols+` FROM users WHERE username = ? OR email = ? LIMIT 1`, login, login))
}

// FindUserByDiscordID 依 Discord id 取使用者。
func (m *Manager) FindUserByDiscordID(discordID string) (User, error) {
	discordID = strings.TrimSpace(discordID)
	if discordID == "" {
		return User{}, ErrNotFound
	}
	return scanUser(m.d.SQL().QueryRow(`SELECT `+userCols+` FROM users WHERE discord_id = ?`, discordID))
}

// ListUsers 列出全部使用者（管理員 CLI）。
func (m *Manager) ListUsers() ([]User, error) {
	rows, err := m.d.SQL().Query(`SELECT ` + userCols + ` FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CreateUserParams 描述建立帳號的參數。
type CreateUserParams struct {
	Username     string
	Email        string
	PasswordHash string // 可空：僅 Discord 建帳、尚無備援密碼
	DiscordID    string
	Role         string // "admin" | "user"（其他值一律視為 user）
}

// CreateUser 建立帳號（獨立交易）。
func (m *Manager) CreateUser(p CreateUserParams) (User, error) {
	var id int64
	err := m.d.Tx(func(tx *sql.Tx) error {
		var err error
		id, err = CreateUserTx(tx, p)
		return err
	})
	if err != nil {
		return User{}, err
	}
	return m.FindUserByID(id)
}

// CreateUserTx 在既有交易中建立帳號；註冊流程與 ConsumeInviteTx 同交易使用，
// 邀請碼無效時整筆回滾，不會留下半個帳號。
func CreateUserTx(tx *sql.Tx, p CreateUserParams) (int64, error) {
	username := strings.TrimSpace(p.Username)
	email := strings.TrimSpace(p.Email)
	if err := validateUsername(username); err != nil {
		return 0, err
	}
	if err := validateEmail(email); err != nil {
		return 0, err
	}
	role := p.Role
	if role != "admin" {
		role = "user"
	}
	var one int
	if err := tx.QueryRow(`SELECT 1 FROM users WHERE username = ?`, username).Scan(&one); err == nil {
		return 0, ErrUsernameTaken
	} else if err != sql.ErrNoRows {
		return 0, err
	}
	if err := tx.QueryRow(`SELECT 1 FROM users WHERE email = ?`, email).Scan(&one); err == nil {
		return 0, ErrEmailTaken
	} else if err != sql.ErrNoRows {
		return 0, err
	}
	now := stamp()
	res, err := tx.Exec(`INSERT INTO users(username, email, password_hash, discord_id, role, status, created_at, updated_at)
		VALUES(?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, 'active', ?, ?)`,
		username, email, strings.TrimSpace(p.PasswordHash), strings.TrimSpace(p.DiscordID), role, now, now)
	if err != nil {
		return 0, fmt.Errorf("auth: 建立使用者: %w", err)
	}
	return res.LastInsertId()
}

// CheckPassword 驗證使用者密碼；尚未設定密碼（僅 Discord 建帳）回 ok=false、err=nil。
func (m *Manager) CheckPassword(userID int64, password string) (bool, error) {
	u, err := m.FindUserByID(userID)
	if err != nil {
		return false, err
	}
	if u.PasswordHash == "" {
		return false, nil
	}
	return VerifyPassword(u.PasswordHash, password)
}

// SetStatus 啟用/停用帳號；停用時同交易撤銷全部 session 與 token（design-spec §4.1）。
func (m *Manager) SetStatus(userID int64, status string) error {
	if status != "active" && status != "disabled" {
		return fmt.Errorf("auth: 無效的狀態 %q", status)
	}
	return m.d.Tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE users SET status = ?, updated_at = ? WHERE id = ?`, status, stamp(), userID)
		if err != nil {
			return err
		}
		if rows, _ := res.RowsAffected(); rows == 0 {
			return ErrNotFound
		}
		if status == "disabled" {
			return invalidateCredentialsTx(tx, userID)
		}
		return nil
	})
}

// SetRole 調整角色（admin/user）。
func (m *Manager) SetRole(userID int64, role string) error {
	if role != "admin" && role != "user" {
		return fmt.Errorf("auth: 無效的角色 %q", role)
	}
	res, err := m.d.SQL().Exec(`UPDATE users SET role = ?, updated_at = ? WHERE id = ?`, role, stamp(), userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	return nil
}

// SetDiscordID 綁定 Discord（空字串＝解除綁定）。
func (m *Manager) SetDiscordID(userID int64, discordID string) error {
	res, err := m.d.SQL().Exec(`UPDATE users SET discord_id = NULLIF(?, ''), updated_at = ? WHERE id = ?`,
		strings.TrimSpace(discordID), stamp(), userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	return nil
}

// SetDiscordAvatar 更新 Discord 頭像 hash（空字串＝沿用字母頭像）。
// 每次 Discord 登入／綁定都會覆寫，使用者換頭像後下一次登入即生效。
func (m *Manager) SetDiscordAvatar(userID int64, avatar string) error {
	res, err := m.d.SQL().Exec(`UPDATE users SET discord_avatar = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(avatar), stamp(), userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	return nil
}

// ───────────────────────── API token ─────────────────────────

// CreateToken 簽發 API token。ttl==0 用預設 90 天；ttl<0 表示永久（expires_at=NULL）。
// 回傳明碼（僅此一次）與 token id。
func (m *Manager) CreateToken(userID int64, name string, ttl time.Duration) (raw string, tokenID int64, err error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "token"
	}
	raw, hash, prefix, err := newAPIToken()
	if err != nil {
		return "", 0, err
	}
	var expires any
	switch {
	case ttl > 0:
		expires = time.Now().UTC().Add(ttl).Format(time.RFC3339)
	case ttl == 0:
		expires = time.Now().UTC().Add(TokenTTL).Format(time.RFC3339)
	default:
		expires = nil // 永久
	}
	res, err := m.d.SQL().Exec(`INSERT INTO api_tokens(user_id, name, token_hash, prefix, created_at, expires_at)
		VALUES(?, ?, ?, ?, ?, ?)`, userID, name, hash, prefix, stamp(), expires)
	if err != nil {
		return "", 0, err
	}
	id, err := res.LastInsertId()
	return raw, id, err
}

// VerifyToken 驗證 API token 並回傳使用者與 token id。
// 撤銷/過期 → ErrInvalidToken/ErrTokenExpired；帳號停用 → ErrUserDisabled。
func (m *Manager) VerifyToken(raw string) (User, int64, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "tos_") {
		return User{}, 0, ErrInvalidToken
	}
	var (
		tokenID int64
		userID  int64
		revoked string
		expires string
	)
	err := m.d.SQL().QueryRow(`SELECT id, user_id, COALESCE(revoked_at, ''), COALESCE(expires_at, '')
		FROM api_tokens WHERE token_hash = ?`, hashSecret(raw)).
		Scan(&tokenID, &userID, &revoked, &expires)
	if err == sql.ErrNoRows {
		return User{}, 0, ErrInvalidToken
	}
	if err != nil {
		return User{}, 0, err
	}
	if revoked != "" {
		return User{}, 0, ErrInvalidToken
	}
	if expires != "" {
		t, err := time.Parse(time.RFC3339, expires)
		if err != nil || !t.After(time.Now().UTC()) {
			return User{}, 0, ErrTokenExpired
		}
	}
	u, err := m.FindUserByID(userID)
	if err != nil {
		return User{}, 0, ErrInvalidToken
	}
	if u.Status != "active" {
		return User{}, 0, ErrUserDisabled
	}
	return u, tokenID, nil
}

// TouchToken 更新 last_used_at（每分鐘最多寫一次，供背景 writer 佇列呼叫）。
func (m *Manager) TouchToken(tokenID int64) error {
	cutoff := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	_, err := m.d.SQL().Exec(`UPDATE api_tokens SET last_used_at = ?
		WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`, stamp(), tokenID, cutoff)
	return err
}

// ListTokens 列出使用者的 token（不含雜湊）。
func (m *Manager) ListTokens(userID int64) ([]TokenInfo, error) {
	rows, err := m.d.SQL().Query(`SELECT id, name, prefix, created_at,
		COALESCE(expires_at, ''), COALESCE(last_used_at, ''), COALESCE(revoked_at, '')
		FROM api_tokens WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TokenInfo
	for rows.Next() {
		var t TokenInfo
		if err := rows.Scan(&t.ID, &t.Name, &t.Prefix, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeToken 撤銷使用者的某個 token。
func (m *Manager) RevokeToken(userID, tokenID int64) error {
	res, err := m.d.SQL().Exec(`UPDATE api_tokens SET revoked_at = ?
		WHERE id = ? AND user_id = ? AND revoked_at IS NULL`, stamp(), tokenID, userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeAllTokens 撤銷使用者全部有效 token。
func (m *Manager) RevokeAllTokens(userID int64) error {
	_, err := m.d.SQL().Exec(`UPDATE api_tokens SET revoked_at = ?
		WHERE user_id = ? AND revoked_at IS NULL`, stamp(), userID)
	return err
}

// RenameToken 重新命名使用者的有效 token（1–40 字元）。
func (m *Manager) RenameToken(userID, tokenID int64, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 40 {
		return fmt.Errorf("auth: token 名稱需為 1–40 字元")
	}
	res, err := m.d.SQL().Exec(`UPDATE api_tokens SET name = ?
		WHERE id = ? AND user_id = ? AND revoked_at IS NULL`, name, tokenID, userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	return nil
}

// ───────────────────────── web session ─────────────────────────

// CreateSession 建立 web session（cookie 存明碼，DB 存 SHA-256），預設 14 天。
func (m *Manager) CreateSession(userID int64, userAgent, ip string) (raw string, err error) {
	raw, err = newSessionID()
	if err != nil {
		return "", err
	}
	_, err = m.d.SQL().Exec(`INSERT INTO sessions(id_hash, user_id, created_at, expires_at, user_agent, ip)
		VALUES(?, ?, ?, ?, ?, ?)`,
		hashSecret(raw), userID, stamp(), time.Now().UTC().Add(SessionTTL).Format(time.RFC3339),
		strings.TrimSpace(userAgent), strings.TrimSpace(ip))
	if err != nil {
		return "", err
	}
	return raw, nil
}

// ResolveSession 依 session 明碼取回使用者；過期/不存在 → ErrInvalidSession。
func (m *Manager) ResolveSession(raw string) (User, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return User{}, ErrInvalidSession
	}
	return m.ResolveSessionHash(hashSecret(raw))
}

// ResolveSessionHash 依 session 儲存雜湊（SessionHash）取回使用者；供無法取得
// 明碼的場景（例如伺服器端轉送 cookie 換發短效 token）驗證 session 是否仍有效。
func (m *Manager) ResolveSessionHash(h string) (User, error) {
	h = strings.TrimSpace(h)
	if h == "" {
		return User{}, ErrInvalidSession
	}
	var (
		userID  int64
		expires string
	)
	err := m.d.SQL().QueryRow(`SELECT user_id, expires_at FROM sessions WHERE id_hash = ?`, h).
		Scan(&userID, &expires)
	if err == sql.ErrNoRows {
		return User{}, ErrInvalidSession
	}
	if err != nil {
		return User{}, err
	}
	if t, err := time.Parse(time.RFC3339, expires); err != nil || !t.After(time.Now().UTC()) {
		return User{}, ErrInvalidSession
	}
	// 記錄最後活動（最多每 5 分鐘寫一次，避免每個請求都寫入）。
	cutoff := time.Now().UTC().Add(-5 * time.Minute).Format(time.RFC3339)
	_, _ = m.d.SQL().Exec(`UPDATE sessions SET last_seen_at = ?
		WHERE id_hash = ? AND (last_seen_at = '' OR last_seen_at < ?)`, stamp(), h, cutoff)
	u, err := m.FindUserByID(userID)
	if err != nil {
		return User{}, ErrInvalidSession
	}
	if u.Status != "active" {
		return User{}, ErrUserDisabled
	}
	return u, nil
}

// DeleteSession 刪除單一 session（登出）。
func (m *Manager) DeleteSession(raw string) error {
	_, err := m.d.SQL().Exec(`DELETE FROM sessions WHERE id_hash = ?`, hashSecret(strings.TrimSpace(raw)))
	return err
}

// DeleteAllSessions 刪除使用者全部 session。
func (m *Manager) DeleteAllSessions(userID int64) error {
	_, err := m.d.SQL().Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

// SessionInfo 描述目前仍有效的登入工作階段（不含明碼；ID 為不可逆雜湊，僅供撤銷識別）。
type SessionInfo struct {
	ID         string `json:"id,omitempty"`
	CreatedAt  string `json:"created_at"`
	ExpiresAt  string `json:"expires_at"`
	LastSeenAt string `json:"last_seen_at,omitempty"`
	UserAgent  string `json:"user_agent,omitempty"`
	IP         string `json:"ip,omitempty"`
}

// SessionHash 回傳 session 明碼的儲存雜湊；供 handler 辨識「目前裝置」。
func SessionHash(raw string) string { return hashSecret(strings.TrimSpace(raw)) }

// ListSessions 列出使用者未過期的工作階段（最新在前）。
func (m *Manager) ListSessions(userID int64) ([]SessionInfo, error) {
	now := stamp()
	rows, err := m.d.SQL().Query(
		`SELECT id_hash, created_at, expires_at, COALESCE(last_seen_at, ''), COALESCE(user_agent, ''), COALESCE(ip, '')
		 FROM sessions WHERE user_id = ? AND expires_at > ? ORDER BY created_at DESC`, userID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionInfo
	for rows.Next() {
		var s SessionInfo
		if err := rows.Scan(&s.ID, &s.CreatedAt, &s.ExpiresAt, &s.LastSeenAt, &s.UserAgent, &s.IP); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteSessionByOwner 撤銷屬於 userID 的指定工作階段（以雜湊 ID 指定）。
func (m *Manager) DeleteSessionByOwner(userID int64, idHash string) error {
	_, err := m.d.SQL().Exec(`DELETE FROM sessions WHERE id_hash = ? AND user_id = ?`,
		strings.TrimSpace(idHash), userID)
	return err
}

// DeleteOtherSessions 撤銷 userID 除 keepRaw 以外的全部工作階段，回傳撤銷數。
func (m *Manager) DeleteOtherSessions(userID int64, keepRaw string) (int64, error) {
	res, err := m.d.SQL().Exec(`DELETE FROM sessions WHERE user_id = ? AND id_hash <> ?`,
		userID, hashSecret(strings.TrimSpace(keepRaw)))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// invalidateCredentialsTx 撤銷使用者全部 session 與 token（重設密碼/停用帳號時，
// 語義見 design-spec §4.4：舊 session 與舊 token 都必須失效）。
func invalidateCredentialsTx(tx *sql.Tx, userID int64) error {
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE api_tokens SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`, stamp(), userID)
	return err
}

func validateUsername(name string) error {
	if name == "" {
		return errors.New("auth: 使用者名稱不可為空")
	}
	if utf8.RuneCountInString(name) > 32 {
		return errors.New("auth: 使用者名稱最長 32 字元")
	}
	for _, r := range name {
		// 控制字元與不可見的格式字元（Cf）、行／段分隔字元可用於偽裝他人名稱
		// （bidi override、零寬字元），一律拒絕。
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return errors.New("auth: 使用者名稱含非法字元")
		}
	}
	return nil
}

func validateEmail(email string) error {
	if email == "" || utf8.RuneCountInString(email) > 254 {
		return errors.New("auth: email 不合法")
	}
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 || !strings.Contains(email[at+1:], ".") {
		return errors.New("auth: email 不合法")
	}
	for _, r := range email {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return errors.New("auth: email 不合法")
		}
	}
	return nil
}
