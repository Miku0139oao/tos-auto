package wiki

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ImageInfo 是單一 File: 頁面的圖片資訊。
type ImageInfo struct {
	Title    string
	URL      string
	ThumbURL string // 指定縮圖寬度時才有
	MIME     string
	Width    int
	Height   int
	Missing  bool
}

// GetImageInfo 查詢一批 File: 標題的圖片資訊；thumbWidth > 0 時附帶縮圖 URL。
func (c *Client) GetImageInfo(ctx context.Context, titles []string, thumbWidth int) (map[string]ImageInfo, error) {
	out := make(map[string]ImageInfo, len(titles))
	const batchSize = 50
	for i := 0; i < len(titles); i += batchSize {
		batch := titles[i:min(i+batchSize, len(titles))]
		params := map[string]string{
			"prop":   "imageinfo",
			"iiprop": "url|mime|size",
			"titles": strings.Join(batch, "|"),
		}
		if thumbWidth > 0 {
			params["iiurlwidth"] = fmt.Sprint(thumbWidth)
		}
		raw, err := c.get(ctx, params)
		if err != nil {
			return out, fmt.Errorf("查詢圖片資訊 %v…: %w", batch[:min(3, len(batch))], err)
		}
		var resp struct {
			Pages []struct {
				Title     string `json:"title"`
				Missing   bool   `json:"missing"`
				ImageInfo []struct {
					URL      string `json:"url"`
					ThumbURL string `json:"thumburl"`
					MIME     string `json:"mime"`
					Width    int    `json:"width"`
					Height   int    `json:"height"`
				} `json:"imageinfo"`
			} `json:"pages"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return out, fmt.Errorf("解析圖片資訊: %w", err)
		}
		for _, p := range resp.Pages {
			info := ImageInfo{Title: p.Title, Missing: p.Missing}
			if len(p.ImageInfo) > 0 {
				ii := p.ImageInfo[0]
				info.URL = ii.URL
				info.ThumbURL = ii.ThumbURL
				info.MIME = ii.MIME
				info.Width = ii.Width
				info.Height = ii.Height
			}
			out[p.Title] = info
		}
	}
	// 回填請求標題（MediaWiki 會正規化首字母與底線）。
	for _, t := range titles {
		if _, ok := out[t]; ok {
			continue
		}
		norm := strings.ReplaceAll(t, "_", " ")
		if _, ok := out[norm]; ok {
			out[t] = out[norm]
		}
	}
	return out, nil
}

// imageUserAgent 用於下載 static.wikia.nocookie.net 圖檔。Fandom 的 CDN
// 對資料中心 IP 上的非瀏覽器 User-Agent 較不友善，用瀏覽器樣式的 UA 較穩。
const imageUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36"

// wikiReferer 是下載 Fandom CDN 圖檔時必須帶的 Referer：CDN 有熱連結保護，
// 沒有 Referer 一律回 403（帶了之後連 bot UA 也放行）。
const wikiReferer = "https://tos.fandom.com/"

// Download 下載圖片並回傳內容與偵測到的 MIME 類型（大小上限 maxBytes）。
// 重試退避會看 ctx：逾時／取消時立即返回，不會把呼叫端的期限睡穿。
func (c *Client) Download(ctx context.Context, rawURL string, maxBytes int64) ([]byte, string, error) {
	if maxBytes <= 0 {
		maxBytes = 4 << 20
	}
	var lastErr error
	failErr := func(cause error) error {
		if lastErr == nil {
			return fmt.Errorf("下載圖片重試 %d 次仍失敗: %w", c.MaxRetries, cause)
		}
		return fmt.Errorf("下載圖片重試 %d 次仍失敗（%w）: %w", c.MaxRetries, cause, lastErr)
	}
	for attempt := 0; attempt <= c.MaxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, "", failErr(err)
		}
		if attempt > 0 {
			timer := time.NewTimer(time.Duration(attempt) * 2 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, "", failErr(ctx.Err())
			case <-timer.C:
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, "", err
		}
		// 圖檔走 static.wikia.nocookie.net：該 CDN 有熱連結保護，沒有
		// Referer 一律 403（維基 API 端點則接受 bot UA），因此下載需要
		// 瀏覽器樣式的 UA＋Referer；否則伺服器端渲染永遠抓不到角色圖。
		req.Header.Set("User-Agent", imageUserAgent)
		req.Header.Set("Referer", wikiReferer)
		req.Header.Set("Accept", "image/*")
		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			resp.Body.Close()
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, rawURL)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if int64(len(body)) > maxBytes {
			return nil, "", fmt.Errorf("圖片超過大小上限 %d bytes: %s", maxBytes, rawURL)
		}
		return body, http.DetectContentType(body), nil
	}
	return nil, "", fmt.Errorf("下載圖片重試 %d 次仍失敗: %w", c.MaxRetries, lastErr)
}
