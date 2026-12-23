package db

import (
	"database/sql"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

// ResolveEnemyTag 以 slug 或中文名解析「敵技家族」標籤（kind=enemy，模糊為後備）。
// 與 ResolveTag 不同：優先且只考慮敵技家族，避免模糊命中卡片標籤
// （例如查「拼圖盾」不應命中「無視拼圖盾」這種卡片標籤）。
func (d *DB) ResolveEnemyTag(q string) (*model.Tag, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, sql.ErrNoRows
	}
	row := d.sql.QueryRow(`SELECT `+tagCols+` FROM tags WHERE kind = 'enemy' AND (slug = ? OR name = ?) LIMIT 1`, q, q)
	if t, err := scanTag(row.Scan); err == nil {
		return t, nil
	}
	row = d.sql.QueryRow(`SELECT `+tagCols+` FROM tags WHERE kind = 'enemy' AND (name LIKE ? OR slug LIKE ?)
		ORDER BY LENGTH(name) LIMIT 1`, "%"+q+"%", "%"+q+"%")
	if t, err := scanTag(row.Scan); err == nil {
		return t, nil
	}
	return nil, sql.ErrNoRows
}

// FindTags 以 slug / 中文名 / 家族 / 模糊名稱搜尋標籤定義。
func (d *DB) FindTags(q string, limit int) ([]model.Tag, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := d.sql.Query(`SELECT `+tagCols+` FROM tags
		WHERE slug = ? OR name = ? OR family = ? OR name LIKE ? OR slug LIKE ?
		ORDER BY (src = 'taxonomy') DESC, (name = ?) DESC, (family = ?) DESC, LENGTH(name) LIMIT ?`,
		q, q, q, "%"+q+"%", "%"+q+"%", q, q, limit)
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

// TagsBySlugs 依 slug 清單取標籤定義（回傳順序不保證）。
func (d *DB) TagsBySlugs(slugs []string) ([]model.Tag, error) {
	if len(slugs) == 0 {
		return nil, nil
	}
	args := anyArgs(slugs)
	rows, err := d.sql.Query(`SELECT `+tagCols+` FROM tags WHERE slug IN (`+placeholders(len(slugs))+`)`, args...)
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

// CardsWithSkill 找出持有指定技能名稱的卡片（依技能種類比對 active_skill / active_skill2 / leader_skill）。
func (d *DB) CardsWithSkill(skillName, kind string, limit int) ([]model.Card, error) {
	if limit <= 0 {
		limit = 30
	} else if limit > 1000 {
		limit = 1000
	}
	var q string
	var args []any
	switch kind {
	case "leader":
		q = `SELECT ` + cardCols + ` FROM cards WHERE leader_skill = ?`
		args = []any{skillName}
	case "active", "combo":
		q = `SELECT ` + cardCols + ` FROM cards WHERE active_skill = ? OR active_skill2 = ?`
		args = []any{skillName, skillName}
	default:
		q = `SELECT ` + cardCols + ` FROM cards
			WHERE active_skill = ? OR active_skill2 = ? OR leader_skill = ?`
		args = []any{skillName, skillName, skillName}
	}
	q += ` ORDER BY star DESC, id LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(q, args...)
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

// SkillsByNames 批次以名稱取技能（供關卡波次解析敵技效果）。
// 同名技能以「敵技、Template:ES 頁面、最新更新（updated_at 較新）」為較佳版本
// （排序在後、覆寫較佳），與 GetSkill 的單筆優先序一致。
func (d *DB) SkillsByNames(names []string) (map[string]*model.Skill, error) {
	out := make(map[string]*model.Skill, len(names))
	if len(names) == 0 {
		return out, nil
	}
	rows, err := d.sql.Query(`SELECT `+skillCols+` FROM skills WHERE name IN (`+
		placeholders(len(names))+`)
		ORDER BY (kind = 'enemy') ASC, (wiki_page LIKE 'Template:ES%') ASC, updated_at ASC, id ASC`,
		anyArgs(names)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		s, err := scanSkill(rows.Scan)
		if err != nil {
			return nil, err
		}
		out[s.Name] = s
	}
	return out, rows.Err()
}

// DBMeta 讀取單一 meta 值（不存在回傳空字串）。
func (d *DB) DBMeta(key string) string {
	v, ok, err := d.GetMeta(key)
	if err != nil || !ok {
		return ""
	}
	return v
}
