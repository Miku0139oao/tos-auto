// 社群統稱 → 官方詞彙的查詢展開。
//
// 玩家常用統稱與官方名稱不同（「拼圖盾」＝官方「指定形狀盾」、「塗珠」＝官方「轉化」、
// 「紅綠燈」＝官方「起結有序」…），檢索時只看字面會漏。此表在查詢層展開別名，
// 讓兩邊詞彙都查得到；只收「官方詞在資料中確實存在、且查詢有增益」的對照
// （2026-12-11 以 team_skills／enemy skills 實測命中數驗證）。
package toolapi

import (
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

// communityAliases 是統稱 → 官方詞的對照表（可雙向收錄以增加召回）。
var communityAliases = map[string][]string{
	// 轉珠／版面
	"塗珠":   {"轉化"},
	"轉版":   {"轉化"},
	"固版":   {"固定版面"},
	"固板":   {"固定版面"},
	"定版":   {"固定版面"},
	"排珠":   {"固定版面"},
	"首消":   {"首批消除"},
	"加C":   {"增加Combo"},
	"加康":   {"增加Combo"},
	"延秒":   {"延長轉珠時間"},
	"屬性相剋": {"屬性剋制"},
	// 盾類
	"拼圖盾":   {"指定形狀盾"},
	"指定形狀盾": {"拼圖盾"},
	"高C盾":   {"固定連擊盾"},
	"高康盾":   {"固定連擊盾"},
	"五屬擊盾":  {"五屬盾"},
	"紅綠燈":   {"起結有序"},
	// 效果
	"擋死":  {"意志"},
	"加護珠": {"加護", "加護符石"},
	"電擊珠": {"電擊符石處理", "電擊"},
	"砲擊":  {"炮擊"},
	"直傷砲": {"直傷", "直傷炮"},
	"溢補炮": {"溢補"},
	"溢補砲": {"溢補"},
}

// expandQuery 回傳查詢字串本身與其官方別名（去重、保序、去除空白）。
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

// findTagsExpanded 以展開後的查詢詞查標籤，依 slug 去重、保序。
func (a *API) findTagsExpanded(query string, limit int) ([]model.Tag, error) {
	var out []model.Tag
	seen := map[string]bool{}
	for _, term := range expandQuery(query) {
		part, err := a.DB.FindTags(term, limit)
		if err != nil {
			return nil, err
		}
		for _, t := range part {
			if seen[t.Slug] {
				continue
			}
			seen[t.Slug] = true
			out = append(out, t)
		}
	}
	return out, nil
}

// enemySkillsExpanded 以展開後的查詢詞查敵技，依技能名去重、保序。
func (a *API) enemySkillsExpanded(query, family string, limit int) ([]model.Skill, error) {
	var out []model.Skill
	seen := map[string]bool{}
	for _, term := range expandQuery(query) {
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
	return out, nil
}
