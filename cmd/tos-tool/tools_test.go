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
	// mcpTools＝15 核心＋4 forum＋1 teamskill＋3 筆記工具（含 tos_propose_note）＋1 等級計算＋1 官方消息＋1 資料刷新；增刪工具時必須同步更新此數字。
	if len(tools) != 26 {
		t.Fatalf("MCP 工具數 = %d，預期 26", len(tools))
	}
	// 健檢工具必須註冊。
	for _, name := range []string{"tos_checkup_profile", "tos_checkup_rank", "tos_checkup_popular"} {
		if findTool(tools, name) == nil {
			t.Fatalf("缺少工具 %s", name)
		}
	}
	// ReadOnly 是跨服務契約：chat 後端（go-agent guest allow-list）只放行
	// 帶 readOnlyHint 的工具，查詢類必標、寫入類不標。
	for _, name := range []string{"tos_search", "tos_get_card", "tos_extreme_rank", "tos_checkup_popular", "tos_recall", "tos_level_calc", "tos_official_news", "tos_forum_search", "tos_forum_get"} {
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
	if row.RecordCount != 144 || row.Status != "ok" || !strings.Contains(row.Error, "讀取討論串") {
		t.Fatalf("失敗應保留舊隊伍數並記錄錯誤：%+v", row)
	}
	if row.FetchedAt == "" || row.FetchedAt == "2026-01-01T00:00:00Z" {
		t.Fatalf("fetched_at 應更新為最近一次嘗試時間：%+v", row)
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

func TestMCPExtremeRankCountsMeaning(t *testing.T) {
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	stmts := []string{
		`INSERT INTO stages(id, page, name, category, open_record) VALUES (9301, 'p', '口徑測試關 夢魘級', '', '[]')`,
		`INSERT INTO cards(id, name) VALUES (12001, '分組隊長')`,
		`INSERT INTO cards(id, name, attr, race, star) VALUES (12002, '曼陀羅', '暗', '神族', 7)`,
		`INSERT INTO extreme_teams(thread_id, stage_id, floor, leader_card_id, member_ids, group_label, team_type)
			VALUES (9300, 9301, 11, 12001, '[12002]', '一般', '')`,
		`INSERT INTO extreme_teams(thread_id, stage_id, floor, leader_card_id, member_ids, group_label, team_type)
			VALUES (9300, 9301, 12, 12001, '[12002]', '純種族', '成就')`,
		`INSERT INTO extreme_teams(thread_id, stage_id, floor, leader_card_id, member_ids, group_label, team_type)
			VALUES (9300, 9301, 13, 12002, '[]', '雙隊長', '')`,
		`INSERT INTO extreme_card_stats(sheet_id, gid, stage_id, card_id, appearances) VALUES ('S', '1', 9301, 12002, 2)`,
	}
	for _, q := range stmts {
		if _, err := w.SQL().Exec(q); err != nil {
			t.Fatalf("預置資料失敗：%v\n%s", err, q)
		}
	}
	w.Close()

	tool := findTool(mcpTools(api), "tos_extreme_rank")
	if tool == nil {
		t.Fatal("找不到 tos_extreme_rank")
	}
	for _, want := range []string{"不代表全遊戲人氣", "不等於使用人數", "純種族", "雙隊長", "tos_checkup_popular"} {
		if !strings.Contains(tool.Description, want) {
			t.Errorf("tos_extreme_rank 工具說明缺少口徑限制 %q", want)
		}
	}
	for name, prompt := range map[string]string{
		"mcpInstructions": mcpInstructions,
	} {
		for _, want := range []string{"不代表全遊戲人氣", "純種族", "雙隊長", "幾乎沒人用", "tos_checkup_popular"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("%s 缺少極限排行口徑限制 %q", name, want)
			}
		}
	}

	// stage 模式：leader 12001 有 2 筆（一般＋純種族分組）；member 12002 只在 3 隊中的 3 隊各算一次
	// （第 1、2 隊成員＋第 3 隊隊長）；stats 來自試算表出場統計。
	out, err := tool.Handler(map[string]any{"stage": float64(9301)})
	if err != nil {
		t.Fatalf("rank stage: %v", err)
	}
	m := out.(map[string]any)
	meaning, _ := m["counts_meaning"].(string)
	for _, want := range []string{"純種族", "不等於使用人數", "不代表全遊戲人氣", "幾乎沒人用", "冷門", "主流"} {
		if !strings.Contains(meaning, want) {
			t.Errorf("stage 回傳 counts_meaning 缺少 %q：%s", want, meaning)
		}
	}
	leaders, _ := m["leaders"].([]db.ExtremeRankRow)
	if len(leaders) != 2 || leaders[0].CardID != 12001 || leaders[0].Teams != 2 {
		t.Fatalf("leaders 排行 = %#v，預期 12001 兩筆分組紀錄", leaders)
	}
	members, _ := m["members"].([]db.ExtremeRankRow)
	if len(members) != 2 || members[0].CardID != 12002 || members[0].Appearances != 3 {
		t.Fatalf("members 排行 = %#v，預期 12002 三隊各一次", members)
	}

	// global 與 card 模式也帶口徑說明。
	out, err = tool.Handler(map[string]any{"global": true})
	if err != nil {
		t.Fatalf("rank global: %v", err)
	}
	if g, _ := out.(map[string]any)["counts_meaning"].(string); !strings.Contains(g, "不代表全體玩家使用率") {
		t.Errorf("global counts_meaning 不符：%q", g)
	}
	out, err = tool.Handler(map[string]any{"card": float64(12002)})
	if err != nil {
		t.Fatalf("rank card: %v", err)
	}
	if c, _ := out.(map[string]any)["counts_meaning"].(string); !strings.Contains(c, "不代表全遊戲人氣") {
		t.Errorf("card counts_meaning 不符：%q", c)
	}
}

// tos_extreme_rank stage 模式：threads 來源、teams 明細（floor_author 由論壇回文 join）、
// team_card 篩選、limit 截斷提示，以及 0 隊時禁止斷言「沒人通關」的提示。
func TestMCPExtremeRankTeamsAndFloorAuthor(t *testing.T) {
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	stmts := []string{
		`INSERT INTO stages(id, page, name, category, open_record) VALUES (9001, 'p', '測試關 夢魘級', '', '[]')`,
		`INSERT INTO stages(id, page, name, category, open_record) VALUES (9002, 'p', '空關卡 夢魘級', '', '[]')`,
		`INSERT INTO cards(id, name) VALUES (11201, '夢魘隊長')`,
		`INSERT INTO cards(id, name) VALUES (11202, '隊員甲')`,
		`INSERT INTO cards(id, name) VALUES (11205, '戰友乙')`,
		`INSERT INTO cards(id, name) VALUES (2001, '其他隊長')`,
		`INSERT INTO extreme_threads(thread_id, title, author, posted_at, sheet_id, stage_hint, stage_id, official_stage_id, record_count, status, error, fetched_at)
			VALUES (8100, '【討論】#1 測試關 夢魘級 通關隊長彙整', 'op', '2026-12-14 10:00:00', 'SHEETRANK000000000000001', '', 9001, 0, 2, 'ok', '', '2026-12-15T00:00:00Z')`,
		`INSERT INTO extreme_teams(thread_id, sheet_id, gid, tab_name, section, stage_id, floor, leader_card_id, member_ids, helper_card_id, card_count, time_cards, team_type, group_label, record_type, note)
			VALUES (8100, 'SHEETRANK000000000000001', '9', '測試關', '12月', 9001, 35, 11201, '[11202]', 11205, 3, 1, '成就', 'A組', '正式', '備註文字')`,
		`INSERT INTO extreme_teams(thread_id, sheet_id, gid, tab_name, section, stage_id, floor, leader_card_id, member_ids)
			VALUES (8100, 'SHEETRANK000000000000001', '9', '測試關', '12月', 9001, 7, 2001, '[]')`,
		`INSERT INTO forum_replies(thread_id, floor, author, posted_at, body, body_len, fetched_at)
			VALUES (8100, 35, 'Azisses123', '2026-12-14 11:00:00', '投稿', 2, '2026-12-15T00:00:00Z')`,
	}
	for _, q := range stmts {
		if _, err := w.SQL().Exec(q); err != nil {
			t.Fatalf("預置資料失敗：%v\n%s", err, q)
		}
	}
	w.Close()

	tool := findTool(mcpTools(api), "tos_extreme_rank")
	if tool == nil {
		t.Fatal("找不到 tos_extreme_rank")
	}
	props, _ := tool.InputSchema["properties"].(map[string]any)
	for _, key := range []string{"teams", "team_card"} {
		if _, ok := props[key]; !ok {
			t.Fatalf("tos_extreme_rank 缺少參數 %q", key)
		}
	}

	// teams=true：回傳兩隊明細與來源 threads，floor 35 帶出巴哈作者。
	out, err := tool.Handler(map[string]any{"stage": float64(9001), "teams": true})
	if err != nil {
		t.Fatalf("rank teams: %v", err)
	}
	m := out.(map[string]any)
	if m["team_count"] != 2 {
		t.Fatalf("team_count = %v，預期 2", m["team_count"])
	}
	threads, _ := m["threads"].([]map[string]any)
	if len(threads) != 1 || threads[0]["thread_id"] != int64(8100) ||
		threads[0]["fetched_at"] != "2026-12-15T00:00:00Z" ||
		!strings.Contains(threads[0]["url"].(string), "snA=8100") {
		t.Fatalf("threads = %#v", m["threads"])
	}
	details, _ := m["teams"].([]map[string]any)
	if len(details) != 2 || m["teams_returned"] != 2 {
		t.Fatalf("team 明細 = %#v", details)
	}
	byFloor := map[int]map[string]any{}
	for _, d := range details {
		byFloor[d["floor"].(int)] = d
	}
	a := byFloor[35]
	if a == nil {
		t.Fatalf("缺少樓層 35 的隊伍：%#v", details)
	}
	if a["floor_author"] != "Azisses123" || a["leader_name"] != "夢魘隊長" || a["helper_name"] != "戰友乙" {
		t.Fatalf("樓層 35 隊伍欄位不符：%#v", a)
	}
	if mn, _ := a["member_names"].([]string); len(mn) != 1 || mn[0] != "隊員甲" {
		t.Fatalf("member_names = %#v", a["member_names"])
	}
	if a["thread_id"] != int64(8100) || a["card_count"] != 3 || a["time_cards"] != 1 ||
		a["team_type"] != "成就" || a["group_label"] != "A組" || a["record_type"] != "正式" ||
		a["note"] != "備註文字" || a["tab_name"] != "測試關" || a["section"] != "12月" {
		t.Fatalf("樓層 35 隊伍欄位不符：%#v", a)
	}
	b := byFloor[7]
	if b == nil || b["leader_name"] != "其他隊長" {
		t.Fatalf("樓層 7 隊伍不符：%#v", b)
	}
	if _, has := b["floor_author"]; has {
		t.Fatalf("查無回文時不應有 floor_author：%#v", b)
	}

	// team_card 篩選：只留含該卡（成員）的隊伍。
	out, err = tool.Handler(map[string]any{"stage": float64(9001), "team_card": float64(11202)})
	if err != nil {
		t.Fatalf("rank team_card: %v", err)
	}
	m = out.(map[string]any)
	filtered, _ := m["teams"].([]map[string]any)
	if len(filtered) != 1 || filtered[0]["floor"] != 35 {
		t.Fatalf("team_card=11202 應只回樓層 35：%#v", m["teams"])
	}
	if _, truncated := m["teams_truncated"]; truncated {
		t.Fatalf("未截斷不應標 teams_truncated：%#v", m)
	}

	// team_card 查無此卡：明說明細為 0，不誤導為資料不存在。
	out, err = tool.Handler(map[string]any{"stage": float64(9001), "team_card": float64(99999)})
	if err != nil {
		t.Fatalf("rank team_card miss: %v", err)
	}
	m = out.(map[string]any)
	if tl, _ := m["teams"].([]map[string]any); len(tl) != 0 {
		t.Fatalf("team_card=99999 應無明細：%#v", m["teams"])
	}
	if note, _ := m["note"].(string); !strings.Contains(note, "未出現在此關卡") {
		t.Fatalf("查無此卡 note 不符：%q", note)
	}

	// limit 截斷：明細只列 limit 筆並標 truncated。
	out, err = tool.Handler(map[string]any{"stage": float64(9001), "teams": true, "limit": float64(1)})
	if err != nil {
		t.Fatalf("rank limit: %v", err)
	}
	m = out.(map[string]any)
	if tl, _ := m["teams"].([]map[string]any); len(tl) != 1 || m["teams_returned"] != 1 || m["teams_truncated"] != true {
		t.Fatalf("limit=1 應截斷為 1 筆：%#v", m)
	}
	if note, _ := m["note"].(string); !strings.Contains(note, "僅列前 1 筆") {
		t.Fatalf("截斷 note 不符：%q", note)
	}

	// 0 隊關卡：不得直接斷言沒有通關記錄，要指向論壇搜尋與刷新。
	out, err = tool.Handler(map[string]any{"stage": float64(9002), "teams": true})
	if err != nil {
		t.Fatalf("rank zero: %v", err)
	}
	m = out.(map[string]any)
	if m["team_count"] != 0 {
		t.Fatalf("team_count = %v，預期 0", m["team_count"])
	}
	note, _ := m["note"].(string)
	if !strings.Contains(note, "請勿只憑 0 隊就斷言") || !strings.Contains(note, "tos_forum_search") || !strings.Contains(note, "tos_extreme_refresh") {
		t.Fatalf("0 隊 note 不符：%q", note)
	}
}

// 排行受 limit 截斷時要明確提示，避免呼叫端把「排行榜沒看到」當成「該卡沒出場」：
// stage 模式 leaders／members 滿 limit 時加 note；card 模式超過 limit 標 truncated 與 note。
func TestMCPExtremeRankTruncationNotes(t *testing.T) {
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	stmts := []string{
		`INSERT INTO stages(id, page, name, category, open_record) VALUES (9101, 'p', '截斷測試關 A', '', '[]')`,
		`INSERT INTO stages(id, page, name, category, open_record) VALUES (9102, 'p', '截斷測試關 B', '', '[]')`,
		`INSERT INTO extreme_teams(thread_id, stage_id, floor, leader_card_id, member_ids) VALUES (9100, 9101, 2, 5001, '[7001]')`,
		`INSERT INTO extreme_teams(thread_id, stage_id, floor, leader_card_id, member_ids) VALUES (9100, 9101, 3, 5002, '[]')`,
		`INSERT INTO extreme_teams(thread_id, stage_id, floor, leader_card_id, member_ids) VALUES (9100, 9102, 2, 5003, '[7001]')`,
	}
	for _, q := range stmts {
		if _, err := w.SQL().Exec(q); err != nil {
			t.Fatalf("預置資料失敗：%v\n%s", err, q)
		}
	}
	w.Close()
	tool := findTool(mcpTools(api), "tos_extreme_rank")
	if tool == nil {
		t.Fatal("找不到 tos_extreme_rank")
	}

	// limit=1：此關共 2 隊、2 位不同隊長 → 排行被截斷，要提示改用 team_card。
	out, err := tool.Handler(map[string]any{"stage": float64(9101), "limit": float64(1)})
	if err != nil {
		t.Fatalf("rank limit: %v", err)
	}
	m := out.(map[string]any)
	note, _ := m["note"].(string)
	if !strings.Contains(note, "排行只列前 1 名") || !strings.Contains(note, "team_card") {
		t.Fatalf("排行截斷時應提示 team_card：%q", note)
	}
	if !strings.HasSuffix(note, "（不受排行截斷影響）；可調高 limit（上限 200）或縮小範圍。") {
		t.Fatalf("排行截斷 note 結尾文案不符：%q", note)
	}
	if m["leaders_truncated"] != true || m["members_truncated"] != true {
		t.Fatalf("截斷時應標 leaders_truncated／members_truncated：%#v", m)
	}
	if _, has := m["teams"]; has {
		t.Fatalf("未帶 teams=true 不應回傳隊伍明細：%#v", m)
	}

	// limit 到上限 200 時改提示已達上限（不再建議調高）：需要超過 200 位隊長。
	atCapStmts := []string{
		`INSERT INTO stages(id, page, name, category, open_record) VALUES (9103, 'p', '截斷測試關 C', '', '[]')`,
		`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<201)
		 INSERT INTO extreme_teams(thread_id, stage_id, floor, leader_card_id, member_ids)
		 SELECT 9100, 9103, x+1, 80000+x, '[]' FROM n`,
	}
	w2, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	for _, q := range atCapStmts {
		if _, err := w2.SQL().Exec(q); err != nil {
			t.Fatalf("預置 200 筆資料失敗：%v\n%s", err, q)
		}
	}
	w2.Close()
	out, err = tool.Handler(map[string]any{"stage": float64(9103), "limit": float64(200)})
	if err != nil {
		t.Fatalf("rank limit=200: %v", err)
	}
	atCap, _ := out.(map[string]any)["note"].(string)
	if !strings.HasSuffix(atCap, "（不受排行截斷影響）；已達 limit 上限 200。") {
		t.Fatalf("limit=200 截斷 note 應提示已達上限：%q", atCap)
	}

	// limit 大於隊數：沒有截斷，不應有 note。
	out, err = tool.Handler(map[string]any{"stage": float64(9101)})
	if err != nil {
		t.Fatalf("rank default: %v", err)
	}
	if _, has := out.(map[string]any)["note"]; has {
		t.Fatalf("未截斷不應加 note：%#v", out)
	}

	// limit 剛好等於 members 數量（3 張不同卡）：沒有截斷，不應誤加 note。
	out, err = tool.Handler(map[string]any{"stage": float64(9101), "limit": float64(3)})
	if err != nil {
		t.Fatalf("rank limit=3: %v", err)
	}
	exact := out.(map[string]any)
	if _, has := exact["note"]; has {
		t.Fatalf("筆數剛好等於 limit 不算截斷，不應加 note：%#v", out)
	}
	if _, has := exact["members_truncated"]; has {
		t.Fatalf("筆數剛好等於 limit 不應標 members_truncated：%#v", out)
	}

	// card 模式：7001 出現在 2 個關卡；limit=1 要標 truncated，預設 limit 完整列出。
	out, err = tool.Handler(map[string]any{"card": float64(7001), "limit": float64(1)})
	if err != nil {
		t.Fatalf("rank card limit: %v", err)
	}
	m = out.(map[string]any)
	stages, _ := m["stages"].([]db.ExtremeCardStageRow)
	if m["mode"] != "card" || m["truncated"] != true || m["returned"] != 1 || len(stages) != 1 {
		t.Fatalf("card limit=1 應截斷為 1 關：%#v", m)
	}
	if note, _ := m["note"].(string); !strings.Contains(note, "僅列前 1 個") {
		t.Fatalf("card 截斷 note 不符：%q", note)
	}
	out, err = tool.Handler(map[string]any{"card": float64(7001)})
	if err != nil {
		t.Fatalf("rank card: %v", err)
	}
	m = out.(map[string]any)
	stages, _ = m["stages"].([]db.ExtremeCardStageRow)
	if len(stages) != 2 || m["returned"] != 2 {
		t.Fatalf("card 預設應列出全部 2 關：%#v", m)
	}
	if _, has := m["truncated"]; has {
		t.Fatalf("未截斷不應標 truncated：%#v", m)
	}
}

// stage 模式的 threads 來源要以隊伍實際帶的 thread_id 為主：跨月／整年彙整串
// 的 extreme_threads.stage_id 可能不是隊伍所在的關卡（例如 0 或主標題月份），
// 只比 stage_id 會漏列真正的來源彙整串。
func TestMCPExtremeRankThreadsFromTeams(t *testing.T) {
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	stmts := []string{
		`INSERT INTO stages(id, page, name, category, open_record) VALUES (9201, 'p', '跨月挑戰關', '', '[]')`,
		`INSERT INTO extreme_threads(thread_id, title, author, posted_at, sheet_id, stage_hint, stage_id, official_stage_id, record_count, status, error, fetched_at)
			VALUES (8300, '【討論】2025年挑戰任務 LV.10 通關隊長彙整', 'op', '2026-12-01 10:00:00', 'SHEETX00000000000000001', '', 0, 0, 1, 'ok', '', '2026-12-15T01:00:00Z')`,
		`INSERT INTO extreme_threads(thread_id, title, author, posted_at, sheet_id, stage_hint, stage_id, official_stage_id, record_count, status, error, fetched_at)
			VALUES (8301, '【討論】#1 跨月挑戰關 通關隊長彙整', 'op', '2026-12-01 10:00:00', 'SHEETX00000000000000002', '', 9201, 0, 0, 'ok', '', '2026-12-15T00:30:00Z')`,
		`INSERT INTO extreme_teams(thread_id, sheet_id, gid, tab_name, section, stage_id, floor, leader_card_id, member_ids)
			VALUES (8300, 'SHEETX00000000000000001', '1', '12月-LV10', '12月-LV10', 9201, 12, 11201, '[]')`,
	}
	for _, q := range stmts {
		if _, err := w.SQL().Exec(q); err != nil {
			t.Fatalf("預置資料失敗：%v\n%s", err, q)
		}
	}
	w.Close()

	tool := findTool(mcpTools(api), "tos_extreme_rank")
	if tool == nil {
		t.Fatal("找不到 tos_extreme_rank")
	}
	out, err := tool.Handler(map[string]any{"stage": float64(9201)})
	if err != nil {
		t.Fatalf("rank: %v", err)
	}
	m := out.(map[string]any)
	threads, _ := m["threads"].([]map[string]any)
	if len(threads) != 2 {
		t.Fatalf("threads 應同時含隊伍來源 8300 與 stage_id 對到的 8301：%#v", m["threads"])
	}
	if threads[0]["thread_id"] != int64(8300) || threads[0]["fetched_at"] != "2026-12-15T01:00:00Z" || threads[1]["thread_id"] != int64(8301) {
		t.Fatalf("threads = %#v", threads)
	}
}

// 極限通關新鮮度：彙整串回文可能比試算表新（表由串主更新），
// tos_extreme_rank 需把「比已入庫最後樓層新」的回文掛在 threads 並附註，
// 且工具說明要提醒：team_card/排行查無時不可直接說沒有。
func TestMCPExtremeRankReplyFreshness(t *testing.T) {
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	stmts := []string{
		`INSERT INTO stages(id, page, name, category, open_record) VALUES (9302, 'p', '新鮮度測試關 地獄級', '', '[]')`,
		`INSERT INTO cards(id, name) VALUES (12001, '既有隊長')`,
		`INSERT INTO extreme_threads(thread_id, title, sheet_id, stage_id, record_count, status, fetched_at)
			VALUES (9400, '【討論】新鮮度測試關 通關隊長彙整', 'S', 9302, 1, 'ok', '2026-12-21T17:50:00Z')`,
		`INSERT INTO extreme_teams(thread_id, stage_id, floor, leader_card_id, member_ids)
			VALUES (9400, 9302, 11, 12001, '[]')`,
		`INSERT INTO forum_replies(thread_id, floor, author, posted_at, body) VALUES
			(9400, 11, 'a', '2026-12-21 20:00:00', '12001/1/1'),
			(9400, 12, 'Azisses123', '2026-12-22 02:14:39', '11288/47/1 全片 沒救了 [圖片]'),
			(9400, 13, 'someone', '2026-12-22 02:20:00', '11288/48/1 排行')`,
	}
	for _, q := range stmts {
		if _, err := w.SQL().Exec(q); err != nil {
			t.Fatalf("預置資料失敗：%v\n%s", err, q)
		}
	}
	w.Close()

	tool := findTool(mcpTools(api), "tos_extreme_rank")
	if tool == nil {
		t.Fatal("找不到 tos_extreme_rank")
	}
	for _, want := range []string{"new_replies", "回文可能比試算表新", "tos_forum_get"} {
		if !strings.Contains(tool.Description, want) {
			t.Errorf("tos_extreme_rank 工具說明缺少新鮮度提醒 %q", want)
		}
	}
	for name, prompt := range map[string]string{
		"mcpInstructions": mcpInstructions,
	} {
		for _, want := range []string{"new_replies", "回文可能比試算表新"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("%s 缺少新鮮度提醒 %q", name, want)
			}
		}
	}

	// 表上目前只有樓層 11；回文 12、13 比表新，必須列在 threads[].new_replies。
	out, err := tool.Handler(map[string]any{"stage": float64(9302), "team_card": float64(11288)})
	if err != nil {
		t.Fatalf("rank stage: %v", err)
	}
	m := out.(map[string]any)
	threads, _ := m["threads"].([]map[string]any)
	if len(threads) != 1 {
		t.Fatalf("threads = %#v", m["threads"])
	}
	th := threads[0]
	if th["last_team_floor"] != 11 || th["new_reply_count"] != 2 {
		t.Fatalf("新鮮度欄位 = %#v", th)
	}
	briefs, _ := th["new_replies"].([]db.ExtremeReplyBrief)
	if len(briefs) != 2 || briefs[0].Floor != 12 || briefs[1].Floor != 13 ||
		briefs[0].Author != "Azisses123" || !strings.Contains(briefs[0].Excerpt, "11288/47/1 全片") {
		t.Fatalf("new_replies = %#v", briefs)
	}
	note, _ := m["note"].(string)
	for _, want := range []string{"彙整串回文比試算表新", "其後還有 2 則回文", "最新樓層 13", "11288/48/1 排行", "new_replies", "tos_forum_get"} {
		if !strings.Contains(note, want) {
			t.Errorf("note 缺少 %q：%s", want, note)
		}
	}
}
