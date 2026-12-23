package db

import (
	"database/sql"
	"strconv"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

// 同名技能的新版本會以新列存在（新 src_id／新 wiki 頁），舊列不會被覆寫：
// 單筆查詢必須取 updated_at 最新的一列，而不是 id 最小（最舊）的一列。
func TestGetSkillPrefersNewestUpdatedRow(t *testing.T) {
	d := testDB(t)
	// 先寫新列（拿到較小 id）、再寫舊列（較大 id 但 updated_at 較舊），
	// 確保排序是由 updated_at 決定而不是 id。
	newRow := model.Skill{Name: "<span style=\"color: yellow;\">心動臨界</span>", Kind: "enemy", SrcID: "10974",
		WikiPage: "Template:WS10974", Effect: "悸動指數 -20", UpdatedAt: "2026-12-14T09:02:23Z"}
	oldRow := model.Skill{Name: "<span style=\"color: yellow;\">心動臨界</span>", Kind: "enemy", SrcID: "10973",
		WikiPage: "Template:WS10973", Effect: "悸動指數 -10", UpdatedAt: "2026-12-07T07:58:28Z"}
	if err := d.UpsertSkills([]model.Skill{newRow, oldRow}); err != nil {
		t.Fatalf("UpsertSkills: %v", err)
	}
	got, err := d.GetSkill(newRow.Name, "enemy")
	if err != nil {
		t.Fatalf("GetSkill: %v", err)
	}
	if got.Effect != "悸動指數 -20" || got.SrcID != "10974" {
		t.Fatalf("GetSkill 取到舊列：%+v", got)
	}
	m, err := d.SkillsByNames([]string{newRow.Name})
	if err != nil {
		t.Fatal(err)
	}
	if m[newRow.Name] == nil || m[newRow.Name].Effect != "悸動指數 -20" {
		t.Fatalf("SkillsByNames 取到舊列：%+v", m[newRow.Name])
	}
}

// 數字編號：先比對敵技維基編號 src_id（波次 es_ids 的值），查無才比對 skills.id；
// 兩者撞號時 src_id 優先。
func TestGetSkillNumericIdentResolvesSrcIDAndRowID(t *testing.T) {
	d := testDB(t)
	other := []model.Skill{{Name: "能力繼承 ‧ 心起手始終盾", Kind: "enemy", SrcID: "3950",
		WikiPage: "Template:ES3950", Effect: "回復自身生命力"}}
	if err := d.UpsertSkills(other); err != nil {
		t.Fatal(err)
	}
	rowID := other[0].ID
	if rowID == 0 {
		t.Fatal("UpsertSkills 未回填 id")
	}
	// 另一敵技的 src_id 恰好等於上述列的 id：數字必須解析到 src_id 這列。
	rival := []model.Skill{{Name: "心動臨界", Kind: "enemy", SrcID: strconv.FormatInt(rowID, 10),
		WikiPage: "Template:WS10974", Effect: "悸動指數 -20", UpdatedAt: "2026-12-14T09:02:23Z"}}
	if err := d.UpsertSkills(rival); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetSkill(strconv.FormatInt(rowID, 10), "enemy")
	if err != nil {
		t.Fatalf("GetSkill(src_id): %v", err)
	}
	if got.Name != "心動臨界" || got.Effect != "悸動指數 -20" {
		t.Fatalf("src_id 應優先於資料列 id：%+v", got)
	}

	// 沒有任何 src_id 對應時退回 skills.id。
	only := []model.Skill{{Name: "只依 id 查的技能", Kind: "enemy", SrcID: "7777", Effect: "甲"}}
	if err := d.UpsertSkills(only); err != nil {
		t.Fatal(err)
	}
	got, err = d.GetSkill(strconv.FormatInt(only[0].ID, 10), "")
	if err != nil || got.Name != "只依 id 查的技能" {
		t.Fatalf("id fallback = %+v, %v", got, err)
	}

	// es_ids 保留前導零：補零的數字也要命中同一個 src_id。
	got, err = d.GetSkill("07777", "enemy")
	if err != nil || got.Name != "只依 id 查的技能" {
		t.Fatalf("前導零 src_id 查詢 = %+v, %v", got, err)
	}

	// kind 過濾同時作用於 src_id 與 id 兩條路。
	if _, err := d.GetSkill(strconv.FormatInt(rowID, 10), "active"); err != sql.ErrNoRows {
		t.Fatalf("kind=active 不應命中 enemy 技能：%v", err)
	}
	// 查無此數字直接 ErrNoRows，不可落入數字模糊比對。
	if _, err := d.GetSkill("999999999", "enemy"); err != sql.ErrNoRows {
		t.Fatalf("未知數字應 ErrNoRows：%v", err)
	}
}

// 別名必須限定 kind：卡片的數字／名稱別名不得被當成技能別名解析。
func TestLookupAliasDoesNotCrossKinds(t *testing.T) {
	d := testDB(t)
	skills := []model.Skill{{Name: "能力繼承 ‧ 心起手始終盾", Kind: "enemy", SrcID: "3950",
		WikiPage: "Template:ES3950", Effect: "回復自身生命力"}}
	if err := d.UpsertSkills(skills); err != nil {
		t.Fatal(err)
	}
	skillID := skills[0].ID
	if err := d.ReplaceAliases("card", map[string]AliasRef{
		"羅洛":    {ID: skillID, Key: "羅洛 ‧ 蘭佩洛基與文森特"},
		"10974": {ID: skillID, Key: "羅洛 ‧ 蘭佩洛基與文森特"},
	}); err != nil {
		t.Fatal(err)
	}
	// 修正前：lookupAlias("skill", "羅洛") 跨 kind 命中卡片別名，ref.ID 被當成
	// skills.id 直接查出一列無關技能。現在必須找不到。
	if got, err := d.GetSkill("羅洛", "enemy"); err != sql.ErrNoRows {
		t.Fatalf("卡片別名外洩到技能查詢：%+v, %v", got, err)
	}
	if got, err := d.GetSkill("10974", "enemy"); err != sql.ErrNoRows {
		t.Fatalf("卡片數字別名外洩到技能查詢：%+v, %v", got, err)
	}
	// 同 kind 的別名仍正常解析。
	if ref, ok, err := d.lookupAlias("card", "羅洛"); err != nil || !ok || ref.ID != skillID {
		t.Fatalf("lookupAlias(card, 羅洛) = %+v, %v, %v", ref, ok, err)
	}
	if err := d.ReplaceAliases("skill", map[string]AliasRef{"悸動": {Key: "能力繼承 ‧ 心起手始終盾"}}); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetSkill("悸動", "enemy")
	if err != nil || got.ID != skillID {
		t.Fatalf("skill 別名解析 = %+v, %v", got, err)
	}
	// 卡片查詢也不得吃到 skill kind 的別名。
	if _, _, err := d.GetCard("悸動"); err == nil {
		t.Fatal("skill 別名竟被 GetCard 採用")
	}
}

// 數字關卡查詢：stages.id 直接解析（tos_search／tos_extreme_rank 回傳的 stage_id）。
func TestFindStagesAcceptsNumericID(t *testing.T) {
	d := testDB(t)
	st := model.Stage{Page: "承擔罪孽的擁抱", Name: "承擔罪孽的擁抱 夢魘級", Category: "夢魘級",
		Waves: []model.Wave{{Idx: 1, Round: "1", ESIDs: []string{"911"}, ESNames: []string{"首消水符石盾"}}}}
	if err := d.UpsertStages([]model.Stage{st}); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := d.SQL().QueryRow(`SELECT id FROM stages WHERE name = ?`, st.Name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	got, err := d.FindStages(strconv.FormatInt(id, 10), 10)
	if err != nil || len(got) != 1 || got[0].Name != st.Name || len(got[0].Waves) != 1 {
		t.Fatalf("FindStages(數字 id) = %+v, %v", got, err)
	}
	got, err = d.FindStages(strconv.FormatInt(id+1000, 10), 10)
	if err != nil || len(got) != 0 {
		t.Fatalf("查無此數字 id 應回空：%d 筆, %v", len(got), err)
	}
}
