// Package checkup 串接神魔之塔官方健檢中心（checkup.tosgame.com）的後端 API：
// 以遊戲內「活動驗證碼」登入取得 token，讀取玩家背包、常用隊長與建議通關組合。
//
// 全部以標準庫實作（net/http、encoding/json），不依賴外部程式。
package checkup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultBaseURL 是健檢中心後端；端點定義見官方前端 bundle。
	DefaultBaseURL = "https://website-api.tosgame.com/api/checkup"
	// BrowserUA 以一般瀏覽器身分請求。
	BrowserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	// maxBody 限制單次回應大小，避免異常資料撐爆記憶體。
	maxBody = 32 << 20
)

// Client 是健檢中心 API 客戶端。
type Client struct {
	HTTP    *http.Client
	BaseURL string
	// Token 由 Login 或 NewTokenAuth 取得；所有請求都會帶在 query string。
	Token string
	// UID 是 token 所屬玩家。
	UID int64
}

// NewClient 建立預設客戶端（30 秒逾時）。
func NewClient() *Client {
	return &Client{
		HTTP:    &http.Client{Timeout: 30 * time.Second},
		BaseURL: DefaultBaseURL,
	}
}

// HTTPError 代表非 2xx 回應。
type HTTPError struct {
	StatusCode int
	URL        string
	Body       string
}

func (e *HTTPError) Error() string {
	msg := strings.TrimSpace(e.Body)
	if len(msg) > 200 {
		msg = msg[:200] + "…"
	}
	if msg == "" {
		return fmt.Sprintf("HTTP %d：%s", e.StatusCode, e.URL)
	}
	return fmt.Sprintf("HTTP %d：%s（%s）", e.StatusCode, e.URL, msg)
}

// redactURL 把 query string 中的 token 與活動驗證碼（auth）換成 ***，
// 避免錯誤訊息洩漏憑證。
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	changed := false
	for _, key := range []string{"token", "auth"} {
		if q.Has(key) {
			q.Set(key, "***")
			changed = true
		}
	}
	if changed {
		u.RawQuery = q.Encode()
	}
	return u.String()
}

// APIError 代表 API 以 200 回應但內容為錯誤（{isError:true,message,...}）。
type APIError struct {
	Message    string `json:"message"`
	Type       string `json:"type"`
	StatusCode int    `json:"statusCode"`
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return "健檢中心 API 錯誤：" + e.Message
	}
	return "健檢中心 API 錯誤"
}

// IsAuthError 判斷錯誤是否與 token 失效有關，供自動換發 token。
// 官方 API 的 token 失效多半是 HTTP 401；也曾以 HTTP 500 或 200 包
// {isError:true,message:"Incorrect auth.",statusCode:500} 回覆，狀態碼不可靠，
// 因此 HTTPError 與 APIError 兩條路徑都要再看訊息關鍵字。
func IsAuthError(err error) bool {
	if err == nil {
		return false
	}
	var he *HTTPError
	if errors.As(err, &he) {
		if he.StatusCode == http.StatusUnauthorized {
			return true
		}
		var body APIError
		if json.Unmarshal([]byte(he.Body), &body) == nil {
			if body.StatusCode == http.StatusUnauthorized || authMessage(body.Message) {
				return true
			}
		}
		return false
	}
	var ae *APIError
	if errors.As(err, &ae) {
		if ae.StatusCode == http.StatusUnauthorized {
			return true
		}
		return authMessage(ae.Message)
	}
	return false
}

// authMessage 以訊息關鍵字判斷是否為驗證失效。官方失效訊息是
// "資料不正確 Incorrect auth."，不含 token/login 等字樣，必須把 "auth" 列入。
func authMessage(m string) bool {
	m = strings.ToLower(m)
	for _, kw := range []string{"token", "auth", "登入", "login", "unauthorized"} {
		if strings.Contains(m, kw) {
			return true
		}
	}
	return false
}

// do 發出 API 請求並回傳資料 JSON；token 以 query 參數傳遞。
func (c *Client) do(ctx context.Context, method, path string, params url.Values, body any) (json.RawMessage, error) {
	if params == nil {
		params = url.Values{}
	}
	if c.Token != "" {
		params.Set("token", c.Token)
	}
	u := strings.TrimRight(c.BaseURL, "/") + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", BrowserUA)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-TW,zh;q=0.9,en;q=0.5")
	req.Header.Set("Origin", "https://checkup.tosgame.com")
	req.Header.Set("Referer", "https://checkup.tosgame.com/")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		// *url.Error 會帶完整 URL（含 token），改成不含憑證的版本。
		var ue *url.Error
		if errors.As(err, &ue) {
			ue.URL = redactURL(ue.URL)
		}
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBody {
		return nil, fmt.Errorf("回應超過 %d bytes：%s", maxBody, redactURL(u))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &HTTPError{StatusCode: resp.StatusCode, URL: redactURL(u), Body: string(data)}
	}
	// 200 但內容是錯誤時，包成 APIError；先偵測 isError 欄位。
	var probe struct {
		IsError    bool   `json:"isError"`
		Message    string `json:"message"`
		Type       string `json:"type"`
		StatusCode int    `json:"statusCode"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		// 無法解析成物件時不可當成成功（否則錯誤封包可能被視為空資料）。
		return nil, fmt.Errorf("解析 API 回應: %w", err)
	}
	if probe.IsError {
		return nil, &APIError{Message: probe.Message, Type: probe.Type, StatusCode: probe.StatusCode}
	}
	return json.RawMessage(data), nil
}

// ───────────────────────── 登入 ─────────────────────────

// LoginResult 是登入／換發 token 的結果。
type LoginResult struct {
	Token string `json:"token"`
	UID   int64  `json:"uid,omitempty"`
}

// Login 以 UID 與遊戲內「活動驗證碼」換取 token。
// 官方前端把 uid／auth 放在 query string、body 送空物件；驗證碼有有效期，
// 呼叫失敗時請勿重試同一組碼。
func (c *Client) Login(ctx context.Context, uid int64, auth string) (*LoginResult, error) {
	// 登入時不帶既有 token。
	saved := c.Token
	c.Token = ""
	params := url.Values{}
	params.Set("token", "") // 官方前端會帶空 token
	params.Set("uid", strconv.FormatInt(uid, 10))
	params.Set("auth", strings.TrimSpace(auth))
	raw, err := c.do(ctx, http.MethodPost, "/login", params, map[string]any{})
	c.Token = saved
	if err != nil {
		return nil, err
	}
	var res LoginResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("解析登入回應: %w", err)
	}
	if res.Token == "" {
		return nil, fmt.Errorf("登入回應缺少 token")
	}
	res.UID = uid
	c.Token = res.Token
	c.UID = uid
	return &res, nil
}

// NewTokenAuth 以既有 token 換發新 token（可用來延長登入狀態）。
// 官方前端同樣把 token 放在 query string、body 送空物件。實測一般登入 token
// 可能被此端點拒絕（Incorrect auth.），此時呼叫端應要求使用者重新登入。
func (c *Client) NewTokenAuth(ctx context.Context, token string) (*LoginResult, error) {
	saved := c.Token
	c.Token = ""
	params := url.Values{}
	params.Set("token", token)
	raw, err := c.do(ctx, http.MethodPost, "/newTokenAuth", params, map[string]any{})
	c.Token = saved
	if err != nil {
		return nil, err
	}
	var res LoginResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("解析換發 token 回應: %w", err)
	}
	if res.Token == "" {
		return nil, fmt.Errorf("換發 token 回應缺少 token")
	}
	var uid struct {
		UID json.RawMessage `json:"uid"`
	}
	_ = json.Unmarshal(raw, &uid)
	if n, err := ParseFlexibleInt(uid.UID); err == nil && n > 0 {
		res.UID = n
	}
	c.Token = res.Token
	if res.UID > 0 {
		c.UID = res.UID
	}
	return &res, nil
}

// ───────────────────────── 玩家資料 ─────────────────────────

// OwnedCard 是背包中的一張卡（同一張卡可能有多份，index 為遊戲內背包序）。
type OwnedCard struct {
	Index        int64  `json:"index,omitempty"`
	ID           int64  `json:"id"`
	GroupID      string `json:"groupId,omitempty"`
	Level        int    `json:"level"`
	SkillLevel   int    `json:"skillLevel"`
	EnhanceLevel int    `json:"enhanceLevel"`
	AcquiredAt   int64  `json:"acquiredAt,omitempty"`
}

// UserData 是健檢中心的玩家資料（只列出本工具用到的欄位；raw 由呼叫端保存）。
type UserData struct {
	ID               json.RawMessage `json:"_id"`
	DisplayName      string          `json:"displayName"`
	CardsUpdatedAt   string          `json:"cardsUpdatedAt"`
	RequestUpdatedAt string          `json:"requestUpdatedAt"`
	IsSeekingHelp    bool            `json:"isSeekingHelp"`
	Cards            []OwnedCard     `json:"cards"`
}

// Profile 是 /getUserProfile 的回應。
type Profile struct {
	UserData  UserData        `json:"userData"`
	IsNewUser bool            `json:"isNewUser"`
	Raw       json.RawMessage `json:"-"`
}

// UID 解析玩家編號（_id 可能是數字或字串）。
func (u UserData) UID() (int64, error) {
	return ParseFlexibleInt(u.ID)
}

// Profile 讀取指定玩家的公開資料（須帶有效 token）。
func (c *Client) Profile(ctx context.Context, targetUID int64) (*Profile, error) {
	params := url.Values{}
	if targetUID > 0 {
		params.Set("targetUid", strconv.FormatInt(targetUID, 10))
	}
	raw, err := c.do(ctx, http.MethodGet, "/getUserProfile", params, nil)
	if err != nil {
		return nil, err
	}
	var p Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("解析玩家資料: %w", err)
	}
	p.Raw = raw
	return &p, nil
}

// ParseFlexibleInt 解析可能是數字或字串的 JSON 值。
func ParseFlexibleInt(raw json.RawMessage) (int64, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, fmt.Errorf("空值")
	}
	if s[0] == '"' {
		var str string
		if err := json.Unmarshal(raw, &str); err != nil {
			return 0, err
		}
		return strconv.ParseInt(strings.TrimSpace(str), 10, 64)
	}
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&n); err != nil {
		return 0, err
	}
	return strconv.ParseInt(n.String(), 10, 64)
}

// ───────────────────────── 常用隊長／建議組合 ─────────────────────────

// PopularLeader 是常用隊長統計。API 欄位名為 count，實際是名次（1＝最常用）。
type PopularLeader struct {
	CardID int64 `json:"id"`
	Rank   int   `json:"count"`
}

// PopularMember 是一組常見隊員組合（ids 為卡片編號清單；count 為名次）。
type PopularMember struct {
	IDs  []int64 `json:"ids"`
	Rank int     `json:"count"`
}

// PopularFloor 是建議通關組合中的關卡。
type PopularFloor struct {
	FloorID   int64  `json:"floorId"`
	FloorName string `json:"floorName"`
}

// PopularTeam 是某關卡的建議通關隊伍。
type PopularTeam struct {
	Team          []int64         `json:"team"`
	SkillInfo     json.RawMessage `json:"skillInfo,omitempty"`
	AchievedStars string          `json:"achievedStars,omitempty"`
}

// PopularLeaders 取得全域常用隊長排行。
func (c *Client) PopularLeaders(ctx context.Context) ([]PopularLeader, error) {
	raw, err := c.do(ctx, http.MethodGet, "/popularLeaders", nil, nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		PopularLeaders []PopularLeader `json:"popularLeaders"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("解析常用隊長: %w", err)
	}
	return res.PopularLeaders, nil
}

// PopularMembers 取得指定隊長（leaderId）的常見隊員組合。
func (c *Client) PopularMembers(ctx context.Context, leaderID int64) ([]PopularMember, error) {
	params := url.Values{}
	params.Set("leaderId", strconv.FormatInt(leaderID, 10))
	raw, err := c.do(ctx, http.MethodGet, "/popularMembers", params, nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		PopularMembers []PopularMember `json:"popularMembers"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("解析常見隊員: %w", err)
	}
	return res.PopularMembers, nil
}

// PopularFloors 取得建議通關組合的關卡清單。
func (c *Client) PopularFloors(ctx context.Context) ([]PopularFloor, error) {
	raw, err := c.do(ctx, http.MethodGet, "/popularFloors", nil, nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		PopularFloors []PopularFloor `json:"popularFloors"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("解析建議關卡: %w", err)
	}
	// 與前端一致：依 floorId 由新到舊。
	sortFloorsDesc(res.PopularFloors)
	return res.PopularFloors, nil
}

// PopularTeams 取得指定關卡（floorId）的建議通關隊伍。
func (c *Client) PopularTeams(ctx context.Context, floorID int64) ([]PopularTeam, error) {
	params := url.Values{}
	params.Set("floorId", strconv.FormatInt(floorID, 10))
	raw, err := c.do(ctx, http.MethodGet, "/popularTeams", params, nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		PopularTeams []PopularTeam `json:"popularTeams"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("解析建議隊伍: %w", err)
	}
	return res.PopularTeams, nil
}

func sortFloorsDesc(floors []PopularFloor) {
	for i := 1; i < len(floors); i++ {
		for j := i; j > 0 && floors[j].FloorID > floors[j-1].FloorID; j-- {
			floors[j], floors[j-1] = floors[j-1], floors[j]
		}
	}
}
