// 背景快掃：從論壇收錄的「通關隊長彙整」串挑出需要重抓 Google 試算表的討論串。
package extreme

import (
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// 預設的高頻刷新參數。
const (
	HotActiveWindow      = 7 * 24 * time.Hour
	HotRefreshAfter      = 24 * time.Hour
	HotRetryErrorAfter   = 15 * time.Minute
	HotRetryUnresolved   = time.Hour
	HotDefaultMaxThreads = 20
)

// HotSelection 控制挑選需要刷新的彙整串；零值套用預設。
type HotSelection struct {
	Now time.Time
	// ActiveWindow：論壇最後更新（forum_threads.fetched_at）在此窗內的串才算活躍。
	ActiveWindow time.Duration
	// RefreshAfter：距離上次 extreme 匯入超過此時間的活躍串會定期重刷一次
	// （補抓沒有新回文、但試算表被編輯的投稿）。
	RefreshAfter time.Duration
	// RetryErrorAfter：上次匯入留下錯誤時的重試冷卻。
	RetryErrorAfter time.Duration
	// RetryUnresolvedAfter：狀態 no_stage 等尚未對位串的重試間隔。
	RetryUnresolvedAfter time.Duration
	// Limit：本輪最多回傳幾串。
	Limit int
}

func (o HotSelection) withDefaults() HotSelection {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.ActiveWindow <= 0 {
		o.ActiveWindow = HotActiveWindow
	}
	if o.RefreshAfter <= 0 {
		o.RefreshAfter = HotRefreshAfter
	}
	if o.RetryErrorAfter <= 0 {
		o.RetryErrorAfter = HotRetryErrorAfter
	}
	if o.RetryUnresolvedAfter <= 0 {
		o.RetryUnresolvedAfter = HotRetryUnresolved
	}
	if o.Limit <= 0 {
		o.Limit = HotDefaultMaxThreads
	}
	return o
}

// SelectHotThreads 從 ExtremeForumLinks（已依論壇最後更新新到舊排序）挑出
// 需要刷新試算表的討論串編號。判斷順序：
//
//  1. 論壇最後更新早於 ActiveWindow 的串不處理（已不活躍）。
//  2. extreme_threads 沒有這串 → 一定要匯入（新開的彙整串）。
//  3. 上次匯入有 error（含討論串頁讀取失敗的 parse_error、以及保留原 status=no_sheet
//     的讀取失敗）→ 距上次嘗試超過 RetryErrorAfter 才重試；錯誤冷卻必須優先於
//     status 判斷，否則 no_sheet 分支的 fetched_at 比較會永遠擋掉重試。
//  4. status=no_sheet → 第一樓沒有試算表連結；只有論壇頁在該次嘗試之後
//     又有更新（回文數變動，論壇 fetched_at 晚於 extreme fetched_at）才重抓
//     討論串頁，確認是不是事後補上了連結。
//  5. status≠ok（如 no_stage）→ 距上次嘗試超過 RetryUnresolvedAfter 才重試
//     （關卡資料更新後可能就對位得到）。
//  6. 論壇最後更新晚於上次 extreme 匯入（fetched_at）→ 有新回文，重抓。
//  7. 距上次 extreme 匯入超過 RefreshAfter → 定期重刷。
//
// 已知試算表的串若與本輪已選中的其他串共用同一本表（例如月挑戰總表），
// 只保留最新回文的那一串——匯入時整本表會一起重建，並同步對齊其他串。
func SelectHotThreads(links []db.ExtremeForumLink, sel HotSelection) []int64 {
	sel = sel.withDefaults()
	cutoff := sel.Now.Add(-sel.ActiveWindow)
	seenSheet := map[string]bool{}
	out := make([]int64, 0, sel.Limit)
	for _, l := range links {
		if len(out) >= sel.Limit {
			break
		}
		fAt, ok := db.ParseExtremeTime(l.ForumFetchedAt)
		if !ok || fAt.Before(cutoff) {
			continue
		}
		e := l.Extreme
		if e != nil {
			eAt, eOK := db.ParseExtremeTime(e.FetchedAt)
			need := false
			switch {
			case e.Error != "":
				need = !eOK || sel.Now.Sub(eAt) >= sel.RetryErrorAfter
			case e.Status == "no_sheet":
				need = !eOK || eAt.Before(fAt)
			case e.Status == "parse_error":
				need = !eOK || sel.Now.Sub(eAt) >= sel.RetryErrorAfter
			case e.Status != "ok":
				need = !eOK || sel.Now.Sub(eAt) >= sel.RetryUnresolvedAfter
			case !eOK || eAt.Before(fAt):
				need = true
			default:
				need = sel.Now.Sub(eAt) >= sel.RefreshAfter
			}
			if !need {
				continue
			}
			if e.SheetID != "" {
				if seenSheet[e.SheetID] {
					continue
				}
				seenSheet[e.SheetID] = true
			}
		}
		out = append(out, l.ThreadID)
	}
	return out
}
