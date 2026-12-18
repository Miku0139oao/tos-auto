// 巴哈站內搜尋 API（api.gamer.com.tw/forum/v2/search.php）：巴哈搜尋頁
// search.gamer.com.tw 背後的公開 JSON 端點，回傳標題、摘要片段（含關鍵字
// 標記）、子板、日期、GP、作者、總筆數與總頁數；標題與回文都會命中
// （articleType 為 reply 時附樓層 floor），另含巴哈標示的同串相關命中 related
// （related=true 併入結果，通常比主結果更有用——例如彙整串裡寫著
// 「59莎士比亞牌」的排行樓層）。
//
// 相對於桌面版網頁 search.php：API 會搜到回文（社群簡稱常只出現在回文／
// 彙整串樓層裡）、結構化 JSON 較不易受版面改動影響，且從資料中心 IP（正式機）
// 也能存取——桌面版 forum.gamer.com.tw 對資料中心 IP 會回 Cloudflare 驗證頁
// （HTTP 403、cf-mitigated: challenge），手機版 m.gamer.com.tw 的 AJAX 關鍵字
// 搜尋則已停用（固定回 NODATA）。
package forum

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// WebSearchPageSize 是巴哈站內搜尋每頁的結果數（API 實測固定 20 筆）。
const WebSearchPageSize = 20

// webSearchReferer 是巴哈搜尋頁（search.gamer.com.tw）；API 請求帶上它與
// 實際前端一致。
const webSearchReferer = "https://search.gamer.com.tw/"

// SearchHit 是一筆巴哈站內搜尋結果（含命中摘要片段）。
type SearchHit struct {
	ThreadID int64  `json:"thread_id"`
	Title    string `json:"title"`
	SubBoard string `json:"subboard,omitempty"`
	Date     string `json:"date,omitempty"`
	GP       int    `json:"gp"`
	Author   string `json:"author,omitempty"`
	Snippet  string `json:"snippet"`
	URL      string `json:"url"`
	// ArticleType 是命中位置："firstFloor"（第一樓）或 "reply"（回文）。
	ArticleType string `json:"article_type,omitempty"`
	// Floor 是回文樓層（僅 articleType=reply 且站方有提供時）。
	Floor int `json:"floor,omitempty"`
	// Related 為 true 表示這是巴哈標示的「同串其他命中」，不是主結果；
	// total 只計主結果。
	Related bool `json:"related,omitempty"`
}

// webKeyRe 比對 API 摘要裡的命中關鍵字標記，轉成【】讓模型一眼看出命中在哪。
var webKeyRe = regexp.MustCompile(`(?s)<span[^>]*class="search-result_keyword"[^>]*>(.*?)</span>`)

type apiSearchResponse struct {
	Data *apiSearchData `json:"data"`
}

type apiSearchData struct {
	Result      []apiSearchItem `json:"result"`
	Total       int             `json:"total"`
	TotalPage   int             `json:"totalPage"`
	CurrentPage int             `json:"currentPage"`
	Keyword     string          `json:"keyword"`
}

type apiSearchItem struct {
	Sn          int64           `json:"sn"`
	SnA         int64           `json:"snA"`
	Title       string          `json:"title"`
	Content     string          `json:"content"`
	ContentHTML string          `json:"contentHtml"`
	Author      string          `json:"author"`
	Subbtitle   string          `json:"subbtitle"`
	Time        string          `json:"time"`
	Gp          int             `json:"gp"`
	Floor       int             `json:"floor"`
	ArticleType string          `json:"articleType"`
	Related     []apiSearchItem `json:"related"`
}

// ParseAPISearch 解析巴哈站內搜尋 API 的 JSON：回傳命中清單與總筆數
// （total 取自 data.total，只計主結果；related 命中另併入並標 related=true）。
// 回應格式不符（維護頁／端點改動）時回傳錯誤。
func ParseAPISearch(body []byte) ([]SearchHit, int, error) {
	var resp apiSearchResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, 0, fmt.Errorf("無法解析巴哈站內搜尋 API 回應：%w", err)
	}
	if resp.Data == nil {
		return nil, 0, fmt.Errorf("無法解析巴哈站內搜尋 API 回應（缺少 data；可能是維護頁或端點改動）")
	}
	hits := make([]SearchHit, 0, len(resp.Data.Result))
	seen := make(map[string]bool, len(resp.Data.Result)*2)
	add := func(it apiSearchItem, related bool) {
		if it.SnA <= 0 {
			return
		}
		title := clipRunes(CleanHTMLText(it.Title), 200)
		if title == "" {
			return
		}
		key := fmt.Sprintf("s%d", it.Sn)
		if it.Sn <= 0 {
			key = fmt.Sprintf("a%d:%d", it.SnA, it.Floor)
		}
		if seen[key] {
			return
		}
		seen[key] = true
		h := SearchHit{
			ThreadID:    it.SnA,
			Title:       title,
			SubBoard:    CleanHTMLText(it.Subbtitle),
			Date:        it.Time,
			GP:          it.Gp,
			Author:      it.Author,
			URL:         ThreadURL(it.SnA),
			ArticleType: it.ArticleType,
			Related:     related,
		}
		if it.Floor > 0 {
			h.Floor = it.Floor
		}
		src := it.ContentHTML
		if src == "" {
			src = it.Content
		}
		h.Snippet = clipRunes(CleanHTMLText(webKeyRe.ReplaceAllString(src, "【${1}】")), 400)
		hits = append(hits, h)
	}
	// 先收主結果（related=false），再把巴哈標示的同串相關命中補在後面（已出現過的略過）。
	for _, it := range resp.Data.Result {
		add(it, false)
	}
	for _, it := range resp.Data.Result {
		for _, rel := range it.Related {
			add(rel, true)
		}
	}
	return hits, resp.Data.Total, nil
}

// clipRunes 將字串限制在 max 個 rune 內（超過時截斷並加省略號）。
func clipRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// apiBase 回傳巴哈公開 API 網址（無尾斜線）。
func (c *Client) apiBase() string {
	if b := strings.TrimRight(c.APIBase, "/"); b != "" {
		return b
	}
	return DefaultAPIBase
}

// SearchWeb 呼叫巴哈站內搜尋 API 查詢關鍵字，page 從 1 起（每頁 20 筆）。
// 多詞由站方以較寬鬆的方式比對（任一字詞命中即列入，結果會放大；建議單一關鍵字）。
// 回傳該頁命中與主結果總筆數。請求沿用 Client 的禮貌節流與錯誤處理。
func (c *Client) SearchWeb(ctx context.Context, keyword string, page int) ([]SearchHit, int, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, 0, fmt.Errorf("關鍵字不可為空")
	}
	if page <= 0 {
		page = 1
	}
	// 用 %20 表示空白（與搜尋頁前端一致）。
	q := strings.ReplaceAll(url.QueryEscape(keyword), "+", "%20")
	u := fmt.Sprintf("%s/forum/v2/search.php?bsn=%s&q=%s&page=%d", c.apiBase(), BoardBSN, q, page)
	body, err := c.get(ctx, u, webSearchReferer)
	if err != nil {
		return nil, 0, err
	}
	return ParseAPISearch(body)
}
