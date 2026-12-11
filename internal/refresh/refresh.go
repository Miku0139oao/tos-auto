// Package refresh 提供每週資料更新的程式入口（tos-tool cron 子程序與
// `refresh weekly` 子命令共用）：
//   - RunWeekly：維基增量 → 隊伍技 → 論壇，各階段獨立、失敗不互相中斷；
//   - Canary：唯讀的每日巴哈連線檢查（不寫 DB）。
//
// 契約（docs/tos-ai-mcp/integration-spec.md §6）：
//   - 寫入只涉及遊戲與論壇表（users／agent_notes／usage_* 一律不碰）；
//   - 寫交易保持短小（爬蟲逐批 commit），不跨網路請求持有交易；
//   - 以鎖檔防止重入；失敗資訊放在 Summary 供告警使用。
package refresh

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/forum"
	"github.com/Miku0139oao/tos-auto/internal/scraper"
	"github.com/Miku0139oao/tos-auto/internal/teamskill"
)

// Options 是一次每日／每週更新的設定；零值即可用（DBPath 必填）。
type Options struct {
	// DBPath 是資料庫路徑（必填）。
	DBPath string
	// LockPath 是防重入鎖檔路徑；空值＝DBPath+".refresh.lock"。
	LockPath string
	// Days 是維基增量回溯天數（<=0 時用 8）。
	Days int
	// ForumPages 是論壇最新文章掃描頁數（<=0 時用 3；負值＝跳過論壇）。
	ForumPages int
	// SkipCards 跳過維基卡片／技能／敵技；SkipStages 跳過維基關卡；
	// SkipForum 跳過論壇（等同 ForumPages < 0）。
	SkipCards  bool
	SkipStages bool
	SkipForum  bool
	// SkipTeam 跳過 tos-tools 隊伍技（預設會更新；契約旗標之外的自選項）。
	SkipTeam bool
	// ForumMaxThreads 是論壇單次最多嘗試抓取的串數（<=0 時用 400）。
	ForumMaxThreads int
	// Delay 是外部請求的最小間隔（<=0 時用站方預設：維基 250ms、論壇 700ms）。
	Delay time.Duration
	// Logf 接收進度訊息（可為 nil）。
	Logf func(format string, args ...any)
}

// Stage 是單一階段的結果。
type Stage struct {
	Name    string `json:"name"`
	Rows    int64  `json:"rows"`
	Ms      int64  `json:"ms"`
	Skipped bool   `json:"skipped,omitempty"`
	Err     string `json:"error,omitempty"`
}

// Summary 是一次 RunWeekly 的完整結果（--json 直接輸出此結構）。
type Summary struct {
	StartedAt  string  `json:"started_at"`
	FinishedAt string  `json:"finished_at"`
	OK         bool    `json:"ok"`
	Stages     []Stage `json:"stages"`
}

// RunWeekly 執行每週更新：維基增量、隊伍技、論壇（皆可跳過）。
// 單一階段失敗不影響其他階段；回傳值包含各階段筆數與錯誤。
func RunWeekly(ctx context.Context, opts Options) (Summary, error) {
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
	release, err := acquireLock(lockPath)
	if err != nil {
		return sum, err
	}
	defer release()

	database, err := db.Open(opts.DBPath)
	if err != nil {
		return sum, fmt.Errorf("refresh: 開啟資料庫: %w", err)
	}
	defer database.Close()

	var firstErr error
	runStage := func(name string, fn func(context.Context) (int64, error)) {
		start := time.Now()
		rows, err := fn(ctx)
		st := Stage{Name: name, Rows: rows, Ms: time.Since(start).Milliseconds()}
		if err != nil {
			st.Err = err.Error()
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", name, err)
			}
		}
		sum.Stages = append(sum.Stages, st)
		logf("refresh %s：%d 列，%d ms%s", name, rows, st.Ms, errText(st.Err))
	}
	skipStage := func(name, reason string) {
		sum.Stages = append(sum.Stages, Stage{Name: name, Skipped: true})
		logf("refresh %s：跳過（%s）", name, reason)
	}

	// 1) 維基增量（卡片／技能／敵技、關卡）。
	if kinds, skip := wikiKinds(opts); skip {
		skipStage("wiki", "skip-cards 與 skip-stages 皆為 true")
	} else {
		runStage("wiki", func(ctx context.Context) (int64, error) {
			res, err := scraper.New(database, scraper.Options{
				Only:  kinds,
				Days:  opts.Days,
				Delay: opts.Delay,
				Logf:  logf,
			}).RunIncremental(ctx)
			return int64(res.Cards + res.Skills + res.Enemies + res.Stages), err
		})
	}

	// 2) 隊伍技（tos-tools monsterData.tsx）。
	if opts.SkipTeam {
		skipStage("team_skills", "skip-team")
	} else {
		runStage("team_skills", func(ctx context.Context) (int64, error) {
			res, err := teamskill.Fetch(ctx, teamskill.FetchOptions{})
			if err != nil {
				return 0, err
			}
			n, err := teamskill.Import(database, res.Cards)
			return int64(n), err
		})
	}

	// 3) 論壇（巴哈社群文章）。
	if opts.SkipForum || opts.ForumPages < 0 {
		skipStage("forum", "skip-forum")
	} else {
		runStage("forum", func(ctx context.Context) (int64, error) {
			pages := opts.ForumPages
			if pages == 0 {
				pages = 3
			}
			client := forum.NewClient()
			if opts.Delay > 0 {
				client.MinInterval = opts.Delay
			}
			im := &forum.Importer{DB: database, Client: client}
			fsum, err := im.Crawl(ctx, forum.Options{
				LatestPages: pages,
				MaxThreads:  opts.ForumMaxThreads,
				Refresh:     true,
				Progress:    func(msg string) { logf("forum: %s", msg) },
			})
			if err != nil {
				return 0, err
			}
			// Crawl 對個別串的失敗是回 (summary, nil)；整批失敗或清單解析
			// 0 筆必須當成階段錯誤，否則 RunWeekly 會誤報成功並寫入
			// refresh_ok_at（integration-spec §6：0 筆即告警）。
			if fsum.ListingRefs == 0 {
				return int64(fsum.Stored), fmt.Errorf("列表解析 0 筆，版面可能已變更")
			}
			if fsum.Stored == 0 && fsum.Failed > 0 {
				return 0, fmt.Errorf("%d 串全部抓取失敗（例：%s）", fsum.Failed, firstError(fsum.Errors))
			}
			if fsum.Failed > 0 {
				logf("forum：%d 串失敗（例：%s）", fsum.Failed, firstError(fsum.Errors))
			}
			return int64(fsum.Stored), nil
		})
	}

	if firstErr == nil {
		if err := database.SetMeta("refresh_ok_at", time.Now().UTC().Format(time.RFC3339)); err != nil {
			firstErr = fmt.Errorf("meta: 寫入 refresh_ok_at: %w", err)
		}
	}
	sum.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	sum.OK = firstErr == nil
	return sum, firstErr
}

func errText(s string) string {
	if s == "" {
		return ""
	}
	return "（錯誤：" + s + "）"
}

// firstError 取錯誤清單的第一筆用於訊息；空清單給預設描述。
func firstError(errs []string) string {
	if len(errs) == 0 {
		return "原因未記錄"
	}
	return errs[0]
}

// wikiKinds 依 skip 旗標推導維基增量要處理的類別。
// kinds 為 nil 代表全部；skip 為 true 代表整個維基階段都跳過。
func wikiKinds(opts Options) (kinds map[string]bool, skip bool) {
	switch {
	case opts.SkipCards && opts.SkipStages:
		return nil, true
	case opts.SkipCards:
		return map[string]bool{"stages": true}, false
	case opts.SkipStages:
		return map[string]bool{"cards": true, "skills": true, "enemies": true}, false
	default:
		return nil, false
	}
}
