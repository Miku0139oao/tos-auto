package main

// MCP「即時刷新彙整串」工具的註冊與端到端行為測試。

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

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/extreme"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// testQueryAPI 建一個暫存資料庫，並以 MCP server 實際使用的唯讀連線包成 API。
// 回傳 API 與資料庫路徑，方便測試先以可寫連線預置資料。
func testQueryAPI(t *testing.T) (*toolapi.API, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("建立資料庫: %v", err)
	}
	d.Close()
	q, err := db.OpenQuery(path)
	if err != nil {
		t.Fatalf("開啟唯讀資料庫: %v", err)
	}
	t.Cleanup(func() { q.Close() })
	return toolapi.New(q), path
}

func findTool(tools []mcp.Tool, name string) *mcp.Tool {
	for i := range tools {
		if tools[i].Name == name {
			return &tools[i]
		}
	}
	return nil
}

func TestMCPExtremeRefreshToolRegistered(t *testing.T) {
	api, _ := testQueryAPI(t)
	tools := mcpTools(api)
	// mcpTools＝15 核心＋4 forum＋1 teamskill＋2 筆記工具；增刪工具時必須同步更新此數字。
	if len(tools) != 22 {
		t.Fatalf("MCP 工具數 = %d，預期 22", len(tools))
	}
	// 健檢工具在本機 MCP 也必須註冊（hosted 版本另有 serveToolsFor 的綁定閘門測試）。
	for _, name := range []string{"tos_checkup_profile", "tos_checkup_rank", "tos_checkup_popular"} {
		if findTool(tools, name) == nil {
			t.Fatalf("缺少工具 %s", name)
		}
	}
	// ReadOnly 是跨服務契約：chat 後端（go-agent guest allow-list）只放行
	// 帶 readOnlyHint 的工具，查詢類必標、寫入類不標。
	for _, name := range []string{"tos_search", "tos_get_card", "tos_extreme_rank", "tos_checkup_popular", "tos_recall"} {
		if tl := findTool(tools, name); tl != nil && !tl.ReadOnly {
			t.Fatalf("%s 應標記 ReadOnly（hosted chat 的 guest allow-list 只放行只讀工具）", name)
		}
	}
	for _, name := range []string{"tos_remember", "tos_extreme_refresh", "tos_forum_refresh"} {
		if tl := findTool(tools, name); tl != nil && tl.ReadOnly {
			t.Fatalf("%s 會改變狀態，不應標記 ReadOnly", name)
		}
	}
	tool := findTool(tools, "tos_extreme_refresh")
	if tool == nil {
		t.Fatal("找不到 tos_extreme_refresh 工具")
	}
	props, _ := tool.InputSchema["properties"].(map[string]any)
	for _, key := range []string{"thread", "keyword", "max_threads", "max_pages"} {
		if _, ok := props[key]; !ok {
			t.Fatalf("tos_extreme_refresh 缺少參數 %q", key)
		}
	}
}

func TestMCPExtremeRefreshInvalidThread(t *testing.T) {
	api, _ := testQueryAPI(t)
	cases := []map[string]any{
		{"thread": "不是編號"},
		{"thread": "0"},
		{"thread": "-5"},
		{"thread": true},
	}
	for _, args := range cases {
		if _, err := mcpExtremeRefresh(context.Background(), api, args); err == nil {
			t.Errorf("無效討論串參數 %#v 應回錯誤", args)
		}
	}
}

func TestMCPExtremeRefreshFetchesAndWrites(t *testing.T) {
	api, _ := testQueryAPI(t)
	const threadID = 1234
	page := `<html><head><title>【討論】#9 2026/12月挑戰任務 LV.10 通關隊長彙整 - 巴哈姆特</title></head>` +
		`<body>沒有試算表連結</body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, page)
	}))
	defer srv.Close()

	old := newExtremeClient
	newExtremeClient = func() *extreme.Client {
		return &extreme.Client{HTTP: srv.Client(), BahamutBase: srv.URL, SheetsBase: srv.URL, MinInterval: 0}
	}
	t.Cleanup(func() { newExtremeClient = old })

	out, err := mcpExtremeRefresh(context.Background(), api, map[string]any{"thread": "https://forum.gamer.com.tw/C.php?bsn=23805&snA=1234"})
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	m, _ := out.(map[string]any)
	summary, ok := m["summary"].(*extreme.ImportSummary)
	if !ok || summary == nil {
		t.Fatalf("回傳缺少 summary：%#v", out)
	}
	if summary.Threads != 1 || len(summary.Errors) != 0 {
		t.Fatalf("summary = %+v", summary)
	}
	// no_sheet 的串沒有可查的排行，note 不應叫呼叫端去 rank。
	if note, _ := m["note"].(string); !strings.Contains(note, "沒有可查的排行") {
		t.Fatalf("no_sheet 的 note 不應宣稱可直接查排行：%q", note)
	}
	row, ok := m["thread"].(db.ExtremeThread)
	if !ok {
		t.Fatalf("thread 模式應回傳更新後的討論串列：%#v", m["thread"])
	}
	if row.ThreadID != threadID || row.Status != "no_sheet" || !strings.Contains(row.Title, "2026/12月挑戰任務") {
		t.Fatalf("回傳討論串列不符：%+v", row)
	}
	// MCP server 的唯讀連線應能立刻讀到刷新結果。
	threads, err := api.DB.ListExtremeThreads()
	if err != nil {
		t.Fatalf("ListExtremeThreads: %v", err)
	}
	found := false
	for _, th := range threads {
		if th.ThreadID == threadID {
			found = true
			if !strings.Contains(th.Title, "2026/12月挑戰任務") {
				t.Fatalf("寫入標題不符：%q", th.Title)
			}
			if th.Status != "no_sheet" {
				t.Fatalf("status = %q，預期 no_sheet", th.Status)
			}
		}
	}
	if !found {
		t.Fatalf("資料庫找不到討論串 %d", threadID)
	}
}

func TestMCPExtremeRefreshThreadAcceptsJSONNumber(t *testing.T) {
	api, _ := testQueryAPI(t)
	page := `<html><head><title>【討論】#7 2026/12月挑戰任務 LV.10 通關隊長彙整 - 巴哈姆特</title></head>` +
		`<body>沒有試算表連結</body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, page)
	}))
	defer srv.Close()
	old := newExtremeClient
	newExtremeClient = func() *extreme.Client {
		return &extreme.Client{HTTP: srv.Client(), BahamutBase: srv.URL, SheetsBase: srv.URL, MinInterval: 0}
	}
	t.Cleanup(func() { newExtremeClient = old })

	// LLM 常把編號以 JSON 數字傳入；應視為 thread 模式而非靜默改跑全量。
	out, err := mcpExtremeRefresh(context.Background(), api, map[string]any{"thread": float64(5555)})
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	m := out.(map[string]any)
	summary := m["summary"].(*extreme.ImportSummary)
	if summary.Threads != 1 || m["updated"] != true {
		t.Fatalf("summary = %+v，updated = %v", summary, m["updated"])
	}
	row := m["thread"].(db.ExtremeThread)
	if row.ThreadID != 5555 {
		t.Fatalf("應刷新討論串 5555，得到 %+v", row)
	}
}

func TestMCPExtremeRefreshFailureMarksStale(t *testing.T) {
	api, path := testQueryAPI(t)
	const threadID = 6666
	w, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	if err := w.UpsertExtremeThread(&db.ExtremeThread{
		ThreadID: threadID, Title: "【討論】#1 2025/12月挑戰任務 LV.10 通關隊長彙整",
		SheetID: "SHEETX0000000000000001", Status: "ok", RecordCount: 144,
		FetchedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("預置討論串: %v", err)
	}
	w.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	old := newExtremeClient
	newExtremeClient = func() *extreme.Client {
		return &extreme.Client{HTTP: srv.Client(), BahamutBase: srv.URL, SheetsBase: srv.URL, MinInterval: 0}
	}
	t.Cleanup(func() { newExtremeClient = old })

	out, err := mcpExtremeRefresh(context.Background(), api, map[string]any{"thread": threadID})
	if err != nil {
		t.Fatalf("抓取失敗應以 updated=false 回報，而非丟棄 summary：%v", err)
	}
	m := out.(map[string]any)
	summary := m["summary"].(*extreme.ImportSummary)
	if len(summary.Errors) == 0 {
		t.Fatal("應帶回 summary.errors")
	}
	if m["updated"] != false || m["thread_updated"] != false {
		t.Fatalf("updated/thread_updated = %v/%v，預期 false", m["updated"], m["thread_updated"])
	}
	if note, _ := m["note"].(string); !strings.Contains(note, "部分資料未更新") {
		t.Fatalf("note 不應宣稱成功：%q", note)
	}
	row := m["thread"].(db.ExtremeThread)
	if row.RecordCount != 144 || row.FetchedAt != "2026-01-01T00:00:00Z" {
		t.Fatalf("回傳的舊資料被改動：%+v", row)
	}
}

// 關卡已對位（status=ok）時，note 應直接給 tos_extreme_rank 的 stage_id 指令，
// 且成功刷新會清掉先前的 error 標記。
func TestMCPExtremeRefreshResolvedStageNote(t *testing.T) {
	api, path := testQueryAPI(t)
	const threadID, stageID = 8888, 7777
	const sheetID = "SHEETOK0000000000000001"
	w, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	if _, err := w.SQL().Exec(
		`INSERT INTO stages(id, page, name, category, open_record) VALUES (?,?,?,?,?)`,
		stageID, "2026 十二月挑戰", "挑戰任務 LV.10", "", `[{"start":"2026/12/01","end":"2026/12/31"}]`,
	); err != nil {
		t.Fatalf("寫入關卡: %v", err)
	}
	// 先前刷新留下的錯誤標記，成功刷新後應被清掉。
	if err := w.UpsertExtremeThread(&db.ExtremeThread{
		ThreadID: threadID, Title: "舊標題", SheetID: sheetID, Status: "ok",
		Error: "試算表 " + sheetID + "：boom", FetchedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("預置討論串: %v", err)
	}
	w.Close()

	threadPage := `<html><head><title>【討論】#9 2026/12月挑戰任務 LV.10 通關隊長彙整 - 巴哈姆特</title></head>` +
		`<body><article class="cbox_txt"><a href="https://docs.google.com/spreadsheets/d/` + sheetID + `/htmlview">表</a></article></body></html>`
	tabsPage := `items.push({name: "2026/12月挑戰任務 LV.10", foo: 1, gid=1});` + "\n"
	var csvBuf bytes.Buffer
	rows := [][]string{make([]string, 23), make([]string, 23)}
	rows[1][0] = "1"    // floor
	rows[1][5] = "1717" // leader
	if err := csv.NewWriter(&csvBuf).WriteAll(rows); err != nil {
		t.Fatalf("組 CSV: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/export"):
			io.WriteString(rw, csvBuf.String())
		case strings.HasSuffix(r.URL.Path, "/htmlview"):
			io.WriteString(rw, tabsPage)
		default:
			io.WriteString(rw, threadPage)
		}
	}))
	defer srv.Close()
	old := newExtremeClient
	newExtremeClient = func() *extreme.Client {
		return &extreme.Client{HTTP: srv.Client(), BahamutBase: srv.URL, SheetsBase: srv.URL, MinInterval: 0}
	}
	t.Cleanup(func() { newExtremeClient = old })

	out, err := mcpExtremeRefresh(context.Background(), api, map[string]any{"thread": float64(threadID)})
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	m := out.(map[string]any)
	if m["updated"] != true {
		t.Fatalf("updated = %v，summary = %+v", m["updated"], m["summary"])
	}
	row := m["thread"].(db.ExtremeThread)
	if row.Status != "ok" || row.StageID != stageID {
		t.Fatalf("討論串列 = %+v，預期 status=ok stage=%d", row, stageID)
	}
	if row.Error != "" {
		t.Fatalf("成功刷新後 error 應清空：%q", row.Error)
	}
	note, _ := m["note"].(string)
	if !strings.Contains(note, `tos_extreme_rank stage="7777"`) {
		t.Fatalf("note 應直接給 rank 指令：%q", note)
	}
}

// 數字型 stage 只認關卡編號：查無此 ID／非正整數要直接報錯，
// 不可退回名稱模糊比對（stage_id=0 曾會 LIKE '%0%' 命中別關卡）。
func TestMCPExtremeRankNumericStageMustExist(t *testing.T) {
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	if _, err := w.SQL().Exec(
		`INSERT INTO stages(id, page, name, category, open_record) VALUES (9001, 'p', '挑戰任務 LV.10', '', '[]')`,
	); err != nil {
		t.Fatalf("寫入關卡: %v", err)
	}
	w.Close()

	tool := findTool(mcpTools(api), "tos_extreme_rank")
	if tool == nil {
		t.Fatal("找不到 tos_extreme_rank")
	}
	for _, stage := range []any{float64(0), "0", float64(123456789), "-5"} {
		if _, err := tool.Handler(map[string]any{"stage": stage}); err == nil {
			t.Errorf("stage=%v 應直接報錯，不得模糊比對到別關卡", stage)
		}
	}
}

func TestMCPExtremeRankAcceptsNumericStage(t *testing.T) {
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	if _, err := w.SQL().Exec(
		`INSERT INTO stages(id, page, name, category, open_record) VALUES (9001, 'p', '挑戰任務 LV.10', '', '[]')`,
	); err != nil {
		t.Fatalf("寫入關卡: %v", err)
	}
	if _, err := w.SQL().Exec(
		`INSERT INTO extreme_teams(stage_id, leader_card_id, member_ids) VALUES (9001, 1717, '[]')`,
	); err != nil {
		t.Fatalf("寫入隊伍: %v", err)
	}
	w.Close()

	tool := findTool(mcpTools(api), "tos_extreme_rank")
	if tool == nil {
		t.Fatal("找不到 tos_extreme_rank")
	}
	out, err := tool.Handler(map[string]any{"stage": float64(9001)})
	if err != nil {
		t.Fatalf("數字型 stage 應可用：%v", err)
	}
	m := out.(map[string]any)
	if m["mode"] != "stage" || m["team_count"] != 1 {
		t.Fatalf("結果 = %#v", m)
	}
}
