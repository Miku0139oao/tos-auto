package httpapi

import (
	"net/http"
	"testing"
)

// 回歸測試：瀏覽器在 Domain 遷移後可能同時送出兩顆同名 tos_sess
// （先建立的舊 host-only cookie 排在前面）。伺服器必須逐一嘗試，
// 不能只取第一顆，否則使用者會陷入「登入成功卻一直被踢回登入頁」。
func TestSessionDuplicateCookiesResolveValidOne(t *testing.T) {
	e := newTestEnv(t, nil)
	u := mustUser(t, e.auth, "dupcookie", "user")
	sess, err := e.auth.CreateSession(u.ID, "test-agent", "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 不帶 jar 的客戶端，才能在同一請求塞入兩顆同名 cookie（死的第一顆）。
	plain := &http.Client{}

	req, err := http.NewRequest(http.MethodGet, e.ts.URL+"/account", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Cookie", "tos_sess=DEADDEADDEADDEAD; tos_sess="+sess)
	resp, err := plain.Do(req)
	if err != nil {
		t.Fatalf("GET /account: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("重複 cookie 下 GET /account = %d，預期 200；有效的那顆必須被採用", resp.StatusCode)
	}

	// /api/session 走同一套解析，也必須成功。
	req, err = http.NewRequest(http.MethodGet, e.ts.URL+"/api/session", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Cookie", "tos_sess=DEADDEADDEADDEAD; tos_sess="+sess)
	resp, err = plain.Do(req)
	if err != nil {
		t.Fatalf("GET /api/session: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("重複 cookie 下 GET /api/session = %d，預期 200", resp.StatusCode)
	}
}

// 未登入者開啟登入頁時，必須同時清掉 host-only 與 Domain 兩種 tos_sess 變體，
// 讓 Domain 遷移前留下的舊 cookie 不再被瀏覽器優先送出。
func TestLoginPageClearsStaleSessionCookieVariants(t *testing.T) {
	e := newTestEnv(t, func(c *Config) { c.CookieDomain = ".tos-ai.test" })
	resp := e.get(t, "/account/login")
	// 先看平常沒有 cookie 時不亂清：不應有 tos_sess 刪除指令。
	for _, c := range resp.Cookies() {
		if c.Name == sessCookie && c.MaxAge < 0 {
			t.Fatalf("無殘留 cookie 時不應刪除 %s", sessCookie)
		}
	}
	resp.Body.Close()

	plain := &http.Client{}
	req, err := http.NewRequest(http.MethodGet, e.ts.URL+"/account/login", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Cookie", "tos_sess=STALE-STALE-STALE")
	resp, err = plain.Do(req)
	if err != nil {
		t.Fatalf("GET /account/login: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /account/login = %d，預期 200", resp.StatusCode)
	}
	var hostOnly, domain []*http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name != sessCookie || c.MaxAge >= 0 {
			continue
		}
		if c.Domain == "" {
			hostOnly = append(hostOnly, c)
		} else if c.Domain == ".tos-ai.test" || c.Domain == "tos-ai.test" {
			// Go 序列化時會去掉前導點（RFC 6265），解析回來可能是無點版本。
			domain = append(domain, c)
		} else {
			t.Fatalf("刪除指令帶了非預期的 Domain %q", c.Domain)
		}
	}
	if len(hostOnly) != 1 || len(domain) != 1 {
		t.Fatalf("應各有一顆 host-only 與 Domain 刪除指令，得到 host-only=%d domain=%d（%v）",
			len(hostOnly), len(domain), resp.Cookies())
	}
}
