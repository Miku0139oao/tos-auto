// 巴哈手機版文章頁（C.php）：解析標題、作者、發文時間、GP、第一樓內文與回文。
package forum

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"sort"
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

// Reply 是一則回文（樓層 >= 2）。
type Reply struct {
	Floor    int    `json:"floor"`
	Author   string `json:"author,omitempty"`
	PostedAt string `json:"posted_at,omitempty"`
	Body     string `json:"body"`
	Images   int    `json:"images,omitempty"`
}

var (
	titleTagRe = regexp.MustCompile(`(?s)<title>(.*?)</title>`)
	// 第一樓的 class 可能是「cbox_txt」或「cbox_txt editor1」等變體，取包含 cbox_txt 者。
	firstArtRe = regexp.MustCompile(`(?s)<article[^>]*class="[^"]*\bcbox_txt\b[^"]*"[^>]*>(.*?)</article>`)
	ownerRe    = regexp.MustCompile(`home\.php\?owner=([^"&]+)`)
	postedAtRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}`)
	gpCountRe  = regexp.MustCompile(`gp-count"[^>]*>(\d+)`)

	// 每層樓＝cbox_man（作者／時間／樓層）＋其後的 cbox_txt article（內文）。
	// 手機版一頁 20 樓；頁碼選單為「N 頁 / M 頁」的 <option>。
	// 解析時以 cbox_man 起點切塊、每塊只配自己的 article：刪文佔位（有 cbox_man
	// 卻沒有 cbox_txt）不會把下一樓的內文誤配到前一樓。
	// class 容忍額外變體（如 cbox_man foo），與 firstArtRe 對 cbox_txt 的容忍一致：
	// 若只接受恰為 cbox_man，站方加 class 時 ParseArticle 仍成功而回文全空，
	// complete=true 的 prune 會把既有回文清光。
	postStartRe  = regexp.MustCompile(`<div class="cbox_man[^"]*">`)
	floorRe      = regexp.MustCompile(`cbox_man-floor">#(\d+)`)
	pageOptionRe = regexp.MustCompile(`<option value="\d+"[^>]*>\s*\d+\s*頁\s*/\s*(\d+)\s*頁`)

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
// 只取第一樓；回文由 ParseReplies 解析（通關隊長彙整類文章的通關紀錄在回文裡）。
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
	// GP 位於第一篇 article 之後的互動按鈕區（不在 header 內）：對整頁取第一個
	// gp-count。實測線上頁面（732325/697991/732368）第一個 gp-count 都是本文的 GP，
	// 只找 header 會永遠解析成 0。
	if m := gpCountRe.FindStringSubmatch(page); len(m) > 1 {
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

// ParseReplies 解析一頁文章頁中的回文（略過第一樓）。每頁最多 20 樓。
func ParseReplies(page string) []Reply {
	locs := postStartRe.FindAllStringIndex(page, -1)
	var out []Reply
	for i, loc := range locs {
		end := len(page)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		block := page[loc[0]:end]
		fm := floorRe.FindStringSubmatch(block)
		if len(fm) < 2 {
			continue
		}
		floor, _ := strconv.Atoi(fm[1])
		if floor <= 1 {
			continue
		}
		// 只配這一塊自己的內文；刪文佔位（沒有 cbox_txt）直接略過。
		am := firstArtRe.FindStringSubmatchIndex(block)
		if len(am) < 4 {
			continue
		}
		header := block[:am[0]]
		r := Reply{Floor: floor}
		if m := ownerRe.FindStringSubmatch(header); len(m) > 1 {
			name := m[1]
			if dec, err := url.QueryUnescape(name); err == nil {
				name = dec
			}
			r.Author = name
		}
		if t := postedAtRe.FindString(header); t != "" {
			r.PostedAt = t
		}
		r.Body, r.Images = htmlToText(block[am[2]:am[3]])
		if strings.TrimSpace(r.Body) == "" {
			continue
		}
		out = append(out, r)
	}
	return out
}

// parseTotalPages 從頁碼選單（「1 頁 / 4 頁」）取總頁數；沒有選單代表只有一頁。
func parseTotalPages(page string) int {
	total := 1
	for _, m := range pageOptionRe.FindAllStringSubmatch(page, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && n > total {
			total = n
		}
	}
	return total
}

// ThreadOptions 控制回文抓取範圍。
type ThreadOptions struct {
	// AllReplies 為 true 時抓取所有頁面的回文；false 時只解析第一頁（前 20 樓），
	// 但標題含「彙整」的討論串一律視為 AllReplies——通關隊長彙整的知識在回文裡，
	// 且回文以卡片編號記載（例如「11201/54/1 排行」），不抓就查不到。
	AllReplies bool
	// MaxPages 是回文頁數上限（<=0 時用 maxReplyPages）。
	MaxPages int
	// SinceFloor > 0 代表已收錄到第 SinceFloor 樓（增量刷新用）：只補抓第
	// SinceFloor+1 樓所在頁到最末頁（沒有新頁時重抓最末頁，該頁尾端可能再長出
	// 回文），不從第 2 頁重掃；不完整（Complete=false），Upsert 不會修剪既有回文。
	SinceFloor int
}

// Thread 是一篇討論串的第一樓與（可取得的）回文。
type Thread struct {
	Article    *Article
	Replies    []Reply
	TotalPages int
	// Complete 為 true 表示所有頁面的回文都已抓取（未因上限或錯誤中斷）。
	Complete bool
}

// maxReplyPages 是單一串最多抓幾頁回文（每頁 20 樓；30 頁＝600 樓）。
const maxReplyPages = 30

// FetchThread 抓取一篇討論串：第一樓＋回文。標題含「彙整」或 opts.AllReplies
// 為 true 時逐頁抓完回文；其餘只解析第一頁（零額外請求）。
func (c *Client) FetchThread(ctx context.Context, id int64, opts ThreadOptions) (*Thread, error) {
	if id <= 0 {
		return nil, fmt.Errorf("討論串編號無效：%d", id)
	}
	u := fmt.Sprintf("%s/forum/C.php?bsn=%s&snA=%d&bpage=1&ltype=", c.Base, BoardBSN, id)
	body, err := c.get(ctx, u, c.listReferer())
	if err != nil {
		return nil, err
	}
	art, err := ParseArticle(id, string(body))
	if err != nil {
		return nil, err
	}
	th := &Thread{Article: art, TotalPages: parseTotalPages(string(body))}
	th.Replies = append(th.Replies, ParseReplies(string(body))...)

	full := opts.AllReplies || strings.Contains(art.Title, "彙整")
	maxPages := opts.MaxPages
	if maxPages <= 0 {
		maxPages = maxReplyPages
	}
	if !full || th.TotalPages <= 1 {
		// 只有一頁（或無須逐頁）時視為完整；但整串解析不到任何回文時不能宣稱完整，
		// 因為 complete=true 的 prune 會把先前收錄的回文清光（維護頁、版面改版）。
		th.Complete = th.TotalPages <= 1 && len(th.Replies) > 0
		return th, nil
	}
	pages := th.TotalPages
	if pages > maxPages {
		pages = maxPages
	}
	startPage := 2
	if opts.SinceFloor > 0 {
		// 每頁 20 樓：第 n 樓所在頁 = ceil(n/20)。從已收錄最高樓的下一樓所在頁
		// 補抓到最末頁；下一樓已經超過最末頁時仍重抓最末頁（頁尾可能有新回文）。
		startPage = (opts.SinceFloor + 20) / 20
		if startPage > pages {
			startPage = pages
		}
		if startPage < 2 {
			startPage = 2
		}
	}
	// 只有從第 2 頁一路抓到最末頁才可能完整；增量模式從中間頁開始時為不完整。
	th.Complete = startPage == 2 && pages >= th.TotalPages
	if len(th.Replies) == 0 {
		// 第一頁（第 2–20 樓）解析不到任何回文：頁面異常或版面改版，不可信任。
		th.Complete = false
	}
	seen := make(map[int]bool, len(th.Replies))
	for _, r := range th.Replies {
		seen[r.Floor] = true
	}
	for p := startPage; p <= pages; p++ {
		u := fmt.Sprintf("%s/forum/C.php?bsn=%s&snA=%d&bpage=1&ltype=&page=%d", c.Base, BoardBSN, id, p)
		page, err := c.get(ctx, u, c.listReferer())
		if err != nil {
			if errors.Is(err, ErrThrottled) {
				return nil, err // 限流要中止整批，不要換下一串繼續打
			}
			// context 取消／逾時不是「頁面內容異常」：回傳錯誤，避免把殘缺結果
			// 當成功（例如被 live 快取保存或寫入 DB）。
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			th.Complete = false
			break
		}
		replies := ParseReplies(string(page))
		fresh := 0
		for _, r := range replies {
			if !seen[r.Floor] {
				fresh++
			}
		}
		// 正常分頁每頁都應帶來新樓層；解析 0 則或全是重複樓層，代表站方回了
		// 維護頁／防爬頁，或忽略 page 參數又回第一頁——這種頁面不能算完整抓取。
		if fresh == 0 {
			th.Complete = false
		}
		for _, r := range replies {
			seen[r.Floor] = true
		}
		th.Replies = append(th.Replies, replies...)
	}
	th.Replies = dedupeReplies(th.Replies)
	if len(th.Replies) == 0 {
		th.Complete = false
	}
	return th, nil
}

// dedupeReplies 依樓層去重（頁面重疊或站方分頁異常時保留第一筆），並依樓層排序。
func dedupeReplies(replies []Reply) []Reply {
	if len(replies) < 2 {
		return replies
	}
	seen := make(map[int]bool, len(replies))
	out := replies[:0]
	for _, r := range replies {
		if seen[r.Floor] {
			continue
		}
		seen[r.Floor] = true
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Floor < out[j].Floor })
	return out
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
