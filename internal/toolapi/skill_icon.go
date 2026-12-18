package toolapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Miku0139oao/tos-auto/internal/render"
	"github.com/Miku0139oao/tos-auto/internal/wiki"
)

// SkillIconFunc 取得單一官方敵技圖示二進位與 MIME（nil 表示停用圖示抓取）。
type SkillIconFunc func(ctx context.Context, filename string) ([]byte, string, error)

// skillIconTimeout 是單一圖示抓取（查圖資＋下載縮圖）的逾時上限；測試可調短。
var skillIconTimeout = 30 * time.Second

// WikiSkillIcon 回傳從神魔 wiki 抓取官方敵技圖示（64px PNG 縮圖）的實作。
func WikiSkillIcon() SkillIconFunc {
	c := wiki.NewClient()
	return func(ctx context.Context, filename string) ([]byte, string, error) {
		filename = strings.TrimSpace(filename)
		if filename == "" {
			return nil, "", fmt.Errorf("敵技圖示檔名為空")
		}
		// MediaWiki 會把檔案標題首字母正規化為大寫，但 GetImageInfo 只回填底線→空白，
		// 小寫開頭的檔名（如 road-roller.png）需一併查詢首字母大寫版本。
		titles := []string{"File:" + filename}
		if capTitle := "File:" + capitalizeFirst(filename); capTitle != titles[0] {
			titles = append(titles, capTitle)
		}
		infos, err := c.GetImageInfo(ctx, titles, 64)
		if err != nil {
			return nil, "", err
		}
		var info wiki.ImageInfo
		found := false
		for _, title := range titles {
			if it, ok := infos[title]; ok && !it.Missing && it.ThumbURL != "" {
				info, found = it, true
				break
			}
		}
		if !found {
			return nil, "", fmt.Errorf("wiki 找不到敵技圖示 %s", titles[0])
		}
		img, mime, err := c.Download(ctx, pngThumbURL(info.ThumbURL), 3<<20)
		if err != nil {
			return nil, "", err
		}
		return img, mime, nil
	}
}

// capitalizeFirst 將字串首個字母轉為大寫（MediaWiki 標題正規化規則）。
func capitalizeFirst(s string) string {
	for i, r := range s {
		if r >= 'a' && r <= 'z' {
			return s[:i] + string(r-'a'+'A') + s[i+1:]
		}
		return s
	}
	return s
}

// parseSkillIcons 解析資料庫 skills.icon 欄位（逗號分隔檔名），過濾空白與非法的 wiki 模板／路徑片段並保序去重。
func parseSkillIcons(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	seen := make(map[string]bool, len(parts))
	var out []string
	for _, item := range parts {
		name := strings.TrimSpace(item)
		if !isValidSkillIconFilename(name) || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func isValidSkillIconFilename(name string) bool {
	if name == "" || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		// 半形空白在 MediaWiki 檔案標題合法（如 SI Bread.png）；控制字元與其他空白仍拒絕。
		if unicode.IsControl(r) || (unicode.IsSpace(r) && r != ' ') || strings.ContainsRune(`/\{}|=<>#:`, r) {
			return false
		}
	}
	lower := strings.ToLower(name)
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".gif"} {
		if strings.HasSuffix(lower, ext) && len(name) > len(ext) {
			return true
		}
	}
	return false
}

// assignSkillIcons 將一條 ES 的圖示清單配給拆開後的技能 chip。
// 僅單段技能使用官方圖示（最多取前 2 個）。多段技能（"A ‧ B"）的 skills.icon
// 清單順序與分段名稱沒有可靠對應（實測「無限回復 ‧ 越攻越強」圖示順序相反、
// 多數多段技能圖示數與段數不符），1:1 硬配會把圖示掛到錯的 chip，故一律不用。
func assignSkillIcons(parts []string, icons []string) [][]string {
	if len(parts) != 1 || len(icons) == 0 {
		return nil
	}
	n := len(icons)
	if n > 2 {
		n = 2
	}
	return [][]string{append([]string(nil), icons[:n]...)}
}

func skillIconCacheStem(filename string) string {
	sum := sha256.Sum256([]byte(filename))
	h := hex.EncodeToString(sum[:])[:12]

	base := filename
	if dot := strings.LastIndexByte(base, '.'); dot > 0 {
		base = base[:dot]
	}
	var ascii strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			ascii.WriteRune(r)
			if ascii.Len() >= 24 {
				break
			}
		}
	}
	if ascii.Len() > 0 {
		return "esicon-" + ascii.String() + "-" + h
	}
	return "esicon-" + h
}

func (a *API) skillIconDataURI(ctx context.Context, filename, outDir string, force bool) string {
	if a.SkillIcon == nil || !isValidSkillIconFilename(filename) {
		return ""
	}
	var cacheDir, imgPath, failPath string
	if strings.TrimSpace(outDir) != "" {
		cacheDir = filepath.Join(outDir, ".cache")
		stem := skillIconCacheStem(filename)
		imgPath = filepath.Join(cacheDir, stem+".img")
		failPath = filepath.Join(cacheDir, stem+".fail")
	}

	readCache := func() string {
		if imgPath == "" {
			return ""
		}
		b, err := os.ReadFile(imgPath)
		if err != nil || len(b) == 0 {
			return ""
		}
		mime, ok := imageMIME(b)
		if !ok {
			return ""
		}
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)
	}

	if !force && cacheDir != "" {
		if uri := readCache(); uri != "" {
			return uri
		}
		if st, err := os.Stat(failPath); err == nil && time.Since(st.ModTime()) < 24*time.Hour {
			return ""
		}
	}

	// 已取消時不再外呼；若 force 則仍可回傳既有的磁碟快取。
	if ctx.Err() != nil {
		return readCache()
	}
	fctx, cancel := context.WithTimeout(ctx, skillIconTimeout)
	defer cancel()
	img, _, err := a.SkillIcon(fctx, filename)
	mime, ok := imageMIME(img)
	if err != nil || len(img) == 0 || !ok {
		// 只有呼叫端取消才不寫 .fail；單一圖示的 30 秒逾時仍算抓取失敗，
		// 會寫入 24h 負向快取，避免每次 Render 都重卡一次逾時。
		if cacheDir != "" && ctx.Err() == nil {
			_ = os.MkdirAll(cacheDir, 0o755)
			_ = writeFileAtomic(failPath, nil)
		}
		if force || ctx.Err() != nil {
			return readCache()
		}
		return ""
	}

	uri := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(img)
	if cacheDir != "" {
		if err := os.MkdirAll(cacheDir, 0o755); err == nil {
			_ = os.Remove(failPath)
			_ = writeFileAtomic(imgPath, img)
		}
	}
	return uri
}

func (a *API) stageSkillIcons(ctx context.Context, spec render.CardSpec, outDir string, force bool) map[string]string {
	if a.SkillIcon == nil {
		return nil
	}
	seen := map[string]bool{}
	var unique []string
	for _, w := range spec.Waves {
		for _, sk := range w.Skills {
			for _, fn := range sk.Icons {
				if isValidSkillIconFilename(fn) && !seen[fn] {
					seen[fn] = true
					unique = append(unique, fn)
				}
			}
		}
	}
	if len(unique) == 0 {
		return nil
	}

	out := make(map[string]string, len(unique))
	var mu sync.Mutex
	jobs := make(chan string)
	workers := 4
	if len(unique) < workers {
		workers = len(unique)
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for name := range jobs {
				// 取消／逾時後不再外呼，讓請求快速結束釋放渲染鎖。
				if ctx.Err() != nil {
					continue
				}
				if uri := a.skillIconDataURI(ctx, name, outDir, force); uri != "" {
					mu.Lock()
					out[name] = uri
					mu.Unlock()
				}
			}
		}()
	}
feed:
	for _, fn := range unique {
		select {
		case jobs <- fn:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	if len(out) == 0 {
		return nil
	}
	return out
}
