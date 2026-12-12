// 帳號網頁樣板（html/template；全部輸出經自動轉義）。
// 設計語言對齊 tos-ai.app 官網（#09090b / #18181b 深色優先＋淺色切換、#4f46e5 靛藍、
// App 圖示（與官網 brand-icon 同一枚，內嵌為 data URI）、客製 1.75px 內嵌 SVG 圖示），並在零外部請求 CSP 下提供一鍵複製與 Client 設定分頁。
package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/db"
)

type tokenView struct {
	ID         int64
	Name       string
	Prefix     string
	CreatedAt  string
	ExpiresAt  string
	LastUsedAt string
	Status     string
	StateClass string
	Active     bool
	Revoked    bool
	Expired    bool
}

type passkeyView struct {
	ID             int64
	Name           string
	TransportLabel string
	CreatedAt      string
	LastUsedAt     string
}

type logView struct {
	ID          int64
	Username    string
	TimeLabel   string
	Kind        string
	KindLabel   string
	Action      string
	Detail      string
	IP          string
	UserAgent   string
	StatusLabel string
	StatusClass string
	Latency     string
}

// noteView 是筆記管理頁的一列（時間已轉為 UTC+8 短格式）。
type noteView struct {
	db.AgentNote
	Updated string
}

// topTool 是工具使用排行的一列；Pct 為相對最大值的條寬百分比。
type topTool struct {
	Action string
	Count  int64
	Pct    int
}

// analysisView 是健檢中心「組隊分析」頁的資料。
type analysisView struct {
	StageArg  string
	Bound     bool
	CardCount int
	CopyCount int
	LevelMax  int
	Stage     *analysisStageView
	Counters  []analysisCounterView
	Buildable []analysisLeaderView
	Lacking   []analysisLeaderView
	Popular   []string
	Forums    []analysisForumView
	Prompt    string
}

type analysisStageView struct {
	Name     string
	Category string
	Limit    string
	Waves    []analysisWaveView
}

type analysisWaveView struct {
	Round  string
	Enemy  string
	Attr   string
	HP     string
	CD     string
	Skills []string
}

type analysisCounterView struct {
	Skill    string
	Tags     []string
	Examples []string
}

type analysisLeaderView struct {
	Name    string
	Full    int
	Total   int
	Missing []string
}

type analysisForumView struct {
	Title   string
	GP      int
	Replies int
	URL     string
	Snippet string
}

// sessionView 是工作階段列表的一列（時間已轉為 UTC+8 短格式）。
type sessionView struct {
	ID        string
	CreatedAt string
	ExpiresAt string
	LastSeen  string
	IP        string
	UserAgent string
	Device    string
	Current   bool
}

// pageData 是所有頁面共用的樣板資料。
type pageData struct {
	Title               string
	Section             string // overview | logs | notes | tokens | recovery | delete | admin
	User                *auth.User
	UserInitial         string
	CreatedDate         string
	IsAdmin             bool
	HasPassword         bool
	DiscordLinked       bool
	HideDiscordCta      bool // 隱藏註冊頁的 Discord 一鍵按鈕（自動建帳不可能成功時）
	CSRF                string
	Error               string
	Flash               string
	Next                string
	Invite              string
	InviteOnly          bool
	Username            string
	AvatarURL           string
	Token               string
	TokenName           string
	Tokens              []tokenView
	Passkeys            []passkeyView
	PasskeyCount        int
	RecoveryRemaining   int
	LogKind             string
	FilterUserID        int64
	Daily               []db.UsageDailyRow
	Logs                []logView
	Sessions            []sessionView
	TopTools            []topTool
	Notes               []noteView
	Promoted            []noteView
	NoteKinds           []db.NoteKindCount
	NoteQuery           string
	NoteKind            string
	NotePage            int
	NotePages           int
	NoteTotal           int
	NotePrev            string
	NoteNext            string
	MCPTotal            int64
	MCPOK               int64
	CheckupBound        bool
	CheckupUID          int64
	CheckupState        string
	CheckupLastError    string
	CheckupBoundAt      string
	CheckupLastSync     string
	CheckupNickname     string
	CheckupCardCount    int
	CheckupCopyCount    int
	CheckupLevelMax     int
	CheckupCardsUpdated string
	Analysis            *analysisView
	MCPSuccessPct       int
	MCPAvgMS            int64
	OnboardMCP          bool
	SvcVersion          string
	SvcCards            int64
	SvcSkills           int64
	SvcStages           int64
	SvcWaves            int64
	SvcDBSize           string
	Codes               []string
	BaseURL             string
	Message             string
	Discord             bool
	NoteCount           int64
	NoteBytes           int64
	NoteBytesLabel      string
	NoteLimit           int64
	NoteByteLimit       int64
	NoteByteLimitLabel  string
	TokenCount          int
	ActiveTokens        int
	TodayCalls          int64
	DailyLimit          int64
	Script              template.JS
	Admin               *adminConsoleView
}

const accountScript = `(function(){
  try {
    if (localStorage.getItem('theme') === 'light') document.documentElement.classList.remove('dark');
  } catch (e) {}

  function setCopied(btn, ok) {
    if (!ok) return;
    btn.classList.add('is-copied');
    var label = btn.querySelector('[data-copy-label]');
    if (label && !btn.dataset.origLabel) btn.dataset.origLabel = label.textContent;
    if (label) label.textContent = '已複製';
    clearTimeout(btn._t);
    btn._t = setTimeout(function(){
      btn.classList.remove('is-copied');
      if (label && btn.dataset.origLabel) label.textContent = btn.dataset.origLabel;
    }, 1800);
  }

  function copyText(text, btn) {
    if (!text) return;
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(function(){ setCopied(btn, true); }, function(){ fallbackCopy(text, btn); });
    } else {
      fallbackCopy(text, btn);
    }
  }

  function fallbackCopy(text, btn) {
    var ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    var ok = false;
    try { ok = document.execCommand('copy'); } catch (e) {}
    document.body.removeChild(ta);
    setCopied(btn, ok);
  }

  document.addEventListener('DOMContentLoaded', function(){
    var toggle = document.querySelector('[data-theme-toggle]');
    if (toggle) {
      function syncThemeAria() {
        var dark = document.documentElement.classList.contains('dark');
        toggle.setAttribute('aria-label', dark ? '切換為淺色模式' : '切換為深色模式');
        toggle.setAttribute('title', dark ? '切換為淺色模式' : '切換為深色模式');
      }
      syncThemeAria();
      toggle.addEventListener('click', function(){
        var dark = !document.documentElement.classList.contains('dark');
        document.documentElement.classList.toggle('dark', dark);
        try { localStorage.setItem('theme', dark ? 'dark' : 'light'); } catch (e) {}
        syncThemeAria();
      });
    }

    document.querySelectorAll('[data-copy],[data-copy-target]').forEach(function(btn){
      btn.addEventListener('click', function(){
        var text = btn.getAttribute('data-copy');
        if (!text) {
          var sel = btn.getAttribute('data-copy-target');
          var el = sel ? document.querySelector(sel) : null;
          if (el) text = el.textContent;
        }
        if (text) copyText(text.trim(), btn);
      });
    });

    document.querySelectorAll('[data-tabs]').forEach(function(group){
      var tabs = Array.prototype.slice.call(group.querySelectorAll('[role="tab"]'));
      var panels = group.querySelectorAll('[role="tabpanel"]');
      function select(tab){
        var target = tab.getAttribute('aria-controls');
        tabs.forEach(function(t){
          var on = t === tab;
          t.setAttribute('aria-selected', on ? 'true' : 'false');
          t.tabIndex = on ? 0 : -1;
        });
        panels.forEach(function(p){ p.hidden = (p.id !== target); });
      }
      tabs.forEach(function(tab, idx){
        tab.tabIndex = tab.getAttribute('aria-selected') === 'true' ? 0 : -1;
        tab.addEventListener('click', function(){ select(tab); });
        tab.addEventListener('keydown', function(ev){
          var next = -1;
          if (ev.key === 'ArrowRight' || ev.key === 'ArrowDown') next = (idx + 1) % tabs.length;
          else if (ev.key === 'ArrowLeft' || ev.key === 'ArrowUp') next = (idx - 1 + tabs.length) % tabs.length;
          else if (ev.key === 'Home') next = 0;
          else if (ev.key === 'End') next = tabs.length - 1;
          if (next < 0) return;
          ev.preventDefault();
          tabs[next].focus();
          select(tabs[next]);
        });
      });
    });

    var invInput = document.querySelector('#reg-invite');
    var discordReg = document.querySelector('#discord-reg-link');
    if (invInput && discordReg) {
      function syncDiscordInvite() {
        var code = invInput.value.trim().toUpperCase();
        discordReg.setAttribute('href', '/oauth/discord/start?purpose=register&invite=' + encodeURIComponent(code));
      }
      invInput.addEventListener('input', syncDiscordInvite);
      syncDiscordInvite();
    }

    function readCSRF() {
      var m = document.querySelector('meta[name="csrf-token"]');
      return m ? (m.getAttribute('content') || '') : '';
    }

    function b64uToBuf(str) {
      var s = str.replace(/-/g, '+').replace(/_/g, '/');
      while (s.length % 4) s += '=';
      var bin = atob(s);
      var bytes = new Uint8Array(bin.length);
      for (var i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
      return bytes.buffer;
    }

    function bufToB64u(buf) {
      if (!buf) return '';
      var bytes = new Uint8Array(buf);
      var bin = '';
      for (var i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
      return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
    }

    function setPkMsg(box, text) {
      if (!box) return;
      var span = box.querySelector('[data-pk-text]');
      if (!text) {
        box.hidden = true;
        if (span) span.textContent = '';
        return;
      }
      if (span) span.textContent = text;
      box.hidden = false;
    }

    function setPkBusy(btn, busy, busyLabel) {
      if (!btn) return;
      var lbl = btn.querySelector('[data-pk-label]');
      if (lbl && !btn.dataset.origLabel) btn.dataset.origLabel = lbl.textContent;
      btn.disabled = !!busy;
      if (lbl) lbl.textContent = busy ? busyLabel : (btn.dataset.origLabel || '');
    }

    function postJSON(url, data) {
      return fetch(url, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
          'Content-Type': 'application/json',
          'X-CSRF-Token': readCSRF()
        },
        body: JSON.stringify(data || {})
      }).then(function(resp){
        return resp.json().catch(function(){ return null; }).then(function(json){
          if (!resp.ok || json.ok === false) {
            var e = new Error((json && json.msg) || ('請求失敗（' + resp.status + '）'));
            e.server = true;
            throw e;
          }
          if (!json) {
            // 2xx 卻不是 JSON：多半是 session 失效、被 303 導到登入頁（fetch 跟隨後回 HTML）。
            var se = new Error('工作階段可能已失效，請重新整理並登入後再試。');
            se.server = true;
            throw se;
          }
          return json;
        });
      });
    }

    function pkErrorMsg(err, fallback) {
      if (err && err.server) return err.message;
      if (err && err.name === 'NotAllowedError') return '此裝置找不到可用的 Passkey，或操作已取消／逾時。請改用密碼或 Discord 登入；若尚未建立 Passkey，登入後可在帳號中心新增。';
      if (err && err.name === 'InvalidStateError') return '此裝置上的 Passkey 似乎已綁定過。';
      if (err && err.name === 'NotSupportedError') return '此裝置或瀏覽器不支援此 Passkey 認證方式。';
      if (err && err.name === 'SecurityError') return '網域或安全連線設定不允許使用 Passkey。';
      return fallback;
    }

    var pkLoginBtn = document.querySelector('#pk-login-btn');
    var pkLoginMsg = document.querySelector('#pk-login-msg');
    if (pkLoginBtn) {
      pkLoginBtn.addEventListener('click', function(){
        setPkMsg(pkLoginMsg, '');
        if (!window.PublicKeyCredential || !navigator.credentials) {
          setPkMsg(pkLoginMsg, '目前瀏覽器不支援 Passkey，請改用帳號密碼登入。');
          return;
        }
        var nextEl = document.querySelector('#login-next');
        var qs = (nextEl && nextEl.value) ? ('?next=' + encodeURIComponent(nextEl.value)) : '';
        setPkBusy(pkLoginBtn, true, '請在裝置上驗證…');
        postJSON('/account/passkey/login/begin' + qs, {})
          .then(function(opts){
            var pk = opts.publicKey || opts;
            pk.challenge = b64uToBuf(pk.challenge);
            if (Array.isArray(pk.allowCredentials)) {
              pk.allowCredentials = pk.allowCredentials.map(function(c){
                return Object.assign({}, c, { id: b64uToBuf(c.id) });
              });
            }
            return navigator.credentials.get({ publicKey: pk });
          })
          .then(function(cred){
            if (!cred) throw new Error('no credential');
            return postJSON('/account/passkey/login/finish' + qs, {
              id: cred.id,
              rawId: bufToB64u(cred.rawId),
              type: cred.type,
              authenticatorAttachment: cred.authenticatorAttachment || undefined,
              response: {
                authenticatorData: bufToB64u(cred.response.authenticatorData),
                clientDataJSON: bufToB64u(cred.response.clientDataJSON),
                signature: bufToB64u(cred.response.signature),
                userHandle: cred.response.userHandle ? bufToB64u(cred.response.userHandle) : ''
              }
            });
          })
          .then(function(res){
            window.location.assign(res.redirect || '/account');
          })
          .catch(function(err){
            setPkBusy(pkLoginBtn, false);
            setPkMsg(pkLoginMsg, pkErrorMsg(err, 'Passkey 登入失敗，請稍後再試或改用密碼登入。'));
          });
      });
    }

    var pkRegForm = document.querySelector('#pk-reg-form');
    var pkRegBtn = document.querySelector('#pk-reg-btn');
    var pkRegMsg = document.querySelector('#pk-reg-msg');
    if (pkRegForm && pkRegBtn) {
      pkRegForm.addEventListener('submit', function(e){
        e.preventDefault();
        setPkMsg(pkRegMsg, '');
        if (!window.PublicKeyCredential || !navigator.credentials) {
          setPkMsg(pkRegMsg, '目前瀏覽器不支援建立 Passkey，請改用支援 WebAuthn 的現代瀏覽器。');
          return;
        }
        var nameEl = document.querySelector('#pk-reg-name');
        var devName = nameEl ? nameEl.value.trim() : '';
        setPkBusy(pkRegBtn, true, '請在裝置上確認…');
        postJSON('/account/passkey/register/begin', { name: devName })
          .then(function(opts){
            var pk = opts.publicKey || opts;
            pk.challenge = b64uToBuf(pk.challenge);
            if (pk.user && pk.user.id) pk.user.id = b64uToBuf(pk.user.id);
            if (Array.isArray(pk.excludeCredentials)) {
              pk.excludeCredentials = pk.excludeCredentials.map(function(c){
                return Object.assign({}, c, { id: b64uToBuf(c.id) });
              });
            }
            return navigator.credentials.create({ publicKey: pk });
          })
          .then(function(cred){
            if (!cred) throw new Error('no credential');
            var transports = (cred.response && typeof cred.response.getTransports === 'function') ? cred.response.getTransports() : undefined;
            return postJSON('/account/passkey/register/finish', {
              id: cred.id,
              rawId: bufToB64u(cred.rawId),
              type: cred.type,
              authenticatorAttachment: cred.authenticatorAttachment || undefined,
              response: {
                attestationObject: bufToB64u(cred.response.attestationObject),
                clientDataJSON: bufToB64u(cred.response.clientDataJSON),
                transports: transports
              }
            });
          })
          .then(function(res){
            window.location.assign(res.redirect || '/account/sessions?ok=pk_added#passkeys');
          })
          .catch(function(err){
            setPkBusy(pkRegBtn, false);
            setPkMsg(pkRegMsg, pkErrorMsg(err, '建立 Passkey 失敗，請確認瀏覽器與 HTTPS 設定後重試。'));
          });
      });
    }

    function findConfirmEl(node, selector) {
      var el = node;
      while (el && el.nodeType === 1) {
        if (el.matches && el.matches(selector)) return el;
        el = el.parentElement;
      }
      return null;
    }

    document.addEventListener('click', function(e){
      var btn = findConfirmEl(e.target, 'button[data-confirm],input[type="submit"][data-confirm],a[data-confirm]');
      if (!btn) return;
      var msg = btn.getAttribute('data-confirm');
      if (msg && !window.confirm(msg)) {
        e.preventDefault();
        e.stopPropagation();
      }
    });

    document.addEventListener('submit', function(e){
      var form = e.target;
      if (!form || !form.getAttribute) return;
      var sub = e.submitter;
      if (sub && sub.getAttribute && sub.getAttribute('data-confirm')) return;
      var msg = form.getAttribute('data-confirm');
      if (msg && !window.confirm(msg)) {
        e.preventDefault();
      }
    });

    document.querySelectorAll('#codes-download').forEach(function(btn){
      btn.addEventListener('click', function(){
        var raw = document.getElementById('recovery-codes-raw');
        if (!raw) return;
        var blob = new Blob([raw.textContent], {type: 'text/plain;charset=utf-8'});
        var a = document.createElement('a');
        a.href = URL.createObjectURL(blob);
        a.download = 'tos-ai-recovery-codes.txt';
        document.body.appendChild(a);
        a.click();
        setTimeout(function(){ URL.revokeObjectURL(a.href); a.remove(); }, 0);
      });
    });

    try {
      if (localStorage.getItem('tosai.onboardHidden') === '1') {
        var ob = document.getElementById('onboarding');
        if (ob) ob.hidden = true;
      }
    } catch (e) {}
    var obDismiss = document.getElementById('onboard-dismiss');
    if (obDismiss) obDismiss.addEventListener('click', function(){
      var ob = document.getElementById('onboarding');
      if (ob) ob.hidden = true;
      try { localStorage.setItem('tosai.onboardHidden', '1'); } catch (e) {}
    });
  });
})();`

var accountScriptHash = func() string {
	sum := sha256.Sum256([]byte(accountScript))
	return base64.StdEncoding.EncodeToString(sum[:])
}()

var accountCSP = "default-src 'none'; connect-src 'self'; style-src 'unsafe-inline'; script-src 'sha256-" + accountScriptHash + "'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'"

// brandIconURI 是品牌 App 圖示（site/static/brand-icon.png 縮至 48×48）的 data URI，
// 內嵌於每一頁的 favicon 與頂欄 BrandMark；不依賴外部檔案，自架 serve 也能正確顯示。
var brandIconURI = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAADAAAAAwCAYAAABXAvmHAAAAAXNSR0IArs4c6QAAAARnQU1BAACxjwv8YQUAAAAJcEhZcwAADsMAAA7DAcdvqGQAABDBSURBVGhDlVoJlBRFmq5llKYPqruqMuvIrK47MyMysy76pA/kFJqjQVqau1Ea0VZxFHo4BBzhgaigo6PDqKCjguI6jIyiMh7r7qq7O+vsvllndmd0d94+d3VHh1XEOcV5vm9fRFZ2ZR3g23rvfxkZ8Ufk/0X8V0SUy1Xl52+mC0XZeEKU9V8KkvGJENLPfCVJtJLs+gvxldSRM4Jk8/H6T0SZ/lKU6ZP+EF1ULmfFT5SNrCgZr/ub03AHMqgX02gKGvCGGOnwBg14eNmAN2gW6h3tJe9OcvIyvlJez1hdaVtT0OQyuINp+MMmBJm+IUp6rlxu/hND2mx/2PydJ5RGY4BiWqeKNfMSWNcfx9oFCVw5P4G1TlrAKGk97fdqzzFeZ501pkXOcmn/4QVxrJmX5LIwmZpCaYhh/fdCkPaVCO8JE1MM639o8JtIKRpuWprA8jlJ5NIaInGC5hhBM3vGKX9GYgSROC1Qeb3FW+Sx+xaowMMpRtEcs3hssvoW63OmhuWzk7hpaRyKqmFiwIRfNv7oD6fTtvzjBIn+Q1OICU+wbXUcpk4w3mOgKaDDJzGinARWDhHrPcTKVr3FY9VznjH+IpXXFctFfmvc0jomA5PFoBq2rYpBUYm1EjL9Rya7S5DIfH+zicYgxY2DTHiKOh9HCVHSGWORpGJZkAjTyYryWLtMMVGimMgEctTZ/CXjltcXwDnb6gQKQ9e4jE1BHf5IGoJkzHeJMj3WGExjaoeKlX0pjG8y4ZcMiHJR+HLhqlLYevplikaJokGiyEUsYuWmMoGcoGwq/1bJd8MU4z06VsxJWTYRykCUjSddPpm+Wy+aGJqb5PrWGLBmvmTQajMWtnicQrByk0wRlCkezmTxfncLp8PZLEJhJ4jy8Qv17Ltjq6mXrDgrNwZ0ZE2NG3aDnxk0fcfFfC1zlev6k9xomD47Bb3Q7Fdr+5qfYI+RxZ9bDZwZWYMzVw/hizYTe8wsLvJrFaBLVKVERSvH9sk6l/GqhUl4uJbQTxiAT5nPHZ6f4B6iWsfzkROA20/gkQgSJIM32nI4238p/vDg3fjtt/bg7OI+vNmWQ5Jm4JEYrwXECcapstXGt8GGYwRX9SfhYzYq658yAGdYoLEAWB7FMiKH2lQBxQfnXoLAKxG0t7Vg7sxOdPa24+mMgS9HhvDx9WvxycZr8OWGtbyOtTGejrYWeENMXdk32PeY8DZZYGyBmUfi3yt4JTbJ6xbaAOiZIoAFSe7PWQen8HwQh+BNMsFEWYOXPUUNKslg0Zwu9ExuRShq4GuCivYIxb9fMhnnZnbh81ndePeSTnREKG+Tojq6J7di4ezJULU0H0OUVAj+OISgMgbAsocCmLFJLQDoT5QDMDgAFkBsxLbwzuWrlVVEZAMtUh6+AIHeksVlfV2IJEw0CCqfIeaFaiUKPUywIWlgQ8Lg5Tp7LOahRJX3YcBbM0z1dIjGpRBjkyAIkZJVcLryIoAxFWIAyBmWf6ydnyyqUJkR2cIvl7rxln8Q7wgr8FpgAOs6p6BOVuEJEu7mGIAJPutZH6KQVQ2ypvEyC1C8LWSB9AQpBDGKKYtWILb1x2je+z4iO/8VoWnXcxAV+u8AwIyYAfCXA7BWwKHjBaqXVbSFsnjPvBa/v/YgfnPlAXw+fB/+OroSckjnasWEDjRTzO21go47QPHfDyn44JDKg2StQNDXQxBsLkThkAJfJIvQ6E+QuPssbjx1Bvn7P0Hzvl8jkJnDVapCEypWgKtQAUBBhViKUA7gIjmFq8VufDZ1O8498zrOHf9b/Onxl/GheT1mhFoxQVJxsZfi9mENeDGFJ0Y1vHCLBvxIBU4pOPVNDUc2qsCLKu4Y1jivT4wi0Ho5Qns+wsCRj/Dcr87h6yc/hrz/LKS5N0PwSmPfdwJhWsIBWG60CIB5IZaAOQ3G7lgjKVgkT8aH4bU4vf5e/Onoqzi9eA/elVYjK+fh8mpwXUSxew0B/ioFPKPgld0ati7VsG05xUu3KsAJFXg1hd1DGlwXU4x3JyBoUyHvfg9Dx8/g8E9/hzv/7reI3nUWwZ5hCL5wqfBfBYCvQNwCUJ7b+GTCvc6D0gL8Rr4Kn3Z8Ax+Fr8S28CzUhlK462oNB9YTfPQ9Ba/dTpBIEoSaCWZ1Uczs1CBFKaIxglduU3H6MQUH1mm4+2oCn9CMwMLbkb7/Mwye+Bxdj/wRwbVPWV4pVAx6JSsQPx8AZgMcQGknm9whDZGkgR35WdguzMB8uRPjBA297QR4VgFeU/DmHRoumqhhZJGOY5sJtq/QsH0lwdFRgm+PaEildLy62+LFcyqmtmqobYxD6FiFxgV3YtLgKOIpA75AquiFylbh/CvAvVARAH86wDT6NbS05JHuzMIlJlArqfCGKC72UBy8juLLEwqUFMHVCygevF5DbRNFe0sWPe05JOIEv/iOho4cgaLonPfgtYT35astRNDQEEBXXkNrPotGf5Xcq8SIS+KAbQMskFnexEZbsgJ+Db2TW2GYWTQxt1nYB7C2Z7areGMfgV/W8NQWDU1BCm+Q4Mp5FKvmZRGKGBjvpei/xJrVN/YqeG6nBrHgvdgYzBXrRpZ/o3qqcQEAbE9qqVCp8ZYDmNrTBoWk4QkRvsVTFIIPDmvAyyp2DWm4pI3itrUErjqKzkkGPn5UwVt3a2jLErgmEK73U1oJN2S8lMT/HNagqjrcQbYPJlBIBtN726sCKDXihKVCUhkAtgJFFSpNJ9yiBYCFfzZbLLVNJil+dg9znQr2rlHR20K5cKpmYsOSLN57IIUf7tCwsi+NVMrErtUaeloo9lyhAi+k8LN7CFIpK01m6sjSkmm9bRxAST5WEQcKAMptwHKjlSpkA+jtaoVpZq3IK1N4JcpV4/GNCn5yQOOz+PgmFUvnZDB/aprr/PSuLNb053D5rDQeHyV89d7ar+LoqMb7Wiqk8zHNdBZTui0A5SpsyaEXV6DcBooq5MwKi2BY5jipJYv2LgM1YgSNcpwLM9FP8egmApxUkDcJBmdQPLZRRSBM4KqncDWy1IHgsY0aBmcQ5E0KPJvC46Maj9YspfAKBA1uFV35FkzK5dEYKAXgtAEmY3UAPBslEFgkLt8Lsyw0lEIikcNgehhzQjehPbwENT4VPa0ad4l4VcW/3aehwath8VSKpzZruOsqi/5yi4qB6RQNPoKf36sAryrASRVTWikmeCkiU01EFhvoXJFHVDXg5V6oUoYSAOdXoSodZY0lTlgc3Im9k17ENu1pbIo8idnNN6AhkMCWZQQblxD8x0EVb9+voT1rqRMz3rYs5frdniX4l/tU/OoBBZuWEGxdRtDo05C8PIv0rhy69ndh9gNzYF7bCkFmE1kqg0UXUCHbjVYD4JbjSAfm4fauF3Hsmn/GuuD9GAk/hA3Rw0iGezDOm+Lpwa4haqUS3EBV3Ddi0dvM0J+3UolbhwhPOy5yUwSpDn1rFgOHLsMtr2/F/n/aje4DPZC7dPhEK8MdkyNcsIE4xXA1AOWBbIwkHW45hhb/AO665GX8zb7/wi2d38e23DGMpo6CyDPQJCdQ46W4dbWGcycUHLhKw0MbWCKXAk4lcegGgv3rCD4/oXIAjNcrEkh5A+b2LIaOrMS3396HTaduQHZ3HtGZafh8lcFMYCtgpxLVADhVyGlEXllBVGrHSPMDOLb2p3hl53/i0MK/x9LQHvhYXi9bgc0ToujIUi5gvchcrIKf36OgXrDq2nPE2gcUThzYVlQZyWLRo/1Y9r1BdN7RBWNrDkGiQwiUTaQNoFKF2I7MUiFnICv3AmyWDXk2lof2YiT2XSwJ78CCKTPhjyrW3pYvMdttseSPokYw0BCwqEawIjADxccPM6+mISjpmDW/A+bIJCg3GiDX5RBuNy31GZOh4BXZMU51Iy5uKdny2KG9SEWbYCBYcJGlPNyBFPSMgYG+Lh6d6wWVpw+Mjwk/LRfHvcuaOE3LJ3gdX80QQYOgIaWlMTCvG2k9h0ZBgz9lfYcJPzZ5hRhhy8AD2fncqLUCVWygbCV8sgafrHIgbEMeTZhYMKsT03taEUuZGNdIMbc1hnMHXMDxIHBcwucHXJjbFuVt0aTJo23/bLaXNopRl6mW0/NUkeM8KvTVXojPSNUBrSSMZaq5XB5zpneit3sy3trsBp4Q8efnu/DFC93Ak368tcWN3q5O9E3vRC5rBSt7xcYC1QWEt1W0AoDIAEhOGygCKEbA6mdEztViKfBEP0E4kcEvdtQBJ0188eIUfHFqCi+/s7MO4USa8zDeEhtzClzFidi2cP5IzAAUInGFDZS/n6+tUP4Lj4E9l4nAQy7g2QzwwzQv710s8LaKfv8PurAKMQCxKgCqzoY1a856m1jUZe704AofTt85Af97Zw2+u9LHr47YseJXCV8yZkkgY56MAajIRm03ap2NVgNQQoUl9gRUNPpTPMVwtvMzn5COGsFEMq4iEVe5B2oaM1Ad7kL6XDE2H9++l3B4n0LZykYZgHhlLjS84PwAnLPOBvcGNcTUFqT0DkxwR1DjDqPeE+NU2xSFJ8h2WxS1PgPjGk3UCzoPZo1BHTVedtuiwh9mwc1AjcfggNh7qeBFYgBsKtnQFAB8agMIR6tH4vLy+AYZt91xD06+8BK6p87D/QcP47LBK7Dyimuxa89+JEg7ahuT6G5J4a4NAfT1xrF6bgTtOQXrF0bw47vd2HB5M4bmRvGdm0Tk0goHUT5xtgqxb1qkI1wK4FOXIJMPJwYMfivILvjGlrbMQMc8hURxcb2MzTfv4iAOPXIE11z/DRx/5jk89PARHH/mJNZfN4ptt3wL1y1R8dI+N07s9OLoFgFDfREc2ybgyBYvNgyE8YNbBGxdJeHhTX6Mc9sGXlSdIll1zNmkFCuZc7OLGJn+2iXI9E12FzswM4lZ3SnU+so7V1K9N4Zpl16GQ48cxcgNW/Ho0aexZcderF57A1740WvoW7gK9Z40tq4I4fiuJuxYHcTosiCe39eIm1cFsXGphG9eEcLedUE8tcOHgRkx1BXSDUtlqjkIHbWCgUt7Urh8ZpLfHwth+qZLlMk2IZzmUXjT8qjlRYJWp8pBioN5AgpStAVylCDfMhmxhIZJk9rQ3t4JTSNIp9NIZ7Lo7kgjl83y04zOtjR0PQNFM2GaOj+hZrwT/SzXqVRV5zvzbEy20eVRRBMEvjC7qSTbXP64GRBlerZONDGtI4UbB2PckNlKMNtgqsMPY7nbtN4tddL5tjGaMBBLUGgkDaqbMHQT+WwOLfk83x7mMnnkcznksjkYZg66kYFK0kgoaZ6G+MNMFaxrVS40Pxm0v2Nd5VqyUHx9MIZpnQqYrKJMP/P7zQC/KBbCdDgQSaNW0DGtM4VNy6K4tDvFbYJd6TDvVE6snhm9HCGQIuwoUUOQUVhDgBNBQCaFskWsjfGwY0cpwo4cCV/B8m/wsQvE7q6ZajPtYMIzNQpEmfqQdc7LepcgabexhjrRQCSucZsY7o9huD/Or/zZXwLYk7/bVKgba3O821Tt3RonYVFZ37Fv8Cf7fgwDs5KIJijq/WkEohmm+7eXCG///DJZL4b100I4gzp/Gsw7MTVi1l+kKnX2nzSqlo2y/kVirtCisvEd5GZ/+AhkIDRnIDbrpwVZX18ud8lPjOpBMWxsFsP6a6JMPxBk599j2N9hyt9tKn+vzstO01gAYuPycoHPrnMSu0ISw/r7XJaIsZnJVi7v/wEfnI3LIveJ3wAAAABJRU5ErkJggg=="

var svgIcons = map[string]string{
	"brand":         `<svg viewBox="0 0 16 16" width="15" height="15" fill="currentColor" aria-hidden="true"><circle cx="4" cy="4" r="1.9"/><circle cx="12" cy="4" r="1.9"/><circle cx="4" cy="12" r="1.9"/><circle cx="12" cy="12" r="1.9"/></svg>`,
	"sun":           `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2m0 16v2M4.93 4.93l1.41 1.41m11.32 11.32 1.41 1.41M2 12h2m16 0h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"/></svg>`,
	"moon":          `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/></svg>`,
	"home":          `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8"/><path d="M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>`,
	"user":          `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2"/><circle cx="12" cy="7" r="4"/></svg>`,
	"shieldCheck":   `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/><path d="m9 12 2 2 4-4"/></svg>`,
	"shield":        `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/></svg>`,
	"terminal":      `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="4 17 10 11 4 5"/><line x1="12" x2="20" y1="19" y2="19"/></svg>`,
	"key":           `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m15.5 7.5 2.3 2.3a1 1 0 0 0 1.4 0l2.1-2.1a1 1 0 0 0 0-1.4L19 4"/><path d="m21 2-9.6 9.6"/><circle cx="7.5" cy="15.5" r="5.5"/></svg>`,
	"activity":      `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M22 12h-2.48a2 2 0 0 0-1.93 1.46l-2.35 8.36a.25.25 0 0 1-.48 0L9.24 2.18a.25.25 0 0 0-.48 0l-2.35 8.36A2 2 0 0 1 4.49 12H2"/></svg>`,
	"database":      `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><ellipse cx="12" cy="5" rx="9" ry="3"/><path d="M3 5v14a9 3 0 0 0 18 0V5"/><path d="M3 12a9 3 0 0 0 18 0"/></svg>`,
	"heart":         `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z"/></svg>`,
	"note":          `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/></svg>`,
	"copy":          `<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect width="14" height="14" x="8" y="8" rx="2" ry="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/></svg>`,
	"check":         `<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 6 9 17l-5-5"/></svg>`,
	"download":      `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" x2="12" y1="15" y2="3"/></svg>`,
	"trash":         `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/><line x1="10" x2="10" y1="11" y2="17"/><line x1="14" x2="14" y1="11" y2="17"/></svg>`,
	"alertTriangle": `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/></svg>`,
	"alertCircle":   `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="10"/><line x1="12" x2="12" y1="8" y2="12"/><line x1="12" x2="12.01" y1="16" y2="16"/></svg>`,
	"checkCircle":   `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="10"/><path d="m9 12 2 2 4-4"/></svg>`,
	"logIn":         `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M15 3h4a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-4"/><polyline points="10 17 15 12 10 7"/><line x1="15" x2="3" y1="12" y2="12"/></svg>`,
	"logOut":        `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><polyline points="16 17 21 12 16 7"/><line x1="21" x2="9" y1="12" y2="12"/></svg>`,
	"userPlus":      `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><line x1="19" x2="19" y1="8" y2="14"/><line x1="22" x2="16" y1="11" y2="11"/></svg>`,
	"lock":          `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>`,
	"discord":       `<svg viewBox="0 0 24 24" width="16" height="16" fill="currentColor" aria-hidden="true"><path d="M20.32 4.37a19.8 19.8 0 0 0-4.93-1.51.07.07 0 0 0-.08.04c-.21.38-.45.87-.61 1.26a18.27 18.27 0 0 0-5.4 0 12.64 12.64 0 0 0-.62-1.26.08.08 0 0 0-.08-.04A19.74 19.74 0 0 0 3.67 4.37a.07.07 0 0 0-.03.03C.5 9.09-.35 13.67.07 18.18a.08.08 0 0 0 .03.06 19.9 19.9 0 0 0 5.99 3.03.08.08 0 0 0 .09-.03c.46-.63.87-1.3 1.22-2a.08.08 0 0 0-.04-.11 13.1 13.1 0 0 1-1.87-.89.08.08 0 0 1-.01-.13c.13-.09.25-.19.37-.29a.07.07 0 0 1 .08-.01c3.93 1.8 8.18 1.8 12.06 0a.07.07 0 0 1 .08.01c.12.1.24.2.37.29a.08.08 0 0 1-.01.13c-.6.35-1.22.65-1.87.89a.08.08 0 0 0-.04.11c.36.7.77 1.37 1.22 2a.08.08 0 0 0 .09.03 19.83 19.83 0 0 0 6-3.03.08.08 0 0 0 .03-.06c.5-5.17-.84-9.71-3.55-13.78a.06.06 0 0 0-.03-.03ZM8.02 15.42c-1.18 0-2.16-1.08-2.16-2.42 0-1.33.96-2.42 2.16-2.42 1.21 0 2.18 1.1 2.16 2.42 0 1.34-.96 2.42-2.16 2.42Zm7.97 0c-1.18 0-2.16-1.08-2.16-2.42 0-1.33.96-2.42 2.16-2.42 1.21 0 2.18 1.1 2.16 2.42 0 1.34-.95 2.42-2.16 2.42Z"/></svg>`,
	"passkey":       `<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 10a2 2 0 0 0-2 2c0 1.02-.1 2.51-.26 4"/><path d="M14 13.12c0 2.38 0 6.38-1 8.88"/><path d="M17.29 21.02c.12-.6.43-2.3.5-3.02"/><path d="M2 12a10 10 0 0 1 18-6"/><path d="M2 16h.01"/><path d="M21.8 16c.2-2 .131-5.354 0-6"/><path d="M5 19.5C5.5 18 6 15 6 12a6 6 0 0 1 .34-2"/><path d="M8.65 22c.21-.66.45-1.32.57-2"/><path d="M9 6.8a6 6 0 0 1 9 5.2v2"/></svg>`,
	"plus":          `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><line x1="12" x2="12" y1="5" y2="19"/><line x1="5" x2="19" y1="12" y2="12"/></svg>`,
	"arrowLeft":     `<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m12 19-7-7 7-7"/><path d="M19 12H5"/></svg>`,
}

var tmplFuncs = template.FuncMap{
	"icon": func(name string) template.HTML {
		return template.HTML(svgIcons[name])
	},
	"brandURI": func() template.URL { return template.URL(brandIconURI) },
	// runes 回傳字串的字元數（中文以 1 字計），用於筆記字數顯示。
	"runes": func(s string) int { return utf8.RuneCountInString(s) },
	// pct 顯示配額使用百分比（0–10% 保留一位小數，更低顯示 <0.1）給儀表旁的文字。
	"pct": func(v, max int64) string {
		if max <= 0 || v <= 0 {
			return "0"
		}
		p := float64(v) * 100 / float64(max)
		if p < 0.1 {
			return "<0.1"
		}
		if p < 10 {
			return strconv.FormatFloat(p, 'f', 1, 64)
		}
		return strconv.FormatFloat(p, 'f', 0, 64)
	},
	// meterClass 讓接近上限的儀表轉為警示色（≥80% warn、≥95% err）。
	"meterClass": func(v, max int64) string {
		if max <= 0 {
			return ""
		}
		switch r := float64(v) / float64(max); {
		case r >= 0.95:
			return "err"
		case r >= 0.8:
			return "warn"
		}
		return ""
	},
	"clampMax": func(val, max int64) int64 {
		if max <= 0 {
			return 0
		}
		if val > max {
			return max
		}
		if val < 0 {
			return 0
		}
		return val
	},
	"fmtInt": func(n int64) string {
		s := strconv.FormatInt(n, 10)
		if len(s) <= 3 {
			return s
		}
		var b strings.Builder
		rem := len(s) % 3
		if rem > 0 {
			b.WriteString(s[:rem])
			b.WriteByte(',')
		}
		for i := rem; i < len(s); i += 3 {
			if i > rem {
				b.WriteByte(',')
			}
			b.WriteString(s[i : i+3])
		}
		return b.String()
	},
}

const pageHead = `<!doctype html>
<html lang="zh-Hant" class="dark"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
{{if .CSRF}}<meta name="csrf-token" content="{{.CSRF}}">{{end}}
<title>{{.Title}} — tos-ai</title>
<link rel="icon" type="image/png" sizes="48x48" href="{{brandURI}}">
<script>{{.Script}}</script>
<style>
:root{
  color-scheme:light;
  --bg:#fafafa;--fg:#09090b;--mut:#52525b;--card:#ffffff;--card-2:#f4f4f5;
  --line:#e4e4e7;--input:#ffffff;--acc:#4f46e5;--acc-hover:#4338ca;--acc-fg:#fafafa;
  --acc-text:#4338ca;--acc-tint:rgba(79,70,229,.08);
  --ok:#16a34a;--ok-tint:rgba(22,163,74,.10);--ok-text:#15803d;
  --warn:#d97706;--warn-tint:rgba(217,119,6,.10);--warn-text:#b45309;
  --err:#dc2626;--err-tint:rgba(220,38,38,.08);--err-text:#b91c1c;
  --ring:#4f46e5;--shadow:0 1px 2px rgba(9,9,11,.05);
  --sans:'IBM Plex Sans','Noto Sans TC','PingFang TC','Microsoft JhengHei',ui-sans-serif,system-ui,sans-serif;
  --mono:'JetBrains Mono',ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;
}
html.dark{
  color-scheme:dark;
  --bg:#09090b;--fg:#fafafa;--mut:#a1a1aa;--card:#18181b;--card-2:#121215;
  --line:#27272a;--input:#09090b;--acc:#4f46e5;--acc-hover:#4338ca;--acc-fg:#fafafa;
  --acc-text:#a5b4fc;--acc-tint:rgba(79,70,229,.16);
  --ok:#22c55e;--ok-tint:rgba(34,197,94,.12);--ok-text:#4ade80;
  --warn:#f59e0b;--warn-tint:rgba(245,158,11,.12);--warn-text:#fbbf24;
  --err:#ef4444;--err-tint:rgba(239,68,68,.12);--err-text:#f87171;
  --ring:#818cf8;--shadow:0 1px 2px rgba(0,0,0,.35);
}
*{box-sizing:border-box}
html,body{margin:0;padding:0;min-height:100%}
body{background:var(--bg);color:var(--fg);font:15px/1.6 var(--sans);-webkit-font-smoothing:antialiased;text-rendering:optimizeLegibility}
::selection{background:rgba(79,70,229,.28)}
a{color:inherit;text-decoration:none}
button,input,select{font:inherit;color:inherit}
:focus-visible{outline:none;box-shadow:0 0 0 3px color-mix(in srgb,var(--ring) 45%,transparent)}
.mono{font-family:var(--mono)}
.tnum{font-variant-numeric:tabular-nums}
.mut{color:var(--mut)}
.small{font-size:.86rem}

/* Top Navbar */
.topbar{position:sticky;top:0;z-index:40;height:64px;border-bottom:1px solid var(--line);background:color-mix(in srgb,var(--bg) 82%,transparent);backdrop-filter:blur(10px)}
.topbar-in{max-width:1160px;height:100%;margin:0 auto;padding:0 1.25rem;display:flex;align-items:center;justify-content:space-between;gap:1rem}
.brand-group{display:flex;align-items:center;gap:.85rem}
.brand{display:inline-flex;align-items:center;gap:.6rem;font-weight:600;font-size:.95rem;letter-spacing:-.01em;border-radius:8px;padding:.2rem .3rem}
.brand-mark{display:grid;place-items:center;width:30px;height:30px;border-radius:8px;overflow:hidden;box-shadow:var(--shadow)}
.brand-mark img{display:block;width:30px;height:30px}
.home-link{display:inline-flex;align-items:center;gap:.35rem;font-size:.85rem;color:var(--mut);padding:.35rem .6rem;border-radius:8px;transition:color .15s,background .15s}
.home-link:hover{color:var(--fg);background:var(--card-2)}
.nav-actions{display:flex;align-items:center;gap:.5rem}
.user-pill{display:inline-flex;align-items:center;gap:.4rem;padding:.3rem .65rem;border-radius:999px;border:1px solid var(--line);background:var(--card);font-size:.82rem;color:var(--mut)}
.icon-btn{display:inline-flex;align-items:center;justify-content:center;width:36px;height:36px;border:1px solid var(--line);border-radius:8px;background:var(--card);color:var(--fg);cursor:pointer;transition:background .15s,color .15s,border-color .15s}
.icon-btn:hover{background:var(--card-2);border-color:var(--mut)}
html.dark .moon-i{display:none}
html:not(.dark) .sun-i{display:none}

/* Buttons & Controls */
.btn{display:inline-flex;align-items:center;justify-content:center;gap:.45rem;min-height:38px;padding:.45rem .95rem;border-radius:8px;border:1px solid var(--acc);background:var(--acc);color:var(--acc-fg);font-size:.86rem;font-weight:500;cursor:pointer;transition:background .15s,border-color .15s,color .15s,transform .1s;text-decoration:none;white-space:nowrap}
.btn:hover{background:var(--acc-hover);border-color:var(--acc-hover)}
.btn:active{transform:translateY(1px)}
.btn.sm{min-height:32px;padding:.3rem .72rem;font-size:.8rem}
.btn.ghost{background:transparent;color:var(--fg);border-color:var(--line)}
.btn.ghost:hover{background:var(--card-2);border-color:var(--mut)}
.btn.discord{background:#5865F2;border-color:#5865F2;color:#fff}
.btn.discord:hover{background:#4752c4;border-color:#4752c4}
.btn.danger{background:transparent;border-color:color-mix(in srgb,var(--err) 45%,transparent);color:var(--err-text)}
.btn.danger:hover{background:var(--err-tint);border-color:var(--err)}
.btn.danger-solid{background:var(--err);border-color:var(--err);color:#fff}
.btn.danger-solid:hover{filter:brightness(.92)}
.btn[disabled]{opacity:.45;cursor:not-allowed;transform:none}
.copy-btn .chk-i{display:none}
.copy-btn.is-copied{border-color:var(--ok);color:var(--ok-text);background:var(--ok-tint)}
.copy-btn.is-copied .cpy-i{display:none}
.copy-btn.is-copied .chk-i{display:inline-flex}

/* Alerts */
.alert{display:flex;align-items:flex-start;gap:.65rem;padding:.8rem 1rem;border-radius:10px;border:1px solid var(--line);margin-bottom:1rem;font-size:.86rem;line-height:1.55}
.alert-ic{flex-shrink:0;margin-top:.15rem}
.alert.err{background:var(--err-tint);border-color:color-mix(in srgb,var(--err) 40%,transparent);color:var(--err-text)}
.alert.ok{background:var(--ok-tint);border-color:color-mix(in srgb,var(--ok) 40%,transparent);color:var(--ok-text)}
.alert.warn{background:var(--warn-tint);border-color:color-mix(in srgb,var(--warn) 42%,transparent);color:var(--warn-text)}
.alert[hidden]{display:none}
.empty-box{display:flex;align-items:center;gap:.65rem;margin-top:.85rem;padding:.9rem 1rem;border-radius:10px;border:1px dashed var(--line);background:var(--card-2);color:var(--mut);font-size:.85rem;line-height:1.55}
.empty-box svg{color:var(--acc-text);flex-shrink:0}
.onboard{background:color-mix(in srgb,var(--card) 55%,var(--card-2))}
.onboard .steps{list-style:none;margin:.75rem 0 0;padding:0;display:flex;flex-direction:column;gap:.5rem}
.steps li{display:flex;gap:.75rem;align-items:flex-start;padding:.62rem .85rem;border:1px solid var(--line);border-radius:10px;background:var(--card)}
.steps li.is-done{background:var(--card-2);border-color:color-mix(in srgb,var(--line) 80%,transparent)}
.step-ic{flex-shrink:0;display:inline-flex;align-items:center;justify-content:center;width:24px;height:24px;margin-top:.05rem;border-radius:999px;border:1px solid var(--line);font-size:.76rem;font-weight:600;color:var(--mut);background:var(--card-2)}
.steps li.is-done .step-ic{background:var(--ok-tint);border-color:color-mix(in srgb,var(--ok) 35%,transparent);color:var(--ok-text)}
.steps p{margin:.15rem 0 0}
.steps a{color:var(--acc-text);text-decoration:underline;text-underline-offset:3px}
.stat-chips{display:flex;flex-wrap:wrap;gap:.5rem;margin-top:.85rem}
.chip{display:inline-flex;align-items:center;gap:.4rem;padding:.35rem .72rem;border:1px solid var(--line);border-radius:999px;background:var(--card-2);font-size:.81rem;color:var(--mut)}
.chip strong{color:var(--fg);font-weight:600}
.stat-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(112px,1fr));gap:.55rem;margin-top:.75rem}
.stat-cell{display:flex;flex-direction:column;gap:.18rem;padding:.58rem .75rem;border-radius:10px;border:1px solid var(--line);background:var(--card-2)}
.stat-k{font-size:.74rem;color:var(--mut)}
.stat-v{font-size:.9rem;font-weight:600;color:var(--fg)}
.rank-list{display:flex;flex-direction:column;gap:.55rem;margin-top:.95rem}
.rank-row{display:grid;grid-template-columns:minmax(6.5rem,12rem) minmax(0,1fr) 3.4em;align-items:center;gap:.8rem;font-size:.84rem}
.rank-name{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.rank-bar{height:8px;border-radius:999px;background:var(--card-2);border:1px solid var(--line);overflow:hidden}
.rank-fill{display:block;height:100%;border-radius:999px;background:var(--acc);opacity:.9}
.rank-count{color:var(--mut);text-align:right}
.note-search{display:flex;gap:.5rem;margin-top:.9rem;flex-wrap:wrap}
.note-search .ctrl{flex:1 1 16rem;min-height:40px}
.note-list{display:flex;flex-direction:column;gap:.75rem;margin-top:1rem}
.note-item{border:1px solid var(--line);border-radius:10px;padding:.9rem 1.05rem;background:var(--card-2)}
.note-hd{display:flex;align-items:center;gap:.55rem;flex-wrap:wrap}
.note-kind{font-weight:600;font-size:.86rem}
.note-meta{margin-left:auto}
.note-text{margin:.55rem 0 0;font-size:.89rem;line-height:1.65;white-space:pre-wrap;overflow-wrap:anywhere}
.note-text.clamp3{display:-webkit-box;-webkit-line-clamp:3;-webkit-box-orient:vertical;overflow:hidden}
.pager{display:flex;align-items:center;justify-content:space-between;gap:.75rem;margin-top:1rem}
.note-ft{display:flex;align-items:center;gap:.75rem;flex-wrap:wrap;margin-top:.65rem}
.note-ft form{margin-left:auto}
@media(max-width:640px){.rank-row{grid-template-columns:minmax(5rem,8rem) minmax(0,1fr) 3em}.note-meta{margin-left:0;width:100%}}
.form-row .btn{min-height:40px;width:100%}

/* Main Containers */
.page{max-width:1160px;margin:0 auto;padding:1.5rem 1.25rem 3.5rem}
[id]{scroll-margin-top:80px}
.shell{display:grid;grid-template-columns:280px minmax(0,1fr);gap:1.5rem;align-items:start}
.rail{position:sticky;top:80px;min-width:0;max-height:calc(100dvh - 96px);overflow-y:auto;overflow-x:hidden;scrollbar-width:none;overscroll-behavior:contain}
.rail::-webkit-scrollbar{display:none}
.card.rail-card{overflow:hidden;padding:0}
.rail-sec{padding:.8rem 1rem}
.rail-sec+.rail-sec{border-top:1px solid var(--line)}
.rail-id{padding-bottom:.75rem}
.work{display:flex;flex-direction:column;gap:1.15rem;min-width:0}
.auth-wrap{max-width:440px;margin:2rem auto 0}

/* Cards */
.card{background:var(--card);border:1px solid var(--line);border-radius:14px;padding:1.3rem 1.45rem;box-shadow:var(--shadow);min-width:0}
html.dark .card{box-shadow:var(--shadow),inset 0 1px 0 rgba(255,255,255,.035)}
.card-hd{display:flex;align-items:center;justify-content:space-between;gap:.75rem;margin-bottom:.7rem;flex-wrap:wrap}
.card-title{display:flex;align-items:center;gap:.55rem;margin:0;font-size:1.02rem;font-weight:600;letter-spacing:-.012em;line-height:1.35}
h1.card-title{font-size:1.14rem;font-weight:650}
.card-title svg{color:var(--acc-text);flex-shrink:0}
.card-sub{margin:.2rem 0 0;color:var(--mut);font-size:.87rem;line-height:1.58;max-width:72ch;text-wrap:pretty}
.card-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:1.15rem;align-items:stretch}
.card-grid>.card{display:flex;flex-direction:column}
.card-grid>.card>.row:last-child{margin-top:auto;padding-top:1rem}
.divider{border:0;border-top:1px solid var(--line);margin:.85rem 0}
.or-sep{display:flex;align-items:center;gap:.75rem;margin:1rem 0;color:var(--mut);font-size:.78rem}
.auth-more{margin-top:1rem;border-top:1px solid var(--line);padding-top:.85rem}
.auth-more>summary{cursor:pointer;color:var(--acc-text);font-size:.85rem;font-weight:500;list-style:none;display:flex;align-items:center;gap:.4rem}
.auth-more>summary::-webkit-details-marker{display:none}
.auth-more>summary::before{content:"+";font-family:var(--mono,monospace);font-weight:600}
.auth-more[open]>summary::before{content:"−"}
.auth-more[open]>summary{margin-bottom:.85rem}
.or-sep::before,.or-sep::after{content:"";flex:1;height:1px;background:var(--line)}

/* Identity Rail */
.id-top{display:flex;align-items:center;gap:.72rem}
.avatar{display:grid;place-items:center;width:40px;height:40px;border-radius:10px;background:var(--acc-tint);border:1px solid color-mix(in srgb,var(--acc) 35%,transparent);color:var(--acc-text);font-weight:700;font-size:1rem;flex-shrink:0}
img.avatar{object-fit:cover}
.avatar-sm{width:28px;height:28px;border-radius:8px}
.avatar-xs{width:20px;height:20px;border-radius:6px}
.id-name{margin:0;font-size:.98rem;font-weight:600;line-height:1.25;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.id-mail{margin:.1rem 0 0;font-size:.78rem;color:var(--mut);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.badges{display:flex;flex-wrap:wrap;gap:.38rem;margin-top:.68rem}
.badge{display:inline-flex;align-items:center;gap:.32rem;padding:.18rem .52rem;border-radius:999px;font-size:.76rem;font-weight:500;border:1px solid var(--line);background:var(--card-2);color:var(--mut);white-space:nowrap;flex-shrink:0}
.badge.acc{background:var(--acc-tint);border-color:color-mix(in srgb,var(--acc) 35%,transparent);color:var(--acc-text)}
.badge.ok{background:var(--ok-tint);border-color:color-mix(in srgb,var(--ok) 35%,transparent);color:var(--ok-text)}
.badge.warn{background:var(--warn-tint);border-color:color-mix(in srgb,var(--warn) 35%,transparent);color:var(--warn-text)}
.badge.err{background:var(--err-tint);border-color:color-mix(in srgb,var(--err) 35%,transparent);color:var(--err-text)}
.pills{display:flex;flex-wrap:wrap;gap:.4rem;margin:.6rem 0 .25rem}
.pill{display:inline-flex;align-items:center;gap:.35rem;padding:.32rem .7rem;border-radius:999px;border:1px solid var(--line);background:var(--card-2);color:var(--mut);font-size:.8rem;font-weight:500;transition:background .15s,color .15s,border-color .15s}
.pill:hover{color:var(--fg);border-color:var(--mut)}
.pill.is-active{background:var(--acc-tint);border-color:color-mix(in srgb,var(--acc) 35%,transparent);color:var(--acc-text)}
.pills.subnav{display:inline-flex;width:fit-content;max-width:100%;padding:.25rem;border-radius:10px;border:1px solid var(--line);background:var(--card);gap:.25rem;margin:0}
.pills.subnav .pill{border:0;border-radius:7px;background:transparent;padding:.4rem .88rem;font-size:.83rem}
.pills.subnav .pill.is-active{background:var(--acc-tint);color:var(--acc-text)}

/* Quotas */
.quota-list{display:flex;flex-direction:column;gap:.62rem;margin-top:.1rem}
.quota-row{display:flex;flex-direction:column;gap:.3rem}
.quota-hd{display:flex;align-items:baseline;justify-content:space-between;gap:.4rem;font-size:.79rem}
.quota-lbl{display:inline-flex;align-items:center;gap:.35rem;color:var(--mut);white-space:nowrap}
progress.meter{width:100%;height:4px;border:0;border-radius:999px;overflow:hidden;background:var(--line);appearance:none}
progress.meter::-webkit-progress-bar{background:var(--line);border-radius:999px}
progress.meter::-webkit-progress-value{background:var(--acc);border-radius:999px}
progress.meter::-moz-progress-bar{background:var(--acc);border-radius:999px}
progress.meter.warn::-webkit-progress-value{background:var(--warn)}
progress.meter.warn::-moz-progress-bar{background:var(--warn)}
progress.meter.err::-webkit-progress-value{background:var(--err)}
progress.meter.err::-moz-progress-bar{background:var(--err)}
.quota-val{display:inline-flex;align-items:baseline;gap:.34rem;font-size:.78rem;white-space:nowrap}
.quota-val .pct{color:var(--mut);min-width:3.2em;text-align:right;font-size:.72rem}
.rail-kpis{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:.45rem;margin-top:.7rem}
.rail-kpi{display:flex;flex-direction:column;gap:.16rem;padding:.5rem .62rem;border-radius:9px;border:1px solid var(--line);background:var(--card-2);transition:border-color .15s,background .15s}
.rail-kpi:hover{border-color:color-mix(in srgb,var(--mut) 55%,var(--line))}
.rail-kpi-lbl{display:inline-flex;align-items:center;gap:.3rem;font-size:.73rem;color:var(--mut)}
.rail-kpi-val{font-family:var(--mono);font-variant-numeric:tabular-nums;font-size:.88rem;font-weight:600;color:var(--fg)}
.quota-note{margin:.6rem 0 0;font-size:.72rem}
.tok-actions{display:flex;flex-direction:row;flex-wrap:nowrap;gap:.38rem;align-items:center;justify-content:flex-end}
.tok-actions form{display:flex;gap:.35rem;align-items:center;margin:0}
.admin-ops{display:inline-block;text-align:left}
.admin-ops>summary{cursor:pointer;list-style:none}
.admin-ops>summary::-webkit-details-marker{display:none}
.admin-ops form{display:flex;gap:.35rem;align-items:center;margin:.4rem 0 0}
.tok-rename{width:9.5rem;min-height:32px;padding:.28rem .5rem;font-size:.78rem}

/* Rail Nav */
.rail-nav{display:flex;flex-direction:column;gap:.14rem;padding:.4rem;border-top:1px solid var(--line);min-width:0;max-width:100%}
.rail-group{display:flex;flex-direction:column;gap:2px}
.rail-group+.rail-group{margin-top:.2rem;border-top:1px solid var(--line);padding-top:.2rem}
.rail-label{font-size:.68rem;font-weight:500;letter-spacing:.06em;color:var(--mut);padding:.28rem .62rem .08rem}
.rail-link{display:flex;align-items:center;gap:.55rem;padding:.42rem .62rem;border-radius:8px;font-size:.84rem;color:var(--mut);transition:background .15s,color .15s;white-space:nowrap}
.rail-link svg{flex-shrink:0}
.rail-link:hover{background:var(--card-2);color:var(--fg)}
.rail-link.is-active{background:var(--acc-tint);color:var(--acc-text);font-weight:500;box-shadow:inset 0 0 0 1px color-mix(in srgb,var(--acc) 30%,transparent)}
.rail-link.is-danger:hover{background:var(--err-tint);color:var(--err-text)}
.rail-link.is-danger.is-active{background:var(--err-tint);color:var(--err-text);box-shadow:inset 0 0 0 1px color-mix(in srgb,var(--err) 35%,transparent)}

/* Forms */
.field{margin-top:.85rem}
.field:first-child{margin-top:0}
label.lbl{display:block;margin-bottom:.35rem;font-size:.84rem;font-weight:500;color:var(--fg)}
.hint{margin:.35rem 0 0;font-size:.8rem;color:var(--mut);line-height:1.52}
input.ctrl,select.ctrl{width:100%;min-height:40px;padding:.48rem .75rem;border-radius:8px;border:1px solid var(--line);background:var(--input);color:var(--fg);font-size:.88rem;transition:border-color .15s,box-shadow .15s}
input.ctrl::placeholder{color:var(--mut);opacity:.78}
input.ctrl:hover,select.ctrl:hover{border-color:color-mix(in srgb,var(--mut) 60%,var(--line))}
input.ctrl:focus,select.ctrl:focus{outline:none;border-color:var(--acc);box-shadow:0 0 0 3px color-mix(in srgb,var(--ring) 35%,transparent)}
.form-row{display:grid;grid-template-columns:minmax(0,1fr) 190px;gap:.75rem;align-items:end}
.form-row.even{grid-template-columns:repeat(2,minmax(0,1fr))}
.row{display:flex;flex-wrap:wrap;gap:.6rem;align-items:center}

/* Code & Endpoint */
.endpoint-bar{display:flex;align-items:center;justify-content:space-between;gap:.75rem;padding:.7rem .9rem;border-radius:10px;border:1px solid var(--line);background:var(--card-2);flex-wrap:wrap}
.endpoint-url{font-family:var(--mono);font-size:.86rem;word-break:break-all}
pre.code{margin:0;padding:.9rem 1rem;border-radius:10px;border:1px solid var(--line);background:var(--card-2);font-family:var(--mono);font-size:.82rem;line-height:1.55;overflow-x:auto;white-space:pre;overflow-wrap:normal;word-break:normal;scrollbar-width:thin;scrollbar-color:var(--line) transparent}
pre.code::-webkit-scrollbar{height:8px}
pre.code::-webkit-scrollbar-thumb{background:var(--line);border-radius:999px}
.code-wrap{position:relative;margin-top:.75rem}
.code-head{display:flex;align-items:center;justify-content:space-between;gap:.5rem;margin-bottom:.4rem}

/* Tabs */
.tabs{display:flex;flex-wrap:wrap;gap:.3rem;margin:.95rem 0 .65rem;padding:.25rem;border-radius:10px;background:var(--card-2);border:1px solid var(--line)}
.tab{flex:1 1 auto;padding:.42rem .68rem;border:0;border-radius:7px;background:transparent;color:var(--mut);font-size:.82rem;font-weight:500;cursor:pointer;transition:background .15s,color .15s;white-space:nowrap}
.tab:hover{color:var(--fg)}
.tab[aria-selected="true"]{background:var(--card);color:var(--fg);box-shadow:var(--shadow)}

/* Tables */
.table-wrap{overflow-x:auto;margin-top:.65rem;scrollbar-width:thin;scrollbar-color:var(--line) transparent;-webkit-overflow-scrolling:touch}
table.tbl{width:100%;border-collapse:collapse;font-size:.81rem}
table.tbl th,table.tbl td{padding:.6rem .45rem;border-bottom:1px solid var(--line);text-align:left;vertical-align:middle;white-space:nowrap}
table.tbl th{font-size:.76rem;font-weight:500;color:var(--mut);white-space:nowrap}
table.tbl tr:last-child td{border-bottom:0}
table.tbl.tbl-dense th,table.tbl.tbl-dense td{padding:.52rem .34rem;font-size:.77rem}
.ua-sub{max-width:195px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}

/* Codes grid */
.codes-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:.55rem;margin:1rem 0}
.code-cell{padding:.62rem .75rem;border-radius:8px;border:1px solid var(--line);background:var(--card-2);font-family:var(--mono);font-size:.92rem;text-align:center;letter-spacing:.05em}
.sr-only-pre{position:absolute;left:-9999px;width:1px;height:1px;overflow:hidden}

/* Auth header */
.auth-wrap .card{padding:1.55rem 1.65rem}
.auth-hd{display:flex;align-items:center;gap:.8rem;margin-bottom:1.1rem}
.auth-icon{display:grid;place-items:center;width:40px;height:40px;border-radius:10px;background:var(--acc-tint);border:1px solid color-mix(in srgb,var(--acc) 30%,transparent);color:var(--acc-text);flex-shrink:0}
.auth-hd h1{margin:0;font-size:1.22rem;letter-spacing:-.015em}
.auth-foot{margin-top:1.15rem;padding-top:1rem;border-top:1px solid var(--line);display:flex;flex-wrap:wrap;justify-content:space-between;gap:.5rem;font-size:.84rem;color:var(--mut)}
.auth-foot a{color:var(--acc-text);font-weight:500}
.auth-foot a:hover{text-decoration:underline;text-underline-offset:3px}

/* 矮視窗（<=980px 高）壓縮 rail，讓整張側欄在 900px 筆電上不用內捲 */
@media (max-height: 980px){
  .rail-sec{padding:.7rem 1rem}
  .badges{margin-top:.55rem}
  .quota-list{gap:.55rem}
  .rail-kpis{margin-top:.6rem}
  .quota-note{margin-top:.5rem}
  .rail-label{padding:.22rem .62rem .06rem}
  .rail-link{padding:.34rem .62rem;font-size:.82rem}
  .rail-group+.rail-group{margin-top:.16rem;padding-top:.16rem}
}

/* Responsive */
@media (max-width: 900px){
  .shell{grid-template-columns:1fr;gap:1rem}
  .rail{position:static;max-height:none;overflow:visible}
  .rail-nav{flex-direction:row;flex-wrap:nowrap;overflow-x:auto;gap:.3rem;padding:.4rem;border-top:1px solid var(--line);scrollbar-width:none;-webkit-overflow-scrolling:touch}
  .rail-nav::-webkit-scrollbar{display:none}
  .rail-group{display:contents}
  .rail-label{display:none}
  .rail-link{flex:0 0 auto;min-height:40px;padding:.45rem .72rem}
  .card-grid,.form-row,.form-row.even{grid-template-columns:1fr}
}
@media (max-width: 600px){
  .page{padding:1rem .9rem 2.75rem}
  .card{padding:1.1rem 1.05rem;border-radius:12px}
  .auth-wrap .card{padding:1.25rem 1.15rem}
  .tabs{flex-wrap:nowrap;overflow-x:auto;scrollbar-width:none;-webkit-overflow-scrolling:touch}
  .tabs::-webkit-scrollbar{display:none}
  .tab{flex:0 0 auto;padding:.42rem .75rem}
  .home-text{display:none}
  .user-pill{display:none}
  .codes-grid{grid-template-columns:1fr}
  .btn{min-height:42px}
  .btn.sm{min-height:36px}
}
@media (prefers-reduced-motion: reduce){
  *{transition:none!important}
}
</style></head><body>
<header class="topbar">
  <div class="topbar-in">
    <div class="brand-group">
      <a class="brand" href="{{if .User}}/account{{else}}/account/login{{end}}" aria-label="tos-ai 帳號中心">
        <span class="brand-mark"><img src="{{brandURI}}" alt="" width="30" height="30" decoding="async"></span>
        <span>tos-ai</span>
      </a>
      <a class="home-link" href="/">
        {{icon "home"}}
        <span class="home-text">回到官網</span>
      </a>
    </div>
    <nav class="nav-actions" aria-label="使用者導覽">
      <button type="button" class="icon-btn" data-theme-toggle aria-label="切換深色／淺色模式" title="切換深色／淺色模式">
        <span class="sun-i">{{icon "sun"}}</span>
        <span class="moon-i">{{icon "moon"}}</span>
      </button>
      {{if .User}}
        <span class="user-pill">
          {{if eq .User.Role "admin"}}{{icon "shieldCheck"}}{{else}}{{icon "user"}}{{end}}
          <span>@{{.User.Username}}</span>
        </span>
        <form method="post" action="/account/logout" style="margin:0">
          <input type="hidden" name="csrf" value="{{.CSRF}}">
          <button class="btn ghost sm" type="submit">{{icon "logOut"}}<span>登出</span></button>
        </form>
      {{else}}
        <a class="btn ghost sm" href="/account/login">登入</a>
        <a class="btn sm" href="/account/register">註冊</a>
      {{end}}
    </nav>
  </div>
</header>
<main class="page">
{{if .Error}}<div class="alert err" role="alert"><span class="alert-ic">{{icon "alertCircle"}}</span><div>{{.Error}}</div></div>{{end}}
{{if .Flash}}<div class="alert ok" role="status"><span class="alert-ic">{{icon "checkCircle"}}</span><div>{{.Flash}}</div></div>{{end}}`

const appShellStart = `<div class="shell">
<aside class="rail">
  <div class="card rail-card">
  <div class="rail-sec rail-id">
    <div class="id-top">
      {{if .AvatarURL}}<img class="avatar" src="{{.AvatarURL}}" alt="" width="40" height="40">{{else}}<div class="avatar" aria-hidden="true">{{.UserInitial}}</div>{{end}}
      <div style="min-width:0">
        <p class="id-name">@{{.User.Username}}</p>
        <p class="id-mail">{{.User.Email}}</p>
      </div>
    </div>
    <div class="badges">
      {{if eq .User.Role "admin"}}
        <span class="badge acc">{{icon "shieldCheck"}}<span>管理員</span></span>
      {{else}}
        <span class="badge">{{icon "user"}}<span>一般使用者</span></span>
      {{end}}
      {{if .CreatedDate}}<span class="badge">建立於 {{.CreatedDate}}</span>{{end}}
    </div>
  </div>
  <div class="rail-sec">
    <div class="quota-list">
      <div class="quota-row">
        <div class="quota-hd">
          <span class="quota-lbl">{{icon "activity"}}<span>今日呼叫</span></span>
          <span class="quota-val mono tnum">{{fmtInt .TodayCalls}} / {{fmtInt .DailyLimit}}<span class="pct">{{pct .TodayCalls .DailyLimit}}%</span></span>
        </div>
        <progress class="meter {{meterClass .TodayCalls .DailyLimit}}" value="{{clampMax .TodayCalls .DailyLimit}}" max="{{.DailyLimit}}" aria-label="今日 MCP 呼叫配額"></progress>
      </div>
      <div class="quota-row">
        <div class="quota-hd">
          <span class="quota-lbl">{{icon "database"}}<span>私人筆記</span></span>
          <span class="quota-val mono tnum">{{fmtInt .NoteCount}} / {{fmtInt .NoteLimit}}<span class="pct">{{pct .NoteCount .NoteLimit}}%</span></span>
        </div>
        <progress class="meter {{meterClass .NoteCount .NoteLimit}}" value="{{clampMax .NoteCount .NoteLimit}}" max="{{.NoteLimit}}" aria-label="私人筆記則數配額"></progress>
      </div>
      <div class="quota-row">
        <div class="quota-hd">
          <span class="quota-lbl">{{icon "database"}}<span>筆記容量</span></span>
          <span class="quota-val mono tnum">{{.NoteBytesLabel}} / {{.NoteByteLimitLabel}}<span class="pct">{{pct .NoteBytes .NoteByteLimit}}%</span></span>
        </div>
        <progress class="meter {{meterClass .NoteBytes .NoteByteLimit}}" value="{{clampMax .NoteBytes .NoteByteLimit}}" max="{{.NoteByteLimit}}" aria-label="私人筆記容量配額"></progress>
      </div>
    </div>
    <div class="rail-kpis">
      <a class="rail-kpi" href="/account/tokens">
        <span class="rail-kpi-lbl">{{icon "key"}}<span>有效 Token</span></span>
        <span class="rail-kpi-val">{{.ActiveTokens}} 個</span>
      </a>
      <a class="rail-kpi" href="/account/sessions">
        <span class="rail-kpi-lbl">{{icon "passkey"}}<span>Passkey</span></span>
        <span class="rail-kpi-val">{{.PasskeyCount}} 組</span>
      </a>
    </div>
    <p class="hint quota-note">呼叫配額每日 00:00（SGT）重置</p>
  </div>

  <nav class="rail-nav" aria-label="帳號管理選單">
    <div class="rail-group">
      <span class="rail-label">連線</span>
      <a class="rail-link{{if eq .Section "overview"}} is-active{{end}}" href="/account"{{if eq .Section "overview"}} aria-current="page"{{end}}>{{icon "terminal"}}<span>總覽</span></a>
      <a class="rail-link{{if eq .Section "tokens"}} is-active{{end}}" href="/account/tokens"{{if eq .Section "tokens"}} aria-current="page"{{end}}>{{icon "key"}}<span>API Token</span></a>
    </div>
    <div class="rail-group">
      <span class="rail-label">安全</span>
      <a class="rail-link{{if eq .Section "sessions"}} is-active{{end}}" href="/account/sessions"{{if eq .Section "sessions"}} aria-current="page"{{end}}>{{icon "passkey"}}<span>Passkey 與工作階段</span></a>
      <a class="rail-link{{if eq .Section "recovery"}} is-active{{end}}" href="/account/recovery"{{if eq .Section "recovery"}} aria-current="page"{{end}}>{{icon "shield"}}<span>恢復碼</span></a>
    </div>
    <div class="rail-group">
      <span class="rail-label">資料</span>
      <a class="rail-link{{if eq .Section "notes"}} is-active{{end}}" href="/account/notes"{{if eq .Section "notes"}} aria-current="page"{{end}}>{{icon "note"}}<span>我的筆記</span></a>
      <a class="rail-link{{if eq .Section "checkup"}} is-active{{end}}" href="/account/checkup"{{if eq .Section "checkup"}} aria-current="page"{{end}}>{{icon "heart"}}<span>健檢中心</span></a>
      <a class="rail-link{{if eq .Section "logs"}} is-active{{end}}" href="/account/logs"{{if eq .Section "logs"}} aria-current="page"{{end}}>{{icon "activity"}}<span>使用紀錄</span></a>
      <a class="rail-link" href="/account/export">{{icon "download"}}<span>匯出個人筆記 (JSON)</span></a>
    </div>
    <div class="rail-group">
      <span class="rail-label">管理</span>
      {{if .IsAdmin}}
        <a class="rail-link{{if eq .Section "admin-overview"}} is-active{{end}}" href="/admin/overview"{{if eq .Section "admin-overview"}} aria-current="page"{{end}}>{{icon "shieldCheck"}}<span>總覽</span></a>
        <a class="rail-link{{if eq .Section "admin-users"}} is-active{{end}}" href="/admin/users"{{if eq .Section "admin-users"}} aria-current="page"{{end}}>{{icon "user"}}<span>使用者</span></a>
        <a class="rail-link{{if eq .Section "admin-notes"}} is-active{{end}}" href="/admin/notes"{{if eq .Section "admin-notes"}} aria-current="page"{{end}}>{{icon "note"}}<span>共用筆記</span></a>
        <a class="rail-link{{if eq .Section "admin-audit"}} is-active{{end}}" href="/admin/audit"{{if eq .Section "admin-audit"}} aria-current="page"{{end}}>{{icon "activity"}}<span>稽核日誌</span></a>
      {{end}}
      <a class="rail-link is-danger{{if eq .Section "delete"}} is-active{{end}}" href="/account/delete"{{if eq .Section "delete"}} aria-current="page"{{end}}>{{icon "trash"}}<span>刪除帳號</span></a>
    </div>
  </nav>
  </div>
</aside>
<section class="work">`

const appShellEnd = `</section></div>`

const pageFoot = `</main></body></html>`

func mustPage(body string) *template.Template {
	return template.Must(template.New("page").Funcs(tmplFuncs).Parse(pageHead + body + pageFoot))
}

func mustAppPage(body string) *template.Template {
	return template.Must(template.New("page").Funcs(tmplFuncs).Parse(pageHead + appShellStart + body + appShellEnd + pageFoot))
}

var (
	tmplLogin = mustPage(`
<div class="auth-wrap">
  <div class="card">
    <div class="auth-hd">
      <div class="auth-icon">{{icon "logIn"}}</div>
      <div>
        <h1>登入 tos-ai</h1>
        <p class="card-sub">使用帳號密碼、Passkey 或 Discord 登入</p>
      </div>
    </div>
    <form method="post" action="/account/login">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <input type="hidden" id="login-next" name="next" value="{{.Next}}">
      <div class="field">
        <label class="lbl" for="login-user">使用者名稱或 email</label>
        <input class="ctrl" id="login-user" type="text" name="username" value="{{.Username}}" autocomplete="username" required>
      </div>
      <div class="field">
        <label class="lbl" for="login-pass">密碼</label>
        <input class="ctrl" id="login-pass" type="password" name="password" autocomplete="current-password" required>
      </div>
      <div class="field" style="margin-top:1.15rem">
        <button class="btn" type="submit" style="width:100%">{{icon "logIn"}}<span>登入</span></button>
      </div>
    </form>
    <div class="or-sep"><span>或無密碼登入</span></div>
    <button type="button" id="pk-login-btn" class="btn ghost" style="width:100%">{{icon "passkey"}}<span data-pk-label>使用 Passkey 登入</span></button>
    <p class="hint" style="margin-top:.45rem">尚未建立 Passkey？請先以密碼或 Discord 登入，於帳號中心「Passkey 無密碼登入」新增。</p>
    <div id="pk-login-msg" class="alert err" role="alert" style="margin-top:.75rem;margin-bottom:0" hidden><span class="alert-ic">{{icon "alertCircle"}}</span><span data-pk-text></span></div>
    {{if .Discord}}
      <a class="btn discord" href="/oauth/discord/start?purpose=login" style="width:100%;margin-top:.85rem">{{icon "discord"}}<span>以 Discord 登入</span></a>
      {{if .InviteOnly}}
      <p class="hint" style="margin-top:.45rem">本服務採邀請制；新使用者需先取得邀請碼才能建立帳號。</p>
      {{else}}
      <p class="hint" style="margin-top:.45rem">第一次使用？按一下即可完成登入，系統會自動建立帳號；已用 email 密碼註冊者，請先以密碼登入後再綁定 Discord。</p>
      {{end}}
    {{end}}
    <div class="auth-foot">
      <a href="/account/reset">以恢復碼重設密碼</a>
      <span>尚未有帳號？<a href="/account/register">建立帳號</a></span>
    </div>
  </div>
</div>`)

	tmplRegister = mustPage(`
<div class="auth-wrap">
  <div class="card">
    <div class="auth-hd">
      <div class="auth-icon">{{icon "userPlus"}}</div>
      <div>
        <h1>建立帳號</h1>
        <p class="card-sub">以 Discord 或帳號密碼建立帳號；完成後會顯示 8 組一次性恢復碼</p>
      </div>
    </div>
    {{if and .Discord (not .HideDiscordCta)}}
      {{if .InviteOnly}}
      <a id="discord-reg-link" class="btn discord" href="/oauth/discord/start?purpose=register&invite={{.Invite}}" style="width:100%">{{icon "discord"}}<span>使用 Discord 註冊</span></a>
      <p class="hint" style="margin-top:.55rem">以 Discord 建立帳號，不需另記密碼；請先在下方表單輸入邀請碼（按鈕會自動帶入）。之後可在帳號中心設定密碼或 Passkey。</p>
      {{else}}
      <a id="discord-reg-link" class="btn discord" href="/oauth/discord/start?purpose=login" style="width:100%">{{icon "discord"}}<span>以 Discord 登入（首次自動建立帳號）</span></a>
      <p class="hint" style="margin-top:.55rem">已有 Discord 帳號會直接登入；第一次使用會自動建立帳號，不需另記密碼。若你曾用 email 密碼註冊，請先以密碼登入後再綁定 Discord。之後可在帳號中心設定密碼或 Passkey。</p>
      {{end}}
      <details class="auth-more"{{if or .InviteOnly .HideDiscordCta}} open{{end}}>
        <summary>其他方式：使用帳號密碼註冊</summary>
    {{end}}
    <form method="post" action="/account/register">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      {{if .HideDiscordCta}}<input type="hidden" name="hide_discord" value="1">{{end}}
      {{if .InviteOnly}}
      <div class="field">
        <label class="lbl" for="reg-invite">邀請碼</label>
        <input class="ctrl mono" id="reg-invite" type="text" name="invite" value="{{.Invite}}" autocomplete="off" placeholder="例：7A9K2M..." required>
      </div>
      {{end}}
      <div class="field">
        <label class="lbl" for="reg-user">使用者名稱（最長 32 字元）</label>
        <input class="ctrl" id="reg-user" type="text" name="username" value="{{.Username}}" autocomplete="username" required>
      </div>
      <div class="field">
        <label class="lbl" for="reg-email">Email（僅作找回錨點，不寄驗證信）</label>
        <input class="ctrl" id="reg-email" type="email" name="email" autocomplete="email" required>
      </div>
      <div class="field">
        <label class="lbl" for="reg-pass">密碼（至少 10 字元）</label>
        <input class="ctrl" id="reg-pass" type="password" name="password" autocomplete="new-password" required>
      </div>
      <div class="field">
        <label class="lbl" for="reg-pass2">再次輸入密碼</label>
        <input class="ctrl" id="reg-pass2" type="password" name="password2" autocomplete="new-password" required>
      </div>
      <div class="field" style="margin-top:1.15rem">
        <button class="btn{{if .Discord}} ghost{{end}}" type="submit" style="width:100%">{{icon "userPlus"}}<span>{{if .Discord}}使用帳號密碼建立{{else}}建立帳號{{end}}</span></button>
      </div>
    </form>
    {{if and .Discord (not .HideDiscordCta)}}</details>{{end}}
    <div class="auth-foot">
      <span>已有帳號？<a href="/account/login">前往登入</a></span>
      {{if .InviteOnly}}<span class="mut">本服務採邀請制</span>{{end}}
    </div>
  </div>
</div>`)

	tmplAccount = mustAppPage(`
{{if not (and .ActiveTokens .PasskeyCount .OnboardMCP)}}
<div class="card onboard" id="onboarding">
  <div class="card-hd">
    <h2 class="card-title">{{icon "userPlus"}}<span>三步開始使用</span></h2>
    <button type="button" class="btn ghost sm" id="onboard-dismiss">隱藏</button>
  </div>
  <ol class="steps">
    <li class="{{if .ActiveTokens}}is-done{{end}}">
      <span class="step-ic">{{if .ActiveTokens}}{{icon "check"}}{{else}}1{{end}}</span>
      <div><strong>建立 API Token</strong>
        {{if .ActiveTokens}}<p class="small mut">已有 {{.ActiveTokens}} 組有效 Token。</p>{{else}}<p class="small mut">MCP 連線憑證；建立後只顯示一次，請貼進 client 設定。<a href="/account/tokens">前往建立 →</a></p>{{end}}
      </div>
    </li>
    <li class="{{if .PasskeyCount}}is-done{{end}}">
      <span class="step-ic">{{if .PasskeyCount}}{{icon "check"}}{{else}}2{{end}}</span>
      <div><strong>新增 Passkey（選用）</strong>
        {{if .PasskeyCount}}<p class="small mut">已綁定 {{.PasskeyCount}} 組 Passkey。</p>{{else}}<p class="small mut">用指紋／臉部／Windows Hello 免密碼登入。<a href="/account/sessions">前往設定 →</a></p>{{end}}
      </div>
    </li>
    <li class="{{if .OnboardMCP}}is-done{{end}}">
      <span class="step-ic">{{if .OnboardMCP}}{{icon "check"}}{{else}}3{{end}}</span>
      <div><strong>發出第一次 MCP 呼叫</strong>
        {{if .OnboardMCP}}<p class="small mut">已完成第一次 MCP 呼叫。</p>{{else}}<p class="small mut">把下方端點與 token 貼進 client，送出 initialize 即完成。</p>{{end}}
      </div>
    </li>
  </ol>
</div>
{{end}}

<div class="card" data-tabs>
  <div class="card-hd">
    <h1 class="card-title">{{icon "terminal"}}<span>MCP 連線端點與 Client 設定</span></h1>
    <span class="badge ok">服務中</span>
  </div>
  <p class="card-sub" style="margin-bottom:.85rem">支援 Streamable HTTP（stateless）；以 <span class="mono">Authorization: Bearer &lt;token&gt;</span> 驗證</p>
  {{if eq .ActiveTokens 0}}
  <div class="alert warn" role="status" style="margin-bottom:1rem">
    <span class="alert-ic">{{icon "alertTriangle"}}</span>
    <div>你還沒有有效 Token。請先到 <a href="/account/tokens" style="color:inherit;text-decoration:underline;text-underline-offset:3px">Token 管理</a> 建立一組，再套用下方設定。</div>
  </div>
  {{end}}

  <div class="endpoint-bar">
    <div>
      <div class="small mut">遠端端點（POST JSON-RPC）</div>
      <div class="endpoint-url">{{.BaseURL}}/mcp</div>
    </div>
    <button type="button" class="btn ghost sm copy-btn" data-copy="{{.BaseURL}}/mcp">
      <span class="cpy-i">{{icon "copy"}}</span><span class="chk-i">{{icon "check"}}</span>
      <span data-copy-label>複製端點</span>
    </button>
  </div>

  <div class="tabs" role="tablist" aria-label="MCP Client 設定範本">
    <button type="button" class="tab" role="tab" id="tab-claude" aria-controls="panel-claude" aria-selected="true">Claude Code</button>
    <button type="button" class="tab" role="tab" id="tab-codex" aria-controls="panel-codex" aria-selected="false">Codex CLI</button>
    <button type="button" class="tab" role="tab" id="tab-cursor" aria-controls="panel-cursor" aria-selected="false">Cursor</button>
    <button type="button" class="tab" role="tab" id="tab-agy" aria-controls="panel-agy" aria-selected="false">Antigravity</button>
    <button type="button" class="tab" role="tab" id="tab-omp" aria-controls="panel-omp" aria-selected="false">oh-my-pi</button>
  </div>

  <div id="panel-claude" role="tabpanel" aria-labelledby="tab-claude">
    <div class="code-head">
      <span class="small mut">終端機執行（將 token 換為你建立的明碼）</span>
      <button type="button" class="btn ghost sm copy-btn" data-copy-target="#cfg-claude"><span class="cpy-i">{{icon "copy"}}</span><span class="chk-i">{{icon "check"}}</span><span data-copy-label>複製指令</span></button>
    </div>
    <pre class="code" id="cfg-claude">claude mcp add --transport http tos-copilot {{.BaseURL}}/mcp -H "Authorization: Bearer YOUR_TOKEN"</pre>
  </div>

  <div id="panel-codex" role="tabpanel" aria-labelledby="tab-codex" hidden>
    <div class="code-head">
      <span class="small mut">寫入 ~/.codex/config.toml（設定環境變數 TOS_MCP_TOKEN）</span>
      <button type="button" class="btn ghost sm copy-btn" data-copy-target="#cfg-codex"><span class="cpy-i">{{icon "copy"}}</span><span class="chk-i">{{icon "check"}}</span><span data-copy-label>複製設定</span></button>
    </div>
    <pre class="code" id="cfg-codex">[mcp_servers.tos-copilot]
url = "{{.BaseURL}}/mcp"
bearer_token_env_var = "TOS_MCP_TOKEN"</pre>
  </div>

  <div id="panel-cursor" role="tabpanel" aria-labelledby="tab-cursor" hidden>
    <div class="code-head">
      <span class="small mut">寫入 .cursor/mcp.json</span>
      <button type="button" class="btn ghost sm copy-btn" data-copy-target="#cfg-cursor"><span class="cpy-i">{{icon "copy"}}</span><span class="chk-i">{{icon "check"}}</span><span data-copy-label>複製設定</span></button>
    </div>
    <pre class="code" id="cfg-cursor">{"mcpServers":{"tos-copilot":{"url":"{{.BaseURL}}/mcp","headers":{"Authorization":"Bearer ${env:TOS_MCP_TOKEN}"}}}}</pre>
  </div>

  <div id="panel-agy" role="tabpanel" aria-labelledby="tab-agy" hidden>
    <div class="code-head">
      <span class="small mut">Antigravity CLI 或 ~/.gemini/config/mcp_config.json</span>
      <button type="button" class="btn ghost sm copy-btn" data-copy-target="#cfg-agy"><span class="cpy-i">{{icon "copy"}}</span><span class="chk-i">{{icon "check"}}</span><span data-copy-label>複製指令</span></button>
    </div>
    <pre class="code" id="cfg-agy">agy mcp add --type http -H "Authorization: Bearer YOUR_TOKEN" tos-copilot {{.BaseURL}}/mcp</pre>
  </div>

  <div id="panel-omp" role="tabpanel" aria-labelledby="tab-omp" hidden>
    <div class="code-head">
      <span class="small mut">oh-my-pi（omp）支援環境變數插值；原生 Pi 不含 MCP client</span>
      <button type="button" class="btn ghost sm copy-btn" data-copy-target="#cfg-omp"><span class="cpy-i">{{icon "copy"}}</span><span class="chk-i">{{icon "check"}}</span><span data-copy-label>複製設定</span></button>
    </div>
    <pre class="code" id="cfg-omp">{"mcpServers":{"tos-copilot":{"type":"http","url":"{{.BaseURL}}/mcp","headers":{"Authorization":"Bearer ${TOS_MCP_TOKEN}"}}}}</pre>
  </div>

  <p class="hint" style="margin-top:.85rem">
    目前提供 {{if .IsAdmin}}24 個管理員工具{{else}}19 個查詢與記憶工具{{end}}；私人筆記與其他使用者完全隔離，共用知識層唯讀。攻略圖卡（卡面／敵技／關卡）可直接在對話或 MCP 生成；個人背包健檢可直接在遠端使用（profile／rank 需先在帳號中心綁定且僅限本人，popular 免綁定）。
  </p>
</div>

<div class="card-grid">
  <div class="card">
    <div class="card-hd">
      <h2 class="card-title">{{icon "key"}}<span>API Token</span></h2>
      <span class="badge tnum">{{.ActiveTokens}} 有效</span>
    </div>
    <p class="card-sub">每個帳號可建立多組具名 token，預設 90 天或設定 30/365 天與永久有效；遺失請直接撤銷重建。</p>
    <div class="row" style="margin-top:1rem">
      <a class="btn" href="/account/tokens">{{icon "key"}}<span>管理 / 建立 Token</span></a>
    </div>
  </div>

  <div class="card">
    <div class="card-hd">
      <h2 class="card-title">{{icon "discord"}}<span>Discord 帳號連結</span></h2>
      {{if .DiscordLinked}}<span class="badge ok">已綁定</span>{{else}}<span class="badge">未綁定</span>{{end}}
    </div>
    {{if .DiscordLinked}}
      <p class="card-sub">已綁定 Discord 帳號（ID <span class="mono">{{.User.DiscordID}}</span>），可直接由 Discord 快速登入。</p>
      <div class="row" style="margin-top:1rem">
        {{if .HasPassword}}
          <form method="post" action="/account/discord/unlink" style="margin:0">
            <input type="hidden" name="csrf" value="{{.CSRF}}">
            <button class="btn ghost" type="submit">解除綁定 Discord</button>
          </form>
        {{else}}
          <span class="hint">請先於下方設定密碼後，方可解除 Discord 綁定。</span>
        {{end}}
      </div>
    {{else if .Discord}}
      <p class="card-sub">綁定 Discord 後可免輸入密碼快速登入此帳號。</p>
      <div class="row" style="margin-top:1rem">
        <a class="btn discord" href="/oauth/discord/start?purpose=bind">{{icon "discord"}}<span>綁定 Discord</span></a>
      </div>
    {{else}}
      <p class="card-sub">管理員尚未啟用 Discord OAuth 憑證；目前可使用帳號密碼與恢復碼登入。</p>
    {{end}}
  </div>
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "lock"}}<span>{{if .HasPassword}}變更密碼{{else}}設定備援密碼{{end}}</span></h2>
    {{if .HasPassword}}<span class="badge ok">已設密碼</span>{{else}}<span class="badge warn">未設密碼</span>{{end}}
  </div>
  <p class="card-sub">{{if .HasPassword}}修改網頁登入密碼；不會影響現有有效 API token。{{else}}你的帳號由 Discord 建立，設定密碼後可用帳密登入或解除 Discord 綁定。{{end}}</p>
  <form method="post" action="/account/password" style="margin-top:.85rem">
    <input type="hidden" name="csrf" value="{{.CSRF}}">
    {{if .HasPassword}}
      <div class="field">
        <label class="lbl" for="pw-cur">目前密碼</label>
        <input class="ctrl" id="pw-cur" type="password" name="current_password" autocomplete="current-password" required>
      </div>
    {{end}}
    <div class="card-grid" style="margin-top:.85rem">
      <div class="field" style="margin-top:0">
        <label class="lbl" for="pw-new">新密碼（至少 10 字元）</label>
        <input class="ctrl" id="pw-new" type="password" name="password" autocomplete="new-password" required>
      </div>
      <div class="field" style="margin-top:0">
        <label class="lbl" for="pw-new2">再次輸入新密碼</label>
        <input class="ctrl" id="pw-new2" type="password" name="password2" autocomplete="new-password" required>
      </div>
    </div>
    <div class="row" style="margin-top:1rem">
      <button class="btn ghost" type="submit">{{icon "lock"}}<span>{{if .HasPassword}}更新密碼{{else}}儲存密碼{{end}}</span></button>
      <a class="btn ghost" href="/account/recovery">{{icon "shield"}}<span>管理恢復碼</span></a>
    </div>
  </form>
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "download"}}<span>資料主權與匯出</span></h2>
  </div>
  <p class="card-sub">可隨時匯出帳號資料、token 清單（不含明碼）與全部私人筆記 JSON；刪除帳號會立即永久移除全部資料。</p>
  <div class="row" style="margin-top:1rem">
    <a class="btn ghost" href="/account/export">{{icon "download"}}<span>下載 JSON 匯出檔</span></a>
    <a class="btn danger" href="/account/delete">{{icon "trash"}}<span>刪除帳號</span></a>
  </div>
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "database"}}<span>服務狀態</span></h2>
    <span class="badge ok">正常運作</span>
  </div>
    <div class="stat-grid">
      <div class="stat-cell"><span class="stat-k">版本</span><strong class="stat-v mono">{{.SvcVersion}}</strong></div>
      <div class="stat-cell"><span class="stat-k">卡片</span><strong class="stat-v tnum">{{fmtInt .SvcCards}}</strong></div>
      <div class="stat-cell"><span class="stat-k">技能</span><strong class="stat-v tnum">{{fmtInt .SvcSkills}}</strong></div>
      <div class="stat-cell"><span class="stat-k">關卡</span><strong class="stat-v tnum">{{fmtInt .SvcStages}}</strong></div>
      <div class="stat-cell"><span class="stat-k">波次</span><strong class="stat-v tnum">{{fmtInt .SvcWaves}}</strong></div>
      <div class="stat-cell"><span class="stat-k">資料庫</span><strong class="stat-v tnum">{{.SvcDBSize}}</strong></div>
    </div>
</div>`)

	tmplCheckup = mustAppPage(`
<div class="pills subnav" role="navigation" aria-label="健檢中心分頁">
  <a class="pill is-active" href="/account/checkup">綁定與背包</a>
  <a class="pill" href="/account/checkup/analysis">組隊分析</a>
</div>

<div class="card" id="checkup-bind">
  <div class="card-hd">
    <h1 class="card-title">{{icon "heart"}}<span>健檢中心綁定</span></h1>
    {{if .CheckupBound}}<span class="badge {{if eq .CheckupState "ok"}}ok{{else}}warn{{end}}">{{if eq .CheckupState "ok"}}已綁定{{else}}驗證已失效{{end}}</span>{{else}}<span class="badge">未綁定</span>{{end}}
  </div>
  <p class="card-sub">綁定後，Agent 可透過 MCP 查看你的背包並做個人化組隊建議（<span class="mono">tos_checkup_profile</span>／<span class="mono">tos_checkup_rank</span>）。重新輸入即更換綁定。</p>
  {{if .CheckupBound}}
    <div class="stat-chips">
      <span class="chip">UID <strong class="mono">{{.CheckupUID}}</strong></span>
      <span class="chip">最後同步 <strong class="mono">{{if .CheckupLastSync}}{{.CheckupLastSync}}{{else}}尚未{{end}}</strong></span>
      <span class="chip">綁定於 <strong class="mono">{{.CheckupBoundAt}}</strong></span>
    </div>
    {{if .CheckupLastError}}<p class="hint" style="color:var(--warn-text)">{{.CheckupLastError}}——請重新輸入活動驗證碼。</p>{{end}}
    <div class="row" style="margin-top:.9rem">
      <form method="post" action="/account/checkup">
        <input type="hidden" name="csrf" value="{{.CSRF}}">
        <input type="hidden" name="action" value="sync">
        <button class="btn ghost sm" type="submit">立即更新</button>
      </form>
      <form method="post" action="/account/checkup" data-confirm="解除綁定後伺服器會刪除加密 token；若沒有其他帳號綁定同一 UID，背包快照也會一併刪除。">
        <input type="hidden" name="csrf" value="{{.CSRF}}">
        <input type="hidden" name="action" value="unbind">
        <button class="btn danger sm" type="submit">解除綁定</button>
      </form>
    </div>
    <details class="auth-more" id="checkup-rebind">
      <summary>重新綁定（修改 UID／更新驗證碼）</summary>
      <form method="post" action="/account/checkup">
        <input type="hidden" name="csrf" value="{{.CSRF}}">
        <input type="hidden" name="action" value="bind">
        <div class="form-row even">
          <div class="field" style="margin-top:0">
            <label class="lbl" for="ck-uid2">遊戲 UID</label>
            <input class="ctrl mono" id="ck-uid2" type="text" inputmode="numeric" name="uid" value="{{.CheckupUID}}" autocomplete="off" required>
          </div>
          <div class="field" style="margin-top:0">
            <label class="lbl" for="ck-auth2">新的活動驗證碼</label>
            <input class="ctrl mono" id="ck-auth2" type="text" name="auth" placeholder="貼上活動驗證碼" autocomplete="off" spellcheck="false" required>
          </div>
        </div>
        <div class="row" style="margin-top:.9rem">
          <button class="btn" type="submit">更新綁定</button>
        </div>
        <p class="hint">驗證碼用過即丟、不落地、不寫入日誌。</p>
      </form>
    </details>
  {{else}}
    <form method="post" action="/account/checkup" style="margin-top:.9rem">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <input type="hidden" name="action" value="bind">
      <div class="form-row even">
        <div class="field" style="margin-top:0">
          <label class="lbl" for="ck-uid">遊戲 UID</label>
          <input class="ctrl mono" id="ck-uid" type="text" inputmode="numeric" name="uid" placeholder="例：123456789" autocomplete="off" required>
        </div>
        <div class="field" style="margin-top:0">
          <label class="lbl" for="ck-auth">活動驗證碼（遊戲內取得）</label>
          <input class="ctrl mono" id="ck-auth" type="text" name="auth" placeholder="貼上活動驗證碼" autocomplete="off" spellcheck="false" required>
        </div>
      </div>
      <div class="row" style="margin-top:.9rem">
        <button class="btn" type="submit">{{icon "heart"}}<span>綁定健檢中心</span></button>
      </div>
      <p class="hint">驗證碼只用於換取登入 token，用過即丟、不落地、不寫入日誌；token 以 AES-256-GCM 加密保存。</p>
    </form>
  {{end}}
</div>

{{if .CheckupBound}}
<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "database"}}<span>背包摘要</span></h2>
    <span class="badge tnum">{{if .CheckupCopyCount}}{{.CheckupCopyCount}} 張 · {{end}}{{.CheckupCardCount}} 種</span>
  </div>
  {{if .CheckupCardCount}}
    <div class="stat-chips">
      <span class="chip">暱稱 <strong>{{if .CheckupNickname}}{{.CheckupNickname}}{{else}}—{{end}}</strong></span>
      <span class="chip">持有卡片 <strong class="tnum">{{.CheckupCardCount}}</strong> 種{{if .CheckupCopyCount}}（<strong class="tnum">{{.CheckupCopyCount}}</strong> 份）{{end}}</span>
      <span class="chip">滿等 <strong class="tnum">{{.CheckupLevelMax}}</strong></span>
      <span class="chip">官方更新 <strong class="mono">{{if .CheckupCardsUpdated}}{{.CheckupCardsUpdated}}{{else}}—{{end}}</strong></span>
    </div>
    <p class="hint">完整卡片清單請在 MCP 對話中使用 <span class="mono">tos_checkup_profile</span>；組隊建議使用 <span class="mono">tos_checkup_rank</span>。快照超過 12 小時會在開頁時自動嘗試更新。</p>
  {{else}}
    <div class="empty-box">{{icon "heart"}}<span>尚未匯入背包快照；按「立即更新」或重新輸入活動驗證碼。</span></div>
  {{end}}
</div>
{{end}}`)

	tmplAnalysis = mustAppPage(`
<div class="pills subnav" role="navigation" aria-label="健檢中心分頁">
  <a class="pill" href="/account/checkup">綁定與背包</a>
  <a class="pill is-active" href="/account/checkup/analysis">組隊分析</a>
</div>

<div class="card">
  <div class="card-hd">
    <h1 class="card-title">{{icon "heart"}}<span>組隊分析</span></h1>
    {{if .Analysis.Bound}}<span class="badge ok">已綁定背包</span>{{else}}<span class="badge warn">未綁定</span>{{end}}
  </div>
  <p class="card-sub">輸入關卡名稱或編號，整理逐波敵人與敵技、解盾對策、你的背包可出隊伍與巴哈攻略劇本，並產生可複製的提示詞（不會呼叫 LLM）。</p>
  <form class="note-search" method="get" action="/account/checkup/analysis">
    <input class="ctrl" type="text" name="stage" value="{{.Analysis.StageArg}}" placeholder="例：誓言的重量 地獄級，或關卡編號" aria-label="關卡名稱或編號" required>
    <button class="btn sm" type="submit">分析</button>
  </form>
  {{if not .Analysis.Bound}}
    <div class="alert warn" role="status" style="margin-top:.9rem">
      <span class="alert-ic">{{icon "alertTriangle"}}</span>
      <div>尚未綁定健檢中心，個人化區塊會顯示提示；<a href="/account/checkup" style="color:inherit;text-decoration:underline;text-underline-offset:3px">前往綁定</a>後可看「我的背包」分析。關卡需求與巴哈劇本免綁定。</div>
    </div>
  {{end}}
  {{with .Analysis.Stage}}
    <h2 class="card-title" style="margin-top:1.1rem">{{icon "terminal"}}<span>{{.Name}}</span></h2>
    <div class="stat-chips">
      {{if .Category}}<span class="chip">分類 <strong>{{.Category}}</strong></span>{{end}}
      {{if .Limit}}<span class="chip">入場限制 <strong>{{.Limit}}</strong></span>{{end}}
      <span class="chip">波次 <strong class="tnum">{{len .Waves}}</strong></span>
    </div>
    <div class="table-wrap" style="margin-top:.9rem">
      <table class="tbl">
        <thead><tr><th>回合</th><th>敵人</th><th>屬性</th><th>HP</th><th>CD</th><th>敵技</th></tr></thead>
        <tbody>
          {{range .Waves}}
            <tr>
              <td class="mono tnum">{{.Round}}</td>
              <td>{{.Enemy}}</td>
              <td class="small mut">{{.Attr}}</td>
              <td class="mono tnum mut">{{.HP}}</td>
              <td class="mono tnum mut">{{.CD}}</td>
              <td class="small">{{range $i, $s := .Skills}}{{if $i}}、{{end}}{{$s}}{{end}}</td>
            </tr>
          {{end}}
        </tbody>
      </table>
    </div>
  {{end}}
</div>

{{if .Analysis.Stage}}
  {{if .Analysis.Counters}}
  <div class="card">
    <div class="card-hd"><h2 class="card-title">{{icon "shieldCheck"}}<span>解盾對策</span></h2></div>
    <div class="note-list">
      {{range .Analysis.Counters}}
        <div class="note-item">
          <div class="note-hd"><span class="badge warn">{{.Skill}}</span></div>
          <p class="note-text">{{range $i, $t := .Tags}}{{if $i}}、{{end}}{{$t}}{{end}}{{if .Examples}}<span class="small mut">（例：{{range $i, $e := .Examples}}{{if $i}}、{{end}}{{$e}}{{end}}）</span>{{end}}</p>
        </div>
      {{end}}
    </div>
  </div>
  {{end}}

  <div class="card">
    <div class="card-hd">
      <h2 class="card-title">{{icon "database"}}<span>我的背包可出隊伍</span></h2>
      {{if .Analysis.Bound}}<span class="badge tnum">{{if .Analysis.CopyCount}}{{.Analysis.CopyCount}} 張 · {{end}}{{.Analysis.CardCount}} 種 · 滿等 {{.Analysis.LevelMax}}</span>{{end}}
    </div>
    {{if not .Analysis.Bound}}
      <div class="empty-box">{{icon "heart"}}<span>尚未綁定健檢中心。<a href="/account/checkup" style="color:var(--acc-text)">先綁定</a>後，這裡會列出你的背包可直接組出的極限通關隊伍與缺卡最少的候選。</span></div>
    {{else if or .Analysis.Buildable .Analysis.Lacking}}
      {{if .Analysis.Buildable}}
        <h3 class="small mut" style="margin:.4rem 0 .3rem">可直接組出（依完整隊伍數排序）</h3>
        <div class="table-wrap"><table class="tbl"><thead><tr><th>隊長</th><th>完整隊數 / 總隊數</th></tr></thead><tbody>
          {{range .Analysis.Buildable}}<tr><td>{{.Name}}</td><td class="mono tnum">{{.Full}} / {{.Total}}</td></tr>{{end}}
        </tbody></table></div>
      {{end}}
      {{if .Analysis.Lacking}}
        <h3 class="small mut" style="margin:1rem 0 .3rem">缺卡較少的候選</h3>
        <div class="table-wrap"><table class="tbl"><thead><tr><th>隊長</th><th>缺卡</th></tr></thead><tbody>
          {{range .Analysis.Lacking}}<tr><td>{{.Name}}</td><td class="small">{{range $i, $m := .Missing}}{{if $i}}、{{end}}{{$m}}{{end}}</td></tr>{{end}}
        </tbody></table></div>
      {{end}}
    {{else}}
      <div class="empty-box">{{icon "database"}}<span>此關卡尚無極限通關彙整資料，或背包快照尚未更新；可按上方「綁定與背包」頁的「立即更新」。</span></div>
    {{end}}
    {{if .Analysis.Popular}}
      <p class="hint" style="margin-top:.8rem">全體熱門隊長（名次）：{{range $i, $p := .Analysis.Popular}}{{if $i}} · {{end}}{{$p}}{{end}}</p>
    {{end}}
  </div>

  <div class="card">
    <div class="card-hd">
      <h2 class="card-title">{{icon "note"}}<span>巴哈攻略劇本</span></h2>
      <span class="badge tnum">GP 最高 {{len .Analysis.Forums}} 篇</span>
    </div>
    {{if .Analysis.Forums}}
      <div class="note-list">
        {{range .Analysis.Forums}}
          <div class="note-item">
            <div class="note-hd">
              <a href="{{.URL}}" rel="noopener noreferrer nofollow" target="_blank" style="color:var(--acc-text);font-weight:600">{{.Title}}</a>
              <span class="note-meta small mut">GP {{.GP}} · 回覆 {{.Replies}}</span>
            </div>
            <p class="note-text clamp3">{{.Snippet}}</p>
          </div>
        {{end}}
      </div>
    {{else}}
      <div class="empty-box">{{icon "note"}}<span>本機語料尚無此關卡的巴哈文章（語料由排程更新，不即時爬取）。</span></div>
    {{end}}
  </div>

  <div class="card">
    <div class="card-hd">
      <h2 class="card-title">{{icon "copy"}}<span>複製提示詞</span></h2>
      <button type="button" class="btn ghost sm copy-btn" data-copy-target="#team-prompt">
        <span class="cpy-i">{{icon "copy"}}</span><span class="chk-i">{{icon "check"}}</span>
        <span data-copy-label>複製提示詞</span>
      </button>
    </div>
    <p class="card-sub">貼到 Claude／Codex／chat.tos-ai.app，讓 Agent 依你的背包與攻略劇本建議隊伍。</p>
    <pre class="code" id="team-prompt" style="white-space:pre-wrap;max-height:22rem;overflow:auto">{{.Analysis.Prompt}}</pre>
  </div>
{{end}}`)

	tmplTokens = mustAppPage(`
<div class="card">
  <div class="card-hd">
    <div>
      <h1 class="card-title">{{icon "key"}}<span>建立 API Token</span></h1>
      <p class="card-sub">建立後僅顯示一次明碼，請立即貼入 MCP client 設定</p>
    </div>
  </div>
  <form method="post" action="/account/tokens">
    <input type="hidden" name="csrf" value="{{.CSRF}}">
    <input type="hidden" name="action" value="create">
    <div class="form-row">
      <div class="field" style="margin-top:0">
        <label class="lbl" for="tok-name">Token 名稱（辨識用途）</label>
        <input class="ctrl" id="tok-name" type="text" name="name" placeholder="例如：Claude Code 筆電" required>
      </div>
      <div class="field" style="margin-top:0">
        <label class="lbl" for="tok-ttl">有效期限</label>
        <select class="ctrl" id="tok-ttl" name="ttl">
          <option value="90d" selected>90 天（預設）</option>
          <option value="30d">30 天</option>
          <option value="365d">365 天</option>
          <option value="never">永久有效</option>
        </select>
      </div>
    </div>
    <div class="row" style="margin-top:1rem">
      <button class="btn" type="submit">{{icon "key"}}<span>產生 Token</span></button>
    </div>
  </form>
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "terminal"}}<span>現有 Token 清單</span></h2>
    <span class="badge tnum">有效 {{.ActiveTokens}} / 共 {{.TokenCount}}</span>
  </div>
  {{if .Tokens}}
    <div class="table-wrap">
      <table class="tbl">
        <thead>
          <tr><th>名稱</th><th>前綴</th><th>建立</th><th>到期</th><th>最後使用</th><th>狀態</th><th></th></tr>
        </thead>
        <tbody>
          {{range .Tokens}}
            <tr>
              <td><strong>{{.Name}}</strong></td>
              <td class="mono">{{.Prefix}}…</td>
              <td class="mono tnum mut" style="font-size:.76rem">{{.CreatedAt}}</td>
              <td class="mono tnum mut" style="font-size:.76rem">{{.ExpiresAt}}</td>
              <td class="mono tnum mut" style="font-size:.76rem">{{if .LastUsedAt}}{{.LastUsedAt}}{{else}}—{{end}}</td>
              <td><span class="badge {{.StateClass}}">{{.Status}}</span></td>
              <td style="text-align:right">
                {{if .Active}}
                  <div class="tok-actions">
                    <form method="post" action="/account/tokens">
                      <input type="hidden" name="csrf" value="{{$.CSRF}}">
                      <input type="hidden" name="action" value="rename">
                      <input type="hidden" name="id" value="{{.ID}}">
                      <input class="ctrl tok-rename" type="text" name="name" value="{{.Name}}" maxlength="40" aria-label="重新命名 {{.Name}}">
                      <button class="btn ghost sm" type="submit">改名</button>
                    </form>
                    <form method="post" action="/account/tokens">
                      <input type="hidden" name="csrf" value="{{$.CSRF}}">
                      <input type="hidden" name="action" value="revoke">
                      <input type="hidden" name="id" value="{{.ID}}">
                      <button class="btn danger sm" type="submit">撤銷</button>
                    </form>
                  </div>
                {{else}}
                  <span class="mut small">—</span>
                {{end}}
              </td>
            </tr>
          {{end}}
        </tbody>
      </table>
    </div>
  {{else}}
    <p class="card-sub">尚未建立任何 API token。請在上方表單輸入名稱後建立第一組憑證。</p>
  {{end}}
</div>`)

	tmplTokenCreated = mustAppPage(`
<div class="alert warn" role="status">
  <span class="alert-ic">{{icon "alertTriangle"}}</span>
  <div><strong>請立即複製保存以下 Token</strong>：離開此頁後伺服器只保留雜湊，明碼不會再次顯示。</div>
</div>

<div class="card">
  <div class="card-hd">
    <div>
      <h1 class="card-title">{{icon "key"}}<span>Token 已建立：{{.TokenName}}</span></h1>
      <p class="card-sub">設定於 MCP client 的 <span class="mono">Authorization: Bearer</span> 標頭</p>
    </div>
    <button type="button" class="btn sm copy-btn" data-copy-target="#raw-token">
      <span class="cpy-i">{{icon "copy"}}</span><span class="chk-i">{{icon "check"}}</span>
      <span data-copy-label>複製 Token</span>
    </button>
  </div>
  <pre class="code" id="raw-token">{{.Token}}</pre>

  <hr class="divider">

  <div class="code-wrap">
    <div class="code-head">
      <span class="small mut">Claude Code 快速加入指令</span>
      <button type="button" class="btn ghost sm copy-btn" data-copy-target="#cmd-claude-new"><span class="cpy-i">{{icon "copy"}}</span><span class="chk-i">{{icon "check"}}</span><span data-copy-label>複製指令</span></button>
    </div>
    <pre class="code" id="cmd-claude-new">claude mcp add --transport http tos-copilot {{.BaseURL}}/mcp -H "Authorization: Bearer {{.Token}}"</pre>
  </div>

  <div class="code-wrap">
    <div class="code-head">
      <span class="small mut">Antigravity (agy) 快速加入指令</span>
      <button type="button" class="btn ghost sm copy-btn" data-copy-target="#cmd-agy-new"><span class="cpy-i">{{icon "copy"}}</span><span class="chk-i">{{icon "check"}}</span><span data-copy-label>複製指令</span></button>
    </div>
    <pre class="code" id="cmd-agy-new">agy mcp add --type http -H "Authorization: Bearer {{.Token}}" tos-copilot {{.BaseURL}}/mcp</pre>
  </div>

  <div class="row" style="margin-top:1.1rem">
    <a class="btn" href="/account/tokens">回到 Token 列表</a>
    <a class="btn ghost" href="/account">帳號總覽</a>
  </div>
</div>`)

	tmplCodes = mustAppPage(`
<div class="alert warn" role="status">
  <span class="alert-ic">{{icon "alertTriangle"}}</span>
  <div><strong>請立即保存這 {{len .Codes}} 組恢復碼</strong>：每組僅可使用一次；舊恢復碼已全數作廢，離開或重新整理後不再顯示。若遺失，登入後可到「帳號中心 → 恢復碼與安全」重新產生。</div>
</div>

<div class="card">
  <div class="card-hd">
    <div>
      <h1 class="card-title">{{icon "shieldCheck"}}<span>帳號恢復碼</span></h1>
      <p class="card-sub">忘記密碼時可於 /account/reset 搭配使用者名稱或 email 重設密碼</p>
    </div>
    <div class="row" style="gap:.5rem">
      <button type="button" class="btn ghost sm copy-btn" data-copy-target="#recovery-codes-raw">
        <span class="cpy-i">{{icon "copy"}}</span><span class="chk-i">{{icon "check"}}</span>
        <span data-copy-label>複製全部</span>
      </button>
      <button type="button" class="btn ghost sm" id="codes-download">{{icon "download"}}<span>下載 .txt</span></button>
    </div>
  </div>
  <pre class="sr-only-pre" id="recovery-codes-raw">{{range .Codes}}{{.}}
{{end}}</pre>
  <div class="codes-grid">
    {{range .Codes}}<div class="code-cell">{{.}}</div>{{end}}
  </div>
  <div class="row" style="margin-top:1rem">
    <a class="btn" href="/account">我已保存，回到帳號總覽</a>
  </div>
</div>`)

	tmplRecovery = mustAppPage(`
<div class="card">
  <div class="card-hd">
    <div>
      <h1 class="card-title">{{icon "shield"}}<span>恢復碼管理</span></h1>
      <p class="card-sub">忘記密碼時，恢復碼是唯一自助找回帳號的管道</p>
    </div>
  </div>
  <p class="small mut">點擊下方按鈕會產生全新的 8 組 12 字元恢復碼（Crockford Base32），並立即作廢過去尚未使用的舊碼。</p>
  <p class="small mut">{{if .RecoveryRemaining}}目前剩餘 <strong class="tnum">{{.RecoveryRemaining}}</strong> 組未使用的恢復碼。{{else}}<span style="color:var(--warn-text)">目前沒有可用的恢復碼——建議立即重新產生。</span>{{end}}</p>
  <form method="post" action="/account/recovery" style="margin-top:1rem">
    <input type="hidden" name="csrf" value="{{.CSRF}}">
    <div class="row">
      <button class="btn" type="submit">{{icon "shieldCheck"}}<span>重新產生 8 組恢復碼</span></button>
      <a class="btn ghost" href="/account">返回總覽</a>
    </div>
  </form>
</div>`)

	tmplSessions = mustAppPage(`
<div class="card">
  <div class="card-hd">
    <h1 class="card-title">{{icon "passkey"}}<span>Passkey 與工作階段</span></h1>
    <span class="badge tnum">{{.PasskeyCount}} 組 Passkey · {{len .Sessions}} 個工作階段</span>
  </div>
  <p class="card-sub">管理無密碼登入憑證與目前有效的網頁登入；修改或重設密碼時會自動撤銷全部工作階段。</p>
  <div class="row" style="margin-top:.75rem">
    <a class="btn ghost sm" href="/account/recovery">{{icon "shield"}}<span>管理恢復碼（剩 {{.RecoveryRemaining}} 組）</span></a>
  </div>
</div>

<div class="card" id="passkeys">
  <div class="card-hd">
    <h2 class="card-title">{{icon "passkey"}}<span>Passkey 無密碼登入</span></h2>
    <span class="badge tnum">{{.PasskeyCount}} 組已綁定</span>
  </div>
  <p class="card-sub">綁定裝置生物辨識（Touch ID / Face ID / Windows Hello）或安全金鑰，免密碼一鍵登入。</p>
  <div id="pk-reg-msg" class="alert err" role="alert" hidden><span class="alert-ic">{{icon "alertCircle"}}</span><span data-pk-text></span></div>
  <form id="pk-reg-form">
    <div class="form-row">
      <div class="field" style="margin-top:0">
        <label class="lbl" for="pk-reg-name">裝置名稱（選填，方便辨識）</label>
        <input class="ctrl" id="pk-reg-name" type="text" maxlength="64" placeholder="例：MacBook Touch ID / 桌機 Hello / YubiKey">
      </div>
      <button id="pk-reg-btn" class="btn" type="submit">{{icon "plus"}}<span data-pk-label>新增 Passkey</span></button>
    </div>
  </form>
  {{if .Passkeys}}
    <div class="table-wrap" style="margin-top:.9rem">
      <table class="tbl">
        <thead>
          <tr><th>名稱</th><th>類型</th><th>建立</th><th>最後使用</th><th></th></tr>
        </thead>
        <tbody>
          {{range .Passkeys}}
            <tr>
              <td><strong>{{.Name}}</strong></td>
              <td class="small mut">{{.TransportLabel}}</td>
              <td class="mono tnum mut">{{.CreatedAt}}</td>
              <td class="mono tnum mut">{{.LastUsedAt}}</td>
              <td style="text-align:right">
                <form method="post" action="/account/passkey/delete" style="margin:0">
                  <input type="hidden" name="csrf" value="{{$.CSRF}}">
                  <input type="hidden" name="passkey_id" value="{{.ID}}">
                  <button class="btn danger sm" type="submit">移除</button>
                </form>
              </td>
            </tr>
          {{end}}
        </tbody>
      </table>
    </div>
  {{else}}
    <div class="empty-box">
      {{icon "passkey"}}
      <span>尚未綁定任何 Passkey；在上方輸入裝置名稱並點選「新增 Passkey」即可完成設定。</span>
    </div>
  {{end}}
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "shield"}}<span>作用中登入工作階段</span></h2>
    <span class="badge tnum">{{len .Sessions}} 個</span>
  </div>
  <p class="card-sub">最近活動每 5 分鐘最多更新一次；撤銷後該裝置下一個請求就會被導回登入頁。</p>
  {{if .Sessions}}
    <div class="table-wrap">
      <table class="tbl">
        <thead>
          <tr><th>裝置</th><th>來源 IP</th><th>建立</th><th>最後活動</th><th>到期</th><th>操作</th></tr>
        </thead>
        <tbody>
          {{range .Sessions}}
            <tr>
              <td>
                <strong>{{.Device}}</strong>{{if .Current}} <span class="badge ok">目前裝置</span>{{end}}
                <div class="small mut ua-sub" title="{{.UserAgent}}">{{if .UserAgent}}{{.UserAgent}}{{else}}—{{end}}</div>
              </td>
              <td class="mono" style="font-size:.77rem">{{if .IP}}{{.IP}}{{else}}—{{end}}</td>
              <td class="mono tnum mut" style="font-size:.75rem">{{.CreatedAt}}</td>
              <td class="mono tnum mut" style="font-size:.75rem">{{.LastSeen}}</td>
              <td class="mono tnum mut" style="font-size:.75rem">{{.ExpiresAt}}</td>
              <td style="text-align:right">
                {{if .Current}}<span class="mut small">目前</span>
                {{else}}
                  <form method="post" action="/account/sessions/revoke" style="margin:0">
                    <input type="hidden" name="csrf" value="{{$.CSRF}}">
                    <input type="hidden" name="id" value="{{.ID}}">
                    <button class="btn ghost sm" type="submit">撤銷</button>
                  </form>
                {{end}}
              </td>
            </tr>
          {{end}}
        </tbody>
      </table>
    </div>
    {{if gt (len .Sessions) 1}}
      <div class="row" style="margin-top:.9rem">
        <form method="post" action="/account/sessions/revoke">
          <input type="hidden" name="csrf" value="{{.CSRF}}">
          <input type="hidden" name="mode" value="others">
          <button class="btn ghost sm" type="submit">{{icon "logOut"}}<span>登出其他所有裝置</span></button>
        </form>
      </div>
    {{end}}
  {{else}}
    <div class="empty-box">{{icon "shield"}}<span>目前查無作用中工作階段。</span></div>
  {{end}}
</div>
`)

	tmplLogs = mustAppPage(`
<div class="card">
  <div class="card-hd">
    <h1 class="card-title">{{icon "activity"}}<span>近 30 日 MCP 呼叫量</span></h1>
    <span class="badge tnum">今日 {{fmtInt .TodayCalls}} / {{fmtInt .DailyLimit}}</span>
  </div>
  <p class="card-sub">以 UTC+8 日界統計你的 API token 每日總呼叫數（含錯誤與限流檢查後之請求）。</p>
  <div class="stat-chips">
    <span class="chip">總呼叫 <strong class="tnum">{{fmtInt .MCPTotal}}</strong></span>
    <span class="chip">成功率 <strong class="tnum">{{.MCPSuccessPct}}%</strong></span>
    <span class="chip">平均延遲 <strong class="tnum">{{fmtInt .MCPAvgMS}} ms</strong></span>
  </div>
  {{if .Daily}}
    <div class="quota-list" style="margin-top:.9rem">
      {{range .Daily}}
        <div class="quota-row">
          <div class="quota-hd">
            <span class="mono tnum">{{.Day}}</span>
            <span class="mono tnum small">{{fmtInt .Calls}} / {{fmtInt $.DailyLimit}}</span>
          </div>
          <progress class="meter" value="{{clampMax .Calls $.DailyLimit}}" max="{{$.DailyLimit}}" aria-label="{{.Day}} MCP 呼叫量"></progress>
        </div>
      {{end}}
    </div>
  {{else}}
    <div class="empty-box">{{icon "activity"}}<span>尚無 MCP 呼叫紀錄；連線至 MCP 端點後會於此顯示每日用量。</span></div>
  {{end}}
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "terminal"}}<span>近 30 天工具使用排行 Top 5</span></h2>
    <span class="badge tnum">Top {{len .TopTools}}</span>
  </div>
  <p class="card-sub">依 MCP 工具呼叫次數排序（含失敗的呼叫）；可看出 Agent 最常使用哪些工具。</p>
  {{if .TopTools}}
    <div class="rank-list">
      {{range .TopTools}}
        <div class="rank-row">
          <span class="rank-name mono">{{.Action}}</span>
          <span class="rank-bar" aria-hidden="true"><span class="rank-fill" style="width:{{.Pct}}%"></span></span>
          <span class="rank-count mono tnum">{{fmtInt .Count}}</span>
        </div>
      {{end}}
    </div>
  {{else}}
    <div class="empty-box">{{icon "terminal"}}<span>近 14 天還沒有工具呼叫紀錄。</span></div>
  {{end}}
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "terminal"}}<span>操作與呼叫日誌</span></h2>
    <span class="badge tnum">顯示最新 {{len .Logs}} 筆</span>
  </div>
  <p class="card-sub">記錄帳號登入、Passkey、Token 變更、Discord 綁定與 MCP 工具呼叫來源 IP（保留近 30 天）。</p>
  <div class="pills" role="navigation" aria-label="篩選紀錄類型">
    <a class="pill{{if eq .LogKind "all"}} is-active{{end}}" href="/account/logs">全部</a>
    <a class="pill{{if eq .LogKind "mcp"}} is-active{{end}}" href="/account/logs?kind=mcp">MCP 呼叫</a>
    <a class="pill{{if eq .LogKind "auth"}} is-active{{end}}" href="/account/logs?kind=auth">登入／註冊</a>
    <a class="pill{{if eq .LogKind "passkey"}} is-active{{end}}" href="/account/logs?kind=passkey">Passkey</a>
    <a class="pill{{if eq .LogKind "token"}} is-active{{end}}" href="/account/logs?kind=token">Token</a>
    <a class="pill{{if eq .LogKind "account"}} is-active{{end}}" href="/account/logs?kind=account">帳號設定</a>
  </div>
  {{if .Logs}}
    <div class="table-wrap">
      <table class="tbl">
        <thead>
          <tr><th>時間 (UTC+8)</th><th>類別</th><th>動作 / 工具</th><th>摘要</th><th>來源 IP</th><th>耗時</th><th>狀態</th></tr>
        </thead>
        <tbody>
          {{range .Logs}}
            <tr>
              <td class="mono tnum mut">{{.TimeLabel}}</td>
              <td><span class="badge">{{.KindLabel}}</span></td>
              <td class="mono">{{.Action}}</td>
              <td class="small mut" style="max-width:260px;overflow:hidden;text-overflow:ellipsis">{{if .Detail}}{{.Detail}}{{else}}—{{end}}</td>
              <td class="mono">{{if .IP}}{{.IP}}{{else}}—{{end}}</td>
              <td class="mono tnum mut">{{.Latency}}</td>
              <td><span class="badge {{.StatusClass}}">{{.StatusLabel}}</span></td>
            </tr>
          {{end}}
        </tbody>
      </table>
    </div>
  {{else}}
    <div class="empty-box">{{icon "terminal"}}<span>此分類尚無使用日誌。</span></div>
  {{end}}
</div>`)

	tmplNotes = mustAppPage(`
<div class="card">
  <div class="card-hd">
    <h1 class="card-title">{{icon "note"}}<span>我的筆記</span></h1>
    <span class="badge tnum">私人筆記 {{.NoteCount}} 則 · {{.NoteBytesLabel}}</span>
  </div>
  <p class="card-sub">你透過 MCP（<span class="mono">remember</span> 工具）存入的私人筆記；Agent 之後可用 <span class="mono">recall</span> 召回。寫入只走 MCP；網頁可檢視、投稿共用或刪除——投稿經管理員採納後，會成為所有使用者的共享知識。{{if .IsAdmin}}系統預置與全部共用筆記請至<a href="/admin/notes" style="color:var(--acc-text);text-decoration:underline;text-underline-offset:3px">管理後台「共用筆記」</a>檢視。{{end}}</p>
  <form class="note-search" method="get" action="/account/notes">
    {{if .NoteKind}}<input type="hidden" name="kind" value="{{.NoteKind}}">{{end}}
    <input class="ctrl mono" type="search" name="q" value="{{.NoteQuery}}" placeholder="搜尋內容、key、來源或參照…" aria-label="搜尋筆記">
    <button class="btn ghost sm" type="submit">搜尋</button>
    {{if .NoteQuery}}<a class="btn ghost sm" href="/account/notes{{if .NoteKind}}?kind={{.NoteKind}}{{end}}">清除</a>{{end}}
  </form>
  {{if .NoteKinds}}
    <div class="pills" role="navigation" aria-label="筆記分類">
      <a class="pill{{if not .NoteKind}} is-active{{end}}" href="/account/notes{{if .NoteQuery}}?q={{.NoteQuery}}{{end}}">全部</a>
      {{range .NoteKinds}}
        <a class="pill{{if eq .Kind $.NoteKind}} is-active{{end}}" href="/account/notes?kind={{.Kind}}{{if $.NoteQuery}}&q={{$.NoteQuery}}{{end}}">{{.Kind}} <span class="tnum">{{.Count}}</span></a>
      {{end}}
    </div>
  {{end}}
  {{if .Notes}}
    <div class="note-list">
      {{range .Notes}}
        <article class="note-item">
          <div class="note-hd">
            <span class="badge {{if eq .Status "confirmed"}}ok{{else}}warn{{end}}">{{if eq .Status "confirmed"}}已確認{{else}}未驗證{{end}}</span>
            <span class="note-kind">{{.Kind}}</span>
            {{if .Key}}<span class="mono small mut">{{.Key}}</span>{{end}}
            {{if .Hits}}<span class="small mut tnum">被召回 {{.Hits}} 次</span>{{end}}
            <span class="note-meta mono tnum small mut">{{.Updated}}</span>
          </div>
          <p class="note-text clamp3">{{.Text}}</p>
          <div class="note-ft">
            <span class="small mut tnum">{{runes .Text}} 字</span>
            {{if .Source}}<span class="small mut">{{.Source}}</span>{{end}}
            {{if .Ref}}<span class="mono small mut">{{.Ref}}</span>{{end}}
            {{if .ProposedAt}}
              <span class="badge acc">投稿待審核</span>
              <form method="post" action="/account/notes">
                <input type="hidden" name="csrf" value="{{$.CSRF}}">
                <input type="hidden" name="action" value="withdraw">
                <input type="hidden" name="id" value="{{.ID}}">
                <button class="btn ghost sm" type="submit">撤回投稿</button>
              </form>
            {{else}}
              <form method="post" action="/account/notes">
                <input type="hidden" name="csrf" value="{{$.CSRF}}">
                <input type="hidden" name="action" value="propose">
                <input type="hidden" name="id" value="{{.ID}}">
                <button class="btn ghost sm" type="submit">投稿共用</button>
              </form>
            {{end}}
            {{if $.IsAdmin}}
              <form method="post" action="/account/notes" data-confirm="發布到共用層後，所有使用者的 Agent 都看得到這則筆記。">
                <input type="hidden" name="csrf" value="{{$.CSRF}}">
                <input type="hidden" name="action" value="promote">
                <input type="hidden" name="id" value="{{.ID}}">
                <button class="btn ghost sm" type="submit">發布到共用層</button>
              </form>
            {{end}}
            <form method="post" action="/account/notes" data-confirm="刪除這則筆記？Agent 之後將無法召回它。">
              <input type="hidden" name="csrf" value="{{$.CSRF}}">
              <input type="hidden" name="action" value="delete">
              <input type="hidden" name="id" value="{{.ID}}">
              <button class="btn ghost sm" type="submit">{{icon "trash"}}<span>刪除</span></button>
            </form>
          </div>
        </article>
      {{end}}
    </div>
    {{if gt .NotePages 1}}
      <div class="pager">
        {{if .NotePrev}}<a class="btn ghost sm" href="{{.NotePrev}}">← 上一頁</a>{{else}}<span></span>{{end}}
        <span class="small mut tnum">第 {{.NotePage}} / {{.NotePages}} 頁 · 共 {{.NoteTotal}} 則</span>
        {{if .NoteNext}}<a class="btn ghost sm" href="{{.NoteNext}}">下一頁 →</a>{{else}}<span></span>{{end}}
      </div>
    {{end}}
  {{else}}
    <div class="empty-box">{{icon "note"}}<span>{{if or .NoteQuery .NoteKind}}沒有符合條件的私人筆記。{{else}}還沒有私人筆記。在 MCP 對話中請 Agent「記住」遊戲知識（remember 工具），就會出現在這裡。{{end}}</span></div>
  {{end}}
</div>

{{if .Promoted}}
<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "database"}}<span>你發布到共用層的筆記</span></h2>
    <span class="badge tnum">{{len .Promoted}} 則</span>
  </div>
  <p class="card-sub">這些筆記已成為共享知識（不再計入你的私人筆記）；可還原回自己的私人筆記。</p>
  <div class="note-list">
    {{range .Promoted}}
      <article class="note-item">
        <div class="note-hd">
          <span class="badge acc">共用</span>
          <span class="note-kind">{{.Kind}}</span>
          {{if .Key}}<span class="mono small mut">{{.Key}}</span>{{end}}
          <span class="note-meta mono tnum small mut">{{.Updated}}</span>
        </div>
        <p class="note-text clamp3">{{.Text}}</p>
        <div class="note-ft">
          <span class="small mut tnum">{{runes .Text}} 字</span>
          <form method="post" action="/account/notes" data-confirm="還原後這則筆記只屬於你，其他使用者的 Agent 將無法召回。">
            <input type="hidden" name="csrf" value="{{$.CSRF}}">
            <input type="hidden" name="action" value="demote">
            <input type="hidden" name="id" value="{{.ID}}">
            <button class="btn ghost sm" type="submit">還原為私人</button>
          </form>
        </div>
      </article>
    {{end}}
  </div>
</div>
{{end}}`)

	tmplReset = mustPage(`
<div class="auth-wrap">
  <div class="card">
    <div class="auth-hd">
      <div class="auth-icon">{{icon "shield"}}</div>
      <div>
        <h1>以恢復碼重設密碼</h1>
        <p class="card-sub">重設成功會立即撤銷全部舊 session 與 API token</p>
      </div>
    </div>
    <form method="post" action="/account/reset">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <div class="field">
        <label class="lbl" for="rst-user">使用者名稱或 email</label>
        <input class="ctrl" id="rst-user" type="text" name="username" value="{{.Username}}" autocomplete="username" required>
      </div>
      <div class="field">
        <label class="lbl" for="rst-code">恢復碼（12 字元）</label>
        <input class="ctrl mono" id="rst-code" type="text" name="code" autocomplete="off" required>
      </div>
      <div class="field">
        <label class="lbl" for="rst-pw">新密碼（至少 10 字元）</label>
        <input class="ctrl" id="rst-pw" type="password" name="password" autocomplete="new-password" required>
      </div>
      <div class="field">
        <label class="lbl" for="rst-pw2">再次輸入新密碼</label>
        <input class="ctrl" id="rst-pw2" type="password" name="password2" autocomplete="new-password" required>
      </div>
      <div class="field" style="margin-top:1.15rem">
        <button class="btn" type="submit" style="width:100%">{{icon "shieldCheck"}}<span>重設密碼</span></button>
      </div>
    </form>
    <div class="auth-foot">
      <span>想起密碼了？<a href="/account/login">回到登入</a></span>
    </div>
  </div>
</div>`)

	tmplDelete = mustAppPage(`
<div class="alert err" role="status">
  <span class="alert-ic">{{icon "alertTriangle"}}</span>
  <div><strong>此操作無法復原</strong>：帳號、全部 API token、Passkey、登入 session、恢復碼與你的 {{.NoteCount}} 則私人筆記將永久移除（共享知識層不受影響）。</div>
</div>

<div class="card">
  <div class="card-hd">
    <h1 class="card-title">{{icon "trash"}}<span>永久刪除帳號</span></h1>
  </div>
  <p class="card-sub">建議在刪除前先<a href="/account/export" style="color:var(--acc-text);text-decoration:underline;text-underline-offset:3px">匯出個人筆記 JSON</a> 備份。</p>
  <form method="post" action="/account/delete" style="margin-top:1rem">
    <input type="hidden" name="csrf" value="{{.CSRF}}">
    <div class="field">
      <label class="lbl" for="del-confirm">請輸入你的使用者名稱（<span class="mono">{{.User.Username}}</span>）以確認</label>
      <input class="ctrl" id="del-confirm" type="text" name="confirm" autocomplete="off" placeholder="{{.User.Username}}" required>
    </div>
    <div class="row" style="margin-top:1.1rem">
      <button class="btn danger-solid" type="submit">{{icon "trash"}}<span>永久刪除我的帳號</span></button>
      <a class="btn ghost" href="/account">取消返回</a>
    </div>
  </form>
</div>`)

	tmplMessage = mustPage(`
<div class="auth-wrap">
  <div class="card">
    <div class="auth-hd">
      <div class="auth-icon">{{icon "shieldCheck"}}</div>
      <div>
        <h1>{{.Title}}</h1>
      </div>
    </div>
    {{if .Message}}<p style="margin:.25rem 0 0">{{.Message}}</p>{{end}}
    <div class="row" style="margin-top:1.25rem">
      {{if .User}}
        <a class="btn" href="/account">回到帳號中心</a>
      {{else}}
        <a class="btn" href="/account/login">前往登入</a>
      {{end}}
      <a class="btn ghost" href="/">{{icon "arrowLeft"}}<span>回到官網</span></a>
    </div>
  </div>
</div>`)

	// ───────────── Admin Console UI（P1；設計規範 §5／§6／§11） ─────────────
	// adminStyle 以 admin- 前綴隔離，沿用 pageHead tokens（深色優先＋淺色平權）；
	// 所有確認對話框改走 data-confirm＋accountScript 委派，確保嚴格 CSP 下 100% 可運作。

	adminStyle = `<style>
.admin-head-card{padding-bottom:1.1rem}
.admin-head-top{display:flex;align-items:center;justify-content:space-between;gap:.75rem;flex-wrap:wrap;margin-bottom:.75rem}
.admin-head-meta{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap}
.admin-subnav-wrap{display:flex;align-items:center;justify-content:space-between;gap:.75rem;flex-wrap:wrap}
.admin-crumb{display:inline-flex;align-items:center;gap:.4rem;font-size:.82rem;color:var(--mut)}
.admin-crumb a{color:var(--acc-text);font-weight:500}
.admin-crumb a:hover{text-decoration:underline;text-underline-offset:3px}
.admin-kpi-groups{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:1.15rem}
.admin-kpi-section{display:flex;flex-direction:column;gap:.65rem}
.admin-kpi-lbl{margin:0;font-size:.74rem;font-weight:600;letter-spacing:.06em;color:var(--mut);text-transform:uppercase}
.admin-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(138px,1fr));gap:.6rem}
.admin-stat{display:flex;flex-direction:column;gap:.24rem;padding:.75rem .9rem;border-radius:10px;border:1px solid var(--line);background:var(--card-2);min-width:0}
.admin-stat.is-ok{border-color:color-mix(in srgb,var(--ok) 32%,var(--line));background:color-mix(in srgb,var(--ok) 6%,var(--card-2))}
.admin-stat.is-warn{border-color:color-mix(in srgb,var(--warn) 38%,var(--line));background:color-mix(in srgb,var(--warn) 7%,var(--card-2))}
.admin-stat.is-err{border-color:color-mix(in srgb,var(--err) 38%,var(--line));background:color-mix(in srgb,var(--err) 7%,var(--card-2))}
.admin-stat-k{font-size:.74rem;color:var(--mut);line-height:1.35}
.admin-stat-v{font-family:var(--mono);font-variant-numeric:tabular-nums;font-size:1.18rem;font-weight:650;letter-spacing:-.01em;color:var(--fg);line-height:1.25}
.admin-stat-v.small{font-size:.88rem;font-weight:600;overflow-wrap:anywhere}
.admin-meter{height:4px;border-radius:999px;background:var(--line);overflow:hidden;margin-top:.2rem}
.admin-meter>span{display:block;height:100%;border-radius:999px;background:var(--acc)}
.admin-meter.is-warn>span{background:var(--warn)}
.admin-meter.is-err>span{background:var(--err)}
.admin-req{color:var(--err-text);margin-left:.2rem;font-weight:600}
.admin-form{display:flex;flex-wrap:wrap;gap:.75rem;align-items:flex-end;margin-top:.85rem}
.admin-form .field{margin-top:0;flex:1 1 10.5rem;min-width:0}
.admin-form .btn{min-height:40px}
.admin-detail-cols{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:1.15rem;align-items:start}
.admin-col{display:flex;flex-direction:column;gap:1.15rem;min-width:0}
.admin-kv-list{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:.6rem;margin:.35rem 0 0}
.admin-kv{display:flex;flex-direction:column;gap:.18rem;padding:.6rem .75rem;border-radius:9px;border:1px solid var(--line);background:var(--card-2);min-width:0}
.admin-kv-k{font-size:.73rem;color:var(--mut)}
.admin-kv-v{font-size:.85rem;font-weight:600;color:var(--fg);overflow-wrap:anywhere}
.admin-row-forms{display:flex;flex-wrap:wrap;gap:.45rem;align-items:center}
.admin-row-forms form{display:inline-flex;gap:.35rem;align-items:center;margin:0}
.admin-ops-body{display:flex;flex-direction:column;gap:.35rem;margin-top:.4rem}
.admin-ops-body form{margin:0}
.admin-ops-body .btn{width:100%;justify-content:center}
.admin-note{width:100%;min-height:92px;resize:vertical;line-height:1.55}
.admin-filter{display:grid;grid-template-columns:repeat(auto-fit,minmax(145px,1fr));gap:.65rem;align-items:end;margin-top:.9rem}
.admin-filter .field{margin-top:0;min-width:0}
.admin-filter-actions{display:flex;flex-wrap:wrap;gap:.5rem;align-items:center;grid-column:1 / -1;padding-top:.15rem}
.admin-checkup-meta{display:flex;flex-wrap:wrap;gap:.48rem;margin-top:.6rem}
.admin-note-kpi{display:flex;align-items:baseline;gap:.6rem;margin:.5rem 0 .25rem}
.admin-note-kpi strong{font-family:var(--mono);font-variant-numeric:tabular-nums;font-size:1.75rem;font-weight:700;color:var(--fg);line-height:1.1}
.admin-table-wrap{width:100%;max-width:100%;overflow-x:auto;margin-top:.7rem;padding-bottom:.25rem;border-radius:10px;scrollbar-width:thin;scrollbar-color:color-mix(in srgb,var(--mut) 32%,transparent) transparent;-webkit-overflow-scrolling:touch}
.admin-table-wrap:focus-visible{outline:none;box-shadow:0 0 0 3px color-mix(in srgb,var(--ring) 45%,transparent)}
.admin-table-wrap::-webkit-scrollbar{height:7px}
.admin-table-wrap::-webkit-scrollbar-track{background:transparent}
.admin-table-wrap::-webkit-scrollbar-thumb{background:color-mix(in srgb,var(--line) 95%,transparent);border-radius:999px}
.admin-table-wrap:hover::-webkit-scrollbar-thumb{background:color-mix(in srgb,var(--mut) 45%,transparent)}
table.tbl.admin-users-tbl{min-width:720px}
table.tbl.admin-users-tbl th,table.tbl.admin-users-tbl td{padding:.46rem .24rem;font-size:.76rem}
table.tbl.admin-users-tbl th{font-size:.72rem}
table.tbl.admin-users-tbl .col-user{white-space:normal;min-width:84px;max-width:132px;overflow-wrap:anywhere}
table.tbl.admin-users-tbl .col-quota{white-space:normal;min-width:52px;max-width:94px;line-height:1.35}
table.tbl.admin-users-tbl .col-num{white-space:nowrap;text-align:right}
table.tbl.admin-users-tbl .col-ip{white-space:normal;overflow-wrap:anywhere;min-width:100px;max-width:124px;font-size:.73rem;line-height:1.35}
table.tbl.admin-users-tbl .col-ops{white-space:nowrap;text-align:right;padding-right:0}
table.tbl.admin-logs-tbl{min-width:620px}
table.tbl.admin-logs-tbl th,table.tbl.admin-logs-tbl td{padding:.48rem .22rem;font-size:.76rem}
table.tbl.admin-logs-tbl th{font-size:.72rem}
table.tbl.admin-logs-tbl .col-user{white-space:nowrap;font-weight:500}
table.tbl.admin-logs-tbl .col-action{white-space:normal;overflow-wrap:anywhere;min-width:72px;max-width:118px;line-height:1.35}
table.tbl.admin-logs-tbl .col-detail{white-space:normal;overflow-wrap:anywhere;min-width:82px;max-width:136px;line-height:1.38}
table.tbl.admin-logs-tbl .col-ip{white-space:normal;overflow-wrap:anywhere;min-width:92px;max-width:118px;font-size:.72rem;line-height:1.35}
table.tbl.admin-logs-tbl .col-ua{white-space:nowrap}
table.tbl.admin-logs-tbl .col-ua .ua-sub{display:inline-block;max-width:92px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;vertical-align:middle}
table.tbl.admin-logs-tbl .col-num{white-space:nowrap;text-align:right}
table.tbl.admin-logs-tbl .col-status{position:sticky;right:0;background:var(--card);white-space:nowrap;text-align:right;padding-left:.4rem;padding-right:0}
.admin-ip-link{color:var(--acc-text);font-family:var(--mono);font-size:.8rem}
.admin-ip-link:hover{text-decoration:underline;text-underline-offset:3px}
.admin-footer-link{display:inline-flex;align-items:center;gap:.35rem;font-size:.81rem;font-weight:500;color:var(--acc-text)}
.admin-footer-link:hover{text-decoration:underline;text-underline-offset:3px}
@media(max-width:900px){
  .admin-kpi-groups,.admin-detail-cols{grid-template-columns:1fr}
  .admin-subnav-wrap .pills.subnav{flex-wrap:nowrap;overflow-x:auto;scrollbar-width:none;-webkit-overflow-scrolling:touch}
  .admin-subnav-wrap .pills.subnav::-webkit-scrollbar{display:none}
  .admin-subnav-wrap .pills.subnav .pill{flex:0 0 auto;min-height:38px}
}
@media(max-width:640px){
  .admin-kv-list{grid-template-columns:1fr}
  .admin-form,.admin-filter{grid-template-columns:1fr}
  .admin-filter-actions .btn{flex:1 1 auto;min-height:44px}
  .admin-ops-body .btn{min-height:40px}
  table.tbl.admin-logs-tbl th.col-status,table.tbl.admin-logs-tbl td.col-status{box-shadow:-1px 0 0 var(--line)}
}
</style>`

	tmplAdminOverview = mustAppPage(adminStyle + `
<div class="card admin-head-card">
  <div class="admin-head-top">
    <h1 class="card-title">{{icon "shieldCheck"}}<span>管理總覽</span></h1>
    <div class="admin-head-meta">
      <span class="badge acc tnum">SGT {{.Admin.Overview.DayLabel}}</span>
      <a class="btn ghost sm" href="/admin/audit">{{icon "activity"}}<span>檢視稽核</span></a>
    </div>
  </div>
  <div class="admin-subnav-wrap">
    <nav class="pills subnav" aria-label="管理頁面">
      <a class="pill is-active" href="/admin/overview" aria-current="page">總覽</a>
      <a class="pill" href="/admin/users">使用者</a>
      <a class="pill" href="/admin/notes">共用筆記</a>
      <a class="pill" href="/admin/audit">稽核日誌</a>
    </nav>
  </div>
</div>

<div class="admin-kpi-groups">
  <section class="card admin-kpi-section" aria-label="帳號與憑證統計">
    <h2 class="admin-kpi-lbl">帳號與憑證</h2>
    <div class="admin-grid">
      <div class="admin-stat"><span class="admin-stat-k">帳號總數</span><span class="admin-stat-v">{{fmtInt .Admin.Overview.TotalUsers}}</span></div>
      <div class="admin-stat is-ok"><span class="admin-stat-k">啟用中</span><span class="admin-stat-v">{{fmtInt .Admin.Overview.ActiveUsers}}</span></div>
      <div class="admin-stat{{if gt .Admin.Overview.DisabledUsers 0}} is-warn{{end}}"><span class="admin-stat-k">已停用</span><span class="admin-stat-v">{{fmtInt .Admin.Overview.DisabledUsers}}</span></div>
      <div class="admin-stat"><span class="admin-stat-k">管理員</span><span class="admin-stat-v">{{fmtInt .Admin.Overview.AdminUsers}}</span></div>
      <div class="admin-stat"><span class="admin-stat-k">有效 API Token</span><span class="admin-stat-v">{{fmtInt .Admin.Overview.ActiveTokens}}</span></div>
    </div>
  </section>

  <section class="card admin-kpi-section" aria-label="流量與健康度">
    <h2 class="admin-kpi-lbl">MCP 流量與健康度（24h）</h2>
    <div class="admin-grid">
      <div class="admin-stat"><span class="admin-stat-k">今日 MCP 呼叫（SGT）</span><span class="admin-stat-v">{{fmtInt .Admin.Overview.TodayCalls}}</span></div>
      <div class="admin-stat"><span class="admin-stat-k">近 24h 呼叫</span><span class="admin-stat-v">{{fmtInt .Admin.Overview.Calls24h}}</span></div>
      <div class="admin-stat{{if gt .Admin.Overview.Errors24h 0}} is-err{{end}}"><span class="admin-stat-k">近 24h 錯誤</span><span class="admin-stat-v">{{fmtInt .Admin.Overview.Errors24h}}</span></div>
      <div class="admin-stat{{if gt .Admin.Overview.Denied24h 0}} is-warn{{end}}"><span class="admin-stat-k">近 24h 拒絕</span><span class="admin-stat-v">{{fmtInt .Admin.Overview.Denied24h}}</span></div>
      <div class="admin-stat{{if ge .Admin.Overview.ErrorRatePct 15}} is-err{{else if ge .Admin.Overview.ErrorRatePct 5}} is-warn{{end}}">
        <span class="admin-stat-k">錯誤率（err+denied）</span>
        <span class="admin-stat-v">{{.Admin.Overview.ErrorRatePct}}%</span>
        <span class="admin-meter{{if ge .Admin.Overview.ErrorRatePct 15}} is-err{{else if ge .Admin.Overview.ErrorRatePct 5}} is-warn{{end}}" aria-hidden="true"><span style="width:{{.Admin.Overview.ErrorRatePct}}%;max-width:100%"></span></span>
      </div>
    </div>
  </section>
</div>

<div class="card-grid">
  <div class="card">
    <div class="card-hd">
      <h2 class="card-title">{{icon "activity"}}<span>Top 10 工具（24h）</span></h2>
      <a class="admin-footer-link" href="/admin/audit?kind=mcp">查看呼叫 →</a>
    </div>
    {{if .Admin.Overview.Tools}}
      <div class="rank-list">
        {{range .Admin.Overview.Tools}}
          <div class="rank-row">
            <span class="rank-name mono" title="{{.Action}}">{{.Action}}</span>
            <span class="rank-bar" aria-hidden="true"><span class="rank-fill" style="width:{{.Pct}}%"></span></span>
            <span class="rank-count mono tnum">{{fmtInt .Count}}</span>
          </div>
        {{end}}
      </div>
    {{else}}
      <div class="empty-box">{{icon "activity"}}<span>近 24 小時沒有 MCP 呼叫紀錄。</span></div>
    {{end}}
  </div>

  <div class="card">
    <div class="card-hd">
      <h2 class="card-title">{{icon "database"}}<span>Top 10 來源 IP（24h）</span></h2>
      <span class="badge tnum">{{len .Admin.Overview.TopIPs}} 個</span>
    </div>
    {{if .Admin.Overview.TopIPs}}
      <div class="admin-table-wrap" tabindex="0" role="region" aria-label="Top 10 來源 IP 清單">
        <table class="tbl tbl-dense">
          <thead><tr><th>來源 IP</th><th style="text-align:right">呼叫數</th></tr></thead>
          <tbody>
            {{range .Admin.Overview.TopIPs}}
              <tr>
                <td><a class="admin-ip-link" href="/admin/audit?ip={{.IP}}">{{.IP}}</a></td>
                <td class="mono tnum" style="text-align:right">{{fmtInt .Count}}</td>
              </tr>
            {{end}}
          </tbody>
        </table>
      </div>
    {{else}}
      <div class="empty-box">{{icon "database"}}<span>近 24 小時沒有帶 IP 的呼叫紀錄。</span></div>
    {{end}}
  </div>
</div>

<div class="card-grid">
  <div class="card">
    <div class="card-hd">
      <h2 class="card-title">{{icon "alertTriangle"}}<span>最近 5 筆告警</span></h2>
      <span class="badge">P2 待串接</span>
    </div>
    <div class="empty-box">{{icon "alertTriangle"}}<span>目前無即時異常告警；告警評估與門檻規則將於 P2 上線後顯示於此。</span></div>
  </div>
  <div class="card">
    <div class="card-hd">
      <h2 class="card-title">{{icon "shield"}}<span>最近管理員稽核</span></h2>
      <a class="admin-footer-link" href="/admin/audit?kind=admin">前往稽核 →</a>
    </div>
    <div class="empty-box">{{icon "shieldCheck"}}<span>總覽摘要清單將於 P2 補齊；目前可點選右上方「前往稽核」檢視全部 <span class="mono">kind=admin</span> 紀錄。</span></div>
  </div>
</div>`)

	tmplAdminUsers = mustAppPage(adminStyle + `
<div class="card admin-head-card">
  <div class="admin-head-top">
    <h1 class="card-title">{{icon "user"}}<span>使用者管理</span></h1>
    <span class="badge tnum">共 {{len .Admin.Users}} 位</span>
  </div>
  <div class="admin-subnav-wrap">
    <nav class="pills subnav" aria-label="管理頁面">
      <a class="pill" href="/admin/overview">總覽</a>
      <a class="pill is-active" href="/admin/users" aria-current="page">使用者</a>
      <a class="pill" href="/admin/notes">共用筆記</a>
      <a class="pill" href="/admin/audit">稽核日誌</a>
    </nav>
    <span class="hint" style="margin:0">隱私原則：筆記僅顯示數量，不顯示標題或內文。</span>
  </div>
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "activity"}}<span>方案預設配額（每日 MCP 呼叫）</span></h2>
    <span class="badge">三層覆寫 ＞ 方案 ＞ 預設</span>
  </div>
  <p class="card-sub">調整 Free 與 Pro 方案的預設每日額度；per-user 設為 <span class="mono">-1</span> 代表無限制，修改後下一個請求即生效。</p>
  <form method="post" action="/admin/plans" class="admin-form">
    <input type="hidden" name="csrf" value="{{.CSRF}}">
    <div class="field">
      <label class="lbl" for="plan-free">Free 每日上限<span class="admin-req" aria-hidden="true">*</span></label>
      <input class="ctrl mono tnum" id="plan-free" type="number" min="1" name="free" value="{{.Admin.PlanFree}}" required>
    </div>
    <div class="field">
      <label class="lbl" for="plan-pro">Pro 每日上限<span class="admin-req" aria-hidden="true">*</span></label>
      <input class="ctrl mono tnum" id="plan-pro" type="number" min="1" name="pro" value="{{.Admin.PlanPro}}" required>
    </div>
    <button class="btn" type="submit">儲存預設</button>
  </form>
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "shieldCheck"}}<span>使用者列表</span></h2>
    <span class="hint" style="margin:0">點選帳號進入詳情、配額覆寫與備註</span>
  </div>
  {{if .Admin.Users}}
    <div class="admin-table-wrap" tabindex="0" role="region" aria-label="使用者列表">
      <table class="tbl tbl-dense admin-users-tbl">
        <thead>
          <tr>
            <th>帳號</th>
            <th>角色</th>
            <th>狀態</th>
            <th>方案</th>
            <th class="col-num">今日用量</th>
            <th>有效配額</th>
            <th class="col-num">筆記</th>
            <th class="col-num">Token</th>
            <th class="col-num">Passkey</th>
            <th>最近活動</th>
            <th>最近 IP</th>
            <th class="col-ops">操作</th>
          </tr>
        </thead>
        <tbody>
          {{range .Admin.Users}}
            <tr>
              <td class="col-user">
                <a href="/admin/users/{{.ID}}" style="color:var(--acc-text);font-weight:600">{{if .AvatarURL}}<img class="avatar avatar-xs" src="{{.AvatarURL}}" alt="" width="20" height="20" loading="lazy" style="display:inline-block;vertical-align:-4px;margin-right:.35rem">{{end}}@{{.Username}}</a>
                {{if .CheckupBound}} <span class="badge ok">健檢</span>{{end}}
              </td>
              <td>{{if eq .Role "admin"}}<span class="badge acc">admin</span>{{else}}<span class="badge">user</span>{{end}}</td>
              <td>{{if .Disabled}}<span class="badge err">停用</span>{{else}}<span class="badge ok">啟用</span>{{end}}</td>
              <td><span class="badge{{if eq .PlanLabel "Pro"}} acc{{end}}">{{.PlanLabel}}</span></td>
              <td class="mono tnum col-num">{{fmtInt .TodayCalls}}</td>
              <td class="mono tnum small col-quota">{{.QuotaLabel}}</td>
              <td class="mono tnum col-num">{{fmtInt .NoteCount}}</td>
              <td class="mono tnum col-num">{{.ActiveTokens}}</td>
              <td class="mono tnum col-num">{{.PasskeyCount}}</td>
              <td class="mono tnum mut">{{.LastActivity}}</td>
              <td class="mono col-ip">{{if .LastIP}}{{.LastIP}}{{else}}—{{end}}</td>
              <td class="col-ops">
                <details class="admin-ops">
                  <summary class="btn ghost sm" style="min-height:28px;padding:.2rem .5rem;font-size:.73rem">管理</summary>
                  <div class="admin-ops-body">
                    <form method="post" action="/admin/users/{{.ID}}" data-confirm="{{if .Disabled}}啟用{{else}}停用{{end}} @{{.Username}}？{{if not .Disabled}}停用後將立即撤銷 session 與 Token。{{end}}">
                      <input type="hidden" name="csrf" value="{{$.CSRF}}">
                      <button class="btn {{if .Disabled}}ghost{{else}}danger{{end}} sm" type="submit" name="action" value="{{if .Disabled}}enable{{else}}disable{{end}}">{{if .Disabled}}啟用{{else}}停用{{end}}</button>
                    </form>
                    <form method="post" action="/admin/users/{{.ID}}" data-confirm="確定要撤銷 @{{.Username}} 的全部 API Token？">
                      <input type="hidden" name="csrf" value="{{$.CSRF}}">
                      <button class="btn ghost sm" type="submit" name="action" value="revoke_tokens">撤銷 Token</button>
                    </form>
                  </div>
                </details>
              </td>
            </tr>
          {{end}}
        </tbody>
      </table>
    </div>
  {{else}}
    <div class="empty-box">{{icon "user"}}<span>尚無使用者。</span></div>
  {{end}}
</div>`)

	tmplAdminUserDetail = mustAppPage(adminStyle + `
{{with .Admin.Detail}}
<div class="card admin-head-card">
  <div class="admin-head-top">
    <div style="display:flex;align-items:center;gap:.65rem;flex-wrap:wrap">
      <a class="btn ghost sm" href="/admin/users">{{icon "arrowLeft"}}<span>返回列表</span></a>
      <h1 class="card-title">{{if .User.AvatarURL}}<img class="avatar avatar-sm" src="{{.User.AvatarURL}}" alt="" width="28" height="28">{{else}}{{icon "user"}}{{end}}<span>@{{.User.Username}}</span></h1>
    </div>
    <div class="admin-head-meta">
      {{if .User.Disabled}}<span class="badge err">停用</span>{{else}}<span class="badge ok">啟用</span>{{end}}
      <span class="badge{{if eq .User.PlanLabel "Pro"}} acc{{end}}">{{.User.PlanLabel}}</span>
      {{if eq .User.Role "admin"}}<span class="badge acc">admin</span>{{end}}
    </div>
  </div>
  <div class="admin-subnav-wrap">
    <nav class="pills subnav" aria-label="管理頁面">
      <a class="pill" href="/admin/overview">總覽</a>
      <a class="pill is-active" href="/admin/users" aria-current="page">使用者</a>
      <a class="pill" href="/admin/notes">共用筆記</a>
      <a class="pill" href="/admin/audit">稽核日誌</a>
    </nav>
    <a class="admin-footer-link" href="/admin/audit?user={{.User.ID}}">檢視此人的稽核日誌 →</a>
  </div>
</div>

<div class="admin-detail-cols">
  <div class="admin-col">
    <div class="card">
      <div class="card-hd">
        <h2 class="card-title">{{icon "user"}}<span>身分與配額概況</span></h2>
        <span class="badge tnum">UID #{{.User.ID}}</span>
      </div>
      <div class="admin-kv-list">
        <div class="admin-kv"><span class="admin-kv-k">Email</span><span class="admin-kv-v mono">{{.User.Email}}</span></div>
        <div class="admin-kv"><span class="admin-kv-k">帳號建立</span><span class="admin-kv-v mono tnum">{{.User.CreatedDate}}</span></div>
        <div class="admin-kv"><span class="admin-kv-k">今日呼叫</span><span class="admin-kv-v mono tnum">{{fmtInt .User.TodayCalls}}</span></div>
        <div class="admin-kv"><span class="admin-kv-k">有效配額</span><span class="admin-kv-v mono tnum">{{.User.QuotaLabel}}</span></div>
        <div class="admin-kv"><span class="admin-kv-k">最近活動</span><span class="admin-kv-v mono tnum">{{.User.LastActivity}}</span></div>
        <div class="admin-kv"><span class="admin-kv-k">最近來源 IP</span><span class="admin-kv-v mono">{{if .User.LastIP}}{{.User.LastIP}}{{else}}—{{end}}</span></div>
      </div>
    </div>

    <div class="card">
      <div class="card-hd">
        <h2 class="card-title">{{icon "activity"}}<span>用量（近 {{.UsageDays}} 天，SGT）</span></h2>
        <div class="row">
          <span class="badge tnum">{{.TodayLabel}}</span>
          <span class="badge tnum{{if .RemainingZero}} err{{else if .RemainingLow}} warn{{end}}">{{.RemainingLabel}}</span>
        </div>
      </div>
      {{if .Usage}}
        <div class="rank-list">
          {{range .Usage}}
            <div class="rank-row">
              <span class="rank-name mono tnum">{{.Label}}{{if .IsToday}} <span class="badge acc">今日</span>{{end}}</span>
              <span class="rank-bar" aria-hidden="true"><span class="rank-fill" style="width:{{.Pct}}%"></span></span>
              <span class="rank-count mono tnum">{{fmtInt .Calls}}</span>
            </div>
          {{end}}
        </div>
        <p class="hint">近 {{.UsageDays}} 天合計 {{fmtInt .UsageTotal}} 次；長條以有效配額或期間最高用量為滿格。</p>
      {{else}}
        <div class="empty-box">{{icon "activity"}}<span>沒有可顯示的用量。</span></div>
      {{end}}
      <form method="post" action="/admin/users/{{.User.ID}}" class="admin-form" data-confirm="將 @{{.User.Username}} 今日用量歸零？只清今日計數，不動歷史日誌與配額設定。">
        <input type="hidden" name="csrf" value="{{$.CSRF}}">
        <button class="btn ghost" type="submit" name="action" value="reset_usage">重置今日用量</button>
      </form>
    </div>

    <div class="card">
      <div class="card-hd">
        <h2 class="card-title">{{icon "activity"}}<span>方案與配額覆寫</span></h2>
        <span class="badge acc mono tnum">目前 {{.User.QuotaLabel}}</span>
      </div>
      <p class="card-sub">覆寫值：<span class="mono">0</span>＝跟隨方案預設、<span class="mono">-1</span>＝無限制、正整數＝每日上限（MCP 與 chat 共用）。</p>
      <form method="post" action="/admin/users/{{.User.ID}}" class="admin-form">
        <input type="hidden" name="csrf" value="{{$.CSRF}}">
        <div class="field" style="flex:0 1 10rem">
          <label class="lbl" for="adm-plan">使用者方案</label>
          <select class="ctrl" id="adm-plan" name="plan">
            <option value="free"{{if eq .User.PlanLabel "Free"}} selected{{end}}>Free</option>
            <option value="pro"{{if eq .User.PlanLabel "Pro"}} selected{{end}}>Pro</option>
          </select>
        </div>
        <button class="btn ghost" type="submit" name="action" value="plan">套用方案</button>
      </form>
      <form method="post" action="/admin/users/{{.User.ID}}" class="admin-form">
        <input type="hidden" name="csrf" value="{{$.CSRF}}">
        <div class="field" style="flex:0 1 11rem">
          <label class="lbl" for="adm-quota">每日配額覆寫</label>
          <input class="ctrl mono tnum" id="adm-quota" type="number" min="-1" step="1" name="quota" value="{{.QuotaOverride}}">
        </div>
        <button class="btn" type="submit" name="action" value="quota" data-confirm="確定要套用此配額覆寫（下一個 MCP 請求即生效）？">套用配額</button>
      </form>
    </div>

    <div class="card">
      <div class="card-hd"><h2 class="card-title">{{icon "note"}}<span>管理員備註</span></h2><span class="badge">僅 admin 可見</span></div>
      <form method="post" action="/admin/users/{{.User.ID}}">
        <input type="hidden" name="csrf" value="{{$.CSRF}}">
        <div class="field">
          <label class="lbl" for="adm-note">內部備註</label>
          <textarea class="ctrl admin-note" id="adm-note" name="note" rows="3" placeholder="僅供管理員記錄聯繫脈絡；不會顯示給使用者，亦不含在個人匯出。">{{.AdminNote}}</textarea>
        </div>
        <div class="row" style="margin-top:.75rem">
          <button class="btn ghost" type="submit" name="action" value="note">儲存備註</button>
        </div>
      </form>
    </div>
  </div>

  <div class="admin-col">
    <div class="card">
      <div class="card-hd"><h2 class="card-title">{{icon "shield"}}<span>帳號與連線控制</span></h2></div>
      <p class="card-sub">停用會立即撤銷該帳號所有登入 session 與 API Token，並寫入站內通知。</p>
      <div class="admin-row-forms" style="margin-top:.85rem">
        <form method="post" action="/admin/users/{{.User.ID}}" data-confirm="{{if .User.Disabled}}重新啟用{{else}}停用{{end}} @{{.User.Username}}？">
          <input type="hidden" name="csrf" value="{{$.CSRF}}">
          <button class="btn {{if .User.Disabled}}ghost{{else}}danger{{end}}" type="submit" name="action" value="{{if .User.Disabled}}enable{{else}}disable{{end}}">{{if .User.Disabled}}啟用帳號{{else}}停用帳號{{end}}</button>
        </form>
        <form method="post" action="/admin/users/{{.User.ID}}" data-confirm="確定要撤銷 @{{.User.Username}} 的全部 API Token？">
          <input type="hidden" name="csrf" value="{{$.CSRF}}">
          <button class="btn ghost" type="submit" name="action" value="revoke_tokens">撤銷全部 Token</button>
        </form>
        <form method="post" action="/admin/users/{{.User.ID}}" data-confirm="強制登出 @{{.User.Username}} 的全部工作階段？">
          <input type="hidden" name="csrf" value="{{$.CSRF}}">
          <button class="btn ghost" type="submit" name="action" value="force_logout">強制登出</button>
        </form>
      </div>
    </div>

    <div class="card">
      <div class="card-hd"><h2 class="card-title">{{icon "heart"}}<span>健檢綁定（僅摘要）</span></h2></div>
      {{if .Checkup}}
        <div class="admin-checkup-meta">
          <span class="badge {{if eq .Checkup.State "expired"}}warn{{else}}ok{{end}}">{{.Checkup.StateLabel}}</span>
          <span class="chip">UID <strong class="mono tnum">{{.Checkup.UID}}</strong></span>
          {{if .Checkup.Nickname}}<span class="chip">暱稱 <strong>{{.Checkup.Nickname}}</strong></span>{{end}}
          <span class="chip">圖鑑種數 <strong class="mono tnum">{{fmtInt .Checkup.CardKinds}}</strong></span>
          <span class="chip">背包張數 <strong class="mono tnum">{{fmtInt .Checkup.Copies}}</strong></span>
          <span class="chip">綁定於 <strong class="mono tnum">{{.Checkup.BoundAt}}</strong></span>
          {{if .Checkup.LastSync}}<span class="chip">最後同步 <strong class="mono tnum">{{.Checkup.LastSync}}</strong></span>{{end}}
        </div>
      {{else}}
        <div class="empty-box">{{icon "heart"}}<span>未綁定健檢中心。</span></div>
      {{end}}
    </div>

    <div class="card">
      <div class="card-hd"><h2 class="card-title">{{icon "note"}}<span>私人筆記（只計數量）</span></h2><span class="badge">隱私隔離</span></div>
      <div class="admin-note-kpi">
        <strong>{{fmtInt .User.NoteCount}}</strong>
        <span class="small mut">則私人筆記</span>
      </div>
      <p class="hint" style="margin:0">管理員後台僅顯示數量統計，私人筆記標題與內容一律不可見。</p>
    </div>
  </div>
</div>

<div class="card">
  <div class="card-hd"><h2 class="card-title">{{icon "key"}}<span>API Token（僅顯示 prefix）</span></h2><span class="badge tnum">{{len .Tokens}} 把</span></div>
  {{if .Tokens}}
    <div class="admin-table-wrap" tabindex="0" role="region" aria-label="使用者 API Token 清單">
      <table class="tbl tbl-dense">
        <thead><tr><th>名稱</th><th>Prefix</th><th>建立</th><th>到期</th><th>最後使用</th><th>last_ip</th><th>狀態</th><th style="text-align:right">操作</th></tr></thead>
        <tbody>
          {{range .Tokens}}
            <tr>
              <td>{{.Name}}</td>
              <td class="mono small">{{.Prefix}}</td>
              <td class="mono tnum mut">{{.CreatedAt}}</td>
              <td class="mono tnum mut">{{.ExpiresAt}}</td>
              <td class="mono tnum mut">{{.LastUsedAt}}</td>
              <td class="mono">{{if .LastIP}}{{.LastIP}}{{else}}—{{end}}</td>
              <td><span class="badge {{.StateClass}}">{{.Status}}</span></td>
              <td style="text-align:right">
                {{if not .Revoked}}
                  <form method="post" action="/admin/users/{{$.Admin.Detail.User.ID}}" data-confirm="確定撤銷 Token（{{.Prefix}}）？" style="margin:0">
                    <input type="hidden" name="csrf" value="{{$.CSRF}}">
                    <input type="hidden" name="token_id" value="{{.ID}}">
                    <button class="btn ghost sm" type="submit" name="action" value="revoke_token">撤銷</button>
                  </form>
                {{else}}<span class="mut">—</span>{{end}}
              </td>
            </tr>
          {{end}}
        </tbody>
      </table>
    </div>
  {{else}}
    <div class="empty-box">{{icon "key"}}<span>沒有 API Token。</span></div>
  {{end}}
</div>

<div class="card">
  <div class="card-hd"><h2 class="card-title">{{icon "passkey"}}<span>Passkey</span></h2><span class="badge tnum">{{len .Passkeys}} 組</span></div>
  {{if .Passkeys}}
    <div class="admin-table-wrap" tabindex="0" role="region" aria-label="使用者 Passkey 清單">
      <table class="tbl tbl-dense">
        <thead><tr><th>名稱</th><th>種類</th><th>建立</th><th>最後使用</th></tr></thead>
        <tbody>
          {{range .Passkeys}}
            <tr><td>{{.Name}}</td><td>{{.TransportLabel}}</td><td class="mono tnum mut">{{.CreatedAt}}</td><td class="mono tnum mut">{{.LastUsedAt}}</td></tr>
          {{end}}
        </tbody>
      </table>
    </div>
  {{else}}
    <div class="empty-box">{{icon "passkey"}}<span>沒有 Passkey。</span></div>
  {{end}}
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "terminal"}}<span>最近日誌（100 筆）</span></h2>
    <a class="btn ghost sm" href="/admin/audit?user={{.User.ID}}">到稽核日誌查看更多 →</a>
  </div>
  {{if .Logs}}
    <div class="admin-table-wrap" tabindex="0" role="region" aria-label="使用者最近日誌">
      <table class="tbl tbl-dense admin-logs-tbl">
        <thead><tr><th>時間 (UTC+8)</th><th>類別</th><th>動作 / 工具</th><th>摘要</th><th>來源 IP</th><th class="col-num">耗時</th><th class="col-status">狀態</th></tr></thead>
        <tbody>
          {{range .Logs}}
            <tr>
              <td class="mono tnum mut">{{.TimeLabel}}</td>
              <td><span class="badge">{{.KindLabel}}</span></td>
              <td class="mono col-action">{{.Action}}</td>
              <td class="small mut col-detail">{{if .Detail}}{{.Detail}}{{else}}—{{end}}</td>
              <td class="mono col-ip">{{if .IP}}{{.IP}}{{else}}—{{end}}</td>
              <td class="mono tnum mut col-num">{{.Latency}}</td>
              <td class="col-status"><span class="badge {{.StatusClass}}">{{.StatusLabel}}</span></td>
            </tr>
          {{end}}
        </tbody>
      </table>
    </div>
  {{else}}
    <div class="empty-box">{{icon "activity"}}<span>30 天內沒有活動紀錄。</span></div>
  {{end}}
</div>
{{end}}`)

	tmplAdminNotes = mustAppPage(adminStyle + `
<div class="card admin-head-card">
  <div class="admin-head-top">
    <h1 class="card-title">{{icon "note"}}<span>共用筆記審核</span></h1>
    <div class="admin-head-meta">
      <span class="badge tnum">待審核 {{len .Admin.Proposals}} 則</span>
      <span class="badge acc tnum">系統共用 {{len .Admin.SharedNotes}} 則</span>
    </div>
  </div>
  <div class="admin-subnav-wrap">
    <nav class="pills subnav" aria-label="管理頁面">
      <a class="pill" href="/admin/overview">總覽</a>
      <a class="pill" href="/admin/users">使用者</a>
      <a class="pill is-active" href="/admin/notes" aria-current="page">共用筆記</a>
      <a class="pill" href="/admin/audit">稽核日誌</a>
    </nav>
  </div>
  <p class="card-sub">使用者從「我的筆記」投稿的內容。採納後進入共用知識層，所有使用者的 Agent 都能召回；退回則維持該使用者的私人筆記。採納前請確認內容正確、不含個資。</p>
  {{if .Admin.Proposals}}
    <div class="note-list">
      {{range .Admin.Proposals}}
        <article class="note-item">
          <div class="note-hd">
            <span class="badge acc">@{{.Username}}</span>
            <span class="note-kind">{{.Kind}}</span>
            {{if .Key}}<span class="mono small mut">{{.Key}}</span>{{end}}
            <span class="badge {{if eq .Status "confirmed"}}ok{{else}}warn{{end}}">{{if eq .Status "confirmed"}}已確認{{else}}未驗證{{end}}</span>
            <span class="note-meta mono tnum small mut">{{.ProposedLabel}}</span>
          </div>
          <p class="note-text">{{.Text}}</p>
          <div class="note-ft">
            <span class="small mut tnum">{{.Chars}} 字</span>
            {{if .Source}}<span class="small mut">{{.Source}}</span>{{end}}
            <form method="post" action="/admin/notes/{{.ID}}" data-confirm="採納後所有使用者的 Agent 都能召回這則筆記；確定內容正確、不含個資？">
              <input type="hidden" name="csrf" value="{{$.CSRF}}">
              <input type="hidden" name="action" value="adopt">
              <button class="btn sm" type="submit">採納到共用層</button>
            </form>
            <form method="post" action="/admin/notes/{{.ID}}" data-confirm="退回後這則筆記維持 @{{.Username}} 的私人筆記。">
              <input type="hidden" name="csrf" value="{{$.CSRF}}">
              <input type="hidden" name="action" value="reject">
              <button class="btn ghost sm" type="submit">退回</button>
            </form>
          </div>
        </article>
      {{end}}
    </div>
  {{else}}
    <div class="empty-box">{{icon "note"}}<span>目前沒有待審核的投稿。</span></div>
  {{end}}
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "database"}}<span>系統與直寫共用筆記</span></h2>
    <span class="badge tnum">{{len .Admin.SharedNotes}} 則</span>
  </div>
  <p class="card-sub">由 <span class="mono">seed-notes</span> 預置或管理員以 MCP（<span class="mono">shared=true</span>）直接寫入共用層（<span class="mono">user_id=0</span>）的知識；所有使用者的 Agent 皆可透過 <span class="mono">tos_recall</span>／<span class="mono">tos_get_card</span> 召回。</p>
  {{if .Admin.SharedNotes}}
    <div class="note-list">
      {{range .Admin.SharedNotes}}
        <article class="note-item">
          <div class="note-hd">
            <span class="badge {{if eq .Status "confirmed"}}ok{{else}}warn{{end}}">{{if eq .Status "confirmed"}}已確認{{else}}未驗證{{end}}</span>
            <span class="note-kind">{{.Kind}}</span>
            {{if .Key}}<span class="mono small mut">{{.Key}}</span>{{end}}
            {{if .Hits}}<span class="small mut tnum">被召回 {{.Hits}} 次</span>{{end}}
            <span class="note-meta mono tnum small mut">{{.Updated}}</span>
          </div>
          <p class="note-text">{{.Text}}</p>
          <div class="note-ft">
            <span class="small mut tnum">{{runes .Text}} 字</span>
            {{if .Source}}<span class="small mut">{{.Source}}</span>{{end}}
            {{if .Ref}}<span class="mono small mut">{{.Ref}}</span>{{end}}
            <form method="post" action="/admin/notes/{{.ID}}" data-confirm="從共用知識層刪除此筆記？所有使用者的 Agent 之後將無法召回它。">
              <input type="hidden" name="csrf" value="{{$.CSRF}}">
              <input type="hidden" name="action" value="delete">
              <button class="btn ghost sm" type="submit">{{icon "trash"}}<span>刪除</span></button>
            </form>
          </div>
        </article>
      {{end}}
    </div>
  {{else}}
    <div class="empty-box">{{icon "database"}}<span>目前沒有系統或直寫共用筆記。</span></div>
  {{end}}
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "database"}}<span>已進共用層（來自使用者）</span></h2>
    <span class="badge tnum">{{len .Admin.Adopted}} 則</span>
  </div>
  <p class="card-sub">來自投稿或 promote 的共用筆記；「還原」會把它退回原擁有者的私人筆記。</p>
  {{if .Admin.Adopted}}
    <div class="note-list">
      {{range .Admin.Adopted}}
        <article class="note-item">
          <div class="note-hd">
            <span class="badge acc">@{{.Username}}</span>
            <span class="note-kind">{{.Kind}}</span>
            {{if .Key}}<span class="mono small mut">{{.Key}}</span>{{end}}
            <span class="note-meta mono tnum small mut">{{.PromotedLabel}}</span>
          </div>
          <p class="note-text clamp3">{{.Text}}</p>
          <div class="note-ft">
            <form method="post" action="/admin/notes/{{.ID}}" data-confirm="還原後這則筆記只屬於 @{{.Username}}，其他使用者的 Agent 將無法召回。">
              <input type="hidden" name="csrf" value="{{$.CSRF}}">
              <input type="hidden" name="action" value="demote">
              <button class="btn ghost sm" type="submit">還原給原作者</button>
            </form>
          </div>
        </article>
      {{end}}
    </div>
  {{else}}
    <div class="empty-box">{{icon "database"}}<span>目前沒有來自使用者的共用筆記。</span></div>
  {{end}}
</div>`)

	tmplAdminAudit = mustAppPage(adminStyle + `
{{with .Admin.Audit}}
<div class="card admin-head-card">
  <div class="admin-head-top">
    <h1 class="card-title">{{icon "activity"}}<span>稽核日誌</span></h1>
    <div class="admin-head-meta">
      <span class="badge tnum">本頁 {{len .Logs}} 筆</span>
      <a class="btn ghost sm" href="{{.ExportURL}}">{{icon "download"}}<span>匯出 CSV</span></a>
    </div>
  </div>
  <div class="admin-subnav-wrap">
    <nav class="pills subnav" aria-label="管理頁面">
      <a class="pill" href="/admin/overview">總覽</a>
      <a class="pill" href="/admin/users">使用者</a>
      <a class="pill" href="/admin/notes">共用筆記</a>
      <a class="pill is-active" href="/admin/audit" aria-current="page">稽核日誌</a>
    </nav>
    {{if .Username}}<span class="badge acc">篩選：@{{.Username}}</span>{{end}}
  </div>

  <div class="pills" role="navigation" aria-label="依類別快捷篩選" style="margin-top:.85rem">
    <a class="pill{{if eq .Kind ""}} is-active{{end}}" href="/admin/audit?{{if gt .UserID 0}}user={{.UserID}}&{{end}}{{if .Action}}action={{.Action}}&{{end}}{{if .Status}}status={{.Status}}&{{end}}{{if .IP}}ip={{.IP}}&{{end}}{{if .FromText}}from={{.FromText}}&{{end}}{{if .ToText}}to={{.ToText}}{{end}}">全部</a>
    <a class="pill{{if eq .Kind "mcp"}} is-active{{end}}" href="/admin/audit?kind=mcp{{if gt .UserID 0}}&user={{.UserID}}{{end}}{{if .Action}}&action={{.Action}}{{end}}{{if .Status}}&status={{.Status}}{{end}}{{if .IP}}&ip={{.IP}}{{end}}{{if .FromText}}&from={{.FromText}}{{end}}{{if .ToText}}&to={{.ToText}}{{end}}">MCP</a>
    <a class="pill{{if eq .Kind "auth"}} is-active{{end}}" href="/admin/audit?kind=auth{{if gt .UserID 0}}&user={{.UserID}}{{end}}{{if .Action}}&action={{.Action}}{{end}}{{if .Status}}&status={{.Status}}{{end}}{{if .IP}}&ip={{.IP}}{{end}}{{if .FromText}}&from={{.FromText}}{{end}}{{if .ToText}}&to={{.ToText}}{{end}}">登入／註冊</a>
    <a class="pill{{if eq .Kind "passkey"}} is-active{{end}}" href="/admin/audit?kind=passkey{{if gt .UserID 0}}&user={{.UserID}}{{end}}{{if .Action}}&action={{.Action}}{{end}}{{if .Status}}&status={{.Status}}{{end}}{{if .IP}}&ip={{.IP}}{{end}}{{if .FromText}}&from={{.FromText}}{{end}}{{if .ToText}}&to={{.ToText}}{{end}}">Passkey</a>
    <a class="pill{{if eq .Kind "token"}} is-active{{end}}" href="/admin/audit?kind=token{{if gt .UserID 0}}&user={{.UserID}}{{end}}{{if .Action}}&action={{.Action}}{{end}}{{if .Status}}&status={{.Status}}{{end}}{{if .IP}}&ip={{.IP}}{{end}}{{if .FromText}}&from={{.FromText}}{{end}}{{if .ToText}}&to={{.ToText}}{{end}}">Token</a>
    <a class="pill{{if eq .Kind "account"}} is-active{{end}}" href="/admin/audit?kind=account{{if gt .UserID 0}}&user={{.UserID}}{{end}}{{if .Action}}&action={{.Action}}{{end}}{{if .Status}}&status={{.Status}}{{end}}{{if .IP}}&ip={{.IP}}{{end}}{{if .FromText}}&from={{.FromText}}{{end}}{{if .ToText}}&to={{.ToText}}{{end}}">帳號設定</a>
    <a class="pill{{if eq .Kind "admin"}} is-active{{end}}" href="/admin/audit?kind=admin{{if gt .UserID 0}}&user={{.UserID}}{{end}}{{if .Action}}&action={{.Action}}{{end}}{{if .Status}}&status={{.Status}}{{end}}{{if .IP}}&ip={{.IP}}{{end}}{{if .FromText}}&from={{.FromText}}{{end}}{{if .ToText}}&to={{.ToText}}{{end}}">管理操作</a>
  </div>

  <form method="get" action="/admin/audit" class="admin-filter">
    <div class="field">
      <label class="lbl" for="aud-user">使用者 ID</label>
      <input class="ctrl mono tnum" id="aud-user" type="number" min="0" name="user" value="{{if gt .UserID 0}}{{.UserID}}{{end}}" placeholder="{{if .Username}}@{{.Username}}{{else}}全部{{end}}">
    </div>
    <div class="field">
      <label class="lbl" for="aud-kind">類別</label>
      <select class="ctrl" id="aud-kind" name="kind">
        <option value="all"{{if eq .Kind ""}} selected{{end}}>全部</option>
        <option value="mcp"{{if eq .Kind "mcp"}} selected{{end}}>MCP</option>
        <option value="auth"{{if eq .Kind "auth"}} selected{{end}}>登入／註冊</option>
        <option value="passkey"{{if eq .Kind "passkey"}} selected{{end}}>Passkey</option>
        <option value="token"{{if eq .Kind "token"}} selected{{end}}>Token</option>
        <option value="account"{{if eq .Kind "account"}} selected{{end}}>帳號設定</option>
        <option value="admin"{{if eq .Kind "admin"}} selected{{end}}>管理操作</option>
      </select>
    </div>
    <div class="field">
      <label class="lbl" for="aud-action">動作前綴</label>
      <input class="ctrl mono" id="aud-action" type="text" name="action" value="{{.Action}}" placeholder="例：user:">
    </div>
    <div class="field">
      <label class="lbl" for="aud-status">狀態</label>
      <select class="ctrl" id="aud-status" name="status">
        <option value=""{{if eq .Status ""}} selected{{end}}>全部</option>
        <option value="ok"{{if eq .Status "ok"}} selected{{end}}>成功</option>
        <option value="err"{{if eq .Status "err"}} selected{{end}}>失敗</option>
        <option value="denied"{{if eq .Status "denied"}} selected{{end}}>拒絕</option>
      </select>
    </div>
    <div class="field">
      <label class="lbl" for="aud-ip">來源 IP（精確）</label>
      <input class="ctrl mono" id="aud-ip" type="text" name="ip" value="{{.IP}}" placeholder="例：203.0.113.42">
    </div>
    <div class="field">
      <label class="lbl" for="aud-from">起（UTC+8）</label>
      <input class="ctrl mono tnum" id="aud-from" type="datetime-local" name="from" value="{{.FromText}}">
    </div>
    <div class="field">
      <label class="lbl" for="aud-to">迄（UTC+8）</label>
      <input class="ctrl mono tnum" id="aud-to" type="datetime-local" name="to" value="{{.ToText}}">
    </div>
    <div class="admin-filter-actions">
      <button class="btn" type="submit">套用篩選</button>
      <a class="btn ghost" href="/admin/audit">重設條件</a>
    </div>
  </form>
  <p class="hint">預設顯示近 24 小時（保留窗 {{.WindowDays}} 天）；cursor 分頁每頁 100 筆；CSV 匯出上限 100,000 列並寫入 <span class="mono">admin:audit:export</span> 稽核。</p>
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "shieldCheck"}}<span>查詢結果</span></h2>
    <span class="badge tnum">本頁 {{len .Logs}} 筆</span>
  </div>
  {{if .Logs}}
    <div class="admin-table-wrap" tabindex="0" role="region" aria-label="稽核日誌查詢結果">
      <table class="tbl tbl-dense admin-logs-tbl">
        <thead><tr><th>時間 (UTC+8)</th><th>使用者</th><th>類別</th><th>動作 / 工具</th><th>摘要</th><th>來源 IP</th><th>User-Agent</th><th class="col-num">耗時</th><th class="col-status">狀態</th></tr></thead>
        <tbody>
          {{range .Logs}}
            <tr>
              <td class="mono tnum mut">{{.TimeLabel}}</td>
              <td class="col-user">@{{.Username}}</td>
              <td><span class="badge">{{.KindLabel}}</span></td>
              <td class="mono col-action">{{.Action}}</td>
              <td class="small mut col-detail">{{if .Detail}}{{.Detail}}{{else}}—{{end}}</td>
              <td class="mono col-ip">{{if .IP}}{{.IP}}{{else}}—{{end}}</td>
              <td class="col-ua">{{if .UserAgent}}<span class="ua-sub small mut" title="{{.UserAgent}}">{{.UserAgent}}</span>{{else}}<span class="mut">—</span>{{end}}</td>
              <td class="mono tnum mut col-num">{{.Latency}}</td>
              <td class="col-status"><span class="badge {{.StatusClass}}">{{.StatusLabel}}</span></td>
            </tr>
          {{end}}
        </tbody>
      </table>
    </div>
    <div class="pager">
      <a class="btn ghost sm" href="{{.LatestURL}}">← 回到最新</a>
      {{if .NextURL}}
        <a class="btn ghost sm" href="{{.NextURL}}">更舊的 100 筆 →</a>
      {{else}}
        <span class="small mut">已到最舊。</span>
      {{end}}
    </div>
  {{else}}
    <div class="empty-box">{{icon "activity"}}<span>此條件下沒有日誌。</span></div>
  {{end}}
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "shield"}}<span>日誌完整性摘要（Digest Verification）</span></h2>
    <span class="badge">P2 待串接</span>
  </div>
  <div class="empty-box">{{icon "lock"}}<span>每日稽核雜湊簽章驗證將在 P2 後端摘要欄位上線後於此顯示（IP 封鎖管理亦將於 P2 就緒後啟用）。</span></div>
</div>
{{end}}`)
)

// renderPage 輸出 HTML 頁面（自動補 CSRF cookie、BaseURL 與 hash 釘選的互動腳本）。
func (s *Server) renderPage(w http.ResponseWriter, r *http.Request, status int, tmpl *template.Template, data pageData) {
	if data.CSRF == "" {
		data.CSRF = s.ensureCSRF(w, r)
	}
	if data.BaseURL == "" {
		data.BaseURL = strings.TrimRight(s.cfg.BaseURL, "/")
	}
	data.Discord = s.discordConfigured()
	data.InviteOnly = s.cfg.InviteOnly
	data.Script = template.JS(accountScript)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := tmpl.Execute(w, data); err != nil {
		s.logf("樣板輸出失敗：%v", err)
	}
}
