// Package officialnews 同步神魔之塔官方網站（towerofsaviors.com）的官方消息。
//
// 資料來源：官網是 WordPress 站台，REST API（wp-json）需登入，但 WordPress.com
// 的公開 REST API（public-api.wordpress.com/rest/v1.1/sites/towerofsaviors.com）
// 可匿名讀取全部文章（3,400 篇、2008 年至今），含標題、日期、HTML 內文、分類與
// 封面圖（見 client.go）。Sync 把文章轉成 official_news 資料列：
//
//   - 標題：WP 標題含 HTML 實體與 <br>，一律還原為純文字；
//   - 內文：以白名單清理 HTML（data 表列的 content_html）——只留結構標籤，
//     移除樣式／腳本／事件屬性；圖片改寫為 i0.wp.com 縮圖（原圖可達 8MB）；
//     YouTube 嵌入改為 youtube-nocookie；其餘 iframe 丟棄（見 sanitize.go）；
//   - 純文字（content_text）與摘要（summary）：供搜尋與 MCP 工具使用；
//   - 主要分類（category）：標題以「慶祝活動」開頭者歸為「慶祝活動」系列，
//     其餘依官方分類優先序挑一個顯示分類（見 DeriveCategory）。
//
// Sync 走增量：以 meta.official_news_watermark（最後修改時間）查
// modified_after，只抓被新增或改過的文章；第一次整頁全量下載，之後每週一次
// 做 diff 全量對帳（只列 ID＋modified、只重抓新增／修改的文章），並同步刪除
// 官方已下架的文章（逐篇向官方確認，見 sync.go）。live.go 是不經過 DB 的即時
// 查詢（MCP 工具 tos_official_news 的 live:true）。
package officialnews
