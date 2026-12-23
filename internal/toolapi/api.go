// Package toolapi 是 CLI 與 MCP server 共用的高階查詢 API：
// 把資料庫查詢組合成攻略需要的視圖（卡片＋技能、關卡＋波次＋敵技、解盾對照）。
package toolapi

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/parser"
)

// API 是工具層的進入點。
type API struct {
	DB *db.DB
	// Portrait 取得卡片角色圖（nil 表示不抓圖，改用屬性色塊）。
	// 正式入口（CLI／MCP）會設為 WikiPortrait()；測試可注入假資料。
	Portrait PortraitFunc
	// SkillIcon 取得敵技圖示（nil 表示不抓圖，改用向量威脅／色點圖徽）。
	SkillIcon SkillIconFunc
	// userID 是本次請求的身分（0＝共享層／本機模式）。僅能透過 ForUser 設定。
	userID int64
	// limits 是筆記配額（nil＝不限制，本機模式）。
	limits *Limits
}

// Limits 是每位使用者的筆記配額（serve 模式由伺服器傳入；本機模式為 nil）。
type Limits struct {
	MaxNotes     int64 // 私人筆記則數上限
	MaxNoteChars int   // 單則筆記字元上限（rune）
	MaxNoteBytes int64 // 私人筆記總位元組上限（UTF-8 位元組合計）
}

// DefaultLimits 是 serve 模式的預設配額（design-spec §8）。
// 2026-12-12 放大：2,000 則／8 MiB（原 1,000／2 MiB），鼓勵使用者把攻略知識留在 Agent 記憶。
var DefaultLimits = &Limits{MaxNotes: 2000, MaxNoteChars: 4000, MaxNoteBytes: 8 << 20}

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
	Name   string   `json:"name"`
	Kind   string   `json:"kind,omitempty"`
	Family string   `json:"family,omitempty"`
	Effect string   `json:"effect,omitempty"`
	Icon   string   `json:"icon,omitempty"`
	Icons  []string `json:"icons,omitempty"` // 整組官方敵技圖示（raw icon、icon2… 併 Icon 欄）
	MaxCD  int      `json:"max_cd,omitempty"`
	MinCD  int      `json:"min_cd,omitempty"`
	MaxEP  int      `json:"max_ep,omitempty"`
	MinEP  int      `json:"min_ep,omitempty"`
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
		Icon:   strings.TrimSpace(s.Icon),
		Icons:  SkillIconFiles(s),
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
	Card              model.Card        `json:"card"`
	TagNames          []string          `json:"tag_names,omitempty"`
	ActiveSkill       *SkillBrief       `json:"active_skill,omitempty"`
	ActiveSkill2      *SkillBrief       `json:"active_skill2,omitempty"`
	LeaderSkill       *SkillBrief       `json:"leader_skill,omitempty"`
	TeamSkills        []TeamSkillView   `json:"team_skills,omitempty"`
	Variants          []CardMini        `json:"variants,omitempty"`           // 同角色較現代／高星變體提醒
	Synergy           *db.CardSynergy   `json:"synergy,omitempty"`            // 進化／變身／合體／造型／羈絆／切換形態／推薦龍刻
	TransformedSkills []SkillBrief      `json:"transformed_skills,omitempty"` // 變身目標形態主動／隊長技摘要
	Dragonware        []DragonwareEntry `json:"dragonware,omitempty"`         // 已解析的推薦／專屬龍刻武裝詳情
	TimeCards         []TimeCard        `json:"time_cards,omitempty"`         // 條件契合的推薦時光牌
	Notes             []db.AgentNote    `json:"notes,omitempty"`              // Agent 筆記（tos_remember 寫入）
	MatchedBy         string            `json:"matched_by,omitempty"`         // id / name / alias / fuzzy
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
	if _, numErr := strconv.Atoi(strings.TrimSpace(ident)); numErr != nil {
		if vars, err := a.DB.FindCardVariants(ident, c.ID, 4); err == nil {
			for _, vc := range vars {
				v.Variants = append(v.Variants, miniFromCard(vc))
			}
		}
	}
	if syn, err := a.DB.LoadCardSynergy(c); err == nil && syn != nil {
		v.Synergy = syn
	}
	if c.TransformTo > 0 {
		if tc, _, err := a.DB.GetCard(strconv.Itoa(c.TransformTo)); err == nil && tc != nil {
			addTransformed := func(name, kind string) {
				if name == "" {
					return
				}
				if sk, err := a.DB.GetSkill(name, kind); err == nil && sk != nil {
					v.TransformedSkills = append(v.TransformedSkills, *BriefFromSkill(sk))
				}
			}
			addTransformed(tc.ActiveSkill, "")
			addTransformed(tc.ActiveSkill2, "")
			addTransformed(tc.LeaderSkill, "leader")
		}
	}
	var preferredDW []db.DragonwareHint
	if v.Synergy != nil {
		preferredDW = v.Synergy.PreferredDragonware
	}
	if dws := DragonwareForCard(int64(c.ID), preferredDW); len(dws) > 0 {
		v.Dragonware = dws
	}
	if tcs := a.timeCardsForCard(c, 4); len(tcs) > 0 {
		v.TimeCards = tcs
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
	// NumericNote 是數字編號同時對應「敵技維基編號（src_id）」與「另一筆技能的資料列 id」
	// 時的撞號提醒：本次依規則回傳 src_id 那筆，若呼叫端要的是另一筆請改用名稱查詢。
	NumericNote string `json:"numeric_note,omitempty"`
}

// displaySkillName 清除技能名稱殘留的維基 HTML／粗體標記（與 SceneSkillsByIDs 的顯示一致）。
func displaySkillName(raw string) string {
	return strings.Join(strings.Fields(parser.NormalizeWikiText(raw)), " ")
}

// skillNameSuggestions 在找不到技能時給出相近的候選名稱：先以敵技名稱／效果／詳細／家族
// 關鍵字比對，再以 FTS 技能檢索補足，正規化並去重後最多 limit 個。
// 讓呼叫端（LLM）能直接改用正確的完整技能名，而不是把效果關鍵字當名稱重複重試。
func (a *API) skillNameSuggestions(query string, limit int) []string {
	query = strings.TrimSpace(query)
	if query == "" || limit <= 0 {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		n := displaySkillName(raw)
		if n == "" || n == query || seen[n] || len(out) >= limit {
			return
		}
		seen[n] = true
		out = append(out, n)
	}
	if skills, err := a.DB.EnemySkills(query, "", 12); err == nil {
		for i := range skills {
			add(skills[i].Name)
		}
	}
	if len(out) < limit {
		if hits, err := a.DB.Search(db.SearchOptions{Query: query, Kind: "skill", Limit: 12}); err == nil {
			for _, h := range hits {
				add(h.Name)
			}
		}
	}
	return out
}

// Skill 解析並組合技能詳情。
func (a *API) Skill(name, kind string) (*SkillView, error) {
	s, err := a.DB.GetSkill(name, kind)
	if err != nil {
		if err == sql.ErrNoRows {
			msg := fmt.Sprintf("找不到技能 %q：數字編號優先視為敵技維基編號（es_ids／src_id），其次 skill.id；也可改用完整技能名（先用 tos_search kind=skill 或 tos_enemy_skills 查名稱）", name)
			if sug := a.skillNameSuggestions(name, 3); len(sug) > 0 {
				quoted := make([]string, len(sug))
				for i, n := range sug {
					quoted[i] = strconv.Quote(n)
				}
				msg += "。相近技能：" + strings.Join(quoted, "、") + "——請改用上列完整名稱查詢（效果關鍵字不是技能名）"
			}
			return nil, errors.New(msg)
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
	// 數字編號撞號：依規則 src_id 優先於 skills.id；若同一數字也是另一技能的資料列 id
	// （例如 tos_search 回傳的 id），明確提示呼叫端改以名稱查詢，避免靜默拿錯技能。
	if n, perr := strconv.Atoi(strings.TrimSpace(name)); perr == nil && n > 0 && int64(n) != s.ID {
		if alt, aerr := a.DB.SkillByID(int64(n)); aerr == nil && alt != nil && alt.ID != s.ID {
			altName := displaySkillName(alt.Name)
			v.NumericNote = fmt.Sprintf("數字 %d 同時是敵技維基編號 %s（%s，本次回傳）與另一筆技能的資料列 id %d（%s）；若你要查的是後者，請改用完整名稱 tos_get_skill(skill=%s)。",
				n, s.SrcID, displaySkillName(s.Name), alt.ID, altName, strconv.Quote(altName))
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

// AdjustmentView 是官方關卡調整紀錄（波次線偵測）。floorId 與維基 stage id
// 不是同一編號，紀錄以關卡名對回維基關卡（名稱取自 missionEvent 佈告任務）。
type AdjustmentView struct {
	FloorID    int    `json:"floor_id"`
	DetectedAt string `json:"detected_at"` // UTC RFC3339
	Headline   string `json:"headline"`    // 一句話摘要（例如「R3／R4 敵技對調：…」）
}

// StageView 是關卡詳情視圖。
type StageView struct {
	Stage       model.Stage    `json:"stage"`
	Briefing    *StageBriefing `json:"briefing,omitempty"`     // 整關機制摘要、解盾建議與警告
	SceneSkills []SkillBrief   `json:"scene_skills,omitempty"` // 場景技（若有）
	Waves       []WaveView     `json:"waves"`
	// OfficialAdjustments 是近半年波次線偵測到的官方關卡調整（新到舊，最多 3 筆）。
	// 官方偶爾會在版本號不變時臨時改關卡（波次敵技、敵人配置），wiki 未必已跟上；
	// 回答攻略或判斷「這關現在長怎樣」前應先看這裡。
	OfficialAdjustments []AdjustmentView `json:"official_adjustments,omitempty"`
}

// Stage 解析並組合關卡詳情（同名多子關卡會全部回傳）。
func (a *API) Stage(ident string, limit int) ([]StageView, error) {
	stages, err := a.DB.FindStages(ident, limit)
	if err != nil {
		return nil, err
	}
	if len(stages) == 0 {
		return nil, fmt.Errorf("找不到關卡 %q：可傳關卡數字編號（搜尋結果的 stage id）、完整關卡名或維基頁面名；名稱不確定時先用 tos_search kind=stage 查", ident)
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
		a.enrichStageBriefing(st, &sv)
		sv.OfficialAdjustments = a.officialAdjustments(st.Name)
		views = append(views, sv)
	}
	return views, nil
}

// officialAdjustments 回傳某關（以維基關卡名對位；同名多子關卡共用）近半年的
// 官方調整紀錄，新到舊最多 3 筆；波次線未啟用或查詢失敗時為 nil（不影響關卡查詢）。
func (a *API) officialAdjustments(stageName string) []AdjustmentView {
	if strings.TrimSpace(stageName) == "" {
		return nil
	}
	changes, err := a.DB.FloorPreviewChangesByTitle(stageName, 3)
	if err != nil || len(changes) == 0 {
		return nil
	}
	cutoff := time.Now().UTC().AddDate(0, -6, 0).Format(time.RFC3339)
	var out []AdjustmentView
	for _, ch := range changes {
		if ch.DetectedAt < cutoff {
			continue
		}
		out = append(out, AdjustmentView{FloorID: ch.FloorID, DetectedAt: ch.DetectedAt, Headline: ch.Headline})
	}
	return out
}

// ───────────────────────── 解盾對照 ─────────────────────────

// CounterMatch 是一個敵技家族/標籤的破解對照。
type CounterMatch struct {
	Tag                model.Tag             `json:"tag"`
	EnemySkills        []SkillBrief          `json:"enemy_skills,omitempty"`        // 家族代表成員
	CounterCards       map[string][]CardMini `json:"counter_cards,omitempty"`       // 卡片標籤 slug → 範例卡（主動/隊長/昇華）
	TeamSkillCounters  []TeamSkillCounter    `json:"team_skill_counters,omitempty"` // 透過隊伍技解盾（附發動條件）
	TimeCardCounters   []TimeCard            `json:"time_card_counters,omitempty"`  // 可直接解決此類敵技的時光牌（L5）
	DragonwareCounters []DragonwareEntry     `json:"dragonware_counters,omitempty"` // 可解決此類敵技的龍刻／武裝
}

// CounterView 是解盾查詢結果。
type CounterView struct {
	Query      string             `json:"query"`
	Matches    []CounterMatch     `json:"matches"`
	TeamSkills []TeamSkillCounter `json:"team_skills,omitempty"` // 隊伍技補充命中
	TimeCards  []TimeCard         `json:"time_cards,omitempty"`  // 對應時光牌推薦
	Dragonware []DragonwareEntry  `json:"dragonware,omitempty"`  // 對應龍刻／武裝推薦
}

// Counters 查詢敵技的破解手段：先對標籤定義，精準家族未命中時才以敵技反推，
// 並同時結合隊伍技與時光牌對策。
func (a *API) Counters(query string, limit int) (*CounterView, error) {
	if limit <= 0 {
		limit = 10
	} else if limit > 50 {
		limit = 50
	}
	expanded := a.expandQueryWithDB(query)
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
		if tcs := a.teamSkillCountersForMatch(t, query, 6); len(tcs) > 0 {
			m.TeamSkillCounters = tcs
		}
		tcTerms := append([]string{t.Name, t.Family}, expanded...)
		if chs := a.searchTimeCards(expandTerms(tcTerms...), 4); len(chs) > 0 {
			m.TimeCardCounters = chs
		}
		dwTerms := []string{t.Name, t.Family}
		if t.Name != "" {
			dwTerms = append(dwTerms, "無視"+t.Name)
		}
		for _, ctr := range t.Counters {
			if ctr.Type == "card_tag" && ctr.Note != "" {
				dwTerms = append(dwTerms, ctr.Note)
			}
		}
		dwTerms = append(dwTerms, expanded...)
		if dws := DragonwareCounterMatches(dwTerms, 4); len(dws) > 0 {
			m.DragonwareCounters = dws
		}
		matches = append(matches, m)
	}
	for _, t := range tags {
		addMatch(t)
	}
	// 僅在未命中策展標籤時（或補足少量），才以敵技反推家族；
	// 且若該敵技名稱/家族與查詢相符，優先取 t.Family 避免複合技拖出 8–10 個無關家族。
	if len(matches) == 0 {
		skills, err := a.enemySkillsExpanded(query, "", 12)
		if err != nil {
			return nil, err
		}
		for _, s := range skills {
			var candidates []string
			if s.Family != "" {
				candidates = append(candidates, s.Family)
			}
			if skillTextRelevant(s, expanded) {
				for _, tg := range s.Tags {
					if tg == s.Family || strings.Contains(strings.ToLower(tg), strings.ToLower(query)) {
						candidates = append(candidates, tg)
					}
				}
				if len(candidates) == 0 {
					candidates = append(candidates, s.Tags...)
				}
			}
			for _, cand := range candidates {
				if ftags, err := a.DB.FindTags(cand, 2); err == nil {
					for _, t := range ftags {
						if t.Kind == "enemy" {
							addMatch(t)
						}
					}
				}
			}
		}
	}
	if len(matches) > limit {
		matches = matches[:limit]
	}
	cv.Matches = matches
	// 頂層補充時光牌、龍刻與隊伍技：就算玩家搜「強化突破」／「流光牌」／「破影魔刀」仍能立刻給對策。
	if tcs := a.searchTimeCards(expanded, 5); len(tcs) > 0 {
		cv.TimeCards = tcs
	}
	if dws := DragonwareCounterMatches(expanded, 4); len(dws) > 0 {
		cv.Dragonware = dws
	}
	if len(matches) == 0 {
		if ts := a.searchTeamSkillCounters(expanded, 6); len(ts) > 0 {
			cv.TeamSkills = ts
		}
	}
	return cv, nil
}

// ───────────────────────── 其他 ─────────────────────────

// Search 執行資料庫檢索，並自動做社群統稱展開與時光牌／龍刻武裝合併搜尋。
func (a *API) Search(opt db.SearchOptions) ([]db.Hit, error) {
	limit := opt.Limit
	if limit <= 0 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	if opt.Kind == "chronon" {
		tcs := a.searchTimeCards(a.expandQueryWithDB(opt.Query), limit)
		out := make([]db.Hit, 0, len(tcs))
		for _, tc := range tcs {
			// 編號用官方圖鑑順序（tc.ID），不是搜尋結果的排序位置。
			out = append(out, db.Hit{Kind: "chronon", ID: int64(tc.ID), Name: tc.Name, Star: tc.Star, Extra: tc.Summary()})
		}
		return out, nil
	}
	if opt.Kind == "dragonware" || opt.Kind == "dragoncore" {
		dws := SearchDragonware(a.expandQueryWithDB(opt.Query), limit)
		out := make([]db.Hit, 0, len(dws))
		for _, dw := range dws {
			out = append(out, db.Hit{
				Kind: "dragoncore", ID: dw.FirstFeverID(), Name: dw.Name, Star: dw.Star,
				Category: dw.KindLabel(), Extra: dw.Summary(),
			})
		}
		return out, nil
	}
	hits, err := a.DB.Search(opt)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(hits))
	for _, h := range hits {
		seen[h.Kind+"\x00"+h.Name] = true
	}
	if strings.TrimSpace(opt.Query) != "" && len(hits) < limit {
		for _, alt := range a.expandQueryWithDB(opt.Query) {
			if alt == strings.TrimSpace(opt.Query) {
				continue
			}
			subOpt := opt
			subOpt.Query = alt
			more, merr := a.DB.Search(subOpt)
			if merr != nil {
				continue
			}
			for _, h := range more {
				k := h.Kind + "\x00" + h.Name
				if seen[k] {
					continue
				}
				seen[k] = true
				hits = append(hits, h)
				if len(hits) >= limit {
					break
				}
			}
			if len(hits) >= limit {
				break
			}
		}
	}
	// 全類檢索（且未套卡片篩選）時附上匹配的時光牌與龍刻／武裝
	if opt.Kind == "" && opt.Attr == "" && opt.Race == "" && opt.MinStar == 0 && opt.MaxStar == 0 && opt.MaxCost == 0 && strings.TrimSpace(opt.Query) != "" {
		expandedQ := a.expandQueryWithDB(opt.Query)
		tcs := a.searchTimeCards(expandedQ, 4)
		for _, tc := range tcs {
			if len(hits) >= limit {
				break
			}
			k := "chronon\x00" + tc.Name
			if seen[k] {
				continue
			}
			seen[k] = true
			hits = append(hits, db.Hit{Kind: "chronon", ID: int64(tc.ID), Name: tc.Name, Star: tc.Star, Extra: tc.Summary()})
		}
		for _, dw := range SearchDragonware(expandedQ, 3) {
			if len(hits) >= limit {
				break
			}
			k := "dragoncore\x00" + dw.Name
			if seen[k] {
				continue
			}
			seen[k] = true
			hits = append(hits, db.Hit{
				Kind: "dragoncore", ID: dw.FirstFeverID(), Name: dw.Name, Star: dw.Star,
				Category: dw.KindLabel(), Extra: dw.Summary(),
			})
		}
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

// CardsByTag 依功能標籤找卡片（支援別名展開，回傳最小識別資訊，熱門現代卡優先）。
func (a *API) CardsByTag(tag string, limit int) ([]CardMini, error) {
	cards, err := a.DB.CardsByTag(tag, limit)
	if err != nil {
		return nil, err
	}
	if len(cards) == 0 {
		for _, alt := range a.expandQueryWithDB(tag) {
			if alt == strings.TrimSpace(tag) {
				continue
			}
			more, merr := a.DB.CardsByTag(alt, limit)
			if merr == nil && len(more) > 0 {
				cards = more
				break
			}
		}
	}
	out := make([]CardMini, 0, len(cards))
	for _, c := range cards {
		out = append(out, miniFromCard(c))
	}
	return out, nil
}
