package checkup

import (
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func TestRequiredCardIDs(t *testing.T) {
	team := db.ExtremeTeam{
		LeaderCardID: 1,
		MemberIDs:    []int64{2, 2, 3, 0, 90000},
		HelperCardID: 6,
	}
	got := RequiredCardIDs(team)
	want := []int64{1, 2, 3}
	if len(got) != len(want) {
		t.Fatalf("RequiredCardIDs = %v，預期 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("RequiredCardIDs = %v，預期 %v", got, want)
		}
	}
}

func TestOwnedByCardIDKeepsStrongest(t *testing.T) {
	cards := []db.CheckupCard{
		{CardID: 1, Level: 50, SkillLevel: 10, EnhanceLevel: 0},
		{CardID: 1, Level: 99, SkillLevel: 8, EnhanceLevel: 4},
		{CardID: 1, Level: 99, SkillLevel: 10, EnhanceLevel: 0},
		{CardID: 2, Level: 1},
	}
	owned := OwnedByCardID(cards)
	if len(owned) != 2 {
		t.Fatalf("持有卡片數 = %d，預期 2", len(owned))
	}
	if c := owned[1]; c.Level != 99 || c.SkillLevel != 10 || c.EnhanceLevel != 0 {
		t.Fatalf("應保留最強副本，得到 %+v", c)
	}
}

func TestRankStage(t *testing.T) {
	teams := []db.ExtremeTeam{
		{LeaderCardID: 1, MemberIDs: []int64{2, 3, 4, 5}, HelperCardID: 6, Floor: 100, CardCount: 6},
		{LeaderCardID: 1, MemberIDs: []int64{2, 3, 4, 7}, HelperCardID: 6, Floor: 101},
		{LeaderCardID: 10, MemberIDs: []int64{11, 12, 13, 14}, HelperCardID: 15, Floor: 200},
		{LeaderCardID: 99999, MemberIDs: []int64{1, 2, 3, 4}}, // 佔位隊長應忽略
	}
	owned := map[int64]db.CheckupCard{
		1:  {CardID: 1, Level: 99, LevelMax: true},
		2:  {CardID: 2, Level: 99, LevelMax: true},
		3:  {CardID: 3, Level: 99, LevelMax: true},
		4:  {CardID: 4, Level: 99, LevelMax: true},
		5:  {CardID: 5, Level: 99, LevelMax: true},
		10: {CardID: 10, Level: 1},
		11: {CardID: 11, Level: 1},
	}
	buildable, lacking := RankStage(teams, owned, 2)
	if len(buildable) != 1 || buildable[0].LeaderCardID != 1 {
		t.Fatalf("buildable = %+v", buildable)
	}
	g := buildable[0]
	if g.TotalTeams != 2 || g.FullTeams != 1 || !g.Best.Full || g.Best.Floor != 100 {
		t.Fatalf("隊長 1 覆蓋率 = %+v（best=%+v）", g, g.Best)
	}
	if g.Best.CardCount != 6 || !g.Best.RecordComplete {
		t.Fatalf("投稿張數／完整度 = %d／%v，預期 6／true", g.Best.CardCount, g.Best.RecordComplete)
	}
	if len(lacking) != 1 || lacking[0].LeaderCardID != 10 {
		t.Fatalf("lacking = %+v", lacking)
	}
	if lacking[0].Best.OwnedCount != 2 {
		t.Fatalf("隊長 10 最佳持有 = %d，預期 2", lacking[0].Best.OwnedCount)
	}
	// 隊長 99999 是佔位符，不應出現在任何一組。
	for _, grp := range append(buildable, lacking...) {
		if grp.LeaderCardID == 99999 {
			t.Fatal("佔位隊長不應納入排行")
		}
	}
}

func TestTeamCoverageLevelMax(t *testing.T) {
	team := db.ExtremeTeam{LeaderCardID: 1, MemberIDs: []int64{2, 3, 4, 5}}
	owned := map[int64]db.CheckupCard{
		1: {CardID: 1, Level: 99, LevelMax: true},
		2: {CardID: 2, Level: 99, LevelMax: true},
		3: {CardID: 3, Level: 50},
	}
	cov := teamCoverage(team, owned)
	if cov.RequiredCount != 5 || cov.OwnedCount != 3 || cov.LevelMaxCount != 2 || cov.Full {
		t.Fatalf("coverage = %+v", cov)
	}
	if !cov.RecordComplete {
		t.Fatalf("4 名隊員應視為完整名單：%+v", cov)
	}
	if len(cov.Required) != 5 || !cov.Required[0].Owned || cov.Required[3].Owned {
		t.Fatalf("required = %+v", cov.Required)
	}
}

func TestTeamCoveragePartialRecord(t *testing.T) {
	team := db.ExtremeTeam{LeaderCardID: 1, MemberIDs: []int64{2, 3}, HelperCardID: 9, CardCount: 4}
	owned := map[int64]db.CheckupCard{
		1: {CardID: 1}, 2: {CardID: 2}, 3: {CardID: 3},
	}
	cov := teamCoverage(team, owned)
	if !cov.Full || cov.RecordComplete || cov.CardCount != 4 {
		t.Fatalf("部分名單 coverage = %+v", cov)
	}
}
