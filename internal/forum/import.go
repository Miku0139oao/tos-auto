// 論壇文章匯入：收集列表／搜尋結果、逐串抓取並寫入 SQLite。
package forum

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// Options 是論壇匯入參數。
type Options struct {
	// Keywords 逐一分別搜尋（空字串元素略過）。
	Keywords []string
	// MaxPagesPerKeyword 是每個關鍵字最多翻幾頁搜尋結果（預設 4）。
	MaxPagesPerKeyword int
	// LatestPages 是從看板最新文章往回翻幾頁（0＝不掃）。
	LatestPages int
	// MaxThreads 是本次最多抓幾串文章（0＝預設 400）。
	MaxThreads int
	// Refresh 為 true 時已收錄的討論串也重新抓取（更新 GP／回覆數／內文）。
	Refresh bool
	// AllReplies 為 true 時所有文章都抓全部頁面的回文（單串匯入與回填用）；
	// false 時只解析第一頁，但標題含「彙整」的討論串一律抓完（通關紀錄在回文）。
	AllReplies bool
	// Progress 接收進度訊息（可為 nil）。
	Progress func(string)
}

// Summary 是匯入結果統計。
type Summary struct {
	ListingRefs int      `json:"listing_refs"`
	Attempted   int      `json:"attempted"`
	Skipped     int      `json:"skipped_existing"`
	Fetched     int      `json:"fetched"`
	Stored      int      `json:"stored"`
	Replies     int      `json:"replies"`
	Partial     int      `json:"partial,omitempty"` // 回文只抓到部分頁面的串數（非失敗）
	Failed      int      `json:"failed"`
	Errors      []string `json:"errors,omitempty"`
}

// Importer 把巴哈文章寫入資料庫。
type Importer struct {
	DB     *db.DB
	Client *Client
}

func (im *Importer) progress(opts *Options, format string, args ...any) {
	if opts.Progress != nil {
		opts.Progress(fmt.Sprintf(format, args...))
	}
}

// CollectRefs 收集各關鍵字搜尋與最新列表命中的討論串（去重）。
// 關鍵字命中先排入（知識密度較高），最新列表補在後面；在同批內維持新→舊。
func (im *Importer) CollectRefs(ctx context.Context, opts Options) ([]ThreadRef, error) {
	byID := map[int64]*ThreadRef{}
	var order []int64
	merge := func(refs []ThreadRef) {
		for _, r := range refs {
			existing, ok := byID[r.ID]
			if !ok {
				cp := r
				byID[r.ID] = &cp
				order = append(order, r.ID)
				continue
			}
			// 關鍵字搜尋與最新列表可能先後命中同一串；補齊較完整的欄位。
			if existing.Type == "" {
				existing.Type = r.Type
			}
			if existing.SubBoard == "" {
				existing.SubBoard = r.SubBoard
			}
			if r.GP > existing.GP {
				existing.GP = r.GP
			}
			if r.Replies > existing.Replies {
				existing.Replies = r.Replies
			}
			existing.Pinned = existing.Pinned || r.Pinned
		}
	}
	for _, kw := range opts.Keywords {
		kw = strings.TrimSpace(kw)
		if kw == "" {
			continue
		}
		im.progress(&opts, "搜尋「%s」…", kw)
		refs, err := im.Client.Search(ctx, kw, opts.MaxPagesPerKeyword)
		if err != nil {
			return nil, fmt.Errorf("搜尋 %q: %w", kw, err)
		}
		merge(refs)
	}
	if opts.LatestPages > 0 {
		im.progress(&opts, "掃描最新文章 %d 頁…", opts.LatestPages)
		refs, err := im.Client.Latest(ctx, opts.LatestPages)
		if err != nil {
			return nil, fmt.Errorf("抓取最新列表: %w", err)
		}
		merge(refs)
	}
	out := make([]ThreadRef, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out, nil
}

// Crawl 收集文章清單、逐串抓取第一樓並寫入資料庫。
// 單串失敗只記錄在 summary.errors，不中斷整批；但遇到巴哈限流（ErrThrottled）
// 會立即中止整批並回傳錯誤，避免在伺服器要求的冷卻期內持續送請求。
// MaxThreads 以「嘗試抓取的串數」計，失敗的串也計入，避免錯誤風暴時失守。
func (im *Importer) Crawl(ctx context.Context, opts Options) (*Summary, error) {
	if opts.MaxThreads <= 0 {
		opts.MaxThreads = 400
	}
	refs, err := im.CollectRefs(ctx, opts)
	if err != nil {
		return nil, err
	}
	sum := &Summary{ListingRefs: len(refs)}
	attempts := 0
	im.progress(&opts, "共 %d 串，開始抓取（最多嘗試 %d 串）…", len(refs), opts.MaxThreads)
	for _, ref := range refs {
		if attempts >= opts.MaxThreads {
			break
		}
		if err := ctx.Err(); err != nil {
			return sum, err
		}
		if !opts.Refresh {
			// 內文為空的既有列（先前解析失敗）仍要重抓。
			hasBody, err := im.DB.ForumThreadHasBody(ref.ID)
			if err == nil && hasBody {
				sum.Skipped++
				continue
			}
		}
		attempts++
		sum.Attempted = attempts
		thr, err := im.Client.FetchThread(ctx, ref.ID, ThreadOptions{AllReplies: opts.AllReplies})
		if err != nil {
			sum.Failed++
			sum.addError(fmt.Sprintf("%d %s：%v", ref.ID, ref.Title, err))
			if errors.Is(err, ErrThrottled) {
				im.progress(&opts, "巴哈限流，中止本批（已嘗試 %d 串）", attempts)
				return sum, fmt.Errorf("巴哈限流，已中止本批：%w", err)
			}
			continue
		}
		sum.Fetched++
		art := thr.Article
		th := &db.ForumThread{
			ThreadID: ref.ID,
			Title:    art.Title,
			Type:     ref.Type,
			SubBoard: ref.SubBoard,
			Author:   art.Author,
			PostedAt: art.PostedAt,
			GP:       ref.GP,
			Replies:  ref.Replies,
			Pinned:   ref.Pinned,
			Body:     art.Body,
			URL:      ThreadURL(ref.ID),
		}
		if th.Title == "" {
			th.Title = ref.Title
		}
		n, err := im.DB.UpsertForumThreadWithReplies(th, ToDBReplies(thr.Replies), thr.Complete)
		if err != nil {
			sum.Failed++
			sum.addError(fmt.Sprintf("%d %s：寫入資料庫: %v", ref.ID, ref.Title, err))
			continue
		}
		sum.Replies += n
		if !thr.Complete {
			sum.Partial++
		}
		sum.Stored++
		if attempts%20 == 0 {
			im.progress(&opts, "已嘗試 %d 串（成功 %d、失敗 %d）…", attempts, sum.Fetched, sum.Failed)
		}
	}
	if sum.Stored > 0 {
		_ = im.DB.SetMeta("forum_last_crawl_at", time.Now().UTC().Format(time.RFC3339))
	}
	if sum.Partial > 0 {
		im.progress(&opts, "完成：嘗試 %d、新抓 %d（回文部分 %d）、跳過既有 %d、回文 %d 則、失敗 %d", attempts, sum.Stored, sum.Partial, sum.Skipped, sum.Replies, sum.Failed)
	} else {
		im.progress(&opts, "完成：嘗試 %d、新抓 %d、跳過既有 %d、回文 %d 則、失敗 %d", attempts, sum.Stored, sum.Skipped, sum.Replies, sum.Failed)
	}
	return sum, nil
}

// ImportOne 抓取單一討論串（第一樓＋全部回文）並寫入資料庫（使用者貼上某串時用）。
// 回文因分頁錯誤／逾時只抓到部分時，回傳值的 RepliesPartial 為 true，
// RepliesStored 一律是實際入庫數。
func (im *Importer) ImportOne(ctx context.Context, id int64) (*db.ForumThread, error) {
	thr, err := im.Client.FetchThread(ctx, id, ThreadOptions{AllReplies: true})
	if err != nil {
		return nil, err
	}
	art := thr.Article
	th := &db.ForumThread{
		ThreadID: id,
		Title:    art.Title,
		Author:   art.Author,
		PostedAt: art.PostedAt,
		GP:       art.GP,
		Body:     art.Body,
		URL:      ThreadURL(id),
	}
	if thr.Complete {
		th.Replies = len(thr.Replies)
	}
	if _, err := im.DB.UpsertForumThreadWithReplies(th, ToDBReplies(thr.Replies), thr.Complete); err != nil {
		return nil, err
	}
	_ = im.DB.SetMeta("forum_last_crawl_at", time.Now().UTC().Format(time.RFC3339))
	if out, err := im.DB.GetForumThread(id); err == nil {
		if stored, err := im.DB.ForumReplyCount(id); err == nil {
			out.RepliesStored = stored
		}
		if replies, err := im.DB.ListForumReplies(id, 1000); err == nil {
			out.ReplyPosts = replies
			if out.RepliesStored == 0 {
				out.RepliesStored = len(replies)
			}
		}
		out.RepliesPartial = !thr.Complete
		return out, nil
	}
	return th, nil
}

func (s *Summary) addError(msg string) {
	if len(s.Errors) < 50 {
		s.Errors = append(s.Errors, msg)
	}
}

// ToDBReplies 把解析結果轉為資料庫列。
func ToDBReplies(replies []Reply) []db.ForumReply {
	out := make([]db.ForumReply, 0, len(replies))
	for _, r := range replies {
		out = append(out, db.ForumReply{Floor: r.Floor, Author: r.Author, PostedAt: r.PostedAt, Body: r.Body})
	}
	return out
}
