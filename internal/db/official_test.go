package db

import (
	"path/filepath"
	"strconv"
	"testing"
)

func TestReplaceOfficialTableRoundTrip(t *testing.T) {
	d := testDB(t)
	meta := OfficialTable{
		TableName: "monsters", Kind: "table", Rows: 2, Bytes: 100, Checksum: 42,
		SHA256: "abc", Version: "v1", FetchedAt: "2026-12-01T00:00:00Z", LastError: "舊錯誤",
	}
	rows := []OfficialRow{
		{TableName: "monsters", Idx: 0, RowID: 1, Data: "1|水"},
		{TableName: "monsters", Idx: 1, RowID: 2, Data: "2|火"},
	}
	if err := d.ReplaceOfficialTable(meta, rows); err != nil {
		t.Fatalf("ReplaceOfficialTable: %v", err)
	}
	got, err := d.OfficialRowData("monsters")
	if err != nil || len(got) != 2 || got[0] != "1|水" || got[1] != "2|火" {
		t.Fatalf("Rows = %v（err=%v）", got, err)
	}
	table, ok, err := d.OfficialTableByName("monsters")
	if err != nil || !ok {
		t.Fatalf("OfficialTableByName ok=%v err=%v", ok, err)
	}
	if table.Rows != 2 || table.Checksum != 42 || table.LastError != "" {
		t.Fatalf("狀態 = %+v（LastError 應被清空）", table)
	}

	// 同表重匯：舊列必須消失（只留最新快照），idx 可重複使用。
	meta.Rows, meta.Checksum = 1, 43
	if err := d.ReplaceOfficialTable(meta, []OfficialRow{{TableName: "monsters", Idx: 0, RowID: 9, Data: "9|暗"}}); err != nil {
		t.Fatal(err)
	}
	got, _ = d.OfficialRowData("monsters")
	if len(got) != 1 || got[0] != "9|暗" {
		t.Fatalf("重匯後 Rows = %v", got)
	}
}

func TestOfficialRowsFilterAndLimit(t *testing.T) {
	d := testDB(t)
	rows := make([]OfficialRow, 12)
	for i := range rows {
		rows[i] = OfficialRow{TableName: "monsters", Idx: i, RowID: int64(i % 3), Data: strconv.Itoa(i)}
	}
	if err := d.ReplaceOfficialTable(OfficialTable{TableName: "monsters", Rows: len(rows)}, rows); err != nil {
		t.Fatal(err)
	}
	// limit<=0 → 10；上限 1000。
	got, err := d.OfficialRows("monsters", 0, 0, 0)
	if err != nil || len(got) != 10 {
		t.Fatalf("預設 limit = %d（err=%v），want 10", len(got), err)
	}
	got, _ = d.OfficialRows("monsters", 0, 999, 0)
	if len(got) != 12 {
		t.Fatalf("limit 上限 = %d，want 12（總列數）", len(got))
	}
	got, _ = d.OfficialRows("monsters", 1, 50, 0)
	if len(got) == 0 {
		t.Fatal("row_id 過濾不應為空")
	}
	for _, r := range got {
		if r.RowID != 1 {
			t.Fatalf("row_id 過濾失效：%+v", r)
		}
	}
	// offset 分頁：跳過前 5 列後 idx 應從 5 開始。
	got, _ = d.OfficialRows("monsters", 0, 3, 5)
	if len(got) != 3 || got[0].Idx != 5 {
		t.Fatalf("offset 分頁 = %+v", got)
	}
	// 其他表不得混入。
	got, _ = d.OfficialRows("normalSkills", 0, 10, 0)
	if len(got) != 0 {
		t.Fatalf("不應讀到其他表：%v", got)
	}
}

func TestOfficialKnownState(t *testing.T) {
	d := testDB(t)
	if err := d.SetOfficialConfig("index_sha256", "idx"); err != nil {
		t.Fatal(err)
	}
	if err := d.ReplaceOfficialTable(OfficialTable{TableName: "monsters", Checksum: 5, SHA256: "m"}, nil); err != nil {
		t.Fatal(err)
	}
	known, err := d.OfficialKnownState()
	if err != nil {
		t.Fatal(err)
	}
	if known.IndexSHA256 != "idx" {
		t.Fatalf("IndexSHA256 = %q", known.IndexSHA256)
	}
	if fp, ok := known.Tables["monsters"]; !ok || fp.Checksum != 5 || fp.SHA256 != "m" {
		t.Fatalf("monsters 指紋 = %+v ok=%v", fp, ok)
	}
}

func TestOfficialConfigRoundTrip(t *testing.T) {
	d := testDB(t)
	if v, ok, err := d.GetOfficialConfig("version"); err != nil || ok || v != "" {
		t.Fatalf("未設定時 = %q ok=%v err=%v", v, ok, err)
	}
	if err := d.SetOfficialConfig("version", "2026.701"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetOfficialConfig("version", "2026.702"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := d.GetOfficialConfig("version"); err != nil || !ok || v != "2026.702" {
		t.Fatalf("覆寫後 = %q ok=%v err=%v", v, ok, err)
	}
	all, err := d.OfficialConfigAll()
	if err != nil || all["version"] != "2026.702" {
		t.Fatalf("OfficialConfigAll = %v（err=%v）", all, err)
	}
	// updated_at 應有值（RFC3339）。
	var updated string
	if err := d.SQL().QueryRow(`SELECT updated_at FROM official_config WHERE key='version'`).Scan(&updated); err != nil || updated == "" {
		t.Fatalf("updated_at = %q（err=%v）", updated, err)
	}
}

func TestOfficialDiffHistory(t *testing.T) {
	d := testDB(t)
	runID, err := d.InsertOfficialDiffRun(OfficialDiffRun{
		StartedAt: "t0", FinishedAt: "t1", OfficialVersion: "v", WikiStamp: "w",
		CardsChecked: 2, OfficialCards: 3, WikiCards: 4, Errors: 1, Infos: 2, Status: "ok",
	})
	if err != nil {
		t.Fatal(err)
	}
	diffs := []OfficialDiff{
		{Entity: "card", EntityID: "1", Field: "star", Severity: "error", OfficialValue: "3", WikiValue: "2"},
		{Entity: "coverage", EntityID: "", Field: "official_only", Severity: "info", OfficialValue: "1"},
	}
	if err := d.InsertOfficialDiffs(runID, diffs); err != nil {
		t.Fatal(err)
	}
	runs, err := d.OfficialDiffRuns(10)
	if err != nil || len(runs) != 1 || runs[0].ID != runID || runs[0].Errors != 1 {
		t.Fatalf("Runs = %+v（err=%v）", runs, err)
	}
	got, err := d.OfficialDiffs(runID)
	if err != nil || len(got) != 2 {
		t.Fatalf("Diffs = %d（err=%v）", len(got), err)
	}
	if got[0].Severity != "error" {
		t.Fatalf("error 應排在最前：%+v", got)
	}
	run, ok, err := d.OfficialDiffRunByID(runID)
	if err != nil || !ok || run.WikiStamp != "w" {
		t.Fatalf("RunByID = %+v（ok=%v err=%v）", run, ok, err)
	}
	if _, ok, _ := d.OfficialDiffRunByID(runID + 100); ok {
		t.Fatal("不存在的 run 應回 ok=false")
	}
}

func TestOfficialSchemaVersion(t *testing.T) {
	d := testDB(t)
	var v string
	if err := d.SQL().QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if want := strconv.Itoa(schemaVersion); v != want {
		t.Fatalf("schema_version = %q，want %q", v, want)
	}
	// official_tables 必須有 state／index_rows 欄位（空表／排除／missing 可見性）。
	for _, col := range []string{"kind", "state", "index_rows"} {
		var n int
		if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM pragma_table_info('official_tables') WHERE name=?`, col).Scan(&n); err != nil || n != 1 {
			t.Fatalf("official_tables.%s 欄位不存在（n=%d err=%v）", col, n, err)
		}
	}
}

func TestMigrateOldDBToOfficialSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.SQL().Exec(`UPDATE meta SET value = '15' WHERE key = 'schema_version'`); err != nil {
		t.Fatal(err)
	}
	// 模擬舊庫沒有 official 表：先刪掉（SQLite 支援 DROP TABLE）。
	for _, table := range []string{"official_diffs", "official_diff_runs", "official_assets", "official_tables", "official_config"} {
		if _, err := d.SQL().Exec(`DROP TABLE ` + table); err != nil {
			t.Fatalf("DROP %s: %v", table, err)
		}
	}
	d.Close()

	d2, err := Open(path)
	if err != nil {
		t.Fatalf("重開舊庫: %v", err)
	}
	defer d2.Close()
	var v string
	if err := d2.SQL().QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&v); err != nil || v != strconv.Itoa(schemaVersion) {
		t.Fatalf("升級後 schema_version = %q（err=%v）", v, err)
	}
	for _, table := range []string{"official_config", "official_tables", "official_assets", "official_diff_runs", "official_diffs"} {
		var n int
		if err := d2.SQL().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("升級後缺少表 %s（n=%d err=%v）", table, n, err)
		}
	}
}

// v16 → v17：既有 official_tables（沒有 state／index_rows）需以 ALTER 補欄，
// 舊資料列預設 state='ok'、index_rows=-1。
func TestMigrateOfficialTablesAddsStateColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v16.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`DROP TABLE official_tables`,
		`CREATE TABLE official_tables (
		   table_name TEXT PRIMARY KEY,
		   kind       TEXT NOT NULL DEFAULT 'table',
		   rows       INTEGER NOT NULL DEFAULT 0,
		   bytes      INTEGER NOT NULL DEFAULT 0,
		   checksum   INTEGER NOT NULL DEFAULT 0,
		   sha256     TEXT NOT NULL DEFAULT '',
		   version    TEXT NOT NULL DEFAULT '',
		   fetched_at TEXT NOT NULL DEFAULT '',
		   skipped_at TEXT NOT NULL DEFAULT '',
		   last_error TEXT NOT NULL DEFAULT '')`,
		`INSERT INTO official_tables(table_name, rows) VALUES('monsters', 2)`,
		`UPDATE meta SET value = '16' WHERE key = 'schema_version'`,
	} {
		if _, err := d.SQL().Exec(stmt); err != nil {
			t.Fatalf("準備 v16 庫 %q: %v", stmt, err)
		}
	}
	d.Close()

	d2, err := Open(path)
	if err != nil {
		t.Fatalf("重開 v16 庫: %v", err)
	}
	defer d2.Close()
	tbl, ok, err := d2.OfficialTableByName("monsters")
	if err != nil || !ok {
		t.Fatalf("讀取 monsters: ok=%v err=%v", ok, err)
	}
	if tbl.State != OfficialStateOK || tbl.IndexRows != -1 || tbl.Rows != 2 {
		t.Fatalf("遷移後 monsters = %+v，want state=ok index_rows=-1 rows=2", tbl)
	}
	var v string
	if err := d2.SQL().QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&v); err != nil || v != strconv.Itoa(schemaVersion) {
		t.Fatalf("schema_version = %q（err=%v）", v, err)
	}
}

func TestPruneOfficialDiffRuns(t *testing.T) {
	d := testDB(t)
	var ids []int64
	for i := 0; i < 5; i++ {
		id, err := d.InsertOfficialDiffRun(OfficialDiffRun{StartedAt: "t", FinishedAt: "t", Status: "ok"})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.InsertOfficialDiffs(id, []OfficialDiff{{Entity: "card", EntityID: "1", Field: "star", Severity: "error"}}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := d.PruneOfficialDiffRuns(2); err != nil {
		t.Fatal(err)
	}
	runs, err := d.OfficialDiffRuns(10)
	if err != nil || len(runs) != 2 || runs[0].ID != ids[4] || runs[1].ID != ids[3] {
		t.Fatalf("Prune 後 runs = %+v（err=%v）", runs, err)
	}
	var n int
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM official_diffs`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("Prune 後 diffs = %d（err=%v），want 2", n, err)
	}
}
