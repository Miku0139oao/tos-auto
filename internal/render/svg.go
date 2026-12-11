// Package render 產生確定性、自我包含的圖卡 SVG（角色卡／敵技／關卡），供 CLI / MCP / Web 共用。
package render

import (
	"fmt"
	"strings"
)

// Stat 是頁首下方數值列中的單一指標方塊。
type Stat struct {
	Label string // e.g. "HP"、"體力"
	Value string // e.g. "4,251"
	Sub   string // e.g. "Lv.1 2,140"（選填）
}

// Badge 是頁首標籤列中的單枚結構徽章。
type Badge struct {
	Text string
	Tone string // "" | "attr" | "accent" | "hard" | "soft" | "danger" | "muted"
	Mono bool
}

// BlockItem 是複合卡片區塊（如隊伍技多條、硬解標籤附範例卡）中的單筆項目。
type BlockItem struct {
	Badge   string   // 小標籤（如「無條件」「無視固定連擊盾」）
	Heading string   // 項目小標（選填）
	Meta    string   // 右側補充（如「條件」）
	Lines   []string // 內文行（已依語意分段）
	Sub     string   // 灰色附註行（如範例卡／連動角色）
}

// Block 是結構化的資訊卡片區塊；Span==2 佔滿整列，Span==1 與相鄰區塊並排成雙欄。
type Block struct {
	Tag      string // 左側分類小標籤（主動／隊長／隊伍技／硬解／策略…）
	Title    string // 區塊標題（如技能名稱）
	Meta     string // 右側等寬膠囊（如 "CD 6"、"1 條"）
	Tone     string // "" | "accent" | "leader" | "team" | "refine" | "hard" | "soft" | "danger" | "muted"
	Lines    []string
	Items    []BlockItem
	Span     int // 1 = 半寬（410px）、2 或 0 = 全寬（836px）
	MaxLines int // 0 = 不截斷
}

// EnemySkillTag 是關卡單一波次內的一條敵技，附帶視覺威脅分級。
type EnemySkillTag struct {
	Name string
	Tier string // "critical" | "shield" | "hazard" | "normal"
}

// WaveBlock 描述關卡中的單一波次敵人資料列。
type WaveBlock struct {
	Label     string // "R1"、"R2-1"、"R7-2"
	Group     string // 同層群組鍵（雙血／同場／隨機共用）
	CardID    int    // 敵人對應卡片 ID（用於查找縮圖）
	EnemyName string
	Attr      string // "水" | "火" | "木" | "光" | "暗"
	HP        string
	ATK       string
	DEF       string
	CD        string
	Note      string // 額外備註（雙血／首消等）
	Flags     []string
	IsBoss    bool
	Skills    []EnemySkillTag
}

// ExtraList 是關卡底部並排清單（關卡成就／通關獎勵）。
type ExtraList struct {
	Tag   string
	Title string
	Tone  string
	Items []string
}

// Section 保留給簡易呼叫端使用；內部會自動轉成 Block 排版。
type Section struct {
	Title    string
	Lines    []string
	MaxLines int
	Muted    bool
}

// CardSpec 是渲染器的純資料契約（確定性，不依賴 I/O 或系統時間）。
type CardSpec struct {
	Kind     string // "card" | "enemy" | "stage"
	ID       string // 圖卡編號或短雜湊
	Name     string // 主標題
	Subtitle string // 若未提供 Badges，做為純文字副標
	Attr     string // "水" | "火" | "木" | "光" | "暗" | ""
	Icon     string // 無圖時的幾何徽章文字（1-4 字元）
	Portrait string // 若非空，嵌入為 base64 SVG/data URI 頭像

	Badges        []Badge
	Stats         []Stat
	Alert         string // 重要警語／入場限制條
	Blocks        []Block
	Waves         []WaveBlock
	WavePortraits map[int]string // 波次敵人 CardID -> base64 data URI 縮圖
	Extras        []ExtraList
	Sections      []Section // 舊格式兼容（Blocks 為空時採用）
	Chips         []string
	Footer        string
	Theme         string // "dark"（預設）| "light"
}

// SVG 回傳自我包含的確定性 SVG 字串（透明度外緣圓角卡片）。
func SVG(spec CardSpec) string {
	s, _, _ := SVGSize(spec)
	return s
}

// SVGOpaque 回傳鋪滿 #09090b 不透明底色的 SVG 與尺寸（PNG 光柵化使用）。
func SVGOpaque(spec CardSpec) (string, int, int) {
	return renderSVG(spec, true)
}

// SVGSize 回傳自我包含的確定性 SVG 與畫布寬高（px）。
func SVGSize(spec CardSpec) (string, int, int) {
	return renderSVG(spec, false)
}

func renderSVG(spec CardSpec, opaque bool) (string, int, int) {
	p := resolvePalette(spec.Theme)
	attr := attrPalette(spec.Attr, p.IsLight)
	var body strings.Builder

	y := 26.0
	// 1. 頁首區（88x88 頭像／幾何徽章 + 標題 + 結構徽章列）
	y = renderHeader(&body, spec, attr, p, y)

	// 2. 數值條（三圍或關卡體力／層數／EXP）
	if len(spec.Stats) > 0 {
		y += 18
		y = renderStatBoxes(&body, spec.Stats, attr, p, y)
	}

	// 3. 警語／入場限制條
	if strings.TrimSpace(spec.Alert) != "" {
		y += 14
		y = renderAlertBar(&body, spec.Alert, p, y)
	}

	// 4. 結構化區塊（技能／隊伍技／昇華／敵技效果／硬軟解）
	blocks := spec.Blocks
	if len(blocks) == 0 && len(spec.Sections) > 0 {
		blocks = sectionsToBlocks(spec.Sections)
	}
	if len(blocks) > 0 {
		y += 18
		placed, endY := layoutBlocks(blocks, y)
		for _, pb := range placed {
			renderBlockCard(&body, pb.pb, pb.x, pb.y, attr, p)
		}
		y = endY
	}

	// 5. 關卡波次卡片列表
	if len(spec.Waves) > 0 {
		y += 20
		y = renderWavesSection(&body, spec.Waves, clipID(spec.ID), spec.WavePortraits, attr, p, y)
	}

	// 6. 關卡成就／獎勵雙欄清單
	if len(spec.Extras) > 0 {
		y += 16
		y = renderExtrasGrid(&body, spec.Extras, y, attr, p)
	}

	// 7. 標籤區（技能標籤／敵技分類）
	if len(spec.Chips) > 0 {
		y += 16
		y = renderChipsSection(&body, spec, p, y)
	}

	// 8. 頁尾來源標註
	y += 22
	if strings.TrimSpace(spec.Footer) != "" {
		fmt.Fprintf(&body, `<line x1="%d" y1="%.1f" x2="%d" y2="%.1f" stroke="%s"/>`,
			padding, y-12, canvasW-padding, y-12, p.Line)
		fa := fitAttrs(spec.Footer, 11.5, float64(contentW))
		fmt.Fprintf(&body, `<text x="%d" y="%.1f" font-family="%s" font-size="11.5" fill="%s"%s>%s</text>`,
			padding, y+6, monoStack, p.Dim, fa, esc(spec.Footer))
		y += 18
	}

	totalH := int(y + 12)
	if totalH < 220 {
		totalH = 220
	}

	var out strings.Builder
	fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`,
		canvasW, totalH, canvasW, totalH)
	out.WriteString(`<defs>`)
	fmt.Fprintf(&out, `<clipPath id="portrait-%s"><rect x="%d" y="26" width="88" height="88" rx="16"/></clipPath>`,
		clipID(spec.ID), padding)
	if len(spec.WavePortraits) > 0 {
		out.WriteString(`<clipPath id="wthumb-clip"><rect x="0" y="0" width="66" height="66" rx="10"/></clipPath>`)
		ids := sortedIntKeys(spec.WavePortraits)
		for _, id := range ids {
			if uri := spec.WavePortraits[id]; uri != "" {
				fmt.Fprintf(&out, `<g id="wimg-%s-%d"><image x="0" y="0" width="66" height="66" href="%s" clip-path="url(#wthumb-clip)" preserveAspectRatio="xMidYMid slice"/></g>`,
					clipID(spec.ID), id, esc(uri))
			}
		}
	}
	out.WriteString(`</defs>`)
	fmt.Fprintf(&out, `<style>text{font-family:%s}</style>`, fontStack)

	if opaque {
		fmt.Fprintf(&out, `<rect width="%d" height="%d" fill="%s"/>`, canvasW, totalH, p.Backdrop)
	}
	fmt.Fprintf(&out, `<rect x="1" y="1" width="%d" height="%d" rx="18" fill="%s" stroke="%s" stroke-width="1.5"/>`,
		canvasW-2, totalH-2, p.Canvas, p.CanvasLine)

	out.WriteString(body.String())
	out.WriteString(`</svg>`)
	return out.String(), canvasW, totalH
}

func renderHeader(b *strings.Builder, spec CardSpec, attr attrTheme, p themePalette, y0 float64) float64 {
	const (
		emblemSz = 88.0
		textX    = float64(padding) + emblemSz + 20.0 // 140
		textW    = float64(canvasW-padding) - textX   // 728
	)

	// 左側頭像或幾何圖徽
	if spec.Portrait != "" {
		fmt.Fprintf(b, `<rect x="%d" y="%.0f" width="88" height="88" rx="16" fill="%s" stroke="%s" stroke-width="1.5"/>`,
			padding, y0, p.Well, attr.Line)
		fmt.Fprintf(b, `<image href="%s" x="%d" y="%.0f" width="88" height="88" clip-path="url(#portrait-%s)" preserveAspectRatio="xMidYMid slice"/>`,
			esc(spec.Portrait), padding, y0, clipID(spec.ID))
	} else {
		b.WriteString(renderHeaderEmblem(padding, y0, spec, attr, p))
	}

	// 右上角圖卡種類標記
	kindLabel := kindBadgeText(spec.Kind)
	rightEdge := float64(canvasW - padding)
	if kindLabel != "" {
		kw := textEm(kindLabel)*11 + 18
		kx := rightEdge - kw
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="22" rx="6" fill="%s" stroke="%s"/>`,
			kx, y0+4, kw, p.Well, p.LineStrong)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="11" font-weight="600" fill="%s">%s</text>`,
			kx+kw/2, y0+19, monoStack, p.Muted, esc(kindLabel))
		rightEdge = kx - 12
	}

	// 主標題
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		name = "未命名"
	}
	titleAvail := rightEdge - textX
	ta := fitAttrs(name, 26, titleAvail)
	fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="26" font-weight="700" fill="%s"%s>%s</text>`,
		textX, y0+27, p.Text, ta, esc(name))

	curY := y0 + 40
	if len(spec.Badges) > 0 {
		pills := buildHeaderBadges(spec.Badges, attr, p)
		pl := layoutPills(pills, textW, 6)
		if pl.height > 0 {
			renderPillRows(b, textX, curY, pl, 6, p)
			curY += pl.height
		}
	} else if strings.TrimSpace(spec.Subtitle) != "" {
		for _, ln := range wrapText(spec.Subtitle, textW/14.5) {
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="14.5" fill="%s">%s</text>`,
				textX, curY+14, p.Muted, esc(ln))
			curY += 21
		}
	}

	emblemBottom := y0 + emblemSz
	if curY < emblemBottom {
		return emblemBottom
	}
	return curY
}

func kindBadgeText(kind string) string {
	switch kind {
	case "card":
		return "角色圖卡"
	case "enemy":
		return "敵技圖卡"
	case "stage":
		return "關卡攻略"
	default:
		return ""
	}
}

func buildHeaderBadges(badges []Badge, attr attrTheme, p themePalette) []pillItem {
	out := make([]pillItem, 0, len(badges))
	for _, bg := range badges {
		t := strings.TrimSpace(bg.Text)
		if t == "" {
			continue
		}
		item := pillItem{
			Text:   t,
			Mono:   bg.Mono,
			FontSz: 12,
			Height: 24,
			Radius: 7,
		}
		switch bg.Tone {
		case "attr":
			ap := attrPalette(t, p.IsLight)
			item.Bg = ap.Soft
			item.Line = ap.Line
			item.Color = ap.Ink
			item.Attr = t
		case "accent":
			item.Bg = attr.Soft
			item.Line = attr.Line
			item.Color = attr.Ink
		case "hard":
			item.Bg = p.HardTagBg
			item.Line = p.HardLine
			item.Color = p.HardText
		case "soft":
			item.Bg = p.SoftTagBg
			item.Line = p.SoftLine
			item.Color = p.SoftText
		case "danger":
			item.Bg = p.CritBg
			item.Line = p.CritLine
			item.Color = p.CritText
		default:
			item.Bg = p.Well
			item.Line = p.LineStrong
			item.Color = p.Body
		}
		out = append(out, item)
	}
	return out
}

func renderStatBoxes(b *strings.Builder, stats []Stat, attr attrTheme, p themePalette, y0 float64) float64 {
	n := len(stats)
	if n == 0 {
		return y0
	}
	hasSub := false
	for _, st := range stats {
		if strings.TrimSpace(st.Sub) != "" {
			hasSub = true
			break
		}
	}
	boxH := 56.0
	if hasSub {
		boxH = 72.0
	}
	gap := 14.0
	boxW := (float64(contentW) - gap*float64(n-1)) / float64(n)

	for i, st := range stats {
		bx := float64(padding) + float64(i)*(boxW+gap)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="12" fill="%s" stroke="%s"/>`,
			bx, y0, boxW, boxH, p.Well, p.Line)

		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="11.5" font-weight="600" fill="%s">%s</text>`,
			bx+16, y0+20, monoStack, p.Dim, esc(st.Label))

		valColor := statValueColor(st.Label, attr, p)
		va := fitAttrs(st.Value, 21, boxW-32)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="21" font-weight="700" fill="%s"%s>%s</text>`,
			bx+16, y0+44, monoStack, valColor, va, esc(st.Value))

		if strings.TrimSpace(st.Sub) != "" {
			sa := fitAttrs(st.Sub, 11.5, boxW-32)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="11.5" fill="%s"%s>%s</text>`,
				bx+16, y0+62, monoStack, p.Dim, sa, esc(st.Sub))
		}
	}
	return y0 + boxH
}

func statValueColor(label string, attr attrTheme, p themePalette) string {
	switch strings.TrimSpace(strings.ToUpper(label)) {
	case "HP":
		return p.HardText
	case "ATK":
		return p.CritText
	case "REC":
		return p.RecText
	case "體力", "層數":
		return attr.Ink
	case "EXP":
		return p.SoftText
	default:
		return p.Text
	}
}

func renderAlertBar(b *strings.Builder, alert string, p themePalette, y0 float64) float64 {
	tag := "注意"
	body := strings.TrimSpace(alert)
	if strings.HasPrefix(body, "入場限制：") {
		tag = "入場限制"
		body = strings.TrimSpace(strings.TrimPrefix(body, "入場限制："))
	} else if strings.HasPrefix(body, "限制：") {
		tag = "限制"
		body = strings.TrimSpace(strings.TrimPrefix(body, "限制："))
	}
	tagW := textEm(tag)*11.5 + 32 // 含左側小警告圖示
	textStartX := float64(padding) + 16 + tagW + 12
	availW := float64(canvasW-padding-16) - textStartX
	lines := wrapText(body, availW/14.0)
	if len(lines) == 0 {
		lines = []string{body}
	}
	h := float64(len(lines))*21 + 22
	if h < 44 {
		h = 44
	}
	fmt.Fprintf(b, `<rect x="%d" y="%.1f" width="%d" height="%.1f" rx="10" fill="%s" stroke="%s"/>`,
		padding, y0, contentW, h, p.Card, p.LineStrong)

	// 左側精緻琥珀色標籤膠囊
	pillX := float64(padding) + 14
	pillY := y0 + 10
	fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="24" rx="6" fill="%s" stroke="%s"/>`,
		pillX, pillY, tagW, p.AlertPill, p.AlertLine)
	ix, iy := pillX+14, pillY+12
	fmt.Fprintf(b, `<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f Z" fill="none" stroke="%s" stroke-width="1.5" stroke-linejoin="round"/>`,
		ix, iy-4.8, ix+5.2, iy+4.2, ix-5.2, iy+4.2, p.SoftText)
	fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1.4" stroke-linecap="round"/>`,
		ix, iy-1.8, ix, iy+1.4, p.SoftText)
	fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="11.5" font-weight="600" fill="%s">%s</text>`,
		pillX+24, pillY+16, p.SoftText, esc(tag))

	// 右側高對比內文說明
	for i, ln := range lines {
		fa := fitAttrs(ln, 14.0, availW)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="14" font-weight="500" fill="%s"%s>%s</text>`,
			textStartX, y0+27+float64(i)*21, p.Text, fa, esc(ln))
	}
	return y0 + h
}

func renderWavesSection(b *strings.Builder, waves []WaveBlock, specID string, portraits map[int]string, stageAttr attrTheme, p themePalette, y0 float64) float64 {
	fmt.Fprintf(b, `<text x="%d" y="%.1f" font-size="14" font-weight="700" fill="%s">各層敵人與敵技</text>`,
		padding, y0+15, p.Body)
	rounds := countWaveGroups(waves)
	cntText := fmt.Sprintf("共 %d 層", len(waves))
	if rounds > 0 && rounds != len(waves) {
		cntText = fmt.Sprintf("共 %d 層（%d 筆敵人）", rounds, len(waves))
	}
	fmt.Fprintf(b, `<text x="%d" y="%.1f" text-anchor="end" font-family="%s" font-size="12" fill="%s">%s</text>`,
		canvasW-padding, y0+15, monoStack, p.Dim, esc(cntText))

	y := y0 + 26
	for i, wb := range waves {
		if i > 0 {
			gap := 12.0
			if sameWaveGroup(waves[i-1], wb) {
				gap = 5.0
			}
			y += gap
		}
		pw := prepareWave(wb, p)
		renderWaveCard(b, pw, specID, portraits, padding, y, stageAttr, p)
		y += pw.h
	}
	return y
}

func waveGroupKey(wb WaveBlock, idx int) string {
	if strings.TrimSpace(wb.Group) != "" {
		return strings.TrimSpace(wb.Group)
	}
	lbl := strings.TrimSpace(wb.Label)
	if lbl != "" {
		return lbl
	}
	return fmt.Sprintf("#%d", idx)
}

func countWaveGroups(waves []WaveBlock) int {
	seen := make(map[string]bool, len(waves))
	for i, wb := range waves {
		seen[waveGroupKey(wb, i)] = true
	}
	return len(seen)
}

func sameWaveGroup(a, b WaveBlock) bool {
	return a.Group != "" && a.Group == b.Group
}

func sortedIntKeys(m map[int]string) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

func renderChipsSection(b *strings.Builder, spec CardSpec, p themePalette, y0 float64) float64 {
	label := "標籤"
	if spec.Kind == "card" {
		label = "功能與技能標籤"
	} else if spec.Kind == "enemy" {
		label = "敵技關鍵詞"
	}

	pills := make([]pillItem, 0, len(spec.Chips))
	for _, ch := range spec.Chips {
		ch = strings.TrimSpace(ch)
		if ch == "" {
			continue
		}
		pills = append(pills, pillItem{
			Text: ch, Bg: p.Card, Line: p.LineStrong, Color: p.Muted,
			FontSz: chipSize, Height: chipH, Radius: 8,
		})
	}
	pl := layoutPills(pills, float64(contentW)-40, chipGap)
	if pl.height == 0 {
		return y0
	}

	h := 36 + pl.height + 16
	fmt.Fprintf(b, `<rect x="%d" y="%.1f" width="%d" height="%.1f" rx="14" fill="%s" stroke="%s"/>`,
		padding, y0, contentW, h, p.Well, p.Line)
	fmt.Fprintf(b, `<text x="%d" y="%.1f" font-size="12" font-weight="600" fill="%s">%s</text>`,
		padding+20, y0+22, p.Dim, esc(label))
	renderPillRows(b, float64(padding)+20, y0+34, pl, chipGap, p)
	return y0 + h
}

func sectionsToBlocks(secs []Section) []Block {
	out := make([]Block, 0, len(secs))
	for _, sc := range secs {
		blk := Block{
			Title:    sc.Title,
			Lines:    sc.Lines,
			MaxLines: sc.MaxLines,
			Span:     2,
		}
		switch {
		case sc.Muted:
			blk.Tone = "muted"
		case strings.Contains(sc.Title, "硬解"):
			blk.Tag = "硬解"
			blk.Tone = "hard"
			blk.Span = 1
		case strings.Contains(sc.Title, "軟解"):
			blk.Tag = "策略"
			blk.Tone = "soft"
			blk.Span = 1
		case strings.Contains(sc.Title, "隊長"):
			blk.Tag = "隊長技"
			blk.Tone = "leader"
		case strings.Contains(sc.Title, "主動"):
			blk.Tag = "主動技"
			blk.Tone = "accent"
		case strings.Contains(sc.Title, "昇華"):
			blk.Tag = "昇華"
			blk.Tone = "refine"
		}
		out = append(out, blk)
	}
	return out
}
