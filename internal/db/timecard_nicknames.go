// 社群時光牌簡稱表（timecard_nicknames）的存取層，以及挖掘器所需的回文語料查詢。
package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// TimeCardNickname 是一筆從巴哈語料學到的社群時光牌簡稱（例：莎士比亞牌→#59）。
type TimeCardNickname struct {
	Nickname  string   `json:"nickname"`
	CardID    int      `json:"card_id"`
	Score     int      `json:"score"`
	Support   int      `json:"support"`           // 支持這個對應的證據次數（各訊號加總）
	Samples   []string `json:"samples,omitempty"` // 支持證據的原文片段（供稽核）
	UpdatedAt string   `json:"updated_at,omitempty"`
}

// ReplaceTimeCardNicknames 以給定清單全量替換簡稱表（幂等；重複的 nickname 保留最後一筆）。
func (d *DB) ReplaceTimeCardNicknames(rows []TimeCardNickname, updatedAt string) (int, error) {
	return d.ReplaceTimeCardNicknamesContext(context.Background(), rows, updatedAt)
}

// ReplaceTimeCardNicknamesContext 是 ReplaceTimeCardNicknames 的可取消版本：
// 清表、寫入與交易提交都隨 ctx 中止。
func (d *DB) ReplaceTimeCardNicknamesContext(ctx context.Context, rows []TimeCardNickname, updatedAt string) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	latest := make(map[string]TimeCardNickname, len(rows))
	order := make([]string, 0, len(rows))
	for _, r := range rows {
		nick := strings.TrimSpace(r.Nickname)
		if nick == "" || r.CardID <= 0 {
			continue
		}
		if _, ok := latest[nick]; !ok {
			order = append(order, nick)
		}
		r.Nickname = nick
		latest[nick] = r
	}
	if updatedAt == "" {
		updatedAt = nowStamp()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if _, err := tx.ExecContext(ctx, `DELETE FROM timecard_nicknames`); err != nil {
		return 0, fmt.Errorf("清空時光牌簡稱表: %w", err)
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO timecard_nicknames(nickname, card_id, score, support, samples, updated_at)
		VALUES(?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return 0, fmt.Errorf("準備寫入時光牌簡稱: %w", err)
	}
	defer stmt.Close()
	n := 0
	for _, nick := range order {
		r := latest[nick]
		if _, err := stmt.ExecContext(ctx, nick, r.CardID, r.Score, r.Support, JSONOr(r.Samples, "[]"), updatedAt); err != nil {
			return 0, fmt.Errorf("寫入時光牌簡稱 %q: %w", nick, err)
		}
		n++
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	committed = true
	return n, nil
}

// ListTimeCardNicknames 列出全部學到的簡稱（依卡牌編號、分數高者優先、簡稱排序）。
func (d *DB) ListTimeCardNicknames() ([]TimeCardNickname, error) {
	rows, err := d.sql.Query(`SELECT nickname, card_id, score, support, samples, updated_at
		FROM timecard_nicknames ORDER BY card_id, score DESC, nickname`)
	if err != nil {
		return nil, fmt.Errorf("列出時光牌簡稱: %w", err)
	}
	defer rows.Close()
	var out []TimeCardNickname
	for rows.Next() {
		var (
			r       TimeCardNickname
			samples string
		)
		if err := rows.Scan(&r.Nickname, &r.CardID, &r.Score, &r.Support, &samples, &r.UpdatedAt); err != nil {
			return nil, fmt.Errorf("掃描時光牌簡稱: %w", err)
		}
		if samples != "" {
			_ = json.Unmarshal([]byte(samples), &r.Samples)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LearnedTimeCardNicknames 回傳「卡牌編號 → 簡稱清單」對照（分數高者優先），
// 供 SearchTimeCardsWithNicknames 併入檢索；表為空或尚未學到時回傳空 map。
func (d *DB) LearnedTimeCardNicknames() (map[int][]string, error) {
	if d == nil || d.sql == nil {
		return nil, nil
	}
	rows, err := d.sql.Query(`SELECT card_id, nickname FROM timecard_nicknames
		ORDER BY card_id, score DESC, nickname`)
	if err != nil {
		return nil, fmt.Errorf("讀取學到的時光牌簡稱: %w", err)
	}
	defer rows.Close()
	out := make(map[int][]string)
	for rows.Next() {
		var (
			cardID int
			nick   string
		)
		if err := rows.Scan(&cardID, &nick); err != nil {
			return nil, fmt.Errorf("掃描學到的時光牌簡稱: %w", err)
		}
		if nick = strings.TrimSpace(nick); nick != "" {
			out[cardID] = append(out[cardID], nick)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ForumReplyBodies 回傳內文含指定關鍵字的回文內文（依 thread_id、floor 排序），
// 供社群時光牌簡稱挖掘器當語料。關鍵字由呼叫端以參數綁定（不是 SQL 字串拼接）。
// 語料範圍是全部 forum_replies（依 schema 收錄每串第一頁回文；以通關彙整串為主），
// 不另以討論串標題過濾。
func (d *DB) ForumReplyBodies(substr string) ([]string, error) {
	return d.ForumReplyBodiesContext(context.Background(), substr)
}

// ForumReplyBodiesContext 是 ForumReplyBodies 的可取消版本（查詢與逐列掃描隨 ctx 中止）。
func (d *DB) ForumReplyBodiesContext(ctx context.Context, substr string) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(substr) == "" {
		return nil, fmt.Errorf("ForumReplyBodies: 關鍵字不可為空")
	}
	rows, err := d.sql.QueryContext(ctx, `SELECT body FROM forum_replies WHERE body LIKE ? ESCAPE '\'
		ORDER BY thread_id, floor`, "%"+escapeLikeStr(substr)+"%")
	if err != nil {
		return nil, fmt.Errorf("讀取回文語料: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, fmt.Errorf("掃描回文語料: %w", err)
		}
		if body != "" {
			out = append(out, body)
		}
	}
	return out, rows.Err()
}
