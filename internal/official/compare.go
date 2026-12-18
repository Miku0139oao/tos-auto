package official

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// CompareOptions 是差異比對設定。
type CompareOptions struct {
	Version string // 官方版本（空＝讀 official_config.version）
	Logf    func(format string, args ...any)
}

// CompareResult 是一次比對的結果摘要。
type CompareResult struct {
	RunID           int64
	StartedAt       string
	FinishedAt      string
	OfficialVersion string
	WikiStamp       string
	CardsChecked    int
	OfficialCards   int
	WikiCards       int
	Errors          int
	Infos           int
	Diffs           []db.OfficialDiff
}

// 差異歷史保留上限（每次比對後只留最近 N 次，避免明細無限成長）。
const officialDiffRetention = 50

// 比對規則：真實數值不一致＝error；wiki 端明顯佔位（0、0/0、「沒有技能」）降為 info；
// 覆蓋缺口（官方多／wiki 多／wiki 缺進化邊或素材）只記彙總，避免爆量。
type officialMonster struct {
	id       int64
	attr     int
	race     int
	star     int
	cost     int
	maxLevel int
	hpMax    int
	atkMax   int
	recMax   int
	skillIDs []int64
	skinBase int64 // >0＝造型卡，指向 base 卡（monsters[77]／monsterSkins）
}

type cdPair struct{ min, max int }

var (
	listSepRe = regexp.MustCompile(`[,\s]+`)
	// 技能欄位（monsters 85 欄）：14=normalSkillId、47=normalSkillId2、83=extraNormalSkillIds。
	// 舊版曾誤用 46（monsterLabel，值如 S1/P19）與 82（illustrators，畫師 ID），
	// 會把非技能數字當技能 ID，已於 2026-12 修正。
	skillIDColumns = []int{14, 47, 83}
)

func digitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// skillIDsFromMonsterRow 抽出官方技能 ID：
//   - 欄 14：單一數字；
//   - 欄 47：可能是數字或 S1/P19 這類造型參照，只接受純數字；
//   - 欄 83：逗號分隔的數字清單。
func skillIDsFromMonsterRow(parts []string) []int64 {
	if len(parts) <= skillIDColumns[0] {
		return nil
	}
	seen := map[int64]bool{}
	var out []int64
	add := func(n int64) {
		if n > 0 && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	add(parseInt64(parts[14]))
	if len(parts) > 47 {
		if s := strings.TrimSpace(parts[47]); digitsOnly(s) {
			add(parseInt64(s))
		}
	}
	if len(parts) > 83 {
		for _, s := range listSepRe.Split(strings.TrimSpace(parts[83]), -1) {
			if digitsOnly(s) {
				add(parseInt64(s))
			}
		}
	}
	return out
}

func containsInt64(xs []int64, v int64) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func joinInt64(xs []int64) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = strconv.FormatInt(x, 10)
	}
	return strings.Join(parts, ",")
}

// Compare 比對官方 monsters／normalSkills／monsterEvolutionInfo 與 wiki cards／skills，
// 並把摘要與明細寫入 official_diff_runs／official_diffs（不改動任何 wiki 資料）。
func Compare(database *db.DB, opts CompareOptions) (CompareResult, error) {
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	start := time.Now().UTC()
	res := CompareResult{StartedAt: start.Format(time.RFC3339)}

	monsterRows, err := database.OfficialRowData("monsters")
	if err != nil {
		return res, err
	}
	if len(monsterRows) == 0 {
		return res, fmt.Errorf("官方 monsters 尚未匯入；請先執行 tos-tool official fetch --import")
	}
	official := make(map[int64]officialMonster, len(monsterRows))
	skinBase := map[int64]int64{}
	for i, raw := range monsterRows {
		parts := strings.Split(raw, "|")
		if len(parts) != len(Columns("monsters")) {
			return res, fmt.Errorf("官方 monsters 第 %d 列欄數 %d != %d，欄位映射可能已過期", i, len(parts), len(Columns("monsters")))
		}
		m := officialMonster{
			id:       parseInt64(parts[0]),
			race:     int(parseInt64(parts[3])),
			attr:     int(parseInt64(parts[4])),
			star:     int(parseInt64(parts[5])),
			cost:     int(parseInt64(parts[7])),
			maxLevel: int(parseInt64(parts[10])),
			hpMax:    int(parseInt64(parts[23])),
			atkMax:   int(parseInt64(parts[25])),
			recMax:   int(parseInt64(parts[27])),
			skillIDs: skillIDsFromMonsterRow(parts),
		}
		// 造型卡：monsters[76]=="skin"、monsters[77]=base 卡號（實測 2026.701：6426→3008）。
		if strings.TrimSpace(parts[76]) == "skin" {
			if base := parseInt64(parts[77]); base > 0 {
				m.skinBase = base
				skinBase[m.id] = base
			}
		}
		if m.id == 0 {
			continue // 官方表保留的空白佔位列
		}
		official[m.id] = m
	}
	// monsterSkins 表的 (col1=base、col18=skin) 是第二來源；合併可涵蓋 monsters[77] 未標記的造型。
	if skinRows, err := database.OfficialRowData("monsterSkins"); err == nil {
		for _, raw := range skinRows {
			parts := strings.Split(raw, "|")
			if len(parts) <= 18 {
				continue
			}
			base, skin := parseInt64(parts[1]), parseInt64(parts[18])
			if base > 0 && skin > 0 {
				skinBase[skin] = base
				if m, ok := official[skin]; ok && m.skinBase == 0 {
					m.skinBase = base
					official[skin] = m
				}
			}
		}
	}

	wikiCards, err := database.WikiCards()
	if err != nil {
		return res, err
	}
	wiki := make(map[int64]db.WikiCard, len(wikiCards))
	for _, c := range wikiCards {
		wiki[c.ID] = c
	}

	// 官方技能 CD。
	normRows, err := database.OfficialRowData("normalSkills")
	if err != nil {
		return res, err
	}
	if len(normRows) == 0 {
		return res, fmt.Errorf("官方 normalSkills 尚未匯入；請先執行 tos-tool official fetch --import")
	}
	officialCD := make(map[int64]cdPair, len(normRows))
	for _, raw := range normRows {
		parts := strings.Split(raw, "|")
		if len(parts) < 3 {
			continue
		}
		officialCD[parseInt64(parts[0])] = cdPair{min: int(parseInt64(parts[1])), max: int(parseInt64(parts[2]))}
	}

	// wiki 技能 CD（同名技能可能多列；多值時不誤報，只記 info）。
	wikiCDRows, err := database.WikiActiveSkillCDs()
	if err != nil {
		return res, err
	}
	wikiCD := make(map[string]map[cdPair]struct{})
	for _, s := range wikiCDRows {
		if wikiCD[s.Name] == nil {
			wikiCD[s.Name] = map[cdPair]struct{}{}
		}
		wikiCD[s.Name][cdPair{min: s.MinCD, max: s.MaxCD}] = struct{}{}
	}

	// 官方進化邊（單一 source 可能有多個 target，例如分歧進化）與進化素材配方。
	evoRows, err := database.OfficialRowData("monsterEvolutionInfo")
	if err != nil {
		return res, err
	}
	type evoDoc struct {
		MonsterID       int64 `json:"monsterId"`
		TargetMonsterID int64 `json:"targetMonsterId"`
		Recipes         []struct {
			MonsterIDs []int64 `json:"monsterIds"`
		} `json:"recipes"`
	}
	edgeSets := make(map[int64][]int64, len(evoRows))
	recipes := make(map[int64][][]int64, len(evoRows))
	for _, raw := range evoRows {
		var e evoDoc
		if err := json.Unmarshal([]byte(raw), &e); err != nil || e.MonsterID == 0 {
			continue
		}
		if e.TargetMonsterID != 0 {
			targets := edgeSets[e.MonsterID]
			if !containsInt64(targets, e.TargetMonsterID) {
				edgeSets[e.MonsterID] = append(targets, e.TargetMonsterID)
			}
		}
		for _, rc := range e.Recipes {
			if len(rc.MonsterIDs) > 0 {
				recipes[e.MonsterID] = append(recipes[e.MonsterID], rc.MonsterIDs)
			}
		}
	}
	for id := range edgeSets {
		sort.Slice(edgeSets[id], func(i, j int) bool { return edgeSets[id][i] < edgeSets[id][j] })
	}

	var diffs []db.OfficialDiff
	add := func(entity string, id int64, field, severity, officialValue, wikiValue, note string) {
		diffs = append(diffs, db.OfficialDiff{
			Entity: entity, EntityID: strconv.FormatInt(id, 10), Field: field,
			Severity: severity, OfficialValue: officialValue, WikiValue: wikiValue, Note: note,
		})
	}
	addAgg := func(entity, field, severity, officialValue, wikiValue, note string) {
		diffs = append(diffs, db.OfficialDiff{
			Entity: entity, EntityID: "", Field: field, Severity: severity,
			OfficialValue: officialValue, WikiValue: wikiValue, Note: note,
		})
	}

	officialOnly, wikiOnly := 0, 0
	evoGaps := 0
	skinTransform := 0
	wikiSkillMissing := 0
	cdAmbiguous := 0
	cdNoOfficial := 0
	cdZeroPlaceholder := 0
	cardZeroPlaceholder := 0
	evoMatGaps := 0
	evoMatAmbiguous := 0
	var checked int

	for id, m := range official {
		w, ok := wiki[id]
		if !ok {
			officialOnly++
			continue
		}
		checked++
		// 卡片數值（真實不一致＝error；wiki 值為 0 視為占位資料，降為 info）。
		numChecks := []struct {
			field string
			ov    int
			wv    int
		}{
			{"star", m.star, w.Star},
			{"cost", m.cost, w.Cost},
			{"max_level", m.maxLevel, w.MaxLevel},
			{"hp_max", m.hpMax, w.HPMax},
			{"atk_max", m.atkMax, w.ATKMax},
			{"rec_max", m.recMax, w.RECMax},
		}
		for _, c := range numChecks {
			if c.ov == c.wv {
				continue
			}
			if c.wv == 0 {
				cardZeroPlaceholder++
				add("card", id, c.field, "info", strconv.Itoa(c.ov), "0", "wiki 值為 0（疑似占位，未列為 error）")
				continue
			}
			add("card", id, c.field, "error", strconv.Itoa(c.ov), strconv.Itoa(c.wv), "")
		}
		if a, r := AttrName(m.attr), w.Attr; a != "" && r != "" && a != r {
			add("card", id, "attr", "error", a, r, "")
		}
		if rn := RaceName(m.race); rn != "" && m.race != 9 && w.Race != "" && rn != w.Race {
			add("card", id, "race", "error", rn, w.Race, "")
		}

		// 進化邊：官方可有多個 target（分歧進化）。wiki 以 source.evo_to 或
		// target.evo_from 任一側表示都算涵蓋。
		targets := edgeSets[id]
		switch {
		case len(targets) > 0 && w.EvoTo == 0:
			covered := false
			for _, t := range targets {
				if wt, ok := wiki[t]; ok && wt.EvoFrom == id {
					covered = true
					break
				}
			}
			if !covered {
				evoGaps++
			}
		case len(targets) > 0 && !containsInt64(targets, w.EvoTo):
			add("evolution", id, "evo_to", "error", joinInt64(targets), strconv.FormatInt(w.EvoTo, 10), "")
		case len(targets) == 0 && w.EvoTo != 0:
			if m.skinBase != 0 {
				// 造型／型態轉換：官方以 monsterSkins 表示，不算 wiki 錯誤。
				skinTransform++
			} else {
				add("evolution", id, "evo_to", "error", "（官方無進化邊）", strconv.FormatInt(w.EvoTo, 10), "")
			}
		}

		// 進化素材：官方 recipes（每組為一個可行配方）對 wiki cards.evo_materials。
		if rs := recipes[id]; len(rs) > 0 {
			wm, ok := parseMaterialSet(w.EvoMaterials)
			switch {
			case !ok || len(wm) == 0:
				evoMatGaps++
			default:
				matched := false
				for _, r := range rs {
					if materialSetEqual(r, wm) {
						matched = true
						break
					}
				}
				if !matched {
					if len(rs) == 1 {
						add("evo_materials", id, "materials", "error", joinInt64(rs[0]), joinMaterialSet(wm), "")
					} else {
						evoMatAmbiguous++
					}
				}
			}
		}

		// 主動技 CD（error；同名技能多值、wiki 占位或缺資料時只記 info）。
		candidateIDs := append([]int64(nil), m.skillIDs...)
		if m.skinBase != 0 {
			// 造型卡常沿用 base 卡的技能（wiki 也只記 base 技能名），把 base 的
			// 官方技能一併納入候選，避免把正確的繼承關係誤報為 CD 不一致。
			if base, ok := official[m.skinBase]; ok {
				for _, sid := range base.skillIDs {
					if !containsInt64(candidateIDs, sid) {
						candidateIDs = append(candidateIDs, sid)
					}
				}
			}
		}
		officialPairs := make(map[cdPair]int64, len(candidateIDs))
		var candidateParts []string
		for _, sid := range candidateIDs {
			if p, ok := officialCD[sid]; ok {
				officialPairs[p] = sid
				candidateParts = append(candidateParts, fmt.Sprintf("%d=%d/%d", sid, p.min, p.max))
			}
		}
		candidates := strings.Join(candidateParts, "、")
		for field, name := range map[string]string{"active_skill": w.ActiveSkill, "active_skill2": w.ActiveSkill2} {
			if name == "" {
				continue
			}
			if name == "沒有技能" {
				continue // wiki 占位：官方若為 0 技能或不一致都不算資料錯誤
			}
			pairs, ok := wikiCD[name]
			if !ok {
				wikiSkillMissing++
				continue
			}
			if len(pairs) > 1 {
				cdAmbiguous++
				continue
			}
			if len(officialPairs) == 0 {
				cdNoOfficial++
				continue
			}
			var want cdPair
			for p := range pairs {
				want = p
			}
			if _, ok := officialPairs[want]; ok {
				continue
			}
			if want == (cdPair{}) {
				cdZeroPlaceholder++
				add("skill_cd", id, field, "info", candidates, "0/0", name+"（wiki CD 為 0/0，疑似占位）")
				continue
			}
			add("skill_cd", id, field, "error", candidates,
				fmt.Sprintf("%d/%d", want.min, want.max), name)
		}
	}
	for id := range wiki {
		if _, ok := official[id]; !ok {
			wikiOnly++
		}
	}

	if officialOnly > 0 {
		addAgg("coverage", "official_only", "info", strconv.Itoa(officialOnly), "", "官方有、wiki 沒有（未逐筆列出）")
	}
	if wikiOnly > 0 {
		addAgg("coverage", "wiki_only", "info", "", strconv.Itoa(wikiOnly), "wiki 有、官方沒有（未逐筆列出）")
	}
	if evoGaps > 0 {
		addAgg("evolution", "wiki_missing_edges", "info", strconv.Itoa(evoGaps), "", "官方有進化邊、wiki evo_to 與 target.evo_from 皆未記錄（未逐筆列出）")
	}
	if skinTransform > 0 {
		addAgg("evolution", "wiki_skin_transform", "info", "", strconv.Itoa(skinTransform), "wiki 以進化邊表示的造型／型態轉換；官方以 monsterSkins 表示（未逐筆列出）")
	}
	if evoMatGaps > 0 {
		addAgg("evolution", "wiki_evo_materials_missing", "info", strconv.Itoa(evoMatGaps), "", "官方有進化配方、wiki cards.evo_materials 為空（未逐筆列出）")
	}
	if evoMatAmbiguous > 0 {
		addAgg("evolution", "multi_recipe_ambiguous", "info", "", strconv.Itoa(evoMatAmbiguous), "官方提供多組配方，wiki 素材與任一組皆不符（無法判定，未逐筆列出）")
	}
	if wikiSkillMissing > 0 {
		addAgg("skill_cd", "wiki_skill_missing", "info", "", strconv.Itoa(wikiSkillMissing), "wiki skills 找不到對應技能名稱（未逐筆列出）")
	}
	if cdAmbiguous > 0 {
		addAgg("skill_cd", "wiki_name_ambiguous", "info", "", strconv.Itoa(cdAmbiguous), "同名技能對應多組 CD，無法判定（未逐筆列出）")
	}
	if cdNoOfficial > 0 {
		addAgg("skill_cd", "official_skill_missing", "info", strconv.Itoa(cdNoOfficial), "", "官方 monsters（含造型 base 卡）沒有可用技能 ID（未逐筆列出）")
	}
	if cdZeroPlaceholder > 0 {
		addAgg("skill_cd", "wiki_zero_placeholder", "info", "", strconv.Itoa(cdZeroPlaceholder), "wiki CD 為 0/0，疑似占位（未逐筆列出）")
	}
	if cardZeroPlaceholder > 0 {
		addAgg("card", "wiki_zero_placeholder", "info", "", strconv.Itoa(cardZeroPlaceholder), "wiki 數值欄為 0，疑似占位（未逐筆列出）")
	}

	for _, d := range diffs {
		if d.Severity == "error" {
			res.Errors++
		} else {
			res.Infos++
		}
	}
	res.CardsChecked = checked
	res.OfficialCards = len(official)
	res.WikiCards = len(wiki)
	res.Diffs = diffs

	res.OfficialVersion = opts.Version
	if res.OfficialVersion == "" {
		if v, ok, _ := database.GetOfficialConfig("version"); ok {
			res.OfficialVersion = v
		}
	}
	res.WikiStamp, _ = database.WikiCardsStamp()
	res.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	status := "ok"

	runID, err := database.InsertOfficialDiffRun(db.OfficialDiffRun{
		StartedAt: res.StartedAt, FinishedAt: res.FinishedAt,
		OfficialVersion: res.OfficialVersion, WikiStamp: res.WikiStamp,
		CardsChecked: res.CardsChecked, OfficialCards: res.OfficialCards,
		WikiCards: res.WikiCards, Errors: res.Errors, Infos: res.Infos,
		Status: status,
	})
	if err != nil {
		return res, err
	}
	res.RunID = runID
	if err := database.InsertOfficialDiffs(runID, diffs); err != nil {
		return res, err
	}
	// 差異歷史保留最近 N 次（明細可達數千列，不能無限成長）。
	if err := database.PruneOfficialDiffRuns(officialDiffRetention); err != nil {
		logf("official：清理舊差異歷史失敗：%v", err)
	}
	logf("official：比對完成（run %d）：官方 %d 張／wiki %d 張／共同 %d 張；error %d、info %d",
		runID, res.OfficialCards, res.WikiCards, res.CardsChecked, res.Errors, res.Infos)
	return res, nil
}

// parseMaterialSet 解析 wiki cards.evo_materials（JSON 陣列，元素為字串或數字）。
// ok=false 表示欄位不是合法 JSON；空陣列回傳空集合與 ok=true。
func parseMaterialSet(raw string) (map[int64]struct{}, bool) {
	out := map[int64]struct{}{}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return out, true
	}
	var anyArr []any
	if err := json.Unmarshal([]byte(trimmed), &anyArr); err != nil {
		return nil, false
	}
	for _, v := range anyArr {
		switch x := v.(type) {
		case string:
			if n := parseInt64(x); n > 0 {
				out[n] = struct{}{}
			}
		case float64:
			if int64(x) > 0 {
				out[int64(x)] = struct{}{}
			}
		}
	}
	return out, true
}

func materialSetEqual(ids []int64, set map[int64]struct{}) bool {
	want := map[int64]struct{}{}
	for _, id := range ids {
		if id > 0 {
			want[id] = struct{}{}
		}
	}
	if len(want) != len(set) || len(want) == 0 {
		return false
	}
	for id := range want {
		if _, ok := set[id]; !ok {
			return false
		}
	}
	return true
}

func joinMaterialSet(set map[int64]struct{}) string {
	ids := make([]int64, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return joinInt64(ids)
}
