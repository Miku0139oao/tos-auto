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

type adminUserView struct {
	ID           int64
	Username     string
	Role         string
	Status       string
	TodayCalls   int64
	NoteCount    int64
	ActiveTokens int
	PasskeyCount int
	LastActivity string
	LastIP       string
}

// pageData 是所有頁面共用的樣板資料。
type pageData struct {
	Title          string
	Section        string // overview | logs | tokens | recovery | delete | admin
	User           *auth.User
	UserInitial    string
	CreatedDate    string
	IsAdmin        bool
	HasPassword    bool
	DiscordLinked  bool
	CSRF           string
	Error          string
	Flash          string
	Next           string
	Invite         string
	Username       string
	Token          string
	TokenName      string
	Tokens         []tokenView
	Passkeys       []passkeyView
	PasskeyCount   int
	LogKind        string
	FilterUserID   int64
	Daily          []db.UsageDailyRow
	Logs           []logView
	Sessions       []auth.SessionInfo
	AdminUsers     []adminUserView
	Codes          []string
	BaseURL        string
	Message        string
	Discord        bool
	NoteCount      int64
	NoteBytes      int64
	NoteBytesLabel string
	TokenCount     int
	ActiveTokens   int
	TodayCalls     int64
	DailyLimit     int64
	Script         template.JS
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
      var tabs = group.querySelectorAll('[role="tab"]');
      var panels = group.querySelectorAll('[role="tabpanel"]');
      tabs.forEach(function(tab){
        tab.addEventListener('click', function(){
          var target = tab.getAttribute('aria-controls');
          tabs.forEach(function(t){ t.setAttribute('aria-selected', t === tab ? 'true' : 'false'); });
          panels.forEach(function(p){ p.hidden = (p.id !== target); });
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
            window.location.assign(res.redirect || '/account?ok=pk_added#passkeys');
          })
          .catch(function(err){
            setPkBusy(pkRegBtn, false);
            setPkMsg(pkRegMsg, pkErrorMsg(err, '建立 Passkey 失敗，請確認瀏覽器與 HTTPS 設定後重試。'));
          });
      });
    }
  });
})();`

var accountScriptHash = func() string {
	sum := sha256.Sum256([]byte(accountScript))
	return base64.StdEncoding.EncodeToString(sum[:])
}()

var accountCSP = "default-src 'none'; connect-src 'self'; style-src 'unsafe-inline'; script-src 'sha256-" + accountScriptHash + "'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'"

// brandIconURI 是品牌 App 圖示（site/static/brand-icon.png 縮至 48×48）的 data URI，
// 內嵌於每一頁的 favicon 與頂欄 BrandMark；不依賴外部檔案，自架 serve 也能正確顯示。
var brandIconURI = "data:image/png;base64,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"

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
.topbar-in{max-width:1120px;height:100%;margin:0 auto;padding:0 1.25rem;display:flex;align-items:center;justify-content:space-between;gap:1rem}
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
.btn{display:inline-flex;align-items:center;justify-content:center;gap:.45rem;min-height:38px;padding:.45rem .95rem;border-radius:8px;border:1px solid var(--acc);background:var(--acc);color:var(--acc-fg);font-size:.88rem;font-weight:500;cursor:pointer;transition:background .15s,border-color .15s,color .15s,transform .1s;text-decoration:none;white-space:nowrap}
.btn:hover{background:var(--acc-hover);border-color:var(--acc-hover)}
.btn:active{transform:translateY(1px)}
.btn.sm{min-height:32px;padding:.3rem .7rem;font-size:.8rem}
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
.alert{display:flex;align-items:flex-start;gap:.65rem;padding:.8rem 1rem;border-radius:10px;border:1px solid var(--line);margin-bottom:1.1rem;font-size:.86rem}
.alert-ic{flex-shrink:0;margin-top:.15rem}
.alert.err{background:var(--err-tint);border-color:color-mix(in srgb,var(--err) 40%,transparent);color:var(--err-text)}
.alert.ok{background:var(--ok-tint);border-color:color-mix(in srgb,var(--ok) 40%,transparent);color:var(--ok-text)}
.alert.warn{background:var(--warn-tint);border-color:color-mix(in srgb,var(--warn) 42%,transparent);color:var(--warn-text)}
.alert[hidden]{display:none}
.empty-box{display:flex;align-items:center;gap:.65rem;margin-top:.85rem;padding:.85rem 1rem;border-radius:10px;border:1px dashed var(--line);background:var(--card-2);color:var(--mut);font-size:.86rem}
.empty-box svg{color:var(--acc-text);flex-shrink:0}
.form-row .btn{min-height:40px;width:100%}

/* Main Containers */
.page{max-width:1120px;margin:0 auto;padding:1.75rem 1.25rem 3.5rem}
.shell{display:grid;grid-template-columns:300px minmax(0,1fr);gap:1.5rem;align-items:start}
.rail{position:sticky;top:84px;display:flex;flex-direction:column;gap:1rem}
.work{display:flex;flex-direction:column;gap:1.25rem;min-width:0}
.auth-wrap{max-width:460px;margin:1.75rem auto 0}

/* Cards */
.card{background:var(--card);border:1px solid var(--line);border-radius:12px;padding:1.25rem 1.35rem;box-shadow:var(--shadow)}
.card-hd{display:flex;align-items:flex-start;justify-content:space-between;gap:.75rem;margin-bottom:.85rem;flex-wrap:wrap}
.card-title{display:flex;align-items:center;gap:.55rem;margin:0;font-size:1.05rem;font-weight:600;letter-spacing:-.01em}
.card-title svg{color:var(--acc-text);flex-shrink:0}
.card-sub{margin:.2rem 0 0;color:var(--mut);font-size:.88rem}
.card-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:1.25rem}
.divider{border:0;border-top:1px solid var(--line);margin:1.1rem 0}
.or-sep{display:flex;align-items:center;gap:.75rem;margin:1rem 0;color:var(--mut);font-size:.8rem}
.or-sep::before,.or-sep::after{content:"";flex:1;height:1px;background:var(--line)}

/* Identity Rail */
.id-top{display:flex;align-items:center;gap:.85rem}
.avatar{display:grid;place-items:center;width:44px;height:44px;border-radius:10px;background:var(--acc-tint);border:1px solid color-mix(in srgb,var(--acc) 35%,transparent);color:var(--acc-text);font-weight:700;font-size:1.05rem;flex-shrink:0}
.id-name{margin:0;font-size:1.05rem;font-weight:600;line-height:1.25;word-break:break-word}
.id-mail{margin:.15rem 0 0;font-size:.82rem;color:var(--mut);word-break:break-all}
.badges{display:flex;flex-wrap:wrap;gap:.45rem;margin-top:.85rem}
.badge{display:inline-flex;align-items:center;gap:.35rem;padding:.2rem .55rem;border-radius:999px;font-size:.8rem;font-weight:500;border:1px solid var(--line);background:var(--card-2);color:var(--mut);white-space:nowrap;flex-shrink:0}
.badge.acc{background:var(--acc-tint);border-color:color-mix(in srgb,var(--acc) 35%,transparent);color:var(--acc-text)}
.badge.ok{background:var(--ok-tint);border-color:color-mix(in srgb,var(--ok) 35%,transparent);color:var(--ok-text)}
.badge.warn{background:var(--warn-tint);border-color:color-mix(in srgb,var(--warn) 35%,transparent);color:var(--warn-text)}
.badge.err{background:var(--err-tint);border-color:color-mix(in srgb,var(--err) 35%,transparent);color:var(--err-text)}
.pills{display:flex;flex-wrap:wrap;gap:.4rem;margin:.6rem 0 .25rem}
.pill{display:inline-flex;align-items:center;padding:.3rem .68rem;border-radius:999px;border:1px solid var(--line);background:var(--card-2);color:var(--mut);font-size:.8rem;font-weight:500;transition:background .15s,color .15s,border-color .15s}
.pill:hover{color:var(--fg);border-color:var(--mut)}
.pill.is-active{background:var(--acc-tint);border-color:color-mix(in srgb,var(--acc) 35%,transparent);color:var(--acc-text)}

/* Quotas */
.quota-list{display:flex;flex-direction:column;gap:.8rem;margin-top:.25rem}
.quota-row{display:flex;flex-direction:column;gap:.3rem}
.quota-hd{display:flex;align-items:center;justify-content:space-between;font-size:.82rem}
.quota-lbl{display:inline-flex;align-items:center;gap:.38rem;color:var(--mut)}
progress.meter{width:100%;height:6px;border:0;border-radius:999px;overflow:hidden;background:var(--line);appearance:none}
progress.meter::-webkit-progress-bar{background:var(--line);border-radius:999px}
progress.meter::-webkit-progress-value{background:var(--acc);border-radius:999px}
progress.meter::-moz-progress-bar{background:var(--acc);border-radius:999px}

/* Rail Nav */
.rail-nav{display:flex;flex-direction:column;gap:.25rem;padding:.5rem}
.rail-link{display:flex;align-items:center;gap:.6rem;padding:.58rem .75rem;border-radius:8px;font-size:.86rem;color:var(--mut);transition:background .15s,color .15s}
.rail-link:hover{background:var(--card-2);color:var(--fg)}
.rail-link.is-active{background:var(--acc-tint);color:var(--acc-text);font-weight:500}
.rail-link.is-danger:hover{background:var(--err-tint);color:var(--err-text)}
.rail-link.is-danger.is-active{background:var(--err-tint);color:var(--err-text)}

/* Forms */
.field{margin-top:.85rem}
.field:first-child{margin-top:0}
label.lbl{display:block;margin-bottom:.35rem;font-size:.86rem;font-weight:500;color:var(--fg)}
.hint{margin:.3rem 0 0;font-size:.8rem;color:var(--mut)}
input.ctrl,select.ctrl{width:100%;min-height:40px;padding:.5rem .75rem;border-radius:8px;border:1px solid var(--line);background:var(--input);color:var(--fg);transition:border-color .15s,box-shadow .15s}
input.ctrl:hover,select.ctrl:hover{border-color:color-mix(in srgb,var(--mut) 60%,var(--line))}
input.ctrl:focus,select.ctrl:focus{outline:none;border-color:var(--acc);box-shadow:0 0 0 3px color-mix(in srgb,var(--ring) 35%,transparent)}
.form-row{display:grid;grid-template-columns:1fr 190px;gap:.75rem;align-items:end}
.row{display:flex;flex-wrap:wrap;gap:.6rem;align-items:center}

/* Code & Endpoint */
.endpoint-bar{display:flex;align-items:center;justify-content:space-between;gap:.75rem;padding:.65rem .85rem;border-radius:10px;border:1px solid var(--line);background:var(--card-2);flex-wrap:wrap}
.endpoint-url{font-family:var(--mono);font-size:.86rem;word-break:break-all}
pre.code{margin:0;padding:.9rem 1rem;border-radius:10px;border:1px solid var(--line);background:var(--card-2);font-family:var(--mono);font-size:.82rem;line-height:1.55;overflow-x:auto;white-space:pre-wrap;overflow-wrap:anywhere;word-break:normal}
.code-wrap{position:relative;margin-top:.65rem}
.code-head{display:flex;align-items:center;justify-content:space-between;gap:.5rem;margin-bottom:.4rem}

/* Tabs */
.tabs{display:flex;flex-wrap:wrap;gap:.35rem;margin:1rem 0 .65rem;padding:.25rem;border-radius:10px;background:var(--card-2);border:1px solid var(--line)}
.tab{flex:1 1 auto;padding:.4rem .65rem;border:0;border-radius:7px;background:transparent;color:var(--mut);font-size:.82rem;font-weight:500;cursor:pointer;transition:background .15s,color .15s;white-space:nowrap}
.tab:hover{color:var(--fg)}
.tab[aria-selected="true"]{background:var(--card);color:var(--fg);box-shadow:var(--shadow)}

/* Tables */
.table-wrap{overflow-x:auto;margin-top:.6rem;scrollbar-width:thin;scrollbar-color:var(--line) transparent}
table.tbl{width:100%;border-collapse:collapse;font-size:.82rem}
table.tbl th,table.tbl td{padding:.55rem .45rem;border-bottom:1px solid var(--line);text-align:left;vertical-align:middle;white-space:nowrap}
table.tbl th{font-size:.8rem;font-weight:500;color:var(--mut);white-space:nowrap}
table.tbl tr:last-child td{border-bottom:0}

/* Codes grid */
.codes-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:.55rem;margin:1rem 0}
.code-cell{padding:.6rem .75rem;border-radius:8px;border:1px solid var(--line);background:var(--card-2);font-family:var(--mono);font-size:.92rem;text-align:center;letter-spacing:.05em}
.sr-only-pre{position:absolute;left:-9999px;width:1px;height:1px;overflow:hidden}

/* Auth header */
.auth-hd{display:flex;align-items:center;gap:.75rem;margin-bottom:1rem}
.auth-icon{display:grid;place-items:center;width:40px;height:40px;border-radius:10px;background:var(--acc-tint);border:1px solid color-mix(in srgb,var(--acc) 30%,transparent);color:var(--acc-text);flex-shrink:0}
.auth-hd h1{margin:0;font-size:1.25rem;letter-spacing:-.01em}
.auth-foot{margin-top:1.1rem;padding-top:1rem;border-top:1px solid var(--line);display:flex;flex-wrap:wrap;justify-content:space-between;gap:.5rem;font-size:.85rem;color:var(--mut)}
.auth-foot a{color:var(--acc-text);font-weight:500}
.auth-foot a:hover{text-decoration:underline;text-underline-offset:3px}

/* Responsive */
@media (max-width: 880px){
  .shell{grid-template-columns:1fr}
  .rail{position:static}
  .card-grid{grid-template-columns:1fr}
  .form-row{grid-template-columns:1fr}
}
@media (max-width: 560px){
  .home-text{display:none}
  .user-pill{display:none}
  .codes-grid{grid-template-columns:1fr}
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
  <div class="card">
    <div class="id-top">
      <div class="avatar" aria-hidden="true">{{.UserInitial}}</div>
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
    <hr class="divider">
    <div class="quota-list">
      <div class="quota-row">
        <div class="quota-hd">
          <span class="quota-lbl">{{icon "activity"}}<span>今日呼叫</span></span>
          <span class="mono tnum small">{{fmtInt .TodayCalls}} / {{fmtInt .DailyLimit}}</span>
        </div>
        <progress class="meter" value="{{clampMax .TodayCalls .DailyLimit}}" max="{{.DailyLimit}}" aria-label="今日 MCP 呼叫配額"></progress>
      </div>
      <div class="quota-row">
        <div class="quota-hd">
          <span class="quota-lbl">{{icon "database"}}<span>私人筆記</span></span>
          <span class="mono tnum small">{{fmtInt .NoteCount}} / 1,000</span>
        </div>
        <progress class="meter" value="{{clampMax .NoteCount 1000}}" max="1000" aria-label="私人筆記則數配額"></progress>
      </div>
      <div class="quota-row">
        <div class="quota-hd">
          <span class="quota-lbl">{{icon "database"}}<span>筆記容量</span></span>
          <span class="mono tnum small">{{.NoteBytesLabel}} / 2 MiB</span>
        </div>
        <progress class="meter" value="{{clampMax .NoteBytes 2097152}}" max="2097152" aria-label="私人筆記容量配額"></progress>
      </div>
      <div class="quota-row">
        <div class="quota-hd">
          <span class="quota-lbl">{{icon "key"}}<span>有效 Token</span></span>
          <span class="mono tnum small">{{.ActiveTokens}} 個</span>
        </div>
      </div>
      <div class="quota-row">
        <div class="quota-hd">
          <span class="quota-lbl">{{icon "passkey"}}<span>Passkey</span></span>
          <span class="mono tnum small">{{.PasskeyCount}} 組</span>
        </div>
      </div>
    </div>
  </div>

  <nav class="card rail-nav" aria-label="帳號管理選單">
    <a class="rail-link{{if eq .Section "overview"}} is-active{{end}}" href="/account"{{if eq .Section "overview"}} aria-current="page"{{end}}>{{icon "terminal"}}<span>總覽與連線</span></a>
    <a class="rail-link{{if eq .Section "logs"}} is-active{{end}}" href="/account/logs"{{if eq .Section "logs"}} aria-current="page"{{end}}>{{icon "activity"}}<span>使用紀錄與日誌</span></a>
    <a class="rail-link{{if eq .Section "tokens"}} is-active{{end}}" href="/account/tokens"{{if eq .Section "tokens"}} aria-current="page"{{end}}>{{icon "key"}}<span>API Token 管理</span></a>
    <a class="rail-link{{if eq .Section "recovery"}} is-active{{end}}" href="/account/recovery"{{if eq .Section "recovery"}} aria-current="page"{{end}}>{{icon "shield"}}<span>恢復碼</span></a>
    <a class="rail-link" href="/account/export">{{icon "download"}}<span>匯出個人筆記 (JSON)</span></a>
    {{if .IsAdmin}}
      <a class="rail-link{{if eq .Section "admin"}} is-active{{end}}" href="/account/admin"{{if eq .Section "admin"}} aria-current="page"{{end}}>{{icon "shieldCheck"}}<span>全站使用日誌</span></a>
    {{end}}
    <a class="rail-link is-danger{{if eq .Section "delete"}} is-active{{end}}" href="/account/delete"{{if eq .Section "delete"}} aria-current="page"{{end}}>{{icon "trash"}}<span>刪除帳號</span></a>
  </nav>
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
    <p class="mut" style="margin:.5rem 0 0;font-size:.82rem">尚未建立 Passkey？請先以密碼或 Discord 登入，於帳號中心「Passkey 無密碼登入」新增。</p>
    <div id="pk-login-msg" class="alert err" role="alert" style="margin-top:.75rem;margin-bottom:0" hidden><span class="alert-ic">{{icon "alertCircle"}}</span><span data-pk-text></span></div>
    {{if .Discord}}
      <a class="btn discord" href="/oauth/discord/start?purpose=login" style="width:100%;margin-top:.6rem">{{icon "discord"}}<span>以 Discord 登入</span></a>
    {{end}}
    <div class="auth-foot">
      <a href="/account/reset">以恢復碼重設密碼</a>
      <span>尚未有帳號？<a href="/account/register">邀請碼註冊</a></span>
    </div>
  </div>
</div>`)

	tmplRegister = mustPage(`
<div class="auth-wrap">
  <div class="card">
    <div class="auth-hd">
      <div class="auth-icon">{{icon "userPlus"}}</div>
      <div>
        <h1>以邀請碼註冊</h1>
        <p class="card-sub">本服務採邀請制；註冊完成會立即顯示 8 組一次性恢復碼</p>
      </div>
    </div>
    <form method="post" action="/account/register">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <div class="field">
        <label class="lbl" for="reg-invite">邀請碼</label>
        <input class="ctrl mono" id="reg-invite" type="text" name="invite" value="{{.Invite}}" autocomplete="off" placeholder="例：7A9K2M..." required>
      </div>
      {{if .Discord}}
        <div class="field" style="margin-top:.75rem">
          <a id="discord-reg-link" class="btn discord" href="/oauth/discord/start?purpose=register&invite={{.Invite}}" style="width:100%">{{icon "discord"}}<span>使用 Discord 快速註冊</span></a>
          <p class="hint">輸入上方邀請碼後，可用已驗證 email 的 Discord 帳號直接建帳。</p>
        </div>
        <hr class="divider">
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
        <button class="btn" type="submit" style="width:100%">{{icon "userPlus"}}<span>建立帳號</span></button>
      </div>
    </form>
    <div class="auth-foot">
      <span>已有帳號？<a href="/account/login">前往登入</a></span>
    </div>
  </div>
</div>`)

	tmplAccount = mustAppPage(`
<div class="card" data-tabs>
  <div class="card-hd">
    <h1 class="card-title">{{icon "terminal"}}<span>MCP 連線端點與 Client 設定</span></h1>
    <span class="badge ok">服務中</span>
  </div>
  <p class="card-sub" style="margin-bottom:.85rem">支援 Streamable HTTP（stateless）；請先到 Token 管理頁建立 bearer token</p>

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
    目前提供 {{if .IsAdmin}}20 個管理員工具{{else}}15 個查詢與記憶工具{{end}}；私人筆記與其他使用者完全隔離，共用知識層唯讀。攻略圖卡生成與個人背包健檢僅於本機版 <span class="mono">tos-tool</span> 提供。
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
</div>`)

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
              <td class="mono tnum mut">{{.CreatedAt}}</td>
              <td class="mono tnum mut">{{.ExpiresAt}}</td>
              <td class="mono tnum mut">{{if .LastUsedAt}}{{.LastUsedAt}}{{else}}—{{end}}</td>
              <td><span class="badge {{.StateClass}}">{{.Status}}</span></td>
              <td style="text-align:right">
                {{if .Active}}
                  <form method="post" action="/account/tokens" style="margin:0">
                    <input type="hidden" name="csrf" value="{{$.CSRF}}">
                    <input type="hidden" name="action" value="revoke">
                    <input type="hidden" name="id" value="{{.ID}}">
                    <button class="btn danger sm" type="submit">撤銷</button>
                  </form>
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
  <div><strong>請立即保存這 {{len .Codes}} 組恢復碼</strong>：每組僅可使用一次；舊恢復碼已全數作廢，離開後不再顯示。</div>
</div>

<div class="card">
  <div class="card-hd">
    <div>
      <h1 class="card-title">{{icon "shieldCheck"}}<span>帳號恢復碼</span></h1>
      <p class="card-sub">忘記密碼時可於 /account/reset 搭配使用者名稱或 email 重設密碼</p>
    </div>
    <button type="button" class="btn ghost sm copy-btn" data-copy-target="#recovery-codes-raw">
      <span class="cpy-i">{{icon "copy"}}</span><span class="chk-i">{{icon "check"}}</span>
      <span data-copy-label>複製全部</span>
    </button>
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
      <p class="card-sub">因 v1 不寄送重設電子郵件，恢復碼是忘記密碼時唯一自助找回管道</p>
    </div>
  </div>
  <p class="small mut">點擊下方按鈕會產生全新的 8 組 12 字元恢復碼（Crockford Base32），並立即作廢過去尚未使用的舊碼。</p>
  <form method="post" action="/account/recovery" style="margin-top:1rem">
    <input type="hidden" name="csrf" value="{{.CSRF}}">
    <div class="row">
      <button class="btn" type="submit">{{icon "shieldCheck"}}<span>重新產生 8 組恢復碼</span></button>
      <a class="btn ghost" href="/account">返回總覽</a>
    </div>
  </form>
</div>`)

	tmplLogs = mustAppPage(`
<div class="card">
  <div class="card-hd">
    <h1 class="card-title">{{icon "activity"}}<span>近 14 日 MCP 呼叫量</span></h1>
    <span class="badge tnum">今日 {{fmtInt .TodayCalls}} / {{fmtInt .DailyLimit}}</span>
  </div>
  <p class="card-sub">以 UTC+8 日界統計你的 API token 每日總呼叫數（含錯誤與限流檢查後之請求）。</p>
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
    <h2 class="card-title">{{icon "shield"}}<span>作用中登入工作階段</span></h2>
    <span class="badge tnum">{{len .Sessions}} 個</span>
  </div>
  <p class="card-sub">目前尚未過期的網頁 session（含來源 IP 與瀏覽器 User-Agent；修改或重設密碼時會自動全部撤銷）。</p>
  {{if .Sessions}}
    <div class="table-wrap">
      <table class="tbl">
        <thead>
          <tr><th>建立 (UTC+8)</th><th>到期 (UTC+8)</th><th>來源 IP</th><th>裝置 / User-Agent</th></tr>
        </thead>
        <tbody>
          {{range .Sessions}}
            <tr>
              <td class="mono tnum mut">{{.CreatedAt}}</td>
              <td class="mono tnum mut">{{.ExpiresAt}}</td>
              <td class="mono">{{if .IP}}{{.IP}}{{else}}—{{end}}</td>
              <td class="small mut" style="max-width:280px;overflow:hidden;text-overflow:ellipsis">{{if .UserAgent}}{{.UserAgent}}{{else}}—{{end}}</td>
            </tr>
          {{end}}
        </tbody>
      </table>
    </div>
  {{else}}
    <div class="empty-box">{{icon "shield"}}<span>目前查無作用中工作階段。</span></div>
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

	tmplAdmin = mustAppPage(`
<div class="card">
  <div class="card-hd">
    <h1 class="card-title">{{icon "shieldCheck"}}<span>全站帳號概況（管理員）</span></h1>
    <span class="badge tnum">共 {{len .AdminUsers}} 位使用者</span>
  </div>
  <p class="card-sub">檢視每位使用者的今日 MCP 用量、私人筆記數、有效 Token／Passkey 與最近來源 IP；點選帳號可篩選下方日誌。</p>
  <div class="table-wrap">
    <table class="tbl">
      <thead>
        <tr><th>帳號</th><th>角色</th><th>狀態</th><th>今日呼叫</th><th>私人筆記</th><th>Token</th><th>Passkey</th><th>最近活動</th><th>最近來源 IP</th></tr>
      </thead>
      <tbody>
        {{range .AdminUsers}}
          <tr>
            <td><a href="/account/admin?user={{.ID}}{{if ne $.LogKind "all"}}&kind={{$.LogKind}}{{end}}" style="color:var(--acc-text);font-weight:600">@{{.Username}}</a></td>
            <td>{{if eq .Role "admin"}}<span class="badge acc">admin</span>{{else}}<span class="badge">user</span>{{end}}</td>
            <td>{{if eq .Status "active"}}<span class="badge ok">啟用</span>{{else}}<span class="badge err">停用</span>{{end}}</td>
            <td class="mono tnum">{{fmtInt .TodayCalls}}</td>
            <td class="mono tnum">{{fmtInt .NoteCount}}</td>
            <td class="mono tnum">{{.ActiveTokens}}</td>
            <td class="mono tnum">{{.PasskeyCount}}</td>
            <td class="mono tnum mut">{{.LastActivity}}</td>
            <td class="mono">{{if .LastIP}}{{.LastIP}}{{else}}—{{end}}</td>
          </tr>
        {{end}}
      </tbody>
    </table>
  </div>
</div>

<div class="card">
  <div class="card-hd">
    <h2 class="card-title">{{icon "activity"}}<span>全站活動與 IP 稽核日誌</span></h2>
    <span class="badge tnum">最新 {{len .Logs}} 筆</span>
  </div>
  <div class="pills" role="navigation" aria-label="篩選全站日誌">
    <a class="pill{{if eq .LogKind "all"}} is-active{{end}}" href="/account/admin{{if gt .FilterUserID 0}}?user={{.FilterUserID}}{{end}}">全部</a>
    <a class="pill{{if eq .LogKind "mcp"}} is-active{{end}}" href="/account/admin?kind=mcp{{if gt .FilterUserID 0}}&user={{.FilterUserID}}{{end}}">MCP</a>
    <a class="pill{{if eq .LogKind "auth"}} is-active{{end}}" href="/account/admin?kind=auth{{if gt .FilterUserID 0}}&user={{.FilterUserID}}{{end}}">登入／註冊</a>
    <a class="pill{{if eq .LogKind "passkey"}} is-active{{end}}" href="/account/admin?kind=passkey{{if gt .FilterUserID 0}}&user={{.FilterUserID}}{{end}}">Passkey</a>
    <a class="pill{{if eq .LogKind "token"}} is-active{{end}}" href="/account/admin?kind=token{{if gt .FilterUserID 0}}&user={{.FilterUserID}}{{end}}">Token</a>
    <a class="pill{{if eq .LogKind "account"}} is-active{{end}}" href="/account/admin?kind=account{{if gt .FilterUserID 0}}&user={{.FilterUserID}}{{end}}">帳號設定</a>
    {{if gt .FilterUserID 0}}
      <a class="pill" href="/account/admin{{if ne .LogKind "all"}}?kind={{.LogKind}}{{end}}">清除使用者篩選</a>
    {{end}}
  </div>
  {{if .Logs}}
    <div class="table-wrap">
      <table class="tbl">
        <thead>
          <tr><th>時間 (UTC+8)</th><th>使用者</th><th>類別</th><th>動作 / 工具</th><th>摘要</th><th>來源 IP</th><th>耗時</th><th>狀態</th></tr>
        </thead>
        <tbody>
          {{range .Logs}}
            <tr>
              <td class="mono tnum mut">{{.TimeLabel}}</td>
              <td><span style="font-weight:500">@{{.Username}}</span></td>
              <td><span class="badge">{{.KindLabel}}</span></td>
              <td class="mono">{{.Action}}</td>
              <td class="small mut" style="max-width:150px;overflow:hidden;text-overflow:ellipsis">{{if .Detail}}{{.Detail}}{{else}}—{{end}}</td>
              <td class="mono">{{if .IP}}{{.IP}}{{else}}—{{end}}</td>
              <td class="mono tnum mut">{{.Latency}}</td>
              <td><span class="badge {{.StatusClass}}">{{.StatusLabel}}</span></td>
            </tr>
          {{end}}
        </tbody>
      </table>
    </div>
  {{else}}
    <div class="empty-box">{{icon "activity"}}<span>尚無符合條件的全站日誌。</span></div>
  {{end}}
</div>`)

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
	data.Script = template.JS(accountScript)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := tmpl.Execute(w, data); err != nil {
		s.logf("樣板輸出失敗：%v", err)
	}
}
