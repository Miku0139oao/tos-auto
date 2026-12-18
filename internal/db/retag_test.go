package db

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/parser"
)

func TestRetagAllUpdatesSkillCardTeamTagsAndFTS(t *testing.T) {
	d := testDB(t)
	// 先寫入舊／缺漏標籤的技能、敵技、卡片與隊伍技
	if err := d.UpsertSkills([]model.Skill{
		{
			Name:   "幻界破印",
			Kind:   "active",
			Effect: "1 回合內，所有成員無視「強化突破」及「十字限盾」；增加 10 連擊 (Ex. Combo)",
		},
		{
			Name:   "誤標召喚師測試",
			Kind:   "enemy",
			SrcID:  "901",
			Family: "未知",
			Effect: "敵人優先攻擊召喚師，並施加起結有序",
			Tags:   []string{"summon-minion"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertCards([]model.Card{
		{
			ID: 5000, Name: "現代校準測試卡", Attr: "水", Race: "人類", Star: 7,
			ActiveSkill: "幻界破印",
			Tags:        []string{"stale-old-tag"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReplaceTeamSkills([]TeamSkill{
		{CardID: 5000, CardName: "現代校準測試卡", Seq: 0, Description: "全隊無視「強化突破」", SkillTags: "意志"},
	}); err != nil {
		t.Fatal(err)
	}
	// 模擬舊版自動建立的同名 wiki 標籤（「隱身」與策展 stealth 同名）應於重打標時清除
	if err := d.EnsureTags([]model.Tag{{Slug: "隱身", Name: "隱身", Kind: "enemy", Family: "隱身", Src: "wiki"}}); err != nil {
		t.Fatal(err)
	}

	// DryRun 不應改變既有舊標籤
	drySum, err := d.RetagAll(RetagOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if drySum.CardsScanned != 1 || drySum.SkillsScanned != 2 || drySum.TeamSkillsEnriched != 1 {
		t.Fatalf("DryRun 摘要異常：%+v", drySum)
	}
	beforeCard, _, _ := d.GetCard("5000")
	if len(beforeCard.Tags) != 1 || beforeCard.Tags[0] != "stale-old-tag" {
		t.Fatalf("DryRun 不應修改資料庫：%v", beforeCard.Tags)
	}

	// 實際重打標
	sum, err := d.RetagAll(RetagOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if sum.DryRun || sum.FTSRefreshed < 3 {
		t.Fatalf("RetagAll 摘要異常：%+v", sum)
	}

	afterCard, _, err := d.GetCard("5000")
	if err != nil {
		t.Fatal(err)
	}
	hasTag := func(tags []string, want string) bool {
		for _, tg := range tags {
			if tg == want {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"ignore-enhanced-break", "ignore-enhanced-shield", "ignore-cross-shield", "add-ex-combo"} {
		if !hasTag(afterCard.Tags, want) {
			t.Errorf("重打標後卡片應含 %s，實際 %v", want, afterCard.Tags)
		}
	}
	if hasTag(afterCard.Tags, "stale-old-tag") {
		t.Errorf("舊標籤 stale-old-tag 應被清除：%v", afterCard.Tags)
	}

	enemySk, err := d.GetSkill("誤標召喚師測試", "enemy")
	if err != nil {
		t.Fatal(err)
	}
	if hasTag(enemySk.Tags, "summon-minion") {
		t.Errorf("召喚師誤標應被清除：%v", enemySk.Tags)
	}
	if !hasTag(enemySk.Tags, "start-end-shield") {
		t.Errorf("應重算並標上 start-end-shield：%v", enemySk.Tags)
	}

	// team_skills 應補入無視強化突破，且可透過 Search("強化突破", card) 查到
	tsRows, err := d.TeamSkillsForCard(5000)
	if err != nil || len(tsRows) != 1 || !strings.Contains(tsRows[0].SkillTags, "無視強化突破") {
		t.Errorf("team_skills.skill_tags 應補齊無視強化突破：%+v", tsRows)
	}
	hits, err := d.Search(SearchOptions{Query: "強化突破", Kind: "card", Limit: 5})
	if err != nil || len(hits) == 0 || hits[0].ID != 5000 {
		t.Errorf("FTS 應能用「強化突破」搜到卡片 #5000：err=%v hits=%+v", err, hits)
	}
	// 舊版同名 wiki 標籤「隱身」應已清除，enemy 類只留策展 stealth
	allTags, err := d.FindTags("隱身", 10)
	if err != nil {
		t.Fatal(err)
	}
	var enemyTags []model.Tag
	for _, tg := range allTags {
		if tg.Kind == "enemy" {
			enemyTags = append(enemyTags, tg)
		}
	}
	if len(enemyTags) != 1 || enemyTags[0].Slug != "stealth" {
		t.Errorf("同名舊 wiki 標籤應被清除，enemy 只留 stealth：%#v", enemyTags)
	}
}

func TestRetagPreservesManualTagsAndPropagatesToCards(t *testing.T) {
	d := testDB(t)
	tmpFile := filepath.Join(t.TempDir(), "manual.json")
	t.Cleanup(func() {
		_ = parser.LoadManualTagsFile(filepath.Join(t.TempDir(), "empty.json"))
	})

	if err := d.UpsertSkills([]model.Skill{
		{Name: "特殊舊主動", Kind: "active", Effect: "完全不對任何正則的自訂特殊效果"},
		{Name: "長尾場地技", Kind: "enemy", SrcID: "10099", Effect: "場上出現無標記機制"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertCards([]model.Card{
		{ID: 6001, Name: "手標測試卡", Attr: "木", Race: "獸類", Star: 6, ActiveSkill: "特殊舊主動"},
	}); err != nil {
		t.Fatal(err)
	}

	if err := parser.SaveManualEntriesFile(tmpFile, []parser.ManualSkillEntry{
		{Kind: "active", Name: "特殊舊主動", AddTags: []string{"cd-reduce"}},
		{Kind: "enemy", SrcID: "10099", Name: "長尾場地技", AddTags: []string{"fog-remove"}, Family: "迷霧場地"},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := d.RetagAll(RetagOptions{}); err != nil {
		t.Fatal(err)
	}
	c, _, err := d.GetCard("6001")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Tags) != 1 || c.Tags[0] != "cd-reduce" {
		t.Fatalf("RetagAll 應將手動主動技標籤同步至卡片，得到 %v", c.Tags)
	}
	esk, err := d.GetSkill("長尾場地技", "enemy")
	if err != nil {
		t.Fatal(err)
	}
	if esk.Family != "迷霧場地" || len(esk.Tags) == 0 {
		t.Fatalf("RetagAll 應保留敵技手動標籤與家族：%#v", esk)
	}
}
