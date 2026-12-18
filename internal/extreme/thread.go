// 解析巴哈討論串第一樓：標題、作者、發文時間與 Google 試算表連結。
package extreme

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// ThreadInfo 是彙整串第一樓的摘要。
type ThreadInfo struct {
	ID       int64    `json:"id"`
	Title    string   `json:"title"`
	Author   string   `json:"author"`
	PostedAt string   `json:"posted_at"`
	SheetIDs []string `json:"sheet_ids"`
}

var (
	titleTagRe     = regexp.MustCompile(`(?s)<title>(.*?)</title>`)
	firstArticleRe = regexp.MustCompile(`(?s)<article[^>]*class="cbox_txt"[^>]*>(.*?)</article>`)
	ownerRe        = regexp.MustCompile(`home\.php\?owner=([^"&]+)`)
	postedAtRe     = regexp.MustCompile(`\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}`)
	hrefRe         = regexp.MustCompile(`href="([^"]+)"`)
	sheetIDRe      = regexp.MustCompile(`spreadsheets/d/([A-Za-z0-9_-]{20,})`)
)

// Thread 抓取一篇討論串並解析第一樓的試算表連結。
func (c *Client) Thread(ctx context.Context, id int64) (*ThreadInfo, error) {
	u := fmt.Sprintf("%s/forum/C.php?bsn=23805&snA=%d&bpage=1&ltype=", c.BahamutBase, id)
	body, err := c.get(ctx, u, c.BahamutBase+"/forum/B.php?bsn=23805")
	if err != nil {
		return nil, err
	}
	return ParseThreadPage(id, string(body))
}

// ParseThreadPage 解析討論串 HTML（獨立成函式方便以固定樣本測試）。
func ParseThreadPage(id int64, page string) (*ThreadInfo, error) {
	info := &ThreadInfo{ID: id}
	if m := titleTagRe.FindStringSubmatch(page); len(m) > 1 {
		title := CleanHTMLText(m[1])
		title = strings.TrimSuffix(title, "@神魔之塔 哈啦板 - 巴哈姆特")
		title = strings.TrimSuffix(title, " - 巴哈姆特")
		info.Title = strings.TrimSpace(title)
	}
	// 第一樓的作者與時間位於第一個 cbox_txt 之前的 cbox_man 區塊。
	firstArticle := firstArticleRe.FindStringSubmatchIndex(page)
	headerEnd := len(page)
	articleHTML := ""
	if len(firstArticle) > 0 {
		headerEnd = firstArticle[0]
		articleHTML = page[firstArticle[2]:firstArticle[3]]
	} else {
		// 找不到文章區塊時退而求其次：整頁搜尋 redir 連結。
		articleHTML = page
	}
	header := page[:headerEnd]
	if m := ownerRe.FindStringSubmatch(header); len(m) > 1 {
		info.Author = m[1]
	}
	if m := postedAtRe.FindString(header); m != "" {
		info.PostedAt = m
	}
	seen := map[string]bool{}
	addURL := func(raw string) {
		target := raw
		if strings.Contains(raw, "redir.php?url=") {
			parsed, err := url.Parse(raw)
			if err != nil {
				return
			}
			if target = parsed.Query().Get("url"); target == "" {
				return
			}
		}
		if m := sheetIDRe.FindStringSubmatch(target); len(m) > 1 && !seen[m[1]] {
			seen[m[1]] = true
			info.SheetIDs = append(info.SheetIDs, m[1])
		}
	}
	for _, m := range hrefRe.FindAllStringSubmatch(articleHTML, -1) {
		h := htmlUnescape(m[1])
		if strings.Contains(h, "docs.google.com/spreadsheets") || strings.Contains(h, "redir.php?url=") {
			addURL(h)
		}
	}
	return info, nil
}

// htmlUnescape 僅處理 &amp;（href 內最常見）；避免引入完整實體表。
func htmlUnescape(s string) string {
	return strings.ReplaceAll(s, "&amp;", "&")
}

// ParseThreadID 接受討論串網址或純數字；編號必須為正整數。
func ParseThreadID(s string) (int64, error) {
	s = strings.TrimSpace(s)
	id := int64(0)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		id = n
	} else if m := regexp.MustCompile(`snA=(\d+)`).FindStringSubmatch(s); len(m) > 1 {
		id, _ = strconv.ParseInt(m[1], 10, 64)
	} else {
		return 0, fmt.Errorf("無法解析討論串編號：%q", s)
	}
	if id <= 0 {
		return 0, fmt.Errorf("討論串編號需為正整數：%q", s)
	}
	return id, nil
}
