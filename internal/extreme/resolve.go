// 關卡對位：把彙整串的標題與分頁區段對到 SQLite 的 stages。
package extreme

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// Resolver 以關卡名稱／年月與難度解析 stages.id。
type Resolver struct {
	DB *db.DB
}

// NewResolver 建立解析器。
func NewResolver(d *db.DB) *Resolver { return &Resolver{DB: d} }

// ResolveThread 由標題線索解析主要關卡；找不到時回傳 0 與顯示用名稱。
func (r *Resolver) ResolveThread(h TitleHints) (int64, string) {
	hint := strings.TrimSpace(strings.Join(nonEmpty(h.StageName, h.Category), " "))
	if h.IsChallenge {
		if len(h.Levels) > 0 {
			if id := r.resolveChallenge(h.Year, h.Month, h.Levels[0]); id > 0 {
				return id, hint
			}
		}
		return 0, hint
	}
	if h.StageName == "" {
		return 0, hint
	}
	candidates := []string{}
	if h.Category != "" {
		candidates = append(candidates, h.StageName+" "+h.Category)
	}
	candidates = append(candidates, h.StageName)
	for _, cand := range candidates {
		stages, err := r.DB.FindStagesByName(cand, 10)
		if err != nil || len(stages) == 0 {
			continue
		}
		for _, s := range stages {
			if s.Name == cand {
				return s.ID, hint
			}
		}
		for _, s := range stages {
			if h.Category == "" || strings.Contains(s.Name, h.Category) {
				return s.ID, hint
			}
		}
		return stages[0].ID, hint
	}
	return 0, hint
}

// ResolveSection 解析分頁內區段（如「12月-LV10」）對應的關卡；
// 非挑戰任務或無難度資訊時回傳 0，由呼叫端改用彙整串本身的關卡。
// label 可為區段名或分頁名：分頁名常直接寫「2025/12月EX.1」，
// 年份以 label 內的年份為準（整本跨年度歷史表），沒有年份才用標題的年。
func (r *Resolver) ResolveSection(h TitleHints, label string) int64 {
	return r.ResolveSectionYear(h, label, 0)
}

// ResolveSectionYear 與 ResolveSection 相同，但 label 只有月份時可用
// fallbackYear（分頁名自己的年份）補足，避免跨年度總表用到彙整串的年。
func (r *Resolver) ResolveSectionYear(h TitleHints, label string, fallbackYear int) int64 {
	if !h.IsChallenge {
		return 0
	}
	year, month, level := ParseTabLabel(label)
	if level == "" {
		return 0
	}
	if year > 0 && month == 0 {
		// 「2023年LV10統計」是整年彙總，不對應單一關卡。
		return 0
	}
	if year == 0 {
		if fallbackYear > 0 {
			year = fallbackYear
		} else {
			year = h.Year
		}
	}
	if month == 0 {
		month = h.Month
	}
	return r.resolveChallenge(year, month, level)
}

// resolveChallenge 以「挑戰任務 <難度>」與開放年月對位：
// 指明年或月卻對不上時回 0（寧可未對位，也不誤配）；只有完全沒有年月
// 線索時才退回該難度最新一筆。
func (r *Resolver) resolveChallenge(year, month int, level string) int64 {
	stages, err := r.DB.StagesByExactName("挑戰任務 " + level)
	if err != nil || len(stages) == 0 {
		return 0
	}
	type cand struct {
		id    int64
		start time.Time
	}
	var sameMonth []cand
	var rangeMatch []cand
	var latest cand
	for _, s := range stages {
		t := openRecordStart(s.OpenRecord)
		if t.IsZero() {
			// 多月關卡（「月月挑戰之夜長月 2025/6~10」）常見 open_record
			// 缺漏，改用頁名月份範圍判斷涵蓋；仍要求年月齊全才採用。
			if year > 0 && month > 0 {
				if sy, ey, ok := stagePageRange(s.Page); ok {
					ym := year*12 + month
					if ym >= sy && ym <= ey {
						rangeMatch = append(rangeMatch, cand{id: s.ID, start: ymStart(sy)})
					}
				}
			}
			continue
		}
		if t.After(latest.start) {
			latest = cand{id: s.ID, start: t}
		}
		if year > 0 && month > 0 && int(t.Year()) == year && int(t.Month()) == month {
			sameMonth = append(sameMonth, cand{id: s.ID, start: t})
		}
	}
	if len(sameMonth) == 0 && len(rangeMatch) > 0 {
		sameMonth = rangeMatch
	}
	if len(sameMonth) > 0 {
		best := sameMonth[0]
		for _, c := range sameMonth[1:] {
			if c.start.After(best.start) {
				best = c
			}
		}
		return best.id
	}
	if year > 0 || month > 0 {
		return 0 // 有年份或月份線索卻對不上：不猜
	}
	return latest.id
}

var stagePageRangeRe = regexp.MustCompile(`(\d{4})\s*/\s*(\d{1,2})\s*[~～\-–]\s*(?:(\d{4})\s*/\s*)?(\d{1,2})(?:[^\d]|$)`)

// stagePageRange 由關卡頁名解析月份範圍（「2025/6~10」「2025/6~2025/10」），
// 回傳起訖月份的絕對月序（年*12+月），供 open_record 缺漏時判斷涵蓋。
func stagePageRange(page string) (start, end int, ok bool) {
	m := stagePageRangeRe.FindStringSubmatch(page)
	if len(m) < 5 {
		return 0, 0, false
	}
	sy, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, 0, false
	}
	sm, _ := strconv.Atoi(m[2])
	ey := sy
	if m[3] != "" {
		ey, _ = strconv.Atoi(m[3])
	}
	em, _ := strconv.Atoi(m[4])
	if sm < 1 || sm > 12 || em < 1 || em > 12 {
		return 0, 0, false
	}
	start, end = sy*12+sm, ey*12+em
	if end < start {
		return 0, 0, false
	}
	return start, end, true
}

// ymStart 把絕對月序（年*12+月）轉成該月一日。
func ymStart(ym int) time.Time {
	y := (ym - 1) / 12
	m := ym - y*12
	return time.Date(y, time.Month(m), 1, 0, 0, 0, 0, time.Local)
}

var openStartRe = regexp.MustCompile(`"start"\s*:\s*"([^"]+)"`)

// ParsePostedAt 解析巴哈文章時間（格式如 2021-05-01 14:02:38）。
func ParsePostedAt(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// PostedYearForMonth 以發文時間補足標題只有月份、沒有年份的情況：
// 挑戰任務在標題月份的月初開放，彙整串通常提前數日～當月發文；
// 發文時間落在該月一日前後 45 天內才採用最近的年份，否則回 0
// （寧可未對位，也不誤配）。
func PostedYearForMonth(month int, posted time.Time) int {
	if month < 1 || month > 12 || posted.IsZero() {
		return 0
	}
	best := 0
	var bestDist time.Duration
	for _, y := range []int{posted.Year() - 1, posted.Year(), posted.Year() + 1} {
		open := time.Date(y, time.Month(month), 1, 0, 0, 0, 0, time.Local)
		dist := posted.Sub(open)
		if dist < 0 {
			dist = -dist
		}
		if dist <= 45*24*time.Hour && (best == 0 || dist < bestDist) {
			best, bestDist = y, dist
		}
	}
	return best
}

// openRecordStart 取 open_record JSON 中最新的開始時間。
func openRecordStart(openRecord string) time.Time {
	var latest time.Time
	for _, m := range openStartRe.FindAllStringSubmatch(openRecord, -1) {
		for _, layout := range []string{"2006/1/2 15:04:05", "2006/1/2 15:04", "2006/1/2"} {
			if t, err := time.ParseInLocation(layout, m[1], time.Local); err == nil {
				if t.After(latest) {
					latest = t
				}
				break
			}
		}
	}
	return latest
}

func nonEmpty(v ...string) []string {
	var out []string
	for _, s := range v {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

var (
	tabDateRe = regexp.MustCompile(`\b\d{1,2}\s*/\s*\d{1,2}\b`)
	// 只移除「(夢魘)」「（地獄級）」這類難度／模式註記；頭目名常寫在括號裡，需保留。
	tabParenRe = regexp.MustCompile(`[\(（]\s*(?:夢魘|地獄|一般|修羅|瞬決)[^\)）]*[\)）]`)
)

// bossTokenFromTab 從分頁名取出頭目名：
// 「6/16 皮耶勇酷雞」→「皮耶勇酷雞」；「12/2 斯維塔」的副本」→「斯維塔」；
// 「10/17 波羅斯(夢魘)」→「波羅斯」；「(皮耶勇酷雞)出場統計」保留頭目名。
func bossTokenFromTab(label string) string {
	s := tabDateRe.ReplaceAllString(label, " ")
	s = tabParenRe.ReplaceAllString(s, " ")
	s = strings.NewReplacer("「", "", "」", "", "『", "", "』", "", "〈", "", "〉", "").Replace(s)
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "的副本")
	s = strings.Join(strings.Fields(s), "")
	return s
}

// ResolveTabBoss 以分頁名中的頭目名反查關卡（合作活動總表常見「日期＋頭目」分頁）。
// 只在對位結果明確時採用：唯一關卡，或同名多版本（取最新）；
// 頭目出現在多個不同關卡時回 0，寧可未對位也不誤配。
func (r *Resolver) ResolveTabBoss(label string) int64 {
	token := bossTokenFromTab(label)
	if utf8.RuneCountInString(token) < 2 {
		return 0
	}
	stages, err := r.DB.StagesByBossCard(token, 50)
	if err != nil || len(stages) == 0 {
		return 0
	}
	if len(stages) == 1 {
		return stages[0].ID
	}
	for _, s := range stages[1:] {
		if s.Name != stages[0].Name {
			return 0
		}
	}
	// 同名（例如同一關卡的重開）取編號最新者；StagesByBossCard 已由新到舊排序。
	return stages[0].ID
}
