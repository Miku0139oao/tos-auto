package checkup

import (
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// TestValidateTeamActivationNormalizesCardNamePunctuation 驗證規則引號卡名與
// cards.name 的中間點／全半形符號差異不再造成假警告。
func TestValidateTeamActivationNormalizesCardNamePunctuation(t *testing.T) {
	// 規則用 U+2027「‧」，卡片名用 U+00B7「·」。
	loki := CardMeta{ID: 2005, Name: "罪愆篡改 · 洛基", Attr: "暗", Race: "神族"}
	leaderRule := TeamSkillRule{
		OwnerCardID:   2005,
		OwnerCardName: "罪愆篡改 · 洛基",
		Activate:      "以相同的「黃昏號角洛基」、「不赦眚惡 ‧ 洛基」、「不赦惡神 ‧ 洛基」或「罪愆篡改 ‧ 洛基」作隊長及戰友",
	}
	if w := ValidateTeamActivation(loki, loki, nil, []TeamSkillRule{leaderRule}); len(w) != 0 {
		t.Fatalf("標點變體的同名隊長／戰友不應警告，得到 %v", w)
	}
	other := CardMeta{ID: 1, Name: "莫莉", Attr: "水", Race: "人類"}
	if w := ValidateTeamActivation(other, loki, nil, []TeamSkillRule{leaderRule}); len(w) == 0 || !strings.Contains(w[0], "隊長") {
		t.Fatalf("真正不符的隊長仍應警告，得到 %v", w)
	}

	// 規則用 ASCII '&'，卡片名用全形 '＆'。
	memberRule := TeamSkillRule{
		OwnerCardID:   11272,
		OwnerCardName: "闇遊戲＆三幻神",
		Activate:      "以「闇遊戲&歐西里斯的天空龍」、「海馬瀨人&歐貝利斯克的巨神兵」、「闇遊戲&三幻神」或「闇馬利克&太陽神之翼神龍」作成員",
	}
	kaiba := CardMeta{ID: 11272, Name: "海馬瀨人＆歐貝利斯克的巨神兵", Attr: "光", Race: "神族"}
	if w := ValidateTeamActivation(other, other, []CardMeta{kaiba}, []TeamSkillRule{memberRule}); len(w) != 0 {
		t.Fatalf("全形＆與 ASCII & 差異不應警告，得到 %v", w)
	}
	random := CardMeta{ID: 99, Name: "路人隊員", Attr: "水", Race: "人類"}
	if w := ValidateTeamActivation(other, other, []CardMeta{random}, []TeamSkillRule{memberRule}); len(w) == 0 || !strings.Contains(w[0], "缺少指定成員") {
		t.Fatalf("真正缺少指定成員仍應警告，得到 %v", w)
	}
}

// TestValidateTeamActivationReverseBothOrdering 驗證「作戰友及隊長」反向寫法
// 會同時檢核隊長與戰友，不再被誤判為只限戰友。
func TestValidateTeamActivationReverseBothOrdering(t *testing.T) {
	xi := CardMeta{ID: 1371, Name: "清絮綺羅 ‧ 希", Attr: "水", Race: "神族"}
	other := CardMeta{ID: 1, Name: "莫莉", Attr: "水", Race: "人類"}
	rules := []TeamSkillRule{{
		OwnerCardID:   1371,
		OwnerCardName: "清絮綺羅 ‧ 希",
		Activate:      "以「清絮綺羅 ‧ 希」作戰友及隊長",
	}}
	if w := ValidateTeamActivation(other, xi, nil, rules); len(w) == 0 || !strings.Contains(w[0], "隊長") {
		t.Fatalf("隊長不符時應警告（作戰友及隊長同時限制隊長），得到 %v", w)
	}
	if w := ValidateTeamActivation(xi, xi, nil, rules); len(w) != 0 {
		t.Fatalf("隊長與戰友皆為指定卡時不應警告，得到 %v", w)
	}
}

// TestValidateTeamActivationBracketTagUsesSeries 驗證沒有 SeriesTags 時，
// 【標籤】規則依 c.Series 判斷，不再對所有卡直接視為命中。
func TestValidateTeamActivationBracketTagUsesSeries(t *testing.T) {
	human := CardMeta{ID: 1001, Name: "路人劍士", Attr: "水", Race: "人類", Series: "普通系列"}
	rule := TeamSkillRule{OwnerCardID: 999, OwnerCardName: "測試", Activate: "隊中只有【妍希】角色作成員"}
	if w := ValidateTeamActivation(human, human, nil, []TeamSkillRule{rule}); len(w) == 0 || !strings.Contains(w[0], "路人劍士") {
		t.Fatalf("非【妍希】卡應觸發純度警告，得到 %v", w)
	}

	// 規則標籤較長（含空格）、卡片 Series 為子字串時仍應命中。
	gameKing := CardMeta{ID: 2001, Name: "武藤遊戲", Attr: "光", Race: "人類", Series: "遊戲王"}
	rule2 := TeamSkillRule{OwnerCardID: 999, OwnerCardName: "測試", Activate: "隊中只有【遊戲王 怪獸之決鬥】角色作成員"}
	if w := ValidateTeamActivation(gameKing, gameKing, nil, []TeamSkillRule{rule2}); len(w) != 0 {
		t.Fatalf("Series 遊戲王 應符合【遊戲王 怪獸之決鬥】，得到 %v", w)
	}

	// 系列中繼資料完全缺失（Series 與 SeriesTags 皆空）時保守不誤報。
	unknown := CardMeta{ID: 3001, Name: "未知卡", Attr: "水", Race: "人類"}
	if w := ValidateTeamActivation(unknown, unknown, nil, []TeamSkillRule{rule}); len(w) != 0 {
		t.Fatalf("缺少系列中繼資料時不應誤報，得到 %v", w)
	}
}

// TestTeamCoverageNoDoubleUseOfOwnedCard 驗證等效匹配消耗的持有卡不會再被當成
// 替代候選，也不會讓兩張需求卡重複消耗同一張持有卡。
func TestTeamCoverageNoDoubleUseOfOwnedCard(t *testing.T) {
	// 情境 1：A 以等效卡 B 滿足、C 缺卡且 B 標籤重疊 → B 不得成為 C 的替代候選。
	team := db.ExtremeTeam{LeaderCardID: 10, MemberIDs: []int64{30}}
	owned := map[int64]db.CheckupCard{20: {CardID: 20, Level: 99, LevelMax: true}}
	opts := RankOptions{
		EquivIDs:        map[int64][]int64{10: {20}},
		MissingCardTags: map[int64][]string{30: {"水"}},
		BoxCardTags:     map[int64][]string{20: {"水"}},
		CardNames:       map[int64]string{10: "A", 20: "B", 30: "C"},
	}
	cov := teamCoverageWithOptions(team, owned, opts)
	if cov.OwnedCount != 1 || cov.Full {
		t.Fatalf("OwnedCount=%d Full=%v，期望 1／false（B 只能滿足 A）", cov.OwnedCount, cov.Full)
	}
	for _, ref := range cov.Required {
		if ref.CardID == 30 {
			if ref.Owned || len(ref.Substitutes) != 0 {
				t.Fatalf("已被 A 消耗的 B 不應再建議為 C 的替代：%+v", ref)
			}
		}
	}

	// 情境 2：A、C 同屬一條等效鏈且背包只有一張 B → 只能滿足其中一張。
	team2 := db.ExtremeTeam{LeaderCardID: 10, MemberIDs: []int64{30}}
	opts2 := RankOptions{
		EquivIDs:  map[int64][]int64{10: {20}, 30: {20}},
		CardNames: map[int64]string{10: "A", 20: "B", 30: "C"},
	}
	cov2 := teamCoverageWithOptions(team2, owned, opts2)
	if cov2.OwnedCount != 1 || cov2.Full {
		t.Fatalf("同一張等效卡 B 不應重複計數：OwnedCount=%d Full=%v", cov2.OwnedCount, cov2.Full)
	}
	for _, ref := range cov2.Required {
		if ref.CardID == 30 && (ref.Owned || ref.MatchedID != 0) {
			t.Fatalf("C 不應再匹配已被 A 使用的 B：%+v", ref)
		}
	}

	// 情境 3：直接持有的需求卡不得被其他需求卡的等效匹配搶先消耗。
	ownedDirect := map[int64]db.CheckupCard{10: {CardID: 10, Level: 99}}
	team3 := db.ExtremeTeam{LeaderCardID: 30, MemberIDs: []int64{10}}
	opts3 := RankOptions{
		EquivIDs:  map[int64][]int64{30: {10}},
		CardNames: map[int64]string{30: "C", 10: "A"},
	}
	cov3 := teamCoverageWithOptions(team3, ownedDirect, opts3)
	if cov3.OwnedCount != 1 || cov3.Full {
		t.Fatalf("直接持有的 A 應保留給需求 A：OwnedCount=%d Full=%v", cov3.OwnedCount, cov3.Full)
	}
	for _, ref := range cov3.Required {
		if ref.CardID == 30 && (ref.Owned || ref.MatchedID != 0) {
			t.Fatalf("缺卡 C 不應以 A 的持有卡當等效：%+v", ref)
		}
	}
}
