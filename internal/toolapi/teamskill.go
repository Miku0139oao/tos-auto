// 隊伍技查詢：卡片詳情附帶隊伍技，另提供以卡名／卡號或關鍵字檢索。
package toolapi

import (
	"errors"
	"strconv"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// RelatedCard 是隊伍技的關聯對象：ID 為卡號（Name 為解析出的卡名），
// 或只有 Name 的系列名（tos-tools 的 relative 混用卡號與系列名）。
type RelatedCard struct {
	ID   int    `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// TeamSkillView 是一條隊伍技的可讀視圖。
type TeamSkillView struct {
	CardID       int           `json:"card_id"`
	CardName     string        `json:"card_name,omitempty"`
	Seq          int           `json:"seq"`
	Description  string        `json:"description"`
	Activate     string        `json:"activate,omitempty"`
	SkillTags    []string      `json:"skill_tags,omitempty"`
	ActivateTags []string      `json:"activate_tags,omitempty"`
	Relative     []RelatedCard `json:"relative,omitempty"`
	AlsoOn       []RelatedCard `json:"also_on,omitempty"` // 相同技能內容的其他卡（進化鏈等）
}

// ErrTeamSkillUsage 表示既沒給卡片也沒給關鍵字。
var ErrTeamSkillUsage = errors.New("需提供卡片（編號／名稱／別名）或關鍵字 query")

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func splitCSVInts(s string) []int {
	var out []int
	for _, p := range splitCSV(s) {
		if n, err := strconv.Atoi(p); err == nil && n > 0 {
			out = append(out, n)
		}
	}
	return out
}

// splitRelative 解析 relative 欄：數字是卡號，其餘是系列名（兩者都保留）。
func splitRelative(s string) []RelatedCard {
	var out []RelatedCard
	for _, p := range splitCSV(s) {
		if n, err := strconv.Atoi(p); err == nil {
			if n > 0 {
				out = append(out, RelatedCard{ID: n})
			}
			continue
		}
		out = append(out, RelatedCard{Name: p})
	}
	return out
}

// teamSkillErr 把「舊資料庫沒有 team_skills 表」轉成可行動的提示。
func teamSkillErr(err error) error {
	if err != nil && strings.Contains(err.Error(), "no such table: team_skills") {
		return errors.New("隊伍技資料尚未初始化（資料庫為舊版 schema）；請執行 tos-tool team-skill fetch，或讓 scraper 重建資料庫")
	}
	return err
}

// buildTeamSkillViews 把 DB 列轉成視圖，並批次解析關聯卡名。
func (a *API) buildTeamSkillViews(rows []db.TeamSkill) ([]TeamSkillView, error) {
	ids := make(map[int]bool)
	for _, r := range rows {
		for _, id := range splitCSVInts(r.Relative) {
			ids[id] = true
		}
	}
	idList := make([]int, 0, len(ids))
	for id := range ids {
		idList = append(idList, id)
	}
	names, err := a.DB.TeamSkillCardNames(idList)
	if err != nil {
		return nil, teamSkillErr(err)
	}
	out := make([]TeamSkillView, 0, len(rows))
	for _, r := range rows {
		v := TeamSkillView{
			CardID:       r.CardID,
			CardName:     r.CardName,
			Seq:          r.Seq,
			Description:  r.Description,
			Activate:     r.Activate,
			SkillTags:    splitCSV(r.SkillTags),
			ActivateTags: splitCSV(r.ActivateTags),
			Relative:     splitRelative(r.Relative),
		}
		for i := range v.Relative {
			if v.Relative[i].ID > 0 {
				v.Relative[i].Name = names[v.Relative[i].ID]
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// teamSkillsForIdent 依識別碼找隊伍技：cards 表 → 卡號直查 → 卡名直查。
// tos-tools 的卡片可能比維基快照新，所以在 cards 查無時仍可直接用卡號／卡名查。
func (a *API) teamSkillsForIdent(ident string) ([]db.TeamSkill, error) {
	ident = strings.TrimSpace(ident)
	if c, _, err := a.DB.GetCard(ident); err == nil && c != nil {
		rows, err := a.DB.TeamSkillsForCard(c.ID)
		if err == nil && len(rows) > 0 {
			return rows, nil
		}
	}
	if n, err := strconv.Atoi(ident); err == nil {
		rows, err := a.DB.TeamSkillsForCard(n)
		return rows, teamSkillErr(err)
	}
	rows, err := a.DB.TeamSkillsForName(ident)
	return rows, teamSkillErr(err)
}

// TeamSkill 查詢隊伍技：
//   - card 非空：以卡片識別碼（編號／名稱／別名）解析後回傳該卡全部隊伍技。
//   - query 非空：以關鍵字檢索描述、發動條件、卡名與標籤。
//
// card 與 query 只能擇一；limit 只套用在關鍵字檢索（預設 10，上限 50）。
func (a *API) TeamSkill(card, query string, limit int) ([]TeamSkillView, error) {
	card = strings.TrimSpace(card)
	query = strings.TrimSpace(query)
	if card != "" && query != "" {
		return nil, errors.New("card 與 query 請擇一提供（查單卡用 card，關鍵字檢索用 query）")
	}
	if card != "" {
		rows, err := a.teamSkillsForIdent(card)
		if err != nil {
			return nil, err
		}
		views, err := a.buildTeamSkillViews(rows)
		if err != nil {
			return nil, err
		}
		if len(views) == 0 {
			return nil, errors.New("找不到卡片 " + card + " 的隊伍技（可能該卡沒有隊伍技，或尚未匯入隊伍技資料）")
		}
		return views, nil
	}
	if query == "" {
		return nil, ErrTeamSkillUsage
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	// 統稱展開：例如「塗珠」同時以官方詞「轉化」查，兩邊詞彙都找得到。
	// 多抓一些以抵銷下面的同內容合併。
	fetchLimit := limit * 3
	var rows []db.TeamSkill
	seen := map[[2]int]bool{}
	for _, term := range expandQuery(query) {
		part, err := a.DB.SearchTeamSkills(term, fetchLimit)
		if err != nil {
			return nil, teamSkillErr(err)
		}
		for _, r := range part {
			key := [2]int{r.CardID, r.Seq}
			if seen[key] {
				continue
			}
			seen[key] = true
			rows = append(rows, r)
			if len(rows) >= fetchLimit {
				break
			}
		}
		if len(rows) >= fetchLimit {
			break
		}
	}
	// 同內容技能（進化鏈各型態共用同一段原文）合併成一筆：
	// 查詢已按版本新→舊排序，代表卡即現行版本；其餘卡片列 also_on。
	type skillGroup struct {
		rep  db.TeamSkill
		also []RelatedCard
	}
	groups := make([]*skillGroup, 0, len(rows))
	byContent := make(map[string]*skillGroup, len(rows))
	for _, r := range rows {
		key := r.Description + "\x00" + r.Activate
		g := byContent[key]
		if g == nil {
			byContent[key] = &skillGroup{rep: r}
			groups = append(groups, byContent[key])
			continue
		}
		if r.CardID == g.rep.CardID {
			continue
		}
		dup := false
		for _, rc := range g.also {
			if rc.ID == r.CardID {
				dup = true
				break
			}
		}
		if !dup {
			g.also = append(g.also, RelatedCard{ID: r.CardID, Name: r.CardName})
		}
	}
	if len(groups) > limit {
		groups = groups[:limit]
	}
	reps := make([]db.TeamSkill, len(groups))
	for i, g := range groups {
		reps[i] = g.rep
	}
	views, err := a.buildTeamSkillViews(reps)
	if err != nil {
		return nil, err
	}
	for i := range views {
		views[i].AlsoOn = groups[i].also
	}
	return views, nil
}
