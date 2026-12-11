// /api/session：供同網域前端（例如 chat.tos-ai.app）以「伺服器端轉送」的
// tos_sess cookie 換取短效 MCP token，讓 chat 後端能代替使用者呼叫 hosted MCP，
// 而不需要把長期 API token 放進瀏覽器或另一個服務。
//
// 短效 token 的設計：
//   - 以 HMAC-SHA256(StateKey 派生金鑰, session 雜湊 + 15 分鐘時間窗) 派生，不落庫；
//   - 同一個 15 分鐘窗內重複呼叫回傳同一個 token（可快取、可比較）；
//   - 每次驗證都回查 sessions 表，因此登出、改密碼、停用帳號、刪帳號後立即失效；
//   - token 最長存活 15 分鐘，且與一般 API token 共用 MCP 端的配額與限流。
package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/secure"
)

const (
	sessionMCPTokenTTL = 15 * time.Minute
	sessionMCPTokenVer = 1
	// sessionMCPTokenPrefix 與一般 API token 相同前綴，讓 MCP 客戶端與文件用同一種
	// Bearer 格式；一般 token 先查庫，查不到才落到本檔的派生 token 驗證。
	sessionMCPTokenPrefix = "tos_"
	// sessionMCPMACLen 截斷 HMAC 至 16 bytes（128 bit），足以防偽造。
	sessionMCPMACLen = 16
)

// sessionTokenKey 派生僅供短效 session token 使用的 HMAC 金鑰。
func (s *Server) sessionTokenKey() []byte {
	return secure.DeriveKey(s.cfg.StateKey, "session-mcp-token")
}

// sessionMCPToken 產生（或重用）指定時間窗內的短效 token 與到期時間。
// payload = version(1) || sessionHash(32, hex 解碼) || windowStart(4, BE)；mac = HMAC 前 16 bytes。
func (s *Server) sessionMCPToken(sessionHash string, now time.Time) (string, time.Time, bool) {
	rawHash, err := hex.DecodeString(sessionHash)
	if err != nil || len(rawHash) != sha256.Size {
		return "", time.Time{}, false
	}
	window := now.UTC().Truncate(sessionMCPTokenTTL)
	exp := window.Add(sessionMCPTokenTTL)
	payload := make([]byte, 1+sha256.Size+4)
	payload[0] = sessionMCPTokenVer
	copy(payload[1:], rawHash)
	binary.BigEndian.PutUint32(payload[1+sha256.Size:], uint32(window.Unix()))

	mac := hmac.New(sha256.New, s.sessionTokenKey())
	mac.Write(payload)
	sum := mac.Sum(nil)[:sessionMCPMACLen]

	token := make([]byte, 0, len(payload)+sessionMCPMACLen)
	token = append(token, payload...)
	token = append(token, sum...)
	return sessionMCPTokenPrefix + base64.RawURLEncoding.EncodeToString(token), exp, true
}

// verifySessionMCPToken 驗證短效 token：格式、MAC、到期時間、session 仍有效且帳號啟用。
func (s *Server) verifySessionMCPToken(raw string, now time.Time) (auth.User, bool) {
	if !strings.HasPrefix(raw, sessionMCPTokenPrefix) {
		return auth.User{}, false
	}
	blob, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, sessionMCPTokenPrefix))
	if err != nil || len(blob) != 1+sha256.Size+4+sessionMCPMACLen || blob[0] != sessionMCPTokenVer {
		return auth.User{}, false
	}
	payload, gotMAC := blob[:len(blob)-sessionMCPMACLen], blob[len(blob)-sessionMCPMACLen:]
	mac := hmac.New(sha256.New, s.sessionTokenKey())
	mac.Write(payload)
	if !hmac.Equal(gotMAC, mac.Sum(nil)[:sessionMCPMACLen]) {
		return auth.User{}, false
	}
	windowStart := int64(binary.BigEndian.Uint32(payload[1+sha256.Size:]))
	exp := time.Unix(windowStart, 0).UTC().Add(sessionMCPTokenTTL)
	if !exp.After(now) {
		return auth.User{}, false
	}
	sessionHash := hex.EncodeToString(payload[1 : 1+sha256.Size])
	u, err := s.auth.ResolveSessionHash(sessionHash)
	if err != nil || u.Status != "active" {
		return auth.User{}, false
	}
	return u, true
}

// handleAPISession GET /api/session。
// 回應：{"user_id","username","role","plan","chat_daily_quota","mcp_token","mcp_token_expires_at"}；
// 未登入或 session 失效一律 401 JSON（不導向登入頁，方便其他服務判斷）。
//
// plan 為 "free"|"pro"；chat_daily_quota 是使用者的每日配額覆寫值
// （0＝交回 go-agent 預設 member_per_day、-1＝無限制、>0＝每日上限；§7.2）。
//
// 限流分兩層：呼叫端 IP（chat 後端是共用來源，給較寬的 10 rps／burst 300，避免
// 全體使用者共用一個小桶）＋單一 session（5 rps／burst 30，防單一工作階段狂打）。
func (s *Server) handleAPISession(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	// 受信任來源（chat 後端）跳過 IP 桶，只留每 session 限流；其他來源給
	// 10 rps／burst 300，避免全體使用者共用一個小桶。
	if !s.isTrustedIP(ip) && !s.limiter.Allow("api-session-ip:"+ip, 10, 300) {
		w.Header().Set("Retry-After", "60")
		writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "請求過於頻繁")
		return
	}

	// 瀏覽器可能同時送出多顆同名 tos_sess（host-only 舊 cookie ＋ Domain 新
	// cookie）；逐一嘗試，以第一顆能解析的為準。
	var (
		u        auth.User
		sessHash string
		resolved bool
	)
	for _, v := range sessionCookieValues(r) {
		hash := auth.SessionHash(v)
		if !s.limiter.Allow("api-session-sess:"+hash, 5, 30) {
			w.Header().Set("Retry-After", "60")
			writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "請求過於頻繁")
			return
		}
		usr, err := s.auth.ResolveSession(v)
		if err == nil {
			u, sessHash, resolved = usr, hash, true
			break
		}
		if errors.Is(err, auth.ErrUserDisabled) {
			writeJSONError(w, http.StatusForbidden, "disabled", "此帳號已停用")
			return
		}
	}
	if !resolved {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", "需要登入工作階段")
		return
	}

	now := s.now().UTC()
	token, exp, ok := s.sessionMCPToken(sessHash, now)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "internal", "無法簽發短效 token")
		return
	}
	// 換發可用於 /mcp 的憑證屬敏感操作，寫入使用者日誌（不含 token 本身）。
	s.recordRequestLog(r, u.ID, "token", "token:session", "", "ok", 0)

	// 方案與 chat 配額（§7.2）：go-agent 只透傳與強制，不自行計算配額。
	plan, chatQuota, err := s.db.UserPlanAndChatQuota(u.ID)
	if err != nil {
		s.logf("讀取方案配額失敗 user=%d：%v", u.ID, err)
		plan, chatQuota = "", 0
	}
	if strings.TrimSpace(plan) != "pro" {
		plan = "free"
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Vary", "Cookie")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"user_id":              u.ID,
		"username":             u.Username,
		"role":                 u.Role,
		"plan":                 plan,
		"chat_daily_quota":     chatQuota,
		"mcp_token":            token,
		"mcp_token_expires_at": exp.Format(time.RFC3339),
	})
}
