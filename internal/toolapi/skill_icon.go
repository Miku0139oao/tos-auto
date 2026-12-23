package toolapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Miku0139oao/tos-auto/internal/cardimage"
	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/parser"
	"github.com/Miku0139oao/tos-auto/internal/render"
	"github.com/Miku0139oao/tos-auto/internal/wiki"
)

// SkillIconFunc 取得單一官方敵技圖示二進位與 MIME（nil 表示停用圖示抓取）。
type SkillIconFunc func(ctx context.Context, filename string) ([]byte, string, error)

// skillIconTimeout 是單一圖示抓取（查圖資＋下載縮圖）的逾時上限；測試可調短。
var skillIconTimeout = 30 * time.Second

// WikiSkillIcon 回傳從神魔 wiki 抓取官方敵技圖示（64px PNG 縮圖）的實作。
// 同時湧入的多個檔名會短暫合批（最多 50 個）一次查圖資，避免詳情面板一次載入
// 數十個圖示時被 MediaWiki API 的 300ms 節流逐檔拖慢；同檔名只下載一次。
func WikiSkillIcon() SkillIconFunc {
	return wikiSkillIconWithClient(wiki.NewClient())
}

// OfficialSkillIcon 回傳敵技圖示來源：SKI###.png 直接對應官方 patchInfo@android
// 的 gameplayicons/icon### bundle（已與維基同檔名圖逐像素比對一致），優先向官方
// 取圖；不是 SKI###.png 或官方抓取失敗時，才退回 WikiSkillIcon 從維基抓縮圖。
// 官方圖示解碼後為 64×64 PNG，MIME 固定 image/png。
func OfficialSkillIcon(d *db.DB) SkillIconFunc {
	wikiFn := WikiSkillIcon()
	var src *cardimage.OfficialSource
	if d != nil {
		src = cardimage.NewOfficialSource(d, nil)
	}
	return func(ctx context.Context, filename string) ([]byte, string, error) {
		filename = strings.TrimSpace(filename)
		if src != nil {
			if n := cardimage.SkillIconNumber(filename); n > 0 {
				if data, err := src.FetchSkillIcon(ctx, n); err == nil && len(data) > 0 {
					return data, "image/png", nil
				}
				if ctx.Err() != nil {
					return nil, "", ctx.Err()
				}
			}
		}
		return wikiFn(ctx, filename)
	}
}

type skillIconResult struct {
	img  []byte
	mime string
	err  error
}

type skillIconWaiter struct {
	filename string
	ch       chan skillIconResult
}

func wikiSkillIconWithClient(c *wiki.Client) SkillIconFunc {
	pending := make(chan skillIconWaiter, 512)
	go runSkillIconBatcher(c, pending)
	return func(ctx context.Context, filename string) ([]byte, string, error) {
		filename = strings.TrimSpace(filename)
		if filename == "" {
			return nil, "", fmt.Errorf("敵技圖示檔名為空")
		}
		ch := make(chan skillIconResult, 1)
		select {
		case pending <- skillIconWaiter{filename: filename, ch: ch}:
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
		select {
		case r := <-ch:
			return r.img, r.mime, r.err
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
	}
}

// runSkillIconBatcher 收集短時間內湧入的圖示請求，合批查詢圖資後並行下載。
func runSkillIconBatcher(c *wiki.Client, pending <-chan skillIconWaiter) {
	for first := range pending {
		batch := []skillIconWaiter{first}
		timer := time.NewTimer(40 * time.Millisecond)
	collect:
		for len(batch) < 50 {
			select {
			case w := <-pending:
				batch = append(batch, w)
			case <-timer.C:
				break collect
			}
		}
		timer.Stop()
		results := fetchSkillIconBatch(c, batch)
		for _, w := range batch {
			r, ok := results[w.filename]
			if !ok {
				r.err = fmt.Errorf("敵技圖示 %s 抓取結果遺失", w.filename)
			}
			w.ch <- r
		}
	}
}

// fetchSkillIconBatch 以單次 GetImageInfo 查一批檔名，再並行下載各檔縮圖。
func fetchSkillIconBatch(c *wiki.Client, batch []skillIconWaiter) map[string]skillIconResult {
	results := make(map[string]skillIconResult, len(batch))
	titleByFile := make(map[string][]string, len(batch))
	var titles []string
	seenTitle := map[string]bool{}
	seenFile := map[string]bool{}
	var files []string
	for _, w := range batch {
		if seenFile[w.filename] {
			continue
		}
		seenFile[w.filename] = true
		files = append(files, w.filename)
		// MediaWiki 會把檔案標題首字母正規化為大寫，但 GetImageInfo 只回填底線→空白，
		// 小寫開頭的檔名（如 road-roller.png）需一併查詢首字母大寫版本。
		list := []string{"File:" + w.filename}
		if capTitle := "File:" + capitalizeFirst(w.filename); capTitle != list[0] {
			list = append(list, capTitle)
		}
		titleByFile[w.filename] = list
		for _, t := range list {
			if !seenTitle[t] {
				seenTitle[t] = true
				titles = append(titles, t)
			}
		}
	}
	bctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	infos, err := c.GetImageInfo(bctx, titles, 64)
	if err != nil {
		for _, f := range files {
			results[f] = skillIconResult{err: err}
		}
		return results
	}
	type job struct {
		file string
		url  string
	}
	var jobs []job
	for _, f := range files {
		found := false
		for _, t := range titleByFile[f] {
			if it, ok := infos[t]; ok && !it.Missing && it.ThumbURL != "" {
				jobs = append(jobs, job{file: f, url: it.ThumbURL})
				found = true
				break
			}
		}
		if !found {
			results[f] = skillIconResult{err: fmt.Errorf("wiki 找不到敵技圖示 File:%s", f)}
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	workers := 6
	if len(jobs) < workers {
		workers = len(jobs)
	}
	ch := make(chan job)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range ch {
				img, mime, derr := c.Download(bctx, pngThumbURL(j.url), 3<<20)
				if derr == nil && len(img) == 0 {
					derr = fmt.Errorf("敵技圖示 %s 為空檔", j.file)
				}
				mu.Lock()
				results[j.file] = skillIconResult{img: img, mime: mime, err: derr}
				mu.Unlock()
			}
		}()
	}
	for _, j := range jobs {
		ch <- j
	}
	close(ch)
	wg.Wait()
	return results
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

// IsValidSkillIconFilename 回報檔名是否可安全用於抓取官方敵技圖示（供 HTTP 端點驗證）。
func IsValidSkillIconFilename(name string) bool {
	return isValidSkillIconFilename(name)
}

// rawSkillIconParams 是維基敵人技能範本（raw JSON）裡依序宣告圖示的參數。
type rawSkillIconParams struct {
	Icon   string `json:"icon"`
	Icon2  string `json:"icon2"`
	Icon3  string `json:"icon3"`
	Icon4  string `json:"icon4"`
	Icon5  string `json:"icon5"`
	Icon6  string `json:"icon6"`
	Icon7  string `json:"icon7"`
	Icon8  string `json:"icon8"`
	Icon9  string `json:"icon9"`
	Icon10 string `json:"icon10"`
	Icon11 string `json:"icon11"`
	Icon12 string `json:"icon12"`
}

// SkillIconFiles 回傳一條敵技列的全部官方敵技圖示檔名：合併 raw 範本參數
// icon、icon2…icon12 與 Icon 欄，過濾非法檔名並保序去重。
// 維基頁面把整組圖示排在技能名稱前，多段技能（"A ‧ B"）的圖示與分段名稱沒有
// 可靠的一對一對應，但整組圖示仍屬於這個敵技（詳情頁與圖卡以第一段開頭的
// 圖示列呈現，最多 2 個）。
func SkillIconFiles(s *model.Skill) []string {
	if s == nil {
		return nil
	}
	var parts []string
	if raw := strings.TrimSpace(s.Raw); raw != "" {
		var p rawSkillIconParams
		if json.Unmarshal([]byte(raw), &p) == nil {
			parts = append(parts, p.Icon, p.Icon2, p.Icon3, p.Icon4, p.Icon5, p.Icon6,
				p.Icon7, p.Icon8, p.Icon9, p.Icon10, p.Icon11, p.Icon12)
		}
	}
	parts = append(parts, s.Icon)
	return parseSkillIcons(strings.Join(parts, ","))
}

// SkillIconsForDisplay 回傳技能列可顯示的官方敵技圖示檔名：沿用圖卡渲染規則，
// 依宣告順序最多取前 2 個；多段技能只在第一段（整組名稱開頭）呈現代表圖示，
// 不逐一硬配到各分段。
func SkillIconsForDisplay(name, rawIcon string) []string {
	norm := parser.NormalizeWikiText(strings.TrimSpace(name))
	if norm == "" {
		return nil
	}
	var parts []string
	for _, p := range strings.Split(norm, " ‧ ") {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	shown := assignSkillIcons(parts, parseSkillIcons(rawIcon))
	if len(shown) == 0 || len(shown[0]) == 0 {
		return nil
	}
	return append([]string(nil), shown[0]...)
}

// assignSkillIcons 將一條 ES 的整組圖示配給拆開後的技能 chip。
// 維基範本把該敵技的所有圖示（icon、icon2…）排在技能名稱前面，並未逐段對應，
// 圖示順序也常與分段順序不一致（實測「無限回復 ‧ 越攻越強」圖示清單相反，
// 多數多段技能圖示數與段數不符）。因此只在第一個分段（整組技能名稱的開頭）
// 放代表圖示（最多 2 個），其餘分段不重複顯示，避免把圖示掛到錯的段落。
func assignSkillIcons(parts []string, icons []string) [][]string {
	if len(parts) == 0 || len(icons) == 0 {
		return nil
	}
	n := len(icons)
	if n > 2 {
		n = 2
	}
	out := make([][]string, len(parts))
	out[0] = append([]string(nil), icons[:n]...)
	return out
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
