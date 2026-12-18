package toolapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image/png"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var pngMagic = []byte("\x89PNG\r\n\x1a\n")

const (
	// overallTimeout 是整條轉檔鏈的總時限；超過後不再啟動新的 backend。
	overallTimeout = 150 * time.Second
	// attemptTimeout 是單一 backend／單一模式的時限；卡住只消耗自己的額度，
	// 不會拖垮後續備援。
	attemptTimeout = 25 * time.Second
	// browserMaxSide 限制無頭瀏覽器截圖高度上限，避免 Chromium 超高視窗截圖出現下半空白截斷。
	browserMaxSide = 16384
)

// RasterizePNG 將 SVG 轉成指定尺寸的 PNG。
func RasterizePNG(svgPath, pngPath string, width, height int) error {
	return RasterizePNGContext(context.Background(), svgPath, pngPath, width, height)
}

// RasterizePNGContext 與 RasterizePNG 相同，但支援以 ctx 中止轉檔流程。
// 優先使用 rsvg-convert／Inkscape；沒有時改用 Chrome／Chromium／Edge／Firefox
// 的無頭模式截圖（各自使用暫存設定檔，不影響使用者正在開的瀏覽器）。
//
// 所有 backend 都先輸出到同目錄的唯一暫存檔，驗證通過後才 rename 到目標路徑：
// 瀏覽器靜默失敗（exit 0 但沒寫檔）或下半空白截斷不會被誤判成成功，既有 PNG 也不會在
// 失敗時被刪除或覆寫。
func RasterizePNGContext(ctx context.Context, svgPath, pngPath string, width, height int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if width <= 0 || height <= 0 {
		return fmt.Errorf("PNG 尺寸不合法：%dx%d", width, height)
	}
	absSVG, err := filepath.Abs(svgPath)
	if err != nil {
		return err
	}
	absPNG, err := filepath.Abs(pngPath)
	if err != nil {
		return err
	}
	dir := filepath.Dir(absPNG)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	pageURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(absSVG)}).String()

	total, cancelTotal := context.WithTimeout(ctx, overallTimeout)
	defer cancelTotal()

	tmp, err := os.CreateTemp(dir, ".png-out-*.png")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	tmp.Close()
	os.Remove(tmpName) // 讓 backend 自行建立；避免各工具對既有空檔行為不一
	defer os.Remove(tmpName)

	var lastErr error
	try := func(label, bin string, args ...string) bool {
		if err := total.Err(); err != nil {
			if lastErr == nil {
				lastErr = fmt.Errorf("超過整體轉檔時限（%s）", overallTimeout)
			}
			return false
		}
		os.Remove(tmpName)
		ctx, cancel := context.WithTimeout(total, attemptTimeout)
		runErr := runCmd(ctx, bin, args...)
		cancel()
		if runErr == nil {
			runErr = verifyPNG(tmpName, width, height)
		}
		if runErr == nil {
			runErr = verifyPNGContent(tmpName, false)
		}
		if runErr != nil {
			lastErr = fmt.Errorf("%s：%w", label, runErr)
			os.Remove(tmpName)
			return false
		}
		if err := renameWithRetry(tmpName, absPNG); err != nil {
			lastErr = fmt.Errorf("%s：寫入 %s 失敗：%w", label, filepath.Base(absPNG), err)
			os.Remove(tmpName)
			return false
		}
		return true
	}

	if bin, err := exec.LookPath("rsvg-convert"); err == nil {
		if try("rsvg-convert", bin, "-w", strconv.Itoa(width), "-h", strconv.Itoa(height), "-o", tmpName, absSVG) {
			return nil
		}
	}
	if bin, err := exec.LookPath("inkscape"); err == nil {
		if try("inkscape", bin, absSVG, "--export-type=png", "--export-filename="+tmpName,
			"-w", strconv.Itoa(width), "-h", strconv.Itoa(height)) {
			return nil
		}
	}

	if width > browserMaxSide || height > browserMaxSide {
		if lastErr == nil {
			lastErr = fmt.Errorf("圖卡尺寸 %dx%d 超過無頭瀏覽器截圖上限（單邊<=%d）", width, height, browserMaxSide)
		}
	} else {
		for _, bin := range browserCandidates() {
			if _, err := os.Stat(bin); err != nil {
				continue
			}
			profile, err := os.MkdirTemp("", "tos-raster-*")
			if err != nil {
				return err
			}
			isFirefox := strings.HasPrefix(strings.ToLower(filepath.Base(bin)), "firefox")
			modes := []string{"--headless=new", "--headless"}
			if isFirefox {
				modes = []string{"--headless"}
			}
			ok := false
			for _, headless := range modes {
				args := browserArgs(bin, isFirefox, headless, profile, tmpName, pageURL, width, height)
				if try(filepath.Base(bin), bin, args...) {
					ok = true
					break
				}
				if isFirefox {
					break // Firefox 只有一種無頭模式
				}
			}
			os.RemoveAll(profile)
			if ok {
				return nil
			}
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("找不到可用的轉檔工具")
	}
	return fmt.Errorf("SVG→PNG 轉檔失敗：%w（可用 rsvg-convert、Inkscape，或安裝 Chrome／Edge／Firefox）", lastErr)
}

// renameWithRetry 在 Windows 上目標檔可能被檢視器／同步軟體短暫鎖住，
// 以短間隔重試數次。
func renameWithRetry(src, dst string) error {
	var err error
	for i := 0; i < 5; i++ {
		if err = os.Rename(src, dst); err == nil {
			return nil
		}
		if runtime.GOOS != "windows" {
			return err
		}
		time.Sleep(time.Duration(100*(i+1)) * time.Millisecond)
	}
	return err
}

func browserArgs(bin string, isFirefox bool, headless, profile, pngPath, pageURL string, width, height int) []string {
	size := fmt.Sprintf("--window-size=%d,%d", width, height)
	if isFirefox {
		return []string{headless, "--no-remote", "-profile", profile, size, "--screenshot", pngPath, pageURL}
	}
	return []string{
		headless, "--disable-gpu", "--hide-scrollbars", "--force-device-scale-factor=1",
		"--user-data-dir=" + profile, size, "--screenshot=" + pngPath, pageURL,
	}
}

// browserCandidates 回傳可用的 Chromium／Firefox 執行檔（去重、Chrome 優先）。
func browserCandidates() []string {
	var out []string
	seen := make(map[string]bool)
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, name := range []string{"chrome", "google-chrome", "chromium", "chromium-browser", "msedge", "microsoft-edge", "firefox"} {
		if p, err := exec.LookPath(name); err == nil {
			add(p)
		}
	}
	switch runtime.GOOS {
	case "windows":
		for _, p := range []string{
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Mozilla Firefox\firefox.exe`,
			`C:\Program Files (x86)\Mozilla Firefox\firefox.exe`,
		} {
			add(p)
		}
	case "darwin":
		for _, p := range []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Firefox.app/Contents/MacOS/firefox",
		} {
			add(p)
		}
	}
	return out
}

func runCmd(ctx context.Context, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 240 {
			msg = msg[:240]
		}
		return fmt.Errorf("%s: %w（%s）", filepath.Base(bin), err, msg)
	}
	return nil
}

// verifyPNG 檢查檔案是完整 PNG 且尺寸符合：檔頭 magic、IHDR 寬高，
// 以及檔尾必須是 IEND chunk（避免半截或混合寫入的檔案通過）。
func verifyPNG(path string, width, height int) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(b) < 33 || !bytes.HasPrefix(b, pngMagic) {
		return fmt.Errorf("輸出不是有效的 PNG：%s", path)
	}
	gotW := binary.BigEndian.Uint32(b[16:20])
	gotH := binary.BigEndian.Uint32(b[20:24])
	if int(gotW) != width || int(gotH) != height {
		return fmt.Errorf("PNG 尺寸 %dx%d，期望 %dx%d", gotW, gotH, width, height)
	}
	// IEND 是最後一個 chunk：長度 0、型別 IEND、固定 CRC。
	if !bytes.Equal(b[len(b)-8:len(b)-4], []byte("IEND")) || !bytes.Equal(b[len(b)-12:len(b)-8], []byte{0, 0, 0, 0}) {
		return fmt.Errorf("PNG 檔尾缺少 IEND chunk（檔案可能不完整）：%s", path)
	}
	return nil
}

// verifyPNGContent 抽樣檢查 PNG 底部區段像素變化，攔截「尺寸正確但下半全白／截斷」的失效截圖。
// ignoreUndecodable 為 true 時，若檔案僅為測試替身檔頭（無有效 IDAT）則放行。
func verifyPNGContent(path string, ignoreUndecodable bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		f.Close()
		if ignoreUndecodable {
			return nil
		}
		return fmt.Errorf("讀取 PNG 尺寸設定失敗：%w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		f.Close()
		return fmt.Errorf("PNG 尺寸不合法：%dx%d", cfg.Width, cfg.Height)
	}
	if int64(cfg.Width)*int64(cfg.Height) > pngMaxPixels {
		f.Close()
		return fmt.Errorf("PNG 總像素 %dx%d 超過內容檢查預算", cfg.Width, cfg.Height)
	}
	if _, err := f.Seek(0, 0); err != nil {
		f.Close()
		return err
	}
	img, err := png.Decode(f)
	f.Close()
	if err != nil {
		if ignoreUndecodable {
			return nil
		}
		return fmt.Errorf("解碼 PNG 內容失敗：%w", err)
	}

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 16 || h < 32 {
		return nil
	}
	// 檢查底部區段（約最後 180px 或底 1/4）：每張有效圖卡底部都有邊框線、頁尾線與 tos-ai.app 文字，
	// 若全區為單一純色代表被瀏覽器視窗上限截斷成空白。
	bandH := h / 4
	if bandH > 180 {
		bandH = 180
	}
	if bandH < 24 {
		bandH = 24
	}
	yStart := b.Max.Y - bandH
	if yStart < b.Min.Y {
		yStart = b.Min.Y
	}
	yStep := bandH / 40
	if yStep < 1 {
		yStep = 1
	}
	xPad := w / 20
	xStart := b.Min.X + xPad
	xEnd := b.Max.X - xPad
	if xEnd <= xStart {
		xStart, xEnd = b.Min.X, b.Max.X
	}
	xStep := (xEnd - xStart) / 80
	if xStep < 1 {
		xStep = 1
	}

	r0, g0, b0, a0 := img.At(xStart, yStart).RGBA()
	absDiff := func(u, v uint32) uint32 {
		if u > v {
			return u - v
		}
		return v - u
	}
	for y := yStart; y < b.Max.Y; y += yStep {
		for x := xStart; x < xEnd; x += xStep {
			r, g, bl, a := img.At(x, y).RGBA()
			if absDiff(r, r0) > 512 || absDiff(g, g0) > 512 || absDiff(bl, b0) > 512 || absDiff(a, a0) > 512 {
				return nil
			}
		}
	}
	return fmt.Errorf("PNG 底部內容為純色空白（疑似截圖截斷）：%dx%d", w, h)
}
