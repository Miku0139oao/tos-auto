package toolapi

import (
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func nicknameListContains(nicks []string, want string) bool {
	for _, n := range nicks {
		if n == want {
			return true
		}
	}
	return false
}

func TestSearchTimeCardsWithLearnedNicknames(t *testing.T) {
	learned := map[int][]string{
		32: {"司刻牌", "司牌"}, // 司牌與靜態策展重複 → 只保留一份
		59: {"司牌"},        // 策展清單的司牌屬於 #32 → 這筆學習結果被忽略
		62: {"曼陀羅牌", "曼牌"},
		54: {"普羅牌", "火種牌"},
		47: {"阿圖姆牌", "ATM牌"},
	}
	// 未併入學到的簡稱時，靜態策展清單照舊（純函式不含 DB 學習結果）。
	if got := SearchTimeCards([]string{"曼陀羅牌"}, 8); len(got) != 0 {
		t.Fatalf("SearchTimeCards(曼陀羅牌) 應無命中（尚未併入學習清單），got %+v", got)
	}

	// 學到的簡稱可命中正確編號，回傳的 Nicknames 是策展＋學習合併後清單。
	got := SearchTimeCardsWithNicknames([]string{"曼陀羅牌"}, 8, learned)
	if len(got) == 0 || got[0].ID != 62 || got[0].Name != "窺探心界" {
		t.Fatalf("曼陀羅牌 → %+v，want #62 窺探心界", got)
	}
	if !nicknameListContains(got[0].Nicknames, "曼陀羅牌") || !nicknameListContains(got[0].Nicknames, "曼牌") {
		t.Errorf("#62 Nicknames = %v，應含學到的 曼陀羅牌／曼牌", got[0].Nicknames)
	}

	// 學到「曼牌」也要能直接檢索到 #62。
	if got := SearchTimeCardsWithNicknames([]string{"曼牌"}, 8, learned); len(got) == 0 || got[0].ID != 62 {
		t.Fatalf("曼牌 → %+v，want #62", got)
	}
	for _, q := range []string{"普羅牌", "火種牌"} {
		got := SearchTimeCardsWithNicknames([]string{q}, 8, learned)
		if len(got) == 0 || got[0].ID != 54 {
			t.Errorf("%s → %+v，want #54 未來的火種", q, got)
		}
	}
	for _, q := range []string{"阿圖姆牌", "ATM牌"} {
		got := SearchTimeCardsWithNicknames([]string{q}, 8, learned)
		if len(got) == 0 || got[0].ID != 47 {
			t.Errorf("%s → %+v，want #47 面對未知的勇氣", q, got)
		}
	}

	// 策展優先：學到的「司牌→#59」不得覆蓋靜態的「司牌→#32」。
	got = SearchTimeCardsWithNicknames([]string{"司牌"}, 8, learned)
	if len(got) == 0 || got[0].ID != 32 {
		t.Fatalf("司牌 → %+v，want #32 龍的馴服者（策展覆寫優先）", got)
	}
	for _, tc := range got {
		if tc.ID == 59 {
			t.Errorf("司牌不應命中 #59（學到的衝突對應應被忽略）：%+v", tc)
		}
	}
	// 同卡的重複簡稱只列一次，且策展項目排在前面。
	got = SearchTimeCardsWithNicknames([]string{"司刻牌"}, 8, learned)
	if len(got) == 0 || got[0].ID != 32 {
		t.Fatalf("司刻牌 → %+v，want #32", got)
	}
	if nicks := got[0].Nicknames; len(nicks) != 3 || nicks[0] != "司牌" || nicks[1] != "迴避牌" || nicks[2] != "司刻牌" {
		t.Errorf("#32 Nicknames = %v，want [司牌 迴避牌 司刻牌]", nicks)
	}
	// 指向不存在編號（>68）的學習清單不影響運作。
	got = SearchTimeCardsWithNicknames([]string{"莎士比亞牌"}, 8, map[int][]string{99: {"莎士比亞牌"}})
	if len(got) == 0 || got[0].ID != 59 {
		t.Fatalf("莎士比亞牌 → %+v，want #59（靜態策展不受影響）", got)
	}

	// 學到的簡稱只認完全比對：查卡片「司路域」「阿圖姆」不可因學到簡稱含該子字串而冒出時光牌。
	nickLearned := map[int][]string{
		57: {"司路域拿破崙搞基牌"},
		47: {"阿圖姆牌"},
	}
	for _, q := range []string{"司路域", "阿圖姆"} {
		if got := SearchTimeCardsWithNicknames([]string{q}, 8, nickLearned); len(got) != 0 {
			t.Errorf("查卡片名 %s 不應命中學到的時光牌簡稱：%+v", q, got)
		}
	}
	if got := SearchTimeCardsWithNicknames([]string{"阿圖姆牌"}, 8, nickLearned); len(got) == 0 || got[0].ID != 47 {
		t.Errorf("完全比對學到的 阿圖姆牌 → %+v，want #47", got)
	}
	// 人工策展簡稱仍保留子字串寬鬆比對（查「莎士」命中莎士比亞牌 #59）。
	if got := SearchTimeCardsWithNicknames([]string{"莎士"}, 8, nil); len(got) == 0 || got[0].ID != 59 {
		t.Errorf("策展簡稱子字串 莎士 → %+v，want #59", got)
	}

	// 正規化：空白變體不重複列出，且衝突時仍以策展歸屬為準。
	normLearned := map[int][]string{
		32: {" 司牌 ", "司刻牌"},
		59: {"司 牌"},
	}
	got = SearchTimeCardsWithNicknames([]string{"司牌"}, 8, normLearned)
	if len(got) == 0 || got[0].ID != 32 {
		t.Fatalf("司牌（含空白變體）→ %+v，want #32", got)
	}
	if nicks := got[0].Nicknames; len(nicks) != 3 || nicks[0] != "司牌" || nicks[1] != "迴避牌" || nicks[2] != "司刻牌" {
		t.Errorf("#32 Nicknames = %v，want [司牌 迴避牌 司刻牌]（空白變體不得重複）", nicks)
	}
	for _, tc := range got {
		if tc.ID == 59 {
			t.Errorf("「司 牌」變體應正規化為策展 #32，不可讓 #59 的學習對應生效：%+v", tc)
		}
	}
}

func TestAPIUsesLearnedTimeCardNicknames(t *testing.T) {
	a := testAPI(t)
	if _, err := a.DB.ReplaceTimeCardNicknames([]db.TimeCardNickname{
		{Nickname: "曼陀羅牌", CardID: 62, Score: 21, Support: 15, Samples: []string{"62號曼陀羅牌"}},
		{Nickname: "司刻牌", CardID: 32, Score: 153, Support: 95},
		{Nickname: "普羅牌", CardID: 54, Score: 47, Support: 35},
	}, ""); err != nil {
		t.Fatalf("寫入簡稱表: %v", err)
	}

	// 指定 kind=chronon 的檢索：DB 學到的簡稱可命中（含尚未靜態策展的）。
	for q, want := range map[string]int{"曼陀羅牌": 62, "司刻牌": 32, "普羅牌": 54, "莎士比亞牌": 59} {
		hits, err := a.Search(db.SearchOptions{Query: q, Kind: "chronon", Limit: 5})
		if err != nil {
			t.Fatalf("Search(%s, chronon): %v", q, err)
		}
		found := false
		for _, h := range hits {
			if h.Kind == "chronon" && h.ID == int64(want) {
				found = true
			}
		}
		if !found {
			t.Errorf("Search(%s, chronon) 未命中 #%d：%+v", q, want, hits)
		}
	}

	// 全類檢索（kind 空）也要附上學到的時光牌。
	hits, err := a.Search(db.SearchOptions{Query: "曼陀羅牌", Limit: 10})
	if err != nil {
		t.Fatalf("Search(全類): %v", err)
	}
	foundChronon := false
	for _, h := range hits {
		if h.Kind == "chronon" && h.ID == 62 {
			foundChronon = true
		}
	}
	if !foundChronon {
		t.Errorf("全類 Search(曼陀羅牌) 應含 chronon #62：%+v", hits)
	}

	// 沒有 DB（nil）時仍可用靜態策展簡稱，不會 panic。
	bare := New(nil)
	got := bare.searchTimeCards([]string{"莎士比亞牌"}, 8)
	if len(got) == 0 || got[0].ID != 59 {
		t.Fatalf("nil DB searchTimeCards(莎士比亞牌) = %+v，want #59", got)
	}
	if learned := bare.learnedTimeCardNicknames(); learned != nil {
		t.Fatalf("nil DB 應回 nil map，got %v", learned)
	}
}

func timeCardsHasID(list []TimeCard, id int) bool {
	for _, tc := range list {
		if tc.ID == id {
			return true
		}
	}
	return false
}

func timeCardsHasNickname(list []TimeCard, id int, nick string) bool {
	for _, tc := range list {
		if tc.ID == id && nicknameListContains(tc.Nicknames, nick) {
			return true
		}
	}
	return false
}

// 驗證其他查詢端點（tos_counters、tos_get_card）也併入 DB 學到的簡稱，
// 而且學到簡稱含真實卡名子字串時不會誤觸時光牌。
func TestAPILearnedNicknamesAcrossEndpoints(t *testing.T) {
	a := testAPI(t)
	if _, err := a.DB.ReplaceTimeCardNicknames([]db.TimeCardNickname{
		{Nickname: "司路域拿破崙搞基牌", CardID: 57, Score: 8, Support: 4},
		{Nickname: "曼陀羅牌", CardID: 62, Score: 21, Support: 15},
		{Nickname: "琴音牌", CardID: 15, Score: 9, Support: 3},
	}, ""); err != nil {
		t.Fatalf("寫入簡稱表: %v", err)
	}

	// Counters：查真實卡片名（司路域）不可冒出學到簡稱含該子字串的 #57。
	cv, err := a.Counters("司路域", 5)
	if err != nil {
		t.Fatalf("Counters(司路域): %v", err)
	}
	if timeCardsHasID(cv.TimeCards, 57) {
		t.Errorf("Counters(司路域) 不應回傳 #57（學到簡稱僅完全比對）：%+v", cv.TimeCards)
	}
	for _, m := range cv.Matches {
		if timeCardsHasID(m.TimeCardCounters, 57) {
			t.Errorf("Counters(司路域) match 不應含 #57：%+v", m.TimeCardCounters)
		}
	}
	// Counters：查學到的簡稱本身要命中 #62，且回傳簡稱清單含它。
	cv, err = a.Counters("曼陀羅牌", 5)
	if err != nil {
		t.Fatalf("Counters(曼陀羅牌): %v", err)
	}
	if !timeCardsHasID(cv.TimeCards, 62) {
		t.Errorf("Counters(曼陀羅牌) 未含 #62：%+v", cv.TimeCards)
	}
	if !timeCardsHasNickname(cv.TimeCards, 62, "曼陀羅牌") {
		t.Errorf("Counters(曼陀羅牌) #62 Nicknames 應含學到的曼陀羅牌：%+v", cv.TimeCards)
	}

	// Card：#15 婉轉琴音的效果條件「自身為獸類成員」契合獸類卡，且 Nicknames 併入學到的 琴音牌。
	if _, err := a.DB.SQL().Exec(`INSERT INTO cards(id, name, attr, race, star, active_skill, leader_skill, enemy_skill)
		VALUES (7001, '測試獸卡', '火', '獸類', 6, '', '', '')`); err != nil {
		t.Fatalf("插入測試卡片: %v", err)
	}
	card, err := a.Card("7001")
	if err != nil {
		t.Fatalf("Card(7001): %v", err)
	}
	if !timeCardsHasID(card.TimeCards, 15) {
		t.Errorf("Card(7001).TimeCards 未含 #15：%+v", card.TimeCards)
	}
	if !timeCardsHasNickname(card.TimeCards, 15, "琴音牌") {
		t.Errorf("Card(7001) #15 Nicknames 應含學到的 琴音牌：%+v", card.TimeCards)
	}
}
