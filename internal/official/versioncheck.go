package official

// 版本新鮮度檢查：神魔改版時 version／versionKey（連帶 assetKey、floorKey、遊戲 API
// 金鑰）可能整組更換；舊版 loginConfigs 一旦下架，資源線（gameAsset／地板／波次）
// 會全數中斷。本檔以公開商店頁（APKPure）比對「設定版本 vs 商店最新版本」，
// 讓每日 canary 提早告警、`official status` 看得見，而不是等隔天資料線全數失敗。
//
// 只做「偵測與告警」：新版的金鑰仍需從新 APK 重取（存於 libil2cpp），
// 流程見 docs／runbook（換版清單）。

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// VersionCheckURLEnv 可覆寫商店頁 URL（APKPure 改版或自架鏡像時）。
	VersionCheckURLEnv = "TOS_OFFICIAL_VERSION_CHECK_URL"
	// DefaultVersionCheckURL 是 APKPure 的神魔（繁中版）頁面。
	DefaultVersionCheckURL = "https://apkpure.com/tower-of-saviors/com.madhead.tos.zh"

	// official_config 鍵：最近一次看到的最新版本與檢查時間。
	LatestVersionConfig    = "latest_version"
	VersionCheckedAtConfig = "version_check_at"
)

// 商店頁的版本字串（2026.701 形式）。JSON-LD 的 "version" 最穩定；
// 「Latest Version 2026.701」標題為備援；多筆命中取最大者（舊版列表不影響）。
var (
	storeVersionJSONRe   = regexp.MustCompile(`"version"\s*:\s*"(\d{4}\.\d+)"`)
	storeVersionLatestRe = regexp.MustCompile(`Latest Version\s+(\d{4}\.\d+)`)
)

// VersionCheckResult 是一次商店頁版本探測結果。
type VersionCheckResult struct {
	Latest    string
	Source    string
	CheckedAt time.Time
}

// ProbeLatestVersion 抓公開商店頁取出最新版本。
func ProbeLatestVersion(ctx context.Context, hc *http.Client) (VersionCheckResult, error) {
	pageURL := strings.TrimSpace(envOr(VersionCheckURLEnv))
	if pageURL == "" {
		pageURL = DefaultVersionCheckURL
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return VersionCheckResult{}, fmt.Errorf("建立版本頁請求: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := hc.Do(req)
	if err != nil {
		return VersionCheckResult{}, fmt.Errorf("抓取版本頁: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return VersionCheckResult{}, fmt.Errorf("版本頁 HTTP %d: %s", resp.StatusCode, pageURL)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return VersionCheckResult{}, fmt.Errorf("讀取版本頁: %w", err)
	}
	latest := parseStoreVersion(body)
	if latest == "" {
		return VersionCheckResult{}, fmt.Errorf("版本頁找不到版本字串（版面可能已變更）: %s", pageURL)
	}
	return VersionCheckResult{Latest: latest, Source: pageURL, CheckedAt: time.Now().UTC()}, nil
}

// parseStoreVersion 從商店頁 HTML 取出版本；多筆命中取最大者。
func parseStoreVersion(body []byte) string {
	latest := ""
	for _, re := range []*regexp.Regexp{storeVersionJSONRe, storeVersionLatestRe} {
		for _, m := range re.FindAllSubmatch(body, -1) {
			v := string(m[1])
			if latest == "" || CompareVersions(v, latest) > 0 {
				latest = v
			}
		}
	}
	return latest
}

// CompareVersions 比較「YYYY.NNN」形式版本：a<b 回 -1、相等回 0、a>b 回 1。
// 無法解析數字時退回字串比較（僅求排序穩定，不用於語義判斷）。
func CompareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		ai, aerr := strconv.Atoi(as[i])
		bi, berr := strconv.Atoi(bs[i])
		if aerr != nil || berr != nil {
			return strings.Compare(a, b)
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(as) < len(bs):
		return -1
	case len(as) > len(bs):
		return 1
	}
	return 0
}
