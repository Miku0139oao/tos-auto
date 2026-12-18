package officialnews

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	// ContentImageWidth 是內文圖片改寫為 i0.wp.com 縮圖時的寬度（保留長寬比；
	// 原圖可達 8MB，w=1200 約 1MB 且瀏覽器會自動拿到 WebP）。
	ContentImageWidth = 1200
	// CoverImageWidth 是封面縮圖寬度。
	CoverImageWidth = 640

	// CelebrationCategory 是「慶祝活動」系列（標題以「慶祝活動」開頭的公告）的顯示分類。
	CelebrationCategory = "慶祝活動"
	// OtherCategory 是沒有分類可用時的後備顯示分類。
	OtherCategory = "其他"

	summaryMaxRunes = 120
)

var (
	reHTMLTag   = regexp.MustCompile(`<[^>]*>`)
	reYouTubeID = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)
)

// Sanitized 是一篇官方文章內文清理後的結果。
type Sanitized struct {
	HTML   string   // 白名單清理後的 HTML（站內詳情頁直接顯示）
	Text   string   // 純文字（區塊間以換行分隔；搜尋與 MCP 用）
	Images []string // 內文圖片 URL（正規化後的 i0.wp.com 縮圖，依出現順序去重）
}

// 允許保留的標籤（其餘一律拆殼保留文字，dangerous 者連內容丟棄）。
//
//nolint:unused // 文件用清單，實際判斷在 sanitizeOne。
var allowedTags = map[string]bool{
	"p": true, "div": true, "br": true, "hr": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"strong": true, "b": true, "em": true, "i": true, "sup": true, "sub": true,
	"del": true, "s": true, "blockquote": true, "pre": true, "code": true,
	"ul": true, "ol": true, "li": true,
	"table": true, "thead": true, "tbody": true, "tfoot": true, "tr": true,
	"th": true, "td": true, "caption": true,
	"figure": true, "figcaption": true, "details": true, "summary": true,
	"img": true, "a": true, "iframe": true,
}

// dropWithContent 是整棵子樹丟棄的標籤（程式、樣式、表單與向量圖等）。
var dropWithContent = map[string]bool{
	"script": true, "style": true, "noscript": true, "template": true,
	"svg": true, "math": true, "canvas": true, "object": true, "embed": true,
	"form": true, "input": true, "button": true, "select": true, "textarea": true,
	"option": true, "link": true, "meta": true, "base": true, "title": true,
	"colgroup": true, "col": true,
}

// SanitizeContent 以白名單清理官方文章的 HTML 內文，同時抽純文字與圖片清單。
// 解析前先把過深的巢狀壓平（capNestingDepth；x/net/html 超過 512 層會解析失敗）。
// 任何解析錯誤都退回「全去掉標籤的純文字」，絕不原樣輸出未清理的 HTML。
func SanitizeContent(raw string) Sanitized {
	ctx := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(capNestingDepth(raw)), ctx)
	if err != nil {
		text := cleanText(html.UnescapeString(reHTMLTag.ReplaceAllString(raw, " ")))
		return Sanitized{Text: text}
	}
	st := &sanitizeState{seen: map[string]struct{}{}}
	var out []*html.Node
	for _, n := range nodes {
		out = append(out, st.one(n)...)
	}
	var hb strings.Builder
	for _, n := range out {
		_ = html.Render(&hb, n)
	}
	var tb strings.Builder
	for _, n := range out {
		writeText(&tb, n)
	}
	return Sanitized{
		HTML:   strings.TrimSpace(hb.String()),
		Text:   cleanText(tb.String()),
		Images: st.images,
	}
}

// maxParseDepth 是解析前允許的最大巢狀深度。x/net/html 的解析器在 open-element
// stack 超過 512 層時會讓 ParseFragment 回錯（整個 content_html 與圖片清單被
// 丟棄）；超過此深度的開標籤連同對應結束標籤一起省略（文字保留，script／style
// 等 raw text 的內容一併省略），讓解析不會因巢狀過深而失敗。
const maxParseDepth = 200

var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
	"img": true, "input": true, "link": true, "meta": true, "param": true,
	"source": true, "track": true, "wbr": true,
}

var rawTextElements = map[string]bool{
	"script": true, "style": true, "textarea": true, "title": true, "xmp": true,
	"noembed": true, "noframes": true, "iframe": true,
}

// capNestingDepth 用 tokenizer 走一遍原始 HTML，省略深度超過 maxParseDepth 的
// 開／結束標籤（內容文字保留；被省略的若是 script／style 等 raw text 元素，
// 其內容文字也省略，避免外洩到清理結果）。其餘位元組原樣輸出。
func capNestingDepth(raw string) string {
	z := html.NewTokenizer(strings.NewReader(raw))
	var b strings.Builder
	b.Grow(len(raw))
	depth, skipped := 0, 0
	skipRaw := false
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		rawTok := z.Raw()
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			tag := strings.ToLower(string(name))
			if tt == html.StartTagToken && !voidElements[tag] {
				if skipRaw || depth >= maxParseDepth {
					skipped++
					if rawTextElements[tag] && !skipRaw {
						skipRaw = true
					}
					continue
				}
				depth++
			}
			b.Write(rawTok)
		case html.EndTagToken:
			if skipRaw {
				skipRaw = false
				if skipped > 0 {
					skipped--
				}
				continue
			}
			if skipped > 0 {
				skipped--
				continue
			}
			if depth > 0 {
				depth--
			}
			b.Write(rawTok)
		case html.TextToken:
			if skipRaw {
				continue
			}
			b.Write(rawTok)
		default:
			if skipRaw {
				continue
			}
			b.Write(rawTok)
		}
	}
	return b.String()
}

type sanitizeState struct {
	images   []string
	seen     map[string]struct{}
	inAnchor int // 目前正在處理的 <a> 深度（巢狀 <a> 拆殼）
}

func (s *sanitizeState) children(n *html.Node) []*html.Node {
	var out []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		out = append(out, s.one(c)...)
	}
	return out
}

// one 清理單一節點，回傳取代它的節點清單（空＝丟棄；多個＝拆殼）。
func (s *sanitizeState) one(n *html.Node) []*html.Node {
	switch n.Type {
	case html.TextNode:
		return []*html.Node{{Type: html.TextNode, Data: n.Data}}
	case html.CommentNode, html.DoctypeNode:
		return nil
	case html.ElementNode:
	default:
		return nil
	}
	tag := strings.ToLower(n.Data)
	if dropWithContent[tag] {
		return nil
	}
	switch tag {
	case "iframe":
		if f := youtubeEmbedNode(n); f != nil {
			return []*html.Node{f}
		}
		return nil
	case "img":
		if img := s.imgNode(n); img != nil {
			return []*html.Node{img}
		}
		return nil
	case "a":
		return s.anchor(n)
	}
	if !allowedTags[tag] {
		// 未在白名單的標籤（span／font／mark／section…）拆殼：保留子節點、丢掉標籤與屬性。
		return s.children(n)
	}
	var attrs []html.Attribute
	switch tag {
	case "ol":
		if start, err := strconv.Atoi(strings.TrimSpace(attrVal(n, "start"))); err == nil && start > 0 && start < 100000 {
			attrs = append(attrs, html.Attribute{Key: "start", Val: strconv.Itoa(start)})
		}
	case "details":
		if hasAttr(n, "open") {
			attrs = append(attrs, html.Attribute{Key: "open", Val: ""})
		}
	case "td", "th":
		for _, key := range []string{"colspan", "rowspan"} {
			if v, err := strconv.Atoi(strings.TrimSpace(attrVal(n, key))); err == nil && v >= 1 && v <= 50 {
				attrs = append(attrs, html.Attribute{Key: key, Val: strconv.Itoa(v)})
			}
		}
	}
	return []*html.Node{el(tag, attrs, s.children(n))}
}

func (s *sanitizeState) imgNode(n *html.Node) *html.Node {
	src := normalizeImageURL(attrVal(n, "src"), ContentImageWidth)
	if src == "" {
		return nil
	}
	attrs := []html.Attribute{{Key: "src", Val: src}}
	alt := strings.Join(strings.Fields(attrVal(n, "alt")), " ")
	if utf8.RuneCountInString(alt) > 200 {
		alt = string([]rune(alt)[:200])
	}
	attrs = append(attrs, html.Attribute{Key: "alt", Val: alt})
	w, werr := strconv.Atoi(strings.TrimSpace(attrVal(n, "width")))
	h, herr := strconv.Atoi(strings.TrimSpace(attrVal(n, "height")))
	if werr == nil && herr == nil && w >= 1 && h >= 1 && w <= 4096 && h <= 4096 {
		attrs = append(attrs,
			html.Attribute{Key: "width", Val: strconv.Itoa(w)},
			html.Attribute{Key: "height", Val: strconv.Itoa(h)})
	}
	attrs = append(attrs,
		html.Attribute{Key: "loading", Val: "lazy"},
		html.Attribute{Key: "decoding", Val: "async"})
	if _, ok := s.seen[src]; !ok {
		s.seen[src] = struct{}{}
		s.images = append(s.images, src)
	}
	return el("img", attrs, nil)
}

func (s *sanitizeState) anchor(n *html.Node) []*html.Node {
	href := cleanHref(attrVal(n, "href"))
	if href == "" || s.inAnchor > 0 {
		// 無效連結，或巢狀 <a>（x/net/html 的 foster parenting 可產生；HTML 不合規，
		// 瀏覽器重解析會把它拆成兄弟節點）：拆殼保留文字。
		return s.children(n)
	}
	s.inAnchor++
	kids := s.children(n)
	s.inAnchor--
	attrs := []html.Attribute{
		{Key: "href", Val: href},
		{Key: "target", Val: "_blank"},
		{Key: "rel", Val: "noopener noreferrer nofollow"},
	}
	return []*html.Node{el("a", attrs, kids)}
}

// youtubeEmbedNode 只放行 YouTube 嵌入並改寫為隱私增強網域；其餘 iframe 丟棄。
func youtubeEmbedNode(n *html.Node) *html.Node {
	src := strings.TrimSpace(html.UnescapeString(attrVal(n, "src")))
	if src == "" {
		return nil
	}
	if strings.HasPrefix(src, "//") {
		src = "https:" + src
	}
	u, err := url.Parse(src)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil
	}
	switch strings.ToLower(u.Hostname()) {
	case "www.youtube.com", "youtube.com", "m.youtube.com", "www.youtube-nocookie.com", "youtube-nocookie.com":
	default:
		return nil
	}
	if !strings.HasPrefix(u.Path, "/embed/") {
		return nil
	}
	id := strings.TrimSuffix(strings.TrimPrefix(u.Path, "/embed/"), "/")
	if !reYouTubeID.MatchString(id) {
		return nil
	}
	attrs := []html.Attribute{
		{Key: "src", Val: "https://www.youtube-nocookie.com/embed/" + id},
		{Key: "title", Val: "YouTube 影片"},
		{Key: "loading", Val: "lazy"},
		{Key: "referrerpolicy", Val: "strict-origin-when-cross-origin"},
		{Key: "allowfullscreen", Val: ""},
	}
	return el("iframe", attrs, nil)
}

// normalizeImageURL 正規化圖片網址：
//   - i0~i3.wp.com 與 towerofsaviors.com 的圖片一律改寫成 i0.wp.com 縮圖
//     （?w=<width>&ssl=1；原圖不動、Photon 不會放大）；
//   - 其他 http(s) 圖片保留（http 升級為 https，避免被混合內容政策封鎖）；
//   - 其餘（data:、javascript:、相對路徑、空白）丟棄回傳空字串。
func normalizeImageURL(raw string, width int) string {
	s := strings.TrimSpace(html.UnescapeString(raw))
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "//") {
		s = "https:" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return ""
	}
	host := strings.ToLower(u.Hostname())
	var path string
	switch host {
	case "i0.wp.com", "i1.wp.com", "i2.wp.com", "i3.wp.com":
		path = u.EscapedPath()
	case "towerofsaviors.com", "www.towerofsaviors.com":
		path = "/towerofsaviors.com" + u.EscapedPath()
	default:
		u.Scheme = "https"
		u.Host = strings.ToLower(u.Host)
		u.Fragment = ""
		return u.String()
	}
	if path == "" || path == "/" {
		return ""
	}
	q := url.Values{}
	if width > 0 {
		q.Set("w", strconv.Itoa(width))
	}
	q.Set("ssl", "1")
	return "https://i0.wp.com" + path + "?" + q.Encode()
}

// cleanHref 只放行 http(s) 與 mailto 連結；相對路徑解析為官網絕對網址。
// 不合格（javascript:、data:、頁內錨點…）回傳空字串，呼叫端改為拆掉 <a>。
func cleanHref(raw string) string {
	s := strings.TrimSpace(html.UnescapeString(raw))
	if s == "" || strings.HasPrefix(s, "#") {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	if u.Scheme == "" && u.Host != "" {
		// 協定相對連結（//example.com/x）補成 https。
		u.Scheme = "https"
	} else if u.Scheme == "" {
		base, berr := url.Parse(SiteURL)
		if berr != nil {
			return ""
		}
		u = base.ResolveReference(u)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		u.Scheme = "https"
		return u.String()
	case "mailto":
		return u.String()
	default:
		return ""
	}
}

func el(tag string, attrs []html.Attribute, kids []*html.Node) *html.Node {
	n := &html.Node{Type: html.ElementNode, Data: tag, DataAtom: atom.Lookup([]byte(tag)), Attr: attrs}
	for _, k := range kids {
		n.AppendChild(k)
	}
	return n
}

func attrVal(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return true
		}
	}
	return false
}

// writeText 把清理後的節點樹轉成純文字：區塊與 <br> 換行、表格每列一行
// （儲存格以「｜」分隔）、清單項目加 "- "。
func writeText(b *strings.Builder, n *html.Node) {
	switch n.Type {
	case html.TextNode:
		b.WriteString(n.Data)
		return
	case html.ElementNode:
	default:
		return
	}
	switch n.Data {
	case "br":
		b.WriteByte('\n')
		return
	case "img", "iframe":
		return
	case "tr":
		first := true
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode || (c.Data != "td" && c.Data != "th") {
				continue
			}
			if !first {
				b.WriteString(" ｜ ")
			}
			first = false
			for g := c.FirstChild; g != nil; g = g.NextSibling {
				writeText(b, g)
			}
		}
		b.WriteByte('\n')
		return
	case "li":
		b.WriteString("- ")
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			writeText(b, c)
		}
		b.WriteByte('\n')
		return
	case "p", "div", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "figure",
		"figcaption", "summary", "details", "ul", "ol", "table", "caption", "thead",
		"tbody", "tfoot", "hr":
		ensureNewline(b)
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			writeText(b, c)
		}
		b.WriteByte('\n')
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		writeText(b, c)
	}
}

// ensureNewline 在區塊開始前補換行（前一個節點是行內文字時才需要，避免黏在一起）。
func ensureNewline(b *strings.Builder) {
	if b.Len() == 0 {
		return
	}
	if s := b.String(); s[len(s)-1] != '\n' {
		b.WriteByte('\n')
	}
}

// cleanText 正規化純文字：全形空白視為空白、合併連續空白、去空行。
func cleanText(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// NormalizeTitle 把 WordPress 標題轉成純文字：<br> 與標籤換成空白、還原 HTML
// 實體（&#8211;、&amp; 等）並合併空白換行。
func NormalizeTitle(raw string) string {
	s := reHTMLTag.ReplaceAllString(raw, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

// categoryPriority 是主要顯示分類的挑選順序：越前面越優先（現行公告類在前，
// 舊分類在後）。同為一篇文章的多個分類（如 公告＋遊戲新聞）取優先者。
var categoryPriority = []string{
	"新聞稿", "版本更新", "公告",
	"特別公告", "系統公告", "綜合公告", "活動公告", "最新情報", "遊戲新聞",
	"十萬個為神魔", "故事", "公會任務排行榜", "討伐戰排行榜", "公會排行榜",
	"公會排行榜項目", "社群", "競技場", "《改革行動部》公告記錄", "2024 春酒晚宴",
	"神魔與您相伴 12 週年", "活動列表", "Home page picture", "Uncategorized",
}

// DeriveCategory 決定文章的主要顯示分類：標題以「慶祝活動」開頭者歸為
// 「慶祝活動」系列；否則依 categoryPriority 挑第一個符合的官方分類；
// 都不在清單時取字典序第一個；完全沒有分類時回 OtherCategory。
func DeriveCategory(title string, categories []string) string {
	if strings.HasPrefix(strings.TrimSpace(title), CelebrationCategory) {
		return CelebrationCategory
	}
	set := make(map[string]struct{}, len(categories))
	for _, c := range categories {
		if c = strings.TrimSpace(c); c != "" {
			set[c] = struct{}{}
		}
	}
	for _, p := range categoryPriority {
		if _, ok := set[p]; ok {
			return p
		}
	}
	if len(set) > 0 {
		names := make([]string, 0, len(set))
		for n := range set {
			names = append(names, n)
		}
		sort.Strings(names)
		return names[0]
	}
	return OtherCategory
}

// summaryOf 由內文純文字產生摘要：若內文開頭重複標題（官方貼文常見）先略過，
// 取前 summaryMaxRunes 字（超過加刪節號）。
func summaryOf(title, text string) string {
	body := text
	if nt := compactNoSpace(title); nt != "" && strings.HasPrefix(compactNoSpace(body), nt) {
		need := utf8.RuneCountInString(nt)
		count, idx := 0, 0
		for i := 0; i < len(body); {
			r, size := utf8.DecodeRuneInString(body[i:])
			i += size
			if !unicode.IsSpace(r) {
				count++
			}
			if count >= need {
				idx = i
				break
			}
		}
		if idx > len(body) {
			idx = len(body)
		}
		body = strings.TrimSpace(body[idx:])
	}
	body = strings.TrimLeft(body, " 　:：,，.。、-–—|｜")
	rs := []rune(body)
	if len(rs) > summaryMaxRunes {
		return string(rs[:summaryMaxRunes]) + "…"
	}
	return body
}

func compactNoSpace(s string) string {
	var b strings.Builder
	for _, r := range s {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
