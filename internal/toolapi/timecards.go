package toolapi

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

// TimeCard 是一張時光牌（流光系統，每隊限帶 1 張，插在單一成員身上）的 L5 滿等能力摘要。
type TimeCard struct {
	Name    string   `json:"name"`
	Series  string   `json:"series,omitempty"`
	Star    int      `json:"star"`
	FPCost  int      `json:"fp_cost"`
	FPMax   int      `json:"fp_max"`
	Tags    []string `json:"tags,omitempty"`
	Instant string   `json:"instant,omitempty"` // 即時效果
	Turn    string   `json:"turn,omitempty"`    // 回合效果（需 FP）
	Chain   string   `json:"chain,omitempty"`   // 連動效果（首消角色符石）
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

// normalizeMatchText 移除空白與中文引號以便跨寫法比對效果原文。
func normalizeMatchText(s string) string {
	return strings.NewReplacer(
		" ", "", "　", "", "\n", "", "\t", "",
		"「", "", "」", "", "『", "", "』", "",
		"、", "", "，", "", "：", "",
	).Replace(strings.ToLower(strings.TrimSpace(s)))
}

// SearchTimeCards 依展開後的關鍵字（或標籤）檢索 68 張時光牌，星數／匹配權重高者優先。
func SearchTimeCards(terms []string, limit int) []TimeCard {
	if limit <= 0 {
		limit = 8
	}
	clean := make([]string, 0, len(terms))
	for _, t := range terms {
		nt := normalizeMatchText(t)
		if nt != "" {
			clean = append(clean, nt)
		}
	}
	if len(clean) == 0 {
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
		score := 0
		nName := normalizeMatchText(tc.Name)
		nInst := normalizeMatchText(tc.Instant)
		nTurn := normalizeMatchText(tc.Turn)
		nChain := normalizeMatchText(tc.Chain)
		nTags := normalizeMatchText(strings.Join(tc.Tags, " "))
		full := nName + nInst + nTurn + nChain + nTags

		if listAll {
			score = 1
		}
		for _, nt := range clean {
			if nName == nt {
				score += 100
			} else if strings.Contains(nName, nt) {
				score += 40
			}
			// 回合效果通常是破隊伍共性盾的關鍵，即時全隊效果與連動效果次之
			if strings.Contains(nTurn, nt) || strings.Contains(nChain, nt) || strings.Contains(nInst, nt) {
				score += 20
			} else if strings.Contains(full, nt) {
				score += 10
			}
		}
		if score > 0 {
			matches = append(matches, scored{tc: tc, score: score})
		}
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

// TimeCardsForCard 依卡片屬性與種族挑選條件完全契合的高價值時光牌（例如「自身為神族成員，技能 CD -4」）。
func TimeCardsForCard(c *model.Card, limit int) []TimeCard {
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
	return SearchTimeCards(condKeys, limit)
}
