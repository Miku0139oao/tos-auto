package official

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// monsterRow 組出 85 欄的 monsters 測資（其餘欄位留空）。
func monsterRow(id, attr, race, star, cost, maxLevel, hp, atk, rec, skillID int) string {
	fields := make([]string, 85)
	fields[0] = fmt.Sprint(id)
	fields[3] = fmt.Sprint(race)
	fields[4] = fmt.Sprint(attr)
	fields[5] = fmt.Sprint(star)
	fields[7] = fmt.Sprint(cost)
	fields[10] = fmt.Sprint(maxLevel)
	fields[14] = fmt.Sprint(skillID)
	fields[23] = fmt.Sprint(hp)
	fields[25] = fmt.Sprint(atk)
	fields[27] = fmt.Sprint(rec)
	return strings.Join(fields, "|")
}

func setupCompareDB(t *testing.T) *db.DB {
	t.Helper()
	d := openTestDB(t)
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.SQL().Exec(q, args...); err != nil {
			t.Fatalf("SQL %q: %v", q, err)
		}
	}
	// wiki 卡片：1 星數與官方不同、進化邊與官方不同；2 CD 與官方不同；3 只在 wiki。
	mustExec(`INSERT INTO cards(id, name, attr, race, star, cost, max_level, hp_max, atk_max, rec_max, active_skill, active_skill2, evo_to, updated_at)
	          VALUES(1, '測試一', '水', '人類', 2, 1, 5, 129, 71, 24, '符石解放 ‧ 水', '', 2, '2026-12-01T00:00:00Z')`)
	mustExec(`INSERT INTO cards(id, name, attr, race, star, cost, max_level, hp_max, atk_max, rec_max, active_skill, active_skill2, evo_to, updated_at)
	          VALUES(2, '測試二', '火', '獸類', 3, 2, 15, 364, 200, 68, '雷光閃殛', '', 0, '2026-12-01T00:00:00Z')`)
	mustExec(`INSERT INTO cards(id, name, attr, race, star, cost, max_level, hp_max, atk_max, rec_max, updated_at)
	          VALUES(3, '只在wiki', '木', '妖精類', 1, 1, 1, 1, 1, 1, '2026-12-01T00:00:00Z')`)
	mustExec(`INSERT INTO skills(name, kind, min_cd, max_cd, src_id) VALUES('符石解放 ‧ 水', 'active', 5, 14, '')`)
	mustExec(`INSERT INTO skills(name, kind, min_cd, max_cd, src_id) VALUES('雷光閃殛', 'active', 9, 18, '')`)

	// 官方資料：1 星數 3（wiki 2）、技能 CD 相符、進化 1→3（wiki 2）；
	// 2 技能 CD 8/19（wiki 9/18）、官方進化 2→5（wiki 未記錄）；4 只在官方。
	monsters := []string{
		monsterRow(1, 1, 1, 3, 1, 5, 129, 71, 24, 80),
		monsterRow(2, 2, 2, 3, 2, 15, 364, 200, 68, 81),
		monsterRow(4, 4, 4, 6, 45, 1, 2600, 100, 100, 90),
	}
	if err := d.ReplaceOfficialTable(
		db.OfficialTable{TableName: "monsters", Kind: "table", Rows: len(monsters), Checksum: 1, SHA256: "s1", Version: "v-test"},
		officialRows("monsters", monsters)); err != nil {
		t.Fatal(err)
	}
	normalSkills := []string{"80|5|14|10|0|0|0", "81|8|19|12|0|0|0"}
	if err := d.ReplaceOfficialTable(
		db.OfficialTable{TableName: "normalSkills", Kind: "table", Rows: len(normalSkills), Checksum: 2, SHA256: "s2", Version: "v-test"},
		officialRows("normalSkills", normalSkills)); err != nil {
		t.Fatal(err)
	}
	evolutions := []string{
		`{"monsterId":1,"targetMonsterId":3}`,
		`{"monsterId":2,"targetMonsterId":5}`,
	}
	if err := d.ReplaceOfficialTable(
		db.OfficialTable{TableName: "monsterEvolutionInfo", Kind: "table", Rows: len(evolutions), Checksum: 3, SHA256: "s3", Version: "v-test"},
		officialRows("monsterEvolutionInfo", evolutions)); err != nil {
		t.Fatal(err)
	}
	return d
}

func officialRows(table string, rows []string) []db.OfficialRow {
	out := make([]db.OfficialRow, len(rows))
	for i, raw := range rows {
		out[i] = db.OfficialRow{TableName: table, Idx: i, RowID: RowID(table, raw), Data: raw}
	}
	return out
}

func TestCompareDiffs(t *testing.T) {
	d := setupCompareDB(t)
	res, err := Compare(d, CompareOptions{Version: "v-test"})
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if res.OfficialCards != 3 || res.WikiCards != 3 || res.CardsChecked != 2 {
		t.Fatalf("卡片數 = 官方 %d／wiki %d／共同 %d", res.OfficialCards, res.WikiCards, res.CardsChecked)
	}
	if res.Errors != 3 || res.Infos != 3 {
		t.Fatalf("errors=%d infos=%d，want 3/3（diffs=%+v）", res.Errors, res.Infos, res.Diffs)
	}
	has := func(entity, id, field, severity string) bool {
		for _, df := range res.Diffs {
			if df.Entity == entity && df.EntityID == id && df.Field == field && df.Severity == severity {
				return true
			}
		}
		return false
	}
	if !has("card", "1", "star", "error") {
		t.Error("缺少 card 1 star 差異")
	}
	if !has("evolution", "1", "evo_to", "error") {
		t.Error("缺少 card 1 進化邊差異")
	}
	if !has("skill_cd", "2", "active_skill", "error") {
		t.Error("缺少 card 2 技能 CD 差異")
	}
	if !has("coverage", "", "official_only", "info") || !has("coverage", "", "wiki_only", "info") {
		t.Error("缺少覆蓋缺口彙總")
	}
	if !has("evolution", "", "wiki_missing_edges", "info") {
		t.Error("缺少 wiki 進化邊缺口彙總")
	}

	// 歷史必須可讀回。
	runs, err := d.OfficialDiffRuns(5)
	if err != nil || len(runs) != 1 || runs[0].ID != res.RunID {
		t.Fatalf("OfficialDiffRuns = %+v（err=%v）", runs, err)
	}
	diffs, err := d.OfficialDiffs(res.RunID)
	if err != nil || len(diffs) != len(res.Diffs) {
		t.Fatalf("OfficialDiffs = %d（err=%v），want %d", len(diffs), err, len(res.Diffs))
	}
	run, ok, err := d.OfficialDiffRunByID(res.RunID)
	if err != nil || !ok || run.Errors != 3 || run.Infos != 3 || run.WikiStamp == "" {
		t.Fatalf("run = %+v（ok=%v err=%v）", run, ok, err)
	}
}

// customMonsterRow 建出與 wiki 預設值一致的 85 欄測資，再以 mut 覆寫特定欄位。
func customMonsterRow(id int64, mut func([]string)) string {
	fields := make([]string, 85)
	fields[0] = fmt.Sprint(id)
	fields[3] = "1"  // 人類
	fields[4] = "1"  // 水
	fields[5] = "5"  // star
	fields[7] = "10" // cost
	fields[10] = "99"
	fields[23] = "100"
	fields[25] = "50"
	fields[27] = "20"
	if mut != nil {
		mut(fields)
	}
	return strings.Join(fields, "|")
}

func insertWikiCard(t *testing.T, d *db.DB, id int64, activeSkill string, evoTo, evoFrom int64, materials string) {
	t.Helper()
	if _, err := d.SQL().Exec(
		`INSERT INTO cards(id, name, attr, race, star, cost, max_level, hp_max, atk_max, rec_max,
		                   active_skill, evo_to, evo_from, evo_materials, updated_at)
		 VALUES(?, ?, '水', '人類', 5, 10, 99, 100, 50, 20, ?, ?, ?, ?, '2026-12-01T00:00:00Z')`,
		id, fmt.Sprintf("卡%d", id), activeSkill, evoTo, evoFrom, materials); err != nil {
		t.Fatalf("insert card %d: %v", id, err)
	}
}

func replaceOfficial(t *testing.T, d *db.DB, table string, rows []string) {
	t.Helper()
	if err := d.ReplaceOfficialTable(
		db.OfficialTable{TableName: table, Kind: "table", Rows: len(rows), Checksum: 1, SHA256: "s", Version: "v-test"},
		officialRows(table, rows)); err != nil {
		t.Fatalf("replace %s: %v", table, err)
	}
}

func hasDiff(res CompareResult, entity, id, field, severity string) bool {
	for _, df := range res.Diffs {
		if df.Entity == entity && df.EntityID == id && df.Field == field && df.Severity == severity {
			return true
		}
	}
	return false
}

// 技能 ID 必須讀 47（normalSkillId2）與 83（extraNormalSkillIds），
// 不能讀 46（monsterLabel）與 82（illustrators）；造型卡要能繼承 base 卡技能。
func TestCompareSkillIDColumnsAndSkinInheritance(t *testing.T) {
	d := openTestDB(t)
	insertWikiCard(t, d, 100, "同名技", 0, 0, "[]")
	insertWikiCard(t, d, 10, "同名技", 0, 0, "[]") // 造型卡
	insertWikiCard(t, d, 11, "乙技", 0, 0, "[]")
	if _, err := d.SQL().Exec(`INSERT INTO skills(name, kind, min_cd, max_cd, src_id) VALUES('同名技','active',6,17,''), ('乙技','active',9,20,'')`); err != nil {
		t.Fatal(err)
	}
	replaceOfficial(t, d, "monsters", []string{
		customMonsterRow(100, func(f []string) { f[14] = "2988"; f[47] = "2993" }),
		customMonsterRow(10, func(f []string) { f[47] = "2993"; f[76] = "skin"; f[77] = "100" }),
		customMonsterRow(11, func(f []string) { f[46] = "S11"; f[82] = "99"; f[83] = "12,13" }),
	})
	replaceOfficial(t, d, "normalSkills", []string{
		"2988|6|17|12|0|0|0", "2993|6|17|12|0|0|0",
		"12|8|19|12|0|0|0", "13|9|20|12|0|0|0", "99|1|1|1|0|0|0",
	})
	res, err := Compare(d, CompareOptions{Version: "v-test"})
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("errors = %d，want 0（diffs=%+v）", res.Errors, res.Diffs)
	}
	for _, df := range res.Diffs {
		if df.Entity == "skill_cd" && df.Severity == "error" {
			t.Fatalf("不應有 skill_cd error：%+v", df)
		}
	}
}

// 進化邊：多 target 只要 wiki 對上任一即算一致；wiki 放在 target.evo_from 也算涵蓋；
// 素材 recipes 與 wiki evo_materials 直接比對。
func TestCompareEvoCoverageAndMaterials(t *testing.T) {
	d := openTestDB(t)
	insertWikiCard(t, d, 20, "", 0, 0, `["264"]`)
	insertWikiCard(t, d, 21, "", 0, 20, `[]`) // 反向邊：由 official 20→21 對上
	insertWikiCard(t, d, 30, "", 32, 0, `["3"]`)
	insertWikiCard(t, d, 31, "", 0, 0, `[]`)
	insertWikiCard(t, d, 32, "", 0, 0, `[]`)
	insertWikiCard(t, d, 40, "", 99, 0, `[]`)
	insertWikiCard(t, d, 41, "", 0, 0, `[]`)
	insertWikiCard(t, d, 50, "", 77, 0, `[]`) // 造型轉換
	insertWikiCard(t, d, 60, "", 0, 0, `[]`)
	replaceOfficial(t, d, "monsters", []string{
		customMonsterRow(20, nil), customMonsterRow(21, nil),
		customMonsterRow(30, nil), customMonsterRow(31, nil), customMonsterRow(32, nil),
		customMonsterRow(40, nil), customMonsterRow(41, nil),
		customMonsterRow(50, func(f []string) { f[76] = "skin"; f[77] = "60" }),
		customMonsterRow(60, nil),
	})
	replaceOfficial(t, d, "normalSkills", []string{"1|1|1|1|0|0|0"})
	replaceOfficial(t, d, "monsterEvolutionInfo", []string{
		`{"monsterId":20,"targetMonsterId":21,"recipes":[{"monsterIds":[264]}]}`,
		`{"monsterId":30,"targetMonsterId":31,"recipes":[{"monsterIds":[1]}]}`,
		`{"monsterId":30,"targetMonsterId":32,"recipes":[{"monsterIds":[2]}]}`,
		`{"monsterId":40,"targetMonsterId":41}`,
	})
	res, err := Compare(d, CompareOptions{Version: "v-test"})
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if !hasDiff(res, "evolution", "40", "evo_to", "error") {
		t.Fatalf("40→41 vs wiki 99 應報 error：%+v", res.Diffs)
	}
	if hasDiff(res, "evolution", "20", "evo_to", "error") {
		t.Fatalf("20 由 target.evo_from 涵蓋，不應報 error：%+v", res.Diffs)
	}
	if hasDiff(res, "evolution", "30", "evo_to", "error") {
		t.Fatalf("30 的 wiki target 32 在官方多 target 內，不應報 error：%+v", res.Diffs)
	}
	if hasDiff(res, "evolution", "50", "evo_to", "error") {
		t.Fatalf("造型卡的 wiki 轉換邊不應報 error：%+v", res.Diffs)
	}
	// 20 的素材完全相符；30 有多組配方且 wiki 與任一組皆不符 → 只記 info 彙總。
	if hasDiff(res, "evo_materials", "20", "materials", "error") {
		t.Fatalf("20 素材相符，不應報 error：%+v", res.Diffs)
	}
	foundAgg := false
	for _, df := range res.Diffs {
		if df.Entity == "evolution" && df.Field == "multi_recipe_ambiguous" && df.Severity == "info" {
			foundAgg = true
		}
		if df.Entity == "evolution" && df.Field == "wiki_missing_edges" {
			t.Fatalf("不應有 wiki_missing_edges：%+v", df)
		}
	}
	if !foundAgg {
		t.Fatalf("缺少多配方 ambiguous 彙總：%+v", res.Diffs)
	}
}

// wiki 數值為 0 屬占位資料，降為 info，不列入 error。
func TestCompareWikiZeroDowngraded(t *testing.T) {
	d := openTestDB(t)
	insertWikiCard(t, d, 60, "", 0, 0, "[]")
	if _, err := d.SQL().Exec(`UPDATE cards SET star = 0, hp_max = 0 WHERE id = 60`); err != nil {
		t.Fatal(err)
	}
	replaceOfficial(t, d, "monsters", []string{customMonsterRow(60, nil)})
	replaceOfficial(t, d, "normalSkills", []string{"1|1|1|1|0|0|0"})
	res, err := Compare(d, CompareOptions{Version: "v-test"})
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("errors = %d，want 0（diffs=%+v）", res.Errors, res.Diffs)
	}
	if !hasDiff(res, "card", "60", "star", "info") || !hasDiff(res, "card", "60", "hp_max", "info") {
		t.Fatalf("wiki 0 應降為 info：%+v", res.Diffs)
	}
}
