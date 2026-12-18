package main

import (
	"fmt"

	"github.com/robfig/cron/v3"
)

// newsSlots 是官方網站消息（official_news）的同步時段（cron 運算式，伺服器時區＝台灣時間 UTC+8）。
//
// 依官網 2025-12～2026-12 的發佈時間分析：發文集中在平日白天，週末幾乎沒有
// （近一年 0 篇；上次週末發文是 2024-07）——
//   - 週四 17:00 新聞稿（整點，固定）；
//   - 週五 18:00（43 篇）與 18:05（37 篇）慶祝活動／公告，18:xx～19:12 零散；
//   - 週一 09:53–12:26 故事批次、12:00–13:00 版本更新；週二至週四日間零散；
//   - 文章修改（modified）也集中在平日 10–19 時。
//
// 共 11 條運算式、每週 25 次（原本每 30 分鐘是 336 次／週）。模擬近一年
// 289 篇：中位數 5 分鐘入庫、94% 在 3 小時內；每次增量只發 1 個請求
// （無變更時仍會冪等重抓最新 1 篇）。每 7 天由 Sync 自動改走 diff 全量對帳。
var newsSlots = []struct {
	Spec  string // cron 運算式（分 時 日 月 週）
	Label string // 觸發時寫入 log／告警的字樣
}{
	{"5 17 * * 4", "排程 四 17:05"},
	{"5 18 * * 5", "排程 五 18:05"},
	{"35 18 * * 5", "排程 五 18:35"},
	{"5 19 * * 5", "排程 五 19:05"},
	{"55 9 * * 1", "排程 一 09:55"},
	{"50 11 * * 1", "排程 一 11:50"},
	{"5 12 * * 1", "排程 一 12:05"},
	{"5 13 * * 1", "排程 一 13:05"},
	{"5 10 * * 1-5", "排程 平日 10:05"},
	{"5 15 * * 1-5", "排程 平日 15:05"},
	{"5 21 * * *", "排程 每日 21:05"},
}

// registerNewsSlots 把 newsSlots 全部註冊到 cron；每條觸發時以 runNews(label) 執行
// （呼叫端傳入的 runNews 負責包 serialQueue 的 q.submit）。
func registerNewsSlots(c *cron.Cron, runNews func(trigger string)) error {
	for _, slot := range newsSlots {
		slot := slot
		if _, err := c.AddFunc(slot.Spec, func() { runNews(slot.Label) }); err != nil {
			return fmt.Errorf("news 排程 %q（%s）: %w", slot.Spec, slot.Label, err)
		}
	}
	return nil
}

// newsSlotsDescription 是排程內容的人類可讀摘要（啟動 log 與文件用）。
func newsSlotsDescription() string {
	return "官方網站消息依發佈時段同步（週四 17:05；週五 18:05／18:35／19:05；週一 09:55／11:50／12:05／13:05；平日 10:05／15:05；每日 21:05——每週 25 次〔official_news〕）"
}
