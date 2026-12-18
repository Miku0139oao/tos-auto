package extreme

// 分頁／區段自帶年月卻對不上資料庫時，不得退回彙整串的預設關卡
// （否則 2023 年彙總或他月資料會被記成本月）；統計分頁同理，
// 不得繼承年份不同的彙整串關卡。

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

const importTestSheetID = "SHEETTEST0000000000000001"

func TestImportSheetIgnoresYearLabelMismatch(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	stages := []struct {
		id   int64
		page string
		name string
		open string
	}{
		{101, "2025 十二月挑戰", "挑戰任務 LV.10", `[{"start":"2025/12/01","end":"2025/12/31"}]`},
		{102, "2026 十月挑戰", "挑戰任務 LV.10", `[{"start":"2026/10/01","end":"2026/10/31"}]`},
	}
	for _, s := range stages {
		if _, err := d.SQL().Exec(
			`INSERT INTO stages(id, page, name, category, open_record) VALUES (?,?,?,?,?)`,
			s.id, s.page, s.name, "", s.open); err != nil {
			t.Fatalf("寫入測試關卡 %d: %v", s.id, err)
		}
	}

	mainCSV := func(section, leader string) string {
		rows := [][]string{make([]string, 23), make([]string, 23)}
		rows[1][colFloor] = "1"
		rows[1][colSection] = section
		rows[1][colLeader] = leader
		var buf bytes.Buffer
		if err := csv.NewWriter(&buf).WriteAll(rows); err != nil {
			t.Fatalf("組 CSV: %v", err)
		}
		return buf.String()
	}
	statsCSV := func(card, n string) string {
		rows := [][]string{{"卡片", "", "次數"}, {card, "", n}}
		var buf bytes.Buffer
		if err := csv.NewWriter(&buf).WriteAll(rows); err != nil {
			t.Fatalf("組 CSV: %v", err)
		}
		return buf.String()
	}

	tabs := []Tab{
		{GID: "1", Name: "2025/09月皮耶勇酷雞"},     // DB 無 2025/09
		{GID: "2", Name: "2025年皮耶勇酷雞"},        // 區段 9月-LV10，DB 無 2025/09
		{GID: "3", Name: "2026/10月皮耶勇酷雞"},     // 區段 10月-LV10 → 102
		{GID: "4", Name: "2025/09月皮耶勇酷雞出場統計"}, // 年份與彙整串不符
		{GID: "5", Name: "10月皮耶勇酷雞出場統計"},      // 同月主表 → 102
		{GID: "6", Name: "2026年出場統計"},         // 整年彙總 → 未對位
	}
	var page strings.Builder
	for _, tab := range tabs {
		fmt.Fprintf(&page, "items.push({name: %q, foo: 1, gid=%s});\n", tab.Name, tab.GID)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/htmlview"):
			io.WriteString(w, page.String())
		case strings.Contains(r.URL.Path, "/export"):
			switch r.URL.Query().Get("gid") {
			case "1":
				io.WriteString(w, mainCSV("", "2001"))
			case "2":
				io.WriteString(w, mainCSV("9月-LV10", "2002"))
			case "3":
				io.WriteString(w, mainCSV("10月-LV10", "2003"))
			case "4":
				io.WriteString(w, statsCSV("3001", "5"))
			case "5":
				io.WriteString(w, statsCSV("3002", "7"))
			case "6":
				io.WriteString(w, statsCSV("3003", "9"))
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	title := "#45 2026/10月挑戰任務 LV.10「皮耶勇酷雞」通關隊長彙整"
	im := &Importer{
		DB:     d,
		Client: &Client{HTTP: srv.Client(), SheetsBase: srv.URL, MinInterval: 0},
	}
	tc := &threadCtx{Info: &ThreadInfo{ID: 42, Title: title}, Hints: ParseTitleHints(title), StageID: 102}
	summary := &ImportSummary{}
	if err := im.importSheet(context.Background(), importTestSheetID, []*threadCtx{tc}, summary, ImportOptions{}); err != nil {
		t.Fatalf("匯入分頁: %v", err)
	}
	if summary.Tabs != len(tabs) || summary.Teams != 3 || summary.Stats != 3 {
		t.Fatalf("統計 = tabs %d teams %d stats %d，預期 %d/3/3",
			summary.Tabs, summary.Teams, summary.Stats, len(tabs))
	}

	teamStage := func(gid string) int64 {
		t.Helper()
		var id int64
		err := d.SQL().QueryRow(`SELECT stage_id FROM extreme_teams WHERE gid=? ORDER BY id LIMIT 1`, gid).Scan(&id)
		if err != nil {
			t.Fatalf("查詢 gid %s 隊伍: %v", gid, err)
		}
		return id
	}
	if got := teamStage("1"); got != 0 {
		t.Fatalf("2025/09 分頁（DB 無關卡）stage_id = %d，預期 0（不回退彙整串）", got)
	}
	if got := teamStage("2"); got != 0 {
		t.Fatalf("2025 年分頁的 9月-LV10 區段 stage_id = %d，預期 0（不回退彙整串）", got)
	}
	if got := teamStage("3"); got != 102 {
		t.Fatalf("2026/10 分頁的 10月-LV10 區段 stage_id = %d，預期 102", got)
	}

	statsStages := func(gid string) []int64 {
		t.Helper()
		rows, err := d.SQL().Query(`SELECT DISTINCT stage_id FROM extreme_card_stats WHERE gid=? ORDER BY stage_id`, gid)
		if err != nil {
			t.Fatalf("查詢 gid %s 統計: %v", gid, err)
		}
		defer rows.Close()
		var out []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatalf("scan: %v", err)
			}
			out = append(out, id)
		}
		return out
	}
	if got := statsStages("4"); len(got) != 1 || got[0] != 0 {
		t.Fatalf("2025/09 出場統計 stage = %v，預期 [0]（不繼承 2026 彙整串）", got)
	}
	if got := statsStages("5"); len(got) != 1 || got[0] != 102 {
		t.Fatalf("10月出場統計 stage = %v，預期 [102]", got)
	}
	if got := statsStages("6"); len(got) != 1 || got[0] != 0 {
		t.Fatalf("整年彙總統計 stage = %v，預期 [0]（不繼承彙整串關卡）", got)
	}
}

func TestImportOnePreservesRecordCountWhenSheetFails(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	const threadID = 4321
	if err := d.UpsertExtremeThread(&db.ExtremeThread{
		ThreadID: threadID, Title: "【討論】#1 2025/12月挑戰任務 LV.10 通關隊長彙整",
		SheetID: "SHEETFAIL00000000000001", Status: "ok", RecordCount: 144,
		FetchedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("預置討論串: %v", err)
	}

	page := `<html><head><title>【討論】#1 2025/12月挑戰任務 LV.10 通關隊長彙整 - 巴哈姆特</title></head>` +
		`<body><article class="cbox_txt"><a href="https://docs.google.com/spreadsheets/d/SHEETFAIL00000000000001/htmlview">表</a></article></body></html>`
	bahamut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, page)
	}))
	defer bahamut.Close()
	sheets := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer sheets.Close()

	im := &Importer{
		DB: d,
		Client: &Client{HTTP: bahamut.Client(), BahamutBase: bahamut.URL,
			SheetsBase: sheets.URL, MinInterval: 0},
	}
	summary, err := im.ImportOne(context.Background(), threadID)
	if err != nil {
		t.Fatalf("ImportOne: %v", err)
	}
	if len(summary.Errors) == 0 {
		t.Fatal("試算表抓取失敗應記入 summary.Errors")
	}
	threads, err := d.ListExtremeThreads()
	if err != nil {
		t.Fatalf("ListExtremeThreads: %v", err)
	}
	for _, th := range threads {
		if th.ThreadID == threadID {
			if th.RecordCount != 144 {
				t.Fatalf("record_count = %d，預期保留 144（舊隊伍仍在 extreme_teams）", th.RecordCount)
			}
			// 討論串頁抓取成功、試算表失敗：資料不完整，應在列上標記 error。
			if !strings.Contains(th.Error, "試算表") || !strings.Contains(th.Error, "SHEETFAIL") {
				t.Fatalf("error = %q，預期標示失敗的試算表", th.Error)
			}
			return
		}
	}
	t.Fatalf("找不到討論串 %d", threadID)
}

// htmlview 回 HTTP 200 但沒有分頁（登入／錯誤頁）時，必須視為失敗，
// 不能當成「成功刷新、0 隊」。
func TestImportSheetEmptyTabListIsError(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "<html><body>請先登入</body></html>")
	}))
	defer srv.Close()
	im := &Importer{DB: d, Client: &Client{HTTP: srv.Client(), SheetsBase: srv.URL, MinInterval: 0}}
	tc := &threadCtx{Info: &ThreadInfo{ID: 1, Title: "t"}}
	summary := &ImportSummary{}
	if err := im.importSheet(context.Background(), "SHEETEMPTY00000000000001", []*threadCtx{tc}, summary, ImportOptions{}); err == nil {
		t.Fatal("0 個分頁應回錯誤（可能是登入或錯誤頁）")
	}
	if summary.Sheets != 0 {
		t.Fatalf("失敗的工作表不應計入 summary.Sheets：%d", summary.Sheets)
	}
}

// 整份匯出都解析不到隊伍、但資料庫已有舊隊伍時，保留舊資料並標記錯誤，
// 不可把 200 的錯誤頁當成上游清空。
func TestImportOneKeepsTeamsWhenExportLooksLikeErrorPage(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	const threadID = 5151
	const sheetID = "SHEETERR000000000000001"
	if err := d.UpsertExtremeThread(&db.ExtremeThread{
		ThreadID: threadID, Title: "【討論】#1 2026/12月挑戰任務 LV.10 通關隊長彙整",
		SheetID: sheetID, Status: "ok", RecordCount: 144,
		FetchedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("預置討論串: %v", err)
	}
	if _, err := d.SQL().Exec(
		`INSERT INTO extreme_teams(thread_id, sheet_id, gid, leader_card_id, member_ids) VALUES (?,?,?,?,?)`,
		threadID, sheetID, "1", 4242, "[]"); err != nil {
		t.Fatalf("預置隊伍: %v", err)
	}

	threadPage := `<html><head><title>【討論】#1 2026/12月挑戰任務 LV.10 通關隊長彙整 - 巴哈姆特</title></head>` +
		`<body><article class="cbox_txt"><a href="https://docs.google.com/spreadsheets/d/` + sheetID + `/htmlview">表</a></article></body></html>`
	tabsPage := `items.push({name: "2026/12月挑戰任務 LV.10", foo: 1, gid=1});` + "\n"
	bahamut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, threadPage)
	}))
	defer bahamut.Close()
	sheets := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/htmlview") {
			io.WriteString(w, tabsPage)
			return
		}
		io.WriteString(w, "<html><body>暫時無法取得匯出檔</body></html>")
	}))
	defer sheets.Close()

	im := &Importer{DB: d, Client: &Client{HTTP: bahamut.Client(), BahamutBase: bahamut.URL,
		SheetsBase: sheets.URL, MinInterval: 0}}
	summary, err := im.ImportOne(context.Background(), threadID)
	if err != nil {
		t.Fatalf("ImportOne: %v", err)
	}
	if len(summary.Errors) == 0 {
		t.Fatal("整份匯出無隊伍且有舊資料時應記入 summary.Errors")
	}
	threads, err := d.ListExtremeThreads()
	if err != nil {
		t.Fatalf("ListExtremeThreads: %v", err)
	}
	for _, th := range threads {
		if th.ThreadID == threadID {
			if th.RecordCount != 144 {
				t.Fatalf("record_count = %d，預期保留 144", th.RecordCount)
			}
			if !strings.Contains(th.Error, "保留舊資料") {
				t.Fatalf("error = %q，預期標示保留舊資料", th.Error)
			}
		}
	}
	var n int
	if err := d.SQL().QueryRow(
		`SELECT COUNT(*) FROM extreme_teams WHERE sheet_id=? AND gid='1'`, sheetID).Scan(&n); err != nil {
		t.Fatalf("查詢隊伍: %v", err)
	}
	if n != 1 {
		t.Fatalf("舊隊伍被清掉了：gid=1 剩 %d 筆，預期 1", n)
	}
}

// 同一本表其他分頁正常、某分頁被上游清空時，該分頁的舊隊伍要真的消失。
func TestImportSheetClearsEmptiedTab(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	const sheetID = "SHEETCLEAR0000000000001"
	if _, err := d.SQL().Exec(
		`INSERT INTO extreme_teams(thread_id, sheet_id, gid, leader_card_id, member_ids) VALUES (?,?,?,?,?)`,
		42, sheetID, "2", 4242, "[]"); err != nil {
		t.Fatalf("預置隊伍: %v", err)
	}

	tabsPage := "items.push({name: \"2026/12月挑戰任務 LV.10\", foo: 1, gid=1});\n" +
		"items.push({name: \"2026/12月挑戰任務 LV.9\", foo: 1, gid=2});\n"
	mainCSV := func(withTeam bool) string {
		rows := [][]string{make([]string, 23), make([]string, 23)}
		if withTeam {
			rows[1][0] = "1"
			rows[1][5] = "1717"
		}
		var buf bytes.Buffer
		if err := csv.NewWriter(&buf).WriteAll(rows); err != nil {
			t.Fatalf("組 CSV: %v", err)
		}
		return buf.String()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/htmlview"):
			io.WriteString(w, tabsPage)
		case strings.Contains(r.URL.Path, "/export"):
			if r.URL.Query().Get("gid") == "2" {
				io.WriteString(w, mainCSV(false))
				return
			}
			io.WriteString(w, mainCSV(true))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	title := "#45 2026/12月挑戰任務 LV.10「皮耶勇酷雞」通關隊長彙整"
	im := &Importer{DB: d, Client: &Client{HTTP: srv.Client(), SheetsBase: srv.URL, MinInterval: 0}}
	tc := &threadCtx{Info: &ThreadInfo{ID: 42, Title: title}, Hints: ParseTitleHints(title)}
	summary := &ImportSummary{}
	if err := im.importSheet(context.Background(), sheetID, []*threadCtx{tc}, summary, ImportOptions{}); err != nil {
		t.Fatalf("匯入分頁: %v", err)
	}
	if len(summary.Errors) != 0 {
		t.Fatalf("不應有錯誤：%v", summary.Errors)
	}
	count := func(gid string) int {
		t.Helper()
		var n int
		if err := d.SQL().QueryRow(
			`SELECT COUNT(*) FROM extreme_teams WHERE sheet_id=? AND gid=?`, sheetID, gid).Scan(&n); err != nil {
			t.Fatalf("查詢 gid %s: %v", gid, err)
		}
		return n
	}
	if got := count("2"); got != 0 {
		t.Fatalf("被清空的分頁仍有 %d 筆隊伍，預期 0", got)
	}
	if got := count("1"); got != 1 {
		t.Fatalf("正常分頁隊伍數 = %d，預期 1", got)
	}
}

// 上游清空某分頁後，討論串的 record_count 要跟著下降（不能永遠保留舊值）。
func TestImportOneRecountsAfterTabCleared(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	const threadID = 6161
	const sheetID = "SHEETCLEAR0000000000002"
	if err := d.UpsertExtremeThread(&db.ExtremeThread{
		ThreadID: threadID, Title: "【討論】#1 2026/12月挑戰任務 LV.10 通關隊長彙整",
		SheetID: sheetID, Status: "ok", RecordCount: 144,
		FetchedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("預置討論串: %v", err)
	}
	if _, err := d.SQL().Exec(
		`INSERT INTO extreme_teams(thread_id, sheet_id, gid, leader_card_id, member_ids) VALUES (?,?,?,?,?)`,
		threadID, sheetID, "2", 4242, "[]"); err != nil {
		t.Fatalf("預置隊伍: %v", err)
	}

	threadPage := `<html><head><title>【討論】#1 2026/12月挑戰任務 LV.10 通關隊長彙整 - 巴哈姆特</title></head>` +
		`<body><article class="cbox_txt"><a href="https://docs.google.com/spreadsheets/d/` + sheetID + `/htmlview">表</a></article></body></html>`
	tabsPage := "items.push({name: \"2026/12月挑戰任務 LV.10\", foo: 1, gid=1});\n" +
		"items.push({name: \"2026/12月挑戰任務 LV.9\", foo: 1, gid=2});\n"
	mainCSV := func(withTeam bool) string {
		rows := [][]string{make([]string, 23), make([]string, 23)}
		if withTeam {
			rows[1][0] = "1"
			rows[1][5] = "1717"
		}
		var buf bytes.Buffer
		if err := csv.NewWriter(&buf).WriteAll(rows); err != nil {
			t.Fatalf("組 CSV: %v", err)
		}
		return buf.String()
	}
	bahamut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, threadPage)
	}))
	defer bahamut.Close()
	sheets := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/htmlview"):
			io.WriteString(w, tabsPage)
		case strings.Contains(r.URL.Path, "/export"):
			if r.URL.Query().Get("gid") == "2" {
				io.WriteString(w, mainCSV(false))
				return
			}
			io.WriteString(w, mainCSV(true))
		default:
			http.NotFound(w, r)
		}
	}))
	defer sheets.Close()

	im := &Importer{DB: d, Client: &Client{HTTP: bahamut.Client(), BahamutBase: bahamut.URL,
		SheetsBase: sheets.URL, MinInterval: 0}}
	summary, err := im.ImportOne(context.Background(), threadID)
	if err != nil {
		t.Fatalf("ImportOne: %v", err)
	}
	if len(summary.Errors) != 0 {
		t.Fatalf("不應有錯誤：%v", summary.Errors)
	}
	threads, err := d.ListExtremeThreads()
	if err != nil {
		t.Fatalf("ListExtremeThreads: %v", err)
	}
	for _, th := range threads {
		if th.ThreadID == threadID {
			if th.RecordCount != 1 {
				t.Fatalf("record_count = %d，預期 1（清空的分頁不再計入）", th.RecordCount)
			}
			if th.Error != "" {
				t.Fatalf("成功刷新後 error 應為空，得到 %q", th.Error)
			}
			return
		}
	}
	t.Fatalf("找不到討論串 %d", threadID)
}

// ImportThreads：只抓指定編號的討論串；共用同一本試算表的另一串（不在 refs 內）
// 由補齊對位一起重建，並同步更新其 fetched_at／record_count，避免背景快掃下一輪
// 把同一張表當成尚未跟上新回文而重複匯入。
func TestImportThreadsUpdatesSharedSheetSiblings(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	const sheetID = "SHARED000000000000000001"
	const oldStamp = "2026-12-01T00:00:00Z"
	for _, row := range []db.ExtremeThread{
		{ThreadID: 501, Title: "【討論】#1『測試關』夢魘級 通關隊長彙整", Author: "op", PostedAt: "2026-12-10 10:00:00",
			SheetID: sheetID, Status: "ok", RecordCount: 99, FetchedAt: oldStamp},
		{ThreadID: 502, Title: "【討論】#2『另一關』地獄級 通關隊長彙整", Author: "op", PostedAt: "2026-12-10 10:00:00",
			SheetID: sheetID, Status: "ok", RecordCount: 99, Error: "舊錯誤", FetchedAt: oldStamp},
	} {
		row := row
		if err := d.UpsertExtremeThread(&row); err != nil {
			t.Fatalf("預置討論串 %d: %v", row.ThreadID, err)
		}
	}

	mainCSV := func(floor, leader, helper string) string {
		rows := [][]string{make([]string, 23), make([]string, 23)}
		rows[1][colFloor] = floor
		rows[1][colLeader] = leader
		rows[1][colHelper] = helper
		var buf bytes.Buffer
		if err := csv.NewWriter(&buf).WriteAll(rows); err != nil {
			t.Fatalf("組 CSV: %v", err)
		}
		return buf.String()
	}
	tabsPage := `items.push({name: "測試關", foo: 1, gid=1});` + "\n" +
		`items.push({name: "另一關", foo: 1, gid=2});` + "\n"
	var bahamutHits, sheetTabsHits, exportHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/forum/C.php":
			atomic.AddInt32(&bahamutHits, 1)
			id := r.URL.Query().Get("snA")
			var title string
			switch id {
			case "501":
				title = "【討論】#1『測試關』夢魘級 通關隊長彙整"
			case "502":
				title = "【討論】#2『另一關』地獄級 通關隊長彙整"
			default:
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, `<html><head><title>%s @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>`+
				`<div class="cbox_man "><a href="/home/home.php?owner=op">op</a><span>2026-12-10 10:00:00</span></div>`+
				`<article class="cbox_txt"><a href="https://docs.google.com/spreadsheets/d/%s/edit">表單</a></article></body></html>`,
				title, sheetID)
		case strings.HasSuffix(r.URL.Path, "/htmlview"):
			atomic.AddInt32(&sheetTabsHits, 1)
			io.WriteString(w, tabsPage)
		case strings.Contains(r.URL.Path, "/export"):
			atomic.AddInt32(&exportHits, 1)
			switch r.URL.Query().Get("gid") {
			case "1":
				io.WriteString(w, mainCSV("35", "11201", "11205"))
			case "2":
				io.WriteString(w, mainCSV("7", "2001", ""))
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	im := &Importer{
		DB: d,
		Client: &Client{HTTP: srv.Client(), BahamutBase: srv.URL,
			SheetsBase: srv.URL, MinInterval: 0},
	}
	sum, err := im.ImportThreads(context.Background(), []int64{501})
	if err != nil {
		t.Fatalf("ImportThreads: %v", err)
	}
	if sum.Threads != 1 || sum.Sheets != 1 || sum.Tabs != 2 || sum.Teams != 2 || len(sum.Errors) != 0 {
		t.Fatalf("summary = %+v，預期 threads 1／sheets 1／tabs 2／teams 2／無錯誤", sum)
	}
	if atomic.LoadInt32(&bahamutHits) != 1 {
		t.Fatalf("只應讀取指定討論串頁（1 次），got %d", bahamutHits)
	}
	if atomic.LoadInt32(&sheetTabsHits) != 1 || atomic.LoadInt32(&exportHits) != 2 {
		t.Fatalf("共用試算表應只列一次分頁、各分頁各下載一次（tabs=%d exports=%d）",
			sheetTabsHits, exportHits)
	}

	got := map[int64]db.ExtremeThread{}
	threads, err := d.ListExtremeThreads()
	if err != nil {
		t.Fatalf("ListExtremeThreads: %v", err)
	}
	for _, th := range threads {
		got[th.ThreadID] = th
	}
	for _, id := range []int64{501, 502} {
		th, ok := got[id]
		if !ok {
			t.Fatalf("找不到討論串 %d", id)
		}
		if th.FetchedAt == oldStamp || th.FetchedAt == "" {
			t.Fatalf("討論串 %d fetched_at 應更新，got %q", id, th.FetchedAt)
		}
		if th.RecordCount != 1 {
			t.Fatalf("討論串 %d record_count = %d，預期 1", id, th.RecordCount)
		}
		if th.Error != "" {
			t.Fatalf("討論串 %d 成功重建後 error 應清空，got %q", id, th.Error)
		}
	}
	// 兩支隊伍各自對回自己的討論串。
	rows, err := d.SQL().Query(`SELECT thread_id, floor, leader_card_id FROM extreme_teams ORDER BY thread_id`)
	if err != nil {
		t.Fatalf("查詢 extreme_teams: %v", err)
	}
	defer rows.Close()
	var mapping []string
	for rows.Next() {
		var tid, leader int64
		var floor int
		if err := rows.Scan(&tid, &floor, &leader); err != nil {
			t.Fatalf("scan: %v", err)
		}
		mapping = append(mapping, fmt.Sprintf("%d/%d/%d", tid, floor, leader))
	}
	if strings.Join(mapping, ",") != "501/35/11201,502/7/2001" {
		t.Fatalf("隊伍對應 = %v，預期 501/35/11201,502/7/2001", mapping)
	}
}

// 極限通關只收「通關隊長彙整」系列：其他含「彙整」字樣的討論串即使第一樓有
// Google 試算表連結也不得匯入（避免任意討論串把資料寫進 extreme_* 排行）。
func TestImportThreadsRejectsNonSeriesTitle(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	var sheetHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/forum/C.php":
			io.WriteString(w, `<html><head><title>【討論】自設關卡彙整分享 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>`+
				`<div class="cbox_man "><a href="/home/home.php?owner=op">op</a><span>2026-12-10 10:00:00</span></div>`+
				`<article class="cbox_txt"><a href="https://docs.google.com/spreadsheets/d/SHEETEVIL0000000000000001/edit">表單</a></article></body></html>`)
		default:
			atomic.AddInt32(&sheetHits, 1)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	im := &Importer{
		DB: d,
		Client: &Client{HTTP: srv.Client(), BahamutBase: srv.URL,
			SheetsBase: srv.URL, MinInterval: 0},
	}
	sum, err := im.ImportOne(context.Background(), 900)
	if err != nil {
		t.Fatalf("ImportOne: %v", err)
	}
	if sum.Threads != 0 || len(sum.Errors) == 0 || !strings.Contains(strings.Join(sum.Errors, "；"), "不屬於") {
		t.Fatalf("非系列標題應被略過並記錯誤：%+v", sum)
	}
	if atomic.LoadInt32(&sheetHits) != 0 {
		t.Fatalf("被拒絕的討論串不應抓試算表：sheetHits=%d", sheetHits)
	}
	threads, err := d.ListExtremeThreads()
	if err != nil {
		t.Fatalf("ListExtremeThreads: %v", err)
	}
	if len(threads) != 0 {
		t.Fatalf("被拒絕的討論串不應寫入 extreme_threads：%+v", threads)
	}
}

// ImportThreads 中討論串頁抓取失敗的 ref 不得被共用試算表對齊迴圈當成
// 「本輪已刷新」而清掉錯誤／蓋掉 fetched_at。
func TestImportThreadsSkipsFailedRefAlignment(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	const sheetID = "SHAREDFAIL00000000000001"
	const oldStamp = "2026-12-01T00:00:00Z"
	for _, row := range []db.ExtremeThread{
		{ThreadID: 511, Title: "【討論】#1『測試關』夢魘級 通關隊長彙整", Author: "op", PostedAt: "2026-12-10 10:00:00",
			SheetID: sheetID, Status: "ok", RecordCount: 99, FetchedAt: oldStamp},
		{ThreadID: 512, Title: "【討論】#2『另一關』地獄級 通關隊長彙整", Author: "op", PostedAt: "2026-12-10 10:00:00",
			SheetID: sheetID, Status: "ok", RecordCount: 99, Error: "舊錯誤", FetchedAt: oldStamp},
	} {
		row := row
		if err := d.UpsertExtremeThread(&row); err != nil {
			t.Fatalf("預置討論串 %d: %v", row.ThreadID, err)
		}
	}

	rows := [][]string{make([]string, 23), make([]string, 23)}
	rows[1][colFloor] = "35"
	rows[1][colLeader] = "11201"
	rows[1][colHelper] = "11205"
	var csvBuf bytes.Buffer
	if err := csv.NewWriter(&csvBuf).WriteAll(rows); err != nil {
		t.Fatalf("組 CSV: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/forum/C.php":
			if r.URL.Query().Get("snA") != "511" {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			io.WriteString(w, `<html><head><title>【討論】#1『測試關』夢魘級 通關隊長彙整 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>`+
				`<div class="cbox_man "><a href="/home/home.php?owner=op">op</a><span>2026-12-10 10:00:00</span></div>`+
				`<article class="cbox_txt"><a href="https://docs.google.com/spreadsheets/d/`+sheetID+`/edit">表單</a></article></body></html>`)
		case strings.HasSuffix(r.URL.Path, "/htmlview"):
			io.WriteString(w, `items.push({name: "測試關", foo: 1, gid=1});`+"\n")
		case strings.Contains(r.URL.Path, "/export"):
			io.WriteString(w, csvBuf.String())
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	im := &Importer{
		DB: d,
		Client: &Client{HTTP: srv.Client(), BahamutBase: srv.URL,
			SheetsBase: srv.URL, MinInterval: 0},
	}
	sum, err := im.ImportThreads(context.Background(), []int64{511, 512})
	if err != nil {
		t.Fatalf("ImportThreads: %v", err)
	}
	if sum.Threads != 1 || len(sum.Errors) == 0 || !strings.Contains(strings.Join(sum.Errors, "；"), "讀取討論串 512") {
		t.Fatalf("summary = %+v，預期 511 成功、512 讀取失敗", sum)
	}
	threads, err := d.ListExtremeThreads()
	if err != nil {
		t.Fatalf("ListExtremeThreads: %v", err)
	}
	got := map[int64]db.ExtremeThread{}
	for _, th := range threads {
		got[th.ThreadID] = th
	}
	if th := got[511]; th.FetchedAt == oldStamp || th.Error != "" {
		t.Fatalf("511 應已刷新：%+v", th)
	}
	// 512 這次討論串頁讀取失敗：失敗本身要記錄下來（避免背景快掃每輪重複告警），
	// 但不得被共用試算表的對齊迴圈當成本輪已刷新（record_count／錯誤被清掉）。
	if th := got[512]; th.FetchedAt == oldStamp || !strings.Contains(th.Error, "讀取討論串 512") {
		t.Fatalf("讀取失敗的 512 應記錄失敗嘗試：%+v", th)
	}
	if th := got[512]; th.RecordCount != 99 {
		t.Fatalf("讀取失敗的 512 record_count 應維持舊值 99：%+v", th)
	}
}

// 整年挑戰任務彙整串（標題只帶年份、無單一關卡）分頁已對位到月份關卡時，
// 狀態應由 no_stage 改記 ok，避免背景快掃每小時重抓整本試算表。
func TestImportThreadsAnnualChallengeResolvedStatus(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	if _, err := d.SQL().Exec(
		`INSERT INTO stages(id, page, name, category, open_record) VALUES (201, '2025 十二月挑戰', '挑戰任務 LV.10', '', '[{"start":"2025/12/01","end":"2025/12/31"}]')`,
	); err != nil {
		t.Fatalf("寫入測試關卡: %v", err)
	}

	rows := [][]string{make([]string, 23), make([]string, 23)}
	rows[1][colFloor] = "12"
	rows[1][colSection] = "12月-LV10"
	rows[1][colLeader] = "11201"
	var csvBuf bytes.Buffer
	if err := csv.NewWriter(&csvBuf).WriteAll(rows); err != nil {
		t.Fatalf("組 CSV: %v", err)
	}
	const title = "【討論】2025年挑戰任務 LV.10 通關隊長彙整"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/forum/C.php":
			fmt.Fprintf(w, `<html><head><title>%s @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>`+
				`<div class="cbox_man "><a href="/home/home.php?owner=op">op</a><span>2025-01-10 10:00:00</span></div>`+
				`<article class="cbox_txt"><a href="https://docs.google.com/spreadsheets/d/ANNUAL000000000000000001/edit">表單</a></article></body></html>`, title)
		case strings.HasSuffix(r.URL.Path, "/htmlview"):
			io.WriteString(w, `items.push({name: "2025/12月LV10", foo: 1, gid=1});`+"\n")
		case strings.Contains(r.URL.Path, "/export"):
			io.WriteString(w, csvBuf.String())
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	im := &Importer{
		DB: d,
		Client: &Client{HTTP: srv.Client(), BahamutBase: srv.URL,
			SheetsBase: srv.URL, MinInterval: 0},
	}
	sum, err := im.ImportOne(context.Background(), 520)
	if err != nil {
		t.Fatalf("ImportOne: %v", err)
	}
	if sum.Teams != 1 || len(sum.Errors) != 0 {
		t.Fatalf("summary = %+v，預期 1 隊無錯誤", sum)
	}
	threads, err := d.ListExtremeThreads()
	if err != nil {
		t.Fatalf("ListExtremeThreads: %v", err)
	}
	if len(threads) != 1 {
		t.Fatalf("extreme_threads = %+v", threads)
	}
	th := threads[0]
	if th.Status != "ok" || th.RecordCount != 1 {
		t.Fatalf("分頁已對位時整年串應改記 ok：%+v", th)
	}
	var n int
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM extreme_teams WHERE thread_id=520 AND stage_id=201`).Scan(&n); err != nil {
		t.Fatalf("讀取 extreme_teams: %v", err)
	}
	if n != 1 {
		t.Fatalf("隊伍應對到 stage 201，got %d", n)
	}
}
