// Package render 產生確定性、自我包含的圖卡 SVG（角色卡／敵技／關卡），供 CLI / MCP / Web 共用。
package render

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// TemplateVersion 每次圖卡模板視覺改版時遞增，確保 manifest hash 自動作廢舊快取。
const TemplateVersion = "render-v4"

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
	Span     int // 1 = 半寬、2 或 0 = 全寬
	MaxLines int // 0 = 不截斷
}

// EnemySkillTag 是關卡單一波次內的一條敵技，附帶視覺威脅分級與官方圖示。
type EnemySkillTag struct {
	Name  string
	Tier  string   // "critical" | "shield" | "hazard" | "normal"
	Icons []string // 官方敵技圖示檔名（最多顯示 2 個）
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
	WavePortraits map[int]string    // 波次敵人 CardID -> base64 data URI 縮圖
	SkillIcons    map[string]string // 敵技圖示檔名 -> base64 data URI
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

// SVGOpaque 回傳鋪滿背景色的 SVG 與尺寸（PNG 光柵化使用）。
func SVGOpaque(spec CardSpec) (string, int, int) {
	return renderSVG(spec, true)
}

// SVGSize 回傳自我包含的確定性 SVG 與畫布寬高（px）。
func SVGSize(spec CardSpec) (string, int, int) {
	return renderSVG(spec, false)
}

func renderSVG(spec CardSpec, opaque bool) (string, int, int) {
	lay := resolveCanvasLayout(spec)
	p := resolvePalette(spec.Theme)
	attr := attrPalette(spec.Attr, p.IsLight)
	cid := clipID(spec.ID)
	var body strings.Builder

	y := 30.0
	// 1. Hero 頁首區（92x92 頭像／幾何徽章 + 標題 + 結構徽章列）
	y = renderHeader(&body, spec, attr, p, lay, y)

	// 2. 指標數值條（含卡片階段比率條）
	if len(spec.Stats) > 0 {
		y += 18
		y = renderStatBoxes(&body, spec.Stats, attr, p, lay, y)
	}

	// 3. 警語／入場限制條
	if strings.TrimSpace(spec.Alert) != "" {
		y += 14
		y = renderAlertBar(&body, spec.Alert, p, lay, y)
	}

	// 4. 結構化區塊（技能／隊伍技／昇華／敵技效果／硬軟解）
	blocks := spec.Blocks
	if len(blocks) == 0 && len(spec.Sections) > 0 {
		blocks = sectionsToBlocks(spec.Sections)
	}
	if len(blocks) > 0 {
		y += 18
		placed, endY := layoutBlocks(blocks, y, lay)
		for _, pb := range placed {
			renderBlockCard(&body, pb.pb, pb.x, pb.y, attr, p)
		}
		y = endY
	}

	// 5. 關卡波次卡片列表（長關卡自動採雙欄並保持同層群組不斷開）
	var iconIDs map[string]string
	var usedIcons []string
	if len(spec.Waves) > 0 {
		iconIDs, usedIcons = collectUsedSkillIcons(spec.Waves, spec.SkillIcons, cid, lay.waveCardW())
		y += 22
		y = renderWavesSection(&body, spec.Waves, cid, spec.WavePortraits, iconIDs, lay, attr, p, y)
	}

	// 6. 關卡成就／獎勵雙欄清單
	if len(spec.Extras) > 0 {
		y += 16
		y = renderExtrasGrid(&body, spec.Extras, y, lay, attr, p)
	}

	// 7. 標籤區（技能標籤／敵技分類）
	if len(spec.Chips) > 0 {
		y += 16
		y = renderChipsSection(&body, spec, attr, p, lay, y)
	}

	// 8. 頁尾來源標註與品牌標識
	y += 22
	if strings.TrimSpace(spec.Footer) != "" || spec.Kind != "" {
		fmt.Fprintf(&body, `<line x1="%d" y1="%.1f" x2="%d" y2="%.1f" stroke="%s"/>`,
			lay.padding, y-12, lay.canvasW-lay.padding, y-12, p.Line)
		if strings.TrimSpace(spec.Footer) != "" {
			availFooter := float64(lay.contentW) - 100
			fa := fitAttrs(spec.Footer, 11.5, availFooter)
			fmt.Fprintf(&body, `<text x="%d" y="%.1f" font-family="%s" font-size="11.5" fill="%s"%s>%s</text>`,
				lay.padding, y+7, monoStack, p.Dim, fa, esc(spec.Footer))
		}
		fmt.Fprintf(&body, `<text x="%d" y="%.1f" text-anchor="end" font-family="%s" font-size="11.5" font-weight="600" fill="%s">tos-ai.app</text>`,
			lay.canvasW-lay.padding, y+7, monoStack, p.Dim)
		y += 18
	}

	totalH := int(y + 14)
	if totalH < 240 {
		totalH = 240
	}

	var out strings.Builder
	fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`,
		lay.canvasW, totalH, lay.canvasW, totalH)

	// SVG 1.1 相容漸層與裁切（完全相容 rsvg-convert / librsvg）
	out.WriteString(`<defs>`)
	fmt.Fprintf(&out, `<clipPath id="card-clip-%s"><rect x="1" y="1" width="%d" height="%d" rx="18"/></clipPath>`,
		cid, lay.canvasW-2, totalH-2)
	fmt.Fprintf(&out, `<clipPath id="portrait-%s"><rect x="%d" y="30" width="92" height="92" rx="18"/></clipPath>`,
		cid, lay.padding)
	hdrWashOpacity := "0.16"
	bossWashOpacity := "0.16"
	if p.IsLight {
		hdrWashOpacity = "0.10"
		bossWashOpacity = "0.09"
	}
	fmt.Fprintf(&out, `<linearGradient id="hdr-wash-%s" x1="0" y1="0" x2="1" y2="1"><stop offset="0%%" stop-color="%s" stop-opacity="%s"/><stop offset="55%%" stop-color="%s" stop-opacity="0.04"/><stop offset="100%%" stop-color="%s" stop-opacity="0"/></linearGradient>`,
		cid, attr.Color, hdrWashOpacity, attr.Color, attr.Color)
	fmt.Fprintf(&out, `<linearGradient id="boss-wash-%s" x1="0" y1="0" x2="1" y2="0"><stop offset="0%%" stop-color="%s" stop-opacity="%s"/><stop offset="60%%" stop-color="%s" stop-opacity="0"/></linearGradient>`,
		cid, p.CritText, bossWashOpacity, p.CritText)
	if len(spec.WavePortraits) > 0 {
		out.WriteString(`<clipPath id="wthumb-clip"><rect x="0" y="0" width="68" height="68" rx="12"/></clipPath>`)
		ids := sortedIntKeys(spec.WavePortraits)
		for _, id := range ids {
			if uri := spec.WavePortraits[id]; uri != "" {
				fmt.Fprintf(&out, `<g id="wimg-%s-%d"><image x="0" y="0" width="68" height="68" href="%s" clip-path="url(#wthumb-clip)" preserveAspectRatio="xMidYMid slice"/></g>`,
					cid, id, esc(uri))
			}
		}
	}
	for _, fn := range usedIcons {
		id := iconIDs[fn]
		uri := spec.SkillIcons[fn]
		if id != "" && uri != "" {
			fmt.Fprintf(&out, `<g id="%s"><image x="0" y="0" width="16" height="16" href="%s" preserveAspectRatio="xMidYMid meet"/></g>`,
				id, esc(uri))
		}
	}
	out.WriteString(`</defs>`)
	fmt.Fprintf(&out, `<style>text{font-family:%s}</style>`, fontStack)

	if opaque {
		fmt.Fprintf(&out, `<rect width="%d" height="%d" fill="%s"/>`, lay.canvasW, totalH, p.Backdrop)
	}
	fmt.Fprintf(&out, `<rect x="1" y="1" width="%d" height="%d" rx="18" fill="%s"/>`,
		lay.canvasW-2, totalH-2, p.Canvas)

	// 裁切至主畫布圓角內的頂部屬性光暈帶與強調色邊條
	fmt.Fprintf(&out, `<g clip-path="url(#card-clip-%s)">`, cid)
	fmt.Fprintf(&out, `<rect x="0" y="0" width="%d" height="176" fill="url(#hdr-wash-%s)"/>`, lay.canvasW, cid)
	fmt.Fprintf(&out, `<rect x="0" y="0" width="%d" height="4" fill="%s"/>`, lay.canvasW, attr.Color)
	fmt.Fprintf(&out, `<line x1="0" y1="150" x2="%d" y2="150" stroke="%s" stroke-opacity="0.45"/>`, lay.canvasW, p.Line)
	out.WriteString(`</g>`)

	fmt.Fprintf(&out, `<rect x="1" y="1" width="%d" height="%d" rx="18" fill="none" stroke="%s" stroke-width="1.5"/>`,
		lay.canvasW-2, totalH-2, p.CanvasLine)

	out.WriteString(body.String())
	out.WriteString(`</svg>`)
	return out.String(), lay.canvasW, totalH
}

func renderHeader(b *strings.Builder, spec CardSpec, attr attrTheme, p themePalette, lay canvasLayout, y0 float64) float64 {
	const emblemSz = 92.0
	textX := float64(lay.padding) + emblemSz + 20.0
	textW := float64(lay.canvasW-lay.padding) - textX

	// 左側頭像展示框或雙框幾何圖徽
	if spec.Portrait != "" {
		fmt.Fprintf(b, `<rect x="%d" y="%.0f" width="%.0f" height="%.0f" rx="18" fill="%s" stroke="%s" stroke-width="2"/>`,
			lay.padding, y0, emblemSz, emblemSz, p.Well, attr.Color)
		fmt.Fprintf(b, `<image href="%s" x="%d" y="%.0f" width="%.0f" height="%.0f" clip-path="url(#portrait-%s)" preserveAspectRatio="xMidYMid slice"/>`,
			esc(spec.Portrait), lay.padding, y0, emblemSz, emblemSz, clipID(spec.ID))
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="16" fill="none" stroke="%s" stroke-opacity="0.55" stroke-width="1"/>`,
			float64(lay.padding)+2, y0+2, emblemSz-4, emblemSz-4, attr.Line)
	} else {
		b.WriteString(renderHeaderEmblem(float64(lay.padding), y0, spec, attr, p))
	}

	// 右上角圖卡種類膠囊（含純向量圖示）
	kindLabel := kindBadgeText(spec.Kind)
	rightEdge := float64(lay.canvasW - lay.padding)
	if kindLabel != "" {
		kw := textEm(kindLabel)*11.5 + 34
		kx := rightEdge - kw
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="26" rx="8" fill="%s" stroke="%s"/>`,
			kx, y0+2, kw, attr.Soft, attr.Line)
		b.WriteString(renderMiniAttrIcon(kx+14, y0+15, spec.Attr, attr.Ink))
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="11.5" font-weight="700" fill="%s">%s</text>`,
			kx+25, y0+19, monoStack, attr.Ink, esc(kindLabel))
		rightEdge = kx - 14
	}

	// 主標題
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		name = "未命名"
	}
	titleAvail := rightEdge - textX
	ta := fitAttrs(name, 27, titleAvail)
	fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="27" font-weight="700" fill="%s"%s>%s</text>`,
		textX, y0+28, p.Text, ta, esc(name))

	curY := y0 + 44
	if len(spec.Badges) > 0 {
		pills := buildHeaderBadges(spec.Badges, attr, p)
		pl := layoutPills(pills, textW, 7)
		if pl.height > 0 {
			renderPillRows(b, textX, curY, pl, 7, p)
			curY += pl.height
		}
	} else if strings.TrimSpace(spec.Subtitle) != "" {
		for _, ln := range wrapText(spec.Subtitle, textW/14.5) {
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="14.5" fill="%s">%s</text>`,
				textX, curY+14, p.Muted, esc(ln))
			curY += 21
		}
	}

	emblemBottom := y0 + emblemSz + 4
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
			Height: 25,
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

func renderStatBoxes(b *strings.Builder, stats []Stat, attr attrTheme, p themePalette, lay canvasLayout, y0 float64) float64 {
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
	boxH := 62.0
	if hasSub {
		boxH = 78.0
	}
	gap := 14.0
	boxW := (float64(lay.contentW) - gap*float64(n-1)) / float64(n)

	for i, st := range stats {
		bx := float64(lay.padding) + float64(i)*(boxW+gap)
		valColor := statValueColor(st.Label, attr, p)

		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="12" fill="%s" stroke="%s"/>`,
			bx, y0, boxW, boxH, p.Well, p.Line)
		// 頂部 3px 語意色條（水平內縮貼齊圓角內緣）
		fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="3" stroke-linecap="round"/>`,
			bx+14, y0+1.5, bx+boxW-14, y0+1.5, valColor)

		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="11.5" font-weight="600" fill="%s">%s</text>`,
			bx+16, y0+22, monoStack, p.Dim, esc(st.Label))

		va := fitAttrs(st.Value, 22, boxW-32)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="22" font-weight="700" fill="%s"%s>%s</text>`,
			bx+16, y0+47, monoStack, valColor, va, esc(st.Value))

		if strings.TrimSpace(st.Sub) != "" {
			sa := fitAttrs(st.Sub, 11.5, boxW-32)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="11.5" fill="%s"%s>%s</text>`,
				bx+16, y0+66, monoStack, p.Dim, sa, esc(st.Sub))
		}

		// 若為角色 Lv.1 -> 滿等 數值，加上精巧比例軌道條
		if pct, ok := parseStatGrowthRatio(st.Sub, st.Value); ok {
			barX := bx + 16
			barY := y0 + boxH - 6.5
			barW := boxW - 32
			fillW := barW * pct
			if fillW < 6 {
				fillW = 6
			}
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="3" rx="1.5" fill="%s"/>`,
				barX, barY, barW, p.Line)
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="3" rx="1.5" fill="%s" fill-opacity="0.85"/>`,
				barX, barY, fillW, valColor)
		}
	}
	return y0 + boxH
}

func parseStatGrowthRatio(sub, val string) (float64, bool) {
	if !strings.HasPrefix(strings.TrimSpace(sub), "Lv.1 ") {
		return 0, false
	}
	cleanNum := func(s string) (float64, bool) {
		s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
		v, err := strconv.ParseFloat(s, 64)
		return v, err == nil && v > 0
	}
	base, ok1 := cleanNum(strings.TrimPrefix(strings.TrimSpace(sub), "Lv.1 "))
	maxV, ok2 := cleanNum(val)
	if !ok1 || !ok2 || maxV <= 0 {
		return 0, false
	}
	r := base / maxV
	if r < 0.15 {
		r = 0.15
	}
	if r > 1.0 {
		r = 1.0
	}
	return r, true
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

func renderAlertBar(b *strings.Builder, alert string, p themePalette, lay canvasLayout, y0 float64) float64 {
	tag := "注意"
	body := strings.TrimSpace(alert)
	if strings.HasPrefix(body, "入場限制：") {
		tag = "入場限制"
		body = strings.TrimSpace(strings.TrimPrefix(body, "入場限制："))
	} else if strings.HasPrefix(body, "限制：") {
		tag = "限制"
		body = strings.TrimSpace(strings.TrimPrefix(body, "限制："))
	}
	tagW := textEm(tag)*11.5 + 32 // 含左側警告圖示
	textStartX := float64(lay.padding) + 20 + tagW + 12
	availW := float64(lay.canvasW-lay.padding-16) - textStartX
	lines := wrapText(body, availW/14.0)
	if len(lines) == 0 {
		lines = []string{body}
	}
	h := float64(len(lines))*21 + 24
	if h < 46 {
		h = 46
	}
	fmt.Fprintf(b, `<rect x="%d" y="%.1f" width="%d" height="%.1f" rx="12" fill="%s" stroke="%s"/>`,
		lay.padding, y0, lay.contentW, h, p.Card, p.AlertLine)
	// 左側琥珀色強調條
	fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="3.5" stroke-linecap="round"/>`,
		float64(lay.padding)+4, y0+9, float64(lay.padding)+4, y0+h-9, p.SoftText)

	pillX := float64(lay.padding) + 16
	pillY := y0 + 11
	fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="24" rx="6" fill="%s" stroke="%s"/>`,
		pillX, pillY, tagW, p.AlertPill, p.AlertLine)
	ix, iy := pillX+14, pillY+12
	b.WriteString(renderThreatIcon("critical", ix, iy, p.SoftText))
	fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="11.5" font-weight="700" fill="%s">%s</text>`,
		pillX+24, pillY+16, p.SoftText, esc(tag))

	for i, ln := range lines {
		fa := fitAttrs(ln, 14.0, availW)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="14" font-weight="500" fill="%s"%s>%s</text>`,
			textStartX, y0+28+float64(i)*21, p.Text, fa, esc(ln))
	}
	return y0 + h
}

func renderWavesSection(b *strings.Builder, waves []WaveBlock, specID string, portraits map[int]string, iconIDs map[string]string, lay canvasLayout, stageAttr attrTheme, p themePalette, y0 float64) float64 {
	// 小節標題列與波數統計膠囊
	fmt.Fprintf(b, `<rect x="%d" y="%.1f" width="4" height="16" rx="2" fill="%s"/>`,
		lay.padding, y0+2, stageAttr.Color)
	fmt.Fprintf(b, `<text x="%d" y="%.1f" font-size="15" font-weight="700" fill="%s">各層敵人與敵技</text>`,
		lay.padding+12, y0+15, p.Text)
	rounds := countWaveGroups(waves)
	cntText := fmt.Sprintf("共 %d 層", len(waves))
	if rounds > 0 && rounds != len(waves) {
		cntText = fmt.Sprintf("共 %d 層（%d 筆敵人）", rounds, len(waves))
	}
	cntW := textEm(cntText)*11.5 + 20
	fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="22" rx="6" fill="%s" stroke="%s"/>`,
		float64(lay.canvasW-lay.padding)-cntW, y0-1, cntW, p.Well, p.Line)
	fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="11.5" font-weight="600" fill="%s">%s</text>`,
		float64(lay.canvasW-lay.padding)-cntW/2, y0+14, monoStack, p.Muted, esc(cntText))

	y := y0 + 30
	cardW := lay.waveCardW()
	prepared := make([]preparedWave, len(waves))
	for i, wb := range waves {
		prepared[i] = prepareWave(wb, cardW, p, iconIDs)
	}

	if !lay.twoColWave {
		return renderWaveColumn(b, waves, prepared, float64(lay.padding), y, cardW, specID, portraits, stageAttr, p)
	}

	split := findBalancedWaveSplit(waves, prepared)
	y1 := renderWaveColumn(b, waves[:split], prepared[:split], float64(lay.padding), y, cardW, specID, portraits, stageAttr, p)
	col2X := float64(lay.padding) + lay.waveColW + lay.waveColGap
	y2 := renderWaveColumn(b, waves[split:], prepared[split:], col2X, y, cardW, specID, portraits, stageAttr, p)
	if y2 > y1 {
		return y2
	}
	return y1
}

func renderWaveColumn(b *strings.Builder, waves []WaveBlock, prepared []preparedWave, colX, yStart, cardW float64, specID string, portraits map[int]string, stageAttr attrTheme, p themePalette) float64 {
	y := yStart
	tops := make([]float64, len(waves))
	for i := range waves {
		if i > 0 {
			gap := 12.0
			if sameWaveGroup(waves[i-1], waves[i]) {
				gap = 6.0
			}
			y += gap
		}
		tops[i] = y
		y += prepared[i].h
	}

	// 同層群組（雙血／同場／隨機）左側連接軌道
	for i := 0; i < len(waves); {
		j := i + 1
		for j < len(waves) && sameWaveGroup(waves[j-1], waves[j]) {
			j++
		}
		if j-i > 1 {
			gx := colX - 11
			y1 := tops[i] + prepared[i].h/2
			y2 := tops[j-1] + prepared[j-1].h/2
			fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="2" stroke-opacity="0.65"/>`,
				gx, y1, gx, y2, stageAttr.Color)
			for k := i; k < j; k++ {
				cy := tops[k] + prepared[k].h/2
				fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1.8" stroke-opacity="0.65"/>`,
					gx, cy, colX, cy, stageAttr.Color)
				fmt.Fprintf(b, `<circle cx="%.1f" cy="%.1f" r="3.5" fill="%s" stroke="%s" stroke-width="1.5"/>`,
					gx, cy, p.Canvas, stageAttr.Color)
			}
		}
		i = j
	}

	for i := range waves {
		renderWaveCard(b, prepared[i], specID, portraits, colX, tops[i], cardW, stageAttr, p)
	}
	return y
}

func waveRangeHeight(waves []WaveBlock, prepared []preparedWave, lo, hi int) float64 {
	h := 0.0
	for i := lo; i < hi; i++ {
		if i > lo {
			if sameWaveGroup(waves[i-1], waves[i]) {
				h += 6.0
			} else {
				h += 12.0
			}
		}
		h += prepared[i].h
	}
	return h
}

// isProtectedMultiPhaseCut 回傳切分點 k 是否會把雙血／三血小群組（<=3 張）拆到兩欄。
func isProtectedMultiPhaseCut(waves []WaveBlock, k int) bool {
	if k <= 0 || k >= len(waves) || !sameWaveGroup(waves[k-1], waves[k]) {
		return false
	}
	lo := k - 1
	for lo > 0 && sameWaveGroup(waves[lo-1], waves[lo]) {
		lo--
	}
	hi := k
	for hi < len(waves)-1 && sameWaveGroup(waves[hi], waves[hi+1]) {
		hi++
	}
	if hi-lo+1 > 3 {
		return false
	}
	for i := lo; i <= hi; i++ {
		for _, fl := range waves[i].Flags {
			if strings.Contains(fl, "雙血") || strings.Contains(fl, "三血") {
				return true
			}
		}
	}
	return false
}

// findBalancedWaveSplit 優先在群組邊界尋找平衡切分點；若群組邊界造成嚴重失衡（或全關僅單一群組），
// 才允許切分大型同場／隨機群組，並盡量保留雙血／三血多階段群組不拆欄。
func findBalancedWaveSplit(waves []WaveBlock, prepared []preparedWave) int {
	const boundaryMaxImbalance = 1.55

	bestBoundK := -1
	bestBoundMax := math.MaxFloat64
	bestBoundMin := 0.0
	bestBoundDiff := math.MaxFloat64

	for k := 1; k < len(waves); k++ {
		if sameWaveGroup(waves[k-1], waves[k]) {
			continue
		}
		h1 := waveRangeHeight(waves, prepared, 0, k)
		h2 := waveRangeHeight(waves, prepared, k, len(waves))
		m := math.Max(h1, h2)
		mn := math.Min(h1, h2)
		d := math.Abs(h1 - h2)
		if bestBoundK < 0 || m < bestBoundMax-0.5 || (math.Abs(m-bestBoundMax) <= 0.5 && d < bestBoundDiff) {
			bestBoundK = k
			bestBoundMax = m
			bestBoundMin = mn
			bestBoundDiff = d
		}
	}

	if bestBoundK > 0 && bestBoundMin > 0 && bestBoundMax/bestBoundMin <= boundaryMaxImbalance {
		return bestBoundK
	}

	pickBest := func(allowProtected bool) (int, bool) {
		bestK := -1
		bestMax := math.MaxFloat64
		bestBoundary := false
		bestDiff := math.MaxFloat64
		for k := 1; k < len(waves); k++ {
			if !allowProtected && isProtectedMultiPhaseCut(waves, k) {
				continue
			}
			isBoundary := !sameWaveGroup(waves[k-1], waves[k])
			h1 := waveRangeHeight(waves, prepared, 0, k)
			h2 := waveRangeHeight(waves, prepared, k, len(waves))
			m := math.Max(h1, h2)
			d := math.Abs(h1 - h2)
			better := bestK < 0 ||
				m < bestMax-0.5 ||
				(math.Abs(m-bestMax) <= 0.5 && isBoundary && !bestBoundary) ||
				(math.Abs(m-bestMax) <= 0.5 && isBoundary == bestBoundary && d < bestDiff-0.5)
			if better {
				bestK = k
				bestMax = m
				bestBoundary = isBoundary
				bestDiff = d
			}
		}
		return bestK, bestK > 0
	}

	if k, ok := pickBest(false); ok {
		return k
	}
	if k, ok := pickBest(true); ok {
		return k
	}
	return len(waves) / 2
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

// collectUsedSkillIcons 收集波次實際用到的敵技圖示，依檔名排序分配含圖卡 cid 的
// 確定性 <defs> id（esic-<cid>-N），避免同一頁內嵌多張圖卡時撞名。
func collectUsedSkillIcons(waves []WaveBlock, skillIcons map[string]string, specCID string, cardW float64) (map[string]string, []string) {
	if len(skillIcons) == 0 {
		return nil, nil
	}
	pillMaxW := skillPillMaxW(cardW)
	usedSet := map[string]bool{}
	for _, wb := range waves {
		for _, sk := range wb.Skills {
			name := strings.TrimSpace(sk.Name)
			if name == "" {
				continue
			}
			var matched []string
			for _, fn := range sk.Icons {
				if skillIcons[fn] == "" {
					continue
				}
				matched = append(matched, fn)
				if len(matched) == 2 {
					break
				}
			}
			if len(matched) == 0 {
				continue
			}
			if textEm(name)*12.5+skillPillExtra(len(matched)) > pillMaxW {
				continue
			}
			for _, fn := range matched {
				usedSet[fn] = true
			}
		}
	}
	if len(usedSet) == 0 {
		return nil, nil
	}
	ordered := make([]string, 0, len(usedSet))
	for fn := range usedSet {
		ordered = append(ordered, fn)
	}
	sort.Strings(ordered)
	idMap := make(map[string]string, len(ordered))
	for i, fn := range ordered {
		idMap[fn] = fmt.Sprintf("esic-%s-%d", specCID, i+1)
	}
	return idMap, ordered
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

func renderChipsSection(b *strings.Builder, spec CardSpec, attr attrTheme, p themePalette, lay canvasLayout, y0 float64) float64 {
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
			Text: ch, Bg: p.Inset, Line: p.LineStrong, Color: p.Body,
			FontSz: chipSize, Height: chipH, Radius: 8,
		})
	}
	pl := layoutPills(pills, float64(lay.contentW)-40, chipGap)
	if pl.height == 0 {
		return y0
	}

	h := 38 + pl.height + 16
	fmt.Fprintf(b, `<rect x="%d" y="%.1f" width="%d" height="%.1f" rx="14" fill="%s" stroke="%s"/>`,
		lay.padding, y0, lay.contentW, h, p.Well, p.Line)
	fmt.Fprintf(b, `<rect x="%d" y="%.1f" width="3.5" height="14" rx="1.75" fill="%s"/>`,
		lay.padding+16, y0+12, attr.Color)
	fmt.Fprintf(b, `<text x="%d" y="%.1f" font-size="12" font-weight="700" fill="%s">%s</text>`,
		lay.padding+26, y0+23, p.Muted, esc(label))
	renderPillRows(b, float64(lay.padding)+20, y0+36, pl, chipGap, p)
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
		if sc.Muted {
			blk.Tone = "muted"
		} else {
			blk.Tone = "accent"
		}
		out = append(out, blk)
	}
	return out
}
