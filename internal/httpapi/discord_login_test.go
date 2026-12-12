package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/db"
)

// newFakeDiscord 以 httptest 模擬 Discord API（token 交換、users/@me、guilds），
// 並暫時把 discordAPIBase 指過去；註冊在 t.Cleanup 還原。
func newFakeDiscord(t *testing.T, me map[string]any, guildIDs []string) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/oauth2/token":
			_ = r.ParseForm()
			if r.PostFormValue("code") == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "access123"})
		case r.URL.Path == "/users/@me":
			if r.Header.Get("Authorization") != "Bearer access123" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(me)
		case r.URL.Path == "/users/@me/guilds":
			out := make([]map[string]string, 0, len(guildIDs))
			for _, id := range guildIDs {
				out = append(out, map[string]string{"id": id})
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			http.NotFound(w, r)
		}
	}))
	old := discordAPIBase
	discordAPIBase = ts.URL
	t.Cleanup(func() {
		discordAPIBase = old
		ts.Close()
	})
}

func newDiscordEnv(t *testing.T, mutate func(*Config)) *testEnv {
	t.Helper()
	return newTestEnv(t, func(c *Config) {
		c.DiscordClientID = "dummy-client-id"
		c.DiscordClientSecret = "dummy-client-secret"
		if mutate != nil {
			mutate(c)
		}
	})
}

// discordStart 以不跟隨重新導向的 client 發起 OAuth（同一 cookie jar），回傳 state。
func discordStart(t *testing.T, e *testEnv, purpose string) string {
	t.Helper()
	noRedir := &http.Client{
		Jar: e.client.Jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := noRedir.Get(e.ts.URL + "/oauth/discord/start?purpose=" + url.QueryEscape(purpose))
	if err != nil {
		t.Fatalf("GET /oauth/discord/start: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("discord/start = %d，期望 303", resp.StatusCode)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatalf("Location 解析失敗：%v", err)
	}
	state := loc.Query().Get("state")
	if state == "" {
		t.Fatal("discord/start 未帶 state")
	}
	return state
}

// discordCallback 經由對外的 /login（與正式 redirect_uri 相同路徑）完成 callback。
func discordCallback(t *testing.T, e *testEnv, state string) *http.Response {
	t.Helper()
	resp, err := e.client.Get(e.ts.URL + "/login?code=fake-code&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatalf("GET /login callback: %v", err)
	}
	return resp
}

func findAuthLog(t *testing.T, e *testEnv, userID int64, action string) (db.UserLog, bool) {
	t.Helper()
	e.srv.usage.Flush()
	logs, err := e.db.ListUserLogs(userID, "auth", 20)
	if err != nil {
		t.Fatalf("ListUserLogs: %v", err)
	}
	for _, l := range logs {
		if l.Action == action {
			return l, true
		}
	}
	return db.UserLog{}, false
}

func countUsers(t *testing.T, e *testEnv) int {
	t.Helper()
	var n int
	if err := e.db.SQL().QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		t.Fatalf("count users: %v", err)
	}
	return n
}

var fakeDiscordMe = map[string]any{
	"id":          "100000000000001234",
	"username":    "duser_raw",
	"global_name": "DUser",
	"email":       "duser@example.com",
	"verified":    true,
	"avatar":      "0123456789abcdef0123456789abcdef",
}

func TestDiscordLoginAutoCreatesAccountWhenOpen(t *testing.T) {
	newFakeDiscord(t, fakeDiscordMe, nil)
	e := newDiscordEnv(t, nil)

	state := discordStart(t, e, "login")
	resp := discordCallback(t, e, state)
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "帳號恢復碼") || !strings.Contains(body, "請立即保存") {
		t.Fatalf("自動建帳後應顯示一次性恢復碼頁：%d %s", resp.StatusCode, trunc(body, 300))
	}
	u, err := e.auth.FindUserByDiscordID("100000000000001234")
	if err != nil {
		t.Fatalf("FindUserByDiscordID: %v", err)
	}
	if u.Username != "DUser" || u.Email != "duser@example.com" || u.PasswordHash != "" {
		t.Fatalf("自動建立帳號欄位不符：%+v", u)
	}
	if u.DiscordAvatar != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("Discord 頭像 hash 未保存：%q", u.DiscordAvatar)
	}
	if e.cookie("tos_sess") == "" {
		t.Fatal("自動建帳後未設定 session cookie")
	}
	if e.cookie(oauthNonceCookie) != "" {
		t.Fatal("nonce cookie 應在 callback 後清除")
	}
	acc := bodyOf(t, e.get(t, "/account"))
	if !strings.Contains(acc, "DUser") {
		t.Fatalf("/account 未顯示新帳號：%s", trunc(acc, 200))
	}
	if !strings.Contains(acc, `src="/account/avatar?v=01234567"`) {
		t.Fatalf("/account 未改用 Discord 頭像：%s", trunc(acc, 400))
	}
	l, ok := findAuthLog(t, e, u.ID, "register:discord:auto")
	if !ok {
		t.Fatal("缺少 register:discord:auto 審計紀錄")
	}
	if l.Status != "ok" || !strings.Contains(l.Detail, "100000000000001234") {
		t.Fatalf("審計紀錄不符：%+v", l)
	}
}

func TestDiscordLoginExistingAccount(t *testing.T) {
	t.Run("既有帳號直接登入", func(t *testing.T) {
		newFakeDiscord(t, fakeDiscordMe, nil)
		e := newDiscordEnv(t, nil)
		u, err := e.auth.CreateUser(auth.CreateUserParams{Username: "olduser", Email: "old@example.com", DiscordID: "100000000000001234"})
		if err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		resp := discordCallback(t, e, discordStart(t, e, "login"))
		if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/account" {
			t.Fatalf("既有帳號登入應導向 /account：%d %s", resp.StatusCode, resp.Request.URL.Path)
		}
		if _, ok := findAuthLog(t, e, u.ID, "login:discord"); !ok {
			t.Fatal("缺少 login:discord 審計紀錄")
		}
		if n := countUsers(t, e); n != 1 {
			t.Fatalf("不應重複建帳，users=%d", n)
		}
	})

	t.Run("停用帳號擋下", func(t *testing.T) {
		newFakeDiscord(t, fakeDiscordMe, nil)
		e := newDiscordEnv(t, nil)
		u, err := e.auth.CreateUser(auth.CreateUserParams{Username: "gone", Email: "gone@example.com", DiscordID: "100000000000001234"})
		if err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		if err := e.auth.SetStatus(u.ID, "disabled"); err != nil {
			t.Fatalf("SetStatus: %v", err)
		}
		resp := discordCallback(t, e, discordStart(t, e, "login"))
		body := bodyOf(t, resp)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "已停用") {
			t.Fatalf("停用帳號應 403：%d %s", resp.StatusCode, trunc(body, 200))
		}
	})
}

func TestDiscordLoginAutoCreateUsernameCollision(t *testing.T) {
	cases := []struct {
		name string
		pre  []string
		me   map[string]any
		want string
	}{
		{"顯示名稱被佔用加 id 後四碼", []string{"DUser"}, fakeDiscordMe, "DUser-1234"},
		{"後四碼也被佔用改後六碼", []string{"DUser", "DUser-1234"}, fakeDiscordMe, "DUser-001234"},
		{"大小寫不敏感（NOCASE）", []string{"duser"}, fakeDiscordMe, "DUser-1234"},
		{"顯示名稱為空改用 discord-id", nil, map[string]any{
			"id": "100000000000001234", "username": "", "global_name": "",
			"email": "duser@example.com", "verified": true,
		}, "discord-100000000000001234"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			newFakeDiscord(t, tc.me, nil)
			e := newDiscordEnv(t, nil)
			for i, name := range tc.pre {
				if _, err := e.auth.CreateUser(auth.CreateUserParams{
					Username: name,
					Email:    fmt.Sprintf("pre%d@example.com", i),
				}); err != nil {
					t.Fatalf("預建 %q: %v", name, err)
				}
			}
			resp := discordCallback(t, e, discordStart(t, e, "login"))
			body := bodyOf(t, resp)
			if resp.StatusCode != http.StatusOK || !strings.Contains(body, "帳號恢復碼") {
				t.Fatalf("自動建帳失敗：%d %s", resp.StatusCode, trunc(body, 200))
			}
			u, err := e.auth.FindUserByDiscordID("100000000000001234")
			if err != nil {
				t.Fatalf("FindUserByDiscordID: %v", err)
			}
			if u.Username != tc.want {
				t.Fatalf("username = %q，want %q", u.Username, tc.want)
			}
		})
	}
}

func TestDiscordLoginInviteOnlyRedirectsToRegister(t *testing.T) {
	newFakeDiscord(t, fakeDiscordMe, nil)
	e := newDiscordEnv(t, func(c *Config) { c.InviteOnly = true })

	resp := discordCallback(t, e, discordStart(t, e, "login"))
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/account/register" {
		t.Fatalf("邀請制應導向註冊頁：%d %s", resp.StatusCode, resp.Request.URL.Path)
	}
	for _, want := range []string{`name="invite"`, "使用 Discord 註冊", "本服務採邀請制", `<details class="auth-more" open>`} {
		if !strings.Contains(body, want) {
			t.Fatalf("註冊頁缺少 %q：%s", want, trunc(body, 400))
		}
	}
	if _, err := e.auth.FindUserByEmail("duser@example.com"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("邀請制下不應自動建帳，err=%v", err)
	}
}

func TestDiscordLoginUnverifiedEmailRejected(t *testing.T) {
	cases := []struct {
		name string
		me   map[string]any
	}{
		{"未驗證", map[string]any{"id": "100000000000001234", "username": "duser", "email": "duser@example.com", "verified": false}},
		{"沒有 email", map[string]any{"id": "100000000000001234", "username": "duser", "email": "", "verified": true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			newFakeDiscord(t, tc.me, nil)
			e := newDiscordEnv(t, nil)
			resp := discordCallback(t, e, discordStart(t, e, "login"))
			body := bodyOf(t, resp)
			if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "已驗證的 email") {
				t.Fatalf("未驗證 email 應 400：%d %s", resp.StatusCode, trunc(body, 200))
			}
			if _, err := e.auth.FindUserByDiscordID("100000000000001234"); !errors.Is(err, auth.ErrNotFound) {
				t.Fatalf("不應建立帳號，err=%v", err)
			}
		})
	}
}

func TestDiscordLoginGuildGateOnlyBlocksNewAccounts(t *testing.T) {
	t.Run("新帳號不在公會內擋下", func(t *testing.T) {
		newFakeDiscord(t, fakeDiscordMe, []string{"999"})
		e := newDiscordEnv(t, func(c *Config) { c.DiscordGuildID = "111" })
		resp := discordCallback(t, e, discordStart(t, e, "login"))
		body := bodyOf(t, resp)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "不在本服務允許的社群內") {
			t.Fatalf("公會外新帳號應 403：%d %s", resp.StatusCode, trunc(body, 200))
		}
		if _, err := e.auth.FindUserByDiscordID("100000000000001234"); !errors.Is(err, auth.ErrNotFound) {
			t.Fatalf("不應建立帳號，err=%v", err)
		}
	})

	t.Run("既有帳號不受公會影響", func(t *testing.T) {
		newFakeDiscord(t, fakeDiscordMe, []string{"999"})
		e := newDiscordEnv(t, func(c *Config) { c.DiscordGuildID = "111" })
		if _, err := e.auth.CreateUser(auth.CreateUserParams{Username: "olduser", Email: "old@example.com", DiscordID: "100000000000001234"}); err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		resp := discordCallback(t, e, discordStart(t, e, "login"))
		if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/account" {
			t.Fatalf("既有帳號應可登入：%d %s", resp.StatusCode, resp.Request.URL.Path)
		}
	})
}

func TestDiscordLoginEmailConflictUnchanged(t *testing.T) {
	newFakeDiscord(t, fakeDiscordMe, nil)
	e := newDiscordEnv(t, nil)
	hash, err := auth.HashPassword("long-enough-password")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	u, err := e.auth.CreateUser(auth.CreateUserParams{Username: "pwuser", Email: "duser@example.com", PasswordHash: hash})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	resp := discordCallback(t, e, discordStart(t, e, "login"))
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "已經註冊過（設有密碼）") {
		t.Fatalf("email 衝突應 409：%d %s", resp.StatusCode, trunc(body, 300))
	}
	after, _ := e.auth.FindUserByID(u.ID)
	if after.DiscordID != "" {
		t.Fatalf("不得自動綁定：DiscordID=%q", after.DiscordID)
	}
	if n := countUsers(t, e); n != 1 {
		t.Fatalf("users=%d，期望 1", n)
	}
}

func TestDiscordLoginAutoBindPasswordlessEmail(t *testing.T) {
	newFakeDiscord(t, fakeDiscordMe, nil)
	e := newDiscordEnv(t, nil)
	u, err := e.auth.CreateUser(auth.CreateUserParams{Username: "nopass", Email: "duser@example.com"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	resp := discordCallback(t, e, discordStart(t, e, "login"))
	if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/account" {
		t.Fatalf("無密碼同 email 應自動綁定登入：%d %s", resp.StatusCode, resp.Request.URL.Path)
	}
	after, _ := e.auth.FindUserByID(u.ID)
	if after.DiscordID != "100000000000001234" {
		t.Fatalf("DiscordID=%q，期望自動綁定", after.DiscordID)
	}
	if _, ok := findAuthLog(t, e, u.ID, "login:discord"); !ok {
		t.Fatal("缺少 login:discord 審計紀錄")
	}
}

func TestDiscordLoginAutoCreateRateLimited(t *testing.T) {
	newFakeDiscord(t, fakeDiscordMe, nil)
	e := newDiscordEnv(t, nil)
	for i := 0; i < 3; i++ {
		if !e.srv.limiter.Allow("autocreate-ip:127.0.0.1", 3.0/3600, 3) {
			t.Fatalf("第 %d 次預燒 token 失敗", i+1)
		}
	}
	resp := discordCallback(t, e, discordStart(t, e, "login"))
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "1200" {
		t.Fatalf("限流應 429 + Retry-After 1200：%d %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if !strings.Contains(body, "過於頻繁") {
		t.Fatalf("限流頁文案不符：%s", trunc(body, 200))
	}
	if _, err := e.auth.FindUserByDiscordID("100000000000001234"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("限流時不應建立帳號，err=%v", err)
	}
}

func TestDiscordNonceOneShot(t *testing.T) {
	newFakeDiscord(t, fakeDiscordMe, nil)
	e := newDiscordEnv(t, nil)
	state := discordStart(t, e, "login")
	if resp := discordCallback(t, e, state); resp.StatusCode != http.StatusOK {
		t.Fatalf("首次 callback = %d", resp.StatusCode)
	}
	replay := discordCallback(t, e, state)
	body := bodyOf(t, replay)
	if replay.StatusCode != http.StatusBadRequest || !strings.Contains(body, "nonce 不符") {
		t.Fatalf("重放應 400 nonce 不符：%d %s", replay.StatusCode, trunc(body, 200))
	}
}

// 同名 nonce cookie 出現多個時必須 fail closed（cookie tossing）。注入的第二個
// cookie 帶「相同且合法」的 nonce 值並掛在較長路徑（cookiejar 會先送出），只有
// len(nonces)!=1 的檢查能擋下——舊的 r.Cookie 單值實作會放行，以此釘住行為。
func TestDiscordNonceDuplicateCookieFailsClosed(t *testing.T) {
	newFakeDiscord(t, fakeDiscordMe, nil)
	e := newDiscordEnv(t, nil)
	state := discordStart(t, e, "login")
	nonce := e.cookie(oauthNonceCookie)
	if nonce == "" {
		t.Fatal("找不到本次流程的 nonce cookie")
	}
	u, _ := url.Parse(e.ts.URL + "/")
	e.client.Jar.SetCookies(u, []*http.Cookie{{
		Name: oauthNonceCookie, Value: nonce, Path: "/login",
	}})
	resp := discordCallback(t, e, state)
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "nonce 不符") {
		t.Fatalf("重複 nonce cookie 應 400：%d %s", resp.StatusCode, trunc(body, 200))
	}
	if _, err := e.auth.FindUserByDiscordID("100000000000001234"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("攻擊請求不應建立帳號，err=%v", err)
	}
}

// 開放模式下 purpose=register 的建帳路徑必須與登入自動建帳共用限流桶，
// 不能換一條路徑就繞過 3 次/小時的建帳上限。
func TestDiscordRegisterSharesAutoCreateRateLimit(t *testing.T) {
	newFakeDiscord(t, fakeDiscordMe, nil)
	e := newDiscordEnv(t, nil)
	for i := 0; i < 3; i++ {
		if !e.srv.limiter.Allow("autocreate-ip:127.0.0.1", 3.0/3600, 3) {
			t.Fatalf("第 %d 次預燒 token 失敗", i+1)
		}
	}
	resp := discordCallback(t, e, discordStart(t, e, "register"))
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "1200" {
		t.Fatalf("註冊路徑應共用限流：%d %q %s", resp.StatusCode, resp.Header.Get("Retry-After"), trunc(body, 200))
	}
	if _, err := e.auth.FindUserByDiscordID("100000000000001234"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("限流時不應建立帳號，err=%v", err)
	}
}

// 所有決定性候選名稱都被佔用時：409 並隱藏 Discord 按鈕、直接顯示密碼註冊表單。
func TestDiscordLoginAutoCreateUsernameExhausted(t *testing.T) {
	newFakeDiscord(t, fakeDiscordMe, nil)
	e := newDiscordEnv(t, nil)
	taken := []string{
		"DUser", "DUser-1234", "DUser-001234",
		"discord-100000000000001234",
		"discord-100000000000001234-2", "discord-100000000000001234-3",
		"discord-100000000000001234-4", "discord-100000000000001234-5",
		"discord-100000000000001234-6", "discord-100000000000001234-7",
		"discord-100000000000001234-8", "discord-100000000000001234-9",
	}
	for i, name := range taken {
		if _, err := e.auth.CreateUser(auth.CreateUserParams{
			Username: name,
			Email:    fmt.Sprintf("pre%d@example.com", i),
		}); err != nil {
			t.Fatalf("預建 %q: %v", name, err)
		}
	}
	resp := discordCallback(t, e, discordStart(t, e, "login"))
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "請在下方表單改用其他名稱") {
		t.Fatalf("候選耗盡應 409：%d %s", resp.StatusCode, trunc(body, 300))
	}
	if strings.Contains(body, `href="/oauth/discord/start?purpose=login"`) {
		t.Fatalf("候選耗盡頁不應再顯示必定失敗的 Discord 按鈕")
	}
	if !strings.Contains(body, `action="/account/register"`) || !strings.Contains(body, `id="reg-user"`) {
		t.Fatalf("候選耗盡頁應直接提供密碼註冊表單：%s", trunc(body, 400))
	}
	if strings.Contains(body, "</details>") {
		t.Fatalf("隱藏 Discord 區塊時不得殘留 </details>")
	}
	// 在耗盡頁送出不合法的表單：重繪必須維持隱藏 Discord 按鈕（hide_discord 欄位）。
	form := url.Values{}
	form.Set("csrf", e.csrf(t))
	form.Set("username", "DUser")
	form.Set("email", "duser@example.com")
	form.Set("password", "short")
	form.Set("password2", "different")
	form.Set("hide_discord", "1")
	retry := e.postForm(t, "/account/register", form)
	retryBody := bodyOf(t, retry)
	if retry.StatusCode != http.StatusBadRequest {
		t.Fatalf("不合法表單應 400：%d", retry.StatusCode)
	}
	if strings.Contains(retryBody, `href="/oauth/discord/start?purpose=login"`) {
		t.Fatalf("錯誤重繪後仍應隱藏 Discord 按鈕：%s", trunc(retryBody, 300))
	}
}

// 註冊頁的 Discord 按鈕：開放模式指向 purpose=login（一鍵登入／首次自動建帳），
// 邀請制保留 purpose=register 並自動展開含邀請碼欄位的表單。
func TestRegisterPageDiscordCtaByMode(t *testing.T) {
	t.Run("開放模式", func(t *testing.T) {
		e := newDiscordEnv(t, nil)
		body := bodyOf(t, e.get(t, "/account/register"))
		if !strings.Contains(body, `href="/oauth/discord/start?purpose=login"`) {
			t.Fatalf("開放模式註冊頁 Discord 按鈕應指向登入：%s", trunc(body, 400))
		}
		if strings.Contains(body, `href="/oauth/discord/start?purpose=register`) {
			t.Fatal("開放模式註冊頁不應再出現 purpose=register 錨點（會繞過自動建帳限流桶）")
		}
		for _, want := range []string{"首次自動建立帳號", "若你曾用 email 密碼註冊"} {
			if !strings.Contains(body, want) {
				t.Fatalf("開放模式文案缺少 %q", want)
			}
		}
		if strings.Contains(body, `<details class="auth-more" open>`) {
			t.Fatal("開放模式表單預設應保持收合")
		}
	})
	t.Run("邀請制", func(t *testing.T) {
		e := newDiscordEnv(t, func(c *Config) { c.InviteOnly = true })
		body := bodyOf(t, e.get(t, "/account/register"))
		if !strings.Contains(body, "purpose=register") {
			t.Fatalf("邀請制 Discord 按鈕應指向註冊：%s", trunc(body, 400))
		}
		if !strings.Contains(body, `<details class="auth-more" open>`) {
			t.Fatal("邀請制應展開含邀請碼欄位的表單")
		}
	})
}
