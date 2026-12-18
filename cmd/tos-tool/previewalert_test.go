package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// TestReportPreviewAdjustments 驗證關卡調整的告警回報：首次呼叫只建立游標、
// 不回報歷史；之後只回報游標之後的新紀錄並推進游標；沒有新紀錄就不重複告警。
func TestReportPreviewAdjustments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tos.db")
	database, err := db.Open(path)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	oldAt := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	if err := database.RecordFloorPreviewSnapshot(nil, []db.FloorPreviewChange{
		{FloorID: 111, DetectedAt: oldAt, Headline: "舊調整"},
	}); err != nil {
		t.Fatalf("建立舊紀錄: %v", err)
	}
	database.Close()

	var alerts []string
	alert := func(msg string) { alerts = append(alerts, msg) }
	logf := func(string, ...any) {}

	// 首次：游標不存在 → 只建立游標，不回報既有紀錄。
	reportPreviewAdjustments(path, "測試", alert, logf)
	if len(alerts) != 0 {
		t.Fatalf("首次部署不該回報歷史：%v", alerts)
	}

	// 游標之後新增一筆調整 → 應回報。
	newAt := time.Now().UTC().Add(time.Second).Format(time.RFC3339)
	d2, err := db.Open(path)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	if err := d2.RecordFloorPreviewSnapshot(nil, []db.FloorPreviewChange{
		{FloorID: 222, DetectedAt: newAt, Headline: "第3／4波敵技對調：敵技 1⇄敵技 2"},
	}); err != nil {
		t.Fatalf("建立新紀錄: %v", err)
	}
	d2.Close()

	reportPreviewAdjustments(path, "測試", alert, logf)
	if len(alerts) != 1 {
		t.Fatalf("應告警 1 次，got %d", len(alerts))
	}
	if !strings.Contains(alerts[0], "floor 222") || !strings.Contains(alerts[0], "敵技對調") {
		t.Fatalf("告警內容不符：%q", alerts[0])
	}
	if strings.Contains(alerts[0], "floor 111") {
		t.Fatalf("不該回報游標前的舊紀錄：%q", alerts[0])
	}

	// 再呼叫一次：沒有新紀錄，不再告警。
	reportPreviewAdjustments(path, "測試", alert, logf)
	if len(alerts) != 1 {
		t.Fatalf("重複回報：%d 次", len(alerts))
	}
}
