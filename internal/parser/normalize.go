package parser

import (
	"html"
	"regexp"
	"strings"
)

var (
	reBr        = regexp.MustCompile(`(?i)<br\s*/?>`)
	reTag       = regexp.MustCompile(`<[^>]+>`)
	reBold      = regexp.MustCompile(`'{2,5}`)
	reSpaces    = regexp.MustCompile(`[ \t\x{00A0}]+`)
	reLinkFile  = regexp.MustCompile(`\[\[(?:File|檔案|Image|圖像):[^\]\[]*\]\]`)
	reLinkPiped = regexp.MustCompile(`\[\[[^\]\[]*\|([^\]\[]*)\]\]`)
	reLinkPlain = regexp.MustCompile(`\[\[([^\]\[]*)\]\]`)
	reExtLink   = regexp.MustCompile(`\[(?:https?:)?//[^\s\]]+\s+([^\]]*)\]`)
	reEmptyPar  = regexp.MustCompile(`\(\s*\)|（\s*）`)
)

// NormalizeWikiText 將維基原始文字正規化為純文字，供顯示、全文索引與標籤比對使用：
//
//   - <br> 轉為換行，其餘 HTML 標籤移除；
//   - [[目標|顯示文字]] 保留顯示文字，[[目標]] 保留目標，File/Image 連結整段移除；
//   - 外部連結 [http://… 文字] 保留文字；
//   - 巢狀模板 {{模板|參數}} 以其位置參數串接（例：{{初始CD|2}} → 2）；
//   - 去除粗體/斜體單引號、解碼 HTML entity、壓縮空白與空行。
func NormalizeWikiText(s string) string {
	s = html.UnescapeString(s) // 先解碼，讓 &lt;br&gt; 之類的實體也能被後續規則處理
	s = reBr.ReplaceAllString(s, "\n")
	s = renderTemplates(s)
	s = reLinkFile.ReplaceAllString(s, "")
	s = reLinkPiped.ReplaceAllString(s, "$1")
	s = reLinkPlain.ReplaceAllStringFunc(s, normalizePlainLink)
	s = reExtLink.ReplaceAllString(s, "$1")
	s = reTag.ReplaceAllString(s, "")
	s = reBold.ReplaceAllString(s, "")
	s = reEmptyPar.ReplaceAllString(s, "")

	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimSpace(reSpaces.ReplaceAllString(ln, " "))
		if ln == "" && len(out) > 0 && out[len(out)-1] == "" {
			continue // 合併連續空行
		}
		out = append(out, ln)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// renderTemplates 掃描字串中所有「最外層」的 {{…}}，替換為其位置參數的渲染結果。
// 未閉合的 {{ 原樣保留。
func renderTemplates(s string) string {
	var b strings.Builder
	i := 0
	for i < len(s) {
		start := strings.Index(s[i:], "{{")
		if start < 0 {
			b.WriteString(s[i:])
			break
		}
		start += i
		b.WriteString(s[i:start])
		end := MatchBraces(s, start)
		if end < 0 {
			// 未閉合：原樣輸出剩餘部分
			b.WriteString(s[start:])
			break
		}
		b.WriteString(renderTemplateCall(s[start+2 : end-2]))
		i = end
	}
	return b.String()
}

// matchBraces 從 s[start:]（起點為 "{{"）找出對應的 "}}"，回傳結尾後一位索引；失敗回傳 -1。
func MatchBraces(s string, start int) int {
	depth := 0
	for i := start; i < len(s); i++ {
		if i+1 < len(s) && s[i] == '{' && s[i+1] == '{' {
			depth++
			i++
			continue
		}
		if i+1 < len(s) && s[i] == '}' && s[i+1] == '}' {
			depth--
			i++
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

// renderTemplateCall 渲染單一 {{…}} 的內容：丟棄模板名與具名參數，串接位置參數。
func renderTemplateCall(inner string) string {
	parts := SplitParams(inner)
	if len(parts) <= 1 {
		return ""
	}
	var b strings.Builder
	for _, p := range parts[1:] {
		if IsNamedParam(p) {
			continue // 具名參數多為樣式/分類控制，略過
		}
		b.WriteString(renderTemplates(p))
	}
	return b.String()
}

// splitParams 依「深度 0 的 |」切分模板參數。
func SplitParams(s string) []string {
	var parts []string
	depthCurly, depthSquare := 0, 0
	last := 0
	for i := 0; i < len(s); i++ {
		switch {
		case i+1 < len(s) && s[i] == '{' && s[i+1] == '{':
			depthCurly++
			i++
		case i+1 < len(s) && s[i] == '}' && s[i+1] == '}':
			if depthCurly > 0 {
				depthCurly--
			}
			i++
		case i+1 < len(s) && s[i] == '[' && s[i+1] == '[':
			depthSquare++
			i++
		case i+1 < len(s) && s[i] == ']' && s[i+1] == ']':
			if depthSquare > 0 {
				depthSquare--
			}
			i++
		case s[i] == '|' && depthCurly == 0 && depthSquare == 0:
			parts = append(parts, s[last:i])
			last = i + 1
		}
	}
	parts = append(parts, s[last:])
	return parts
}

// isNamedParam 判斷參數是否為 k=v 形式（k 不含空白，值可含 '='）。
func IsNamedParam(p string) bool {
	eq := strings.IndexByte(p, '=')
	if eq <= 0 {
		return false
	}
	key := strings.TrimSpace(p[:eq])
	if key == "" {
		return false
	}
	for _, r := range key {
		if r == ' ' || r == '\n' || r == '\t' || r == '[' || r == ']' || r == '{' || r == '}' {
			return false
		}
	}
	return true
}

// normalizePlainLink 將 [[目標#段落]] 正規化為「目標」（去除段落錨點）。
func normalizePlainLink(m string) string {
	inner := m[2 : len(m)-2]
	if i := strings.IndexByte(inner, '#'); i >= 0 {
		inner = inner[:i]
	}
	return inner
}

// TrimAttr 將屬性參數正規化："水"→"水"、""→""，其餘未知值原樣回傳。
func TrimAttr(attr string) string {
	attr = strings.TrimSpace(attr)
	switch attr {
	case "水", "火", "木", "光", "暗", "無", "全":
		return attr
	}
	return attr
}
