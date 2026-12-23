package db

import (
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

func TestSmartGetCardAndVariants(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertCards([]model.Card{
		{ID: 669, Name: "聖靈巨神兵", Attr: "光", Race: "獸類", Star: 6, MaxLevel: 99},
		{ID: 6162, Name: "最終焉算之鋼砲 ‧ 圖靈(動態造型)", Attr: "木", Race: "機械族", Star: 6, MaxLevel: 99},
		{ID: 1728, Name: "最終焉算之鋼砲 ‧ 圖靈", Attr: "木", Race: "機械族", Star: 6, MaxLevel: 99},
		{ID: 11247, Name: "無垠星河 ‧ 圖靈與百慕達", Attr: "木", Race: "機械族", Star: 7, MaxLevel: 99},
		{ID: 10371, Name: "魔滅 ‧ 一願", Attr: "光", Race: "魔族", Star: 7, MaxLevel: 99},
		{ID: 11121, Name: "魔滅燼 ‧ 一願", Attr: "光", Race: "魔族", Star: 8, MaxLevel: 99},
		{ID: 11272, Name: "海馬瀨人＆歐貝利斯克的巨神兵", Attr: "水", Race: "神族", Star: 7, MaxLevel: 99},
	}); err != nil {
		t.Fatal(err)
	}
	// 極限通關出場統計：讓 11247 成為圖靈雙人卡熱門、11121 為一願代表
	if _, err := d.SQL().Exec(`INSERT INTO extreme_card_stats(sheet_id, gid, stage_id, card_id, appearances) VALUES
		('s','g',1,11247,50), ('s','g',1,11121,80)`); err != nil {
		t.Fatal(err)
	}

	got, how, err := d.GetCard("圖靈")
	if err != nil || how != "fuzzy" {
		t.Fatalf("GetCard(圖靈) = (%+v, %q, %v)", got, how, err)
	}
	if got.ID != 1728 {
		t.Errorf("精確角色尾綴「‧ 圖靈」應優先本體 1728（排除造型 6162），實際 %d (%s)", got.ID, got.Name)
	}

	gotOne, _, err := d.GetCard("一願")
	if err != nil {
		t.Fatal(err)
	}
	if gotOne.ID != 11121 {
		t.Errorf("模糊查詢一願應優先熱門高星 11121，實際 %d (%s)", gotOne.ID, gotOne.Name)
	}

	got2, _, err := d.GetCard("巨神兵")
	if err != nil {
		t.Fatal(err)
	}
	if got2.ID != 11272 {
		t.Errorf("模糊查詢巨神兵應優先較新且高星 11272，實際 %d (%s)", got2.ID, got2.Name)
	}

	variants, err := d.FindCardVariants("圖靈", got.ID, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(variants) == 0 || variants[0].ID != 11247 {
		t.Errorf("FindCardVariants(圖靈) 應回傳現代熱門變體 11247，實際 %+v", variants)
	}
	for _, v := range variants {
		if v.ID == 6162 {
			t.Errorf("FindCardVariants 不應混入動態造型 #6162")
		}
	}
}

func TestCardsByTagPrioritizesMetaAndModernNonSkins(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertCards([]model.Card{
		{ID: 674, Name: "舊時代解盾卡", Attr: "水", Race: "神族", Star: 6, Tags: []string{"ignore-puzzle-shield"}},
		{ID: 11201, Name: "現代無極限統計卡", Attr: "水", Race: "人類", Star: 6, Tags: []string{"ignore-puzzle-shield"}},
		{ID: 10872, Name: "現代熱門隊長", Attr: "水", Race: "人類", Star: 7, Tags: []string{"ignore-puzzle-shield"}},
		{ID: 6609, Name: "現代熱門隊長(動態造型)", Attr: "水", Race: "人類", Star: 8, Tags: []string{"ignore-puzzle-shield"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SQL().Exec(`INSERT INTO extreme_card_stats(sheet_id, gid, stage_id, card_id, appearances) VALUES ('s','g',1,10872,120)`); err != nil {
		t.Fatal(err)
	}
	cards, err := d.CardsByTag("ignore-puzzle-shield", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 4 {
		t.Fatalf("期望 4 張，實際 %d", len(cards))
	}
	if cards[0].ID != 10872 {
		t.Errorf("第一張應為極限出場最高的 10872，實際 %d", cards[0].ID)
	}
	if cards[1].ID != 11201 {
		t.Errorf("第二張應為較新 6★ 的 11201 而非舊卡 674，實際 %d", cards[1].ID)
	}
	if cards[3].ID != 6609 {
		t.Errorf("動態造型 6609 應排在最後，實際第 4 張為 %d", cards[3].ID)
	}
}

func TestCheckupCardsFilteredSurfacesSixStarAndTeamSkillTags(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertCards([]model.Card{
		{ID: 9001, Name: "高星占位卡", Attr: "火", Race: "神族", Star: 8, MaxLevel: 99},
		{ID: 11201, Name: "司波深雪", Attr: "水", Race: "人類", Star: 6, MaxLevel: 99, Tags: []string{"freeze"}},
		{ID: 11330, Name: "時崎狂三", Attr: "暗", Race: "魔族", Star: 6, MaxLevel: 99},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReplaceTeamSkills([]TeamSkill{
		{CardID: 11330, CardName: "時崎狂三", Seq: 0, Description: "全隊無視「強化突破」", SkillTags: "無視強化突破", VersionRank: 1},
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveCheckupProfile(&CheckupPlayer{UID: 42, Nickname: "Player"}, []CheckupCard{
		{CardID: 9001, Level: 99},
		{CardID: 11201, Level: 99},
		{CardID: 11330, Level: 1},
	}, nil, "{}"); err != nil {
		t.Fatal(err)
	}

	got, total, totalMax, err := d.CheckupCardsFiltered(42, CheckupFilterOptions{Attr: "water", Tag: "freeze", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || totalMax != 2 || len(got) != 1 || got[0].CardID != 11201 {
		t.Fatalf("水+freeze 篩選結果不符：total=%d max=%d cards=%+v", total, totalMax, got)
	}

	// 隊伍技標籤篩選（不限制星數即可找到 6★ 時崎狂三）
	gotTS, totalTS, _, err := d.CheckupCardsFiltered(42, CheckupFilterOptions{Tag: "強化突破", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if totalTS != 1 || len(gotTS) != 1 || gotTS[0].CardID != 11330 {
		t.Fatalf("強化突破篩選應透過 team_skills 找到 11330，實際 total=%d cards=%+v", totalTS, gotTS)
	}
}

func TestEquivalentCardMapAndSceneSkills(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertCards([]model.Card{
		{ID: 125, Name: "伊登", Attr: "光", Race: "神族", Star: 3, EvoTo: 126},
		{ID: 126, Name: "聖果之伊登", Attr: "光", Race: "神族", Star: 4, EvoFrom: 125, EvoTo: 127},
		{ID: 127, Name: "永生之伊登", Attr: "光", Race: "神族", Star: 5, EvoFrom: 126},
		{ID: 1728, Name: "圖靈", Attr: "木", Race: "機械族", Star: 6},
		{ID: 6162, Name: "圖靈(動態造型)", Attr: "木", Race: "機械族", Star: 6},
	}); err != nil {
		t.Fatal(err)
	}

	eq, err := d.EquivalentCardMap([]int64{127, 1728})
	if err != nil {
		t.Fatal(err)
	}
	if len(eq[127]) < 2 {
		t.Errorf("127 進化鏈應連通 126 與 125：%v", eq[127])
	}
	if len(eq[1728]) == 0 || eq[1728][0] != 6162 {
		t.Errorf("1728 應連通動態造型 6162：%v", eq[1728])
	}

	if err := d.UpsertSkills([]model.Skill{{
		Name:   `<span style="color: yellow;">'''心動臨界'''</span>`,
		Kind:   "enemy",
		SrcID:  "10969",
		Family: "場景技能/10969",
		Effect: "悸動指數 >= 50 才可發動主動技能",
	}}); err != nil {
		t.Fatal(err)
	}
	sc, err := d.SceneSkillsByIDs([]string{"ES10969"})
	if err != nil {
		t.Fatal(err)
	}
	if sc["10969"] == nil || sc["10969"].Name != "心動臨界" {
		t.Errorf("SceneSkillsByIDs 未去除 HTML/引號：%#v", sc["10969"])
	}
	if err := d.UpsertSkills([]model.Skill{
		{Name: "火精靈守護狀態", Kind: "enemy", SrcID: "10879", WikiPage: "Template:WS10876", Effect: "火精靈守護"},
		{Name: "每回合隨機霧化 1 個位置", Kind: "enemy", SrcID: "10007", WikiPage: "Template:特性#10007", Effect: "每回合隨機霧化 1 個位置"},
	}); err != nil {
		t.Fatal(err)
	}
	sc2, err := d.SceneSkillsByIDs([]string{"10876", "10007"})
	if err != nil {
		t.Fatal(err)
	}
	if sc2["10876"] == nil || sc2["10876"].Name != "火精靈守護狀態" {
		t.Errorf("SceneSkillsByIDs 未相容 Template:WS10876 編號差異：%#v", sc2["10876"])
	}
	if sc2["10007"] == nil || sc2["10007"].Effect != "每回合隨機霧化 1 個位置" {
		t.Errorf("SceneSkillsByIDs 未命中 Template:特性#10007：%#v", sc2["10007"])
	}
}

func TestSearchRanksModernNonSkinCardsFirst(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertCards([]model.Card{
		{ID: 100, Name: "古早火神", Attr: "火", Race: "神族", Star: 6},
		{ID: 6100, Name: "火神(動態造型)", Attr: "火", Race: "神族", Star: 8},
		{ID: 11200, Name: "現代火神", Attr: "火", Race: "神族", Star: 7},
	}); err != nil {
		t.Fatal(err)
	}
	// 空 query 純屬性過濾應優先列出 11200，而不是古早 #100 或造型 #6100
	hits, err := d.Search(SearchOptions{Kind: "card", Attr: "火", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 3 || hits[0].ID != 11200 || hits[2].ID != 6100 {
		t.Errorf("純過濾搜尋排序異常：%#v", hits)
	}
	// 有關鍵字 FTS 搜尋時也應排除造型搶第一
	hits2, err := d.Search(SearchOptions{Query: "火神", Kind: "card", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits2) == 0 || hits2[0].Name == "火神(動態造型)" {
		t.Errorf("FTS 搜尋不應把動態造型排第一：%#v", hits2)
	}
}

func TestCardTacticalTagsIncludesTransformAndTeamSkills(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertCards([]model.Card{
		{ID: 1001, Name: "變身前", Attr: "水", Race: "神族", Star: 6, TransformTo: 1002, Tags: []string{"attack-up"}},
		{ID: 1002, Name: "變身後", Attr: "水", Race: "神族", Star: 7, Tags: []string{"ignore-cross-shield"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReplaceTeamSkills([]TeamSkill{
		{CardID: 1001, CardName: "變身前", Seq: 0, Description: "◆ 隊伍成員無視「五屬盾」與「加護符石盾」"},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := d.CardTacticalTagsByIDs([]int64{1001})
	if err != nil {
		t.Fatal(err)
	}
	has := map[string]bool{}
	for _, s := range got[1001] {
		has[s] = true
	}
	for _, want := range []string{"attack-up", "ignore-cross-shield", "ignore-five-attr-shield"} {
		if !has[want] {
			t.Fatalf("CardTacticalTagsByIDs(1001) 缺少 %s，得到 %v", want, got[1001])
		}
	}
}

func TestSwitchPairEquivalentAndSynergy(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertCards([]model.Card{
		{ID: 11307, Name: "淨世聖恩 ‧ 伊登與尼德霍格", Attr: "光", Race: "神族", Star: 7},
		{ID: 11308, Name: "生滅沉疴 ‧ 尼德霍格與伊登", Attr: "木", Race: "龍類", Star: 7},
	}); err != nil {
		t.Fatal(err)
	}
	// col[51] 為切換目標卡號（monsters swapMonsterId；col[34] 是 skip34，不可用）
	p11307 := "11307" + strings.Repeat("|0", 50) + "|11308|0"
	if _, err := d.sql.Exec(`INSERT INTO official_assets(table_name, idx, row_id, data) VALUES ('monsters', 0, 11307, ?)`, p11307); err != nil {
		t.Fatal(err)
	}
	eq, err := d.EquivalentCardMap([]int64{11307})
	if err != nil {
		t.Fatal(err)
	}
	if len(eq[11307]) != 1 || eq[11307][0] != 11308 {
		t.Fatalf("EquivalentCardMap(11307) = %v, want [11308]", eq[11307])
	}
	c, _, err := d.GetCard("11307")
	if err != nil {
		t.Fatal(err)
	}
	syn, err := d.LoadCardSynergy(c)
	if err != nil {
		t.Fatal(err)
	}
	if syn == nil || len(syn.SwitchForms) != 1 || syn.SwitchForms[0].ID != 11308 {
		t.Fatalf("SwitchForms = %+v", syn)
	}
	if len(syn.SkinVariants) != 0 {
		t.Fatalf("切換形態不應混入 SkinVariants: %+v", syn.SkinVariants)
	}
}
