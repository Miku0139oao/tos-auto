// Package render 以資料庫內容確定性渲染攻略圖卡（SVG）。
// 同一份資料與版本必定產生相同位元組，便於以雜湊做版本控管。
package render

import (
	"fmt"
	"html"
	"strings"
)

// Stat 是圖卡上的一格數值（例如 HP / ATK / REC）。
type Stat struct {
	Label string
	Value string
}

// Section 是圖卡的一段文字區塊；Lines 會依寬度自動換行。
type Section struct {
	Title    string
	Lines    []string
	MaxLines int  // 0 = 不限；超過時以「…」收尾
	Muted    bool // 以次要色顯示
}

// CardSpec 是渲染一張攻略圖卡所需的全部內容。
type CardSpec struct {
	Kind     string // card | enemy | stage
	ID       string // 例如 #001、ES909
	Name     string
	Subtitle string
	Attr     string // 水/火/木/光/暗/無，決定主色
	Icon     string // 圓形圖示內的短字（屬性字或 ES）
	Portrait string // 選填：角色圖 data URI（有值時以圖取代圓形圖示）
	Stats    []Stat
	Sections []Section
	Chips    []string
	Footer   string
}

const (
	canvasW   = 900
	padding   = 40
	contentW  = canvasW - 2*padding
	lineSize  = 17
	lineH     = 26
	chipSize  = 13
	chipH     = 30
	chipGap   = 8
	fontStack = "'Noto Sans TC','Microsoft JhengHei','PingFang TC','Heiti TC',sans-serif"
)

func attrColor(attr string) string {
	switch strings.TrimSpace(attr) {
	case "水":
		return "#3aa0ff"
	case "火":
		return "#ff5a4d"
	case "木":
		return "#46c46a"
	case "光":
		return "#f5c542"
	case "暗":
		return "#a06bff"
	default:
		return "#8b97a8"
	}
}

// runeEm 估算字元寬度（em）：ASCII 約 0.55、空白 0.33、CJK 全形 1.0。
func runeEm(r rune) float64 {
	switch {
	case r == ' ':
		return 0.33
	case r < 128:
		return 0.55
	default:
		return 1.0
	}
}

func textEm(s string) float64 {
	var w float64
	for _, r := range s {
		w += runeEm(r)
	}
	return w
}

// wrapText 依可用寬度（em 為單位）將文字折行；CJK 可逐字斷，ASCII 以詞為單位。
func wrapText(s string, maxEm float64) []string {
	var out []string
	for _, para := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			if len(out) > 0 {
				out = append(out, "")
			}
			continue
		}
		var cur strings.Builder
		curW := 0.0
		flush := func() {
			line := strings.TrimRight(cur.String(), " ")
			if line != "" {
				out = append(out, line)
			}
			cur.Reset()
			curW = 0
		}
		put := func(tok string, w float64) {
			if curW+w > maxEm && cur.Len() > 0 {
				flush()
			}
			if w > maxEm { // 超長 ASCII 詞：硬切
				for _, r := range tok {
					rw := runeEm(r)
					if curW+rw > maxEm && cur.Len() > 0 {
						flush()
					}
					cur.WriteRune(r)
					curW += rw
				}
				return
			}
			cur.WriteString(tok)
			curW += w
		}
		word := strings.Builder{}
		wordW := 0.0
		flushWord := func() {
			if word.Len() > 0 {
				put(word.String(), wordW)
				word.Reset()
				wordW = 0
			}
		}
		for _, r := range para {
			if r < 128 && r != ' ' {
				word.WriteRune(r)
				wordW += runeEm(r)
				continue
			}
			flushWord()
			if r == ' ' {
				put(" ", runeEm(r))
			} else {
				put(string(r), runeEm(r))
			}
		}
		flushWord()
		flush()
	}
	return out
}

// truncateLines 套用 MaxLines，超過時以省略號收尾。
func truncateLines(lines []string, max int) []string {
	if max <= 0 || len(lines) <= max {
		return lines
	}
	out := append([]string{}, lines[:max]...)
	last := out[len(out)-1]
	if strings.HasSuffix(last, "…") {
		return out
	}
	if len(last) > 0 && !strings.HasSuffix(last, " ") {
		last += "…"
	}
	out[len(out)-1] = last
	return out
}

type chipRow struct {
	items []string
	width float64
}

// layoutChips 將標籤排成列，回傳每列的標籤與寬度（px）。
func layoutChips(chips []string) []chipRow {
	var rows []chipRow
	var cur chipRow
	for _, c := range chips {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		w := textEm(c)*chipSize + 24
		if cur.width > 0 && cur.width+chipGap+w > contentW {
			rows = append(rows, cur)
			cur = chipRow{}
		}
		if cur.width > 0 {
			cur.width += chipGap
		}
		cur.items = append(cur.items, c)
		cur.width += w
	}
	if len(cur.items) > 0 {
		rows = append(rows, cur)
	}
	return rows
}

func esc(s string) string { return html.EscapeString(s) }

// clipID 將圖卡 ID 轉成合法的 SVG id 片段（避免同一頁多張圖的 clipPath 撞名）。
func clipID(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "p"
	}
	return b.String()
}

// fitAttrs 在文字預估寬度超過可用寬度時，回傳壓縮用的 SVG 屬性（textLength）。
func fitAttrs(s string, size, avail float64) string {
	if s == "" || avail <= 0 {
		return ""
	}
	if textEm(s)*size <= avail {
		return ""
	}
	return fmt.Sprintf(` textLength="%.0f" lengthAdjust="spacingAndGlyphs"`, avail)
}

// SVG 將 spec 渲染成完整的 SVG 字串（不含 XML 宣告，可直接內嵌 HTML）。
func SVG(spec CardSpec) string {
	s, _, _ := svg(spec, false)
	return s
}

// SVGSize 回傳 SVG 字串與畫布尺寸（寬、高），供轉檔時指定視窗大小。
func SVGSize(spec CardSpec) (string, int, int) {
	return svg(spec, false)
}

// SVGOpaque 產生 PNG 轉檔用的版本：整張畫布先鋪滿深色底，
// 避免圓角外的區域在瀏覽器截圖時露出白邊。
func SVGOpaque(spec CardSpec) (string, int, int) {
	return svg(spec, true)
}

func svg(spec CardSpec, opaque bool) (string, int, int) {
	accent := attrColor(spec.Attr)

	// 先換行，據此計算總高度。
	type secLayout struct {
		section Section
		lines   []string
	}
	var sections []secLayout
	for _, sec := range spec.Sections {
		var lines []string
		for _, ln := range sec.Lines {
			lines = append(lines, wrapText(ln, float64(contentW)/lineSize)...)
		}
		lines = truncateLines(lines, sec.MaxLines)
		if sec.Title == "" && len(lines) == 0 {
			continue
		}
		sections = append(sections, secLayout{section: sec, lines: lines})
	}
	chipRows := layoutChips(spec.Chips)
	footerLines := wrapText(spec.Footer, float64(contentW)/13)

	y := float64(padding)
	headerH := 96.0
	portrait := strings.TrimSpace(spec.Portrait)
	if portrait != "" {
		headerH = 192
	}
	y += headerH
	statsH := 0.0
	if len(spec.Stats) > 0 {
		statsH = 64 + 26
		y += statsH
	}
	for _, sl := range sections {
		y += 10
		if sl.section.Title != "" {
			y += 24
		}
		y += float64(len(sl.lines)) * lineH
	}
	if len(chipRows) > 0 {
		y += 16
		y += float64(len(chipRows))*chipH + float64(len(chipRows)-1)*chipGap
	}
	if len(footerLines) > 0 {
		y += 24
		y += float64(len(footerLines)) * 18
	}
	height := int(y + padding)

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" role="img" aria-label="%s">`,
		canvasW, height, canvasW, height, esc(spec.Name))
	if opaque {
		fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#0b0f17"/>`, canvasW, height)
	}
	fmt.Fprintf(&b, `<rect width="%d" height="%d" rx="24" fill="#0f1420"/>`, canvasW, height)
	fmt.Fprintf(&b, `<rect width="%d" height="6" rx="3" fill="%s"/>`, canvasW, accent)
	fmt.Fprintf(&b, `<g font-family="%s">`, fontStack)

	// 標頭：角色圖或屬性圓示 + 名稱 + 副標
	nameX := float64(padding) + 84
	if portrait != "" {
		nameX = float64(padding) + 192
	}
	textAvail := float64(canvasW-padding) - nameX
	nameAttrs := fitAttrs(spec.Name, 30, textAvail)
	subAttrs := fitAttrs(spec.Subtitle, 16, textAvail)
	if portrait != "" {
		const ps = 168.0
		px, py := float64(padding), float64(padding)
		cid := "portrait-" + clipID(spec.ID)
		fmt.Fprintf(&b, `<defs><clipPath id="%s"><rect x="%.0f" y="%.0f" width="%.0f" height="%.0f" rx="16"/></clipPath></defs>`,
			cid, px, py, ps, ps)
		fmt.Fprintf(&b, `<image x="%.0f" y="%.0f" width="%.0f" height="%.0f" preserveAspectRatio="xMidYMid slice" clip-path="url(#%s)" href="%s"/>`,
			px, py, ps, ps, cid, esc(portrait))
		fmt.Fprintf(&b, `<rect x="%.0f" y="%.0f" width="%.0f" height="%.0f" rx="16" fill="none" stroke="%s" stroke-opacity="0.45" stroke-width="2"/>`,
			px, py, ps, ps, accent)
		fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" font-size="30" font-weight="700" fill="#eef2f8"%s>%s</text>`,
			nameX, float64(padding)+52, nameAttrs, esc(spec.Name))
		if spec.Subtitle != "" {
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" font-size="16" fill="#9aa4b2"%s>%s</text>`,
				nameX, float64(padding)+84, subAttrs, esc(spec.Subtitle))
		}
	} else {
		cx := float64(padding) + 34
		cy := float64(padding) + 40
		icon := strings.TrimSpace(spec.Icon)
		if icon == "" {
			icon = strings.TrimSpace(spec.Attr)
		}
		if icon == "" {
			icon = "?"
		}
		fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="34" fill="%s" fill-opacity="0.16" stroke="%s" stroke-width="2"/>`, cx, cy, accent, accent)
		fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" text-anchor="middle" font-size="28" font-weight="700" fill="%s">%s</text>`,
			cx, cy+10, accent, esc(icon))
		fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" font-size="30" font-weight="700" fill="#eef2f8"%s>%s</text>`,
			nameX, float64(padding)+30, nameAttrs, esc(spec.Name))
		if spec.Subtitle != "" {
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" font-size="16" fill="#9aa4b2"%s>%s</text>`,
				nameX, float64(padding)+58, subAttrs, esc(spec.Subtitle))
		}
	}

	// 數值格
	if len(spec.Stats) > 0 {
		gap := 14.0
		boxW := (contentW - gap*float64(len(spec.Stats)-1)) / float64(len(spec.Stats))
		y0 := float64(padding) + headerH
		for i, st := range spec.Stats {
			x := float64(padding) + float64(i)*(boxW+gap)
			fmt.Fprintf(&b, `<rect x="%.0f" y="%.0f" width="%.0f" height="64" rx="12" fill="#171d2b"/>`, x, y0, boxW)
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" font-size="12" fill="#8b97a8">%s</text>`,
				x+16, y0+22, esc(st.Label))
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" font-size="22" font-weight="700" fill="#e6ecf5">%s</text>`,
				x+16, y0+50, esc(st.Value))
		}
	}

	// 內文區塊
	y = float64(padding) + headerH + statsH
	for _, sl := range sections {
		y += 10
		if sl.section.Title != "" {
			fmt.Fprintf(&b, `<text x="%d" y="%.0f" font-size="18" font-weight="700" fill="%s">%s</text>`,
				padding, y+18, accent, esc(sl.section.Title))
			y += 24
		}
		fill := "#d7dee9"
		if sl.section.Muted {
			fill = "#9aa4b2"
		}
		for _, ln := range sl.lines {
			if ln != "" {
				fmt.Fprintf(&b, `<text x="%d" y="%.0f" font-size="%d" fill="%s">%s</text>`,
					padding, y+lineSize, lineSize, fill, esc(ln))
			}
			y += lineH
		}
	}

	// 標籤 chips
	if len(chipRows) > 0 {
		y += 16
		for _, row := range chipRows {
			x := float64(padding)
			for _, c := range row.items {
				w := textEm(c)*chipSize + 24
				fmt.Fprintf(&b, `<rect x="%.0f" y="%.0f" width="%.0f" height="%d" rx="15" fill="%s" fill-opacity="0.14" stroke="%s" stroke-opacity="0.4"/>`,
					x, y, w, chipH, accent, accent)
				fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" font-size="%d" fill="#dfe7f2">%s</text>`,
					x+12, y+20, chipSize, esc(c))
				x += w + chipGap
			}
			y += chipH + chipGap
		}
		y -= chipGap
	}

	// 頁尾：資料版本
	if len(footerLines) > 0 {
		y += 24
		for _, ln := range footerLines {
			fmt.Fprintf(&b, `<text x="%d" y="%.0f" font-size="12" fill="#6f7b8c">%s</text>`,
				padding, y+13, esc(ln))
			y += 18
		}
	}

	b.WriteString(`</g></svg>`)
	return b.String(), canvasW, height
}
