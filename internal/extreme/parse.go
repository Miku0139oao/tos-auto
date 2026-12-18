// 標題與分頁文字的解析：系列編號、關卡名、頭目名、難度與月份。
package extreme

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// TitleHints 是從彙整串標題解析出的對位線索。
type TitleHints struct {
	Series      int      `json:"series,omitempty"`
	StageName   string   `json:"stage_name,omitempty"` // 『…』或「…」
	Category    string   `json:"category,omitempty"`   // 地獄級／夢魘級／災厄級／挑戰任務…
	BossNames   []string `json:"boss_names,omitempty"` // 方括號內的頭目名等關鍵詞
	Levels      []string `json:"levels,omitempty"`     // LV.10、Extra 1
	Year        int      `json:"year,omitempty"`
	Month       int      `json:"month,omitempty"`
	IsChallenge bool     `json:"is_challenge,omitempty"`
}

var (
	seriesRe       = regexp.MustCompile(`#(\d+)`)
	stageNameRe    = regexp.MustCompile(`『([^』]+)』`)
	stageNameAltRe = regexp.MustCompile(`「([^」]+)」`)
	bracketRe      = regexp.MustCompile(`[\[［]([^\]］]*)[\]］]`)
	levelRe        = regexp.MustCompile(`(?i)LV\.?\s*(\d+)`)
	exLevelRe      = regexp.MustCompile(`(?i)EX\.?\s*(\d+)`)
	extraLevelRe   = regexp.MustCompile(`(?i)EXTRA\.?\s*(\d+)`)
	monthRe        = regexp.MustCompile(`(?:(\d{4})\s*[/年]\s*)?(\d{1,2}|[一二三四五六七八九十]{1,3})\s*月`)
	yearOnlyRe     = regexp.MustCompile(`(\d{4})\s*年`)
)

var categoryNames = []string{"流光災厄級", "災厄級", "夢魘級", "地獄級", "挑戰任務", "公會任務"}

var cnMonth = map[string]int{
	"一": 1, "二": 2, "三": 3, "四": 4, "五": 5, "六": 6,
	"七": 7, "八": 8, "九": 9, "十": 10, "十一": 11, "十二": 12,
}

// ParseTitleHints 解析一篇彙整串的標題。
func ParseTitleHints(title string) TitleHints {
	var h TitleHints
	if m := seriesRe.FindStringSubmatch(title); len(m) > 1 {
		h.Series, _ = strconv.Atoi(m[1])
	}
	if m := stageNameRe.FindStringSubmatch(title); len(m) > 1 {
		h.StageName = strings.TrimSpace(m[1])
	} else if m := stageNameAltRe.FindStringSubmatch(title); len(m) > 1 {
		h.StageName = strings.TrimSpace(m[1])
	}
	for _, cat := range categoryNames {
		if strings.Contains(title, cat) {
			h.Category = cat
			break
		}
	}
	if m := bracketRe.FindStringSubmatch(title); len(m) > 1 {
		h.BossNames = splitTokens(m[1])
	}
	for _, m := range levelRe.FindAllStringSubmatch(title, -1) {
		h.Levels = appendUnique(h.Levels, "LV."+m[1])
	}
	for _, m := range exLevelRe.FindAllStringSubmatch(title, -1) {
		h.Levels = appendUnique(h.Levels, "Extra "+m[1])
	}
	for _, m := range extraLevelRe.FindAllStringSubmatch(title, -1) {
		h.Levels = appendUnique(h.Levels, "Extra "+m[1])
	}
	h.IsChallenge = strings.Contains(title, "挑戰任務") || len(h.Levels) > 0
	if y, mo := parseYearMonth(title); mo > 0 {
		h.Year, h.Month = y, mo
	} else if m := yearOnlyRe.FindStringSubmatch(title); len(m) > 1 {
		// 「2023年挑戰任務 LV.10」只有年份：保留年份，讓上層知道這是整年彙總。
		h.Year, _ = strconv.Atoi(m[1])
	}
	return h
}

// splitTokens 切開方括號內的頭目／場景說明，只保留可當對位鍵的短詞。
func splitTokens(s string) []string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case '，', ',', '、', '‧', '·', '/', ';', '；':
			return true
		}
		return false
	})
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if utf8.RuneCountInString(p) < 2 {
			continue
		}
		if strings.ContainsAny(p, "：:") {
			continue
		}
		skip := false
		for _, prefix := range []string{"限", "需", "新場景", "場景", "俗稱", "可能", "開", "純", "禁"} {
			if strings.HasPrefix(p, prefix) {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, p)
		}
	}
	return out
}

// MatchTokens 是可用來比對分頁名稱的關鍵詞（頭目名＋關卡名）。
func (h TitleHints) MatchTokens() []string {
	tokens := make([]string, 0, len(h.BossNames)+1)
	tokens = append(tokens, h.BossNames...)
	if h.StageName != "" {
		tokens = append(tokens, h.StageName)
	}
	return tokens
}

// HasLevel 回報標題是否包含指定難度（如 "LV.10"、"Extra 1"）。
func (h TitleHints) HasLevel(level string) bool {
	for _, l := range h.Levels {
		if l == level {
			return true
		}
	}
	return false
}

// ParseTabLabel 由分頁／區段名稱取出年月與難度，例如：
// "2026/12月LV10" → (2026, 12, "LV.10")；"11月隊員出場" → (0, 11, "")；
// "12月-EX.1" → (0, 12, "Extra 1")；"2023年LV10統計" → (2023, 0, "LV.10")。
func ParseTabLabel(label string) (year, month int, level string) {
	if y, mo := parseYearMonth(label); mo > 0 {
		year, month = y, mo
	}
	if year == 0 {
		if m := yearOnlyRe.FindStringSubmatch(label); len(m) > 1 {
			year, _ = strconv.Atoi(m[1])
		}
	}
	if m := levelRe.FindStringSubmatch(label); len(m) > 1 {
		level = "LV." + m[1]
	} else if m := exLevelRe.FindStringSubmatch(label); len(m) > 1 {
		level = "Extra " + m[1]
	} else if m := extraLevelRe.FindStringSubmatch(label); len(m) > 1 {
		level = "Extra " + m[1]
	}
	return year, month, level
}

// parseYearMonth 解析 "2026/12月"、"2026/十二月"、"12月" 形式的年月。
func parseYearMonth(s string) (year, month int) {
	m := monthRe.FindStringSubmatch(s)
	if len(m) < 3 {
		return 0, 0
	}
	if m[1] != "" {
		year, _ = strconv.Atoi(m[1])
	}
	if n, err := strconv.Atoi(m[2]); err == nil {
		month = n
	} else {
		month = cnMonth[m[2]]
	}
	if month < 1 || month > 12 {
		month = 0
	}
	return year, month
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}
