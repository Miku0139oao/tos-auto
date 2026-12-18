package render

import (
	"fmt"
	"strings"
)

// themePalette 保存一組完整的視覺配色（支援 dark / light 兩種主題）。
type themePalette struct {
	IsLight    bool
	Backdrop   string
	Canvas     string
	CanvasLine string
	Card       string
	CardHead   string
	Well       string
	Inset      string
	BossBg     string
	Line       string
	LineStrong string
	Text       string
	Body       string
	Muted      string
	Dim        string
	Primary    string
	PrimaryInk string
	HardText   string
	HardTagBg  string
	HardLine   string
	SoftText   string
	SoftTagBg  string
	SoftLine   string
	CritText   string
	CritBg     string
	CritLine   string
	ShieldText string
	ShieldBg   string
	ShieldLine string
	RecText    string
	AlertPill  string
	AlertLine  string
}

var darkPalette = themePalette{
	IsLight:    false,
	Backdrop:   "#09090b",
	Canvas:     "#111218",
	CanvasLine: "#2a2d3a",
	Card:       "#171822",
	CardHead:   "#1d1f2b",
	Well:       "#12131b",
	Inset:      "#191b25",
	BossBg:     "#1e131a",
	Line:       "#272a36",
	LineStrong: "#3d4152",
	Text:       "#fafafa",
	Body:       "#e4e4e7",
	Muted:      "#a1a1aa",
	Dim:        "#7e8394",
	Primary:    "#6366f1",
	PrimaryInk: "#a5b4fc",
	HardText:   "#6ee7b7",
	HardTagBg:  "#0d2920",
	HardLine:   "#1f634c",
	SoftText:   "#fcd34d",
	SoftTagBg:  "#29200f",
	SoftLine:   "#7c591e",
	CritText:   "#fca5a5",
	CritBg:     "#2c1419",
	CritLine:   "#7f2633",
	ShieldText: "#a5b4fc",
	ShieldBg:   "#181a34",
	ShieldLine: "#3b4080",
	RecText:    "#7dd3fc",
	AlertPill:  "#29200f",
	AlertLine:  "#7c591e",
}

var lightPalette = themePalette{
	IsLight:    true,
	Backdrop:   "#fafafa",
	Canvas:     "#ffffff",
	CanvasLine: "#e2e8f0",
	Card:       "#f8fafc",
	CardHead:   "#f1f5f9",
	Well:       "#f1f5f9",
	Inset:      "#ffffff",
	BossBg:     "#fff5f6",
	Line:       "#e2e8f0",
	LineStrong: "#cbd5e1",
	Text:       "#09090b",
	Body:       "#1e293b",
	Muted:      "#475569",
	Dim:        "#64748b",
	Primary:    "#4f46e5",
	PrimaryInk: "#4338ca",
	HardText:   "#047857",
	HardTagBg:  "#ecfdf5",
	HardLine:   "#a7f3d0",
	SoftText:   "#b45309",
	SoftTagBg:  "#fffbeb",
	SoftLine:   "#fde68a",
	CritText:   "#b91c1c",
	CritBg:     "#fef2f2",
	CritLine:   "#fecaca",
	ShieldText: "#3730a3",
	ShieldBg:   "#eef2ff",
	ShieldLine: "#c7d2fe",
	RecText:    "#0369a1",
	AlertPill:  "#fffbeb",
	AlertLine:  "#fde68a",
}

func resolvePalette(theme string) themePalette {
	if strings.EqualFold(strings.TrimSpace(theme), "light") {
		return lightPalette
	}
	return darkPalette
}

type attrTheme struct {
	Color string // 主強調色（頂條／圖示）
	Soft  string // 淡底（十六進位）
	Line  string // 徽章邊框
	Ink   string // 高對比文字色
}

func attrPalette(attr string, isLight bool) attrTheme {
	if isLight {
		switch strings.TrimSpace(attr) {
		case "水":
			return attrTheme{Color: "#0284c7", Soft: "#eff6ff", Line: "#bae6fd", Ink: "#0369a1"}
		case "火":
			return attrTheme{Color: "#dc2626", Soft: "#fef2f2", Line: "#fecaca", Ink: "#b91c1c"}
		case "木":
			return attrTheme{Color: "#16a34a", Soft: "#ecfdf5", Line: "#bbf7d0", Ink: "#15803d"}
		case "光":
			return attrTheme{Color: "#ca8a04", Soft: "#fefce8", Line: "#fde68a", Ink: "#a16207"}
		case "暗":
			return attrTheme{Color: "#7e22ce", Soft: "#faf5ff", Line: "#e9d5ff", Ink: "#6b21a8"}
		default:
			return attrTheme{Color: "#4f46e5", Soft: "#eef2ff", Line: "#c7d2fe", Ink: "#4338ca"}
		}
	}
	switch strings.TrimSpace(attr) {
	case "水":
		return attrTheme{Color: "#38bdf8", Soft: "#0d2233", Line: "#1e4b6b", Ink: "#7dd3fc"}
	case "火":
		return attrTheme{Color: "#f87171", Soft: "#2b1417", Line: "#6e252c", Ink: "#fca5a5"}
	case "木":
		return attrTheme{Color: "#4ade80", Soft: "#0d2619", Line: "#1f5939", Ink: "#86efac"}
	case "光":
		return attrTheme{Color: "#facc15", Soft: "#28210c", Line: "#614e14", Ink: "#fde047"}
	case "暗":
		return attrTheme{Color: "#c084fc", Soft: "#21152f", Line: "#54317a", Ink: "#d8b4fe"}
	default:
		return attrTheme{Color: "#818cf8", Soft: "#181a32", Line: "#373b73", Ink: "#a5b4fc"}
	}
}

type toneTheme struct {
	CardBg   string
	CardHead string
	CardLine string
	Accent   string // 左側強調條色
	TagBg    string
	TagLine  string
	TagText  string
}

func tonePalette(tone string, attr attrTheme, p themePalette) toneTheme {
	switch tone {
	case "accent":
		return toneTheme{
			CardBg: p.Card, CardHead: p.CardHead, CardLine: p.Line, Accent: attr.Color,
			TagBg: attr.Soft, TagLine: attr.Line, TagText: attr.Ink,
		}
	case "leader":
		if p.IsLight {
			return toneTheme{
				CardBg: p.Card, CardHead: "#fefce8", CardLine: p.Line, Accent: "#ca8a04",
				TagBg: "#fefce8", TagLine: "#fde047", TagText: "#854d0e",
			}
		}
		return toneTheme{
			CardBg: p.Card, CardHead: "#1f1b14", CardLine: p.Line, Accent: "#eab308",
			TagBg: "#271f0e", TagLine: "#614916", TagText: "#fde047",
		}
	case "team":
		if p.IsLight {
			return toneTheme{
				CardBg: p.Card, CardHead: "#f5f3ff", CardLine: p.Line, Accent: "#7c3aed",
				TagBg: "#f5f3ff", TagLine: "#ddd6fe", TagText: "#5b21b6",
			}
		}
		return toneTheme{
			CardBg: p.Card, CardHead: "#1c1728", CardLine: p.Line, Accent: "#a855f7",
			TagBg: "#201730", TagLine: "#4d2f7a", TagText: "#d8b4fe",
		}
	case "refine":
		if p.IsLight {
			return toneTheme{
				CardBg: p.Card, CardHead: "#eff6ff", CardLine: p.Line, Accent: "#0284c7",
				TagBg: "#eff6ff", TagLine: "#bfdbfe", TagText: "#0369a1",
			}
		}
		return toneTheme{
			CardBg: p.Card, CardHead: "#141d29", CardLine: p.Line, Accent: "#38bdf8",
			TagBg: "#112433", TagLine: "#234e6e", TagText: "#7dd3fc",
		}
	case "hard":
		return toneTheme{
			CardBg: p.Card, CardHead: p.CardHead, CardLine: p.Line, Accent: p.HardText,
			TagBg: p.HardTagBg, TagLine: p.HardLine, TagText: p.HardText,
		}
	case "soft":
		return toneTheme{
			CardBg: p.Card, CardHead: p.CardHead, CardLine: p.Line, Accent: p.SoftText,
			TagBg: p.SoftTagBg, TagLine: p.SoftLine, TagText: p.SoftText,
		}
	case "danger":
		return toneTheme{
			CardBg: p.Card, CardHead: p.CardHead, CardLine: p.Line, Accent: p.CritText,
			TagBg: p.CritBg, TagLine: p.CritLine, TagText: p.CritText,
		}
	case "muted":
		return toneTheme{
			CardBg: p.Well, CardHead: p.Card, CardLine: p.Line, Accent: p.Dim,
			TagBg: p.Card, TagLine: p.LineStrong, TagText: p.Muted,
		}
	default:
		return toneTheme{
			CardBg: p.Card, CardHead: p.CardHead, CardLine: p.Line, Accent: p.LineStrong,
			TagBg: p.Well, TagLine: p.LineStrong, TagText: p.Body,
		}
	}
}

func skillTierPalette(tier string, p themePalette) (bg, line, text string) {
	switch tier {
	case "critical":
		return p.CritBg, p.CritLine, p.CritText
	case "shield":
		return p.ShieldBg, p.ShieldLine, p.ShieldText
	case "hazard":
		return p.SoftTagBg, p.SoftLine, p.SoftText
	default:
		return p.Inset, p.LineStrong, p.Body
	}
}

// renderMiniAttrIcon 在 (cx, cy) 繪製 12px 幾何屬性圖示。
func renderMiniAttrIcon(cx, cy float64, attr string, color string) string {
	switch strings.TrimSpace(attr) {
	case "水":
		return fmt.Sprintf(`<path d="M%.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f Z" fill="%s"/>`,
			cx, cy-5, cx+4, cy-0.5, cx+4.2, cy+4.5, cx, cy+4.5, cx-4.2, cy+4.5, cx-4, cy-0.5, cx, cy-5, color)
	case "火":
		return fmt.Sprintf(`<path d="M%.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f Q%.1f %.1f %.1f %.1f Z" fill="%s"/>`,
			cx+0.5, cy-5.2, cx+4.5, cy-1.2, cx+4.2, cy+4.6, cx, cy+4.6, cx-4.2, cy+4.6, cx-4.4, cy-0.2, cx-1.5, cy-2.6, cx-0.8, cy-1.2, cx+0.5, cy-5.2, color)
	case "木":
		return fmt.Sprintf(`<path d="M%.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f Z" fill="%s"/>`,
			cx+4.2, cy-4.2, cx+4.2, cy+2.2, cx+1.0, cy+4.6, cx-4.0, cy+4.0, cx-4.0, cy-1.0, cx-1.4, cy-4.2, cx+4.2, cy-4.2, color)
	case "光":
		return fmt.Sprintf(`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f Z" fill="%s"/>`,
			cx, cy-5.2, cx+1.5, cy-1.5, cx+5.2, cy, cx+1.5, cy+1.5, cx, cy+5.2, cx-1.5, cy+1.5, cx-5.2, cy, cx-1.5, cy-1.5, color)
	case "暗":
		return fmt.Sprintf(`<path d="M%.1f %.1f A4.6 4.6 0 1 0 %.1f %.1f A3.5 3.5 0 1 1 %.1f %.1f Z" fill="%s"/>`,
			cx+1.5, cy-4.4, cx+1.5, cy+4.4, cx+1.5, cy-4.4, color)
	default:
		return fmt.Sprintf(`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f Z" fill="%s"/>`,
			cx, cy-4.5, cx+4.5, cy, cx, cy+4.5, cx-4.5, cy, color)
	}
}

// renderThreatIcon 繪製純 SVG 敵技威脅分級圖示（相容 rsvg-convert）。
func renderThreatIcon(tier string, cx, cy float64, color string) string {
	switch tier {
	case "critical":
		// 警戒三角＋驚嘆號
		return fmt.Sprintf(
			`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f Z" fill="%s" fill-opacity="0.2" stroke="%s" stroke-width="1.3" stroke-linejoin="round"/><line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1.3" stroke-linecap="round"/><circle cx="%.1f" cy="%.1f" r="0.8" fill="%s"/>`,
			cx, cy-4.6, cx+4.6, cy+3.8, cx-4.6, cy+3.8, color, color,
			cx, cy-2.0, cx, cy+0.8, color,
			cx, cy+2.4, color)
	case "shield":
		// 小盾牌輪廓
		return fmt.Sprintf(
			`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f L%.1f %.1f Z" fill="%s" fill-opacity="0.18" stroke="%s" stroke-width="1.3" stroke-linejoin="round"/>`,
			cx, cy-4.6, cx+4.0, cy-2.8, cx+4.0, cy+0.4,
			cx+4.0, cy+3.0, cx+1.8, cy+4.4, cx, cy+5.0,
			cx-1.8, cy+4.4, cx-4.0, cy+3.0, cx-4.0, cy+0.4,
			cx-4.0, cy-2.8,
			color, color)
	case "hazard":
		// 干擾菱形
		return fmt.Sprintf(
			`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f Z" fill="%s" fill-opacity="0.22" stroke="%s" stroke-width="1.3" stroke-linejoin="round"/>`,
			cx, cy-4.4, cx+4.4, cy, cx, cy+4.4, cx-4.4, cy, color, color)
	default:
		return fmt.Sprintf(`<circle cx="%.1f" cy="%.1f" r="2.6" fill="%s"/>`, cx, cy, color)
	}
}

// renderHeaderEmblem 在無角色圖時於 (x, y) 繪製 92×92 雙框幾何圖徽。
func renderHeaderEmblem(x, y float64, spec CardSpec, attr attrTheme, p themePalette) string {
	const sz = 92.0
	cx, cy := x+sz/2, y+sz/2-6
	var glyph strings.Builder
	fmt.Fprintf(&glyph, `<rect x="%.0f" y="%.0f" width="%.0f" height="%.0f" rx="18" fill="%s" stroke="%s" stroke-width="1.8"/>`,
		x, y, sz, sz, attr.Soft, attr.Color)
	fmt.Fprintf(&glyph, `<rect x="%.0f" y="%.0f" width="%.0f" height="%.0f" rx="14" fill="none" stroke="%s" stroke-opacity="0.55" stroke-width="1"/>`,
		x+4, y+4, sz-8, sz-8, attr.Line)

	switch spec.Kind {
	case "enemy":
		fmt.Fprintf(&glyph,
			`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f L%.1f %.1f Z" fill="%s" fill-opacity="0.18" stroke="%s" stroke-width="2" stroke-linejoin="round"/>`,
			cx, cy-19, cx+17, cy-12, cx+17, cy+1,
			cx+17, cy+12, cx+8, cy+19, cx, cy+22,
			cx-8, cy+19, cx-17, cy+12, cx-17, cy+1,
			cx-17, cy-12,
			p.SoftText, p.SoftText)
		fmt.Fprintf(&glyph,
			`<path d="M%.1f %.1f L%.1f %.1f M%.1f %.1f L%.1f %.1f" stroke="%s" stroke-width="2.2" stroke-linecap="round"/>`,
			cx-6, cy-4, cx+6, cy+8, cx+6, cy-4, cx-6, cy+8, p.CritText)
	case "stage":
		fmt.Fprintf(&glyph,
			`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f Z" fill="%s" fill-opacity="0.16" stroke="%s" stroke-width="1.8" stroke-linejoin="round"/>`,
			cx, cy-18, cx+16, cy-8, cx+16, cy+16, cx-16, cy+16, cx-16, cy-8,
			attr.Color, attr.Ink)
		fmt.Fprintf(&glyph,
			`<path d="M%.1f %.1f L%.1f %.1f M%.1f %.1f L%.1f %.1f" stroke="%s" stroke-width="2" stroke-linecap="round"/>`,
			cx-7, cy+9, cx+7, cy-5, cx+7, cy+9, cx-7, cy-5, attr.Ink)
	default:
		fmt.Fprintf(&glyph, `<circle cx="%.1f" cy="%.1f" r="21" fill="%s" fill-opacity="0.18" stroke="%s" stroke-width="1.5"/>`,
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
	fmt.Fprintf(&glyph, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="11" font-weight="700" fill="%s">%s</text>`,
		x+sz/2, y+sz-12, monoStack, attr.Ink, esc(subTag))
	return glyph.String()
}

func renderScaledAttrIcon(cx, cy float64, attr, color string) string {
	return fmt.Sprintf(`<g transform="translate(%.1f,%.1f) scale(1.9)">%s</g>`,
		cx, cy, renderMiniAttrIcon(0, 0, attr, color))
}
