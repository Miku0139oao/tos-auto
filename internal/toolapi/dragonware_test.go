package toolapi

// 龍刻／龍刻武裝圖鑑與第 68 張時光牌《永生的盡頭》的檢索實測。

import (
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
)

// namesOf 取出卡名清單，方便比對。
func namesOf(cards []TimeCard) []string {
	out := make([]string, len(cards))
	for i, c := range cards {
		out[i] = c.Name
	}
	return out
}

func containsName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func TestTimeCardYongshengDijintou(t *testing.T) {
	var card *TimeCard
	for i := range TimeCardCodex {
		if TimeCardCodex[i].Name == "永生的盡頭" {
			card = &TimeCardCodex[i]
			break
		}
	}
	if card == nil {
		t.Fatal("TimeCardCodex 缺少《永生的盡頭》")
	}
	if len(TimeCardCodex) != 68 {
		t.Fatalf("時光牌總數 = %d，want 68", len(TimeCardCodex))
	}
	if card.Star != 2 || card.FPCost != 2 || card.FPMax != 6 {
		t.Fatalf("星數／FP 錯誤: %+v", *card)
	}
	if !strings.Contains(card.Instant, "EP +3") || !strings.Contains(card.Turn, "迴避") {
		t.Fatalf("效果原文錯誤: %+v", *card)
	}

	// 牌名精準查詢。
	got := SearchTimeCards([]string{"永生的盡頭"}, 5)
	if len(got) == 0 || got[0].Name != "永生的盡頭" {
		t.Fatalf("以牌名查詢失敗: %v", namesOf(got))
	}

	// 效果字眼：迴避。
	if names := namesOf(SearchTimeCards([]string{"迴避"}, 30)); !containsName(names, "永生的盡頭") {
		t.Fatalf("以「迴避」查詢未命中: %v", names)
	}

	// 效果字眼：神族 EP +3（工具層會把使用者輸入拆成多個 term）。
	if names := namesOf(SearchTimeCards(strings.Fields("神族 EP +3"), 30)); !containsName(names, "永生的盡頭") {
		t.Fatalf("以「神族 EP +3」查詢未命中: %v", names)
	}

	// 神族成員條件查詢（TimeCardsForCard 走同一條路）。
	if names := namesOf(SearchTimeCards([]string{"自身為神族成員"}, 30)); !containsName(names, "永生的盡頭") {
		t.Fatalf("以「自身為神族成員」查詢未命中: %v", names)
	}
}

func TestDragonwareByFeverID(t *testing.T) {
	cases := []struct {
		id   int64
		name string
		form string
		kind string
	}{
		{7157, "破影魔刀", "龍紋", "armed"},
		{7618, "永生金果", "龍紋", "armed"},
		{5887, "反靈結晶", "龍紋", "armed"},
		{3031, "水刀", "龍紋", "armed"},
		{1, "虛之狂暴", "龍紋", "normal"},
	}
	for _, c := range cases {
		entry, form, ok := DragonwareByFeverID(c.id)
		if !ok {
			t.Errorf("#%d 查無資料", c.id)
			continue
		}
		if entry.Name != c.name || form != c.form || entry.Kind != c.kind {
			t.Errorf("#%d = (%s, %s, %s)，want (%s, %s, %s)",
				c.id, entry.Name, form, entry.Kind, c.name, c.form, c.kind)
			continue
		}
		t.Logf("#%d → %s（%s・%s）", c.id, entry.Name, form, entry.KindLabel())
	}
	if _, _, ok := DragonwareByFeverID(-1); ok {
		t.Error("不存在的 FeverID 應回傳 ok=false")
	}
}

func TestDragonwareIndexUnique(t *testing.T) {
	seen := make(map[int64]string, len(DragonwareCodex)*4)
	for _, e := range DragonwareCodex {
		for form, id := range e.Modes {
			if prev, dup := seen[id]; dup {
				t.Errorf("FeverID #%d 重複：%s 與 %s（%s）", id, prev, e.Name, form)
			}
			seen[id] = e.Name
		}
	}
}

func TestSearchDragonware(t *testing.T) {
	// 牌名。
	got := SearchDragonware([]string{"破影魔刀"}, 5)
	if len(got) == 0 || got[0].Name != "破影魔刀" {
		t.Fatalf("以「破影魔刀」查詢失敗: %v", got)
	}

	// FeverID。
	got = SearchDragonware([]string{"5887"}, 5)
	if len(got) == 0 || got[0].Name != "反靈結晶" {
		t.Fatalf("以 FeverID #5887 查詢失敗: %v", got)
	}

	// 效果字眼：無視五屬盾。
	got = SearchDragonware([]string{"無視五屬盾"}, 300)
	found := false
	for _, e := range got {
		if e.Name == "風火輪" {
			found = true
		}
	}
	if !found {
		t.Fatalf("以「無視五屬盾」查詢未命中風火輪: %v", got)
	}

	// 效果字眼：CD 減少。
	got = SearchDragonware([]string{"CD 減少"}, 300)
	if len(got) == 0 {
		t.Fatal("以「CD 減少」查詢無結果")
	}
	hit := false
	for _, e := range got {
		for _, d := range e.ArmedDesc {
			if strings.Contains(d, "CD 減少") {
				hit = true
			}
		}
	}
	if !hit {
		t.Fatalf("以「CD 減少」查詢未命中武裝常駐效果: %v", got)
	}

	// 可裝備卡片 ID。
	got = SearchDragonware([]string{"11340"}, 10)
	if len(got) == 0 || got[0].Name != "反靈結晶" {
		t.Fatalf("以卡片 ID 11340 查詢失敗: %v", got)
	}

	// 列出全部。
	all := SearchDragonware([]string{"龍刻"}, 5000)
	if len(all) != len(DragonwareCodex) {
		t.Fatalf("「龍刻」列出 %d 筆，want %d", len(all), len(DragonwareCodex))
	}
	armed := 0
	for _, e := range DragonwareCodex {
		if e.Kind == "armed" {
			armed++
		}
	}
	t.Logf("龍刻總筆數 %d（武裝 %d、一般 %d）", len(DragonwareCodex), armed, len(DragonwareCodex)-armed)
	if top := SearchDragonware([]string{"破影魔刀"}, 1); len(top) == 1 {
		t.Logf("查「破影魔刀」→ %s", top[0].Summary())
	}
}

func TestDragonwareSummary(t *testing.T) {
	entry, form, ok := DragonwareByFeverID(3031)
	if !ok {
		t.Fatal("#3031 查無資料")
	}
	if form != "龍紋" {
		t.Fatalf("form = %q", form)
	}
	s := entry.Summary()
	for _, want := range []string{"龍刻武裝", "水刀", "2★", "龍紋#3031", "三圍", "攻 +10", "脈動", "武裝"} {
		if !strings.Contains(s, want) {
			t.Errorf("Summary 缺少 %q: %s", want, s)
		}
	}

	normal, _, ok := DragonwareByFeverID(1)
	if !ok {
		t.Fatal("#1 查無資料")
	}
	if s := normal.Summary(); !strings.Contains(s, "龍刻｜") {
		t.Errorf("一般龍刻 Summary 格式錯誤: %s", s)
	}
}

func TestDragonwareWiringSearchCountersCard(t *testing.T) {
	if dws := DragonwareCounterMatches([]string{"龍刻", "反制"}, 4); len(dws) != 0 {
		t.Fatalf("泛用停用詞不應展開全表：%v", len(dws))
	}
	if dws := DragonwareForCard(11340, []db.DragonwareHint{{FeverID: 7157}}); len(dws) < 2 {
		t.Fatalf("DragonwareForCard 應合併 PreferredDragonware 與 Monsters，得到 %d 筆", len(dws))
	}

	api := testAPI(t)
	if err := api.DB.UpsertSkills([]model.Skill{
		{Name: "變身前技", Kind: "active", Subtype: "skill", Effect: "攻擊力 2 倍", MaxCD: 8, MinCD: 4, Refs: `["11340"]`},
		{Name: "變身後技", Kind: "active", Subtype: "skill", Effect: "解除「五屬盾」並無視「拼圖盾」", MaxCD: 6, MinCD: 3, Refs: `["11341"]`},
	}); err != nil {
		t.Fatal(err)
	}
	if err := api.DB.UpsertCards([]model.Card{
		{ID: 11340, Name: "測試專屬卡", Attr: "光", Race: "神族", Star: 7, ActiveSkill: "變身前技", TransformTo: 11341},
		{ID: 11341, Name: "測試變身後", Attr: "光", Race: "神族", Star: 7, ActiveSkill: "變身後技"},
	}); err != nil {
		t.Fatal(err)
	}

	cv, err := api.Card("11340")
	if err != nil {
		t.Fatal(err)
	}
	if len(cv.Dragonware) == 0 || cv.Dragonware[0].Name != "反靈結晶" {
		t.Fatalf("Card(11340) 未帶出專屬龍刻反靈結晶：%#v", cv.Dragonware)
	}
	if len(cv.TransformedSkills) == 0 || cv.TransformedSkills[0].Name != "變身後技" {
		t.Fatalf("Card(11340) 未帶出變身後技能：%#v", cv.TransformedSkills)
	}

	hits, err := api.Search(db.SearchOptions{Query: "破影魔刀", Kind: "dragonware", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || hits[0].Kind != "dragoncore" || hits[0].Name != "破影魔刀" {
		t.Fatalf("Search(dragonware) 失敗：%#v", hits)
	}

	allHits, err := api.Search(db.SearchOptions{Query: "破影魔刀", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(allHits) == 0 || allHits[0].Kind != "dragoncore" {
		t.Fatalf("Search(全類) 未附上龍刻武裝：%#v", allHits)
	}

	ctr, err := api.Counters("五屬盾", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(ctr.Matches) == 0 || len(ctr.Matches[0].DragonwareCounters) == 0 {
		t.Fatalf("Counters(五屬盾) 應附上 DragonwareCounters：%#v", ctr)
	}
}
