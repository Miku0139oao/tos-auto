package toolapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
)

// TestTimeCardCodexMatchesStrategyDoc 確保編譯內嵌的 67 張時光牌圖鑑與
// skills/tos-strategy/references/time-cards.md 完全同步。
func TestTimeCardCodexMatchesStrategyDoc(t *testing.T) {
	docPath := filepath.Join("..", "..", "skills", "tos-strategy", "references", "time-cards.md")
	b, err := os.ReadFile(docPath)
	if err != nil {
		t.Skipf("找不到時光牌參考文件（非 repo 環境）：%v", err)
	}
	var docNames []string
	inTable := false
	for _, ln := range strings.Split(string(b), "\n") {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, "| 名稱 | 星 | FP") {
			inTable = true
			continue
		}
		if !inTable {
			continue
		}
		if strings.HasPrefix(ln, "|---") {
			continue
		}
		if !strings.HasPrefix(ln, "|") {
			break
		}
		parts := strings.Split(strings.Trim(ln, "|"), "|")
		if len(parts) != 5 {
			t.Fatalf("表格欄數異常：%q", ln)
		}
		name := strings.TrimSpace(parts[0])
		if i := strings.Index(name, "（"); i > 0 {
			name = name[:i]
		}
		docNames = append(docNames, name)
	}
	if len(docNames) != len(TimeCardCodex) {
		t.Fatalf("時光牌數不一致：doc=%d codex=%d", len(docNames), len(TimeCardCodex))
	}
	for i, want := range docNames {
		if TimeCardCodex[i].Name != want {
			t.Errorf("[%d] name = %q，文件為 %q", i, TimeCardCodex[i].Name, want)
		}
	}
}

func TestSearchIncludesChrononAndAliasExpansion(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{{
		Name:   "聖諭律令",
		Kind:   "enemy",
		Effect: "敵人發動起結有序",
	}}); err != nil {
		t.Fatal(err)
	}

	hits, err := a.Search(db.SearchOptions{Query: "始終盾", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	foundSkill := false
	foundChronon := false
	for _, h := range hits {
		if h.Kind == "skill" && h.Name == "聖諭律令" {
			foundSkill = true
		}
		if h.Kind == "chronon" {
			foundChronon = true
		}
	}
	if !foundSkill {
		t.Errorf("搜尋「始終盾」應經由別名展開命中「起結有序」技能，實際 %+v", hits)
	}
	if !foundChronon {
		t.Errorf("搜尋「始終盾」應同時命中具無視起結有序效果的時光牌，實際 %+v", hits)
	}
}

func TestCountersIncludesTeamSkillsAndTimeCardsWithoutCompoundNoise(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{
		{ID: 1001, Name: "測試解盾角色", Attr: "木", Race: "神族", Star: 7, Tags: []string{"ignore-cross-shield"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.DB.ReplaceTeamSkills([]db.TeamSkill{
		{
			CardID:      11055,
			CardName:    "凜潔心界 ‧ 曼陀羅",
			Seq:         0,
			Description: "隊伍成員無視「十字限盾」",
			Activate:    "以「凜潔心界 ‧ 曼陀羅」作隊長及戰友",
			SkillTags:   "無視十字盾",
			VersionRank: 1,
		},
	}); err != nil {
		t.Fatal(err)
	}

	cv, err := a.Counters("十字限盾", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(cv.Matches) == 0 {
		t.Fatalf("Counters(十字限盾) 無命中")
	}
	if len(cv.TimeCards) == 0 {
		t.Errorf("Counters(十字限盾) 應推薦含無視十字限盾的時光牌（如換取生命的代價／林間微光下的酣眠）")
	}
	hasTS := len(cv.Matches[0].TeamSkillCounters) > 0 || len(cv.TeamSkills) > 0
	if !hasTS {
		t.Errorf("Counters(十字限盾) 應納入隊伍技對策與發動條件")
	}
}

func TestCardViewEnrichesSynergyAndTimeCards(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{
		{ID: 125, Name: "伊登", Attr: "光", Race: "神族", Star: 3, EvoTo: 126},
		{ID: 126, Name: "聖果之伊登", Attr: "光", Race: "神族", Star: 4, EvoFrom: 125},
		{ID: 2782, Name: "萬物復甦 ‧ 伊登", Attr: "光", Race: "神族", Star: 7},
	}); err != nil {
		t.Fatal(err)
	}

	v, err := a.Card("伊登")
	if err != nil {
		t.Fatal(err)
	}
	if v.Synergy == nil || v.Synergy.EvoTo == nil || v.Synergy.EvoTo.ID != 126 {
		t.Errorf("Card(伊登) Synergy.EvoTo 應解析進化目標 #126，實際 %+v", v.Synergy)
	}
	if len(v.Variants) == 0 || v.Variants[0].ID != 2782 {
		t.Errorf("Card(伊登) Variants 應提示現代 7★ 變體 #2782，實際 %+v", v.Variants)
	}
	if len(v.TimeCards) == 0 {
		t.Errorf("Card(伊登) 應附上神族／光屬性適配時光牌推薦")
	}
}

func TestStageViewBriefingAndSceneSkills(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{
		{
			Name:   `<span style="color: yellow;">'''心動臨界'''</span>`,
			Kind:   "enemy",
			SrcID:  "10969",
			Family: "場景技能/10969",
			Effect: "悸動指數 >= 50 才可發動主動技能",
		},
		{
			Name:   "拼圖鎖定",
			Kind:   "enemy",
			SrcID:  "50",
			Family: "拼圖盾",
			Effect: "只限指定形狀消除",
			Tags:   []string{"puzzle-shield"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertStages([]model.Stage{{
		Page:     "不可逾越的境界線",
		Name:     "不可逾越的境界線",
		Category: "夢魘級",
		Raw:      `{"notes":["進場場景規則"],"scene_es_ids":["10969"]}`,
		Waves: []model.Wave{{
			Idx:       1,
			Round:     "1",
			EnemyName: "守衛",
			Flags:     []string{"雙血"},
			ESIDs:     []string{"50"},
			ESNames:   []string{"拼圖鎖定"},
		}},
	}}); err != nil {
		t.Fatal(err)
	}

	views, err := a.Stage("不可逾越的境界線", 5)
	if err != nil || len(views) == 0 {
		t.Fatalf("Stage 查詢失敗：%v", err)
	}
	sv := views[0]
	if len(sv.SceneSkills) != 1 || sv.SceneSkills[0].Name != "心動臨界" {
		t.Errorf("SceneSkills 應解析去標籤後的場景技「心動臨界」，實際 %+v", sv.SceneSkills)
	}
	if sv.Briefing == nil || len(sv.Briefing.Gimmicks) == 0 || len(sv.Briefing.CounterTags) == 0 {
		t.Errorf("Stage Briefing 應彙總敵技家族與解盾建議，實際 %+v", sv.Briefing)
	}
	if len(sv.Briefing.Warnings) == 0 {
		t.Errorf("Stage Briefing 應包含雙血與場景技警告")
	}
}

func TestIsPresetTeamStageName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"挑戰任務 Extra 2", true},
		{"挑戰任務Extra2", true},
		{"挑戰任務 Extra - 2", true},
		{"挑戰任務 Extra 1", false},
		{"挑戰任務 Extra 10", false},
		{"挑戰任務 LV.10", false},
		{"甦醒的過去 Extra - 2", false},
		{"解開深淵封印 Extra", false},
	}
	for _, c := range cases {
		if got := IsPresetTeamStageName(c.name); got != c.want {
			t.Errorf("IsPresetTeamStageName(%q) = %v，want %v", c.name, got, c.want)
		}
	}
}

func TestStageViewPresetTeamBriefing(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{{
		Name: "拼圖鎖定", Kind: "enemy", SrcID: "50", Family: "拼圖盾",
		Effect: "只限指定形狀消除", Tags: []string{"puzzle-shield"},
	}}); err != nil {
		t.Fatal(err)
	}
	puzzleWave := []model.Wave{{
		Idx: 1, Round: "1", EnemyName: "守衛", Flags: []string{"雙血"},
		ESIDs: []string{"50"}, ESNames: []string{"拼圖鎖定"},
	}}
	if err := a.DB.UpsertStages([]model.Stage{
		{Page: "2026 十二月挑戰 Extra", Name: "挑戰任務 Extra 2", Category: "Extra", Waves: puzzleWave},
		{Page: "測試", Name: "測試 地獄級", Category: "地獄級", Waves: puzzleWave},
	}); err != nil {
		t.Fatal(err)
	}

	// 預設隊伍關卡（挑戰任務 Extra）：保留機制說明，但不產生解盾標籤／時光牌建議。
	views, err := a.Stage("挑戰任務 Extra 2", 5)
	if err != nil || len(views) == 0 {
		t.Fatalf("Stage 查詢失敗：%v", err)
	}
	br := views[0].Briefing
	if br == nil {
		t.Fatalf("預設隊伍關卡仍應有 Briefing")
	}
	if len(br.CounterTags) != 0 {
		t.Errorf("預設隊伍關卡不應產生解盾標籤，實際 %+v", br.CounterTags)
	}
	if len(br.SuggestedTimeCards) != 0 {
		t.Errorf("預設隊伍關卡不應推薦時光牌，實際 %+v", br.SuggestedTimeCards)
	}
	if len(br.Gimmicks) == 0 {
		t.Errorf("預設隊伍關卡仍應列出敵技機制，實際 %+v", br.Gimmicks)
	}
	hasPresetNote := false
	for _, note := range br.Annotations {
		if strings.Contains(note, "預設隊伍") {
			hasPresetNote = true
		}
	}
	if !hasPresetNote {
		t.Errorf("預設隊伍關卡註釋應說明隊伍固定，實際 %+v", br.Annotations)
	}
	for _, w := range br.Warnings {
		if strings.Contains(w, "時光牌") || strings.Contains(w, "組隊") {
			t.Errorf("預設隊伍關卡警告不應建議帶時光牌或組隊：%q", w)
		}
	}

	// 非預設隊伍關卡維持原本的解盾建議。
	views, err = a.Stage("測試 地獄級", 5)
	if err != nil || len(views) == 0 {
		t.Fatalf("Stage 查詢失敗：%v", err)
	}
	if br := views[0].Briefing; br == nil || len(br.CounterTags) == 0 {
		t.Errorf("非預設隊伍關卡應保留解盾標籤，實際 %+v", br)
	}
}

func TestStageBriefingGimmickIcons(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{{
		Name: "拼圖鎖定", Kind: "enemy", SrcID: "50", Family: "拼圖盾",
		Effect: "只限指定形狀消除", Tags: []string{"puzzle-shield"}, Icon: "SKI050.png",
	}}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertStages([]model.Stage{
		{Page: "測試", Name: "圖示測試 地獄級", Category: "地獄級", Waves: []model.Wave{{
			Idx: 1, Round: "1", EnemyName: "守衛", ESIDs: []string{"50"}, ESNames: []string{"拼圖鎖定"},
		}}},
		{Page: "2026 十二月挑戰 Extra", Name: "挑戰任務 Extra 2", Category: "Extra", Waves: []model.Wave{{
			Idx: 1, Round: "1", EnemyName: "守衛", ESIDs: []string{"50"}, ESNames: []string{"拼圖鎖定"},
		}}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"圖示測試 地獄級", "挑戰任務 Extra 2"} {
		views, err := a.Stage(name, 5)
		if err != nil || len(views) == 0 {
			t.Fatalf("Stage(%q) 查詢失敗：%v", name, err)
		}
		br := views[0].Briefing
		if br == nil || len(br.Gimmicks) == 0 {
			t.Fatalf("%s 應有 Briefing 與 Gimmicks", name)
		}
		found := false
		for _, label := range br.Gimmicks {
			if icons := br.GimmickIcons[label]; len(icons) == 1 && icons[0] == "SKI050.png" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s 的 GimmickIcons 應把波次敵技圖示對到機制標籤：gimmicks=%v icons=%v", name, br.Gimmicks, br.GimmickIcons)
		}
	}
}
