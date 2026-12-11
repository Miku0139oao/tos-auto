// Admin Console（P1：查得到）HTTP 層與伺服器渲染骨架。
//
// 路由全部掛在 Server.Handler()；所有 /admin 路徑經 requireAdmin：
// 未登入導向登入頁（保留 next=/admin/...），已登入但 role != admin 一律 404
// （不洩漏頁面存在性）。變更操作沿用既有表單 CSRF（雙送 cookie），並將每一次
// 管理操作寫入 user_logs(kind="admin")（設計規範 §2.2）。
package httpapi

import (
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/db"
)

// requireAdmin 是 Admin Console 的權限閘門。
func (s *Server) requireAdmin(h sessionHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, raw, ok := s.sessionUser(r)
		if !ok {
			next := url.QueryEscape(r.URL.RequestURI())
			http.Redirect(w, r, "/account/login?next="+next, http.StatusSeeOther)
			return
		}
		if u.Role != "admin" {
			http.NotFound(w, r)
			return
		}
		h(w, r, u, raw)
	}
}

// clampText 以字元數截斷使用者輸入（查詢參數用）。
func clampText(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// handleAccountAdminLegacy 是舊 /account/admin 的 301（§5）。
func (s *Server) handleAccountAdminLegacy(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/admin/overview", http.StatusMovedPermanently)
}

// handleAdminIndex 讓 /admin 直接導向總覽。
func (s *Server) handleAdminIndex(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/admin/overview", http.StatusMovedPermanently)
}

// ───────────────────────── 視圖（樣板資料） ─────────────────────────

type adminConsoleView struct {
	Page     string // overview | users | detail | audit
	Overview *adminOverviewView
	Users    []adminUserRowView
	Detail   *adminUserDetailView
	Audit    *adminAuditView
	PlanFree int64
	PlanPro  int64
}

type adminOverviewView struct {
	db.AdminOverview
	DayLabel string
	Tools    []topTool
}

type adminUserRowView struct {
	ID            int64
	Username      string
	Email         string
	Role          string
	Status        string
	Disabled      bool
	PlanLabel     string
	QuotaLabel    string
	QuotaOverride int64
	TodayCalls    int64
	NoteCount     int64
	ActiveTokens  int
	PasskeyCount  int
	LastActivity  string
	LastIP        string
	CheckupBound  bool
	CheckupSync   string
	CreatedDate   string
}

type adminTokenView struct {
	ID         int64
	Name       string
	Prefix     string
	CreatedAt  string
	ExpiresAt  string
	LastUsedAt string
	LastIP     string
	Status     string
	StateClass string
	Revoked    bool
}

type adminCheckupView struct {
	UID        int64
	Nickname   string
	State      string
	StateLabel string
	BoundAt    string
	LastSync   string
	CardKinds  int64
	Copies     int64
}

type adminUserDetailView struct {
	User           adminUserRowView
	AdminNote      string
	QuotaOverride  int64
	EffectiveQuota int64
	Tokens         []adminTokenView
	Passkeys       []passkeyView
	Checkup        *adminCheckupView
	Logs           []logView
}

type adminAuditView struct {
	Logs       []logView
	UserID     int64
	Username   string
	Kind       string
	Action     string
	Status     string
	IP         string
	FromText   string
	ToText     string
	Total      int
	NextURL    string
	LatestURL  string
	ExportURL  string
	WindowDays int
}

func adminQuotaLabel(override, effective int64) string {
	if override == -1 {
		return "無限制（override）"
	}
	if effective < 0 {
		return "無限制"
	}
	if effective == 0 {
		return "—"
	}
	label := fmt.Sprintf("%d", effective)
	if override > 0 {
		label += "（override）"
	}
	return label
}

func adminPlanLabel(plan string) string {
	if strings.EqualFold(strings.TrimSpace(plan), "pro") {
		return "Pro"
	}
	return "Free"
}

func buildAdminUserRow(u db.AdminUserInfo) adminUserRowView {
	last := "—"
	if strings.TrimSpace(u.LastActivity) != "" {
		last = shortTimestamp(u.LastActivity)
	}
	sync := ""
	if strings.TrimSpace(u.CheckupSync) != "" {
		sync = shortTimestamp(u.CheckupSync)
	}
	return adminUserRowView{
		ID:            u.ID,
		Username:      u.Username,
		Email:         u.Email,
		Role:          u.Role,
		Status:        u.Status,
		Disabled:      u.Status != "active",
		PlanLabel:     adminPlanLabel(u.Plan),
		QuotaLabel:    adminQuotaLabel(u.QuotaOverride, u.EffectiveQuota),
		QuotaOverride: u.QuotaOverride,
		TodayCalls:    u.TodayCalls,
		NoteCount:     u.NoteCount,
		ActiveTokens:  u.ActiveTokens,
		PasskeyCount:  u.PasskeyCount,
		LastActivity:  last,
		LastIP:        u.LastIP,
		CheckupBound:  u.CheckupBound,
		CheckupSync:   sync,
		CreatedDate:   shortDate(u.CreatedAt),
	}
}

func buildAdminTokenViews(list []db.AdminTokenInfo) []adminTokenView {
	out := make([]adminTokenView, 0, len(list))
	for _, t := range list {
		tv := adminTokenView{
			ID:         t.ID,
			Name:       t.Name,
			Prefix:     t.Prefix,
			CreatedAt:  shortDate(t.CreatedAt),
			LastUsedAt: shortDate(t.LastUsedAt),
			LastIP:     t.LastIP,
		}
		if t.LastUsedAt == "" {
			tv.LastUsedAt = "—"
		}
		switch {
		case t.RevokedAt != "":
			tv.Status, tv.StateClass, tv.Revoked = "已撤銷", "muted", true
		case t.ExpiresAt != "" && !expiryAfter(t.ExpiresAt, time.Now().UTC()):
			tv.Status, tv.StateClass = "已過期", "warn"
			tv.ExpiresAt = shortDate(t.ExpiresAt)
		case t.ExpiresAt != "":
			tv.Status, tv.StateClass = "有效", "ok"
			tv.ExpiresAt = shortDate(t.ExpiresAt)
		default:
			tv.Status, tv.StateClass = "有效", "ok"
			tv.ExpiresAt = "永久有效"
		}
		out = append(out, tv)
	}
	return out
}

func expiryAfter(ts string, now time.Time) bool {
	t, err := time.Parse(time.RFC3339, ts)
	return err == nil && t.After(now)
}

func buildAdminDetail(detail *db.AdminUserDetail) *adminUserDetailView {
	view := &adminUserDetailView{
		User:           buildAdminUserRow(detail.Info),
		AdminNote:      detail.Info.AdminNote,
		QuotaOverride:  detail.Info.QuotaOverride,
		EffectiveQuota: detail.Info.EffectiveQuota,
		Tokens:         buildAdminTokenViews(detail.Tokens),
		Logs:           buildLogViews(detail.Logs),
	}
	for _, p := range detail.Passkeys {
		last := shortDate(p.LastUsedAt)
		if last == "" {
			last = "尚未使用"
		}
		view.Passkeys = append(view.Passkeys, passkeyView{
			ID:             p.ID,
			Name:           p.Name,
			TransportLabel: formatTransports(p.Transport),
			CreatedAt:      shortDate(p.CreatedAt),
			LastUsedAt:     last,
		})
	}
	if ck := detail.Checkup; ck != nil {
		label := "已綁定"
		if ck.State == "expired" {
			label = "已過期"
		}
		view.Checkup = &adminCheckupView{
			UID:        ck.UID,
			Nickname:   ck.Nickname,
			State:      ck.State,
			StateLabel: label,
			BoundAt:    shortDate(ck.BoundAt),
			LastSync:   shortTimestamp(ck.LastSyncAt),
			CardKinds:  ck.CardKinds,
			Copies:     ck.Copies,
		}
	}
	return view
}

// ───────────────────────── GET /admin/overview ─────────────────────────

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	s.usage.Flush()
	day := s.now().In(sgt).Format("2006-01-02")
	stats, err := s.db.AdminOverviewStats(day)
	if err != nil {
		s.logf("管理總覽查詢失敗：%v", err)
		stats = &db.AdminOverview{}
	}
	ov := &adminOverviewView{AdminOverview: *stats, DayLabel: day}
	ov.Tools = buildTopTools(stats.TopTools)
	d := pageData{
		Title: "管理總覽", User: &u, Section: "admin-overview", IsAdmin: true,
		Admin: &adminConsoleView{Page: "overview", Overview: ov},
	}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplAdminOverview, d)
}

// ───────────────────────── GET /admin/users ─────────────────────────

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	s.usage.Flush()
	day := s.now().In(sgt).Format("2006-01-02")
	users, err := s.db.AdminListUsers(day)
	if err != nil {
		s.logf("使用者清單查詢失敗：%v", err)
	}
	free, pro, _ := s.db.PlanDefaults()
	rows := make([]adminUserRowView, 0, len(users))
	for _, it := range users {
		rows = append(rows, buildAdminUserRow(it))
	}
	d := pageData{
		Title: "使用者管理", User: &u, Section: "admin-users", IsAdmin: true,
		Admin: &adminConsoleView{Page: "users", Users: rows, PlanFree: free, PlanPro: pro},
	}
	d.Flash, d.Error = adminFlash(r)
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplAdminUsers, d)
}

// adminFlash 由 ?ok=／?err= 對照友善訊息。
func adminFlash(r *http.Request) (flash, errMsg string) {
	switch r.URL.Query().Get("ok") {
	case "plans":
		flash = "方案預設配額已更新，下一個請求即生效。"
	case "quota":
		flash = "配額覆寫已更新，下一個 MCP 請求即生效。"
	case "plan":
		flash = "使用者方案已更新。"
	case "note":
		flash = "管理員備註已儲存。"
	case "disable":
		flash = "帳號已停用，該使用者的 session 與 token 已全部失效。"
	case "enable":
		flash = "帳號已重新啟用。"
	case "revoke":
		flash = "已撤銷指定的 API Token。"
	case "revoke_all":
		flash = "已撤銷該使用者的全部 API Token。"
	case "logout":
		flash = "已強制登出該使用者的所有工作階段。"
	}
	switch r.URL.Query().Get("err") {
	case "self":
		errMsg = "不能停用自己的帳號。"
	case "notfound":
		errMsg = "找不到該使用者或對象。"
	case "quota":
		errMsg = "配額需為 -1（無限制）、0（清除）或正整數。"
	case "plans":
		errMsg = "方案預設配額需為正整數。"
	case "plan":
		errMsg = "方案只能是 free 或 pro。"
	case "revoke":
		errMsg = "找不到該 Token（可能已撤銷或屬於其他使用者）。"
	case "internal":
		errMsg = "操作失敗，請稍後再試。"
	}
	return flash, errMsg
}

// ───────────────────────── POST /admin/plans ─────────────────────────

func (s *Server) handleAdminPlansPost(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		http.Error(w, "bad request", http.StatusForbidden)
		return
	}
	free, errFree := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("free")), 10, 64)
	pro, errPro := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("pro")), 10, 64)
	if errFree != nil || errPro != nil || free < 1 || pro < 1 {
		http.Redirect(w, r, "/admin/users?err=plans", http.StatusSeeOther)
		return
	}
	if err := s.db.SetPlanDefaults(free, pro); err != nil {
		s.logf("更新方案預設配額失敗：%v", err)
		http.Redirect(w, r, "/admin/users?err=plans", http.StatusSeeOther)
		return
	}
	s.recordRequestLog(r, u.ID, "admin", "plan_defaults:set",
		fmt.Sprintf("free=%d pro=%d", free, pro), "ok", 0)
	http.Redirect(w, r, "/admin/users?ok=plans", http.StatusSeeOther)
}

// ───────────────────────── GET /admin/users/{id} ─────────────────────────

func (s *Server) handleAdminUserDetail(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	s.usage.Flush()
	day := s.now().In(sgt).Format("2006-01-02")
	detail, err := s.db.AdminUserDetail(id, day)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.logf("使用者詳情查詢失敗 user=%d：%v", id, err)
		s.renderPage(w, r, http.StatusInternalServerError, tmplMessage, pageData{
			Title: "查詢失敗", User: &u, IsAdmin: true,
			Message: "無法載入使用者資料，請稍後再試。",
		})
		return
	}
	d := pageData{
		Title: "@" + detail.Info.Username, User: &u, Section: "admin-users", IsAdmin: true,
		Admin: &adminConsoleView{Page: "detail", Detail: buildAdminDetail(detail)},
	}
	d.Flash, d.Error = adminFlash(r)
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplAdminUserDetail, d)
}

// ───────────────────────── POST /admin/users/{id} ─────────────────────────

func (s *Server) handleAdminUserPost(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	back := "/admin/users/" + strconv.FormatInt(id, 10)
	if !limitForm(w, r) || !s.checkCSRF(r) {
		http.Error(w, "bad request", http.StatusForbidden)
		return
	}
	target, err := s.auth.FindUserByID(id)
	if err != nil {
		http.Redirect(w, r, "/admin/users?err=notfound", http.StatusSeeOther)
		return
	}
	handle := "@" + target.Username
	redirectErr := func(code string) {
		http.Redirect(w, r, back+"?err="+code, http.StatusSeeOther)
	}
	audit := func(action, detail string) {
		s.recordRequestLog(r, u.ID, "admin", action, detail, "ok", 0)
	}

	switch r.PostFormValue("action") {
	case "disable", "enable":
		if target.ID == u.ID && r.PostFormValue("action") == "disable" {
			redirectErr("self")
			return
		}
		status := "active"
		if r.PostFormValue("action") == "disable" {
			status = "disabled"
		}
		if err := s.auth.SetStatus(target.ID, status); err != nil {
			s.logf("設定帳號狀態失敗：%v", err)
			redirectErr("internal")
			return
		}
		act := "user:" + r.PostFormValue("action")
		audit(act, handle)
		if status == "disabled" {
			if err := s.db.AddNotification(target.ID, "account", "帳號已停用",
				"你的帳號已被管理員停用；如有疑問請聯絡服務管理員。", "/account"); err != nil {
				s.logf("建立停用通知失敗 user=%d：%v", target.ID, err)
			}
		}
		http.Redirect(w, r, back+"?ok="+r.PostFormValue("action"), http.StatusSeeOther)

	case "revoke_token":
		tokenID, _ := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("token_id")), 10, 64)
		if tokenID <= 0 {
			redirectErr("revoke")
			return
		}
		if err := s.auth.RevokeToken(target.ID, tokenID); err != nil {
			redirectErr("revoke")
			return
		}
		audit("token:revoke", handle+" id="+strconv.FormatInt(tokenID, 10))
		http.Redirect(w, r, back+"?ok=revoke", http.StatusSeeOther)

	case "revoke_tokens":
		if err := s.auth.RevokeAllTokens(target.ID); err != nil {
			s.logf("撤銷全部 token 失敗：%v", err)
			redirectErr("internal")
			return
		}
		audit("token:revoke_all", handle)
		http.Redirect(w, r, back+"?ok=revoke_all", http.StatusSeeOther)

	case "force_logout":
		if err := s.auth.DeleteAllSessions(target.ID); err != nil {
			s.logf("強制登出失敗：%v", err)
			redirectErr("internal")
			return
		}
		audit("session:revoke", handle+" all")
		http.Redirect(w, r, back+"?ok=logout", http.StatusSeeOther)

	case "quota":
		raw := strings.TrimSpace(r.PostFormValue("quota"))
		override := int64(0)
		if raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < -1 {
				redirectErr("quota")
				return
			}
			override = v
		}
		if err := s.db.SetQuotaOverride(target.ID, override); err != nil {
			redirectErr("quota")
			return
		}
		audit("quota:set", fmt.Sprintf("%s value=%d", handle, override))
		http.Redirect(w, r, back+"?ok=quota", http.StatusSeeOther)

	case "plan":
		plan := r.PostFormValue("plan")
		if err := s.db.SetPlan(target.ID, plan); err != nil {
			redirectErr("plan")
			return
		}
		audit("plan:set", handle+" plan="+strings.ToLower(strings.TrimSpace(plan)))
		http.Redirect(w, r, back+"?ok=plan", http.StatusSeeOther)

	case "note":
		note := r.PostFormValue("note")
		if err := s.db.SetAdminNote(target.ID, note); err != nil {
			s.logf("儲存管理員備註失敗：%v", err)
			redirectErr("internal")
			return
		}
		// 備註內容屬 admin 私有資料，稽核只記長度、不記內容。
		audit("note:set", fmt.Sprintf("%s len=%d", handle, len([]rune(strings.TrimSpace(note)))))
		http.Redirect(w, r, back+"?ok=note", http.StatusSeeOther)

	default:
		s.renderPage(w, r, http.StatusBadRequest, tmplMessage, pageData{
			Title: "未知操作", User: &u, IsAdmin: true,
			Message: "無法辨識的表單動作。",
		})
	}
}

// ───────────────────────── GET /admin/audit ─────────────────────────

// adminAuditQuery 是六維度篩選（§6.1）。from/to 以 SGT 解讀（datetime-local 無時區）。
type adminAuditQuery struct {
	userID       int64
	kind, action string
	status, ip   string
	from, to     time.Time
	beforeID     int64
}

func (s *Server) parseAdminAudit(r *http.Request) adminAuditQuery {
	q := r.URL.Query()
	aq := adminAuditQuery{}
	aq.userID, _ = strconv.ParseInt(strings.TrimSpace(q.Get("user")), 10, 64)
	if aq.userID < 0 {
		aq.userID = 0
	}
	if v := strings.TrimSpace(q.Get("kind")); v != "" && v != "all" {
		switch v {
		case "mcp", "auth", "passkey", "token", "account", "admin":
			aq.kind = v
		}
	}
	aq.action = clampText(strings.TrimSpace(q.Get("action")), 64)
	if v := strings.TrimSpace(q.Get("status")); v == "ok" || v == "err" || v == "denied" {
		aq.status = v
	}
	aq.ip = clampText(strings.TrimSpace(q.Get("ip")), 64)
	loc := s.now().In(sgt)
	aq.to = loc
	aq.from = loc.Add(-24 * time.Hour)
	// 表單（datetime-local）到分鐘；內部回寫的 URL 帶秒，兩種格式都接受。
	parseAuditTime := func(v string) (time.Time, bool) {
		for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04"} {
			if t, err := time.ParseInLocation(layout, v, sgt); err == nil {
				return t, true
			}
		}
		return time.Time{}, false
	}
	if v := strings.TrimSpace(q.Get("from")); v != "" {
		if t, ok := parseAuditTime(v); ok {
			aq.from = t
		}
	}
	if v := strings.TrimSpace(q.Get("to")); v != "" {
		if t, ok := parseAuditTime(v); ok {
			aq.to = t
		}
	}
	if aq.to.Before(aq.from) {
		aq.from, aq.to = aq.to, aq.from
	}
	aq.beforeID, _ = strconv.ParseInt(strings.TrimSpace(q.Get("before")), 10, 64)
	if aq.beforeID < 0 {
		aq.beforeID = 0
	}
	return aq
}

func (aq adminAuditQuery) fromText() string { return aq.from.In(sgt).Format("2006-01-02T15:04") }
func (aq adminAuditQuery) toText() string   { return aq.to.In(sgt).Format("2006-01-02T15:04") }

// fromURL／toURL 以秒級序列化進 URL：cursor 下一頁與 CSV 匯出必須沿用同一個
// 精確時間窗；若截到分鐘，「預設 to＝now」會漏掉最後一分鐘內的列。
func (aq adminAuditQuery) fromURL() string { return aq.from.In(sgt).Format("2006-01-02T15:04:05") }
func (aq adminAuditQuery) toURL() string   { return aq.to.In(sgt).Format("2006-01-02T15:04:05") }

// values 序列化目前篩選條件；withBefore 決定是否帶 cursor。
func (aq adminAuditQuery) values(withBefore bool) url.Values {
	v := url.Values{}
	if aq.userID > 0 {
		v.Set("user", strconv.FormatInt(aq.userID, 10))
	}
	if aq.kind != "" {
		v.Set("kind", aq.kind)
	}
	if aq.action != "" {
		v.Set("action", aq.action)
	}
	if aq.status != "" {
		v.Set("status", aq.status)
	}
	if aq.ip != "" {
		v.Set("ip", aq.ip)
	}
	v.Set("from", aq.fromURL())
	v.Set("to", aq.toURL())
	if withBefore && aq.beforeID > 0 {
		v.Set("before", strconv.FormatInt(aq.beforeID, 10))
	}
	return v
}

func (s *Server) handleAdminAudit(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	s.usage.Flush()
	aq := s.parseAdminAudit(r)
	logs, err := s.db.ListUserLogsFiltered(aq.userID, aq.kind, aq.action, aq.status, aq.ip,
		aq.from, aq.to, aq.beforeID, 100)
	if err != nil {
		s.logf("稽核查詢失敗：%v", err)
	}
	view := &adminAuditView{
		Logs:       buildLogViews(logs),
		UserID:     aq.userID,
		Kind:       aq.kind,
		Action:     aq.action,
		Status:     aq.status,
		IP:         aq.ip,
		FromText:   aq.fromText(),
		ToText:     aq.toText(),
		Total:      len(logs),
		LatestURL:  "/admin/audit?" + aq.values(false).Encode(),
		ExportURL:  "/admin/audit/export.csv?" + aq.values(false).Encode(),
		WindowDays: userLogWindowDays(),
	}
	if aq.userID > 0 {
		if target, err := s.auth.FindUserByID(aq.userID); err == nil {
			view.Username = target.Username
		}
	}
	if len(logs) == 100 {
		next := aq
		next.beforeID = logs[len(logs)-1].ID
		view.NextURL = "/admin/audit?" + next.values(true).Encode()
	}
	d := pageData{
		Title: "稽核日誌", User: &u, Section: "admin-audit", IsAdmin: true,
		Admin: &adminConsoleView{Page: "audit", Audit: view},
	}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplAdminAudit, d)
}

// userLogWindowDays 與 db 層保留期一致（30 天；§2.3／§6.1）。
func userLogWindowDays() int { return 30 }

// ───────────────────────── GET /admin/audit/export.csv ─────────────────────────

// csvCell 防止試算表公式注入：以 = + - @ 開頭的儲存格前置單引號。
func csvCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}

func auditCSVTime(ts string) string {
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		return t.In(sgt).Format(time.RFC3339)
	}
	return ts
}

// handleAdminAuditExport 串流輸出 CSV（≤10 萬列；超出時以 X-Tos-Truncated 標示）。
// 匯出動作寫 user_logs(kind="admin", action="audit:export")（§2.2、§6.1）。
func (s *Server) handleAdminAuditExport(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	s.usage.Flush()
	aq := s.parseAdminAudit(r)
	const maxRows = 100000
	total, err := s.db.CountUserLogsFiltered(aq.userID, aq.kind, aq.action, aq.status, aq.ip, aq.from, aq.to)
	if err != nil {
		s.logf("稽核匯出計數失敗：%v", err)
		writeJSONError(w, http.StatusInternalServerError, "internal", "匯出失敗")
		return
	}
	fname := fmt.Sprintf("audit-%s-%s.csv",
		aq.from.In(sgt).Format("20060102-1504"), aq.to.In(sgt).Format("20060102-1504"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+fname+`"`)
	if total > maxRows {
		w.Header().Set("X-Tos-Truncated", "1")
	}
	// UTF-8 BOM：讓 Excel 正確辨識中文。
	if _, err := w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return
	}
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "ts_sgt", "user_id", "username", "kind", "action",
		"detail", "ip", "user_agent", "status", "latency_ms", "token_id"})
	n, truncated, streamErr := s.db.StreamUserLogsFiltered(aq.userID, aq.kind, aq.action, aq.status, aq.ip,
		aq.from, aq.to, maxRows, func(l db.UserLog) error {
			return cw.Write([]string{
				strconv.FormatInt(l.ID, 10),
				auditCSVTime(l.TS),
				strconv.FormatInt(l.UserID, 10),
				csvCell(l.Username),
				csvCell(l.Kind),
				csvCell(l.Action),
				csvCell(l.Detail),
				csvCell(l.IP),
				csvCell(l.UserAgent),
				csvCell(l.Status),
				strconv.FormatInt(l.LatencyMS, 10),
				strconv.FormatInt(l.TokenID, 10),
			})
		})
	cw.Flush()
	if err := cw.Error(); err == nil && streamErr != nil {
		err = streamErr
	}
	status := "ok"
	detail := fmt.Sprintf("rows=%d", n)
	if truncated || total > maxRows {
		detail += " truncated=1"
	}
	if err != nil {
		status = "err"
		s.logf("稽核匯出中斷：%v", err)
	}
	s.recordRequestLog(r, u.ID, "admin", "audit:export", detail, status, 0)
}
