// 把挖掘結果寫回 DB：讀 forum_replies 語料 → Mine → 全量替換 timecard_nicknames。
package chronon

import (
	"context"
	"fmt"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// LearnSummary 是一次簡稱學習的摘要（供 refresh 階段回報與日誌）。
type LearnSummary struct {
	Replies int `json:"replies"` // 參與挖掘的回文則數（內文含「牌」）
	Learned int `json:"learned"` // 寫入 timecard_nicknames 的簡稱數
}

// Learn 讀取 forum_replies 中含「牌」的回文，以 officialNames（官方圖鑑 1..68
// 的牌名，依編號順序）驗證雜訊，幂等重建 timecard_nicknames 表。
// now 為零值時由 DB 層填入當前 UTC 時間。
func Learn(database *db.DB, officialNames []string, now time.Time) (LearnSummary, error) {
	return LearnContext(context.Background(), database, officialNames, now)
}

// LearnContext 與 Learn 相同，但可在讀語料、挖掘與寫回的每個階段隨 ctx 中止
// （供 `tos-tool refresh nicknames` 的逾時上限實際生效）。
func LearnContext(ctx context.Context, database *db.DB, officialNames []string, now time.Time) (LearnSummary, error) {
	var sum LearnSummary
	if database == nil {
		return sum, fmt.Errorf("chronon: 資料庫為 nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return sum, err
	}
	docs, err := database.ForumReplyBodiesContext(ctx, "牌")
	if err != nil {
		return sum, err
	}
	sum.Replies = len(docs)
	if err := ctx.Err(); err != nil {
		return sum, err
	}
	learned := Mine(docs, officialNames)
	if err := ctx.Err(); err != nil {
		return sum, err
	}
	rows := make([]db.TimeCardNickname, 0, len(learned))
	for _, l := range learned {
		rows = append(rows, db.TimeCardNickname{
			Nickname: l.Nickname,
			CardID:   l.CardID,
			Score:    l.Score,
			Support:  l.Support,
			Samples:  l.Samples,
		})
	}
	stamp := ""
	if !now.IsZero() {
		stamp = now.UTC().Format(time.RFC3339)
	}
	n, err := database.ReplaceTimeCardNicknamesContext(ctx, rows, stamp)
	if err != nil {
		return sum, err
	}
	sum.Learned = n
	return sum, nil
}
