// Package wiki 提供神魔之塔維基（MediaWiki API）的抓取與 wikitext 解析。
package wiki

import (
	"regexp"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/parser"
)

// Template 是解析後的單一模板呼叫，例如
// {{召喚獸|name = 莫莉|attr = 水}}。
type Template struct {
	Name   string  // 模板名稱（去首尾空白）
	Params []Param // 全部參數（位置與具名，依原始順序）
	Raw    string  // 原始文字（含 {{ }}）

	byKey map[string]string // 具名參數索引（名稱去空白）
}

// Param 是模板的一個參數。
type Param struct {
	Key   string // 具名參數名稱（已去空白）；位置參數為 ""
	Value string // 原始值（未渲染，可能含巢狀模板）
}

// Positional 回傳位置參數（不含模板名本身），值已去除首尾空白。
func (t *Template) Positional() []string {
	var out []string
	for _, p := range t.Params {
		if p.Key == "" {
			out = append(out, strings.TrimSpace(p.Value))
		}
	}
	return out
}

// Get 取具名參數的值（去首尾空白）；不存在回傳空字串。
func (t *Template) Get(key string) string {
	if t.byKey == nil {
		t.byKey = make(map[string]string, len(t.Params))
		for _, p := range t.Params {
			if p.Key != "" {
				t.byKey[p.Key] = p.Value
			}
		}
	}
	return strings.TrimSpace(t.byKey[key])
}

// GetDefault 取具名參數，空值時回傳預設值。
func (t *Template) GetDefault(key, def string) string {
	if v := t.Get(key); v != "" {
		return v
	}
	return def
}

// ParseTemplateBody 解析「名稱|參數...」形式的模板本體（不含最外層 {{ }}）。
func ParseTemplateBody(body, raw string) *Template {
	parts := parser.SplitParams(body)
	if len(parts) == 0 {
		return nil
	}
	t := &Template{Name: strings.TrimSpace(parts[0]), Raw: raw}
	for _, p := range parts[1:] {
		if parser.IsNamedParam(p) {
			eq := strings.IndexByte(p, '=')
			t.Params = append(t.Params, Param{
				Key:   strings.TrimSpace(p[:eq]),
				Value: p[eq+1:],
			})
		} else {
			t.Params = append(t.Params, Param{Value: p})
		}
	}
	return t
}

// ParseFirstTemplate 解析字串中第一個「最外層」的 {{...}} 模板。
// 常用於模板頁內容（Template:001 即 {{召喚獸|...}}）。找不到回傳 nil。
func ParseFirstTemplate(s string) *Template {
	start := strings.Index(s, "{{")
	if start < 0 {
		return nil
	}
	end := parser.MatchBraces(s, start)
	if end < 0 {
		return nil
	}
	return ParseTemplateBody(s[start+2:end-2], s[start:end])
}

// FindTemplates 回傳文字中所有「最外層」模板的原始字串（依出現順序）。
func FindTemplates(s string) []string {
	spans := FindTemplateSpans(s)
	out := make([]string, len(spans))
	for i, sp := range spans {
		out[i] = sp.Raw
	}
	return out
}

// TemplateSpan 是一個頂層模板在原文中的位置。
type TemplateSpan struct {
	Start, End int
	Raw        string
}

// FindTemplateSpans 回傳文字中所有「最外層」模板的位置（依出現順序）。
func FindTemplateSpans(s string) []TemplateSpan {
	var out []TemplateSpan
	for i := 0; i < len(s); {
		start := strings.Index(s[i:], "{{")
		if start < 0 {
			break
		}
		start += i
		end := parser.MatchBraces(s, start)
		if end < 0 {
			break
		}
		out = append(out, TemplateSpan{Start: start, End: end, Raw: s[start:end]})
		i = end
	}
	return out
}

// FindTemplatesNamed 回傳文字中指定名稱的所有模板（已解析），例如所有 {{關卡數據|…}}。
func FindTemplatesNamed(s, name string) []*Template {
	var out []*Template
	for _, raw := range FindTemplates(s) {
		t := ParseTemplateBody(raw[2:len(raw)-2], raw)
		if t != nil && t.Name == name {
			out = append(out, t)
		}
	}
	return out
}

// EachTemplate 依出現順序迭代文字中所有最頂層模板。
func EachTemplate(s string, fn func(*Template)) {
	for _, raw := range FindTemplates(s) {
		if t := ParseTemplateBody(raw[2:len(raw)-2], raw); t != nil {
			fn(t)
		}
	}
}

// StripComments 移除 wikitext 註解 <!-- … -->。
func StripComments(s string) string {
	for {
		start := strings.Index(s, "<!--")
		if start < 0 {
			return s
		}
		end := strings.Index(s[start+4:], "-->")
		if end < 0 {
			return s[:start]
		}
		s = s[:start] + s[start+4+end+3:]
	}
}

// StripNoInclude 移除 <noinclude>…</noinclude> 與 <includeonly> 標籤本身。
// 模板頁中的 noinclude 段（分類宣告等）對資料擷取無用。
func StripNoInclude(s string) string {
	for {
		start := strings.Index(strings.ToLower(s), "<noinclude>")
		if start < 0 {
			break
		}
		end := strings.Index(strings.ToLower(s[start:]), "</noinclude>")
		if end < 0 {
			s = s[:start]
			break
		}
		s = s[:start] + s[start+end+len("</noinclude>"):]
	}
	s = strings.ReplaceAll(s, "<includeonly>", "")
	s = strings.ReplaceAll(s, "</includeonly>", "")
	return s
}

// reNowiki 匹配 <nowiki>/<pre> 區塊（教學頁的範例 wikitext 不是真實資料）。
var reNowiki = regexp.MustCompile(`(?is)<(nowiki|pre)\b[^>]*>.*?</\s*(nowiki|pre)\s*>`)

// StripNowiki 移除 <nowiki>…</nowiki> 與 <pre>…</pre> 區塊。
func StripNowiki(s string) string {
	return reNowiki.ReplaceAllString(s, "")
}

// RenderText 將 wikitext 渲染為純文字（去除連結語法、模板、標籤）。
func RenderText(s string) string {
	return parser.NormalizeWikiText(s)
}
