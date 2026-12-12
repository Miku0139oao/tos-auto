package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// Discord 頭像代理：零外部請求 CSP 下，頁面只引用本站 /account/avatar 與
// /admin/users/{id}/avatar；代理負責抓 CDN、記憶體快取、ETag/304、權限閘門。
func TestDiscordAvatarProxy(t *testing.T) {
	const hash = "0123456789abcdef0123456789abcdef"
	const discordID = "100000000000001234"
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

	hits := 0
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != "/avatars/"+discordID+"/"+hash+".png" || r.URL.Query().Get("size") != "128" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer cdn.Close()
	oldCDN := discordCDNBase
	discordCDNBase = cdn.URL
	defer func() { discordCDNBase = oldCDN }()

	e := newTestEnv(t, nil)
	bob := mustUser(t, e.auth, "avbob", "user")
	admin := mustUser(t, e.auth, "avadmin", "admin")
	loginAs(t, e, bob)

	// 沒有 Discord 頭像 → 404（頁面在無 hash 時不渲染 <img>）。
	if r := e.get(t, "/account/avatar"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("無頭像 GET = %d，期望 404", r.StatusCode)
	}

	if err := e.auth.SetDiscordID(bob.ID, discordID); err != nil {
		t.Fatalf("SetDiscordID: %v", err)
	}
	if err := e.auth.SetDiscordAvatar(bob.ID, hash); err != nil {
		t.Fatalf("SetDiscordAvatar: %v", err)
	}

	// 自己的頭像 200、帶 ETag 與可快取標頭（覆寫 secureHeaders 的 no-store）。
	r := e.get(t, "/account/avatar")
	body := bodyOf(t, r)
	if r.StatusCode != http.StatusOK || string(body) != string(pngBytes) {
		t.Fatalf("GET /account/avatar = %d len=%d", r.StatusCode, len(body))
	}
	if ct := r.Header.Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if et := r.Header.Get("ETag"); et != `"`+hash+`"` {
		t.Fatalf("ETag = %q", et)
	}
	if cc := r.Header.Get("Cache-Control"); cc != "private, max-age=3600" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	if hits != 1 {
		t.Fatalf("CDN 命中 %d 次，期望 1", hits)
	}

	// 第二次走記憶體快取，不再打 CDN。
	r = e.get(t, "/account/avatar")
	_ = bodyOf(t, r)
	if hits != 1 {
		t.Fatalf("快取未生效：CDN 命中 %d 次", hits)
	}

	// If-None-Match → 304。
	req, err := http.NewRequest(http.MethodGet, e.ts.URL+"/account/avatar", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("If-None-Match", `"`+hash+`"`)
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("If-None-Match = %d，期望 304", resp.StatusCode)
	}

	// 帳號中心改用 <img>（版本＝hash 前 8 碼）。
	if acc := bodyOf(t, e.get(t, "/account")); !strings.Contains(acc, `src="/account/avatar?v=01234567"`) {
		t.Fatalf("/account 未渲染頭像：%s", trunc(acc, 400))
	}

	// 非 admin 不可看他人頭像；admin 可以，且名單／詳情頁帶代理 URL。
	if r := e.get(t, userPath(bob.ID)+"/avatar"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("非 admin 取他人頭像 = %d，期望 404", r.StatusCode)
	}
	loginAs(t, e, admin)
	if r := e.get(t, userPath(bob.ID)+"/avatar"); r.StatusCode != http.StatusOK {
		t.Fatalf("admin 取頭像 = %d，期望 200", r.StatusCode)
	}
	if r := e.get(t, userPath(99999)+"/avatar"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("不存在使用者頭像 = %d，期望 404", r.StatusCode)
	}
	if users := bodyOf(t, e.get(t, "/admin/users")); !strings.Contains(users, "/admin/users/"+strconv.FormatInt(bob.ID, 10)+"/avatar?v=01234567") {
		t.Fatalf("/admin/users 未帶頭像 URL：%s", trunc(users, 500))
	}
	if detail := bodyOf(t, e.get(t, userPath(bob.ID))); !strings.Contains(detail, "/admin/users/"+strconv.FormatInt(bob.ID, 10)+"/avatar?v=01234567") {
		t.Fatalf("/admin/users/{id} 未帶頭像 URL：%s", trunc(detail, 500))
	}

	// 非法 hash 不會被代理（防路徑注入）：DB 內被塞壞值時回 404。
	if err := e.auth.SetDiscordAvatar(bob.ID, "../../etc/passwd"); err != nil {
		t.Fatalf("SetDiscordAvatar: %v", err)
	}
	if r := e.get(t, userPath(bob.ID)+"/avatar"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("非法 hash = %d，期望 404", r.StatusCode)
	}
}
