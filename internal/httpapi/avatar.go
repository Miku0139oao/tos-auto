// Discord 頭像代理。
//
// 帳號中心的 CSP 是 img-src 'self' data:（零外部請求），因此不讓瀏覽器直連
// cdn.discordapp.com：OAuth identify 回應的頭像 hash 於登入／綁定時存進
// users.discord_avatar，頁面以 /account/avatar 或 /admin/users/{id}/avatar
// 取圖，由本檔代理抓取並快取在記憶體（key=Discord ID、值綁 hash，換頭像即失效）。
package httpapi

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/auth"
)

// discordCDNBase 是頭像 CDN 根網址；測試可覆寫為 httptest 伺服器。
var discordCDNBase = "https://cdn.discordapp.com"

var (
	avatarIDRe   = regexp.MustCompile(`^[0-9]{1,20}$`)
	avatarHashRe = regexp.MustCompile(`^(a_)?[A-Za-z0-9]{16,64}$`)
)

// avatarEntry 是快取的一份頭像；hash 不符（使用者換圖）即視為未命中。
type avatarEntry struct {
	hash string
	mime string
	data []byte
	exp  time.Time
}

// rememberDiscordAvatar 在 Discord 登入／綁定成功後保存頭像 hash（best-effort，
// 失敗只記日誌、不影響登入）。hash 格式不符時不覆寫既有值。
func (s *Server) rememberDiscordAvatar(userID int64, avatar string) {
	avatar = strings.TrimSpace(avatar)
	if avatar != "" && !avatarHashRe.MatchString(avatar) {
		return
	}
	if err := s.auth.SetDiscordAvatar(userID, avatar); err != nil {
		s.logf("儲存 Discord 頭像失敗 user=%d：%v", userID, err)
	}
}

// avatarVersion 取 hash 前 8 碼當 URL 版本；換頭像時 <img> URL 改變，
// 瀏覽器快取自然失效。
func avatarVersion(hash string) string {
	if len(hash) > 8 {
		return hash[:8]
	}
	return hash
}

// handleAccountAvatar 代理目前登入使用者的 Discord 頭像（GET /account/avatar）。
func (s *Server) handleAccountAvatar(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	s.serveDiscordAvatar(w, r, u.DiscordID, u.DiscordAvatar)
}

// handleAdminUserAvatar 讓管理員頁面顯示任一使用者的頭像
// （GET /admin/users/{id}/avatar；經 requireAdmin 閘門）。
func (s *Server) handleAdminUserAvatar(w http.ResponseWriter, r *http.Request, _ auth.User, _ string) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	target, err := s.auth.FindUserByID(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.serveDiscordAvatar(w, r, target.DiscordID, target.DiscordAvatar)
}

func (s *Server) avatarCacheGet(key, hash string) (avatarEntry, bool) {
	s.avatarMu.Lock()
	defer s.avatarMu.Unlock()
	e, ok := s.avatarCache[key]
	if !ok || e.hash != hash || s.now().After(e.exp) {
		return avatarEntry{}, false
	}
	return e, true
}

func (s *Server) avatarCachePut(key string, e avatarEntry) {
	s.avatarMu.Lock()
	defer s.avatarMu.Unlock()
	// 簡單上限：爆量時整批清掉重來（頭像可重抓，成本低）。
	if s.avatarCache == nil || len(s.avatarCache) > 512 {
		s.avatarCache = make(map[string]avatarEntry)
	}
	s.avatarCache[key] = e
}

// serveDiscordAvatar 抓取（或讀快取）並輸出頭像；沒有 Discord 頭像、
// 參數不合法或 CDN 失敗一律 404（頁面在無 hash 時本來就不渲染 <img>）。
func (s *Server) serveDiscordAvatar(w http.ResponseWriter, r *http.Request, discordID, hash string) {
	discordID = strings.TrimSpace(discordID)
	hash = strings.TrimSpace(hash)
	if !avatarIDRe.MatchString(discordID) || !avatarHashRe.MatchString(hash) {
		http.NotFound(w, r)
		return
	}
	etag := `"` + hash + `"`
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if e, ok := s.avatarCacheGet(discordID, hash); ok {
		s.writeAvatar(w, e, etag)
		return
	}

	ext := "png"
	if strings.HasPrefix(hash, "a_") {
		ext = "gif"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		discordCDNBase+"/avatars/"+discordID+"/"+hash+"."+ext+"?size=128", nil)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	req.Header.Set("User-Agent", "tos-ai-avatar-proxy/1.0 (+https://tos-ai.app)")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		s.logf("抓取 Discord 頭像失敗 discord=%s：%v", discordID, err)
		http.NotFound(w, r)
		return
	}
	defer resp.Body.Close()
	mime := resp.Header.Get("Content-Type")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(mime, "image/") {
		s.logf("Discord 頭像回應異常 discord=%s status=%d", discordID, resp.StatusCode)
		http.NotFound(w, r)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil || len(data) == 0 {
		http.NotFound(w, r)
		return
	}
	e := avatarEntry{hash: hash, mime: mime, data: data, exp: s.now().Add(24 * time.Hour)}
	s.avatarCachePut(discordID, e)
	s.writeAvatar(w, e, etag)
}

func (s *Server) writeAvatar(w http.ResponseWriter, e avatarEntry, etag string) {
	h := w.Header()
	h.Set("Content-Type", e.mime)
	h.Set("ETag", etag)
	// 覆寫 secureHeaders 對 /account、/admin 的 no-store：頭像可安全快取，但只給本人瀏覽器。
	h.Set("Cache-Control", "private, max-age=3600")
	h.Set("Content-Length", strconv.Itoa(len(e.data)))
	_, _ = w.Write(e.data)
}
