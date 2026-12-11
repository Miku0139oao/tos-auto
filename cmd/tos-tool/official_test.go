package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func TestCmdOfficialUnknownSubcommand(t *testing.T) {
	if err := cmdOfficial([]string{"nope"}); err == nil || !strings.Contains(err.Error(), "未知 official 子命令") {
		t.Fatalf("未知子命令應回錯，got %v", err)
	}
	if err := cmdOfficial(nil); err == nil {
		t.Fatal("缺少子命令應回錯")
	}
}

func TestOfficialShowMissingTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	err = cmdOfficialShow([]string{"monsters", "--db", path})
	if err == nil || !strings.Contains(err.Error(), "尚未匯入") {
		t.Fatalf("未匯入的表應回可行動錯誤，got %v", err)
	}
}

func TestOfficialShowJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	row := make([]string, 85)
	row[0] = "1"
	row[3] = "1"
	row[4] = "1"
	raw := strings.Join(row, "|")
	err = d.ReplaceOfficialTable(
		db.OfficialTable{TableName: "monsters", Kind: "table", Rows: 1, Bytes: len(raw), Checksum: 9, SHA256: "s", Version: "v-test", FetchedAt: "t"},
		[]db.OfficialRow{{TableName: "monsters", Idx: 0, RowID: 1, Data: raw}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetOfficialConfig("version", "v-test"); err != nil {
		t.Fatal(err)
	}
	d.Close()

	out := captureStdout(t, func() error {
		return cmdOfficialShow([]string{"monsters", "--db", path, "--json", "--fields", "monsterId,attribute"})
	})
	var doc struct {
		Table     string `json:"table"`
		TotalRows int    `json:"total_rows"`
		Rows      []struct {
			RowID  int64          `json:"row_id"`
			Fields map[string]any `json:"fields"`
		} `json:"rows"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("輸出不是 JSON: %v\n%s", err, out)
	}
	if doc.Table != "monsters" || doc.TotalRows != 1 || len(doc.Rows) != 1 || doc.Rows[0].RowID != 1 {
		t.Fatalf("輸出內容不符: %+v", doc)
	}
	if doc.Rows[0].Fields["monsterId"] != "1" || doc.Rows[0].Fields["attribute"] != "1" {
		t.Fatalf("fields = %v", doc.Rows[0].Fields)
	}
	if _, ok := doc.Rows[0].Fields["racialType"]; ok {
		t.Fatalf("--fields 應過濾未指定欄位: %v", doc.Rows[0].Fields)
	}
}

func TestOfficialStatusJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetOfficialConfig("version", "v-test"); err != nil {
		t.Fatal(err)
	}
	d.Close()
	out := captureStdout(t, func() error {
		return cmdOfficialStatus([]string{"--db", path, "--json"})
	})
	var doc struct {
		TableCount int `json:"table_count"`
		Config     map[string]string
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("輸出不是 JSON: %v\n%s", err, out)
	}
	if doc.Config["version"] != "v-test" || doc.TableCount != 0 {
		t.Fatalf("status 輸出不符: %+v", doc)
	}
}

func TestFilterDiffs(t *testing.T) {
	diffs := []db.OfficialDiff{
		{Entity: "card", EntityID: "1", Field: "star", Severity: "error"},
		{Entity: "coverage", Field: "official_only", Severity: "info"},
		{Entity: "card", EntityID: "2", Field: "cost", Severity: "error"},
	}
	if got := filterDiffs(diffs, "error", "", "", 10, 0); len(got) != 2 {
		t.Fatalf("severity 過濾 = %d，want 2", len(got))
	}
	if got := filterDiffs(diffs, "", "", "", 1, 0); len(got) != 1 {
		t.Fatalf("limit = %d，want 1", len(got))
	}
	if got := filterDiffs(diffs, "info", "", "", 10, 0); len(got) != 1 || got[0].Severity != "info" {
		t.Fatalf("info 過濾 = %+v", got)
	}
	if got := filterDiffs(diffs, "", "card", "cost", 10, 0); len(got) != 1 || got[0].EntityID != "2" {
		t.Fatalf("entity/field 過濾 = %+v", got)
	}
	if got := filterDiffs(diffs, "", "", "", 10, 2); len(got) != 1 || got[0].Entity != "card" || got[0].EntityID != "2" {
		t.Fatalf("offset = %+v", got)
	}
}

func captureStdout(t *testing.T, fn func() error) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	callErr := fn()
	w.Close()
	os.Stdout = old
	out, readErr := io.ReadAll(r)
	r.Close()
	if callErr != nil {
		t.Fatalf("指令失敗: %v", callErr)
	}
	if readErr != nil {
		t.Fatalf("讀取輸出: %v", readErr)
	}
	return string(out)
}
