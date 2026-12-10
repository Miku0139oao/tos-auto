// 巴哈手機版哈啦板列表：解析文章列表 HTML、逐頁枚舉與關鍵字搜尋。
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

// ThreadRef 是列表上的一篇文章（不含內文）。
type ThreadRef struct {
	ID       int64  `json:"thread_id"`
	Title    string `json:"title"`
	Type     string `json:"type"`     // 文章類型：討論／攻略／心得／密技／情報／閒聊…
	SubBoard string `json:"subboard"` // 子板：綜合討論／攻略心得／官方情報／健檢專區…
	Date     string `json:"date"`     // 列表上的時間字串（相對時間或 MM-DD hh:mm）
	GP       int    `json:"gp"`
	Replies  int    `json:"replies"`
	Pinned   bool   `json:"pinned"`
	URL      string `json:"url"`
}

var (
	listItemRe  = regexp.MustCompile(`(?s)<a id="snA_(\d+)"[^>]*>(.*?)</a>`)
	listH4Re    = regexp.MustCompile(`(?s)<h4>(.*?)</h4>`)
	listTypeRe  = regexp.MustCompile(`(?s)<p class="blist1">(.*?)</p>`)
	listDateRe  = regexp.MustCompile(`<span>([^<]*)・([^<]*)</span>`)
	listReplyRe = regexp.MustCompile(`fa-commenting"></i>(\d+)`)
	listGPRe    = regexp.MustCompile(`blist-(?:better|good)">(\d+)`)
	listPinRe   = regexp.MustCompile(`class="b-pin"`)
	htmlTagRe   = regexp.MustCompile(`<[^>]+>`)
)

// ThreadURL 回傳討論串的桌面版網址（給使用者點擊用）。
func ThreadURL(id int64) string {
	return fmt.Sprintf("https://forum.gamer.com.tw/C.php?bsn=%s&snA=%d", BoardBSN, id)
}

// CleanHTMLText 去標籤、解實體、壓縮空白。
func CleanHTMLText(s string) string {
	s = htmlTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

// ParseListing 解析手機版列表 HTML 中的文章（略過廣告與格式異常的項目）。
func ParseListing(page string) []ThreadRef {
	var out []ThreadRef
	for _, m := range listItemRe.FindAllStringSubmatch(page, -1) {
		id, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		block := m[2]
		ref := ThreadRef{ID: id, URL: ThreadURL(id)}
		if t := listH4Re.FindStringSubmatch(block); len(t) > 1 {
			ref.Title = CleanHTMLText(t[1])
		}
		if ref.Title == "" {
			continue // 廣告或格式異常
		}
		if t := listTypeRe.FindStringSubmatch(block); len(t) > 1 {
			// blist1 內含 GP 數字（<span class="blist-better">N</span>），取標籤前的類型文字。
			typ := CleanHTMLText(strings.SplitN(t[1], "<span", 2)[0])
			if typ != "" && typ != "--" {
				ref.Type = typ
			}
		}
		if t := listDateRe.FindStringSubmatch(block); len(t) > 1 {
			ref.Date = strings.TrimSpace(t[1])
			ref.SubBoard = strings.TrimSpace(t[2])
		}
		if t := listReplyRe.FindStringSubmatch(block); len(t) > 1 {
			ref.Replies, _ = strconv.Atoi(t[1])
		}
		if t := listGPRe.FindStringSubmatch(block); len(t) > 1 {
			ref.GP, _ = strconv.Atoi(t[1])
		}
		ref.Pinned = listPinRe.MatchString(block)
		out = append(out, ref)
	}
	return out
}

// ListPage 抓一頁列表；params 形如 bsn=23805&subbsn=0&ltype=&page=0。
// 回傳的 next 是伺服器給的下一段查詢參數；空字串代表沒有下一頁。
func (c *Client) ListPage(ctx context.Context, params string) ([]ThreadRef, string, error) {
	u := c.Base + "/ajax/MB_B_2k14.php?" + params
	body, err := c.get(ctx, u, c.listReferer())
	if err != nil {
		return nil, "", err
	}
	parts := strings.SplitN(string(body), "<!--PARA-->", 2)
	refs := ParseListing(parts[0])
	next := ""
	if len(parts) > 1 {
		next = strings.TrimSpace(parts[1])
		switch next {
		case "", "END", "NODATA":
			next = ""
		}
	}
	return refs, next, nil
}

// Latest 從看板最新文章往回翻 maxPages 頁。
func (c *Client) Latest(ctx context.Context, maxPages int) ([]ThreadRef, error) {
	if maxPages <= 0 {
		maxPages = 1
	}
	if maxPages > 100 {
		maxPages = 100
	}
	params := "bsn=" + BoardBSN + "&subbsn=0&ltype=&page=0"
	seen := map[int64]bool{}
	var out []ThreadRef
	for i := 0; i < maxPages; i++ {
		refs, next, err := c.ListPage(ctx, params)
		if err != nil {
			return out, err
		}
		out = appendUniqueRefs(out, seen, refs)
		if next == "" || next == params {
			break
		}
		params = next
	}
	return out, nil
}

// Search 以關鍵字搜尋看板（手機版 AJAX 搜尋），逐頁枚舉結果。
func (c *Client) Search(ctx context.Context, keyword string, maxPages int) ([]ThreadRef, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, fmt.Errorf("關鍵字不可為空")
	}
	if maxPages <= 0 {
		maxPages = 4
	}
	if maxPages > 60 {
		maxPages = 60
	}
	params := url.Values{}
	params.Set("bsn", BoardBSN)
	params.Set("subbsn", "0")
	params.Set("ltype", "")
	params.Set("keyword", keyword)
	params.Set("page", "0")

	seen := map[int64]bool{}
	var out []ThreadRef
	for i := 0; i < maxPages; i++ {
		refs, next, err := c.ListPage(ctx, params.Encode())
		if err != nil {
			return out, err
		}
		out = appendUniqueRefs(out, seen, refs)
		if next == "" {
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

func appendUniqueRefs(out []ThreadRef, seen map[int64]bool, refs []ThreadRef) []ThreadRef {
	for _, r := range refs {
		if r.ID <= 0 || seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		out = append(out, r)
	}
	return out
}
