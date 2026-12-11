package render

import (
	"fmt"
	"strings"
)

const (
	canvasW  = 900
	padding  = 32
	contentW = canvasW - 2*padding // 836
	colGap   = 16
	halfW    = (contentW - colGap) / 2 // 410
	bodySize = 15.0
	bodyLH   = 22.5
	subSize  = 13.0
	subLH    = 19.0
	chipSize = 13.0
	chipH    = 30.0
	chipGap  = 8.0
)

type pillItem struct {
	Text   string
	Bg     string
	Line   string
	Color  string
	Mono   bool
	Attr   string // 若非空，左側畫小屬性圖示
	Dot    string // 若非空，左側畫 6px 色點
	FontSz float64
	Height float64
	Radius float64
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
		if it.Attr != "" {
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
			if it.Attr != "" {
				b.WriteString(renderMiniAttrIcon(x+14, y+it.Height/2, it.Attr, color))
				tx = x + 24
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
	text   string
	indent float64
	accent bool
	muted  bool
}

type preparedItem struct {
	badge   string
	heading string
	meta    string
	lines   []preparedLine
	sub     []string
}

type preparedBlock struct {
	block   Block
	w       float64
	hasHead bool
	lines   []preparedLine
	items   []preparedItem
	h       float64
}

func prepareBlock(blk Block, w float64) preparedBlock {
	pb := preparedBlock{
		block:   blk,
		w:       w,
		hasHead: blk.Tag != "" || blk.Title != "" || blk.Meta != "",
	}
	innerW := w - 40
	if len(blk.Items) > 0 {
		for _, it := range blk.Items {
			pi := preparedItem{
				badge:   strings.TrimSpace(it.Badge),
				heading: strings.TrimSpace(it.Heading),
				meta:    strings.TrimSpace(it.Meta),
			}
			for _, ln := range it.Lines {
				pi.lines = append(pi.lines, wrapBlockLine(ln, innerW)...)
			}
			if it.Sub != "" {
				for _, sl := range wrapText(it.Sub, innerW/subSize) {
					pi.sub = append(pi.sub, sl)
				}
			}
			pb.items = append(pb.items, pi)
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
		h = 46.0 + 14.0
	}
	if len(pb.items) > 0 {
		for idx, pi := range pb.items {
			if idx > 0 {
				h += 12
			}
			if pi.badge != "" || pi.heading != "" || pi.meta != "" {
				h += 24
			}
			h += float64(len(pi.lines)) * bodyLH
			if len(pi.sub) > 0 {
				h += 3 + float64(len(pi.sub))*subLH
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
	h += 18.0
	pb.h = h
	return pb
}

func wrapBlockLine(ln string, innerW float64) []preparedLine {
	ln = strings.TrimSpace(ln)
	if ln == "" {
		return []preparedLine{{text: ""}}
	}
	indent := 0.0
	accent := false
	muted := false
	switch {
	case strings.HasPrefix(ln, "⇒"):
		indent = 12
		accent = true
	case strings.HasPrefix(ln, "⓵"), strings.HasPrefix(ln, "⓶"), strings.HasPrefix(ln, "⓷"), strings.HasPrefix(ln, "⓸"), strings.HasPrefix(ln, "⓹"):
		indent = 12
	case strings.HasPrefix(ln, "例："):
		muted = true
	}
	wrapped := wrapText(ln, (innerW-indent)/bodySize)
	out := make([]preparedLine, 0, len(wrapped))
	for i, w := range wrapped {
		lineIndent := indent
		if i > 0 && indent > 0 {
			lineIndent = indent + 14
		}
		out = append(out, preparedLine{
			text:   w,
			indent: lineIndent,
			accent: accent && i == 0,
			muted:  muted,
		})
	}
	return out
}

type placedBlock struct {
	pb   preparedBlock
	x, y float64
}

// layoutBlocks 把 Blocks 依 Span 排成平衡的雙欄（Span==2 佔滿整列，其餘左右交錯配對）。
func layoutBlocks(blocks []Block, startY float64) ([]placedBlock, float64) {
	var placed []placedBlock
	y := startY
	var pending []Block

	flushPair := func() {
		if len(pending) == 0 {
			return
		}
		if len(pending) == 1 {
			pb := prepareBlock(pending[0], contentW)
			placed = append(placed, placedBlock{pb: pb, x: padding, y: y})
			y += pb.h + colGap
			pending = nil
			return
		}
		leftY := y
		rightY := y
		for _, blk := range pending {
			if leftY <= rightY {
				pb := prepareBlock(blk, halfW)
				placed = append(placed, placedBlock{pb: pb, x: padding, y: leftY})
				leftY += pb.h + colGap
			} else {
				pb := prepareBlock(blk, halfW)
				placed = append(placed, placedBlock{pb: pb, x: padding + halfW + colGap, y: rightY})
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
		if blk.Span == 2 {
			flushPair()
			pb := prepareBlock(blk, contentW)
			placed = append(placed, placedBlock{pb: pb, x: padding, y: y})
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
		tx := x + 20
		rightEdge := x + pb.w - 20
		if pb.block.Meta != "" {
			mw := textEm(pb.block.Meta)*11.5 + 18
			mx := rightEdge - mw
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="22" rx="6" fill="%s" stroke="%s"/>`,
				mx, y+12, mw, p.Well, p.LineStrong)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="11.5" font-weight="600" fill="%s">%s</text>`,
				mx+mw/2, y+27, monoStack, attr.Ink, esc(pb.block.Meta))
			rightEdge = mx - 10
		}
		if pb.block.Tag != "" {
			tw := textEm(pb.block.Tag)*11.5 + 18
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="22" rx="6" fill="%s" stroke="%s"/>`,
				tx, y+12, tw, t.TagBg, t.TagLine)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="11.5" font-weight="600" fill="%s">%s</text>`,
				tx+tw/2, y+27, t.TagText, esc(pb.block.Tag))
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
		fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s"/>`,
			x+20, y+46, x+pb.w-20, y+46, p.Line)
		curY = y + 60
	}

	innerW := pb.w - 40
	if len(pb.items) > 0 {
		for idx, pi := range pb.items {
			if idx > 0 {
				fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-opacity="0.7"/>`,
					x+20, curY-2, x+pb.w-20, curY-2, p.Line)
				curY += 6
			}
			if pi.badge != "" || pi.heading != "" || pi.meta != "" {
				hx := x + 20
				rightEdge := x + pb.w - 20
				if pi.meta != "" {
					mw := textEm(pi.meta)*11 + 14
					mx := rightEdge - mw
					fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="end" font-family="%s" font-size="11.5" fill="%s">%s</text>`,
						rightEdge, curY+14, monoStack, p.Dim, esc(pi.meta))
					rightEdge = mx - 8
				}
				if pi.badge != "" {
					bw := textEm(pi.badge)*11 + 14
					fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="20" rx="5" fill="%s" stroke="%s"/>`,
						hx, curY, bw, t.TagBg, t.TagLine)
					fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="11" font-weight="600" fill="%s">%s</text>`,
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
				renderPreparedLine(b, x+20, curY, ln, pb.block.Tone == "muted", attr, p)
				curY += bodyLH
			}
			if len(pi.sub) > 0 {
				curY += 3
				for _, sl := range pi.sub {
					fa := fitAttrs(sl, subSize, innerW)
					fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="%.1f" fill="%s"%s>%s</text>`,
						x+20, curY+13, subSize, p.Muted, fa, esc(sl))
					curY += subLH
				}
			}
			curY += 6
		}
		return
	}

	for _, ln := range pb.lines {
		if ln.text == "" {
			curY += 8
			continue
		}
		renderPreparedLine(b, x+20, curY, ln, pb.block.Tone == "muted", attr, p)
		curY += bodyLH
	}
}

func renderPreparedLine(b *strings.Builder, x0, y float64, ln preparedLine, blockMuted bool, attr attrTheme, p themePalette) {
	fill := p.Body
	if blockMuted || ln.muted {
		fill = p.Muted
	}
	if ln.accent {
		if strings.HasPrefix(ln.text, "⇒") {
			rest := strings.TrimPrefix(ln.text, "⇒")
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="%.1f" fill="%s"><tspan fill="%s" font-weight="700">⇒</tspan>%s</text>`,
				x0+ln.indent, y+bodySize, bodySize, fill, attr.Ink, esc(rest))
			return
		}
	}
	fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="%.1f" fill="%s">%s</text>`,
		x0+ln.indent, y+bodySize, bodySize, fill, esc(ln.text))
}

// ───────────────────────── 關卡波次卡片 ─────────────────────────

type preparedWave struct {
	wave     WaveBlock
	skillPL  pillLayout
	longRows [][]string
	h        float64
}

func prepareWave(wb WaveBlock, p themePalette) preparedWave {
	pw := preparedWave{wave: wb}
	var shortPills []pillItem
	for _, sk := range wb.Skills {
		name := strings.TrimSpace(sk.Name)
		if name == "" {
			continue
		}
		bg, line, fg := skillTierPalette(sk.Tier, p)
		dot := ""
		switch sk.Tier {
		case "critical":
			dot = "#ef4444"
		case "shield":
			dot = "#6366f1"
		case "hazard":
			dot = "#f59e0b"
		}
		estW := textEm(name)*12.5 + 34
		if estW > 750 {
			pw.longRows = append(pw.longRows, wrapText(name, 730/12.5))
			continue
		}
		shortPills = append(shortPills, pillItem{
			Text: name, Bg: bg, Line: line, Color: fg, Dot: dot,
			FontSz: 12.5, Height: 26, Radius: 7,
		})
	}
	pw.skillPL = layoutPills(shortPills, 754, 6)

	h := 14.0 + 26.0 + 10.0 + 32.0 + 14.0
	if pw.skillPL.height > 0 || len(pw.longRows) > 0 {
		h += 10.0 + pw.skillPL.height
		if len(pw.longRows) > 0 {
			if pw.skillPL.height > 0 {
				h += 6
			}
			for _, lr := range pw.longRows {
				h += float64(len(lr))*18 + 10
			}
		}
	}
	pw.h = h
	return pw
}

func renderWaveCard(b *strings.Builder, pw preparedWave, specID string, portraits map[int]string, x, y float64, stageAttr attrTheme, p themePalette) {
	wb := pw.wave
	waveAttr := attrPalette(wb.Attr, p.IsLight)
	if wb.Attr == "" {
		waveAttr = stageAttr
	}
	cardBg := p.Card
	cardLine := p.Line
	if wb.IsBoss {
		cardBg = p.BossBg
		cardLine = waveAttr.Line
	}
	fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="12" fill="%s" stroke="%s"/>`,
		x, y, float64(contentW), pw.h, cardBg, cardLine)

	// 左側 66x66 敵人縮圖或幾何屬性徽章
	const thumbSz = 66.0
	thumbX := x + 14
	thumbY := y + 14
	if wb.CardID > 0 && portraits[wb.CardID] != "" {
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.0f" height="%.0f" rx="10" fill="%s"/>`,
			thumbX, thumbY, thumbSz, thumbSz, p.Well)
		fmt.Fprintf(b, `<use href="#wimg-%s-%d" x="%.1f" y="%.1f"/>`,
			specID, wb.CardID, thumbX, thumbY)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.0f" height="%.0f" rx="10" fill="none" stroke="%s" stroke-width="1.2"/>`,
			thumbX, thumbY, thumbSz, thumbSz, waveAttr.Line)
	} else {
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.0f" height="%.0f" rx="10" fill="%s" stroke="%s" stroke-width="1.2"/>`,
			thumbX, thumbY, thumbSz, thumbSz, waveAttr.Soft, waveAttr.Line)
		tcx, tcy := thumbX+thumbSz/2, thumbY+26
		fmt.Fprintf(b, `<g transform="translate(%.1f,%.1f) scale(1.6)">%s</g>`,
			tcx, tcy, renderMiniAttrIcon(0, 0, wb.Attr, waveAttr.Ink))
		lbl := wb.Label
		if lbl == "" {
			lbl = wb.Attr
		}
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="11" font-weight="600" fill="%s">%s</text>`,
			tcx, thumbY+54, monoStack, waveAttr.Ink, esc(lbl))
	}

	// Row 1（縮圖右側）: 波次徽章 + 屬性 + 敵人名稱 + 旗標 + 右側 CD 膠囊
	startX := thumbX + thumbSz + 14 // x + 94
	curX := startX
	rowY := y + 14
	rightEdge := x + float64(contentW) - 14

	if wb.CD != "" {
		cdLabel := "CD " + wb.CD
		cdBg, cdLine, cdFg := p.Well, p.LineStrong, p.Body
		if wb.CD == "1" {
			cdBg, cdLine, cdFg = p.SoftTagBg, p.SoftLine, p.SoftText
		}
		cw := textEm(cdLabel)*12 + 20
		cx := rightEdge - cw
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="26" rx="13" fill="%s" stroke="%s"/>`,
			cx, rowY, cw, cdBg, cdLine)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="12" font-weight="700" fill="%s">%s</text>`,
			cx+cw/2, rowY+17.5, monoStack, cdFg, esc(cdLabel))
		rightEdge = cx - 10
	}

	if wb.IsBoss {
		bw := 48.0
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="24" rx="6" fill="%s" stroke="%s"/>`,
			curX, rowY+1, bw, p.CritBg, p.CritLine)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="11" font-weight="700" fill="%s">BOSS</text>`,
			curX+bw/2, rowY+16.5, monoStack, p.CritText)
		curX += bw + 8
	}

	if wb.Label != "" {
		lw := textEm(wb.Label)*11.5 + 16
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="24" rx="6" fill="%s" stroke="%s"/>`,
			curX, rowY+1, lw, p.Well, p.LineStrong)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="11.5" font-weight="600" fill="%s">%s</text>`,
			curX+lw/2, rowY+16.5, monoStack, p.Muted, esc(wb.Label))
		curX += lw + 8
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

	var flagPills []pillItem
	for _, fl := range wb.Flags {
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
		flagPills = append(flagPills, pillItem{Text: fl, Bg: bg, Line: ln, Color: fg, FontSz: 11, Height: 22, Radius: 6})
	}
	flagsTotalW := 0.0
	for _, fp := range flagPills {
		flagsTotalW += textEm(fp.Text)*11 + 18 + 6
	}
	nameAvail := rightEdge - curX - flagsTotalW
	if nameAvail < 160 {
		nameAvail = rightEdge - curX
	}
	name := wb.EnemyName
	if name == "" {
		name = "未知敵人"
	}
	na := fitAttrs(name, 16, nameAvail)
	fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="16" font-weight="700" fill="%s"%s>%s</text>`,
		curX, rowY+18, p.Text, na, esc(name))
	nameW := textEm(name) * 16
	if nameW > nameAvail {
		nameW = nameAvail
	}
	if len(flagPills) > 0 && curX+nameW+10+flagsTotalW <= rightEdge+6 {
		fx := curX + nameW + 10
		fpl := layoutPills(flagPills, rightEdge-fx+6, 6)
		renderPillRows(b, fx, rowY+2, fpl, 6, p)
	}

	// Row 2（縮圖右側）: 4 欄對齊數值條（HP | ATK | DEF | 備註）
	stripY := rowY + 34
	stripW := float64(contentW) - 14 - thumbSz - 14 - 14 // 728
	fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="32" rx="8" fill="%s" stroke="%s"/>`,
		startX, stripY, stripW, p.Well, p.Line)

	hpVal := orDash(wb.HP)
	atkVal := orDash(wb.ATK)
	defVal := orDash(wb.DEF)
	noteVal := orDash(wb.Note)

	cols := []struct {
		x     float64
		w     float64
		label string
		val   string
		color string
	}{
		{startX + 12, 198, "HP", hpVal, p.Text},
		{startX + 222, 148, "ATK", atkVal, p.CritText},
		{startX + 382, 138, "DEF", defVal, p.Body},
		{startX + 532, 184, "備註", noteVal, p.Muted},
	}
	for i, c := range cols {
		if i > 0 {
			fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s"/>`,
				c.x-10, stripY+7, c.x-10, stripY+25, p.Line)
		}
		txt := c.label + " " + c.val
		fa := fitAttrs(txt, 12.5, c.w)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="12.5"%s><tspan fill="%s" font-weight="500">%s </tspan><tspan fill="%s" font-weight="700">%s</tspan></text>`,
			c.x, stripY+20.5, monoStack, fa, p.Dim, esc(c.label), c.color, esc(c.val))
	}

	// Row 3: 敵技威脅分級膠囊（展開於縮圖與數值條下方全寬）
	if pw.skillPL.height > 0 || len(pw.longRows) > 0 {
		sy := stripY + 42
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="11.5" font-weight="600" fill="%s">敵技</text>`,
			x+16, sy+17, p.Dim)
		if pw.skillPL.height > 0 {
			renderPillRows(b, x+54, sy, pw.skillPL, 6, p)
			sy += pw.skillPL.height + 6
		}
		for _, lr := range pw.longRows {
			bh := float64(len(lr))*18 + 10
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="754" height="%.1f" rx="7" fill="%s" stroke="%s"/>`,
				x+54, sy, bh, p.SoftTagBg, p.SoftLine)
			for i, l := range lr {
				fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="12.5" fill="%s">%s</text>`,
					x+66, sy+17+float64(i)*18, p.SoftText, esc(l))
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

func renderExtrasGrid(b *strings.Builder, extras []ExtraList, startY float64, attr attrTheme, p themePalette) float64 {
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
	placed, endY := layoutBlocks(blocks, startY)
	for _, pb := range placed {
		renderBlockCard(b, pb.pb, pb.x, pb.y, attr, p)
	}
	return endY
}
