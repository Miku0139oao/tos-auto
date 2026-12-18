// Package forum 爬取巴哈姆特神魔之塔哈啦板（bsn=23805）的頁面：
// 列表瀏覽、關鍵字搜尋、文章內容解析，以及匯入本機 SQLite 的增量流程。
//
// 看板列表與文章頁走手機版（m.gamer.com.tw）：桌面版（forum.gamer.com.tw）與
// api.gamer.com.tw 的看板列表端點皆無法匿名取得完整資料，手機版的 AJAX 列表與
// C.php 文章頁直接回傳伺服器端渲染的 HTML，是看板列表／文章爬取唯一可靠的入口。
// 即時關鍵字搜尋則走巴哈搜尋頁背後的公開 JSON API（api.gamer.com.tw/forum/v2/
// search.php，見 websearch.go：會搜到回文、附命中摘要與總筆數、資料中心 IP 也能
// 存取），由 Client.APIBase 指定。
package forum

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrThrottled 表示巴哈要求較長的冷卻時間（HTTP 429）。
// 呼叫端（尤其批次爬取）應停止整批請求、稍後再試，而不是換下一串繼續打。
var ErrThrottled = errors.New("巴哈限流（HTTP 429）")

const (
	// DefaultBase 是巴哈手機版網站。
	DefaultBase = "https://m.gamer.com.tw"
	// DefaultAPIBase 是巴哈公開 API 網站：只用於站內搜尋（/forum/v2/search.php，
	// 見 websearch.go）；文章頁與列表仍走手機版 DefaultBase。
	DefaultAPIBase = "https://api.gamer.com.tw"
	// BoardBSN 是神魔之塔哈啦板編號。
	BoardBSN = "23805"
	// MobileUA 以手機瀏覽器身分抓取；手機版頁面為伺服器端渲染。
	MobileUA = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/131.0 Mobile Safari/537.36"
)

// Client 是巴哈的 HTTP 客戶端（手機版列表／文章頁用 Base，站內搜尋 API 用
// APIBase），內建禮貌性速率限制與 429 冷卻。
type Client struct {
	HTTP *http.Client
	Base string
	// APIBase 是巴哈公開 API 網站（站內搜尋用）；空字串代表 DefaultAPIBase。
	APIBase string
	// MinInterval 是兩次請求之間的最小間隔；測試時可設為 0。
	MinInterval time.Duration

	mu       sync.Mutex
	last     time.Time
	cooldown time.Time // 429 後的全域冷卻期限，期間不再送出請求
}

// NewClient 建立預設客戶端（700ms 間隔，30 秒逾時）。
func NewClient() *Client {
	return &Client{
		HTTP:        &http.Client{Timeout: 30 * time.Second},
		Base:        DefaultBase,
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

// throttleErr 設定（或延長）全域冷卻並回傳可中止整批的哨兵錯誤。
func (c *Client) throttleErr(rawURL string, wait time.Duration) error {
	c.mu.Lock()
	if wait > 0 {
		if until := time.Now().Add(wait); until.After(c.cooldown) {
			c.cooldown = until
		}
	}
	remain := time.Until(c.cooldown)
	c.mu.Unlock()
	if remain > 0 {
		return fmt.Errorf("%w：伺服器要求約 %s 後再試（%s）", ErrThrottled, remain.Round(time.Second), rawURL)
	}
	return fmt.Errorf("%w（%s）", ErrThrottled, rawURL)
}

// cooldownRemaining 回傳距離冷卻結束還有多久（<=0 表示可請求）。
func (c *Client) cooldownRemaining() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Until(c.cooldown)
}

// get 抓取 URL，附手機 UA。禮貌策略：
//   - 429（限流）：尊重 Retry-After；要求超過 120 秒的冷卻時直接設定全域冷卻並
//     回傳 ErrThrottled（不等待、不重試）。短暫限流退避 5 秒、15 秒，兩次後放棄
//     並設定 60 秒冷卻；冷卻期間任何請求都會立刻得到 ErrThrottled。
//   - 網路錯誤／5xx：重試一次。
func (c *Client) get(ctx context.Context, rawURL, referer string) ([]byte, error) {
	var lastErr error
	retries, throttles := 0, 0
	for {
		if err := c.wait(ctx); err != nil {
			return nil, err
		}
		if d := c.cooldownRemaining(); d > 0 {
			return nil, fmt.Errorf("%w：伺服器要求約 %s 後再試（%s）", ErrThrottled, d.Round(time.Second), rawURL)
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
			if retries >= 1 {
				return nil, lastErr
			}
			retries++
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		status := resp.StatusCode
		retryAfter := resp.Header.Get("Retry-After")
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			if retries >= 1 {
				return nil, lastErr
			}
			retries++
			continue
		}
		switch {
		case status == http.StatusOK:
			return body, nil
		case status == http.StatusTooManyRequests:
			lastErr = fmt.Errorf("HTTP 429（請求過快被限流）：%s", rawURL)
			if secs, ok := retryAfterSeconds(retryAfter); ok && secs > 120 {
				// 伺服器明說要等很久：不要邊等邊打，直接中止整批。
				return nil, c.throttleErr(rawURL, time.Duration(secs)*time.Second)
			}
			if throttles >= 2 {
				return nil, c.throttleErr(rawURL, 60*time.Second)
			}
			throttles++
			t := time.NewTimer(retryAfterDelay(retryAfter, throttles))
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				return nil, ctx.Err()
			}
		default:
			lastErr = fmt.Errorf("HTTP %d：%s", status, rawURL)
			if retries >= 1 {
				return nil, lastErr
			}
			retries++
		}
	}
}

// retryAfterSeconds 解析 Retry-After 的秒數格式。
func retryAfterSeconds(header string) (int, bool) {
	secs, err := strconv.Atoi(strings.TrimSpace(header))
	if err != nil || secs < 0 {
		return 0, false
	}
	return secs, true
}

// retryAfterDelay 解析 Retry-After（秒，上限 120）；無效時依第 n 次退避給 5 秒、15 秒。
func retryAfterDelay(header string, n int) time.Duration {
	if secs, ok := retryAfterSeconds(header); ok {
		if secs > 120 {
			secs = 120
		}
		return time.Duration(secs) * time.Second
	}
	if n <= 1 {
		return 5 * time.Second
	}
	return 15 * time.Second
}

// listReferer 是論壇頁面的 Referer（手機版看板首頁）。
func (c *Client) listReferer() string { return c.Base + "/forum/B.php?bsn=" + BoardBSN }
