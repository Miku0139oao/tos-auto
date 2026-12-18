package officialnews

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// meta 鍵（寫在 meta 表）。
const (
	MetaSyncAt    = "official_news_sync_at"   // 最近一次同步時間（UTC RFC3339）
	MetaFullAt    = "official_news_full_at"   // 最近一次完整對帳時間（UTC RFC3339）
	MetaWatermark = "official_news_watermark" // 已同步到的最新 modified 時間（UTC RFC3339）
)

const (
	defaultPageSize  = 100
	defaultMaxPages  = 80
	defaultFullEvery = 7 * 24 * time.Hour
	// watermarkOverlap 是增量查詢往回多看一點的緩衝：官員在同一秒修改、或
	// 前一輪分頁期間才被改到的文章都會被重抓（upsert 冪等，無副作用）。
	watermarkOverlap = time.Minute
	// defaultMaxDiffFetches 是全量 diff 對帳時逐篇重抓的上限：超過就改走整頁全量下載
	// （避免一次對帳發出上百個單篇請求）。
	defaultMaxDiffFetches = 50
)

// Options 是 Sync 的設定；零值即可用（指向官方網站、自動判斷全量／增量）。
type Options struct {
	// BaseURL 覆寫 WordPress.com API 基底（測試指向 httptest；空＝DefaultAPIBase）。
	BaseURL string
	// Client 覆寫 HTTP client（nil＝內建 90s timeout）。
	Client *http.Client
	// PageSize 每頁文章數（<=0 或 >100 時用 100）。
	PageSize int
	// MaxPages 單輪最多頁數（<=0 時用 80；防止異常回應造成無限迴圈）。
	MaxPages int
	// Full 強制全量對帳（否則第一次、DB 為空或距上次全量超過 FullEvery 時自動對帳）。
	// 第一次（DB 為空）整頁下載全部文章；之後的全量對帳走 diff：只列 ID＋修改時間，
	// 只重抓新增／修改的文章（見 Sync 說明）。
	Full bool
	// FullEvery 全量對帳間隔（<=0 時用 7 天）。
	FullEvery time.Duration
	// MaxDiffFetches 全量 diff 對帳時逐篇重抓的上限（<=0 時用 50）。
	MaxDiffFetches int
	// Delay 每頁（與對帳時每篇）之間的節流（0＝不等待）。
	Delay time.Duration
	// Now 可覆寫時鐘（測試用；nil＝time.Now）。
	Now func() time.Time
	// Logf 接收進度訊息（可為 nil）。
	Logf func(format string, args ...any)
}

// Result 是一次 Sync 的結果摘要。
type Result struct {
	Full      bool   `json:"full"`
	Fetched   int    `json:"fetched"`  // 本輪處理的文章數（新增＋更新）
	Inserted  int    `json:"inserted"` // 新入庫
	Updated   int    `json:"updated"`  // 更新既有
	Deleted   int    `json:"deleted"`  // 全量對帳刪除（官方已下架）
	Total     int    `json:"total"`    // 同步後 DB 文章總數
	Pages     int    `json:"pages"`
	Found     int    `json:"found"` // API 回報的符合文章總數
	Watermark string `json:"watermark"`
	Ms        int64  `json:"ms"`
}

// Sync 同步官方消息（全部讀寫都在本機 DB，對外只在這裡呼叫官方公開 API）：
//
//   - 第一次（DB 為空或沒有 watermark）：整頁全量下載（每頁 100 篇含內文，約 34 頁、3,400 篇）。
//   - 全量對帳（每 FullEvery 一次，預設 7 天，或 opts.Full）：走 diff——先只列
//     ID＋修改時間（apiLightFields，每頁回應僅數 KB），與 DB 比對後只重抓新增或
//     修改過的文章（逐篇 GET /posts/{id}）；官方已不存在的刪除（刪除前逐篇向官方
//     確認，避免分頁期間新增／下架造成位移而誤刪）。需要重抓的文章太多時才退回
//     整頁全量下載。
//   - 其餘：以 modified_after＝watermark−1 分鐘 增量（通常 1 個請求、0～1 篇）。
//
// 錯誤時回傳已完成的階段，呼叫端（cron）據此告警。
func Sync(ctx context.Context, database *db.DB, opts Options) (Result, error) {
	start := time.Now()
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	logf := func(format string, args ...any) {
		if opts.Logf != nil {
			opts.Logf(format, args...)
		}
	}
	pageSize := opts.PageSize
	if pageSize <= 0 || pageSize > 100 {
		pageSize = defaultPageSize
	}
	maxPages := opts.MaxPages
	if maxPages <= 0 {
		maxPages = defaultMaxPages
	}
	fullEvery := opts.FullEvery
	if fullEvery <= 0 {
		fullEvery = defaultFullEvery
	}
	maxDiffFetches := opts.MaxDiffFetches
	if maxDiffFetches <= 0 {
		maxDiffFetches = defaultMaxDiffFetches
	}

	fetchedAt := now().UTC().Format(time.RFC3339)
	client := newWPClient(opts)
	var res Result

	watermark := ""
	if v, ok, err := database.GetMeta(MetaWatermark); err == nil && ok {
		watermark = strings.TrimSpace(v)
	}
	count, err := database.CountOfficialNews()
	if err != nil {
		return res, fmt.Errorf("officialnews：讀取文章數：%w", err)
	}

	full := opts.Full || watermark == "" || count == 0
	if !full {
		if v, ok, _ := database.GetMeta(MetaFullAt); ok {
			if t, terr := time.Parse(time.RFC3339, v); terr != nil || now().Sub(t) >= fullEvery {
				full = true
			}
		} else {
			full = true
		}
	}
	res.Full = full
	res.Watermark = watermark

	skippedTotal := 0
	upsertPosts := func(posts []wpPost) error {
		items := make([]db.OfficialNews, 0, len(posts))
		var skipped []string
		for _, p := range posts {
			item, cerr := convertPost(p, fetchedAt)
			if cerr != nil {
				skipped = append(skipped, cerr.Error())
				continue
			}
			items = append(items, item)
		}
		if len(skipped) > 0 {
			skippedTotal += len(skipped)
			logf("officialnews：略過 %d 篇無法解析的文章（例：%s）", len(skipped), skipped[0])
		}
		if len(items) == 0 {
			return nil
		}
		ins, upd, uerr := database.UpsertOfficialNews(items)
		if uerr != nil {
			return uerr
		}
		res.Inserted += ins
		res.Updated += upd
		res.Fetched += len(items)
		return nil
	}

	// reconcileDelete 對帳刪除：DB 有、但這輪清單沒看到的文章逐篇向官方確認——
	// 真的 404 才刪；仍存在（分頁期間官方新增／下架造成位移而漏抓）就保留並更新。
	// 正常情況（沒有文章消失）不會發出任何額外請求。
	reconcileDelete := func(seen map[int64]struct{}) error {
		dbIDs, ierr := database.OfficialNewsIDs()
		if ierr != nil {
			return ierr
		}
		var gone []int64
		for _, id := range dbIDs {
			if _, ok := seen[id]; !ok {
				gone = append(gone, id)
			}
		}
		if len(gone) == 0 {
			return nil
		}
		keep := make(map[int64]struct{}, len(seen)+len(gone))
		for id := range seen {
			keep[id] = struct{}{}
		}
		for i, id := range gone {
			if i > 0 && !sleepCtx(ctx, opts.Delay) {
				return ctx.Err()
			}
			p, ok, perr := client.post(ctx, id)
			if perr != nil {
				return perr
			}
			if !ok {
				continue // 官方已無 → 不加入 keep（隨後刪除）
			}
			logf("officialnews：#%d 不在本輪清單但官方仍存在（分頁期間可能位移），保留並更新", id)
			keep[id] = struct{}{}
			if uerr := upsertPosts([]wpPost{p}); uerr != nil {
				return uerr
			}
		}
		del, derr := database.DeleteOfficialNewsExcept(keep)
		if derr != nil {
			return derr
		}
		res.Deleted += int(del)
		return nil
	}

	// runBulkFull 整頁全量下載（每頁 100 篇含內文）：首次全量、或 diff 對帳發現
	// 大量變更時使用。
	runBulkFull := func() error {
		seen := make(map[int64]struct{}, 4096)
		found := 0
		maxMod := ""
		for page := 1; page <= maxPages; page++ {
			wp, perr := client.page(ctx, fullParams(pageSize, page))
			if perr != nil {
				return perr
			}
			found = wp.Found
			if len(wp.Posts) == 0 {
				break
			}
			res.Pages++
			if uerr := upsertPosts(wp.Posts); uerr != nil {
				return uerr
			}
			for _, p := range wp.Posts {
				if p.ID > 0 {
					seen[p.ID] = struct{}{}
				}
				if m := postModifiedUTC(p); m > maxMod {
					maxMod = m
				}
			}
			if len(wp.Posts) < pageSize {
				break
			}
			if !sleepCtx(ctx, opts.Delay) {
				return ctx.Err()
			}
		}
		res.Found = found
		if found == 0 {
			return fmt.Errorf("官方消息 API 回報 0 篇文章（來源可能暫時異常；未做任何刪除）")
		}
		if len(seen) == 0 {
			return fmt.Errorf("官方消息 API 回報 %d 篇但取得 0 篇（來源可能暫時異常；未做任何刪除）", found)
		}
		if len(seen) >= found {
			if derr := reconcileDelete(seen); derr != nil {
				return derr
			}
			if n, cerr := database.CountOfficialNews(); cerr != nil {
				return cerr
			} else if n == 0 {
				return fmt.Errorf("全量同步未取得任何可入庫的文章（API 回報 %d 篇、%d 篇無法解析）；未更新全量對帳時間", found, skippedTotal)
			}
			if err := database.SetMeta(MetaFullAt, fetchedAt); err != nil {
				return err
			}
		} else {
			logf("officialnews：全量同步取得 %d 篇、API 回報 %d 篇（期間可能有新文章），本輪不做刪除對帳", len(seen), found)
		}
		if maxMod > watermark {
			watermark = maxMod
		}
		return nil
	}

	if full && (count == 0 || watermark == "") {
		// 第一次／DB 為空：整頁全量下載。
		if err := runBulkFull(); err != nil {
			return res, err
		}
	} else if full {
		// 全量對帳（diff）：只列 ID＋修改時間，與 DB 比對後只重抓新增／修改的文章。
		serverMod := make(map[int64]string, 4096)
		found := 0
		maxMod := ""
		exhausted := false
		for page := 1; page <= maxPages; page++ {
			wp, perr := client.page(ctx, listParams(pageSize, page))
			if perr != nil {
				return res, perr
			}
			found = wp.Found
			if len(wp.Posts) == 0 {
				exhausted = true
				break
			}
			res.Pages++
			for _, p := range wp.Posts {
				if p.ID > 0 {
					serverMod[p.ID] = postModifiedUTC(p)
				}
				if m := postModifiedUTC(p); m > maxMod {
					maxMod = m
				}
			}
			if len(wp.Posts) < pageSize {
				exhausted = true
				break
			}
			if !sleepCtx(ctx, opts.Delay) {
				return res, ctx.Err()
			}
		}
		res.Found = found
		if found == 0 {
			return res, fmt.Errorf("官方消息 API 回報 0 篇文章（來源可能暫時異常；未做任何刪除）")
		}
		if len(serverMod) == 0 {
			return res, fmt.Errorf("官方消息 API 回報 %d 篇但取得 0 篇（來源可能暫時異常；未做任何刪除）", found)
		}
		dbMod, merr := database.OfficialNewsModified()
		if merr != nil {
			return res, merr
		}
		var toFetch []int64
		for id, mod := range serverMod {
			if have, ok := dbMod[id]; !ok || have != mod {
				toFetch = append(toFetch, id)
			}
		}
		sort.Slice(toFetch, func(i, j int) bool { return toFetch[i] < toFetch[j] })
		complete := exhausted && len(serverMod) >= found
		if len(toFetch) > maxDiffFetches {
			logf("officialnews：全量對帳需更新 %d 篇（超過上限 %d），改為整頁全量下載", len(toFetch), maxDiffFetches)
			res.Pages, res.Found = 0, 0
			if berr := runBulkFull(); berr != nil {
				return res, berr
			}
		} else {
			for i, id := range toFetch {
				if i > 0 && !sleepCtx(ctx, opts.Delay) {
					return res, ctx.Err()
				}
				p, ok, perr := client.post(ctx, id)
				if perr != nil {
					return res, perr
				}
				if !ok {
					logf("officialnews：對帳要重抓的 #%d 已不存在（略過）", id)
					continue
				}
				if uerr := upsertPosts([]wpPost{p}); uerr != nil {
					return res, uerr
				}
			}
			seen := make(map[int64]struct{}, len(serverMod))
			for id := range serverMod {
				seen[id] = struct{}{}
			}
			if complete {
				if derr := reconcileDelete(seen); derr != nil {
					return res, derr
				}
				if n, cerr := database.CountOfficialNews(); cerr != nil {
					return res, cerr
				} else if n == 0 {
					return res, fmt.Errorf("全量對帳後資料庫仍為空（API 回報 %d 篇）；未更新全量對帳時間", found)
				}
				if err := database.SetMeta(MetaFullAt, fetchedAt); err != nil {
					return res, err
				}
			} else {
				logf("officialnews：全量對帳取得 %d 篇、API 回報 %d 篇（期間可能有新文章或頁數上限），本輪不做刪除對帳", len(serverMod), found)
			}
		}
		if maxMod > watermark {
			watermark = maxMod
		}
	} else {
		// 增量：modified_after＝watermark−1 分鐘，只看上次之後新增或修改的文章。
		since := watermark
		if t, terr := time.Parse(time.RFC3339, watermark); terr == nil {
			since = t.Add(-watermarkOverlap).UTC().Format(time.RFC3339)
		}
		maxMod := ""
		found := 0
		for page := 1; page <= maxPages; page++ {
			wp, perr := client.page(ctx, incrementalParams(pageSize, page, since))
			if perr != nil {
				return res, perr
			}
			found = wp.Found
			if len(wp.Posts) == 0 {
				break
			}
			res.Pages++
			if uerr := upsertPosts(wp.Posts); uerr != nil {
				return res, uerr
			}
			for _, p := range wp.Posts {
				if m := postModifiedUTC(p); m > maxMod {
					maxMod = m
				}
			}
			if len(wp.Posts) < pageSize {
				break
			}
			if !sleepCtx(ctx, opts.Delay) {
				return res, ctx.Err()
			}
		}
		res.Found = found
		if found > 0 && res.Pages == 0 {
			return res, fmt.Errorf("官方消息增量查詢回報 %d 篇但取得 0 篇（來源可能暫時異常）", found)
		}
		if maxMod > watermark {
			watermark = maxMod
		}
	}

	if watermark != "" {
		if err := database.SetMeta(MetaWatermark, watermark); err != nil {
			return res, err
		}
	}
	if err := database.SetMeta(MetaSyncAt, fetchedAt); err != nil {
		return res, err
	}
	res.Watermark = watermark
	total, cerr := database.CountOfficialNews()
	if cerr != nil {
		return res, cerr
	}
	res.Total = int(total)
	res.Ms = time.Since(start).Milliseconds()
	mode := "增量"
	if full {
		mode = "全量"
	}
	logf("officialnews：%s同步完成——處理 %d 篇（新 %d／更新 %d／刪除 %d），資料庫共 %d 篇，API 回報 %d 篇，%d 頁，耗時 %dms",
		mode, res.Fetched, res.Inserted, res.Updated, res.Deleted, res.Total, res.Found, res.Pages, res.Ms)
	return res, nil
}

// fullParams 是整頁全量下載的參數（含內文等全部欄位）。
func fullParams(pageSize, page int) url.Values {
	q := url.Values{}
	q.Set("number", strconv.Itoa(pageSize))
	q.Set("page", strconv.Itoa(page))
	q.Set("order_by", "date")
	q.Set("order", "DESC")
	q.Set("fields", apiFields)
	return q
}

// listParams 是全量 diff 對帳列表的參數（只要 ID 與時間）。
func listParams(pageSize, page int) url.Values {
	q := url.Values{}
	q.Set("number", strconv.Itoa(pageSize))
	q.Set("page", strconv.Itoa(page))
	q.Set("order_by", "date")
	q.Set("order", "DESC")
	q.Set("fields", apiLightFields)
	return q
}

func incrementalParams(pageSize, page int, modifiedAfter string) url.Values {
	q := url.Values{}
	q.Set("number", strconv.Itoa(pageSize))
	q.Set("page", strconv.Itoa(page))
	q.Set("order_by", "modified")
	q.Set("order", "ASC")
	q.Set("modified_after", modifiedAfter)
	q.Set("fields", apiFields)
	return q
}

// Info 回傳同步狀態（給 CLI status／管理頁顯示）：DB 文章數、分類數、最新文章
// 時間與 meta 游標。
type Info struct {
	Total           int64                     `json:"total"`
	LatestPublished string                    `json:"latest_published"`
	OldestPublished string                    `json:"oldest_published"`
	LastSyncAt      string                    `json:"last_sync_at"`
	LastFullAt      string                    `json:"last_full_at"`
	Watermark       string                    `json:"watermark"`
	Categories      []db.OfficialNewsCategory `json:"categories"`
}

// Status 讀取目前 DB 內的官方消息狀態。
func Status(database *db.DB) (Info, error) {
	var info Info
	if err := database.SQL().QueryRow(`SELECT COUNT(*), COALESCE(MAX(published_at), ''), COALESCE(MIN(published_at), '')
		FROM official_news`).Scan(&info.Total, &info.LatestPublished, &info.OldestPublished); err != nil {
		return info, err
	}
	info.LastSyncAt, _, _ = database.GetMeta(MetaSyncAt)
	info.LastFullAt, _, _ = database.GetMeta(MetaFullAt)
	info.Watermark, _, _ = database.GetMeta(MetaWatermark)
	cats, err := database.OfficialNewsCategories()
	if err != nil {
		return info, err
	}
	info.Categories = cats
	return info, nil
}

// sleepCtx 等待 d 或直到 ctx 結束；回傳 false 表示 ctx 已取消。
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
