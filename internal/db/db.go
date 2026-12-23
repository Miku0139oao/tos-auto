// Package db 提供 SQLite 存取層：開啟/遷移資料庫、實體 upsert（含 FTS 同步）與查詢。
// 資料庫路徑由呼叫端決定；schema 以 go:embed 內嵌，單一二進制即可部署。
package db

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	_ "modernc.org/sqlite"

	"github.com/Miku0139oao/tos-auto/internal/db/ent"
	"github.com/Miku0139oao/tos-auto/internal/parser"
)

//go:embed schema.sql
var schemaSQL string

// DB 包裝 *sql.DB，提供神魔領域的存取方法。
// ent 與 sql 共用同一條連線池：ent 走型別安全 CRUD，raw SQL 保留給 FTS5、
// 複合主鍵表與批次維護；兩者在同一交易中可混用（見 ent.Tx）。
type DB struct {
	sql  *sql.DB
	path string
	ent  *ent.Client
}

// Open 開啟（必要時建立）指定路徑的 SQLite 資料庫並套用 schema。
func Open(path string) (*DB, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("建立資料庫目錄 %s: %w", dir, err)
		}
	}
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("開啟資料庫: %w", err)
	}
	// SQLite 同一時間只有一個寫入者；序列化連線避免鎖競爭並簡化交易管理。
	sqlDB.SetMaxOpenConns(1)
	if _, err := sqlDB.Exec(schemaSQL); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("套用 schema: %w", err)
	}
	d := &DB{sql: sqlDB, path: path, ent: newEntClient(sqlDB)}
	if err := d.migrate(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("資料庫遷移: %w", err)
	}
	return d, nil
}

// newEntClient 以既有連線池建立 ent client；ent 不管理 schema（見 schema.sql）。
func newEntClient(sqlDB *sql.DB) *ent.Client {
	return ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, sqlDB)))
}

// entForTx 回傳綁定在 tx 上的 ent client：同一交易內可交錯使用 ent CRUD 與 raw SQL
// （FTS5、fts_rowids、複合主鍵表）。回傳的 client 不擁有交易，不可呼叫 Close。
func entForTx(tx *sql.Tx) *ent.Client {
	return ent.NewClient(ent.Driver(&entTxDriver{entsql.Conn{ExecQuerier: tx}}))
}

// entTxDriver 把 ent client 綁在既有 *sql.Tx 上。ent 的 sqlgraph 在 Update／Delete
// 路徑會呼叫 driver.Tx() 包一層交易；這裡讓 Tx 回傳自身（Commit／Rollback 皆為
// no-op），真正的提交與回滾由呼叫端的 d.Tx 負責，避免在交易內再開交易。
type entTxDriver struct {
	entsql.Conn
}

func (d *entTxDriver) Tx(context.Context) (dialect.Tx, error) { return d, nil }
func (d *entTxDriver) Close() error                           { return nil }
func (d *entTxDriver) Dialect() string                        { return dialect.SQLite }
func (d *entTxDriver) Commit() error                          { return nil }
func (d *entTxDriver) Rollback() error                        { return nil }

// columnMigrations 是 v1→v2 的欄位增補清單（SQLite 沒有 ALTER TABLE ... IF NOT EXISTS）。
// 表格名稱皆為內部常數，可安全拼接。
var columnMigrations = []struct{ table, column, ddl string }{
	{"cards", "active_skill2", "ALTER TABLE cards ADD COLUMN active_skill2 TEXT NOT NULL DEFAULT ''"},
	{"cards", "transform_to", "ALTER TABLE cards ADD COLUMN transform_to INTEGER NOT NULL DEFAULT 0"},
	{"cards", "merge_to", "ALTER TABLE cards ADD COLUMN merge_to INTEGER NOT NULL DEFAULT 0"},
	{"cards", "merge_from", "ALTER TABLE cards ADD COLUMN merge_from TEXT NOT NULL DEFAULT '[]'"},
	{"skills", "max_ep", "ALTER TABLE skills ADD COLUMN max_ep INTEGER NOT NULL DEFAULT 0"},
	{"skills", "min_ep", "ALTER TABLE skills ADD COLUMN min_ep INTEGER NOT NULL DEFAULT 0"},
	{"community_terms", "era", "ALTER TABLE community_terms ADD COLUMN era TEXT NOT NULL DEFAULT ''"},
	{"extreme_teams", "time_cards", "ALTER TABLE extreme_teams ADD COLUMN time_cards INTEGER NOT NULL DEFAULT 0"},
	{"team_skills", "version", "ALTER TABLE team_skills ADD COLUMN version TEXT NOT NULL DEFAULT ''"},
	{"team_skills", "version_rank", "ALTER TABLE team_skills ADD COLUMN version_rank INTEGER NOT NULL DEFAULT 0"},
	{"agent_notes", "user_id", "ALTER TABLE agent_notes ADD COLUMN user_id INTEGER NOT NULL DEFAULT 0"},
	{"agent_notes", "origin_user_id", "ALTER TABLE agent_notes ADD COLUMN origin_user_id INTEGER"},
	{"agent_notes", "promoted_at", "ALTER TABLE agent_notes ADD COLUMN promoted_at TEXT NOT NULL DEFAULT ''"},
	{"official_tables", "state", "ALTER TABLE official_tables ADD COLUMN state TEXT NOT NULL DEFAULT 'ok'"},
	{"official_tables", "index_rows", "ALTER TABLE official_tables ADD COLUMN index_rows INTEGER NOT NULL DEFAULT -1"},
	// v21 筆記投稿：使用者把自己的私人筆記標記為待審核，管理員採納後進共享層。
	{"agent_notes", "proposed_at", "ALTER TABLE agent_notes ADD COLUMN proposed_at TEXT NOT NULL DEFAULT ''"},
	{"floor_preview_changes", "stage_title", "ALTER TABLE floor_preview_changes ADD COLUMN stage_title TEXT NOT NULL DEFAULT ''"},
	// v31 筆記投稿審核：記錄 Discord 私訊通知已送達時間，避免同則投稿重複通知審核者。
	{"agent_notes", "proposal_notified_at", "ALTER TABLE agent_notes ADD COLUMN proposal_notified_at TEXT NOT NULL DEFAULT ''"},
}

// 目前 schema 版本（與 hosted 服務的遷移序號對齊，方便 tos-seed 校驗資料版本）；
// 本 repo 的 schema 只包含遊戲資料、社群語料、健檢快照、官方資料與 Agent 筆記等
// 公開 MCP／工具所需資料表。
// v32–v34 為 hosted 網站後端專用遷移（關卡行事曆、流量分析等），公開子集不含對應
// 資料表；其中 v33 的 extreme_card_stats(card_id) 索引適用本工具（定義於 schema.sql，
// 每次 Open 自動補建）。
// v35 清理 skills.name 殘留的維基 HTML／粗體標記（舊 ParseEnemySkill 原樣保存
// Template:WS 的 |name=，例如 span 色字包覆粗體的心動臨界），名稱改存正規化純文字並同步重寫 FTS 列。
const schemaVersion = 35

// CurrentSchemaVersion 回傳本版套用的 schema 版本；外部工具（如 tos-seed）
// 用它校驗來源資料庫是否比本版新，避免版本判斷散落各處、升版時漏改。
func CurrentSchemaVersion() int { return schemaVersion }

// migrate 將既有資料庫補上缺少的欄位與資料表內容（幂等）。
func (d *DB) migrate() error {
	for _, m := range columnMigrations {
		has, err := d.hasColumn(m.table, m.column)
		if err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := d.sql.Exec(m.ddl); err != nil {
			return fmt.Errorf("新增欄位 %s.%s: %w", m.table, m.column, err)
		}
	}

	// v11：租戶索引需在 agent_notes.user_id 欄位補齊後才能建立（舊庫於上方遷移）。
	if _, err := d.sql.Exec(`CREATE INDEX IF NOT EXISTS idx_agent_notes_user ON agent_notes(user_id, kind, key)`); err != nil {
		return fmt.Errorf("建立 agent_notes 租戶索引: %w", err)
	}

	// v2 的 active_skill2 曾以可為 NULL 的形式加欄；把舊資料補成空字串，
	// 否則 scanCard 會因 NULL→string 掃描失敗。
	if _, err := d.sql.Exec(`UPDATE cards SET active_skill2 = '' WHERE active_skill2 IS NULL`); err != nil {
		return fmt.Errorf("修正 active_skill2 NULL: %w", err)
	}

	// v2→v3：由既有 FTS 內容回填 rowid 對照表（只需一次）。
	var curStr string
	_ = d.sql.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&curStr)
	cur, _ := strconv.Atoi(curStr)
	if cur < 3 {
		if _, err := d.sql.Exec(`INSERT OR REPLACE INTO fts_rowids(kind, ref_id, fts_rowid)
			SELECT kind, ref_id, rowid FROM fts`); err != nil {
			return fmt.Errorf("回填 FTS rowid 對照表: %w", err)
		}
	}

	// v3→v4：skills 唯一鍵由 name 改為 (name, kind, src_id)，需重建資料表。
	if cur < 4 {
		if err := d.rebuildSkillsTable(); err != nil {
			return err
		}
	}

	// v5→v6：checkup_cards 舊版以 all_max/dual_max 表示育成狀態，但本機沒有
	// 官方 maxSkill/maxRefine，無法可靠判定；改存原始技能等級／昇華等級與滿等判定。
	// 此表在 v5 尚未實際寫入資料，直接重建。
	if cur < 6 {
		has, err := d.hasColumn("checkup_cards", "skill_level")
		if err != nil {
			return err
		}
		if !has {
			if _, err := d.sql.Exec(`DROP TABLE IF EXISTS checkup_cards`); err != nil {
				return fmt.Errorf("重建 checkup_cards（刪除舊表）: %w", err)
			}
			if _, err := d.sql.Exec(schemaSQL); err != nil {
				return fmt.Errorf("重建 checkup_cards（套用 schema）: %w", err)
			}
		}
	}

	// v34→v35：清掉舊資料中 skills.name 的維基 HTML／粗體標記（新解析器已正規化）。
	if cur < 35 {
		if err := d.cleanSkillNameMarkup(); err != nil {
			return err
		}
	}

	_, err := d.sql.Exec(fmt.Sprintf(`INSERT INTO meta(key, value) VALUES('schema_version', '%d')
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, schemaVersion))
	return err
}

// cleanSkillNameMarkup 將 skills.name 仍帶維基標記（<span>、<br>、連續單引號粗體等）的列改寫為
// 正規化純文字（與 wiki.ParseEnemySkill 的規則一致），並重寫對應 FTS 列。
// 若同 (name, kind, src_id) 已有正規化後的列（極少見的殘留重複）則略過不改寫。
func (d *DB) cleanSkillNameMarkup() error {
	type skillNameFix struct {
		id                                              int64
		oldName, name, kind, srcID, family, eff, detail string
	}
	return d.Tx(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, name, kind, src_id, family, effect, detail FROM skills
			WHERE name LIKE '%<%' OR name LIKE '%''''%'`)
		if err != nil {
			return err
		}
		var fixes []skillNameFix
		for rows.Next() {
			var f skillNameFix
			if err := rows.Scan(&f.id, &f.oldName, &f.kind, &f.srcID, &f.family, &f.eff, &f.detail); err != nil {
				rows.Close()
				return err
			}
			f.name = strings.Join(strings.Fields(strings.ReplaceAll(parser.NormalizeWikiText(f.oldName), "_", " ")), " ")
			if f.name == "" || f.name == f.oldName {
				continue
			}
			fixes = append(fixes, f)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, f := range fixes {
			var exists int
			scanErr := tx.QueryRow(`SELECT 1 FROM skills WHERE name = ? AND kind = ? AND src_id = ? AND id <> ?`,
				f.name, f.kind, f.srcID, f.id).Scan(&exists)
			if scanErr == nil {
				continue // 已有正規化後的同鍵列，保留原列避免違反 UNIQUE
			}
			if scanErr != sql.ErrNoRows {
				return scanErr
			}
			if _, err := tx.Exec(`UPDATE skills SET name = ? WHERE id = ?`, f.name, f.id); err != nil {
				return fmt.Errorf("正規化技能名稱 #%d: %w", f.id, err)
			}
			body := f.name + " " + f.family + " " + f.eff + " " + f.detail
			if err := refreshFTS(tx, "skill", f.id, f.name, body); err != nil {
				return fmt.Errorf("重寫技能 FTS #%d: %w", f.id, err)
			}
		}
		return nil
	})
}

// rebuildSkillsTable 把舊版（name UNIQUE）的 skills 表重建為 (name, kind, src_id) 唯一鍵。
// 保留既有 id 以維持 skill_tags 關聯。
func (d *DB) rebuildSkillsTable() error {
	return d.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS skills_new (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL,
  kind       TEXT NOT NULL,
  subtype    TEXT NOT NULL DEFAULT '',
  effect     TEXT NOT NULL DEFAULT '',
  detail     TEXT NOT NULL DEFAULT '',
  max_cd     INTEGER NOT NULL DEFAULT 0,
  min_cd     INTEGER NOT NULL DEFAULT 0,
  max_ep     INTEGER NOT NULL DEFAULT 0,
  min_ep     INTEGER NOT NULL DEFAULT 0,
  icon       TEXT NOT NULL DEFAULT '',
  family     TEXT NOT NULL DEFAULT '',
  src_id     TEXT NOT NULL DEFAULT '',
  refs       TEXT NOT NULL DEFAULT '',
  wiki_page  TEXT NOT NULL DEFAULT '',
  raw        TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT '',
  UNIQUE(name, kind, src_id)
)`); err != nil {
			return fmt.Errorf("建立 skills_new: %w", err)
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO skills_new(id, name, kind, subtype, effect, detail,
  max_cd, min_cd, max_ep, min_ep, icon, family, src_id, refs, wiki_page, raw, updated_at)
  SELECT id, name, kind, subtype, effect, detail,
  max_cd, min_cd, max_ep, min_ep, icon, family, src_id, refs, wiki_page, raw, updated_at
  FROM skills`); err != nil {
			return fmt.Errorf("複製 skills: %w", err)
		}
		if _, err := tx.Exec(`DROP TABLE skills`); err != nil {
			return fmt.Errorf("移除舊 skills: %w", err)
		}
		if _, err := tx.Exec(`ALTER TABLE skills_new RENAME TO skills`); err != nil {
			return fmt.Errorf("改名 skills_new: %w", err)
		}
		for _, q := range []string{
			`CREATE INDEX IF NOT EXISTS idx_skills_name   ON skills(name)`,
			`CREATE INDEX IF NOT EXISTS idx_skills_kind   ON skills(kind)`,
			`CREATE INDEX IF NOT EXISTS idx_skills_family ON skills(family)`,
			`CREATE INDEX IF NOT EXISTS idx_skills_src_id ON skills(src_id)`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return fmt.Errorf("重建 skills 索引: %w", err)
			}
		}
		return nil
	})
}

func (d *DB) hasColumn(table, column string) (bool, error) {
	rows, err := d.sql.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid     int
			name    string
			ctype   string
			notnull int
			dflt    any
			pk      int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// OpenQuery 以唯讀語意開啟資料庫：不套 schema、不做遷移、不取得寫入鎖。
// 供 CLI/MCP 查詢端使用；結構升級由 scraper（Open）負責，避免查詢工具在
// 長寫入交易期間因等鎖而啟動失敗。
func OpenQuery(path string) (*DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("找不到資料庫 %s", path)
	}
	dsn := "file:" + filepath.ToSlash(path) + "?_pragma=busy_timeout(5000)"
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("開啟資料庫: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if _, err := sqlDB.Exec(`PRAGMA query_only = ON`); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("設定唯讀模式: %w", err)
	}
	return &DB{sql: sqlDB, path: path, ent: newEntClient(sqlDB)}, nil
}

// Close 關閉資料庫（ent driver 的 Close 會關閉共用連線池）。
func (d *DB) Close() error {
	if d.ent != nil {
		return d.ent.Close()
	}
	return d.sql.Close()
}

// Path 回傳資料庫檔案路徑。
func (d *DB) Path() string { return d.path }

// SQL 暴露底層連線（供少數需要自訂 SQL 的呼叫端使用）。
func (d *DB) SQL() *sql.DB { return d.sql }

// Tx 在單一交易中執行 fn；fn 回傳錯誤或 panic 時皆保證交易釋放。
// 必須先 defer Rollback：MaxOpenConns(1) 下若 fn panic 而只靠錯誤路徑回滾，
// 唯一連線會永遠被未結束的交易佔住，之後所有 DB 查詢全部卡死（Commit 後
// Rollback 只回 ErrTxDone，可忽略）。
func (d *DB) Tx(fn func(tx *sql.Tx) error) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ───────────────────────── meta ─────────────────────────

// SetMeta 寫入一筆 key/value 中繼資料。
func (d *DB) SetMeta(key, value string) error {
	_, err := d.sql.Exec(
		`INSERT INTO meta(key, value) VALUES(?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// GetMeta 讀取中繼資料；不存在時回傳 ok=false。
func (d *DB) GetMeta(key string) (value string, ok bool, err error) {
	err = d.sql.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// DataVersion 回傳資料快照版本（schema 版本＋全量/增量爬取時間），
// 供圖卡等衍生資產判斷是否需要重新生成。
func (d *DB) DataVersion() string {
	parts := make([]string, 0, 3)
	for _, key := range []string{"schema_version", "scrape_full_at", "scrape_inc_at"} {
		if v, ok, err := d.GetMeta(key); err == nil && ok && v != "" {
			parts = append(parts, key+"="+v)
		}
	}
	if len(parts) == 0 {
		return "unknown"
	}
	return strings.Join(parts, ";")
}

// nowStamp 回傳統一格式的 UTC 時戳（RFC3339）。
func nowStamp() string { return time.Now().UTC().Format(time.RFC3339) }
