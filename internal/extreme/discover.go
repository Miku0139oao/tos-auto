// 巴哈手機版哈啦板列表：以關鍵字搜尋並逐頁枚舉彙整串。
package extreme

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// ThreadRef 是列表上的一篇討論串。
type ThreadRef struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

var (
	boardAnchorRe = regexp.MustCompile(`<a id="snA_(\d+)"[^>]*>[\s\S]*?<h4>([\s\S]*?)</h4>`)
	htmlTagRe     = regexp.MustCompile(`<[^>]+>`)
)

// CleanHTMLText 去標籤、解實體、壓縮空白。
func CleanHTMLText(s string) string {
	s = htmlTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

// DiscoverThreads 以關鍵字搜尋巴哈神魔板（bsn=23805），回傳所有命中的討論串。
// 手機版列表每次回傳約 30 筆，並以 `<!--PARA-->` 分隔下一段查詢參數；遇到
// END／NODATA 或超過 maxPages 為止。
func (c *Client) DiscoverThreads(ctx context.Context, keyword string, maxPages int) ([]ThreadRef, error) {
	if strings.TrimSpace(keyword) == "" {
		return nil, fmt.Errorf("關鍵字不可為空")
	}
	if maxPages <= 0 {
		maxPages = 60
	}
	params := url.Values{}
	params.Set("bsn", "23805")
	params.Set("subbsn", "0")
	params.Set("ltype", "")
	params.Set("keyword", keyword)
	params.Set("page", "0")

	var out []ThreadRef
	seen := map[int64]bool{}
	for page := 0; page < maxPages; page++ {
		u := c.BahamutBase + "/ajax/MB_B_2k14.php?" + params.Encode()
		body, err := c.get(ctx, u, c.BahamutBase+"/forum/B.php?bsn=23805")
		if err != nil {
			return out, err
		}
		parts := strings.SplitN(string(body), "<!--PARA-->", 2)
		for _, m := range boardAnchorRe.FindAllStringSubmatch(parts[0], -1) {
			id, _ := strconv.ParseInt(m[1], 10, 64)
			title := CleanHTMLText(m[2])
			if id > 0 && title != "" && !seen[id] {
				seen[id] = true
				out = append(out, ThreadRef{ID: id, Title: title})
			}
		}
		if len(parts) < 2 {
			break
		}
		next := strings.TrimSpace(parts[1])
		if next == "" || next == "END" || next == "NODATA" {
			break
		}
		q, err := url.ParseQuery(next)
		if err != nil {
			return out, fmt.Errorf("解析下一頁參數 %q: %w", next, err)
		}
		if q.Get("page") == params.Get("page") {
			break // 伺服器沒有推進頁碼，避免無限迴圈
		}
		params = q
	}
	return out, nil
}
