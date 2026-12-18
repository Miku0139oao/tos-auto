package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// SkillFill 描述一筆可補齊進 skills 表的技能定義（主動技／隊長技）。
type SkillFill struct {
	Name    string
	Kind    string // active | leader
	Subtype string // skill | lskill
	Effect  string
	MaxCD   int
	MinCD   int
	MaxEP   int
	MinEP   int
}

// CardSkillFill 記錄單張卡片從外部資料源抽出的主動技與隊長技。
type CardSkillFill struct {
	ActiveSkill  *SkillFill
	ActiveSkill2 *SkillFill
	LeaderSkill  *SkillFill
}

// CardSkillFillResult 回報空白技能補齊與標籤重算統計。
type CardSkillFillResult struct {
	CardsChecked int `json:"cards_checked"`
	CardsUpdated int `json:"cards_updated"`
	SkillsAdded  int `json:"skills_added"`
	SkillsFilled int `json:"skills_filled"`
	SkillsLinked int `json:"skills_linked"`
}

// FillBlankCardSkills 僅對資料庫中「空白」的主動技／隊長技欄位與缺失技能效果進行補齊，
// 絕不覆寫已有內容的維基欄位；補齊後若有變更會自動重算相關標籤與 FTS 索引。
func (d *DB) FillBlankCardSkills(fills map[int]CardSkillFill) (CardSkillFillResult, error) {
	var res CardSkillFillResult
	if len(fills) == 0 {
		return res, nil
	}

	type cardSkillRow struct {
		id         int
		a1, a2, ls string
	}

	stamp := nowStamp()
	err := d.Tx(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, active_skill, active_skill2, leader_skill FROM cards ORDER BY id`)
		if err != nil {
			return err
		}
		var cards []cardSkillRow
		for rows.Next() {
			var c cardSkillRow
			if err := rows.Scan(&c.id, &c.a1, &c.a2, &c.ls); err != nil {
				rows.Close()
				return err
			}
			cards = append(cards, c)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		for _, c := range cards {
			fill, ok := fills[c.id]
			if !ok {
				continue
			}
			res.CardsChecked++

			newA1, newA2, newL := c.a1, c.a2, c.ls
			if strings.TrimSpace(newA1) == "" && validSkillFill(fill.ActiveSkill) {
				newA1 = fill.ActiveSkill.Name
			}
			if strings.TrimSpace(newA2) == "" && validSkillFill(fill.ActiveSkill2) && fill.ActiveSkill2.Name != newA1 {
				newA2 = fill.ActiveSkill2.Name
			}
			if strings.TrimSpace(newL) == "" && validSkillFill(fill.LeaderSkill) {
				newL = fill.LeaderSkill.Name
			}

			if newA1 != c.a1 || newA2 != c.a2 || newL != c.ls {
				if _, err := tx.Exec(
					`UPDATE cards SET active_skill = ?, active_skill2 = ?, leader_skill = ?, updated_at = ? WHERE id = ?`,
					newA1, newA2, newL, stamp, c.id,
				); err != nil {
					return fmt.Errorf("更新卡片 #%d 技能名稱: %w", c.id, err)
				}
				res.CardsUpdated++
			}

			idStr := strconv.Itoa(c.id)
			if validSkillFill(fill.ActiveSkill) && newA1 == fill.ActiveSkill.Name {
				if err := ensureFilledSkillTx(tx, "active", *fill.ActiveSkill, idStr, stamp, &res); err != nil {
					return err
				}
			}
			if validSkillFill(fill.ActiveSkill2) && newA2 == fill.ActiveSkill2.Name {
				if err := ensureFilledSkillTx(tx, "active", *fill.ActiveSkill2, idStr, stamp, &res); err != nil {
					return err
				}
			}
			if validSkillFill(fill.LeaderSkill) && newL == fill.LeaderSkill.Name {
				if err := ensureFilledSkillTx(tx, "leader", *fill.LeaderSkill, idStr, stamp, &res); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return res, err
	}

	if res.CardsUpdated > 0 || res.SkillsAdded > 0 || res.SkillsFilled > 0 {
		if _, err := d.RetagAll(RetagOptions{}); err != nil {
			return res, fmt.Errorf("補齊後重算標籤失敗: %w", err)
		}
	}
	return res, nil
}

func validSkillFill(sf *SkillFill) bool {
	if sf == nil {
		return false
	}
	name := strings.TrimSpace(sf.Name)
	return name != "" && name != "沒有技能" && name != "無" && name != "變身"
}

func ensureFilledSkillTx(tx *sql.Tx, kind string, sf SkillFill, cardIDStr, stamp string, res *CardSkillFillResult) error {
	var id int64
	var existingEffect, refsJSON string
	err := tx.QueryRow(
		`SELECT id, effect, refs FROM skills WHERE name = ? AND kind = ? AND src_id = '' ORDER BY id LIMIT 1`,
		sf.Name, kind,
	).Scan(&id, &existingEffect, &refsJSON)

	if err == sql.ErrNoRows {
		refs, err := appendUniqueJSONRef("[]", cardIDStr)
		if err != nil {
			return err
		}
		subtype := sf.Subtype
		if subtype == "" {
			if kind == "leader" {
				subtype = "lskill"
			} else {
				subtype = "skill"
			}
		}
		if _, err := tx.Exec(
			`INSERT INTO skills(name, kind, subtype, effect, detail, max_cd, min_cd, max_ep, min_ep,
			  icon, family, src_id, refs, wiki_page, raw, updated_at)
			 VALUES (?,?,?,?,'',?,?,?,?,'','','',?,'','',?)`,
			sf.Name, kind, subtype, sf.Effect, sf.MaxCD, sf.MinCD, sf.MaxEP, sf.MinEP, refs, stamp,
		); err != nil {
			return fmt.Errorf("新增技能 %s/%s: %w", kind, sf.Name, err)
		}
		res.SkillsAdded++
		return nil
	}
	if err != nil {
		return err
	}

	newRefs, refsChanged := appendUniqueJSONRefWithFlag(refsJSON, cardIDStr)
	if strings.TrimSpace(existingEffect) == "" && strings.TrimSpace(sf.Effect) != "" {
		subtype := sf.Subtype
		if subtype == "" {
			if kind == "leader" {
				subtype = "lskill"
			} else {
				subtype = "skill"
			}
		}
		if _, err := tx.Exec(
			`UPDATE skills SET subtype = ?, effect = ?,
			   max_cd = CASE WHEN max_cd = 0 THEN ? ELSE max_cd END,
			   min_cd = CASE WHEN min_cd = 0 THEN ? ELSE min_cd END,
			   max_ep = CASE WHEN max_ep = 0 THEN ? ELSE max_ep END,
			   min_ep = CASE WHEN min_ep = 0 THEN ? ELSE min_ep END,
			   refs = ?, updated_at = ?
			 WHERE id = ?`,
			subtype, sf.Effect, sf.MaxCD, sf.MinCD, sf.MaxEP, sf.MinEP, newRefs, stamp, id,
		); err != nil {
			return fmt.Errorf("補齊空白技能 %s/%s: %w", kind, sf.Name, err)
		}
		res.SkillsFilled++
		return nil
	}

	if refsChanged {
		if _, err := tx.Exec(`UPDATE skills SET refs = ? WHERE id = ?`, newRefs, id); err != nil {
			return fmt.Errorf("更新技能關聯 refs %s/%s: %w", kind, sf.Name, err)
		}
		res.SkillsLinked++
	}
	return nil
}

func appendUniqueJSONRef(refsJSON, cardIDStr string) (string, error) {
	out, _ := appendUniqueJSONRefWithFlag(refsJSON, cardIDStr)
	return out, nil
}

func appendUniqueJSONRefWithFlag(refsJSON, cardIDStr string) (string, bool) {
	var list []string
	if strings.TrimSpace(refsJSON) != "" {
		_ = json.Unmarshal([]byte(refsJSON), &list)
	}
	for _, item := range list {
		if item == cardIDStr {
			if refsJSON == "" {
				refsJSON = "[]"
			}
			return refsJSON, false
		}
	}
	list = append(list, cardIDStr)
	b, err := json.Marshal(list)
	if err != nil {
		return refsJSON, false
	}
	return string(b), true
}
