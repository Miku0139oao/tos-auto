// Package chronon 從巴哈社群語料（forum_replies 全部回文，以通關彙整串為主）自動挖掘時光牌簡稱：
// 把「莎士比亞牌→#59」「司刻牌／司牌／迴避牌→#32」這類玩家慣用別名
// 從語料學出來、幂等重建 DB 的 timecard_nicknames 表，不必每次手動 patch
// 靜態策展表（toolapi.timeCardNicknames 仍是 curated 覆寫，衝突時優先）。
//
// 挖掘訊號（皆以「N牌」形式的候選簡稱為核心，只有 1..68 的官方編號會入選）：
//
//	S1（權重 6）明確標籤：「時光牌：32 司刻牌」「時光牌編號：65無奈牌」。
//	S2（權重 4）回文／區塊內唯一 rank code（如 11231 / 32 / 1、10715-62-1）
//	   搭配唯一候選簡稱 → 該簡稱對應 rank code 的編號；B=0（無牌）不學。
//	S3（權重 2／1）相鄰寫法「32號迴避牌」（有「號」權重 2）或「59莎士比亞牌」
//	   （無「號」權重 1）。若同一行／回文有 rank code 且數字不在 rank code 裡，
//	   視為隊伍人數、樓層等雜訊（例如「蛾純獸3 司牌 排行 / 10715-32-1」的 3）。
//
// 收錄門檻（避免單筆泛用詞或偶然並列被學成簡稱）：
//   - S1 標籤至少 1 次；或
//   - S2 至少 2 次；或 S2 1 次且同時有 S3 支持，或該區塊像彙整清單（整個區塊
//     <= 30 字、開頭即 rank code、或含「排行／無新報／優1／隊長編號」等詞）；或
//   - S3 有「號」至少 1 次；或 S3 無「號」至少 1 次且簡稱長度 >= 3 字元；
//   - 且最高分卡牌的加權分數需 >= 第二名卡牌的 2 倍（有歧義就不收）。
package chronon

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// LearnedNickname 是一個從語料學到的時光牌簡稱對應（例：莎士比亞牌 → #59）。
type LearnedNickname struct {
	Nickname string   `json:"nickname"`
	CardID   int      `json:"card_id"` // 官方圖鑑編號 1..68
	Score    int      `json:"score"`
	Support  int      `json:"support"` // 支持證據次數（S1+S2+S3 加總）
	Samples  []string `json:"samples,omitempty"`
}

const (
	weightLabel    = 6 // S1：明確標籤「時光牌：N X牌」
	weightRank     = 4 // S2：rank code 搭配唯一候選簡稱
	weightAdjHao   = 2 // S3：相鄰「N號X牌」
	weightAdjPlain = 1 // S3：相鄰「N X牌」
	maxSamples     = 3
	maxSampleRunes = 100
)

// boundChars 是「簡稱前綴」的切分字：候選簡稱往前抓字時，遇到這些字即切斷
// （例如「生存全靠司刻牌」切出「司刻牌」、「ZC和沙士比亞牌」切出「沙士比亞牌」）。
// 也涵蓋問句／指代常用字（這、什、麼、哪、我、不、推薦…），避免
// 「我這牌」「什麼牌」「推薦司刻牌」被整個當成簡稱（「哪種牌」等含「種」寫法由 stop 清單擋掉，
// 「種」不放邊界字以免切壞「火種牌」）。
// 刻意不收「無」——「無奈牌」是 #65 枷鎖之下的無奈的簡稱，由各卡官方牌名把關；
// 不收「拿」——保護「拿破崙牌」不被切成「破崙牌」（是否收錄再交由 badPrefix 判斷）。
const boundChars = "號号個的張帶裝沒用靠吃放插灌消點開關拆補加刷選配跟和與及或到過成為讓只都也就再再又先後還要能會買看找送打超最很太真把給被將替換除改洗抽上下好嗎呢吧啊呀喔出進是不這什么麼哪我推薦荐"

var boundSet = func() map[rune]bool {
	m := make(map[rune]bool)
	for _, r := range boundChars {
		m[r] = true
	}
	return m
}()

// stopExact 是整詞即為泛用詞（不是時光牌簡稱）的候選。
var stopExact = func() map[string]bool {
	words := strings.Fields("盾牌 時光牌 流光牌 無牌 沒牌 上牌 下牌 插牌 灌牌 把牌 塞牌 入牌 消牌 有牌 帶牌 裝牌 用牌 洗牌 翻牌 出牌 手牌 底牌 招牌 名牌 王牌 卡牌 金牌 銀牌 銅牌 獎牌 號牌 隊牌 對牌 解牌 拔牌 抽牌 換牌 打牌 看牌 點牌 拉牌 集牌 搬牌 放牌 吃牌 加牌 拆牌 這牌 那牌 該牌 單牌 星牌 新牌 舊牌 大牌 小牌 好牌 爛牌 副牌 主牌 正牌 反牌 滿牌 空牌 張牌 了牌 的牌 牌 二星牌 三星牌 四星牌 五星牌 一星牌 六星牌 七星牌 八星牌 九星牌 十星牌 拿牌 什麼牌 哪種牌 哪個牌 哪張牌 哪隻牌 哪類牌 這種牌 那種牌 種牌 我這牌 不是牌 推薦牌")
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}()

// stopEnd 是候選字尾；以這些詞結尾的「X牌」是泛用詞或動作＋牌，不是簡稱。
var stopEnd = []string{
	"無牌", "沒牌", "有牌", "帶牌", "用牌", "上牌", "下牌", "插牌", "灌牌",
	"放牌", "吃牌", "的牌", "張牌", "牌牌", "時光牌", "流光牌", "不要牌",
	"解牌", "換牌", "改牌", "二星牌", "三星牌", "四星牌", "五星牌", "一星牌",
	// 泛用詞尾（「大量疊盾牌」切出的「盾牌」等），避免長句裡的名詞被當簡稱。
	"盾牌", "卡牌", "王牌", "名牌", "招牌", "獎牌", "金牌", "銀牌", "銅牌",
	"手牌", "底牌", "好牌", "爛牌", "大牌", "小牌", "新牌", "舊牌", "副牌",
	"主牌", "正牌", "反牌", "隻牌",
}

// badPrefix 是候選開頭的動詞／否定前綴；除非去掉「牌」後的詞幹出現在「該編號卡片」
// 自己的官方牌名（例如「無奈牌」的「無奈」在 #65 枷鎖之下的無奈），否則視為雜訊。
// 「拿／拉」不列在這裡：它們同時是「拿破崙牌」「拉普牌」等簡稱的首字，單字動詞
// 寫法（拿牌／拉牌）由 stopExact 擋掉。
var badPrefix = []string{"無", "有", "沒", "帶", "用", "裝", "放", "吃", "靠", "點", "是"}

var (
	labelRe         = regexp.MustCompile(`(?:時光牌|流光牌)[ \t]*(?:編號)?[ \t]*[:：]?[ \t]*(\d{1,2})[ \t]*號?[ \t]*`)
	rankRe          = regexp.MustCompile(`\d{4,5}\s*[-/]\s*\d{1,2}\s*[-/]\s*\d+`)
	rankPartsRe     = regexp.MustCompile(`^(\d{4,5})\s*[-/]\s*(\d{1,2})\s*[-/]\s*(\d+)$`)
	adjRe           = regexp.MustCompile(`(\d{1,2})\s*(號)?\s*([\p{Han}A-Za-z]{1,9}?牌)`)
	digitPrefixRe   = regexp.MustCompile(`^\d+[A-Za-z]+牌$`)
	blankLineRe     = regexp.MustCompile(`\n\s*\n`)
	structuredWords = []string{"排行", "無新報", "榜片", "優1", "優先", "作業", "隊長編號"}
)

// Mine 從 docs（回文內文）與 officialNames（官方圖鑑 1..68 的牌名，依編號順序）
// 挖掘社群時光牌簡稱；回傳依分數高者在前排序的清單。純函式、不碰 DB。
func Mine(docs []string, officialNames []string) []LearnedNickname {
	if len(officialNames) == 0 {
		return nil
	}

	ev := make(map[string]*nickEvidence)
	for _, raw := range docs {
		if raw == "" {
			continue
		}
		b := normalizeWidth(strings.ReplaceAll(raw, "\r\n", "\n"))
		if !strings.Contains(b, "牌") {
			continue
		}
		mineS1(b, ev, officialNames)
		mineS2(b, ev, officialNames)
		mineS3(b, ev, officialNames)
	}
	return finalize(ev)
}

// normalizeWidth 把全形數字／英文字母、全形空白、＃／／／－轉成半形，
// 讓 regex 與「X牌是N」守衛對中文輸入法常打的全形寫法一致。
func normalizeWidth(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '０' && r <= '９':
			return '0' + (r - '０')
		case r >= 'Ａ' && r <= 'Ｚ':
			return 'A' + (r - 'Ａ')
		case r >= 'ａ' && r <= 'ｚ':
			return 'a' + (r - 'ａ')
		case r == '　':
			return ' '
		case r == '＃':
			return '#'
		case r == '／':
			return '/'
		case r == '－':
			return '-'
		}
		return r
	}, s)
}

// officialAllows 檢查 stem 是否出現在指定編號卡片的官方牌名裡（例如「無奈」在
// #65 枷鎖之下的無奈）；不同卡的官方牌名不算數（「無畏」在 #41 不等於 #32 合法）。
func officialAllows(officialNames []string, card int, stem string) bool {
	if stem == "" || card < 1 || card > len(officialNames) {
		return false
	}
	return strings.Contains(officialNames[card-1], stem)
}

type nickEvidence struct {
	s1, s2, s3h, s3p map[int]int
	structured       map[int]bool
	samples          map[int][]string
}

func newNickEvidence() *nickEvidence {
	return &nickEvidence{
		s1: map[int]int{}, s2: map[int]int{}, s3h: map[int]int{}, s3p: map[int]int{},
		structured: map[int]bool{}, samples: map[int][]string{},
	}
}

func record(ev map[string]*nickEvidence, nick string, card int, kind int, snippet string) {
	e := ev[nick]
	if e == nil {
		e = newNickEvidence()
		ev[nick] = e
	}
	switch kind {
	case 0:
		e.s1[card]++
	case 1:
		e.s2[card]++
	case 2:
		e.s3h[card]++
	case 3:
		e.s3p[card]++
	}
	addSample(e, card, snippet)
}

func addSample(e *nickEvidence, card int, snippet string) {
	snippet = trimSnippet(snippet, maxSampleRunes)
	if snippet == "" {
		return
	}
	list := e.samples[card]
	if len(list) >= maxSamples {
		return
	}
	for _, s := range list {
		if s == snippet {
			return
		}
	}
	e.samples[card] = append(list, snippet)
}

// mineS1 處理明確標籤（「時光牌：32 司刻牌」「時光牌編號：65無奈牌」）。
// 標籤值只在同一行、緊鄰標籤處取第一個「X牌」候選，並以邊界字切前綴。
func mineS1(b string, ev map[string]*nickEvidence, officialNames []string) {
	for _, loc := range labelRe.FindAllStringSubmatchIndex(b, -1) {
		n, err := strconv.Atoi(b[loc[2]:loc[3]])
		if err != nil || n < 1 || n > 68 {
			continue
		}
		rest := b[loc[1]:]
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			rest = rest[:i]
		}
		tok := firstPaiToken(rest, officialNames, n)
		if tok == "" {
			continue
		}
		record(ev, tok, n, 0, lineAround(b, loc[0]))
	}
}

// firstPaiToken 從標籤值開頭取第一個以「牌」結尾的候選（可略過開頭常見標點／空白），
// 最多 9 字詞幹；遇到非漢字／英數（逗號、句號等）即視為沒有候選。
func firstPaiToken(s string, officialNames []string, card int) string {
	rs := []rune(s)
	i := 0
	for i < len(rs) && (unicode.IsSpace(rs[i]) || strings.ContainsRune("，、。：:．·,（）()【】[]「」『』-—>›", rs[i])) {
		i++
	}
	start := i
	for ; i < len(rs) && i-start < 10; i++ {
		r := rs[i]
		if r == '牌' {
			runRunes := rs[start:i]
			cut := 0
			for k, c := range runRunes {
				if boundSet[c] {
					cut = k + 1
				}
			}
			stem := runRunes[cut:]
			if len(stem) == 0 || len(stem) > 9 {
				return ""
			}
			return cleanToken(string(stem)+"牌", officialNames, card)
		}
		if !isHanOrLatin(r) && !(r >= '0' && r <= '9') {
			return ""
		}
	}
	return ""
}

// mineS2 處理 rank code 與唯一候選簡稱的共現（回文全體與空行分段各自評估）。
// 同一則回文的全體與段落是重疊的表示法，同一 (簡稱, 編號) 每則只計一次 S2。
func mineS2(b string, ev map[string]*nickEvidence, officialNames []string) {
	blocks := append([]string{b}, blankLineRe.Split(b, -1)...)
	seenBlock := make(map[string]bool, len(blocks))
	seenPair := make(map[string]bool)
	for _, blk := range blocks {
		if blk == "" || seenBlock[blk] {
			continue
		}
		seenBlock[blk] = true
		ids := rankIDs(blk)
		if len(ids) != 1 {
			continue
		}
		var n int
		for id := range ids {
			n = id
		}
		toks := tokensAtPai(blk, officialNames, n)
		if len(toks) != 1 {
			continue
		}
		tok := toks[0]
		if tokenFollowedByIsDigit(blk, tok) {
			continue
		}
		key := tok + "\x00" + strconv.Itoa(n)
		if !seenPair[key] {
			seenPair[key] = true
			snippet := blk
			if idx := strings.Index(blk, tok); idx >= 0 {
				snippet = lineAround(blk, idx)
			}
			record(ev, tok, n, 1, snippet)
		}
		if isStructuredBlock(blk) {
			ev[tok].structured[n] = true
		}
	}
}

type adjMatch struct {
	n    int
	hao  bool
	raw  string
	rest string
}

// mineS3 處理相鄰寫法「32號迴避牌」「59莎士比亞牌」，以 rank code 與邊界字過濾雜訊。
func mineS3(b string, ev map[string]*nickEvidence, officialNames []string) {
	rids := rankIDs(b)
	hasRID := hasAnyRankCode(b)
	for _, line := range strings.Split(b, "\n") {
		lids := rankIDs(line)
		hasLID := hasAnyRankCode(line)
		for _, m := range adjacencyMatches(line) {
			if m.n < 1 || m.n > 68 {
				continue
			}
			if hasRID && !rids[m.n] {
				continue
			}
			if hasLID && !lids[m.n] {
				continue
			}
			if !m.hao {
				r, _ := utf8.DecodeRuneInString(m.raw)
				if strings.ContainsRune("卡回星張隊隻組連人", r) {
					continue
				}
			}
			if startsWithIsDigit(m.rest) {
				continue
			}
			stem := strings.TrimSuffix(m.raw, "牌")
			cut := 0
			for k, c := range []rune(stem) {
				if boundSet[c] {
					cut = k + 1
				}
			}
			cand := string([]rune(stem)[cut:]) + "牌"
			tok := cleanToken(cand, officialNames, m.n)
			if tok == "" {
				continue
			}
			if m.hao {
				record(ev, tok, m.n, 2, line)
			} else {
				record(ev, tok, m.n, 3, line)
			}
		}
	}
}

// cleanToken 正規化候選簡稱；不是合理簡稱時回傳空字串。card 是證據指向的卡片
// 編號（1..68），用來檢查動詞／否定前綴的詞幹是否真的屬於該卡的官方牌名。
func cleanToken(t string, officialNames []string, card int) string {
	nr := utf8.RuneCountInString(t)
	if nr < 2 || nr > 10 {
		return ""
	}
	if stopExact[t] {
		return ""
	}
	for _, suf := range stopEnd {
		if strings.HasSuffix(t, suf) {
			return ""
		}
	}
	r0, _ := utf8.DecodeRuneInString(t)
	if r0 >= '0' && r0 <= '9' {
		// 數字開頭只收「100C牌」這種數字＋英文字母的簡稱（排除「1星牌」「12點牌」）。
		if !digitPrefixRe.MatchString(t) {
			return ""
		}
		return t
	}
	stem := strings.TrimSuffix(t, "牌")
	for _, p := range badPrefix {
		if strings.HasPrefix(t, p) {
			if !officialAllows(officialNames, card, stem) {
				return ""
			}
			break
		}
	}
	return t
}

// tokensAtPai 在 text 中找出所有以「牌」結尾的候選簡稱（每個「牌」往前取
// 詞幹，遇邊界字切斷；詞幹上限 9 字，超過視為長句而非簡稱，不做截斷後綴）。
// card 是此段 rank code 的編號，供 cleanToken 檢查官方牌名。
func tokensAtPai(text string, officialNames []string, card int) []string {
	rs := []rune(text)
	const maxStemRunes = 9
	seen := make(map[string]bool)
	var out []string
	for idx, ch := range rs {
		if ch != '牌' {
			continue
		}
		// 往左掃漢字／英文字，停在邊界字或視窗上限；邊界字本身納入稍後統一切掉。
		start := idx
		for start > 0 && idx-start <= maxStemRunes+1 && isHanOrLatin(rs[start-1]) && !boundSet[rs[start-1]] {
			start--
		}
		if start > 0 && isHanOrLatin(rs[start-1]) && boundSet[rs[start-1]] {
			start--
		}
		// 數字前綴（例：「100C牌」）：只有當「牌」前的字全部是英文字母時才把
		// 緊鄰的數字一起納入；「1星牌」等中文單位詞會落到一般路徑被 STOP 擋掉。
		dstart := start
		for dstart > 0 && idx-dstart < maxStemRunes+1 && rs[dstart-1] >= '0' && rs[dstart-1] <= '9' {
			dstart--
		}
		if dstart != start && start < idx && allLatin(rs[start:idx]) {
			start = dstart
		}
		runRunes := rs[start:idx]
		if len(runRunes) == 0 {
			continue
		}
		cut := 0
		for k, c := range runRunes {
			if boundSet[c] {
				cut = k + 1
			}
		}
		stem := runRunes[cut:]
		// 詞幹超過上限（或仍被視窗截斷）一律略過，不把長詞的後綴當簡稱。
		if len(stem) == 0 || len(stem) > maxStemRunes {
			continue
		}
		cand := string(stem) + "牌"
		tok := cleanToken(cand, officialNames, card)
		if tok == "" || seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
	}
	return out
}

// forEachRankCode 走訪文字中所有 rank code（巴哈通關彙整格式：隊長編號／時光牌編號／名次，
// 分隔符可是 - 或 /），排除日期寫法（2024/12/18、2024-12-18 等西元年＋合法月日）。
func forEachRankCode(text string, fn func(a, b, c int)) {
	for _, loc := range rankRe.FindAllStringIndex(text, -1) {
		if !rankBoundaryOK(text, loc[0], loc[1]) {
			continue
		}
		m := rankPartsRe.FindStringSubmatch(text[loc[0]:loc[1]])
		if m == nil {
			continue
		}
		a, e1 := strconv.Atoi(m[1])
		b, e2 := strconv.Atoi(m[2])
		c, e3 := strconv.Atoi(m[3])
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		if isCalendarDate(a, b, c) {
			continue
		}
		fn(a, b, c)
	}
}

// isCalendarDate 回報 (y, m, d) 是否為合理西元日期（1900–2100 年且月日合法）。
func isCalendarDate(y, m, d int) bool {
	if y < 1900 || y > 2100 || m < 1 || m > 12 || d < 1 || d > 31 {
		return false
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	return t.Year() == y && int(t.Month()) == m && t.Day() == d
}

// rankIDs 抓出文字中所有 rank code 並回傳 1..68 的有效時光牌編號集合。
func rankIDs(text string) map[int]bool {
	ids := make(map[int]bool)
	forEachRankCode(text, func(_, b, _ int) {
		if b >= 1 && b <= 68 {
			ids[b] = true
		}
	})
	return ids
}

func hasAnyRankCode(text string) bool {
	found := false
	forEachRankCode(text, func(_, _, _ int) { found = true })
	return found
}

// rankBoundaryOK 確認 rank code 前後沒有緊鄰數字（避免把更長的數字串誤切）。
func rankBoundaryOK(text string, s, e int) bool {
	if s > 0 && text[s-1] >= '0' && text[s-1] <= '9' {
		return false
	}
	if e < len(text) && text[e] >= '0' && text[e] <= '9' {
		return false
	}
	return true
}

// adjacencyMatches 找出「N[號] X牌」相鄰寫法；數字前緊鄰字母／數字時不算
// （rank code 尾端 /1、連續數字等）；隔著空白時，前一個非空白字元若是 # 或「第」
// 也不算（樓層「# 19」、序數「第 57」）。「 / 10夏馬西牌 / 」這種斜線分隔清單仍照收。
func adjacencyMatches(line string) []adjMatch {
	var out []adjMatch
	for _, loc := range adjRe.FindAllStringSubmatchIndex(line, -1) {
		if loc[0] > 0 {
			r, _ := utf8.DecodeLastRuneInString(line[:loc[0]])
			if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_' {
				continue
			}
			j := loc[0]
			for j > 0 {
				rr, sz := utf8.DecodeLastRuneInString(line[:j])
				if !unicode.IsSpace(rr) {
					break
				}
				j -= sz
			}
			if j > 0 {
				r2, _ := utf8.DecodeLastRuneInString(line[:j])
				if r2 == '#' || r2 == '第' {
					continue
				}
			}
		}
		n, err := strconv.Atoi(line[loc[2]:loc[3]])
		if err != nil {
			continue
		}
		out = append(out, adjMatch{
			n:    n,
			hao:  loc[4] >= 0,
			raw:  line[loc[6]:loc[7]],
			rest: line[loc[1]:],
		})
	}
	return out
}

func isHanOrLatin(r rune) bool {
	return unicode.Is(unicode.Han, r) || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
}

func allLatin(rs []rune) bool {
	if len(rs) == 0 {
		return false
	}
	for _, r := range rs {
		if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')) {
			return false
		}
	}
	return true
}

// structuredMaxRunes 是「精簡區塊」門檻：整個區塊（非單行）不超過此長度才視為
// 結構化短行，避免任何長文裡的一句短句、或 rank code 單獨一行就讓單次 S2 證據過關。
const structuredMaxRunes = 30

// isStructuredBlock 回報區塊是否像彙整／清單格式（用於單次 S2 證據的收錄門檻）：
//   - 整個區塊精簡（<= structuredMaxRunes runes）；或
//   - 區塊開頭就是 rank code（例「11263/66/1明明帶這個+100C牌是大增傷」）；或
//   - 含彙整清單常用詞（排行、無新報、優1、隊長編號…）。
func isStructuredBlock(blk string) bool {
	if utf8.RuneCountInString(strings.TrimSpace(blk)) <= structuredMaxRunes {
		return true
	}
	if startsWithRankCode(blk) {
		return true
	}
	for _, kw := range structuredWords {
		if strings.Contains(blk, kw) {
			return true
		}
	}
	return false
}

// startsWithRankCode 回報區塊（略過開頭空白與 [圖片]／[影片] 等媒體標記行後）
// 是否直接以 rank code 開頭（日期不算）。彙整回文常以媒體標記開頭再接「隊長編號/…」。
func startsWithRankCode(blk string) bool {
	s := strings.TrimLeft(blk, " \t\n")
	for {
		trimmed := s
		for _, marker := range []string{"[圖片]", "[影片]", "[影音]"} {
			if strings.HasPrefix(s, marker) {
				trimmed = strings.TrimLeft(s[len(marker):], " \t\n")
				break
			}
		}
		if trimmed == s {
			break
		}
		s = trimmed
	}
	loc := rankRe.FindStringIndex(s)
	if loc == nil || loc[0] != 0 || !rankBoundaryOK(s, loc[0], loc[1]) {
		return false
	}
	m := rankPartsRe.FindStringSubmatch(s[loc[0]:loc[1]])
	if m == nil {
		return false
	}
	a, e1 := strconv.Atoi(m[1])
	b, e2 := strconv.Atoi(m[2])
	c, e3 := strconv.Atoi(m[3])
	return e1 == nil && e2 == nil && e3 == nil && !isCalendarDate(a, b, c)
}

// startsWithIsDigit 回報文字是否以「\s*是\s*\d」開頭（「X牌是32」通常是說明句，
// 例如「奧丁波牌是32喔」「幻司牌是26」——不是簡稱與編號的對應）。
func startsWithIsDigit(s string) bool {
	i := skipSpaces(s, 0)
	if !strings.HasPrefix(s[i:], "是") {
		return false
	}
	i = skipSpaces(s, i+len("是"))
	return i < len(s) && s[i] >= '0' && s[i] <= '9'
}

// tokenFollowedByIsDigit 回報 text 中是否有 tok 後面接「\s*是\s*\d」。
func tokenFollowedByIsDigit(text, tok string) bool {
	off := 0
	for {
		i := strings.Index(text[off:], tok)
		if i < 0 {
			return false
		}
		if startsWithIsDigit(text[off+i+len(tok):]) {
			return true
		}
		off += i + len(tok)
		if off >= len(text) {
			return false
		}
	}
}

func skipSpaces(s string, i int) int {
	for i < len(s) {
		r, sz := utf8.DecodeRuneInString(s[i:])
		if !unicode.IsSpace(r) {
			break
		}
		i += sz
	}
	return i
}

func lineAround(b string, pos int) string {
	start := strings.LastIndexByte(b[:pos], '\n') + 1
	end := len(b)
	if i := strings.IndexByte(b[pos:], '\n'); i >= 0 {
		end = pos + i
	}
	return trimSnippet(b[start:end], maxSampleRunes)
}

func trimSnippet(s string, maxRunes int) string {
	t := strings.Join(strings.Fields(s), " ")
	rs := []rune(t)
	if len(rs) > maxRunes {
		t = string(rs[:maxRunes]) + "…"
	}
	return t
}

// finalize 彙總證據、套用收錄門檻與歧義檢查，回傳排序後的簡稱清單。
func finalize(ev map[string]*nickEvidence) []LearnedNickname {
	type cardScore struct {
		card  int
		score int
	}
	var out []LearnedNickname
	for nick, e := range ev {
		scores := make(map[int]int)
		seenCard := make(map[int]bool)
		for n, c := range e.s1 {
			scores[n] += weightLabel * c
			seenCard[n] = true
		}
		for n, c := range e.s2 {
			scores[n] += weightRank * c
			seenCard[n] = true
		}
		for n, c := range e.s3h {
			scores[n] += weightAdjHao * c
			seenCard[n] = true
		}
		for n, c := range e.s3p {
			scores[n] += weightAdjPlain * c
			seenCard[n] = true
		}
		if len(seenCard) == 0 {
			continue
		}
		ranked := make([]cardScore, 0, len(seenCard))
		for n := range seenCard {
			ranked = append(ranked, cardScore{card: n, score: scores[n]})
		}
		sort.Slice(ranked, func(i, j int) bool {
			if ranked[i].score != ranked[j].score {
				return ranked[i].score > ranked[j].score
			}
			return ranked[i].card < ranked[j].card
		})
		best, bestScore := ranked[0].card, ranked[0].score
		second := 0
		if len(ranked) > 1 {
			second = ranked[1].score
		}
		if second > 0 && bestScore < second*2 {
			continue
		}
		s1, s2, s3h, s3p := e.s1[best], e.s2[best], e.s3h[best], e.s3p[best]
		ok := s1 >= 1 ||
			s2 >= 2 ||
			(s2 == 1 && (s3h+s3p >= 1 || e.structured[best])) ||
			s3h >= 1 ||
			(s3p >= 1 && utf8.RuneCountInString(nick) >= 3)
		if !ok {
			continue
		}
		out = append(out, LearnedNickname{
			Nickname: nick,
			CardID:   best,
			Score:    bestScore,
			Support:  s1 + s2 + s3h + s3p,
			Samples:  e.samples[best],
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		li, lj := utf8.RuneCountInString(out[i].Nickname), utf8.RuneCountInString(out[j].Nickname)
		if li != lj {
			return li > lj
		}
		if out[i].Nickname != out[j].Nickname {
			return out[i].Nickname < out[j].Nickname
		}
		return out[i].CardID < out[j].CardID
	})
	return out
}
