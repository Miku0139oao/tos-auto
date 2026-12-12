// Command tos-seed 以 v22 schema 建立（或沿用）目標資料庫，並從舊版資料庫
// 複製遊戲與論壇內容。
//
// 安全邊界（與 integration-spec 的「種子純度」一致）：
//   - 只複製遊戲／內容與論壇表：cards、skills、stages、stage_waves、tags、
//     card_tags、skill_tags、aliases、extreme_*、forum_threads、forum_replies、
//     community_terms、team_skills，以及 FTS（fts＋fts_rowids，直接複製資料列與
//     rowid 對照，不重新斷詞）。
//   - 絕不觸碰 meta／users／api_tokens／sessions／invite_codes／recovery_codes／
//     agent_notes／usage_daily／usage_ip_daily。
//   - 也不複製 checkup_players／checkup_cards（健檢個資，含 UID，不應上伺服器）。
//   - 也不複製 official_*（官方 gameAsset 原始資料屬可重抓內容、有再散布授權
//     疑慮；舊 v15 來源沒有這些表，複製會讓 seed 失敗。各部署由第一次 refresh
//     的 official 階段自行建立）。
//   - 來源資料庫以唯讀（PRAGMA query_only）開啟，不做 schema 遷移——舊種子
//     必須保持原樣，否則 serve 的種子純度檢查會失效。
//
// 用法：
//
//	tos-seed --from data/tos.db --to /srv/tos-ai/tos.db
//	tos-seed --from data/tos.db --to /srv/tos-ai/tos.db --json
//	tos-seed --from data/tos.db --to /srv/tos-ai/tos.db --skip-forum
//
// --skip-forum 用於「目標資料庫的論壇內容較新」的部署（例如遠端持續爬取、本機種子
// 較舊）：不複製 forum_threads／forum_replies／community_terms，fts 只替換非 forum
// 文件（以新 rowid 重插並重建 fts_rowids 對應），目標的論壇文章、回文與其 FTS
// 文件原樣保留。
//
// 每張表一個短交易（DELETE＋INSERT…SELECT），可重複執行（idempotent）。
// 執行前請先停止 tos-ai serve／tos-tool cron（serve 期間換表會讓查詢看到
// 換表中的半套內容）。執行後目標資料庫仍是「未 bootstrap」狀態：請接著
// 執行 `tos-tool admin bootstrap` 建立第一位管理員。
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// copyTables 是複製清單（依 schema.sql 中「遊戲／內容」與「論壇」區塊）。
// official_* 刻意不在清單內（見檔頭安全邊界）。fts 需保留原 rowid，另由
// copyColumns 特判；其餘表以 PRAGMA table_info 取欄位。
var copyTables = []string{
	"cards",
	"skills",
	"stages",
	"stage_waves",
	"tags",
	"skill_tags",
	"card_tags",
	"aliases",
	"extreme_threads",
	"extreme_tabs",
	"extreme_teams",
	"extreme_card_stats",
	"forum_threads",
	"forum_replies",
	"community_terms",
	"team_skills",
	"fts_rowids",
	"fts",
}

// ftsColumns 是 FTS5 虛擬資料表的複製欄位；rowid 需顯式寫入以保留
// fts_rowids 對照（檢索刪除依賴它做精準 rowid 定位）。
var ftsColumns = []string{"rowid", "kind", "ref_id", "ref_key", "name", "tokens"}

// TableResult 是單表複製結果。
type TableResult struct {
	Name string `json:"name"`
	Rows int64  `json:"rows"`
	Ms   int64  `json:"ms"`
}

// Summary 是一次 seed 的完整結果。
type Summary struct {
	From      string        `json:"from"`
	To        string        `json:"to"`
	Tables    []TableResult `json:"tables"`
	TotalRows int64         `json:"total_rows"`
	TotalMs   int64         `json:"total_ms"`
}

// skipForumTables 是 --skip-forum 時不複製的表：目標的論壇內容較新時保留目標
// （含回文；非跳過模式則連同 forum_replies 一起複製，否則 forum_threads 與
// FTS 都有回文、forum_replies 卻是空的，get 會誤報「回文尚未收錄」）。
var skipForumTables = map[string]bool{
	"forum_threads":   true,
	"forum_replies":   true,
	"community_terms": true,
}

// seed 執行複製。from 以唯讀開啟；to 由 db.Open 建立 v22 schema（WAL）。
// skipForum 為 true 時保留目標的論壇內容（forum_threads／community_terms／
// forum 的 FTS 文件與 rowid 對應），只替換非 forum 的 FTS 文件。
func seed(ctx context.Context, from, to string, skipForum bool) (Summary, error) {
	var sum Summary
	sum.From, sum.To = from, to

	fromAbs, err := filepath.Abs(from)
	if err != nil {
		return sum, fmt.Errorf("解析 --from 路徑: %w", err)
	}
	toAbs, err := filepath.Abs(to)
	if err != nil {
		return sum, fmt.Errorf("解析 --to 路徑: %w", err)
	}
	if strings.EqualFold(filepath.Clean(fromAbs), filepath.Clean(toAbs)) {
		return sum, fmt.Errorf("--from 與 --to 是同一個檔案（%s）；種子必須寫入新資料庫", fromAbs)
	}
	// 字串比對擋不住硬連結／符號連結：以 os.SameFile 再確認一次
	// （目標尚不存在時無從比對，交由後續流程建立）。
	if fromInfo, err := os.Stat(fromAbs); err == nil {
		if toInfo, err := os.Stat(toAbs); err == nil && os.SameFile(fromInfo, toInfo) {
			return sum, fmt.Errorf("--from 與 --to 指向同一個檔案（硬連結或符號連結）；種子必須寫入新資料庫")
		}
	}
	// 目標正被 refresh 寫入時拒絕執行（鎖檔與 refresh 預設 LockPath 相同）。
	if _, err := os.Stat(toAbs + ".refresh.lock"); err == nil {
		return sum, fmt.Errorf("偵測到 refresh 鎖（%s.refresh.lock）：請先停止 tos-tool cron／refresh 再執行 seed", toAbs)
	}

	// 來源：唯讀、不套 schema、不遷移——必須保留 v10 種子原樣。
	old, err := db.OpenQuery(fromAbs)
	if err != nil {
		return sum, fmt.Errorf("開啟來源資料庫: %w", err)
	}
	defer old.Close()

	var fromVer string
	_ = old.SQL().QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&fromVer)
	if fromVer == "" {
		return sum, fmt.Errorf("來源資料庫缺少 meta.schema_version，看起來不是 tos-auto 資料庫")
	}
	fromVerNum, err := strconv.Atoi(fromVer)
	if err != nil || fromVerNum > 22 {
		return sum, fmt.Errorf("來源 schema_version=%q 無法解析或比此工具支援的 22 新", fromVer)
	}
	// forum_replies 是 v22 才新增的表：較舊的來源（例如 v10 純淨種子）
	// 沒有它，非 --skip-forum 模式也視為可選，不阻擋既有部署流程。
	tables := make([]string, 0, len(copyTables))
	for _, table := range copyTables {
		if table == "forum_replies" && fromVerNum < 22 {
			continue
		}
		tables = append(tables, table)
	}

	// 確認來源具備全部待複製的表。
	for _, table := range tables {
		if skipForum && (skipForumTables[table] || table == "fts_rowids") {
			continue
		}
		var n int
		if err := old.SQL().QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n); err != nil {
			return sum, fmt.Errorf("檢查來源表 %s: %w", table, err)
		}
		if n == 0 {
			return sum, fmt.Errorf("來源資料庫缺少表 %s", table)
		}
	}

	// 目標：db.Open 會套用 v22 schema 並寫入 schema_version=22。
	target, err := db.Open(toAbs)
	if err != nil {
		return sum, fmt.Errorf("開啟目標資料庫: %w", err)
	}
	defer target.Close()

	var users int
	if err := target.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		return sum, fmt.Errorf("檢查目標 users: %w", err)
	}
	if users > 0 {
		fmt.Fprintf(os.Stderr, "注意：目標資料庫已有 %d 位使用者；seed 只替換內容表，不動帳號與筆記。\n", users)
	}

	// ATTACH 來源為 old；優先以 URI 唯讀模式附掛（路徑經百分比編碼，
	// %、#、? 等字元不會破壞 URI），不支援時退回一般路徑（僅 SELECT，
	// 來源不會被寫入）。
	conn, err := target.SQL().Conn(ctx)
	if err != nil {
		return sum, fmt.Errorf("取得目標連線: %w", err)
	}
	defer conn.Close()

	slash := filepath.ToSlash(fromAbs)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash // Windows：C:/x → /C:/x，SQLite 才視為絕對路徑
	}
	oldURI := (&url.URL{Scheme: "file", Path: slash}).String() + "?mode=ro"
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS old`, oldURI); err != nil {
		if _, err2 := conn.ExecContext(ctx, `ATTACH DATABASE ? AS old`, filepath.ToSlash(fromAbs)); err2 != nil {
			return sum, fmt.Errorf("ATTACH 來源資料庫: %v（URI 模式: %v）", err2, err)
		}
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `DETACH DATABASE old`)
	}()

	// 兩階段：先驗證「所有」表的欄位，任何缺漏都在第一次 DELETE 之前失敗，
	// 避免前幾張表已清空、後面才發現來源不對的半殘目標。
	type tablePlan struct {
		table string
		cols  []string
	}
	plans := make([]tablePlan, 0, len(tables))
	for _, table := range tables {
		// --skip-forum：論壇表與整張 fts／fts_rowids 不走一般整表複製，
		// fts 由 copyFTSWithoutForum 只換非 forum 文件。
		if skipForum && (skipForumTables[table] || table == "fts" || table == "fts_rowids") {
			continue
		}
		cols, err := copyColumns(ctx, conn, table)
		if err != nil {
			return sum, err
		}
		// 來源必須具備相同欄位（v11 未變動遊戲／論壇表結構；缺欄即代表來源不對）。
		oldCols, err := tableColumns(ctx, conn, "old", table)
		if err != nil {
			return sum, err
		}
		if table == "fts" {
			// rowid 是 FTS5 的隱含欄位，PRAGMA table_info 不會列出。
			oldCols = append(oldCols, "rowid")
		}
		if missing := missingColumns(cols, oldCols); len(missing) > 0 {
			return sum, fmt.Errorf("來源表 %s 缺少欄位 %s", table, strings.Join(missing, ", "))
		}
		plans = append(plans, tablePlan{table: table, cols: cols})
	}

	start := time.Now()
	for _, p := range plans {
		tableStart := time.Now()
		if err := copyTable(ctx, conn, p.table, p.cols); err != nil {
			return sum, err
		}
		var rows int64
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM main.`+p.table).Scan(&rows); err != nil {
			return sum, fmt.Errorf("統計 %s: %w", p.table, err)
		}
		res := TableResult{Name: p.table, Rows: rows, Ms: time.Since(tableStart).Milliseconds()}
		sum.Tables = append(sum.Tables, res)
		sum.TotalRows += rows
	}
	if skipForum {
		ftsStart := time.Now()
		if err := copyFTSWithoutForum(ctx, conn); err != nil {
			return sum, err
		}
		var rows int64
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM main.fts WHERE kind != 'forum'`).Scan(&rows); err != nil {
			return sum, fmt.Errorf("統計 fts: %w", err)
		}
		sum.Tables = append(sum.Tables, TableResult{Name: "fts", Rows: rows, Ms: time.Since(ftsStart).Milliseconds()})
		sum.TotalRows += rows
	}
	sum.TotalMs = time.Since(start).Milliseconds()
	return sum, nil
}

// copyFTSWithoutForum 以來源的非 forum 文件替換目標的對應文件（目標的 forum
// 文件與其 rowid 對應原樣保留）。插入時不帶 rowid，由 FTS5 重新配號，避免與
// 目標既有 forum 文件的 rowid 衝突；fts_rowids 由新寫入的列重建。
func copyFTSWithoutForum(ctx context.Context, conn *sql.Conn) error {
	stmts := []string{
		`BEGIN IMMEDIATE`,
		`DELETE FROM main.fts WHERE kind != 'forum'`,
		`DELETE FROM main.fts_rowids WHERE kind != 'forum'`,
		`INSERT INTO main.fts(kind, ref_id, ref_key, name, tokens)
			SELECT kind, ref_id, ref_key, name, tokens FROM old.fts WHERE kind != 'forum'`,
		`INSERT INTO main.fts_rowids(kind, ref_id, fts_rowid)
			SELECT kind, ref_id, rowid FROM main.fts WHERE kind != 'forum'`,
		`COMMIT`,
	}
	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			if !strings.HasPrefix(stmt, `BEGIN`) {
				_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
			}
			return fmt.Errorf("複製 fts（非 forum）: %w", err)
		}
	}
	return nil
}

// copyColumns 回傳要複製的欄位；fts 需含 rowid，其餘取目標表全部欄位。
func copyColumns(ctx context.Context, conn *sql.Conn, table string) ([]string, error) {
	if table == "fts" {
		return ftsColumns, nil
	}
	return tableColumns(ctx, conn, "main", table)
}

// tableColumns 以 PRAGMA schema.table_info 取得欄位名（順序即 schema 定義順序）。
// table 皆為程式內常數，可安全拼接。
func tableColumns(ctx context.Context, conn *sql.Conn, schemaName, table string) ([]string, error) {
	q := "PRAGMA " + schemaName + `.table_info(` + table + `)`
	rows, err := conn.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("讀取 %s.%s 欄位: %w", schemaName, table, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var (
			cid     int
			name    string
			ctype   string
			notnull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return nil, fmt.Errorf("掃描 %s.%s 欄位: %w", schemaName, table, err)
		}
		cols = append(cols, name)
	}
	return cols, rows.Err()
}

func missingColumns(want, have []string) []string {
	set := make(map[string]bool, len(have))
	for _, c := range have {
		set[c] = true
	}
	var missing []string
	for _, c := range want {
		if !set[c] {
			missing = append(missing, c)
		}
	}
	return missing
}

// copyTable 在單一短交易中替換一張表：DELETE 全部列，再 INSERT…SELECT。
func copyTable(ctx context.Context, conn *sql.Conn, table string, cols []string) (err error) {
	list := strings.Join(cols, ", ")
	stmts := []string{
		`BEGIN IMMEDIATE`,
		`DELETE FROM main.` + table,
		`INSERT INTO main.` + table + `(` + list + `) SELECT ` + list + ` FROM old.` + table,
		`COMMIT`,
	}
	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			if strings.HasPrefix(stmt, `BEGIN`) == false {
				_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
			}
			return fmt.Errorf("複製 %s: %w", table, err)
		}
	}
	return nil
}

func main() {
	var (
		from      = flag.String("from", "data/tos.db", "來源（舊版）資料庫路徑")
		to        = flag.String("to", "", "目標（v22）資料庫路徑，必填")
		skipForum = flag.Bool("skip-forum", false, "不複製論壇內容（保留目標的 forum_threads／community_terms 與 forum 的 FTS 文件）")
		jsonOut   = flag.Bool("json", false, "以 JSON 輸出結果摘要")
	)
	flag.Parse()

	if strings.TrimSpace(*to) == "" {
		fmt.Fprintln(os.Stderr, "缺少 --to：請指定目標資料庫路徑")
		os.Exit(2)
	}

	sum, err := seed(context.Background(), *from, *to, *skipForum)
	if err != nil {
		fmt.Fprintln(os.Stderr, "seed 失敗:", err)
		os.Exit(1)
	}

	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(sum); err != nil {
			fmt.Fprintln(os.Stderr, "輸出 JSON:", err)
			os.Exit(1)
		}
		return
	}

	fmt.Printf("seed 完成：%s → %s\n", sum.From, sum.To)
	for _, t := range sum.Tables {
		fmt.Printf("  %-20s %8d 列  %5d ms\n", t.Name, t.Rows, t.Ms)
	}
	fmt.Printf("  共 %d 表 %d 列，耗時 %d ms\n", len(sum.Tables), sum.TotalRows, sum.TotalMs)
	fmt.Println("提醒：目標資料庫尚未 bootstrap；接著執行 tos-tool admin bootstrap 建立第一位管理員。")
}
