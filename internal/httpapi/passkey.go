package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	pkSessCookie     = "tos_pk_sess"
	pkChallengeTTL   = 5 * time.Minute
	pkMaxPending     = 2048
	pkBeginBodyLimit = 16 << 10
	pkCookiePath     = "/account/passkey"
)

type passkeyEntry struct {
	kind    string // "register" | "login"
	userID  int64
	name    string
	session webauthn.SessionData
	expires time.Time
}

type passkeyStore struct {
	mu    sync.Mutex
	items map[string]passkeyEntry
	now   func() time.Time
}

func newPasskeyStore(now func() time.Time) *passkeyStore {
	return &passkeyStore{
		items: make(map[string]passkeyEntry),
		now:   now,
	}
}

func (p *passkeyStore) put(e passkeyEntry) (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	sid := base64.RawURLEncoding.EncodeToString(b)

	now := p.now()
	e.expires = now.Add(pkChallengeTTL)

	p.mu.Lock()
	defer p.mu.Unlock()
	for k, v := range p.items {
		if !v.expires.After(now) {
			delete(p.items, k)
		}
	}
	// 容量上限採「淘汰最舊」而非拒絕：避免匿名流量把全域 store 灌滿後，
	// 讓所有使用者的 Passkey 登入／註冊持續拿到 429（DoS）。
	for len(p.items) >= pkMaxPending {
		var oldest string
		var oldestExp time.Time
		for k, v := range p.items {
			if oldest == "" || v.expires.Before(oldestExp) {
				oldest, oldestExp = k, v.expires
			}
		}
		delete(p.items, oldest)
	}
	p.items[sid] = e
	return sid, nil
}

// take 一次性取出並刪除待驗證的 challenge，防止重放攻擊。
func (p *passkeyStore) take(sid, wantKind string, wantUserID int64) (passkeyEntry, bool) {
	if sid == "" {
		return passkeyEntry{}, false
	}
	now := p.now()
	p.mu.Lock()
	e, ok := p.items[sid]
	if ok {
		delete(p.items, sid)
	}
	p.mu.Unlock()

	if !ok || !e.expires.After(now) || e.kind != wantKind {
		return passkeyEntry{}, false
	}
	if wantUserID != 0 && e.userID != wantUserID {
		return passkeyEntry{}, false
	}
	return e, true
}

func newWebAuthn(cfg Config, logf func(string, ...any)) *webauthn.WebAuthn {
	rpid := strings.TrimSpace(cfg.WebAuthnRPID)
	origins := append([]string(nil), cfg.WebAuthnOrigins...)

	if u, err := url.Parse(strings.TrimSpace(cfg.BaseURL)); err == nil && u.Host != "" {
		if rpid == "" {
			rpid = u.Hostname()
		}
		if len(origins) == 0 && u.Scheme != "" {
			origins = []string{u.Scheme + "://" + u.Host}
		}
	}
	if rpid == "" {
		rpid = "localhost"
	}
	if len(origins) == 0 {
		origins = []string{"http://localhost", "https://localhost"}
	}

	w, err := webauthn.New(&webauthn.Config{
		RPDisplayName: "tos-ai",
		RPID:          rpid,
		RPOrigins:     origins,
	})
	if err != nil {
		if logf != nil {
			logf("httpapi: 初始化 WebAuthn 失敗（RPID=%q origins=%v）：%v", rpid, origins, err)
		}
		return nil
	}
	return w
}

func (s *Server) setPasskeyCookie(w http.ResponseWriter, sid string) {
	http.SetCookie(w, &http.Cookie{
		Name:     pkSessCookie,
		Value:    sid,
		Path:     pkCookiePath,
		MaxAge:   int(pkChallengeTTL.Seconds()),
		HttpOnly: true,
		Secure:   !s.cfg.CookieInsecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearPasskeyCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     pkSessCookie,
		Value:    "",
		Path:     pkCookiePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   !s.cfg.CookieInsecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func writePasskeyJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writePasskeyError(w http.ResponseWriter, status int, code, msg string) {
	writePasskeyJSON(w, status, map[string]any{
		"ok":    false,
		"error": code,
		"msg":   msg,
	})
}

func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	if !s.checkCSRFHeader(r) {
		writePasskeyError(w, http.StatusForbidden, "csrf", "安全驗證失敗，請重新整理頁面後再試。")
		return
	}
	if !s.limiter.Allow("pk-ip:"+s.clientIP(r), s.cfg.IPRPS, s.cfg.IPBurst) {
		writePasskeyError(w, http.StatusTooManyRequests, "rate_limit", "嘗試過於頻繁，請稍後再試。")
		return
	}
	if s.webauthn == nil {
		writePasskeyError(w, http.StatusServiceUnavailable, "unavailable", "此伺服器尚未啟用 Passkey。")
		return
	}

	var req struct {
		Name string `json:"name"`
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, pkBeginBodyLimit)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writePasskeyError(w, http.StatusBadRequest, "bad_request", "請求格式不正確。")
			return
		}
	}

	wu, err := s.auth.LoadWebAuthnUser(u)
	if err != nil {
		s.logf("passkey register begin 讀取憑證失敗：%v", err)
		writePasskeyError(w, http.StatusInternalServerError, "internal", "無法讀取帳號資料。")
		return
	}
	if len(wu.Credentials) >= auth.MaxPasskeysPerUser {
		writePasskeyError(w, http.StatusBadRequest, "quota", "已達 Passkey 數量上限（最多 20 組）。")
		return
	}

	excludes := make([]protocol.CredentialDescriptor, 0, len(wu.Credentials))
	for _, c := range wu.Credentials {
		excludes = append(excludes, c.Descriptor())
	}

	creation, sess, err := s.webauthn.BeginRegistration(
		wu,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationPreferred,
		}),
		webauthn.WithExclusions(excludes),
	)
	if err != nil {
		s.logf("passkey BeginRegistration 失敗：%v", err)
		writePasskeyError(w, http.StatusInternalServerError, "internal", "無法建立註冊挑戰。")
		return
	}

	sid, err := s.passkeys.put(passkeyEntry{
		kind:    "register",
		userID:  u.ID,
		name:    req.Name,
		session: *sess,
	})
	if err != nil {
		writePasskeyError(w, http.StatusInternalServerError, "internal", "無法建立註冊階段。")
		return
	}

	s.setPasskeyCookie(w, sid)
	writePasskeyJSON(w, http.StatusOK, creation)
}

func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	// 一次性 challenge cookie 在讀取後立即清除（必須早於 WriteHeader，故不能 defer）。
	if !s.checkCSRFHeader(r) {
		writePasskeyError(w, http.StatusForbidden, "csrf", "安全驗證失敗，請重新整理頁面後再試。")
		return
	}
	if s.webauthn == nil {
		writePasskeyError(w, http.StatusServiceUnavailable, "unavailable", "此伺服器尚未啟用 Passkey。")
		return
	}

	c, err := r.Cookie(pkSessCookie)
	if err != nil {
		writePasskeyError(w, http.StatusBadRequest, "session", "Passkey 建立階段已逾期，請重試。")
		return
	}
	s.clearPasskeyCookie(w)
	entry, ok := s.passkeys.take(c.Value, "register", u.ID)
	if !ok {
		writePasskeyError(w, http.StatusBadRequest, "session", "Passkey 建立階段無效或已逾期，請重試。")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	wu, err := s.auth.LoadWebAuthnUser(u)
	if err != nil {
		writePasskeyError(w, http.StatusInternalServerError, "internal", "無法讀取帳號資料。")
		return
	}

	cred, err := s.webauthn.FinishRegistration(wu, entry.session, r)
	if err != nil {
		writePasskeyError(w, http.StatusBadRequest, "verify", "裝置憑證驗證未通過，請再試一次。")
		return
	}

	id, err := s.auth.AddPasskey(u.ID, entry.name, cred)
	if err != nil {
		if errors.Is(err, auth.ErrTooManyPasskeys) {
			writePasskeyError(w, http.StatusBadRequest, "quota", "已達 Passkey 數量上限（最多 20 組）。")
			return
		}
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writePasskeyError(w, http.StatusConflict, "duplicate", "此裝置的 Passkey 已綁定於本服務。")
			return
		}
		s.logf("AddPasskey 失敗：%v", err)
		writePasskeyError(w, http.StatusInternalServerError, "internal", "儲存 Passkey 失敗。")
		return
	}

	writePasskeyJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"id":       id,
		"redirect": "/account?ok=pk_added#passkeys",
	})
	s.recordRequestLog(r, u.ID, "passkey", "passkey:add", entry.name, "ok", 0)
}

func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRFHeader(r) {
		writePasskeyError(w, http.StatusForbidden, "csrf", "安全驗證失敗，請重新整理頁面後再試。")
		return
	}
	ip := s.clientIP(r)
	ipKey := "login-ip:" + ip
	if !s.limiter.Allow("pk-ip:"+ip, s.cfg.IPRPS, s.cfg.IPBurst) || s.fails.Blocked(ipKey, 5, 15*time.Minute) {
		writePasskeyError(w, http.StatusTooManyRequests, "rate_limit", "嘗試過於頻繁，請稍後再試。")
		return
	}
	if s.webauthn == nil {
		writePasskeyError(w, http.StatusServiceUnavailable, "unavailable", "此伺服器尚未啟用 Passkey。")
		return
	}

	assertion, sess, err := s.webauthn.BeginDiscoverableLogin(
		webauthn.WithUserVerification(protocol.VerificationPreferred),
	)
	if err != nil {
		s.logf("passkey BeginDiscoverableLogin 失敗：%v", err)
		writePasskeyError(w, http.StatusInternalServerError, "internal", "無法啟動 Passkey 登入。")
		return
	}

	sid, err := s.passkeys.put(passkeyEntry{
		kind:    "login",
		session: *sess,
	})
	if err != nil {
		writePasskeyError(w, http.StatusInternalServerError, "internal", "無法建立登入挑戰。")
		return
	}

	s.setPasskeyCookie(w, sid)
	writePasskeyJSON(w, http.StatusOK, assertion)
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	// 一次性 challenge cookie 在讀取後立即清除（必須早於 WriteHeader，故不能 defer）。
	if !s.checkCSRFHeader(r) {
		writePasskeyError(w, http.StatusForbidden, "csrf", "安全驗證失敗，請重新整理頁面後再試。")
		return
	}
	ip := s.clientIP(r)
	ipKey := "login-ip:" + ip
	if !s.limiter.Allow("pk-ip:"+ip, s.cfg.IPRPS, s.cfg.IPBurst) || s.fails.Blocked(ipKey, 5, 15*time.Minute) {
		writePasskeyError(w, http.StatusTooManyRequests, "rate_limit", "錯誤次數過多，請稍後再試。")
		return
	}
	if s.webauthn == nil {
		writePasskeyError(w, http.StatusServiceUnavailable, "unavailable", "此伺服器尚未啟用 Passkey。")
		return
	}

	c, err := r.Cookie(pkSessCookie)
	if err != nil {
		s.fails.Note(ipKey)
		writePasskeyError(w, http.StatusBadRequest, "session", "Passkey 登入階段已逾期，請重試。")
		return
	}
	s.clearPasskeyCookie(w)
	entry, ok := s.passkeys.take(c.Value, "login", 0)
	if !ok {
		s.fails.Note(ipKey)
		writePasskeyError(w, http.StatusBadRequest, "session", "Passkey 登入階段無效或已逾期，請重試。")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	wUser, cred, err := s.webauthn.FinishPasskeyLogin(s.auth.FindUserByPasskey, entry.session, r)
	if err != nil {
		s.fails.Note(ipKey)
		if errors.Is(err, auth.ErrUserDisabled) {
			writePasskeyError(w, http.StatusForbidden, "disabled", "此帳號已停用，請聯絡管理員。")
			return
		}
		writePasskeyError(w, http.StatusUnauthorized, "unauthorized", "Passkey 驗證失敗，請確認裝置或改用密碼登入。")
		return
	}

	var u auth.User
	switch v := wUser.(type) {
	case auth.WebAuthnUser:
		u = v.User
	case *auth.WebAuthnUser:
		u = v.User
	default:
		writePasskeyError(w, http.StatusInternalServerError, "internal", "帳號載入失敗。")
		return
	}

	if cred != nil {
		if err := s.auth.UpdatePasskeyCredential(u.ID, cred); err != nil {
			s.logf("UpdatePasskeyCredential user=%d 失敗：%v", u.ID, err)
		}
	}

	raw, err := s.auth.CreateSession(u.ID, r.UserAgent(), ip)
	if err != nil {
		s.logf("passkey CreateSession 失敗：%v", err)
		writePasskeyError(w, http.StatusInternalServerError, "internal", "無法建立登入工作階段。")
		return
	}
	s.setSessionCookie(w, raw)
	s.recordRequestLog(r, u.ID, "passkey", "login:passkey", "", "ok", 0)

	writePasskeyJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"redirect": safeNext(r.URL.Query().Get("next")),
	})
}

func (s *Server) handlePasskeyDelete(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	id, err := strconv.ParseInt(r.PostFormValue("passkey_id"), 10, 64)
	ok := false
	if err == nil && id > 0 {
		if derr := s.auth.DeletePasskey(u.ID, id); derr == nil {
			ok = true
			s.recordRequestLog(r, u.ID, "passkey", "passkey:delete", strconv.FormatInt(id, 10), "ok", 0)
		} else if !errors.Is(derr, auth.ErrNotFound) {
			s.logf("DeletePasskey user=%d id=%d 失敗：%v", u.ID, id, derr)
		}
	}
	if !ok {
		http.Redirect(w, r, "/account?err=pk_del#passkeys", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/account/sessions?ok=pk_del#passkeys", http.StatusSeeOther)
}
