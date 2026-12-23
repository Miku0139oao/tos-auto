package toolapi

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/wiki"
)

// PortraitFunc 取得單一卡片的角色圖，回傳圖檔位元組與 MIME 類型。
type PortraitFunc func(ctx context.Context, cardID int) ([]byte, string, error)

// WikiPortrait 回傳「從神魔維基抓卡片圖檔」的 PortraitFunc：
// 優先取 <編號>i.png 方形頭像的 320px 縮圖，沒有時退回 <編號>.png 卡面。
func WikiPortrait() PortraitFunc {
	c := wiki.NewClient()
	return func(ctx context.Context, cardID int) ([]byte, string, error) {
		icon := fmt.Sprintf("File:%03di.png", cardID)
		full := fmt.Sprintf("File:%03d.png", cardID)
		titles := []string{icon, full}
		infos, err := c.GetImageInfo(ctx, titles, 320)
		if err != nil {
			return nil, "", err
		}
		for _, t := range titles {
			info, ok := infos[t]
			if !ok || info.Missing || info.ThumbURL == "" {
				continue
			}
			return c.Download(ctx, pngThumbURL(info.ThumbURL), 3<<20)
		}
		return nil, "", fmt.Errorf("維基沒有卡片 %03d 的圖檔", cardID)
	}
}

// pngThumbURL 要求 CDN 以 PNG（而非 WebP）回傳縮圖：Fandom 對 .png 縮圖網址
// 預設一律回 WebP，即使加了 Accept: image/png 也一樣；而部分 SVG 轉檔環境
// （librsvg／gdk-pixbuf 沒裝 webp loader）遇到 WebP 會靜默畫成空白框，
// 因此必須在源頭指定 format=png。
func pngThumbURL(u string) string {
	if u == "" {
		return u
	}
	sep := "?"
	if strings.Contains(u, "?") {
		sep = "&"
	}
	return u + sep + "format=png"
}

// imageMIME 回傳可安全嵌入 SVG 的圖片 MIME；非 PNG/JPEG/GIF 一律視為不可用。
// 特別是 WebP：瀏覽器能解，但 rsvg-convert／librsvg 常見環境沒有 webp loader，
// 會安靜地輸出空白框，所以寧可讓呼叫端退回屬性色塊。
func imageMIME(b []byte) (string, bool) {
	switch m := http.DetectContentType(b); m {
	case "image/png", "image/jpeg", "image/gif":
		return m, true
	}
	return "", false
}

// writeFileAtomic 先寫暫存檔再改名，避免留下半截檔案。
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-*")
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
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// portraitDataURI 取得卡片角色圖並轉成 data URI。
// 圖檔快取在 <outDir>/.cache/card-<編號>.img；force=true 時重新抓取，
// 抓取失敗仍會退回既有快取。回傳 ok=false 時改用屬性色塊。
// 抓取失敗會留下 card-<編號>.fail 標記，24 小時內不再重試（避免每次渲染
// 都對 CDN 重打一次）；外層 ctx 被取消不記為失敗。
func (a *API) portraitDataURI(ctx context.Context, cardID int, outDir string, force bool) (string, bool) {
	if a.Portrait == nil {
		return "", false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cachePath := filepath.Join(outDir, ".cache", fmt.Sprintf("card-%03d.img", cardID))
	failPath := filepath.Join(outDir, ".cache", fmt.Sprintf("card-%03d.fail", cardID))
	readCache := func() ([]byte, bool) {
		b, err := os.ReadFile(cachePath)
		if err != nil || len(b) == 0 {
			return nil, false
		}
		if _, ok := imageMIME(b); !ok {
			return nil, false // 壞快取（截斷、非圖片）視同不存在
		}
		return b, true
	}

	var data []byte
	var ok bool
	if !force {
		data, ok = readCache()
	}
	if !ok {
		// 最近抓失敗過就不再重打；force 仍允許重試一次。
		if !force {
			if st, err := os.Stat(failPath); err == nil && time.Since(st.ModTime()) < 24*time.Hour {
				return "", false
			}
		}
		fctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		b, _, err := a.Portrait(fctx, cardID)
		cancel()
		if err == nil && len(b) > 0 {
			if _, isImage := imageMIME(b); isImage {
				if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err == nil {
					_ = writeFileAtomic(cachePath, b)
					_ = os.Remove(failPath)
				}
				data, ok = b, true
			} else if ctx.Err() == nil {
				// 抓到了但不是可安全嵌入的圖片（例如 WebP）：同樣視為失敗並寫入負向快取。
				if err := os.MkdirAll(filepath.Dir(failPath), 0o755); err == nil {
					_ = os.WriteFile(failPath, []byte(time.Now().UTC().Format(time.RFC3339)), 0o644)
				}
			}
		} else if ctx.Err() == nil {
			// 真正失敗（非取消、無資料）才記錄負向快取。
			if err := os.MkdirAll(filepath.Dir(failPath), 0o755); err == nil {
				_ = os.WriteFile(failPath, []byte(time.Now().UTC().Format(time.RFC3339)), 0o644)
			}
		}
		if !ok && force {
			data, ok = readCache() // 重新抓取失敗：沿用舊圖
		}
	}
	if !ok {
		return "", false
	}
	mime, isImage := imageMIME(data)
	if !isImage {
		return "", false
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), true
}
