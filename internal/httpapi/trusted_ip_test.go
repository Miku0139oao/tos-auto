package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// 受信任來源（TOS_TRUSTED_IPS）不佔 per-IP 限流與每日配額桶；
// 未受信任來源仍受極小的 IP 桶約束。
func TestTrustedIPSkipsIPLimits(t *testing.T) {
	e := newTestEnv(t, func(c *Config) {
		c.TrustedIPs = []string{"203.0.113.9"}
		c.IPRPS = 1e-9
		c.IPBurst = 1
		c.IPDaily = 1
	})
	u := mustUser(t, e.auth, "trustuser", "user")
	raw, _, err := e.auth.CreateToken(u.ID, "test", time.Hour)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}

	call := func(ip string) int {
		req, err := http.NewRequest(http.MethodPost, e.ts.URL+"/mcp",
			strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+raw)
		req.Header.Set("X-Forwarded-For", ip)
		resp, err := e.client.Do(req)
		if err != nil {
			t.Fatalf("POST /mcp: %v", err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	// 未受信任 IP：burst=1，第二次必被 IP 桶擋下。
	if got := call("203.0.113.10"); got != 200 {
		t.Fatalf("未受信任第一次 = %d，預期 200", got)
	}
	if got := call("203.0.113.10"); got != 429 {
		t.Fatalf("未受信任第二次 = %d，預期 429", got)
	}

	// 受信任 IP：同一個極小 IP 桶下仍可連續通過（只計 user 桶）。
	if got := call("203.0.113.9"); got != 200 {
		t.Fatalf("受信任第一次 = %d，預期 200", got)
	}
	if got := call("203.0.113.9"); got != 200 {
		t.Fatalf("受信任第二次 = %d，預期 200", got)
	}
}
