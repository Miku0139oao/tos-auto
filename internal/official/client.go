package official

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"hash/crc32"
)

const (
	maxLoginConfigsBytes int64 = 1 << 20  // 1 MiB（實際約 2.5 KB）
	maxIndexBytes        int64 = 8 << 20  // 8 MiB（225 表索引約 105 KB）
	maxTableBytes        int64 = 32 << 20 // 32 MiB（單表密文 base64）
	maxTotalBytes        int64 = 256 << 20

	userAgent = "tos-auto-official/1.0 (+https://github.com/Miku0139oao/tos-auto)"
)

// assetNameRe 是官方表名白名單（表名會成為 DB 鍵與快照檔名）。
var assetNameRe = regexp.MustCompile(`^[A-Za-z0-9._@-]+$`)

// HTTPStatusError 是 CDN 回應非 200 的錯誤（4xx 不重試）；供上層判斷
// 「舊版設定檔已下架」等版本相關失效。
type HTTPStatusError struct {
	Code int
	URL  string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("HTTP %d（不重試）: %s", e.Code, e.URL)
}

// LoginConfigs 是登入設定（版本索引）回應中本套件需要的欄位。
type LoginConfigs struct {
	ID                 string `json:"id"`
	APIURL             string `json:"apiUrl"`
	GameAssetURL       string `json:"gameAssetUrl"`
	FloorScriptsNewURL string `json:"floorScriptsNewUrl"`
}

// IndexEntry 是 gameAsset 索引中的一張表。
type IndexEntry struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Size     int64  `json:"size"`
	Checksum int64  `json:"checksum"`
	Rows     int    `json:"rows"`
}

// Index 是解析後的 gameAsset 索引。
type Index struct {
	Entries  []IndexEntry
	SHA256   string // 原始索引 JSON 的 SHA-256（增量快路徑）
	BodySize int64
}

// OfficialClient 是官方 CDN 的 HTTP 客戶端（重試、上限、節流）。
type OfficialClient struct {
	httpc  *http.Client
	base   string
	bundle string
	delay  time.Duration
	logf   func(string, ...any)
	total  int64
}

// NewClient 依 Options 建立客戶端；Options.Client 為 nil 時內建 120s timeout。
func NewClient(opts Options) *OfficialClient {
	hc := opts.Client
	if hc == nil {
		hc = &http.Client{Timeout: 120 * time.Second}
	}
	base := opts.LoginConfigsBase
	if base == "" {
		base = DefaultLoginConfigsBase
	}
	bundle := opts.BundleID
	if bundle == "" {
		bundle = DefaultBundleID
	}
	delay := opts.Delay
	if delay <= 0 {
		delay = 100 * time.Millisecond
	}
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &OfficialClient{httpc: hc, base: base, bundle: bundle, delay: delay, logf: logf}
}

// sleepCtx 是可被 ctx 取消的 sleep。
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// get 抓取 URL：5xx／網路錯誤重試 2 次（1s、3s），4xx 不重試；回應大小上限 limit。
func (c *OfficialClient) get(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("不支援的網址 %q", rawURL)
	}
	retryDelays := []time.Duration{time.Second, 3 * time.Second}
	var lastErr error
	for attempt := 0; attempt <= len(retryDelays); attempt++ {
		if attempt > 0 {
			if err := sleepCtx(ctx, retryDelays[attempt-1]); err != nil {
				return nil, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, fmt.Errorf("建立請求 %s: %w", rawURL, err)
		}
		req.Header.Set("User-Agent", userAgent)
		resp, err := c.httpc.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = err
			c.logf("official：請求 %s 失敗（第 %d 次）：%v", rawURL, attempt+1, err)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		resp.Body.Close()
		if resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			c.logf("official：%s 回應 HTTP %d（第 %d 次）", rawURL, resp.StatusCode, attempt+1)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return nil, &HTTPStatusError{Code: resp.StatusCode, URL: rawURL}
		}
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if int64(len(body)) > limit {
			return nil, fmt.Errorf("回應超過上限 %d bytes: %s", limit, rawURL)
		}
		c.total += int64(len(body))
		if c.total > maxTotalBytes {
			return nil, fmt.Errorf("本次抓取總量超過上限 %d bytes", maxTotalBytes)
		}
		return body, nil
	}
	return nil, fmt.Errorf("重試後仍失敗: %w", lastErr)
}

func parseLoginConfigs(body []byte) (*LoginConfigs, error) {
	var lc LoginConfigs
	if err := json.Unmarshal(body, &lc); err != nil {
		return nil, fmt.Errorf("解析 loginConfigs: %w", err)
	}
	if lc.GameAssetURL == "" {
		return nil, fmt.Errorf("loginConfigs 缺少 gameAssetUrl")
	}
	return &lc, nil
}

// FetchLoginConfigs 以版本化 URL 取得 loginConfigs。
func (c *OfficialClient) FetchLoginConfigs(ctx context.Context, version, versionKey string) (*LoginConfigs, error) {
	u := BuildLoginConfigsURL(c.base, c.bundle, version, versionKey)
	return c.FetchLoginConfigsURL(ctx, u)
}

// FetchLoginConfigsURL 直接抓取指定的 loginConfigs URL。
func (c *OfficialClient) FetchLoginConfigsURL(ctx context.Context, rawURL string) (*LoginConfigs, error) {
	body, err := c.get(ctx, rawURL, maxLoginConfigsBytes)
	if err != nil {
		var se *HTTPStatusError
		if errors.As(err, &se) && (se.Code == http.StatusNotFound || se.Code == http.StatusForbidden) {
			return nil, fmt.Errorf("抓取 loginConfigs: %w（舊版設定檔可能已下架——版本可能已過時；請確認 TOS_OFFICIAL_VERSION／TOS_OFFICIAL_VERSION_KEY，或用 tos-tool official version --check 比對商店最新版本）", err)
		}
		return nil, fmt.Errorf("抓取 loginConfigs: %w", err)
	}
	return parseLoginConfigs(body)
}

type indexDoc struct {
	Data []IndexEntry `json:"data"`
}

// parseIndex 驗證並解析索引 JSON（名稱白名單、無重複、URL 合法、至少一張表）。
func parseIndex(body []byte, indexSHA string) (*Index, error) {
	var doc indexDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("解析 gameAsset 索引: %w", err)
	}
	if len(doc.Data) == 0 {
		return nil, fmt.Errorf("gameAsset 索引沒有任何表")
	}
	seen := make(map[string]struct{}, len(doc.Data))
	for i := range doc.Data {
		e := &doc.Data[i]
		if !assetNameRe.MatchString(e.Name) {
			return nil, fmt.Errorf("gameAsset 索引含非法表名 %q", e.Name)
		}
		if e.Name == FloorScriptTable || e.Name == FloorIndexTable || e.Name == FloorPreviewTable {
			return nil, fmt.Errorf("gameAsset 索引含地板線保留表名 %q（避免整表替換清掉地板資料）", e.Name)
		}
		if _, dup := seen[e.Name]; dup {
			return nil, fmt.Errorf("gameAsset 索引含重複表名 %q", e.Name)
		}
		seen[e.Name] = struct{}{}
		u, err := url.Parse(e.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("gameAsset 索引表 %s 的 URL 不合法: %q", e.Name, e.URL)
		}
	}
	return &Index{Entries: doc.Data, SHA256: indexSHA, BodySize: int64(len(body))}, nil
}

// FetchIndex 取得並驗證 gameAsset 索引（上限 8 MiB）。
func (c *OfficialClient) FetchIndex(ctx context.Context, gameAssetURL string) (*Index, error) {
	body, err := c.get(ctx, gameAssetURL, maxIndexBytes)
	if err != nil {
		return nil, fmt.Errorf("抓取 gameAsset 索引: %w", err)
	}
	idx, err := parseIndex(body, sha256Hex(body))
	if err != nil {
		return nil, err
	}
	return idx, nil
}

// FetchTable 下載單表：checksum 驗證 → base64 解碼 → ChaCha20 解密 → 明文 JSON 驗證。
// 回傳解密後明文（單表上限 32 MiB 密文）。
func (c *OfficialClient) FetchTable(ctx context.Context, key []byte, e IndexEntry) ([]byte, error) {
	if !assetNameRe.MatchString(e.Name) {
		return nil, fmt.Errorf("非法表名 %q", e.Name)
	}
	if e.Name == FloorScriptTable || e.Name == FloorIndexTable || e.Name == FloorPreviewTable {
		return nil, fmt.Errorf("表名 %q 為地板線保留名，拒絕下載", e.Name)
	}
	raw, err := c.get(ctx, e.URL, maxTableBytes)
	if err != nil {
		return nil, fmt.Errorf("下載表 %s: %w", e.Name, err)
	}
	// 索引 checksum 經實測為「下載原文（base64 文字）的 CRC32」；下載後強制重算，
	// 不把驗證留給後續解密（內容損毀或 CDN 快取錯亂都會在此擋下）。
	if e.Checksum != 0 {
		if sum := crc32.ChecksumIEEE(raw); uint32(e.Checksum) != sum {
			return nil, fmt.Errorf("表 %s checksum 不符（索引 %d、實際 %d）", e.Name, e.Checksum, sum)
		}
	}
	ciphertext, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("表 %s base64 解碼失敗: %w", e.Name, err)
	}
	plain, err := DecryptGameAsset(key, ciphertext)
	if err != nil {
		return nil, fmt.Errorf("表 %s 解密失敗: %w", e.Name, err)
	}
	// 首字元檢查不足以排除錯誤金鑰：亂數明文約 0.8% 會以 { 或 [ 開頭。
	// 再做完整 JSON 驗證（實際內容為 {"data":[...]}，由呼叫端 parseDataPayload 解析）。
	if !json.Valid(plain) {
		return nil, fmt.Errorf("表 %s 解密後明文不是合法 JSON（金鑰可能錯誤）: %w", e.Name, ErrNotJSON)
	}
	if e.Size > 0 && int64(len(raw)) != e.Size {
		// size 是「下載原文 bytes」（非解密後明文）；與 checksum 不同，這裡只提示索引中繼資料異常。
		c.logf("official：表 %s 下載大小 %d != 索引 size %d（索引中繼資料異常，內容已通過 checksum）", e.Name, len(raw), e.Size)
	}
	// 表間節流，避免對 CDN 連續爆量。
	return plain, nil
}
