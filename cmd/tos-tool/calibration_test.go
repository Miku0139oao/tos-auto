package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/checkup"
	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

func TestMCPCheckupProfileFiltersAndRankEquivalence(t *testing.T) {
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.UpsertCards([]model.Card{
		{ID: 9001, Name: "高星占格", Attr: "火", Race: "神族", Star: 8, MaxLevel: 99},
		{ID: 11201, Name: "司波深雪", Attr: "水", Race: "人類", Star: 6, MaxLevel: 99, Tags: []string{"ignore-cross-shield", "delay"}},
		{ID: 126, Name: "聖果之伊登", Attr: "光", Race: "神族", Star: 4, MaxLevel: 99, EvoTo: 127},
		{ID: 127, Name: "永生之伊登", Attr: "光", Race: "神族", Star: 5, MaxLevel: 99, EvoFrom: 126},
		{ID: 5001, Name: "缺卡範本", Attr: "木", Race: "妖精類", Star: 7, MaxLevel: 99, Tags: []string{"ignore-cross-shield"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.SQL().Exec(`INSERT INTO stages(id, page, name, category, open_record) VALUES (9100, 'p', '測試極限', '', '[]')`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.SQL().Exec(`INSERT INTO extreme_teams(stage_id, leader_card_id, member_ids) VALUES (9100, 127, '[5001]')`); err != nil {
		t.Fatal(err)
	}
	if err := w.SaveCheckupProfile(&db.CheckupPlayer{UID: 777, Nickname: "Test"}, []db.CheckupCard{
		{CardID: 9001, Level: 99},
		{CardID: 126, Level: 99},
		{CardID: 11201, Level: 99},
	}, nil, "{}"); err != nil {
		t.Fatal(err)
	}
	res1, err := w.SeedBaselineNotes()
	if err != nil || res1.Total == 0 || res1.Written != res1.Total {
		t.Fatalf("首次 SeedBaselineNotes 失敗：%#v err=%v", res1, err)
	}
	res2, err := w.SeedBaselineNotes()
	if err != nil || res2.Written != res2.Total {
		t.Fatalf("重複 SeedBaselineNotes 失敗：%#v err=%v", res2, err)
	}
	w.Close()

	tools := mcpTools(api)

	// 1) tos_checkup_profile 依屬性＋標籤精準找出 6★ 司波深雪（不會被 limit=1 高星卡擠掉）
	profTool := findTool(tools, "tos_checkup_profile")
	out, err := profTool.Handler(map[string]any{
		"uid":   float64(777),
		"attr":  "水",
		"tag":   "ignore-cross-shield",
		"limit": float64(5),
	})
	if err != nil {
		t.Fatalf("tos_checkup_profile filter: %v", err)
	}
	m := out.(map[string]any)
	if m["matched_count"] != 1 || m["shown"] != 1 {
		t.Fatalf("過濾計數異常：%#v", m)
	}
	cards := m["cards"].([]db.CheckupCard)
	if len(cards) != 1 || cards[0].CardID != 11201 {
		t.Fatalf("應命中 6★ 司波深雪 #11201，實際 %#v", cards)
	}

	// 2) tos_checkup_rank 透過進化鏈等效（126→127）滿足隊長需求，並為缺卡 5001 推薦同標籤替代卡 11201
	rankTool := findTool(tools, "tos_checkup_rank")
	rout, err := rankTool.Handler(map[string]any{"stage": "9100", "uid": float64(777), "top": float64(2)})
	if err != nil {
		t.Fatalf("tos_checkup_rank: %v", err)
	}
	rm := rout.(map[string]any)
	lacking := rm["lacking"].([]checkup.LeaderCoverage)
	if len(lacking) != 1 || len(lacking[0].Teams) != 1 {
		t.Fatalf("lacking 結構異常：%#v", rm)
	}
	req := lacking[0].Teams[0].Required
	if len(req) != 2 || !req[0].Owned || req[0].MatchedID != 126 || req[0].MatchKind != "equiv" {
		t.Fatalf("進化等效卡應標記 127→126 equiv：%#v", req)
	}
	if len(req[1].Substitutes) == 0 || req[1].Substitutes[0].CardID != 11201 {
		t.Fatalf("缺卡 5001 應推薦同功能標籤替代卡 11201：%#v", req[1])
	}

	// 3) tos_search kind=chronon 檢索時光牌
	searchTool := findTool(tools, "tos_search")
	sout, err := searchTool.Handler(map[string]any{"query": "起結有序", "kind": "chronon", "limit": float64(5)})
	if err != nil {
		t.Fatalf("tos_search chronon: %v", err)
	}
	shits := sout.([]db.Hit)
	if len(shits) == 0 || shits[0].Kind != "chronon" {
		t.Fatalf("tos_search kind=chronon 應回傳時光牌結果，實際 %#v", shits)
	}

	// 4) tos_search kind=dragonware 檢索龍刻武裝
	dwOut, err := searchTool.Handler(map[string]any{"query": "破影魔刀", "kind": "dragonware", "limit": float64(5)})
	if err != nil {
		t.Fatalf("tos_search dragonware: %v", err)
	}
	dwHits := dwOut.([]db.Hit)
	if len(dwHits) == 0 || dwHits[0].Kind != "dragoncore" || dwHits[0].Name != "破影魔刀" {
		t.Fatalf("tos_search kind=dragonware 應命中破影魔刀，實際 %#v", dwHits)
	}

	// 5) 冪等寫入共用筆記後可透過 tos_recall 召回
	recallTool := findTool(tools, "tos_recall")
	recOut, err := recallTool.Handler(map[string]any{"query": "兩相消耗", "limit": float64(5)})
	if err != nil {
		t.Fatalf("tos_recall 失敗: %v", err)
	}
	notes := recOut.(map[string]any)["notes"].([]db.AgentNote)
	twoPhaseCount := 0
	for _, n := range notes {
		if n.Key == "兩相消耗" && n.Status == "confirmed" {
			twoPhaseCount++
		}
	}
	if twoPhaseCount != 1 {
		t.Fatalf("重複 seed 後召回 Key=兩相消耗 應為去重 1 筆 confirmed：%#v", notes)
	}
}

// TestKurumiStrategyRegressionAndBaselineNotes 驗證 IMG_0407 回歸修正：
// 1) 共用筆記預置含重複成員規則與三張狂三 100% 消耗條件（user_id=0、confirmed）；
// 2) tos_get_card(11330/11331/11332) 自動附掛狂三十二之彈筆記；
// 3) SKILL.md、cases.md 與雙邊 MCP 系統提示皆已修正重複上陣規則並含「條件盤點→策略枚舉」。
func TestKurumiStrategyRegressionAndBaselineNotes(t *testing.T) {
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.UpsertCards([]model.Card{
		{ID: 11330, Name: "夢魘 ‧ 時崎狂三", Attr: "暗", Race: "神族", Star: 6, MaxLevel: 99},
		{ID: 11331, Name: "危險魅約 ‧ 時崎狂三", Attr: "暗", Race: "神族", Star: 7, MaxLevel: 99},
		{ID: 11332, Name: "溯時悲願 ‧ 時崎狂三", Attr: "火", Race: "神族", Star: 6, MaxLevel: 99},
	}); err != nil {
		t.Fatal(err)
	}
	res, err := w.SeedBaselineNotes()
	if err != nil || res.Written < 10 || res.Written != res.Total {
		t.Fatalf("SeedBaselineNotes 應寫入完整共識筆記（含重複規則與狂三）：%+v err=%v", res, err)
	}
	if res2, err := w.SeedBaselineNotes(); err != nil || res2.Written != res.Total {
		t.Fatalf("重跑 SeedBaselineNotes 應保持冪等：%+v err=%v", res2, err)
	}
	shared, err := w.ListSystemSharedNotes(200)
	if err != nil || len(shared) != res.Total {
		t.Fatalf("重跑 SeedBaselineNotes 後系統共用筆記總數 = %d，期望 %d（err=%v）", len(shared), res.Total, err)
	}
	w.Close()

	tools := mcpTools(api)
	recallTool := findTool(tools, "tos_recall")
	for _, q := range []string{"複製人", "十二之彈"} {
		out, err := recallTool.Handler(map[string]any{"query": q, "limit": float64(5)})
		if err != nil {
			t.Fatalf("tos_recall(%q): %v", q, err)
		}
		notes := out.(map[string]any)["notes"].([]db.AgentNote)
		if len(notes) == 0 || notes[0].Status != "confirmed" {
			t.Fatalf("tos_recall(%q) 應命中 confirmed 共用筆記：%#v", q, out)
		}
	}

	getCardTool := findTool(tools, "tos_get_card")
	for _, cid := range []string{"11330", "11331", "11332"} {
		out, err := getCardTool.Handler(map[string]any{"card": cid})
		if err != nil {
			t.Fatalf("tos_get_card(%s): %v", cid, err)
		}
		cv, ok := out.(*toolapi.CardView)
		if !ok {
			t.Fatalf("tos_get_card(%s) 回傳型別 = %T，期望 *toolapi.CardView", cid, out)
		}
		if len(cv.Notes) == 0 {
			t.Fatalf("tos_get_card(%s) 應自動附掛狂三十二之彈筆記，實際為空", cid)
		}
		noteText := cv.Notes[0].Text
		for _, want := range []string{"十二之彈", "含施放者本身", "共 3 張", "自身除外"} {
			if !strings.Contains(noteText, want) {
				t.Fatalf("tos_get_card(%s) 筆記缺少明確措辭 %q：%s", cid, want, noteText)
			}
		}
	}

	for name, prompt := range map[string]string{
		"mcpInstructions":      mcpInstructions,
		"serveMCPInstructions": serveMCPInstructions,
	} {
		for _, want := range []string{"重複", "條件盤點", "策略枚舉", "十二之彈", "含施放者本身", "共 3 張"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("%s 缺少關鍵指導 %q", name, want)
			}
		}
	}

	skillBytes, err := os.ReadFile(filepath.Join("..", "..", "skills", "tos-strategy", "SKILL.md"))
	if err != nil {
		t.Fatalf("讀 SKILL.md: %v", err)
	}
	skill := string(skillBytes)
	for _, banned := range []string{"不可重複同編號", "同一編號召喚獸不可重複上陣"} {
		if strings.Contains(skill, banned) {
			t.Errorf("SKILL.md 仍殘留錯誤禁重複句子 %q", banned)
		}
	}
	for _, want := range []string{"隊伍條件清單", "斷言「做不到」前強制複檢", "十二之彈", "含施放者本身", "共 3 張"} {
		if !strings.Contains(skill, want) {
			t.Errorf("SKILL.md 缺少 %q", want)
		}
	}

	casesBytes, err := os.ReadFile(filepath.Join("..", "..", "skills", "tos-strategy", "references", "cases.md"))
	if err != nil {
		t.Fatalf("讀 cases.md: %v", err)
	}
	cases := string(casesBytes)
	if strings.Contains(cases, "Wait —") {
		t.Errorf("cases.md 不應殘留開發者英文備註 Wait —")
	}
	for _, want := range []string{"回歸驗證案例", "11330", "11331", "11332", "十二之彈", "含施放者本身", "共 3 張", "禁忌檢查"} {
		if !strings.Contains(cases, want) {
			t.Errorf("cases.md 缺少回歸案例關鍵字 %q", want)
		}
	}
}
