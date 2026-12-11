// 帳號網頁：登入／註冊（邀請碼、Discord）／token 管理／恢復碼／資料匯出與刪除。
// 所有 POST 都要求 CSRF（雙送 cookie）與限定 64 KiB 的表單 body。
package httpapi

import (
	"crypto/rand"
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
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/db"
)

const (
	sessCookie = "tos_sess"
	csrfCookie = "tos_csrf"
	formLimit  = 64 << 10
)

type sessionHandler func(w http.ResponseWriter, r *http.Request, u auth.User, sessionRaw string)

// sessionCookieValues 回傳請求中所有名為 tos_sess 的 cookie 值。
// 瀏覽器可能同時保有舊的 host-only 與新的 Domain=.tos-ai.app 兩顆同名 cookie
// （Domain 遷移或登出只清到一顆時），依 RFC 6265 會全部送出；必須逐一嘗試，
// 否則第一顆已失效的舊 cookie 會讓登入狀態永遠無法成立。
func sessionCookieValues(r *http.Request) []string {
	var out []string
	for _, c := range r.Cookies() {
		if c.Name == sessCookie && strings.TrimSpace(c.Value) != "" {
			out = append(out, c.Value)
		}
	}
	return out
}

// sessionUser 從 cookie 解出目前使用者；失敗回 ok=false。
func (s *Server) sessionUser(r *http.Request) (auth.User, string, bool) {
	for _, v := range sessionCookieValues(r) {
		if u, err := s.auth.ResolveSession(v); err == nil {
			return u, v, true
		}
	}
	return auth.User{}, "", false
}

// requireSession 包裝需要登入的處理函式；未登入導向登入頁（保留 next）。
func (s *Server) requireSession(h sessionHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, raw, ok := s.sessionUser(r)
		if !ok {
			target := "/account/login?next=" + r.URL.Path
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		h(w, r, u, raw)
	}
}

func (s *Server) setSessionCookie(w http.ResponseWriter, raw string) {
	http.SetCookie(w, &http.Cookie{
		Name: sessCookie, Value: raw, Path: "/", Domain: s.cfg.CookieDomain,
		MaxAge:   int(auth.SessionTTL / time.Second),
		HttpOnly: true, Secure: !s.cfg.CookieInsecure, SameSite: http.SameSiteLaxMode,
	})
}

// clearSessionCookie 刪除 session cookie；同時清 host-only 與 Domain 兩種變體，
// 讓 Domain 遷移前留下的舊 cookie 一起消失（否則瀏覽器會兩顆都送）。
func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	base := &http.Cookie{
		Name: sessCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: !s.cfg.CookieInsecure, SameSite: http.SameSiteLaxMode,
	}
	hostOnly := *base
	http.SetCookie(w, &hostOnly)
	if s.cfg.CookieDomain != "" {
		domain := *base
		domain.Domain = s.cfg.CookieDomain
		http.SetCookie(w, &domain)
	}
}

// ensureCSRF 取得或建立 CSRF cookie（雙送模式：表單隱藏欄位須與 cookie 相同）。
func (s *Server) ensureCSRF(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(csrfCookie); err == nil && len(c.Value) >= 32 {
		return c.Value
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	v := base64.RawURLEncoding.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{
		Name: csrfCookie, Value: v, Path: "/", Domain: s.cfg.CookieDomain, MaxAge: 86400,
		HttpOnly: true, Secure: !s.cfg.CookieInsecure, SameSite: http.SameSiteLaxMode,
	})
	return v
}

func (s *Server) checkCSRF(r *http.Request) bool {
	c, err := r.Cookie(csrfCookie)
	if err != nil || c.Value == "" {
		return false
	}
	fv := r.PostFormValue("csrf")
	return fv != "" && subtle.ConstantTimeCompare([]byte(fv), []byte(c.Value)) == 1
}

func (s *Server) checkCSRFHeader(r *http.Request) bool {
	c, err := r.Cookie(csrfCookie)
	if err != nil || c.Value == "" {
		return false
	}
	hv := r.Header.Get("X-CSRF-Token")
	return hv != "" && subtle.ConstantTimeCompare([]byte(hv), []byte(c.Value)) == 1
}

// limitForm 限制表單 body 大小並解析（CSRF 檢查前必須先解析）。
func limitForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	return r.ParseForm() == nil
}

func safeNext(next string) string {
	if next == "" ||
		!(strings.HasPrefix(next, "/account") || strings.HasPrefix(next, "/admin")) ||
		strings.HasPrefix(next, "/account/login") || strings.HasPrefix(next, "/account/logout") ||
		strings.HasPrefix(next, "/account/register") {
		return "/account"
	}
	return next
}

func (s *Server) recordRequestLog(r *http.Request, userID int64, kind, action, detail, status string, latencyMS int64) {
	if s.usage == nil || userID <= 0 {
		return
	}
	var ip, ua string
	if r != nil {
		ip = s.clientIP(r)
		ua = r.UserAgent()
	}
	s.usage.RecordLog(db.UserLog{
		UserID:    userID,
		Kind:      kind,
		Action:    action,
		Detail:    detail,
		IP:        ip,
		UserAgent: ua,
		Status:    status,
		LatencyMS: latencyMS,
	})
}

func (s *Server) populateAccountStats(u auth.User, d *pageData) {
	count, bytes, _ := s.db.NoteUsageFor(u.ID)
	tokens, _ := s.auth.ListTokens(u.ID)
	passkeys, _ := s.auth.ListPasskeys(u.ID)
	now := s.now().UTC()
	active := 0
	for _, t := range tokens {
		if t.RevokedAt != "" {
			continue
		}
		if t.ExpiresAt != "" {
			if exp, err := time.Parse(time.RFC3339, t.ExpiresAt); err != nil || !exp.After(now) {
				continue
			}
		}
		active++
	}
	d.IsAdmin = u.Role == "admin"
	d.NoteCount = count
	d.NoteBytes = bytes
	d.NoteBytesLabel = formatBytes(bytes)
	d.TokenCount = len(tokens)
	d.ActiveTokens = active
	d.Passkeys = buildPasskeyViews(passkeys)
	d.PasskeyCount = len(passkeys)
	if n, err := s.auth.RecoveryRemaining(u.ID); err == nil {
		d.RecoveryRemaining = n
	}
	d.TodayCalls = s.usage.TodayCount(u.ID)
	d.DailyLimit = s.cfg.UserDaily
	// 方案／覆寫的有效配額（v19）：rail 顯示實際會強制的上限；-1（無限制）與
	// meta 缺鍵時維持靜態設定值（rail 版位屬帳號中心線，留待 UI 線調整）。
	if q, err := s.db.EffectiveQuota(u.ID); err == nil && q > 0 {
		d.DailyLimit = q
	}
	d.HasPassword = u.PasswordHash != ""
	d.DiscordLinked = u.DiscordID != ""
	d.UserInitial = initialOf(u.Username)
	d.CreatedDate = shortDate(u.CreatedAt)
}

func initialOf(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "U"
	}
	r, _ := utf8.DecodeRuneInString(name)
	return strings.ToUpper(string(r))
}

func shortDate(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

func formatBytes(b int64) string {
	switch {
	case b >= 1<<20:
		return fmt.Sprintf("%.2f MiB", float64(b)/(1<<20))
	case b >= 1024:
		return fmt.Sprintf("%.1f KiB", float64(b)/1024)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func (s *Server) buildTokenViews(tokens []auth.TokenInfo) []tokenView {
	now := s.now().UTC()
	out := make([]tokenView, 0, len(tokens))
	for _, t := range tokens {
		tv := tokenView{
			ID:         t.ID,
			Name:       t.Name,
			Prefix:     t.Prefix,
			CreatedAt:  shortDate(t.CreatedAt),
			LastUsedAt: shortDate(t.LastUsedAt),
		}
		switch {
		case t.RevokedAt != "":
			tv.Status = "已撤銷"
			tv.StateClass = "muted"
			tv.Revoked = true
		case t.ExpiresAt != "":
			exp, err := time.Parse(time.RFC3339, t.ExpiresAt)
			tv.ExpiresAt = shortDate(t.ExpiresAt)
			if err != nil || !exp.After(now) {
				tv.Status = "已過期"
				tv.StateClass = "warn"
				tv.Expired = true
			} else {
				tv.Status = "有效"
				tv.StateClass = "ok"
				tv.Active = true
			}
		default:
			tv.ExpiresAt = "永久有效"
			tv.Status = "有效"
			tv.StateClass = "ok"
			tv.Active = true
		}
		out = append(out, tv)
	}
	return out
}

func buildPasskeyViews(list []auth.PasskeyInfo) []passkeyView {
	out := make([]passkeyView, 0, len(list))
	for _, p := range list {
		last := shortDate(p.LastUsedAt)
		if last == "" {
			last = "尚未使用"
		}
		out = append(out, passkeyView{
			ID:             p.ID,
			Name:           p.Name,
			TransportLabel: formatTransports(p.Transport),
			CreatedAt:      shortDate(p.CreatedAt),
			LastUsedAt:     last,
		})
	}
	return out
}

func formatTransports(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "標準金鑰"
	}
	var labels []string
	for _, part := range strings.Split(raw, ",") {
		switch strings.TrimSpace(part) {
		case "internal":
			labels = append(labels, "裝置內建")
		case "hybrid":
			labels = append(labels, "跨裝置")
		case "usb":
			labels = append(labels, "USB")
		case "nfc":
			labels = append(labels, "NFC")
		case "ble":
			labels = append(labels, "藍牙")
		}
	}
	if len(labels) == 0 {
		return "標準金鑰"
	}
	return strings.Join(labels, " / ")
}

func (s *Server) handleAccountHome(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	d := pageData{Title: "帳號總覽", User: &u, Section: "overview", IsAdmin: u.Role == "admin"}
	switch r.URL.Query().Get("ok") {
	case "password":
		d.Flash = "帳號密碼已更新。"
	case "unlinked":
		d.Flash = "已解除 Discord 帳號綁定。"
	case "pk_added":
		d.Flash = "已新增 Passkey，之後可直接無密碼登入。"
	case "pk_del":
		d.Flash = "已移除 Passkey。"
	}
	if r.URL.Query().Get("err") == "pk_del" {
		d.Error = "找不到這組 Passkey（可能已在其他分頁移除），未變更任何設定。"
	}
	s.populateAccountStats(u, &d)
	if hasMCP, err := s.db.UserHasMCPCalls(u.ID); err == nil {
		d.OnboardMCP = hasMCP
	}
	d.SvcVersion = s.cfg.MCPVersion
	if st, err := s.db.Stats(); err == nil {
		d.SvcCards = mapInt64(st["cards"])
		d.SvcSkills = mapInt64(st["skills"])
		d.SvcStages = mapInt64(st["stages"])
		d.SvcWaves = mapInt64(st["waves"])
		if n, ok := st["db_size_bytes"].(int64); ok {
			d.SvcDBSize = formatBytes(n)
		}
	}
	s.renderPage(w, r, http.StatusOK, tmplAccount, d)
}

// mapInt64 從 db.Stats() 的 any 值取 int64（型別視 COUNT 回傳路徑可能不同）。
func mapInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	}
	return 0
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	// 一律撤銷伺服器端 session（強制登出只是小騷擾；留下有效 session 風險更大）。
	if u, _, ok := s.sessionUser(r); ok {
		s.recordRequestLog(r, u.ID, "auth", "logout", "", "ok", 0)
	}
	for _, v := range sessionCookieValues(r) {
		_ = s.auth.DeleteSession(v)
	}
	s.clearSessionCookie(w)
	http.Redirect(w, r, "/account/login", http.StatusSeeOther)
}

func (s *Server) handleLoginForm(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.sessionUser(r); ok {
		http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
		return
	}
	if len(sessionCookieValues(r)) > 0 {
		// 帶著失效／殘留的 session cookie 進來：清掉 host-only 與 Domain 兩種
		// 變體，避免舊的同名 cookie 在登入後仍被優先送出。
		s.clearSessionCookie(w)
	}
	s.renderPage(w, r, http.StatusOK, tmplLogin, pageData{
		Title: "登入",
		Next:  safeNext(r.URL.Query().Get("next")),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		s.renderPage(w, r, http.StatusForbidden, tmplLogin, pageData{Title: "登入", Error: "表單已過期，請重新載入後再試。"})
		return
	}
	ip := s.clientIP(r)
	login := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	next := safeNext(r.PostFormValue("next"))
	ipKey := "login-ip:" + ip
	acctKey := "login-user:" + strings.ToLower(login)
	renderErr := func(status int, msg string) {
		s.renderPage(w, r, status, tmplLogin, pageData{Title: "登入", Error: msg, Next: next, Username: login})
	}
	if s.fails.Blocked(ipKey, 5, 15*time.Minute) || (login != "" && s.fails.Blocked(acctKey, 5, time.Hour)) {
		w.Header().Set("Retry-After", "900")
		renderErr(http.StatusTooManyRequests, "嘗試次數過多，請 15 分鐘後再試。")
		return
	}
	if login == "" || password == "" {
		renderErr(http.StatusBadRequest, "請輸入帳號與密碼。")
		return
	}
	u, err := s.auth.FindUserByLogin(login)
	ok := false
	if err == nil {
		ok, err = s.auth.CheckPassword(u.ID, password)
	}
	if err != nil || !ok {
		s.fails.Note(ipKey)
		s.fails.Note(acctKey)
		if u.ID > 0 {
			s.recordRequestLog(r, u.ID, "auth", "login:password", "密碼錯誤", "err", 0)
		}
		renderErr(http.StatusUnauthorized, "帳號或密碼錯誤。")
		return
	}
	if u.Status != "active" {
		s.recordRequestLog(r, u.ID, "auth", "login:password", "帳號已停用", "denied", 0)
		renderErr(http.StatusForbidden, "此帳號已停用，請聯絡管理員。")
		return
	}
	raw, err := s.auth.CreateSession(u.ID, r.UserAgent(), ip)
	if err != nil {
		s.logf("建立 session 失敗：%v", err)
		renderErr(http.StatusInternalServerError, "系統暫時無法登入，請稍後再試。")
		return
	}
	s.setSessionCookie(w, raw)
	s.recordRequestLog(r, u.ID, "auth", "login:password", "", "ok", 0)
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) handleRegisterForm(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.sessionUser(r); ok {
		http.Redirect(w, r, "/account", http.StatusSeeOther)
		return
	}
	invite := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("invite")))
	d := pageData{Title: "註冊", Invite: invite, InviteOnly: s.cfg.InviteOnly}
	// 由登入頁的 Discord 登入被導回註冊頁（InviteOnly 模式）：明確說明原因。
	if s.cfg.InviteOnly && r.URL.Query().Get("discord") == "invite" {
		d.Error = "這個 Discord 帳號尚未註冊。本服務採邀請制，請輸入邀請碼後，再按「使用 Discord 註冊」。"
	}
	s.renderPage(w, r, http.StatusOK, tmplRegister, d)
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if !s.limiter.Allow("register:"+ip, 3.0/3600, 3) {
		w.Header().Set("Retry-After", "3600")
		s.renderPage(w, r, http.StatusTooManyRequests, tmplRegister, pageData{Title: "註冊", Error: "註冊嘗試過於頻繁，請稍後再試。", InviteOnly: s.cfg.InviteOnly})
		return
	}
	if !limitForm(w, r) || !s.checkCSRF(r) {
		s.renderPage(w, r, http.StatusForbidden, tmplRegister, pageData{Title: "註冊", Error: "表單已過期，請重新載入後再試。", InviteOnly: s.cfg.InviteOnly})
		return
	}
	invite := strings.ToUpper(strings.TrimSpace(r.PostFormValue("invite")))
	username := r.PostFormValue("username")
	email := strings.TrimSpace(r.PostFormValue("email"))
	password := r.PostFormValue("password")
	inviteOnly := s.cfg.InviteOnly
	// 名稱耗盡頁（HideDiscordCta）以隱藏欄位帶回；重繪錯誤時維持隱藏 Discord
	// 按鈕，否則使用者又會被帶回必定失敗的自動建帳迴圈。
	hideDiscord := r.PostFormValue("hide_discord") == "1"
	renderErr := func(status int, msg string) {
		s.renderPage(w, r, status, tmplRegister, pageData{Title: "註冊", Error: msg, Invite: invite, Username: username, InviteOnly: inviteOnly, HideDiscordCta: hideDiscord})
	}
	if inviteOnly && invite == "" {
		renderErr(http.StatusBadRequest, "請輸入邀請碼。")
		return
	}
	if password != r.PostFormValue("password2") {
		renderErr(http.StatusBadRequest, "兩次輸入的密碼不一致。")
		return
	}
	if err := auth.ValidatePassword(password); err != nil {
		renderErr(http.StatusBadRequest, "密碼不符要求（至少 10 字元）。")
		return
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		s.logf("密碼雜湊失敗：%v", err)
		renderErr(http.StatusInternalServerError, "系統暫時無法註冊，請稍後再試。")
		return
	}
	var userID int64
	err = s.db.Tx(func(tx *sql.Tx) error {
		id, err := auth.CreateUserTx(tx, auth.CreateUserParams{Username: username, Email: email, PasswordHash: hash})
		if err != nil {
			return err
		}
		if inviteOnly {
			if err := auth.ConsumeInviteTx(tx, invite, id); err != nil {
				return err
			}
		}
		userID = id
		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidInvite):
			renderErr(http.StatusBadRequest, "邀請碼無效、已用盡或過期。")
		case errors.Is(err, auth.ErrUsernameTaken):
			renderErr(http.StatusConflict, "使用者名稱已被使用。")
		case errors.Is(err, auth.ErrEmailTaken):
			renderErr(http.StatusConflict, "email 已被使用。")
		default:
			s.logf("註冊失敗：%v", err)
			renderErr(http.StatusBadRequest, "註冊失敗，請稍後再試。")
		}
		return
	}
	s.finishSignup(w, r, userID, ip, "")
}

// finishSignup 註冊成功後：產生恢復碼、建立 session、顯示一次性恢復碼頁。
// action 是使用紀錄的動作名（空字串時依帳號是否有 Discord 綁定推導）；登入頁的
// 自動建帳以 register:discord:auto 區分，便於稽核與事後清理。
func (s *Server) finishSignup(w http.ResponseWriter, r *http.Request, userID int64, ip, action string) {
	codes, codesErr := s.auth.GenerateRecoveryCodes(userID)
	if codesErr != nil {
		s.logf("產生恢復碼失敗：%v", codesErr)
	}
	raw, err := s.auth.CreateSession(userID, r.UserAgent(), ip)
	if err != nil {
		s.logf("建立 session 失敗：%v", err)
		s.renderPage(w, r, http.StatusOK, tmplLogin, pageData{Title: "註冊成功", Flash: "帳號已建立，請登入。"})
		return
	}
	s.setSessionCookie(w, raw)
	u, _ := s.auth.FindUserByID(userID)
	if action == "" {
		if u.DiscordID != "" {
			action = "register:discord"
		} else {
			action = "register:password"
		}
	}
	detail := ""
	if u.DiscordID != "" {
		detail = "Discord ID " + u.DiscordID
	}
	s.recordRequestLog(r, u.ID, "auth", action, detail, "ok", 0)
	if codesErr != nil {
		// 不能顯示空白的恢復碼頁假裝成功：明確告知失敗並引導重新產生。
		s.renderPage(w, r, http.StatusOK, tmplMessage, pageData{
			Title:   "帳號已建立",
			User:    &u,
			Error:   "帳號已建立，但恢復碼暫時無法產生。",
			Message: "請到「帳號中心 → 恢復碼與安全」重新產生一組恢復碼並立即保存；在那之前請以目前的登入方式（Discord／密碼／Passkey）登入。",
		})
		return
	}
	d := pageData{Title: "恢復碼", User: &u, Section: "recovery", Codes: codes}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplCodes, d)
}

func (s *Server) handleTokens(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	tokens, err := s.auth.ListTokens(u.ID)
	if err != nil {
		s.logf("列出 token 失敗：%v", err)
	}
	d := pageData{Title: "API Token", User: &u, Section: "tokens", Tokens: s.buildTokenViews(tokens)}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplTokens, d)
}

func (s *Server) handleTokensPost(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		s.renderPage(w, r, http.StatusForbidden, tmplMessage, pageData{Title: "表單已過期", User: &u, Message: "請重新載入頁面後再試。"})
		return
	}
	switch r.PostFormValue("action") {
	case "create":
		name := strings.TrimSpace(r.PostFormValue("name"))
		if name == "" {
			name = "預設"
		}
		if r := []rune(name); len(r) > 64 {
			name = string(r[:64])
		}
		ttl := auth.TokenTTL
		switch r.PostFormValue("ttl") {
		case "30d":
			ttl = 30 * 24 * time.Hour
		case "90d":
			ttl = 90 * 24 * time.Hour
		case "365d":
			ttl = 365 * 24 * time.Hour
		case "never":
			ttl = -1
		default:
			if r.PostFormValue("enduring") == "1" {
				ttl = -1
			}
		}
		raw, _, err := s.auth.CreateToken(u.ID, name, ttl)
		if err != nil {
			s.logf("建立 token 失敗：%v", err)
			s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{Title: "建立失敗", User: &u, Message: "無法建立 token，請稍後再試。"})
			return
		}
		s.recordRequestLog(r, u.ID, "token", "token:create", name, "ok", 0)
		d := pageData{Title: "Token 已建立", User: &u, Section: "tokens", Token: raw, TokenName: name}
		s.populateAccountStats(u, &d)
		s.renderPage(w, r, http.StatusOK, tmplTokenCreated, d)
	case "rename":
		id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
		name := strings.TrimSpace(r.PostFormValue("name"))
		if id > 0 && name != "" {
			if err := s.auth.RenameToken(u.ID, id, name); err != nil {
				s.logf("重新命名 token 失敗：%v", err)
			} else {
				s.recordRequestLog(r, u.ID, "token", "token:rename", "id="+strconv.FormatInt(id, 10)+" → "+name, "ok", 0)
			}
		}
		http.Redirect(w, r, "/account/tokens", http.StatusSeeOther)
	case "revoke":
		id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
		if id > 0 {
			if err := s.auth.RevokeToken(u.ID, id); err != nil {
				s.logf("撤銷 token 失敗：%v", err)
			} else {
				s.recordRequestLog(r, u.ID, "token", "token:revoke", "id="+strconv.FormatInt(id, 10), "ok", 0)
			}
		}
		http.Redirect(w, r, "/account/tokens", http.StatusSeeOther)
	default:
		s.renderPage(w, r, http.StatusBadRequest, tmplMessage, pageData{Title: "未知操作", User: &u, Message: "無法辨識的表單動作。"})
	}
}

func (s *Server) handleRecovery(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	d := pageData{Title: "恢復碼與安全", User: &u, Section: "recovery"}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplRecovery, d)
}

func (s *Server) handleRecoveryPost(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		s.renderPage(w, r, http.StatusForbidden, tmplMessage, pageData{Title: "表單已過期", User: &u, Message: "請重新載入頁面後再試。"})
		return
	}
	codes, err := s.auth.GenerateRecoveryCodes(u.ID)
	if err != nil {
		s.logf("產生恢復碼失敗：%v", err)
		s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{Title: "產生失敗", User: &u, Message: "無法產生恢復碼，請稍後再試。"})
		return
	}
	s.recordRequestLog(r, u.ID, "account", "recovery:regen", "重新產生恢復碼", "ok", 0)
	d := pageData{Title: "恢復碼", User: &u, Section: "recovery", Codes: codes}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplCodes, d)
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request, u auth.User, sessionRaw string) {
	s.usage.Flush()
	kind := normalizeLogKind(r.URL.Query().Get("kind"))
	// 保留期為 30 天；用量視窗以 SGT 日曆日計（今天往前 29 天），無呼叫日自然缺席。
	since := time.Now().In(sgt).AddDate(0, 0, -29).Format("2006-01-02")
	daily, _ := s.db.ListUsageDaily(u.ID, since, 30)
	logs, _ := s.db.ListUserLogs(u.ID, kind, 100)
	topSince := time.Now().UTC().AddDate(0, 0, -29).Format(time.RFC3339)
	tops, _ := s.db.TopUserActions(u.ID, "mcp", topSince, 5)
	stat, _ := s.db.MCPStatsFor(u.ID, topSince)
	d := pageData{
		Title:    "使用紀錄與日誌",
		User:     &u,
		Section:  "logs",
		LogKind:  kind,
		Daily:    daily,
		Logs:     buildLogViews(logs),
		TopTools: buildTopTools(tops),
		MCPTotal: stat.Total,
		MCPOK:    stat.OK,
		MCPAvgMS: stat.AvgMS,
	}
	if stat.Total > 0 {
		d.MCPSuccessPct = int(stat.OK * 100 / stat.Total)
	}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplLogs, d)
}

// handleSessions 顯示 Passkey 管理與作用中的登入工作階段（可逐筆撤銷）。
func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request, u auth.User, sessionRaw string) {
	sessions, _ := s.auth.ListSessions(u.ID)
	d := pageData{
		Title:    "Passkey 與工作階段",
		User:     &u,
		Section:  "sessions",
		Sessions: buildSessionViews(sessions, auth.SessionHash(sessionRaw)),
	}
	switch r.URL.Query().Get("ok") {
	case "sessions":
		d.Flash = "已撤銷指定的工作階段。"
	case "pk_added":
		d.Flash = "已新增 Passkey，之後可直接無密碼登入。"
	case "pk_del":
		d.Flash = "已移除 Passkey。"
	}
	if r.URL.Query().Get("err") == "session" {
		d.Error = "找不到該工作階段，或那是你目前的登入（請改用登出）。"
	}
	if r.URL.Query().Get("err") == "pk_del" {
		d.Error = "找不到這組 Passkey（可能已在其他分頁移除），未變更任何設定。"
	}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplSessions, d)
}

// handleSessionRevoke 撤銷單一工作階段（id）或其他全部工作階段（mode=others）。
func (s *Server) handleSessionRevoke(w http.ResponseWriter, r *http.Request, u auth.User, sessionRaw string) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if sessionRaw == "" {
		http.Redirect(w, r, "/account/login", http.StatusSeeOther)
		return
	}
	if r.PostFormValue("mode") == "others" {
		n, err := s.auth.DeleteOtherSessions(u.ID, sessionRaw)
		if err != nil {
			s.logf("撤銷其他工作階段失敗：%v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		s.recordRequestLog(r, u.ID, "account", "session:revoke_others", fmt.Sprintf("撤銷 %d 個", n), "ok", 0)
		http.Redirect(w, r, "/account/sessions?ok=sessions", http.StatusSeeOther)
		return
	}
	id := strings.TrimSpace(r.PostFormValue("id"))
	if id == "" || id == auth.SessionHash(sessionRaw) {
		http.Redirect(w, r, "/account/sessions?err=session", http.StatusSeeOther)
		return
	}
	if err := s.auth.DeleteSessionByOwner(u.ID, id); err != nil {
		s.logf("撤銷工作階段失敗：%v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	detail := id
	if len(detail) > 8 {
		detail = detail[:8]
	}
	s.recordRequestLog(r, u.ID, "account", "session:revoke", "id="+detail+"…", "ok", 0)
	http.Redirect(w, r, "/account/sessions?ok=sessions", http.StatusSeeOther)
}

// handleNotes 顯示使用者的私人 MCP 筆記（q 搜尋、kind 篩選、每頁 20 則）。
func (s *Server) handleNotes(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	const perPage = 20
	total, _ := s.db.CountAgentNotesFor(u.ID, q, kind)
	pages := (total + perPage - 1) / perPage
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	notes, _ := s.db.ListAgentNotesFor(u.ID, q, kind, perPage, (page-1)*perPage)
	kinds, _ := s.db.NoteKindCountsFor(u.ID)
	var promoted []db.AgentNote
	if u.Role == "admin" {
		promoted, _ = s.db.ListPromotedNotesFor(u.ID, 20)
	}
	pageURL := func(n int) string {
		v := url.Values{}
		if q != "" {
			v.Set("q", q)
		}
		if kind != "" {
			v.Set("kind", kind)
		}
		if n > 1 {
			v.Set("page", strconv.Itoa(n))
		}
		if enc := v.Encode(); enc != "" {
			return "/account/notes?" + enc
		}
		return "/account/notes"
	}
	d := pageData{
		Title:     "我的筆記",
		User:      &u,
		Section:   "notes",
		Notes:     buildNoteViews(notes),
		Promoted:  buildNoteViews(promoted),
		NoteKinds: kinds,
		NoteQuery: q,
		NoteKind:  kind,
		NotePage:  page,
		NotePages: pages,
		NoteTotal: total,
	}
	if page > 1 {
		d.NotePrev = pageURL(page - 1)
	}
	if page < pages {
		d.NoteNext = pageURL(page + 1)
	}
	switch r.URL.Query().Get("ok") {
	case "deleted":
		d.Flash = "筆記已刪除，Agent 之後不會再召回它。"
	case "promoted":
		d.Flash = "筆記已發布到共享知識層，所有使用者的 Agent 都能召回。"
	case "demoted":
		d.Flash = "筆記已還原為你的私人筆記。"
	}
	switch r.URL.Query().Get("err") {
	case "delete":
		d.Error = "找不到該筆記，可能已在其他分頁刪除。"
	case "promote":
		d.Error = "無法發布該筆記（僅能發布自己的私人筆記）。"
	case "demote":
		d.Error = "無法還原該筆記（僅能還原由你發布的筆記）。"
	}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplNotes, d)
}

// handleNotesPost 管理私人筆記：刪除，或（管理員）發布到共用層／還原。
func (s *Server) handleNotesPost(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	id, _ := strconv.Atoi(strings.TrimSpace(r.PostFormValue("id")))
	action := r.PostFormValue("action")
	switch action {
	case "promote", "demote":
		if u.Role != "admin" {
			s.renderPage(w, r, http.StatusForbidden, tmplMessage, pageData{Title: "權限不足", User: &u, Error: "此操作僅限伺服器管理員。"})
			return
		}
		var err error
		if action == "promote" {
			err = s.db.PromoteNote(u.ID, id)
		} else {
			err = s.db.DemoteNote(id)
		}
		if err != nil {
			s.logf("%s 筆記失敗：%v", action, err)
			http.Redirect(w, r, "/account/notes?err="+action, http.StatusSeeOther)
			return
		}
		s.recordRequestLog(r, u.ID, "account", "note:"+action, "id="+strconv.Itoa(id), "ok", 0)
		http.Redirect(w, r, "/account/notes?ok="+action+"d", http.StatusSeeOther)
	default:
		ok, err := s.db.DeleteAgentNoteFor(u.ID, id)
		if err != nil {
			s.logf("刪除筆記失敗：%v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if !ok {
			http.Redirect(w, r, "/account/notes?err=delete", http.StatusSeeOther)
			return
		}
		s.recordRequestLog(r, u.ID, "account", "note:delete", "id="+strconv.Itoa(id), "ok", 0)
		http.Redirect(w, r, "/account/notes?ok=deleted", http.StatusSeeOther)
	}
}

func (s *Server) handleAdminLogs(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	if u.Role != "admin" {
		s.renderPage(w, r, http.StatusForbidden, tmplMessage, pageData{Title: "權限不足", User: &u, Error: "此頁面僅限伺服器管理員檢視。"})
		return
	}
	s.usage.Flush()
	kind := normalizeLogKind(r.URL.Query().Get("kind"))
	filterUser, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("user")), 10, 64)
	if filterUser < 0 {
		filterUser = 0
	}
	day := s.now().In(sgt).Format("2006-01-02")
	users, _ := s.db.AdminUserSummaries(day)
	logs, _ := s.db.ListUserLogs(filterUser, kind, 150)
	d := pageData{
		Title:        "管理員全站日誌",
		User:         &u,
		Section:      "admin",
		LogKind:      kind,
		FilterUserID: filterUser,
		AdminUsers:   buildAdminUserViews(users),
		Logs:         buildLogViews(logs),
	}
	switch r.URL.Query().Get("ok") {
	case "disable":
		d.Flash = "帳號已停用，該使用者的 session 與 token 已全部失效。"
	case "enable":
		d.Flash = "帳號已重新啟用。"
	case "revoke_tokens":
		d.Flash = "已撤銷該使用者的全部 API Token。"
	}
	switch r.URL.Query().Get("err") {
	case "confirm":
		d.Error = "確認字串與使用者名稱不符，未執行任何操作。"
	case "self":
		d.Error = "不能停用自己的帳號。"
	case "notfound":
		d.Error = "找不到該使用者。"
	case "internal":
		d.Error = "操作失敗，請稍後再試。"
	}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplAdmin, d)
}

func normalizeLogKind(raw string) string {
	switch strings.TrimSpace(raw) {
	case "mcp", "auth", "passkey", "token", "account":
		return strings.TrimSpace(raw)
	default:
		return "all"
	}
}

func shortTimestamp(ts string) string {
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		return t.In(sgt).Format("01-02 15:04:05")
	}
	return ts
}

func buildSessionViews(list []auth.SessionInfo, currentID string) []sessionView {
	out := make([]sessionView, 0, len(list))
	for _, s := range list {
		lastSeen := shortTimestamp(s.LastSeenAt)
		if strings.TrimSpace(s.LastSeenAt) == "" {
			lastSeen = "—"
		}
		out = append(out, sessionView{
			ID:        s.ID,
			CreatedAt: shortTimestamp(s.CreatedAt),
			ExpiresAt: shortTimestamp(s.ExpiresAt),
			LastSeen:  lastSeen,
			IP:        s.IP,
			UserAgent: s.UserAgent,
			Device:    deviceLabel(s.UserAgent),
			Current:   s.ID != "" && s.ID == currentID,
		})
	}
	return out
}

// deviceLabel 由 User-Agent 粗分瀏覽器與作業系統，方便辨識裝置。
func deviceLabel(ua string) string {
	low := strings.ToLower(ua)
	osName := ""
	switch {
	case strings.Contains(low, "iphone"):
		osName = "iPhone"
	case strings.Contains(low, "ipad"):
		osName = "iPad"
	case strings.Contains(low, "android"):
		osName = "Android"
	case strings.Contains(low, "windows"):
		osName = "Windows"
	case strings.Contains(low, "mac os"), strings.Contains(low, "macintosh"):
		osName = "macOS"
	case strings.Contains(low, "linux"):
		osName = "Linux"
	}
	browser := ""
	switch {
	case strings.Contains(low, "edg/"):
		browser = "Edge"
	case strings.Contains(low, "firefox/"):
		browser = "Firefox"
	case strings.Contains(low, "chrome/"), strings.Contains(low, "crios/"):
		browser = "Chrome"
	case strings.Contains(low, "safari/"):
		browser = "Safari"
	}
	switch {
	case osName != "" && browser != "":
		return browser + " · " + osName
	case osName != "":
		return osName
	case browser != "":
		return browser
	default:
		return "未知裝置"
	}
}

func buildNoteViews(list []db.AgentNote) []noteView {
	out := make([]noteView, 0, len(list))
	for _, n := range list {
		out = append(out, noteView{AgentNote: n, Updated: shortTimestamp(n.UpdatedAt)})
	}
	return out
}

func buildTopTools(list []db.ActionCount) []topTool {
	out := make([]topTool, 0, len(list))
	var max int64
	for _, a := range list {
		if a.Count > max {
			max = a.Count
		}
	}
	for _, a := range list {
		pct := 0
		if max > 0 {
			pct = int(a.Count * 100 / max)
			if pct < 3 {
				pct = 3
			}
		}
		out = append(out, topTool{Action: a.Action, Count: a.Count, Pct: pct})
	}
	return out
}

func buildLogViews(list []db.UserLog) []logView {
	out := make([]logView, 0, len(list))
	for _, l := range list {
		kindLabel := l.Kind
		switch l.Kind {
		case "mcp":
			kindLabel = "MCP"
		case "auth":
			kindLabel = "登入"
		case "passkey":
			kindLabel = "Passkey"
		case "token":
			kindLabel = "Token"
		case "account":
			kindLabel = "帳號"
		case "admin":
			kindLabel = "管理"
		}
		statusLabel, statusClass := "成功", "ok"
		switch l.Status {
		case "err":
			statusLabel, statusClass = "失敗", "warn"
		case "denied":
			statusLabel, statusClass = "拒絕", "err"
		}
		latency := "—"
		if l.LatencyMS > 0 {
			latency = strconv.FormatInt(l.LatencyMS, 10) + " ms"
		}
		out = append(out, logView{
			ID:          l.ID,
			Username:    l.Username,
			TimeLabel:   shortTimestamp(l.TS),
			Kind:        l.Kind,
			KindLabel:   kindLabel,
			Action:      l.Action,
			Detail:      l.Detail,
			IP:          l.IP,
			UserAgent:   l.UserAgent,
			StatusLabel: statusLabel,
			StatusClass: statusClass,
			Latency:     latency,
		})
	}
	return out
}

func buildAdminUserViews(list []db.AdminUserSummary) []adminUserView {
	out := make([]adminUserView, 0, len(list))
	for _, u := range list {
		last := "—"
		if u.LastActivity != "" {
			last = shortTimestamp(u.LastActivity)
		}
		out = append(out, adminUserView{
			ID:           u.ID,
			Username:     u.Username,
			Role:         u.Role,
			Status:       u.Status,
			TodayCalls:   u.TodayCalls,
			NoteCount:    u.NoteCount,
			ActiveTokens: u.ActiveTokens,
			PasskeyCount: u.PasskeyCount,
			LastActivity: last,
			LastIP:       u.LastIP,
			CheckupBound: u.CheckupBound,
			CheckupSync:  shortTimestamp(u.CheckupSync),
		})
	}
	return out
}

func (s *Server) handleResetForm(w http.ResponseWriter, r *http.Request) {
	s.renderPage(w, r, http.StatusOK, tmplReset, pageData{Title: "重設密碼"})
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if !s.limiter.Allow("reset:"+ip, 3.0/3600, 3) {
		w.Header().Set("Retry-After", "3600")
		s.renderPage(w, r, http.StatusTooManyRequests, tmplReset, pageData{Title: "重設密碼", Error: "嘗試次數過多，請稍後再試。"})
		return
	}
	if !limitForm(w, r) || !s.checkCSRF(r) {
		s.renderPage(w, r, http.StatusForbidden, tmplReset, pageData{Title: "重設密碼", Error: "表單已過期，請重新載入後再試。"})
		return
	}
	username := strings.TrimSpace(r.PostFormValue("username"))
	code := r.PostFormValue("code")
	password := r.PostFormValue("password")
	renderErr := func(status int, msg string) {
		s.renderPage(w, r, status, tmplReset, pageData{Title: "重設密碼", Error: msg, Username: username})
	}
	if password != r.PostFormValue("password2") {
		renderErr(http.StatusBadRequest, "兩次輸入的密碼不一致。")
		return
	}
	if err := auth.ValidatePassword(password); err != nil {
		renderErr(http.StatusBadRequest, "新密碼不符要求（至少 10 字元）。")
		return
	}
	if err := s.auth.ResetPasswordWithRecovery(username, code, password); err != nil {
		if errors.Is(err, auth.ErrUserDisabled) {
			renderErr(http.StatusForbidden, "此帳號已停用，請聯絡管理員。")
			return
		}
		renderErr(http.StatusUnauthorized, "使用者名稱或恢復碼錯誤，或恢復碼已使用。")
		return
	}
	if u, err := s.auth.FindUserByLogin(username); err == nil {
		s.recordRequestLog(r, u.ID, "account", "password:reset", "恢復碼重設密碼", "ok", 0)
	}
	s.renderPage(w, r, http.StatusOK, tmplLogin, pageData{Title: "登入", Flash: "密碼已重設，所有舊登入與 token 已失效，請以新密碼登入。"})
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	notes, err := s.db.NotesForExport(u.ID)
	if err != nil {
		s.logf("匯出筆記失敗：%v", err)
		writeJSONError(w, http.StatusInternalServerError, "internal", "匯出失敗")
		return
	}
	s.usage.Flush()
	tokens, _ := s.auth.ListTokens(u.ID)
	passkeys, _ := s.auth.ListPasskeys(u.ID)
	logs, _ := s.db.ListUserLogs(u.ID, "all", 500)
	s.recordRequestLog(r, u.ID, "account", "data:export", "匯出 JSON", "ok", 0)
	payload := map[string]any{
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"user":        u,
		"tokens":      tokens,
		"passkeys":    passkeys,
		"notes":       notes,
		"logs":        logs,
	}
	// 健檢綁定只匯出 UID 與時戳；token 密文與明文都不出現在匯出檔。
	if b, err := s.db.GetCheckupBinding(u.ID); err == nil && b != nil {
		payload["checkup"] = map[string]any{
			"uid":          b.UID,
			"bound_at":     b.BoundAt,
			"last_sync_at": b.LastSyncAt,
		}
	}
	name := sanitizeFilename(u.Username)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="tos-notes-`+name+`.json"`)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(payload)
}

func sanitizeFilename(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "user"
	}
	return b.String()
}

func (s *Server) handleDeleteForm(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	d := pageData{Title: "刪除帳號", User: &u, Section: "delete"}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplDelete, d)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		d := pageData{Title: "刪除帳號", User: &u, Section: "delete", Error: "表單已過期，請重新載入後再試。"}
		s.populateAccountStats(u, &d)
		s.renderPage(w, r, http.StatusForbidden, tmplDelete, d)
		return
	}
	if !strings.EqualFold(strings.TrimSpace(r.PostFormValue("confirm")), u.Username) {
		d := pageData{Title: "刪除帳號", User: &u, Section: "delete", Error: "輸入的名稱與帳號不符，未刪除任何資料。"}
		s.populateAccountStats(u, &d)
		s.renderPage(w, r, http.StatusBadRequest, tmplDelete, d)
		return
	}
	// 先把非同步日誌佇列落盤，避免刪帳後背景 writer 仍寫回已刪使用者的日誌列。
	if s.usage != nil {
		s.usage.Flush()
	}
	// 健檢綁定與（若無其他帳號共用）背包快照一併刪除。
	checkupUID, _ := s.db.DeleteCheckupBindingsForUser(u.ID)
	if err := s.auth.DeleteAccount(u.ID); err != nil {
		s.logf("刪除帳號失敗：%v", err)
		s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{Title: "刪除失敗", User: &u, Message: "刪除時發生錯誤，請稍後再試或聯絡管理員。"})
		return
	}
	if checkupUID > 0 {
		if n, _ := s.db.CountCheckupBindingsForUID(checkupUID); n == 0 {
			_ = s.db.DeleteCheckupSnapshot(checkupUID)
		}
	}
	s.clearSessionCookie(w)
	s.renderPage(w, r, http.StatusOK, tmplMessage, pageData{Title: "帳號已刪除", Message: "你的帳號、token、session、恢復碼與私人筆記已永久刪除。"})
}

func (s *Server) handlePasswordPost(w http.ResponseWriter, r *http.Request, u auth.User, sessionRaw string) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		s.renderPage(w, r, http.StatusForbidden, tmplMessage, pageData{Title: "表單已過期", User: &u, Message: "請重新載入頁面後再試。"})
		return
	}
	renderErr := func(status int, msg string) {
		d := pageData{Title: "帳號總覽", User: &u, Section: "overview", IsAdmin: u.Role == "admin", Error: msg}
		s.populateAccountStats(u, &d)
		s.renderPage(w, r, status, tmplAccount, d)
	}
	if u.PasswordHash != "" {
		ok, err := s.auth.CheckPassword(u.ID, r.PostFormValue("current_password"))
		if err != nil || !ok {
			s.recordRequestLog(r, u.ID, "account", "password:change", "目前密碼錯誤", "err", 0)
			renderErr(http.StatusUnauthorized, "目前密碼不正確。")
			return
		}
	}
	pw := r.PostFormValue("password")
	if pw != r.PostFormValue("password2") {
		renderErr(http.StatusBadRequest, "兩次輸入的新密碼不一致。")
		return
	}
	if err := s.auth.SetPassword(u.ID, pw); err != nil {
		renderErr(http.StatusBadRequest, "新密碼不符要求（至少 10 字元）。")
		return
	}
	act := "password:set"
	if u.PasswordHash != "" {
		act = "password:change"
	}
	s.recordRequestLog(r, u.ID, "account", act, "", "ok", 0)
	// 改密碼視同憑證輪換：撤銷所有既有 session（含其他裝置），再替目前瀏覽器建立新 session。
	if err := s.auth.DeleteAllSessions(u.ID); err != nil {
		s.logf("改密碼後撤銷 sessions 失敗 user=%d：%v", u.ID, err)
	}
	if newSess, err := s.auth.CreateSession(u.ID, r.UserAgent(), s.clientIP(r)); err == nil {
		s.setSessionCookie(w, newSess)
	}
	http.Redirect(w, r, "/account?ok=password", http.StatusSeeOther)
}

func (s *Server) handleDiscordUnlink(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		s.renderPage(w, r, http.StatusForbidden, tmplMessage, pageData{Title: "表單已過期", User: &u, Message: "請重新載入頁面後再試。"})
		return
	}
	if u.PasswordHash == "" {
		d := pageData{Title: "帳號總覽", User: &u, Section: "overview", IsAdmin: u.Role == "admin", Error: "僅透過 Discord 登入的帳號須先設定密碼，才能解除 Discord 綁定。"}
		s.populateAccountStats(u, &d)
		s.renderPage(w, r, http.StatusBadRequest, tmplAccount, d)
		return
	}
	if err := s.auth.SetDiscordID(u.ID, ""); err != nil {
		s.logf("解除綁定 Discord 失敗：%v", err)
		s.recordRequestLog(r, u.ID, "account", "discord:unlink", "失敗", "err", 0)
		s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{Title: "操作失敗", User: &u, Message: "無法解除 Discord 綁定，請稍後再試。"})
		return
	}
	s.recordRequestLog(r, u.ID, "account", "discord:unlink", "", "ok", 0)
	http.Redirect(w, r, "/account?ok=unlinked", http.StatusSeeOther)
}

// handleAdminPost 管理員操作：停用／啟用帳號、撤銷某使用者的全部 Token。
// 所有操作都要求輸入目標使用者名稱作為確認，並寫入 user_logs。
func (s *Server) handleAdminPost(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	if u.Role != "admin" {
		s.renderPage(w, r, http.StatusForbidden, tmplMessage, pageData{Title: "權限不足", User: &u, Error: "此操作僅限伺服器管理員。"})
		return
	}
	if !limitForm(w, r) || !s.checkCSRF(r) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	targetID, _ := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("user_id")), 10, 64)
	target, err := s.auth.FindUserByID(targetID)
	if err != nil {
		http.Redirect(w, r, "/account/admin?err=notfound", http.StatusSeeOther)
		return
	}
	confirm := strings.TrimPrefix(strings.TrimSpace(r.PostFormValue("confirm")), "@")
	if !strings.EqualFold(confirm, target.Username) {
		http.Redirect(w, r, "/account/admin?err=confirm", http.StatusSeeOther)
		return
	}
	action := r.PostFormValue("action")
	switch action {
	case "disable", "enable":
		if target.ID == u.ID && action == "disable" {
			http.Redirect(w, r, "/account/admin?err=self", http.StatusSeeOther)
			return
		}
		status := "active"
		if action == "disable" {
			status = "disabled"
		}
		if err := s.auth.SetStatus(target.ID, status); err != nil {
			s.logf("設定帳號狀態失敗：%v", err)
			http.Redirect(w, r, "/account/admin?err=internal", http.StatusSeeOther)
			return
		}
		s.recordRequestLog(r, u.ID, "account", "admin:"+action, "@"+target.Username, "ok", 0)
		http.Redirect(w, r, "/account/admin?ok="+action, http.StatusSeeOther)
	case "revoke_tokens":
		if err := s.auth.RevokeAllTokens(target.ID); err != nil {
			s.logf("撤銷全部 token 失敗：%v", err)
			http.Redirect(w, r, "/account/admin?err=internal", http.StatusSeeOther)
			return
		}
		s.recordRequestLog(r, u.ID, "account", "admin:revoke_tokens", "@"+target.Username, "ok", 0)
		http.Redirect(w, r, "/account/admin?ok=revoke_tokens", http.StatusSeeOther)
	default:
		s.renderPage(w, r, http.StatusBadRequest, tmplMessage, pageData{Title: "未知操作", User: &u, Message: "無法辨識的表單動作。"})
	}
}
