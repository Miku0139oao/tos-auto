package toolapi

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

// TeamSkillCounter 是透過「隊伍技」提供解盾對策的卡片摘要（必須連帶評估發動條件）。
type TeamSkillCounter struct {
	CardID      int    `json:"card_id"`
	CardName    string `json:"card_name,omitempty"`
	Activate    string `json:"activate,omitempty"`
	Description string `json:"description"`
}

// StageCounterTip 是關卡整場對策摘要中的單項解盾需求。
type StageCounterTip struct {
	TagSlug string     `json:"tag_slug"`
	TagName string     `json:"tag_name"`
	Cards   []CardMini `json:"cards,omitempty"`
}

// StageBriefing 是單一關卡的整關機制總覽與解盾建議。
type StageBriefing struct {
	TotalWaves         int               `json:"total_waves"`
	Gimmicks           []string          `json:"gimmicks,omitempty"`
	CounterTags        []StageCounterTip `json:"counter_tags,omitempty"`
	SuggestedTimeCards []TimeCard        `json:"suggested_time_cards,omitempty"`
	Warnings           []string          `json:"warnings,omitempty"`
	Annotations        []string          `json:"annotations,omitempty"`
	// GimmickIcons 是 Gimmicks 各項機制對應的官方敵技圖示檔名（最多 2 個）：
	// 以波次敵技的標籤對位，沒有可用圖示的機制不出現在 map。
	GimmickIcons map[string][]string `json:"gimmick_icons,omitempty"`
}

type parsedStageRaw struct {
	Notes      []string `json:"notes"`
	SceneESIDs []string `json:"scene_es_ids"`
	ESIDs      []string `json:"es_ids"`
}

func parseStageRawMeta(raw string) parsedStageRaw {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw[0] != '{' {
		return parsedStageRaw{}
	}
	var out parsedStageRaw
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

// IsPresetTeamStageName 判斷是否為預設隊伍關卡：只有月度挑戰的「挑戰任務 Extra 2」
// 是隊伍與時光牌固定的預設隊伍關卡（不需自備隊伍）；「挑戰任務 Extra 1」仍是一般
// 自行組隊關卡。注意維基 category「Extra」也用於其他非預設隊伍的 Extra 關卡，
// 不能單靠 category 判斷。
func IsPresetTeamStageName(name string) bool {
	n := strings.ToLower(strings.Join(strings.Fields(name), ""))
	if !strings.Contains(n, "挑戰任務") {
		return false
	}
	i := strings.Index(n, "extra")
	if i < 0 {
		return false
	}
	rest := strings.TrimLeft(n[i+len("extra"):], ".．-—－:")
	return strings.HasPrefix(rest, "2") && (len(rest) == 1 || rest[1] < '0' || rest[1] > '9')
}

// enrichStageBriefing 掃描整關波次敵技與原始註釋，建立場景技、風險提醒與所需解盾清單。
func (a *API) enrichStageBriefing(st model.Stage, sv *StageView) {
	if sv == nil {
		return
	}
	meta := parseStageRawMeta(st.Raw)
	var sceneIDs []string
	seenScene := map[string]bool{}
	addSceneID := func(id string) {
		id = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(id, "ES"), "es"))
		if id == "" || seenScene[id] {
			return
		}
		seenScene[id] = true
		sceneIDs = append(sceneIDs, id)
	}
	for _, id := range meta.SceneESIDs {
		addSceneID(id)
	}
	var extraNoteESIDs []string
	for _, id := range meta.ESIDs {
		id = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(id, "ES"), "es"))
		if n, err := strconv.Atoi(id); err == nil && n >= 10000 {
			addSceneID(id)
		} else if id != "" {
			extraNoteESIDs = append(extraNoteESIDs, id)
		}
	}

	gimmickSet := map[string]bool{}
	var gimmickSlugs []string
	gimmickIconBySlug := map[string][]string{}
	var hasMultiHP, hasRandom, hasStartEnd, hasSkillLock bool

	for _, wv := range sv.Waves {
		for _, f := range wv.Flags {
			if f == "雙血" || f == "三血" {
				hasMultiHP = true
			}
			if f == "隨機" {
				hasRandom = true
			}
		}
		for _, id := range wv.ESIDs {
			if n, err := strconv.Atoi(strings.TrimSpace(id)); err == nil && n >= 10000 {
				addSceneID(id)
			}
		}
		for _, sk := range wv.Skills {
			if strings.HasPrefix(sk.Family, "場景技能/") {
				if suf := strings.TrimPrefix(sk.Family, "場景技能/"); suf != "" {
					addSceneID(suf)
				}
			}
			// 由已載入的技能或 tags 反查家族標籤
			if sk.Name != "" {
				if full, err := a.DB.GetSkill(sk.Name, "enemy"); err == nil && full != nil {
					// 圖示取整組（raw icon、icon2…icon12 併 Icon 欄），與詳情頁一致，
					// 只傳 full.Icon 會讓多圖示敵技的 GimmickIcons 只剩第 1 個。
					icons := SkillIconsForDisplay(sk.Name, strings.Join(SkillIconFiles(full), ","))
					for _, slug := range full.Tags {
						if !gimmickSet[slug] {
							gimmickSet[slug] = true
							gimmickSlugs = append(gimmickSlugs, slug)
						}
						if len(icons) > 0 && gimmickIconBySlug[slug] == nil {
							gimmickIconBySlug[slug] = icons
						}
						if slug == "start-end-shield" || strings.Contains(slug, "起結有序") {
							hasStartEnd = true
						}
						if slug == "skill-lock" || slug == "skill-reset" {
							hasSkillLock = true
						}
					}
				}
			}
		}
	}

	if len(sceneIDs) > 0 {
		if scMap, err := a.DB.SceneSkillsByIDs(sceneIDs); err == nil {
			for _, id := range sceneIDs {
				if sk, ok := scMap[id]; ok && sk != nil {
					sv.SceneSkills = append(sv.SceneSkills, *BriefFromSkill(sk))
					for _, slug := range sk.Tags {
						if !gimmickSet[slug] {
							gimmickSet[slug] = true
							gimmickSlugs = append(gimmickSlugs, slug)
						}
					}
				}
			}
		}
	}

	if len(extraNoteESIDs) > 0 {
		if exMap, err := a.DB.SceneSkillsByIDs(extraNoteESIDs); err == nil {
			for _, sk := range exMap {
				if sk == nil {
					continue
				}
				for _, slug := range sk.Tags {
					if !gimmickSet[slug] {
						gimmickSet[slug] = true
						gimmickSlugs = append(gimmickSlugs, slug)
					}
					if slug == "start-end-shield" || strings.Contains(slug, "起結有序") {
						hasStartEnd = true
					}
					if slug == "skill-lock" || slug == "skill-reset" {
						hasSkillLock = true
					}
				}
			}
		}
	}

	preset := IsPresetTeamStageName(st.Name)
	annotations := append([]string(nil), meta.Notes...)
	if preset {
		annotations = append([]string{"此關卡為預設隊伍關卡：隊伍與時光牌固定，無法自由組隊或更換時光牌。"}, annotations...)
	}
	br := &StageBriefing{
		TotalWaves:  len(sv.Waves),
		Annotations: annotations,
	}

	if len(gimmickSlugs) > 0 {
		if defs, err := a.DB.TagsBySlugs(gimmickSlugs); err == nil {
			counterSeen := map[string]bool{}
			var counterSlugs []string
			var timeCardQueries []string
			for _, t := range defs {
				if t.Kind != "enemy" {
					continue
				}
				label := t.Name
				if label == "" {
					label = t.Slug
				}
				br.Gimmicks = append(br.Gimmicks, label)
				if icons := gimmickIconBySlug[t.Slug]; len(icons) > 0 {
					if br.GimmickIcons == nil {
						br.GimmickIcons = map[string][]string{}
					}
					br.GimmickIcons[label] = append([]string(nil), icons...)
				}
				if label == "紅綠燈" || strings.Contains(label, "始終") {
					hasStartEnd = true
				}
				// 預設隊伍關卡無法換卡或帶時光牌：不產生解盾標籤與時光牌推薦。
				if preset {
					continue
				}
				timeCardQueries = append(timeCardQueries, label)
				for _, ctr := range t.Counters {
					if ctr.Type != "card_tag" || counterSeen[ctr.Value] {
						continue
					}
					counterSeen[ctr.Value] = true
					counterSlugs = append(counterSlugs, ctr.Value)
				}
			}
			if len(counterSlugs) > 0 {
				// 解盾標籤的名稱與代表卡各一次批次查詢：逐標籤呼叫 CardsByTag 會
				// 重複聚合 extreme_card_stats 並排序，一關數十個標籤會慢到秒級。
				nameBySlug := map[string]string{}
				if cDefs, cerr := a.DB.TagsBySlugs(counterSlugs); cerr == nil {
					for _, cd := range cDefs {
						if cd.Slug != "" && cd.Name != "" {
							nameBySlug[cd.Slug] = cd.Name
						}
					}
				}
				cardsBySlug, _ := a.DB.CardsByTagBatch(counterSlugs, 3)
				for _, slug := range counterSlugs {
					cName := slug
					if n := nameBySlug[slug]; n != "" {
						cName = n
					}
					tip := StageCounterTip{TagSlug: slug, TagName: cName}
					for _, c := range cardsBySlug[slug] {
						tip.Cards = append(tip.Cards, miniFromCard(c))
					}
					br.CounterTags = append(br.CounterTags, tip)
					timeCardQueries = append(timeCardQueries, cName)
				}
			}
			if len(timeCardQueries) > 0 {
				br.SuggestedTimeCards = a.searchTimeCards(expandTerms(timeCardQueries...), 4)
			}
		}
	}

	if st.LimitText != "" {
		br.Warnings = append(br.Warnings, "入場限制："+st.LimitText)
	}
	if len(sv.SceneSkills) > 0 {
		br.Warnings = append(br.Warnings, fmt.Sprintf("含 %d 項場景技能（請見 scene_skills）", len(sv.SceneSkills)))
	}
	if hasMultiHP {
		br.Warnings = append(br.Warnings, "含雙血／三血波次：過血階段敵技會切換，留意跨血保留或重置效果")
	}
	if hasRandom {
		if preset {
			br.Warnings = append(br.Warnings, "含隨機出現敵人波次：留意同層候選敵人的敵技差異")
		} else {
			br.Warnings = append(br.Warnings, "含隨機出現敵人波次：組隊需同時涵蓋同層各候選敵技對策")
		}
	}
	if hasStartEnd {
		if preset {
			br.Warnings = append(br.Warnings, "含「起結有序（紅綠燈）」機制：需按指示順序起手與停珠")
		} else {
			br.Warnings = append(br.Warnings, "含「起結有序（紅綠燈）」機制：需按指示順序起手與停珠，或帶無視起結有序／對應時光牌")
		}
	}
	if hasSkillLock {
		if preset {
			br.Warnings = append(br.Warnings, "含技能封鎖或重置警戒：留意技能被封鎖或重置的回合與應對時機")
		} else {
			br.Warnings = append(br.Warnings, "含技能封鎖或重置警戒：建議確認隊伍技防封鎖、抗性龍刻或備用爆發")
		}
	}

	if len(br.Gimmicks) > 0 || len(br.CounterTags) > 0 || len(br.Warnings) > 0 || len(br.Annotations) > 0 {
		sv.Briefing = br
	}
}

// teamSkillCountersForMatch 為敵技家族或對策標籤尋找透過「隊伍技」解盾的卡片。
func (a *API) teamSkillCountersForMatch(t model.Tag, query string, limit int) []TeamSkillCounter {
	var rawTerms []string
	// 優先使用該家族的「解盾卡片標籤」（例如無視拼圖盾／無視起結有序／防燃燒），避免誤命中無關敘述。
	for _, ctr := range t.Counters {
		if ctr.Type != "card_tag" {
			continue
		}
		if defs, err := a.DB.TagsBySlugs([]string{ctr.Value}); err == nil && len(defs) > 0 && defs[0].Name != "" {
			rawTerms = append(rawTerms, defs[0].Name)
		}
	}
	if len(rawTerms) == 0 {
		for _, label := range []string{t.Name, t.Family, query} {
			label = strings.TrimSpace(label)
			if label == "" {
				continue
			}
			if strings.HasPrefix(label, "無視") || strings.HasPrefix(label, "解除") || strings.HasPrefix(label, "防") {
				rawTerms = append(rawTerms, label)
			} else {
				rawTerms = append(rawTerms, "無視"+label, "解除"+label)
			}
		}
	}
	return a.searchTeamSkillCounters(rawTerms, limit)
}

func (a *API) searchTeamSkillCounters(rawTerms []string, limit int) []TeamSkillCounter {
	var terms []string
	seenTerm := map[string]bool{}
	for _, rt := range rawTerms {
		for _, exp := range a.expandQueryWithDB(rt) {
			if !seenTerm[exp] {
				seenTerm[exp] = true
				terms = append(terms, exp)
			}
		}
	}
	rows, err := a.DB.TeamSkillsMatching(terms, limit*3)
	if err != nil || len(rows) == 0 {
		return nil
	}
	var out []TeamSkillCounter
	seenCard := map[int]bool{}
	seenContent := map[string]bool{}
	for _, r := range rows {
		if seenCard[r.CardID] {
			continue
		}
		key := r.Description + "\x00" + r.Activate
		if seenContent[key] {
			continue
		}
		seenCard[r.CardID] = true
		seenContent[key] = true
		out = append(out, TeamSkillCounter{
			CardID:      r.CardID,
			CardName:    r.CardName,
			Activate:    strings.TrimSpace(r.Activate),
			Description: compactDesc(r.Description, 220),
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func compactDesc(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func skillTextRelevant(s model.Skill, terms []string) bool {
	hay := strings.ToLower(s.Name + " " + s.Family + " " + s.Effect)
	for _, t := range terms {
		t = strings.TrimSpace(strings.ToLower(t))
		if t != "" && strings.Contains(hay, t) {
			return true
		}
	}
	return false
}
