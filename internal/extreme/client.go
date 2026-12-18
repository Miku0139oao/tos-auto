// Package extreme 匯入巴哈神魔板「通關隊長彙整」系列：
// 以手機版 AJAX 枚舉彙整串，解析第一樓的 Google 試算表連結，抓取各分頁 CSV，
// 解析出極限通關隊伍與卡片出場統計，寫入 SQLite 後供排行查詢。
//
// 全部以標準庫實作（net/http、encoding/csv、regexp），不依賴外部程式。
package extreme

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	// DefaultBahamutBase 是巴哈手機版網站；論壇列表與文章皆由此取得。
	DefaultBahamutBase = "https://m.gamer.com.tw"
	// DefaultSheetsBase 是 Google 試算表下載端點。
	DefaultSheetsBase = "https://docs.google.com"
	// MobileUA 以手機瀏覽器身分抓取，巴哈手機版頁面為伺服器端渲染。
	MobileUA = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/131.0 Mobile Safari/537.36"
)

// Client 是巴哈與 Google 試算表的 HTTP 客戶端，內建禮貌性速率限制。
type Client struct {
	HTTP        *http.Client
	BahamutBase string
	SheetsBase  string
	// MinInterval 是兩次請求之間的最小間隔；測試時可設為 0。
	MinInterval time.Duration

	mu   sync.Mutex
	last time.Time
}

// NewClient 建立預設客戶端（700ms 間隔，30 秒逾時）。
func NewClient() *Client {
	return &Client{
		HTTP:        &http.Client{Timeout: 30 * time.Second},
		BahamutBase: DefaultBahamutBase,
		SheetsBase:  DefaultSheetsBase,
		MinInterval: 700 * time.Millisecond,
	}
}

// wait 依 MinInterval 節流；ctx 取消時立即返回。
func (c *Client) wait(ctx context.Context) error {
	if c.MinInterval <= 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if d := time.Until(c.last.Add(c.MinInterval)); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	c.last = time.Now()
	return nil
}

// get 抓取 URL，附手機 UA；5xx 或網路錯誤重試一次。
func (c *Client) get(ctx context.Context, rawURL, referer string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.wait(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", MobileUA)
		req.Header.Set("Accept-Language", "zh-TW,zh;q=0.9,en;q=0.5")
		if referer != "" {
			req.Header.Set("Referer", referer)
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("HTTP %d：%s", resp.StatusCode, rawURL)
			continue
		}
		return body, nil
	}
	return nil, lastErr
}
