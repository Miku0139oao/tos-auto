package toolapi

// code review 修正（F44–F50）的回歸測試。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
)

// F44：主結果未滿 limit 時，卡片編號展開結果應補滿剩餘名額，
// 不得被 reserve（limit/4、最多 5；limit<=3 時為 0）硬截斷。
func TestForumSearchExpansionFillsRemainingLimit(t *testing.T) {
	a := testAPI(t)
	if _, err := a.DB.SQL().Exec(`INSERT INTO cards(id, name) VALUES(11201, '司波深雪')`); err != nil {
		t.Fatal(err)
	}
	// 8 篇彙整串只在回文寫卡片編號，主查詢「深雪」完全 0 命中。
	for i := int64(1); i <= 8; i++ {
		id := 9000 + i
		if err := a.DB.UpsertForumThread(&db.ForumThread{
			ThreadID: id, Title: fmt.Sprintf("【討論】關卡通關彙整 %d", i), Type: "討論",
			Body: "彙整串收錄規則。",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := a.DB.UpsertForumReplies(id, []db.ForumReply{
			{Floor: 48, Author: "tester", Body: "11201/54/1 排行"},
		}, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, limit := range []int{10, 3, 20} {
		hits, expanded, err := a.ForumSearch("深雪", "", limit)
		if err != nil {
			t.Fatalf("ForumSearch(limit=%d): %v", limit, err)
		}
		if len(expanded) != 1 || expanded[0].ID != 11201 {
			t.Fatalf("limit=%d expanded = %+v", limit, expanded)
		}
		want := 8
		if limit < want {
			want = limit
		}
		if len(hits) != want {
			t.Errorf("limit=%d 主查詢 0 命中時展開結果應補滿至 %d，實得 %d", limit, want, len(hits))
		}
	}

	// 主結果部分命中（3 筆）時，展開結果補滿剩餘的 7 個名額（總數 10）。
	for i := int64(1); i <= 3; i++ {
		if err := a.DB.UpsertForumThread(&db.ForumThread{
			ThreadID: 9100 + i, Title: fmt.Sprintf("深雪攻略 %d", i), Type: "攻略",
			Body: "司波深雪的配置心得。",
		}); err != nil {
			t.Fatal(err)
		}
	}
	hits, _, err := a.ForumSearch("深雪", "", 10)
	if err != nil {
		t.Fatalf("ForumSearch(部分命中): %v", err)
	}
	if len(hits) != 10 {
		t.Errorf("主結果 3 筆＋展開結果應補滿 limit=10，實得 %d", len(hits))
	}
	expandedHits := 0
	for _, h := range hits {
		if h.ThreadID >= 9001 && h.ThreadID <= 9008 {
			expandedHits++
		}
	}
	if expandedHits != 7 {
		t.Errorf("應有 7 筆展開結果，實得 %d（hits=%+v）", expandedHits, hits)
	}
}

// F45：社群慣用的「#7157」寫法應能命中 FeverID 7157（破影魔刀）。
func TestSearchDragonwareHashFeverID(t *testing.T) {
	base := SearchDragonware([]string{"7157"}, 5)
	if len(base) == 0 || base[0].Name != "破影魔刀" {
		t.Fatalf("SearchDragonware(7157) 應命中破影魔刀，實得 %v", base)
	}
	for _, q := range []string{"#7157", "＃7157"} {
		got := SearchDragonware([]string{q}, 5)
		if len(got) == 0 || got[0].Name != "破影魔刀" {
			t.Errorf("SearchDragonware(%q) 應命中破影魔刀，實得 %d 筆：%v", q, len(got), got)
		}
	}
	if dws := DragonwareCounterMatches([]string{"#7157"}, 4); len(dws) == 0 || dws[0].Name != "破影魔刀" {
		t.Errorf("DragonwareCounterMatches(#7157) 應命中破影魔刀，實得 %v", dws)
	}
}

// F46：抓到 HTTP 200 但非可嵌入圖片（WebP／HTML）時應寫入 .fail 負向快取，
// 24 小時內不重抓；外層 ctx 取消時則不寫。
func TestPortraitNonImageWritesNegativeCache(t *testing.T) {
	a := testAPI(t)
	calls := 0
	a.Portrait = func(ctx context.Context, cardID int) ([]byte, string, error) {
		calls++
		return []byte("RIFF\x24\x00\x00\x00WEBPVP8 fake"), "image/webp", nil
	}
	dir := t.TempDir()
	failPath := filepath.Join(dir, ".cache", "card-077.fail")
	if _, ok := a.portraitDataURI(context.Background(), 77, dir, false); ok {
		t.Fatal("WebP 不應回 data URI")
	}
	if calls != 1 {
		t.Fatalf("首次失敗 calls = %d，預期 1", calls)
	}
	if _, err := os.Stat(failPath); err != nil {
		t.Fatalf("非圖片回應應留下 .fail 負向快取：%v", err)
	}
	if _, ok := a.portraitDataURI(context.Background(), 77, dir, false); ok {
		t.Fatal("負向快取期間不應回 data URI")
	}
	if calls != 1 {
		t.Fatalf("負向快取期間不應重抓：calls = %d，預期仍為 1", calls)
	}

	// 外層 ctx 已取消時，即使拿到非圖片內容也不得記為失敗。
	a.Portrait = func(ctx context.Context, cardID int) ([]byte, string, error) {
		return []byte("<html>not image</html>"), "text/html", nil
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	dir2 := t.TempDir()
	if _, ok := a.portraitDataURI(canceled, 78, dir2, false); ok {
		t.Fatal("HTML 回應不應回 data URI")
	}
	if _, err := os.Stat(filepath.Join(dir2, ".cache", "card-078.fail")); !os.IsNotExist(err) {
		t.Errorf("ctx 取消不應寫負向快取：err=%v", err)
	}
}

// F47：更新既有筆記不可跳過總量配額；總量以 UTF-8 位元組計（中文字不可少算成字元數）。
func TestRememberNoteUpdateAndByteQuota(t *testing.T) {
	a := testAPI(t).ForUser(21, &Limits{MaxNotes: 1, MaxNoteChars: 4000, MaxNoteBytes: 30})
	id1, err := a.RememberNote(db.AgentNote{Kind: "隊伍", Text: strings.Repeat("測", 6)}) // 18 bytes
	if err != nil {
		t.Fatalf("新增第一則: %v", err)
	}
	if _, err := a.RememberNote(db.AgentNote{Kind: "隊伍", Text: "第二則"}); err == nil {
		t.Fatal("超過則數上限應被拒絕")
	}
	// 更新既有筆記至 30 bytes：雖然則數已達 MaxNotes，更新不佔新名額，應允許。
	if _, err := a.RememberNote(db.AgentNote{ID: id1, Kind: "隊伍", Text: strings.Repeat("測", 10)}); err != nil {
		t.Fatalf("更新既有筆記至總量上限內應允許：%v", err)
	}
	// 更新既有筆記至 33 bytes（超過 MaxNoteBytes=30）：必須拒絕（舊版只在新增時檢查）。
	if _, err := a.RememberNote(db.AgentNote{ID: id1, Kind: "隊伍", Text: strings.Repeat("測", 11)}); err == nil {
		t.Fatal("更新既有筆記超過總量上限應被拒絕")
	}

	// 位元組計量：3 則各 13 bytes 的筆記在 MaxNoteBytes=30 下第 3 則應被拒絕
	// （舊版用 SQLite LENGTH 字元數 5+5+13=23 <= 30 會放行，實際存入 39 bytes）。
	b := testAPI(t).ForUser(22, &Limits{MaxNotes: 100, MaxNoteChars: 4000, MaxNoteBytes: 30})
	for i := 0; i < 2; i++ {
		if _, err := b.RememberNote(db.AgentNote{Text: fmt.Sprintf("測試測試%d", i)}); err != nil {
			t.Fatalf("第 %d 則（位元組上限內）: %v", i+1, err)
		}
	}
	if _, err := b.RememberNote(db.AgentNote{Text: "測試測試2"}); err == nil {
		t.Fatal("以字元數計會被放行的第 3 則（總量 39 bytes > 30）應被拒絕")
	}
}

// F48：多圖示敵技的 Briefing.GimmickIcons 應取整組圖示（raw icon、icon2…），
// 不是只有 Icon 欄單一檔名。
func TestStageBriefingGimmickIconsFromRawIcon2(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{{
		Name: "多圖示敵技", Kind: "enemy", SrcID: "50", Family: "拼圖盾",
		Effect: "只限指定形狀消除", Tags: []string{"puzzle-shield"},
		Icon: "SI121.png", Raw: `{"name":"多圖示敵技","icon":"SI121.png","icon2":"ESE008.png"}`,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertStages([]model.Stage{{
		Page: "測試", Name: "多圖示 地獄級", Category: "地獄級",
		Waves: []model.Wave{{
			Idx: 1, Round: "1", EnemyName: "守衛",
			ESIDs: []string{"50"}, ESNames: []string{"多圖示敵技"},
		}},
	}}); err != nil {
		t.Fatal(err)
	}
	views, err := a.Stage("多圖示 地獄級", 5)
	if err != nil || len(views) == 0 {
		t.Fatalf("Stage 查詢失敗：%v", err)
	}
	br := views[0].Briefing
	if br == nil {
		t.Fatal("應有 Briefing")
	}
	found := false
	for _, icons := range br.GimmickIcons {
		if len(icons) == 2 && icons[0] == "SI121.png" && icons[1] == "ESE008.png" {
			found = true
		}
	}
	if !found {
		t.Errorf("GimmickIcons 應為整組 [SI121.png ESE008.png]，實得 %v", br.GimmickIcons)
	}
	skills := views[0].Waves[0].Skills
	if len(skills) != 1 || strings.Join(skills[0].Icons, ",") != "SI121.png,ESE008.png" {
		t.Errorf("WaveView skills Icons = %+v", skills)
	}
}

// F49：別名展開後的多詞查詢仍受 limit 上限約束（主查詢詞結果優先）。
func TestEnemySkillsExpandedRespectsLimit(t *testing.T) {
	a := testAPI(t)
	// 「強化突破」展開為 3 詞：強化突破、強化盾、強化符石盾；每詞各 4 筆敵技。
	var skills []model.Skill
	for i := 0; i < 4; i++ {
		skills = append(skills,
			model.Skill{Name: fmt.Sprintf("強化突破敵技%d", i), Kind: "enemy", SrcID: fmt.Sprintf("%d", 100+i), Effect: "受到強化突破限制"},
			model.Skill{Name: fmt.Sprintf("強化盾敵技%d", i), Kind: "enemy", SrcID: fmt.Sprintf("%d", 200+i), Effect: "受到強化盾限制"},
			model.Skill{Name: fmt.Sprintf("強化符石盾敵技%d", i), Kind: "enemy", SrcID: fmt.Sprintf("%d", 300+i), Effect: "受到強化符石盾限制"},
		)
	}
	if err := a.DB.UpsertSkills(skills); err != nil {
		t.Fatal(err)
	}
	got, err := a.EnemySkills("強化突破", "", 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 6 {
		t.Errorf("EnemySkills(強化突破, limit=6) 回 %d 筆，應為 6（展開 3 詞不得放大到 12 筆）", len(got))
	}
	if len(got) > 0 && !strings.Contains(got[0].Name, "強化突破") {
		t.Errorf("主查詢詞結果應優先，got[0] = %q", got[0].Name)
	}
}

// F50：Counters 的 limit 超過上限 50 應夾到 50，而非退回預設 10。
func TestCountersClampsHighLimit(t *testing.T) {
	a := testAPI(t)
	// 以 12 個自訂敵技標籤取代內建 taxonomy，讓命中數介於 10 與 50 之間。
	if _, err := a.DB.SQL().Exec(`DELETE FROM tags`); err != nil {
		t.Fatal(err)
	}
	tags := make([]model.Tag, 0, 12)
	for i := 1; i <= 12; i++ {
		tags = append(tags, model.Tag{
			Slug: fmt.Sprintf("test-shield-%02d", i),
			Name: fmt.Sprintf("測試盾%02d", i),
			Kind: "enemy",
		})
	}
	if err := a.DB.UpsertTags(tags); err != nil {
		t.Fatal(err)
	}
	cv60, err := a.Counters("盾", 60)
	if err != nil {
		t.Fatal(err)
	}
	if len(cv60.Matches) != 12 {
		t.Errorf("Counters(盾, 60) 應夾到上限 50 並取回全部 12 筆，實得 %d", len(cv60.Matches))
	}
	cv50, err := a.Counters("盾", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(cv50.Matches) != len(cv60.Matches) {
		t.Errorf("limit=50 與 limit=60 應同樣夾到 50：%d vs %d", len(cv50.Matches), len(cv60.Matches))
	}
	cv0, err := a.Counters("盾", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(cv0.Matches) != 10 {
		t.Errorf("Counters(盾, 0) 應維持預設 10 筆，實得 %d", len(cv0.Matches))
	}
}
