package db

import (
	"database/sql"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

// EnsureTags 以 INSERT OR IGNORE 寫入標籤：已存在的 slug 不覆蓋
// （用於自動建立的敵技家族標籤，避免蓋掉人工維護的 counters）。
func (d *DB) EnsureTags(tags []model.Tag) error {
	if len(tags) == 0 {
		return nil
	}
	return d.Tx(func(tx *sql.Tx) error {
		for _, t := range tags {
			if _, err := tx.Exec(`
INSERT OR IGNORE INTO tags(slug, name, kind, family, description, counters, src)
VALUES (?,?,?,?,?,?,?)`,
				t.Slug, t.Name, t.Kind, t.Family, t.Description, "[]", t.Src); err != nil {
				return err
			}
		}
		return nil
	})
}

// UpsertAliases 合併寫入別名（不先清空，供增量更新使用）。
func (d *DB) UpsertAliases(kind string, items map[string]AliasRef) error {
	if len(items) == 0 {
		return nil
	}
	return d.Tx(func(tx *sql.Tx) error {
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

// RecomputeEvoFrom 以 evo_to 反推「缺少 evo_from」的卡（維基未提供時才補），回傳更新列數。
func (d *DB) RecomputeEvoFrom() (int64, error) {
	res, err := d.sql.Exec(`
UPDATE cards SET evo_from = COALESCE(
  (SELECT c2.id FROM cards c2 WHERE c2.evo_to = cards.id ORDER BY c2.id LIMIT 1), 0)
WHERE evo_from = 0 AND COALESCE(
  (SELECT c2.id FROM cards c2 WHERE c2.evo_to = cards.id ORDER BY c2.id LIMIT 1), 0) != 0`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UpdateCardTags 只更新單一卡片的標籤與 FTS（不重寫其他欄位）。
func (d *DB) UpdateCardTags(cardID int64, tags []string) error {
	return d.Tx(func(tx *sql.Tx) error {
		if err := replaceJoinTags(tx, "card_tags", "card_id", cardID, tags); err != nil {
			return err
		}
		return nil
	})
}
