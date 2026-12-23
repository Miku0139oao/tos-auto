// 社群統稱 → 官方詞彙的查詢展開。
//
// 玩家常用統稱與官方名稱不同（「拼圖盾」＝官方「指定形狀盾」、「塗珠」＝官方「轉化」、
// 「紅綠燈」／「始終盾」＝官方「起結有序」…），檢索時只看字面會漏。此表在查詢層展開別名，
// 讓兩邊詞彙都查得到；同時結合 community_terms 資料庫與複合片語替換，提升召回。
package toolapi

import (
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

// communityAliases 是統稱 → 官方詞的對照表（可雙向收錄以增加召回）。
var communityAliases = map[string][]string{
	// 轉珠／版面／增傷
	"塗珠":    {"轉化"},
	"轉版":    {"轉化"},
	"洗版":    {"全版轉化", "轉化"},
	"轉屬":    {"轉化"},
	"炸版":    {"引爆"},
	"固版":    {"固定版面"},
	"固板":    {"固定版面"},
	"定版":    {"固定版面"},
	"排珠":    {"固定版面"},
	"首消":    {"首批消除"},
	"加C":    {"增加Combo"},
	"加康":    {"增加Combo"},
	"延秒":    {"延長轉珠時間"},
	"屬性相剋":  {"屬性剋制"},
	"界王拳":   {"亢奮", "極限爆發"},
	"進關減CD": {"進場減CD", "技能 CD 減少"},
	"跳技":    {"進場減CD", "技能 CD 減少"},
	// 盾類／敵技（精準 1 階展開）
	"拼圖盾":   {"指定形狀盾"},
	"指定形狀盾": {"拼圖盾"},
	"高C盾":   {"固定連擊盾"},
	"高康盾":   {"固定連擊盾"},
	"五屬擊盾":  {"五屬盾"},
	"五屬盾":   {"無視五屬盾"},
	"紅綠燈":   {"起結有序"},
	"始終盾":   {"起結有序", "紅綠燈"},
	"起結有序":  {"紅綠燈", "始終盾"},
	"禁消":    {"符石禁咒", "不可消除"},
	"符石禁咒":  {"禁消"},
	"擊盾":    {"連擊護盾", "連擊相等盾", "固定連擊盾"},
	"連擊護盾":  {"攻擊次數盾", "無視「連擊護盾」"},
	"攻擊次數盾": {"連擊護盾"},
	"自爆":    {"亡命爆擊"},
	"亡命爆擊":  {"自爆"},
	"附消":    {"附加消除", "淨世", "重置技能"},
	"附加消除":  {"淨世", "附消"},
	"無視砲":   {"加乘及敵人技能"},
	"無視炮":   {"加乘及敵人技能"},
	"流光牌":   {"時光牌"},
	"時光牌":   {"流光牌", "流光"},
	"%盾":    {"%防禦盾", "％防禦盾", "防禦盾"},
	"％盾":    {"%防禦盾", "％防禦盾", "防禦盾"},
	"百分比盾":  {"%防禦盾", "％防禦盾", "防禦盾"},
	"減傷盾":   {"指定減傷抗性敵技", "首消多種減傷盾"},
	"減傷抗性":  {"指定減傷抗性敵技"},
	"開技代價":  {"開技消耗代價"},
	"能力點":   {"能力點代價", "戰力點"},
	"強化盾":   {"強化突破", "強化符石盾"},
	"強化突破":  {"強化盾"},
	"十字盾":   {"十字限盾"},
	"十字限盾":  {"十字盾"},
	"T字盾":   {"T字限盾"},
	"L字盾":   {"L字限盾"},
	"數字盾":   {"首消粒數盾"},
	"反首消盾":  {"反首消符石盾"},
	"全首消盾":  {"全版消除盾", "全消盾"},
	"全消盾":   {"全版消除盾", "首消全版盾"},
	"全版消除盾": {"全消盾", "首消全版盾"},
	"組數盾":   {"首消組數屬性符石盾"},
	"陰陽盾":   {"首殺盾"},
	// 障礙／狀態／回復
	"擋死":  {"意志"},
	"加護珠": {"加護", "加護符石", "加護符石盾"},
	// 加護符石／聖果／機制消耗／靈魂值／破壞輪／龍刻武裝
	"加護符石":  {"加護符石盾", "加護珠"},
	"加護符石盾": {"加護符石", "加護珠"},
	"毒蝕聖果":  {"不朽聖果", "聖果"},
	"不朽聖果":  {"毒蝕聖果", "聖果"},
	"聖果":    {"毒蝕聖果", "不朽聖果"},
	"兩相消耗":  {"機制殺", "敵技減傷", "無視兩相消耗"},
	"機制殺":   {"兩相消耗", "敵技減傷"},
	"敵技減傷":  {"兩相消耗", "機制殺", "敵技減傷至 0"},
	"生命枯竭":  {"靈魂值", "LP"},
	"靈魂值":   {"生命枯竭", "LP"},
	"破壞輪":   {"破壞輪圖示"},
	"破壞輪圖示": {"破壞輪"},
	"龍刻武裝":  {"武裝龍刻", "龍刻"},
	"武裝龍刻":  {"龍刻武裝", "龍刻"},
	"龍刻":    {"龍刻武裝"},
	"電擊珠":   {"電擊符石處理", "電擊"},
	"砲擊":    {"炮擊"},
	"直傷砲":   {"直傷", "直傷炮"},
	"溢補炮":   {"溢補"},
	"溢補砲":   {"溢補"},
	"黑白":    {"移形換影", "黑白符石"},
	"黑白珠":   {"移形換影", "黑白符石"},
	"迷惑符石":  {"移形換影"},
	"迷惑":    {"移形換影"},
	"改變CD":  {"敵方 CD 調整／首次攻擊 CD"},
	"首攻CD":  {"敵方 CD 調整／首次攻擊 CD"},
	"減傷狀態":  {"敵方減傷狀態（含減傷99%／100%減傷狀態）"},
	"減傷99%": {"敵方減傷狀態（含減傷99%／100%減傷狀態）"},
	"隊長技失效": {"隊長技失效／封鎖"},
	"啟動盾":   {"啟動防禦盾"},
	"裝甲破壞":  {"敵方減防（裝甲破壞）"},
	"無敵":    {"無敵（攻擊傷害無效）"},
	"無限回復":  {"即效永生／無限回復／復甦"},
	"即效永生":  {"即效永生／無限回復／復甦"},
	"食物盾":   {"符石護盾（含食物盾）"},
	"嗜血狂刀":  {"可減傷百分比攻擊（如嗜血狂刀）"},
	"種族符石":  {"種族符石轉換"},
	"碎裂":    {"碎裂位置"},
	"光牢":    {"連環光牢"},
	"封技":    {"技能封鎖"},
	"解鎖":    {"解除技能封鎖", "技能回復"},
	"解封":    {"解除技能封鎖", "技能回復"},
}

// expandQuery 回傳查詢字串本身與其直接別名（去重、保序、去除空白）。
func expandQuery(q string) []string {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil
	}
	out := []string{q}
	seen := map[string]bool{q: true}
	for _, alias := range communityAliases[q] {
		alias = strings.TrimSpace(alias)
		if alias == "" || seen[alias] {
			continue
		}
		seen[alias] = true
		out = append(out, alias)
	}
	return out
}

// expandQueryRich 除精確對照表外，進一步展開兩跳別名、去掉「無視/解除/」前綴的詞根，
// 以及複合句中的局部別名替換（例：「無視始終盾」→「無視起結有序」、「起結有序」、「紅綠燈」）。
func expandQueryRich(q string) []string {
	base := expandQuery(q)
	if len(base) == 0 {
		return nil
	}
	out := make([]string, 0, len(base)*2)
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, t := range base {
		add(t)
	}
	// 第二跳展開（例：「紅綠燈」→「起結有序」→「始終盾」）
	for _, t := range append([]string(nil), out...) {
		for _, a := range communityAliases[t] {
			add(a)
		}
	}
	// 去除常見動詞／括號前綴（「無視「強化突破」」→「強化突破」）
	clean := strings.NewReplacer("「", "", "」", "", "『", "", "』", "").Replace(strings.TrimSpace(q))
	add(clean)
	for _, pref := range []string{"無視", "解除", "還原", "破"} {
		if strings.HasPrefix(clean, pref) && len(clean) > len(pref) {
			stem := strings.TrimSpace(strings.TrimPrefix(clean, pref))
			if stem != "" {
				add(stem)
				for _, a := range communityAliases[stem] {
					add(a)
					add(pref + a)
				}
			}
		}
	}
	// 子字串替換（讓「破紅綠燈」或「隊伍無視始終盾」也能展開）
	for k, vals := range communityAliases {
		if k != clean && strings.Contains(clean, k) {
			for _, v := range vals {
				add(strings.ReplaceAll(clean, k, v))
				add(v)
			}
		}
	}
	return out
}

// expandQueryWithDB 結合靜態對照表與資料庫 community_terms（僅於 term／aliases 實際命中時納入）。
func (a *API) expandQueryWithDB(q string) []string {
	out := expandQueryRich(q)
	if len(out) == 0 || a == nil || a.DB == nil {
		return out
	}
	seen := make(map[string]bool, len(out))
	for _, t := range out {
		seen[t] = true
	}
	clean := strings.TrimSpace(q)
	terms, err := a.DB.SearchTerms(clean, "", 6)
	if err != nil {
		return out
	}
	for _, ct := range terms {
		matched := strings.EqualFold(ct.Term, clean)
		if !matched {
			for _, al := range ct.Aliases {
				if strings.EqualFold(strings.TrimSpace(al), clean) {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}
		if t := strings.TrimSpace(ct.Term); t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
		for _, al := range ct.Aliases {
			if a := strings.TrimSpace(al); a != "" && !seen[a] {
				seen[a] = true
				out = append(out, a)
			}
		}
	}
	return out
}

// expandTerms 回傳多個查詢的展開結果（去重、保序）。
func expandTerms(qs ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, q := range qs {
		for _, t := range expandQuery(q) {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return out
}

// findTagsExpanded 先以精準／直接別名（expandQuery）查標籤，避免「無視拼圖盾」被拆根反查敵技蓋過；
// 若全無命中再以完整複合展開＋community_terms（expandQueryWithDB）兜底，依 slug 去重保序。
func (a *API) findTagsExpanded(query string, limit int) ([]model.Tag, error) {
	var out []model.Tag
	seen := map[string]bool{}
	collect := func(terms []string) error {
		for _, term := range terms {
			part, err := a.DB.FindTags(term, limit)
			if err != nil {
				return err
			}
			for _, t := range part {
				if seen[t.Slug] {
					continue
				}
				seen[t.Slug] = true
				out = append(out, t)
			}
		}
		return nil
	}
	if err := collect(expandQuery(query)); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		if err := collect(a.expandQueryWithDB(query)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// enemySkillsExpanded 以展開後的查詢詞查敵技，依技能名去重、保序，總數不超過 limit。
func (a *API) enemySkillsExpanded(query, family string, limit int) ([]model.Skill, error) {
	var out []model.Skill
	seen := map[string]bool{}
	for _, term := range a.expandQueryWithDB(query) {
		if limit > 0 && len(out) >= limit {
			break
		}
		part, err := a.DB.EnemySkills(term, family, limit)
		if err != nil {
			return nil, err
		}
		for i := range part {
			if seen[part[i].Name] {
				continue
			}
			seen[part[i].Name] = true
			out = append(out, part[i])
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
