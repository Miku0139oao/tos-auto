package refresh

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/officialnews"
)

// RunNews 同步神魔之塔官方網站消息（official_news）：
//   - 第一次、DB 為空 → 整頁全量下載（約 34 頁、3,400 篇）；距上次全量對帳超過
//     7 天 → diff 全量對帳（只列 ID＋modified，只重抓新增／修改的文章）；
//   - 其餘 → 以 modified_after 增量（每次 1 個請求；無變更時仍會冪等重抓最新 1 篇）。
//
// 與其他刷新共用檔案鎖（撞鎖回「已在執行中」；cron 以 serialQueue 排隊）。
// Options.Delay 為每頁之間節流（<=0 時用 150ms）；Options.News 供測試覆寫來源。
func RunNews(ctx context.Context, opts Options) (Summary, error) {
	var sum Summary
	sum.StartedAt = time.Now().UTC().Format(time.RFC3339)
	logf := func(format string, args ...any) {
		if opts.Logf != nil {
			opts.Logf(format, args...)
		}
	}
	if strings.TrimSpace(opts.DBPath) == "" {
		return sum, fmt.Errorf("refresh: 缺少 DBPath")
	}
	lockPath := opts.LockPath
	if lockPath == "" {
		lockPath = opts.DBPath + ".refresh.lock"
	}
	release, err := AcquireLock(lockPath)
	if err != nil {
		return sum, err
	}
	defer release()

	database, err := db.Open(opts.DBPath)
	if err != nil {
		return sum, fmt.Errorf("refresh: 開啟資料庫: %w", err)
	}
	defer database.Close()

	start := time.Now()
	newsOpts := opts.News
	newsOpts.Logf = logf
	if newsOpts.Delay <= 0 && opts.Delay > 0 {
		newsOpts.Delay = opts.Delay
	}
	if newsOpts.Delay <= 0 {
		newsOpts.Delay = 150 * time.Millisecond
	}
	res, serr := officialnews.Sync(ctx, database, newsOpts)
	stage := Stage{Name: "official_news", Rows: int64(res.Fetched), Ms: time.Since(start).Milliseconds()}
	var firstErr error
	if serr != nil {
		stage.Err = serr.Error()
		firstErr = fmt.Errorf("official_news: %w", serr)
	}
	sum.Stages = append(sum.Stages, stage)
	sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	sum.OK = firstErr == nil
	return sum, firstErr
}
