package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/checkup"
	"github.com/Miku0139oao/tos-auto/internal/secure"
)

// fakeCheckupAPI 模擬健檢中心後端：登入、換發 token 與玩家資料。
// 依正式站實測行為：token 可直接用於 getUserProfile，但 newTokenAuth 是一次性
// 交換——tok-test-1 只能換一次，之後任何 newTokenAuth 都回 HTTP 500
// Incorrect auth.。回傳 3 張卡（含 1 張滿等），足以驗證 Importer 真的把資料寫進 DB。
func fakeCheckupAPI(t *testing.T) *httptest.Server {
	t.Helper()
	var exchanged bool
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("auth"); got == "" {
			http.Error(w, `{"isError":true,"message":"missing auth","statusCode":401}`, http.StatusOK)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok-test-1", "uid": 123456})
	})
	mux.HandleFunc("POST /newTokenAuth", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "tok-test-1" || exchanged {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"isError":true,"type":"httpException","message":"資料不正確 Incorrect auth.","statusCode":500}`))
			return
		}
		exchanged = true
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok-test-2", "uid": 123456})
	})
	mux.HandleFunc("GET /getUserProfile", func(w http.ResponseWriter, r *http.Request) {
		if tok := r.URL.Query().Get("token"); tok != "tok-test-1" && tok != "tok-test-2" {
			http.Error(w, `{"isError":true,"message":"bad token","statusCode":401}`, http.StatusOK)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"userData": map[string]any{
				"_id":              123456,
				"displayName":      "測試玩家",
				"cardsUpdatedAt":   "2026-12-10T00:00:00Z",
				"requestUpdatedAt": "2026-12-11T00:00:00Z",
				"cards": []map[string]any{
					{"id": 1001, "level": 99, "skillLevel": 10, "enhanceLevel": 2},
					{"id": 1001, "level": 80, "skillLevel": 7, "enhanceLevel": 0}, // 同一張卡較低練度，應被去重
					{"id": 1002, "level": 50, "skillLevel": 3, "enhanceLevel": 0},
				},
			},
		})
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

// TestCheckupPageSurvivesBindingDeletedDuringSync 回歸測試：GET /account/checkup
// 觸發自動同步期間，綁定若被另一分頁解除或刪帳，同步後的重讀會得到 nil；
// 舊程式丟棄錯誤後直接解參考 b.UID 而 panic（連線中斷）。
func TestCheckupPageSurvivesBindingDeletedDuringSync(t *testing.T) {
	e := newTestEnv(t, nil)
	u := mustUser(t, e.auth, "checkupget", "user")
	tokenEnc, err := secure.Seal(e.srv.checkupKey(), "tok-test-1")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if err := e.db.SaveCheckupBinding(u.ID, 123456, tokenEnc, "2026-12-11T00:00:00Z", ""); err != nil {
		t.Fatalf("SaveCheckupBinding: %v", err)
	}

	// 假健檢 API：第一次抓玩家資料時，就模擬另一個分頁解除綁定。
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/getUserProfile":
			if _, derr := e.db.DeleteCheckupBinding(u.ID); derr != nil {
				t.Errorf("DeleteCheckupBinding: %v", derr)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"userData": map[string]any{
					"_id":            123456,
					"cards":          []map[string]any{{"id": 1001, "level": 99}},
					"cardsUpdatedAt": "2026-12-10T00:00:00Z",
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(api.Close)
	orig := newCheckupClient
	newCheckupClient = func() *checkup.Client {
		return &checkup.Client{HTTP: api.Client(), BaseURL: api.URL}
	}
	t.Cleanup(func() { newCheckupClient = orig })

	sess, err := e.auth.CreateSession(u.ID, "test-agent", "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	base, _ := url.Parse(e.ts.URL + "/")
	e.client.Jar.SetCookies(base, []*http.Cookie{{Name: sessCookie, Value: sess, Path: "/"}})

	resp := e.get(t, "/account/checkup")
	bodyOf(t, resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /account/checkup = %d，預期 200（綁定在同步中消失不應 panic）", resp.StatusCode)
	}
	if b, _ := e.db.GetCheckupBinding(u.ID); b != nil {
		t.Fatal("綁定應已在同步期間被刪除")
	}
}

// TestCheckupBindAndSyncPersistSnapshot 回歸測試：綁定與同步都必須把
// Importer 接上伺服器的 DB。先前兩處 &checkup.Importer{Client: client}
// 漏帶 DB，登入成功後在 SaveCheckupProfile 時 nil pointer panic，
// 使用者在帳號中心看到的是連線中斷（「登入不了」）。
func TestCheckupBindAndSyncPersistSnapshot(t *testing.T) {
	api := fakeCheckupAPI(t)
	orig := newCheckupClient
	newCheckupClient = func() *checkup.Client {
		return &checkup.Client{HTTP: api.Client(), BaseURL: api.URL}
	}
	t.Cleanup(func() { newCheckupClient = orig })

	e := newTestEnv(t, nil)
	u := mustUser(t, e.auth, "checkupuser", "user")
	sess, err := e.auth.CreateSession(u.ID, "test-agent", "127.0.0.1")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	base, _ := url.Parse(e.ts.URL + "/")
	e.client.Jar.SetCookies(base, []*http.Cookie{{Name: sessCookie, Value: sess, Path: "/"}})

	// 先開頁取得 CSRF cookie。
	resp := e.get(t, "/account/checkup")
	bodyOf(t, resp)
	resp.Body.Close()
	csrf := e.csrf(t)

	// bind：UID＋活動驗證碼。
	resp = e.postForm(t, "/account/checkup", url.Values{
		"csrf": {csrf}, "action": {"bind"}, "uid": {"123456"}, "auth": {"CODE-ONE"},
	})
	final := resp.Request.URL
	bodyOf(t, resp)
	resp.Body.Close()
	if final.Path != "/account/checkup" || final.Query().Get("ok") != "bound" {
		t.Fatalf("綁定後導向 %q（ok=%q），預期 /account/checkup?ok=bound", final.String(), final.Query().Get("ok"))
	}

	b, err := e.db.GetCheckupBinding(u.ID)
	if err != nil || b == nil || b.UID != 123456 {
		t.Fatalf("綁定未落庫：b=%+v err=%v", b, err)
	}
	if len(b.TokenEnc) == 0 {
		t.Fatal("綁定 token 未加密儲存")
	}
	if b.LastSyncAt == "" {
		t.Fatal("綁定成功後 LastSyncAt 應已設定")
	}
	prof, err := e.db.CheckupProfile(123456)
	if err != nil {
		t.Fatalf("CheckupProfile: %v", err)
	}
	if len(prof.Cards) != 2 {
		t.Fatalf("背包快照應為去重後 2 張卡，得到 %d", len(prof.Cards))
	}

	// sync：既有 token 直接抓資料後重新匯入，同樣會經過 Importer.DB。
	resp = e.postForm(t, "/account/checkup", url.Values{"csrf": {csrf}, "action": {"sync"}})
	final = resp.Request.URL
	bodyOf(t, resp)
	resp.Body.Close()
	if final.Path != "/account/checkup" || final.Query().Get("ok") != "synced" {
		t.Fatalf("同步後導向 %q（ok=%q），預期 /account/checkup?ok=synced", final.String(), final.Query().Get("ok"))
	}
	b2, err := e.db.GetCheckupBinding(u.ID)
	if err != nil || b2 == nil || b2.TokenState == "expired" {
		t.Fatalf("同步後綁定狀態異常：b=%+v err=%v", b2, err)
	}

	// 第二次 sync 是回歸重點：官方 newTokenAuth 是一次性交換，舊流程每次
	// 同步都先換發，第二次起必被回 Incorrect auth. 而誤標 expired。
	// 新流程直接用既有 token 抓資料，連續同步都應成功。
	resp = e.postForm(t, "/account/checkup", url.Values{"csrf": {csrf}, "action": {"sync"}})
	final = resp.Request.URL
	bodyOf(t, resp)
	resp.Body.Close()
	if final.Path != "/account/checkup" || final.Query().Get("ok") != "synced" {
		t.Fatalf("第二次同步導向 %q（ok=%q），預期 /account/checkup?ok=synced", final.String(), final.Query().Get("ok"))
	}
	b3, err := e.db.GetCheckupBinding(u.ID)
	if err != nil || b3 == nil || b3.TokenState == "expired" {
		t.Fatalf("第二次同步後綁定狀態異常：b=%+v err=%v", b3, err)
	}
}
