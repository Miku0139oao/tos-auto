// Agent 筆記（agent_notes）：MCP 自學習用的知識庫。
// Agent 以 tos_remember 寫入遊戲知識、更正與使用者確認；查詢工具可召回，
// 卡片詳情也會自動附掛與該卡相關的筆記。status=confirmed 代表使用者確認
// （source 會自動補「使用者確認 YYYY-MM-DD」），否則為 unverified（AI 整理）。
package db

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// AgentNote 是一則 Agent 筆記。
type AgentNote struct {
	ID        int    `json:"id"`
	Kind      string `json:"kind"`
	Key       string `json:"key,omitempty"`
	Text      string `json:"text"`
	Source    string `json:"source,omitempty"`
	Status    string `json:"status"` // confirmed / unverified
	Ref       string `json:"ref,omitempty"`
	Hits      int    `json:"hits,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

const agentNoteCols = `id, kind, key, text, source, status, ref, hits, created_at, updated_at`

func scanAgentNotes(rows *sql.Rows) ([]AgentNote, error) {
	var out []AgentNote
	for rows.Next() {
		var n AgentNote
		if err := rows.Scan(&n.ID, &n.Kind, &n.Key, &n.Text, &n.Source, &n.Status, &n.Ref, &n.Hits, &n.CreatedAt, &n.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// SaveAgentNote 新增或更新筆記。
//   - ID > 0：更新該則筆記（內容、狀態、來源、參照）。
//   - ID = 0：以 (kind, key, text) 去重；已存在則更新來源／狀態／參照。
func (d *DB) SaveAgentNote(n AgentNote) (int, error) {
	n.Kind = strings.TrimSpace(n.Kind)
	n.Key = strings.TrimSpace(n.Key)
	n.Text = strings.TrimSpace(n.Text)
	n.Source = strings.TrimSpace(n.Source)
	n.Ref = strings.TrimSpace(n.Ref)
	if n.Kind == "" {
		n.Kind = "其他"
	}
	if n.Text == "" {
		return 0, fmt.Errorf("筆記內容（text）不可為空")
	}
	if n.Status != "confirmed" {
		n.Status = "unverified"
	}
	if n.Status == "confirmed" && n.Source == "" {
		n.Source = "使用者確認 " + time.Now().Format("2006-01-02")
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	if n.ID > 0 {
		res, err := d.sql.Exec(`UPDATE agent_notes SET kind = ?, key = ?, text = ?, source = ?, status = ?, ref = ?, updated_at = ? WHERE id = ?`,
			n.Kind, n.Key, n.Text, n.Source, n.Status, n.Ref, now, n.ID)
		if err != nil {
			return 0, err
		}
		if rows, _ := res.RowsAffected(); rows == 0 {
			return 0, fmt.Errorf("找不到筆記 #%d", n.ID)
		}
		return n.ID, nil
	}
	var id int
	err := d.sql.QueryRow(`SELECT id FROM agent_notes WHERE kind = ? AND key = ? AND text = ?`,
		n.Kind, n.Key, n.Text).Scan(&id)
	if err == nil {
		if _, err := d.sql.Exec(`UPDATE agent_notes SET source = ?, status = ?, ref = ?, updated_at = ? WHERE id = ?`,
			n.Source, n.Status, n.Ref, now, id); err != nil {
			return 0, err
		}
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	res, err := d.sql.Exec(`INSERT INTO agent_notes (kind, key, text, source, status, ref, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, n.Kind, n.Key, n.Text, n.Source, n.Status, n.Ref, now, now)
	if err != nil {
		return 0, err
	}
	lastID, err := res.LastInsertId()
	return int(lastID), err
}

// SearchAgentNotes 檢索筆記：query 比對內容／key／來源／參照（LIKE），kind 可篩選。
// 排序：confirmed 優先，再依 hits、更新時間（新→舊）。
func (d *DB) SearchAgentNotes(query, kind string, limit int) ([]AgentNote, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	var where []string
	var args []any
	if k := strings.TrimSpace(kind); k != "" {
		where = append(where, "kind = ?")
		args = append(args, k)
	}
	if q := strings.TrimSpace(query); q != "" {
		like := "%" + likeContains(q) + "%"
		where = append(where, `(text LIKE ? ESCAPE '\' OR key LIKE ? ESCAPE '\' OR source LIKE ? ESCAPE '\' OR ref LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like)
	}
	sqlStr := `SELECT ` + agentNoteCols + ` FROM agent_notes`
	if len(where) > 0 {
		sqlStr += " WHERE " + strings.Join(where, " AND ")
	}
	sqlStr += ` ORDER BY CASE status WHEN 'confirmed' THEN 0 ELSE 1 END, hits DESC, updated_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAgentNotes(rows)
}

// AgentNotesForCard 取與某張卡相關的筆記：key 為卡號／卡名，或 ref 含該卡號。
func (d *DB) AgentNotesForCard(cardID int, name string, limit int) ([]AgentNote, error) {
	if limit <= 0 {
		limit = 5
	}
	idStr := strconv.Itoa(cardID)
	var conds []string
	var args []any
	if nm := strings.TrimSpace(name); nm != "" {
		conds = append(conds, "key IN (?, ?)")
		args = append(args, idStr, nm)
	} else {
		conds = append(conds, "key = ?")
		args = append(args, idStr)
	}
	conds = append(conds, "(ref = ? OR ref LIKE ? OR ref LIKE ? OR ref LIKE ?)")
	args = append(args, idStr, idStr+",%", "%,"+idStr, "%,"+idStr+",%")
	sqlStr := `SELECT ` + agentNoteCols + ` FROM agent_notes WHERE ` + strings.Join(conds, " OR ") + `
		ORDER BY CASE status WHEN 'confirmed' THEN 0 ELSE 1 END, hits DESC, updated_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAgentNotes(rows)
}

// IncrementAgentNoteHits 累計筆記被召回／引用的次數。
func (d *DB) IncrementAgentNoteHits(ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	_, err := d.sql.Exec(`UPDATE agent_notes SET hits = hits + 1 WHERE id IN (`+strings.Join(ph, ",")+`)`, args...)
	return err
}
