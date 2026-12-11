// 每日 canary：對巴哈手機版列表發一次輕量、唯讀的請求，確認版面可解析。
// 不開啟資料庫、不寫任何資料；供 cron 子程序每日 06:30 呼叫，失敗時發告警。
package refresh

import (
	"context"
	"fmt"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/forum"
)

// CanaryResult 是 canary 的成功結果。
type CanaryResult struct {
	Refs int   `json:"refs"`
	Ms   int64 `json:"ms"`
}

// Canary 以預設論壇 client 執行檢查。
func Canary(ctx context.Context) (CanaryResult, error) {
	return canaryWith(ctx, forum.NewClient())
}

// canaryWith 以指定 client 執行檢查（測試注入用）。
// 非 200 或解析 0 筆即視為失敗。
func canaryWith(ctx context.Context, client *forum.Client) (CanaryResult, error) {
	start := time.Now()
	params := "bsn=" + forum.BoardBSN + "&subbsn=0&ltype=&page=0"
	refs, _, err := client.ListPage(ctx, params)
	res := CanaryResult{Ms: time.Since(start).Milliseconds()}
	if err != nil {
		return res, fmt.Errorf("canary: 巴哈列表請求失敗: %w", err)
	}
	res.Refs = len(refs)
	if len(refs) == 0 {
		return res, fmt.Errorf("canary: 巴哈列表解析 0 筆（版面可能已變更）")
	}
	return res, nil
}
