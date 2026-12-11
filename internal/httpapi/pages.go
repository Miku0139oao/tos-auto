// 帳號網頁樣板（html/template；全部輸出經自動轉義）。
// 設計刻意輕量：單一 CSS、無外部資源（CSP default-src 'none'）。
package httpapi

import (
	"html/template"
	"net/http"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/auth"
)

// pageData 是所有頁面共用的樣板資料。
type pageData struct {
	Title    string
	User     *auth.User
	CSRF     string
	Error    string
	Flash    string
	Next     string
	Invite   string
	Username string
	Token    string
	Tokens   []auth.TokenInfo
	Codes    []string
	BaseURL  string
	Message  string
	Discord  bool

	NoteCount  int64
	NoteBytes  int64
	TokenCount int
}

const pageHead = `<!doctype html>
<html lang="zh-Hant"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} — tos-ai</title>
<style>
:root{color-scheme:light dark;--bg:#0e1117;--fg:#e6edf3;--mut:#8b949e;--acc:#58a6ff;--card:#161b22;--err:#f85149;--ok:#3fb950;--line:#30363d}
@media (prefers-color-scheme: light){:root{--bg:#f6f8fa;--fg:#1f2328;--mut:#59636e;--acc:#0969da;--card:#fff;--err:#cf222e;--ok:#1a7f37;--line:#d1d9e0}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--fg);font:16px/1.6 system-ui,"Noto Sans TC",sans-serif}
header{border-bottom:1px solid var(--line);padding:.7rem 1rem}header nav{max-width:44rem;margin:0 auto;display:flex;gap:1rem;align-items:center}
header a{color:var(--fg);text-decoration:none}header .brand{font-weight:700;color:var(--acc)}
main{max-width:44rem;margin:2rem auto;padding:0 1rem}
.card{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:1.1rem 1.4rem;margin-bottom:1rem}
h1{font-size:1.35rem;margin:.2rem 0 .8rem}h2{font-size:1.05rem;margin:.2rem 0 .6rem}
label{display:block;margin:.6rem 0 .2rem;font-size:.9rem;color:var(--mut)}
input[type=text],input[type=password],input[type=email]{width:100%;padding:.5rem .7rem;border:1px solid var(--line);border-radius:8px;background:var(--bg);color:var(--fg);font:inherit}
button,.btn{display:inline-block;padding:.5rem 1rem;border:1px solid var(--acc);border-radius:8px;background:var(--acc);color:#fff;font:inherit;cursor:pointer;text-decoration:none}
button.ghost,.btn.ghost{background:transparent;color:var(--acc)}
button.danger,.btn.danger{background:transparent;border-color:var(--err);color:var(--err)}
.err{color:var(--err)}.ok{color:var(--ok)}.mut{color:var(--mut);font-size:.9rem}
code,pre{background:var(--bg);border:1px solid var(--line);border-radius:6px;padding:.1rem .35rem;font-size:.9em}
pre{padding:.8rem;overflow:auto}
.row{display:flex;gap:.6rem;flex-wrap:wrap;align-items:center}
table{width:100%;border-collapse:collapse}td,th{border-bottom:1px solid var(--line);padding:.45rem;text-align:left;font-size:.9rem}
hr{border:0;border-top:1px solid var(--line);margin:1rem 0}
</style></head><body>
<header><nav><a class="brand" href="/account">tos-ai</a><span style="flex:1"></span>{{if .User}}<span class="mut">{{.User.Username}}</span><form method="post" action="/account/logout" style="margin:0"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="ghost" type="submit">登出</button></form>{{else}}<a href="/account/login">登入</a><a href="/account/register">註冊</a>{{end}}</nav></header>
<main>{{if .Error}}<div class="card err">{{.Error}}</div>{{end}}{{if .Flash}}<div class="card ok">{{.Flash}}</div>{{end}}`

const pageFoot = `</main></body></html>`

func mustPage(body string) *template.Template {
	return template.Must(template.New("page").Parse(pageHead + body + pageFoot))
}

var (
	tmplLogin = mustPage(`
<div class="card">
<h1>登入</h1>
<form method="post" action="/account/login">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<input type="hidden" name="next" value="{{.Next}}">
<label>使用者名稱或 email</label>
<input type="text" name="username" value="{{.Username}}" autocomplete="username" required>
<label>密碼</label>
<input type="password" name="password" autocomplete="current-password" required>
<div class="row" style="margin-top:1rem"><button type="submit">登入</button></div>
</form>
{{if .Discord}}<hr><div class="row"><a class="btn ghost" href="/oauth/discord/start?purpose=login">以 Discord 登入</a></div>{{end}}
<p class="mut">忘記密碼？請用<a href="/account/reset">恢復碼重設</a>。沒有帳號？<a href="/account/register">以邀請碼註冊</a>。</p>
</div>`)

	tmplRegister = mustPage(`
<div class="card">
<h1>註冊</h1>
<p class="mut">本服務採邀請制。請輸入邀請碼建立帳號；完成後會顯示 8 組恢復碼，請妥善保存。</p>
<form method="post" action="/account/register">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label>邀請碼</label>
<input type="text" name="invite" value="{{.Invite}}" autocomplete="off" required>
<label>使用者名稱（≤32 字）</label>
<input type="text" name="username" value="{{.Username}}" autocomplete="username" required>
<label>Email</label>
<input type="email" name="email" autocomplete="email" required>
<label>密碼（至少 10 字元）</label>
<input type="password" name="password" autocomplete="new-password" required>
<label>再次輸入密碼</label>
<input type="password" name="password2" autocomplete="new-password" required>
<div class="row" style="margin-top:1rem"><button type="submit">建立帳號</button></div>
</form>
{{if .Discord}}<hr><p class="mut">也可以直接用 Discord 建立帳號（需要已驗證的 email）：</p>
<div class="row"><a class="btn ghost" href="/oauth/discord/start?purpose=register&invite={{.Invite}}">以 Discord 註冊</a></div>{{end}}
<p class="mut">已有帳號？<a href="/account/login">登入</a>。</p>
</div>`)

	tmplAccount = mustPage(`
<div class="card">
<h1>@{{.User.Username}}</h1>
<p class="mut">{{.User.Email}} · {{if eq .User.Role "admin"}}管理員{{else}}一般使用者{{end}} · 建立於 {{.User.CreatedAt}}</p>
<p class="mut">私人筆記 {{.NoteCount}} 則（{{.NoteBytes}} bytes）· API token {{.TokenCount}} 個</p>
</div>
<div class="card">
<h2>MCP 連線</h2>
<p>端點：<code>{{.BaseURL}}/mcp</code>（Streamable HTTP，stateless）</p>
<p class="mut">在你的 MCP client 設定 <code>Authorization: Bearer tos_…</code>。token 只在建立時顯示一次。</p>
<div class="row"><a class="btn" href="/account/tokens">管理 token</a><a class="btn ghost" href="/account/recovery">恢復碼</a>{{if .Discord}}<a class="btn ghost" href="/oauth/discord/start?purpose=bind">綁定 Discord</a>{{end}}</div>
</div>
<div class="card">
<h2>資料</h2>
<p class="mut">你的筆記（tos_remember）只屬於你的帳號；匯出為 JSON。刪除帳號會一併刪除筆記、token 與 session，無法復原。</p>
<div class="row"><a class="btn ghost" href="/account/export">匯出我的筆記</a><a class="btn danger" href="/account/delete">刪除帳號</a></div>
</div>`)

	tmplTokens = mustPage(`
<div class="card">
<h1>API Token</h1>
<form method="post" action="/account/tokens">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<input type="hidden" name="action" value="create">
<label>token 名稱（用途標記）</label>
<input type="text" name="name" placeholder="例如：Claude Code 筆電" required>
<label><input type="checkbox" name="enduring" value="1"> 永久有效（預設 90 天）</label>
<div class="row" style="margin-top:.8rem"><button type="submit">建立 token</button></div>
</form>
<p class="mut">預設有效期 90 天；建立後請立即複製，之後只會顯示前綴。</p>
</div>
<div class="card">
<h2>現有 token</h2>
{{if .Tokens}}<table>
<tr><th>名稱</th><th>前綴</th><th>建立</th><th>狀態</th><th>最後使用</th><th></th></tr>
{{range .Tokens}}<tr>
<td>{{.Name}}</td><td><code>{{.Prefix}}…</code></td><td>{{.CreatedAt}}</td>
<td>{{if .RevokedAt}}已撤銷{{else if .ExpiresAt}}{{.ExpiresAt}} 到期{{else}}永久{{end}}</td>
<td>{{if .LastUsedAt}}{{.LastUsedAt}}{{else}}—{{end}}</td>
<td><form method="post" action="/account/tokens" style="margin:0"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="action" value="revoke"><input type="hidden" name="id" value="{{.ID}}"><button class="danger" type="submit">撤銷</button></form></td>
</tr>{{end}}
</table>{{else}}<p class="mut">尚未建立任何 token。</p>{{end}}
<p><a class="btn ghost" href="/account">回到帳號頁</a></p>
</div>`)

	tmplTokenCreated = mustPage(`
<div class="card">
<h1>Token 已建立</h1>
<p>請立即複製以下 token；<strong>它不會再次顯示</strong>。</p>
<pre>{{.Token}}</pre>
<p class="mut">在 MCP client 以 <code>Authorization: Bearer {{.Token}}</code> 設定。</p>
<div class="row"><a class="btn" href="/account/tokens">回 token 列表</a><a class="btn ghost" href="/account">帳號頁</a></div>
</div>`)

	tmplCodes = mustPage(`
<div class="card">
<h1>恢復碼</h1>
<p>請立刻保存以下 {{len .Codes}} 組恢復碼（每組僅能使用一次，用於忘記密碼時重設）。<strong>它們不會再次顯示。</strong></p>
<pre>{{range .Codes}}{{.}}
{{end}}</pre>
<p class="mut">舊的恢復碼已全部失效。</p>
<div class="row"><a class="btn" href="/account">我已保存，回到帳號頁</a></div>
</div>`)

	tmplRecovery = mustPage(`
<div class="card">
<h1>恢復碼</h1>
<p class="mut">恢復碼用於忘記密碼時重設密碼。重新產生後，所有舊的恢復碼立即失效。</p>
<form method="post" action="/account/recovery">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<div class="row"><button type="submit">重新產生 8 組恢復碼</button></div>
</form>
<p><a class="btn ghost" href="/account">回到帳號頁</a></p>
</div>`)

	tmplReset = mustPage(`
<div class="card">
<h1>以恢復碼重設密碼</h1>
<form method="post" action="/account/reset">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label>使用者名稱或 email</label>
<input type="text" name="username" value="{{.Username}}" autocomplete="username" required>
<label>恢復碼</label>
<input type="text" name="code" autocomplete="off" required>
<label>新密碼（至少 10 字元）</label>
<input type="password" name="password" autocomplete="new-password" required>
<label>再次輸入新密碼</label>
<input type="password" name="password2" autocomplete="new-password" required>
<div class="row" style="margin-top:1rem"><button type="submit">重設密碼</button></div>
</form>
<p class="mut">重設成功後，所有既有登入與 API token 都會失效。想起密碼了？<a href="/account/login">回登入</a>。</p>
</div>`)

	tmplDelete = mustPage(`
<div class="card">
<h1>刪除帳號</h1>
<p>這會<strong>永久刪除</strong>：帳號、所有 API token、所有登入 session、恢復碼，以及你寫入的所有私人筆記。此操作無法復原。</p>
<p class="mut">共享知識層的內容不受影響。</p>
<form method="post" action="/account/delete">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label>請輸入你的使用者名稱（{{.User.Username}}）以確認</label>
<input type="text" name="confirm" autocomplete="off" required>
<div class="row" style="margin-top:1rem"><button class="danger" type="submit">永久刪除我的帳號</button><a class="btn ghost" href="/account">取消</a></div>
</form>
</div>`)

	tmplMessage = mustPage(`
<div class="card">
<h1>{{.Title}}</h1>
<p>{{.Message}}</p>
<div class="row"><a class="btn" href="/account">回到帳號頁</a><a class="btn ghost" href="/account/login">登入</a></div>
</div>`)
)

// renderPage 輸出 HTML 頁面（自動補 CSRF cookie 與 BaseURL）。
func (s *Server) renderPage(w http.ResponseWriter, r *http.Request, status int, tmpl *template.Template, data pageData) {
	if data.CSRF == "" {
		data.CSRF = s.ensureCSRF(w, r)
	}
	if data.BaseURL == "" {
		data.BaseURL = strings.TrimRight(s.cfg.BaseURL, "/")
	}
	data.Discord = s.cfg.DiscordClientID != ""
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := tmpl.Execute(w, data); err != nil {
		s.logf("樣板輸出失敗：%v", err)
	}
}
