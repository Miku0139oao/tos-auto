package toolapi

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

// TimeCard 是一張時光牌（流光系統，每隊限帶 1 張，插在單一成員身上）的 L5 滿等能力摘要。
type TimeCard struct {
	// ID 是官方圖鑑（chronon_codex）的 1..68 編號，與巴哈通關彙整「時光牌編號」
	// 及社群慣用編號一致（例：#26 名叫征服的遊戲、#32 龍的馴服者）。
	ID        int      `json:"id"`
	Name      string   `json:"name"`
	Series    string   `json:"series,omitempty"`
	Star      int      `json:"star"`
	FPCost    int      `json:"fp_cost"`
	FPMax     int      `json:"fp_max"`
	Tags      []string `json:"tags,omitempty"`
	Instant   string   `json:"instant,omitempty"`   // 即時效果
	Turn      string   `json:"turn,omitempty"`      // 回合效果（需 FP）
	Chain     string   `json:"chain,omitempty"`     // 連動效果（首消角色符石）
	Nicknames []string `json:"nicknames,omitempty"` // 社群慣用簡稱（例：拉普牌）
}

// timeCardNicknames 是官方牌名 → 社群簡稱（策展覆寫清單）。這裡只放人工確認過的
// 別名：巴哈彙整串「32號司牌/迴避牌/龍的馴服者」、使用者確認「26 是拉普牌」（語料：3星名叫征服的遊戲，拉普牌）、
// 巴哈回文「59莎士比亞牌」（語料：回文「11263火城之內 59莎士比亞牌 1排行榜」與「莎士比亞牌好強 可以轉三直行心還能減傷90%」，
// 效果吻合 #59 永不落幕的舞台劇：回合減傷 90%、連動雙數直行轉心強化）。
//
// 其餘社群別名（司刻牌→#32、普羅牌→#54、曼陀羅牌→#62…）由 internal/chronon 從
// 巴哈回文語料（以通關彙整串為主）自動挖掘到 timecard_nicknames 表，SearchTimeCardsWithNicknames／
// API.searchTimeCards 檢索時併入。本清單為 curated 覆寫：與學到的簡稱衝突時以這裡為準。
var timeCardNicknames = map[string][]string{
	"名叫征服的遊戲":  {"拉普牌"},
	"龍的馴服者":    {"司牌", "迴避牌"},
	"永不落幕的舞台劇": {"莎士比亞牌"},
}

// curatedNicknameOwner 記錄靜態策展簡稱（正規化後）屬於哪張牌；DB 學到的簡稱
// 若指向別張牌，檢索時一律忽略（策展優先於自動學習）。
var curatedNicknameOwner = map[string]int{}

// init 依圖鑑順序指派 ID（1 起算）與社群簡稱；編號必須與官方 chronon_codex
// 及巴哈彙整的「時光牌編號」一致，不可用搜尋結果的排序位置代替。
func init() {
	for i := range TimeCardCodex {
		TimeCardCodex[i].ID = i + 1
		if nicks := timeCardNicknames[TimeCardCodex[i].Name]; len(nicks) > 0 {
			TimeCardCodex[i].Nicknames = append([]string(nil), nicks...)
		}
		for _, n := range TimeCardCodex[i].Nicknames {
			if key := normalizeMatchText(n); key != "" {
				curatedNicknameOwner[key] = TimeCardCodex[i].ID
			}
		}
	}
}

// TimeCardNames 回傳官方圖鑑編號 1..68 的牌名（依編號順序），供簡稱挖掘器
// 驗證官方名稱（例如「無奈」出現在 #65 枷鎖之下的無奈，才收「無奈牌」）。
func TimeCardNames() []string {
	out := make([]string, len(TimeCardCodex))
	for i, tc := range TimeCardCodex {
		out[i] = tc.Name
	}
	return out
}

// Summary回傳精簡可讀的一行效果摘要。
func (tc TimeCard) Summary() string {
	var parts []string
	if tc.Instant != "" {
		parts = append(parts, "即時："+tc.Instant)
	}
	if tc.Turn != "" {
		parts = append(parts, "回合："+tc.Turn)
	}
	if tc.Chain != "" {
		parts = append(parts, "連動："+tc.Chain)
	}
	return fmt.Sprintf("%d★ (%d/%d FP)｜%s", tc.Star, tc.FPCost, tc.FPMax, strings.Join(parts, "；"))
}

// matchTextReplacer 是 normalizeMatchText 的共用 Replacer（strings.Replacer 可安全
// 並行使用）。不可在每次呼叫時重建：SearchDragonware 會逐筆（上千筆）多次正規化，
// 每次都 NewReplacer 會讓單次 Counters 慢到數秒。
var matchTextReplacer = strings.NewReplacer(
	" ", "", "　", "", "\n", "", "\t", "",
	"「", "", "」", "", "『", "", "』", "",
	"、", "", "，", "", "：", "",
)

// normalizeMatchText 移除空白與中文引號以便跨寫法比對效果原文。
func normalizeMatchText(s string) string {
	return matchTextReplacer.Replace(strings.ToLower(strings.TrimSpace(s)))
}

// timeCardNumberToken 解析「26」「26號」「第26號」「時光牌26」「#26」「編號26」
// 等寫法（正規化後不含空白）。isNumber 表示這個詞是純編號寫法；在 1..68 內時
// n 為編號，超出範圍時 n 為 0（該詞不再當文字比對，避免「100」亂命中效果數值）。
func timeCardNumberToken(nt string) (n int, isNumber bool) {
	s := nt
	for _, p := range []string{"時光牌", "流光牌", "流光", "chronon", "編號", "第"} {
		s = strings.TrimPrefix(s, p)
	}
	s = strings.TrimPrefix(s, "#")
	s = strings.TrimPrefix(s, "＃")
	for _, suf := range []string{"號", "号", "張", "张"} {
		s = strings.TrimSuffix(s, suf)
	}
	if s == "" || len(s) > 3 {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > len(TimeCardCodex) {
		return 0, true
	}
	return n, true
}

// SearchTimeCards 依展開後的關鍵字（或標籤）檢索 68 張時光牌，星數／匹配權重高者優先。
// 支援官方編號（「26」「26號」「#26」「時光牌26」）與靜態策展簡稱（拉普牌、司牌、迴避牌、莎士比亞牌）；
// 查詢含編號時只回傳該編號的牌。這是純函式（不碰 DB）；API 路徑請用 searchTimeCards 併入
// 自動學到的社群簡稱。
func SearchTimeCards(terms []string, limit int) []TimeCard {
	return SearchTimeCardsWithNicknames(terms, limit, nil)
}

// SearchTimeCardsWithNicknames 與 SearchTimeCards 相同，但額外併入 learned
// （卡牌編號 → 由巴哈語料自動學到的簡稱，例：司刻牌→#32、普羅牌→#54）。
// 靜態策展簡稱（timeCardNicknames）優先：同一個簡稱在策展清單屬於別張牌時，
// 忽略該筆學習結果；回傳的 TimeCard.Nicknames 會包含實際生效的合併清單。
// 計分上，策展簡稱可用子字串寬鬆命中（+30），學到的簡稱只認完全比對（+100）。
func SearchTimeCardsWithNicknames(terms []string, limit int, learned map[int][]string) []TimeCard {
	if limit <= 0 {
		limit = 8
	}
	clean := make([]string, 0, len(terms))
	idMatches := make(map[int]bool)
	for _, t := range terms {
		nt := normalizeMatchText(t)
		if nt == "" {
			continue
		}
		if n, isNumber := timeCardNumberToken(nt); isNumber {
			if n > 0 {
				idMatches[n] = true
			}
			continue
		}
		clean = append(clean, nt)
	}
	if len(clean) == 0 && len(idMatches) == 0 {
		return nil
	}

	type scored struct {
		tc    TimeCard
		score int
	}
	var matches []scored
	listAll := false
	for _, nt := range clean {
		if nt == "時光牌" || nt == "流光牌" || nt == "流光" || nt == "chronon" {
			listAll = true
			break
		}
	}

	for _, tc := range TimeCardCodex {
		card := tc
		card.Nicknames = mergeTimeCardNicknames(tc, learned)
		score := 0
		nName := normalizeMatchText(card.Name)
		nInst := normalizeMatchText(card.Instant)
		nTurn := normalizeMatchText(card.Turn)
		nChain := normalizeMatchText(card.Chain)
		nTags := normalizeMatchText(strings.Join(card.Tags, " "))
		full := nName + nInst + nTurn + nChain + nTags
		// 只有人工策展簡稱（拉普牌、司牌、迴避牌、莎士比亞牌）允許「查詢詞是簡稱子字串」
		// 的 +30 寬鬆比對；自動學到的簡稱（阿圖姆牌、曼陀羅牌、司路域拿破崙搞基牌…）含真實
		// 卡名子字串，若也比照子字串命中，查卡片「阿圖姆」會多出時光牌 #47，蓋過正常結果。
		// 學到的簡稱只做完全比對（+100）。
		curatedNicks := make(map[string]bool, len(tc.Nicknames))
		nNicks := make([]string, 0, len(card.Nicknames))
		for _, nick := range tc.Nicknames {
			curatedNicks[normalizeMatchText(nick)] = true
		}
		for _, nick := range card.Nicknames {
			nNicks = append(nNicks, normalizeMatchText(nick))
		}

		if listAll {
			score = 1
		}
		if idMatches[tc.ID] {
			score += 200
		}
		for _, nt := range clean {
			if nName == nt {
				score += 100
			} else if strings.Contains(nName, nt) {
				score += 40
			}
			for _, nn := range nNicks {
				if nn == nt {
					score += 100
				} else if curatedNicks[nn] && len([]rune(nt)) >= 2 && strings.Contains(nn, nt) {
					score += 30
				}
			}
			// 回合效果通常是破隊伍共性盾的關鍵，即時全隊效果與連動效果次之
			if strings.Contains(nTurn, nt) || strings.Contains(nChain, nt) || strings.Contains(nInst, nt) {
				score += 20
			} else if strings.Contains(full, nt) {
				score += 10
			}
		}
		if score > 0 {
			matches = append(matches, scored{tc: card, score: score})
		}
	}

	// 明確指定編號時只回傳該編號的牌，避免「時光牌 26」被清單模式塞入其他牌。
	if len(idMatches) > 0 {
		filtered := matches[:0]
		for _, m := range matches {
			if idMatches[m.tc.ID] {
				filtered = append(filtered, m)
			}
		}
		matches = filtered
	}

	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		if matches[i].tc.Star != matches[j].tc.Star {
			return matches[i].tc.Star > matches[j].tc.Star
		}
		return matches[i].tc.Name < matches[j].tc.Name
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]TimeCard, len(matches))
	for i := range matches {
		out[i] = matches[i].tc
	}
	return out
}

// mergeTimeCardNicknames 合併靜態策展簡稱與 DB 學到的簡稱：策展清單在前、
// 學到的依分數順序在後；已存在（正規化後相同）或策展清單屬於別張牌的簡稱會被跳過。
func mergeTimeCardNicknames(tc TimeCard, learned map[int][]string) []string {
	extra := learned[tc.ID]
	if len(extra) == 0 {
		return tc.Nicknames
	}
	merged := append([]string(nil), tc.Nicknames...)
	seen := make(map[string]bool, len(merged)+len(extra))
	for _, n := range merged {
		seen[normalizeMatchText(n)] = true
	}
	for _, raw := range extra {
		n := strings.TrimSpace(raw)
		if n == "" {
			continue
		}
		key := normalizeMatchText(n)
		if seen[key] {
			continue
		}
		if owner, ok := curatedNicknameOwner[key]; ok && owner != tc.ID {
			continue
		}
		seen[key] = true
		merged = append(merged, n)
	}
	return merged
}

// learnedTimeCardNicknames 讀取 DB 學到的社群簡稱（timecard_nicknames）；
// 無 DB 或查詢失敗時回 nil（仍可用靜態策展簡稱檢索）。
func (a *API) learnedTimeCardNicknames() map[int][]string {
	if a == nil || a.DB == nil {
		return nil
	}
	learned, err := a.DB.LearnedTimeCardNicknames()
	if err != nil {
		return nil
	}
	return learned
}

// searchTimeCards 是 API 內檢索時光牌的路徑：併入 DB 學到的社群簡稱。
func (a *API) searchTimeCards(terms []string, limit int) []TimeCard {
	return SearchTimeCardsWithNicknames(terms, limit, a.learnedTimeCardNicknames())
}

// TimeCardsForCard 依卡片屬性與種族挑選條件完全契合的高價值時光牌（例如「自身為神族成員，技能 CD -4」）。
func TimeCardsForCard(c *model.Card, limit int) []TimeCard {
	return searchTimeCardsForCard(c, limit, nil)
}

// timeCardsForCard 是 TimeCardsForCard 的 API 路徑版本（回傳簡稱含 DB 學到的清單）。
func (a *API) timeCardsForCard(c *model.Card, limit int) []TimeCard {
	return searchTimeCardsForCard(c, limit, a.learnedTimeCardNicknames())
}

func searchTimeCardsForCard(c *model.Card, limit int, learned map[int][]string) []TimeCard {
	if c == nil {
		return nil
	}
	if limit <= 0 {
		limit = 4
	}
	var condKeys []string
	if c.Race != "" {
		condKeys = append(condKeys, "自身為"+c.Race+"成員")
	}
	if c.Attr != "" {
		condKeys = append(condKeys, "自身為"+c.Attr+"屬性成員")
	}
	if len(condKeys) == 0 {
		return nil
	}
	return SearchTimeCardsWithNicknames(condKeys, limit, learned)
}
