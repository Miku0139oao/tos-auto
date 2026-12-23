package render

import (
	"fmt"
	"strings"
)

const (
	canvasW        = 900
	wideCanvasW    = 1400
	twoColMinWaves = 8
	padding        = 32
	contentW       = canvasW - 2*padding // 836
	colGap         = 16
	halfW          = (contentW - colGap) / 2 // 410
	waveColGap     = 28.0
	bodySize       = 15.0
	bodyLH         = 23.0
	subSize        = 13.0
	subLH          = 19.5
	chipSize       = 13.0
	chipH          = 30.0
	chipGap        = 8.0
)

type canvasLayout struct {
	canvasW    int
	padding    int
	contentW   int
	halfW      float64
	twoColWave bool
	waveColW   float64
	waveColGap float64
}

func resolveCanvasLayout(spec CardSpec) canvasLayout {
	cw := canvasW
	twoCol := spec.Kind == "stage" && len(spec.Waves) >= twoColMinWaves
	if twoCol {
		cw = wideCanvasW
	}
	cont := cw - 2*padding
	hw := float64(cont-colGap) / 2
	wColW := float64(cont)
	if twoCol {
		wColW = (float64(cont) - waveColGap) / 2
	}
	return canvasLayout{
		canvasW:    cw,
		padding:    padding,
		contentW:   cont,
		halfW:      hw,
		twoColWave: twoCol,
		waveColW:   wColW,
		waveColGap: waveColGap,
	}
}

func (l canvasLayout) waveCardW() float64 {
	if l.twoColWave {
		return l.waveColW
	}
	return float64(l.contentW)
}

func skillPillMaxW(cardW float64) float64 {
	return cardW - 80
}

type pillItem struct {
	Text     string
	Bg       string
	Line     string
	Color    string
	Mono     bool
	Attr     string   // 若非空，左側畫小屬性圖示
	Tier     string   // 若非空，左側畫威脅圖示（critical/shield/hazard）
	Dot      string   // 若非空，左側畫 6px 色點
	IconRefs []string // 若非空，左側畫 16x16 官方敵技圖示（<defs> ID，最多 2 個）
	FontSz   float64
	Height   float64
	Radius   float64
}

type pillLayout struct {
	rows   [][]measuredPill
	height float64
}

type measuredPill struct {
	item pillItem
	w    float64
}

func layoutPills(items []pillItem, maxW, gap float64) pillLayout {
	var pl pillLayout
	var cur []measuredPill
	curW := 0.0
	rowH := 0.0
	for _, it := range items {
		t := strings.TrimSpace(it.Text)
		if t == "" {
			continue
		}
		it.Text = t
		if it.FontSz <= 0 {
			it.FontSz = 12
		}
		if it.Height <= 0 {
			it.Height = 24
		}
		if it.Radius <= 0 {
			it.Radius = 7
		}
		extra := 20.0
		if n := len(it.IconRefs); n > 0 {
			extra = skillPillExtra(n)
		} else if it.Attr != "" || it.Tier != "" {
			extra += 16
		} else if it.Dot != "" {
			extra += 12
		}
		w := textEm(t)*it.FontSz + extra
		if w > maxW {
			w = maxW
		}
		if len(cur) > 0 && curW+gap+w > maxW {
			pl.rows = append(pl.rows, cur)
			pl.height += rowH + gap
			cur = nil
			curW = 0
			rowH = 0
		}
		if len(cur) > 0 {
			curW += gap
		}
		cur = append(cur, measuredPill{item: it, w: w})
		curW += w
		if it.Height > rowH {
			rowH = it.Height
		}
	}
	if len(cur) > 0 {
		pl.rows = append(pl.rows, cur)
		pl.height += rowH
	}
	return pl
}

func renderPillRows(b *strings.Builder, x0, y0 float64, pl pillLayout, gap float64, p themePalette) {
	y := y0
	for _, row := range pl.rows {
		x := x0
		rowH := 0.0
		for _, mp := range row {
			it := mp.item
			if it.Height > rowH {
				rowH = it.Height
			}
			bg := it.Bg
			if bg == "" {
				bg = p.Well
			}
			line := it.Line
			if line == "" {
				line = p.LineStrong
			}
			color := it.Color
			if color == "" {
				color = p.Body
			}
			fam := fontStack
			if it.Mono {
				fam = monoStack
			}
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="%.1f" fill="%s" stroke="%s"/>`,
				x, y, mp.w, it.Height, it.Radius, bg, line)
			tx := x + 10
			if n := len(it.IconRefs); n > 0 {
				iy := y + (it.Height-16)/2
				for j, id := range it.IconRefs {
					fmt.Fprintf(b, `<use href="#%s" x="%.1f" y="%.1f"/>`, id, x+7+float64(j)*19, iy)
				}
				tx = x + 7 + float64(n)*16 + float64(n-1)*3 + 5
			} else if it.Attr != "" {
				b.WriteString(renderMiniAttrIcon(x+14, y+it.Height/2, it.Attr, color))
				tx = x + 24
			} else if it.Tier != "" {
				b.WriteString(renderThreatIcon(it.Tier, x+14, y+it.Height/2, color))
				tx = x + 25
			} else if it.Dot != "" {
				fmt.Fprintf(b, `<circle cx="%.1f" cy="%.1f" r="3.2" fill="%s"/>`, x+12, y+it.Height/2, it.Dot)
				tx = x + 21
			}
			avail := mp.w - (tx - x) - 8
			fa := fitAttrs(it.Text, it.FontSz, avail)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="%.1f" font-weight="500" fill="%s"%s>%s</text>`,
				tx, y+it.Height/2+it.FontSz*0.35, fam, it.FontSz, color, fa, esc(it.Text))
			x += mp.w + gap
		}
		y += rowH + gap
	}
}

// ───────────────────────── 區塊卡片佈局 ─────────────────────────

type preparedLine struct {
	text       string
	indent     float64
	bullet     bool
	guideBar   bool
	leadPrefix string
	muted      bool
}

type preparedItem struct {
	badge   string
	heading string
	meta    string
	lines   []preparedLine
	sub     []string
	h       float64
}

type preparedBlock struct {
	block   Block
	w       float64
	hasHead bool
	grid2   bool // 全寬卡片內的緊湊項目（如硬解對策）改排 2 欄子卡
	lines   []preparedLine
	items   []preparedItem
	h       float64
}

func isCompactGridCandidate(blk Block, w float64) bool {
	if w < 650 || len(blk.Items) < 2 {
		return false
	}
	for _, it := range blk.Items {
		if len(it.Lines) > 2 {
			return false
		}
	}
	return blk.Tone == "hard" || blk.Tone == "soft" || blk.Tag == "硬解"
}

func prepareItem(it BlockItem, itemW float64) preparedItem {
	pi := preparedItem{
		badge:   strings.TrimSpace(it.Badge),
		heading: strings.TrimSpace(it.Heading),
		meta:    strings.TrimSpace(it.Meta),
	}
	textW := itemW - 28
	for _, ln := range it.Lines {
		pi.lines = append(pi.lines, wrapBlockLine(ln, textW)...)
	}
	if it.Sub != "" {
		for _, sl := range wrapText(it.Sub, textW/subSize) {
			pi.sub = append(pi.sub, sl)
		}
	}
	h := 12.0
	if pi.badge != "" || pi.heading != "" || pi.meta != "" {
		h += 24
	}
	for _, ln := range pi.lines {
		if ln.text == "" {
			h += 6
		} else {
			h += bodyLH
		}
	}
	if len(pi.sub) > 0 {
		h += 4 + float64(len(pi.sub))*subLH
	}
	h += 12.0
	pi.h = h
	return pi
}

func prepareBlock(blk Block, w float64) preparedBlock {
	pb := preparedBlock{
		block:   blk,
		w:       w,
		hasHead: blk.Tag != "" || blk.Title != "" || blk.Meta != "",
	}
	innerW := w - 44

	if len(blk.Items) > 0 {
		pb.grid2 = isCompactGridCandidate(blk, w)
		itemW := innerW
		if pb.grid2 {
			itemW = (innerW - 12) / 2
		}
		for _, it := range blk.Items {
			pb.items = append(pb.items, prepareItem(it, itemW))
		}
	} else {
		var rawWrapped []preparedLine
		for _, ln := range blk.Lines {
			rawWrapped = append(rawWrapped, wrapBlockLine(ln, innerW)...)
		}
		if blk.MaxLines > 0 && len(rawWrapped) > blk.MaxLines {
			rawWrapped = rawWrapped[:blk.MaxLines]
			last := &rawWrapped[len(rawWrapped)-1]
			if !strings.HasSuffix(last.text, "…") {
				last.text += "…"
			}
		}
		pb.lines = rawWrapped
	}

	h := 18.0
	if pb.hasHead {
		h = 44.0 + 14.0
	}
	if len(pb.items) > 0 {
		if pb.grid2 {
			for idx := 0; idx < len(pb.items); idx += 2 {
				rowH := pb.items[idx].h
				if idx+1 < len(pb.items) && pb.items[idx+1].h > rowH {
					rowH = pb.items[idx+1].h
				}
				if idx > 0 {
					h += 10
				}
				h += rowH
			}
		} else {
			for idx, pi := range pb.items {
				if idx > 0 {
					h += 10
				}
				h += pi.h
			}
		}
	} else {
		for _, ln := range pb.lines {
			if ln.text == "" {
				h += 8
			} else {
				h += bodyLH
			}
		}
	}
	if len(pb.items) > 0 {
		h += 10.0
	} else {
		h += 10.0
	}
	pb.h = h
	return pb
}

func splitLeadToken(s string) (string, string) {
	romans := []string{
		"I.", "II.", "III.", "IV.", "V.", "VI.", "VII.", "VIII.", "IX.", "X.",
		"I．", "II．", "III．", "IV．", "V．",
	}
	for _, r := range romans {
		if strings.HasPrefix(s, r) {
			return r, strings.TrimPrefix(s, r)
		}
	}
	return "", s
}

func wrapBlockLine(ln string, innerW float64) []preparedLine {
	ln = strings.TrimSpace(ln)
	if ln == "" {
		return []preparedLine{{text: ""}}
	}
	indent := 0.0
	bullet := false
	guideBar := false
	muted := false

	switch {
	case strings.HasPrefix(ln, "◆"):
		ln = strings.TrimSpace(strings.TrimPrefix(ln, "◆"))
		indent = 16
		bullet = true
	case strings.HasPrefix(ln, "・"):
		ln = strings.TrimSpace(strings.TrimPrefix(ln, "・"))
		indent = 16
		bullet = true
	case strings.HasPrefix(ln, "•"):
		ln = strings.TrimSpace(strings.TrimPrefix(ln, "•"))
		indent = 16
		bullet = true
	case strings.HasPrefix(ln, "⇒"):
		indent = 16
		guideBar = true
	case strings.HasPrefix(ln, "⓵"), strings.HasPrefix(ln, "⓶"), strings.HasPrefix(ln, "⓷"), strings.HasPrefix(ln, "⓸"), strings.HasPrefix(ln, "⓹"):
		indent = 14
	case strings.HasPrefix(ln, "例："):
		muted = true
	}

	wrapped := wrapText(ln, (innerW-indent)/bodySize)
	out := make([]preparedLine, 0, len(wrapped))
	for i, w := range wrapped {
		lineIndent := indent
		if i > 0 && indent > 0 {
			if bullet {
				lineIndent = indent
			} else {
				lineIndent = indent + 12
			}
		}
		lead := ""
		text := w
		if i == 0 && !bullet && !guideBar {
			lead, text = splitLeadToken(w)
		}
		out = append(out, preparedLine{
			text:       text,
			indent:     lineIndent,
			bullet:     bullet && i == 0,
			guideBar:   guideBar,
			leadPrefix: lead,
			muted:      muted,
		})
	}
	return out
}

type placedBlock struct {
	pb   preparedBlock
	x, y float64
}

// layoutBlocks 把 Blocks 依 Span 排成平衡版面；若雙欄高度落差過大則自動轉為全寬避免大塊留白。
func layoutBlocks(blocks []Block, startY float64, lay canvasLayout) ([]placedBlock, float64) {
	var placed []placedBlock
	y := startY
	var pending []Block
	pad := float64(lay.padding)
	contW := float64(lay.contentW)
	hw := lay.halfW

	flushPair := func() {
		if len(pending) == 0 {
			return
		}
		if len(pending) == 1 {
			pb := prepareBlock(pending[0], contW)
			placed = append(placed, placedBlock{pb: pb, x: pad, y: y})
			y += pb.h + colGap
			pending = nil
			return
		}
		// 檢視高度落差：若為單對雙欄但高度差 > 110px，自動展開成全寬卡片以免右半空洞。
		if len(pending) == 2 {
			p0 := prepareBlock(pending[0], hw)
			p1 := prepareBlock(pending[1], hw)
			diff := p0.h - p1.h
			if diff < 0 {
				diff = -diff
			}
			if diff > 110 {
				for _, blk := range pending {
					pb := prepareBlock(blk, contW)
					placed = append(placed, placedBlock{pb: pb, x: pad, y: y})
					y += pb.h + colGap
				}
				pending = nil
				return
			}
		}
		leftY := y
		rightY := y
		for _, blk := range pending {
			if leftY <= rightY {
				pb := prepareBlock(blk, hw)
				placed = append(placed, placedBlock{pb: pb, x: pad, y: leftY})
				leftY += pb.h + colGap
			} else {
				pb := prepareBlock(blk, hw)
				placed = append(placed, placedBlock{pb: pb, x: pad + hw + colGap, y: rightY})
				rightY += pb.h + colGap
			}
		}
		if rightY > leftY {
			y = rightY
		} else {
			y = leftY
		}
		pending = nil
	}

	for _, blk := range blocks {
		if blk.Span != 1 {
			flushPair()
			pb := prepareBlock(blk, contW)
			placed = append(placed, placedBlock{pb: pb, x: pad, y: y})
			y += pb.h + colGap
			continue
		}
		pending = append(pending, blk)
	}
	flushPair()
	if len(placed) > 0 {
		y -= colGap
	}
	return placed, y
}

func renderBlockCard(b *strings.Builder, pb preparedBlock, x, y float64, attr attrTheme, p themePalette) {
	t := tonePalette(pb.block.Tone, attr, p)
	fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="14" fill="%s" stroke="%s"/>`,
		x, y, pb.w, pb.h, t.CardBg, t.CardLine)

	curY := y + 18
	if pb.hasHead {
		// 區塊專屬色帶頂條
		fmt.Fprintf(b, `<path d="M%.1f %.1f A14 14 0 0 1 %.1f %.1f L%.1f %.1f A14 14 0 0 1 %.1f %.1f L%.1f %.1f L%.1f %.1f Z" fill="%s"/>`,
			x, y+14, x+14, y,
			x+pb.w-14, y, x+pb.w, y+14,
			x+pb.w, y+44, x, y+44,
			t.CardHead)
		fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s"/>`,
			x, y+44, x+pb.w, y+44, p.Line)
		// 左側 3.5px 語意色豎條
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="3.5" height="20" rx="1.75" fill="%s"/>`,
			x+12, y+12, t.Accent)

		tx := x + 22
		rightEdge := x + pb.w - 18
		if pb.block.Meta != "" {
			mw := textEm(pb.block.Meta)*11.5 + 20
			mx := rightEdge - mw
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="24" rx="7" fill="%s" stroke="%s"/>`,
				mx, y+10, mw, p.Inset, p.LineStrong)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="11.5" font-weight="700" fill="%s">%s</text>`,
				mx+mw/2, y+26, monoStack, attr.Ink, esc(pb.block.Meta))
			rightEdge = mx - 10
		}
		if pb.block.Tag != "" {
			tw := textEm(pb.block.Tag)*11.5 + 18
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="22" rx="6" fill="%s" stroke="%s"/>`,
				tx, y+11, tw, t.TagBg, t.TagLine)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="11.5" font-weight="700" fill="%s">%s</text>`,
				tx+tw/2, y+26, t.TagText, esc(pb.block.Tag))
			tx += tw + 10
		}
		if pb.block.Title != "" {
			avail := rightEdge - tx
			titleColor := p.Text
			if pb.block.Tag == "" {
				titleColor = attr.Ink
			}
			fa := fitAttrs(pb.block.Title, 16, avail)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="16" font-weight="700" fill="%s"%s>%s</text>`,
				tx, y+28, titleColor, fa, esc(pb.block.Title))
		}
		curY = y + 58
	}

	innerW := pb.w - 44
	if len(pb.items) > 0 {
		if pb.grid2 {
			colW := (innerW - 12) / 2
			gy := curY
			for idx := 0; idx < len(pb.items); idx += 2 {
				rowH := pb.items[idx].h
				if idx+1 < len(pb.items) && pb.items[idx+1].h > rowH {
					rowH = pb.items[idx+1].h
				}
				renderItemSubcard(b, pb.items[idx], x+22, gy, colW, rowH, t, attr, p)
				if idx+1 < len(pb.items) {
					renderItemSubcard(b, pb.items[idx+1], x+22+colW+12, gy, colW, rowH, t, attr, p)
				}
				gy += rowH + 10
			}
			return
		}
		iy := curY
		for _, pi := range pb.items {
			renderItemSubcard(b, pi, x+22, iy, innerW, pi.h, t, attr, p)
			iy += pi.h + 10
		}
		return
	}

	for _, ln := range pb.lines {
		if ln.text == "" {
			curY += 8
			continue
		}
		renderPreparedLine(b, x+22, curY, ln, pb.block.Tone == "muted", t, attr, p)
		curY += bodyLH
	}
}

func renderItemSubcard(b *strings.Builder, pi preparedItem, x, y, w, h float64, t toneTheme, attr attrTheme, p themePalette) {
	fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="10" fill="%s" stroke="%s"/>`,
		x, y, w, h, p.Well, p.Line)
	fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="2.5" stroke-linecap="round"/>`,
		x+4, y+10, x+4, y+h-10, t.Accent)

	curY := y + 12
	textX := x + 16
	textW := w - 28

	if pi.badge != "" || pi.heading != "" || pi.meta != "" {
		hx := textX
		rightEdge := x + w - 14
		if pi.meta != "" {
			mw := textEm(pi.meta)*11 + 12
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="end" font-family="%s" font-size="11.5" fill="%s">%s</text>`,
				rightEdge, curY+14, monoStack, p.Dim, esc(pi.meta))
			rightEdge -= mw + 6
		}
		if pi.badge != "" {
			bw := textEm(pi.badge)*11 + 14
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="20" rx="5" fill="%s" stroke="%s"/>`,
				hx, curY, bw, t.TagBg, t.TagLine)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="11" font-weight="700" fill="%s">%s</text>`,
				hx+bw/2, curY+14, t.TagText, esc(pi.badge))
			hx += bw + 8
		}
		if pi.heading != "" {
			avail := rightEdge - hx
			fa := fitAttrs(pi.heading, 14.5, avail)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="14.5" font-weight="600" fill="%s"%s>%s</text>`,
				hx, curY+15, p.Text, fa, esc(pi.heading))
		}
		curY += 24
	}
	for _, ln := range pi.lines {
		if ln.text == "" {
			curY += 6
			continue
		}
		renderPreparedLine(b, textX, curY, ln, false, t, attr, p)
		curY += bodyLH
	}
	if len(pi.sub) > 0 {
		curY += 4
		for _, sl := range pi.sub {
			fa := fitAttrs(sl, subSize, textW)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="%.1f" fill="%s"%s>%s</text>`,
				textX, curY+13, subSize, p.Muted, fa, esc(sl))
			curY += subLH
		}
	}
}

func renderPreparedLine(b *strings.Builder, x0, y float64, ln preparedLine, blockMuted bool, t toneTheme, attr attrTheme, p themePalette) {
	fill := p.Body
	if blockMuted || ln.muted {
		fill = p.Muted
	}
	if ln.bullet {
		fmt.Fprintf(b, `<circle cx="%.1f" cy="%.1f" r="2.8" fill="%s"/>`,
			x0+5, y+bodySize*0.64, t.Accent)
	}
	if ln.guideBar {
		fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="2" stroke-linecap="round"/>`,
			x0+5, y+3, x0+5, y+bodyLH-4, attr.Color)
		if strings.HasPrefix(ln.text, "⇒") {
			rest := strings.TrimPrefix(ln.text, "⇒")
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="%.1f" fill="%s"><tspan fill="%s" font-weight="700">⇒</tspan>%s</text>`,
				x0+ln.indent, y+bodySize, bodySize, fill, attr.Ink, esc(rest))
			return
		}
	}
	if ln.leadPrefix != "" {
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="%.1f" fill="%s"><tspan fill="%s" font-weight="700">%s</tspan>%s</text>`,
			x0+ln.indent, y+bodySize, bodySize, fill, attr.Ink, esc(ln.leadPrefix), esc(ln.text))
		return
	}
	fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="%.1f" fill="%s">%s</text>`,
		x0+ln.indent, y+bodySize, bodySize, fill, esc(ln.text))
}

// ───────────────────────── 關卡波次卡片 ─────────────────────────

type preparedWave struct {
	wave       WaveBlock
	skillPL    pillLayout
	longRows   [][]string
	pillMaxW   float64
	headerInfo waveHeaderLayout
	h          float64
}

type waveHeaderLayout struct {
	curXOffset  float64 // 從 card x 起的名稱起點（含 BOSS / R / 屬性 徽章後）
	rightOffset float64 // 從 card x 起的右側界線（扣掉 CD 膠囊）
	nameAvail   float64
	nameTextW   float64
	flagsPL     pillLayout
	flagsOnRow1 bool
	extraFlagH  float64
}

func buildWaveFlagPills(flags []string, p themePalette) []pillItem {
	var out []pillItem
	for _, fl := range flags {
		fl = strings.TrimSpace(fl)
		if fl == "" {
			continue
		}
		bg, ln, fg := p.Well, p.LineStrong, p.Muted
		switch {
		case strings.Contains(fl, "雙血"), strings.Contains(fl, "三血"):
			bg, ln, fg = p.CritBg, p.CritLine, p.CritText
		case strings.Contains(fl, "同場"):
			bg, ln, fg = p.ShieldBg, p.ShieldLine, p.ShieldText
		case strings.Contains(fl, "掉落"), strings.Contains(fl, "亂入"):
			bg, ln, fg = p.SoftTagBg, p.SoftLine, p.SoftText
		}
		out = append(out, pillItem{Text: fl, Bg: bg, Line: ln, Color: fg, FontSz: 11, Height: 22, Radius: 6})
	}
	return out
}

func layoutWaveHeader(wb WaveBlock, cardW float64, p themePalette) waveHeaderLayout {
	const thumbSz = 68.0
	startOffset := 16.0 + thumbSz + 14.0 // 98.0
	curOffset := startOffset
	rightOffset := cardW - 16.0

	if wb.CD != "" {
		cdLabel := "CD " + wb.CD
		cw := textEm(cdLabel)*12 + 22
		rightOffset -= cw + 10
	}
	if wb.IsBoss {
		curOffset += 50.0 + 7.0
	}
	if wb.Label != "" {
		lw := textEm(wb.Label)*11.5 + 16
		curOffset += lw + 7.0
	}
	if wb.Attr != "" {
		curOffset += 44.0 + 8.0
	}

	rowAvail := rightOffset - curOffset
	name := wb.EnemyName
	if name == "" {
		name = "未知敵人"
	}
	rawNameW := textEm(name) * 16

	hl := waveHeaderLayout{
		curXOffset:  curOffset,
		rightOffset: rightOffset,
		nameAvail:   rowAvail,
	}

	flagPills := buildWaveFlagPills(wb.Flags, p)
	if len(flagPills) > 0 {
		// 先用充足寬度測量所有旗標若排成單行需佔多少寬
		rowPL := layoutPills(flagPills, cardW, 6)
		flagsRowW := 0.0
		if len(rowPL.rows) > 0 {
			for i, mp := range rowPL.rows[0] {
				if i > 0 {
					flagsRowW += 6
				}
				flagsRowW += mp.w
			}
		}
		// 旗標優先保留位置；若同行仍可容納 >=120px 名稱則排在同一列，否則旗標換到第二行不隱藏。
		if len(rowPL.rows) == 1 && rowAvail-flagsRowW-10 >= 120 {
			hl.flagsOnRow1 = true
			hl.flagsPL = rowPL
			hl.nameAvail = rowAvail - flagsRowW - 10
		} else {
			subAvail := rightOffset - startOffset
			if subAvail < 120 {
				subAvail = cardW - startOffset - 16
			}
			hl.flagsPL = layoutPills(flagPills, subAvail, 6)
			if hl.flagsPL.height > 0 {
				hl.extraFlagH = hl.flagsPL.height + 4
			}
		}
	}

	hl.nameTextW = rawNameW
	if hl.nameTextW > hl.nameAvail {
		hl.nameTextW = hl.nameAvail
	}
	return hl
}

func skillPillExtra(iconCount int) float64 {
	if iconCount <= 0 {
		return 36.0
	}
	return 20.0 + float64(iconCount)*16 + float64(iconCount-1)*3 + 3
}

func prepareWave(wb WaveBlock, cardW float64, p themePalette, iconIDs map[string]string) preparedWave {
	pillMaxW := skillPillMaxW(cardW)
	hl := layoutWaveHeader(wb, cardW, p)
	pw := preparedWave{wave: wb, pillMaxW: pillMaxW, headerInfo: hl}
	var shortPills []pillItem
	for _, sk := range wb.Skills {
		name := strings.TrimSpace(sk.Name)
		if name == "" {
			continue
		}
		bg, line, fg := skillTierPalette(sk.Tier, p)
		tier := sk.Tier
		if tier == "" || tier == "normal" {
			tier = ""
		}
		var refs []string
		for _, fn := range sk.Icons {
			if id := iconIDs[fn]; id != "" {
				refs = append(refs, id)
				if len(refs) == 2 {
					break
				}
			}
		}
		estW := textEm(name)*12.5 + skillPillExtra(len(refs))
		if estW > pillMaxW {
			pw.longRows = append(pw.longRows, wrapText(name, (pillMaxW-24)/12.5))
			continue
		}
		pi := pillItem{
			Text: name, Bg: bg, Line: line, Color: fg,
			FontSz: 12.5, Height: 27, Radius: 7,
		}
		if len(refs) > 0 {
			pi.IconRefs = refs
		} else if tier != "" {
			pi.Tier = tier
		} else {
			pi.Dot = p.Dim
		}
		shortPills = append(shortPills, pi)
	}
	pw.skillPL = layoutPills(shortPills, pillMaxW, 6)

	// Row1(26) + headerFlags + gap(10) + StatStrip(42) + bottom(14) + top(14) = 106 + extraFlagH
	h := 14.0 + 26.0 + hl.extraFlagH + 10.0 + 42.0 + 14.0
	if pw.skillPL.height > 0 || len(pw.longRows) > 0 {
		h += 10.0 + pw.skillPL.height
		if len(pw.longRows) > 0 {
			if pw.skillPL.height > 0 {
				h += 6
			}
			for i, lr := range pw.longRows {
				if i > 0 {
					h += 6 // 與 renderWaveCard 每列後的 sy += bh+6 對齊
				}
				h += float64(len(lr))*18.5 + 12
			}
		}
	}
	pw.h = h
	return pw
}

func renderWaveCard(b *strings.Builder, pw preparedWave, specID string, portraits map[int]string, x, y, cardW float64, stageAttr attrTheme, p themePalette) {
	wb := pw.wave
	waveAttr := attrPalette(wb.Attr, p.IsLight)
	if wb.Attr == "" {
		waveAttr = stageAttr
	}
	cardBg := p.Card
	cardLine := p.Line
	accentCol := waveAttr.Color
	if wb.IsBoss {
		cardBg = p.BossBg
		cardLine = p.CritLine
		accentCol = p.CritText
	}
	fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="14" fill="%s" stroke="%s"/>`,
		x, y, cardW, pw.h, cardBg, cardLine)
	if wb.IsBoss {
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="14" fill="url(#boss-wash-%s)"/>`,
			x, y, cardW, pw.h, specID)
	}
	// 左側屬性／BOSS 強調豎條
	fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="3.5" height="%.1f" rx="1.75" fill="%s"/>`,
		x+4, y+12, pw.h-24, accentCol)

	// 左側 68x68 敵人縮圖或幾何屬性徽章
	const thumbSz = 68.0
	thumbX := x + 16
	thumbY := y + 14
	if wb.CardID > 0 && portraits[wb.CardID] != "" {
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.0f" height="%.0f" rx="12" fill="%s"/>`,
			thumbX, thumbY, thumbSz, thumbSz, p.Well)
		fmt.Fprintf(b, `<use href="#wimg-%s-%d" x="%.1f" y="%.1f"/>`,
			specID, wb.CardID, thumbX, thumbY)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.0f" height="%.0f" rx="12" fill="none" stroke="%s" stroke-width="1.4"/>`,
			thumbX, thumbY, thumbSz, thumbSz, waveAttr.Line)
	} else {
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.0f" height="%.0f" rx="12" fill="%s" stroke="%s" stroke-width="1.4"/>`,
			thumbX, thumbY, thumbSz, thumbSz, waveAttr.Soft, waveAttr.Line)
		tcx, tcy := thumbX+thumbSz/2, thumbY+26
		fmt.Fprintf(b, `<g transform="translate(%.1f,%.1f) scale(1.6)">%s</g>`,
			tcx, tcy, renderMiniAttrIcon(0, 0, wb.Attr, waveAttr.Ink))
		lbl := wb.Label
		if lbl == "" {
			lbl = wb.Attr
		}
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="11" font-weight="700" fill="%s">%s</text>`,
			tcx, thumbY+55, monoStack, waveAttr.Ink, esc(lbl))
	}

	// Row 1（縮圖右側）: BOSS / R波次 / 屬性 / 敵人名稱 / 旗標 / 右側 CD 膠囊
	startX := thumbX + thumbSz + 14 // x + 98
	curX := startX
	rowY := y + 14
	rightEdge := x + cardW - 16

	if wb.CD != "" {
		cdLabel := "CD " + wb.CD
		cdBg, cdLine, cdFg := p.Well, p.LineStrong, p.Body
		if wb.CD == "1" {
			cdBg, cdLine, cdFg = p.SoftTagBg, p.SoftLine, p.SoftText
		}
		cw := textEm(cdLabel)*12 + 22
		cx := rightEdge - cw
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="26" rx="13" fill="%s" stroke="%s"/>`,
			cx, rowY, cw, cdBg, cdLine)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="12" font-weight="700" fill="%s">%s</text>`,
			cx+cw/2, rowY+17.5, monoStack, cdFg, esc(cdLabel))
		rightEdge = cx - 10
	}

	if wb.IsBoss {
		bw := 50.0
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="24" rx="6" fill="%s" stroke="%s"/>`,
			curX, rowY+1, bw, p.CritBg, p.CritLine)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="11" font-weight="700" fill="%s">BOSS</text>`,
			curX+bw/2, rowY+16.5, monoStack, p.CritText)
		curX += bw + 7
	}

	if wb.Label != "" {
		lw := textEm(wb.Label)*11.5 + 16
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="24" rx="6" fill="%s" stroke="%s"/>`,
			curX, rowY+1, lw, p.Well, p.LineStrong)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="11.5" font-weight="700" fill="%s">%s</text>`,
			curX+lw/2, rowY+16.5, monoStack, p.Text, esc(wb.Label))
		curX += lw + 7
	}

	if wb.Attr != "" {
		aw := 44.0
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="24" rx="6" fill="%s" stroke="%s"/>`,
			curX, rowY+1, aw, waveAttr.Soft, waveAttr.Line)
		b.WriteString(renderMiniAttrIcon(curX+13, rowY+13, wb.Attr, waveAttr.Ink))
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="12" font-weight="700" fill="%s">%s</text>`,
			curX+23, rowY+17, waveAttr.Ink, esc(wb.Attr))
		curX += aw + 8
	}

	hl := pw.headerInfo
	name := wb.EnemyName
	if name == "" {
		name = "未知敵人"
	}
	na := fitAttrs(name, 16, hl.nameAvail)
	fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="16" font-weight="700" fill="%s"%s>%s</text>`,
		curX, rowY+18, p.Text, na, esc(name))
	if hl.flagsPL.height > 0 {
		if hl.flagsOnRow1 {
			fx := curX + hl.nameTextW + 10
			renderPillRows(b, fx, rowY+2, hl.flagsPL, 6, p)
		} else {
			renderPillRows(b, startX, rowY+28, hl.flagsPL, 6, p)
		}
	}

	// Row 2（縮圖右側）: 雙行 4 欄對齊戰術數值條（HP | ATK | DEF | 備註）— 依卡片寬度等比切欄
	stripY := rowY + 34 + hl.extraFlagH
	stripW := cardW - (startX - x) - 16
	fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="42" rx="9" fill="%s" stroke="%s"/>`,
		startX, stripY, stripW, p.Well, p.Line)

	hpVal := orDash(wb.HP)
	atkVal := orDash(wb.ATK)
	defVal := orDash(wb.DEF)
	noteVal := orDash(wb.Note)

	usableW := stripW - 68.0
	w0 := usableW * 0.305
	w1 := usableW * 0.195
	w2 := usableW * 0.220
	w3 := usableW - w0 - w1 - w2
	c0x := startX + 14
	c1x := c0x + w0 + 14
	c2x := c1x + w1 + 14
	c3x := c2x + w2 + 14

	cols := []struct {
		x     float64
		w     float64
		label string
		val   string
		color string
	}{
		{c0x, w0, "HP", hpVal, p.Text},
		{c1x, w1, "ATK", atkVal, p.CritText},
		{c2x, w2, "DEF", defVal, p.Body},
		{c3x, w3, "備註", noteVal, p.Muted},
	}
	for i, c := range cols {
		if i > 0 {
			fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s"/>`,
				c.x-10, stripY+8, c.x-10, stripY+34, p.Line)
		}
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="10.5" font-weight="600" fill="%s">%s</text>`,
			c.x, stripY+14, monoStack, p.Dim, esc(c.label))
		fa := fitAttrs(c.val, 13.5, c.w)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="13.5" font-weight="700" fill="%s"%s>%s</text>`,
			c.x, stripY+33, monoStack, c.color, fa, esc(c.val))
	}

	// Row 3: 敵技威脅分級膠囊（展開於縮圖與數值條下方全寬）
	if pw.skillPL.height > 0 || len(pw.longRows) > 0 {
		sy := stripY + 52
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="38" height="22" rx="6" fill="%s" stroke="%s"/>`,
			x+16, sy+2, p.Well, p.Line)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="11.5" font-weight="700" fill="%s">敵技</text>`,
			x+35, sy+17, p.Muted)
		if pw.skillPL.height > 0 {
			renderPillRows(b, x+62, sy, pw.skillPL, 6, p)
			sy += pw.skillPL.height + 6
		}
		for _, lr := range pw.longRows {
			bh := float64(len(lr))*18.5 + 12
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="8" fill="%s" stroke="%s"/>`,
				x+62, sy, pw.pillMaxW, bh, p.SoftTagBg, p.SoftLine)
			fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="2.5" stroke-linecap="round"/>`,
				x+66, sy+8, x+66, sy+bh-8, p.SoftText)
			for i, l := range lr {
				fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="12.5" fill="%s">%s</text>`,
					x+76, sy+18+float64(i)*18.5, p.SoftText, esc(l))
			}
			sy += bh + 6
		}
	}
}

func orDash(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "—"
	}
	return s
}

func renderExtrasGrid(b *strings.Builder, extras []ExtraList, startY float64, lay canvasLayout, attr attrTheme, p themePalette) float64 {
	if len(extras) == 0 {
		return startY
	}
	blocks := make([]Block, 0, len(extras))
	for _, ex := range extras {
		span := 1
		if len(extras) == 1 {
			span = 2
		}
		blocks = append(blocks, Block{
			Tag:   ex.Tag,
			Title: ex.Title,
			Tone:  ex.Tone,
			Lines: ex.Items,
			Span:  span,
		})
	}
	placed, endY := layoutBlocks(blocks, startY, lay)
	for _, pb := range placed {
		renderBlockCard(b, pb.pb, pb.x, pb.y, attr, p)
	}
	return endY
}
