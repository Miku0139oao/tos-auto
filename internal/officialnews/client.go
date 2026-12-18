package officialnews

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// 官方消息來源常數（公開資訊，見 doc.go）。
const (
	SiteName       = "神魔之塔官方網站"
	SiteURL        = "https://towerofsaviors.com/"
	DefaultAPIBase = "https://public-api.wordpress.com/rest/v1.1/sites/towerofsaviors.com"

	userAgent        = "tos-auto-officialnews/1.0 (+https://github.com/Miku0139oao/tos-auto)"
	maxResponseBytes = int64(64 << 20) // 單頁 100 篇含內文約 2–4 MiB，上限 64 MiB
	apiFields        = "ID,date,modified,title,URL,content,featured_image,post_thumbnail,categories,author"
	// apiLightFields 是全量 diff 對帳的列表欄位：只要 ID 與時間，每頁回應僅數 KB。
	apiLightFields = "ID,date,modified"
	wpRetries      = 3
)

type wpThumb struct {
	URL string `json:"URL"`
}

// wpPost 是 WordPress.com REST API 的單篇文章（只解我們要的欄位）。
type wpPost struct {
	ID            int64    `json:"ID"`
	Date          string   `json:"date"`
	Modified      string   `json:"modified"`
	Title         string   `json:"title"`
	URL           string   `json:"URL"`
	Content       string   `json:"content"`
	FeaturedImage string   `json:"featured_image"`
	PostThumbnail *wpThumb `json:"post_thumbnail"`
	Categories    map[string]struct {
		ID   int64  `json:"ID"`
		Name string `json:"name"`
	} `json:"categories"`
	Author *struct {
		Name string `json:"name"`
	} `json:"author"`
}

type wpPage struct {
	Found int      `json:"found"`
	Posts []wpPost `json:"posts"`
}

type wpClient struct {
	base  string
	httpc *http.Client
}

func newWPClient(opts Options) *wpClient {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = DefaultAPIBase
	}
	hc := opts.Client
	if hc == nil {
		hc = &http.Client{Timeout: 90 * time.Second}
	}
	return &wpClient{base: base, httpc: hc}
}

// wpRetryBackoff 回傳第 attempt 次重試前要等多久（1s、4s…）；測試可覆寫成 0。
var wpRetryBackoff = func(attempt int) time.Duration {
	return time.Duration(attempt*attempt) * time.Second
}

// get 呼叫相對路徑（已含 query）；網路錯誤與 429／5xx 重試（最多 wpRetries 次），
// 其餘狀態碼原樣回傳給呼叫端判斷（例如 404）。
func (c *wpClient) get(ctx context.Context, path string) (int, []byte, error) {
	u := c.base + path
	var lastErr error
	for attempt := 0; attempt < wpRetries; attempt++ {
		if attempt > 0 {
			if !sleepCtx(ctx, wpRetryBackoff(attempt)) {
				return 0, nil, ctx.Err()
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Accept", "application/json")
		resp, err := c.httpc.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		resp.Body.Close()
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d：%s", resp.StatusCode, snippet(body))
			continue
		}
		return resp.StatusCode, body, nil
	}
	return 0, nil, fmt.Errorf("官方消息 API 請求失敗：%w", lastErr)
}

// page 呼叫 /posts 端點（列表）。
func (c *wpClient) page(ctx context.Context, params url.Values) (wpPage, error) {
	status, body, err := c.get(ctx, "/posts?"+params.Encode())
	if err != nil {
		return wpPage{}, err
	}
	if status != http.StatusOK {
		return wpPage{}, fmt.Errorf("官方消息 API HTTP %d：%s", status, snippet(body))
	}
	var p wpPage
	if err := json.Unmarshal(body, &p); err != nil {
		return wpPage{}, fmt.Errorf("解析官方消息 API 回應：%w", err)
	}
	return p, nil
}

// post 取單篇文章（即時查詢，以及全量對帳時只重抓新增／修改的文章用）。
// 文章不存在（404）回 found=false、不視為錯誤。
func (c *wpClient) post(ctx context.Context, id int64) (wpPost, bool, error) {
	q := url.Values{}
	q.Set("fields", apiFields)
	status, body, err := c.get(ctx, "/posts/"+strconv.FormatInt(id, 10)+"?"+q.Encode())
	if err != nil {
		return wpPost{}, false, err
	}
	if status == http.StatusNotFound {
		return wpPost{}, false, nil
	}
	if status != http.StatusOK {
		return wpPost{}, false, fmt.Errorf("官方消息 API HTTP %d：%s", status, snippet(body))
	}
	var p wpPost
	if err := json.Unmarshal(body, &p); err != nil {
		return wpPost{}, false, fmt.Errorf("解析官方消息 API 回應：%w", err)
	}
	return p, true, nil
}

func snippet(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	if len([]rune(s)) > 160 {
		s = string([]rune(s)[:160]) + "…"
	}
	return s
}

func parseWPTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

// convertPost 把一篇 WordPress 文章轉成 official_news 資料列（清理內文、算摘要與分類）。
func convertPost(p wpPost, fetchedAt string) (db.OfficialNews, error) {
	if p.ID <= 0 {
		return db.OfficialNews{}, fmt.Errorf("貼文缺少 ID")
	}
	pub, err := parseWPTime(p.Date)
	if err != nil {
		return db.OfficialNews{}, fmt.Errorf("貼文 %d 發佈時間 %q 無法解析：%w", p.ID, p.Date, err)
	}
	mod := pub
	if p.Modified != "" {
		if m, merr := parseWPTime(p.Modified); merr == nil {
			mod = m
		}
	}
	title := NormalizeTitle(p.Title)
	if title == "" {
		title = fmt.Sprintf("（無標題 #%d）", p.ID)
	}
	cats := make([]string, 0, len(p.Categories))
	for name, c := range p.Categories {
		if name = strings.TrimSpace(name); name == "" {
			name = strings.TrimSpace(c.Name)
		}
		if name != "" {
			cats = append(cats, name)
		}
	}
	sort.Strings(cats)
	san := SanitizeContent(p.Content)
	images := san.Images
	if images == nil {
		images = []string{}
	}
	author := ""
	if p.Author != nil {
		author = strings.TrimSpace(p.Author.Name)
	}
	link := strings.TrimSpace(p.URL)
	if link == "" {
		link = fmt.Sprintf("https://towerofsaviors.com/?p=%d", p.ID)
	}
	cover := ""
	if p.PostThumbnail != nil && p.PostThumbnail.URL != "" {
		cover = normalizeImageURL(p.PostThumbnail.URL, CoverImageWidth)
	}
	if cover == "" && p.FeaturedImage != "" {
		cover = normalizeImageURL(p.FeaturedImage, CoverImageWidth)
	}
	return db.OfficialNews{
		ID:          p.ID,
		Title:       title,
		URL:         link,
		PublishedAt: pub.Format(time.RFC3339),
		ModifiedAt:  mod.Format(time.RFC3339),
		Category:    DeriveCategory(title, cats),
		Categories:  cats,
		Summary:     summaryOf(title, san.Text),
		CoverURL:    cover,
		ContentHTML: san.HTML,
		ContentText: san.Text,
		Images:      images,
		Author:      author,
		FetchedAt:   fetchedAt,
	}, nil
}

// postModifiedUTC 回傳貼文的修改時間（UTC RFC3339；缺值時退回發佈時間）。
func postModifiedUTC(p wpPost) string {
	if m, err := parseWPTime(p.Modified); err == nil {
		return m.Format(time.RFC3339)
	}
	if m, err := parseWPTime(p.Date); err == nil {
		return m.Format(time.RFC3339)
	}
	return ""
}
