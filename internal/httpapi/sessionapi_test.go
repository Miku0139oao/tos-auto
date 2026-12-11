package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/auth"
)

type apiSessionResp struct {
	UserID            int64  `json:"user_id"`
	Username          string `json:"username"`
	Role              string `json:"role"`
	MCPToken          string `json:"mcp_token"`
	MCPTokenExpiresAt string `json:"mcp_token_expires_at"`
}

func (e *testEnv) apiSession(t *testing.T, cookie string) apiSessionResp {
	t.Helper()
	req, err := httpNewRequest(e.ts.URL+"/api/session", cookie)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/session: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET /api/session = %d，預期 200", resp.StatusCode)
	}
	var out apiSessionResp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("回應不是 JSON：%v", err)
	}
	return out
}

func httpNewRequest(rawURL, cookie string) (*http.Request, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if cookie != "" {
		req.Header.Set("Cookie", sessCookie+"="+cookie)
	}
	return req, nil
}

func TestAPISessionIssuesShortLivedMCPToken(t *testing.T) {
	e := newTestEnv(t, nil)
	// 固定時鐘：token 到期對齊 15 分鐘窗界，用真實時鐘可能在窗界前幾毫秒
	// 造成偽陽性失敗；固定後「同窗重用」與到期時間都可精確斷言。
	fixed := time.Date(2026, 12, 11, 12, 7, 30, 0, time.UTC)
	e.srv.now = func() time.Time { return fixed }

	u := mustUser(t, e.auth, "apiuser", "user")
	raw, err := e.auth.CreateSession(u.ID, "test-agent", "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 沒有 cookie → 401 JSON。
	req, err := http.NewRequest(http.MethodGet, e.ts.URL+"/api/session", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/session（無 cookie）: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("無 cookie = %d，預期 401", resp.StatusCode)
	}

	first := e.apiSession(t, raw)
	if first.UserID != u.ID || first.Username != "apiuser" || first.Role != "user" {
		t.Fatalf("身分欄位不符：%+v", first)
	}
	if !strings.HasPrefix(first.MCPToken, "tos_") || len(first.MCPToken) < 40 {
		t.Fatalf("mcp_token 格式不對：%q", first.MCPToken)
	}
	exp, err := time.Parse(time.RFC3339, first.MCPTokenExpiresAt)
	if err != nil {
		t.Fatalf("mcp_token_expires_at 不是 RFC3339：%v", err)
	}
	wantExp := fixed.Truncate(sessionMCPTokenTTL).Add(sessionMCPTokenTTL)
	if !exp.Equal(wantExp) {
		t.Fatalf("到期時間 = %v，預期窗界 %v", exp, wantExp)
	}

	// 同一時間窗內重複呼叫必須拿到同一顆 token。
	second := e.apiSession(t, raw)
	if first.MCPToken != second.MCPToken || first.MCPTokenExpiresAt != second.MCPTokenExpiresAt {
		t.Fatalf("同一時間窗內 token 不一致：%q vs %q", first.MCPToken, second.MCPToken)
	}

	// 短效 token 可通過 MCP 認證並看到一般使用者的工具。
	resp, m := e.mcp(t, first.MCPToken, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if resp.StatusCode != 200 {
		t.Fatalf("tools/list = %d，預期 200", resp.StatusCode)
	}
	result, _ := m["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	names := map[string]bool{}
	for _, tl := range tools {
		if tm, ok := tl.(map[string]any); ok {
			if n, ok := tm["name"].(string); ok {
				names[n] = true
			}
		}
	}
	if !names["whoami"] || names["admin_only"] {
		t.Fatalf("工具清單不符（whoami=%v admin_only=%v）", names["whoami"], names["admin_only"])
	}

	// 篡改 MAC 內任一 byte → 401（注意：base64 尾字元有非規範位元，直接翻字串
	// 可能解碼出相同 bytes，必須解碼後改 byte 再編碼）。
	blob, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(first.MCPToken, "tos_"))
	if err != nil {
		t.Fatalf("decode token: %v", err)
	}
	blob[len(blob)-1] ^= 0x01
	tampered := "tos_" + base64.RawURLEncoding.EncodeToString(blob)
	if resp, _ := e.mcp(t, tampered, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); resp.StatusCode != 401 {
		t.Fatalf("篡改 token = %d，預期 401", resp.StatusCode)
	}

	// 撤銷 session（登出）後 token 立即失效。
	if err := e.auth.DeleteSession(raw); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if resp, _ := e.mcp(t, first.MCPToken, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); resp.StatusCode != 401 {
		t.Fatalf("撤銷 session 後 = %d，預期 401", resp.StatusCode)
	}
}

func TestAPISessionExpiredWindowAndDisabledUser(t *testing.T) {
	e := newTestEnv(t, nil)
	u := mustUser(t, e.auth, "apiuser2", "user")
	raw, err := e.auth.CreateSession(u.ID, "test-agent", "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 用上一個時間窗簽發 → 已過期。
	old, _, ok := e.srv.sessionMCPToken(auth.SessionHash(raw), time.Now().UTC().Add(-sessionMCPTokenTTL*2))
	if !ok {
		t.Fatal("sessionMCPToken 失敗")
	}
	if resp, _ := e.mcp(t, old, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); resp.StatusCode != 401 {
		t.Fatalf("過期 token = %d，預期 401", resp.StatusCode)
	}

	// 帳號停用 → 已簽發的短效 token 立即失效；停用會同交易刪除全部 session，
	// 因此 /api/session 正常回 401（403 僅是「session 尚存但帳號非 active」競態的防禦分支）。
	cur, _, _ := e.srv.sessionMCPToken(auth.SessionHash(raw), time.Now().UTC())
	if err := e.auth.SetStatus(u.ID, "disabled"); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}
	if resp, _ := e.mcp(t, cur, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); resp.StatusCode != 401 {
		t.Fatalf("停用後 token = %d，預期 401", resp.StatusCode)
	}
	req, err := httpNewRequest(e.ts.URL+"/api/session", raw)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/session（停用）: %v", err)
	}
	resp.Body.Close()
	// 正常情境 SetStatus 已刪除 session（invalidateCredentialsTx）→ 401；
	// 競態下 session 尚存時才會走 403 分支，兩者都代表憑證已不可用。
	if resp.StatusCode != 401 && resp.StatusCode != 403 {
		t.Fatalf("停用帳號 /api/session = %d，預期 401 或 403", resp.StatusCode)
	}
}
