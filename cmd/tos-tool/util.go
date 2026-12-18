package main

import "strings"

// splitCSV 將逗號分隔的清單字串拆成去空白、去掉空項的清單。
func splitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
