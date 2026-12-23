// 背包 × 極限通關隊伍的媒合排行：
// 判斷玩家現有卡片能組出哪些已收录的極限通關隊伍，以及還缺哪幾張。
package checkup

import (
	"sort"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// sentinelCardID 以上的編號是彙整表的佔位符（例如 99999＝無單一隊長），不是真卡片。
const sentinelCardID = 90000

// CardRef 是隊伍中一張卡的需求狀態。
type CardRef struct {
	CardID       int64  `json:"card_id"`
	Name         string `json:"name,omitempty"`
	Owned        bool   `json:"owned"`
	Level        int    `json:"level,omitempty"`
	SkillLevel   int    `json:"skill_level,omitempty"`
	EnhanceLevel int    `json:"enhance_level,omitempty"`
	LevelMax     bool   `json:"level_max,omitempty"`
	// MatchedID 是實際滿足需求的卡片編號：與 CardID 不同時代表以進化／造型等
	// 等效卡（RankOptions.EquivIDs）匹配。MatchKind 為 "equiv"。
	MatchedID int64  `json:"matched_id,omitempty"`
	MatchKind string `json:"match_kind,omitempty"`
	// Substitutes 是缺少此卡時，背包中依戰術標籤重疊度排名的替代候選。
	Substitutes []SubstituteCandidate `json:"substitutes,omitempty"`
}

// SubstituteCandidate 是一張可替代缺卡的持有卡片候選。
type SubstituteCandidate struct {
	CardID      int64    `json:"card_id"`
	Name        string   `json:"name,omitempty"`
	Series      string   `json:"series,omitempty"`
	SameSeries  bool     `json:"same_series,omitempty"`  // 與缺卡同系列（維持純系列隊伍優先）
	MatchedTags []string `json:"matched_tags,omitempty"` // 與需求卡重疊的戰術標籤
	Score       int      `json:"score"`                  // 重疊標籤數
	Level       int      `json:"level,omitempty"`
	SkillLevel  int      `json:"skill_level,omitempty"`
	LevelMax    bool     `json:"level_max,omitempty"`
}

// RankOptions 是排行時的選配資料；零值（RankOptions{}）與舊 RankStage 行為完全相同。
type RankOptions struct {
	// EquivIDs 是需求卡的等效替代編號（進化鏈／造型等），依偏好順序排列。
	EquivIDs map[int64][]int64
	// MissingCardTags 是需求卡的關鍵戰術標籤（如「無視拼圖盾」）。
	MissingCardTags map[int64][]string
	// BoxCardTags 是玩家背包中卡片的戰術標籤。
	BoxCardTags map[int64][]string
	// CardNames 是顯示用名稱（等效卡／替代候選）。
	CardNames map[int64]string
	// CardStars 是替代候選的稀有度平手排序依據（大者優先）。
	CardStars map[int64]int
	// MaxSubstitutes 是每張缺卡最多附上的替代候選數；<=0 時預設 3。
	MaxSubstitutes int
	// CardMeta 與 TeamSkillRules 皆提供時，會對實際湊出的陣容（含等效匹配後卡號）檢核隊伍技條件。
	CardMeta       map[int64]CardMeta
	TeamSkillRules map[int64][]TeamSkillRule
}

// TeamCoverage 是一支極限通關隊伍對玩家背包的覆蓋率。
type TeamCoverage struct {
	Floor        int    `json:"floor,omitempty"`
	Section      string `json:"section,omitempty"`
	LeaderCardID int64  `json:"leader_card_id"`
	HelperCardID int64  `json:"helper_card_id,omitempty"` // 戰友（可借用，不計入需求）
	// CardCount 是投稿列出的卡片數（含隊長與戰友）；彙整表常只列關鍵卡片，
	// 不代表實際 6 張完整隊伍。
	CardCount int `json:"card_count,omitempty"`
	// TimeCards 是投稿標示的時光牌數（0 表示未使用或未填）。
	TimeCards int `json:"time_cards,omitempty"`
	// RecordComplete 表示投稿列滿 4 個隊員欄位（少數投稿才會列滿）。
	RecordComplete bool      `json:"record_complete"`
	Required       []CardRef `json:"required"`
	RequiredCount  int       `json:"required_count"`
	OwnedCount     int       `json:"owned_count"`
	LevelMaxCount  int       `json:"level_max_count"`
	// Full 表示投稿列出的隊長與隊員全部持有（含等效卡匹配）；未列出的隊員不在資料中。
	Full bool `json:"full"`
	// HasEquivMatch 表示這隊至少有一張需求卡是靠等效卡滿足的。
	HasEquivMatch      bool     `json:"has_equiv_match,omitempty"`
	ActivationWarnings []string `json:"activation_warnings,omitempty"`
	RecordType         string   `json:"record_type,omitempty"`
	Note               string   `json:"note,omitempty"`
}

// LeaderCoverage 是一位隊長的隊伍覆蓋率彙總。
type LeaderCoverage struct {
	LeaderCardID int64          `json:"leader_card_id"`
	LeaderName   string         `json:"leader_name,omitempty"`
	TotalTeams   int            `json:"total_teams"`
	FullTeams    int            `json:"full_teams"`
	Best         TeamCoverage   `json:"best"`
	Teams        []TeamCoverage `json:"teams,omitempty"` // 依覆蓋率排序的前幾隊
}

// OwnedByCardID 把背包轉成 card_id→卡片（同卡多張時取最強的一張）。
func OwnedByCardID(cards []db.CheckupCard) map[int64]db.CheckupCard {
	out := make(map[int64]db.CheckupCard, len(cards))
	for _, c := range cards {
		if c.CardID <= 0 {
			continue
		}
		if cur, ok := out[c.CardID]; !ok || strongerCard(c, cur) {
			out[c.CardID] = c
		}
	}
	return out
}

// strongerCard 回報 a 是否比 b 更強（等級→技能→昇華）。
func strongerCard(a, b db.CheckupCard) bool {
	if a.Level != b.Level {
		return a.Level > b.Level
	}
	if a.SkillLevel != b.SkillLevel {
		return a.SkillLevel > b.SkillLevel
	}
	return a.EnhanceLevel > b.EnhanceLevel
}

// RequiredCardIDs 回傳組出這隊必須自備的卡片（隊長＋隊員）；
// 戰友可借用，不列入需求。佔位符編號（>=90000）忽略。
func RequiredCardIDs(t db.ExtremeTeam) []int64 {
	seen := map[int64]bool{}
	var out []int64
	add := func(id int64) {
		if id <= 0 || id >= sentinelCardID || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	add(t.LeaderCardID)
	for _, id := range t.MemberIDs {
		add(id)
	}
	return out
}

// teamCoverage 計算單一隊伍的覆蓋率（不含等效卡與替代候選）。
func teamCoverage(t db.ExtremeTeam, owned map[int64]db.CheckupCard) TeamCoverage {
	return teamCoverageWithOptions(t, owned, RankOptions{})
}

// teamCoverageWithOptions 計算單一隊伍的覆蓋率，支援等效卡匹配與替代候選。
func teamCoverageWithOptions(t db.ExtremeTeam, owned map[int64]db.CheckupCard, opts RankOptions) TeamCoverage {
	ids := RequiredCardIDs(t)
	maxSubs := opts.MaxSubstitutes
	if maxSubs <= 0 {
		maxSubs = 3
	}
	teamSet := make(map[int64]bool, len(ids))
	for _, id := range ids {
		teamSet[id] = true
	}

	cov := TeamCoverage{
		Floor: t.Floor, Section: t.Section, LeaderCardID: t.LeaderCardID,
		HelperCardID: t.HelperCardID, RequiredCount: len(ids),
		CardCount: t.CardCount, TimeCards: t.TimeCards, RecordComplete: len(t.MemberIDs) >= 4,
		RecordType: t.RecordType, Note: t.Note,
	}
	resolvedID := make(map[int64]int64, len(ids))
	// 先做兩階段比對：直接持有優先保留，等效卡不得重複消耗同一張實際持有的卡，
	// 再把實際消耗的卡號加入 teamSet，供替代候選排除（避免同一張卡同時當隊長與隊員）。
	used := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if _, ok := owned[id]; ok {
			used[id] = true
		}
	}
	matchedEquiv := make(map[int64]int64, len(ids))
	for _, id := range ids {
		if _, ok := owned[id]; ok {
			continue
		}
		if eqID, _, ok := matchEquivalentExcluding(id, owned, opts.EquivIDs, used); ok {
			used[eqID] = true
			matchedEquiv[id] = eqID
			teamSet[eqID] = true
		}
	}
	for _, id := range ids {
		ref := CardRef{CardID: id, Name: opts.CardNames[id]}
		if c, ok := owned[id]; ok {
			ref.Owned = true
			ref.Level, ref.SkillLevel, ref.EnhanceLevel = c.Level, c.SkillLevel, c.EnhanceLevel
			ref.LevelMax = c.LevelMax
			resolvedID[id] = id
			cov.OwnedCount++
			if c.LevelMax {
				cov.LevelMaxCount++
			}
		} else if eqID, ok := matchedEquiv[id]; ok {
			c := owned[eqID]
			// 進化／造型等等效卡：需求編號仍是投稿原編號，僅標記實際匹配的卡。
			ref.Owned = true
			ref.MatchedID = eqID
			ref.MatchKind = "equiv"
			ref.Level, ref.SkillLevel, ref.EnhanceLevel = c.Level, c.SkillLevel, c.EnhanceLevel
			ref.LevelMax = c.LevelMax
			resolvedID[id] = eqID
			if ref.Name == "" {
				ref.Name = opts.CardNames[eqID]
			}
			cov.OwnedCount++
			cov.HasEquivMatch = true
			if c.LevelMax {
				cov.LevelMaxCount++
			}
		} else {
			resolvedID[id] = id
			ref.Substitutes = rankSubstitutes(id, owned, teamSet, opts, maxSubs)
		}
		cov.Required = append(cov.Required, ref)
	}
	cov.Full = cov.RequiredCount > 0 && cov.OwnedCount == cov.RequiredCount
	if len(opts.TeamSkillRules) > 0 && len(opts.CardMeta) > 0 {
		cov.ActivationWarnings = collectActivationWarnings(t, resolvedID, opts)
	}
	return cov
}

func collectActivationWarnings(t db.ExtremeTeam, resolved map[int64]int64, opts RankOptions) []string {
	resolveMeta := func(origID int64) CardMeta {
		if origID <= 0 || origID >= sentinelCardID {
			return CardMeta{}
		}
		actualID := origID
		if rid, ok := resolved[origID]; ok && rid > 0 {
			actualID = rid
		}
		if m, ok := opts.CardMeta[actualID]; ok {
			return m
		}
		return CardMeta{ID: actualID, Name: opts.CardNames[actualID]}
	}

	leaderMeta := resolveMeta(t.LeaderCardID)
	helperMeta := resolveMeta(t.HelperCardID)
	var memberMetas []CardMeta
	for _, mid := range t.MemberIDs {
		if m := resolveMeta(mid); m.ID > 0 {
			memberMetas = append(memberMetas, m)
		}
	}

	var rules []TeamSkillRule
	seenCard := map[int64]bool{}
	addCardRules := func(cid int64) {
		if cid <= 0 || seenCard[cid] {
			return
		}
		seenCard[cid] = true
		rules = append(rules, opts.TeamSkillRules[cid]...)
	}
	addCardRules(leaderMeta.ID)
	addCardRules(helperMeta.ID)
	for _, m := range memberMetas {
		addCardRules(m.ID)
	}
	return ValidateTeamActivation(leaderMeta, helperMeta, memberMetas, rules)
}

// matchEquivalent 依偏好順序尋找玩家持有中的第一張等效卡。
func matchEquivalent(id int64, owned map[int64]db.CheckupCard, equiv map[int64][]int64) (int64, db.CheckupCard, bool) {
	return matchEquivalentExcluding(id, owned, equiv, nil)
}

// matchEquivalentExcluding 同 matchEquivalent，但跳過已在 used 中被其他需求消耗的卡號。
func matchEquivalentExcluding(id int64, owned map[int64]db.CheckupCard, equiv map[int64][]int64, used map[int64]bool) (int64, db.CheckupCard, bool) {
	for _, eqID := range equiv[id] {
		if eqID <= 0 || eqID >= sentinelCardID || used[eqID] {
			continue
		}
		if c, ok := owned[eqID]; ok {
			return eqID, c, true
		}
	}
	return 0, db.CheckupCard{}, false
}

// rankSubstitutes 依戰術標籤重疊度為缺卡挑選持有中的替代候選。
// 排序：與缺卡同系列優先（維持純系列隊伍，除非必不得已才外借）→ 重疊數 DESC →
// 滿等 DESC → 星數 DESC → 卡片編號 DESC。
func rankSubstitutes(id int64, owned map[int64]db.CheckupCard, teamSet map[int64]bool, opts RankOptions, max int) []SubstituteCandidate {
	want := opts.MissingCardTags[id]
	if len(want) == 0 || max <= 0 {
		return nil
	}
	wantSeries := opts.CardMeta[id].Series
	var out []SubstituteCandidate
	for cid, card := range owned {
		if cid <= 0 || cid >= sentinelCardID || teamSet[cid] {
			continue
		}
		matched := intersectTags(want, opts.BoxCardTags[cid])
		if len(matched) == 0 {
			continue
		}
		series := opts.CardMeta[cid].Series
		out = append(out, SubstituteCandidate{
			CardID: cid, Name: opts.CardNames[cid], Series: series,
			SameSeries:  wantSeries != "" && series == wantSeries,
			MatchedTags: matched,
			Score:       len(matched), Level: card.Level, SkillLevel: card.SkillLevel, LevelMax: card.LevelMax,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.SameSeries != b.SameSeries {
			return a.SameSeries
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.LevelMax != b.LevelMax {
			return a.LevelMax
		}
		if sa, sb := opts.CardStars[a.CardID], opts.CardStars[b.CardID]; sa != sb {
			return sa > sb
		}
		return a.CardID > b.CardID
	})
	if len(out) > max {
		out = out[:max]
	}
	return out
}

// intersectTags 回傳 want 中同時出現在 have 的標籤（保留 want 的順序、去重）。
func intersectTags(want, have []string) []string {
	if len(want) == 0 || len(have) == 0 {
		return nil
	}
	haveSet := make(map[string]bool, len(have))
	for _, t := range have {
		haveSet[t] = true
	}
	var out []string
	for _, t := range want {
		if haveSet[t] {
			out = appendUniqueTag(out, t)
		}
	}
	return out
}

func appendUniqueTag(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

// RankStage 依玩家背包把某關卡的極限通關隊伍分組排行。
// buildable：至少有一隊可完整組出（隊長與隊員皆持有）；lacking：還缺卡。
// topTeams>0 時，每位隊長只保留前 topTeams 隊（依完整度排序）。
func RankStage(teams []db.ExtremeTeam, owned map[int64]db.CheckupCard, topTeams int) (buildable, lacking []LeaderCoverage) {
	return RankStageWithOptions(teams, owned, topTeams, RankOptions{})
}

// RankStageWithOptions 與 RankStage 相同，但可用 RankOptions 啟用等效卡匹配與替代候選。
// LeaderCoverage.LeaderCardID 一律保留投稿的隊長編號，分組統計與舊行為一致。
func RankStageWithOptions(teams []db.ExtremeTeam, owned map[int64]db.CheckupCard, topTeams int, opts RankOptions) (buildable, lacking []LeaderCoverage) {
	groups := map[int64]*LeaderCoverage{}
	for _, t := range teams {
		if t.LeaderCardID <= 0 || t.LeaderCardID >= sentinelCardID {
			continue
		}
		cov := teamCoverageWithOptions(t, owned, opts)
		g := groups[t.LeaderCardID]
		if g == nil {
			g = &LeaderCoverage{LeaderCardID: t.LeaderCardID, LeaderName: opts.CardNames[t.LeaderCardID]}
			groups[t.LeaderCardID] = g
		}
		g.TotalTeams++
		if cov.Full {
			g.FullTeams++
		}
		g.Teams = append(g.Teams, cov)
	}
	for _, g := range groups {
		sort.SliceStable(g.Teams, func(i, j int) bool {
			return betterCoverage(g.Teams[i], g.Teams[j])
		})
		g.Best = g.Teams[0]
		if topTeams > 0 && len(g.Teams) > topTeams {
			g.Teams = g.Teams[:topTeams]
		}
		if g.FullTeams > 0 {
			buildable = append(buildable, *g)
		} else {
			lacking = append(lacking, *g)
		}
	}
	sort.SliceStable(buildable, func(i, j int) bool {
		a, b := buildable[i], buildable[j]
		if a.FullTeams != b.FullTeams {
			return a.FullTeams > b.FullTeams
		}
		if a.Best.OwnedCount != b.Best.OwnedCount {
			return a.Best.OwnedCount > b.Best.OwnedCount
		}
		if a.TotalTeams != b.TotalTeams {
			return a.TotalTeams > b.TotalTeams
		}
		return a.LeaderCardID < b.LeaderCardID
	})
	sort.SliceStable(lacking, func(i, j int) bool {
		a, b := lacking[i], lacking[j]
		if a.Best.OwnedCount != b.Best.OwnedCount {
			return a.Best.OwnedCount > b.Best.OwnedCount
		}
		if a.TotalTeams != b.TotalTeams {
			return a.TotalTeams > b.TotalTeams
		}
		return a.LeaderCardID < b.LeaderCardID
	})
	return buildable, lacking
}

// betterCoverage 回報 a 是否比 b 更適合當代表隊：
// 先比是否可完整組出，再比持有數、滿等數，最後樓層小的優先。
func betterCoverage(a, b TeamCoverage) bool {
	if a.Full != b.Full {
		return a.Full
	}
	if a.OwnedCount != b.OwnedCount {
		return a.OwnedCount > b.OwnedCount
	}
	if a.LevelMaxCount != b.LevelMaxCount {
		return a.LevelMaxCount > b.LevelMaxCount
	}
	// 同為完整隊時，無隊伍技條件告警與完全正解（無等效卡）優先。
	if (len(a.ActivationWarnings) == 0) != (len(b.ActivationWarnings) == 0) {
		return len(a.ActivationWarnings) == 0
	}
	if a.HasEquivMatch != b.HasEquivMatch {
		return !a.HasEquivMatch
	}
	if a.Floor != b.Floor {
		if a.Floor == 0 {
			return false
		}
		if b.Floor == 0 {
			return true
		}
		return a.Floor < b.Floor
	}
	return a.LeaderCardID < b.LeaderCardID
}
