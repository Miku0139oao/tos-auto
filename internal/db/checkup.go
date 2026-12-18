// 神魔健檢中心（checkup.tosgame.com）的玩家資料存取層。
// 只保存玩家願意的背包快照；token 不落庫（見 internal/checkup 的 session）。
package db

import (
	"database/sql"
	"fmt"
	"strings"
)

// CheckupPlayer 是一位玩家的健檢資料摘要。
type CheckupPlayer struct {
	UID              int64  `json:"uid"`
	Nickname         string `json:"nickname"`
	CardsUpdatedAt   string `json:"cards_updated_at,omitempty"`
	ProfileUpdatedAt string `json:"profile_updated_at,omitempty"`
	FetchedAt        string `json:"fetched_at,omitempty"`
}

// CheckupCard 是背包中的一張卡（已補上本機卡片資料庫的名稱與上限）。
type CheckupCard struct {
	CardID       int64  `json:"card_id"`
	Name         string `json:"name,omitempty"`
	Attr         string `json:"attr,omitempty"`
	Race         string `json:"race,omitempty"`
	Star         int    `json:"star,omitempty"`
	MaxLevel     int    `json:"max_level,omitempty"`
	Level        int    `json:"level"`
	SkillLevel   int    `json:"skill_level,omitempty"`
	EnhanceLevel int    `json:"enhance_level,omitempty"`
	LevelMax     bool   `json:"level_max,omitempty"`
	Raw          string `json:"-"`
}

// CheckupCardCopy 是背包中的一份卡片副本（同卡多份各自一列）。
type CheckupCardCopy struct {
	Index        int64 `json:"index"`
	CardID       int64 `json:"card_id"`
	Level        int   `json:"level"`
	SkillLevel   int   `json:"skill_level,omitempty"`
	EnhanceLevel int   `json:"enhance_level,omitempty"`
	AcquiredAt   int64 `json:"acquired_at,omitempty"`
}

// CheckupProfile 是一位玩家的完整快照。
type CheckupProfile struct {
	Player CheckupPlayer `json:"player"`
	Cards  []CheckupCard `json:"cards"`
	// Copies 是背包副本總張數（checkup_card_copies）；Cards 則是去重後的種類數。
	Copies int `json:"copies"`
}

// CardBrief 是卡片的最小顯示資訊。
type CardBrief struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Attr     string `json:"attr"`
	Race     string `json:"race"`
	Star     int    `json:"star"`
	MaxLevel int    `json:"max_level"`
}

// CardsByIDs 批次取得卡片基本資料（查無資料的編號不會出現在結果中）。
func (d *DB) CardsByIDs(ids []int64) (map[int64]CardBrief, error) {
	out := map[int64]CardBrief{}
	if len(ids) == 0 {
		return out, nil
	}
	seen := make(map[int64]bool, len(ids))
	uniq := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		uniq = append(uniq, id)
	}
	const chunk = 400
	for start := 0; start < len(uniq); start += chunk {
		end := start + chunk
		if end > len(uniq) {
			end = len(uniq)
		}
		part := uniq[start:end]
		q := `SELECT id, name, attr, race, star, max_level FROM cards WHERE id IN (?` +
			strings.Repeat(",?", len(part)-1) + `)`
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		rows, err := d.sql.Query(q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var c CardBrief
			if err := rows.Scan(&c.ID, &c.Name, &c.Attr, &c.Race, &c.Star, &c.MaxLevel); err != nil {
				rows.Close()
				return nil, err
			}
			out[c.ID] = c
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// SaveCheckupProfile 以交易覆寫一位玩家的背包快照，並補上本機卡片資料。
// cards 會依 card_id 去重（保留育成最高的一份）；copies 則是逐份副本，供張數統計。
func (d *DB) SaveCheckupProfile(p *CheckupPlayer, cards []CheckupCard, copies []CheckupCardCopy, raw string) error {
	if p == nil || p.UID <= 0 {
		return fmt.Errorf("缺少玩家 UID")
	}
	// 同一張卡可能有多個副本；只留育成程度最高的一份（等級→技能→昇華）。
	cards = DedupeCheckupCards(cards)
	ids := make([]int64, len(cards))
	for i, c := range cards {
		ids[i] = c.CardID
	}
	infos, err := d.CardsByIDs(ids)
	if err != nil {
		return fmt.Errorf("讀取卡片資料: %w", err)
	}
	for i := range cards {
		c := &cards[i]
		if info, ok := infos[c.CardID]; ok {
			c.Name, c.Attr, c.Race, c.Star, c.MaxLevel = info.Name, info.Attr, info.Race, info.Star, info.MaxLevel
		}
		c.LevelMax = c.MaxLevel > 0 && c.Level >= c.MaxLevel
	}
	return d.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM checkup_cards WHERE uid=?`, p.UID); err != nil {
			return fmt.Errorf("清除舊背包 %d: %w", p.UID, err)
		}
		stmt, err := tx.Prepare(`INSERT OR REPLACE INTO checkup_cards
			(uid, card_id, level, skill_level, enhance_level, level_max, star, attr, race, raw)
			VALUES (?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, c := range cards {
			if c.CardID <= 0 {
				continue
			}
			if _, err := stmt.Exec(p.UID, c.CardID, c.Level, c.SkillLevel, c.EnhanceLevel,
				boolInt(c.LevelMax), c.Star, c.Attr, c.Race, c.Raw); err != nil {
				return fmt.Errorf("寫入背包卡片 %d: %w", c.CardID, err)
			}
		}
		_, err = tx.Exec(`INSERT INTO checkup_players
			(uid, nickname, cards_updated_at, profile_updated_at, raw, fetched_at)
			VALUES (?,?,?,?,?,?)
			ON CONFLICT(uid) DO UPDATE SET
				nickname=excluded.nickname, cards_updated_at=excluded.cards_updated_at,
				profile_updated_at=excluded.profile_updated_at, raw=excluded.raw,
				fetched_at=excluded.fetched_at`,
			p.UID, p.Nickname, p.CardsUpdatedAt, p.ProfileUpdatedAt, raw, p.FetchedAt)
		if err != nil {
			return fmt.Errorf("寫入玩家 %d: %w", p.UID, err)
		}
		if _, err := tx.Exec(`DELETE FROM checkup_card_copies WHERE uid=?`, p.UID); err != nil {
			return fmt.Errorf("清除舊副本 %d: %w", p.UID, err)
		}
		cstmt, err := tx.Prepare(`INSERT OR REPLACE INTO checkup_card_copies
			(uid, idx, card_id, level, skill_level, enhance_level, acquired_at)
			VALUES (?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer cstmt.Close()
		seenIdx := make(map[int64]bool, len(copies))
		for i, c := range copies {
			if c.CardID <= 0 {
				continue
			}
			idx := c.Index
			if idx <= 0 {
				idx = int64(i + 1) // 舊資料沒有 index 時以序號補上
			}
			if seenIdx[idx] {
				continue
			}
			seenIdx[idx] = true
			if _, err := cstmt.Exec(p.UID, idx, c.CardID, c.Level, c.SkillLevel, c.EnhanceLevel, c.AcquiredAt); err != nil {
				return fmt.Errorf("寫入背包副本 %d: %w", c.CardID, err)
			}
		}
		return nil
	})
}

// CheckupProfile 讀取一位玩家的背包快照。
func (d *DB) CheckupProfile(uid int64) (*CheckupProfile, error) {
	var p CheckupPlayer
	err := d.sql.QueryRow(`SELECT uid, nickname, cards_updated_at, profile_updated_at, fetched_at
		FROM checkup_players WHERE uid=?`, uid).
		Scan(&p.UID, &p.Nickname, &p.CardsUpdatedAt, &p.ProfileUpdatedAt, &p.FetchedAt)
	if err != nil {
		return nil, err
	}
	rows, err := d.sql.Query(`SELECT c.card_id, COALESCE(k.name,''), COALESCE(k.attr,''),
		COALESCE(k.race,''), COALESCE(k.star,0), COALESCE(k.max_level,0),
		c.level, c.skill_level, c.enhance_level, c.level_max, c.raw
		FROM checkup_cards c LEFT JOIN cards k ON k.id=c.card_id
		WHERE c.uid=? ORDER BY c.card_id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prof := &CheckupProfile{Player: p}
	for rows.Next() {
		var c CheckupCard
		var levelMax int
		if err := rows.Scan(&c.CardID, &c.Name, &c.Attr, &c.Race, &c.Star, &c.MaxLevel,
			&c.Level, &c.SkillLevel, &c.EnhanceLevel, &levelMax, &c.Raw); err != nil {
			return nil, err
		}
		if c.MaxLevel > 0 {
			// 卡片資料庫可能已更新 max_level，以最新值重算。
			c.LevelMax = c.Level >= c.MaxLevel
		} else {
			c.LevelMax = levelMax != 0
		}
		prof.Cards = append(prof.Cards, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 副本表可能尚未建立（舊版 DB 或未重新匯入），忽略查詢錯誤。
	_ = d.sql.QueryRow(`SELECT COUNT(*) FROM checkup_card_copies WHERE uid=?`, uid).Scan(&prof.Copies)
	return prof, nil
}

// CheckupPlayers 列出已匯入的玩家（依 UID）。
func (d *DB) CheckupPlayers() ([]CheckupPlayer, error) {
	rows, err := d.sql.Query(`SELECT uid, nickname, cards_updated_at, profile_updated_at, fetched_at
		FROM checkup_players ORDER BY uid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CheckupPlayer
	for rows.Next() {
		var p CheckupPlayer
		if err := rows.Scan(&p.UID, &p.Nickname, &p.CardsUpdatedAt, &p.ProfileUpdatedAt, &p.FetchedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// DedupeCheckupCards 依 card_id 去重，保留育成程度最高的一份
// （等級→技能等級→昇華等級），輸出順序維持首次出現的順序。
func DedupeCheckupCards(cards []CheckupCard) []CheckupCard {
	best := make(map[int64]int, len(cards)) // card_id → cards 索引
	out := make([]CheckupCard, 0, len(cards))
	for _, c := range cards {
		if c.CardID <= 0 {
			continue
		}
		if i, ok := best[c.CardID]; ok {
			if strongerCheckupCard(c, out[i]) {
				out[i] = c
			}
			continue
		}
		best[c.CardID] = len(out)
		out = append(out, c)
	}
	return out
}

// strongerCheckupCard 回報 a 是否比 b 更強（等級→技能→昇華）。
func strongerCheckupCard(a, b CheckupCard) bool {
	if a.Level != b.Level {
		return a.Level > b.Level
	}
	if a.SkillLevel != b.SkillLevel {
		return a.SkillLevel > b.SkillLevel
	}
	return a.EnhanceLevel > b.EnhanceLevel
}
