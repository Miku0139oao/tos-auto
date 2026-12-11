package db

import (
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

func TestCheckupProfileRoundTrip(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertCards([]model.Card{
		{ID: 1, Name: "卡一", Attr: "水", Race: "人類", Star: 6, MaxLevel: 99},
		{ID: 2, Name: "卡二", Attr: "暗", Race: "魔族", Star: 5, MaxLevel: 50},
	}); err != nil {
		t.Fatal(err)
	}
	player := &CheckupPlayer{UID: 347037565, Nickname: "唯愛", CardsUpdatedAt: "2026-12-10T03:00:00Z", FetchedAt: "2026-12-10T05:00:00Z"}
	cards := []CheckupCard{
		{CardID: 1, Level: 50, SkillLevel: 10, EnhanceLevel: 0},
		{CardID: 1, Level: 99, SkillLevel: 8, EnhanceLevel: 4}, // 最強副本
		{CardID: 2, Level: 60, SkillLevel: 3, EnhanceLevel: 1},
		{CardID: 999, Level: 7}, // 本機卡片庫沒有
	}
	copies := []CheckupCardCopy{
		{Index: 1, CardID: 1, Level: 50, SkillLevel: 10, AcquiredAt: 1380946493},
		{Index: 2, CardID: 2, Level: 60, SkillLevel: 3, AcquiredAt: 1380946500},
		{Index: 3, CardID: 1, Level: 99, SkillLevel: 8, EnhanceLevel: 4}, // 同卡第二份
		{Index: 4, CardID: 999, Level: 7},
	}
	if err := d.SaveCheckupProfile(player, cards, copies, `{"raw":true}`); err != nil {
		t.Fatalf("SaveCheckupProfile: %v", err)
	}
	prof, err := d.CheckupProfile(347037565)
	if err != nil {
		t.Fatalf("CheckupProfile: %v", err)
	}
	if prof.Player.Nickname != "唯愛" || len(prof.Cards) != 3 {
		t.Fatalf("玩家 = %+v，卡片 %d 張", prof.Player, len(prof.Cards))
	}
	// 背包張數應逐份計算（4 份），與去重後的種類數（3 種）不同。
	if prof.Copies != 4 {
		t.Fatalf("Copies = %d，應為 4（副本逐份保存）", prof.Copies)
	}
	byID := map[int64]CheckupCard{}
	for _, c := range prof.Cards {
		byID[c.CardID] = c
	}
	if c := byID[1]; c.Level != 99 || c.SkillLevel != 8 || c.EnhanceLevel != 4 || !c.LevelMax {
		t.Fatalf("卡片 1 = %+v", c)
	}
	if c := byID[1]; c.Name != "卡一" || c.Star != 6 {
		t.Fatalf("卡片 1 未補上本機資料: %+v", c)
	}
	if c := byID[2]; c.Level != 60 || !c.LevelMax {
		t.Fatalf("卡片 2 = %+v（滿等判定應為 60>=50）", c)
	}
	if c := byID[999]; c.LevelMax || c.Name != "" {
		t.Fatalf("未知卡片 = %+v", c)
	}

	// 卡片資料庫更新 max_level 後，讀取時應以最新值重算，而非沿用匯入當下的判定。
	if err := d.UpsertCards([]model.Card{{ID: 2, Name: "卡二", Attr: "暗", Race: "魔族", Star: 5, MaxLevel: 99}}); err != nil {
		t.Fatal(err)
	}
	prof, err = d.CheckupProfile(347037565)
	if err != nil {
		t.Fatalf("CheckupProfile（更新後）: %v", err)
	}
	for _, c := range prof.Cards {
		if c.CardID == 2 && c.LevelMax {
			t.Fatalf("max_level 已改為 99，等級 60 不應為滿等：%+v", c)
		}
	}

	// 重新匯入較少卡片：舊資料應被覆蓋（不是累加）；副本表也要一起覆寫。
	player.Nickname = "改名"
	if err := d.SaveCheckupProfile(player, []CheckupCard{{CardID: 2, Level: 10}},
		[]CheckupCardCopy{{CardID: 2, Level: 10}}, "{}"); err != nil {
		t.Fatal(err)
	}
	prof, err = d.CheckupProfile(347037565)
	if err != nil {
		t.Fatal(err)
	}
	if prof.Player.Nickname != "改名" || len(prof.Cards) != 1 || prof.Cards[0].CardID != 2 {
		t.Fatalf("重新匯入後 = %+v / %+v", prof.Player, prof.Cards)
	}
	// 沒有 index 的副本以序號補上，仍應計入張數。
	if prof.Copies != 1 {
		t.Fatalf("重新匯入後 Copies = %d，應為 1", prof.Copies)
	}
	if prof.Cards[0].LevelMax {
		t.Fatal("等級 10 < 50，不應為滿等")
	}

	players, err := d.CheckupPlayers()
	if err != nil || len(players) != 1 || players[0].UID != 347037565 {
		t.Fatalf("CheckupPlayers = %+v, %v", players, err)
	}
}

func TestCheckupProfileMissing(t *testing.T) {
	d := testDB(t)
	if _, err := d.CheckupProfile(42); err == nil {
		t.Fatal("不存在的玩家應回錯誤")
	}
	if players, err := d.CheckupPlayers(); err != nil || len(players) != 0 {
		t.Fatalf("CheckupPlayers = %+v, %v", players, err)
	}
}

func TestDedupeCheckupCards(t *testing.T) {
	in := []CheckupCard{
		{CardID: 3, Level: 10},
		{CardID: 1, Level: 5},
		{CardID: 3, Level: 20},
		{CardID: 1, Level: 5, SkillLevel: 9},
		{CardID: 0, Level: 99}, // 無效編號忽略
	}
	out := DedupeCheckupCards(in)
	if len(out) != 2 {
		t.Fatalf("去重後 %d 張：%+v", len(out), out)
	}
	if out[0].CardID != 3 || out[0].Level != 20 {
		t.Fatalf("out[0] = %+v", out[0])
	}
	if out[1].CardID != 1 || out[1].SkillLevel != 9 {
		t.Fatalf("out[1] = %+v", out[1])
	}
}
