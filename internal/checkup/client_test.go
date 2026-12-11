package checkup

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoginAndProfile(t *testing.T) {
	var sawLogin bool
	mux := http.NewServeMux()
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("登入方法 = %s，預期 POST", r.Method)
		}
		q := r.URL.Query()
		if q.Get("uid") != "347037565" || q.Get("auth") != "654321" {
			t.Errorf("登入 query = %q（uid/auth 應在 query string）", r.URL.RawQuery)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("解析登入 body: %v", err)
		}
		if len(body) != 0 {
			t.Errorf("登入 body 應為空物件，得到 %v", body)
		}
		if q.Get("token") != "" {
			t.Errorf("登入不應帶有效 token")
		}
		if !strings.Contains(r.URL.RawQuery, "token=") {
			t.Errorf("登入應像官方前端一樣帶空 token 參數：%q", r.URL.RawQuery)
		}
		sawLogin = true
		w.Write([]byte(`{"token":"tok-123"}`))
	})
	mux.HandleFunc("/getUserProfile", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "tok-123" {
			t.Errorf("缺少或不正確的 token: %q", r.URL.Query().Get("token"))
		}
		if r.URL.Query().Get("targetUid") != "347037565" {
			t.Errorf("targetUid = %q", r.URL.Query().Get("targetUid"))
		}
		w.Write([]byte(`{"isNewUser":false,"userData":{
			"_id":347037565,"displayName":"唯愛 結城さくな",
			"cardsUpdatedAt":"2026-12-10T03:00:00.000Z","requestUpdatedAt":"2026-12-10T04:00:00.000Z",
			"cards":[{"id":11330,"groupId":"v20.0-1","level":99,"skillLevel":10,"enhanceLevel":4,"acquiredAt":1},
			         {"id":10038,"groupId":"v20.0-1","level":50,"skillLevel":3,"enhanceLevel":0,"acquiredAt":2}]}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewClient()
	c.BaseURL = srv.URL
	res, err := c.Login(context.Background(), 347037565, " 654321 ")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !sawLogin || res.Token != "tok-123" || c.Token != "tok-123" || c.UID != 347037565 {
		t.Fatalf("登入結果 = %+v（token=%q uid=%d）", res, c.Token, c.UID)
	}
	prof, err := c.Profile(context.Background(), 347037565)
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if prof.UserData.DisplayName != "唯愛 結城さくな" || len(prof.UserData.Cards) != 2 {
		t.Fatalf("玩家資料 = %+v", prof.UserData)
	}
	uid, err := prof.UserData.UID()
	if err != nil || uid != 347037565 {
		t.Fatalf("UID() = %d, %v", uid, err)
	}
	if len(prof.Raw) == 0 {
		t.Error("Raw 應保留原始回應")
	}
}

func TestNewTokenAuthUsesQuery(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/newTokenAuth", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("換發方法 = %s，預期 POST", r.Method)
		}
		if got := r.URL.Query().Get("token"); got != "old-token" {
			t.Errorf("換發 query token = %q，預期 old-token", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("解析換發 body: %v", err)
		}
		if len(body) != 0 {
			t.Errorf("換發 body 應為空物件，得到 %v", body)
		}
		w.Write([]byte(`{"token":"new-token","uid":347037565}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewClient()
	c.BaseURL = srv.URL
	c.Token = "stale-token" // 換發時應以傳入的 token 為準
	res, err := c.NewTokenAuth(context.Background(), "old-token")
	if err != nil {
		t.Fatalf("NewTokenAuth: %v", err)
	}
	if res.Token != "new-token" || c.Token != "new-token" || res.UID != 347037565 {
		t.Fatalf("換發結果 = %+v（client token=%q）", res, c.Token)
	}
}

func TestIsAuthErrorStatusCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"HTTP 401", &HTTPError{StatusCode: http.StatusUnauthorized, URL: "x"}, true},
		{"HTTP 403", &HTTPError{StatusCode: http.StatusForbidden, URL: "x"}, false},
		{"HTTP 500 內含 statusCode 401", &HTTPError{StatusCode: 500, URL: "x",
			Body: `{"isError":true,"statusCode":401,"message":"expired"}`}, true},
		{"APIError 401", &APIError{StatusCode: 401, Message: "x"}, true},
		{"APIError 一般錯誤", &APIError{StatusCode: 1, Message: "Internal Server Error"}, false},
		// 官方 token 失效時以 200 包 {isError:true,message:"Incorrect auth."}，
		// 訊息不含 token/login 字樣，仍必須視為 auth 錯誤（否則同步永不標 expired）。
		{"APIError Incorrect auth.", &APIError{StatusCode: 1, Message: "Incorrect auth."}, true},
		// 正式站實測：官方另以 HTTP 500 包同一則 Incorrect auth.，
		// 狀態碼不是 401，必須靠訊息關鍵字判定。
		{"HTTP 500 Incorrect auth.", &HTTPError{StatusCode: 500, URL: "x",
			Body: `{"isError":true,"type":"httpException","message":"資料不正確 Incorrect auth.","statusCode":500}`}, true},
	}
	for _, tc := range cases {
		if got := IsAuthError(tc.err); got != tc.want {
			t.Errorf("%s: IsAuthError = %v，預期 %v", tc.name, got, tc.want)
		}
	}
}

func TestTransportErrorRedactsToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	base := srv.URL
	srv.Close()
	c := NewClient()
	c.BaseURL = base
	c.Token = "secret-token"
	_, err := c.Profile(context.Background(), 1)
	if err == nil {
		t.Fatal("連線失敗應回傳錯誤")
	}
	if strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("傳輸錯誤洩漏 token：%v", err)
	}
}

func TestMalformedErrorEnvelopeIsNotSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// statusCode 是字串，舊版 probe 會解析失敗而誤判成功。
		w.Write([]byte(`{"isError":true,"message":"expired","statusCode":"401"}`))
	}))
	defer srv.Close()
	c := NewClient()
	c.BaseURL = srv.URL
	c.Token = "x"
	if _, err := c.Profile(context.Background(), 1); err == nil {
		t.Fatal("無法解析的錯誤封包不應被當成成功")
	}
}

func TestHTTPErrorRedactsToken(t *testing.T) {
	u := "https://example.com/api/getUserProfile?targetUid=1&token=secret-jwt"
	got := redactURL(u)
	if strings.Contains(got, "secret-jwt") {
		t.Fatalf("redactURL 未移除 token：%s", got)
	}
	if !strings.Contains(got, "token=%2A%2A%2A") && !strings.Contains(got, "token=***") {
		t.Fatalf("redactURL 應把 token 換成 ***：%s", got)
	}
	if !strings.Contains(got, "targetUid=1") {
		t.Fatalf("redactURL 不應動到其他參數：%s", got)
	}
	e := &HTTPError{StatusCode: 401, URL: redactURL(u), Body: "unauthorized"}
	if strings.Contains(e.Error(), "secret-jwt") {
		t.Fatalf("HTTPError 訊息洩漏 token：%s", e.Error())
	}
}

func TestRedactURLHidesAuthCode(t *testing.T) {
	u := "https://example.com/api/checkup/login?token=&uid=347037565&auth=000000"
	got := redactURL(u)
	if strings.Contains(got, "000000") {
		t.Fatalf("redactURL 未移除活動驗證碼：%s", got)
	}
	if !strings.Contains(got, "uid=347037565") {
		t.Fatalf("redactURL 不應動到 uid：%s", got)
	}
}

func TestAPIErrorAndAuthDetection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/getUserProfile":
			w.Write([]byte(`{"isError":true,"type":"error","message":"token 已失效","statusCode":1}`))
		default:
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	c := NewClient()
	c.BaseURL = srv.URL
	c.Token = "old"

	_, err := c.Profile(context.Background(), 1)
	var ae *APIError
	if !errors.As(err, &ae) {
		t.Fatalf("應為 APIError，得到 %T: %v", err, err)
	}
	if !IsAuthError(err) {
		t.Fatal("token 失效訊息應被判定為登入錯誤")
	}

	_, err = c.PopularLeaders(context.Background())
	var he *HTTPError
	if !errors.As(err, &he) || he.StatusCode != 500 {
		t.Fatalf("應為 HTTPError 500，得到 %T: %v", err, err)
	}
	if IsAuthError(err) {
		t.Fatal("500 不應被當成登入錯誤")
	}
}

func TestPopularEndpoints(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/popularLeaders", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"popularLeaders":[{"id":11330,"count":12},{"id":10038,"count":7}]}`))
	})
	mux.HandleFunc("/popularMembers", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("leaderId") != "11330" {
			t.Errorf("leaderId = %q", r.URL.Query().Get("leaderId"))
		}
		w.Write([]byte(`{"popularMembers":[{"ids":[1,2,3,4],"count":5}]}`))
	})
	mux.HandleFunc("/popularFloors", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"popularFloors":[{"floorId":10,"floorName":"A"},{"floorId":30,"floorName":"C"},{"floorId":20,"floorName":"B"}]}`))
	})
	mux.HandleFunc("/popularTeams", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("floorId") != "30" {
			t.Errorf("floorId = %q", r.URL.Query().Get("floorId"))
		}
		w.Write([]byte(`{"popularTeams":[{"team":[11330,1,2,3,4],"achievedStars":"1,2,3"}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewClient()
	c.BaseURL = srv.URL
	c.Token = "t"

	leaders, err := c.PopularLeaders(context.Background())
	if err != nil || len(leaders) != 2 || leaders[0].Rank != 12 {
		t.Fatalf("PopularLeaders = %+v, %v", leaders, err)
	}
	members, err := c.PopularMembers(context.Background(), 11330)
	if err != nil || len(members) != 1 || len(members[0].IDs) != 4 {
		t.Fatalf("PopularMembers = %+v, %v", members, err)
	}
	floors, err := c.PopularFloors(context.Background())
	if err != nil || len(floors) != 3 || floors[0].FloorID != 30 || floors[2].FloorID != 10 {
		t.Fatalf("PopularFloors 應依 floorId 由新到舊，得到 %+v, %v", floors, err)
	}
	teams, err := c.PopularTeams(context.Background(), 30)
	if err != nil || len(teams) != 1 || len(teams[0].Team) != 5 || teams[0].AchievedStars != "1,2,3" {
		t.Fatalf("PopularTeams = %+v, %v", teams, err)
	}
}

func TestParseFlexibleInt(t *testing.T) {
	for in, want := range map[string]int64{
		`123`:     123,
		`"456"`:   456,
		` 789 `:   789,
		`"  42 "`: 42,
	} {
		got, err := ParseFlexibleInt(json.RawMessage(in))
		if err != nil || got != want {
			t.Errorf("ParseFlexibleInt(%q) = %d, %v；預期 %d", in, got, err, want)
		}
	}
	if _, err := ParseFlexibleInt(json.RawMessage(`null`)); err == nil {
		t.Error("null 應回錯誤")
	}
}

// Cards 是測試輔助：回傳登入後快取的第一位玩家卡片（測試端點固定回傳）。

func TestHTTPErrorMessageTruncation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, strings.Repeat("x", 500), http.StatusBadGateway)
	}))
	defer srv.Close()
	c := NewClient()
	c.BaseURL = srv.URL
	_, err := c.PopularLeaders(context.Background())
	if err == nil || len(err.Error()) > 300 {
		t.Fatalf("錯誤訊息應截斷，得到 %q", err)
	}
}
