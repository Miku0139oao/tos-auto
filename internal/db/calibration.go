// 攻略校準與關聯查詢（卡片變體、背包篩選、進化／造型等效、場景技與官方協同資料）。
// 注意：official_assets 的讀取僅於本機庫已有官方資料時補充卡片關聯，絕不回寫
// cards／skills／stages／FTS／tags，確保未含官方資料的種子庫（tos-seed）仍可零錯運作。
package db

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/parser"
)

func escapeLikeStr(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// FindCardVariants 回傳同名／相近名稱的現代高星代表變體（排除指定卡號與造型卡）。
// 供 CardView 提示「伊登」(#125 3★) 等多版本角色的高階/常用卡，避免誤選舊時代卡。
func (d *DB) FindCardVariants(ident string, excludeID int, limit int) ([]model.Card, error) {
	ident = strings.TrimSpace(ident)
	if ident == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 20 {
		limit = 5
	}
	esc := escapeLikeStr(ident)
	like := "%" + esc + "%"
	sep1, sep2, sep3 := "% ‧ "+esc, "%‧ "+esc, "%・"+esc
	rows, err := d.sql.Query(`SELECT `+cardCols+` FROM cards
		WHERE id <> ? AND name LIKE ? ESCAPE '\'
		  AND name NOT LIKE '%造型%'
		  AND race NOT IN ('進化素材','強化素材','素材')
		ORDER BY
		  (CASE WHEN name LIKE ? ESCAPE '\' OR name LIKE ? ESCAPE '\' OR name LIKE ? ESCAPE '\' THEN 0 ELSE 1 END) ASC,
		  COALESCE((SELECT SUM(appearances) FROM extreme_card_stats WHERE card_id = cards.id), 0) DESC,
		  star DESC, id DESC
		LIMIT ?`,
		excludeID, like, sep1, sep2, sep3, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Card
	for rows.Next() {
		c, err := scanCard(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// TeamSkillsMatching 依多個別名展開後的關鍵字／標籤檢索隊伍技，現行版本與熱門卡優先。
func (d *DB) TeamSkillsMatching(terms []string, limit int) ([]TeamSkill, error) {
	if limit <= 0 {
		limit = 10
	} else if limit > 50 {
		limit = 50
	}
	var conds []string
	var args []any
	for _, t := range terms {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		like := likeContains(t)
		// 五個欄位串接後只做一次 LIKE（以「 | 」分隔避免跨欄誤配）：原本每詞五次
		// LIKE 對近五千列全表掃描，解盾查詢動輒數百毫秒。
		conds = append(conds, `(ts.description || ' | ' || ts.activate || ' | ' || ts.skill_tags || ' | ' || ts.activate_tags || ' | ' || ts.card_name) LIKE ? ESCAPE '\'`)
		args = append(args, like)
	}
	if len(conds) == 0 {
		return nil, nil
	}
	args = append(args, limit)
	// 通關次數先聚合一次再 LEFT JOIN（原本的 card_id 相關子查詢每列全表掃
	// extreme_card_stats）；排序語意不變。
	q := `SELECT ts.` + strings.ReplaceAll(teamSkillCols, ", ", ", ts.") + `
		FROM team_skills ts
		LEFT JOIN (SELECT card_id, SUM(appearances) AS total FROM extreme_card_stats GROUP BY card_id) es
		  ON es.card_id = ts.card_id
		WHERE (` + strings.Join(conds, " OR ") + `)
		ORDER BY ts.version_rank DESC,
		  COALESCE(es.total, 0) DESC,
		  ts.card_id DESC, ts.seq
		LIMIT ?`
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		if strings.Contains(err.Error(), "no such table: team_skills") {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	return scanTeamSkills(rows)
}

// CheckupFilterOptions 是背包篩選條件。
type CheckupFilterOptions struct {
	Attr    string
	Race    string
	MinStar int
	MaxStar int
	Tag     string // 可填標籤 slug／中文名或隊伍技關鍵字
	Query   string // 卡名／系列／卡號
	OnlyMax bool
	Limit   int
}

func normalizeAttrFilter(a string) string {
	switch strings.ToLower(strings.TrimSpace(a)) {
	case "w", "water", "水":
		return "水"
	case "f", "fire", "火":
		return "火"
	case "e", "wood", "earth", "木":
		return "木"
	case "l", "light", "光":
		return "光"
	case "d", "dark", "暗":
		return "暗"
	default:
		return strings.TrimSpace(a)
	}
}

func normalizeRaceFilter(r string) string {
	switch strings.ToLower(strings.TrimSpace(r)) {
	case "human", "人", "人類":
		return "人類"
	case "beast", "獸", "獸類":
		return "獸類"
	case "elf", "fairy", "妖", "妖精", "妖精類":
		return "妖精類"
	case "dragon", "龍", "龍類":
		return "龍類"
	case "god", "神", "神族":
		return "神族"
	case "demon", "魔", "魔族":
		return "魔族"
	case "machina", "mech", "機械", "機械族":
		return "機械族"
	default:
		return strings.TrimSpace(r)
	}
}

// CheckupCardsFiltered 依屬性／種族／星數／標籤／關鍵字篩選玩家背包卡片（解決 6★ 核卡被 7-8★ 截斷的問題）。
// 回傳：符合條件的分頁卡片、符合篩選的總種類數、玩家全部滿等卡總數。
func (d *DB) CheckupCardsFiltered(uid int64, opt CheckupFilterOptions) ([]CheckupCard, int, int, error) {
	if uid <= 0 {
		return nil, 0, 0, fmt.Errorf("缺少玩家 UID")
	}
	limit := opt.Limit
	if limit <= 0 {
		limit = 30
	} else if limit > 200 {
		limit = 200
	}

	var totalLevelMax int
	_ = d.sql.QueryRow(`SELECT COUNT(*) FROM checkup_cards WHERE uid = ? AND level_max = 1`, uid).Scan(&totalLevelMax)

	conds := []string{"cc.uid = ?"}
	args := []any{uid}

	if attr := normalizeAttrFilter(opt.Attr); attr != "" {
		conds = append(conds, `(c.attr = ? OR cc.attr = ?)`)
		args = append(args, attr, attr)
	}
	if race := normalizeRaceFilter(opt.Race); race != "" {
		likeRace := likeContains(race)
		shortRace := strings.TrimSuffix(strings.TrimSuffix(race, "類"), "族")
		conds = append(conds, `(c.race = ? OR cc.race = ? OR c.race LIKE ? ESCAPE '\' OR cc.race = ?)`)
		args = append(args, race, race, likeRace, shortRace)
	}
	if opt.MinStar > 0 {
		conds = append(conds, `COALESCE(NULLIF(c.star, 0), cc.star) >= ?`)
		args = append(args, opt.MinStar)
	}
	if opt.MaxStar > 0 {
		conds = append(conds, `COALESCE(NULLIF(c.star, 0), cc.star) <= ?`)
		args = append(args, opt.MaxStar)
	}
	if opt.OnlyMax {
		conds = append(conds, `cc.level_max = 1`)
	}
	if q := strings.TrimSpace(opt.Query); q != "" {
		if id, err := strconv.Atoi(q); err == nil && id > 0 {
			conds = append(conds, `cc.card_id = ?`)
			args = append(args, id)
		} else {
			likeQ := likeContains(q)
			conds = append(conds, `(c.name LIKE ? ESCAPE '\' OR c.series LIKE ? ESCAPE '\')`)
			args = append(args, likeQ, likeQ)
		}
	}
	if tag := strings.TrimSpace(opt.Tag); tag != "" {
		slugs := d.tagSlugs(tag)
		likeTag := likeContains(tag)
		// 同時比對 card_tags（主動／隊長／昇華／已融合標籤）與 team_skills 原文/標籤。
		tagParts := []string{
			`EXISTS (SELECT 1 FROM card_tags ct WHERE ct.card_id = cc.card_id AND ct.tag IN (` + placeholders(len(slugs)) + `))`,
			`EXISTS (SELECT 1 FROM team_skills ts WHERE ts.card_id = cc.card_id AND (ts.skill_tags LIKE ? ESCAPE '\' OR ts.description LIKE ? ESCAPE '\'))`,
		}
		conds = append(conds, `(`+strings.Join(tagParts, " OR ")+`)`)
		args = append(args, anyArgs(slugs)...)
		args = append(args, likeTag, likeTag)
	}

	where := strings.Join(conds, " AND ")
	var totalMatched int
	countSQL := `SELECT COUNT(*) FROM checkup_cards cc LEFT JOIN cards c ON c.id = cc.card_id WHERE ` + where
	if err := d.sql.QueryRow(countSQL, args...).Scan(&totalMatched); err != nil {
		return nil, 0, 0, err
	}

	listSQL := `SELECT cc.card_id, COALESCE(c.name, ''), COALESCE(NULLIF(c.attr, ''), cc.attr),
			COALESCE(NULLIF(c.race, ''), cc.race), COALESCE(NULLIF(c.star, 0), cc.star),
			COALESCE(c.max_level, 0), cc.level, cc.skill_level, cc.enhance_level, cc.level_max
		FROM checkup_cards cc
		LEFT JOIN cards c ON c.id = cc.card_id
		WHERE ` + where + `
		ORDER BY COALESCE(NULLIF(c.star, 0), cc.star) DESC,
			COALESCE((SELECT SUM(appearances) FROM extreme_card_stats WHERE card_id = cc.card_id), 0) DESC,
			cc.level_max DESC,
			cc.card_id DESC
		LIMIT ?`
	rows, err := d.sql.Query(listSQL, append(args, limit)...)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	var out []CheckupCard
	for rows.Next() {
		var c CheckupCard
		var lmax int
		if err := rows.Scan(&c.CardID, &c.Name, &c.Attr, &c.Race, &c.Star,
			&c.MaxLevel, &c.Level, &c.SkillLevel, &c.EnhanceLevel, &lmax); err != nil {
			return nil, 0, 0, err
		}
		c.LevelMax = lmax != 0
		out = append(out, c)
	}
	return out, totalMatched, totalLevelMax, rows.Err()
}

// CardTagsByIDs 批次讀取卡片的功能標籤（card_tags）。
func (d *DB) CardTagsByIDs(ids []int64) (map[int64][]string, error) {
	out := make(map[int64][]string)
	uniq := uniquePositiveIDs(ids)
	if len(uniq) == 0 {
		return out, nil
	}
	const chunk = 400
	for start := 0; start < len(uniq); start += chunk {
		end := start + chunk
		if end > len(uniq) {
			end = len(uniq)
		}
		part := uniq[start:end]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		rows, err := d.sql.Query(`SELECT card_id, tag FROM card_tags WHERE card_id IN (`+placeholders(len(part))+`) ORDER BY card_id, tag`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var cid int64
			var tag string
			if err := rows.Scan(&cid, &tag); err != nil {
				rows.Close()
				return nil, err
			}
			out[cid] = append(out[cid], tag)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// EquivalentCardMap 為目標卡號建立「進化鏈／合體／變身／造型」等效替代卡對照表。
// 優先來自公開 cards 表，若本機庫含有 official_assets.monsterSkins 則再補充官方造型關聯。
func (d *DB) EquivalentCardMap(ids []int64) (map[int64][]int64, error) {
	out := make(map[int64][]int64)
	uniq := uniquePositiveIDs(ids)
	if len(uniq) == 0 {
		return out, nil
	}

	type node struct {
		id, evoFrom, evoTo, transformTo, mergeTo int64
		name                                     string
		mergeFrom                                string
	}
	loaded := map[int64]node{}
	frontier := append([]int64(nil), uniq...)

	// 沿進化／變身／合體鏈展開最多 3 跳，讓 5★→6★→7★ 完整連通。
	for hop := 0; hop < 3 && len(frontier) > 0; hop++ {
		var missing []int64
		for _, id := range frontier {
			if id > 0 {
				if _, ok := loaded[id]; !ok {
					missing = append(missing, id)
				}
			}
		}
		frontier = nil
		if len(missing) == 0 {
			break
		}
		const chunk = 300
		for start := 0; start < len(missing); start += chunk {
			end := start + chunk
			if end > len(missing) {
				end = len(missing)
			}
			part := missing[start:end]
			args := make([]any, len(part))
			for i, id := range part {
				args[i] = id
			}
			ph := placeholders(len(part))
			rows, err := d.sql.Query(`SELECT id, name, evo_from, evo_to, transform_to, merge_to, merge_from FROM cards
				WHERE id IN (`+ph+`) OR evo_from IN (`+ph+`) OR evo_to IN (`+ph+`)`,
				append(args, append(args, args...)...)...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var n node
				if err := rows.Scan(&n.id, &n.name, &n.evoFrom, &n.evoTo, &n.transformTo, &n.mergeTo, &n.mergeFrom); err != nil {
					rows.Close()
					return nil, err
				}
				if _, ok := loaded[n.id]; !ok {
					loaded[n.id] = n
					for _, nxt := range []int64{n.evoFrom, n.evoTo, n.transformTo, n.mergeTo} {
						if nxt > 0 {
							frontier = append(frontier, nxt)
						}
					}
					for _, nxt := range parseMergeFromIDs(n.mergeFrom) {
						frontier = append(frontier, nxt)
					}
				}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return nil, err
			}
			rows.Close()
		}
	}

	// 建立無向鄰接表（進化／變身／合體／造型）。
	adj := map[int64][]int64{}
	addEdge := func(a, b int64) {
		if a <= 0 || b <= 0 || a == b {
			return
		}
		adj[a] = appendUniqueInt64(adj[a], b)
		adj[b] = appendUniqueInt64(adj[b], a)
	}
	baseNames := map[string][]int64{}
	for _, n := range loaded {
		addEdge(n.id, n.evoFrom)
		addEdge(n.id, n.evoTo)
		addEdge(n.id, n.transformTo)
		addEdge(n.id, n.mergeTo)
		// 合體關係雙向連通：變異機械鯨鯊(#163) merge_to=620 與 620 的 merge_from 都算邊。
		for _, mf := range parseMergeFromIDs(n.mergeFrom) {
			addEdge(n.id, mf)
		}
		base := stripSkinSuffix(n.name)
		if base != "" {
			baseNames[base] = append(baseNames[base], n.id)
		}
	}
	// 以同基底卡名尋找 (動態造型)/(造型) 等效卡。
	for base, baseIDs := range baseNames {
		rows, err := d.sql.Query(`SELECT id FROM cards WHERE name = ? OR name = ? OR name = ?`,
			base, base+"(動態造型)", base+"(造型)")
		if err != nil {
			continue
		}
		var skinIDs []int64
		for rows.Next() {
			var sid int64
			if rows.Scan(&sid) == nil {
				skinIDs = append(skinIDs, sid)
			}
		}
		rows.Close()
		for _, a := range baseIDs {
			for _, b := range skinIDs {
				addEdge(a, b)
			}
		}
	}
	// 選用：讀取本機 official_assets.monsterSkins（p[1]=本尊, p[18]=造型）與形態切換配對
	// （monsters p[51]=swapMonsterId，欄位語義見 internal/official/columns.go）。
	// 除了原始查詢卡，BFS 途中載入的卡也納入，造型／切換關聯才能沿鏈完整展開。
	knownIDs := append([]int64(nil), uniq...)
	for id := range loaded {
		knownIDs = appendUniqueInt64(knownIDs, id)
	}
	d.enrichMonsterSkinsEdges(knownIDs, addEdge)
	d.enrichSwitchPairEdges(knownIDs, addEdge)

	// 對每個查詢 ID 做 BFS 產出等價卡清單。
	for _, root := range uniq {
		seen := map[int64]bool{root: true}
		q := []int64{root}
		var equiv []int64
		for len(q) > 0 {
			cur := q[0]
			q = q[1:]
			for _, nb := range adj[cur] {
				if seen[nb] {
					continue
				}
				seen[nb] = true
				equiv = append(equiv, nb)
				q = append(q, nb)
			}
		}
		if len(equiv) > 0 {
			out[root] = equiv
		}
	}
	return out, nil
}

func (d *DB) enrichMonsterSkinsEdges(ids []int64, addEdge func(a, b int64)) {
	var hasOfficial int
	if err := d.sql.QueryRow(`SELECT EXISTS(SELECT 1 FROM official_assets WHERE table_name = 'monsterSkins' LIMIT 1)`).Scan(&hasOfficial); err != nil || hasOfficial == 0 {
		return
	}
	idSet := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id > 0 {
			idSet[id] = true
		}
	}
	if len(idSet) == 0 {
		return
	}
	rows, err := d.sql.Query(`SELECT data FROM official_assets WHERE table_name = 'monsterSkins'`)
	if err != nil {
		return
	}
	defer rows.Close()
	// 第一階段：收集本尊（base）→ 全部造型卡；同一本尊可有多張造型卡。
	skinsByBase := map[int64][]int64{}
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		parts := strings.Split(raw, "|")
		if len(parts) < 19 {
			continue
		}
		baseID, err1 := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		skinID, err2 := strconv.ParseInt(strings.TrimSpace(parts[18]), 10, 64)
		if err1 != nil || err2 != nil || baseID <= 0 || skinID <= 0 || baseID == skinID {
			continue
		}
		skinsByBase[baseID] = appendUniqueInt64(skinsByBase[baseID], skinID)
	}
	if err := rows.Err(); err != nil {
		return
	}
	// 第二階段：只要 idSet 命中本尊或任一張造型卡，就把該本尊的全部造型卡互加邊，
	// 讓查詢單一造型卡時也能連到同本尊的其他造型卡（不再只連到本尊）。
	for baseID, skins := range skinsByBase {
		matched := idSet[baseID]
		if !matched {
			for _, sid := range skins {
				if idSet[sid] {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}
		all := append([]int64{baseID}, skins...)
		for i := 0; i < len(all); i++ {
			for j := i + 1; j < len(all); j++ {
				addEdge(all[i], all[j])
			}
		}
	}
}

func stripSkinSuffix(name string) string {
	for _, suf := range []string{"(動態造型)", "（動態造型）", "(造型)", "（造型）"} {
		name = strings.TrimSuffix(name, suf)
	}
	return strings.TrimSpace(name)
}

// SceneSkillsByIDs 依官方敵技／場景技 src_id（如 "10969" 或 "ES10969"）查詢技能，
// 同時相容以 Template:WS<id> 或 Template:特性#<id> 保存的頁面（部分 WS 模板內 |id= 與標題編號不同），
// 並清除名稱中殘留的維基 HTML／引號標記。
func (d *DB) SceneSkillsByIDs(srcIDs []string) (map[string]*model.Skill, error) {
	out := make(map[string]*model.Skill)
	var cleanIDs, wikiPages []string
	seen := map[string]bool{}
	for _, raw := range srcIDs {
		id := strings.TrimSpace(raw)
		id = strings.TrimPrefix(strings.TrimPrefix(id, "ES"), "es")
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		cleanIDs = append(cleanIDs, id)
		wikiPages = append(wikiPages, "Template:WS"+id, "Template:特性#"+id)
	}
	if len(cleanIDs) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(cleanIDs)+len(wikiPages))
	for _, id := range cleanIDs {
		args = append(args, id)
	}
	for _, wp := range wikiPages {
		args = append(args, wp)
	}
	rows, err := d.sql.Query(`SELECT `+skillCols+` FROM skills WHERE kind = 'enemy' AND (src_id IN (`+placeholders(len(cleanIDs))+`) OR wiki_page IN (`+placeholders(len(wikiPages))+`)) ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	var list []*model.Skill
	for rows.Next() {
		s, err := scanSkill(rows.Scan)
		if err != nil {
			rows.Close()
			return nil, err
		}
		s.Name = parser.NormalizeWikiText(s.Name)
		list = append(list, s)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, s := range list {
		s.Tags = d.tagsFor("skill_tags", "skill_id", s.ID)
		if s.SrcID != "" {
			out[s.SrcID] = s
		}
		if strings.HasPrefix(s.WikiPage, "Template:WS") {
			wsID := strings.TrimPrefix(s.WikiPage, "Template:WS")
			if out[wsID] == nil {
				out[wsID] = s
			}
		}
		if strings.HasPrefix(s.WikiPage, "Template:特性#") {
			featID := strings.TrimPrefix(s.WikiPage, "Template:特性#")
			if out[featID] == nil {
				out[featID] = s
			}
		}
	}
	return out, nil
}

// BondingPartner 是角色羈絆搭檔摘要。
type BondingPartner struct {
	CardID      int64  `json:"card_id"`
	CardName    string `json:"card_name,omitempty"`
	Requirement int    `json:"requirement,omitempty"`
	SoulType    int    `json:"soul_type,omitempty"`
}

// DragonwareHint 是卡片推薦／專用龍刻武裝的基礎規格（不含未定義數值語義猜測）。
type DragonwareHint struct {
	FeverID  int64 `json:"fever_id"`
	Rare     int   `json:"rare,omitempty"`
	ExtraHP  int   `json:"extra_hp_up,omitempty"`
	ExtraATK int   `json:"extra_atk_up,omitempty"`
	ExtraREC int   `json:"extra_rec_up,omitempty"`
	IsCross  bool  `json:"is_crossover,omitempty"`
}

// CardSynergy 是卡片的關聯養成與搭配總覽（進化鏈／合體／造型／羈絆／龍刻）。
type CardSynergy struct {
	EvoFrom             *CardBrief       `json:"evo_from,omitempty"`
	EvoTo               *CardBrief       `json:"evo_to,omitempty"`
	TransformTo         *CardBrief       `json:"transform_to,omitempty"`
	MergeTo             *CardBrief       `json:"merge_to,omitempty"`
	SwitchForms         []CardBrief      `json:"switch_forms,omitempty"`
	MergeFrom           []CardBrief      `json:"merge_from,omitempty"`
	SkinVariants        []CardBrief      `json:"skin_variants,omitempty"`
	BondingPartners     []BondingPartner `json:"bonding_partners,omitempty"`
	ComboPartners       []CardBrief      `json:"combo_partners,omitempty"`
	PreferredDragonware []DragonwareHint `json:"preferred_dragonware,omitempty"`
}

// LoadCardSynergy 收集一張卡的進化、變身、合體、造型與（若本機有 official_assets）羈絆／合體技／偏好龍刻。
func (d *DB) LoadCardSynergy(c *model.Card) (*CardSynergy, error) {
	if c == nil || c.ID <= 0 {
		return nil, nil
	}
	syn := &CardSynergy{}
	var lookupIDs []int64
	if c.EvoFrom > 0 {
		lookupIDs = append(lookupIDs, int64(c.EvoFrom))
	}
	if c.EvoTo > 0 {
		lookupIDs = append(lookupIDs, int64(c.EvoTo))
	}
	if c.TransformTo > 0 {
		lookupIDs = append(lookupIDs, int64(c.TransformTo))
	}
	if c.MergeTo > 0 {
		lookupIDs = append(lookupIDs, int64(c.MergeTo))
	}
	var mfIDs []int64
	mfIDs = parseMergeFromIDs(c.MergeFrom)
	lookupIDs = append(lookupIDs, mfIDs...)

	// 讀取同卡等效造型 ID
	if equiv, err := d.EquivalentCardMap([]int64{int64(c.ID)}); err == nil {
		for _, id := range equiv[int64(c.ID)] {
			lookupIDs = append(lookupIDs, id)
		}
	}

	// 若本機有 official_assets，補充羈絆、合體、龍刻偏好（read-only）
	syn.BondingPartners = d.loadBondingPartners(int64(c.ID))
	for _, bp := range syn.BondingPartners {
		lookupIDs = append(lookupIDs, bp.CardID)
	}
	comboPartnerIDs := d.loadComboPartnerIDs(int64(c.ID))
	lookupIDs = append(lookupIDs, comboPartnerIDs...)
	switchIDs := d.loadSwitchPairIDs(int64(c.ID))
	lookupIDs = append(lookupIDs, switchIDs...)
	syn.PreferredDragonware = d.loadPreferredDragonware(int64(c.ID))

	briefs, err := d.CardsByIDs(lookupIDs)
	if err != nil {
		return nil, err
	}
	if b, ok := briefs[int64(c.EvoFrom)]; ok {
		syn.EvoFrom = &b
	}
	if b, ok := briefs[int64(c.EvoTo)]; ok {
		syn.EvoTo = &b
	}
	if b, ok := briefs[int64(c.TransformTo)]; ok {
		syn.TransformTo = &b
	}
	if b, ok := briefs[int64(c.MergeTo)]; ok {
		syn.MergeTo = &b
	}
	for _, id := range mfIDs {
		if b, ok := briefs[id]; ok {
			syn.MergeFrom = append(syn.MergeFrom, b)
		}
	}
	for i := range syn.BondingPartners {
		if b, ok := briefs[syn.BondingPartners[i].CardID]; ok {
			syn.BondingPartners[i].CardName = b.Name
		}
	}
	for _, pid := range comboPartnerIDs {
		if b, ok := briefs[pid]; ok {
			syn.ComboPartners = append(syn.ComboPartners, b)
		}
	}

	// 同名或 monsterSkins 造型卡
	baseName := stripSkinSuffix(c.Name)
	seenSkin := map[int64]bool{int64(c.ID): true, int64(c.EvoFrom): true, int64(c.EvoTo): true}
	for _, sid := range switchIDs {
		if b, ok := briefs[sid]; ok {
			syn.SwitchForms = append(syn.SwitchForms, b)
		}
		seenSkin[sid] = true
	}
	if equiv, err := d.EquivalentCardMap([]int64{int64(c.ID)}); err == nil {
		for _, id := range equiv[int64(c.ID)] {
			if seenSkin[id] {
				continue
			}
			if b, ok := briefs[id]; ok && (strings.Contains(b.Name, "造型") || stripSkinSuffix(b.Name) == baseName || b.ID != int64(c.TransformTo)) {
				// 排除純進化上下階已顯示者，其餘列為等效變體
				syn.SkinVariants = append(syn.SkinVariants, b)
				seenSkin[id] = true
			}
		}
	}

	if syn.EvoFrom == nil && syn.EvoTo == nil && syn.TransformTo == nil && syn.MergeTo == nil &&
		len(syn.SwitchForms) == 0 && len(syn.MergeFrom) == 0 && len(syn.SkinVariants) == 0 &&
		len(syn.BondingPartners) == 0 && len(syn.ComboPartners) == 0 && len(syn.PreferredDragonware) == 0 {
		return nil, nil
	}
	return syn, nil
}

func (d *DB) loadBondingPartners(cardID int64) []BondingPartner {
	rows, err := d.sql.Query(`SELECT data FROM official_assets WHERE table_name = 'monsterBondingInfo' AND row_id = ?`, cardID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []BondingPartner
	seen := map[int64]bool{}
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		parts := strings.Split(raw, "|")
		if len(parts) < 5 {
			continue
		}
		pid, err := strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64)
		if err != nil || pid <= 0 || seen[pid] {
			continue
		}
		seen[pid] = true
		req, _ := strconv.Atoi(strings.TrimSpace(parts[3]))
		soul, _ := strconv.Atoi(strings.TrimSpace(parts[4]))
		out = append(out, BondingPartner{CardID: pid, Requirement: req, SoulType: soul})
	}
	return out
}

func (d *DB) loadComboPartnerIDs(cardID int64) []int64 {
	rows, err := d.sql.Query(`SELECT data FROM official_assets WHERE table_name = 'combinedNormalSkills'`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []int64
	seen := map[int64]bool{}
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		parts := strings.Split(raw, "|")
		if len(parts) < 6 {
			continue
		}
		// 欄位語義見 internal/official/columns.go：
		//   1=baseMonsterId、4=typeValues（partner 卡號，多值以逗號分隔）、
		//   5=normalSkillId（技能 ID，不可當 partner 卡號）。
		baseID, _ := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		if baseID <= 0 {
			continue
		}
		var partners []int64
		for _, tok := range strings.Split(parts[4], ",") {
			pid, err := strconv.ParseInt(strings.TrimSpace(tok), 10, 64)
			if err == nil && pid > 0 {
				partners = appendUniqueInt64(partners, pid)
			}
		}
		if len(partners) == 0 {
			continue
		}
		if baseID == cardID {
			for _, pid := range partners {
				if pid != cardID && !seen[pid] {
					seen[pid] = true
					ids = append(ids, pid)
				}
			}
			continue
		}
		for _, pid := range partners {
			if pid == cardID {
				if !seen[baseID] {
					seen[baseID] = true
					ids = append(ids, baseID)
				}
				break
			}
		}
	}
	return ids
}

func (d *DB) loadPreferredDragonware(cardID int64) []DragonwareHint {
	var raw string
	err := d.sql.QueryRow(`SELECT data FROM official_assets WHERE table_name = 'monsterDragonPreferenceInfo' AND row_id = ? LIMIT 1`, cardID).Scan(&raw)
	if err != nil || raw == "" {
		return nil
	}
	var obj struct {
		DragonIDs []int64 `json:"dragonIds"`
	}
	if err := json.Unmarshal([]byte(raw), &obj); err != nil || len(obj.DragonIDs) == 0 {
		return nil
	}
	args := make([]any, len(obj.DragonIDs))
	for i, id := range obj.DragonIDs {
		args[i] = id
	}
	rows, err := d.sql.Query(`SELECT row_id, data FROM official_assets WHERE table_name = 'dragonList' AND row_id IN (`+placeholders(len(obj.DragonIDs))+`) ORDER BY row_id`, args...)
	if err != nil {
		var hints []DragonwareHint
		for _, id := range obj.DragonIDs {
			hints = append(hints, DragonwareHint{FeverID: id})
		}
		return hints
	}
	defer rows.Close()
	byID := map[int64]DragonwareHint{}
	for rows.Next() {
		var fid int64
		var dRaw string
		if rows.Scan(&fid, &dRaw) != nil {
			continue
		}
		h := DragonwareHint{FeverID: fid}
		parts := strings.Split(dRaw, "|")
		// official/columns.go dragonList: 2=rare, 30=extraAttackUp, 31=extraRecoverUp, 32=extraHpUp, 35=isCrossover
		if len(parts) > 35 {
			h.Rare, _ = strconv.Atoi(strings.TrimSpace(parts[2]))
			h.ExtraATK, _ = strconv.Atoi(strings.TrimSpace(parts[30]))
			h.ExtraREC, _ = strconv.Atoi(strings.TrimSpace(parts[31]))
			h.ExtraHP, _ = strconv.Atoi(strings.TrimSpace(parts[32]))
			h.IsCross = strings.TrimSpace(parts[35]) != "" && strings.TrimSpace(parts[35]) != "0"
		}
		byID[fid] = h
	}
	var hints []DragonwareHint
	for _, id := range obj.DragonIDs {
		if h, ok := byID[id]; ok {
			hints = append(hints, h)
		} else {
			hints = append(hints, DragonwareHint{FeverID: id})
		}
	}
	return hints
}

func uniquePositiveIDs(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func appendUniqueInt64(list []int64, v int64) []int64 {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func appendUniqueStr(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

// monsterSwapFieldIndex 是 official_assets.monsters 管線表「形態切換目標卡號」swapMonsterId
// 的欄位索引（對應 internal/official/columns.go 的 monsters 定義）。不可改回 34：索引 34
// 是 skip34，實測資料多為進化鏈下一階（1→2→3→4→408），會把進化邊誤當切換形態。
const monsterSwapFieldIndex = 51

// parseMergeFromIDs 解析 cards.merge_from：wiki parser 以 []string 序列化為 JSON 字串陣列
// （例 `["163","166"]`），舊資料／人工匯入可能是數字陣列；空字串或 `[]` 回 nil。
// 相容字串與數字元素，無法解析的元素略過，不視整體失敗為空。
func parseMergeFromIDs(raw string) []int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return nil
	}
	var elems []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &elems); err != nil {
		return nil
	}
	out := make([]int64, 0, len(elems))
	for _, el := range elems {
		var id int64
		if err := json.Unmarshal(el, &id); err == nil {
			if id > 0 {
				out = append(out, id)
			}
			continue
		}
		var s string
		if err := json.Unmarshal(el, &s); err == nil {
			if id, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil && id > 0 {
				out = append(out, id)
			}
		}
	}
	return out
}

func nthPipeField(s string, idx int) string {
	cur := 0
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '|' {
			if cur == idx {
				return s[start:i]
			}
			cur++
			start = i + 1
		}
	}
	if cur == idx {
		return s[start:]
	}
	return ""
}

func (d *DB) enrichSwitchPairEdges(ids []int64, addEdge func(a, b int64)) {
	var hasOfficial int
	if err := d.sql.QueryRow(`SELECT EXISTS(SELECT 1 FROM official_assets WHERE table_name = 'monsters' LIMIT 1)`).Scan(&hasOfficial); err != nil || hasOfficial == 0 {
		return
	}
	idSet := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id > 0 && id < 50000 {
			idSet[id] = true
		}
	}
	if len(idSet) == 0 {
		return
	}
	rows, err := d.sql.Query(`SELECT row_id, data FROM official_assets WHERE table_name = 'monsters' AND row_id > 0 AND row_id < 50000`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var rid int64
		var raw string
		if rows.Scan(&rid, &raw) != nil {
			continue
		}
		swapStr := strings.TrimSpace(nthPipeField(raw, monsterSwapFieldIndex))
		if swapStr == "" || swapStr == "0" {
			continue
		}
		swapID, err := strconv.ParseInt(swapStr, 10, 64)
		if err != nil || swapID <= 0 || swapID >= 50000 || swapID == rid {
			continue
		}
		if idSet[rid] || idSet[swapID] {
			addEdge(rid, swapID)
		}
	}
}

func (d *DB) loadSwitchPairIDs(cardID int64) []int64 {
	if cardID <= 0 || cardID >= 50000 {
		return nil
	}
	var out []int64
	d.enrichSwitchPairEdges([]int64{cardID}, func(a, b int64) {
		if a == cardID && b != cardID {
			out = appendUniqueInt64(out, b)
		} else if b == cardID && a != cardID {
			out = appendUniqueInt64(out, a)
		}
	})
	return out
}

// CardTacticalTagsByIDs 讀取卡片自身（card_tags）、變身／合體目標形態，以及隊伍技描述解析的完整戰術標籤（英文 slug）。
func (d *DB) CardTacticalTagsByIDs(ids []int64) (map[int64][]string, error) {
	out, err := d.CardTagsByIDs(ids)
	if err != nil {
		return nil, err
	}
	uniq := uniquePositiveIDs(ids)
	if len(uniq) == 0 {
		return out, nil
	}

	// 1) 追蹤 1–2 層變身／合體目標卡（實戰中皆為同一張卡的場內可用技能）
	targetsByBase := make(map[int64][]int64)
	frontier := append([]int64(nil), uniq...)
	visited := make(map[int64]bool, len(uniq))
	for hop := 0; hop < 2 && len(frontier) > 0; hop++ {
		var next []int64
		const chunk = 400
		for start := 0; start < len(frontier); start += chunk {
			end := start + chunk
			if end > len(frontier) {
				end = len(frontier)
			}
			part := frontier[start:end]
			args := make([]any, len(part))
			for i, id := range part {
				args[i] = id
				visited[id] = true
			}
			rows, err := d.sql.Query(`SELECT id, transform_to, merge_to FROM cards WHERE id IN (`+placeholders(len(part))+`)`, args...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var id, tTo, mTo int64
				if err := rows.Scan(&id, &tTo, &mTo); err != nil {
					rows.Close()
					return nil, err
				}
				for _, dst := range []int64{tTo, mTo} {
					if dst <= 0 || dst >= 90000 || dst == id {
						continue
					}
					targetsByBase[id] = appendUniqueInt64(targetsByBase[id], dst)
					if !visited[dst] {
						next = appendUniqueInt64(next, dst)
					}
				}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return nil, err
			}
			rows.Close()
		}
		frontier = next
	}

	var extraIDs []int64
	for _, dsts := range targetsByBase {
		extraIDs = append(extraIDs, dsts...)
	}
	if len(extraIDs) > 0 {
		extraTags, err := d.CardTagsByIDs(extraIDs)
		if err != nil {
			return nil, err
		}
		// 將兩跳轉移也攤平回原本請求卡號
		resolveTargets := func(base int64) []int64 {
			var res []int64
			for _, d1 := range targetsByBase[base] {
				res = appendUniqueInt64(res, d1)
				for _, d2 := range targetsByBase[d1] {
					res = appendUniqueInt64(res, d2)
				}
			}
			return res
		}
		for _, id := range uniq {
			for _, dst := range resolveTargets(id) {
				for _, tag := range extraTags[dst] {
					out[id] = appendUniqueStr(out[id], tag)
				}
			}
		}
	}

	// 2) 合併卡片自身隊伍技（team_skills.description）的戰術標籤
	tsByCard, err := d.TeamSkillsForCards(append(append([]int64(nil), uniq...), extraIDs...))
	if err == nil {
		for _, id := range uniq {
			checkIDs := append([]int64{id}, targetsByBase[id]...)
			for _, cid := range checkIDs {
				for _, ts := range tsByCard[cid] {
					for _, slug := range parser.TeamSkillTags(ts.Description) {
						out[id] = appendUniqueStr(out[id], slug)
					}
				}
			}
		}
	}
	return out, nil
}

// CardsMetaByIDs 批次讀取卡片屬性／種族／系列／星數，供隊伍技條件檢核與顯示使用。
func (d *DB) CardsMetaByIDs(ids []int64) (map[int64]model.Card, error) {
	out := make(map[int64]model.Card)
	uniq := uniquePositiveIDs(ids)
	if len(uniq) == 0 {
		return out, nil
	}
	const chunk = 400
	for start := 0; start < len(uniq); start += chunk {
		end := start + chunk
		if end > len(uniq) {
			end = len(uniq)
		}
		part := uniq[start:end]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		rows, err := d.sql.Query(`SELECT id, name, attr, race, series, star, transform_to, merge_to FROM cards WHERE id IN (`+placeholders(len(part))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var c model.Card
			if err := rows.Scan(&c.ID, &c.Name, &c.Attr, &c.Race, &c.Series, &c.Star, &c.TransformTo, &c.MergeTo); err != nil {
				rows.Close()
				return nil, err
			}
			out[int64(c.ID)] = c
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// TeamSkillsForCards 批次依 card_id 讀取隊伍技能。
func (d *DB) TeamSkillsForCards(ids []int64) (map[int64][]TeamSkill, error) {
	out := make(map[int64][]TeamSkill)
	uniq := uniquePositiveIDs(ids)
	if len(uniq) == 0 {
		return out, nil
	}
	const chunk = 400
	for start := 0; start < len(uniq); start += chunk {
		end := start + chunk
		if end > len(uniq) {
			end = len(uniq)
		}
		part := uniq[start:end]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		rows, err := d.sql.Query(`SELECT `+teamSkillCols+` FROM team_skills WHERE card_id IN (`+placeholders(len(part))+`) ORDER BY card_id, seq`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var ts TeamSkill
			if err := rows.Scan(&ts.CardID, &ts.CardName, &ts.Seq, &ts.Description, &ts.Activate, &ts.SkillTags, &ts.ActivateTags, &ts.Relative, &ts.Version, &ts.VersionRank); err != nil {
				rows.Close()
				return nil, err
			}
			out[int64(ts.CardID)] = append(out[int64(ts.CardID)], ts)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}
