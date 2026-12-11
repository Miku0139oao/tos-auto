package render

import (
	"fmt"
	"strings"
)

// Obsidian 色彩盤（對齊 tos-ai.app / DESIGN.md）。
const (
	colBackdrop   = "#09090b" // SVGOpaque 外層畫布底色
	colCanvas     = "#111114" // 主卡片底色
	colCanvasLine = "#27272a" // 主卡片外框
	colCard       = "#18181b" // 區塊卡片底色（Slate Card）
	colWell       = "#121215" // 內凹區塊底色（Recessed Surface）
	colLine       = "#27272a" // 1px 結構框線
	colLineStrong = "#3f3f46" // 強調邊框
	colText       = "#fafafa" // 主標題 / 重點字
	colBody       = "#e4e4e7" // 內文主字色
	colMuted      = "#a1a1aa" // 次要說明字
	colDim        = "#71717a" // 標籤 / 頁尾 / 欄位名
	colPrimary    = "#4f46e5" // 主強調色（Indigo Signal）
	colPrimaryInk = "#a5b4fc" // 深底亮靛文字
	colHardText   = "#6ee7b7" // 硬解（Emerald）
	colHardBg     = "#0d211b"
	colHardLine   = "#1d4d3e"
	colSoftText   = "#fcd34d" // 軟解 / 警示（Amber）
	colSoftBg     = "#231a0b"
	colSoftLine   = "#5c3f14"
	colCritText   = "#fca5a5" // 高威脅敵技 / BOSS（Crimson）
	colCritBg     = "#261215"
	colCritLine   = "#6b232a"
	colShieldText = "#a5b4fc" // 護盾 / 指定條件（Indigo）
	colShieldBg   = "#171830"
	colShieldLine = "#353970"
)

type attrTheme struct {
	Color string // 主色
	Soft  string // 淡底（十六進位）
	Line  string // 徽章邊框
	Ink   string // 深底可讀亮字
}

func attrPalette(attr string) attrTheme {
	switch strings.TrimSpace(attr) {
	case "水":
		return attrTheme{Color: "#38bdf8", Soft: "#0e2230", Line: "#1e4b66", Ink: "#7dd3fc"}
	case "火":
		return attrTheme{Color: "#f87171", Soft: "#291415", Line: "#692427", Ink: "#fca5a5"}
	case "木":
		return attrTheme{Color: "#4ade80", Soft: "#0e2418", Line: "#1f5436", Ink: "#86efac"}
	case "光":
		return attrTheme{Color: "#facc15", Soft: "#26200c", Line: "#5c4b14", Ink: "#fde047"}
	case "暗":
		return attrTheme{Color: "#c084fc", Soft: "#1f152b", Line: "#4e2f70", Ink: "#d8b4fe"}
	default:
		return attrTheme{Color: "#94a3b8", Soft: "#1a1c22", Line: "#383d47", Ink: "#cbd5e1"}
	}
}

func attrColor(attr string) string {
	return attrPalette(attr).Color
}

// toneColors 回傳區塊／徽章的色系（背景、邊框、標籤底、標籤字）。
type toneTheme struct {
	CardBg   string
	CardLine string
	TagBg    string
	TagLine  string
	TagText  string
}

func tonePalette(tone string, attr attrTheme) toneTheme {
	switch tone {
	case "accent":
		return toneTheme{
			CardBg: colCard, CardLine: colLine,
			TagBg: attr.Soft, TagLine: attr.Line, TagText: attr.Ink,
		}
	case "leader":
		return toneTheme{
			CardBg: colCard, CardLine: colLine,
			TagBg: "#241d0d", TagLine: "#594316", TagText: "#fde047",
		}
	case "team":
		return toneTheme{
			CardBg: colCard, CardLine: colLine,
			TagBg: "#1e162b", TagLine: "#472c70", TagText: "#d8b4fe",
		}
	case "refine":
		return toneTheme{
			CardBg: colCard, CardLine: colLine,
			TagBg: "#112230", TagLine: "#234a66", TagText: "#7dd3fc",
		}
	case "hard":
		return toneTheme{
			CardBg: colCard, CardLine: colLine,
			TagBg: "#0d261e", TagLine: "#1d5c46", TagText: colHardText,
		}
	case "soft":
		return toneTheme{
			CardBg: colCard, CardLine: colLine,
			TagBg: "#271f11", TagLine: "#78561e", TagText: colSoftText,
		}
	case "danger":
		return toneTheme{
			CardBg: colCard, CardLine: colLine,
			TagBg: "#291317", TagLine: "#73232c", TagText: colCritText,
		}
	case "muted":
		return toneTheme{
			CardBg: colWell, CardLine: colLine,
			TagBg: "#1c1c21", TagLine: colLineStrong, TagText: colMuted,
		}
	default:
		return toneTheme{
			CardBg: colCard, CardLine: colLine,
			TagBg: "#1f1f25", TagLine: colLineStrong, TagText: colBody,
		}
	}
}

func skillTierPalette(tier string) (bg, line, text string) {
	switch tier {
	case "critical":
		return colCritBg, colCritLine, colCritText
	case "shield":
		return colShieldBg, colShieldLine, colShieldText
	case "hazard":
		return colSoftBg, colSoftLine, colSoftText
	default:
		return "#1c1c21", colLineStrong, colBody
	}
}

// renderMiniAttrIcon 在 (cx, cy) 繪製 12px 幾何屬性圖示。
func renderMiniAttrIcon(cx, cy float64, attr string, color string) string {
	switch strings.TrimSpace(attr) {
	case "水":
		// 水滴
		return fmt.Sprintf(`<path d="M%.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f Z" fill="%s"/>`,
			cx, cy-5, cx+4, cy-0.5, cx+4.2, cy+4.5, cx, cy+4.5, cx-4.2, cy+4.5, cx-4, cy-0.5, cx, cy-5, color)
	case "火":
		// 火焰
		return fmt.Sprintf(`<path d="M%.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f Q%.1f %.1f %.1f %.1f Z" fill="%s"/>`,
			cx+0.5, cy-5.2, cx+4.5, cy-1.2, cx+4.2, cy+4.6, cx, cy+4.6, cx-4.2, cy+4.6, cx-4.4, cy-0.2, cx-1.5, cy-2.6, cx-0.8, cy-1.2, cx+0.5, cy-5.2, color)
	case "木":
		// 葉片
		return fmt.Sprintf(`<path d="M%.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f Z" fill="%s"/>`,
			cx+4.2, cy-4.2, cx+4.2, cy+2.2, cx+1.0, cy+4.6, cx-4.0, cy+4.0, cx-4.0, cy-1.0, cx-1.4, cy-4.2, cx+4.2, cy-4.2, color)
	case "光":
		// 四芒星
		return fmt.Sprintf(`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f Z" fill="%s"/>`,
			cx, cy-5.2, cx+1.5, cy-1.5, cx+5.2, cy, cx+1.5, cy+1.5, cx, cy+5.2, cx-1.5, cy+1.5, cx-5.2, cy, cx-1.5, cy-1.5, color)
	case "暗":
		// 新月
		return fmt.Sprintf(`<path d="M%.1f %.1f A4.6 4.6 0 1 0 %.1f %.1f A3.5 3.5 0 1 1 %.1f %.1f Z" fill="%s"/>`,
			cx+1.5, cy-4.4, cx+1.5, cy+4.4, cx+1.5, cy-4.4, color)
	default:
		// 菱形
		return fmt.Sprintf(`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f Z" fill="%s"/>`,
			cx, cy-4.5, cx+4.5, cy, cx, cy+4.5, cx-4.5, cy, color)
	}
}

// renderHeaderEmblem 在無角色圖時於 (x, y) 繪製 88×88 幾何圖徽。
func renderHeaderEmblem(x, y float64, spec CardSpec, attr attrTheme) string {
	const sz = 88.0
	cx, cy := x+sz/2, y+sz/2-6
	var glyph strings.Builder
	fmt.Fprintf(&glyph, `<rect x="%.0f" y="%.0f" width="%.0f" height="%.0f" rx="16" fill="%s" stroke="%s" stroke-width="1.5"/>`,
		x, y, sz, sz, attr.Soft, attr.Line)

	switch spec.Kind {
	case "enemy":
		// 六角護盾徽章
		fmt.Fprintf(&glyph,
			`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f L%.1f %.1f Z" fill="%s" fill-opacity="0.16" stroke="%s" stroke-width="2" stroke-linejoin="round"/>`,
			cx, cy-19, cx+17, cy-12, cx+17, cy+1,
			cx+17, cy+12, cx+8, cy+19, cx, cy+22,
			cx-8, cy+19, cx-17, cy+12, cx-17, cy+1,
			cx-17, cy-12,
			colSoftText, colSoftText)
		fmt.Fprintf(&glyph,
			`<path d="M%.1f %.1f L%.1f %.1f M%.1f %.1f L%.1f %.1f" stroke="%s" stroke-width="2.2" stroke-linecap="round"/>`,
			cx-6, cy-4, cx+6, cy+8, cx+6, cy-4, cx-6, cy+8, colCritText)
	case "stage":
		// 雙劍與關卡標記
		fmt.Fprintf(&glyph,
			`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f Z" fill="%s" fill-opacity="0.14" stroke="%s" stroke-width="1.8" stroke-linejoin="round"/>`,
			cx, cy-18, cx+16, cy-8, cx+16, cy+16, cx-16, cy+16, cx-16, cy-8,
			attr.Color, attr.Ink)
		fmt.Fprintf(&glyph,
			`<path d="M%.1f %.1f L%.1f %.1f M%.1f %.1f L%.1f %.1f" stroke="%s" stroke-width="2" stroke-linecap="round"/>`,
			cx-7, cy+9, cx+7, cy-5, cx+7, cy+9, cx-7, cy-5, attr.Ink)
	default:
		// 卡片屬性圓環 + 大幾何圖示
		fmt.Fprintf(&glyph, `<circle cx="%.1f" cy="%.1f" r="20" fill="%s" fill-opacity="0.18" stroke="%s" stroke-width="1.5"/>`,
			cx, cy, attr.Color, attr.Line)
		glyph.WriteString(renderScaledAttrIcon(cx, cy, spec.Attr, attr.Ink))
	}

	subTag := strings.TrimSpace(spec.Icon)
	if subTag == "" {
		subTag = strings.TrimSpace(spec.Attr)
	}
	if subTag == "" {
		switch spec.Kind {
		case "enemy":
			subTag = "敵技"
		case "stage":
			subTag = "關卡"
		default:
			subTag = "角色"
		}
	}
	if spec.Kind == "enemy" && strings.HasPrefix(spec.ID, "ES") && len(spec.ID) > 2 {
		subTag = spec.ID
	}
	fmt.Fprintf(&glyph, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="11" font-weight="600" fill="%s">%s</text>`,
		x+sz/2, y+sz-12, monoStack, attr.Ink, esc(subTag))
	return glyph.String()
}

func renderScaledAttrIcon(cx, cy float64, attr, color string) string {
	return fmt.Sprintf(`<g transform="translate(%.1f,%.1f) scale(1.9)">%s</g>`,
		cx, cy, renderMiniAttrIcon(0, 0, attr, color))
}
