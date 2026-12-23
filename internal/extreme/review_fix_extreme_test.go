package extreme

import (
	"bytes"
	"context"
	"encoding/csv"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// TestSelectHotThreadsNoSheetErrorCooling 驗證 status=no_sheet 的既有列若留下
// 讀取錯誤（fetched_at 已晚於論壇更新），仍會依錯誤冷卻重試，不會被 no_sheet
// 分支的 fetched_at 比較永久擋掉。
func TestSelectHotThreadsNoSheetErrorCooling(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	ts := func(ago time.Duration) string { return now.Add(-ago).Format(time.RFC3339) }
	links := []db.ExtremeForumLink{
		// 論壇 20 分鐘前更新；extreme no_sheet 帶錯誤，5 分鐘前才失敗 → 冷卻中略過。
		{ThreadID: 21, ForumFetchedAt: ts(20 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 21, Status: "no_sheet", Error: "讀取討論串 21：timeout", FetchedAt: ts(5 * time.Minute)}},
		// 同樣帶錯誤，但 16 分鐘前失敗（超過 15 分鐘冷卻）→ 應重試。
		{ThreadID: 22, ForumFetchedAt: ts(20 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 22, Status: "no_sheet", Error: "讀取討論串 22：timeout", FetchedAt: ts(16 * time.Minute)}},
		// 無錯誤的 no_sheet，fetched_at 晚於論壇更新（無新回文）→ 仍略過。
		{ThreadID: 23, ForumFetchedAt: ts(20 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 23, Status: "no_sheet", FetchedAt: ts(5 * time.Minute)}},
	}
	got := SelectHotThreads(links, HotSelection{Now: now})
	want := []int64{22}
	if len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("SelectHotThreads = %v，期望 %v", got, want)
	}
}

func reimportCSV(rows [][]string) string {
	var buf bytes.Buffer
	_ = csv.NewWriter(&buf).WriteAll(rows)
	return buf.String()
}

// TestReimportKeepsRecordCountOnPartialTabFailure 驗證全量 Reimport 遇到分頁抓取
// 失敗時不會把偏小的部分計數寫回 record_count，並會記錄錯誤。
func TestReimportKeepsRecordCountOnPartialTabFailure(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	const threadID = 7001
	const sheetID = "SHEETREIMPORTPARTIAL0001"
	if err := d.UpsertExtremeThread(&db.ExtremeThread{
		ThreadID: threadID, Title: "【討論】#1 2026/12月挑戰任務 LV.10 通關隊長彙整",
		SheetID: sheetID, Status: "no_stage", RecordCount: 300,
		FetchedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("預置討論串: %v", err)
	}

	tabsPage := "items.push({name: \"2026/12月挑戰任務 LV.10\", foo: 1, gid=1});\n" +
		"items.push({name: \"2026/12月挑戰任務 LV.10 第二頁\", foo: 1, gid=2});\n"
	rows := [][]string{make([]string, 23), make([]string, 23)}
	rows[1][colFloor] = "12"
	rows[1][colSection] = "12月-LV10"
	rows[1][colLeader] = "11201"
	csvBody := reimportCSV(rows)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/htmlview"):
			io.WriteString(w, tabsPage)
		case strings.Contains(r.URL.Path, "/export"):
			if r.URL.Query().Get("gid") == "2" {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			io.WriteString(w, csvBody)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	im := &Importer{DB: d, Client: &Client{HTTP: srv.Client(), SheetsBase: srv.URL, MinInterval: 0}}
	summary, err := im.Reimport(context.Background(), ImportOptions{})
	if err != nil {
		t.Fatalf("Reimport: %v", err)
	}
	if len(summary.Errors) == 0 {
		t.Fatal("分頁抓取失敗應記入 summary.Errors")
	}
	rowsTh, err := d.ListExtremeThreads()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rowsTh {
		if row.ThreadID != threadID {
			continue
		}
		if row.RecordCount != 300 {
			t.Fatalf("部分分頁失敗時 record_count = %d，應保留舊值 300（不得寫入偏小的部分計數）", row.RecordCount)
		}
		if !strings.Contains(row.Error, "抓取失敗") {
			t.Fatalf("應記錄分頁失敗原因，got error=%q", row.Error)
		}
		return
	}
	t.Fatalf("找不到討論串 %d", threadID)
}

// TestReimportUpdatesRecordCountToZeroAfterClearedTab 驗證全量 Reimport 成功且
// 上游分頁已清空時，record_count 會歸零並清除殘留 Error。
func TestReimportUpdatesRecordCountToZeroAfterClearedTab(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	const threadID = 7002
	const sheetID = "SHEETREIMPORTCLEARED0001"
	if err := d.UpsertExtremeThread(&db.ExtremeThread{
		ThreadID: threadID, Title: "【討論】#1 2026/12月挑戰任務 LV.10 通關隊長彙整",
		SheetID: sheetID, Status: "no_stage", RecordCount: 144, Error: "舊錯誤",
		FetchedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("預置討論串: %v", err)
	}

	tabsPage := "items.push({name: \"2026/12月挑戰任務 LV.10\", foo: 1, gid=1});\n"
	emptyCSV := reimportCSV([][]string{make([]string, 23), make([]string, 23)})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/htmlview"):
			io.WriteString(w, tabsPage)
		case strings.Contains(r.URL.Path, "/export"):
			io.WriteString(w, emptyCSV)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	im := &Importer{DB: d, Client: &Client{HTTP: srv.Client(), SheetsBase: srv.URL, MinInterval: 0}}
	summary, err := im.Reimport(context.Background(), ImportOptions{})
	if err != nil {
		t.Fatalf("Reimport: %v", err)
	}
	if len(summary.Errors) != 0 {
		t.Fatalf("上游清空分頁不應視為錯誤：%v", summary.Errors)
	}
	rowsTh, err := d.ListExtremeThreads()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rowsTh {
		if row.ThreadID != threadID {
			continue
		}
		if row.RecordCount != 0 {
			t.Fatalf("清空後 record_count = %d，期望 0", row.RecordCount)
		}
		if row.Error != "" {
			t.Fatalf("成功重建後應清除殘留 Error，got %q", row.Error)
		}
		return
	}
	t.Fatalf("找不到討論串 %d", threadID)
}
