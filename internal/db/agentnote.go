// Agent 筆記（agent_notes）：MCP 自學習用的知識庫。
// Agent 以 tos_remember 寫入遊戲知識、更正與使用者確認；查詢工具可召回，
// 卡片詳情也會自動附掛與該卡相關的筆記。status=confirmed 代表使用者確認
// （source 會自動補「使用者確認 YYYY-MM-DD」），否則為 unverified（AI 整理）。
//
// 資料模型：
//   - user_id = 0 為共享知識層（本機 stdio 模式寫入的筆記）；
//   - user_id > 0 為各使用者的私人筆記，recall／卡片附註只可見「共享層＋自己」；
//   - 本檔同時提供舊介面（以 user_id=0 操作）與 *For 明確身分介面。
package db

import (
	"database/sql"
	"errors"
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
	// ProposedAt 非空＝已投稿共用層、等待管理員審核（schema v21）。
	ProposedAt string `json:"proposed_at,omitempty"`
}

const agentNoteCols = `id, kind, key, text, source, status, ref, hits, created_at, updated_at, COALESCE(proposed_at, '')`

func scanAgentNotes(rows *sql.Rows) ([]AgentNote, error) {
	var out []AgentNote
	for rows.Next() {
		var n AgentNote
		if err := rows.Scan(&n.ID, &n.Kind, &n.Key, &n.Text, &n.Source, &n.Status, &n.Ref, &n.Hits, &n.CreatedAt, &n.UpdatedAt, &n.ProposedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func normalizeAgentNote(n AgentNote) (AgentNote, error) {
	n.Kind = strings.TrimSpace(n.Kind)
	n.Key = strings.TrimSpace(n.Key)
	n.Text = strings.TrimSpace(n.Text)
	n.Source = strings.TrimSpace(n.Source)
	n.Ref = strings.TrimSpace(n.Ref)
	if n.Kind == "" {
		n.Kind = "其他"
	}
	if n.Text == "" {
		return n, fmt.Errorf("筆記內容（text）不可為空")
	}
	if n.Status != "confirmed" {
		n.Status = "unverified"
	}
	if n.Status == "confirmed" && n.Source == "" {
		n.Source = "使用者確認 " + time.Now().Format("2006-01-02")
	}
	return n, nil
}

// SaveAgentNote 新增或更新共享層（user_id=0）筆記；供本機 stdio 模式與舊呼叫端使用。
func (d *DB) SaveAgentNote(n AgentNote) (int, error) {
	return d.SaveAgentNoteFor(0, n)
}

// SaveAgentNoteFor 以指定使用者身分新增或更新筆記（userID=0 即共享層）。
//   - ID > 0：更新該則筆記（內容、狀態、來源、參照），僅限本人擁有的筆記。
//   - ID = 0：在同一 user_id 內以 (kind, key, text) 去重；已存在則更新來源／狀態／參照。
func (d *DB) SaveAgentNoteFor(userID int64, n AgentNote) (int, error) {
	var err error
	if n, err = normalizeAgentNote(n); err != nil {
		return 0, err
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	if n.ID > 0 {
		res, err := d.sql.Exec(`UPDATE agent_notes SET kind = ?, key = ?, text = ?, source = ?, status = ?, ref = ?, updated_at = ?
			WHERE id = ? AND user_id = ?`,
			n.Kind, n.Key, n.Text, n.Source, n.Status, n.Ref, now, n.ID, userID)
		if err != nil {
			return 0, err
		}
		if rows, _ := res.RowsAffected(); rows == 0 {
			return 0, fmt.Errorf("找不到筆記 #%d", n.ID)
		}
		return n.ID, nil
	}
	// agent_notes 沒有 (user_id, kind, key, text) 唯一索引，SELECT + INSERT 必須包在同一
	// 交易（d.Tx）內：MaxOpenConns(1) 下交易期間獨佔連線，並行重複儲存才不會各自查無
	// 而插入重複列（違反 (kind, key, text) 去重契約）。
	var id int
	err = d.Tx(func(tx *sql.Tx) error {
		qerr := tx.QueryRow(`SELECT id FROM agent_notes WHERE user_id = ? AND kind = ? AND key = ? AND text = ?`,
			userID, n.Kind, n.Key, n.Text).Scan(&id)
		if qerr == nil {
			_, err := tx.Exec(`UPDATE agent_notes SET source = ?, status = ?, ref = ?, updated_at = ? WHERE id = ?`,
				n.Source, n.Status, n.Ref, now, id)
			return err
		}
		if qerr != sql.ErrNoRows {
			return qerr
		}
		res, err := tx.Exec(`INSERT INTO agent_notes (user_id, kind, key, text, source, status, ref, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, userID, n.Kind, n.Key, n.Text, n.Source, n.Status, n.Ref, now, now)
		if err != nil {
			return err
		}
		lastID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		id = int(lastID)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// SearchAgentNotes 檢索共享層筆記（本機模式）。詳見 SearchAgentNotesFor。
func (d *DB) SearchAgentNotes(query, kind string, limit int) ([]AgentNote, error) {
	return d.SearchAgentNotesFor(0, query, kind, limit)
}

// SearchAgentNotesFor 以指定使用者身分檢索筆記：可見「共享層（user_id=0）＋自己」。
// query 比對內容／key／來源／參照（LIKE），kind 可篩選。
// 排序：confirmed 優先，再依 hits、更新時間（新→舊）。
func (d *DB) SearchAgentNotesFor(userID int64, query, kind string, limit int) ([]AgentNote, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	where := []string{"user_id IN (0, ?)"}
	args := []any{userID}
	if k := strings.TrimSpace(kind); k != "" {
		where = append(where, "kind = ?")
		args = append(args, k)
	}
	if q := strings.TrimSpace(query); q != "" {
		like := "%" + likeContains(q) + "%"
		where = append(where, `(text LIKE ? ESCAPE '\' OR key LIKE ? ESCAPE '\' OR source LIKE ? ESCAPE '\' OR ref LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like)
	}
	sqlStr := `SELECT ` + agentNoteCols + ` FROM agent_notes WHERE ` + strings.Join(where, " AND ")
	sqlStr += ` ORDER BY CASE status WHEN 'confirmed' THEN 0 ELSE 1 END, hits DESC, updated_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAgentNotes(rows)
}

// noteWhere 組出私人筆記查詢的 WHERE（user_id 固定，query/kind 選填）。
func noteWhere(userID int64, query, kind string) (string, []any) {
	where := []string{"user_id = ?"}
	args := []any{userID}
	if k := strings.TrimSpace(kind); k != "" {
		where = append(where, "kind = ?")
		args = append(args, k)
	}
	if q := strings.TrimSpace(query); q != "" {
		like := "%" + likeContains(q) + "%"
		where = append(where, `(text LIKE ? ESCAPE '\' OR key LIKE ? ESCAPE '\' OR source LIKE ? ESCAPE '\' OR ref LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like)
	}
	return strings.Join(where, " AND "), args
}

// ListAgentNotesFor 列出使用者「自己的」私人筆記（不含共享層），供帳號中心管理；
// query／kind 篩選語義同 SearchAgentNotesFor，排序以最近更新為主，支援分頁。
func (d *DB) ListAgentNotesFor(userID int64, query, kind string, limit, offset int) ([]AgentNote, error) {
	if userID <= 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	where, args := noteWhere(userID, query, kind)
	q := `SELECT ` + agentNoteCols + ` FROM agent_notes WHERE ` + where +
		` ORDER BY updated_at DESC, id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAgentNotes(rows)
}

// CountAgentNotesFor 計算私人筆記符合篩選條件的總數（分頁用）。
func (d *DB) CountAgentNotesFor(userID int64, query, kind string) (int, error) {
	if userID <= 0 {
		return 0, nil
	}
	where, args := noteWhere(userID, query, kind)
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM agent_notes WHERE `+where, args...).Scan(&n)
	return n, err
}

// ListPromotedNotesFor 列出由指定管理員發布到共享層的筆記（可還原）。
func (d *DB) ListPromotedNotesFor(adminID int64, limit int) ([]AgentNote, error) {
	if adminID <= 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := d.sql.Query(`SELECT `+agentNoteCols+` FROM agent_notes
		WHERE user_id = 0 AND origin_user_id = ? ORDER BY promoted_at DESC, id DESC LIMIT ?`, adminID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAgentNotes(rows)
}

// DeleteAgentNoteFor 刪除使用者的私人筆記；共享層（user_id=0）不可由使用者刪除。
// 回傳是否真的刪到一列。
func (d *DB) DeleteAgentNoteFor(userID int64, id int) (bool, error) {
	if userID <= 0 || id <= 0 {
		return false, nil
	}
	res, err := d.sql.Exec(`DELETE FROM agent_notes WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// NoteKindCount 是私人筆記的分類統計。
type NoteKindCount struct {
	Kind  string `json:"kind"`
	Count int64  `json:"count"`
}

// NoteKindCountsFor 統計使用者私人筆記的分類（多→少）。
func (d *DB) NoteKindCountsFor(userID int64) ([]NoteKindCount, error) {
	if userID <= 0 {
		return nil, nil
	}
	rows, err := d.sql.Query(`SELECT kind, COUNT(*) FROM agent_notes WHERE user_id = ?
		GROUP BY kind ORDER BY 2 DESC, 1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NoteKindCount
	for rows.Next() {
		var k NoteKindCount
		if err := rows.Scan(&k.Kind, &k.Count); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// AgentNotesForCard 取與某張卡相關的共享層筆記（本機模式）。詳見 AgentNotesForCardFor。
func (d *DB) AgentNotesForCard(cardID int, name string, limit int) ([]AgentNote, error) {
	return d.AgentNotesForCardFor(0, cardID, name, limit)
}

// AgentNotesForCardFor 取與某張卡相關的筆記（共享層＋自己）：key 為卡號／卡名，或 ref 含該卡號。
func (d *DB) AgentNotesForCardFor(userID int64, cardID int, name string, limit int) ([]AgentNote, error) {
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
	sqlStr := `SELECT ` + agentNoteCols + ` FROM agent_notes WHERE user_id IN (0, ?) AND (` + strings.Join(conds, " OR ") + `)
		ORDER BY CASE status WHEN 'confirmed' THEN 0 ELSE 1 END, hits DESC, updated_at DESC LIMIT ?`
	args = append(args, limit)
	// user_id 條件參數需放在最前面（SQL 中 user_id IN (0, ?) 在 AND 之前）。
	args = append([]any{userID}, args...)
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

// PromoteNote 將管理員自己的私人筆記搬到共享層（user_id=0），
// 記錄原擁有者 origin_user_id 與 promoted_at，供 demote 還原。
func (d *DB) PromoteNote(adminID int64, noteID int) error {
	now := time.Now().Format("2006-01-02 15:04:05")
	res, err := d.sql.Exec(`UPDATE agent_notes
		SET origin_user_id = user_id, user_id = 0, promoted_at = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`, now, now, noteID, adminID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return fmt.Errorf("找不到可 promote 的筆記 #%d（僅能 promote 自己的私人筆記）", noteID)
	}
	return nil
}

// DemoteNote 將共享層一則由私人 promote 上來的筆記還原給原擁有者。
// 原生共享筆記（origin_user_id IS NULL）不可 demote。
func (d *DB) DemoteNote(noteID int) error {
	now := time.Now().Format("2006-01-02 15:04:05")
	res, err := d.sql.Exec(`UPDATE agent_notes
		SET user_id = origin_user_id, origin_user_id = NULL, promoted_at = '', updated_at = ?
		WHERE id = ? AND user_id = 0 AND origin_user_id IS NOT NULL`, now, noteID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return fmt.Errorf("找不到可 demote 的筆記 #%d（僅能 demote 由私人 promote 的筆記）", noteID)
	}
	return nil
}

// NoteUsageFor 回傳某使用者私人筆記的數量與總位元組（配額檢查用）。
func (d *DB) NoteUsageFor(userID int64) (count, bytes int64, err error) {
	err = d.sql.QueryRow(`SELECT COUNT(*), COALESCE(SUM(LENGTH(CAST(text AS BLOB))), 0) FROM agent_notes WHERE user_id = ?`, userID).
		Scan(&count, &bytes)
	return count, bytes, err
}

// NotesForExport 取某使用者擁有的全部私人筆記（資料匯出用，不含共享層）。
func (d *DB) NotesForExport(userID int64) ([]AgentNote, error) {
	rows, err := d.sql.Query(`SELECT `+agentNoteCols+` FROM agent_notes WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAgentNotes(rows)
}

// ───────────────────────── 共用知識層投稿（v21） ─────────────────────────
//
// 流程：使用者把私人筆記投稿（proposed_at 非空）→ 管理員審核 →
// 採納（AdoptProposal，沿用 promote 機制進共享層）或退回（RejectProposal，清標記）。
// 採納後 origin_user_id 記錄原擁有者、promoted_at 記錄時間，可經 DemoteNote 還原。

// NoteProposal 是一則待審核的共用層投稿。
type NoteProposal struct {
	ID         int    `json:"id"`
	UserID     int64  `json:"user_id"`
	Username   string `json:"username"`
	Kind       string `json:"kind"`
	Key        string `json:"key,omitempty"`
	Text       string `json:"text"`
	Source     string `json:"source,omitempty"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at,omitempty"`
	ProposedAt string `json:"proposed_at,omitempty"`
}

// AdoptedNote 是一則已採納進共享層（來自投稿或管理員 promote）的筆記，供審核頁還原。
type AdoptedNote struct {
	ID         int    `json:"id"`
	OwnerID    int64  `json:"owner_id"`
	Username   string `json:"username"`
	Kind       string `json:"kind"`
	Key        string `json:"key,omitempty"`
	Text       string `json:"text"`
	PromotedAt string `json:"promoted_at,omitempty"`
}

// ProposeNote 讓使用者把自己的私人筆記投稿到共用層審核佇列（重複投稿只更新時間）。
func (d *DB) ProposeNote(userID int64, noteID int) error {
	if userID <= 0 || noteID <= 0 {
		return fmt.Errorf("找不到可投稿的筆記 #%d（僅能投稿自己的私人筆記）", noteID)
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	res, err := d.sql.Exec(`UPDATE agent_notes SET proposed_at = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`, now, now, noteID, userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return fmt.Errorf("找不到可投稿的筆記 #%d（僅能投稿自己的私人筆記）", noteID)
	}
	return nil
}

// WithdrawProposal 撤回自己尚未被審核的投稿；筆記維持私人。
func (d *DB) WithdrawProposal(userID int64, noteID int) error {
	if userID <= 0 || noteID <= 0 {
		return fmt.Errorf("找不到已投稿的筆記 #%d", noteID)
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	res, err := d.sql.Exec(`UPDATE agent_notes SET proposed_at = '', proposal_notified_at = '', updated_at = ?
		WHERE id = ? AND user_id = ? AND proposed_at <> ''`, now, noteID, userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return fmt.Errorf("找不到已投稿的筆記 #%d", noteID)
	}
	return nil
}

// ListNoteProposals 列出待審核的投稿（先投稿者在前）。
func (d *DB) ListNoteProposals(limit int) ([]NoteProposal, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := d.sql.Query(`SELECT id, user_id, '', kind, key, text,
			source, status, created_at, proposed_at
		FROM agent_notes
		WHERE user_id > 0 AND proposed_at <> ''
		ORDER BY proposed_at, id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NoteProposal
	for rows.Next() {
		var p NoteProposal
		if err := rows.Scan(&p.ID, &p.UserID, &p.Username, &p.Kind, &p.Key, &p.Text,
			&p.Source, &p.Status, &p.CreatedAt, &p.ProposedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ProposalsPending 回傳待審核投稿的數量（admin 導覽徽章用）。
func (d *DB) ProposalsPending() (int64, error) {
	var n int64
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM agent_notes WHERE user_id > 0 AND proposed_at <> ''`).Scan(&n)
	return n, err
}

// AdoptProposal 由管理員採納一則投稿：搬進共享層（user_id=0），記錄 origin_user_id
// 與 promoted_at，並清除 proposed_at。回傳原擁有者 ID（稽核用）。
func (d *DB) AdoptProposal(noteID int) (int64, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var owner int64
	err = tx.QueryRow(`SELECT user_id FROM agent_notes
		WHERE id = ? AND user_id > 0 AND proposed_at <> ''`, noteID).Scan(&owner)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("找不到待審核的投稿 #%d", noteID)
		}
		return 0, err
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	if _, err := tx.Exec(`UPDATE agent_notes
		SET origin_user_id = user_id, user_id = 0, promoted_at = ?, proposed_at = '', proposal_notified_at = '', updated_at = ?
		WHERE id = ?`, now, now, noteID); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return owner, nil
}

// RejectProposal 退回一則投稿：清除 proposed_at，筆記維持私人。
func (d *DB) RejectProposal(noteID int) error {
	_, err := d.RejectProposalWithOwner(noteID)
	return err
}

// RejectProposalWithOwner 同 RejectProposal，並回傳原投稿者 ID（通知用）。
func (d *DB) RejectProposalWithOwner(noteID int) (int64, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var owner int64
	if err := tx.QueryRow(`SELECT user_id FROM agent_notes
		WHERE id = ? AND user_id > 0 AND proposed_at <> ''`, noteID).Scan(&owner); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("找不到待審核的投稿 #%d", noteID)
		}
		return 0, err
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	if _, err := tx.Exec(`UPDATE agent_notes SET proposed_at = '', proposal_notified_at = '', updated_at = ?
		WHERE id = ?`, now, noteID); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return owner, nil
}

// ListAdoptedNotes 列出已進共享層、來自使用者（origin_user_id 非空）的筆記，
// 供後台檢視與還原。
func (d *DB) ListAdoptedNotes(limit int) ([]AdoptedNote, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := d.sql.Query(`SELECT id, COALESCE(origin_user_id, 0), '',
			kind, key, text, promoted_at
		FROM agent_notes
		WHERE user_id = 0 AND origin_user_id IS NOT NULL
		ORDER BY promoted_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AdoptedNote
	for rows.Next() {
		var a AdoptedNote
		if err := rows.Scan(&a.ID, &a.OwnerID, &a.Username, &a.Kind, &a.Key, &a.Text, &a.PromotedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListSystemSharedNotes 列出非使用者投稿／發布的系統與直寫共用筆記（user_id=0 且
// origin_user_id IS NULL，例如 seed-notes 預置或管理員 shared=true 寫入），
// 供後台檢視與清理。
func (d *DB) ListSystemSharedNotes(limit int) ([]AgentNote, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	rows, err := d.sql.Query(`SELECT `+agentNoteCols+` FROM agent_notes
		WHERE user_id = 0 AND origin_user_id IS NULL
		ORDER BY CASE status WHEN 'confirmed' THEN 0 ELSE 1 END, hits DESC, id ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAgentNotes(rows)
}

// DeleteSystemSharedNote 刪除一則系統或管理員直寫的共用筆記（user_id=0 且 origin_user_id IS NULL）。
// 來自使用者的共用筆記應走 DemoteNote 還原，此函式不會誤刪。
func (d *DB) DeleteSystemSharedNote(id int) error {
	if id <= 0 {
		return fmt.Errorf("找不到系統共用筆記 #%d", id)
	}
	res, err := d.sql.Exec(`DELETE FROM agent_notes WHERE id = ? AND user_id = 0 AND origin_user_id IS NULL`, id)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return fmt.Errorf("找不到系統共用筆記 #%d", id)
	}
	return nil
}
