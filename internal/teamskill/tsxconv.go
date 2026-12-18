// tos-tools monsterData.tsx（JS 資料字面量）→ JSON 轉換器。
//
// 檔案格式：`export const monsterData: IObject[] = [ ... ];`
// 內容是純資料字面量（單引號字串、反引號樣板字串、註解、尾逗號），本轉換器
// 以小型掃描器把它轉成標準 JSON，不執行任何程式碼（含 ${} 一律拒絕）。
package teamskill

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// ConvertMonsterData 將 monsterData.tsx 轉成 JSON 位元組。
func ConvertMonsterData(raw []byte) ([]byte, error) {
	return ConvertExportArray(raw, "monsterData")
}

// ConvertExportArray 將 tos-tools 的 `export const <marker>: IObject[] = [...]`
// 資料字面量轉成 JSON 位元組。marker 是資料名（如 "monsterData"、"craftData"），
// 掃描器以 `export const <marker>` 定位宣告，再取其後第一個陣列。
func ConvertExportArray(raw []byte, marker string) ([]byte, error) {
	if marker == "" {
		return nil, fmt.Errorf("marker 不可為空")
	}
	markerIdx := bytes.Index(raw, []byte("export const "+marker))
	if markerIdx < 0 {
		return nil, fmt.Errorf("找不到 %s 標記（格式可能已變更）", marker)
	}
	rest := raw[markerIdx:]
	eq := bytes.IndexByte(rest, '=')
	if eq < 0 {
		return nil, fmt.Errorf("找不到賦值符號（格式可能已變更）")
	}
	start := bytes.IndexByte(rest[eq:], '[')
	if start < 0 {
		return nil, fmt.Errorf("找不到資料陣列（格式可能已變更）")
	}
	i := markerIdx + eq + start

	p := &tsxParser{raw: raw, i: i}
	var out bytes.Buffer
	if err := p.convertArray(&out); err != nil {
		return nil, err
	}
	if !json.Valid(out.Bytes()) {
		return nil, fmt.Errorf("轉換結果不是合法 JSON（長度 %d）", out.Len())
	}
	return out.Bytes(), nil
}

type tsxParser struct {
	raw []byte
	i   int
}

// err 產生帶位置的錯誤。
func (p *tsxParser) err(format string, args ...any) error {
	line := bytes.Count(p.raw[:min(p.i, len(p.raw))], []byte{'\n'}) + 1
	return fmt.Errorf("第 %d 行: %s", line, fmt.Sprintf(format, args...))
}

// skipSpace 跳過空白與註解（// 與 /* */）。
func (p *tsxParser) skipSpace() error {
	for p.i < len(p.raw) {
		c := p.raw[p.i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			p.i++
		case c == '/' && p.i+1 < len(p.raw) && p.raw[p.i+1] == '/':
			p.i += 2
			for p.i < len(p.raw) && p.raw[p.i] != '\n' {
				p.i++
			}
		case c == '/' && p.i+1 < len(p.raw) && p.raw[p.i+1] == '*':
			rel := bytes.Index(p.raw[p.i+2:], []byte("*/"))
			if rel < 0 {
				return p.err("區塊註解未結束")
			}
			p.i += 2 + rel + 2
		default:
			return nil
		}
	}
	return nil
}

// convertArray 解析最外層陣列（行程結束時 i 指向結尾 ']' 之後）。
func (p *tsxParser) convertArray(out *bytes.Buffer) error {
	out.WriteByte('[')
	p.i++
	first := true      // 尚未寫出任何元素
	needComma := false // 上一個元素已寫出，下一個位置必須是逗號
	for {
		if err := p.skipSpace(); err != nil {
			return err
		}
		if p.i >= len(p.raw) {
			return p.err("陣列未結束")
		}
		if p.raw[p.i] == ']' {
			p.i++
			out.WriteByte(']')
			return nil
		}
		if needComma {
			if p.raw[p.i] != ',' {
				return p.err("缺少逗號")
			}
			p.i++
			if err := p.skipSpace(); err != nil {
				return err
			}
			if p.i >= len(p.raw) {
				return p.err("陣列未結束")
			}
			// 尾逗號：逗號後直接接結尾，不算省略元素。
			if p.raw[p.i] == ']' {
				p.i++
				out.WriteByte(']')
				return nil
			}
			needComma = false
		}
		// 省略元素（JS 稀疏陣列；實務上是被 /* */ 註解掉的元素）：輸出 null。
		if p.raw[p.i] == ',' {
			if !first {
				out.WriteByte(',')
			}
			out.WriteString("null")
			first = false
			p.i++
			continue
		}
		if !first {
			out.WriteByte(',')
		}
		if err := p.convertValue(out); err != nil {
			return err
		}
		first = false
		needComma = true
	}
}

// convertObject 解析物件（鍵必須是字串），略過結尾逗號。
func (p *tsxParser) convertObject(out *bytes.Buffer) error {
	out.WriteByte('{')
	p.i++
	first := true
	for {
		if err := p.skipSpace(); err != nil {
			return err
		}
		if p.i >= len(p.raw) {
			return p.err("物件未結束")
		}
		if p.raw[p.i] == '}' {
			p.i++
			out.WriteByte('}')
			return nil
		}
		if !first {
			if p.raw[p.i] != ',' {
				return p.err("缺少逗號")
			}
			p.i++
			if err := p.skipSpace(); err != nil {
				return err
			}
			if p.i >= len(p.raw) {
				return p.err("物件未結束")
			}
			// 尾逗號：逗號後直接接結尾。
			if p.raw[p.i] == '}' {
				p.i++
				out.WriteByte('}')
				return nil
			}
			out.WriteByte(',')
		}
		first = false
		kc := p.raw[p.i]
		if kc != '\'' && kc != '"' {
			return p.err("物件鍵不是字串")
		}
		key, err := p.parseQuoted(kc)
		if err != nil {
			return err
		}
		if err := writeJSONString(out, key); err != nil {
			return err
		}
		if err := p.skipSpace(); err != nil {
			return err
		}
		if p.i >= len(p.raw) || p.raw[p.i] != ':' {
			return p.err("物件鍵後缺少冒號")
		}
		out.WriteByte(':')
		p.i++
		if err := p.convertValue(out); err != nil {
			return err
		}
	}
}

// convertValue 解析一個值並輸出 JSON。
func (p *tsxParser) convertValue(out *bytes.Buffer) error {
	if err := p.skipSpace(); err != nil {
		return err
	}
	if p.i >= len(p.raw) {
		return p.err("資料提前結束")
	}
	c := p.raw[p.i]
	switch {
	case c == '[':
		return p.convertArray(out)
	case c == '{':
		return p.convertObject(out)
	case c == '\'' || c == '"':
		s, err := p.parseQuoted(c)
		if err != nil {
			return err
		}
		return writeJSONString(out, s)
	case c == '`':
		s, err := p.parseTemplate()
		if err != nil {
			return err
		}
		return writeJSONString(out, s)
	case c == '-' || (c >= '0' && c <= '9'):
		start := p.i
		for p.i < len(p.raw) && strings.ContainsRune("0123456789.eE+-", rune(p.raw[p.i])) {
			p.i++
		}
		out.Write(p.raw[start:p.i])
		return nil
	case isIdentStart(c):
		start := p.i
		for p.i < len(p.raw) && isIdentChar(p.raw[p.i]) {
			p.i++
		}
		word := string(p.raw[start:p.i])
		switch word {
		case "true", "false", "null":
			out.WriteString(word)
			return nil
		}
		return p.err("不支援的識別字 %q（資料格式可能已變更）", word)
	default:
		return p.err("未預期的字元 %q", c)
	}
}

// parseQuoted 解析 '...' 或 "..." 字串並解跳脫。
func (p *tsxParser) parseQuoted(quote byte) (string, error) {
	p.i++ // 開引號
	var b strings.Builder
	for p.i < len(p.raw) {
		c := p.raw[p.i]
		switch c {
		case quote:
			p.i++
			return b.String(), nil
		case '\n':
			return "", p.err("字串內出現未跳脫的換行")
		case '\\':
			if p.i+1 >= len(p.raw) {
				return "", p.err("跳脫序列未完成")
			}
			e := p.raw[p.i+1]
			p.i += 2
			switch e {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case 'u':
				if p.i+4 > len(p.raw) {
					return "", p.err("\\u 跳脫長度不足")
				}
				var r rune
				if _, err := fmt.Sscanf(string(p.raw[p.i:p.i+4]), "%04x", &r); err != nil {
					return "", p.err("\\u 跳脫無效")
				}
				p.i += 4
				b.WriteRune(r)
			default:
				// \' \" \\ 及未知跳脫：照字面輸出該字元。
				b.WriteByte(e)
			}
		default:
			b.WriteByte(c)
			p.i++
		}
	}
	return "", p.err("字串未結束")
}

// parseTemplate 解析反引號樣板字串（不允許 ${} 插值，避免執行任何程式碼）。
func (p *tsxParser) parseTemplate() (string, error) {
	p.i++ // 開反引號
	var b strings.Builder
	for p.i < len(p.raw) {
		c := p.raw[p.i]
		switch {
		case c == '`':
			p.i++
			return b.String(), nil
		case c == '\\' && p.i+1 < len(p.raw):
			e := p.raw[p.i+1]
			p.i += 2
			switch e {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			default:
				b.WriteByte(e)
			}
		case c == '$' && p.i+1 < len(p.raw) && p.raw[p.i+1] == '{':
			return "", p.err("樣板字串含 ${} 插值；為安全起見拒絕轉換")
		default:
			b.WriteByte(c)
			p.i++
		}
	}
	return "", p.err("樣板字串未結束")
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentChar(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

// writeJSONString 以 JSON 字串格式輸出（不轉義 HTML 字元，縮小輸出）。
func writeJSONString(out *bytes.Buffer, s string) error {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	out.Write(bytes.TrimSuffix(tmp.Bytes(), []byte{'\n'}))
	return nil
}
