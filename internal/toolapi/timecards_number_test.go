package toolapi

import (
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func TestTimeCardCodexIDsAreOfficialOrder(t *testing.T) {
	if len(TimeCardCodex) != 68 {
		t.Fatalf("時光牌總數 = %d，want 68", len(TimeCardCodex))
	}
	seen := make(map[int]bool, len(TimeCardCodex))
	for i := range TimeCardCodex {
		tc := TimeCardCodex[i]
		if tc.ID != i+1 {
			t.Errorf("[%d] %s ID = %d，want %d", i, tc.Name, tc.ID, i+1)
		}
		if seen[tc.ID] {
			t.Errorf("重複 ID %d", tc.ID)
		}
		seen[tc.ID] = true
	}
	// 巴哈彙整／回文與使用者確認的編號：#26 名叫征服的遊戲（拉普牌）、#32 龍的馴服者（司牌／迴避牌）、
	// #59 永不落幕的舞台劇（莎士比亞牌，巴哈彙整回文「59莎士比亞牌」）。
	if tc := TimeCardCodex[25]; tc.ID != 26 || tc.Name != "名叫征服的遊戲" {
		t.Fatalf("[26] = #%d %s，want #26 名叫征服的遊戲", tc.ID, tc.Name)
	}
	if tc := TimeCardCodex[31]; tc.ID != 32 || tc.Name != "龍的馴服者" {
		t.Fatalf("[32] = #%d %s，want #32 龍的馴服者", tc.ID, tc.Name)
	}
	if tc := TimeCardCodex[58]; tc.ID != 59 || tc.Name != "永不落幕的舞台劇" {
		t.Fatalf("[59] = #%d %s，want #59 永不落幕的舞台劇", tc.ID, tc.Name)
	}
	if got := TimeCardCodex[25].Nicknames; len(got) != 1 || got[0] != "拉普牌" {
		t.Fatalf("#26 簡稱 = %v，want [拉普牌]", got)
	}
	if got := TimeCardCodex[31].Nicknames; len(got) != 2 || got[0] != "司牌" || got[1] != "迴避牌" {
		t.Fatalf("#32 簡稱 = %v，want [司牌 迴避牌]", got)
	}
	if got := TimeCardCodex[58].Nicknames; len(got) != 1 || got[0] != "莎士比亞牌" {
		t.Fatalf("#59 簡稱 = %v，want [莎士比亞牌]", got)
	}
}

func TestSearchTimeCardsByNumberAndNickname(t *testing.T) {
	cases := []struct {
		query string
		id    int
		name  string
	}{
		{"26", 26, "名叫征服的遊戲"},
		{"26號", 26, "名叫征服的遊戲"},
		{"#26", 26, "名叫征服的遊戲"},
		{"第26號", 26, "名叫征服的遊戲"},
		{"時光牌 26", 26, "名叫征服的遊戲"},
		{"編號 26", 26, "名叫征服的遊戲"},
		{"32", 32, "龍的馴服者"},
		{"32號", 32, "龍的馴服者"},
		{"拉普牌", 26, "名叫征服的遊戲"},
		{"拉普", 26, "名叫征服的遊戲"},
		{"司牌", 32, "龍的馴服者"},
		{"迴避牌", 32, "龍的馴服者"},
		{"莎士比亞牌", 59, "永不落幕的舞台劇"},
		{"26 拉普牌", 26, "名叫征服的遊戲"},
	}
	for _, c := range cases {
		terms := strings.Fields(c.query)
		got := SearchTimeCards(terms, 8)
		if len(got) == 0 {
			t.Errorf("SearchTimeCards(%q) = 空，want #%d %s", c.query, c.id, c.name)
			continue
		}
		if got[0].ID != c.id || got[0].Name != c.name {
			t.Errorf("SearchTimeCards(%q)[0] = #%d %s，want #%d %s", c.query, got[0].ID, got[0].Name, c.id, c.name)
		}
		if c.query == "26" || c.query == "26號" || c.query == "#26" || c.query == "第26號" || c.query == "時光牌 26" || c.query == "編號 26" {
			if len(got) != 1 {
				t.Errorf("SearchTimeCards(%q) 回 %d 筆，指定編號應只回該牌", c.query, len(got))
			}
		}
	}
	for _, q := range []string{"0", "69", "100", "999號"} {
		if got := SearchTimeCards([]string{q}, 8); len(got) != 0 {
			t.Errorf("SearchTimeCards(%q) = %v，want 空", q, got)
		}
	}
	// 效果關鍵字檢索回傳的每張牌都帶正確編號。
	for _, tc := range SearchTimeCards([]string{"迴避"}, 8) {
		if tc.ID < 1 || tc.ID > len(TimeCardCodex) || TimeCardCodex[tc.ID-1].Name != tc.Name {
			t.Errorf("SearchTimeCards(迴避) 回傳 #%d %s，編號與圖鑑不符", tc.ID, tc.Name)
		}
	}
}

func TestSearchChrononHitsUseCodexIDs(t *testing.T) {
	a := New(nil)
	hits, err := a.Search(db.SearchOptions{Query: "26", Kind: "chronon", Limit: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 || hits[0].Kind != "chronon" || hits[0].ID != 26 || hits[0].Name != "名叫征服的遊戲" {
		t.Fatalf("kind=chronon query=26 hits = %+v，want #26 名叫征服的遊戲", hits)
	}
	hits, err = a.Search(db.SearchOptions{Query: "迴避牌", Kind: "chronon", Limit: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) == 0 || hits[0].ID != 32 || hits[0].Name != "龍的馴服者" {
		t.Fatalf("kind=chronon query=迴避牌 hits = %+v，want #32 龍的馴服者 first", hits)
	}
	// 排序後的搜尋結果編號仍須是圖鑑編號（不是結果位置）。
	hits, err = a.Search(db.SearchOptions{Query: "無視起結有序", Kind: "chronon", Limit: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	sawNonFirstID := false
	for _, h := range hits {
		if h.Kind != "chronon" || h.ID < 1 || int(h.ID) > len(TimeCardCodex) || TimeCardCodex[h.ID-1].Name != h.Name {
			t.Fatalf("hit %+v 的 ID 與圖鑑順序不符", h)
		}
		if h.ID != 1 {
			sawNonFirstID = true
		}
	}
	if !sawNonFirstID {
		t.Fatalf("搜尋結果 %+v 應含非 #1 的牌", hits)
	}
}
