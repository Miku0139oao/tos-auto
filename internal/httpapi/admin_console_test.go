package httpapi

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/db"
)

// loginAs 以指定帳號建立 session 並放進測試 client 的 cookie jar。
func loginAs(t *testing.T, e *testEnv, u auth.User) {
	t.Helper()
	sess, err := e.auth.CreateSession(u.ID, "admin-console-test", "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateSession(%s): %v", u.Username, err)
	}
	uURL, _ := url.Parse(e.ts.URL + "/")
	e.client.Jar.SetCookies(uURL, []*http.Cookie{{Name: sessCookie, Value: sess, Path: "/"}})
}

func userPath(id int64) string { return "/admin/users/" + strconv.FormatInt(id, 10) }

// requireAdmin：未登入 → 登入頁（next 保留 /admin）；非 admin → 404；admin → 200 且帶 CSP；
// /account/admin 與 /admin 皆 301 到 /admin/overview。
func TestAdminConsoleGateCSPAndRedirects(t *testing.T) {
	e := newTestEnv(t, nil)
	admin := mustUser(t, e.auth, "rootadmin", "admin")
	bob := mustUser(t, e.auth, "plainbob", "user")

	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	// 未登入：303 導向登入頁並保留 next。
	resp, err := noRedirect.Get(e.ts.URL + "/admin/overview")
	if err != nil {
		t.Fatalf("未登入 GET /admin/overview: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("未登入 = %d，期望 303", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "/account/login?next=") || !strings.Contains(loc, "%2Fadmin%2Foverview") {
		t.Fatalf("未登入導向 = %q", loc)
	}

	// 非 admin：一律 404（不洩漏頁面存在性），變更路由（POST）同樣 404。
	loginAs(t, e, bob)
	for _, p := range []string{"/admin/overview", "/admin/users", userPath(admin.ID), "/admin/audit", "/admin/audit/export.csv"} {
		r := e.get(t, p)
		_ = bodyOf(t, r)
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("非 admin GET %s = %d，期望 404", p, r.StatusCode)
		}
	}
	if r := e.postForm(t, "/admin/plans", url.Values{"free": {"1"}, "pro": {"2"}}); r.StatusCode != http.StatusNotFound {
		t.Fatalf("非 admin POST /admin/plans = %d，期望 404", r.StatusCode)
	}
	if r := e.postForm(t, userPath(admin.ID), url.Values{"action": {"disable"}}); r.StatusCode != http.StatusNotFound {
		t.Fatalf("非 admin POST /admin/users/{id} = %d，期望 404", r.StatusCode)
	}

	// admin：四頁皆 200，且 /admin/* 一律掛零外部請求 CSP（含 frame-ancestors 'none'）。
	loginAs(t, e, admin)
	for _, p := range []string{"/admin/overview", "/admin/users", userPath(bob.ID), "/admin/audit"} {
		r := e.get(t, p)
		body := bodyOf(t, r)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("admin GET %s = %d：%s", p, r.StatusCode, trunc(body, 300))
		}
		csp := r.Header.Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Fatalf("%s CSP = %q", p, csp)
		}
		if p == "/admin/overview" && !strings.Contains(body, "管理總覽") {
			t.Fatalf("admin overview 內容錯誤：%s", trunc(body, 300))
		}
	}
	// 不存在的使用者 → 404。
	if r := e.get(t, userPath(99999)); r.StatusCode != http.StatusNotFound {
		t.Fatalf("不存在使用者 = %d", r.StatusCode)
	}

	// 舊路徑 301 → /admin/overview。
	for _, p := range []string{"/account/admin", "/admin"} {
		r, err := noRedirect.Get(e.ts.URL + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusMovedPermanently || r.Header.Get("Location") != "/admin/overview" {
			t.Fatalf("%s = %d → %q，期望 301 /admin/overview", p, r.StatusCode, r.Header.Get("Location"))
		}
	}
}

// 隱私（§2/§6.2）：使用者詳情頁 HTML 不得含種子筆記的 title/body，只顯示數量與允許欄位。
func TestAdminUserDetailPrivacy(t *testing.T) {
	e := newTestEnv(t, nil)
	admin := mustUser(t, e.auth, "rootadmin", "admin")
	victim := mustUser(t, e.auth, "victimuser", "user")
	loginAs(t, e, admin)

	const secret = "極機密筆記內容-不可外洩-9c1d"
	if _, err := e.db.SaveAgentNoteFor(victim.ID, db.AgentNote{
		Kind: "秘密分類", Key: "secret-key", Text: secret, Source: "secret-source",
	}); err != nil {
		t.Fatalf("SaveAgentNoteFor: %v", err)
	}
	if _, _, err := e.auth.CreateToken(victim.ID, "cli", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.SQL().Exec(`UPDATE api_tokens SET last_ip = '203.0.113.77' WHERE user_id = ?`, victim.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.db.SaveCheckupBinding(victim.ID, 776655, []byte("TOKEN-CIPHER-SECRET-9911"), "2026-12-12T00:00:00Z", ""); err != nil {
		t.Fatal(err)
	}

	page := bodyOf(t, e.get(t, userPath(victim.ID)))
	for _, want := range []string{"@victimuser", "203.0.113.77", "776655", "私人筆記", "健檢綁定"} {
		if !strings.Contains(page, want) {
			t.Fatalf("詳情頁缺少 %q：%s", want, trunc(page, 800))
		}
	}
	for _, banned := range []string{secret, "秘密分類", "secret-key", "secret-source", "TOKEN-CIPHER-SECRET-9911"} {
		if strings.Contains(page, banned) {
			t.Fatalf("詳情頁洩漏筆記/密文內容 %q", banned)
		}
	}

	list := bodyOf(t, e.get(t, "/admin/users"))
	if strings.Contains(list, secret) || strings.Contains(list, "秘密分類") {
		t.Fatal("使用者列表洩漏筆記內容")
	}
}

// 管理操作：配額／方案／備註／停用／啟用／撤銷 token／強制登出；全部寫 admin 稽核；
// 不能停用自己；缺 CSRF → 403。
func TestAdminUserPostActions(t *testing.T) {
	e := newTestEnv(t, nil)
	admin := mustUser(t, e.auth, "rootadmin", "admin")
	victim := mustUser(t, e.auth, "victimuser", "user")
	loginAs(t, e, admin)

	_ = bodyOf(t, e.get(t, userPath(victim.ID))) // 取得 CSRF cookie
	csrf := e.csrf(t)
	post := func(path string, form url.Values) *http.Response {
		t.Helper()
		form.Set("csrf", csrf)
		return e.postForm(t, path, form)
	}
	vpath := userPath(victim.ID)

	// 配額覆寫 42 → 即時生效。
	resp := post(vpath, url.Values{"action": {"quota"}, "quota": {"42"}})
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "配額覆寫已更新") {
		t.Fatalf("配額操作 = %d：%s", resp.StatusCode, trunc(body, 400))
	}
	if q, err := e.db.EffectiveQuota(victim.ID); err != nil || q != 42 {
		t.Fatalf("配額 = %d（err=%v），want 42", q, err)
	}

	// 管理員備註。
	post(vpath, url.Values{"action": {"note"}, "note": {"VIP 客戶，聯絡前先確認"}})
	var note string
	if err := e.db.SQL().QueryRow(`SELECT admin_note FROM users WHERE id = ?`, victim.ID).Scan(&note); err != nil {
		t.Fatal(err)
	}
	if note != "VIP 客戶，聯絡前先確認" {
		t.Fatalf("備註 = %q", note)
	}

	// 方案 pro。
	resp = post(vpath, url.Values{"action": {"plan"}, "plan": {"pro"}})
	_ = bodyOf(t, resp)
	if plan, _, _ := e.db.UserPlanAndChatQuota(victim.ID); plan != "pro" {
		t.Fatalf("方案 = %q，want pro", plan)
	}

	// 停用：連帶撤銷 session／token，並建立站內通知。
	if _, err := e.auth.CreateSession(victim.ID, "ua-victim", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.auth.CreateToken(victim.ID, "to-revoke", 0); err != nil {
		t.Fatal(err)
	}
	resp = post(vpath, url.Values{"action": {"disable"}})
	_ = bodyOf(t, resp)
	if u, _ := e.auth.FindUserByID(victim.ID); u.Status != "disabled" {
		t.Fatalf("停用後 status=%q", u.Status)
	}
	if sessions, _ := e.auth.ListSessions(victim.ID); len(sessions) != 0 {
		t.Fatalf("停用後仍有 %d 個 session", len(sessions))
	}
	notes, err := e.db.ListNotifications(victim.ID, false, 10)
	if err != nil || len(notes) == 0 || notes[0].Kind != "account" {
		t.Fatalf("停用通知 = %+v（err=%v）", notes, err)
	}

	// 啟用。
	post(vpath, url.Values{"action": {"enable"}})
	if u, _ := e.auth.FindUserByID(victim.ID); u.Status != "active" {
		t.Fatalf("啟用後 status=%q", u.Status)
	}

	// 撤銷單把 token。
	_, tokenID, err := e.auth.CreateToken(victim.ID, "one", 0)
	if err != nil {
		t.Fatal(err)
	}
	resp = post(vpath, url.Values{"action": {"revoke_token"}, "token_id": {strconv.FormatInt(tokenID, 10)}})
	_ = bodyOf(t, resp)
	tokens, _ := e.auth.ListTokens(victim.ID)
	revokedOne := false
	for _, tok := range tokens {
		if tok.ID == tokenID && tok.RevokedAt != "" {
			revokedOne = true
		}
	}
	if !revokedOne {
		t.Fatal("單把 token 未撤銷")
	}

	// 撤銷全部 token。
	if _, _, err := e.auth.CreateToken(victim.ID, "two", 0); err != nil {
		t.Fatal(err)
	}
	post(vpath, url.Values{"action": {"revoke_tokens"}})
	tokens, _ = e.auth.ListTokens(victim.ID)
	for _, tok := range tokens {
		if tok.RevokedAt == "" {
			t.Fatalf("token %d 未撤銷", tok.ID)
		}
	}

	// 強制登出。
	if _, err := e.auth.CreateSession(victim.ID, "ua-victim2", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	post(vpath, url.Values{"action": {"force_logout"}})
	if sessions, _ := e.auth.ListSessions(victim.ID); len(sessions) != 0 {
		t.Fatalf("強制登出後仍有 %d 個 session", len(sessions))
	}

	// 不能停用自己。
	post(userPath(admin.ID), url.Values{"action": {"disable"}})
	if u, _ := e.auth.FindUserByID(admin.ID); u.Status != "active" {
		t.Fatal("管理員不應能停用自己")
	}

	// 缺 CSRF → 403。
	if r := e.postForm(t, vpath, url.Values{"action": {"quota"}, "quota": {"1"}}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("缺 CSRF = %d，期望 403", r.StatusCode)
	}

	// 所有操作都要進 admin 稽核（kind="admin"），且備註內容不得寫進日誌。
	e.srv.usage.Flush()
	logs, err := e.db.ListUserLogsFiltered(admin.ID, "admin", "", "", "", time.Time{}, time.Time{}, 0, 500)
	if err != nil {
		t.Fatalf("稽核查詢: %v", err)
	}
	actions := map[string]bool{}
	for _, l := range logs {
		actions[l.Action] = true
		if strings.Contains(l.Detail, "VIP") {
			t.Fatalf("稽核 detail 洩漏備註內容：%q", l.Detail)
		}
	}
	for _, want := range []string{"quota:set", "plan:set", "note:set", "user:disable", "user:enable",
		"token:revoke", "token:revoke_all", "session:revoke"} {
		if !actions[want] {
			t.Fatalf("缺少稽核動作 %q（得 %v）", want, actions)
		}
	}
}

// 稽核六維度篩選＋cursor 分頁＋CSV 匯出（含公式注入防護與匯出稽核）。
func TestAdminAuditFiltersPaginationAndCSV(t *testing.T) {
	e := newTestEnv(t, nil)
	admin := mustUser(t, e.auth, "rootadmin", "admin")
	target := mustUser(t, e.auth, "audittarget", "user")
	other := mustUser(t, e.auth, "auditother", "user")
	loginAs(t, e, admin)

	now := time.Now().UTC()
	add := func(uid int64, ts time.Time, kind, action, status, ip, detail, ua string) {
		t.Helper()
		if err := e.db.AddUserLog(db.UserLog{
			UserID: uid, TS: ts.Format(time.RFC3339), Kind: kind, Action: action,
			Status: status, IP: ip, Detail: detail, UserAgent: ua,
		}); err != nil {
			t.Fatalf("AddUserLog(%s): %v", action, err)
		}
	}
	add(target.ID, now.Add(-1*time.Hour), "mcp", "tool:search", "ok", "198.51.100.7", "", "ua-fixture")
	add(target.ID, now.Add(-2*time.Hour), "auth", "login:password", "err", "198.51.100.7", "", "")
	add(target.ID, now.Add(-3*time.Hour), "token", "token:create", "ok", "203.0.113.9", "", "")
	add(other.ID, now.Add(-1*time.Hour), "mcp", "tool:other", "ok", "192.0.2.1", "", "")
	add(target.ID, now.Add(-1*time.Hour), "account", "formula-test", "ok", "", "=SUM(A1)", "")
	add(target.ID, now.Add(-48*time.Hour), "mcp", "old-24h-test", "ok", "", "wide-window-detail", "")

	get := func(q string) string {
		t.Helper()
		return bodyOf(t, e.get(t, "/admin/audit?"+q))
	}

	// kind 過濾。
	body := get("kind=mcp")
	if !strings.Contains(body, "tool:search") || strings.Contains(body, "login:password") {
		t.Fatalf("kind=mcp 過濾失敗：%s", trunc(body, 800))
	}
	// status 過濾。
	body = get("status=err")
	if !strings.Contains(body, "login:password") || strings.Contains(body, "tool:search") {
		t.Fatalf("status=err 過濾失敗：%s", trunc(body, 800))
	}
	// IP 精確。
	body = get("ip=203.0.113.9")
	if !strings.Contains(body, "token:create") || strings.Contains(body, "tool:search") {
		t.Fatalf("ip 過濾失敗：%s", trunc(body, 800))
	}
	// action 前綴。
	body = get("action=" + url.QueryEscape("login:"))
	if !strings.Contains(body, "login:password") || strings.Contains(body, "token:create") {
		t.Fatalf("action 前綴過濾失敗：%s", trunc(body, 800))
	}
	// 使用者。
	body = get("user=" + strconv.FormatInt(other.ID, 10))
	if !strings.Contains(body, "tool:other") || strings.Contains(body, "tool:search") {
		t.Fatalf("user 過濾失敗：%s", trunc(body, 800))
	}
	// 時間窗（SGT datetime-local）。
	from := now.Add(-90 * time.Minute).In(sgt).Format("2006-01-02T15:04")
	to := now.Add(-30 * time.Minute).In(sgt).Format("2006-01-02T15:04")
	body = get(url.Values{"from": {from}, "to": {to}}.Encode())
	if !strings.Contains(body, "tool:search") || strings.Contains(body, "login:password") {
		t.Fatalf("時間窗過濾失敗：%s", trunc(body, 800))
	}

	// 預設窗＝近 24 小時：48 小時前的日誌不出現，放寬 from 後才找得到。
	if body = get("action=old-24h-test"); strings.Contains(body, "wide-window-detail") {
		t.Fatalf("預設 24h 窗不應含 48h 前日誌：%s", trunc(body, 500))
	}
	wide := now.Add(-72 * time.Hour).In(sgt).Format("2006-01-02T15:04")
	body = get(url.Values{"action": {"old-24h-test"}, "from": {wide}}.Encode())
	if !strings.Contains(body, "wide-window-detail") {
		t.Fatalf("from 放寬後應含 48h 前日誌：%s", trunc(body, 500))
	}

	// cursor 分頁：105 筆 page:xxx，第一頁 100 筆，第二頁 5 筆。
	for i := 0; i < 105; i++ {
		add(target.ID, now.Add(-4*time.Hour), "account", fmt.Sprintf("page:%03d", i), "ok", "", "", "")
	}
	page1 := get("kind=account&action=" + url.QueryEscape("page:"))
	if !strings.Contains(page1, "page:104") || strings.Contains(page1, "page:000") {
		t.Fatalf("第一頁範圍錯誤：%s", trunc(page1, 500))
	}
	if !strings.Contains(page1, "更舊的 100 筆") {
		t.Fatal("第一頁缺少下一頁連結")
	}
	re := regexp.MustCompile(`href="([^"]*before=[^"]*)"`)
	m := re.FindStringSubmatch(page1)
	if m == nil {
		t.Fatalf("找不到 cursor 連結：%s", trunc(page1, 800))
	}
	nextURL := html.UnescapeString(m[1])
	page2 := bodyOf(t, e.get(t, nextURL))
	if !strings.Contains(page2, "page:000") || strings.Contains(page2, "page:104") {
		t.Fatalf("第二頁範圍錯誤：%s", trunc(page2, 500))
	}

	// CSV：串流、含 IP／UA、公式注入前置單引號。
	csvResp := e.get(t, "/admin/audit/export.csv?kind=mcp")
	csvBody := bodyOf(t, csvResp)
	if csvResp.StatusCode != http.StatusOK {
		t.Fatalf("CSV = %d", csvResp.StatusCode)
	}
	if ct := csvResp.Header.Get("Content-Type"); !strings.Contains(ct, "text/csv") {
		t.Fatalf("CSV Content-Type = %q", ct)
	}
	if cd := csvResp.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("CSV Content-Disposition = %q", cd)
	}
	if v := csvResp.Header.Get("X-Tos-Truncated"); v != "" {
		t.Fatalf("未達 10 萬列不應標截斷：X-Tos-Truncated=%q", v)
	}
	if !strings.HasPrefix(csvBody, "\xEF\xBB\xBF") {
		t.Fatal("CSV 應以 UTF-8 BOM 開頭（Excel 中文相容）")
	}
	for _, want := range []string{"user_agent", "tool:search", "198.51.100.7", "ua-fixture"} {
		if !strings.Contains(csvBody, want) {
			t.Fatalf("CSV 缺少 %q：%s", want, trunc(csvBody, 500))
		}
	}
	if strings.Contains(csvBody, "login:password") {
		t.Fatal("CSV kind=mcp 不應含 auth 日誌")
	}
	allCSV := bodyOf(t, e.get(t, "/admin/audit/export.csv"))
	if !strings.Contains(allCSV, "'=SUM(A1)") {
		t.Fatal("CSV 未防護公式注入（=SUM(A1) 應前置單引號）")
	}

	// 匯出本身要寫稽核（admin:audit:export）。
	e.srv.usage.Flush()
	logs, err := e.db.ListUserLogsFiltered(admin.ID, "admin", "audit:", "", "", time.Time{}, time.Time{}, 0, 50)
	if err != nil || len(logs) == 0 {
		t.Fatalf("缺少 audit:export 稽核（err=%v logs=%d）", err, len(logs))
	}
	if logs[0].Action != "audit:export" || !strings.Contains(logs[0].Detail, "rows=") {
		t.Fatalf("匯出稽核 = %+v", logs[0])
	}
}

// from/to 內部 URL 以秒級回寫：避免 cursor 下一頁／CSV 匯出被截到分鐘而漏列。
func TestParseAdminAuditSecondPrecision(t *testing.T) {
	e := newTestEnv(t, nil)
	req := httptest.NewRequest(http.MethodGet, "/admin/audit?from=2026-12-12T09%3A00%3A00&to=2026-12-12T10%3A00%3A45", nil)
	aq := e.srv.parseAdminAudit(req)
	if got := aq.to.In(sgt).Format("2006-01-02T15:04:05"); got != "2026-12-12T10:00:45" {
		t.Fatalf("to 秒級解析 = %s", got)
	}
	if got := aq.values(true).Get("to"); got != "2026-12-12T10:00:45" {
		t.Fatalf("values(to) = %q", got)
	}
	if got := aq.values(true).Get("from"); got != "2026-12-12T09:00:00" {
		t.Fatalf("values(from) = %q", got)
	}
}

// CSV 串流：>1000 列全量匯出，超過 10 萬列上限標 X-Tos-Truncated（spec §9）。
func TestAdminAuditExportLargeAndCap(t *testing.T) {
	e := newTestEnv(t, nil)
	admin := mustUser(t, e.auth, "rootadmin", "admin")
	const n = 100001
	tx, err := e.db.SQL().Begin()
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO user_logs(user_id, ts, kind, action, status)
		VALUES(?,?,?,?,?)`)
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Now().UTC().Format(time.RFC3339)
	for i := 0; i < n; i++ {
		if _, err := stmt.Exec(admin.ID, ts, "mcp", fmt.Sprintf("bulk:%06d", i), "ok"); err != nil {
			t.Fatal(err)
		}
	}
	if err := stmt.Close(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	loginAs(t, e, admin)
	resp := e.get(t, "/admin/audit/export.csv?kind=mcp")
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("CSV = %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Tos-Truncated") != "1" {
		t.Fatalf("超過 10 萬列應標 X-Tos-Truncated=1，得 %q", resp.Header.Get("X-Tos-Truncated"))
	}
	// 表頭 1 列＋串流上限內 100000 列（Go csv 每列以 \n 結尾）。
	if lines := strings.Count(body, "\n"); lines != 100001 {
		t.Fatalf("CSV 列數 = %d，want 100001（表頭＋10 萬列）", lines)
	}
}

// 配額強制（§4／§8 驗收 4）：override=1 → 下一個請求被限；-1 → 不受限；
// 改回 0 → 恢復 plan 值（以 meta 調小驗證）。
func TestMCPEffectiveQuotaEnforcement(t *testing.T) {
	// cfg.UserDaily=5：若 mcp.go 的 q<0 分支壞掉（-1 落到 fallback），12 連打會在
	// 第 6 次被擋，本測試才能真的證明 -1 生效。
	e := newTestEnv(t, func(c *Config) { c.UserDaily = 5 })
	u := mustUser(t, e.auth, "quotauser", "user")
	tok, _, err := e.auth.CreateToken(u.ID, "q", 0)
	if err != nil {
		t.Fatal(err)
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	if err := e.db.SetQuotaOverride(u.ID, 1); err != nil {
		t.Fatal(err)
	}
	if resp, _ := e.mcp(t, tok, ping); resp.StatusCode != http.StatusOK {
		t.Fatalf("override=1 第一次 = %d", resp.StatusCode)
	}
	resp, _ := e.mcp(t, tok, ping)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("override=1 第二次 = %d，期望 429", resp.StatusCode)
	}
	if body := bodyOf(t, resp); !strings.Contains(body, "quota_exhausted") {
		t.Fatalf("429 body = %s", body)
	}

	// -1：無限制 — 即使 free 預設只有 1，連打 12 次也都成功（證明 -1 真的繞過有效上限）。
	if err := e.db.SetMeta("plan.free.daily", "1"); err != nil {
		t.Fatal(err)
	}
	if err := e.db.SetQuotaOverride(u.ID, -1); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if resp, _ := e.mcp(t, tok, ping); resp.StatusCode != http.StatusOK {
			t.Fatalf("override=-1 第 %d 次 = %d", i+1, resp.StatusCode)
		}
	}

	// 改回 0：恢復 plan 值（free 預設已是 1），下一個請求即被限。
	if err := e.db.SetQuotaOverride(u.ID, 0); err != nil {
		t.Fatal(err)
	}
	if resp, _ := e.mcp(t, tok, ping); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("恢復 plan 值（free=1）後 = %d，期望 429", resp.StatusCode)
	}

	// 方案 pro + pro 預設 → 放行。
	if err := e.db.SetPlan(u.ID, "pro"); err != nil {
		t.Fatal(err)
	}
	if resp, _ := e.mcp(t, tok, ping); resp.StatusCode != http.StatusOK {
		t.Fatalf("pro 方案 = %d，期望 200", resp.StatusCode)
	}
}

// EffectiveQuota 解析為 0（meta 未設）時，mcp 沿用 cfg.UserDaily 的 fallback（工單 §4）。
func TestMCPQuotaFallbackToConfig(t *testing.T) {
	e := newTestEnv(t, func(c *Config) { c.UserDaily = 1 })
	if err := e.db.SetMeta("plan.free.daily", "0"); err != nil {
		t.Fatal(err)
	}
	u := mustUser(t, e.auth, "fallbackuser", "user")
	tok, _, err := e.auth.CreateToken(u.ID, "f", 0)
	if err != nil {
		t.Fatal(err)
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if resp, _ := e.mcp(t, tok, ping); resp.StatusCode != http.StatusOK {
		t.Fatalf("fallback 第一次 = %d，期望 200", resp.StatusCode)
	}
	resp, _ := e.mcp(t, tok, ping)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("fallback 第二次 = %d，期望 429（cfg.UserDaily=1）", resp.StatusCode)
	}
	if body := bodyOf(t, resp); !strings.Contains(body, "quota_exhausted") {
		t.Fatalf("429 body = %s", body)
	}
}

// -1（無限制）當天若改回正數配額，Usage 記憶體計數必須從 DB 當日累計起算。
func TestUsageSeedsCountForUnlimited(t *testing.T) {
	e := newTestEnv(t, nil)
	u := mustUser(t, e.auth, "seeduser", "user")
	day := time.Now().In(sgt).Format("2006-01-02")
	for i := 0; i < 5; i++ {
		if err := e.db.BumpUsageDaily(u.ID, day); err != nil {
			t.Fatal(err)
		}
	}
	if !e.srv.usage.Allow(u.ID, 0, "iphash-seed", 0) { // limit=0＝無限制
		t.Fatal("無限制時應放行")
	}
	if e.srv.usage.Allow(u.ID, 6, "iphash-seed", 0) {
		t.Fatal("計數未從 DB 種入：DB 5 次＋本次後，limit=6 應被擋")
	}
}

// 筆記工具的 key（標題）／kind（分類）不得寫進日誌 detail——admin 稽核與 CSV 可見。
func TestSummarizeMCPRequestRedactsNoteContent(t *testing.T) {
	raw := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tos_remember","arguments":{"key":"極機密主題","kind":"秘密分類","text":"內文","shared":true}}}`)
	action, detail, track := summarizeMCPRequest(raw)
	if !track || action != "tos_remember" {
		t.Fatalf("action=%q track=%v", action, track)
	}
	for _, banned := range []string{"極機密主題", "秘密分類", "內文"} {
		if strings.Contains(detail, banned) {
			t.Fatalf("detail 洩漏筆記內容 %q：%q", banned, detail)
		}
	}
	// 一般查詢工具仍保留 key（卡號／名稱不是筆記內容）。
	raw = []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tos_lookup","arguments":{"kind":"card","key":"853"}}}`)
	if _, detail, _ = summarizeMCPRequest(raw); !strings.Contains(detail, "key=853") {
		t.Fatalf("tos_lookup detail 應保留 key：%q", detail)
	}
}

// /api/session（§7.2）：plan 與 chat_daily_quota。
func TestAPISessionPlanAndChatQuota(t *testing.T) {
	e := newTestEnv(t, nil)
	u := mustUser(t, e.auth, "sessionuser", "user")
	sess, err := e.auth.CreateSession(u.ID, "ua", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	type fields struct {
		Plan           string `json:"plan"`
		ChatDailyQuota int64  `json:"chat_daily_quota"`
	}
	get := func() fields {
		t.Helper()
		req, err := httpNewRequest(e.ts.URL+"/api/session", sess)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/session = %d", resp.StatusCode)
		}
		var out fields
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return out
	}
	if got := get(); got.Plan != "free" || got.ChatDailyQuota != 0 {
		t.Fatalf("預設 = %+v，want free/0", got)
	}
	if err := e.db.SetPlan(u.ID, "pro"); err != nil {
		t.Fatal(err)
	}
	if err := e.db.SetQuotaOverride(u.ID, -1); err != nil {
		t.Fatal(err)
	}
	if got := get(); got.Plan != "pro" || got.ChatDailyQuota != -1 {
		t.Fatalf("pro/-1 = %+v", got)
	}
	if err := e.db.SetQuotaOverride(u.ID, 77); err != nil {
		t.Fatal(err)
	}
	if got := get(); got.ChatDailyQuota != 77 {
		t.Fatalf("override=77 → chat_daily_quota=%d", got.ChatDailyQuota)
	}
	// override=0（未設）→ plan 不得另給 chat 配額：chat_daily_quota 回 0。
	if err := e.db.SetQuotaOverride(u.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got := get(); got.Plan != "pro" || got.ChatDailyQuota != 0 {
		t.Fatalf("pro/override=0 = %+v，want pro/0", got)
	}
}

// 方案預設配額編輯卡（§5／§8 P1「方案預設編輯」）。
func TestAdminPlanDefaultsPost(t *testing.T) {
	e := newTestEnv(t, nil)
	admin := mustUser(t, e.auth, "rootadmin", "admin")
	loginAs(t, e, admin)
	page := bodyOf(t, e.get(t, "/admin/users"))
	if !strings.Contains(page, "方案預設配額") {
		t.Fatalf("使用者頁缺少方案預設卡片：%s", trunc(page, 600))
	}
	csrf := e.csrf(t)

	resp := e.postForm(t, "/admin/plans", url.Values{
		"csrf": {csrf}, "free": {"123"}, "pro": {"456"},
	})
	_ = bodyOf(t, resp)
	free, pro, err := e.db.PlanDefaults()
	if err != nil || free != 123 || pro != 456 {
		t.Fatalf("PlanDefaults = %d/%d（err=%v），want 123/456", free, pro, err)
	}
	page = bodyOf(t, e.get(t, "/admin/users"))
	if !strings.Contains(page, `value="123"`) || !strings.Contains(page, `value="456"`) {
		t.Fatal("使用者頁未顯示更新後的方案預設")
	}

	// 非法值被拒、維持原值。
	e.postForm(t, "/admin/plans", url.Values{"csrf": {csrf}, "free": {"0"}, "pro": {"456"}})
	if free, _, _ := e.db.PlanDefaults(); free != 123 {
		t.Fatalf("非法值不應變更，free=%d", free)
	}

	// 稽核。
	e.srv.usage.Flush()
	logs, err := e.db.ListUserLogsFiltered(admin.ID, "admin", "plan_defaults:", "", "", time.Time{}, time.Time{}, 0, 50)
	if err != nil || len(logs) == 0 {
		t.Fatalf("缺少 plan_defaults:set 稽核（err=%v）", err)
	}
	if !strings.Contains(logs[0].Detail, "free=123") {
		t.Fatalf("稽核 detail = %q", logs[0].Detail)
	}
}

// 用量卡與今日重置：詳情頁須顯示近 14 天長條與 data-confirm 重置鈕；
// POST reset_usage 清當日 usage_daily、保留其他日期，並寫 admin 稽核（was=N）。
func TestAdminUsageViewAndReset(t *testing.T) {
	e := newTestEnv(t, nil)
	admin := mustUser(t, e.auth, "rootadmin", "admin")
	victim := mustUser(t, e.auth, "usagevictim", "user")
	loginAs(t, e, admin)

	day := e.srv.now().In(sgt).Format("2006-01-02")
	prev := e.srv.now().In(sgt).AddDate(0, 0, -1).Format("2006-01-02")
	for i := 0; i < 7; i++ {
		if err := e.db.BumpUsageDaily(victim.ID, day); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		if err := e.db.BumpUsageDaily(victim.ID, prev); err != nil {
			t.Fatal(err)
		}
	}

	body := bodyOf(t, e.get(t, userPath(victim.ID)))
	if !strings.Contains(body, "用量（近 14 天") || !strings.Contains(body, "今日 7 / 200") {
		t.Fatalf("詳情頁缺用量卡：%s", trunc(body, 800))
	}
	if !strings.Contains(body, "重置今日用量") || !strings.Contains(body, "data-confirm=") {
		t.Fatalf("重置按鈕缺 data-confirm（CSP 下 inline confirm 不會執行）：%s", trunc(body, 800))
	}

	csrf := e.csrf(t)
	resp := e.postForm(t, userPath(victim.ID), url.Values{"action": {"reset_usage"}, "csrf": {csrf}})
	body = bodyOf(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "已重置該使用者的今日 MCP 用量") {
		t.Fatalf("重置 = %d：%s", resp.StatusCode, trunc(body, 400))
	}
	if n, _ := e.db.UsageDailyCount(victim.ID, day); n != 0 {
		t.Fatalf("重置後今日用量 = %d，want 0", n)
	}
	if n, _ := e.db.UsageDailyCount(victim.ID, prev); n != 3 {
		t.Fatalf("昨日用量被波及：%d，want 3", n)
	}

	// 稽核 usage:reset 帶 was=7（重置前的呼叫數），且不影響配額設定。
	e.srv.usage.Flush()
	logs, err := e.db.ListUserLogsFiltered(admin.ID, "admin", "usage:reset", "", "", time.Time{}, time.Time{}, 0, 50)
	if err != nil || len(logs) == 0 {
		t.Fatalf("缺少 usage:reset 稽核（err=%v）", err)
	}
	if !strings.Contains(logs[0].Detail, "was=7") || !strings.Contains(logs[0].Detail, "day="+day) {
		t.Fatalf("稽核 detail = %q", logs[0].Detail)
	}
}

// 重置必須同步 Usage 記憶體計數：被配額擋下（429）的使用者，重置後下一個請求要立刻放行；
// 稽核 was 應為重置前落盤的呼叫數。
func TestAdminResetUsageUnblocksMemoryQuota(t *testing.T) {
	e := newTestEnv(t, nil)
	admin := mustUser(t, e.auth, "rootadmin", "admin")
	victim := mustUser(t, e.auth, "blockedvictim", "user")
	loginAs(t, e, admin)

	const limit = 3
	for i := 0; i < limit; i++ {
		if !e.srv.usage.Allow(victim.ID, limit, "", 0) {
			t.Fatalf("第 %d 次 Allow 應放行", i+1)
		}
	}
	if e.srv.usage.Allow(victim.ID, limit, "", 0) {
		t.Fatal("達到上限後仍放行")
	}

	_ = bodyOf(t, e.get(t, userPath(victim.ID))) // 取得 CSRF cookie
	csrf := e.csrf(t)
	resp := e.postForm(t, userPath(victim.ID), url.Values{"action": {"reset_usage"}, "csrf": {csrf}})
	body := bodyOf(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "已重置該使用者的今日 MCP 用量") {
		t.Fatalf("重置 = %d：%s", resp.StatusCode, trunc(body, 400))
	}

	// 記憶體配額必須已歸零：下一個 Allow 立即放行（修 bug 前這裡會 false）。
	if !e.srv.usage.Allow(victim.ID, limit, "", 0) {
		t.Fatal("重置後仍被記憶體配額擋下（Usage.ResetToday 未清快取）")
	}
	e.srv.usage.Flush()
	day := e.srv.now().In(sgt).Format("2006-01-02")
	if n, _ := e.db.UsageDailyCount(victim.ID, day); n != 1 {
		t.Fatalf("重置後 DB 今日 = %d，want 1（重置後的那次呼叫）", n)
	}
	if got := e.srv.usage.TodayCount(victim.ID); got != 1 {
		t.Fatalf("重置後 TodayCount = %d，want 1", got)
	}

	// 稽核 was=3（重置前落盤值），day 為 SGT 當日。
	logs, err := e.db.ListUserLogsFiltered(admin.ID, "admin", "usage:reset", "", "", time.Time{}, time.Time{}, 0, 50)
	if err != nil || len(logs) == 0 {
		t.Fatalf("缺少 usage:reset 稽核（err=%v）", err)
	}
	if !strings.Contains(logs[0].Detail, "was=3") || !strings.Contains(logs[0].Detail, "day="+day) {
		t.Fatalf("稽核 detail = %q", logs[0].Detail)
	}
}

// 用量卡標籤邏輯：-1 無限制、0（meta 缺鍵）顯示 —、剩餘不足 10% 轉 warn、歸零轉 err。
func TestBuildAdminUsageLabels(t *testing.T) {
	cases := []struct {
		name         string
		quota        int64
		today        int64
		wantToday    string
		wantRemain   string
		wantLow      bool
		wantZero     bool
		wantTodayPct int
	}{
		{"無限制", -1, 11, "今日 11 / 無限制", "無限制", false, false, 100},
		{"meta 缺鍵", 0, 11, "今日 11 / —", "—", false, false, 100},
		{"正常", 200, 11, "今日 11 / 200", "剩餘 189", false, false, 5},
		{"剩餘一成轉 warn", 100, 95, "今日 95 / 100", "剩餘 5", true, false, 95},
		{"歸零轉 err", 11, 11, "今日 11 / 11", "剩餘 0", false, true, 100},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			usage := []db.UsageDailyRow{
				{Day: "2026-12-12", Calls: c.today},
				{Day: "2026-12-11", Calls: 7},
			}
			v := &adminUserDetailView{}
			buildAdminUsage(v, db.AdminUserInfo{EffectiveQuota: c.quota, TodayCalls: c.today}, usage, "2026-12-12")
			if v.TodayLabel != c.wantToday || v.RemainingLabel != c.wantRemain {
				t.Fatalf("labels = %q / %q，want %q / %q", v.TodayLabel, v.RemainingLabel, c.wantToday, c.wantRemain)
			}
			if v.RemainingLow != c.wantLow || v.RemainingZero != c.wantZero {
				t.Fatalf("flags low/zero = %v/%v，want %v/%v", v.RemainingLow, v.RemainingZero, c.wantLow, c.wantZero)
			}
			if len(v.Usage) != 2 || !v.Usage[0].IsToday || v.Usage[0].Calls != c.today {
				t.Fatalf("Usage = %+v", v.Usage)
			}
			if v.Usage[0].Pct != c.wantTodayPct {
				t.Fatalf("今日長條 Pct = %d，want %d", v.Usage[0].Pct, c.wantTodayPct)
			}
		})
	}
}
