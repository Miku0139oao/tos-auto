// Package httpapi 是 tos-ai.app 的 HTTP 介面：
// stateless MCP（POST /mcp）、帳號網頁（/account）、Discord OAuth 與健康檢查。
// 認證：MCP 走 Bearer API token；網頁走 session cookie（tos_sess，HttpOnly）。
// 部署時本服務只綁 127.0.0.1，由 Caddy 反代並注入單一 X-Forwarded-For。
package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
	"github.com/go-webauthn/webauthn/webauthn"
)

// ToolsFor 依請求身分組裝工具集（含 per-request API 的閉包）。
type ToolsFor func(api *toolapi.API, admin bool) []mcp.Tool

// Config 是伺服器設定；數值型配額留 0 時採用 design-spec §9 的預設值。
type Config struct {
	BaseURL string // 例：https://tos-ai.app

	WebAuthnRPID    string   // 選填；留空由 BaseURL 推導 hostname
	WebAuthnOrigins []string // 選填；留空由 BaseURL 推導 scheme://host

	DiscordClientID     string
	DiscordClientSecret string
	DiscordRedirectURL  string // 選填；留空預設 BaseURL + "/login"
	// DiscordGuildID 設定後，僅允許「位於該 Discord 公會」的新使用者以 Discord 註冊
	// （需要 guilds scope；既有帳號登入不受影響），結果快取 10 分鐘。留空＝不檢查。
	DiscordGuildID string

	StateKey  []byte // 32B：OAuth state／CSRF 的 HMAC 金鑰
	IPHashKey []byte // 32B：IP 雜湊金鑰（配額與限流用；usage 表只存 HMAC，user_logs 依功能需求存明文來源 IP）

	MCPName         string
	MCPVersion      string
	MCPInstructions string

	// InviteOnly 開啟時，自助註冊（Discord 與帳號密碼）必須輸入有效邀請碼；
	// 預設 false＝開放註冊（仍受 register 端點 3 次/小時/IP 限流）。
	InviteOnly bool

	UserRPS   float64 // 每人每秒請求數（預設 2）
	UserBurst float64 // 每人瞬間上限（預設 20）
	UserDaily int64   // 每人每日上限（預設 3000）

	IPRPS   float64 // 每 IP 每秒（預設 10）
	IPBurst float64 // 每 IP 瞬間（預設 30）
	IPDaily int64   // 每 IP 每日（預設 5000）

	UnauthPerMin float64 // 未認證 /mcp 每分鐘（預設 30）

	// CookieDomain 選填；例如 ".tos-ai.app" 可讓子網域（chat.tos-ai.app）共用登入
	// cookie。留空＝host-only（預設，較安全）。
	CookieDomain string

	// TrustedIPs 是受信任的服務來源 IP（例如遠端 chat 後端）。來自這些 IP 的
	// /mcp 與 /api/session 呼叫不計 per-IP 限流與每日配額桶，仍受 per-user
	// 限流、配額與 token 驗證約束；loopback 一律視為受信任。
	TrustedIPs []string

	// CookieInsecure 僅供測試（httptest 走 http）；正式環境必須為 false。
	CookieInsecure bool
}

func (c *Config) applyDefaults() {
	if c.MCPName == "" {
		c.MCPName = "tos-copilot"
	}
	if c.MCPVersion == "" {
		c.MCPVersion = "dev"
	}
	if c.UserRPS <= 0 {
		c.UserRPS = 2
	}
	if c.UserBurst <= 0 {
		c.UserBurst = 20
	}
	if c.UserDaily <= 0 {
		c.UserDaily = 3000
	}
	if c.IPRPS <= 0 {
		c.IPRPS = 10
	}
	if c.IPBurst <= 0 {
		c.IPBurst = 30
	}
	if c.IPDaily <= 0 {
		c.IPDaily = 5000
	}
	if c.UnauthPerMin <= 0 {
		c.UnauthPerMin = 30
	}
}

// Server 是 HTTP 介面的進入點。
type Server struct {
	cfg      Config
	db       *db.DB
	auth     *auth.Manager
	baseAPI  *toolapi.API
	toolsFor ToolsFor
	limiter  *Limiter
	fails    *FailWindow
	usage    *Usage
	webauthn *webauthn.WebAuthn
	passkeys *passkeyStore
	now      func() time.Time
	logf     func(string, ...any)

	guildMu    sync.Mutex
	guildCache map[string]guildCacheEntry

	avatarMu    sync.Mutex
	avatarCache map[string]avatarEntry

	checkupMu sync.Mutex

	popularMu  sync.Mutex
	popularIDs []int64
	popularAt  time.Time

	trusted map[string]struct{}
}

// New 建立 Server 並啟動用量背景寫入器；結束時請呼叫 Close。
func New(cfg Config, d *db.DB, am *auth.Manager, baseAPI *toolapi.API, toolsFor ToolsFor, logf func(string, ...any)) *Server {
	cfg.applyDefaults()
	if logf == nil {
		logf = log.Printf
	}
	now := time.Now
	trusted := make(map[string]struct{}, len(cfg.TrustedIPs)+2)
	for _, raw := range cfg.TrustedIPs {
		if ip := net.ParseIP(strings.TrimSpace(raw)); ip != nil {
			trusted[ip.String()] = struct{}{}
		}
	}
	// loopback 一律受信任：只有本機程序能直接連到 127.0.0.1:18080，
	// 外部請求一律經 Caddy 注入 X-Forwarded-For。
	trusted["127.0.0.1"] = struct{}{}
	trusted["::1"] = struct{}{}
	return &Server{
		cfg:      cfg,
		db:       d,
		auth:     am,
		baseAPI:  baseAPI,
		toolsFor: toolsFor,
		limiter:  NewLimiter(now),
		fails:    NewFailWindow(now),
		usage:    newUsage(d, now, logf),
		webauthn: newWebAuthn(cfg, logf),
		passkeys: newPasskeyStore(now),
		now:      now,
		logf:     logf,
		trusted:  trusted,
	}
}

// Close 停止背景 goroutine。
func (s *Server) Close() { s.usage.Close() }

// Handler 回傳完整的路由（可掛進外層 http.Server）。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mcp", s.handleMCP)
	mux.HandleFunc("GET /mcp", s.handleMCPNotAllowed)
	mux.HandleFunc("DELETE /mcp", s.handleMCPNotAllowed)
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /api/session", s.handleAPISession)
	mux.HandleFunc("/.well-known/", s.handleWellKnown)

	mux.HandleFunc("GET /account", s.requireSession(s.handleAccountHome))
	mux.HandleFunc("POST /account/logout", s.handleLogout)
	mux.HandleFunc("GET /account/login", s.handleLoginForm)
	mux.HandleFunc("POST /account/login", s.handleLogin)
	mux.HandleFunc("GET /account/register", s.handleRegisterForm)
	mux.HandleFunc("POST /account/register", s.handleRegister)
	mux.HandleFunc("GET /account/tokens", s.requireSession(s.handleTokens))
	mux.HandleFunc("POST /account/tokens", s.requireSession(s.handleTokensPost))
	mux.HandleFunc("GET /account/notes", s.requireSession(s.handleNotes))
	mux.HandleFunc("POST /account/notes", s.requireSession(s.handleNotesPost))
	mux.HandleFunc("GET /account/sessions", s.requireSession(s.handleSessions))
	mux.HandleFunc("GET /account/checkup", s.requireSession(s.handleCheckup))
	mux.HandleFunc("POST /account/checkup", s.requireSession(s.handleCheckupPost))
	mux.HandleFunc("GET /account/checkup/analysis", s.requireSession(s.handleCheckupAnalysis))
	mux.HandleFunc("POST /account/sessions/revoke", s.requireSession(s.handleSessionRevoke))
	mux.HandleFunc("GET /account/recovery", s.requireSession(s.handleRecovery))
	mux.HandleFunc("POST /account/recovery", s.requireSession(s.handleRecoveryPost))
	mux.HandleFunc("GET /account/logs", s.requireSession(s.handleLogs))
	mux.HandleFunc("GET /account/avatar", s.requireSession(s.handleAccountAvatar))
	// 舊管理頁→ Admin Console（設計規範 §5：301）。POST /account/admin 保留給
	// 尚未遷移的舊表單（新 UI 一律走 /admin/users/{id}）。
	mux.HandleFunc("GET /account/admin", s.handleAccountAdminLegacy)
	mux.HandleFunc("POST /account/admin", s.requireSession(s.handleAdminPost))
	mux.HandleFunc("GET /account/reset", s.handleResetForm)
	mux.HandleFunc("POST /account/reset", s.handleReset)
	mux.HandleFunc("GET /account/export", s.requireSession(s.handleExport))
	mux.HandleFunc("GET /account/delete", s.requireSession(s.handleDeleteForm))
	mux.HandleFunc("POST /account/delete", s.requireSession(s.handleDelete))
	mux.HandleFunc("POST /account/password", s.requireSession(s.handlePasswordPost))
	mux.HandleFunc("POST /account/discord/unlink", s.requireSession(s.handleDiscordUnlink))
	mux.HandleFunc("POST /account/passkey/register/begin", s.requireSession(s.handlePasskeyRegisterBegin))
	mux.HandleFunc("POST /account/passkey/register/finish", s.requireSession(s.handlePasskeyRegisterFinish))
	mux.HandleFunc("POST /account/passkey/login/begin", s.handlePasskeyLoginBegin)
	mux.HandleFunc("POST /account/passkey/login/finish", s.handlePasskeyLoginFinish)
	mux.HandleFunc("POST /account/passkey/delete", s.requireSession(s.handlePasskeyDelete))

	mux.HandleFunc("GET /login", s.handleLoginEntry)
	mux.HandleFunc("GET /oauth/discord/start", s.handleDiscordStart)
	mux.HandleFunc("GET /oauth/discord/callback", s.handleDiscordCallback)

	// Admin Console（P1；設計規範 §5）：所有路由經 requireAdmin，非 admin 一律 404。
	mux.HandleFunc("GET /admin", s.handleAdminIndex)
	mux.HandleFunc("GET /admin/overview", s.requireAdmin(s.handleAdminOverview))
	mux.HandleFunc("GET /admin/users", s.requireAdmin(s.handleAdminUsers))
	mux.HandleFunc("POST /admin/plans", s.requireAdmin(s.handleAdminPlansPost))
	mux.HandleFunc("GET /admin/users/{id}", s.requireAdmin(s.handleAdminUserDetail))
	mux.HandleFunc("GET /admin/users/{id}/avatar", s.requireAdmin(s.handleAdminUserAvatar))
	mux.HandleFunc("POST /admin/users/{id}", s.requireAdmin(s.handleAdminUserPost))
	mux.HandleFunc("GET /admin/notes", s.requireAdmin(s.handleAdminNotes))
	mux.HandleFunc("POST /admin/notes/{id}", s.requireAdmin(s.handleAdminNotePost))
	mux.HandleFunc("GET /admin/audit", s.requireAdmin(s.handleAdminAudit))
	mux.HandleFunc("GET /admin/audit/export.csv", s.requireAdmin(s.handleAdminAuditExport))

	return s.secureHeaders(mux)
}

// secureHeaders 加上統一的安全標頭。
func (s *Server) secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		if r.URL.Path == "/login" || strings.HasPrefix(r.URL.Path, "/account") ||
			strings.HasPrefix(r.URL.Path, "/oauth") || strings.HasPrefix(r.URL.Path, "/admin") {
			h.Set("Content-Security-Policy", accountCSP)
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP 取得 client IP：只信任來自 loopback（Caddy）的「單一值」X-Forwarded-For。
// 絕不直接信任 CF-Connecting-IP；Caddy 會以 {client_ip} 覆寫 XFF。
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() {
		xff := r.Header.Get("X-Forwarded-For")
		if xff != "" && !strings.Contains(xff, ",") {
			if pip := net.ParseIP(strings.TrimSpace(xff)); pip != nil {
				return pip.String()
			}
		}
	}
	if ip != nil {
		return ip.String()
	}
	return "0.0.0.0"
}

// isTrustedIP 判斷來源 IP 是否為受信任的服務（含 loopback）。受信任來源不計
// per-IP 限流與每日配額桶，避免全體使用者共用同一個後端 IP 時互相排隊。
func (s *Server) isTrustedIP(ip string) bool {
	if ip == "" {
		return false
	}
	if parsed := net.ParseIP(ip); parsed != nil {
		ip = parsed.String()
	}
	_, ok := s.trusted[ip]
	return ok
}

// ipHash 回傳 IP 的 HMAC 雜湊（HEX）。
func (s *Server) ipHash(ip string) string {
	if len(s.cfg.IPHashKey) == 0 {
		return ip
	}
	mac := hmac.New(sha256.New, s.cfg.IPHashKey)
	mac.Write([]byte(ip))
	return hex.EncodeToString(mac.Sum(nil))
}

// writeJSONError 輸出統一的 JSON 錯誤（非 JSON-RPC 錯誤：認證/限流層）。
func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "message": msg})
}

func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	const p = "Bearer "
	if len(h) <= len(p) || !strings.EqualFold(h[:len(p)], p) {
		return "", false
	}
	return strings.TrimSpace(h[len(p):]), true
}
