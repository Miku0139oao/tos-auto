package db

import (
	"database/sql"
	"fmt"
	"strings"
)

// 本檔是官方 gameAsset 第二來源的存取層（official_* 表）。
// 與 wiki 資料完全隔離：不寫 cards／skills／stages／team_skills，不進 FTS／tags／aliases。

// OfficialTable 是一張官方表的匯入狀態（official_tables 一列）。
type OfficialTable struct {
	TableName string `json:"table_name"`
	Kind      string `json:"kind"` // table＝遊戲資料表；asset＝資源索引（patchInfo@*）
	Rows      int    `json:"rows"`
	Bytes     int    `json:"bytes"`
	Checksum  int64  `json:"checksum"`
	SHA256    string `json:"sha256"`
	Version   string `json:"version"`
	FetchedAt string `json:"fetched_at"`
	SkippedAt string `json:"skipped_at,omitempty"`
	LastError string `json:"last_error,omitempty"`
	State     string `json:"state"`      // ok|empty|excluded|missing|failed
	IndexRows int    `json:"index_rows"` // 本次索引宣告的 rows；-1＝未知
}

// State 值（official_tables.state）。
const (
	OfficialStateOK       = "ok"
	OfficialStateEmpty    = "empty"
	OfficialStateExcluded = "excluded"
	OfficialStateMissing  = "missing"
	OfficialStateFailed   = "failed"
)

// OfficialRow 是官方表的一列原文（official_assets 一列）。
type OfficialRow struct {
	TableName string
	Idx       int
	RowID     int64
	Data      string
}

// OfficialFingerprint 是增量比對用的單表指紋。
type OfficialFingerprint struct {
	Checksum  int64
	SHA256    string
	Rows      int
	Kind      string
	State     string
	IndexRows int
}

// OfficialKnown 是上次成功匯入的指紋集合（由 KnownFromDB 轉成 official.KnownState）。
type OfficialKnown struct {
	IndexSHA256 string
	Tables      map[string]OfficialFingerprint
}

// OfficialDiffRun 是一次官方／wiki 差異比對的摘要。
type OfficialDiffRun struct {
	ID              int64  `json:"id"`
	StartedAt       string `json:"started_at"`
	FinishedAt      string `json:"finished_at"`
	OfficialVersion string `json:"official_version"`
	WikiStamp       string `json:"wiki_stamp"`
	CardsChecked    int    `json:"cards_checked"`
	OfficialCards   int    `json:"official_cards"`
	WikiCards       int    `json:"wiki_cards"`
	Errors          int    `json:"errors"`
	Infos           int    `json:"infos"`
	Status          string `json:"status"`
	LastError       string `json:"last_error,omitempty"`
}

// OfficialDiff 是單筆差異明細。
type OfficialDiff struct {
	Entity        string `json:"entity"`
	EntityID      string `json:"entity_id"`
	Field         string `json:"field"`
	Severity      string `json:"severity"` // error | info
	OfficialValue string `json:"official_value"`
	WikiValue     string `json:"wiki_value"`
	Note          string `json:"note,omitempty"`
}

// WikiCard 是比對所需的 wiki 卡片欄位快照。
type WikiCard struct {
	ID           int64
	Attr         string
	Race         string
	Star         int
	Cost         int
	MaxLevel     int
	HPMax        int
	ATKMax       int
	RECMax       int
	ActiveSkill  string
	ActiveSkill2 string
	EvoTo        int64
	EvoFrom      int64
	EvoMaterials string // JSON 陣列字串（元素為素材卡號）
	UpdatedAt    string
}

// WikiSkillCD 是 wiki 主動技的 CD 值（同一名稱可能有多列，呼叫端需自行處理歧義）。
type WikiSkillCD struct {
	Name  string
	MinCD int
	MaxCD int
}

// ───────────────────────── official_tables ─────────────────────────

// OfficialTables 回傳所有官方表的匯入狀態（依表名排序）。
func (d *DB) OfficialTables() ([]OfficialTable, error) {
	rows, err := d.sql.Query(
		`SELECT table_name, kind, rows, bytes, checksum, sha256, version, fetched_at, skipped_at, last_error, state, index_rows
		   FROM official_tables ORDER BY table_name`)
	if err != nil {
		return nil, fmt.Errorf("讀取官方表狀態: %w", err)
	}
	defer rows.Close()
	var out []OfficialTable
	for rows.Next() {
		var t OfficialTable
		if err := rows.Scan(&t.TableName, &t.Kind, &t.Rows, &t.Bytes, &t.Checksum, &t.SHA256,
			&t.Version, &t.FetchedAt, &t.SkippedAt, &t.LastError, &t.State, &t.IndexRows); err != nil {
			return nil, fmt.Errorf("掃描官方表狀態: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// OfficialTableByName 讀取單張官方表的狀態。
func (d *DB) OfficialTableByName(tableName string) (OfficialTable, bool, error) {
	var t OfficialTable
	err := d.sql.QueryRow(
		`SELECT table_name, kind, rows, bytes, checksum, sha256, version, fetched_at, skipped_at, last_error, state, index_rows
		   FROM official_tables WHERE table_name = ?`, tableName).
		Scan(&t.TableName, &t.Kind, &t.Rows, &t.Bytes, &t.Checksum, &t.SHA256,
			&t.Version, &t.FetchedAt, &t.SkippedAt, &t.LastError, &t.State, &t.IndexRows)
	if err == sql.ErrNoRows {
		return t, false, nil
	}
	if err != nil {
		return t, false, fmt.Errorf("讀取官方表 %s: %w", tableName, err)
	}
	return t, true, nil
}

// 地板線的保留表名（不屬於 gameAsset 索引）：OfficialKnownState 需排除，
// 否則 gameAsset 增量的 missing 判定會把這些表誤標為「索引已無此表」。
const (
	OfficialFloorScriptTable  = "floorScript"
	OfficialFloorIndexTable   = "floorIndex"
	OfficialFloorPreviewTable = "floorPreview"
)

// OfficialKnownState 讀取增量比對所需的指紋（config.index_sha256＋每表 checksum/sha256）。
// 地板腳本線的保留表（floorScript／floorIndex）不參與 gameAsset 增量比對。
func (d *DB) OfficialKnownState() (OfficialKnown, error) {
	known := OfficialKnown{Tables: map[string]OfficialFingerprint{}}
	if v, ok, err := d.GetOfficialConfig("index_sha256"); err != nil {
		return known, err
	} else if ok {
		known.IndexSHA256 = v
	}
	rows, err := d.sql.Query(
		`SELECT table_name, checksum, sha256, rows, kind, state, index_rows FROM official_tables
		  WHERE table_name NOT IN (?, ?, ?)`,
		OfficialFloorScriptTable, OfficialFloorIndexTable, OfficialFloorPreviewTable)
	if err != nil {
		return known, fmt.Errorf("讀取官方表指紋: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var fp OfficialFingerprint
		if err := rows.Scan(&name, &fp.Checksum, &fp.SHA256, &fp.Rows, &fp.Kind, &fp.State, &fp.IndexRows); err != nil {
			return known, fmt.Errorf("掃描官方表指紋: %w", err)
		}
		known.Tables[name] = fp
	}
	return known, rows.Err()
}

// ───────────────────────── official_assets ─────────────────────────

// OfficialRows 讀取單張官方表的列（show 用）。rowID>0 時以 row_id 過濾；
// limit 夾在 1..1000（<=0 視為 10），offset 供分頁瀏覽大表。
func (d *DB) OfficialRows(tableName string, rowID int64, limit, offset int) ([]OfficialRow, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 1000 {
		limit = 1000
	}
	if offset < 0 {
		offset = 0
	}
	q := `SELECT table_name, idx, row_id, data FROM official_assets WHERE table_name = ?`
	args := []any{tableName}
	if rowID > 0 {
		q += ` AND row_id = ?`
		args = append(args, rowID)
	}
	q += ` ORDER BY idx LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("讀取官方資料 %s: %w", tableName, err)
	}
	defer rows.Close()
	var out []OfficialRow
	for rows.Next() {
		var r OfficialRow
		if err := rows.Scan(&r.TableName, &r.Idx, &r.RowID, &r.Data); err != nil {
			return nil, fmt.Errorf("掃描官方資料 %s: %w", tableName, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// OfficialRowData 讀取單張官方表的全部列文字（比對用，依 idx 排序）。
func (d *DB) OfficialRowData(tableName string) ([]string, error) {
	rows, err := d.sql.Query(
		`SELECT data FROM official_assets WHERE table_name = ? ORDER BY idx`, tableName)
	if err != nil {
		return nil, fmt.Errorf("讀取官方資料 %s: %w", tableName, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("掃描官方資料 %s: %w", tableName, err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CountOfficialRows 回傳單張官方表目前在 official_assets 的實際列數（狀態顯示用；
// 增量線的 official_tables.rows 由呼叫端按此校正）。
func (d *DB) CountOfficialRows(tableName string) (int, error) {
	var n int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM official_assets WHERE table_name = ?`, tableName).Scan(&n); err != nil {
		return 0, fmt.Errorf("計數官方資料 %s: %w", tableName, err)
	}
	return n, nil
}

// ReplaceOfficialTable 以單一短交易整表替換（先刪舊列、再逐列寫入），並更新表狀態。
// 交易內不進行任何網路或解密工作。
func (d *DB) ReplaceOfficialTable(t OfficialTable, rows []OfficialRow) error {
	if strings.TrimSpace(t.TableName) == "" {
		return fmt.Errorf("ReplaceOfficialTable: 表名不可為空")
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return fmt.Errorf("開始交易（官方表 %s）: %w", t.TableName, err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM official_assets WHERE table_name = ?`, t.TableName); err != nil {
		return fmt.Errorf("清除舊官方資料 %s: %w", t.TableName, err)
	}
	stmt, err := tx.Prepare(
		`INSERT INTO official_assets(table_name, idx, row_id, data) VALUES(?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("準備寫入官方資料 %s: %w", t.TableName, err)
	}
	defer stmt.Close()
	for i := range rows {
		r := &rows[i]
		if _, err := stmt.Exec(t.TableName, r.Idx, r.RowID, r.Data); err != nil {
			return fmt.Errorf("寫入官方資料 %s[%d]: %w", t.TableName, r.Idx, err)
		}
	}
	if _, err := tx.Exec(
		`INSERT INTO official_tables(table_name, kind, rows, bytes, checksum, sha256, version, fetched_at, skipped_at, last_error, state, index_rows)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?)
		 ON CONFLICT(table_name) DO UPDATE SET
		   kind       = excluded.kind,
		   rows       = excluded.rows,
		   bytes      = excluded.bytes,
		   checksum   = excluded.checksum,
		   sha256     = excluded.sha256,
		   version    = excluded.version,
		   fetched_at = excluded.fetched_at,
		   skipped_at = excluded.skipped_at,
		   last_error = '',
		   state      = excluded.state,
		   index_rows = excluded.index_rows`,
		t.TableName, normalizeKind(t.Kind), t.Rows, t.Bytes, t.Checksum, t.SHA256,
		t.Version, t.FetchedAt, t.SkippedAt, normalizeState(t.State), t.IndexRows); err != nil {
		return fmt.Errorf("更新官方表狀態 %s: %w", t.TableName, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交官方表 %s: %w", t.TableName, err)
	}
	return nil
}

// UpsertOfficialRows 以單一短交易 upsert 指定列（不清除其他列），並更新表狀態。
// 供增量線（如地板腳本）使用：routine 只帶本次變更的列，既有列保留。
func (d *DB) UpsertOfficialRows(t OfficialTable, rows []OfficialRow) error {
	if strings.TrimSpace(t.TableName) == "" {
		return fmt.Errorf("UpsertOfficialRows: 表名不可為空")
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return fmt.Errorf("開始交易（官方表 %s）: %w", t.TableName, err)
	}
	defer tx.Rollback()
	if len(rows) > 0 {
		stmt, err := tx.Prepare(
			`INSERT INTO official_assets(table_name, idx, row_id, data) VALUES(?, ?, ?, ?)
			 ON CONFLICT(table_name, idx) DO UPDATE SET
			   row_id = excluded.row_id,
			   data   = excluded.data`)
		if err != nil {
			return fmt.Errorf("準備寫入官方資料 %s: %w", t.TableName, err)
		}
		defer stmt.Close()
		for i := range rows {
			r := &rows[i]
			if _, err := stmt.Exec(t.TableName, r.Idx, r.RowID, r.Data); err != nil {
				return fmt.Errorf("寫入官方資料 %s[%d]: %w", t.TableName, r.Idx, err)
			}
		}
	}
	if _, err := tx.Exec(
		`INSERT INTO official_tables(table_name, kind, rows, bytes, checksum, sha256, version, fetched_at, skipped_at, last_error, state, index_rows)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?)
		 ON CONFLICT(table_name) DO UPDATE SET
		   kind       = excluded.kind,
		   rows       = excluded.rows,
		   bytes      = excluded.bytes,
		   checksum   = excluded.checksum,
		   sha256     = excluded.sha256,
		   version    = excluded.version,
		   fetched_at = excluded.fetched_at,
		   skipped_at = excluded.skipped_at,
		   last_error = '',
		   state      = excluded.state,
		   index_rows = excluded.index_rows`,
		t.TableName, normalizeKind(t.Kind), t.Rows, t.Bytes, t.Checksum, t.SHA256,
		t.Version, t.FetchedAt, t.SkippedAt, normalizeState(t.State), t.IndexRows); err != nil {
		return fmt.Errorf("更新官方表狀態 %s: %w", t.TableName, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交官方表 %s: %w", t.TableName, err)
	}
	return nil
}

// UpsertOfficialRowsOnly 只 upsert 指定列（不清除其他列、不動 official_tables）。
// 供除錯模式（如 official preview fetch --floor）寫入資料列，而不覆寫全域同步狀態。
func (d *DB) UpsertOfficialRowsOnly(tableName string, rows []OfficialRow) error {
	if strings.TrimSpace(tableName) == "" {
		return fmt.Errorf("UpsertOfficialRowsOnly: 表名不可為空")
	}
	if len(rows) == 0 {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return fmt.Errorf("開始交易（官方表 %s）: %w", tableName, err)
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(
		`INSERT INTO official_assets(table_name, idx, row_id, data) VALUES(?, ?, ?, ?)
		 ON CONFLICT(table_name, idx) DO UPDATE SET
		   row_id = excluded.row_id,
		   data   = excluded.data`)
	if err != nil {
		return fmt.Errorf("準備寫入官方資料 %s: %w", tableName, err)
	}
	defer stmt.Close()
	for i := range rows {
		r := &rows[i]
		if _, err := stmt.Exec(tableName, r.Idx, r.RowID, r.Data); err != nil {
			return fmt.Errorf("寫入官方資料 %s[%d]: %w", tableName, r.Idx, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交官方表 %s: %w", tableName, err)
	}
	return nil
}

// TouchOfficialTable 只更新表狀態（contents 未變或 checksum 未變），清除 last_error。
// 傳入零值（Rows/Bytes/SHA256/Version/時間為空）的欄位會保留原值。
func (d *DB) TouchOfficialTable(t OfficialTable) error {
	_, err := d.sql.Exec(
		`INSERT INTO official_tables(table_name, kind, rows, bytes, checksum, sha256, version, fetched_at, skipped_at, last_error, state, index_rows)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?)
		 ON CONFLICT(table_name) DO UPDATE SET
		   kind       = CASE WHEN excluded.kind <> '' THEN excluded.kind ELSE kind END,
		   rows       = CASE WHEN excluded.rows > 0 THEN excluded.rows ELSE rows END,
		   bytes      = CASE WHEN excluded.bytes > 0 THEN excluded.bytes ELSE bytes END,
		   checksum   = excluded.checksum,
		   sha256     = CASE WHEN excluded.sha256 <> '' THEN excluded.sha256 ELSE sha256 END,
		   version    = CASE WHEN excluded.version <> '' THEN excluded.version ELSE version END,
		   fetched_at = CASE WHEN excluded.fetched_at <> '' THEN excluded.fetched_at ELSE fetched_at END,
		   skipped_at = CASE WHEN excluded.skipped_at <> '' THEN excluded.skipped_at ELSE skipped_at END,
		   last_error = '',
		   state      = excluded.state,
		   index_rows = excluded.index_rows`,
		t.TableName, normalizeKind(t.Kind), t.Rows, t.Bytes, t.Checksum, t.SHA256,
		t.Version, t.FetchedAt, t.SkippedAt, normalizeState(t.State), t.IndexRows)
	if err != nil {
		return fmt.Errorf("更新官方表狀態 %s: %w", t.TableName, err)
	}
	return nil
}

// SetOfficialTableMeta 只更新索引側中繼資料（state／index_rows／checksum／version），
// 不動 official_assets 與既有資料列數。用於 excluded（patchInfo@ios）與 missing（索引已無此表）：
// 後者保留舊資料，但以 state 明確標示它不再是本次索引的一部分。
func (d *DB) SetOfficialTableMeta(t OfficialTable) error {
	_, err := d.sql.Exec(
		`INSERT INTO official_tables(table_name, kind, rows, bytes, checksum, sha256, version, fetched_at, skipped_at, last_error, state, index_rows)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?)
		 ON CONFLICT(table_name) DO UPDATE SET
		   kind       = CASE WHEN excluded.kind <> '' THEN excluded.kind ELSE kind END,
		   checksum   = excluded.checksum,
		   version    = CASE WHEN excluded.version <> '' THEN excluded.version ELSE version END,
		   skipped_at = CASE WHEN excluded.skipped_at <> '' THEN excluded.skipped_at ELSE skipped_at END,
		   last_error = '',
		   state      = excluded.state,
		   index_rows = excluded.index_rows`,
		t.TableName, normalizeKind(t.Kind), t.Rows, t.Bytes, t.Checksum, t.SHA256,
		t.Version, t.FetchedAt, t.SkippedAt, normalizeState(t.State), t.IndexRows)
	if err != nil {
		return fmt.Errorf("更新官方表中繼資料 %s: %w", t.TableName, err)
	}
	return nil
}

// SetOfficialTableError 記錄單表失敗訊息（保留既有資料與其餘狀態，state 標為 failed）。
func (d *DB) SetOfficialTableError(tableName, msg string) error {
	_, err := d.sql.Exec(
		`INSERT INTO official_tables(table_name, last_error, state) VALUES(?, ?, ?)
		 ON CONFLICT(table_name) DO UPDATE SET last_error = excluded.last_error, state = excluded.state`,
		tableName, msg, OfficialStateFailed)
	if err != nil {
		return fmt.Errorf("記錄官方表錯誤 %s: %w", tableName, err)
	}
	return nil
}

func normalizeKind(kind string) string {
	if kind == "" {
		return "table"
	}
	return kind
}

func normalizeState(state string) string {
	if state == "" {
		return OfficialStateOK
	}
	return state
}

// ───────────────────────── official_config ─────────────────────────

// SetOfficialConfig 寫入一筆官方來源設定（updated_at 自動蓋章）。
func (d *DB) SetOfficialConfig(key, value string) error {
	_, err := d.sql.Exec(
		`INSERT INTO official_config(key, value, updated_at) VALUES(?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, nowStamp())
	if err != nil {
		return fmt.Errorf("寫入官方設定 %s: %w", key, err)
	}
	return nil
}

// GetOfficialConfig 讀取官方來源設定；不存在時 ok=false。
func (d *DB) GetOfficialConfig(key string) (value string, ok bool, err error) {
	err = d.sql.QueryRow(`SELECT value FROM official_config WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("讀取官方設定 %s: %w", key, err)
	}
	return value, true, nil
}

// OfficialConfigAll 讀取全部官方設定。
func (d *DB) OfficialConfigAll() (map[string]string, error) {
	rows, err := d.sql.Query(`SELECT key, value FROM official_config`)
	if err != nil {
		return nil, fmt.Errorf("讀取官方設定: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, fmt.Errorf("掃描官方設定: %w", err)
		}
		out[k] = v
	}
	return out, rows.Err()
}

// ───────────────────────── wiki 快照（唯讀，比對用） ─────────────────────────

// WikiCards 讀取比對所需的 wiki 卡片欄位（不修改任何資料）。
func (d *DB) WikiCards() ([]WikiCard, error) {
	rows, err := d.sql.Query(
		`SELECT id, COALESCE(attr,''), COALESCE(race,''), star, cost, max_level, hp_max, atk_max, rec_max,
		        COALESCE(active_skill,''), COALESCE(active_skill2,''), evo_to, evo_from,
		        COALESCE(evo_materials,'[]'), COALESCE(updated_at,'')
		   FROM cards ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("讀取 wiki 卡片: %w", err)
	}
	defer rows.Close()
	var out []WikiCard
	for rows.Next() {
		var c WikiCard
		if err := rows.Scan(&c.ID, &c.Attr, &c.Race, &c.Star, &c.Cost, &c.MaxLevel,
			&c.HPMax, &c.ATKMax, &c.RECMax, &c.ActiveSkill, &c.ActiveSkill2,
			&c.EvoTo, &c.EvoFrom, &c.EvoMaterials, &c.UpdatedAt); err != nil {
			return nil, fmt.Errorf("掃描 wiki 卡片: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// WikiActiveSkillCDs 讀取 wiki 主動技 CD（同名技能可能有多列）。
func (d *DB) WikiActiveSkillCDs() ([]WikiSkillCD, error) {
	rows, err := d.sql.Query(
		`SELECT name, min_cd, max_cd FROM skills WHERE kind = 'active' AND name <> ''`)
	if err != nil {
		return nil, fmt.Errorf("讀取 wiki 技能 CD: %w", err)
	}
	defer rows.Close()
	var out []WikiSkillCD
	for rows.Next() {
		var s WikiSkillCD
		if err := rows.Scan(&s.Name, &s.MinCD, &s.MaxCD); err != nil {
			return nil, fmt.Errorf("掃描 wiki 技能 CD: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// WikiCardsStamp 回傳 cards.updated_at 最大值（差異報告的 wiki 快照戳記）。
func (d *DB) WikiCardsStamp() (string, error) {
	var s sql.NullString
	if err := d.sql.QueryRow(`SELECT MAX(updated_at) FROM cards`).Scan(&s); err != nil {
		return "", fmt.Errorf("讀取 wiki 卡片時間戳: %w", err)
	}
	return s.String, nil
}

// ───────────────────────── 差異歷史 ─────────────────────────

// InsertOfficialDiffRun 寫入一次比對摘要並回傳 run id。
func (d *DB) InsertOfficialDiffRun(r OfficialDiffRun) (int64, error) {
	res, err := d.sql.Exec(
		`INSERT INTO official_diff_runs(started_at, finished_at, official_version, wiki_stamp,
		   cards_checked, official_cards, wiki_cards, errors, infos, status, last_error)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.StartedAt, r.FinishedAt, r.OfficialVersion, r.WikiStamp,
		r.CardsChecked, r.OfficialCards, r.WikiCards, r.Errors, r.Infos, r.Status, r.LastError)
	if err != nil {
		return 0, fmt.Errorf("寫入官方差異摘要: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("取得官方差異摘要 id: %w", err)
	}
	return id, nil
}

// InsertOfficialDiffs 以單一短交易寫入一次比對的明細（同鍵覆寫）。
func (d *DB) InsertOfficialDiffs(runID int64, diffs []OfficialDiff) error {
	if len(diffs) == 0 {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return fmt.Errorf("開始交易（官方差異明細）: %w", err)
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(
		`INSERT INTO official_diffs(run_id, entity, entity_id, field, severity, official_value, wiki_value, note)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(run_id, entity, entity_id, field) DO UPDATE SET
		   severity = excluded.severity,
		   official_value = excluded.official_value,
		   wiki_value = excluded.wiki_value,
		   note = excluded.note`)
	if err != nil {
		return fmt.Errorf("準備寫入官方差異明細: %w", err)
	}
	defer stmt.Close()
	for _, df := range diffs {
		if _, err := stmt.Exec(runID, df.Entity, df.EntityID, df.Field, df.Severity,
			df.OfficialValue, df.WikiValue, df.Note); err != nil {
			return fmt.Errorf("寫入官方差異明細 %s/%s/%s: %w", df.Entity, df.EntityID, df.Field, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交官方差異明細: %w", err)
	}
	return nil
}

// OfficialDiffRuns 回傳最近的比對摘要（新到舊）。
func (d *DB) OfficialDiffRuns(limit int) ([]OfficialDiffRun, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := d.sql.Query(
		`SELECT id, started_at, finished_at, official_version, wiki_stamp,
		        cards_checked, official_cards, wiki_cards, errors, infos, status, last_error
		   FROM official_diff_runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("讀取官方差異摘要: %w", err)
	}
	defer rows.Close()
	var out []OfficialDiffRun
	for rows.Next() {
		var r OfficialDiffRun
		if err := rows.Scan(&r.ID, &r.StartedAt, &r.FinishedAt, &r.OfficialVersion, &r.WikiStamp,
			&r.CardsChecked, &r.OfficialCards, &r.WikiCards, &r.Errors, &r.Infos, &r.Status,
			&r.LastError); err != nil {
			return nil, fmt.Errorf("掃描官方差異摘要: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// OfficialDiffRunByID 讀取單次比對摘要。
func (d *DB) OfficialDiffRunByID(id int64) (OfficialDiffRun, bool, error) {
	var r OfficialDiffRun
	err := d.sql.QueryRow(
		`SELECT id, started_at, finished_at, official_version, wiki_stamp,
		        cards_checked, official_cards, wiki_cards, errors, infos, status, last_error
		   FROM official_diff_runs WHERE id = ?`, id).
		Scan(&r.ID, &r.StartedAt, &r.FinishedAt, &r.OfficialVersion, &r.WikiStamp,
			&r.CardsChecked, &r.OfficialCards, &r.WikiCards, &r.Errors, &r.Infos, &r.Status,
			&r.LastError)
	if err == sql.ErrNoRows {
		return r, false, nil
	}
	if err != nil {
		return r, false, fmt.Errorf("讀取官方差異摘要 %d: %w", id, err)
	}
	return r, true, nil
}

// OfficialDiffs 讀取單次比對的明細（error 優先、再依實體排序）。
func (d *DB) OfficialDiffs(runID int64) ([]OfficialDiff, error) {
	rows, err := d.sql.Query(
		`SELECT entity, entity_id, field, severity, official_value, wiki_value, note
		   FROM official_diffs WHERE run_id = ?
		  ORDER BY CASE severity WHEN 'error' THEN 0 ELSE 1 END, entity, entity_id, field`, runID)
	if err != nil {
		return nil, fmt.Errorf("讀取官方差異明細: %w", err)
	}
	defer rows.Close()
	var out []OfficialDiff
	for rows.Next() {
		var df OfficialDiff
		if err := rows.Scan(&df.Entity, &df.EntityID, &df.Field, &df.Severity,
			&df.OfficialValue, &df.WikiValue, &df.Note); err != nil {
			return nil, fmt.Errorf("掃描官方差異明細: %w", err)
		}
		out = append(out, df)
	}
	return out, rows.Err()
}

// PruneOfficialDiffRuns 只保留最近 keep 次比對（含明細），避免差異歷史無限成長。
func (d *DB) PruneOfficialDiffRuns(keep int) error {
	if keep <= 0 {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return fmt.Errorf("開始交易（清理官方差異歷史）: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(
		`DELETE FROM official_diffs WHERE run_id NOT IN (
		   SELECT id FROM official_diff_runs ORDER BY id DESC LIMIT ?)`, keep); err != nil {
		return fmt.Errorf("清理官方差異明細: %w", err)
	}
	if _, err := tx.Exec(
		`DELETE FROM official_diff_runs WHERE id NOT IN (
		   SELECT id FROM official_diff_runs ORDER BY id DESC LIMIT ?)`, keep); err != nil {
		return fmt.Errorf("清理官方差異摘要: %w", err)
	}
	return tx.Commit()
}
