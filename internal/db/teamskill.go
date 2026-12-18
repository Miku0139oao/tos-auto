// 隊伍技（team_skills）：卡片被動／條件式技能的存取層。
// 資料來源：tos-tools（https://github.com/tinghan33704/tos-tools）monsterData.tsx，
// 社群維護、每日更新；維基模板沒有隊伍技，這裡補上原文與發動條件。
package db

import (
	"fmt"
	"strings"
)

// TeamSkill 是一張卡的一條隊伍技（卡可能有多條）。
type TeamSkill struct {
	CardID       int    `json:"card_id"`
	CardName     string `json:"card_name,omitempty"`
	Seq          int    `json:"seq"`
	Description  string `json:"description"`
	Activate     string `json:"activate,omitempty"`
	SkillTags    string `json:"skill_tags,omitempty"`    // 逗號分隔
	ActivateTags string `json:"activate_tags,omitempty"` // 逗號分隔
	Relative     string `json:"relative,omitempty"`      // 關聯卡號或系列名，逗號分隔
	Version      string `json:"version,omitempty"`       // 卡片資料版本（如 v2024.40）
	VersionRank  int    `json:"version_rank,omitempty"`  // 版本排序鍵
}

const teamSkillCols = `card_id, card_name, seq, description, activate, skill_tags, activate_tags, relative, version, version_rank`

// ReplaceTeamSkills 以給定清單全量替換隊伍技資料（同一 (card_id, seq) 保留最後一筆）。
func (d *DB) ReplaceTeamSkills(rows []TeamSkill) (int, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM team_skills`); err != nil {
		return 0, err
	}
	stmt, err := tx.Prepare(`INSERT INTO team_skills (` + teamSkillCols + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(card_id, seq) DO UPDATE SET
			card_name = excluded.card_name, description = excluded.description,
			activate = excluded.activate, skill_tags = excluded.skill_tags,
			activate_tags = excluded.activate_tags, relative = excluded.relative,
			version = excluded.version, version_rank = excluded.version_rank`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	// 先依 (card_id, seq) 去重：後者覆蓋前者，順序依首次出現。
	byKey := make(map[[2]int]TeamSkill, len(rows))
	order := make([][2]int, 0, len(rows))
	for _, r := range rows {
		if r.CardID <= 0 || strings.TrimSpace(r.Description) == "" {
			continue
		}
		key := [2]int{r.CardID, r.Seq}
		if _, ok := byKey[key]; !ok {
			order = append(order, key)
		}
		byKey[key] = r
	}
	n := 0
	for _, key := range order {
		r := byKey[key]
		if _, err := stmt.Exec(r.CardID, r.CardName, r.Seq, r.Description, r.Activate, r.SkillTags, r.ActivateTags, r.Relative, r.Version, r.VersionRank); err != nil {
			return 0, err
		}
		n++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// TeamSkillsForCard 回傳一張卡的全部隊伍技（依 seq 排序）。
func (d *DB) TeamSkillsForCard(cardID int) ([]TeamSkill, error) {
	rows, err := d.sql.Query(`SELECT `+teamSkillCols+` FROM team_skills WHERE card_id = ? ORDER BY seq`, cardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTeamSkills(rows)
}

// TeamSkillCardNames 以卡號批次查卡名（用於解析關聯卡；查無回空字串）。
func (d *DB) TeamSkillCardNames(ids []int) (map[int]string, error) {
	out := make(map[int]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	rows, err := d.sql.Query(`SELECT card_id, card_name FROM team_skills WHERE card_id IN (`+strings.Join(ph, ",")+`) GROUP BY card_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// TeamSkillsForName 以卡名精確查隊伍技（現行版本優先，再依卡號、seq 排序）。
func (d *DB) TeamSkillsForName(name string) ([]TeamSkill, error) {
	rows, err := d.sql.Query(`SELECT `+teamSkillCols+` FROM team_skills WHERE card_name = ? ORDER BY version_rank DESC, card_id, seq`, strings.TrimSpace(name))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTeamSkills(rows)
}

// SearchTeamSkills 以關鍵字檢索隊伍技：比對描述、發動條件、卡名與效果／條件標籤（LIKE）。
// 標籤用官方／tos-tools 詞彙（如「無視拼圖盾」），常比內文原句更好搜。
func (d *DB) SearchTeamSkills(query string, limit int) ([]TeamSkill, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, fmt.Errorf("隊伍技查詢不可為空")
	}
	if limit <= 0 {
		limit = 10
	}
	like := "%" + likeContains(q) + "%"
	rows, err := d.sql.Query(`SELECT `+teamSkillCols+` FROM team_skills
		WHERE description LIKE ? ESCAPE '\' OR activate LIKE ? ESCAPE '\' OR card_name LIKE ? ESCAPE '\'
			OR skill_tags LIKE ? ESCAPE '\' OR activate_tags LIKE ? ESCAPE '\'
		ORDER BY version_rank DESC, card_id, seq LIMIT ?`, like, like, like, like, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTeamSkills(rows)
}

func scanTeamSkills(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]TeamSkill, error) {
	var out []TeamSkill
	for rows.Next() {
		var t TeamSkill
		if err := rows.Scan(&t.CardID, &t.CardName, &t.Seq, &t.Description, &t.Activate, &t.SkillTags, &t.ActivateTags, &t.Relative, &t.Version, &t.VersionRank); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
