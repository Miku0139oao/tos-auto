// 巴哈手機版文章頁（C.php）：解析標題、作者、發文時間、GP 與第一樓內文。
package forum

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Article 是一篇討論串第一樓的內容。
type Article struct {
	ID       int64  `json:"thread_id"`
	Title    string `json:"title"`
	Author   string `json:"author"`
	PostedAt string `json:"posted_at"`
	GP       int    `json:"gp"`
	Body     string `json:"body"`
	Images   int    `json:"images"`
}

var (
	titleTagRe = regexp.MustCompile(`(?s)<title>(.*?)</title>`)
	// 第一樓的 class 可能是「cbox_txt」或「cbox_txt editor1」等變體，取包含 cbox_txt 者。
	firstArtRe = regexp.MustCompile(`(?s)<article[^>]*class="[^"]*\bcbox_txt\b[^"]*"[^>]*>(.*?)</article>`)
	ownerRe    = regexp.MustCompile(`home\.php\?owner=([^"&]+)`)
	postedAtRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}`)
	gpCountRe  = regexp.MustCompile(`gp-count"[^>]*>(\d+)`)

	imgTagRe   = regexp.MustCompile(`(?is)<img[^>]*>`)
	videoTagRe = regexp.MustCompile(`(?is)<(?:iframe|video)[^>]*>`)
	brTagRe    = regexp.MustCompile(`(?is)<br\s*/?>`)
	blockEndRe = regexp.MustCompile(`(?is)</(?:p|div|h[1-6]|li|blockquote|tr|td|th|table|section)>`)
	imgRunsRe  = regexp.MustCompile(`(?:\[圖片\]){2,}`)
)

// FetchArticle 抓取一篇討論串（第一頁）並解析第一樓。
func (c *Client) FetchArticle(ctx context.Context, id int64) (*Article, error) {
	if id <= 0 {
		return nil, fmt.Errorf("討論串編號無效：%d", id)
	}
	u := fmt.Sprintf("%s/forum/C.php?bsn=%s&snA=%d&bpage=1&ltype=", c.Base, BoardBSN, id)
	body, err := c.get(ctx, u, c.listReferer())
	if err != nil {
		return nil, err
	}
	return ParseArticle(id, string(body))
}

// ParseArticle 解析討論串 HTML（獨立成函式方便以固定樣本測試）。
// 只取第一樓：攻略、教學、彙整類文章的知識幾乎都在一樓，回覆另行處理。
func ParseArticle(id int64, page string) (*Article, error) {
	a := &Article{ID: id}
	if m := titleTagRe.FindStringSubmatch(page); len(m) > 1 {
		title := CleanHTMLText(m[1])
		for _, suffix := range []string{"@神魔之塔 哈啦板 - 巴哈姆特", " - 巴哈姆特"} {
			title = strings.TrimSuffix(title, suffix)
		}
		a.Title = strings.TrimSpace(title)
	}
	// 第一樓的作者與時間位於第一個 cbox_txt 之前的 cbox_man 區塊。
	bodyIdx := firstArtRe.FindStringSubmatchIndex(page)
	header := page
	if len(bodyIdx) > 0 {
		header = page[:bodyIdx[0]]
	}
	if m := ownerRe.FindStringSubmatch(header); len(m) > 1 {
		name := m[1]
		if dec, err := url.QueryUnescape(name); err == nil {
			name = dec
		}
		a.Author = name
	}
	if t := postedAtRe.FindString(header); t != "" {
		a.PostedAt = t
	}
	if m := gpCountRe.FindStringSubmatch(header); len(m) > 1 {
		a.GP, _ = strconv.Atoi(m[1])
	}
	// 沒有第一樓區塊就不是文章頁（可能是轉址後的看板頁、刪文頁或維修頁）；
	// 這種頁面即使有 <title> 也不能當成解析成功，否則會寫入錯誤標題與空內文。
	if len(bodyIdx) < 4 {
		return nil, fmt.Errorf("無法解析討論串 %d：頁面不是文章頁（找不到第一樓內文）", id)
	}
	a.Body, a.Images = htmlToText(page[bodyIdx[2]:bodyIdx[3]])
	if strings.TrimSpace(a.Body) == "" {
		return nil, fmt.Errorf("討論串 %d 第一樓沒有可解析的文字（可能是空白文或頁面格式改變）", id)
	}
	return a, nil
}

// htmlToText 把 HTML 內文轉為純文字：保留段落換行，圖片與影片以標記表示，
// 連續圖片壓縮為一個標記（原圖數量計入 images）。
func htmlToText(s string) (string, int) {
	images := len(imgTagRe.FindAllStringIndex(s, -1))
	s = videoTagRe.ReplaceAllString(s, "\n[影片]\n")
	s = imgTagRe.ReplaceAllString(s, "[圖片]")
	s = brTagRe.ReplaceAllString(s, "\n")
	s = blockEndRe.ReplaceAllString(s, "\n")
	s = htmlTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, " ", " ")
	s = imgRunsRe.ReplaceAllString(s, "[圖片]")

	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, ln := range lines {
		ln = strings.TrimSpace(strings.Join(strings.Fields(ln), " "))
		if ln == "" {
			blank++
			if blank > 1 {
				continue // 最多保留一個空行
			}
			out = append(out, "")
			continue
		}
		blank = 0
		out = append(out, ln)
	}
	return strings.TrimSpace(strings.Join(out, "\n")), images
}
