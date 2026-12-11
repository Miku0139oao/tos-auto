// 健檢中心綁定：帳號中心以 UID＋遊戲內活動驗證碼換取 token 後，伺服器只保存
// AES-256-GCM 密文；背包快照（checkup_players／checkup_cards）供 MCP 工具與
// 帳號中心頁面使用。驗證碼只用一次、不落地、不寫日誌。
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/checkup"
	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/secure"
)

// checkupSyncInterval：背包快照超過此時間才在開頁／呼叫工具時嘗試更新。
const checkupSyncInterval = 12 * time.Hour

// newCheckupClient 建立健檢中心 API 客戶端；測試可覆寫為指向 httptest 伺服器。
var newCheckupClient = checkup.NewClient

// checkupKey 回傳健檢 token 的加密金鑰（由 StateKey 派生）。
func (s *Server) checkupKey() []byte {
	return secure.DeriveKey(s.cfg.StateKey, "checkup-token")
}

// checkupNeedsSync 判斷綁定是否該嘗試更新。
func checkupNeedsSync(b *db.CheckupBinding) bool {
	if b == nil || b.TokenState == "expired" {
		return false
	}
	if strings.TrimSpace(b.LastSyncAt) == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, b.LastSyncAt)
	if err != nil {
		return true
	}
	return time.Since(t) >= checkupSyncInterval
}

// syncCheckup 匯入背包快照。官方 token 可直接用於 getUserProfile；newTokenAuth
// 則是一次性交換——換發後拿到的 token 再拿去 newTokenAuth 會被回
// Incorrect auth.。因此先用既有 token 直接抓資料，只有被拒時才嘗試換發一次
// （涵蓋尚未交換過的舊格式 token）；兩次都被拒才標記 expired。
func (s *Server) syncCheckup(ctx context.Context, b *db.CheckupBinding) (*checkup.ImportSummary, error) {
	token, err := secure.Open(s.checkupKey(), b.TokenEnc)
	if err != nil {
		_ = s.db.MarkCheckupExpired(b.UserID, "已儲存的驗證已無法解密，請重新綁定")
		return nil, errors.New("驗證資料無法解密，請重新綁定健檢中心")
	}
	client := newCheckupClient()
	client.Token = token
	im := &checkup.Importer{DB: s.db, Client: client}

	sum, err := im.Import(ctx, b.UID)
	if err != nil && checkup.IsAuthError(err) {
		if _, nerr := client.NewTokenAuth(ctx, token); nerr != nil {
			if checkup.IsAuthError(nerr) {
				_ = s.db.MarkCheckupExpired(b.UserID, "驗證碼已失效，請重新輸入")
				s.logf("健檢同步：驗證已失效（user=%d），標記為 expired：%v", b.UserID, nerr)
				return nil, errors.New("驗證碼已失效，請到帳號中心重新輸入")
			}
			s.logf("健檢同步：換發 token 失敗（user=%d）：%v", b.UserID, nerr)
			return nil, fmt.Errorf("向健檢中心換發驗證失敗：%w", nerr)
		}
		// NewTokenAuth 成功後 client.Token 已是新 token。
		sum, err = im.Import(ctx, b.UID)
		if err != nil && checkup.IsAuthError(err) {
			_ = s.db.MarkCheckupExpired(b.UserID, "驗證碼已失效，請重新輸入")
			s.logf("健檢同步：換發後仍被拒（user=%d），標記為 expired：%v", b.UserID, err)
			return nil, errors.New("驗證碼已失效，請到帳號中心重新輸入")
		}
	}
	if err != nil {
		s.logf("健檢同步：匯入背包失敗（user=%d uid=%d）：%v", b.UserID, b.UID, err)
		return nil, err
	}
	var enc []byte
	if t := client.Token; t != "" && t != token {
		if blob, serr := secure.Seal(s.checkupKey(), t); serr == nil {
			enc = blob
		}
	}
	syncAt := sum.FetchedAt
	if syncAt == "" {
		syncAt = s.now().UTC().Format(time.RFC3339)
	}
	_ = s.db.MarkCheckupSyncOK(b.UserID, enc, syncAt)
	return sum, nil
}

// handleCheckup 顯示健檢綁定與背包摘要；超過 12 小時未同步會隨選更新（失敗不阻塞頁面）。
func (s *Server) handleCheckup(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	b, _ := s.db.GetCheckupBinding(u.ID)
	d := pageData{
		Title:   "健檢中心",
		User:    &u,
		Section: "checkup",
	}
	if b != nil && b.UserID > 0 && checkupNeedsSync(b) && s.checkupMu.TryLock() {
		// TryLock：已有同步在跑時直接跳過本次，避免頁面互相排隊卡住。
		// 重新讀取，避免等鎖期間已被其他請求更新。
		if fresh, err := s.db.GetCheckupBinding(u.ID); err == nil && checkupNeedsSync(fresh) {
			ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
			_, _ = s.syncCheckup(ctx, fresh)
			cancel()
		}
		s.checkupMu.Unlock()
		// 重讀時綁定可能已在同步期間被解除（另一分頁 unbind／刪帳），
		// 或查詢暫時失敗；b 可能是 nil，交由下方 b != nil 防護處理。
		b, _ = s.db.GetCheckupBinding(u.ID)
	}
	if b != nil && b.UserID > 0 {
		d.CheckupBound = true
		d.CheckupUID = b.UID
		d.CheckupState = b.TokenState
		d.CheckupLastError = b.LastError
		d.CheckupBoundAt = shortTimestamp(b.BoundAt)
		d.CheckupLastSync = shortTimestamp(b.LastSyncAt)
		if prof, err := s.db.CheckupProfile(b.UID); err == nil {
			d.CheckupNickname = prof.Player.Nickname
			d.CheckupCardCount = len(prof.Cards)
			d.CheckupCopyCount = prof.Copies
			for _, c := range prof.Cards {
				if c.LevelMax {
					d.CheckupLevelMax++
				}
			}
			d.CheckupCardsUpdated = shortTimestamp(prof.Player.CardsUpdatedAt)
		}
	}
	switch r.URL.Query().Get("ok") {
	case "bound":
		d.Flash = "健檢中心綁定成功，背包已匯入。"
	case "synced":
		d.Flash = "背包快照已更新。"
	case "unbound":
		d.Flash = "已解除健檢中心綁定，伺服器上的驗證資料已刪除。"
	}
	switch r.URL.Query().Get("err") {
	case "login":
		d.Error = "綁定失敗：UID 或活動驗證碼不正確、或驗證碼已過期。請在遊戲內重新取得驗證碼後再試。"
	case "import":
		d.Error = "綁定成功，但背包匯入失敗；系統會在下次開啟頁面時自動重試。"
	case "sync":
		d.Error = "更新失敗；既有快照仍可使用。若驗證已失效，請重新輸入活動驗證碼。"
	case "rate":
		d.Error = "操作過於頻繁，請稍後再試。"
	}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplCheckup, d)
}

// handleCheckupPost：bind（UID＋驗證碼）、sync（立即更新）、unbind（解除綁定）。
func (s *Server) handleCheckupPost(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	if !limitForm(w, r) || !s.checkCSRF(r) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ip := s.clientIP(r)
	action := r.PostFormValue("action")
	switch action {
	case "bind":
		// 登入嘗試限流：5/分/IP＋5/分/使用者（驗證碼一次性，避免代猜）。
		if !s.limiter.Allow("checkup-bind-ip:"+ip, 5.0/60, 5) ||
			!s.limiter.Allow("checkup-bind:"+strconv.FormatInt(u.ID, 10), 5.0/60, 5) {
			w.Header().Set("Retry-After", "60")
			http.Redirect(w, r, "/account/checkup?err=rate", http.StatusSeeOther)
			return
		}
		uid, _ := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("uid")), 10, 64)
		code := strings.TrimSpace(r.PostFormValue("auth"))
		if uid <= 0 || code == "" {
			http.Redirect(w, r, "/account/checkup?err=login", http.StatusSeeOther)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		client := newCheckupClient()
		res, err := client.Login(ctx, uid, code)
		// 驗證碼用過即丟：不論成敗都不保留、不記錄。
		if err != nil {
			s.logf("健檢綁定登入失敗（uid=%d）", uid)
			http.Redirect(w, r, "/account/checkup?err=login", http.StatusSeeOther)
			return
		}
		enc, err := secure.Seal(s.checkupKey(), res.Token)
		if err != nil {
			s.logf("健檢 token 加密失敗：%v", err)
			http.Redirect(w, r, "/account/checkup?err=import", http.StatusSeeOther)
			return
		}
		sum, ierr := (&checkup.Importer{DB: s.db, Client: client}).Import(ctx, uid)
		syncAt := ""
		if ierr == nil && sum != nil {
			syncAt = sum.FetchedAt
		}
		if err := s.db.SaveCheckupBinding(u.ID, uid, enc, s.now().UTC().Format(time.RFC3339), syncAt); err != nil {
			s.logf("儲存健檢綁定失敗：%v", err)
			http.Redirect(w, r, "/account/checkup?err=import", http.StatusSeeOther)
			return
		}
		s.recordRequestLog(r, u.ID, "account", "checkup:bind", "uid="+strconv.FormatInt(uid, 10), "ok", 0)
		if ierr != nil {
			http.Redirect(w, r, "/account/checkup?err=import", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/account/checkup?ok=bound", http.StatusSeeOther)
	case "sync":
		// 帳號中心內部查詢另設 60 次/分（不計 MCP 每日配額）。
		if !s.limiter.Allow("checkup-op:"+strconv.FormatInt(u.ID, 10), 1, 60) {
			w.Header().Set("Retry-After", "60")
			http.Redirect(w, r, "/account/checkup?err=rate", http.StatusSeeOther)
			return
		}
		b, err := s.db.GetCheckupBinding(u.ID)
		if err != nil {
			http.Redirect(w, r, "/account/checkup?err=sync", http.StatusSeeOther)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
		_, serr := s.syncCheckup(ctx, b)
		cancel()
		if serr != nil {
			s.recordRequestLog(r, u.ID, "account", "checkup:sync", "失敗", "err", 0)
			http.Redirect(w, r, "/account/checkup?err=sync", http.StatusSeeOther)
			return
		}
		s.recordRequestLog(r, u.ID, "account", "checkup:sync", "uid="+strconv.FormatInt(b.UID, 10), "ok", 0)
		http.Redirect(w, r, "/account/checkup?ok=synced", http.StatusSeeOther)
	case "unbind":
		uid, err := s.db.DeleteCheckupBinding(u.ID)
		if err != nil {
			s.logf("解除健檢綁定失敗：%v", err)
			http.Redirect(w, r, "/account/checkup?err=sync", http.StatusSeeOther)
			return
		}
		if uid > 0 {
			if n, _ := s.db.CountCheckupBindingsForUID(uid); n == 0 {
				_ = s.db.DeleteCheckupSnapshot(uid)
			}
			s.recordRequestLog(r, u.ID, "account", "checkup:unbind", "uid="+strconv.FormatInt(uid, 10), "ok", 0)
		}
		http.Redirect(w, r, "/account/checkup?ok=unbound", http.StatusSeeOther)
	default:
		s.renderPage(w, r, http.StatusBadRequest, tmplMessage, pageData{Title: "未知操作", User: &u, Message: "無法辨識的表單動作。"})
	}
}
