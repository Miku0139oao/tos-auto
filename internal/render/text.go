package render

import (
	"fmt"
	"html"
	"strings"
)

const (
	fontStack = "'Noto Sans TC','IBM Plex Sans','Microsoft JhengHei','PingFang TC','Heiti TC',sans-serif"
	monoStack = "'JetBrains Mono','Cascadia Mono','Consolas',ui-monospace,monospace"
)

// esc 跳脫 XML 文字節點與屬性值；XML 1.0 不允許的控制字元（\x00–\x08、\x0B、
// \x0C、\x0E–\x1F、U+FFFE、U+FFFF）換成 U+FFFD，避免一個壞字元讓整份 SVG
// 無法解析（比照 internal/ogcard/ogcard.go 的 esc）。
func esc(s string) string {
	return html.EscapeString(strings.Map(func(r rune) rune {
		if r == 0xFFFE || r == 0xFFFF || (r < 0x20 && r != '\t' && r != '\n' && r != '\r') {
			return '\uFFFD'
		}
		return r
	}, s))
}

// runeEm 估算字元寬度（em）：ASCII 字母約 0.58、空白 0.33、全形／中文 1.0。
func runeEm(r rune) float64 {
	switch {
	case r == ' ':
		return 0.33
	case r < 128:
		return 0.58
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
	if maxEm < 4 {
		maxEm = 4
	}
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
			if curW+w > maxEm && cur.Len() > 0 && !isTrailingPunct(tok) {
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

func isTrailingPunct(tok string) bool {
	switch tok {
	case "）", ")", "」", "』", "】", "。", "，", "、", "；", "：", "！", "？":
		return true
	default:
		return false
	}
}

// ReflowSkillText 把維基技能說明的窄欄硬斷行（每 ~12 字就換行）依語意重新合併，
// 保留條列（I./II./⇒/◆/⓵/•）、標題行（如「1 回合內」）與句末標點的分段，
// 讓較寬的圖卡區塊可以自然舒展、不再垂直拉得過長。
func ReflowSkillText(raw string) []string {
	rawLines := strings.Split(strings.ReplaceAll(raw, "\r", ""), "\n")
	var out []string
	var cur strings.Builder
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}
	for _, ln := range rawLines {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			flush()
			continue
		}
		if cur.Len() == 0 {
			cur.WriteString(ln)
			continue
		}
		prev := cur.String()
		if startsClause(ln) || endsSentence(prev) || isTimingHeader(prev) {
			flush()
			cur.WriteString(ln)
			continue
		}
		if needsJoinSpace(prev, ln) {
			cur.WriteByte(' ')
		}
		cur.WriteString(ln)
	}
	flush()
	return out
}

func startsClause(s string) bool {
	prefixes := []string{
		"I.", "II.", "III.", "IV.", "V.", "VI.", "VII.", "VIII.", "IX.", "X.", "XI.", "XII.",
		"I．", "II．", "III．", "IV．", "V．", "VI．",
		"⇒", "◆", "●", "•", "・", "▋", "※", "★", "⓵", "⓶", "⓷", "⓸", "⓹", "⓺",
		"Lv.", "└", "【",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	if len(s) >= 2 && s[0] >= '0' && s[0] <= '9' && (s[1] == '.' || s[1] == ')') {
		return true
	}
	if strings.HasSuffix(s, "回合內") && len([]rune(s)) <= 10 {
		return true
	}
	return false
}

func endsSentence(s string) bool {
	for _, suf := range []string{"。", "：", ":", "！", "？", "；"} {
		if strings.HasSuffix(s, suf) {
			return true
		}
	}
	return false
}

func isTimingHeader(s string) bool {
	return strings.HasSuffix(s, "回合內") && len([]rune(s)) <= 10
}

func needsJoinSpace(prev, next string) bool {
	if prev == "" || next == "" {
		return false
	}
	last := rune(prev[len(prev)-1])
	first := rune(next[0])
	return prev[len(prev)-1] < 128 && next[0] < 128 && last != '(' && first != ')' && first != ',' && first != '.'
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
