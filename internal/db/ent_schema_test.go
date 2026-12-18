package db

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"github.com/Miku0139oao/tos-auto/internal/db/ent"
)

// entTables 是已交給 ent 管理 CRUD 的表；每一張都必須與 schema.sql 的 DDL 等價。
// 新增 ent 實體時把表名加進來，這個測試就會接手守護兩邊的一致性。
var entTables = []string{"forum_threads", "community_terms"}

// TestEntSchemaMatchesSQL 守護 ent schema 與 schema.sql 的 DDL 等價性：
// ent 對空資料庫建表後，以 PRAGMA 逐欄（名稱、型別、NOT NULL、預設值、主鍵）
// 與逐索引和 schema.sql 建出的表比對。只改一邊時本測試會失敗並印出差異。
func TestEntSchemaMatchesSQL(t *testing.T) {
	ctx := context.Background()
	sqlDB := openMemDB(t, "ddl_schema_sql")
	if _, err := sqlDB.Exec(schemaSQL); err != nil {
		t.Fatalf("套用 schema.sql: %v", err)
	}
	entDB := openMemDB(t, "ddl_ent")
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, entDB)))
	defer client.Close()
	if err := client.Schema.Create(ctx); err != nil {
		t.Fatalf("ent 建表: %v", err)
	}
	for _, table := range entTables {
		want := tableShape(t, sqlDB, table)
		got := tableShape(t, entDB, table)
		if want == got {
			continue
		}
		wantLines := strings.Split(want, "\n")
		gotLines := strings.Split(got, "\n")
		for i := 0; i < len(wantLines) || i < len(gotLines); i++ {
			var w, g string
			if i < len(wantLines) {
				w = wantLines[i]
			}
			if i < len(gotLines) {
				g = gotLines[i]
			}
			if w != g {
				t.Errorf("%s 第 %d 行不一致:\n  schema.sql: %s\n  ent:        %s", table, i, w, g)
			}
		}
	}
}

// openMemDB 開一個具名記憶體資料庫；MaxOpenConns(1) 保證同池共用同一條記憶體連線。
// _fk=1 只為滿足 ent Schema.Create 對 SQLite 連線字串的檢查（本測試專用，
// 正式路徑的 DDL 一律由 schema.sql 管理，不會呼叫 ent 的 migration）。
func openMemDB(t *testing.T, name string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+name+"?mode=memory&cache=shared&_fk=1")
	if err != nil {
		t.Fatalf("開啟記憶體資料庫: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

// tableShape 把一張表的欄位與索引攤平成可比較的文字（欄位依 cid、索引依名稱排序）。
func tableShape(t *testing.T, db *sql.DB, table string) string {
	t.Helper()
	var b strings.Builder
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		t.Fatalf("PRAGMA table_info(%s): %v", table, err)
	}
	defer rows.Close()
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
			t.Fatalf("scan table_info(%s): %v", table, err)
		}
		// SQLite 允許 PRIMARY KEY 欄位省略 NOT NULL（legacy：非 INTEGER rowid 別名的主鍵
		// 可存 NULL），ent 一律顯式寫 NOT NULL；本專案主鍵必填，兩者語意等價。
		if pk != 0 {
			notnull = 0
		}
		// ent 的 bool 欄位宣告為 BOOL（NUMERIC affinity），schema.sql 用 INTEGER；
		// 兩者都只存 0/1，數值行為相同，比較時視為等價。
		ctype = strings.ToUpper(strings.TrimSpace(ctype))
		if ctype == "BOOL" {
			ctype = "INTEGER"
		}
		fmt.Fprintf(&b, "col %s %s notnull=%d default=%s pk=%d\n",
			name, ctype, notnull, normDefault(dflt), pk)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("table_info(%s): %v", table, err)
	}

	idxRows, err := db.Query(fmt.Sprintf("PRAGMA index_list(%s)", table))
	if err != nil {
		t.Fatalf("PRAGMA index_list(%s): %v", table, err)
	}
	defer idxRows.Close()
	type idx struct {
		name   string
		unique int
	}
	var idxs []idx
	for idxRows.Next() {
		var (
			seq     int
			name    string
			unique  int
			origin  string
			partial int
		)
		if err := idxRows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			t.Fatalf("scan index_list(%s): %v", table, err)
		}
		if strings.HasPrefix(name, "sqlite_autoindex") {
			continue
		}
		idxs = append(idxs, idx{name: name, unique: unique})
	}
	if err := idxRows.Err(); err != nil {
		t.Fatalf("index_list(%s): %v", table, err)
	}
	sort.Slice(idxs, func(i, j int) bool { return idxs[i].name < idxs[j].name })
	for _, ix := range idxs {
		cols := indexColumns(t, db, ix.name)
		fmt.Fprintf(&b, "idx %s unique=%d cols=%s\n", ix.name, ix.unique, strings.Join(cols, ","))
	}
	return b.String()
}

// indexColumns 回傳索引的欄位（依 seqno）。
func indexColumns(t *testing.T, db *sql.DB, index string) []string {
	t.Helper()
	rows, err := db.Query(fmt.Sprintf("PRAGMA index_info(%s)", index))
	if err != nil {
		t.Fatalf("PRAGMA index_info(%s): %v", index, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var (
			seqno int
			cid   int
			name  string
		)
		if err := rows.Scan(&seqno, &cid, &name); err != nil {
			t.Fatalf("scan index_info(%s): %v", index, err)
		}
		cols = append(cols, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("index_info(%s): %v", index, err)
	}
	return cols
}

// normDefault 把預設值的字面寫法正規化：SQLite 的 true/false 與 1/0 等價，
// ent 可能加括號或大小寫不同，字串預設去掉引號後以 s: 前綴比較內容。
func normDefault(v sql.NullString) string {
	if !v.Valid {
		return "-"
	}
	s := strings.TrimSpace(v.String)
	s = strings.Trim(s, "()")
	switch strings.ToLower(s) {
	case "false":
		return "0"
	case "true":
		return "1"
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return "s:" + strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}
