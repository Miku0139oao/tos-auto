// 社群時光牌簡稱學習：由 forum_replies 語料重建 timecard_nicknames 表。
// 掛在論壇刷新（RunForumHot 每次快掃後、RunWeekly 論壇段結束）與獨立子命令
// `tos-tool refresh nicknames`；幂等、不發網路請求。
package refresh

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/chronon"
	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// RefreshTimeCardNicknames 以資料庫既有的 forum_replies 回文重建
// timecard_nicknames（幂等：每次全量替換）。官方牌名取自 toolapi.TimeCardCodex，
// 用來把關含否定／動詞前綴的候選（例如「無奈牌」合法、「無司牌」是雜訊）。
func RefreshTimeCardNicknames(database *db.DB) (chronon.LearnSummary, error) {
	return RefreshTimeCardNicknamesContext(context.Background(), database)
}

// RefreshTimeCardNicknamesContext 與 RefreshTimeCardNicknames 相同，但隨 ctx 中止
// （供 refresh 階段與 `tos-tool refresh nicknames` 的逾時使用）。
func RefreshTimeCardNicknamesContext(ctx context.Context, database *db.DB) (chronon.LearnSummary, error) {
	return chronon.LearnContext(ctx, database, toolapi.TimeCardNames(), time.Now())
}

// RunNicknames 是 `tos-tool refresh nicknames` 的入口：只讀既有語料重建簡稱表，
// 不抓任何外部網路資源。與其他 refresh 模式共用防重入鎖。
func RunNicknames(ctx context.Context, opts Options) (Summary, error) {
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
	if err := ctx.Err(); err != nil {
		return sum, err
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
	stage := Stage{Name: "timecard_nicknames"}
	var firstErr error
	res, lerr := RefreshTimeCardNicknamesContext(ctx, database)
	if lerr != nil {
		stage.Err = lerr.Error()
		firstErr = fmt.Errorf("timecard_nicknames: %w", lerr)
	} else {
		stage.Rows = int64(res.Learned)
		logf("時光牌簡稱：回文語料 %d 則、學到 %d 個簡稱", res.Replies, res.Learned)
	}
	stage.Ms = time.Since(start).Milliseconds()
	sum.Stages = append(sum.Stages, stage)
	sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	sum.OK = firstErr == nil
	return sum, firstErr
}
