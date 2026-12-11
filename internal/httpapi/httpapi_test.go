package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

type testEnv struct {
	db     *db.DB
	auth   *auth.Manager
	srv    *Server
	ts     *httptest.Server
	client *http.Client
}

func newTestEnv(t *testing.T, mutate func(*Config)) *testEnv {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	am := auth.New(d)
	baseAPI := toolapi.New(d)

	toolsFor := func(api *toolapi.API, admin bool) []mcp.Tool {
		tools := []mcp.Tool{
			{
				Name: "whoami", InputSchema: map[string]any{"type": "object"},
				Handler: func(args map[string]any) (any, error) {
					return map[string]any{"user_id": api.UserID()}, nil
				},
			},
			{
				Name: "remember", InputSchema: map[string]any{"type": "object"},
				Handler: func(args map[string]any) (any, error) {
					text, _ := args["text"].(string)
					id, err := api.RememberNote(db.AgentNote{Kind: "測試", Text: text})
					if err != nil {
						return nil, err
					}
					return map[string]any{"id": id}, nil
				},
			},
			{
				Name: "recall", InputSchema: map[string]any{"type": "object"},
				Handler: func(args map[string]any) (any, error) {
					return api.RecallNotes("", "", 0)
				},
			},
			{
				Name: "admin_only", AdminOnly: true, InputSchema: map[string]any{"type": "object"},
				Handler: func(args map[string]any) (any, error) { return map[string]any{"ok": true}, nil },
			},
		}
		return mcp.FilterVisible(tools, admin)
	}

	cfg := Config{
		BaseURL:        "https://tos-ai.test",
		StateKey:       []byte("0123456789abcdef0123456789abcdef"),
		IPHashKey:      []byte("abcdef0123456789abcdef0123456789"),
		CookieInsecure: true,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	srv := New(cfg, d, am, baseAPI, toolsFor, t.Logf)
	t.Cleanup(srv.Close)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	client := ts.Client()
	client.Jar = jar
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return nil // 跟隨重新導向（登入 → /account）
	}
	return &testEnv{db: d, auth: am, srv: srv, ts: ts, client: client}
}

func (e *testEnv) get(t *testing.T, path string) *http.Response {
	t.Helper()
	resp, err := e.client.Get(e.ts.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	return resp
}

func (e *testEnv) postForm(t *testing.T, path string, form url.Values) *http.Response {
	t.Helper()
	resp, err := e.client.PostForm(e.ts.URL+path, form)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	return resp
}

func (e *testEnv) cookie(name string) string {
	u, _ := url.Parse(e.ts.URL + "/")
	for _, c := range e.client.Jar.Cookies(u) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

func (e *testEnv) csrf(t *testing.T) string {
	t.Helper()
	if v := e.cookie(csrfCookie); v != "" {
		return v
	}
	t.Fatal("找不到 CSRF cookie（請先 GET 任一表單頁）")
	return ""
}

func (e *testEnv) mcp(t *testing.T, token, body string) (*http.Response, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.ts.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("POST /mcp: %v", err)
	}
	var m map[string]any
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
			t.Fatalf("回應不是 JSON：%v", err)
		}
	}
	return resp, m
}

func bodyOf(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("讀取 body: %v", err)
	}
	return string(b)
}

func mustUser(t *testing.T, am *auth.Manager, username, role string) auth.User {
	t.Helper()
	u, err := am.CreateUser(auth.CreateUserParams{Username: username, Email: username + "@example.com", Role: role})
	if err != nil {
		t.Fatalf("CreateUser(%s): %v", username, err)
	}
	return u
}

func TestHealthzAndWellKnown(t *testing.T) {
	e := newTestEnv(t, nil)
	resp := e.get(t, "/healthz")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz = %d", resp.StatusCode)
	}
	resp = e.get(t, "/.well-known/oauth-protected-resource")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("well-known = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("well-known Content-Type = %q", ct)
	}
}

func TestMCPAuthAndInitialize(t *testing.T) {
	e := newTestEnv(t, nil)
	u := mustUser(t, e.auth, "alice", "user")
	tok, _, err := e.auth.CreateToken(u.ID, "test", 0)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}

	// 未帶 token → 401 + WWW-Authenticate
	resp, _ := e.mcp(t, "", `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未認證 = %d", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("缺少 WWW-Authenticate：%q", resp.Header.Get("WWW-Authenticate"))
	}

	// GET /mcp → 405
	getResp := e.get(t, "/mcp")
	if getResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp = %d", getResp.StatusCode)
	}

	// initialize 版本協商：2025-06-18 原值回覆；2025-03-26 回 2025-11-25
	resp, m := e.mcp(t, tok, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initialize = %d", resp.StatusCode)
	}
	if got := m["result"].(map[string]any)["protocolVersion"]; got != "2025-06-18" {
		t.Fatalf("protocolVersion = %v", got)
	}
	_, m = e.mcp(t, tok, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if got := m["result"].(map[string]any)["protocolVersion"]; got != "2025-11-25" {
		t.Fatalf("2025-03-26 → %v，期望 2025-11-25", got)
	}

	// batch → 400
	resp, _ = e.mcp(t, tok, `[{"jsonrpc":"2.0","id":3,"method":"ping"}]`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("batch = %d，期望 400", resp.StatusCode)
	}

	// 通知 → 202
	resp, _ = e.mcp(t, tok, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("notification = %d，期望 202", resp.StatusCode)
	}

	// 隱藏的管理工具：tools/list 不出現、呼叫回 -32602 Unknown tool
	_, m = e.mcp(t, tok, `{"jsonrpc":"2.0","id":4,"method":"tools/list"}`)
	names := map[string]bool{}
	for _, raw := range m["result"].(map[string]any)["tools"].([]any) {
		names[raw.(map[string]any)["name"].(string)] = true
	}
	if names["admin_only"] {
		t.Fatal("一般使用者的 tools/list 不應包含 admin_only")
	}
	_, m = e.mcp(t, tok, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"admin_only","arguments":{}}}`)
	errObj := m["error"].(map[string]any)
	if errObj["message"] != "Unknown tool: admin_only" {
		t.Fatalf("隱藏工具錯誤 = %v", errObj)
	}

	// Accept: text/event-stream 但工具很快完成 → 仍回 JSON（快路徑）
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":6,"method":"ping"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+tok)
	sseResp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("SSE 快路徑: %v", err)
	}
	defer sseResp.Body.Close()
	if ct := sseResp.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("快路徑 Content-Type = %q", ct)
	}
}

// 租戶隔離：不同 token 的筆記互不可見；admin 看得到管理工具。
func TestMCPTenantIsolation(t *testing.T) {
	e := newTestEnv(t, nil)
	u1 := mustUser(t, e.auth, "alice", "user")
	u2 := mustUser(t, e.auth, "bob", "user")
	admin := mustUser(t, e.auth, "root", "admin")
	tok1, _, _ := e.auth.CreateToken(u1.ID, "t1", 0)
	tok2, _, _ := e.auth.CreateToken(u2.ID, "t2", 0)
	tokA, _, _ := e.auth.CreateToken(admin.ID, "ta", 0)

	if _, m := e.mcp(t, tok1, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"remember","arguments":{"text":"一號的筆記"}}}`); m["result"].(map[string]any)["isError"].(bool) {
		t.Fatalf("remember 失敗：%v", m)
	}
	// whoami 應回各自 ID（per-request API 身分正確）
	_, m := e.mcp(t, tok1, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"whoami","arguments":{}}}`)
	text := m["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, `"user_id":`+strconv.FormatInt(u1.ID, 10)) {
		t.Fatalf("whoami = %s", text)
	}
	// u2 看不到 u1 的筆記
	_, m = e.mcp(t, tok2, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"recall","arguments":{}}}`)
	text = m["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(text, "一號的筆記") {
		t.Fatalf("u2 看到 u1 的筆記：%s", text)
	}
	// admin 的 tools/list 包含 admin_only
	_, m = e.mcp(t, tokA, `{"jsonrpc":"2.0","id":4,"method":"tools/list"}`)
	found := false
	for _, raw := range m["result"].(map[string]any)["tools"].([]any) {
		if raw.(map[string]any)["name"] == "admin_only" {
			found = true
		}
	}
	if !found {
		t.Fatal("admin 的 tools/list 應包含 admin_only")
	}
}

// 每使用者速率限制（burst=1 時第二次立即拒絕）。
func TestMCPRateLimit(t *testing.T) {
	e := newTestEnv(t, func(c *Config) {
		c.UserRPS = 1e-9
		c.UserBurst = 1
	})
	u := mustUser(t, e.auth, "alice", "user")
	tok, _, _ := e.auth.CreateToken(u.ID, "t", 0)
	if resp, _ := e.mcp(t, tok, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("第一次 = %d", resp.StatusCode)
	}
	resp, _ := e.mcp(t, tok, `{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("第二次 = %d，期望 429", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("429 應帶 Retry-After")
	}
}

// 每日配額（UserDaily=1）。
func TestMCPDailyQuota(t *testing.T) {
	e := newTestEnv(t, func(c *Config) {
		c.UserDaily = 1
	})
	u := mustUser(t, e.auth, "alice", "user")
	tok, _, _ := e.auth.CreateToken(u.ID, "t", 0)
	if resp, _ := e.mcp(t, tok, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("第一次 = %d", resp.StatusCode)
	}
	resp, _ := e.mcp(t, tok, `{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("第二次 = %d，期望 429", resp.StatusCode)
	}
	// Close 會把計數寫進 DB。
	e.srv.Close()
	day := time.Now().In(sgt).Format("2006-01-02")
	if n, _ := e.db.UsageDailyCount(u.ID, day); n != 1 {
		t.Fatalf("DB 用量 = %d，期望 1", n)
	}
}

// 完整註冊（邀請碼）→ session 登入 → 匯出 → 刪除。
func TestRegisterLoginExportDelete(t *testing.T) {
	e := newTestEnv(t, nil)
	invite, err := e.auth.CreateInvite(0, 1, time.Hour, "test")
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}

	// 需要先 GET 取得 CSRF cookie
	e.get(t, "/account/register")
	resp := e.postForm(t, "/account/register", url.Values{
		"csrf":      {e.csrf(t)},
		"invite":    {invite},
		"username":  {"alice"},
		"email":     {"alice@example.com"},
		"password":  {"password12345"},
		"password2": {"password12345"},
	})
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "恢復碼") {
		t.Fatalf("註冊 = %d，body 片段：%s", resp.StatusCode, trunc(body, 300))
	}
	if e.cookie(sessCookie) == "" {
		t.Fatal("註冊後應有 session cookie")
	}

	// 已登入：帳號頁 200
	resp = e.get(t, "/account")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/account = %d", resp.StatusCode)
	}

	// 建立 token → 以 token 呼叫 MCP 寫入筆記
	e.get(t, "/account/tokens")
	resp = e.postForm(t, "/account/tokens", url.Values{
		"csrf": {e.csrf(t)}, "action": {"create"}, "name": {"測試"},
	})
	tokenBody := bodyOf(t, resp)
	if !strings.Contains(tokenBody, "tos_") {
		t.Fatalf("建立 token 頁面應顯示明碼：%s", trunc(tokenBody, 300))
	}
	rawToken := extractToken(tokenBody)
	if rawToken == "" {
		t.Fatal("無法從頁面擷取 token")
	}
	if _, m := e.mcp(t, rawToken, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"remember","arguments":{"text":"匯出測試筆記"}}}`); m["result"].(map[string]any)["isError"].(bool) {
		t.Fatalf("remember 失敗：%v", m)
	}

	// 匯出
	resp = e.get(t, "/account/export")
	export := bodyOf(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(export, "匯出測試筆記") {
		t.Fatalf("匯出 = %d：%s", resp.StatusCode, trunc(export, 300))
	}

	// 刪除帳號（confirm 名稱需相符）
	e.get(t, "/account/delete")
	resp = e.postForm(t, "/account/delete", url.Values{"csrf": {e.csrf(t)}, "confirm": {"alice"}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("刪除 = %d", resp.StatusCode)
	}
	if _, err := e.auth.FindUserByUsername("alice"); err == nil {
		t.Fatal("帳號應已刪除")
	}
}

// 登入失敗 5 次後封鎖（429）；正確密碼也不放行直到視窗過期。
func TestLoginFailWindow(t *testing.T) {
	e := newTestEnv(t, nil)
	hash, err := auth.HashPassword("correct-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.auth.CreateUser(auth.CreateUserParams{Username: "alice", Email: "alice@example.com", PasswordHash: hash}); err != nil {
		t.Fatal(err)
	}
	e.get(t, "/account/login")
	for i := 0; i < 5; i++ {
		resp := e.postForm(t, "/account/login", url.Values{
			"csrf": {e.csrf(t)}, "username": {"alice"}, "password": {"wrong-password"},
		})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("第 %d 次失敗登入 = %d，期望 401", i+1, resp.StatusCode)
		}
	}
	resp := e.postForm(t, "/account/login", url.Values{
		"csrf": {e.csrf(t)}, "username": {"alice"}, "password": {"correct-password-123"},
	})
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("封鎖後登入 = %d，期望 429", resp.StatusCode)
	}
}

// 正確登入 → 303 導向 /account（client 自動跟隨後 200）。
func TestLoginSuccess(t *testing.T) {
	e := newTestEnv(t, nil)
	hash, _ := auth.HashPassword("correct-password-123")
	if _, err := e.auth.CreateUser(auth.CreateUserParams{Username: "alice", Email: "alice@example.com", PasswordHash: hash}); err != nil {
		t.Fatal(err)
	}
	e.get(t, "/account/login")
	resp := e.postForm(t, "/account/login", url.Values{
		"csrf": {e.csrf(t)}, "username": {"alice"}, "password": {"correct-password-123"},
	})
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "@alice") {
		t.Fatalf("登入後 = %d：%s", resp.StatusCode, trunc(body, 300))
	}
}

// CSRF 缺失 → 403，不建立 session。
func TestLoginRequiresCSRF(t *testing.T) {
	e := newTestEnv(t, nil)
	hash, _ := auth.HashPassword("correct-password-123")
	if _, err := e.auth.CreateUser(auth.CreateUserParams{Username: "alice", Email: "alice@example.com", PasswordHash: hash}); err != nil {
		t.Fatal(err)
	}
	resp := e.postForm(t, "/account/login", url.Values{
		"username": {"alice"}, "password": {"correct-password-123"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("無 CSRF 登入 = %d，期望 403", resp.StatusCode)
	}
	if e.cookie(sessCookie) != "" {
		t.Fatal("不得建立 session")
	}
}

// 已使用／無效的邀請碼不可註冊。
func TestRegisterInvalidInvite(t *testing.T) {
	e := newTestEnv(t, nil)
	invite, _ := e.auth.CreateInvite(0, 1, time.Hour, "")
	if err := e.auth.ConsumeInvite(invite, 12345); err != nil {
		t.Fatalf("預先用掉邀請碼: %v", err)
	}
	e.get(t, "/account/register")
	resp := e.postForm(t, "/account/register", url.Values{
		"csrf": {e.csrf(t)}, "invite": {invite}, "username": {"alice"},
		"email": {"alice@example.com"}, "password": {"password12345"}, "password2": {"password12345"},
	})
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "邀請碼") {
		t.Fatalf("無效邀請碼 = %d：%s", resp.StatusCode, trunc(body, 300))
	}
}

// clientIP：只信任 loopback peer 的單一值 XFF；其餘一律用 RemoteAddr。
func TestClientIP(t *testing.T) {
	e := newTestEnv(t, nil)
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.RemoteAddr = "127.0.0.1:5555"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	if ip := e.srv.clientIP(req); ip != "203.0.113.9" {
		t.Fatalf("loopback + 單一 XFF = %q", ip)
	}
	req.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1")
	if ip := e.srv.clientIP(req); ip != "127.0.0.1" {
		t.Fatalf("多值 XFF 應忽略 = %q", ip)
	}
	req2 := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req2.RemoteAddr = "198.51.100.7:5555"
	req2.Header.Set("X-Forwarded-For", "203.0.113.9")
	if ip := e.srv.clientIP(req2); ip != "198.51.100.7" {
		t.Fatalf("非 loopback peer 應忽略 XFF = %q", ip)
	}
}

// trunc 截短測試輸出。
func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// extractToken 從 token 建立頁擷取 tos_ 開頭的明碼。
func extractToken(body string) string {
	i := strings.Index(body, "tos_")
	if i < 0 {
		return ""
	}
	j := i
	for j < len(body) {
		c := body[j]
		if c == '<' || c == '"' || c == '\'' || c == ' ' || c == '\n' {
			break
		}
		j++
	}
	return body[i:j]
}

// 驗證：Token TTL 選項、已登入密碼變更、無密碼時阻擋解除 Discord 綁定、以及 CSP script-src sha256 一致。
func TestAccountPasswordDiscordUnlinkAndTokenTTL(t *testing.T) {
	e := newTestEnv(t, nil)
	// 建立無密碼 Discord 帳號
	u, err := e.auth.CreateUser(auth.CreateUserParams{
		Username:  "duser",
		Email:     "duser@example.com",
		DiscordID: "999888777",
		Role:      "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := e.auth.CreateSession(u.ID, "ua", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	uURL, _ := url.Parse(e.ts.URL + "/")
	e.client.Jar.SetCookies(uURL, []*http.Cookie{{Name: sessCookie, Value: sess, Path: "/"}})

	// 取得 /account 並驗證 CSP sha256 含實際腳本雜湊，且已綁定 Discord 時模板完整渲染不截斷
	resp := e.get(t, "/account")
	csp := resp.Header.Get("Content-Security-Policy")
	body := bodyOf(t, resp)
	if !strings.Contains(csp, "script-src 'sha256-"+accountScriptHash+"'") {
		t.Fatalf("CSP 未包含預期 sha256：%q", csp)
	}
	if !strings.Contains(body, accountScript) {
		t.Fatal("渲染頁面未完整包含 accountScript")
	}
	if !strings.Contains(body, "999888777") || !strings.Contains(body, "資料主權與匯出") {
		t.Fatalf("/account 渲染未包含 Discord ID 或後方區塊遭截斷：\n%s", trunc(body, 600))
	}

	// 無密碼時解除 Discord 綁定必須被拒
	resp = e.postForm(t, "/account/discord/unlink", url.Values{"csrf": {e.csrf(t)}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("無密碼解除綁定 = %d，期望 400", resp.StatusCode)
	}

	// 設定備援密碼後才可解除 Discord 綁定
	resp = e.postForm(t, "/account/password", url.Values{
		"csrf": {e.csrf(t)}, "password": {"BackupPass#2026"}, "password2": {"BackupPass#2026"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("設定備援密碼 = %d", resp.StatusCode)
	}
	_ = bodyOf(t, resp)
	resp = e.postForm(t, "/account/discord/unlink", url.Values{"csrf": {e.csrf(t)}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("設密碼後解除綁定 = %d", resp.StatusCode)
	}
	updated, _ := e.auth.FindUserByID(u.ID)
	if updated.DiscordID != "" {
		t.Fatalf("DiscordID 應已清空，實際=%q", updated.DiscordID)
	}

	// 建立 30 天與永久 token
	e.get(t, "/account/tokens")
	for _, ttl := range []string{"30d", "never"} {
		r := e.postForm(t, "/account/tokens", url.Values{
			"csrf": {e.csrf(t)}, "action": {"create"}, "name": {"tok-" + ttl}, "ttl": {ttl},
		})
		b := bodyOf(t, r)
		if r.StatusCode != http.StatusOK || extractToken(b) == "" {
			t.Fatalf("建立 ttl=%s token 失敗 (%d)", ttl, r.StatusCode)
		}
	}
	tokens, err := e.auth.ListTokens(u.ID)
	if err != nil || len(tokens) != 2 {
		t.Fatalf("tokens = %+v, err=%v", tokens, err)
	}
	if tokens[0].ExpiresAt == "" || tokens[1].ExpiresAt != "" {
		t.Fatalf("TTL 寫入不符：30d=%q, never=%q", tokens[0].ExpiresAt, tokens[1].ExpiresAt)
	}
}

// 驗證：Discord OAuth redirect_uri 預設為 /login、nonce cookie Path=/、/login 依參數轉導或收 callback。
func TestDiscordOAuthRedirectLoginAndCallback(t *testing.T) {
	e := newTestEnv(t, func(c *Config) {
		c.BaseURL = "https://tos-ai.app"
		c.DiscordClientID = "dummy-client-id"
		c.DiscordClientSecret = "dummy-client-secret"
	})

	// 1. 無 query 访问 /login -> 導向 /account/login
	noRedirClient := &http.Client{
		Jar: e.client.Jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	rPlain, err := noRedirClient.Get(e.ts.URL + "/login?next=%2Faccount%2Ftokens")
	if err != nil {
		t.Fatal(err)
	}
	_ = bodyOf(t, rPlain)
	if rPlain.StatusCode != http.StatusSeeOther || rPlain.Header.Get("Location") != "/account/login?next=%2Faccount%2Ftokens" {
		t.Fatalf("GET /login = %d Location=%q", rPlain.StatusCode, rPlain.Header.Get("Location"))
	}

	// 2. /account/login 應同時顯示 Passkey 與 Discord 按鈕
	loginHTML := bodyOf(t, e.get(t, "/account/login"))
	if !strings.Contains(loginHTML, `/oauth/discord/start?purpose=login`) || !strings.Contains(loginHTML, `id="pk-login-btn"`) {
		t.Fatalf("/account/login 缺少 Discord 或 Passkey 按鈕")
	}

	// 3. /oauth/discord/start redirect_uri 應為 https://tos-ai.app/login 且 nonce cookie Path=/
	rStart, err := noRedirClient.Get(e.ts.URL + "/oauth/discord/start?purpose=login")
	if err != nil {
		t.Fatal(err)
	}
	_ = bodyOf(t, rStart)
	if rStart.StatusCode != http.StatusSeeOther {
		t.Fatalf("discord/start = %d，期望 303", rStart.StatusCode)
	}
	loc, err := url.Parse(rStart.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if got := loc.Query().Get("redirect_uri"); got != "https://tos-ai.app/login" {
		t.Fatalf("redirect_uri = %q，want https://tos-ai.app/login", got)
	}
	var nonceFound bool
	for _, c := range rStart.Cookies() {
		if c.Name == oauthNonceCookie {
			nonceFound = true
			if c.Path != "/" {
				t.Fatalf("oauthNonceCookie Path = %q，want /", c.Path)
			}
		}
	}
	if !nonceFound {
		t.Fatal("未設定 tos_oauth_nonce cookie")
	}

	// 4. 帶 OAuth error 至 /login 應由 callback 處理並附上 CSP 標頭
	rCB, err := noRedirClient.Get(e.ts.URL + "/login?error=access_denied&state=x")
	if err != nil {
		t.Fatal(err)
	}
	cbBody := bodyOf(t, rCB)
	if rCB.StatusCode != http.StatusBadRequest || !strings.Contains(cbBody, "Discord 授權未完成") {
		t.Fatalf("/login callback 處理不符：%d %s", rCB.StatusCode, trunc(cbBody, 200))
	}
	csp := rCB.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'sha256-"+accountScriptHash+"'") {
		t.Fatalf("/login callback 缺少 CSP：%q", csp)
	}
	if !strings.Contains(csp, "connect-src 'self'") {
		t.Fatalf("CSP 必須包含 connect-src 'self' 以支援 Passkey fetch：%q", csp)
	}
}

// 驗證：使用者使用日誌（含 IP、MCP 工具摘要、session）與管理員全站日誌權限隔離。
func TestUserLogsAndAdminView(t *testing.T) {
	e := newTestEnv(t, nil)
	pwHash, _ := auth.HashPassword("StrongPass#2026")
	adminUser, err := e.auth.CreateUser(auth.CreateUserParams{
		Username: "opadmin", Email: "op@example.com", PasswordHash: pwHash, Role: "admin",
	})
	if err != nil {
		t.Fatal(err)
	}
	regUser, err := e.auth.CreateUser(auth.CreateUserParams{
		Username: "bobuser", Email: "bob@example.com", PasswordHash: pwHash, Role: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	bobTok, _, err := e.auth.CreateToken(regUser.ID, "bob-cli", 0)
	if err != nil {
		t.Fatal(err)
	}

	// Bob 以特定來源 IP 呼叫 MCP whoami
	mcpReq, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"whoami","arguments":{"query":"蒼壁"}}}`))
	mcpReq.Header.Set("Authorization", "Bearer "+bobTok)
	mcpReq.Header.Set("Content-Type", "application/json")
	mcpReq.Header.Set("X-Forwarded-For", "203.0.113.42")
	mcpResp, err := http.DefaultClient.Do(mcpReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = bodyOf(t, mcpResp)
	if mcpResp.StatusCode != http.StatusOK {
		t.Fatalf("MCP whoami = %d", mcpResp.StatusCode)
	}

	// Bob 登入網頁並檢視 /account/logs（可看到自己的日誌與 IP，但不可進 /account/admin）
	_ = bodyOf(t, e.get(t, "/account/login"))
	_ = bodyOf(t, e.postForm(t, "/account/login", url.Values{
		"csrf": {e.csrf(t)}, "username": {"bobuser"}, "password": {"StrongPass#2026"},
	}))
	logsHTML := bodyOf(t, e.get(t, "/account/logs"))
	if !strings.Contains(logsHTML, "whoami") || !strings.Contains(logsHTML, "203.0.113.42") || !strings.Contains(logsHTML, "login:password") {
		t.Fatalf("/account/logs 缺少預期日誌或 IP：\n%s", trunc(logsHTML, 700))
	}
	rAdminForbidden := e.get(t, "/account/admin")
	_ = bodyOf(t, rAdminForbidden)
	if rAdminForbidden.StatusCode != http.StatusForbidden {
		t.Fatalf("非管理員存取 /account/admin = %d，期望 403", rAdminForbidden.StatusCode)
	}

	// 改用 admin 登入 -> /account/admin 可看到全站使用者統計與 Bob 的來源 IP
	_ = bodyOf(t, e.postForm(t, "/account/logout", url.Values{"csrf": {e.csrf(t)}}))
	_ = bodyOf(t, e.get(t, "/account/login"))
	_ = bodyOf(t, e.postForm(t, "/account/login", url.Values{
		"csrf": {e.csrf(t)}, "username": {adminUser.Username}, "password": {"StrongPass#2026"},
	}))
	adminHTML := bodyOf(t, e.get(t, "/account/admin"))
	if !strings.Contains(adminHTML, "@bobuser") || !strings.Contains(adminHTML, "203.0.113.42") || !strings.Contains(adminHTML, "whoami") {
		t.Fatalf("/account/admin 未顯示使用者活動與 IP：\n%s", trunc(adminHTML, 800))
	}

	// 匯出 JSON 應包含 logs
	expBody := bodyOf(t, e.get(t, "/account/export"))
	if !strings.Contains(expBody, `"logs"`) {
		t.Fatalf("/account/export 缺少 logs 欄位")
	}
}

// 驗證：改密碼會撤銷所有其他 session（含目前這顆，再輪換成新的）；登出必須帶 CSRF。
func TestPasswordChangeRevokesAllSessionsAndLogoutCSRF(t *testing.T) {
	e := newTestEnv(t, nil)
	hash, err := auth.HashPassword("correct-password-123")
	if err != nil {
		t.Fatal(err)
	}
	u, err := e.auth.CreateUser(auth.CreateUserParams{
		Username: "pwuser", Email: "pwuser@example.com", PasswordHash: hash, Role: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	sessA, err := e.auth.CreateSession(u.ID, "ua-a", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	sessB, err := e.auth.CreateSession(u.ID, "ua-b", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	uURL, _ := url.Parse(e.ts.URL + "/")
	e.client.Jar.SetCookies(uURL, []*http.Cookie{{Name: sessCookie, Value: sessA, Path: "/"}})
	_ = bodyOf(t, e.get(t, "/account")) // 取得 CSRF cookie

	// 沒有 CSRF token 的登出必須被拒。
	resp := e.postForm(t, "/account/logout", url.Values{})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("無 CSRF 登出 = %d，期望 400", resp.StatusCode)
	}
	_ = bodyOf(t, resp)

	// 修改密碼（需帶目前密碼）。
	resp = e.postForm(t, "/account/password", url.Values{
		"csrf": {e.csrf(t)}, "current_password": {"correct-password-123"},
		"password": {"NewStrongPass#2026"}, "password2": {"NewStrongPass#2026"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("修改密碼 = %d，期望 200（跟隨轉址後的 /account）", resp.StatusCode)
	}
	_ = bodyOf(t, resp)

	// 另一個裝置的 session 必須失效。
	if _, err := e.auth.ResolveSession(sessB); err == nil {
		t.Fatal("改密碼後其他裝置的 session 仍有效")
	}
	// 目前這顆舊 session 也應失效（已輪換）。
	if _, err := e.auth.ResolveSession(sessA); err == nil {
		t.Fatal("改密碼後舊 session 仍有效")
	}
	// 瀏覽器已換上新的 session cookie，改完仍可正常存取。
	me := bodyOf(t, e.get(t, "/account"))
	if !strings.Contains(me, "@pwuser") {
		t.Fatalf("改密碼後新 session 應可存取 /account：\n%s", trunc(me, 400))
	}
}

// 帳號中心每頁都要帶品牌 App 圖示（data URI）：favicon 與頂欄 BrandMark，
// 且不得被 html/template 的 URL 過濾器換成 #ZgotmplZ。
func TestAccountPagesUseBrandIcon(t *testing.T) {
	env := newTestEnv(t, nil)
	resp := env.get(t, "/account/login")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /account/login = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	page := string(body)
	if n := strings.Count(page, "data:image/png;base64,"); n < 2 {
		t.Errorf("favicon 與 BrandMark 應各帶一個 data URI，找到 %d 個", n)
	}
	if strings.Contains(page, "ZgotmplZ") {
		t.Error("data URI 被 html/template URL 過濾器攔截（須改用 template.URL）")
	}
	if !strings.Contains(page, `rel="icon"`) || !strings.Contains(page, "brand-mark") {
		t.Error("缺少 favicon 或 BrandMark 標記")
	}
}
