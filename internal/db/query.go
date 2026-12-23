package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/parser"
)

// ───────────────────────── 共用型別 ─────────────────────────

// SearchOptions 是全文檢索參數。Attr/Race/星數/空間條件僅作用於卡片。
type SearchOptions struct {
	Query   string
	Kind    string // "", card, skill, stage
	Attr    string
	Race    string
	MinStar int
	MaxStar int
	MaxCost int
	Limit   int
}

// Hit 是一筆檢索結果。
type Hit struct {
	Kind     string `json:"kind"` // card | skill | stage
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Attr     string `json:"attr,omitempty"`
	Race     string `json:"race,omitempty"`
	Star     int    `json:"star,omitempty"`
	Cost     int    `json:"cost,omitempty"`
	Category string `json:"category,omitempty"`
	Family   string `json:"family,omitempty"`
	Extra    string `json:"extra,omitempty"`
}

// ───────────────────────── 全文檢索 ─────────────────────────

// Search 執行跨卡片/技能/關卡的檢索。先以 AND 精確查詢，無結果才退回 OR 寬鬆查詢。
func (d *DB) Search(opt SearchOptions) ([]Hit, error) {
	limit := opt.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	kind := opt.Kind
	if kind == "" && (opt.Attr != "" || opt.Race != "" || opt.MinStar > 0 || opt.MaxStar > 0 || opt.MaxCost > 0) {
		kind = "card"
	}

	if strings.TrimSpace(opt.Query) == "" {
		// 空查詢只適合列卡片（屬性/種族/星數/空間皆為卡片條件）；
		// 指定 skill/stage 時不要退化成卡片清單。
		if kind == "" || kind == "card" {
			return d.listCards(opt, limit)
		}
		return []Hit{}, nil
	}

	andExpr, orExpr := parser.FTSQuery(opt.Query)
	if andExpr == "" {
		return d.likeSearch(opt, kind, limit)
	}
	hits, err := d.ftsSearch(andExpr, kind, opt, 200)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 && orExpr != andExpr {
		hits, err = d.ftsSearch(orExpr, kind, opt, 200)
		if err != nil {
			return nil, err
		}
	}
	if err := d.hydrate(hits); err != nil {
		return nil, err
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func (d *DB) ftsSearch(match, kind string, opt SearchOptions, cap int) ([]Hit, error) {
	var q string
	var args []any
	if kind == "card" {
		q = `SELECT fts.kind, fts.ref_id, fts.ref_key FROM fts
		     JOIN cards c ON c.id = fts.ref_id AND fts.kind = 'card'
		     WHERE fts MATCH ?`
		args = append(args, match)
		if opt.Attr != "" {
			q += ` AND c.attr = ?`
			args = append(args, opt.Attr)
		}
		if opt.Race != "" {
			q += ` AND c.race = ?`
			args = append(args, opt.Race)
		}
		if opt.MinStar > 0 {
			q += ` AND c.star >= ?`
			args = append(args, opt.MinStar)
		}
		if opt.MaxStar > 0 {
			q += ` AND c.star <= ?`
			args = append(args, opt.MaxStar)
		}
		if opt.MaxCost > 0 {
			q += ` AND c.cost <= ?`
			args = append(args, opt.MaxCost)
		}
		q += ` ORDER BY (CASE WHEN c.name LIKE '%造型%' THEN 1 ELSE 0 END) ASC, bm25(fts, 0.0, 0.0, 0.0, 4.0, 1.0) ASC, c.star DESC, c.id DESC LIMIT ?`
	} else {
		q = `SELECT fts.kind, fts.ref_id, fts.ref_key FROM fts WHERE fts MATCH ?`
		args = append(args, match)
		if kind != "" {
			q += ` AND fts.kind = ?`
			args = append(args, kind)
		} else {
			// 巴哈討論串（kind='forum'）有專屬的 forum 檢索與視圖；
			// 混進通用結果只會出現 name=編號的假命中，還會佔用 limit。
			q += ` AND fts.kind <> 'forum'`
		}
		q += ` ORDER BY bm25(fts, 0.0, 0.0, 0.0, 4.0, 1.0) LIMIT ?`
	}
	args = append(args, cap)

	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("全文檢索: %w", err)
	}
	defer rows.Close()
	var hits []Hit
	seen := map[string]bool{}
	for rows.Next() {
		var h Hit
		var refKey string
		if err := rows.Scan(&h.Kind, &h.ID, &refKey); err != nil {
			return nil, err
		}
		key := h.Kind + "\x00" + refKey
		if seen[key] {
			continue // 同名技能（不同 kind/src_id）只回一筆
		}
		seen[key] = true
		h.Name = refKey
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// likeSearch 在查詢不含可索引字元時以 LIKE 退路查詢（仍須尊重查詢字串與 kind）。
func (d *DB) likeSearch(opt SearchOptions, kind string, limit int) ([]Hit, error) {
	like := "%" + strings.TrimSpace(opt.Query) + "%"
	var hits []Hit
	if kind == "" || kind == "card" {
		cs, err := d.likeCards(like, opt, limit)
		if err != nil {
			return nil, err
		}
		hits = append(hits, cs...)
	}
	if kind == "" || kind == "skill" {
		ss, err := d.likeSkills(like, limit)
		if err != nil {
			return nil, err
		}
		hits = append(hits, ss...)
	}
	if kind == "" || kind == "stage" {
		st, err := d.likeStages(like, limit)
		if err != nil {
			return nil, err
		}
		hits = append(hits, st...)
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func (d *DB) likeCards(like string, opt SearchOptions, limit int) ([]Hit, error) {
	q := `SELECT id, name, attr, race, star, cost, series FROM cards WHERE name LIKE ?`
	args := []any{like}
	if opt.Attr != "" {
		q += ` AND attr = ?`
		args = append(args, opt.Attr)
	}
	if opt.Race != "" {
		q += ` AND race = ?`
		args = append(args, opt.Race)
	}
	if opt.MinStar > 0 {
		q += ` AND star >= ?`
		args = append(args, opt.MinStar)
	}
	if opt.MaxStar > 0 {
		q += ` AND star <= ?`
		args = append(args, opt.MaxStar)
	}
	if opt.MaxCost > 0 {
		q += ` AND cost <= ?`
		args = append(args, opt.MaxCost)
	}
	q += ` ORDER BY
		(CASE WHEN name LIKE '%造型%' THEN 1 ELSE 0 END) ASC,
		(CASE WHEN race IN ('進化素材','強化素材','素材') THEN 1 ELSE 0 END) ASC,
		COALESCE((SELECT SUM(appearances) FROM extreme_card_stats WHERE card_id = cards.id), 0) DESC,
		star DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var h Hit
		var series string
		if err := rows.Scan(&h.ID, &h.Name, &h.Attr, &h.Race, &h.Star, &h.Cost, &series); err != nil {
			return nil, err
		}
		h.Kind, h.Extra = "card", series
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

func (d *DB) likeSkills(like string, limit int) ([]Hit, error) {
	rows, err := d.sql.Query(`SELECT s.id, s.name, s.kind FROM skills s
		WHERE s.name LIKE ? AND s.id = (
			SELECT s2.id FROM skills s2 WHERE s2.name = s.name
			ORDER BY CASE s2.kind WHEN 'active' THEN 0 WHEN 'leader' THEN 1 ELSE 2 END, s2.id LIMIT 1)
		ORDER BY s.name LIMIT ?`, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var h Hit
		var kind string
		if err := rows.Scan(&h.ID, &h.Name, &kind); err != nil {
			return nil, err
		}
		h.Kind, h.Extra = "skill", kind
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

func (d *DB) likeStages(like string, limit int) ([]Hit, error) {
	rows, err := d.sql.Query(`SELECT id, name, category FROM stages WHERE name LIKE ? OR page LIKE ?
		ORDER BY id LIMIT ?`, like, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var h Hit
		var name, cat string
		if err := rows.Scan(&h.ID, &name, &cat); err != nil {
			return nil, err
		}
		h.Kind, h.Name, h.Category = "stage", name, cat
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

func (d *DB) listCards(opt SearchOptions, limit int) ([]Hit, error) {
	q := `SELECT id, name, attr, race, star, cost, series FROM cards WHERE 1=1`
	var args []any
	if opt.Attr != "" {
		q += ` AND attr = ?`
		args = append(args, opt.Attr)
	}
	if opt.Race != "" {
		q += ` AND race = ?`
		args = append(args, opt.Race)
	}
	if opt.MinStar > 0 {
		q += ` AND star >= ?`
		args = append(args, opt.MinStar)
	}
	if opt.MaxStar > 0 {
		q += ` AND star <= ?`
		args = append(args, opt.MaxStar)
	}
	if opt.MaxCost > 0 {
		q += ` AND cost <= ?`
		args = append(args, opt.MaxCost)
	}
	q += ` ORDER BY
		(CASE WHEN name LIKE '%造型%' THEN 1 ELSE 0 END) ASC,
		(CASE WHEN race IN ('進化素材','強化素材','素材') THEN 1 ELSE 0 END) ASC,
		COALESCE((SELECT SUM(appearances) FROM extreme_card_stats WHERE card_id = cards.id), 0) DESC,
		star DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var h Hit
		var series string
		if err := rows.Scan(&h.ID, &h.Name, &h.Attr, &h.Race, &h.Star, &h.Cost, &series); err != nil {
			return nil, err
		}
		h.Kind, h.Extra = "card", series
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// hydrate 依檢索結果補上顯示所需欄位（維持 FTS 排序）。
func (d *DB) hydrate(hits []Hit) error {
	if len(hits) == 0 {
		return nil
	}
	var cardIDs, skillIDs, stageIDs []any
	for _, h := range hits {
		switch h.Kind {
		case "card":
			cardIDs = append(cardIDs, h.ID)
		case "skill":
			skillIDs = append(skillIDs, h.ID)
		case "stage":
			stageIDs = append(stageIDs, h.ID)
		}
	}
	cardInfo := map[int64]Hit{}
	if len(cardIDs) > 0 {
		rows, err := d.sql.Query(`SELECT id, name, attr, race, star, cost, series, active_skill FROM cards WHERE id IN (`+
			placeholders(len(cardIDs))+`)`, cardIDs...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			h := Hit{Kind: "card"}
			var skill string
			if err := rows.Scan(&h.ID, &h.Name, &h.Attr, &h.Race, &h.Star, &h.Cost, &h.Extra, &skill); err != nil {
				return err
			}
			if skill != "" {
				h.Extra = h.Extra + "｜" + skill
			}
			cardInfo[h.ID] = h
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	skillInfo := map[int64]Hit{}
	if len(skillIDs) > 0 {
		rows, err := d.sql.Query(`SELECT id, name, kind, family, effect FROM skills WHERE id IN (`+
			placeholders(len(skillIDs))+`)`, skillIDs...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			h := Hit{Kind: "skill"}
			var kindName, family, effect string
			if err := rows.Scan(&h.ID, &h.Name, &kindName, &family, &effect); err != nil {
				return err
			}
			h.Category = kindName
			h.Family = family
			h.Extra = truncateRunes(effect, 60)
			skillInfo[h.ID] = h
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	stageInfo := map[int64]Hit{}
	if len(stageIDs) > 0 {
		rows, err := d.sql.Query(`SELECT id, name, category, series FROM stages WHERE id IN (`+
			placeholders(len(stageIDs))+`)`, stageIDs...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			h := Hit{Kind: "stage"}
			if err := rows.Scan(&h.ID, &h.Name, &h.Category, &h.Extra); err != nil {
				return err
			}
			stageInfo[h.ID] = h
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	for i := range hits {
		switch hits[i].Kind {
		case "card":
			if info, ok := cardInfo[hits[i].ID]; ok {
				hits[i] = info
			}
		case "skill":
			if info, ok := skillInfo[hits[i].ID]; ok {
				hits[i] = info
			}
		case "stage":
			if info, ok := stageInfo[hits[i].ID]; ok {
				hits[i] = info
			}
		}
	}
	return nil
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func truncateRunes(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ───────────────────────── 卡片 ─────────────────────────

const cardCols = `id, name, attr, race, star, cost, series, max_level,
  hp_min, atk_min, rec_min, hp_max, atk_max, rec_max,
  active_skill, active_skill2, leader_skill, enemy_skill, enemy_cd, enemy_def,
  evo_from, evo_to, transform_to, merge_to, merge_from, source, wiki_page, raw, updated_at,
  evo_materials, source_stages, refine`

// cardScanArgs 回傳 scanCard 欄位順序（與 cardCols 對齊）的掃描目標；
// 多含前置欄位的查詢（如 CardsByTagBatch 的 tag）可自行前置後共用
// （附帶 tag 欄位時：rows.Scan(append([]any{&tag}, cardScanArgs(&c)...)...)）。
func cardScanArgs(c *model.Card) []any {
	return []any{&c.ID, &c.Name, &c.Attr, &c.Race, &c.Star, &c.Cost, &c.Series, &c.MaxLevel,
		&c.HPMin, &c.ATKMin, &c.RECMin, &c.HPMax, &c.ATKMax, &c.RECMax,
		&c.ActiveSkill, &c.ActiveSkill2, &c.LeaderSkill, &c.EnemySkill, &c.EnemyCD, &c.EnemyDef,
		&c.EvoFrom, &c.EvoTo, &c.TransformTo, &c.MergeTo, &c.MergeFrom,
		&c.Source, &c.WikiPage, &c.Raw, &c.UpdatedAt,
		&c.EvoMaterials, &c.SourceStages, &c.Refine}
}

func scanCard(scan func(dest ...any) error) (*model.Card, error) {
	c := &model.Card{}
	if err := scan(cardScanArgs(c)...); err != nil {
		return nil, err
	}
	return c, nil
}

// GetCard 以編號、正式名稱、別名或模糊名稱解析卡片；how 回傳命中方式。
// 只有 sql.ErrNoRows 視為「此方式未命中」；其他掃描/DB 錯誤立即回傳。
func (d *DB) GetCard(ident string) (*model.Card, string, error) {
	ident = strings.TrimSpace(ident)
	if ident == "" {
		return nil, "", fmt.Errorf("卡片查詢為空")
	}
	one := func(row *sql.Row) (*model.Card, error) {
		c, err := scanCard(row.Scan)
		if err == sql.ErrNoRows {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return c, nil
	}
	if n, err := strconv.Atoi(ident); err == nil && n >= 0 {
		c, err := one(d.sql.QueryRow(`SELECT `+cardCols+` FROM cards WHERE id = ?`, n))
		if err != nil {
			return nil, "", err
		}
		if c != nil {
			return d.finishCard(c), "id", nil
		}
	}
	c, err := one(d.sql.QueryRow(`SELECT `+cardCols+` FROM cards WHERE name = ?`, ident))
	if err != nil {
		return nil, "", err
	}
	if c != nil {
		return d.finishCard(c), "name", nil
	}
	if ref, ok, err := d.lookupAlias("card", ident); err != nil {
		return nil, "", err
	} else if ok {
		if ref.ID > 0 {
			c, err := one(d.sql.QueryRow(`SELECT `+cardCols+` FROM cards WHERE id = ?`, ref.ID))
			if err != nil {
				return nil, "", err
			}
			if c != nil {
				return d.finishCard(c), "alias", nil
			}
		}
		c, err := one(d.sql.QueryRow(`SELECT `+cardCols+` FROM cards WHERE name = ?`, ref.Key))
		if err != nil {
			return nil, "", err
		}
		if c != nil {
			return d.finishCard(c), "alias", nil
		}
	}
	escaped := escapeLikeStr(ident)
	like := "%" + escaped + "%"
	sep1 := "% ‧ " + escaped
	sep2 := "%‧ " + escaped
	sep3 := "%・" + escaped
	c, err = one(d.sql.QueryRow(`SELECT `+cardCols+` FROM cards WHERE name LIKE ? ESCAPE '\'
		ORDER BY
		  (CASE WHEN name LIKE '%造型%' THEN 1 ELSE 0 END) ASC,
		  (CASE WHEN race IN ('進化素材','強化素材','素材') THEN 1 ELSE 0 END) ASC,
		  (CASE WHEN name LIKE ? ESCAPE '\' OR name LIKE ? ESCAPE '\' OR name LIKE ? ESCAPE '\' THEN 0 ELSE 1 END) ASC,
		  COALESCE((SELECT SUM(appearances) FROM extreme_card_stats WHERE card_id = cards.id), 0) DESC,
		  (evo_to = 0) DESC,
		  star DESC,
		  id DESC,
		  LENGTH(name) ASC
		LIMIT 1`,
		like, sep1, sep2, sep3))
	if err != nil {
		return nil, "", err
	}
	if c != nil {
		return d.finishCard(c), "fuzzy", nil
	}
	return nil, "", sql.ErrNoRows
}

func (d *DB) finishCard(c *model.Card) *model.Card {
	c.Tags = d.tagsFor("card_tags", "card_id", int64(c.ID))
	return c
}

// lookupAlias resolves a wiki redirect alias within exactly one kind.
// Each alias text is globally unique across kinds (aliases.alias is the
// primary key), so a miss for the requested kind means "no alias of this
// kind" — never fall back to another kind: a numeric card alias such as
// "10974" (card 羅洛) must not be looked up as a skill row id, or
// get_skill(10974) silently returns an unrelated skill whose skills.id
// happens to be 10974.
func (d *DB) lookupAlias(kind, alias string) (AliasRef, bool, error) {
	var ref AliasRef
	err := d.sql.QueryRow(`SELECT ref_id, ref_key FROM aliases WHERE alias = ? AND kind = ?`,
		alias, kind).Scan(&ref.ID, &ref.Key)
	if err == sql.ErrNoRows {
		return ref, false, nil
	}
	if err != nil {
		return ref, false, err
	}
	return ref, true, nil
}

func (d *DB) tagsFor(table, idCol string, id int64) []string {
	rows, err := d.sql.Query(`SELECT tag FROM `+table+` WHERE `+idCol+` = ? ORDER BY tag`, id)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var tags []string
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			tags = append(tags, t)
		}
	}
	return tags
}

// ───────────────────────── 技能 ─────────────────────────

const skillCols = `id, name, kind, subtype, effect, detail, max_cd, min_cd, max_ep, min_ep,
  icon, family, src_id, refs, wiki_page, raw, updated_at`

func scanSkill(scan func(dest ...any) error) (*model.Skill, error) {
	s := &model.Skill{}
	err := scan(&s.ID, &s.Name, &s.Kind, &s.Subtype, &s.Effect, &s.Detail,
		&s.MaxCD, &s.MinCD, &s.MaxEP, &s.MinEP, &s.Icon, &s.Family, &s.SrcID, &s.Refs,
		&s.WikiPage, &s.Raw, &s.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// skillRowOrder picks one row among same-name skills: the authoritative
// Template:ES page first, then the most recently updated row, then the newest
// id. A wiki template revision lands as a NEW (name, kind, src_id) row rather
// than overwriting the old one (e.g. 心動臨界 -10 on WS10969/WS10973 vs the
// current -20 on WS10970/WS10974), so updated_at is what separates the current
// text from a stale copy; id order alone would always return the oldest.
const skillRowOrder = ` ORDER BY CASE WHEN wiki_page LIKE 'Template:ES%' THEN 0 ELSE 1 END, updated_at DESC, id DESC LIMIT 1`

// skillAnyKindOrder is skillRowOrder with kind priority first, used when the
// caller did not narrow the kind.
const skillAnyKindOrder = ` ORDER BY CASE kind WHEN 'active' THEN 0 WHEN 'leader' THEN 1 WHEN 'combo' THEN 2
	WHEN 'team' THEN 3 ELSE 4 END, CASE WHEN wiki_page LIKE 'Template:ES%' THEN 0 ELSE 1 END, updated_at DESC, id DESC LIMIT 1`

// scanSkillRow scans one skill row, reporting sql.ErrNoRows as (nil, nil).
func scanSkillRow(row *sql.Row) (*model.Skill, error) {
	s, err := scanSkill(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

// isNumericIdent reports whether ident is a bare decimal integer (no sign,
// spaces or decimal point).
func isNumericIdent(ident string) bool {
	if ident == "" || len(ident) > 18 {
		return false
	}
	for i := 0; i < len(ident); i++ {
		if ident[i] < '0' || ident[i] > '9' {
			return false
		}
	}
	return true
}

// findSkillByName resolves exact (name[, kind]) rows with skillRowOrder.
func (d *DB) findSkillByName(name, kind string) (*model.Skill, error) {
	if kind != "" {
		s, err := scanSkillRow(d.sql.QueryRow(`SELECT `+skillCols+` FROM skills WHERE name = ? AND kind = ?`+skillRowOrder, name, kind))
		if err != nil || s != nil {
			return s, err
		}
	}
	return scanSkillRow(d.sql.QueryRow(`SELECT `+skillCols+` FROM skills WHERE name = ?`+skillAnyKindOrder, name))
}

// findSkillByNumber resolves a numeric identifier. Wave data (es_ids) carries
// the enemy skill's wiki number, which is skills.src_id — so src_id wins, and
// skills.id is only tried when no src_id matches. Switching the order would
// reintroduce the id-collision bug (skill id 10974 is 能力繼承, while src_id
// 10974 is 心動臨界).
func (d *DB) findSkillByNumber(num, kind string) (*model.Skill, error) {
	// es_ids keep their leading zeros; src_id may be stored without them.
	srcIDs := []string{num}
	if trimmed := strings.TrimLeft(num, "0"); trimmed != "" && trimmed != num {
		srcIDs = append(srcIDs, trimmed)
	}
	for _, src := range srcIDs {
		if kind != "" {
			// 數字查詢的 kind 是硬過濾：回錯類別的技能比查無更糟。
			s, err := scanSkillRow(d.sql.QueryRow(`SELECT `+skillCols+` FROM skills WHERE src_id = ? AND kind = ?`+skillRowOrder, src, kind))
			if err != nil || s != nil {
				return s, err
			}
			continue
		}
		s, err := scanSkillRow(d.sql.QueryRow(`SELECT `+skillCols+` FROM skills WHERE src_id = ?`+skillAnyKindOrder, src))
		if err != nil || s != nil {
			return s, err
		}
	}
	id, err := strconv.ParseInt(num, 10, 64)
	if err != nil || id <= 0 {
		return nil, nil
	}
	if kind != "" {
		return scanSkillRow(d.sql.QueryRow(`SELECT `+skillCols+` FROM skills WHERE id = ? AND kind = ?`, id, kind))
	}
	return scanSkillRow(d.sql.QueryRow(`SELECT `+skillCols+` FROM skills WHERE id = ?`, id))
}

// GetSkill 以名稱、數字編號（es_ids／src_id 優先，其次 skills.id）或別名（可限定 kind）解析技能。
// 同名技能可能跨 kind 或多個敵技模板；查詢依「指定 kind → ES 模板優先 → 最新更新」選一列。
func (d *DB) GetSkill(name, kind string) (*model.Skill, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("技能查詢為空")
	}
	if isNumericIdent(name) {
		s, err := d.findSkillByNumber(name, kind)
		if err != nil {
			return nil, err
		}
		if s == nil {
			return nil, sql.ErrNoRows
		}
		return d.finishSkill(s), nil
	}
	// 維基頁面式敵技／場景技引用（「場景技能/10973」「敵人技能/913」「Template:WS10973」
	// 「Template:ES913」，常見於關卡註釋與 family 欄位）：數字部分是 skills.src_id。
	if ref, ok := parseEnemySkillRef(name); ok {
		s, err := d.findSkillByNumber(ref, kind)
		if err != nil {
			return nil, err
		}
		if s != nil {
			return d.finishSkill(s), nil
		}
		// 查無此編號：落到名稱流程，最後仍回 ErrNoRows（由呼叫端帶原始輸入提示）。
	}
	s, err := d.findSkillByName(name, kind)
	if err != nil {
		return nil, err
	}
	if s != nil {
		return d.finishSkill(s), nil
	}
	if ref, ok, err := d.lookupAlias("skill", name); err != nil {
		return nil, err
	} else if ok {
		if ref.ID > 0 {
			var s *model.Skill
			if kind != "" {
				s, err = scanSkillRow(d.sql.QueryRow(`SELECT `+skillCols+` FROM skills WHERE id = ? AND kind = ?`, ref.ID, kind))
			} else {
				s, err = scanSkillRow(d.sql.QueryRow(`SELECT `+skillCols+` FROM skills WHERE id = ?`, ref.ID))
			}
			if err != nil {
				return nil, err
			}
			if s != nil {
				return d.finishSkill(s), nil
			}
		}
		if strings.TrimSpace(ref.Key) != "" {
			s, err := d.findSkillByName(ref.Key, kind)
			if err != nil {
				return nil, err
			}
			if s != nil {
				return d.finishSkill(s), nil
			}
		}
	}
	// 卡片的技能引用常是維基子頁標題（例如「聖劍/2621」），退回基底名稱。
	if i := strings.IndexByte(name, '/'); i > 0 {
		if base := strings.TrimSpace(name[:i]); base != "" && !strings.Contains(base, "/") {
			return d.GetSkill(base, kind)
		}
	}
	// 模糊：名稱優先，其次效果內文
	base := `SELECT ` + skillCols + ` FROM skills WHERE `
	where := `name LIKE ?`
	args := []any{"%" + name + "%"}
	if kind != "" {
		where += ` AND kind = ?`
		args = append(args, kind)
	}
	s, err = scanSkillRow(d.sql.QueryRow(base+where+` ORDER BY LENGTH(name), updated_at DESC, id DESC LIMIT 1`, args...))
	if err != nil {
		return nil, err
	}
	if s != nil {
		return d.finishSkill(s), nil
	}
	return nil, sql.ErrNoRows
}

func (d *DB) finishSkill(s *model.Skill) *model.Skill {
	s.Tags = d.tagsFor("skill_tags", "skill_id", s.ID)
	return s
}

// parseEnemySkillRef 解析維基頁面式敵技引用：「場景技能/<id>」「敵人技能/<id>」
// 或 Template:WS<id>／Template:ES<id>，回傳其數字編號（skills.src_id）。
func parseEnemySkillRef(name string) (string, bool) {
	for _, p := range []string{"場景技能/", "敵人技能/", "Template:WS", "Template:ES"} {
		if !strings.HasPrefix(name, p) {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(name, p))
		if isNumericIdent(rest) {
			return rest, true
		}
	}
	return "", false
}

// SkillByID 以資料列 id 取技能（不做名稱／別名解析）；查無回 (nil, nil)。
// 僅供數字編號同時對應 src_id 與資料列 id 時的撞號提示使用。
func (d *DB) SkillByID(id int64) (*model.Skill, error) {
	if id <= 0 {
		return nil, nil
	}
	s, err := scanSkillRow(d.sql.QueryRow(`SELECT `+skillCols+` FROM skills WHERE id = ?`, id))
	if err != nil || s == nil {
		return nil, err
	}
	return d.finishSkill(s), nil
}

// EnemySkills 檢索敵人技能：q 比對名稱/效果/詳細/家族；family 精確過濾家族。
func (d *DB) EnemySkills(q, family string, limit int) ([]model.Skill, error) {
	if limit <= 0 {
		limit = 50
	} else if limit > 500 {
		limit = 500
	}
	query := `SELECT ` + skillCols + ` FROM skills WHERE kind = 'enemy'`
	var args []any
	if family != "" {
		// family 可為維基 link 家族名、英文 slug 或中文家族名：
		// 先比對 skills.family（link），再比對 skill_tags（DetectFamilies 產出的家族 slug）。
		slugs := []string{family}
		if t, err := d.ResolveEnemyTag(family); err == nil && t.Slug != family {
			slugs = append(slugs, t.Slug)
		}
		query += ` AND (family = ? OR EXISTS (SELECT 1 FROM skill_tags st
			WHERE st.skill_id = skills.id AND st.tag IN (` + placeholders(len(slugs)) + `)))`
		args = append(args, family)
		args = append(args, anyArgs(slugs)...)
	}
	if q = strings.TrimSpace(q); q != "" {
		like := "%" + q + "%"
		query += ` AND (name LIKE ? OR effect LIKE ? OR detail LIKE ? OR family LIKE ?)`
		args = append(args, like, like, like, like)
	}
	query += ` ORDER BY CAST(src_id AS INTEGER), name LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Skill
	for rows.Next() {
		s, err := scanSkill(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 先關閉結果集再逐列補標籤：MaxOpenConns(1) 下在迭代中開新查詢會死鎖。
	rows.Close()
	for i := range out {
		out[i].Tags = d.tagsFor("skill_tags", "skill_id", out[i].ID)
	}
	return out, nil
}

// EnemySkillFamilies 回傳敵技家族清單與數量。
type FamilyCount struct {
	Family string `json:"family"`
	Count  int    `json:"count"`
}

// EnemyFamilies 列出敵技家族（含策展家族與未策展的維基 link 家族）與成員數。
// 以 skill_tags 統計實際被判定到該家族的敵技數。
func (d *DB) EnemyFamilies() ([]FamilyCount, error) {
	rows, err := d.sql.Query(`SELECT t.name, COUNT(DISTINCT st.skill_id) AS n
		FROM tags t JOIN skill_tags st ON st.tag = t.slug
		WHERE t.kind = 'enemy'
		GROUP BY t.slug
		ORDER BY n DESC, t.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FamilyCount
	for rows.Next() {
		var f FamilyCount
		if err := rows.Scan(&f.Family, &f.Count); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ───────────────────────── 關卡 ─────────────────────────

const stageCols = `id, page, name, category, attr, stamina, battles, exp,
  limit_text, series, open_record, rewards, raw, updated_at`

func scanStage(scan func(dest ...any) error) (*model.Stage, error) {
	st := &model.Stage{}
	err := scan(&st.ID, &st.Page, &st.Name, &st.Category, &st.Attr, &st.Stamina,
		&st.Battles, &st.Exp, &st.LimitText, &st.Series, &st.OpenRecord, &st.Rewards,
		&st.Raw, &st.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return st, nil
}

// FindStages 以名稱/頁面/別名/模糊解析關卡，並附上波次資料。
func (d *DB) FindStages(ident string, limit int) ([]model.Stage, error) {
	ident = strings.TrimSpace(ident)
	if ident == "" {
		return nil, fmt.Errorf("關卡查詢為空")
	}
	if limit <= 0 {
		limit = 10
	} else if limit > 200 {
		limit = 200
	}
	if isNumericIdent(ident) {
		// 純數字先當關卡編號（stages.id）——tos_search／tos_extreme_rank 回傳的
		// stage_id 就是這個值。查無即回空，不再拿數字去比名稱或別名。
		id, err := strconv.ParseInt(ident, 10, 64)
		if err != nil {
			return nil, nil
		}
		stages, err := d.queryStages(`WHERE id = ?`, id)
		if err != nil {
			return nil, err
		}
		return d.attachWaves(stages)
	}
	queries := []struct {
		where string
		arg   string
	}{
		{`name = ?`, ident},
		{`page = ?`, ident},
	}
	for _, qd := range queries {
		stages, err := d.queryStages(`WHERE `+qd.where+` ORDER BY id LIMIT ?`, qd.arg, limit)
		if err != nil {
			return nil, err
		}
		if len(stages) > 0 {
			return d.attachWaves(stages)
		}
	}
	if ref, ok, err := d.lookupAlias("stage", ident); err != nil {
		return nil, err
	} else if ok {
		stages, err := d.queryStages(`WHERE page = ? OR name = ? ORDER BY id LIMIT ?`, ref.Key, ref.Key, limit)
		if err != nil {
			return nil, err
		}
		if len(stages) > 0 {
			return d.attachWaves(stages)
		}
	}
	stages, err := d.queryStages(`WHERE name LIKE ? OR page LIKE ? ORDER BY id LIMIT ?`,
		"%"+ident+"%", "%"+ident+"%", limit)
	if err != nil {
		return nil, err
	}
	return d.attachWaves(stages)
}

func (d *DB) queryStages(where string, args ...any) ([]model.Stage, error) {
	rows, err := d.sql.Query(`SELECT `+stageCols+` FROM stages `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Stage
	for rows.Next() {
		st, err := scanStage(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

// ListStages 依分類/更新時間列出關卡（不含波次）。
func (d *DB) ListStages(category, since string, limit int) ([]model.Stage, error) {
	if limit <= 0 {
		limit = 30
	} else if limit > 500 {
		limit = 500
	}
	q := `SELECT ` + stageCols + ` FROM stages WHERE 1=1`
	var args []any
	if category != "" {
		q += ` AND (category = ? OR category LIKE ?)`
		args = append(args, category, "%"+category+"%")
	}
	if since != "" {
		q += ` AND updated_at >= ?`
		args = append(args, since)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Stage
	for rows.Next() {
		st, err := scanStage(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

// attachWaves 補上每關的波次資料。
func (d *DB) attachWaves(stages []model.Stage) ([]model.Stage, error) {
	for i := range stages {
		waves, err := d.Waves(stages[i].ID)
		if err != nil {
			return nil, err
		}
		stages[i].Waves = waves
	}
	return stages, nil
}

// Waves 讀取某關卡全部波次。
func (d *DB) Waves(stageID int64) ([]model.Wave, error) {
	rows, err := d.sql.Query(`SELECT idx, card_id, enemy_name, attr, damage, hp, def, cd, coin,
		flags, es_ids, es_names, note FROM stage_waves WHERE stage_id = ? ORDER BY idx`, stageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Wave
	for rows.Next() {
		var w model.Wave
		var flags, esIDs, esNames string
		if err := rows.Scan(&w.Idx, &w.CardID, &w.EnemyName, &w.Attr, &w.Damage, &w.HP,
			&w.Def, &w.CD, &w.Coin, &flags, &esIDs, &esNames, &w.Note); err != nil {
			return nil, err
		}
		rawFlags := parseJSONList(flags)
		for _, f := range rawFlags {
			if strings.HasPrefix(f, "@r:") {
				w.Round = strings.TrimPrefix(f, "@r:")
				continue
			}
			w.Flags = append(w.Flags, f)
		}
		w.ESIDs = parseJSONList(esIDs)
		w.ESNames = parseJSONList(esNames)
		out = append(out, w)
	}
	return out, rows.Err()
}

// StagesByPagePrefix 回傳頁面標題等於 prefix、位於 prefix/ 子頁或 prefix 後接
// 空白的所有關卡（供月度挑戰任務把「2026 十二月挑戰」「…/LV.1-8」「… Extra」
// 整組子關卡一次取出；依 id 排序，實際顯示順序由呼叫端決定）。
func (d *DB) StagesByPagePrefix(prefix string) ([]StageBrief, error) {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return nil, nil
	}
	rows, err := d.sql.Query(`SELECT id, page, name, category, open_record FROM stages
		WHERE page = ? OR page LIKE ? OR page LIKE ?
		ORDER BY id`, prefix, prefix+"/%", prefix+" %")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StageBrief
	for rows.Next() {
		var s StageBrief
		if err := rows.Scan(&s.ID, &s.Page, &s.Name, &s.Category, &s.OpenRecord); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// StageBossCardID 回傳關卡最後一波（idx 最大）有卡號的敵人卡片 ID；沒有
// 敵人卡號（或關卡不存在）回 0。行事曆縮圖以頭目卡片圖示代表該關。
func (d *DB) StageBossCardID(stageID int64) (int, error) {
	var cardID int
	err := d.sql.QueryRow(`SELECT card_id FROM stage_waves
		WHERE stage_id = ? AND card_id > 0 ORDER BY idx DESC LIMIT 1`, stageID).Scan(&cardID)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return cardID, nil
}

func parseJSONList(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" || s == "[]" {
		return nil
	}
	return parser.JSONList(s)
}

// ───────────────────────── 標籤 ─────────────────────────

func scanTag(scan func(dest ...any) error) (*model.Tag, error) {
	t := &model.Tag{}
	var counters string
	err := scan(&t.Slug, &t.Name, &t.Kind, &t.Family, &t.Description, &counters, &t.Src)
	if err != nil {
		return nil, err
	}
	t.Counters = parseCounters(counters)
	return t, nil
}

func parseCounters(s string) []model.Counter {
	s = strings.TrimSpace(s)
	if s == "" || s == "[]" {
		return nil
	}
	var out []model.Counter
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	return out
}

const tagCols = `slug, name, kind, family, description, counters, src`

// ListTags 列出標籤定義（可依 kind 過濾）。
func (d *DB) ListTags(kind string) ([]model.Tag, error) {
	q := `SELECT ` + tagCols + ` FROM tags`
	var args []any
	if kind != "" {
		q += ` WHERE kind = ?`
		args = append(args, kind)
	}
	q += ` ORDER BY kind, slug`
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Tag
	for rows.Next() {
		t, err := scanTag(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ResolveTag 以 slug 或中文名精確解析標籤；同名跨 kind 時優先 slug 全等者。
func (d *DB) ResolveTag(q string) (*model.Tag, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, fmt.Errorf("標籤查詢為空")
	}
	row := d.sql.QueryRow(`SELECT `+tagCols+` FROM tags WHERE slug = ? OR name = ?
		ORDER BY (slug = ?) DESC, LENGTH(name), rowid LIMIT 1`, q, q, q)
	if t, err := scanTag(row.Scan); err == nil {
		return t, nil
	} else if err != sql.ErrNoRows {
		return nil, err
	}
	row = d.sql.QueryRow(`SELECT `+tagCols+` FROM tags WHERE name LIKE ? OR slug LIKE ? ORDER BY LENGTH(name) LIMIT 1`,
		"%"+q+"%", "%"+q+"%")
	if t, err := scanTag(row.Scan); err == nil {
		return t, nil
	} else if err != sql.ErrNoRows {
		return nil, err
	}
	return nil, sql.ErrNoRows
}

// resolveTagSlugsAll 回傳所有以 slug 或中文名「精確」命中的標籤 slug（可跨 kind，
// 例如「我方受傷增加」同時是敵技與卡片標籤）；沒有精確命中時才退回模糊的一筆。
func (d *DB) resolveTagSlugsAll(q string) []string {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil
	}
	out := []string{q}
	rows, err := d.sql.Query(`SELECT slug FROM tags WHERE slug = ? OR name = ?`, q, q)
	if err == nil {
		for rows.Next() {
			var slug string
			if rows.Scan(&slug) == nil && slug != q {
				out = append(out, slug)
			}
		}
		rows.Close()
	}
	if len(out) == 1 {
		if t, err := d.ResolveTag(q); err == nil && t.Slug != q {
			out = append(out, t.Slug)
		}
	}
	return out
}

// tagSlugs 回傳可用於比對 card_tags/skill_tags 的候選 slug（原始字串 + 所有精確命中的定義）。
func (d *DB) tagSlugs(q string) []string {
	return d.resolveTagSlugsAll(q)
}

// CardsByTag 回傳擁有指定標籤的卡片。
func (d *DB) CardsByTag(tag string, limit int) ([]model.Card, error) {
	if limit <= 0 {
		limit = 30
	} else if limit > 500 {
		limit = 500
	}
	slugs := d.tagSlugs(tag)
	// 通關次數先在子查詢聚合一次再 LEFT JOIN：原本的相關子查詢（每張卡掃一次
	// extreme_card_stats，該表沒有 card_id 索引）遇到熱門標籤（數千張卡）會
	// 慢到數秒甚至卡住；改寫後同一查詢為毫秒級，結果與排序不變。
	rows, err := d.sql.Query(`SELECT c.`+strings.ReplaceAll(cardCols, ", ", ", c.")+`
		FROM cards c
		JOIN (SELECT DISTINCT card_id FROM card_tags WHERE tag IN (`+placeholders(len(slugs))+`)) ct
		  ON ct.card_id = c.id
		LEFT JOIN (SELECT card_id, SUM(appearances) AS total FROM extreme_card_stats GROUP BY card_id) es
		  ON es.card_id = c.id
		ORDER BY
		  (CASE WHEN c.name LIKE '%造型%' THEN 1 ELSE 0 END) ASC,
		  (CASE WHEN c.race IN ('進化素材','強化素材','素材') THEN 1 ELSE 0 END) ASC,
		  COALESCE(es.total, 0) DESC,
		  c.star DESC,
		  c.id DESC
		LIMIT ?`, append(anyArgs(slugs), limit)...)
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

// CardsByTagBatch 批次回傳多個標籤各自的前 limit 張卡片（每標籤排序規則同 CardsByTag），
// 回傳 map[輸入標籤][]Card（查無卡片的標籤不出現在 map）。
// 供關卡 briefing 一次取數十個解盾標籤的代表卡：CardsByTag 每次都要重算
// extreme_card_stats 聚合、tagSlugs 與排序，逐標籤呼叫會累積成秒級延遲。
func (d *DB) CardsByTagBatch(tags []string, limit int) (map[string][]model.Card, error) {
	if limit <= 0 {
		limit = 30
	} else if limit > 500 {
		limit = 500
	}
	out := make(map[string][]model.Card, len(tags))
	if len(tags) == 0 {
		return out, nil
	}
	slugsFor := make(map[string][]string, len(tags))
	slugSeen := map[string]bool{}
	var allSlugs []string
	for _, tag := range tags {
		if _, done := slugsFor[tag]; done {
			continue
		}
		ss := d.tagSlugs(tag)
		slugsFor[tag] = ss
		for _, s := range ss {
			if !slugSeen[s] {
				slugSeen[s] = true
				allSlugs = append(allSlugs, s)
			}
		}
	}
	if len(allSlugs) == 0 {
		return out, nil
	}
	// 以視窗函式在單一查詢為每個 slug 排名；排序鍵與 CardsByTag 相同。
	// 視窗排序只帶窄欄位（tag／card_id／排序鍵）再回 join cards 取完整列：
	// 直接對寬列（raw、source_stages…）排序會讓 SQLite 的暫存排序大量溢寫磁碟。
	q := `SELECT top.tag, top.rn, ` + cardCols + `
		FROM (
			SELECT tag, card_id, rn FROM (
				SELECT ct.tag AS tag, ct.card_id AS card_id,
					ROW_NUMBER() OVER (
						PARTITION BY ct.tag
						ORDER BY
						  (CASE WHEN c.name LIKE '%造型%' THEN 1 ELSE 0 END) ASC,
						  (CASE WHEN c.race IN ('進化素材','強化素材','素材') THEN 1 ELSE 0 END) ASC,
						  COALESCE(es.total, 0) DESC,
						  c.star DESC,
						  c.id DESC
					) AS rn
				FROM card_tags ct
				JOIN cards c ON c.id = ct.card_id
				LEFT JOIN (SELECT card_id, SUM(appearances) AS total FROM extreme_card_stats GROUP BY card_id) es
				  ON es.card_id = c.id
				WHERE ct.tag IN (` + placeholders(len(allSlugs)) + `)
			) WHERE rn <= ?
		) top
		JOIN cards c ON c.id = top.card_id
		ORDER BY top.tag, top.rn`
	rows, err := d.sql.Query(q, append(anyArgs(allSlugs), limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bySlug := make(map[string][]model.Card, len(allSlugs))
	for rows.Next() {
		var tag string
		var rn int
		c := model.Card{}
		if err := rows.Scan(append([]any{&tag, &rn}, cardScanArgs(&c)...)...); err != nil {
			return nil, err
		}
		bySlug[tag] = append(bySlug[tag], c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	handled := make(map[string]bool, len(tags))
	for _, tag := range tags {
		if handled[tag] {
			continue
		}
		handled[tag] = true
		ss := slugsFor[tag]
		if len(ss) == 1 {
			if cs := bySlug[ss[0]]; len(cs) > 0 {
				out[tag] = cs
			}
			continue
		}
		// 展開成多個 slug（例如名稱同時命中跨 kind 定義）：沿用單標籤查詢以維持
		// 跨 slug 去重與聯集排序（與 CardsByTag 完全一致）。
		cs, err := d.CardsByTag(tag, limit)
		if err != nil {
			return nil, err
		}
		if len(cs) > 0 {
			out[tag] = cs
		}
	}
	return out, nil
}

// SkillsByTag 回傳擁有指定標籤的技能。
func (d *DB) SkillsByTag(tag string, limit int) ([]model.Skill, error) {
	if limit <= 0 {
		limit = 30
	} else if limit > 500 {
		limit = 500
	}
	slugs := d.tagSlugs(tag)
	rows, err := d.sql.Query(`SELECT s.`+strings.ReplaceAll(skillCols, ", ", ", s.")+`
		FROM skill_tags st JOIN skills s ON s.id = st.skill_id
		WHERE st.tag IN (`+placeholders(len(slugs))+`)
		ORDER BY s.kind, s.name LIMIT ?`, append(anyArgs(slugs), limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Skill
	for rows.Next() {
		s, err := scanSkill(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

func anyArgs(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// ───────────────────────── 統計 ─────────────────────────

// Stats 回傳資料庫概況（各表筆數、爬取時間、檔案大小）。
func (d *DB) Stats() (map[string]any, error) {
	count := func(q string) int64 {
		var n int64
		d.sql.QueryRow(q).Scan(&n)
		return n
	}
	skillsByKind := map[string]int64{}
	if rows, err := d.sql.Query(`SELECT kind, COUNT(*) FROM skills GROUP BY kind`); err == nil {
		for rows.Next() {
			var k string
			var n int64
			if rows.Scan(&k, &n) == nil {
				skillsByKind[k] = n
			}
		}
		rows.Close()
	}
	var size int64
	if fi, err := os.Stat(d.path); err == nil {
		size = fi.Size()
	}
	meta := map[string]string{}
	if mrows, err := d.sql.Query(`SELECT key, value FROM meta`); err == nil {
		for mrows.Next() {
			var k, v string
			if mrows.Scan(&k, &v) == nil {
				meta[k] = v
			}
		}
		// 先關閉結果集：後續 count 查詢需要同一個連線（MaxOpenConns(1)）
		mrows.Close()
	}
	const tacticalEnemyCond = `kind = 'enemy' AND wiki_page NOT LIKE 'Template:WS%' AND wiki_page NOT LIKE 'Template:特性#%' AND family NOT LIKE '場景技能/%' AND name NOT LIKE '掉落【%' AND name != '沒有技能'`
	enemyTotal := count(`SELECT COUNT(*) FROM skills WHERE ` + tacticalEnemyCond)
	enemyTagged := count(`SELECT COUNT(DISTINCT s.id) FROM skills s
		JOIN skill_tags st ON st.skill_id = s.id
		JOIN tags t ON t.slug = st.tag AND t.kind = 'enemy'
		WHERE s.` + strings.ReplaceAll(tacticalEnemyCond, " AND ", " AND s."))
	coverage := map[string]any{"tagged": enemyTagged, "total": enemyTotal}
	if enemyTotal > 0 {
		coverage["pct"] = float64(enemyTagged) * 100 / float64(enemyTotal)
	}
	return map[string]any{
		"db_path":               d.path,
		"db_size_bytes":         size,
		"cards":                 count(`SELECT COUNT(*) FROM cards`),
		"skills":                count(`SELECT COUNT(*) FROM skills`),
		"skills_by_kind":        skillsByKind,
		"stages":                count(`SELECT COUNT(*) FROM stages`),
		"waves":                 count(`SELECT COUNT(*) FROM stage_waves`),
		"tags":                  count(`SELECT COUNT(*) FROM tags`),
		"aliases":               count(`SELECT COUNT(*) FROM aliases`),
		"enemy_family_coverage": coverage,
		"meta":                  meta,
	}, nil
}
