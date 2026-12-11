package wiki

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetImageInfoAndDownload(t *testing.T) {
	webp := []byte("RIFF\x00\x00\x00\x00WEBPVP8 more-bytes-here")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api.php":
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			if got := r.Form.Get("prop"); got != "imageinfo" {
				t.Errorf("prop = %q", got)
			}
			if got := r.Form.Get("iiurlwidth"); got != "320" {
				t.Errorf("iiurlwidth = %q", got)
			}
			resp := map[string]any{
				"batchcomplete": true,
				"query": map[string]any{
					"pages": []any{
						map[string]any{
							"pageid": 1, "ns": 6, "title": "File:001i.png",
							"imageinfo": []any{map[string]any{
								"url":      srv.URL + "/orig/001i.png",
								"thumburl": srv.URL + "/thumb/001i.webp",
								"mime":     "image/png",
								"width":    512, "height": 512, "size": 12345,
							}},
						},
						map[string]any{"pageid": -1, "ns": 6, "title": "File:999i.png", "missing": true},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "/thumb/001i.webp":
			if ua := r.Header.Get("User-Agent"); !strings.HasPrefix(ua, "Mozilla/") {
				t.Errorf("CDN 圖檔下載應使用瀏覽器 UA：%q", ua)
			}
			if ref := r.Header.Get("Referer"); ref != wikiReferer {
				t.Errorf("CDN 圖檔下載必須帶 Referer（熱連結保護，缺了回 403）：%q", ref)
			}
			w.Header().Set("Content-Type", "image/webp")
			_, _ = w.Write(webp)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient()
	c.BaseURL = srv.URL + "/api.php"
	c.MinInterval = 0
	c.MaxRetries = 0
	c.HTTP = srv.Client()

	infos, err := c.GetImageInfo(context.Background(), []string{"File:001i.png", "File:999i.png"}, 320)
	if err != nil {
		t.Fatalf("GetImageInfo: %v", err)
	}
	info, ok := infos["File:001i.png"]
	if !ok || info.Missing {
		t.Fatalf("File:001i.png 資訊 = %+v, ok=%v", info, ok)
	}
	if info.ThumbURL != srv.URL+"/thumb/001i.webp" || info.Width != 512 {
		t.Errorf("圖片資訊 = %+v", info)
	}
	if missing := infos["File:999i.png"]; !missing.Missing {
		t.Errorf("File:999i.png 應為 missing：%+v", missing)
	}

	data, mime, err := c.Download(context.Background(), info.ThumbURL, 1<<20)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if mime != "image/webp" {
		t.Errorf("mime = %q", mime)
	}
	if len(data) != len(webp) {
		t.Errorf("下載長度 = %d，期望 %d", len(data), len(webp))
	}
}
