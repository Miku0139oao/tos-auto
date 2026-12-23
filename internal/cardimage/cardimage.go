// Package cardimage 是卡片圖示／卡面圖的磁碟快取，供
// GET /api/cards/{id}/icon|art 與 tos-tool warm-card-images 共用。
//
// 圖源是《神魔之塔》官方 Android asset bundle（patchInfo@android →
// ab.tosconfig.com/assetBundleFiles/android/<hash>.assetbundle），不是維基：
//   - icon：monstericons/<卡號補零4位>i → 256×256 ETC1 貼圖左上 160×160 裁切
//   - art ：monstertexture2x/<卡號> → <id>rgb 與 <id>a 兩張貼圖依 <id>data 的
//     UV 矩形合成（alpha 以雙線性取樣），輸出原始像素尺寸的 RGBA
//
// 兩者都轉成 WebP（icon 品質 88、art 品質 80）長駐在 Dir：成功抓到就不再重抓；
// 確定沒有圖（索引沒有該 bundle／bundle 內容缺圖）寫 .fail 負向標記，FailTTL 內
// 不重試；暫時性失敗（網路、CDN 5xx、解碼異常）不寫負向標記，下次請求重試。
// 同一張圖同時只抓一次；Warm 以並行工作者預熱整個磁碟快取。
package cardimage

import (
	"context"
	"errors"
	"fmt"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	KindIcon = "icon"
	KindArt  = "art"

	// IconSize 是官方 icon 貼圖（256×256）左上角的乾淨圖示區大小。
	IconSize = 160

	IconWebPQuality = 88
	ArtWebPQuality  = 80
	// webpMethod = 2（libwebp 方法 0 最快～6 最慢最小）：單核正式機上 art 1008×665
	// 約 0.4s／張（方法 4 要 0.8s、只小 2%），預熱 2734 張可省一半時間。
	webpMethod = 2

	// MaxImageBytes 是單張輸出圖的大小上限（WebP icon 約 8–12KB、art 約 120–200KB）。
	MaxImageBytes = 4 << 20

	DefaultFailTTL      = 24 * time.Hour
	DefaultFetchTimeout = 45 * time.Second
	DefaultConcurrency  = 6
	// DefaultMaxConcurrentRenders 限制同時解碼＋編碼的張數，避免多個不同的冷門卡號
	// 同時未命中時把 WASM 編碼記憶體乘上去（正式機 1 核、服務 MemoryMax 384M）。
	DefaultMaxConcurrentRenders = 2
)

// ErrNoAsset 標示「官方確實沒有這張圖」（索引沒有 bundle、CDN 404、bundle 缺必要貼圖）。
// 只有這類錯誤會寫負向快取；其他錯誤一律視為暫時性、下次重試。
var ErrNoAsset = errors.New("cardimage: 沒有此卡片圖")

// ValidKind 回傳 kind 是否為支援的圖種（icon／art）。
func ValidKind(kind string) bool {
	return kind == KindIcon || kind == KindArt
}

func webpQuality(kind string) int {
	if kind == KindIcon {
		return IconWebPQuality
	}
	return ArtWebPQuality
}

// ImageMIME 判斷 bytes 是否為瀏覽器可直接顯示的點陣圖（PNG／JPEG／GIF／WebP），
// 是的話回傳對應 MIME。磁碟快取新圖皆為 WebP；保留其他格式是為了相容舊快取與測試。
func ImageMIME(data []byte) (string, bool) {
	switch m := http.DetectContentType(data); m {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return m, true
	}
	return "", false
}

// BundleSource 提供單張卡片的官方 asset bundle 原始位元組；
// 官方索引沒收錄這張圖時回傳包裝 ErrNoAsset 的錯誤。
type BundleSource interface {
	FetchBundle(ctx context.Context, kind string, id int) ([]byte, error)
}

// Store 是卡片圖的磁碟快取＋官方 bundle 抓取器。
type Store struct {
	Dir          string // 快取目錄（<kind>-<id>.img／.fail）
	Source       BundleSource
	FailTTL      time.Duration // 負向快取時間（<=0 用預設）
	FetchTimeout time.Duration // 單張抓取＋解碼＋編碼上限（<=0 用預設）
	Logf         func(format string, args ...any)

	// render 可替換 bundle → 影像的轉換（測試用；nil＝renderCardImage）。
	render func(kind string, bundle []byte) (*image.NRGBA, error)
	// MaxConcurrentRenders 是同時解碼＋編碼上限（<=0 用 DefaultMaxConcurrentRenders）。
	MaxConcurrentRenders int

	semOnce sync.Once
	sem     chan struct{}

	mu       sync.Mutex
	inflight map[string]*inflightCall
}

// inflightCall 是同一張圖正在抓取中的呼叫：等待者直接共用領導者的結果
// （暫時性失敗不再讓每個等待者輪流重抓）；領導者 ctx 被取消時等待者自行重試。
type inflightCall struct {
	done     chan struct{}
	data     []byte
	mime     string
	err      error
	canceled bool
}

// NewStore 建立以 dir 為快取目錄、source 為官方 bundle 圖源的 Store。
func NewStore(dir string, source BundleSource) *Store {
	return &Store{Dir: dir, Source: source}
}

func (s *Store) failTTL() time.Duration {
	if s.FailTTL > 0 {
		return s.FailTTL
	}
	return DefaultFailTTL
}

func (s *Store) fetchTimeout() time.Duration {
	if s.FetchTimeout > 0 {
		return s.FetchTimeout
	}
	return DefaultFetchTimeout
}

func (s *Store) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

func (s *Store) imgPath(kind string, id int) string {
	return filepath.Join(s.Dir, fmt.Sprintf("%s-%d.img", kind, id))
}

func (s *Store) failPath(kind string, id int) string {
	return filepath.Join(s.Dir, fmt.Sprintf("%s-%d.fail", kind, id))
}

// readCached 讀磁碟快取；檔案不存在、空檔或不是可顯示的圖片都視同沒有。
func (s *Store) readCached(kind string, id int) ([]byte, string, bool) {
	b, err := os.ReadFile(s.imgPath(kind, id))
	if err != nil || len(b) == 0 || len(b) > MaxImageBytes {
		return nil, "", false
	}
	mime, ok := ImageMIME(b)
	if !ok {
		return nil, "", false
	}
	return b, mime, true
}

// recentlyFailed 回報負向快取是否仍在有效期內；過期的話順手清掉讓下次重試。
func (s *Store) recentlyFailed(kind string, id int) bool {
	st, err := os.Stat(s.failPath(kind, id))
	if err != nil {
		return false
	}
	if time.Since(st.ModTime()) < s.failTTL() {
		return true
	}
	_ = os.Remove(s.failPath(kind, id))
	return false
}

func (s *Store) markFailed(kind string, id int) {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return
	}
	_ = os.WriteFile(s.failPath(kind, id), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
}

func (s *Store) clearFailed(kind string, id int) {
	_ = os.Remove(s.failPath(kind, id))
}

// writeCached 先寫同目錄暫存檔再改名，避免讀者看到半截檔案。
func (s *Store) writeCached(kind string, id int, data []byte) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	dst := s.imgPath(kind, id)
	f, err := os.CreateTemp(s.Dir, ".tmp-cardimg-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Get 取得卡片圖 bytes 與 MIME。先讀磁碟快取；未命中且不在負向快取期限內時
// 抓官方 bundle、解碼並轉成 WebP（同圖同時只抓一次，其他請求共用領導者結果）。
// 確定沒有圖回包裝 ErrNoAsset 的錯誤；其他錯誤是暫時性的（不寫負向快取，下次重試）。
func (s *Store) Get(ctx context.Context, kind string, id int) ([]byte, string, error) {
	if !ValidKind(kind) || id <= 0 || strings.TrimSpace(s.Dir) == "" {
		return nil, "", ErrNoAsset
	}
	if ctx == nil {
		ctx = context.Background()
	}
	key := fmt.Sprintf("%s-%d", kind, id)
	for {
		if data, mime, ok := s.readCached(kind, id); ok {
			return data, mime, nil
		}
		if s.recentlyFailed(kind, id) {
			return nil, "", ErrNoAsset
		}

		s.mu.Lock()
		if s.inflight == nil {
			s.inflight = map[string]*inflightCall{}
		}
		if call, busy := s.inflight[key]; busy {
			s.mu.Unlock()
			select {
			case <-call.done:
				if call.canceled {
					continue // 領導者被取消：改用本請求的 ctx 重試
				}
				return call.data, call.mime, call.err
			case <-ctx.Done():
				return nil, "", ctx.Err()
			}
		}
		call := &inflightCall{done: make(chan struct{})}
		s.inflight[key] = call
		s.mu.Unlock()

		data, mime, err := s.fetchAndCache(ctx, kind, id)

		s.mu.Lock()
		call.data, call.mime, call.err = data, mime, err
		call.canceled = err != nil && !errors.Is(err, ErrNoAsset) && ctx.Err() != nil
		delete(s.inflight, key)
		close(call.done)
		s.mu.Unlock()
		return data, mime, err
	}
}

// fetchAndCache 抓一張圖、轉成 WebP 並寫入磁碟快取（成功）或負向快取（確定沒有圖）。
// 外層 ctx 被取消（例如瀏覽器斷線）不算失敗，不寫負向標記。
func (s *Store) fetchAndCache(ctx context.Context, kind string, id int) ([]byte, string, error) {
	fctx, cancel := context.WithTimeout(ctx, s.fetchTimeout())
	defer cancel()
	data, err := s.fetchImage(fctx, kind, id)
	if err == nil {
		if werr := s.writeCached(kind, id, data); werr != nil {
			s.logf("cardimage: 寫入快取失敗 %s-%d: %v", kind, id, werr)
		}
		s.clearFailed(kind, id)
		return data, "image/webp", nil
	}
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	if errors.Is(err, ErrNoAsset) {
		s.markFailed(kind, id)
		return nil, "", err
	}
	s.logf("cardimage: 取得 %s-%d 失敗：%v", kind, id, err)
	return nil, "", err
}

// acquireRender 取得解碼＋編碼名額；ctx 取消時放棄等待。
func (s *Store) acquireRender(ctx context.Context) (func(), error) {
	s.semOnce.Do(func() {
		n := s.MaxConcurrentRenders
		if n <= 0 {
			n = DefaultMaxConcurrentRenders
		}
		s.sem = make(chan struct{}, n)
	})
	select {
	case s.sem <- struct{}{}:
		return func() { <-s.sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// fetchImage 從官方 bundle 產生 WebP bytes。
func (s *Store) fetchImage(ctx context.Context, kind string, id int) ([]byte, error) {
	src := s.Source
	if src == nil {
		return nil, errors.New("cardimage: 未設定圖源")
	}
	bundle, err := src.FetchBundle(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	release, err := s.acquireRender(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	render := s.render
	if render == nil {
		render = renderCardImage
	}
	img, err := render(kind, bundle)
	if err != nil {
		return nil, err
	}
	if img == nil {
		return nil, fmt.Errorf("%w: %s-%d 沒有影像", ErrNoAsset, kind, id)
	}
	return encodeWebP(img, webpQuality(kind))
}

// WarmStats 是一次預熱的統計。
type WarmStats struct {
	Kind      string `json:"kind"`
	Requested int    `json:"requested"` // 要求預熱的卡號數（去重後）
	Cached    int    `json:"cached"`    // 磁碟已有了，略過
	Fetched   int    `json:"fetched"`   // 這次新下載解碼成功
	Missing   int    `json:"missing"`   // 官方沒有此圖（或近期已標記失敗）
	Failed    int    `json:"failed"`    // 網路／解碼等暫時性失敗（未寫負向標記，下次可重試）
}

// Done 回傳目前已處理完的張數。
func (w WarmStats) Done() int { return w.Cached + w.Fetched + w.Missing + w.Failed }

// Warm 預熱一批卡號的 kind 圖。磁碟已有者與近期標記失敗者直接跳過；其餘用
// concurrency 個工作者並行下載 bundle、解碼、編碼並寫入磁碟快取。progress 可為 nil；
// 進度回呼在工作者鎖內呼叫，順序即統計更新順序。
func (s *Store) Warm(ctx context.Context, kind string, ids []int, concurrency int, progress func(WarmStats)) (WarmStats, error) {
	stats := WarmStats{Kind: kind}
	if !ValidKind(kind) {
		return stats, fmt.Errorf("不支援的圖種：%q", kind)
	}
	if strings.TrimSpace(s.Dir) == "" {
		return stats, errors.New("沒有設定快取目錄")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if concurrency <= 0 {
		concurrency = DefaultConcurrency
	}
	uniq := make([]int, 0, len(ids))
	seen := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	sort.Ints(uniq)
	stats.Requested = len(uniq)
	if stats.Requested == 0 {
		return stats, nil
	}

	pending := make([]int, 0, len(uniq))
	for _, id := range uniq {
		if _, _, ok := s.readCached(kind, id); ok {
			stats.Cached++
			continue
		}
		if s.recentlyFailed(kind, id) {
			stats.Missing++
			continue
		}
		pending = append(pending, id)
	}
	if progress != nil {
		progress(stats)
	}
	if len(pending) == 0 {
		return stats, nil
	}
	if s.Source == nil {
		return stats, errors.New("cardimage: 未設定圖源")
	}

	workers := concurrency
	if workers > len(pending) {
		workers = len(pending)
	}
	work := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range work {
				if ctx.Err() != nil {
					return
				}
				fctx, cancel := context.WithTimeout(ctx, s.fetchTimeout())
				data, err := s.fetchImage(fctx, kind, id)
				cancel()
				if err != nil && ctx.Err() != nil {
					return // 整個預熱被取消：不計為失敗
				}
				mu.Lock()
				switch {
				case err == nil:
					if werr := s.writeCached(kind, id, data); werr != nil {
						s.logf("cardimage: 寫入快取失敗 %s-%d: %v", kind, id, werr)
						stats.Failed++
					} else {
						s.clearFailed(kind, id)
						stats.Fetched++
					}
				case errors.Is(err, ErrNoAsset):
					s.markFailed(kind, id)
					stats.Missing++
				default:
					stats.Failed++
					s.logf("cardimage: 取得 %s-%d 失敗：%v", kind, id, err)
				}
				if progress != nil {
					progress(stats)
				}
				mu.Unlock()
			}
		}()
	}
feed:
	for _, id := range pending {
		select {
		case work <- id:
		case <-ctx.Done():
			break feed
		}
	}
	close(work)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return stats, err
	}
	return stats, nil
}
