package checkup

import (
	"reflect"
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

func TestRankStageZeroOptionsBackwardCompatible(t *testing.T) {
	teams := []db.ExtremeTeam{
		{LeaderCardID: 1, MemberIDs: []int64{2, 3, 4, 5}, Floor: 100},
		{LeaderCardID: 1, MemberIDs: []int64{2, 3, 4, 7}, Floor: 101},
		{LeaderCardID: 10, MemberIDs: []int64{11, 12}, Floor: 200},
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
	gotBuildable, gotLacking := RankStageWithOptions(teams, owned, 2, RankOptions{})
	if !reflect.DeepEqual(buildable, gotBuildable) || !reflect.DeepEqual(lacking, gotLacking) {
		t.Fatalf("RankStage 與零值 RankOptions 結果不一致：\n%+v\nvs\n%+v", buildable, gotBuildable)
	}
	// 零值選項不得啟動等效卡或替代候選欄位。
	for _, g := range append(gotBuildable, gotLacking...) {
		if g.Best.HasEquivMatch {
			t.Errorf("零值 RankOptions 不應有等效匹配：%+v", g.Best)
		}
		for _, ref := range g.Best.Required {
			if ref.MatchedID != 0 || ref.MatchKind != "" || len(ref.Substitutes) != 0 {
				t.Errorf("零值 RankOptions 不應填等效／替代欄位：%+v", ref)
			}
		}
	}
}

func TestRankStageEquivalentCards(t *testing.T) {
	teams := []db.ExtremeTeam{
		{LeaderCardID: 1, MemberIDs: []int64{2, 3, 4, 5}, Floor: 100},
	}
	owned := map[int64]db.CheckupCard{
		101: {CardID: 101, Level: 99, SkillLevel: 10, LevelMax: true},
		2:   {CardID: 2, Level: 99, LevelMax: true},
		3:   {CardID: 3, Level: 99, LevelMax: true},
		4:   {CardID: 4, Level: 99, LevelMax: true},
		5:   {CardID: 5, Level: 99, LevelMax: true},
	}
	opts := RankOptions{
		// 偏好順序：102 優先；未持有時退回 101。
		EquivIDs:  map[int64][]int64{1: {102, 101}},
		CardNames: map[int64]string{1: "原隊長", 101: "進化版隊長"},
	}
	buildable, lacking := RankStageWithOptions(teams, owned, 0, opts)
	if len(buildable) != 1 || len(lacking) != 0 {
		t.Fatalf("等效卡應讓隊伍可完整組出：buildable=%+v lacking=%+v", buildable, lacking)
	}
	g := buildable[0]
	if g.LeaderCardID != 1 || g.LeaderName != "原隊長" {
		t.Errorf("分組仍應以投稿隊長編號為鍵：%+v", g)
	}
	if g.FullTeams != 1 || !g.Best.Full || !g.Best.HasEquivMatch || g.Best.OwnedCount != 5 {
		t.Fatalf("覆蓋率 = %+v", g.Best)
	}
	ref := g.Best.Required[0]
	if !ref.Owned || ref.CardID != 1 || ref.MatchedID != 101 || ref.MatchKind != "equiv" {
		t.Errorf("隊長需求卡 = %+v，期望 CardID=1 MatchedID=101 equiv", ref)
	}
	if ref.Level != 99 || ref.SkillLevel != 10 || !ref.LevelMax {
		t.Errorf("等效卡等級資訊未帶入：%+v", ref)
	}
	if g.Best.LevelMaxCount != 5 {
		t.Errorf("等效卡滿等應計入 LevelMaxCount：%d", g.Best.LevelMaxCount)
	}
}

func TestRankStageEquivalentPreferenceOrder(t *testing.T) {
	teams := []db.ExtremeTeam{{LeaderCardID: 1, MemberIDs: []int64{2}}}
	owned := map[int64]db.CheckupCard{
		101: {CardID: 101, Level: 1},
		102: {CardID: 102, Level: 99, LevelMax: true},
		2:   {CardID: 2, Level: 99},
	}
	opts := RankOptions{EquivIDs: map[int64][]int64{1: {102, 101}}}
	buildable, lacking := RankStageWithOptions(teams, owned, 0, opts)
	if len(buildable) != 1 || len(lacking) != 0 {
		t.Fatalf("buildable=%+v lacking=%+v", buildable, lacking)
	}
	ref := buildable[0].Best.Required[0]
	if ref.MatchedID != 102 {
		t.Errorf("MatchedID = %d，期望依偏好順序取 102", ref.MatchedID)
	}
	if !buildable[0].Best.Full {
		t.Errorf("等效卡應視為持有：%+v", buildable[0].Best)
	}
}

func TestRankStageSubstitutes(t *testing.T) {
	teams := []db.ExtremeTeam{{LeaderCardID: 1, MemberIDs: []int64{2, 3, 5}, Floor: 10}}
	owned := map[int64]db.CheckupCard{
		1:  {CardID: 1, Level: 99, LevelMax: true},
		2:  {CardID: 2, Level: 99, LevelMax: true},
		3:  {CardID: 3, Level: 99, LevelMax: true},
		50: {CardID: 50, Level: 99, SkillLevel: 1},
		51: {CardID: 51, Level: 99, SkillLevel: 2},
		52: {CardID: 52, Level: 99, SkillLevel: 3, LevelMax: true},
		53: {CardID: 53, Level: 99, SkillLevel: 4, LevelMax: true},
	}
	opts := RankOptions{
		MissingCardTags: map[int64][]string{5: {"水", "神族"}},
		BoxCardTags: map[int64][]string{
			// 隊員 2 本身也符合標籤，但已在需求名單中，不應重複建議。
			2:  {"水", "神族"},
			50: {"水"},
			51: {"水", "神族"},
			52: {"水", "神族"},
			53: {"神族", "水"},
		},
		CardNames:      map[int64]string{53: "五星替補", 52: "四星替補"},
		CardStars:      map[int64]int{52: 5, 53: 7},
		MaxSubstitutes: 3,
	}
	buildable, lacking := RankStageWithOptions(teams, owned, 0, opts)
	if len(buildable) != 0 || len(lacking) != 1 {
		t.Fatalf("buildable=%+v lacking=%+v", buildable, lacking)
	}
	best := lacking[0].Best
	var missing *CardRef
	for i := range best.Required {
		if best.Required[i].CardID == 5 {
			missing = &best.Required[i]
		}
	}
	if missing == nil || missing.Owned {
		t.Fatalf("缺少卡片 5 的需求狀態：%+v", best.Required)
	}
	gotIDs := make([]int64, len(missing.Substitutes))
	for i, sub := range missing.Substitutes {
		gotIDs[i] = sub.CardID
	}
	wantIDs := []int64{53, 52, 51} // 重疊 2 → 滿等 → 星數；再依重疊數下探
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("替代候選排序 = %v，期望 %v", gotIDs, wantIDs)
	}
	if missing.Substitutes[0].Name != "五星替補" || missing.Substitutes[1].Name != "四星替補" {
		t.Errorf("替代候選名稱 = %q / %q", missing.Substitutes[0].Name, missing.Substitutes[1].Name)
	}
	if missing.Substitutes[0].Score != 2 || !missing.Substitutes[0].LevelMax {
		t.Errorf("替代候選分數／滿等 = %+v", missing.Substitutes[0])
	}
	if !reflect.DeepEqual(missing.Substitutes[0].MatchedTags, []string{"水", "神族"}) {
		t.Errorf("重疊標籤 = %v，應保留需求卡標籤順序", missing.Substitutes[0].MatchedTags)
	}
	if missing.Substitutes[2].CardID != 51 || missing.Substitutes[2].Score != 2 {
		t.Errorf("第三名 = %+v（重疊 2、未滿等應排最後）", missing.Substitutes[2])
	}
	// 已持有且滿足的需求卡不得附替代候選。
	for _, ref := range best.Required {
		if ref.CardID != 5 && len(ref.Substitutes) != 0 {
			t.Errorf("持有卡 %d 不應有替代候選：%+v", ref.CardID, ref.Substitutes)
		}
	}
}

func TestRankStageSubstitutesMaxAndFallback(t *testing.T) {
	teams := []db.ExtremeTeam{{LeaderCardID: 1, MemberIDs: []int64{9}}}
	owned := map[int64]db.CheckupCard{
		1: {CardID: 1, Level: 99},
		2: {CardID: 2}, 3: {CardID: 3}, 4: {CardID: 4}, 5: {CardID: 5},
	}
	opts := RankOptions{
		MissingCardTags: map[int64][]string{9: {"光"}},
		BoxCardTags: map[int64][]string{
			2: {"光"}, 3: {"光"}, 4: {"光"}, 5: {"光"},
		},
		MaxSubstitutes: 2,
	}
	_, lacking := RankStageWithOptions(teams, owned, 0, opts)
	subs := lacking[0].Best.Required[1].Substitutes
	if len(subs) != 2 || subs[0].CardID != 5 || subs[1].CardID != 4 {
		t.Errorf("MaxSubstitutes 上限與編號 DESC 排序 = %+v", subs)
	}

	// 沒有任何標籤資料時，不產生替代候選。
	_, lacking2 := RankStageWithOptions(teams, owned, 0, RankOptions{})
	if len(lacking2[0].Best.Required[1].Substitutes) != 0 {
		t.Errorf("無標籤資料不應產生替代候選：%+v", lacking2[0].Best.Required[1].Substitutes)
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

func TestRankStageSubstitutesPrefersSameSeries(t *testing.T) {
	teams := []db.ExtremeTeam{{LeaderCardID: 1, MemberIDs: []int64{5}, Floor: 20}}
	owned := map[int64]db.CheckupCard{
		1:  {CardID: 1, Level: 99, LevelMax: true},
		10: {CardID: 10, Level: 99, LevelMax: true},
		11: {CardID: 11, Level: 99},
	}
	opts := RankOptions{
		MissingCardTags: map[int64][]string{5: {"水", "神族"}},
		BoxCardTags: map[int64][]string{
			10: {"水", "神族"},
			11: {"水"},
		},
		CardMeta: map[int64]CardMeta{
			5:  {ID: 5, Series: "純系列A"},
			1:  {ID: 1, Series: "純系列A"},
			10: {ID: 10, Series: "別系列B"},
			11: {ID: 11, Series: "純系列A"},
		},
		MaxSubstitutes: 3,
	}
	_, lacking := RankStageWithOptions(teams, owned, 0, opts)
	if len(lacking) != 1 {
		t.Fatalf("lacking = %+v", lacking)
	}
	subs := lacking[0].Best.Required[1].Substitutes
	if len(subs) != 2 {
		t.Fatalf("substitutes = %+v", subs)
	}
	// 同系列候選（即使重疊 1 個標籤）要排在別系列（重疊 2 個）前面：純系列優先，非必不得已不外借。
	if subs[0].CardID != 11 || !subs[0].SameSeries || subs[0].Series != "純系列A" {
		t.Fatalf("同系列候選應排第一：%+v", subs)
	}
	if subs[1].CardID != 10 || subs[1].SameSeries || subs[1].Series != "別系列B" {
		t.Fatalf("別系列候選應排第二且 same_series=false：%+v", subs[1])
	}
	// 缺卡沒有系列資料時（CardMeta 無此卡）：全部 same_series=false，維持原排序（重疊數優先）。
	opts.CardMeta = map[int64]CardMeta{10: {ID: 10, Series: "別系列B"}, 11: {ID: 11, Series: "純系列A"}}
	_, lacking2 := RankStageWithOptions(teams, owned, 0, opts)
	subs2 := lacking2[0].Best.Required[1].Substitutes
	if len(subs2) != 2 || subs2[0].CardID != 10 || subs2[0].SameSeries || subs2[1].SameSeries {
		t.Fatalf("缺卡無系列時不應標 same_series：%+v", subs2)
	}
}
