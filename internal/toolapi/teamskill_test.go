package toolapi

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func seedTeamSkills(t *testing.T) *API {
	t.Helper()
	a := testAPI(t)
	_, err := a.DB.ReplaceTeamSkills([]db.TeamSkill{
		{CardID: 11201, CardName: "司波深雪", Seq: 0, Description: "移動符石時將觸碰的首 15 粒符石轉化", Activate: "以「司波深雪」作隊長，並以【魔法科高中的劣等生】角色作戰友", SkillTags: "無視攻前盾,符石轉水", ActivateTags: "指定隊長戰友", Relative: "11201,11202"},
		{CardID: 2999, CardName: "曼陀羅", Seq: 0, Description: "共享流光連動", Activate: "以「曼陀羅」作成員", Relative: "2999,怪物彈珠"},
	})
	if err != nil {
		t.Fatalf("ReplaceTeamSkills: %v", err)
	}
	return a
}

func TestTeamSkillByCardNumberFallback(t *testing.T) {
	a := seedTeamSkills(t)
	views, err := a.TeamSkill("11201", "", 0)
	if err != nil {
		t.Fatalf("TeamSkill(11201): %v", err)
	}
	if len(views) != 1 {
		t.Fatalf("views = %d，預期 1", len(views))
	}
	v := views[0]
	if v.CardName != "司波深雪" || !strings.Contains(v.Activate, "魔法科高中的劣等生") {
		t.Fatalf("內容不符：%+v", v)
	}
	if len(v.SkillTags) != 2 || v.SkillTags[1] != "符石轉水" {
		t.Fatalf("標籤解析不符：%+v", v.SkillTags)
	}
	// 關聯卡名需解析（11202 無資料 → 只有 id）。
	if len(v.Relative) != 2 || v.Relative[0].ID != 11201 || v.Relative[0].Name != "司波深雪" || v.Relative[1].Name != "" {
		t.Fatalf("關聯卡解析不符：%+v", v.Relative)
	}
}

func TestTeamSkillByCardName(t *testing.T) {
	a := seedTeamSkills(t)
	views, err := a.TeamSkill("曼陀羅", "", 0)
	if err != nil {
		t.Fatalf("TeamSkill(曼陀羅): %v", err)
	}
	if len(views) != 1 || views[0].CardID != 2999 {
		t.Fatalf("名稱查詢不符：%+v", views)
	}
	// relative 混有系列名：數字解成卡號，其餘保留為名稱（不可靜默丟棄）。
	rel := views[0].Relative
	if len(rel) != 2 || rel[1].ID != 0 || rel[1].Name != "怪物彈珠" {
		t.Fatalf("系列名關聯未保留：%+v", rel)
	}
}

func TestTeamSkillByQuery(t *testing.T) {
	a := seedTeamSkills(t)
	views, err := a.TeamSkill("", "流光", 5)
	if err != nil {
		t.Fatalf("TeamSkill query: %v", err)
	}
	if len(views) != 1 || views[0].CardID != 2999 {
		t.Fatalf("關鍵字查詢不符：%+v", views)
	}
	// 社群統稱會展開成官方詞：種子資料的「轉化」描述應被「塗珠」查到。
	views, err = a.TeamSkill("", "塗珠", 5)
	if err != nil {
		t.Fatalf("TeamSkill(塗珠): %v", err)
	}
	found := false
	for _, v := range views {
		if v.CardID == 11201 {
			found = true
		}
	}
	if !found {
		t.Fatalf("「塗珠」未展開到「轉化」：%+v", views)
	}
}

func TestTeamSkillErrors(t *testing.T) {
	a := seedTeamSkills(t)
	if _, err := a.TeamSkill("", "", 0); err == nil {
		t.Fatalf("空查詢應回錯")
	}
	if _, err := a.TeamSkill("不存在的卡", "", 0); err == nil {
		t.Fatalf("查無隊伍技應回錯")
	}
	if _, err := a.TeamSkill("11201", "轉化", 0); err == nil || !strings.Contains(err.Error(), "擇一") {
		t.Fatalf("card 與 query 同時提供應回錯：%v", err)
	}
}

// 同內容技能（進化鏈共用）合併：代表卡取現行版本（version_rank 大者），其餘列 also_on。
func TestTeamSkillDedupeByContent(t *testing.T) {
	a := testAPI(t)
	_, err := a.DB.ReplaceTeamSkills([]db.TeamSkill{
		{CardID: 10, CardName: "費雷", Seq: 0, Description: "水屬性成員攻擊力提升 1.5 倍", Activate: "以費雷作隊長", Version: "v1.00", VersionRank: 1000},
		{CardID: 11, CardName: "費雷（進化）", Seq: 0, Description: "水屬性成員攻擊力提升 1.5 倍", Activate: "以費雷作隊長", Version: "v2024.40", VersionRank: 2024040},
		{CardID: 12, CardName: "費雷（異轉）", Seq: 0, Description: "水屬性成員攻擊力提升 1.5 倍", Activate: "以費雷作隊長", Version: "v2.00", VersionRank: 2000},
	})
	if err != nil {
		t.Fatalf("ReplaceTeamSkills: %v", err)
	}
	views, err := a.TeamSkill("", "攻擊力提升", 5)
	if err != nil {
		t.Fatalf("TeamSkill: %v", err)
	}
	if len(views) != 1 {
		t.Fatalf("同內容技能應合併為 1 筆，得到 %d：%+v", len(views), views)
	}
	v := views[0]
	if v.CardID != 11 || v.CardName != "費雷（進化）" {
		t.Fatalf("代表卡應為現行版本：%+v", v)
	}
	if len(v.AlsoOn) != 2 || v.AlsoOn[0].ID != 12 || v.AlsoOn[1].ID != 10 {
		t.Fatalf("also_on 不符：%+v", v.AlsoOn)
	}
}

// limit 超過上限時截到 50，而非退回預設 10。
func TestTeamSkillLimitClamp(t *testing.T) {
	a := testAPI(t)
	var rows []db.TeamSkill
	for i := 0; i < 60; i++ {
		rows = append(rows, db.TeamSkill{CardID: 5000 + i, CardName: fmt.Sprintf("卡%d", i), Seq: 0, Description: fmt.Sprintf("轉化測試編號 %d", i)})
	}
	if _, err := a.DB.ReplaceTeamSkills(rows); err != nil {
		t.Fatalf("ReplaceTeamSkills: %v", err)
	}
	views, err := a.TeamSkill("", "轉化測試", 51)
	if err != nil {
		t.Fatalf("TeamSkill: %v", err)
	}
	if len(views) != 50 {
		t.Fatalf("limit 51 應截到 50 筆，得到 %d", len(views))
	}
	views, err = a.TeamSkill("", "轉化測試", -3)
	if err != nil {
		t.Fatalf("TeamSkill(-3): %v", err)
	}
	if len(views) != 10 {
		t.Fatalf("limit -3 應回預設 10 筆，得到 %d", len(views))
	}
}
