package parser

import (
	"strings"
	"unicode"
)

// isCJK 判斷是否為漢字（含擴充 A 區）。神魔之塔文本以繁體中文為主。
func isCJK(r rune) bool {
	return (r >= 0x3400 && r <= 0x4DBF) || // CJK Ext A
		(r >= 0x4E00 && r <= 0x9FFF) || // CJK Unified
		(r >= 0xF900 && r <= 0xFAFF) // CJK Compatibility
}

// isWordRune 判斷是否為英數（保留「90%」的 90、「50倍」的 50 等 token）。
func isWordRune(r rune) bool {
	return r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

// tokenize 將文字切成 FTS token 清單：
//   - 漢字連續段：輸出每個單字 + 每個相鄰雙字（bigram）；
//   - 英數連續段：整段轉小寫作為一個 token；
//   - 其他字元（標點、空白、‧、· 等）：分隔。
//
// 單字 + 雙字的組合讓 1 字與 2 字以上的中文查詢都能以 AND 語意精確命中。
func tokenize(s string) []string {
	var tokens []string
	var han []rune
	var word []rune

	flushHan := func() {
		if len(han) == 0 {
			return
		}
		for i := range han {
			tokens = append(tokens, string(han[i]))
		}
		for i := 0; i+1 < len(han); i++ {
			tokens = append(tokens, string(han[i:i+2]))
		}
		han = han[:0]
	}
	flushWord := func() {
		if len(word) == 0 {
			return
		}
		tokens = append(tokens, strings.ToLower(string(word)))
		word = word[:0]
	}

	for _, r := range s {
		switch {
		case isCJK(r):
			flushWord()
			han = append(han, r)
		case isWordRune(r):
			flushHan()
			word = append(word, r)
		default:
			flushHan()
			flushWord()
		}
	}
	flushHan()
	flushWord()
	return tokens
}

// FTSTokens 回傳供 fts.tokens 欄位儲存的空白分隔 token 字串。
// 索引端與查詢端必須使用同一函式。
func FTSTokens(s string) string {
	return strings.Join(dedupe(tokenize(s)), " ")
}

// FTSQuery 將使用者查詢轉為 FTS5 MATCH 表達式。
// AND 版本包含全部單字與雙字 token（精確）；OR 退路只使用雙字以上的 token 與英文詞，
// 避免單字過度寬鬆（例如查「舊名」時，「名」不應命中文末任意含「名」的文件）。
// 若查詢只有單字，OR 版本才使用單字。回傳空字串表示查詢不含可索引字元。
func FTSQuery(q string) (andExpr, orExpr string) {
	all := dedupe(tokenize(q))
	if len(all) == 0 {
		return "", ""
	}
	quote := func(toks []string) string {
		quoted := make([]string, len(toks))
		for i, t := range toks {
			quoted[i] = `"` + t + `"`
		}
		return strings.Join(quoted, " AND ")
	}
	strong := make([]string, 0, len(all))
	for _, t := range all {
		r := []rune(t)
		if len(r) >= 2 {
			strong = append(strong, t)
		}
	}
	if len(strong) == 0 {
		strong = all
	}
	quotedOr := make([]string, len(strong))
	for i, t := range strong {
		quotedOr[i] = `"` + t + `"`
	}
	return quote(all), strings.Join(quotedOr, " OR ")
}

// dedupe 保序去重。
func dedupe(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, t := range in {
		if t == "" {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}
