package main

// code review 修正的迴歸測試（F29/F32/F34/F35/F79；F30/F33/F36 為站台專用，公開子集未含）。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/official"
)

// TestReviewFixF29OfficialSecretConfigRedacted：官方金鑰本體不得出現在 status／
// list／fetch 的 JSON 或文字輸出，只保留 *_set 與 *_fp。
func TestReviewFixF29OfficialSecretConfigRedacted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	secret := map[string]string{
		"version_key":                "SECRET_VERSION_KEY_123",
		official.AssetKeyConfig:      "SECRET_ASSET_KEY_456",
		"floor_key":                  "SECRET_FLOOR_KEY_789",
		official.GameCryptoKeyConfig: "SECRET_GAME_CRYPTO_KEY_abc",
		official.GameSignKeyConfig:   "SECRET_GAME_SIGN_KEY_def",
	}
	for k, v := range secret {
		if err := d.SetOfficialConfig(k, v); err != nil {
			t.Fatalf("SetOfficialConfig(%s): %v", k, err)
		}
	}
	for k, v := range map[string]string{
		"version":       "2026.701",
		"asset_key_fp":  "sha256:assetfp",
		"floor_key_fp":  "sha256:floorfp",
		"imported_at":   "2026-12-23T00:00:00Z",
		"import_status": "ok",
		"index_tables":  "3",
		"source_url":    "https://example/index",
	} {
		if err := d.SetOfficialConfig(k, v); err != nil {
			t.Fatalf("SetOfficialConfig(%s): %v", k, err)
		}
	}
	d.Close()

	assertNoSecrets := func(label, out string) {
		t.Helper()
		for k, v := range secret {
			if strings.Contains(out, v) {
				t.Errorf("%s 輸出洩漏金鑰 %s 的本體", label, k)
			}
		}
	}

	// status --json：config 不再含金鑰欄位，改以 *_set 表示。
	statusJSON := captureStdout(t, func() error {
		return cmdOfficialStatus([]string{"--db", path, "--json"})
	})
	assertNoSecrets("official status --json", statusJSON)
	var statusDoc struct {
		TableCount int               `json:"table_count"`
		Config     map[string]string `json:"config"`
	}
	if err := json.Unmarshal([]byte(statusJSON), &statusDoc); err != nil {
		t.Fatalf("status JSON 解析失敗: %v\n%s", err, statusJSON)
	}
	if statusDoc.Config["version"] != "2026.701" || statusDoc.Config["asset_key_fp"] != "sha256:assetfp" {
		t.Fatalf("status config 遺失非金鑰欄位: %+v", statusDoc.Config)
	}
	for _, k := range []string{"version_key", "asset_key", "floor_key", "game_crypto_key", "game_sign_key"} {
		if _, ok := statusDoc.Config[k]; ok {
			t.Errorf("status --json config 仍包含金鑰欄位 %s", k)
		}
		if statusDoc.Config[k+"_set"] != "true" {
			t.Errorf("status --json config 缺少 %s_set=true: %+v", k, statusDoc.Config)
		}
	}

	// status 文字：不再印 version_key 本體。
	statusText := captureStdout(t, func() error {
		return cmdOfficialStatus([]string{"--db", path})
	})
	assertNoSecrets("official status", statusText)
	if !strings.Contains(statusText, "version_key 已設定") {
		t.Errorf("status 文字應標示 version_key 已設定: %q", statusText)
	}

	// list --json 與文字。
	listJSON := captureStdout(t, func() error {
		return cmdOfficialList([]string{"--db", path, "--json"})
	})
	assertNoSecrets("official list --json", listJSON)
	var listDoc map[string]any
	if err := json.Unmarshal([]byte(listJSON), &listDoc); err != nil {
		t.Fatalf("list JSON 解析失敗: %v\n%s", err, listJSON)
	}
	if _, ok := listDoc["version_key"]; ok {
		t.Errorf("list --json 仍輸出 version_key 本體")
	}
	if v, _ := listDoc["version_key_set"].(bool); !v {
		t.Errorf("list --json version_key_set = %v，應為 true", listDoc["version_key_set"])
	}
	listText := captureStdout(t, func() error {
		return cmdOfficialList([]string{"--db", path})
	})
	assertNoSecrets("official list", listText)
	if !strings.Contains(listText, "version_key 已設定") {
		t.Errorf("list 文字應標示 version_key 已設定: %q", listText)
	}

	// fetch --json 結構不再有 version_key 欄位。
	fetchJSON, err := json.Marshal(officialFetchJSON{Version: "2026.701", VersionKeySet: true})
	if err != nil {
		t.Fatalf("marshal officialFetchJSON: %v", err)
	}
	if strings.Contains(string(fetchJSON), `"version_key":`) {
		t.Errorf("officialFetchJSON 仍輸出 version_key 欄位: %s", fetchJSON)
	}
	if !strings.Contains(string(fetchJSON), `"version_key_set":true`) {
		t.Errorf("officialFetchJSON 應輸出 version_key_set: %s", fetchJSON)
	}
}

// TestReviewFixF30AdminStatsActiveTokens：帶期限（RFC3339）的 token 應計入有效數。
func TestReviewFixF32PreviewAdjustmentsOverPage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	d.Close()

	var alerts []string
	alert := func(msg string) { alerts = append(alerts, msg) }
	logf := func(string, ...any) {}

	// 首次：建立游標。
	reportPreviewAdjustments(path, "測試", alert, logf)
	if len(alerts) != 0 {
		t.Fatalf("首次部署不該回報歷史: %v", alerts)
	}

	// 單次掃描 150 關共用同一個 detected_at。
	newAt := time.Now().UTC().Add(time.Second).Format(time.RFC3339)
	d, err = db.Open(path)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	changes := make([]db.FloorPreviewChange, 0, 150)
	for i := 0; i < 150; i++ {
		changes = append(changes, db.FloorPreviewChange{
			FloorID: 1000 + i, DetectedAt: newAt, Headline: fmt.Sprintf("調整 %d", i),
		})
	}
	if err := d.RecordFloorPreviewSnapshot(nil, changes); err != nil {
		t.Fatalf("RecordFloorPreviewSnapshot: %v", err)
	}
	d.Close()

	reportPreviewAdjustments(path, "測試", alert, logf)
	if len(alerts) != 1 {
		t.Fatalf("應告警 1 次，got %d", len(alerts))
	}
	if !strings.Contains(alerts[0], "150 關內容變更") {
		t.Errorf("告警總數應為實際 150 筆（非頁面長度）: %q", alerts[0])
	}
	if !strings.Contains(alerts[0], "另有 142 關") {
		t.Errorf("告警應標示另有 142 關: %q", alerts[0])
	}
	if !strings.Contains(alerts[0], "floor 1000") || !strings.Contains(alerts[0], "floor 1007") {
		t.Errorf("告警應列出前 8 關: %q", alerts[0])
	}
	if strings.Contains(alerts[0], "floor 1008") {
		t.Errorf("告警只列 8 關明細: %q", alerts[0])
	}

	// 游標已推進；不重複回報。
	reportPreviewAdjustments(path, "測試", alert, logf)
	if len(alerts) != 1 {
		t.Fatalf("重複回報：%d 次", len(alerts))
	}

	// 同一個 detected_at 之後又新增一筆（id 較大）：複合游標必須仍能抓到。
	d, err = db.Open(path)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	if err := d.RecordFloorPreviewSnapshot(nil, []db.FloorPreviewChange{
		{FloorID: 2000, DetectedAt: newAt, Headline: "同時間戳後續調整"},
	}); err != nil {
		t.Fatalf("RecordFloorPreviewSnapshot(同時間戳): %v", err)
	}
	d.Close()

	reportPreviewAdjustments(path, "測試", alert, logf)
	if len(alerts) != 2 {
		t.Fatalf("同時間戳後續紀錄應再告警一次，got %d", len(alerts))
	}
	if !strings.Contains(alerts[1], "1 關內容變更") || !strings.Contains(alerts[1], "floor 2000") {
		t.Errorf("同時間戳後續告警內容不符: %q", alerts[1])
	}
	reportPreviewAdjustments(path, "測試", alert, logf)
	if len(alerts) != 2 {
		t.Fatalf("再次重複回報：%d 次", len(alerts))
	}
}

// TestReviewFixF33SiteStatsNeedsExistingDB：site-stats 必須沿用 --db／TOS_DB／
// 預設路徑並在資料庫不存在時明確失敗，不得建立空 DB 輸出全零 live.json。
func TestReviewFixF34AdjustmentsNewestFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	now := time.Now().UTC()
	changes := []db.FloorPreviewChange{
		{FloorID: 11, DetectedAt: now.Add(-4 * time.Hour).Format(time.RFC3339), Headline: "A"},
		{FloorID: 12, DetectedAt: now.Add(-3 * time.Hour).Format(time.RFC3339), Headline: "B"},
		{FloorID: 13, DetectedAt: now.Add(-2 * time.Hour).Format(time.RFC3339), Headline: "C"},
		{FloorID: 14, DetectedAt: now.Add(-1 * time.Hour).Format(time.RFC3339), Headline: "D"},
		{FloorID: 15, DetectedAt: now.Add(-1 * time.Hour).Format(time.RFC3339), Headline: "E"},
	}
	if err := d.RecordFloorPreviewSnapshot(nil, changes); err != nil {
		t.Fatalf("RecordFloorPreviewSnapshot: %v", err)
	}
	d.Close()

	out := captureStdout(t, func() error {
		return cmdOfficialAdjustments([]string{"--db", path, "--json", "--limit", "3"})
	})
	var got []officialAdjustmentJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("adjustments JSON 解析失敗: %v\n%s", err, out)
	}
	wantFloors := []int{15, 14, 13}
	if len(got) != len(wantFloors) {
		t.Fatalf("筆數 = %d，want %d（%s）", len(got), len(wantFloors), out)
	}
	for i, want := range wantFloors {
		if got[i].FloorID != want {
			t.Fatalf("第 %d 筆 floor = %d，want %d（順序應為新到舊）", i, got[i].FloorID, want)
		}
	}
}

// TestReviewFixF35DiffSummaryNotCapped：--summary 彙總不得被明細的 5000 列上限截斷。
func TestReviewFixF35DiffSummaryNotCapped(t *testing.T) {
	const n = 5001
	diffs := make([]db.OfficialDiff, n)
	for i := range diffs {
		diffs[i] = db.OfficialDiff{
			Entity: "card", EntityID: strconv.Itoa(i), Field: "hp_max", Severity: "error",
			OfficialValue: "1", WikiValue: "2",
		}
	}
	if got := filterDiffs(diffs, "", "", "", len(diffs)+1, 0); len(got) != 5000 {
		t.Fatalf("明細路徑仍應夾在 5000 列上限，got %d", len(got))
	}
	all := filterAllDiffs(diffs, "", "", "")
	if len(all) != n {
		t.Fatalf("summary 應取全部 %d 筆，got %d", n, len(all))
	}
	run := db.OfficialDiffRun{ID: 1, Errors: n, CardsChecked: 10, Status: "ok"}
	out := captureStdout(t, func() error {
		return printDiffSummary(true, run, all)
	})
	var doc struct {
		Summary []struct {
			Count int `json:"count"`
		} `json:"summary"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("summary JSON 解析失敗: %v\n%s", err, out)
	}
	total := 0
	for _, b := range doc.Summary {
		total += b.Count
	}
	if total != n {
		t.Fatalf("summary bucket 總和 = %d，want %d（與 run.Errors 一致）", total, n)
	}
}

// TestReviewFixF36ServePreservesLongerToolTimeout：hosted serve 不得把
// tos_render_image 宣告的 2 分鐘逾時壓成 90 秒。
func TestReviewFixF79SendDiscordAllowedMentions(t *testing.T) {
	bodyCh := make(chan []byte, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodyCh <- b
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	msg := "[tos-ai 共用筆記投稿] @everyone <@1234567890> 請看 @here"
	sendDiscord(srv.URL, msg, nil)
	var body []byte
	select {
	case body = <-bodyCh:
	case <-time.After(5 * time.Second):
		t.Fatal("webhook 未收到請求")
	}
	var payload struct {
		Content         string `json:"content"`
		AllowedMentions struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("payload 非 JSON: %v\n%s", err, body)
	}
	if payload.Content != msg {
		t.Errorf("content = %q，want %q", payload.Content, msg)
	}
	if payload.AllowedMentions.Parse == nil || len(payload.AllowedMentions.Parse) != 0 {
		t.Errorf("allowed_mentions.parse 應為空陣列（停用 mention）: %s", body)
	}
	if !strings.Contains(string(body), `"allowed_mentions":{"parse":[]}`) {
		t.Errorf("payload 缺少 allowed_mentions.parse=[]: %s", body)
	}

	// 失敗路徑（logf=nil）不得 panic。
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failSrv.Close()
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("sendDiscord 失敗路徑 panic: %v", r)
			}
		}()
		sendDiscord(failSrv.URL, "x", nil)
	}()

	// 空 webhook 直接略過。
	sendDiscord("", "x", nil)
}
