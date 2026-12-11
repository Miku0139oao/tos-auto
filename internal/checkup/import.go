// 健檢中心資料匯入：抓取玩家公開資料並寫入本機 SQLite。
package checkup

import (
	"context"
	"fmt"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// Importer 串接健檢中心 API 與資料庫。
type Importer struct {
	DB     *db.DB
	Client *Client
	// Now 可注入固定時間（測試用）；零值為 time.Now。
	Now func() time.Time
}

// ImportSummary 是一次匯入的統計。
type ImportSummary struct {
	UID            int64  `json:"uid"`
	Nickname       string `json:"nickname,omitempty"`
	Copies         int    `json:"copies"`       // API 回傳的卡片筆數（同一張卡可能有多份）
	UniqueCards    int    `json:"unique_cards"` // 實際保存的不同卡片數
	LevelMax       int    `json:"level_max"`
	CardsUpdatedAt string `json:"cards_updated_at,omitempty"`
	FetchedAt      string `json:"fetched_at,omitempty"`
}

func (im *Importer) now() time.Time {
	if im.Now != nil {
		return im.Now()
	}
	return time.Now()
}

// Import 讀取指定玩家（targetUID≤0 時用 token 所屬玩家）的背包並覆寫本機快照。
func (im *Importer) Import(ctx context.Context, targetUID int64) (*ImportSummary, error) {
	if targetUID <= 0 {
		targetUID = im.Client.UID
	}
	if targetUID <= 0 {
		return nil, fmt.Errorf("缺少玩家 UID")
	}
	prof, err := im.Client.Profile(ctx, targetUID)
	if err != nil {
		return nil, err
	}
	ud := prof.UserData
	uid, _ := ud.UID()
	if uid <= 0 {
		uid = targetUID
	}
	cards := make([]db.CheckupCard, 0, len(ud.Cards))
	copies := make([]db.CheckupCardCopy, 0, len(ud.Cards))
	for i, c := range ud.Cards {
		if c.ID <= 0 {
			continue
		}
		cards = append(cards, db.CheckupCard{
			CardID: c.ID, Level: c.Level, SkillLevel: c.SkillLevel, EnhanceLevel: c.EnhanceLevel,
		})
		idx := c.Index
		if idx <= 0 {
			idx = int64(i + 1)
		}
		copies = append(copies, db.CheckupCardCopy{
			Index: idx, CardID: c.ID, Level: c.Level, SkillLevel: c.SkillLevel,
			EnhanceLevel: c.EnhanceLevel, AcquiredAt: c.AcquiredAt,
		})
	}
	// 空背包視為異常回應：避免 API 改版或錯誤封包把既有快照清空後仍回報成功。
	if len(cards) == 0 {
		return nil, fmt.Errorf("API 回傳 0 張卡片（UID %d），已中止匯入以免覆寫既有快照；請確認 token 是否有效", uid)
	}
	fetchedAt := im.now().UTC().Format(time.RFC3339)
	player := &db.CheckupPlayer{
		UID: uid, Nickname: ud.DisplayName,
		CardsUpdatedAt: ud.CardsUpdatedAt, ProfileUpdatedAt: ud.RequestUpdatedAt,
		FetchedAt: fetchedAt,
	}
	if err := im.DB.SaveCheckupProfile(player, cards, copies, string(prof.Raw)); err != nil {
		return nil, err
	}
	saved, err := im.DB.CheckupProfile(uid)
	if err != nil {
		return nil, err
	}
	summary := &ImportSummary{
		UID: uid, Nickname: saved.Player.Nickname, Copies: saved.Copies,
		UniqueCards: len(saved.Cards), CardsUpdatedAt: saved.Player.CardsUpdatedAt,
		FetchedAt: fetchedAt,
	}
	for _, c := range saved.Cards {
		if c.LevelMax {
			summary.LevelMax++
		}
	}
	return summary, nil
}
