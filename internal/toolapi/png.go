package toolapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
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
)

// RasterizePNG 將 SVG 轉成指定尺寸的 PNG。
// 優先使用 rsvg-convert／Inkscape；沒有時改用 Chrome／Chromium／Edge／Firefox
// 的無頭模式截圖（各自使用暫存設定檔，不影響使用者正在開的瀏覽器）。
//
// 所有 backend 都先輸出到同目錄的唯一暫存檔，驗證通過後才 rename 到目標路徑：
// 瀏覽器靜默失敗（exit 0 但沒寫檔）不會被誤判成成功，既有 PNG 也不會在
// 失敗時被刪除或覆寫；並發渲染只會發生「最後一個完整檔勝出」。
func RasterizePNG(svgPath, pngPath string, width, height int) error {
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

	total, cancelTotal := context.WithTimeout(context.Background(), overallTimeout)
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
