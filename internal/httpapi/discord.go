// Discord OAuth：state 為 HMAC(payload) + nonce cookie（一次性、10 分鐘）。
//   - purpose=login：以 discord_id 登入；沒綁定時，若 email 已驗證且對應帳號
//     「尚未設密碼」才自動綁定（未驗證 email 不可作登入依據）。開放註冊時，
//     完全沒有對應帳號的首次登入者會在同一趟 OAuth 內自動建立帳號（InviteOnly
//     與公會把關仍會擋下）。
//   - purpose=register：需邀請碼；Discord email 必須 verified；與邀請碼同交易建立帳號。
//   - purpose=bind：已登入者綁定 Discord 帳號。
package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Miku0139oao/tos-auto/internal/auth"
)

const oauthNonceCookie = "tos_oauth_nonce"

type discordUser struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	GlobalName   string `json:"global_name"`
	Email        string `json:"email"`
	Verified     bool   `json:"verified"`
	Avatar       string `json:"avatar"` // 頭像 hash；無自訂頭像時 Discord 回 null（掃成 ""）
	GuildChecked bool   `json:"-"`      // 是否已檢查公會成員資格（僅在設定 DiscordGuildID 時）
	InGuild      bool   `json:"-"`      // 是否位於允許的公會
	// GuildCheckFailed：公會成員查詢失敗（Discord API 異常）。既有帳號仍可登入，
	// 但不得據此自動建立新帳號。
	GuildCheckFailed bool `json:"-"`
}

// guildCacheEntry 快取公會成員檢查結果，避免每次登入都打 Discord API。
type guildCacheEntry struct {
	ok  bool
	exp time.Time
}

func (s *Server) signState(payload string) string {
	mac := hmac.New(sha256.New, s.cfg.StateKey)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) encodeState(payload string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + s.signState(payload)
}

// decodeState 驗證簽章並回傳 payload。
func (s *Server) decodeState(state string) (string, bool) {
	parts := strings.SplitN(state, ".", 2)
	if len(parts) != 2 {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	payload := string(raw)
	expect := s.signState(payload)
	if subtle.ConstantTimeCompare([]byte(expect), []byte(parts[1])) != 1 {
		return "", false
	}
	return payload, true
}

func (s *Server) discordConfigured() bool {
	return s.cfg.DiscordClientID != "" && s.cfg.DiscordClientSecret != ""
}

func (s *Server) discordRedirectURI() string {
	if u := strings.TrimSpace(s.cfg.DiscordRedirectURL); u != "" {
		return u
	}
	return strings.TrimRight(s.cfg.BaseURL, "/") + "/login"
}

// handleLoginEntry 兼任對外 /login 捷徑與 Discord OAuth callback（依 query 參數分流）。
func (s *Server) handleLoginEntry(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Has("state") || q.Has("code") || q.Has("error") {
		s.handleDiscordCallback(w, r)
		return
	}
	target := "/account/login"
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) handleDiscordStart(w http.ResponseWriter, r *http.Request) {
	if !s.discordConfigured() {
		s.renderPage(w, r, http.StatusServiceUnavailable, tmplMessage, pageData{Title: "Discord 登入未啟用", Message: "本服務尚未設定 Discord OAuth。"})
		return
	}
	// OAuth 起點也限流（10 次/分鐘/IP），避免以大量重新導向打 Discord 或灌 state cookie。
	if !s.limiter.Allow("discord:"+s.clientIP(r), 10.0/60, 10) {
		w.Header().Set("Retry-After", "60")
		s.renderPage(w, r, http.StatusTooManyRequests, tmplMessage, pageData{Title: "嘗試過於頻繁", Error: "請求過於頻繁，請稍後再試。"})
		return
	}
	purpose := r.URL.Query().Get("purpose")
	switch purpose {
	case "login", "register", "bind":
	default:
		purpose = "login"
	}
	if purpose == "bind" {
		if _, _, ok := s.sessionUser(r); !ok {
			http.Redirect(w, r, "/account/login?next=/account", http.StatusSeeOther)
			return
		}
	}
	invite := sanitizeInvite(r.URL.Query().Get("invite"))
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal", "無法建立 OAuth state")
		return
	}
	nonce := base64.RawURLEncoding.EncodeToString(nonceBytes)
	http.SetCookie(w, &http.Cookie{
		Name: oauthNonceCookie, Value: nonce, Path: "/", MaxAge: 600,
		HttpOnly: true, Secure: !s.cfg.CookieInsecure, SameSite: http.SameSiteLaxMode,
	})
	payload := purpose + "|" + nonce + "|" + invite + "|" + strconv.FormatInt(s.now().Add(10*time.Minute).Unix(), 10)

	q := url.Values{}
	q.Set("client_id", s.cfg.DiscordClientID)
	q.Set("redirect_uri", s.discordRedirectURI())
	q.Set("response_type", "code")
	q.Set("scope", "identify email")
	if strings.TrimSpace(s.cfg.DiscordGuildID) != "" {
		q.Set("scope", "identify email guilds")
	}
	q.Set("state", s.encodeState(payload))
	q.Set("prompt", "consent")
	http.Redirect(w, r, "https://discord.com/oauth2/authorize?"+q.Encode(), http.StatusSeeOther)
}

func (s *Server) handleDiscordCallback(w http.ResponseWriter, r *http.Request) {
	if !s.discordConfigured() {
		writeJSONError(w, http.StatusServiceUnavailable, "not_configured", "Discord OAuth 未設定")
		return
	}
	fail := func(status int, msg string) {
		s.renderPage(w, r, status, tmplMessage, pageData{Title: "Discord 登入失敗", Error: msg})
	}
	if e := r.URL.Query().Get("error"); e != "" {
		fail(http.StatusBadRequest, "Discord 授權未完成（"+e+"）。")
		return
	}
	code := r.URL.Query().Get("code")
	payload, ok := s.decodeState(r.URL.Query().Get("state"))
	if !ok || code == "" {
		fail(http.StatusBadRequest, "登入流程驗證失敗（state 無效）。請重新發起登入。")
		return
	}
	fields := strings.Split(payload, "|")
	if len(fields) != 4 {
		fail(http.StatusBadRequest, "登入流程資料毀損，請重新發起登入。")
		return
	}
	purpose, nonce, invite, expStr := fields[0], fields[1], fields[2], fields[3]
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || s.now().Unix() > exp {
		fail(http.StatusBadRequest, "登入流程已逾時，請重新發起登入。")
		return
	}
	// 同名 cookie 出現多個時無法確定哪個是本次流程簽發的（cookie tossing），
	// 一律失敗（fail closed），並清除已知路徑上的所有變體。
	nonces := r.CookiesNamed(oauthNonceCookie)
	if len(nonces) != 1 || subtle.ConstantTimeCompare([]byte(nonces[0].Value), []byte(nonce)) != 1 {
		s.clearOAuthNonceCookies(w)
		fail(http.StatusBadRequest, "登入流程驗證失敗（nonce 不符）。請重新發起登入。")
		return
	}
	// nonce 一次性：無論後續成敗都清除。
	s.clearOAuthNonceCookies(w)

	du, err := s.discordExchange(r.Context(), code, purpose == "register")
	if err != nil {
		s.logf("Discord 驗證失敗：%v", err)
		fail(http.StatusBadGateway, "無法向 Discord 驗證身分，請稍後再試。")
		return
	}
	if !du.Verified || du.Email == "" {
		fail(http.StatusBadRequest, "Discord 帳號沒有已驗證的 email，無法使用。請先在 Discord 驗證 email。")
		return
	}
	// 公會把關只擋「新註冊」（含登入頁的自動建立，那道在 discordLogin 內）；
	// 既有帳號登入不受影響。
	if purpose == "register" && du.GuildChecked && !du.InGuild {
		fail(http.StatusForbidden, "此 Discord 帳號不在本服務允許的社群內，無法註冊。若你已有帳號，請以帳號密碼或 Passkey 登入。")
		return
	}

	switch purpose {
	case "register":
		s.discordRegister(w, r, du, invite)
	case "bind":
		s.discordBind(w, r, du)
	default:
		s.discordLogin(w, r, du)
	}
}

// clearOAuthNonceCookies 讓 nonce cookie 過期。請求端看不到 Path/Domain，
// 因此對我們可能設過的路徑（含 OAuth callback 的 /login）逐一過期，順手清掉
// 被注入的同名變體，避免使用者重新發起登入時永遠撞到多顆 cookie。
func (s *Server) clearOAuthNonceCookies(w http.ResponseWriter) {
	for _, p := range []string{"/", "/login", "/account", "/oauth", "/oauth/discord"} {
		http.SetCookie(w, &http.Cookie{
			Name: oauthNonceCookie, Value: "", Path: p, MaxAge: -1,
			HttpOnly: true, Secure: !s.cfg.CookieInsecure, SameSite: http.SameSiteLaxMode,
		})
	}
}

// sanitizeInvite 淨化使用者輸入的邀請碼（只留英數、大寫、最多 16 字元），
// 避免把任意查詢字串塞進 OAuth state。
func sanitizeInvite(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(s)) {
		if r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' {
			b.WriteRune(r)
			if b.Len() >= 16 {
				break
			}
		}
	}
	return b.String()
}

// discordLogin：以 discord_id 找帳號；找不到時，僅當 email 對應帳號「尚未設密碼」
// 才自動綁定（防帳號劫持：已設密碼的帳號必須先密碼登入後再綁定）。
func (s *Server) discordLogin(w http.ResponseWriter, r *http.Request, du discordUser) {
	u, err := s.auth.FindUserByDiscordID(du.ID)
	if err == nil {
		if u.Status != "active" {
			s.renderPage(w, r, http.StatusForbidden, tmplMessage, pageData{Title: "無法登入", Error: "此帳號已停用，請聯絡管理員。"})
			return
		}
		s.rememberDiscordAvatar(u.ID, du.Avatar)
		s.loginAndRedirect(w, r, u)
		return
	}
	if !errors.Is(err, auth.ErrNotFound) {
		s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{Title: "登入失敗", Error: "系統錯誤，請稍後再試。"})
		return
	}
	byEmail, err := s.auth.FindUserByEmail(du.Email)
	if err == nil {
		if byEmail.PasswordHash != "" {
			s.renderPage(w, r, http.StatusConflict, tmplMessage, pageData{
				Title:   "此 email 已有帳號",
				Error:   "這個 email 已經註冊過（設有密碼）。請先以密碼登入，再到帳號頁綁定 Discord。",
				Message: "",
			})
			return
		}
		if byEmail.DiscordID != "" && byEmail.DiscordID != du.ID {
			s.renderPage(w, r, http.StatusConflict, tmplMessage, pageData{Title: "無法登入", Error: "此帳號已綁定其他 Discord 帳號。"})
			return
		}
		if byEmail.Status != "active" {
			s.renderPage(w, r, http.StatusForbidden, tmplMessage, pageData{Title: "無法登入", Error: "此帳號已停用，請聯絡管理員。"})
			return
		}
		if err := s.auth.SetDiscordID(byEmail.ID, du.ID); err != nil {
			s.logf("綁定 Discord 失敗：%v", err)
			s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{Title: "登入失敗", Error: "綁定 Discord 時發生錯誤。"})
			return
		}
		s.rememberDiscordAvatar(byEmail.ID, du.Avatar)
		s.loginAndRedirect(w, r, byEmail)
		return
	}
	if !errors.Is(err, auth.ErrNotFound) {
		s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{Title: "登入失敗", Error: "系統錯誤，請稍後再試。"})
		return
	}
	// 兩者皆無：新使用者。
	// 公會查詢失敗時不得自動建帳（fail closed），但前面既有帳號的分支已放行。
	if du.GuildCheckFailed {
		s.logf("Discord 公會成員查詢失敗，拒絕自動建立帳號（discord=%s）", du.ID)
		s.renderPage(w, r, http.StatusBadGateway, tmplMessage, pageData{
			Title:   "暫時無法完成登入",
			Error:   "目前無法確認你的 Discord 社群資格，請稍後再試。",
			Message: "若你已有帳號，請改以帳號密碼或 Passkey 登入。",
		})
		return
	}
	if du.GuildChecked && !du.InGuild {
		s.renderPage(w, r, http.StatusForbidden, tmplMessage, pageData{
			Title:   "無法建立帳號",
			Error:   "此 Discord 帳號不在本服務允許的社群內，無法註冊。",
			Message: "若你已有帳號，請以帳號密碼或 Passkey 登入。",
		})
		return
	}
	if s.cfg.InviteOnly {
		http.Redirect(w, r, "/account/register?discord=invite", http.StatusSeeOther)
		return
	}
	s.discordAutoCreate(w, r, du)
}

// discordAutoCreate 在開放註冊模式下，為首次以 Discord 登入的使用者自動建立帳號：
// 使用者名稱取自 Discord 顯示名稱（衝突時依序加識別後綴），email 沿用 Discord 已
// 驗證的 email，最後走 finishSignup 顯示一次性恢復碼。InviteOnly 模式不會到這裡。
//
// 已知殘餘風險（pre-hijack）：本站密碼註冊不寄驗證信，若有人先用他人 email 建了
// 密碼帳號，真正的信箱持有人以 Discord 首次登入時會撞 ErrEmailTaken 而被擋（不會
// 被合併進他人帳號）。以獨立的 register:discord:auto 審計動作留下線索，管理員可
// 據此人工清理冒用帳號；email 已驗證仍代表 Discord 方確認過信箱控制權。
func (s *Server) discordAutoCreate(w http.ResponseWriter, r *http.Request, du discordUser) {
	ip := s.clientIP(r)
	if !s.allowDiscordCreate(r, du) {
		s.logf("Discord 自動建立帳號受限流（discord=%s, ip=%s）", du.ID, ip)
		w.Header().Set("Retry-After", "1200")
		s.renderPage(w, r, http.StatusTooManyRequests, tmplMessage, pageData{
			Title:   "嘗試過於頻繁",
			Error:   "以 Discord 建立帳號的嘗試過於頻繁，請稍後再試。",
			Message: "已有帳號者可直接登入，不受此限制；也可以改用帳號密碼登入或註冊。",
		})
		return
	}
	candidates := discordAutoUsernameCandidates(du)
	if len(candidates) == 0 {
		s.logf("Discord 自動建立帳號沒有可用的名稱候選（discord=%s）", du.ID)
		s.renderPage(w, r, http.StatusBadRequest, tmplMessage, pageData{
			Title: "無法建立帳號",
			Error: "無法從 Discord 帳號取得可用的使用者名稱，請改用帳號密碼註冊。",
		})
		return
	}
	var userID int64
	var err error
	for _, name := range candidates {
		err = s.db.Tx(func(tx *sql.Tx) error {
			id, e := auth.CreateUserTx(tx, auth.CreateUserParams{
				Username:  name,
				Email:     du.Email,
				DiscordID: du.ID, // PasswordHash 空：純 Discord 帳號
			})
			if e == nil {
				userID = id
			}
			return e
		})
		if err == nil || !errors.Is(err, auth.ErrUsernameTaken) {
			break
		}
	}
	if err == nil && userID > 0 {
		s.rememberDiscordAvatar(userID, du.Avatar)
		s.finishSignup(w, r, userID, ip, "register:discord:auto")
		return
	}
	// 收斂：同一個 Discord 帳號的並行 callback（雙擊、兩個分頁）可能已搶先建立，
	// 依 discord_id 的 UNIQUE 約束只會有一個成功；落敗者改為一般登入。
	if u, ferr := s.auth.FindUserByDiscordID(du.ID); ferr == nil {
		if u.Status != "active" {
			s.renderPage(w, r, http.StatusForbidden, tmplMessage, pageData{Title: "無法登入", Error: "此帳號已停用，請聯絡管理員。"})
			return
		}
		s.rememberDiscordAvatar(u.ID, du.Avatar)
		s.loginAndRedirect(w, r, u)
		return
	}
	if err == nil {
		err = errors.New("auth: 自動建立帳號未回傳使用者 id")
	}
	switch {
	case errors.Is(err, auth.ErrEmailTaken):
		s.renderPage(w, r, http.StatusConflict, tmplMessage, pageData{
			Title:   "此 email 已有帳號",
			Error:   "這個 email 已經註冊過，無法自動建立新帳號。請以原本的方式登入；若那是你的帳號，登入後可在帳號中心綁定 Discord。",
			Message: "忘記密碼時，可以用恢復碼重設。",
		})
	case errors.Is(err, auth.ErrUsernameTaken):
		// 所有決定性候選都被佔用：再按 Discord 按鈕只會重跑同一個失敗並消耗限流，
		// 因此隱藏該按鈕、直接展開密碼註冊表單讓使用者自訂名稱。
		s.renderPage(w, r, http.StatusConflict, tmplRegister, pageData{
			Title:          "建立帳號",
			Error:          "Discord 顯示名稱與現有帳號衝突，無法自動建立帳號；請在下方表單改用其他名稱，以帳號密碼完成註冊。",
			Username:       discordDisplayUsername(du),
			HideDiscordCta: true,
		})
	default:
		s.logf("Discord 自動建立帳號失敗（discord=%s）：%v", du.ID, err)
		s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{Title: "無法建立帳號", Error: "建立帳號時發生錯誤，請稍後再試。"})
	}
}

// allowDiscordCreate 檢查 Discord 建帳限流（每 IP 與每個 Discord 身分各一個桶）。
// 開放模式的「登入自動建帳」與「註冊頁建帳」共用同一個 helper，避免換一條
// 路徑就繞過 3 次/小時的建帳上限。桶容量 3、每 20 分鐘回補 1。
func (s *Server) allowDiscordCreate(r *http.Request, du discordUser) bool {
	return s.limiter.Allow("autocreate-ip:"+s.clientIP(r), 3.0/3600, 3) &&
		s.limiter.Allow("autocreate-discord:"+du.ID, 3.0/3600, 3)
}

func (s *Server) discordRegister(w http.ResponseWriter, r *http.Request, du discordUser, invite string) {
	if s.cfg.InviteOnly && invite == "" {
		s.renderPage(w, r, http.StatusBadRequest, tmplMessage, pageData{Title: "需要邀請碼", Error: "以 Discord 註冊需要邀請碼。"})
		return
	}
	// 邀請制由邀請碼把關；開放模式（含手動走 purpose=register 的路徑）與登入
	// 自動建帳共用同一組限流桶。
	if !s.cfg.InviteOnly && !s.allowDiscordCreate(r, du) {
		s.logf("Discord 註冊頁建帳受限流（discord=%s）", du.ID)
		w.Header().Set("Retry-After", "1200")
		s.renderPage(w, r, http.StatusTooManyRequests, tmplMessage, pageData{
			Title:   "嘗試過於頻繁",
			Error:   "以 Discord 建立帳號的嘗試過於頻繁，請稍後再試。",
			Message: "已有帳號者可直接登入，不受此限制；也可以改用帳號密碼登入或註冊。",
		})
		return
	}
	username := discordDisplayUsername(du)
	var userID int64
	err := s.db.Tx(func(tx *sql.Tx) error {
		id, err := auth.CreateUserTx(tx, auth.CreateUserParams{
			Username:  username,
			Email:     du.Email,
			DiscordID: du.ID,
		})
		if err != nil {
			return err
		}
		if s.cfg.InviteOnly {
			if err := auth.ConsumeInviteTx(tx, invite, id); err != nil {
				return err
			}
		}
		userID = id
		return nil
	})
	if err != nil {
		msg := "註冊失敗，請稍後再試。"
		switch {
		case errors.Is(err, auth.ErrInvalidInvite):
			msg = "邀請碼無效、已用盡或過期。"
		case errors.Is(err, auth.ErrUsernameTaken):
			msg = "Discord 顯示名稱已被使用；請改用密碼註冊並自訂名稱。"
		case errors.Is(err, auth.ErrEmailTaken):
			msg = "此 email 已有帳號，請直接登入或以密碼登入後綁定 Discord。"
		default:
			s.logf("Discord 註冊失敗：%v", err)
			msg = "註冊失敗，請稍後再試。"
		}
		s.renderPage(w, r, http.StatusBadRequest, tmplMessage, pageData{Title: "Discord 註冊失敗", Error: msg})
		return
	}
	s.rememberDiscordAvatar(userID, du.Avatar)
	s.finishSignup(w, r, userID, s.clientIP(r), "")
}

func discordDisplayUsername(du discordUser) string {
	clean := func(s string) string {
		var b strings.Builder
		n := 0
		for _, r := range strings.TrimSpace(s) {
			// 控制字元與不可見的格式字元（Cf）、行／段分隔字元可用於偽裝他人
			// 名稱（bidi override、零寬字元），一律移除。
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
				continue
			}
			b.WriteRune(r)
			n++
			if n >= 32 {
				break
			}
		}
		return strings.TrimSpace(b.String())
	}
	if u := clean(du.GlobalName); u != "" {
		return u
	}
	return clean(du.Username)
}

// discordAutoUsernameCandidates 產生自動建帳的使用者名稱候選（依序嘗試、取第一個
// 未被佔用的）：顯示名稱 → 名稱-<id 後 4 碼> → 名稱-<id 後 6 碼> → discord-<id>
// → discord-<id>-<2..9>。純決定性：相同輸入與資料庫狀態得到相同結果；名稱長度
// 一律以 rune 截到 32 以內。
func discordAutoUsernameCandidates(du discordUser) []string {
	base := discordDisplayUsername(du)
	lastDigits := func(n int) string {
		id := strings.TrimSpace(du.ID)
		if len([]rune(id)) < n {
			return ""
		}
		for _, r := range id {
			if r < '0' || r > '9' {
				return ""
			}
		}
		digits := []rune(id)
		return string(digits[len(digits)-n:])
	}
	var out []string
	seen := make(map[string]bool, 12)
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[strings.ToLower(name)] {
			return
		}
		seen[strings.ToLower(name)] = true
		out = append(out, name)
	}
	if base != "" {
		add(base)
		if suf := lastDigits(4); suf != "" {
			add(truncateName(base, 32-len([]rune("-"+suf))) + "-" + suf)
		}
		if suf := lastDigits(6); suf != "" {
			add(truncateName(base, 32-len([]rune("-"+suf))) + "-" + suf)
		}
	}
	if id := strings.TrimSpace(du.ID); id != "" {
		fallback := truncateName("discord-"+id, 32)
		add(fallback)
		for n := 2; n <= 9; n++ {
			suffix := "-" + strconv.Itoa(n)
			add(truncateName(fallback, 32-len([]rune(suffix))) + suffix)
		}
	}
	return out
}

// truncateName 以 rune 為單位截斷並再次去除尾端空白。
func truncateName(s string, max int) string {
	runes := []rune(strings.TrimSpace(s))
	if max <= 0 {
		return ""
	}
	if len(runes) > max {
		runes = runes[:max]
	}
	return strings.TrimSpace(string(runes))
}

func (s *Server) discordBind(w http.ResponseWriter, r *http.Request, du discordUser) {
	u, _, ok := s.sessionUser(r)
	if !ok {
		http.Redirect(w, r, "/account/login?next=/account", http.StatusSeeOther)
		return
	}
	if err := s.auth.SetDiscordID(u.ID, du.ID); err != nil {
		s.recordRequestLog(r, u.ID, "account", "discord:bind", "綁定失敗", "err", 0)
		s.renderPage(w, r, http.StatusConflict, tmplMessage, pageData{Title: "綁定失敗", User: &u, Error: "此 Discord 帳號可能已綁定其他使用者。"})
		return
	}
	s.rememberDiscordAvatar(u.ID, du.Avatar)
	s.recordRequestLog(r, u.ID, "account", "discord:bind", "Discord ID "+du.ID, "ok", 0)
	s.renderPage(w, r, http.StatusOK, tmplMessage, pageData{Title: "已綁定 Discord", User: &u, Message: "之後可以直接用 Discord 登入這個帳號。"})
}

// loginAndRedirect 建立 session 並導向帳號頁。
func (s *Server) loginAndRedirect(w http.ResponseWriter, r *http.Request, u auth.User) {
	raw, err := s.auth.CreateSession(u.ID, r.UserAgent(), s.clientIP(r))
	if err != nil {
		s.logf("建立 session 失敗：%v", err)
		s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{Title: "登入失敗", Error: "系統暫時無法登入，請稍後再試。"})
		return
	}
	s.setSessionCookie(w, raw)
	detail := ""
	if u.DiscordID != "" {
		detail = "Discord ID " + u.DiscordID
	}
	s.recordRequestLog(r, u.ID, "auth", "login:discord", detail, "ok", 0)
	http.Redirect(w, r, "/account", http.StatusSeeOther)
}

// discordExchange 以授權碼換 access token，再取得使用者資料（email 需 verified）。
// strictGuild 為 true（purpose=register）時，公會成員查詢失敗即視為驗證失敗；
// 其餘用途改記錄在 du.GuildCheckFailed，讓既有帳號仍能登入、但不得自動建帳。
func (s *Server) discordExchange(ctx context.Context, code string, strictGuild bool) (discordUser, error) {
	form := url.Values{}
	form.Set("client_id", s.cfg.DiscordClientID)
	form.Set("client_secret", s.cfg.DiscordClientSecret)
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", s.discordRedirectURI())

	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, discordAPIBase+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return discordUser{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return discordUser{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return discordUser{}, fmt.Errorf("token 端點回應 %d", resp.StatusCode)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		return discordUser{}, err
	}
	if tok.AccessToken == "" {
		return discordUser{}, fmt.Errorf("token 回應缺少 access_token")
	}

	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, discordAPIBase+"/users/@me", nil)
	if err != nil {
		return discordUser{}, err
	}
	req2.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	resp2, err := client.Do(req2)
	if err != nil {
		return discordUser{}, err
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		return discordUser{}, fmt.Errorf("users/@me 回應 %d", resp2.StatusCode)
	}
	var du discordUser
	if err := json.NewDecoder(resp2.Body).Decode(&du); err != nil {
		return discordUser{}, err
	}
	if du.ID == "" {
		return discordUser{}, fmt.Errorf("users/@me 缺少 id")
	}
	// 公會把關（僅在設定 TOS_DISCORD_GUILD_ID 時）：結果快取 10 分鐘。
	if strings.TrimSpace(s.cfg.DiscordGuildID) != "" {
		if ok, cached := s.guildCacheGet(du.ID); cached {
			du.GuildChecked, du.InGuild = true, ok
		} else {
			inGuild, gerr := s.fetchGuildMember(ctx, client, tok.AccessToken)
			if gerr != nil {
				if strictGuild {
					return discordUser{}, fmt.Errorf("guilds: %w", gerr)
				}
				// 公會查詢失敗不得擋既有帳號登入；只記錄，新帳號自動建立改為拒絕。
				s.logf("查詢 Discord 公會成員失敗（既有帳號登入不受影響）：%v", gerr)
				du.GuildCheckFailed = true
			} else {
				s.guildCachePut(du.ID, inGuild)
				du.GuildChecked, du.InGuild = true, inGuild
			}
		}
	}
	return du, nil
}

// discordAPIBase 是 Discord API 的根網址；測試可覆寫為 httptest 伺服器。
var discordAPIBase = "https://discord.com/api"

// fetchGuildMember 以使用者 access token 取得公會清單，比對是否含設定中的公會。
func (s *Server) fetchGuildMember(ctx context.Context, client *http.Client, accessToken string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discordAPIBase+"/users/@me/guilds", nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("users/@me/guilds 回應 %d", resp.StatusCode)
	}
	var guilds []struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&guilds); err != nil {
		return false, err
	}
	want := strings.TrimSpace(s.cfg.DiscordGuildID)
	for _, g := range guilds {
		if g.ID == want {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) guildCacheGet(userID string) (ok, cached bool) {
	s.guildMu.Lock()
	defer s.guildMu.Unlock()
	if e, hit := s.guildCache[userID]; hit && s.now().Before(e.exp) {
		return e.ok, true
	}
	return false, false
}

func (s *Server) guildCachePut(userID string, ok bool) {
	s.guildMu.Lock()
	defer s.guildMu.Unlock()
	if s.guildCache == nil {
		s.guildCache = make(map[string]guildCacheEntry)
	}
	// 簡單上限，避免長期累積。
	if len(s.guildCache) > 4096 {
		s.guildCache = make(map[string]guildCacheEntry)
	}
	s.guildCache[userID] = guildCacheEntry{ok: ok, exp: s.now().Add(10 * time.Minute)}
}
