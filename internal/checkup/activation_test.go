package checkup

import (
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func TestValidateTeamActivationPureRaceAndTags(t *testing.T) {
	eden := CardMeta{
		ID: 11307, Name: "淨世聖恩 ‧ 伊登與尼德霍格", Attr: "光", Race: "神族",
		Series: "聖果與毒龍", SeriesTags: []string{"北域之詩", "聖果與毒龍"},
	}
	dragon := CardMeta{
		ID: 11308, Name: "生滅沉疴 ‧ 尼德霍格與伊登", Attr: "木", Race: "龍類",
		Series: "聖果與毒龍", SeriesTags: []string{"北域之詩", "聖果與毒龍"},
	}
	humanNotPoem := CardMeta{
		ID: 1001, Name: "路人劍士", Attr: "水", Race: "人類",
		Series: "普通系列", SeriesTags: []string{"其他系列"},
	}
	elfPoem := CardMeta{
		ID: 11309, Name: "北域精靈", Attr: "木", Race: "妖精類",
		SeriesTags: []string{"北域之詩"},
	}

	rules := []TeamSkillRule{
		{
			OwnerCardID:   11307,
			OwnerCardName: "淨世聖恩 ‧ 伊登與尼德霍格",
			Activate:      "以「淨世聖恩 ‧ 伊登與尼德霍格」或「生滅沉疴 ‧ 尼德霍格與伊登」作隊長，並隊中只有神族、龍類或【北域之詩】角色作成員",
		},
	}

	// 神 + 龍 + 北域之詩妖精 -> 全過
	if w := ValidateTeamActivation(eden, eden, []CardMeta{dragon, elfPoem}, rules); len(w) != 0 {
		t.Fatalf("合法陣容不應有警告，得到 %v", w)
	}

	// 混入非北域之詩的人類 -> 應報警告
	w := ValidateTeamActivation(eden, eden, []CardMeta{dragon, humanNotPoem}, rules)
	if len(w) == 0 || !strings.Contains(w[0], "路人劍士") {
		t.Fatalf("混入非北域之詩人類應發出警告，得到 %v", w)
	}
}

func TestValidateTeamActivationLeaderAndPartner(t *testing.T) {
	poseidon := CardMeta{ID: 101, Name: "海神波塞頓", Attr: "水", Race: "神族"}
	otherHelper := CardMeta{ID: 102, Name: "水希以外戰友", Attr: "水", Race: "神族"}
	zeus := CardMeta{ID: 201, Name: "雷霆天神宙斯", Attr: "光", Race: "神族"}
	randomSub := CardMeta{ID: 202, Name: "路人隊員", Attr: "水", Race: "人類"}

	rules := []TeamSkillRule{
		{
			OwnerCardID:   101,
			OwnerCardName: "海神波塞頓",
			Activate:      "以「海神波塞頓」作隊長及戰友，並以「雷霆天神宙斯」做隊員",
		},
	}

	if w := ValidateTeamActivation(poseidon, poseidon, []CardMeta{zeus, randomSub}, rules); len(w) != 0 {
		t.Fatalf("波塞頓雙隊長+宙斯隊員應通過，得到 %v", w)
	}

	wMismatch := ValidateTeamActivation(poseidon, otherHelper, []CardMeta{zeus}, rules)
	if len(wMismatch) == 0 || !strings.Contains(wMismatch[0], "戰友") {
		t.Fatalf("缺少雙隊長戰友應警告，得到 %v", wMismatch)
	}

	wNoZeus := ValidateTeamActivation(poseidon, poseidon, []CardMeta{randomSub}, rules)
	if len(wNoZeus) == 0 || !strings.Contains(wNoZeus[0], "雷霆天神宙斯") {
		t.Fatalf("缺少宙斯隊員應警告，得到 %v", wNoZeus)
	}
}

func TestValidateTeamActivationSkipsInactiveLeaderRuleOnMember(t *testing.T) {
	otherLeader := CardMeta{ID: 999, Name: "別的隊長", Attr: "暗", Race: "魔族"}
	eden := CardMeta{ID: 11307, Name: "淨世聖恩 ‧ 伊登與尼德霍格", Attr: "光", Race: "神族"}

	rules := []TeamSkillRule{
		{
			OwnerCardID:   11307,
			OwnerCardName: "淨世聖恩 ‧ 伊登與尼德霍格",
			Activate:      "以「淨世聖恩 ‧ 伊登與尼德霍格」作隊長",
		},
	}
	if w := ValidateTeamActivation(otherLeader, otherLeader, []CardMeta{eden}, rules); len(w) != 0 {
		t.Fatalf("伊登當隊員時，不應因「伊登作隊長」條款而誤報：%v", w)
	}
}

func TestValidateTeamActivationAlternativeBranch(t *testing.T) {
	darkDragon := CardMeta{ID: 301, Name: "末日屍龍 ‧ 尼德霍格", Attr: "暗", Race: "龍類"}
	ancientDragon := CardMeta{ID: 302, Name: "遠古神龍 ‧ 水", Attr: "水", Race: "龍類", Series: "遠古神龍"}
	rules := []TeamSkillRule{
		{
			OwnerCardID:   301,
			OwnerCardName: "末日屍龍 ‧ 尼德霍格",
			Activate:      "以「雖死猶在 ‧ 毒龍尼德霍格」作隊長，並以 5 星「防龍」系列角色作成員；或以「末日屍龍 ‧ 尼德霍格」作隊長，並以 6 星「遠古神龍」系列角色作成員",
		},
	}
	if w := ValidateTeamActivation(darkDragon, darkDragon, []CardMeta{ancientDragon}, rules); len(w) != 0 {
		t.Fatalf("符合第二個替代分枝不應警告，得到 %v", w)
	}
}

func TestRankStageWithOptionsActivationWarningsAndEquiv(t *testing.T) {
	teams := []db.ExtremeTeam{
		{
			Floor: 1, Section: "L", LeaderCardID: 10, HelperCardID: 10,
			MemberIDs: []int64{11308, 20, 21, 22}, CardCount: 5,
		},
	}
	owned := OwnedByCardID([]db.CheckupCard{
		{CardID: 10, Level: 99, LevelMax: true},
		{CardID: 11307, Level: 99, LevelMax: true}, // 持有光神形態，尚未切換為木龍 11308
		{CardID: 20, Level: 99, LevelMax: true},
		{CardID: 21, Level: 99, LevelMax: true},
		{CardID: 22, Level: 99, LevelMax: true},
	})
	opts := RankOptions{
		EquivIDs: map[int64][]int64{11308: {11307}},
		CardMeta: map[int64]CardMeta{
			10:    {ID: 10, Name: "純龍隊長", Attr: "木", Race: "龍類"},
			11307: {ID: 11307, Name: "淨世聖恩 ‧ 伊登與尼德霍格", Attr: "光", Race: "神族"},
			11308: {ID: 11308, Name: "生滅沉疴 ‧ 尼德霍格與伊登", Attr: "木", Race: "龍類"},
			20:    {ID: 20, Name: "龍A", Attr: "火", Race: "龍類"},
			21:    {ID: 21, Name: "龍B", Attr: "水", Race: "龍類"},
			22:    {ID: 22, Name: "龍C", Attr: "光", Race: "龍類"},
		},
		TeamSkillRules: map[int64][]TeamSkillRule{
			10: {{OwnerCardID: 10, OwnerCardName: "純龍隊長", Activate: "以「純龍隊長」作隊長，並隊中只有龍類成員"}},
		},
	}
	buildable, _ := RankStageWithOptions(teams, owned, 5, opts)
	if len(buildable) != 1 || len(buildable[0].Best.ActivationWarnings) == 0 {
		t.Fatalf("等效匹配神族形態代入純龍隊應觸發警告，got=%+v", buildable)
	}
}
