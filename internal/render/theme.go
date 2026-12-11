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
	Well       string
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
	Canvas:     "#111114",
	CanvasLine: "#27272a",
	Card:       "#18181b",
	Well:       "#121215",
	BossBg:     "#18151a",
	Line:       "#27272a",
	LineStrong: "#3f3f46",
	Text:       "#fafafa",
	Body:       "#e4e4e7",
	Muted:      "#a1a1aa",
	Dim:        "#71717a",
	Primary:    "#4f46e5",
	PrimaryInk: "#a5b4fc",
	HardText:   "#6ee7b7",
	HardTagBg:  "#0d261e",
	HardLine:   "#1d5c46",
	SoftText:   "#fcd34d",
	SoftTagBg:  "#271f11",
	SoftLine:   "#78561e",
	CritText:   "#fca5a5",
	CritBg:     "#291317",
	CritLine:   "#73232c",
	ShieldText: "#a5b4fc",
	ShieldBg:   "#171830",
	ShieldLine: "#353970",
	RecText:    "#93c5fd",
	AlertPill:  "#271f11",
	AlertLine:  "#78561e",
}

var lightPalette = themePalette{
	IsLight:    true,
	Backdrop:   "#fafafa",
	Canvas:     "#ffffff",
	CanvasLine: "#e4e4e7",
	Card:       "#fafafa",
	Well:       "#f4f4f5",
	BossBg:     "#fff8f8",
	Line:       "#e4e4e7",
	LineStrong: "#d4d4d8",
	Text:       "#09090b",
	Body:       "#18181b",
	Muted:      "#52525b",
	Dim:        "#71717a",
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
	RecText:    "#1d4ed8",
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
	Color string // 主色
	Soft  string // 淡底（十六進位）
	Line  string // 徽章邊框
	Ink   string // 高對比文字色
}

func attrPalette(attr string, isLight bool) attrTheme {
	if isLight {
		switch strings.TrimSpace(attr) {
		case "水":
			return attrTheme{Color: "#0284c7", Soft: "#eff6ff", Line: "#bfdbfe", Ink: "#0369a1"}
		case "火":
			return attrTheme{Color: "#dc2626", Soft: "#fef2f2", Line: "#fecaca", Ink: "#b91c1c"}
		case "木":
			return attrTheme{Color: "#16a34a", Soft: "#ecfdf5", Line: "#bbf7d0", Ink: "#15803d"}
		case "光":
			return attrTheme{Color: "#ca8a04", Soft: "#fefce8", Line: "#fde68a", Ink: "#a16207"}
		case "暗":
			return attrTheme{Color: "#7e22ce", Soft: "#faf5ff", Line: "#e9d5ff", Ink: "#6b21a8"}
		default:
			return attrTheme{Color: "#52525b", Soft: "#f4f4f5", Line: "#d4d4d8", Ink: "#3f3f46"}
		}
	}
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

type toneTheme struct {
	CardBg   string
	CardLine string
	TagBg    string
	TagLine  string
	TagText  string
}

func tonePalette(tone string, attr attrTheme, p themePalette) toneTheme {
	switch tone {
	case "accent":
		return toneTheme{
			CardBg: p.Card, CardLine: p.Line,
			TagBg: attr.Soft, TagLine: attr.Line, TagText: attr.Ink,
		}
	case "leader":
		if p.IsLight {
			return toneTheme{
				CardBg: p.Card, CardLine: p.Line,
				TagBg: "#fefce8", TagLine: "#fde047", TagText: "#854d0e",
			}
		}
		return toneTheme{
			CardBg: p.Card, CardLine: p.Line,
			TagBg: "#241d0d", TagLine: "#594316", TagText: "#fde047",
		}
	case "team":
		if p.IsLight {
			return toneTheme{
				CardBg: p.Card, CardLine: p.Line,
				TagBg: "#f5f3ff", TagLine: "#ddd6fe", TagText: "#5b21b6",
			}
		}
		return toneTheme{
			CardBg: p.Card, CardLine: p.Line,
			TagBg: "#1e162b", TagLine: "#472c70", TagText: "#d8b4fe",
		}
	case "refine":
		if p.IsLight {
			return toneTheme{
				CardBg: p.Card, CardLine: p.Line,
				TagBg: "#eff6ff", TagLine: "#bfdbfe", TagText: "#1e40af",
			}
		}
		return toneTheme{
			CardBg: p.Card, CardLine: p.Line,
			TagBg: "#112230", TagLine: "#234a66", TagText: "#7dd3fc",
		}
	case "hard":
		return toneTheme{
			CardBg: p.Card, CardLine: p.Line,
			TagBg: p.HardTagBg, TagLine: p.HardLine, TagText: p.HardText,
		}
	case "soft":
		return toneTheme{
			CardBg: p.Card, CardLine: p.Line,
			TagBg: p.SoftTagBg, TagLine: p.SoftLine, TagText: p.SoftText,
		}
	case "danger":
		return toneTheme{
			CardBg: p.Card, CardLine: p.Line,
			TagBg: p.CritBg, TagLine: p.CritLine, TagText: p.CritText,
		}
	case "muted":
		return toneTheme{
			CardBg: p.Well, CardLine: p.Line,
			TagBg: p.Card, TagLine: p.LineStrong, TagText: p.Muted,
		}
	default:
		return toneTheme{
			CardBg: p.Card, CardLine: p.Line,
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
		return p.Well, p.LineStrong, p.Body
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

// renderHeaderEmblem 在無角色圖時於 (x, y) 繪製 88×88 幾何圖徽。
func renderHeaderEmblem(x, y float64, spec CardSpec, attr attrTheme, p themePalette) string {
	const sz = 88.0
	cx, cy := x+sz/2, y+sz/2-6
	var glyph strings.Builder
	fmt.Fprintf(&glyph, `<rect x="%.0f" y="%.0f" width="%.0f" height="%.0f" rx="16" fill="%s" stroke="%s" stroke-width="1.5"/>`,
		x, y, sz, sz, attr.Soft, attr.Line)

	switch spec.Kind {
	case "enemy":
		fmt.Fprintf(&glyph,
			`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f L%.1f %.1f Z" fill="%s" fill-opacity="0.16" stroke="%s" stroke-width="2" stroke-linejoin="round"/>`,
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
			`<path d="M%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f L%.1f %.1f Z" fill="%s" fill-opacity="0.14" stroke="%s" stroke-width="1.8" stroke-linejoin="round"/>`,
			cx, cy-18, cx+16, cy-8, cx+16, cy+16, cx-16, cy+16, cx-16, cy-8,
			attr.Color, attr.Ink)
		fmt.Fprintf(&glyph,
			`<path d="M%.1f %.1f L%.1f %.1f M%.1f %.1f L%.1f %.1f" stroke="%s" stroke-width="2" stroke-linecap="round"/>`,
			cx-7, cy+9, cx+7, cy-5, cx+7, cy+9, cx-7, cy-5, attr.Ink)
	default:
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
