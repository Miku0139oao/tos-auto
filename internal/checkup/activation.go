package checkup

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CardMeta 描述驗證隊伍技能與組隊限制所需的卡片中繼資料。
type CardMeta struct {
	ID         int64
	Name       string
	Attr       string
	Race       string
	Series     string
	Star       int
	SeriesTags []string // 來自 monsterTag 等標籤（可選）
}

// TeamSkillRule 代表一條附屬於某張卡片的隊伍技能發動條件。
type TeamSkillRule struct {
	OwnerCardID   int64
	OwnerCardName string
	Activate      string
	Description   string
}

var (
	reQuotedName    = regexp.MustCompile(`「([^」]+)」`)
	reBracketTag    = regexp.MustCompile(`【([^】]+)】`)
	reSeriesQuote   = regexp.MustCompile(`「([^」]+)」系列`)
	reMinDiffAttrs  = regexp.MustCompile(`(?:≥|>=|至少\s*)(\d+)\s*個?不同屬性`)
	reSameStarCount = regexp.MustCompile(`(?:(\d+)\s*星|[（(]?相同星數[）)]?)`)
	reMinRaceCount  = regexp.MustCompile(`(?:≥|>=|至少\s*)(\d+)\s*個\s*(神族|龍類|魔族|人類|獸類|妖精類|機械族)`)
	rePureOnly      = regexp.MustCompile(`隊中(?:只有|僅有|全部為)([^，。；\n]+?)(?:角色|的成員|成員)`)
	reAllAttrOnly   = regexp.MustCompile(`全隊(?:均為|只有|皆為)?(水|火|木|光|暗)(?:屬性|屬)(?:成員|角色)?`)
)

// ValidateTeamActivation 依隊伍實際構成（隊長、隊員、戰友）檢核隊伍技發動條件，
// 回傳已確認或極可能未達成條件的告警訊息（已去重；無違反或資訊不足時回傳 nil）。
// 設計原則：不猜測缺失的中繼資料——只對明確不符的屬性／種族／隊長／戰友／指定隊員給出警告。
func ValidateTeamActivation(leader, helper CardMeta, members []CardMeta, rules []TeamSkillRule) []string {
	if len(rules) == 0 {
		return nil
	}
	var all []CardMeta
	if leader.ID > 0 && leader.ID < sentinelCardID {
		all = append(all, leader)
	}
	for _, m := range members {
		if m.ID > 0 && m.ID < sentinelCardID {
			all = append(all, m)
		}
	}
	if helper.ID > 0 && helper.ID < sentinelCardID {
		all = append(all, helper)
	}
	if len(all) == 0 {
		return nil
	}

	var warnings []string
	seen := map[string]bool{}
	addWarn := func(w string) {
		w = strings.TrimSpace(w)
		if w == "" || seen[w] {
			return
		}
		seen[w] = true
		warnings = append(warnings, w)
	}

	for _, r := range rules {
		act := strings.TrimSpace(r.Activate)
		if act == "" {
			continue
		}
		// 若該隊伍技僅屬特定「作隊長／作隊長及戰友」條件，而目前隊長/戰友並不是該持有卡（也非條款允許之隊長群），
		// 代表隊員本身帶的隊長向隊伍技本就不會開啟，不誤報為缺漏。
		if !isRuleRelevantToLineup(r, leader, helper, all) {
			continue
		}
		if reason := checkActivateString(act, leader, helper, all); reason != "" {
			owner := r.OwnerCardName
			if owner == "" {
				owner = fmt.Sprintf("#%d", r.OwnerCardID)
			}
			addWarn(fmt.Sprintf("%s 隊伍技條件未滿足：%s（條件：%s）", owner, reason, act))
		}
	}
	return warnings
}

// isRuleRelevantToLineup 判斷這條隊伍技在目前陣容位置下是否應被啟用檢核：
//   - 若條件明定「以『X』作隊長/戰友」，只有當隊長(或戰友)符合任一分枝的隊長要求時才檢核；
//   - 若條件為全隊通用「以『Member』作成員 / 隊中只有...」則於 Member 在隊中時一律檢核。
func isRuleRelevantToLineup(r TeamSkillRule, leader, helper CardMeta, all []CardMeta) bool {
	branches := splitAlternativeBranches(r.Activate)
	leaderRestricted := false
	for _, br := range branches {
		if !branchHasLeaderClause(br) {
			return true // 存在不限隊長的成員/全局分枝
		}
		leaderRestricted = true
		if branchLeaderSatisfied(br, leader, helper) {
			return true
		}
	}
	if leaderRestricted {
		// 當持有者本身就是目前隊長或戰友，即使主條款被別名寫法限制也應該檢查是否被替代換錯卡。
		return (leader.ID > 0 && leader.ID == r.OwnerCardID) || (helper.ID > 0 && helper.ID == r.OwnerCardID)
	}
	return len(all) > 0
}

func splitAlternativeBranches(act string) []string {
	// 常見替代寫法：「...；或以「B」作隊長...」或「...；或隊中...」
	parts := strings.Split(act, "；或")
	if len(parts) == 1 {
		parts = strings.Split(act, "; 或")
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func branchHasLeaderClause(br string) bool {
	return hasLeaderClause(br)
}

// hasLeaderClause 判斷子句是否含隊長限制；含反向寫法「作戰友及隊長」。
func hasLeaderClause(s string) bool {
	return strings.Contains(s, "作隊長") || strings.Contains(s, "做隊長") ||
		strings.Contains(s, "戰友及隊長") || strings.Contains(s, "隊長及戰友")
}

// isBothLeaderHelperClause 判斷子句是否同時限制隊長與戰友；涵蓋「作戰友及隊長」等反向寫法。
func isBothLeaderHelperClause(cl string) bool {
	return strings.Contains(cl, "作隊長及戰友") || strings.Contains(cl, "做隊長及戰友") ||
		strings.Contains(cl, "隊長及戰友") || strings.Contains(cl, "作戰友及隊長") ||
		strings.Contains(cl, "做戰友及隊長") || strings.Contains(cl, "戰友及隊長")
}

func branchLeaderSatisfied(br string, leader, helper CardMeta) bool {
	clauses := splitSubClauses(br)
	for _, cl := range clauses {
		if !isBothLeaderHelperClause(cl) && !hasLeaderClause(cl) {
			continue
		}
		if reason := checkLeaderHelperClause(cl, leader, helper); reason != "" {
			return false
		}
	}
	return true
}

func checkActivateString(act string, leader, helper CardMeta, all []CardMeta) string {
	branches := splitAlternativeBranches(act)
	if len(branches) == 0 {
		return ""
	}
	var firstErr string
	for _, br := range branches {
		err := checkBranch(br, leader, helper, all)
		if err == "" {
			return "" // 任一替代分枝滿足即視為發動成功
		}
		if firstErr == "" {
			firstErr = err
		}
	}
	return firstErr
}

func checkBranch(br string, leader, helper CardMeta, all []CardMeta) string {
	for _, cl := range splitSubClauses(br) {
		if reason := checkClause(cl, leader, helper, all); reason != "" {
			return reason
		}
	}
	return ""
}

func splitSubClauses(br string) []string {
	repl := strings.NewReplacer(
		"，並以", "\n以",
		"，並隊中", "\n隊中",
		"，且隊中", "\n隊中",
		"，並", "\n",
		"；並", "\n",
		"；", "\n",
		"，以", "\n以",
	)
	normalized := repl.Replace(br)
	var out []string
	for _, line := range strings.Split(normalized, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "並")
		line = strings.TrimPrefix(line, "且")
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func checkClause(cl string, leader, helper CardMeta, all []CardMeta) string {
	// 1) 純色 / 純種族（「隊中只有 ... 成員」）
	if strings.Contains(cl, "隊中只有") || strings.Contains(cl, "隊中僅有") || strings.Contains(cl, "隊中全部為") {
		if msg := checkPurityClause(cl, all); msg != "" {
			return msg
		}
	}
	if m := reAllAttrOnly.FindStringSubmatch(cl); len(m) == 2 {
		if msg := checkPureAttr(m[1], all); msg != "" {
			return msg
		}
	}
	// 2) 不同屬性數量（「≥3 個不同屬性」）
	if m := reMinDiffAttrs.FindStringSubmatch(cl); len(m) == 2 {
		need, _ := strconv.Atoi(m[1])
		if need > 1 && len(all) > 0 {
			attrs := map[string]bool{}
			known := 0
			for _, c := range all {
				if c.Attr != "" {
					attrs[c.Attr] = true
					known++
				}
			}
			if known == len(all) && len(attrs) < need {
				return fmt.Sprintf("不同屬性不足（需 ≥%d 屬，目前僅 %d 屬）", need, len(attrs))
			}
		}
	}
	// 3) 最低指定種族人數（「≥4 個妖精類角色」）
	if m := reMinRaceCount.FindStringSubmatch(cl); len(m) == 3 {
		need, _ := strconv.Atoi(m[1])
		wantRace := m[2]
		if need > 0 && len(all) > 0 {
			cnt, known := 0, 0
			for _, c := range all {
				if c.Race != "" {
					known++
					if c.Race == wantRace {
						cnt++
					}
				}
			}
			if known == len(all) && cnt < need {
				return fmt.Sprintf("%s成員不足（需 ≥%d 位，目前僅 %d 位）", wantRace, need, cnt)
			}
		}
	}
	// 4) 隊長／戰友檢核
	if strings.Contains(cl, "作隊長") || strings.Contains(cl, "做隊長") ||
		strings.Contains(cl, "作戰友") || strings.Contains(cl, "做戰友") {
		if msg := checkLeaderHelperClause(cl, leader, helper); msg != "" {
			return msg
		}
		return ""
	}
	// 5) 指定隊員 / 成員檢核（如「以『雷霆天神宙斯』做隊員」、「以『A』或『B』作成員」）
	if strings.Contains(cl, "作成員") || strings.Contains(cl, "做隊員") || strings.Contains(cl, "作隊員") {
		if msg := checkMemberClause(cl, all); msg != "" {
			return msg
		}
	}
	return ""
}

func checkLeaderHelperClause(cl string, leader, helper CardMeta) string {
	both := isBothLeaderHelperClause(cl)
	leaderOnly := !both && (strings.Contains(cl, "作隊長") || strings.Contains(cl, "做隊長"))
	helperOnly := !both && (strings.Contains(cl, "作戰友") || strings.Contains(cl, "做戰友"))

	// 例外：「以「噬日狼」及「喰月狼」作隊長及戰友」允許隊長/戰友分別匹配「及」兩側，先做單卡集合判斷。
	allowed, hasGroup := extractAllowedSpec(cl)
	if !hasGroup {
		return ""
	}

	// 「相同的「A」、「B」或「C」作隊長及戰友」需隊長與戰友同卡（或同名）。
	if both && strings.Contains(cl, "相同的") {
		if leader.ID > 0 && !cardMatchesSpec(leader, allowed) {
			return fmt.Sprintf("隊長 %s 不符指定隊長群", displayCardMeta(leader))
		}
		if helper.ID > 0 && !cardMatchesSpec(helper, allowed) {
			return fmt.Sprintf("戰友 %s 不符指定戰友群", displayCardMeta(helper))
		}
		if leader.ID > 0 && helper.ID > 0 && leader.Name != "" && helper.Name != "" &&
			normalizeCardName(leader.Name) != normalizeCardName(helper.Name) {
			return fmt.Sprintf("需相同隊長與戰友（目前為 %s + %s）", leader.Name, helper.Name)
		}
		return ""
	}

	// 「以「A」及「B」作隊長及戰友」：隊長+戰友必須覆蓋 A 與 B。
	if both && strings.Contains(cl, "」及「") && !strings.Contains(cl, "或") {
		names := quotedNames(cl)
		if len(names) == 2 && leader.ID > 0 && helper.ID > 0 {
			lh := []CardMeta{leader, helper}
			for _, want := range names {
				if !anyCardNamed(lh, want) {
					return fmt.Sprintf("隊長／戰友缺少「%s」", want)
				}
			}
			return ""
		}
	}

	if both {
		if leader.ID > 0 && !cardMatchesSpec(leader, allowed) {
			return fmt.Sprintf("隊長 %s 不符合條件", displayCardMeta(leader))
		}
		if helper.ID > 0 && !cardMatchesSpec(helper, allowed) {
			return fmt.Sprintf("戰友 %s 不符合條件", displayCardMeta(helper))
		}
		return ""
	}
	if leaderOnly {
		if strings.Contains(cl, "作隊長或戰友") || strings.Contains(cl, "做隊長或戰友") {
			if (leader.ID > 0 && cardMatchesSpec(leader, allowed)) || (helper.ID > 0 && cardMatchesSpec(helper, allowed)) {
				return ""
			}
			if leader.ID > 0 && helper.ID > 0 {
				return fmt.Sprintf("隊長(%s)及戰友(%s)皆不符合條件", displayCardMeta(leader), displayCardMeta(helper))
			}
			return ""
		}
		if leader.ID > 0 && !cardMatchesSpec(leader, allowed) {
			return fmt.Sprintf("隊長 %s 不符合條件", displayCardMeta(leader))
		}
		return ""
	}
	if helperOnly {
		if helper.ID > 0 && !cardMatchesSpec(helper, allowed) {
			return fmt.Sprintf("戰友 %s 不符合條件", displayCardMeta(helper))
		}
	}
	return ""
}

func checkMemberClause(cl string, all []CardMeta) string {
	// 帶「系列」或數量前置詞（「4 個 3 星「地精」系列角色」）不單以卡名比對；
	// 僅對明確列名的搭檔卡檢查（「以「X」做隊員」或「以「A」及「B」作成員」）。
	if strings.Contains(cl, "系列") || strings.Contains(cl, "相同") || strings.Contains(cl, "個 ") || strings.Contains(cl, "個「") {
		return ""
	}
	// 先檢查括號TAG或種族（「以【約會大作戰】角色作成員」）
	names := quotedNames(cl)
	if len(names) == 0 {
		return ""
	}
	// 「以「A」或「B」或「C」作成員」：至少一位命中即可
	if strings.Contains(cl, "或") && !strings.Contains(cl, "及") {
		for _, n := range names {
			if anyCardNamed(all, n) {
				return ""
			}
		}
		return fmt.Sprintf("隊中缺少指定成員（需 %s 之一）", strings.Join(names, "／"))
	}
	// 「以「A」及「B」作成員」：每位皆需存在；單名「以「A」做隊員」也適用
	if !strings.Contains(cl, "或") {
		for _, n := range names {
			if !anyCardNamed(all, n) {
				return fmt.Sprintf("隊中缺少指定成員「%s」", n)
			}
		}
	}
	return ""
}

func checkPurityClause(cl string, all []CardMeta) string {
	sub := cl
	if m := rePureOnly.FindStringSubmatch(cl); len(m) == 2 {
		sub = m[1]
	}
	allowed, hasConstraint := extractAllowedSpec(sub)
	if !hasConstraint {
		return ""
	}
	for _, c := range all {
		if !cardMatchesSpec(c, allowed) {
			return fmt.Sprintf("成員 %s（%s/%s）違反純色／純種族限定", displayCardMeta(c), c.Attr, c.Race)
		}
	}
	return ""
}

func checkPureAttr(wantAttr string, all []CardMeta) string {
	for _, c := range all {
		if c.Attr != "" && c.Attr != wantAttr {
			return fmt.Sprintf("成員 %s（%s）非純%s屬性", displayCardMeta(c), c.Attr, wantAttr)
		}
	}
	return ""
}

type allowedSpec struct {
	attrs       map[string]bool
	races       map[string]bool
	names       map[string]bool
	series      map[string]bool
	bracketTags map[string]bool
}

var (
	allAttrs = []string{"水", "火", "木", "光", "暗"}
	allRaces = []string{"神族", "龍類", "魔族", "人類", "獸類", "妖精類", "機械族"}
)

func extractAllowedSpec(s string) (allowedSpec, bool) {
	spec := allowedSpec{
		attrs:       map[string]bool{},
		races:       map[string]bool{},
		names:       map[string]bool{},
		series:      map[string]bool{},
		bracketTags: map[string]bool{},
	}
	has := false

	// 先抓「系列」與【標籤】及卡片名「X」
	for _, m := range reSeriesQuote.FindAllStringSubmatch(s, -1) {
		spec.series[m[1]] = true
		has = true
	}
	for _, m := range reBracketTag.FindAllStringSubmatch(s, -1) {
		spec.bracketTags[m[1]] = true
		has = true
	}
	// 從非系列引號片段抓卡片名
	stripped := reSeriesQuote.ReplaceAllString(s, "")
	for _, m := range reQuotedName.FindAllStringSubmatch(stripped, -1) {
		spec.names[normalizeCardName(m[1])] = true
		has = true
	}
	for _, r := range allRaces {
		if strings.Contains(s, r) {
			spec.races[r] = true
			has = true
		}
	}
	for _, a := range allAttrs {
		if strings.Contains(s, a+"屬性") || strings.Contains(s, a+"屬") {
			spec.attrs[a] = true
			has = true
		}
	}
	return spec, has
}

func cardMatchesSpec(c CardMeta, spec allowedSpec) bool {
	if c.Name != "" && spec.names[normalizeCardName(c.Name)] {
		return true
	}
	if len(spec.attrs) > 0 && c.Attr != "" && spec.attrs[c.Attr] {
		// 若同時寫種族或只寫屬性：當只有限定屬性時命中；若種族亦限且同一片段常為「A 或 B」
		if len(spec.races) == 0 {
			return true
		}
		return true // 「水屬性或人類」等均為 OR 聯集
	}
	if c.Race != "" && spec.races[c.Race] {
		return true
	}
	if c.Series != "" {
		for ser := range spec.series {
			if strings.Contains(c.Series, ser) {
				return true
			}
		}
		for bt := range spec.bracketTags {
			if seriesMatchesTag(c.Series, bt) {
				return true
			}
		}
	}
	for _, tag := range c.SeriesTags {
		if spec.bracketTags[tag] || spec.series[tag] {
			return true
		}
	}
	// 保守防呆：若規則含【標籤】或「系列」且卡片連 Series／SeriesTags 都缺少，
	// 不要在未知系列時誤報；但只要卡片有 Series 就依它判斷，不能因未填
	// SeriesTags 就對所有卡回 true（否則所有【…】條件都變成 no-op）。
	if len(spec.bracketTags) > 0 && len(c.SeriesTags) == 0 && c.Series == "" {
		return true
	}
	if len(spec.series) > 0 && c.Series == "" {
		return true
	}
	// 若這條只含 Attr 條件但卡片本身 Attr 為空，亦不誤報。
	if len(spec.attrs) > 0 && len(spec.races) == 0 && len(spec.names) == 0 && c.Attr == "" {
		return true
	}
	if len(spec.races) > 0 && len(spec.attrs) == 0 && len(spec.names) == 0 && c.Race == "" {
		return true
	}
	return false
}

// normalizeCardName 正規化卡片名稱以吸收規則引號名稱與 cards.name 的標點差異：
// 統一中間點（‧·・．.）、全形 ASCII 轉半形（＆→&）、忽略空白並折疊大小寫。
func normalizeCardName(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		if r >= 0xFF01 && r <= 0xFF5E { // 全形 ASCII → 半形
			r -= 0xFEE0
		}
		switch r {
		case '·', '‧', '・', '•', '∙', '⋅', '.', '。':
			r = '·'
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// seriesMatchesTag 判斷卡片系列是否符合規則的【標籤】：正規化後互相包含
// （例如系列「遊戲王」對上規則「【遊戲王 怪獸之決鬥】」）。
func seriesMatchesTag(series, tag string) bool {
	s, t := normalizeCardName(series), normalizeCardName(tag)
	if s == "" || t == "" {
		return false
	}
	if strings.Contains(s, t) {
		return true
	}
	return utf8.RuneCountInString(s) >= 2 && strings.Contains(t, s)
}

func quotedNames(s string) []string {
	var out []string
	for _, m := range reQuotedName.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

func anyCardNamed(cards []CardMeta, name string) bool {
	want := normalizeCardName(name)
	if want == "" {
		return false
	}
	for _, c := range cards {
		if normalizeCardName(c.Name) == want {
			return true
		}
	}
	return false
}

func displayCardMeta(c CardMeta) string {
	if c.Name != "" {
		return c.Name
	}
	return fmt.Sprintf("#%d", c.ID)
}
