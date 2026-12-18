package mcp

import (
	"encoding/json"
	"unicode/utf8"
)

// MaxToolTextBytes 是單一工具輸出文字的上限（64 KiB）。
// 超過時在序列化「之前」做結構化截斷，保證送到 client 的 content 永遠是合法 JSON。
const MaxToolTextBytes = 64 * 1024

// MarshalToolResult 序列化工具輸出。
// 輸出超過 limit 時逐步縮減字串/陣列/物件大小，並在 payload 加上
// truncated=true 與 original_bytes（原始大小）。若縮到極限仍過大，
// 回傳僅含截斷說明的合法 JSON。第二、三個回傳值表示是否截斷與原始位元組數。
func MarshalToolResult(v any, limit int) (text string, truncated bool, origBytes int, err error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", false, 0, err
	}
	if len(raw) <= limit {
		return string(raw), false, len(raw), nil
	}
	orig := len(raw)

	// 先轉成 JSON 泛型結構（map/slice/string 等），pruneJSON 才能遞迴縮減。
	var generic any
	if jerr := json.Unmarshal(raw, &generic); jerr != nil {
		return fallbackTruncated(orig), true, orig, nil
	}

	steps := []struct{ strBytes, arrMax, mapMax int }{
		{8192, 50, 200},
		{2048, 20, 100},
		{512, 10, 50},
		{128, 5, 20},
	}
	for _, st := range steps {
		out := pruneJSON(generic, st.strBytes, st.arrMax, st.mapMax)
		if m, ok := out.(map[string]any); ok {
			m["truncated"] = true
			m["original_bytes"] = orig
		} else {
			out = map[string]any{"truncated": true, "original_bytes": orig, "data": out}
		}
		raw2, merr := json.Marshal(out)
		if merr != nil {
			return "", false, 0, merr
		}
		if len(raw2) <= limit {
			return string(raw2), true, orig, nil
		}
	}
	return fallbackTruncated(orig), true, orig, nil
}

func fallbackTruncated(orig int) string {
	b, _ := json.Marshal(map[string]any{
		"truncated":      true,
		"original_bytes": orig,
		"note":           "輸出過大且無法安全縮減，已省略內容；請縮小查詢範圍（例如降低 limit）。",
	})
	return string(b)
}

// pruneJSON 遞迴縮減 JSON 泛型結構：
// 字串截到 strBytes（UTF-8 邊界）並加省略號、陣列保留前 arrMax 筆、
// 物件保留 mapMax 個鍵（走訪順序不穩定，僅用於保命截斷）。
func pruneJSON(v any, strBytes, arrMax, mapMax int) any {
	switch x := v.(type) {
	case string:
		if len(x) <= strBytes {
			return x
		}
		b := []byte(x)[:strBytes]
		for len(b) > 0 && !utf8.Valid(b) {
			b = b[:len(b)-1]
		}
		return string(b) + "…"
	case []any:
		n := len(x)
		if n > arrMax {
			n = arrMax
		}
		out := make([]any, n)
		for i := 0; i < n; i++ {
			out[i] = pruneJSON(x[i], strBytes, arrMax, mapMax)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		count := 0
		for k, val := range x {
			if count >= mapMax {
				break
			}
			out[k] = pruneJSON(val, strBytes, arrMax, mapMax)
			count++
		}
		return out
	default:
		return v
	}
}
