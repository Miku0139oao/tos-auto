// Discord OAuth：state 為 HMAC(payload) + nonce cookie（一次性、10 分鐘）。
//   - purpose=login：以 discord_id 登入；沒綁定時，若 email 已驗證且對應帳號
//     「尚未設密碼」才自動綁定（未驗證 email 不可作登入依據）。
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
	GuildChecked bool   `json:"-"` // 是否已檢查公會成員資格（僅在設定 DiscordGuildID 時）
	InGuild      bool   `json:"-"` // 是否位於允許的公會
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
	c, err := r.Cookie(oauthNonceCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(nonce)) != 1 {
		fail(http.StatusBadRequest, "登入流程驗證失敗（nonce 不符）。請重新發起登入。")
		return
	}
	// nonce 一次性：無論後續成敗都清除。
	http.SetCookie(w, &http.Cookie{
		Name: oauthNonceCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: !s.cfg.CookieInsecure, SameSite: http.SameSiteLaxMode,
	})

	du, err := s.discordExchange(r.Context(), code)
	if err != nil {
		s.logf("Discord 驗證失敗：%v", err)
		fail(http.StatusBadGateway, "無法向 Discord 驗證身分，請稍後再試。")
		return
	}
	if !du.Verified || du.Email == "" {
		fail(http.StatusBadRequest, "Discord 帳號沒有已驗證的 email，無法使用。請先在 Discord 驗證 email。")
		return
	}
	// 公會把關只擋「新註冊」；既有帳號登入不受影響。
	if purpose == "register" && du.GuildChecked && !du.InGuild {
		fail(http.StatusForbidden, "此 Discord 帳號不在本服務允許的社群內，無法註冊。若你已有帳號，請直接登入。")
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
		s.loginAndRedirect(w, r, byEmail)
		return
	}
	if !errors.Is(err, auth.ErrNotFound) {
		s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{Title: "登入失敗", Error: "系統錯誤，請稍後再試。"})
		return
	}
	notRegErr := "此 Discord 帳號尚未註冊。請先建立帳號（Discord 一鍵或帳號密碼）後再登入。"
	notRegMsg := "首次使用？請至註冊頁以 Discord 建立帳號。"
	if s.cfg.InviteOnly {
		notRegErr = "此 Discord 帳號尚未註冊。本服務採邀請制，請以邀請碼註冊。"
		notRegMsg = "已有邀請碼？請至註冊頁輸入。"
	}
	s.renderPage(w, r, http.StatusNotFound, tmplMessage, pageData{
		Title:   "找不到帳號",
		Error:   notRegErr,
		Message: notRegMsg,
	})
}

func (s *Server) discordRegister(w http.ResponseWriter, r *http.Request, du discordUser, invite string) {
	if s.cfg.InviteOnly && invite == "" {
		s.renderPage(w, r, http.StatusBadRequest, tmplMessage, pageData{Title: "需要邀請碼", Error: "以 Discord 註冊需要邀請碼。"})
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
	s.finishSignup(w, r, userID, s.clientIP(r))
}

func discordDisplayUsername(du discordUser) string {
	clean := func(s string) string {
		var b strings.Builder
		n := 0
		for _, r := range strings.TrimSpace(s) {
			if unicode.IsControl(r) {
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
func (s *Server) discordExchange(ctx context.Context, code string) (discordUser, error) {
	form := url.Values{}
	form.Set("client_id", s.cfg.DiscordClientID)
	form.Set("client_secret", s.cfg.DiscordClientSecret)
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", s.discordRedirectURI())

	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://discord.com/api/oauth2/token", strings.NewReader(form.Encode()))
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

	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://discord.com/api/users/@me", nil)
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
			ok, err := s.fetchGuildMember(ctx, client, tok.AccessToken)
			if err != nil {
				return discordUser{}, fmt.Errorf("guilds: %w", err)
			}
			s.guildCachePut(du.ID, ok)
			du.GuildChecked, du.InGuild = true, ok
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
