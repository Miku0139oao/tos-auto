package toolapi

import (
	"strconv"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

// 找不到技能時錯誤訊息要附上相近技能名稱（效果關鍵字不是名稱），讓呼叫端能改用
// 正確名稱重試；場景技能頁面式引用（場景技能/<id>）可直接解析。
func TestSkillNotFoundSuggestsSimilarNames(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{{
		Name: "心動臨界", Kind: "enemy", SrcID: "10973", Family: "場景技能/10973",
		WikiPage: "Template:WS10973",
		Effect:   "進場時悸動指數為 50；悸動指數 ≥50 才可發動主動技能",
	}}); err != nil {
		t.Fatal(err)
	}
	_, err := a.Skill("悸動指數", "")
	if err == nil {
		t.Fatal("悸動指數只是效果內文，不應直接命中技能")
	}
	if !strings.Contains(err.Error(), `相近技能："心動臨界"`) {
		t.Errorf("錯誤訊息應附相近技能「心動臨界」：%v", err)
	}
	if !strings.Contains(err.Error(), "效果關鍵字不是技能名") {
		t.Errorf("錯誤訊息應提示效果關鍵字不可當名稱：%v", err)
	}

	for _, ident := range []string{"場景技能/10973", "敵人技能/10973", "Template:WS10973"} {
		v, err := a.Skill(ident, "enemy")
		if err != nil || v.Skill.Name != "心動臨界" {
			t.Errorf("Skill(%q) = %+v, %v，期望心動臨界", ident, v, err)
		}
	}
	// 查無此場景技能：仍回原始輸入的錯誤訊息，不誤報「場景技能」子頁。
	if _, err := a.Skill("場景技能/99999", "enemy"); err == nil || !strings.Contains(err.Error(), "場景技能/99999") {
		t.Errorf("未知場景技能引用應保留原始輸入於錯誤訊息：%v", err)
	}
}

// 數字編號同時是敵技 src_id 與另一筆技能的資料列 id 時，src_id 優先但要附撞號提醒。
func TestSkillNumericCollisionNote(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{
		{Name: "甲技", Kind: "enemy", SrcID: "700"},
		{Name: "乙技", Kind: "enemy", SrcID: "701"},
	}); err != nil {
		t.Fatal(err)
	}
	var idB int64
	if err := a.DB.SQL().QueryRow(`SELECT id FROM skills WHERE name = '乙技'`).Scan(&idB); err != nil {
		t.Fatal(err)
	}
	// 丙技的 src_id 恰等於乙技的資料列 id：數字查詢要回丙技（src_id 優先）並提醒乙技。
	if err := a.DB.UpsertSkills([]model.Skill{
		{Name: "丙技", Kind: "enemy", SrcID: strconv.FormatInt(idB, 10)},
	}); err != nil {
		t.Fatal(err)
	}
	num := strconv.FormatInt(idB, 10)
	v, err := a.Skill(num, "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Skill.Name != "丙技" {
		t.Fatalf("Skill(%s) = %q，src_id 應優先回丙技", num, v.Skill.Name)
	}
	if !strings.Contains(v.NumericNote, "乙技") || !strings.Contains(v.NumericNote, "資料列 id") {
		t.Errorf("NumericNote 應提示撞號的乙技：%q", v.NumericNote)
	}
	// 以名稱查乙技（解開撞號的方式）不應有撞號提醒。
	v2, err := a.Skill("乙技", "")
	if err != nil {
		t.Fatal(err)
	}
	if v2.NumericNote != "" {
		t.Errorf("名稱查詢不應有 NumericNote：%q", v2.NumericNote)
	}
	// 無撞號的數字（只命中資料列 id 的 skill.id 路徑）不應有提醒。
	var idA int64
	if err := a.DB.SQL().QueryRow(`SELECT id FROM skills WHERE name = '甲技'`).Scan(&idA); err != nil {
		t.Fatal(err)
	}
	v3, err := a.Skill(strconv.FormatInt(idA, 10), "")
	if err != nil || v3.Skill.Name != "甲技" {
		t.Fatalf("Skill(%d) = %+v, %v", idA, v3, err)
	}
	if v3.NumericNote != "" {
		t.Errorf("未撞號不應有 NumericNote：%q", v3.NumericNote)
	}
}

// 關卡 briefing 的多解盾標籤改走批次查詢後，輸出（標籤名、代表卡與排序）維持不變。
func TestStageBriefingCounterTagsViaBatch(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertTags([]model.Tag{
		{Slug: "ignore-puzzle-shield", Name: "無視拼圖盾", Kind: "card", Src: "builtin"},
		{Slug: "puzzle-shield", Name: "拼圖盾", Kind: "enemy", Src: "builtin",
			Counters: []model.Counter{{Type: "card_tag", Value: "ignore-puzzle-shield"}}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertCards([]model.Card{
		{ID: 9001, Name: "排珠甲", Star: 6, Tags: []string{"ignore-puzzle-shield"}},
		{ID: 9002, Name: "排珠乙", Star: 7, Tags: []string{"ignore-puzzle-shield"}},
		{ID: 9003, Name: "排珠丙 ‧ 造型", Star: 8, Tags: []string{"ignore-puzzle-shield"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertSkills([]model.Skill{{
		Name: "拼圖鎖定", Kind: "enemy", SrcID: "50", Family: "拼圖盾",
		Effect: "只限指定形狀消除", Tags: []string{"puzzle-shield"},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertStages([]model.Stage{{
		Page: "不可逾越的境界線", Name: "不可逾越的境界線 測試級", Category: "地獄級",
		Waves: []model.Wave{{
			Idx: 1, Round: "1", EnemyName: "守衛",
			ESIDs: []string{"50"}, ESNames: []string{"拼圖鎖定"},
		}},
	}}); err != nil {
		t.Fatal(err)
	}
	views, err := a.Stage("不可逾越的境界線", 5)
	if err != nil || len(views) == 0 || views[0].Briefing == nil {
		t.Fatalf("Stage 查詢失敗：%v %+v", err, views)
	}
	var tip *StageCounterTip
	for i := range views[0].Briefing.CounterTags {
		if views[0].Briefing.CounterTags[i].TagSlug == "ignore-puzzle-shield" {
			tip = &views[0].Briefing.CounterTags[i]
			break
		}
	}
	if tip == nil {
		t.Fatalf("Briefing 缺少 ignore-puzzle-shield 解盾標籤：%+v", views[0].Briefing.CounterTags)
	}
	if tip.TagName != "無視拼圖盾" {
		t.Errorf("TagName = %q，期望 無視拼圖盾（標籤定義中文名）", tip.TagName)
	}
	// 取前 3 張（與舊 CardsByTag(slug, 3) 相同）：造型卡 9003 排最後。
	if len(tip.Cards) != 3 || tip.Cards[0].ID != 9002 || tip.Cards[1].ID != 9001 || tip.Cards[2].ID != 9003 {
		t.Errorf("代表卡 = %+v，期望 [9002 9001 9003]", tip.Cards)
	}
}
