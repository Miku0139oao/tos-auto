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
	// Full 表示投稿列出的隊長與隊員全部持有；未列出的隊員不在資料中。
	Full       bool   `json:"full"`
	RecordType string `json:"record_type,omitempty"`
	Note       string `json:"note,omitempty"`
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

// teamCoverage 計算單一隊伍的覆蓋率。
func teamCoverage(t db.ExtremeTeam, owned map[int64]db.CheckupCard) TeamCoverage {
	ids := RequiredCardIDs(t)
	cov := TeamCoverage{
		Floor: t.Floor, Section: t.Section, LeaderCardID: t.LeaderCardID,
		HelperCardID: t.HelperCardID, RequiredCount: len(ids),
		CardCount: t.CardCount, TimeCards: t.TimeCards, RecordComplete: len(t.MemberIDs) >= 4,
		RecordType: t.RecordType, Note: t.Note,
	}
	for _, id := range ids {
		ref := CardRef{CardID: id}
		if c, ok := owned[id]; ok {
			ref.Owned = true
			ref.Level, ref.SkillLevel, ref.EnhanceLevel = c.Level, c.SkillLevel, c.EnhanceLevel
			ref.LevelMax = c.LevelMax
			cov.OwnedCount++
			if c.LevelMax {
				cov.LevelMaxCount++
			}
		}
		cov.Required = append(cov.Required, ref)
	}
	cov.Full = cov.RequiredCount > 0 && cov.OwnedCount == cov.RequiredCount
	return cov
}

// RankStage 依玩家背包把某關卡的極限通關隊伍分組排行。
// buildable：至少有一隊可完整組出（隊長與隊員皆持有）；lacking：還缺卡。
// topTeams>0 時，每位隊長只保留前 topTeams 隊（依完整度排序）。
func RankStage(teams []db.ExtremeTeam, owned map[int64]db.CheckupCard, topTeams int) (buildable, lacking []LeaderCoverage) {
	groups := map[int64]*LeaderCoverage{}
	for _, t := range teams {
		if t.LeaderCardID <= 0 || t.LeaderCardID >= sentinelCardID {
			continue
		}
		cov := teamCoverage(t, owned)
		g := groups[t.LeaderCardID]
		if g == nil {
			g = &LeaderCoverage{LeaderCardID: t.LeaderCardID}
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
