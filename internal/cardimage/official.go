package cardimage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/official"
)

const (
	// patchInfoTable 是官方 gameAsset 索引裡的 Android 資源清單表
	// （bundleName → contentHashHex）；official refresh 已把它匯入 official_assets。
	patchInfoTable = "patchInfo@android"
	// bundleURLPrefix 接在 patchInfo 索引 URL 的 scheme://host 之後。
	bundleURLPrefix = "/assetBundleFiles/android/"

	// MaxBundleBytes 是單一 bundle 下載大小上限（art bundle 約 0.1–1MB）。
	MaxBundleBytes = 16 << 20

	DefaultIndexTTL        = 6 * time.Hour
	DefaultIndexMinRefresh = 10 * time.Minute
	DefaultIndexRetry      = time.Minute
)

var defaultOfficialHTTPClient = &http.Client{Timeout: 60 * time.Second}

// BundleName 回傳卡片圖對應的官方 asset bundle 名稱：
//   - icon：monstericons/<卡號補零 4 位>i（例如 5 → monstericons/0005i、11128 → monstericons/11128i）
//   - art ：monstertexture2x/<卡號>（例如 monstertexture2x/11128）
func BundleName(kind string, id int) string {
	switch kind {
	case KindIcon:
		return fmt.Sprintf("monstericons/%04di", id)
	case KindArt:
		return fmt.Sprintf("monstertexture2x/%d", id)
	}
	return ""
}

// OfficialSource 從官方 patchInfo@android 索引與 ab.tosconfig.com 下載卡片 bundle。
// 索引優先讀 DB 的 official_assets（official refresh 已抓過；checksum 與遠端索引一致時），
// 不一致或 DB 沒有時才自行下載／解密 patchInfo；索引在記憶體快取 IndexTTL。
type OfficialSource struct {
	DB     *db.DB
	Client *http.Client // nil＝內建 60s timeout；也傳給 official client
	Logf   func(format string, args ...any)

	// LoginConfigsBase、Version、VersionKey 主要供測試覆寫；空值用 official 套件預設。
	LoginConfigsBase string
	Version          string
	VersionKey       string

	IndexTTL        time.Duration
	IndexMinRefresh time.Duration
	IndexRetry      time.Duration
	Now             func() time.Time

	mu       sync.Mutex
	idx      *assetIndex
	idxErr   error
	idxErrAt time.Time
	inflight chan struct{}
}

type assetIndex struct {
	origin    string
	bundles   map[string]string // bundleName → contentHashHex（大寫）
	version   string
	fetchedAt time.Time
}

// NewOfficialSource 建立以 DB 官方設定（版本、asset key）與 patchInfo@android 為骨幹的圖源。
func NewOfficialSource(d *db.DB, logf func(format string, args ...any)) *OfficialSource {
	return &OfficialSource{DB: d, Logf: logf}
}

func (s *OfficialSource) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *OfficialSource) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

func (s *OfficialSource) httpClient() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return defaultOfficialHTTPClient
}

// index 取得可用索引，第二個回傳值表示這次呼叫是否真的向官方刷新了索引。
//   - force=false：未過期直接回；過期先刷新，刷新失敗時沿用舊索引（有舊索引時不報錯）。
//   - force=true：距離上次刷新超過 IndexMinRefresh 才真的刷新（節流）；被節流時
//     refreshed=false。失敗回錯誤，讓呼叫端知道「查不到」可能是暫時性而非確定沒有。
//
// 領導者自己的 ctx 被取消不去污染共享的失敗退避（其他呼叫者用自己的 ctx 重試）。
func (s *OfficialSource) index(ctx context.Context, force bool) (*assetIndex, bool, error) {
	ttl := s.IndexTTL
	if ttl <= 0 {
		ttl = DefaultIndexTTL
	}
	minRefresh := s.IndexMinRefresh
	if minRefresh <= 0 {
		minRefresh = DefaultIndexMinRefresh
	}
	retry := s.IndexRetry
	if retry <= 0 {
		retry = DefaultIndexRetry
	}
	for {
		s.mu.Lock()
		now := s.now()
		if s.idxErr != nil && now.Sub(s.idxErrAt) < retry {
			if !force && s.idx != nil {
				idx := s.idx
				s.mu.Unlock()
				return idx, false, nil
			}
			err := s.idxErr
			s.mu.Unlock()
			return nil, false, err
		}
		if s.idx != nil {
			age := now.Sub(s.idx.fetchedAt)
			if !force && age < ttl {
				idx := s.idx
				s.mu.Unlock()
				return idx, false, nil
			}
			if force && age < minRefresh {
				idx := s.idx
				s.mu.Unlock()
				return idx, false, nil
			}
		}
		if s.inflight != nil {
			ch := s.inflight
			s.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return nil, false, ctx.Err()
			}
		}
		ch := make(chan struct{})
		s.inflight = ch
		s.mu.Unlock()

		idx, err := s.fetchIndex(ctx)

		s.mu.Lock()
		s.inflight = nil
		old := s.idx
		canceled := err != nil && ctx.Err() != nil
		if err == nil {
			s.idx = idx
			s.idxErr = nil
		} else if !canceled {
			s.idxErr = err
			s.idxErrAt = s.now()
		}
		close(ch)
		s.mu.Unlock()

		if err != nil {
			if canceled {
				// 領導者自己被取消／逾時：不算共享失敗，也不當成確定查無。
				if old != nil && !force {
					return old, false, nil
				}
				return nil, false, ctx.Err()
			}
			if force || old == nil {
				return nil, false, err
			}
			s.logf("cardimage: 刷新 %s 索引失敗，沿用舊索引（%s）：%v", patchInfoTable, old.version, err)
			return old, false, nil
		}
		return idx, true, nil
	}
}

// FetchBundle 依 bundle 名稱查 patchInfo 雜湊並下載原始 bundle。
// 索引沒有該 bundle 時先強制刷新一次索引（新卡）；刷新失敗或被節流（無法確定
// 是否真的沒有）時回暫時性錯誤、不寫負向快取；確定刷新過仍沒有才回 ErrNoAsset。
func (s *OfficialSource) FetchBundle(ctx context.Context, kind string, id int) ([]byte, error) {
	name := BundleName(kind, id)
	if name == "" {
		return nil, fmt.Errorf("cardimage: 不支援的圖種 %q", kind)
	}
	return s.FetchBundleByName(ctx, name)
}

// FetchBundleByName 依 bundle 名稱查 patchInfo 雜湊並下載原始 bundle；
// 規則同 FetchBundle（不在索引時強制刷新一次，仍沒有才回 ErrNoAsset）。
func (s *OfficialSource) FetchBundleByName(ctx context.Context, name string) ([]byte, error) {
	if name == "" {
		return nil, fmt.Errorf("cardimage: bundle 名稱為空")
	}
	idx, _, err := s.index(ctx, false)
	if err != nil {
		return nil, err
	}
	hash, ok := idx.bundles[name]
	if !ok {
		idx2, refreshed, ferr := s.index(ctx, true)
		if ferr != nil {
			return nil, ferr
		}
		hash, ok = idx2.bundles[name]
		if !ok {
			if !refreshed {
				// 索引太新不允許再刷新：可能只是新卡片還沒進快照，不可視為確定沒有。
				return nil, fmt.Errorf("cardimage: 索引尚未刷新，暫時無法確認 %s 是否存在", name)
			}
			return nil, fmt.Errorf("%w: %s 不在 %s（版本 %s）", ErrNoAsset, name, patchInfoTable, idx2.version)
		}
		idx = idx2
	}
	return s.download(ctx, idx.origin, hash, name)
}

func (s *OfficialSource) download(ctx context.Context, origin, hash, name string) ([]byte, error) {
	rawURL := strings.TrimRight(origin, "/") + bundleURLPrefix + strings.ToUpper(strings.TrimSpace(hash)) + ".assetbundle"
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		resp, err := s.httpClient().Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = err
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, MaxBundleBytes+1))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusNotFound:
			return nil, fmt.Errorf("%w: bundle %s 在 CDN 404", ErrNoAsset, name)
		case resp.StatusCode == http.StatusOK && rerr == nil && len(body) > MaxBundleBytes:
			return nil, fmt.Errorf("cardimage: bundle %s 超過大小上限 %d bytes", name, MaxBundleBytes)
		case resp.StatusCode == http.StatusOK && rerr == nil && len(body) > 0:
			return body, nil
		case rerr != nil:
			lastErr = rerr
		case resp.StatusCode == http.StatusOK:
			lastErr = fmt.Errorf("bundle %s 回應為空", name)
		default:
			lastErr = fmt.Errorf("bundle %s HTTP %d", name, resp.StatusCode)
		}
		// 4xx（除 429／408）不重試。
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusRequestTimeout {
			break
		}
	}
	if lastErr == nil {
		lastErr = errors.New("未知錯誤")
	}
	return nil, fmt.Errorf("下載 bundle %s: %w", name, lastErr)
}

// fetchIndex 取得 loginConfigs → gameAsset 索引 → patchInfo@android（DB 優先）並建 bundle 表。
func (s *OfficialSource) fetchIndex(ctx context.Context) (*assetIndex, error) {
	var stored official.VersionRecord
	if s.DB != nil {
		if v, ok, _ := s.DB.GetOfficialConfig("version"); ok {
			stored.Version = strings.TrimSpace(v)
		}
		if k, ok, _ := s.DB.GetOfficialConfig("version_key"); ok {
			stored.VersionKey = strings.TrimSpace(k)
		}
	}
	ver, vk, _ := official.ResolveVersion(s.Version, s.VersionKey, stored, true)
	key, _, err := official.ResolveGameAssetKey("", official.StoredAssetKeyFromDB(s.DB))
	if err != nil {
		return nil, err
	}
	client := official.NewClient(official.Options{
		Client:           s.Client,
		LoginConfigsBase: s.LoginConfigsBase,
		Logf:             s.Logf,
	})
	lc, err := client.FetchLoginConfigs(ctx, ver, vk)
	if err != nil {
		return nil, err
	}
	index, err := client.FetchIndex(ctx, lc.GameAssetURL)
	if err != nil {
		return nil, err
	}
	var entry *official.IndexEntry
	for i := range index.Entries {
		if index.Entries[i].Name == patchInfoTable {
			entry = &index.Entries[i]
			break
		}
	}
	if entry == nil {
		return nil, fmt.Errorf("cardimage: 官方索引找不到 %s（版本 %s）", patchInfoTable, ver)
	}
	u, err := url.Parse(entry.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("cardimage: %s URL 無效 %q", patchInfoTable, entry.URL)
	}
	origin := u.Scheme + "://" + u.Host
	rows, err := s.patchInfoRows(ctx, client, key, *entry)
	if err != nil {
		return nil, err
	}
	bundles := make(map[string]string, 8<<10)
	for i, raw := range rows {
		var row struct {
			BundleName     string `json:"bundleName"`
			ContentHashHex string `json:"contentHashHex"`
		}
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			return nil, fmt.Errorf("cardimage: 解析 %s 第 %d 列: %w", patchInfoTable, i, err)
		}
		if !strings.HasPrefix(row.BundleName, "monstericons/") && !strings.HasPrefix(row.BundleName, "monstertexture2x/") &&
			!strings.HasPrefix(row.BundleName, "gameplayicons/") {
			continue
		}
		hash := strings.ToUpper(strings.TrimSpace(row.ContentHashHex))
		if hash == "" {
			continue
		}
		bundles[row.BundleName] = hash
	}
	if len(bundles) == 0 {
		return nil, fmt.Errorf("cardimage: %s 沒有 monstericons／monstertexture2x／gameplayicons 條目", patchInfoTable)
	}
	return &assetIndex{origin: origin, bundles: bundles, version: ver, fetchedAt: s.now()}, nil
}

// patchInfoRows 取得 patchInfo 的列原文：DB 已匯入且 checksum 與遠端索引相同時直接讀
// official_assets，否則自行下載（checksum 驗證＋解密）。
func (s *OfficialSource) patchInfoRows(ctx context.Context, client *official.OfficialClient, key []byte, entry official.IndexEntry) ([]string, error) {
	if s.DB != nil {
		tbl, ok, err := s.DB.OfficialTableByName(patchInfoTable)
		if err == nil && ok && tbl.State == db.OfficialStateOK && tbl.Checksum == entry.Checksum && tbl.Rows > 0 {
			rows, rerr := s.DB.OfficialRowData(patchInfoTable)
			if rerr == nil && len(rows) > 0 {
				return rows, nil
			}
			if rerr != nil {
				s.logf("cardimage: 讀取 DB %s 失敗，改為線上下載：%v", patchInfoTable, rerr)
			}
		}
	}
	payload, err := client.FetchTable(ctx, key, entry)
	if err != nil {
		return nil, err
	}
	rows, err := official.ParseDataPayload(payload)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("cardimage: %s 解密後 0 列", patchInfoTable)
	}
	return rows, nil
}
