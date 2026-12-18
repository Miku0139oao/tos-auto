package extreme

import (
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// SelectHotThreads：活躍窗、新串、no_sheet、no_stage 重試、錯誤冷卻、新回文、
// 定期刷新與共用試算表去重。
func TestSelectHotThreads(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	ts := func(ago time.Duration) string { return now.Add(-ago).Format(time.RFC3339) }
	// links 需依 ForumFetchedAt 新到舊排序（ExtremeForumLinks 的順序）。
	links := []db.ExtremeForumLink{
		// 新串尚未匯入（論壇 5 分鐘前更新）→ 必選。
		{ThreadID: 2, ForumFetchedAt: ts(5 * time.Minute)},
		// 有新回文（論壇 10 分鐘前更新晚於 extreme 2 小時前）→ 選，並佔住試算表 S1。
		{ThreadID: 8, ForumFetchedAt: ts(10 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 8, Status: "ok", SheetID: "S1", FetchedAt: ts(2 * time.Hour)}},
		// 共用同一本表 S1 的另一串 → 被去重（S1 會整本重建並同步對齊）。
		{ThreadID: 9, ForumFetchedAt: ts(20 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 9, Status: "ok", SheetID: "S1", FetchedAt: ts(3 * time.Hour)}},
		// no_sheet，但該次嘗試晚於論壇最後更新（沒有新回文）→ 略過。
		{ThreadID: 3, ForumFetchedAt: ts(25 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 3, Status: "no_sheet", FetchedAt: ts(20 * time.Minute)}},
		// no_stage 但 20 分鐘前才試過（未滿 1 小時）→ 略過。
		{ThreadID: 4, ForumFetchedAt: ts(30 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 4, Status: "no_stage", SheetID: "S4", FetchedAt: ts(20 * time.Minute)}},
		// no_stage 已超過 1 小時 → 重試。
		{ThreadID: 5, ForumFetchedAt: ts(31 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 5, Status: "no_stage", SheetID: "S5", FetchedAt: ts(2 * time.Hour)}},
		// 上次錯誤 5 分鐘前（未滿 15 分鐘）→ 冷卻中。
		{ThreadID: 6, ForumFetchedAt: ts(32 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 6, Status: "ok", SheetID: "S6", Error: "boom", FetchedAt: ts(5 * time.Minute)}},
		// 上次錯誤 16 分鐘前 → 重試。
		{ThreadID: 7, ForumFetchedAt: ts(33 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 7, Status: "ok", SheetID: "S7", Error: "boom", FetchedAt: ts(16 * time.Minute)}},
		// 沒有任何變化但超過 24 小時未刷新 → 定期重刷。
		{ThreadID: 10, ForumFetchedAt: ts(40 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 10, Status: "ok", SheetID: "S10", FetchedAt: ts(25 * time.Hour)}},
		// 沒有新回文（論壇 2 小時前更新早於 extreme 1 小時前的匯入）、未滿 24 小時 → 略過。
		{ThreadID: 11, ForumFetchedAt: ts(2 * time.Hour), Extreme: &db.ExtremeThread{
			ThreadID: 11, Status: "ok", SheetID: "S11", FetchedAt: ts(1 * time.Hour)}},
		// 論壇最後更新早於活躍窗（10 天前）→ 不處理，即使 extreme 很舊。
		{ThreadID: 1, ForumFetchedAt: ts(10 * 24 * time.Hour), Extreme: &db.ExtremeThread{
			ThreadID: 1, Status: "ok", SheetID: "S0", FetchedAt: ts(30 * 24 * time.Hour)}},
		// no_sheet 但論壇頁在那之後有新回文（2 小時前）→ 重抓討論串頁，
		// 確認第一樓是否事後補上試算表連結。
		{ThreadID: 12, ForumFetchedAt: ts(45 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 12, Status: "no_sheet", FetchedAt: ts(2 * time.Hour)}},
		// 討論串頁讀取失敗（parse_error）5 分鐘前才試過 → 冷卻中略過。
		{ThreadID: 14, ForumFetchedAt: ts(46 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 14, Status: "parse_error", Error: "boom", FetchedAt: ts(5 * time.Minute)}},
		// parse_error 16 分鐘前（超過 15 分鐘錯誤冷卻）→ 重試。
		{ThreadID: 15, ForumFetchedAt: ts(47 * time.Minute), Extreme: &db.ExtremeThread{
			ThreadID: 15, Status: "parse_error", Error: "boom", FetchedAt: ts(16 * time.Minute)}},
	}
	got := SelectHotThreads(links, HotSelection{Now: now})
	want := []int64{2, 8, 5, 7, 10, 12, 15}
	if len(got) != len(want) {
		t.Fatalf("SelectHotThreads = %v，預期 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("SelectHotThreads = %v，預期 %v", got, want)
		}
	}
	// Limit 限制本輪串數。
	if lim := SelectHotThreads(links, HotSelection{Now: now, Limit: 3}); len(lim) != 3 || lim[0] != 2 || lim[1] != 8 || lim[2] != 5 {
		t.Fatalf("Limit=3 → %v，預期 [2 8 5]", lim)
	}
	// 時間大幅往後（所有論壇更新都超出活躍窗）→ 沒有候選。
	if none := SelectHotThreads(links, HotSelection{Now: now.Add(20 * 24 * time.Hour)}); len(none) != 0 {
		t.Fatalf("活躍窗外應無候選，got %v", none)
	}
}
