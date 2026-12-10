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
			return c.Download(ctx, info.ThumbURL, 3<<20)
		}
		return nil, "", fmt.Errorf("維基沒有卡片 %03d 的圖檔", cardID)
	}
}

// imageMIME 回傳圖片 MIME；非圖片內容回傳 ok=false。
func imageMIME(b []byte) (string, bool) {
	m := http.DetectContentType(b)
	if strings.HasPrefix(m, "image/") {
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
func (a *API) portraitDataURI(cardID int, outDir string, force bool) (string, bool) {
	if a.Portrait == nil {
		return "", false
	}
	cachePath := filepath.Join(outDir, ".cache", fmt.Sprintf("card-%03d.img", cardID))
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
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		b, _, err := a.Portrait(ctx, cardID)
		cancel()
		if err == nil && len(b) > 0 {
			if _, isImage := imageMIME(b); isImage {
				if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err == nil {
					_ = writeFileAtomic(cachePath, b)
				}
				data, ok = b, true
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
