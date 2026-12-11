// Package toolapi 是 CLI 與 MCP server 共用的高階查詢 API：
// 把資料庫查詢組合成攻略需要的視圖（卡片＋技能、關卡＋波次＋敵技、解盾對照）。
package toolapi

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
)

// API 是工具層的進入點。
type API struct {
	DB *db.DB
	// Portrait 取得卡片角色圖（nil 表示不抓圖，改用屬性色塊）。
	// 正式入口（CLI／MCP）會設為 WikiPortrait()；測試可注入假資料。
	Portrait PortraitFunc
	// userID 是本次請求的身分（0＝共享層／本機模式）。僅能透過 ForUser 設定。
	userID int64
	// limits 是筆記配額（nil＝不限制，本機模式）。
	limits *Limits
}

// Limits 是每位使用者的筆記配額（serve 模式由伺服器傳入；本機模式為 nil）。
type Limits struct {
	MaxNotes     int64 // 私人筆記則數上限
	MaxNoteChars int   // 單則筆記字元上限（rune）
	MaxNoteBytes int64 // 私人筆記總位元組上限（LENGTH(text) 合計）
}

// DefaultLimits 是 serve 模式的預設配額（design-spec §8）。
var DefaultLimits = &Limits{MaxNotes: 1000, MaxNoteChars: 4000, MaxNoteBytes: 2 << 20}

// ForUser 回傳以指定使用者身分運作的淺拷貝。
// 每個請求都必須使用獨立實例，絕不可改動共用 API 的身分（會造成跨租戶資料外洩）。
func (a *API) ForUser(userID int64, limits *Limits) *API {
	c := *a
	c.userID = userID
	c.limits = limits
	return &c
}

// UserID 回傳目前請求的身分（0＝共享層／本機模式）。
func (a *API) UserID() int64 { return a.userID }

// New 建立 API。
func New(d *db.DB) *API { return &API{DB: d} }

// ───────────────────────── 共用視圖 ─────────────────────────

// SkillBrief 是技能摘要視圖（輸出精簡，適合 LLM 閱讀）。
type SkillBrief struct {
	Name   string `json:"name"`
	Kind   string `json:"kind,omitempty"`
	Family string `json:"family,omitempty"`
	Effect string `json:"effect,omitempty"`
	MaxCD  int    `json:"max_cd,omitempty"`
	MinCD  int    `json:"min_cd,omitempty"`
	MaxEP  int    `json:"max_ep,omitempty"`
	MinEP  int    `json:"min_ep,omitempty"`
}

// BriefFromSkill 由完整技能產生摘要。
func BriefFromSkill(s *model.Skill) *SkillBrief {
	if s == nil {
		return nil
	}
	return &SkillBrief{
		Name:   s.Name,
		Kind:   s.Kind,
		Family: s.Family,
		Effect: strings.TrimSpace(s.Effect),
		MaxCD:  s.MaxCD,
		MinCD:  s.MinCD,
		MaxEP:  s.MaxEP,
		MinEP:  s.MinEP,
	}
}

// CardMini 是卡片的最小識別資訊。
type CardMini struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Attr string `json:"attr,omitempty"`
	Race string `json:"race,omitempty"`
	Star int    `json:"star,omitempty"`
}

func miniFromCard(c model.Card) CardMini {
	return CardMini{ID: c.ID, Name: c.Name, Attr: c.Attr, Race: c.Race, Star: c.Star}
}

// tagNames 將 slug 清單轉為中文顯示名（找不到定義時原樣輸出）。
func (a *API) tagNames(slugs []string) []string {
	if len(slugs) == 0 {
		return nil
	}
	defs, err := a.DB.TagsBySlugs(slugs)
	nameBySlug := map[string]string{}
	if err == nil {
		for _, t := range defs {
			if t.Name != "" {
				nameBySlug[t.Slug] = t.Name
			}
		}
	}
	out := make([]string, 0, len(slugs))
	for _, s := range slugs {
		if n, ok := nameBySlug[s]; ok {
			out = append(out, n)
		} else {
			out = append(out, s)
		}
	}
	return out
}

// ───────────────────────── 卡片 ─────────────────────────

// CardView 是卡片詳情視圖。
type CardView struct {
	Card         model.Card      `json:"card"`
	TagNames     []string        `json:"tag_names,omitempty"`
	ActiveSkill  *SkillBrief     `json:"active_skill,omitempty"`
	ActiveSkill2 *SkillBrief     `json:"active_skill2,omitempty"`
	LeaderSkill  *SkillBrief     `json:"leader_skill,omitempty"`
	TeamSkills   []TeamSkillView `json:"team_skills,omitempty"`
	Notes        []db.AgentNote  `json:"notes,omitempty"`      // Agent 筆記（tos_remember 寫入）
	MatchedBy    string          `json:"matched_by,omitempty"` // id / name / alias / fuzzy
}

// Card 解析並組合卡片詳情。
func (a *API) Card(ident string) (*CardView, error) {
	c, how, err := a.DB.GetCard(ident)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("找不到卡片 %q", ident)
		}
		return nil, err
	}
	v := &CardView{Card: *c, MatchedBy: how}
	v.TagNames = a.tagNames(c.Tags)
	if c.ActiveSkill != "" {
		if s, err := a.DB.GetSkill(c.ActiveSkill, "active"); err == nil {
			v.ActiveSkill = BriefFromSkill(s)
		} else if s, err := a.DB.GetSkill(c.ActiveSkill, ""); err == nil {
			v.ActiveSkill = BriefFromSkill(s)
		}
	}
	if c.ActiveSkill2 != "" {
		if s, err := a.DB.GetSkill(c.ActiveSkill2, ""); err == nil {
			v.ActiveSkill2 = BriefFromSkill(s)
		}
	}
	if c.LeaderSkill != "" {
		if s, err := a.DB.GetSkill(c.LeaderSkill, "leader"); err == nil {
			v.LeaderSkill = BriefFromSkill(s)
		} else if s, err := a.DB.GetSkill(c.LeaderSkill, ""); err == nil {
			v.LeaderSkill = BriefFromSkill(s)
		}
	}
	if rows, err := a.DB.TeamSkillsForCard(c.ID); err == nil && len(rows) > 0 {
		if views, err := a.buildTeamSkillViews(rows); err == nil {
			v.TeamSkills = views
		}
	}
	v.Notes = a.NotesForCard(c.ID, c.Name)
	return v, nil
}

// ───────────────────────── 技能 ─────────────────────────

// SkillView 是技能詳情視圖。
type SkillView struct {
	Skill    model.Skill `json:"skill"`
	TagNames []string    `json:"tag_names,omitempty"`
	Owners   []CardMini  `json:"owners,omitempty"` // 持有此技能的代表卡片
}

// Skill 解析並組合技能詳情。
func (a *API) Skill(name, kind string) (*SkillView, error) {
	s, err := a.DB.GetSkill(name, kind)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("找不到技能 %q", name)
		}
		return nil, err
	}
	v := &SkillView{Skill: *s}
	v.TagNames = a.tagNames(s.Tags)
	switch s.Kind {
	case "active", "leader":
		owners, err := a.DB.CardsWithSkill(s.Name, s.Kind, 12)
		if err == nil {
			for _, c := range owners {
				v.Owners = append(v.Owners, miniFromCard(c))
			}
		}
	}
	return v, nil
}

// EnemySkills 檢索敵人技能摘要（查詢會展開社群統稱，如「紅綠燈」→官方「起結有序」）。
func (a *API) EnemySkills(q, family string, limit int) ([]SkillBrief, error) {
	if strings.TrimSpace(q) == "" {
		skills, err := a.DB.EnemySkills(q, family, limit)
		if err != nil {
			return nil, err
		}
		out := make([]SkillBrief, 0, len(skills))
		for i := range skills {
			out = append(out, *BriefFromSkill(&skills[i]))
		}
		return out, nil
	}
	merged, err := a.enemySkillsExpanded(q, family, limit)
	if err != nil {
		return nil, err
	}
	out := make([]SkillBrief, 0, len(merged))
	for i := range merged {
		out = append(out, *BriefFromSkill(&merged[i]))
	}
	return out, nil
}

// Families 列出敵技家族。
func (a *API) Families() ([]db.FamilyCount, error) {
	fams, err := a.DB.EnemyFamilies()
	if err != nil {
		return nil, err
	}
	if fams == nil {
		fams = []db.FamilyCount{}
	}
	return fams, nil
}

// ───────────────────────── 關卡 ─────────────────────────

// WaveView 是關卡波次的完整視圖（含敵技效果解析）。
type WaveView struct {
	model.Wave
	CardAttr string       `json:"card_attr,omitempty"` // 敵人卡屬性（波次未標註時取自卡片資料）
	Skills   []SkillBrief `json:"skills,omitempty"`
}

// StageView 是關卡詳情視圖。
type StageView struct {
	Stage model.Stage `json:"stage"`
	Waves []WaveView  `json:"waves"`
}

// Stage 解析並組合關卡詳情（同名多子關卡會全部回傳）。
func (a *API) Stage(ident string, limit int) ([]StageView, error) {
	stages, err := a.DB.FindStages(ident, limit)
	if err != nil {
		return nil, err
	}
	if len(stages) == 0 {
		return nil, fmt.Errorf("找不到關卡 %q", ident)
	}
	// 收集所有敵技名稱，一次查詢
	var allNames []string
	for _, st := range stages {
		for _, w := range st.Waves {
			allNames = append(allNames, w.ESNames...)
		}
	}
	skillBy := map[string]*model.Skill{}
	if len(allNames) > 0 {
		if m, err := a.DB.SkillsByNames(allNames); err == nil {
			skillBy = m
		}
	}
	cardCache := map[int]*model.Card{}
	var views []StageView
	for _, st := range stages {
		sv := StageView{Stage: st}
		for _, w := range st.Waves {
			wv := WaveView{Wave: w}
			if w.CardID > 0 {
				if c, ok := cardCache[w.CardID]; ok {
					if wv.EnemyName == "" && c != nil {
						wv.EnemyName = c.Name
					}
					if wv.CardAttr == "" && c != nil {
						wv.CardAttr = c.Attr
					}
				} else {
					c, _, err := a.DB.GetCard(strconv.Itoa(w.CardID))
					if err == nil && c != nil {
						cardCache[w.CardID] = c
						if wv.EnemyName == "" {
							wv.EnemyName = c.Name
						}
						if wv.CardAttr == "" {
							wv.CardAttr = c.Attr
						}
					}
				}
			}
			// ESIDs/ESNames 為平行陣列；名稱缺漏時以 id 佔位，避免位置錯配。
			if len(w.ESIDs) == 0 {
				for _, name := range w.ESNames {
					if s, ok := skillBy[name]; ok {
						wv.Skills = append(wv.Skills, *BriefFromSkill(s))
					} else {
						wv.Skills = append(wv.Skills, SkillBrief{Name: name})
					}
				}
			} else {
				for i, id := range w.ESIDs {
					name := ""
					if i < len(w.ESNames) {
						name = w.ESNames[i]
					}
					if name == "" {
						wv.Skills = append(wv.Skills, SkillBrief{Name: "ES" + id + "（名稱未解析）"})
						continue
					}
					if s, ok := skillBy[name]; ok {
						wv.Skills = append(wv.Skills, *BriefFromSkill(s))
					} else {
						wv.Skills = append(wv.Skills, SkillBrief{Name: name})
					}
				}
			}
			sv.Waves = append(sv.Waves, wv)
		}
		views = append(views, sv)
	}
	return views, nil
}

// ───────────────────────── 解盾對照 ─────────────────────────

// CounterMatch 是一個敵技家族/標籤的破解對照。
type CounterMatch struct {
	Tag          model.Tag             `json:"tag"`
	EnemySkills  []SkillBrief          `json:"enemy_skills,omitempty"`  // 家族代表成員
	CounterCards map[string][]CardMini `json:"counter_cards,omitempty"` // 卡片標籤 slug → 範例卡
}

// CounterView 是解盾查詢結果。
type CounterView struct {
	Query   string         `json:"query"`
	Matches []CounterMatch `json:"matches"`
}

// Counters 查詢敵技的破解手段：先對標籤定義，找不到時以敵技名稱/家族反推。
func (a *API) Counters(query string, limit int) (*CounterView, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	cv := &CounterView{Query: query}
	// 先取寬一點的候選（至少 20 個），再做「敵技家族優先」與截斷；
	// 否則 limit 很小時，第一列若是卡片標籤，家族 counters 永遠不會出現。
	fetchLimit := limit
	if fetchLimit < 20 {
		fetchLimit = 20
	}
	tags, err := a.findTagsExpanded(query, fetchLimit)
	if err != nil {
		return nil, err
	}
	// 以敵技家族為主：有 enemy-kind 命中時忽略卡片標籤的模糊命中
	var enemyTags []model.Tag
	for _, t := range tags {
		if t.Kind == "enemy" {
			enemyTags = append(enemyTags, t)
		}
	}
	if len(enemyTags) > 0 {
		tags = enemyTags
	}
	seen := map[string]bool{}
	var matches []CounterMatch
	addMatch := func(t model.Tag) {
		if seen[t.Slug] {
			return
		}
		seen[t.Slug] = true
		m := CounterMatch{Tag: t}
		family := t.Family
		if family == "" && t.Kind == "enemy" {
			family = t.Name
		}
		if family != "" {
			if skills, err := a.DB.EnemySkills("", family, 6); err == nil {
				for i := range skills {
					m.EnemySkills = append(m.EnemySkills, *BriefFromSkill(&skills[i]))
				}
			}
		}
		for _, ctr := range t.Counters {
			if ctr.Type != "card_tag" {
				continue
			}
			cards, err := a.DB.CardsByTag(ctr.Value, 6)
			if err != nil || len(cards) == 0 {
				continue
			}
			if m.CounterCards == nil {
				m.CounterCards = map[string][]CardMini{}
			}
			for _, c := range cards {
				m.CounterCards[ctr.Value] = append(m.CounterCards[ctr.Value], miniFromCard(c))
			}
		}
		matches = append(matches, m)
	}
	for _, t := range tags {
		addMatch(t)
	}
	// 以敵技名稱搜尋，把命中敵技的家族也納入（含 DetectFamilies 產生的家族標籤）；
	// 查詢會展開社群統稱（如「紅綠燈」→「起結有序」）。
	skills, err := a.enemySkillsExpanded(query, "", 12)
	if err != nil {
		return nil, err
	}
	for _, s := range skills {
		candidates := append([]string{}, s.Tags...)
		if s.Family != "" {
			candidates = append(candidates, s.Family)
		}
		for _, cand := range candidates {
			if ftags, err := a.DB.FindTags(cand, 3); err == nil {
				for _, t := range ftags {
					if t.Kind == "enemy" {
						addMatch(t)
					}
				}
			}
		}
	}
	if len(matches) > limit {
		matches = matches[:limit]
	}
	cv.Matches = matches
	return cv, nil
}

// ───────────────────────── 其他 ─────────────────────────

// Search 直接轉發資料庫檢索（無命中時回傳空陣列而非 null）。
func (a *API) Search(opt db.SearchOptions) ([]db.Hit, error) {
	hits, err := a.DB.Search(opt)
	if err != nil {
		return nil, err
	}
	if hits == nil {
		hits = []db.Hit{}
	}
	return hits, nil
}

// Stages 列出關卡（不含波次）。
func (a *API) Stages(category, since string, limit int) ([]model.Stage, error) {
	stages, err := a.DB.ListStages(category, since, limit)
	if err != nil {
		return nil, err
	}
	if stages == nil {
		stages = []model.Stage{}
	}
	return stages, nil
}

// Tags 列出標籤定義。
func (a *API) Tags(kind string) ([]model.Tag, error) {
	tags, err := a.DB.ListTags(kind)
	if err != nil {
		return nil, err
	}
	if tags == nil {
		tags = []model.Tag{}
	}
	return tags, nil
}

// TagDetail 是一個標籤的完整視圖（定義＋持有者）。
type TagDetail struct {
	Tag    model.Tag    `json:"tag"`
	Cards  []CardMini   `json:"cards,omitempty"`
	Skills []SkillBrief `json:"skills,omitempty"`
}

// Tag 解析標籤並附上持有卡片/技能範例。
func (a *API) Tag(query string) (*TagDetail, error) {
	t, err := a.DB.ResolveTag(query)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("找不到標籤 %q", query)
		}
		return nil, err
	}
	td := &TagDetail{Tag: *t}
	if cards, err := a.DB.CardsByTag(t.Slug, 15); err == nil {
		for _, c := range cards {
			td.Cards = append(td.Cards, miniFromCard(c))
		}
	}
	if skills, err := a.DB.SkillsByTag(t.Slug, 15); err == nil {
		for i := range skills {
			td.Skills = append(td.Skills, *BriefFromSkill(&skills[i]))
		}
	}
	return td, nil
}

// Stats 轉發資料庫統計。
func (a *API) Stats() (map[string]any, error) { return a.DB.Stats() }

// CardsByTag 依功能標籤找卡片（回傳最小識別資訊）。
func (a *API) CardsByTag(tag string, limit int) ([]CardMini, error) {
	cards, err := a.DB.CardsByTag(tag, limit)
	if err != nil {
		return nil, err
	}
	out := make([]CardMini, 0, len(cards))
	for _, c := range cards {
		out = append(out, miniFromCard(c))
	}
	return out, nil
}
