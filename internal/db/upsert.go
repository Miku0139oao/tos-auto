package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/parser"
)

// ───────────────────────── 寫入：卡片 ─────────────────────────

// UpsertCards 以單一交易批次寫入/更新卡片（含標籤與 FTS 同步）。
func (d *DB) UpsertCards(cards []model.Card) error {
	if len(cards) == 0 {
		return nil
	}
	return d.Tx(func(tx *sql.Tx) error {
		for i := range cards {
			if err := upsertCardTx(tx, &cards[i]); err != nil {
				return fmt.Errorf("卡片 %d (%s): %w", cards[i].ID, cards[i].Name, err)
			}
		}
		return nil
	})
}

func upsertCardTx(tx *sql.Tx, c *model.Card) error {
	if c.UpdatedAt == "" {
		c.UpdatedAt = nowStamp()
	}
	_, err := tx.Exec(`
INSERT INTO cards(id, name, attr, race, star, cost, series, max_level,
  hp_min, atk_min, rec_min, hp_max, atk_max, rec_max,
  active_skill, active_skill2, leader_skill, enemy_skill, enemy_cd, enemy_def,
  evo_from, evo_to, transform_to, merge_to, merge_from,
  evo_materials, source, source_stages, refine,
  wiki_page, raw, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
  name=excluded.name, attr=excluded.attr, race=excluded.race, star=excluded.star,
  cost=excluded.cost, series=excluded.series, max_level=excluded.max_level,
  hp_min=excluded.hp_min, atk_min=excluded.atk_min, rec_min=excluded.rec_min,
  hp_max=excluded.hp_max, atk_max=excluded.atk_max, rec_max=excluded.rec_max,
  active_skill=excluded.active_skill, active_skill2=excluded.active_skill2,
  leader_skill=excluded.leader_skill,
  enemy_skill=excluded.enemy_skill, enemy_cd=excluded.enemy_cd, enemy_def=excluded.enemy_def,
  evo_from=excluded.evo_from, evo_to=excluded.evo_to,
  transform_to=excluded.transform_to, merge_to=excluded.merge_to, merge_from=excluded.merge_from,
  evo_materials=excluded.evo_materials,
  source=excluded.source, source_stages=excluded.source_stages, refine=excluded.refine,
  wiki_page=excluded.wiki_page, raw=excluded.raw, updated_at=excluded.updated_at`,
		c.ID, c.Name, c.Attr, c.Race, c.Star, c.Cost, c.Series, c.MaxLevel,
		c.HPMin, c.ATKMin, c.RECMin, c.HPMax, c.ATKMax, c.RECMax,
		c.ActiveSkill, c.ActiveSkill2, c.LeaderSkill, c.EnemySkill, c.EnemyCD, c.EnemyDef,
		c.EvoFrom, c.EvoTo, c.TransformTo, c.MergeTo, JSONOrStr(c.MergeFrom),
		JSONOrStr(c.EvoMaterials), c.Source, JSONOrStr(c.SourceStages),
		JSONOrStr(c.Refine), c.WikiPage, c.Raw, c.UpdatedAt)
	if err != nil {
		return err
	}
	if err := replaceJoinTags(tx, "card_tags", "card_id", int64(c.ID), c.Tags); err != nil {
		return err
	}
	body := cardFTSBodyTx(tx, c)
	return refreshFTS(tx, "card", int64(c.ID), c.Name, body)
}

// cardFTSBodyTx 組合卡片的全文檢索文本，涵蓋卡名、系列、屬性、種族、取得來源，
// 以及已收錄的主動／隊長技效果、隊伍技描述與標籤中文名稱，讓技能與隊伍技關鍵字可直接查到卡。
func cardFTSBodyTx(tx *sql.Tx, c *model.Card) string {
	parts := []string{c.Name, c.Series, c.Attr, c.Race, c.Source}
	for _, skName := range []string{c.ActiveSkill, c.ActiveSkill2, c.LeaderSkill} {
		skName = strings.TrimSpace(skName)
		if skName == "" {
			continue
		}
		var eff string
		if err := tx.QueryRow(`SELECT effect FROM skills WHERE name = ? AND kind IN ('active','leader','combo') ORDER BY id LIMIT 1`, skName).Scan(&eff); err == nil && eff != "" {
			parts = append(parts, eff)
		}
	}
	if rows, err := tx.Query(`SELECT description, skill_tags FROM team_skills WHERE card_id = ? ORDER BY seq`, c.ID); err == nil {
		var ts []string
		for rows.Next() {
			var desc, stags string
			if rows.Scan(&desc, &stags) == nil {
				if desc != "" {
					ts = append(ts, desc)
				}
				if stags != "" {
					ts = append(ts, stags)
				}
			}
		}
		rows.Close()
		parts = append(parts, ts...)
	}
	if len(c.Tags) > 0 {
		if rows, err := tx.Query(`SELECT name FROM tags WHERE slug IN (`+placeholders(len(c.Tags))+`)`, anyArgs(c.Tags)...); err == nil {
			var tnames []string
			for rows.Next() {
				var nm string
				if rows.Scan(&nm) == nil && nm != "" {
					tnames = append(tnames, nm)
				}
			}
			rows.Close()
			parts = append(parts, tnames...)
		}
	}
	return strings.Join(parts, " ")
}

// ───────────────────────── 寫入：技能 ─────────────────────────

// UpsertSkills 以單一交易批次寫入/更新技能（以名稱唯一鍵）。
func (d *DB) UpsertSkills(skills []model.Skill) error {
	if len(skills) == 0 {
		return nil
	}
	return d.Tx(func(tx *sql.Tx) error {
		for i := range skills {
			if err := upsertSkillTx(tx, &skills[i]); err != nil {
				return fmt.Errorf("技能 %q: %w", skills[i].Name, err)
			}
		}
		return nil
	})
}

func upsertSkillTx(tx *sql.Tx, s *model.Skill) error {
	if s.UpdatedAt == "" {
		s.UpdatedAt = nowStamp()
	}
	// 同一 wiki 頁面若改名或改 kind，先清掉以舊鍵存在的列，避免殘留孤兒。
	if s.WikiPage != "" {
		if err := deleteStaleSkillRows(tx, s); err != nil {
			return err
		}
	}
	row := tx.QueryRow(`
INSERT INTO skills(name, kind, subtype, effect, detail, max_cd, min_cd, max_ep, min_ep,
  icon, family, src_id, refs, wiki_page, raw, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(name, kind, src_id) DO UPDATE SET
  subtype=excluded.subtype, effect=excluded.effect,
  detail=excluded.detail, max_cd=excluded.max_cd, min_cd=excluded.min_cd,
  max_ep=excluded.max_ep, min_ep=excluded.min_ep,
  icon=excluded.icon, family=excluded.family,
  refs=excluded.refs, wiki_page=excluded.wiki_page, raw=excluded.raw,
  updated_at=excluded.updated_at
RETURNING id`,
		s.Name, s.Kind, s.Subtype, s.Effect, s.Detail, s.MaxCD, s.MinCD, s.MaxEP, s.MinEP,
		s.Icon, s.Family, s.SrcID, s.Refs, s.WikiPage, s.Raw, s.UpdatedAt)
	if err := row.Scan(&s.ID); err != nil {
		return err
	}
	if err := replaceJoinTags(tx, "skill_tags", "skill_id", s.ID, s.Tags); err != nil {
		return err
	}
	body := s.Name + " " + s.Family + " " + s.Effect + " " + s.Detail
	return refreshFTS(tx, "skill", s.ID, s.Name, body)
}

// deleteStaleSkillRows 移除「同一個 wiki 頁面」但鍵（name/kind/src_id）已改變的舊列。
func deleteStaleSkillRows(tx *sql.Tx, s *model.Skill) error {
	rows, err := tx.Query(`SELECT id FROM skills
		WHERE wiki_page = ? AND NOT (name = ? AND kind = ? AND src_id = ?)`,
		s.WikiPage, s.Name, s.Kind, s.SrcID)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		var ftsRowid int64
		switch err := tx.QueryRow(`SELECT fts_rowid FROM fts_rowids WHERE kind = 'skill' AND ref_id = ?`, id).Scan(&ftsRowid); err {
		case nil:
			if _, err := tx.Exec(`DELETE FROM fts WHERE rowid = ?`, ftsRowid); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM fts_rowids WHERE kind = 'skill' AND ref_id = ?`, id); err != nil {
				return err
			}
		case sql.ErrNoRows:
		default:
			return err
		}
		if _, err := tx.Exec(`DELETE FROM skill_tags WHERE skill_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM skills WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

// ───────────────────────── 寫入：關卡 ─────────────────────────

// UpsertStages 以單一交易批次寫入/更新關卡（(page,name) 唯一鍵，波次全量替換）。
func (d *DB) UpsertStages(stages []model.Stage) error {
	if len(stages) == 0 {
		return nil
	}
	return d.Tx(func(tx *sql.Tx) error {
		for i := range stages {
			if err := upsertStageTx(tx, &stages[i]); err != nil {
				return fmt.Errorf("關卡 %q / %q: %w", stages[i].Page, stages[i].Name, err)
			}
		}
		return nil
	})
}

// PruneStages 刪除所列 pages 中已不存在於 parsed 的子關卡（含波次與 FTS 列）。
// 只處理明確列舉完整抓取的頁面，回傳刪除的子關卡數。
func (d *DB) PruneStages(pages []string, parsed []model.Stage) (int64, error) {
	if len(pages) == 0 {
		return 0, nil
	}
	keep := make(map[string]map[string]bool, len(pages))
	for _, p := range pages {
		keep[p] = map[string]bool{}
	}
	for _, st := range parsed {
		if m, ok := keep[st.Page]; ok {
			m[st.Name] = true
		}
	}
	var deleted int64
	err := d.Tx(func(tx *sql.Tx) error {
		for page, names := range keep {
			rows, err := tx.Query(`SELECT id, name FROM stages WHERE page = ?`, page)
			if err != nil {
				return err
			}
			type staleStage struct {
				id   int64
				name string
			}
			var stale []staleStage
			for rows.Next() {
				var r staleStage
				if err := rows.Scan(&r.id, &r.name); err != nil {
					rows.Close()
					return err
				}
				if !names[r.name] {
					stale = append(stale, r)
				}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
			for _, r := range stale {
				var ftsRowid int64
				switch err := tx.QueryRow(
					`SELECT fts_rowid FROM fts_rowids WHERE kind = 'stage' AND ref_id = ?`, r.id,
				).Scan(&ftsRowid); err {
				case nil:
					if _, err := tx.Exec(`DELETE FROM fts WHERE rowid = ?`, ftsRowid); err != nil {
						return err
					}
					if _, err := tx.Exec(
						`DELETE FROM fts_rowids WHERE kind = 'stage' AND ref_id = ?`, r.id,
					); err != nil {
						return err
					}
				case sql.ErrNoRows:
				default:
					return err
				}
				if _, err := tx.Exec(`DELETE FROM stage_waves WHERE stage_id = ?`, r.id); err != nil {
					return err
				}
				if _, err := tx.Exec(`DELETE FROM stages WHERE id = ?`, r.id); err != nil {
					return err
				}
			}
			deleted += int64(len(stale))
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

func upsertStageTx(tx *sql.Tx, st *model.Stage) error {
	if st.UpdatedAt == "" {
		st.UpdatedAt = nowStamp()
	}
	if st.OpenRecord == "" {
		st.OpenRecord = "[]"
	}
	if st.Rewards == "" {
		st.Rewards = "{}"
	}
	row := tx.QueryRow(`
INSERT INTO stages(page, name, category, attr, stamina, battles, exp,
  limit_text, series, open_record, rewards, raw, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(page, name) DO UPDATE SET
  category=excluded.category, attr=excluded.attr, stamina=excluded.stamina,
  battles=excluded.battles, exp=excluded.exp, limit_text=excluded.limit_text,
  series=excluded.series, open_record=excluded.open_record, rewards=excluded.rewards,
  raw=excluded.raw, updated_at=excluded.updated_at
RETURNING id`,
		st.Page, st.Name, st.Category, st.Attr, st.Stamina, st.Battles, st.Exp,
		st.LimitText, st.Series, st.OpenRecord, st.Rewards, st.Raw, st.UpdatedAt)
	if err := row.Scan(&st.ID); err != nil {
		return err
	}

	if _, err := tx.Exec(`DELETE FROM stage_waves WHERE stage_id = ?`, st.ID); err != nil {
		return err
	}
	for _, w := range st.Waves {
		dbFlags := w.Flags
		if w.Round != "" {
			dbFlags = append([]string{"@r:" + w.Round}, w.Flags...)
		}
		flags := JSONOr(dbFlags, "[]")
		esIDs := JSONOr(w.ESIDs, "[]")
		esNames := JSONOr(w.ESNames, "[]")
		if _, err := tx.Exec(`
INSERT INTO stage_waves(stage_id, idx, card_id, enemy_name, attr, damage, hp, def, cd,
  coin, flags, es_ids, es_names, note)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			st.ID, w.Idx, w.CardID, w.EnemyName, w.Attr, w.Damage, w.HP, w.Def, w.CD,
			w.Coin, flags, esIDs, esNames, w.Note); err != nil {
			return err
		}
	}
	body := st.Name + " " + st.Page + " " + st.Category + " " + st.Series + " " + st.LimitText
	return refreshFTS(tx, "stage", st.ID, st.Name, body)
}

// JSONOr 將字串切片序列化為 JSON；空切片回傳 fallback。
func JSONOr(items []string, fallback string) string {
	if len(items) == 0 {
		if fallback != "" {
			return fallback
		}
		return "[]"
	}
	b, err := json.Marshal(items)
	if err != nil {
		return fallback
	}
	return string(b)
}

// JSONOrStr 回傳已是 JSON 格式的字串；空字串以 "[]" 代之。
func JSONOrStr(s string) string {
	if strings.TrimSpace(s) == "" {
		return "[]"
	}
	return s
}

// ───────────────────────── 標籤體系 ─────────────────────────

// UpsertTags 寫入/更新標籤定義（分類體系）。
func (d *DB) UpsertTags(tags []model.Tag) error {
	if len(tags) == 0 {
		return nil
	}
	return d.Tx(func(tx *sql.Tx) error {
		for _, t := range tags {
			counters := "[]"
			if len(t.Counters) > 0 {
				b, err := json.Marshal(t.Counters)
				if err != nil {
					return fmt.Errorf("標籤 %s counters: %w", t.Slug, err)
				}
				counters = string(b)
			}
			if _, err := tx.Exec(`
INSERT INTO tags(slug, name, kind, family, description, counters, src)
VALUES (?,?,?,?,?,?,?)
ON CONFLICT(slug) DO UPDATE SET
  name=excluded.name, kind=excluded.kind, family=excluded.family,
  description=excluded.description, counters=excluded.counters, src=excluded.src`,
				t.Slug, t.Name, t.Kind, t.Family, t.Description, counters, t.Src); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReplaceAliases 以單一交易重建指定 kind 的別名表。
// items 為 alias → (refID, refKey) 的映射。
func (d *DB) ReplaceAliases(kind string, items map[string]AliasRef) error {
	return d.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM aliases WHERE kind = ?`, kind); err != nil {
			return err
		}
		for alias, ref := range items {
			if alias == "" {
				continue
			}
			if _, err := tx.Exec(
				`INSERT INTO aliases(alias, kind, ref_id, ref_key) VALUES(?,?,?,?)
				 ON CONFLICT(alias) DO UPDATE SET kind=excluded.kind, ref_id=excluded.ref_id, ref_key=excluded.ref_key`,
				alias, kind, ref.ID, ref.Key); err != nil {
				return err
			}
		}
		return nil
	})
}

// AliasRef 是別名指向的實體參照。
type AliasRef struct {
	ID  int64
	Key string
}

// ───────────────────────── 內部工具 ─────────────────────────

// replaceJoinTags 全量替換某實體的標籤關聯。
func replaceJoinTags(tx *sql.Tx, table, idCol string, id int64, tags []string) error {
	if _, err := tx.Exec(fmt.Sprintf(`DELETE FROM %s WHERE %s = ?`, table, idCol), id); err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(tags))
	for _, tag := range tags {
		if tag == "" {
			continue
		}
		if _, ok := seen[tag]; ok {
			continue
		}
		seen[tag] = struct{}{}
		if _, err := tx.Exec(fmt.Sprintf(`INSERT INTO %s(%s, tag) VALUES(?,?)`, table, idCol), id, tag); err != nil {
			return err
		}
	}
	return nil
}

// refreshFTS 全量替換某實體的 FTS 列（name 原文 + 斷詞 tokens）。
// FTS5 的 UNINDEXED 欄位沒有索引，不能用 WHERE kind/ref_id 刪除（會全表掃描），
// 因此以 fts_rowids 對照表取得舊 rowid 後精準刪除。
func refreshFTS(tx *sql.Tx, kind string, refID int64, refKey, body string) error {
	var oldRowid int64
	err := tx.QueryRow(`SELECT fts_rowid FROM fts_rowids WHERE kind = ? AND ref_id = ?`,
		kind, refID).Scan(&oldRowid)
	switch {
	case err == sql.ErrNoRows:
		// 首次寫入。
	case err != nil:
		return err
	default:
		if _, err := tx.Exec(`DELETE FROM fts WHERE rowid = ?`, oldRowid); err != nil {
			return err
		}
	}
	res, err := tx.Exec(`INSERT INTO fts(kind, ref_id, ref_key, name, tokens) VALUES(?,?,?,?,?)`,
		kind, refID, refKey, refKey, parser.FTSTokens(body))
	if err != nil {
		return err
	}
	newRowid, err := res.LastInsertId()
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO fts_rowids(kind, ref_id, fts_rowid) VALUES(?,?,?)
		ON CONFLICT(kind, ref_id) DO UPDATE SET fts_rowid = excluded.fts_rowid`,
		kind, refID, newRowid)
	return err
}
