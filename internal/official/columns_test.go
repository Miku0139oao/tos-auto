package official

import (
	"strings"
	"testing"
)

func monsterRow85() string {
	fields := make([]string, 85)
	fields[0] = "1"   // monsterId
	fields[3] = "1"   // racialType 人類
	fields[4] = "1"   // attribute 水
	fields[5] = "2"   // star
	fields[7] = "1"   // cost
	fields[10] = "5"  // maxLevel
	fields[13] = "1"  // leaderSkillId
	fields[14] = "80" // normalSkillId
	fields[23] = "129"
	fields[25] = "71"
	fields[27] = "24"
	return strings.Join(fields, "|")
}

func TestColumnsCounts(t *testing.T) {
	want := map[string]int{
		"monsters": 85, "normalSkills": 7, "combinedNormalSkills": 7,
		"teamSkills": 5, "monsterEvolve": 5, "monsterBondingInfo": 9, "dragonList": 42,
	}
	for table, n := range want {
		if got := len(Columns(table)); got != n {
			t.Errorf("Columns(%s) = %d，want %d", table, got, n)
		}
	}
	if Columns("monsterEvolutionInfo") != nil {
		t.Error("物件表不應有管線欄位")
	}
}

func TestDecodeMonstersRow(t *testing.T) {
	rv, err := DecodeRow("monsters", monsterRow85())
	if err != nil {
		t.Fatal(err)
	}
	if rv.DecodeError != "" {
		t.Fatalf("DecodeError = %q", rv.DecodeError)
	}
	checks := map[string]string{
		"monsterId": "1", "racialType": "1", "attribute": "1", "star": "2",
		"size": "1", "maxLevel": "5", "normalSkillId": "80",
		"maxCardHP": "129", "maxCardAttack": "71", "maxCardRecover": "24",
	}
	for k, want := range checks {
		if got := rv.Fields[k]; got != want {
			t.Errorf("欄位 %s = %v，want %s", k, got, want)
		}
	}
}

func TestDecodeRowCountMismatch(t *testing.T) {
	row := monsterRow85() + "|extra"
	rv, err := DecodeRow("monsters", row)
	if err != nil {
		t.Fatal(err)
	}
	if rv.DecodeError == "" {
		t.Fatal("欄數不符應設定 DecodeError")
	}
	if rv.Raw != row {
		t.Fatal("原文應保留")
	}
	if _, ok := rv.Fields["raw"]; !ok {
		t.Fatal("欄數不符時應保留 raw")
	}
}

func TestRowID(t *testing.T) {
	if got := RowID("monsters", monsterRow85()); got != 1 {
		t.Fatalf("monsters RowID = %d", got)
	}
	if got := RowID("normalSkills", "80|5|14|10|0|0|0"); got != 80 {
		t.Fatalf("normalSkills RowID = %d", got)
	}
	if got := RowID("monsterRefine", `{"monsterIds":[148,149]}`); got != 148 {
		t.Fatalf("monsterRefine RowID = %d", got)
	}
	if got := RowID("questInfo", `{"questId":"968"}`); got != 968 {
		t.Fatalf("questInfo RowID = %d", got)
	}
	if got := RowID("patchInfo@android", `{"bundleName":"x"}`); got != 0 {
		t.Fatalf("patchInfo RowID = %d", got)
	}
	if got := RowID("unknownTable", `raw|pipe`); got != 0 {
		t.Fatalf("unknown RowID = %d", got)
	}
}

func TestAttrRaceMaps(t *testing.T) {
	for code, want := range map[int]string{1: "水", 2: "火", 3: "木", 4: "光", 5: "暗"} {
		if got := AttrName(code); got != want {
			t.Errorf("AttrName(%d) = %q，want %q", code, got, want)
		}
	}
	if AttrName(0) != "" || AttrName(99) != "" {
		t.Error("未知屬性應回空字串")
	}
	races := map[int]string{
		1: "人類", 2: "獸類", 3: "妖精類", 4: "龍類", 5: "神族",
		6: "進化素材", 7: "強化素材", 8: "魔族", 9: "素材", 10: "機械族",
	}
	for code, want := range races {
		if got := RaceName(code); got != want {
			t.Errorf("RaceName(%d) = %q，want %q", code, got, want)
		}
	}
	if RaceName(0) != "" || RaceName(11) != "" {
		t.Error("未知種族應回空字串")
	}
}

func TestIsAssetTable(t *testing.T) {
	if !IsAssetTable("patchInfo@android") || !IsAssetTable("patchInfo@ios") {
		t.Fatal("patchInfo@* 應視為 asset")
	}
	if IsAssetTable("monsters") {
		t.Fatal("monsters 不應視為 asset")
	}
}
