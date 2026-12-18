package db

import (
	"strings"
	"testing"
)

func sampleTeamSkills() []TeamSkill {
	return []TeamSkill{
		{CardID: 11201, CardName: "司波深雪", Seq: 0, Description: "將觸碰的首 15 粒符石轉化為首次起手的種類人類強化符石", Activate: "以「司波深雪」作隊長", SkillTags: "符石轉水,符石轉火", ActivateTags: "指定隊長戰友", Relative: "11201,11202"},
		{CardID: 11201, CardName: "司波深雪", Seq: 1, Description: "受到致命傷害時召喚師不會死亡", Activate: "以「司波深雪」作隊長", Relative: "11201"},
		{CardID: 2999, CardName: "曼陀羅", Seq: 0, Description: "共享流光連動：插在此卡的時光牌效果共享給其他曼陀羅", Activate: "以「曼陀羅」作成員"},
	}
}

func TestReplaceTeamSkillsRoundtrip(t *testing.T) {
	d := testDB(t)
	n, err := d.ReplaceTeamSkills(sampleTeamSkills())
	if err != nil {
		t.Fatalf("ReplaceTeamSkills: %v", err)
	}
	if n != 3 {
		t.Fatalf("寫入 %d 筆，預期 3", n)
	}
	rows, err := d.TeamSkillsForCard(11201)
	if err != nil {
		t.Fatalf("TeamSkillsForCard: %v", err)
	}
	if len(rows) != 2 || rows[0].Seq != 0 || rows[1].Seq != 1 {
		t.Fatalf("順序不符：%+v", rows)
	}
	if !strings.Contains(rows[0].Description, "15 粒符石") || rows[0].CardName != "司波深雪" {
		t.Fatalf("內容不符：%+v", rows[0])
	}
	// 全量替換：第二次只給一筆，舊資料應消失。
	if _, err := d.ReplaceTeamSkills([]TeamSkill{{CardID: 5, CardName: "X", Seq: 0, Description: "新資料"}}); err != nil {
		t.Fatalf("第二次替換: %v", err)
	}
	if rows, _ := d.TeamSkillsForCard(11201); len(rows) != 0 {
		t.Fatalf("全量替換後舊資料仍在：%+v", rows)
	}
}

func TestReplaceTeamSkillsSkipsInvalidAndDupes(t *testing.T) {
	d := testDB(t)
	rows := []TeamSkill{
		{CardID: 0, Description: "沒有卡號"},
		{CardID: 7, Seq: 0, Description: "   "},
		{CardID: 7, Seq: 0, Description: "第一版"},
		{CardID: 7, Seq: 0, Description: "最後一版"},
	}
	n, err := d.ReplaceTeamSkills(rows)
	if err != nil {
		t.Fatalf("ReplaceTeamSkills: %v", err)
	}
	if n != 1 {
		t.Fatalf("有效筆數 %d，預期 1", n)
	}
	got, _ := d.TeamSkillsForCard(7)
	if len(got) != 1 || got[0].Description != "最後一版" {
		t.Fatalf("重複 (card_id, seq) 應保留最後一筆：%+v", got)
	}
}

func TestTeamSkillsForNameAndSearch(t *testing.T) {
	d := testDB(t)
	if _, err := d.ReplaceTeamSkills(sampleTeamSkills()); err != nil {
		t.Fatalf("ReplaceTeamSkills: %v", err)
	}
	rows, err := d.TeamSkillsForName("曼陀羅")
	if err != nil || len(rows) != 1 || rows[0].CardID != 2999 {
		t.Fatalf("TeamSkillsForName: %v %+v", err, rows)
	}
	hits, err := d.SearchTeamSkills("流光連動", 10)
	if err != nil || len(hits) != 1 || hits[0].CardID != 2999 {
		t.Fatalf("SearchTeamSkills: %v %+v", err, hits)
	}
	// 關鍵字可比對發動條件。
	hits, err = d.SearchTeamSkills("作隊長", 10)
	if err != nil || len(hits) != 2 {
		t.Fatalf("以條件檢索: %v %+v", err, hits)
	}
	// 關鍵字也應比對效果標籤（官方詞彙常與內文原句不同，如「無視拼圖盾」）。
	hits, err = d.SearchTeamSkills("符石轉水", 10)
	if err != nil || len(hits) != 1 || hits[0].CardID != 11201 {
		t.Fatalf("以效果標籤檢索: %v %+v", err, hits)
	}
	hits, err = d.SearchTeamSkills("指定隊長戰友", 10)
	if err != nil || len(hits) != 1 || hits[0].CardID != 11201 {
		t.Fatalf("以條件標籤檢索: %v %+v", err, hits)
	}
	// LIKE 萬用字元需轉義：% 不應比對全部。
	hits, err = d.SearchTeamSkills("%", 10)
	if err != nil {
		t.Fatalf("SearchTeamSkills(%%): %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("%% 應被轉義、查無結果，得到 %d 筆", len(hits))
	}
	if _, err := d.SearchTeamSkills("  ", 10); err == nil {
		t.Fatalf("空白查詢應回錯")
	}
}

// 同名卡片（進化鏈）依資料版本排序：現行版本優先。
func TestTeamSkillsVersionOrdering(t *testing.T) {
	d := testDB(t)
	if _, err := d.ReplaceTeamSkills([]TeamSkill{
		{CardID: 1, CardName: "費雷", Seq: 0, Description: "舊版技能", Version: "v1.00", VersionRank: 1000},
		{CardID: 2, CardName: "費雷", Seq: 0, Description: "新版技能", Version: "v2024.40", VersionRank: 2024040},
	}); err != nil {
		t.Fatalf("ReplaceTeamSkills: %v", err)
	}
	rows, err := d.TeamSkillsForName("費雷")
	if err != nil {
		t.Fatalf("TeamSkillsForName: %v", err)
	}
	if len(rows) != 2 || rows[0].CardID != 2 || rows[0].Version != "v2024.40" {
		t.Fatalf("版本排序不符：%+v", rows)
	}
	hits, err := d.SearchTeamSkills("版技能", 10)
	if err != nil || len(hits) != 2 || hits[0].CardID != 2 {
		t.Fatalf("檢索版本排序不符：%v %+v", err, hits)
	}
}

func TestTeamSkillCardNames(t *testing.T) {
	d := testDB(t)
	if _, err := d.ReplaceTeamSkills(sampleTeamSkills()); err != nil {
		t.Fatalf("ReplaceTeamSkills: %v", err)
	}
	names, err := d.TeamSkillCardNames([]int{11201, 2999, 99999})
	if err != nil {
		t.Fatalf("TeamSkillCardNames: %v", err)
	}
	if names[11201] != "司波深雪" || names[2999] != "曼陀羅" {
		t.Fatalf("名稱解析不符：%+v", names)
	}
	if _, ok := names[99999]; ok {
		t.Fatalf("查無卡號不應出現：%+v", names)
	}
}
