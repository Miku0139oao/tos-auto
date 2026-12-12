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
	{"sessions", "last_seen_at", "ALTER TABLE sessions ADD COLUMN last_seen_at TEXT NOT NULL DEFAULT ''"},
	{"official_tables", "state", "ALTER TABLE official_tables ADD COLUMN state TEXT NOT NULL DEFAULT 'ok'"},
	{"official_tables", "index_rows", "ALTER TABLE official_tables ADD COLUMN index_rows INTEGER NOT NULL DEFAULT -1"},
	// v19 Admin Console：5 個新欄位只能走 columnMigrations（schema.sql 每次 Open 重跑，
	// SQLite 無 ADD COLUMN IF NOT EXISTS）。
	{"users", "plan", "ALTER TABLE users ADD COLUMN plan TEXT NOT NULL DEFAULT ''"},
	{"users", "daily_quota_override", "ALTER TABLE users ADD COLUMN daily_quota_override INTEGER NOT NULL DEFAULT 0"},
	{"users", "admin_note", "ALTER TABLE users ADD COLUMN admin_note TEXT NOT NULL DEFAULT ''"},
	{"user_logs", "token_id", "ALTER TABLE user_logs ADD COLUMN token_id INTEGER NOT NULL DEFAULT 0"},
	{"api_tokens", "last_ip", "ALTER TABLE api_tokens ADD COLUMN last_ip TEXT NOT NULL DEFAULT ''"},
	// v20 Discord 頭像：登入／綁定時存 hash，顯示一律經伺服器代理（CSP 維持 img-src 'self'）。
	{"users", "discord_avatar", "ALTER TABLE users ADD COLUMN discord_avatar TEXT NOT NULL DEFAULT ''"},
	// v21 筆記投稿：使用者把自己的私人筆記標記為待審核，管理員採納後進共享層。
	{"agent_notes", "proposed_at", "ALTER TABLE agent_notes ADD COLUMN proposed_at TEXT NOT NULL DEFAULT ''"},
}

// 目前 schema 版本；v3 新增 fts_rowids（FTS5 rowid 對照表），
// v4 將 skills 唯一鍵由 name 改為 (name, kind, src_id)，
// v5 新增極限通關彙整（extreme_*）與健檢中心（checkup_*）資料表（定義於 schema.sql），
// v6 調整 checkup_cards：改存技能等級／昇華等級與滿等判定，
// v7 新增巴哈社群知識（forum_threads）與社群術語表（community_terms）資料表，
// v8 極限通關隊伍新增時光牌數（extreme_teams.time_cards），
// v9 新增隊伍技（team_skills，來源 tos-tools 社群資料），
// v10 隊伍技加版本（version／version_rank，檢索時現行版本優先）並新增 Agent 筆記（agent_notes），
// v11 多租戶：新增 users／api_tokens／sessions／invite_codes／recovery_codes／usage_daily／
// usage_ip_daily，agent_notes 加租戶欄位（user_id／origin_user_id／promoted_at）；
// v12 新增 passkeys（WebAuthn 無密碼登入憑證）；
// v13 新增 user_logs（使用者操作、IP 與 MCP 呼叫日誌）；
// v14 sessions 新增 last_seen_at（帳號中心顯示工作階段最後活動）；
// v15 新增 checkup_bindings（帳號中心健檢綁定；token 以 AES-256-GCM 密文保存）；
// v16 新增官方遊戲資料來源（official_config／official_tables／official_assets／
// official_diff_runs／official_diffs；定義於 schema.sql，不參與 wiki 查詢）；
// v17 official_tables 新增 state（ok|empty|excluded|missing|failed）與 index_rows，
// 讓索引中的空表、刻意排除表與已消失表在 official status 可見；
// v18 新增 checkup_card_copies（背包副本逐份保存；張數才算得準）；
// v19 Admin Console：新增 notifications／security_events／alert_rules／alert_events／
// ip_blocks／audit_digests／chat_feedback／chat_questions（定義於 schema.sql），
// users 加 plan／daily_quota_override／admin_note、user_logs 加 token_id、api_tokens 加 last_ip
// （實作於 columnMigrations），meta 種子 plan.free.daily=200、plan.pro.daily=3000、alert.enabled=1。
// v20 users 加 discord_avatar（Discord 頭像 hash；登入／綁定時更新，顯示經 /account/avatar
// 與 /admin/users/{id}/avatar 代理，瀏覽器不直連 Discord CDN）。
// v21 agent_notes 加 proposed_at：使用者投稿共用知識層的待審核標記（管理員於 /admin/notes
// 採納／退回；採納沿用 promote 機制，origin_user_id 記錄原擁有者、可還原）。
// v22 新增 forum_replies（巴哈討論串回文）：彙整串全頁收錄、其餘收第一頁；
// forum 的 FTS 文件擴充為標題＋第一樓＋回文（回文以卡片編號記載通關紀錄）。
const schemaVersion = 22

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

	_, err := d.sql.Exec(fmt.Sprintf(`INSERT INTO meta(key, value) VALUES('schema_version', '%d')
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, schemaVersion))
	return err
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

// Tx 在單一交易中執行 fn；fn 回傳錯誤即回滾。
func (d *DB) Tx(fn func(tx *sql.Tx) error) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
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
