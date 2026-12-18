package db

import "testing"

func TestExtremeCardStagesExactMemberMatch(t *testing.T) {
	d := testDB(t)
	for _, s := range []struct {
		id   int64
		name string
	}{{1, "A"}, {2, "B"}, {3, "C"}, {4, "D"}} {
		if _, err := d.SQL().Exec(`INSERT INTO stages(id,page,name) VALUES (?,?,?)`, s.id, "p", s.name); err != nil {
			t.Fatalf("insert stage: %v", err)
		}
	}
	insert := func(stageID, leader int64, members string) {
		if _, err := d.SQL().Exec(
			`INSERT INTO extreme_teams(stage_id, leader_card_id, member_ids) VALUES (?,?,?)`,
			stageID, leader, members); err != nil {
			t.Fatalf("insert team: %v", err)
		}
	}
	insert(1, 123, "[]")     // 隊長命中
	insert(2, 999, "[1123]") // 子字串 123，不應命中
	insert(3, 999, "[45,123]")
	insertHelper := func(stageID, helper int64) {
		if _, err := d.SQL().Exec(
			`INSERT INTO extreme_teams(stage_id, leader_card_id, member_ids, helper_card_id) VALUES (?,?,?,?)`,
			stageID, 999, "[]", helper); err != nil {
			t.Fatalf("insert helper team: %v", err)
		}
	}
	insertHelper(4, 123) // 戰友命中

	rows, err := d.ExtremeCardStages(123, 10)
	if err != nil {
		t.Fatalf("ExtremeCardStages: %v", err)
	}
	got := map[int64]int{}
	for _, r := range rows {
		got[r.StageID] = r.Teams
	}
	if len(got) != 3 || got[1] != 1 || got[3] != 1 || got[4] != 1 {
		t.Fatalf("結果 = %+v，預期 stage 1、3、4 各 1 隊（stage 2 不應命中 1123）", got)
	}
	if rows[0].Name == "" || rows[0].StageID != 4 {
		t.Fatalf("應回傳關卡名稱並依 stage_id 新到舊排序：%+v", rows)
	}
}

func TestKnownSheetIDs(t *testing.T) {
	d := testDB(t)
	tabs := []ExtremeTab{
		{SheetID: "S2", GID: "g1", Name: "一"},
		{SheetID: "S1", GID: "g1", Name: "二"},
		{SheetID: "S1", GID: "g2", Name: "三"},
	}
	for i := range tabs {
		if err := d.ReplaceExtremeTab(&tabs[i], nil, nil); err != nil {
			t.Fatalf("寫入分頁: %v", err)
		}
	}
	ids, err := d.KnownSheetIDs()
	if err != nil {
		t.Fatalf("KnownSheetIDs: %v", err)
	}
	if len(ids) != 2 || ids[0] != "S1" || ids[1] != "S2" {
		t.Fatalf("KnownSheetIDs = %v，預期 [S1 S2]", ids)
	}
}
