package official

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func openTestDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("開啟測試 DB: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func changedTable(name, payload string) TableResult {
	return TableResult{
		Name: name, Kind: "table", Rows: len(mustRowsForPayload(payload)),
		Bytes: len(payload), SHA256: sha256Hex([]byte(payload)), Checksum: 7,
		Changed: true, Payload: []byte(payload),
	}
}

func mustRowsForPayload(payload string) []string {
	rows, err := parseDataPayload([]byte(payload))
	if err != nil {
		panic(err)
	}
	return rows
}

func TestImportSnapshot(t *testing.T) {
	d := openTestDB(t)
	res := &FetchResult{
		Version: "v-test", VersionKey: "vk", IndexSHA256: "idx",
		IndexURL: "https://example/index", AssetKeyFP: "sha256:abc",
		Tables: []TableResult{
			changedTable("monsters", `{"data":["`+monsterRow85()+`"]}`),
			changedTable("normalSkills", `{"data":["80|5|14|10|0|0|0"]}`),
		},
	}
	stats, err := Import(context.Background(), d, res, t.Logf)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if stats.TablesChanged != 2 || stats.Rows != 2 || stats.Partial {
		t.Fatalf("stats = %+v", stats)
	}
	if v, ok, _ := d.GetOfficialConfig("import_status"); !ok || v != "ok" {
		t.Fatalf("import_status = %q ok=%v", v, ok)
	}
	if v, ok, _ := d.GetOfficialConfig("imported_at"); !ok || v == "" {
		t.Fatal("imported_at 未寫入")
	}
	if v, ok, _ := d.GetOfficialConfig("version"); !ok || v != "v-test" {
		t.Fatalf("version = %q", v)
	}
	if v, ok, _ := d.GetMeta("official_imported_at"); !ok || v == "" {
		t.Fatal("meta.official_imported_at 未寫入")
	}
}

func TestImportPartialPreservesOld(t *testing.T) {
	d := openTestDB(t)
	old := db.OfficialTable{TableName: "extraTable", Kind: "table", Rows: 1, Bytes: 5, SHA256: "oldsha", Checksum: 1, Version: "v-old", FetchedAt: "t0"}
	oldRows := []db.OfficialRow{{TableName: "extraTable", Idx: 0, RowID: 1, Data: "old|row"}}
	if err := d.ReplaceOfficialTable(old, oldRows); err != nil {
		t.Fatal(err)
	}
	res := &FetchResult{
		Version: "v-new",
		Tables: []TableResult{
			{Name: "extraTable", Kind: "table", Checksum: 2, Err: errors.New("下載失敗")},
			changedTable("normalSkills", `{"data":["80|5|14|10|0|0|0"]}`),
		},
	}
	stats, err := Import(context.Background(), d, res, t.Logf)
	if err != nil {
		t.Fatalf("非必要表失敗不應讓 Import 回錯: %v", err)
	}
	if !stats.Partial || stats.TablesFailed != 1 || stats.TablesChanged != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	rows, err := d.OfficialRowData("extraTable")
	if err != nil || len(rows) != 1 || rows[0] != "old|row" {
		t.Fatalf("舊資料應保留，got %v（err=%v）", rows, err)
	}
	meta, _, err := d.OfficialTableByName("extraTable")
	if err != nil || meta.LastError == "" {
		t.Fatalf("last_error 應記錄，got %+v（err=%v）", meta, err)
	}
	if v, ok, _ := d.GetOfficialConfig("import_status"); !ok || v != "partial" {
		t.Fatalf("import_status = %q", v)
	}
}

func TestImportTouchKeepsRows(t *testing.T) {
	d := openTestDB(t)
	old := db.OfficialTable{TableName: "monsters", Kind: "table", Rows: 1, Bytes: 5, SHA256: "same", Checksum: 3, Version: "v-old", FetchedAt: "t0", LastError: "之前的錯誤"}
	if err := d.ReplaceOfficialTable(old, []db.OfficialRow{{TableName: "monsters", Idx: 0, RowID: 1, Data: "keep|me"}}); err != nil {
		t.Fatal(err)
	}
	res := &FetchResult{
		Version: "v-test",
		Tables: []TableResult{{
			Name: "monsters", Kind: "table", Rows: 1, Bytes: 5, SHA256: "same", Checksum: 3,
			Changed: false,
		}},
	}
	stats, err := Import(context.Background(), d, res, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TablesSkipped != 1 || stats.Rows != 0 {
		t.Fatalf("stats = %+v", stats)
	}
	rows, _ := d.OfficialRowData("monsters")
	if len(rows) != 1 || rows[0] != "keep|me" {
		t.Fatalf("列不應被重寫，got %v", rows)
	}
	meta, _, _ := d.OfficialTableByName("monsters")
	if meta.FetchedAt == "t0" || meta.LastError != "" {
		t.Fatalf("狀態應更新且清 last_error: %+v", meta)
	}
}

func TestImportRequiredFailure(t *testing.T) {
	d := openTestDB(t)
	res := &FetchResult{
		Version: "v-test",
		Tables: []TableResult{
			{Name: "monsters", Kind: "table", Err: errors.New("壞資料")},
		},
	}
	_, err := Import(context.Background(), d, res, t.Logf)
	if err == nil || !strings.Contains(err.Error(), "monsters") {
		t.Fatalf("必要表失敗應回錯，got %v", err)
	}
	if v, ok, _ := d.GetOfficialConfig("import_status"); !ok || v != "failed" {
		t.Fatalf("import_status = %q", v)
	}
	if v, ok, _ := d.GetOfficialConfig("last_error"); !ok || v == "" {
		t.Fatal("last_error 應寫入")
	}
	if _, ok, _ := d.GetMeta("official_imported_at"); ok {
		t.Fatal("失敗時不應寫入 meta.official_imported_at")
	}
}

func TestImportUnchangedOnlyUpdatesConfig(t *testing.T) {
	d := openTestDB(t)
	old := db.OfficialTable{TableName: "monsters", Kind: "table", Rows: 1, Bytes: 5, SHA256: "sha", Checksum: 3, Version: "v-old", FetchedAt: "t0"}
	if err := d.ReplaceOfficialTable(old, []db.OfficialRow{{TableName: "monsters", Idx: 0, RowID: 1, Data: "keep|me"}}); err != nil {
		t.Fatal(err)
	}
	if err := d.SetOfficialConfig("imported_at", "imported-before"); err != nil {
		t.Fatal(err)
	}
	res := &FetchResult{Version: "v-test", VersionKey: "vk", IndexSHA256: "idx", Unchanged: true}
	stats, err := Import(context.Background(), d, res, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Rows != 0 {
		t.Fatalf("stats = %+v", stats)
	}
	if v, _, _ := d.GetOfficialConfig("imported_at"); v != "imported-before" {
		t.Fatalf("Unchanged 不應更新 imported_at，got %q", v)
	}
	if v, _, _ := d.GetOfficialConfig("index_sha256"); v != "idx" {
		t.Fatalf("index_sha256 = %q", v)
	}
	rows, _ := d.OfficialRowData("monsters")
	if len(rows) != 1 || rows[0] != "keep|me" {
		t.Fatalf("Unchanged 不應改動資料列，got %v", rows)
	}
}

// 空表要清掉舊列、missing 要保留舊列並標記、excluded 只記中繼資料──
// 這三者過去完全不會出現在 official_tables，status 看不到。
func TestImportStatesEmptyMissingExcluded(t *testing.T) {
	d := openTestDB(t)
	if err := d.ReplaceOfficialTable(
		db.OfficialTable{TableName: "eventTable", Kind: "table", Rows: 3, Checksum: 1, SHA256: "e", Version: "v1"},
		officialRows("eventTable", []string{"1|a", "2|b", "3|c"})); err != nil {
		t.Fatal(err)
	}
	if err := d.ReplaceOfficialTable(
		db.OfficialTable{TableName: "goneTable", Kind: "table", Rows: 2, Checksum: 2, SHA256: "g", Version: "v1"},
		officialRows("goneTable", []string{"x|1", "y|2"})); err != nil {
		t.Fatal(err)
	}
	res := &FetchResult{
		Version: "v2", VersionKey: "vk2", IndexSHA256: "idx2", IndexTables: 5,
		Tables: []TableResult{
			{Name: "eventTable", Kind: "table", State: TableStateEmpty, Changed: true, Checksum: 9},
			{Name: "goneTable", Kind: "table", State: TableStateMissing, Rows: 2, Checksum: 2, SHA256: "g"},
			{Name: "patchInfo@ios", Kind: "asset", State: TableStateExcluded, IndexRows: 33232, Checksum: 3},
		},
	}
	stats, err := Import(context.Background(), d, res, t.Logf)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if stats.TablesEmpty != 1 || stats.TablesMissing != 1 || stats.TablesExcluded != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	if v, ok, _ := d.GetOfficialConfig("index_tables"); !ok || v != "5" {
		t.Fatalf("index_tables = %q ok=%v", v, ok)
	}
	// 空表：舊列必須清掉。
	ev, ok, err := d.OfficialTableByName("eventTable")
	if err != nil || !ok || ev.State != db.OfficialStateEmpty || ev.Rows != 0 {
		t.Fatalf("eventTable = %+v ok=%v err=%v", ev, ok, err)
	}
	if rows, _ := d.OfficialRowData("eventTable"); len(rows) != 0 {
		t.Fatalf("eventTable 舊列未清：%v", rows)
	}
	// missing：保留舊資料但標記。
	gone, ok, err := d.OfficialTableByName("goneTable")
	if err != nil || !ok || gone.State != db.OfficialStateMissing || gone.Rows != 2 {
		t.Fatalf("goneTable = %+v ok=%v err=%v", gone, ok, err)
	}
	if rows, _ := d.OfficialRowData("goneTable"); len(rows) != 2 {
		t.Fatalf("goneTable 舊資料不應刪除：%v", rows)
	}
	// excluded：只有中繼資料。
	ios, ok, err := d.OfficialTableByName("patchInfo@ios")
	if err != nil || !ok || ios.State != db.OfficialStateExcluded || ios.IndexRows != 33232 || ios.Kind != "asset" {
		t.Fatalf("patchInfo@ios = %+v ok=%v err=%v", ios, ok, err)
	}
	if rows, _ := d.OfficialRowData("patchInfo@ios"); len(rows) != 0 {
		t.Fatalf("excluded 表不應有資料列：%v", rows)
	}
}
