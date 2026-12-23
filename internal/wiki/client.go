package wiki

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DefaultBaseURL 是神魔之塔繁體中文維基的 MediaWiki API 端點。
const DefaultBaseURL = "https://tos.fandom.com/zh/api.php"

// Client 是具備速率限制與重試的 MediaWiki API 客戶端。
// 所有請求序列化執行（同一時間至多一個在途請求），預設兩次請求間隔至少
// MinInterval，對維基保持禮貌；排隊與節流等待都可被 ctx 取消。
type Client struct {
	BaseURL     string
	UserAgent   string
	MinInterval time.Duration // 兩次請求的最小間隔
	MaxRetries  int           // 429/5xx/網路錯誤的重試次數
	HTTP        *http.Client
	Logf        func(format string, args ...any) // 除錯輸出（nil 表示靜默）

	mu   sync.Mutex    // 保護 last 與 gate 延遲初始化
	last time.Time     // 上次取得回應的時間（節流基準）
	gate chan struct{} // 序列化請求的閘門（容量 1）；取得等待可被 ctx 取消
}

// NewClient 建立預設設定的客戶端。
func NewClient() *Client {
	return &Client{
		BaseURL:     DefaultBaseURL,
		UserAgent:   "tos-copilot-scraper/0.1 (Tower of Saviors strategy data collector)",
		MinInterval: 300 * time.Millisecond,
		MaxRetries:  3,
		HTTP:        &http.Client{Timeout: 45 * time.Second},
	}
}

func (c *Client) logf(format string, args ...any) {
	if c.Logf != nil {
		c.Logf(format, args...)
	}
}

// requestGate 延遲建立並回傳序列化請求的閘門（零值 Client 亦可安全使用）。
func (c *Client) requestGate() chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gate == nil {
		c.gate = make(chan struct{}, 1)
	}
	return c.gate
}

// waitInterval 等待距離上次取得回應至少 MinInterval；等待期間 ctx 取消／逾時
// 立即返回 ctx.Err()。呼叫端必須持有閘門（同一時間只有一個請求在等）。
func (c *Client) waitInterval(ctx context.Context) error {
	if c.MinInterval <= 0 {
		return nil
	}
	c.mu.Lock()
	wait := time.Until(c.last.Add(c.MinInterval))
	c.mu.Unlock()
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// apiResponse 是 MediaWiki API 的通用回應外殼（formatversion=2）。
type apiResponse struct {
	Error *apiError       `json:"error"`
	Query json.RawMessage `json:"query"`
	Cont  map[string]any  `json:"continue"`
}

type apiError struct {
	Code string `json:"code"`
	Info string `json:"info"`
}

// get 執行一次 action=query 請求（含 *.continue 自動續接），回傳最終 query 區塊的原始 JSON。
func (c *Client) get(ctx context.Context, params map[string]string) (json.RawMessage, error) {
	merged := make(map[string]string, len(params)+3)
	for k, v := range params {
		merged[k] = v
	}
	merged["action"] = "query"
	merged["format"] = "json"
	merged["formatversion"] = "2"

	var queryChunks []json.RawMessage
	for {
		resp, err := c.getOnce(ctx, merged)
		if err != nil {
			return nil, err
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("維基 API 錯誤 %s: %s", resp.Error.Code, resp.Error.Info)
		}
		queryChunks = append(queryChunks, resp.Query)
		if len(resp.Cont) == 0 {
			break
		}
		for k, v := range resp.Cont {
			if k == "continue" {
				continue
			}
			if s, ok := v.(string); ok {
				merged[k] = s
			}
		}
	}
	if len(queryChunks) == 1 {
		return queryChunks[0], nil
	}
	// 合併多段 query JSON 物件（各 key 的陣列串接）。
	return mergeQueryJSON(queryChunks), nil
}

func (c *Client) getOnce(ctx context.Context, params map[string]string) (*apiResponse, error) {
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	endpoint := c.BaseURL
	gate := c.requestGate()
	var lastErr error
	for attempt := 0; attempt <= c.MaxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if attempt > 0 {
			backoff := time.Duration(attempt) * 2 * time.Second
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		// 取得請求閘門：等待期間 ctx 到期／取消立即返回，不再卡在鎖上。
		select {
		case gate <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		// 節流等待不持有 sync.Mutex 且可被 ctx 取消（取得閘門後仍需等
		// MinInterval，但不再不可中斷地 time.Sleep）。
		if err := c.waitInterval(ctx); err != nil {
			<-gate
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			<-gate
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint,
			strings.NewReader(form.Encode()))
		if err != nil {
			<-gate
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("User-Agent", c.UserAgent)
		req.Header.Set("Accept", "application/json")
		resp, err := c.HTTP.Do(req)
		if err == nil {
			// 只在確實取得回應時推進節流時鐘；取消／網路錯誤不更新 last，
			// 避免下一個正常請求白等一輪 MinInterval。
			c.mu.Lock()
			c.last = time.Now()
			c.mu.Unlock()
		}
		<-gate
		if err != nil {
			lastErr = err
			c.logf("請求失敗（第 %d 次）：%v", attempt+1, err)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			c.logf("HTTP %d，重試（第 %d 次）", resp.StatusCode, attempt+1)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncateForError(body))
		}
		var out apiResponse
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, fmt.Errorf("解析 API 回應: %w（前 200 字：%s）", err, truncateForError(body))
		}
		return &out, nil
	}
	return nil, fmt.Errorf("請求重試 %d 次仍失敗: %w", c.MaxRetries, lastErr)
}

func truncateForError(b []byte) string {
	s := string(b)
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}

// mergeQueryJSON 將多個 query 區塊合併：各頂層 key 的陣列串接、物件深合併。
func mergeQueryJSON(chunks []json.RawMessage) json.RawMessage {
	merged := map[string]json.RawMessage{}
	for _, chunk := range chunks {
		var obj map[string]json.RawMessage
		if json.Unmarshal(chunk, &obj) != nil {
			continue
		}
		for k, v := range obj {
			if prev, ok := merged[k]; ok {
				merged[k] = mergeJSONValue(prev, v)
			} else {
				merged[k] = v
			}
		}
	}
	out, _ := json.Marshal(merged)
	return out
}

func mergeJSONValue(a, b json.RawMessage) json.RawMessage {
	var arrA, arrB []json.RawMessage
	if json.Unmarshal(a, &arrA) == nil && json.Unmarshal(b, &arrB) == nil {
		out, _ := json.Marshal(append(arrA, arrB...))
		return out
	}
	var objA, objB map[string]json.RawMessage
	if json.Unmarshal(a, &objA) == nil && json.Unmarshal(b, &objB) == nil {
		for k, v := range objB {
			if prev, ok := objA[k]; ok {
				objA[k] = mergeJSONValue(prev, v)
			} else {
				objA[k] = v
			}
		}
		out, _ := json.Marshal(objA)
		return out
	}
	return b
}

// ───────────────────────── 頁面內容 ─────────────────────────

// PageContent 是單一頁面的 wikitext。
type PageContent struct {
	Title     string
	Wikitext  string
	Missing   bool
	Timestamp string
}

type revisionsResponse struct {
	Pages []struct {
		Title     string `json:"title"`
		Missing   bool   `json:"missing"`
		Revisions []struct {
			Timestamp string `json:"timestamp"`
			Slots     struct {
				Main struct {
					Content string `json:"content"`
				} `json:"main"`
			} `json:"slots"`
		} `json:"revisions"`
	} `json:"pages"`
	Redirects []struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"redirects"`
	Normalized []struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"normalized"`
}

// GetPagesContent 批次抓取頁面 wikitext（每批 50 個標題）。
// 回傳以「請求的標題」為鍵的映射；重定向會自動跟隨並回填原始標題。
func (c *Client) GetPagesContent(ctx context.Context, titles []string) (map[string]PageContent, error) {
	out := make(map[string]PageContent, len(titles))
	const batchSize = 50
	for i := 0; i < len(titles); i += batchSize {
		end := min(i+batchSize, len(titles))
		batch := titles[i:end]
		params := map[string]string{
			"prop":      "revisions",
			"rvprop":    "content|timestamp",
			"rvslots":   "main",
			"redirects": "1",
			"titles":    strings.Join(batch, "|"),
		}
		raw, err := c.get(ctx, params)
		if err != nil {
			return out, fmt.Errorf("抓取頁面內容 %v…: %w", batch[:min(3, len(batch))], err)
		}
		var resp revisionsResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			return out, fmt.Errorf("解析頁面內容: %w", err)
		}
		byTitle := make(map[string]PageContent, len(resp.Pages))
		for _, p := range resp.Pages {
			pc := PageContent{Title: p.Title, Missing: p.Missing}
			if len(p.Revisions) > 0 {
				pc.Wikitext = p.Revisions[0].Slots.Main.Content
				pc.Timestamp = p.Revisions[0].Timestamp
			}
			byTitle[p.Title] = pc
		}
		// 依 normalized + redirects 鏈把結果回填到請求標題。
		resolve := func(title string) string {
			for _, n := range resp.Normalized {
				if n.From == title {
					title = n.To
				}
			}
			for iter := 0; iter < 5; iter++ {
				moved := false
				for _, r := range resp.Redirects {
					if r.From == title {
						title = r.To
						moved = true
						break
					}
				}
				if !moved {
					break
				}
			}
			return title
		}
		for _, req := range batch {
			final := resolve(req)
			if pc, ok := byTitle[final]; ok {
				out[req] = pc
			} else {
				out[req] = PageContent{Title: final, Missing: true}
			}
		}
	}
	return out, nil
}

// ───────────────────────── 列舉 ─────────────────────────

type allPagesResponse struct {
	AllPages []struct {
		Title string `json:"title"`
		NS    int    `json:"ns"`
	} `json:"allpages"`
}

// ListAllPages 列出指定命名空間的頁面標題（前綴過濾可為空）。
func (c *Client) ListAllPages(ctx context.Context, ns int, prefix string) ([]string, error) {
	params := map[string]string{
		"list":        "allpages",
		"apnamespace": fmt.Sprint(ns),
		"aplimit":     "500",
	}
	if prefix != "" {
		params["apprefix"] = prefix
	}
	raw, err := c.get(ctx, params)
	if err != nil {
		return nil, err
	}
	var resp allPagesResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	titles := make([]string, 0, len(resp.AllPages))
	for _, p := range resp.AllPages {
		titles = append(titles, p.Title)
	}
	return titles, nil
}

type embeddedInResponse struct {
	EmbeddedIn []struct {
		Title string `json:"title"`
		NS    int    `json:"ns"`
	} `json:"embeddedin"`
}

// ListEmbeddedIn 列出所有引用指定模板的頁面（跨命名空間時 ns 傳 -1 的替代：分別呼叫）。
func (c *Client) ListEmbeddedIn(ctx context.Context, templateTitle string, ns int) ([]string, error) {
	params := map[string]string{
		"list":        "embeddedin",
		"eititle":     templateTitle,
		"eilimit":     "500",
		"einamespace": fmt.Sprint(ns),
	}
	raw, err := c.get(ctx, params)
	if err != nil {
		return nil, err
	}
	var resp embeddedInResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	titles := make([]string, 0, len(resp.EmbeddedIn))
	for _, p := range resp.EmbeddedIn {
		titles = append(titles, p.Title)
	}
	return titles, nil
}

type categoryMembersResponse struct {
	CategoryMembers []struct {
		Title string `json:"title"`
		NS    int    `json:"ns"`
	} `json:"categorymembers"`
}

// ListCategoryMembers 列出分類成員頁面標題。
func (c *Client) ListCategoryMembers(ctx context.Context, category string) ([]string, error) {
	params := map[string]string{
		"list":    "categorymembers",
		"cmtitle": "Category:" + category,
		"cmlimit": "500",
	}
	raw, err := c.get(ctx, params)
	if err != nil {
		return nil, err
	}
	var resp categoryMembersResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	titles := make([]string, 0, len(resp.CategoryMembers))
	for _, p := range resp.CategoryMembers {
		if p.NS == 0 {
			titles = append(titles, p.Title)
		}
	}
	return titles, nil
}

// RecentChange 是一筆近期變更。
type RecentChange struct {
	Title     string `json:"title"`
	NS        int    `json:"ns"`
	Type      string `json:"type"` // edit | new | log
	Timestamp string `json:"timestamp"`
	// 日誌類型（type=log，須在 rcprop 指定 loginfo）才有：刪除／移動等動作。
	// 移動時 Title 是舊標題、LogParams.TargetTitle 是新標題。
	LogType   string `json:"logtype"`
	LogAction string `json:"logaction"`
	LogParams struct {
		TargetNS    int    `json:"target_ns"`
		TargetTitle string `json:"target_title"`
	} `json:"logparams"`
}

type recentChangesResponse struct {
	RecentChanges []RecentChange `json:"recentchanges"`
}

// ListRecentChangesSince 列出 since 之後、指定命名空間的變更（編輯／新頁面／日誌）。
// 一併查詢 log 類型（rctype=log、rcprop=loginfo）：頁面刪除與移動不會出現在
// edit|new，需靠日誌把舊標題納入清理、移動的新標題納入抓取。
// 注意：Fandom 的 API 不支援 rcdays，改用 rcend 界定時間窗（含自動續接）。
func (c *Client) ListRecentChangesSince(ctx context.Context, since time.Time, namespaces []int) ([]RecentChange, error) {
	nsParam := make([]string, len(namespaces))
	for i, n := range namespaces {
		nsParam[i] = fmt.Sprint(n)
	}
	params := map[string]string{
		"list":        "recentchanges",
		"rcend":       since.UTC().Format(time.RFC3339),
		"rclimit":     "500",
		"rcprop":      "title|timestamp|loginfo",
		"rctype":      "edit|new|log",
		"rcnamespace": strings.Join(nsParam, "|"),
	}
	raw, err := c.get(ctx, params)
	if err != nil {
		return nil, err
	}
	var resp recentChangesResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.RecentChanges, nil
}

// ───────────────────────── 重定向（別名）─────────────────────────

// RedirectsForTargets 查詢一批頁面的重定向來源（頁面別名來源）。
// 注意：Fandom 的 allredirects 不回傳目標，因此採 prop=redirects 反向查詢。
func (c *Client) RedirectsForTargets(ctx context.Context, titles []string) (map[string][]string, error) {
	out := make(map[string][]string)
	// MediaWiki 標題不可含 "|"（會被視為多個 titles 值而觸發 toomanyvalues）或換行；
	// 先濾掉異常名稱，避免一筆壞資料拖垮整個別名重建。
	clean := make([]string, 0, len(titles))
	for _, t := range titles {
		t = strings.TrimSpace(t)
		if t == "" || strings.ContainsAny(t, "|\n\r") {
			continue
		}
		clean = append(clean, t)
	}
	const batchSize = 50
	for i := 0; i < len(clean); i += batchSize {
		batch := clean[i:min(i+batchSize, len(clean))]
		params := map[string]string{
			"prop":    "redirects",
			"rdprop":  "title",
			"rdlimit": "500",
			"titles":  strings.Join(batch, "|"),
		}
		raw, err := c.get(ctx, params)
		if err != nil {
			return out, err
		}
		var resp struct {
			Pages []struct {
				Title     string `json:"title"`
				Missing   bool   `json:"missing"`
				Redirects []struct {
					Title string `json:"title"`
				} `json:"redirects"`
			} `json:"pages"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return out, err
		}
		for _, p := range resp.Pages {
			if p.Missing {
				continue
			}
			for _, r := range p.Redirects {
				out[p.Title] = append(out[p.Title], r.Title)
			}
		}
	}
	return out, nil
}
