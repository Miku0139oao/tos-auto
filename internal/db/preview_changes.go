package db

import (
	"database/sql"
	"fmt"
	"strings"
)

// 本檔是波次預覽（關卡調整偵測）的存取層：
//   - floor_preview_state：每關上次入庫 payload 的正規化 SHA-256 與變更次數；
//   - floor_preview_changes：偵測到的每一次關卡調整（逐欄位差異＋一句話摘要）。
//
// 官方偶爾會在版本號不變時調整關卡（例如兩波敵技對調）；波次線每輪重抓後以
// SHA-256 比對，原理與寫入流程見 internal/official/preview.go。

// FloorPreviewState 是單一樓層波次預覽的比對狀態（floor_preview_state 一列）。
type FloorPreviewState struct {
	FloorID     int
	SHA256      string
	ChangedAt   string // 最近一次偵測到變更（UTC RFC3339；沒變過為空）
	CheckedAt   string // 最近一次比對時間
	ChangeCount int    // 累計偵測到的調整次數
}

// FloorPreviewChange 是偵測到的一次關卡調整（floor_preview_changes 一列）。
type FloorPreviewChange struct {
	ID         int64
	FloorID    int
	StageTitle string // 偵測當下由 missionEvent 解析的關卡名（無對應時為空）
	DetectedAt string // UTC RFC3339
	OldSHA     string
	NewSHA     string
	Headline   string // 一句話摘要（人可讀）
	DiffJSON   string // PreviewDiff 的 JSON（逐欄位差異）
	OldData    string // 變更前的 payload 原文（稽核與回溯用）
	NewData    string // 變更後的 payload 原文
}

// FloorPreviewStates 讀取全部樓層的比對狀態。
func (d *DB) FloorPreviewStates() (map[int]FloorPreviewState, error) {
	rows, err := d.sql.Query(`SELECT floor_id, sha256, changed_at, checked_at, change_count FROM floor_preview_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]FloorPreviewState{}
	for rows.Next() {
		var st FloorPreviewState
		if err := rows.Scan(&st.FloorID, &st.SHA256, &st.ChangedAt, &st.CheckedAt, &st.ChangeCount); err != nil {
			return nil, err
		}
		out[st.FloorID] = st
	}
	return out, rows.Err()
}

// FloorPreviewRows 讀取指定樓層目前的波次預覽原文（比對舊內容用）。
// 分塊查詢避免超過 SQLite 參數上限；查無資料的樓層不會出現在回傳 map。
func (d *DB) FloorPreviewRows(ids []int) (map[int]string, error) {
	out := make(map[int]string, len(ids))
	const chunk = 500
	for start := 0; start < len(ids); start += chunk {
		end := start + chunk
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		ph := make([]string, len(part))
		args := make([]any, 0, len(part)+1)
		args = append(args, OfficialFloorPreviewTable)
		for i, id := range part {
			ph[i] = "?"
			args = append(args, id)
		}
		q := `SELECT row_id, data FROM official_assets WHERE table_name = ? AND row_id IN (` + strings.Join(ph, ",") + `)`
		rows, err := d.sql.Query(q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int
			var data string
			if err := rows.Scan(&id, &data); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = data
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// RecordFloorPreviewSnapshot 以單一交易更新比對狀態並寫入調整紀錄。
func (d *DB) RecordFloorPreviewSnapshot(states []FloorPreviewState, changes []FloorPreviewChange) error {
	if len(states) == 0 && len(changes) == 0 {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, st := range states {
		if _, err := tx.Exec(`INSERT INTO floor_preview_state(floor_id, sha256, changed_at, checked_at, change_count)
			VALUES(?, ?, ?, ?, ?)
			ON CONFLICT(floor_id) DO UPDATE SET
				sha256 = excluded.sha256,
				checked_at = excluded.checked_at,
				changed_at = CASE WHEN excluded.changed_at != '' THEN excluded.changed_at ELSE floor_preview_state.changed_at END,
				change_count = floor_preview_state.change_count + excluded.change_count`,
			st.FloorID, st.SHA256, st.ChangedAt, st.CheckedAt, st.ChangeCount); err != nil {
			return fmt.Errorf("更新 floor_preview_state（floor %d）: %w", st.FloorID, err)
		}
	}
	for _, c := range changes {
		if _, err := tx.Exec(`INSERT INTO floor_preview_changes(floor_id, stage_title, detected_at, old_sha, new_sha, headline, diff_json, old_data, new_data)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.FloorID, c.StageTitle, c.DetectedAt, c.OldSHA, c.NewSHA, c.Headline, c.DiffJSON, c.OldData, c.NewData); err != nil {
			return fmt.Errorf("寫入 floor_preview_changes（floor %d）: %w", c.FloorID, err)
		}
	}
	return tx.Commit()
}

const floorPreviewChangeCols = `id, floor_id, stage_title, detected_at, old_sha, new_sha, headline, diff_json, old_data, new_data`

func scanFloorPreviewChanges(rows *sql.Rows) ([]FloorPreviewChange, error) {
	defer rows.Close()
	var out []FloorPreviewChange
	for rows.Next() {
		var c FloorPreviewChange
		if err := rows.Scan(&c.ID, &c.FloorID, &c.StageTitle, &c.DetectedAt, &c.OldSHA, &c.NewSHA,
			&c.Headline, &c.DiffJSON, &c.OldData, &c.NewData); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// FloorPreviewChangesSince 回傳 detected_at 嚴格晚於 since 的調整紀錄，
// 依時間由舊到新（告警依序回報用）。limit <= 0 時用 100。
func (d *DB) FloorPreviewChangesSince(since string, limit int) ([]FloorPreviewChange, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.sql.Query(`SELECT `+floorPreviewChangeCols+` FROM floor_preview_changes
		WHERE detected_at > ? ORDER BY detected_at, id LIMIT ?`, since, limit)
	if err != nil {
		return nil, err
	}
	return scanFloorPreviewChanges(rows)
}

// FloorPreviewChangesByFloor 回傳指定樓層最近的調整紀錄（新到舊）。
func (d *DB) FloorPreviewChangesByFloor(floorID, limit int) ([]FloorPreviewChange, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := d.sql.Query(`SELECT `+floorPreviewChangeCols+` FROM floor_preview_changes
		WHERE floor_id = ? ORDER BY detected_at DESC, id DESC LIMIT ?`, floorID, limit)
	if err != nil {
		return nil, err
	}
	return scanFloorPreviewChanges(rows)
}

// FloorPreviewChangesByTitle 回傳指定關卡名最近的調整紀錄（新到舊）。
// 關卡詳情以維基關卡名對回調整紀錄：floorId 與維基 stage id 不是同一編號，
// 名稱由波次線寫入時從 missionEvent 佈告任務解析（同名多子關卡共用）。
func (d *DB) FloorPreviewChangesByTitle(title string, limit int) ([]FloorPreviewChange, error) {
	if strings.TrimSpace(title) == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	rows, err := d.sql.Query(`SELECT `+floorPreviewChangeCols+` FROM floor_preview_changes
		WHERE stage_title = ? ORDER BY detected_at DESC, id DESC LIMIT ?`, title, limit)
	if err != nil {
		return nil, err
	}
	return scanFloorPreviewChanges(rows)
}

// FloorPreviewChangeCount 回傳 detected_at 晚於 since 的調整筆數（狀態顯示用）。
func (d *DB) FloorPreviewChangeCount(since string) (int, error) {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM floor_preview_changes WHERE detected_at > ?`, since).Scan(&n)
	return n, err
}

// PruneFloorPreviewChanges 刪除 detected_at 早於 cutoff 的調整紀錄，回傳刪除筆數。
func (d *DB) PruneFloorPreviewChanges(cutoff string) (int64, error) {
	res, err := d.sql.Exec(`DELETE FROM floor_preview_changes WHERE detected_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
