package parser

import "encoding/json"

// JSONList 解析 JSON 字串陣列；解析失敗回傳 nil。
// 用於讀回 db 中以 JSON 字串儲存的字串清單欄位。
func JSONList(s string) []string {
	var out []string
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	return out
}
