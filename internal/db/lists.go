package db

import (
	"github.com/Miku0139oao/tos-auto/internal/model"
)

// ListCardNameID 回傳「卡片名稱 → 編號」映射（名稱重複時保留編號較小者）。
func (d *DB) ListCardNameID() (map[string]int, error) {
	rows, err := d.sql.Query(`SELECT name, id FROM cards ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var name string
		var id int
		if err := rows.Scan(&name, &id); err != nil {
			return nil, err
		}
		if _, ok := out[name]; !ok {
			out[name] = id
		}
	}
	return out, rows.Err()
}

// ListSkillNames 回傳「技能名稱 → 種類」映射。
func (d *DB) ListSkillNames() (map[string]string, error) {
	rows, err := d.sql.Query(`SELECT name, kind FROM skills`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			return nil, err
		}
		out[name] = kind
	}
	return out, rows.Err()
}

// ListStagePages 回傳全部關卡頁面集合。
func (d *DB) ListStagePages() (map[string]bool, error) {
	rows, err := d.sql.Query(`SELECT DISTINCT page FROM stages`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var page string
		if err := rows.Scan(&page); err != nil {
			return nil, err
		}
		out[page] = true
	}
	return out, rows.Err()
}

// EnemyNameBySrcID 回傳敵技維基 id → 技能名稱映射。
// 同一 id 有多個模板名時，優先採用 Template:ES<id> 形式的頁面（權威版本）。
func (d *DB) EnemyNameBySrcID() (map[string]string, error) {
	rows, err := d.sql.Query(`SELECT src_id, name FROM skills WHERE kind = 'enemy' AND src_id != ''
		ORDER BY CASE WHEN wiki_page LIKE 'Template:ES%' THEN 1 ELSE 0 END, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// AllCards 依編號順序讀取全部卡片（含標籤），供標籤重算使用。
func (d *DB) AllCards() ([]model.Card, error) {
	rows, err := d.sql.Query(`SELECT ` + cardCols + ` FROM cards ORDER BY id`)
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
