package db

import "testing"

func TestReplaceExtremeTabRoundTripsTimeCards(t *testing.T) {
	d := testDB(t)
	tab := ExtremeTab{SheetID: "S1", GID: "g1", Name: "時光牌測試", Kind: "main", StageID: 42}
	teams := []ExtremeTeam{{
		StageID:      42,
		Floor:        88,
		LeaderCardID: 11203,
		HelperCardID: 11205,
		CardCount:    2,
		TimeCards:    20,
		TeamType:     "雙隊長",
	}}
	if err := d.ReplaceExtremeTab(&tab, teams, nil); err != nil {
		t.Fatalf("ReplaceExtremeTab: %v", err)
	}
	got, err := d.ExtremeTeamsForStage(42)
	if err != nil {
		t.Fatalf("ExtremeTeamsForStage: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("回傳 %d 隊，預期 1 隊", len(got))
	}
	if got[0].TimeCards != 20 {
		t.Fatalf("TimeCards = %d，預期 20", got[0].TimeCards)
	}
	if got[0].CardCount != 2 || got[0].LeaderCardID != 11203 || got[0].HelperCardID != 11205 {
		t.Fatalf("其他欄位讀回錯誤：%+v", got[0])
	}
}
