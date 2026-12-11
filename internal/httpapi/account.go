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
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/auth"
)

const (
	sessCookie = "tos_sess"
	csrfCookie = "tos_csrf"
	formLimit  = 64 << 10
)

type sessionHandler func(w http.ResponseWriter, r *http.Request, u auth.User, sessionRaw string)

// sessionUser 從 cookie 解出目前使用者；失敗回 ok=false。
func (s *Server) sessionUser(r *http.Request) (auth.User, string, bool) {
	c, err := r.Cookie(sessCookie)
	if err != nil || c.Value == "" {
		return auth.User{}, "", false
	}
	u, err := s.auth.ResolveSession(c.Value)
	if err != nil {
		return auth.User{}, "", false
	}
	return u, c.Value, true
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
		Name: sessCookie, Value: raw, Path: "/",
		MaxAge:   int(auth.SessionTTL / time.Second),
		HttpOnly: true, Secure: !s.cfg.CookieInsecure, SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: sessCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: !s.cfg.CookieInsecure, SameSite: http.SameSiteLaxMode,
	})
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
		Name: csrfCookie, Value: v, Path: "/", MaxAge: 86400,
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

// limitForm 限制表單 body 大小並解析（CSRF 檢查前必須先解析）。
func limitForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	return r.ParseForm() == nil
}

func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/account") ||
		strings.HasPrefix(next, "/account/login") || strings.HasPrefix(next, "/account/logout") ||
		strings.HasPrefix(next, "/account/register") {
		return "/account"
	}
	return next
}

func (s *Server) handleAccountHome(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	count, bytes, _ := s.db.NoteUsageFor(u.ID)
	tokens, _ := s.auth.ListTokens(u.ID)
	s.renderPage(w, r, http.StatusOK, tmplAccount, pageData{
		Title: "帳號", User: &u,
		NoteCount: count, NoteBytes: bytes, TokenCount: len(tokens),
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	_ = limitForm(w, r)
	// 一律撤銷伺服器端 session（強制登出只是小騷擾；留下有效 session 風險更大）。
	if c, err := r.Cookie(sessCookie); err == nil && c.Value != "" {
		_ = s.auth.DeleteSession(c.Value)
	}
	s.clearSessionCookie(w)
	http.Redirect(w, r, "/account/login", http.StatusSeeOther)
}

func (s *Server) handleLoginForm(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.sessionUser(r); ok {
		http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
		return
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
		renderErr(http.StatusUnauthorized, "帳號或密碼錯誤。")
		return
	}
	if u.Status != "active" {
		renderErr(http.StatusForbidden, "此帳號已停用。")
		return
	}
	raw, err := s.auth.CreateSession(u.ID, r.UserAgent(), ip)
	if err != nil {
		s.logf("建立 session 失敗：%v", err)
		renderErr(http.StatusInternalServerError, "系統暫時無法登入，請稍後再試。")
		return
	}
	s.setSessionCookie(w, raw)
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) handleRegisterForm(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.sessionUser(r); ok {
		http.Redirect(w, r, "/account", http.StatusSeeOther)
		return
	}
	invite := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("invite")))
	s.renderPage(w, r, http.StatusOK, tmplRegister, pageData{Title: "註冊", Invite: invite})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if !s.limiter.Allow("register:"+ip, 3.0/3600, 3) {
		w.Header().Set("Retry-After", "3600")
		s.renderPage(w, r, http.StatusTooManyRequests, tmplRegister, pageData{Title: "註冊", Error: "註冊嘗試過於頻繁，請稍後再試。"})
		return
	}
	if !limitForm(w, r) || !s.checkCSRF(r) {
		s.renderPage(w, r, http.StatusForbidden, tmplRegister, pageData{Title: "註冊", Error: "表單已過期，請重新載入後再試。"})
		return
	}
	invite := strings.ToUpper(strings.TrimSpace(r.PostFormValue("invite")))
	username := r.PostFormValue("username")
	email := strings.TrimSpace(r.PostFormValue("email"))
	password := r.PostFormValue("password")
	renderErr := func(status int, msg string) {
		s.renderPage(w, r, status, tmplRegister, pageData{Title: "註冊", Error: msg, Invite: invite, Username: username})
	}
	if invite == "" {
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
		if err := auth.ConsumeInviteTx(tx, invite, id); err != nil {
			return err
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
	s.finishSignup(w, r, userID, ip)
}

// finishSignup 註冊成功後：產生恢復碼、建立 session、顯示一次性恢復碼頁。
func (s *Server) finishSignup(w http.ResponseWriter, r *http.Request, userID int64, ip string) {
	codes, err := s.auth.GenerateRecoveryCodes(userID)
	if err != nil {
		s.logf("產生恢復碼失敗：%v", err)
	}
	raw, err := s.auth.CreateSession(userID, r.UserAgent(), ip)
	if err != nil {
		s.logf("建立 session 失敗：%v", err)
		s.renderPage(w, r, http.StatusOK, tmplLogin, pageData{Title: "註冊成功", Flash: "帳號已建立，請登入。"})
		return
	}
	s.setSessionCookie(w, raw)
	u, _ := s.auth.FindUserByID(userID)
	s.renderPage(w, r, http.StatusOK, tmplCodes, pageData{Title: "恢復碼", User: &u, Codes: codes})
}

func (s *Server) handleTokens(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	tokens, err := s.auth.ListTokens(u.ID)
	if err != nil {
		s.logf("列出 token 失敗：%v", err)
	}
	s.renderPage(w, r, http.StatusOK, tmplTokens, pageData{Title: "API Token", User: &u, Tokens: tokens})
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
		if r.PostFormValue("enduring") == "1" {
			ttl = -1 // 永久
		}
		raw, _, err := s.auth.CreateToken(u.ID, name, ttl)
		if err != nil {
			s.logf("建立 token 失敗：%v", err)
			s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{Title: "建立失敗", User: &u, Message: "無法建立 token，請稍後再試。"})
			return
		}
		s.renderPage(w, r, http.StatusOK, tmplTokenCreated, pageData{Title: "Token 已建立", User: &u, Token: raw})
	case "revoke":
		id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
		if id > 0 {
			if err := s.auth.RevokeToken(u.ID, id); err != nil {
				s.logf("撤銷 token 失敗：%v", err)
			}
		}
		http.Redirect(w, r, "/account/tokens", http.StatusSeeOther)
	default:
		s.renderPage(w, r, http.StatusBadRequest, tmplMessage, pageData{Title: "未知操作", User: &u, Message: "無法辨識的表單動作。"})
	}
}

func (s *Server) handleRecovery(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	s.renderPage(w, r, http.StatusOK, tmplRecovery, pageData{Title: "恢復碼", User: &u})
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
	s.renderPage(w, r, http.StatusOK, tmplCodes, pageData{Title: "恢復碼", User: &u, Codes: codes})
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
		renderErr(http.StatusUnauthorized, "使用者名稱或恢復碼錯誤，或恢復碼已使用。")
		return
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
	tokens, _ := s.auth.ListTokens(u.ID)
	payload := map[string]any{
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"user":        u,
		"tokens":      tokens,
		"notes":       notes,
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
	s.renderPage(w, r, http.StatusOK, tmplDelete, pageData{Title: "刪除帳號", User: &u})
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		s.renderPage(w, r, http.StatusForbidden, tmplDelete, pageData{Title: "刪除帳號", User: &u, Error: "表單已過期，請重新載入後再試。"})
		return
	}
	if !strings.EqualFold(strings.TrimSpace(r.PostFormValue("confirm")), u.Username) {
		s.renderPage(w, r, http.StatusBadRequest, tmplDelete, pageData{Title: "刪除帳號", User: &u, Error: "輸入的名稱與帳號不符，未刪除任何資料。"})
		return
	}
	if err := s.auth.DeleteAccount(u.ID); err != nil {
		s.logf("刪除帳號失敗：%v", err)
		s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{Title: "刪除失敗", User: &u, Message: "刪除時發生錯誤，請稍後再試或聯絡管理員。"})
		return
	}
	s.clearSessionCookie(w)
	s.renderPage(w, r, http.StatusOK, tmplMessage, pageData{Title: "帳號已刪除", Message: "你的帳號、token、session、恢復碼與私人筆記已永久刪除。"})
}
