package db

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

func testDB(t *testing.T) *DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestCardRoundTrip(t *testing.T) {
	d := testDB(t)
	card := model.Card{
		ID: 1, Name: "莫莉", Attr: "水", Race: "人類", Star: 2, Cost: 1, Series: "主角",
		ActiveSkill: "符石解放 ‧ 水", LeaderSkill: "海之力",
		HPMax: 129, ATKMax: 71, RECMax: 24,
		Tags: []string{"rune-convert", "direct-damage"},
	}
	if err := d.UpsertCards([]model.Card{card}); err != nil {
		t.Fatalf("UpsertCards: %v", err)
	}

	got, how, err := d.GetCard("莫莉")
	if err != nil {
		t.Fatalf("GetCard by name: %v", err)
	}
	if how != "name" || got.ID != 1 {
		t.Errorf("GetCard = (%d, %s)，期望 (1, name)", got.ID, how)
	}
	if len(got.Tags) != 2 {
		t.Errorf("標籤 = %v，期望 2 個", got.Tags)
	}

	byID, how, err := d.GetCard("001")
	if err != nil || how != "id" || byID.ID != 1 {
		t.Errorf("GetCard(001) = (%v, %q, %v)", byID, how, err)
	}

	hits, err := d.Search(SearchOptions{Query: "莫莉", Limit: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) == 0 || hits[0].Kind != "card" || hits[0].Name != "莫莉" {
		t.Errorf("Search(莫莉) = %+v", hits)
	}

	// 系列名稱也應可檢索（body 含 series）
	hits, err = d.Search(SearchOptions{Query: "主角", Kind: "card", Limit: 5})
	if err != nil || len(hits) == 0 {
		t.Errorf("Search(主角) 應命中莫莉：%v / %+v", err, hits)
	}

	// 屬性過濾
	hits, _ = d.Search(SearchOptions{Query: "莫莉", Attr: "火", Limit: 5})
	if len(hits) != 0 {
		t.Errorf("屬性過濾失效：%+v", hits)
	}
}

func TestCardUpdateReplacesTagsAndFTS(t *testing.T) {
	d := testDB(t)
	c := model.Card{ID: 7, Name: "舊名", Tags: []string{"a"}}
	if err := d.UpsertCards([]model.Card{c}); err != nil {
		t.Fatal(err)
	}
	c.Name = "新名"
	c.Tags = []string{"b"}
	if err := d.UpsertCards([]model.Card{c}); err != nil {
		t.Fatal(err)
	}
	got, _, err := d.GetCard("新名")
	if err != nil {
		t.Fatalf("更新後查無新名：%v", err)
	}
	if len(got.Tags) != 1 || got.Tags[0] != "b" {
		t.Errorf("標籤未替換：%v", got.Tags)
	}
	if hits, _ := d.Search(SearchOptions{Query: "舊名"}); len(hits) != 0 {
		t.Errorf("舊名稱仍可檢索（FTS 未刷新）：%+v", hits)
	}
}

func TestMigrateBackfillsFTSRowids(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := d.UpsertCards([]model.Card{{ID: 5, Name: "舊卡名"}}); err != nil {
		t.Fatal(err)
	}
	// 模擬 v2 資料庫：已有 FTS 內容，但沒有 rowid 對照表。
	if _, err := d.SQL().Exec(`DELETE FROM fts_rowids`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SQL().Exec(`UPDATE meta SET value = '2' WHERE key = 'schema_version'`); err != nil {
		t.Fatal(err)
	}
	d.Close()

	d, err = Open(path) // migrate 應由既有 FTS 內容回填 fts_rowids
	if err != nil {
		t.Fatalf("重新 Open: %v", err)
	}
	defer d.Close()

	if err := d.UpsertCards([]model.Card{{ID: 5, Name: "全新"}}); err != nil {
		t.Fatal(err)
	}
	if hits, _ := d.Search(SearchOptions{Query: "舊卡名"}); len(hits) != 0 {
		t.Errorf("舊名仍可檢索（回填的 rowid 未被使用）：%+v", hits)
	}
	var n int
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM fts WHERE kind='card' AND ref_id=5`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("FTS 列數 = %d，期望 1", n)
	}
	var ver string
	wantVer := strconv.Itoa(schemaVersion)
	if err := d.SQL().QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&ver); err != nil || ver != wantVer {
		t.Errorf("schema_version = %q, %v，期望 %s", ver, err, wantVer)
	}
}

func TestSkillsAndFamilies(t *testing.T) {
	d := testDB(t)
	// EnemyFamilies 以策展家族標籤（tags.kind='enemy'）統計，先寫入家族標籤定義。
	if err := d.UpsertTags([]model.Tag{{Slug: "attr-rune-shield", Name: "屬性符石盾", Kind: "enemy", Family: "屬性符石盾", Src: "builtin"}}); err != nil {
		t.Fatalf("UpsertTags: %v", err)
	}
	skills := []model.Skill{
		{Name: "首消水符石盾", Kind: "enemy", Effect: "消除場上所有水符石才能對敵人造成攻擊傷害", Family: "屬性符石盾", SrcID: "909", Tags: []string{"attr-rune-shield"}},
		{Name: "符石解放 ‧ 水", Kind: "active", Effect: "引爆木符石造成敵全體水屬性傷害", MaxCD: 14, MinCD: 5, Refs: "001,002"},
	}
	if err := d.UpsertSkills(skills); err != nil {
		t.Fatalf("UpsertSkills: %v", err)
	}
	sk, err := d.GetSkill("首消水符石盾", "enemy")
	if err != nil || sk.Family != "屬性符石盾" || len(sk.Tags) != 1 {
		t.Fatalf("GetSkill = %+v, %v", sk, err)
	}
	fams, err := d.EnemyFamilies()
	if err != nil || len(fams) != 1 || fams[0].Family != "屬性符石盾" || fams[0].Count != 1 {
		t.Errorf("EnemyFamilies = %+v, %v", fams, err)
	}
	es, err := d.EnemySkills("水符石", "", 10)
	if err != nil || len(es) != 1 {
		t.Errorf("EnemySkills = %+v, %v", es, err)
	}
	// 重新 upsert 同一技能（名稱唯一鍵）不應產生重複
	if err := d.UpsertSkills(skills[:1]); err != nil {
		t.Fatal(err)
	}
	if n := d.Stats; n == nil {
		t.Fatal("Stats 不應為 nil")
	}
	stats, _ := d.Stats()
	if stats["skills"].(int64) != 2 {
		t.Errorf("skills 數量 = %v，期望 2", stats["skills"])
	}
}

func TestStagesWithWaves(t *testing.T) {
	d := testDB(t)
	st := model.Stage{
		Page: "一諾千金", Name: "誓言的重量 地獄級", Category: "地獄級", Stamina: 50, Battles: 7,
		Waves: []model.Wave{
			{Idx: 1, Round: "1", CardID: 367, EnemyName: "戒律守衛", Damage: "7752", HP: "1086570", Def: "660", CD: "2",
				ESIDs: []string{"853"}, ESNames: []string{"中毒 50%"}},
			{Idx: 2, Round: "7-1", CardID: 1077, EnemyName: "弗爾克范格女皇", Flags: []string{"雙血", "掉落"},
				ESIDs: []string{"909", "911"}, ESNames: []string{"首消水符石盾", "隨機轉珠"}},
		},
	}
	if err := d.UpsertStages([]model.Stage{st}); err != nil {
		t.Fatalf("UpsertStages: %v", err)
	}
	found, err := d.FindStages("誓言的重量 地獄級", 5)
	if err != nil || len(found) != 1 {
		t.Fatalf("FindStages = %d 筆, %v", len(found), err)
	}
	if len(found[0].Waves) != 2 || found[0].Waves[1].ESIDs[1] != "911" {
		t.Errorf("波次資料錯誤：%+v", found[0].Waves)
	}
	if found[0].Waves[0].Round != "1" || found[0].Waves[1].Round != "7-1" || len(found[0].Waves[1].Flags) != 2 {
		t.Errorf("波次回合/Flags 還原錯誤：%+v", found[0].Waves)
	}
	// 以頁面名查詢
	found, err = d.FindStages("一諾千金", 5)
	if err != nil || len(found) != 1 {
		t.Errorf("以頁面查詢失敗：%d 筆, %v", len(found), err)
	}

	// 更新同關卡：波次應全量替換
	st.Stamina = 60
	st.Waves = st.Waves[:1]
	if err := d.UpsertStages([]model.Stage{st}); err != nil {
		t.Fatal(err)
	}
	found, _ = d.FindStages("誓言的重量 地獄級", 5)
	if len(found) != 1 || found[0].Stamina != 60 || len(found[0].Waves) != 1 {
		t.Errorf("更新後資料錯誤：%+v", found)
	}

	list, err := d.ListStages("地獄", "", 10)
	if err != nil || len(list) != 1 {
		t.Errorf("ListStages = %d 筆, %v", len(list), err)
	}
}

func TestSkillsSameNameCoexistAcrossSources(t *testing.T) {
	d := testDB(t)
	// 同名敵技可能同時存在於多個 ES 模板（例如 ES50 與 ES854 都叫「無法控制」），
	// 以 (name, kind, src_id) 為唯一鍵時必須各自保留。
	skills := []model.Skill{
		{Name: "無法控制", Kind: "enemy", SrcID: "50", WikiPage: "Template:ES50", Effect: "效果甲"},
		{Name: "無法控制", Kind: "enemy", SrcID: "854", WikiPage: "Template:ES854", Effect: "效果乙"},
	}
	if err := d.UpsertSkills(skills); err != nil {
		t.Fatalf("UpsertSkills: %v", err)
	}
	var n int
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM skills WHERE name = '無法控制'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("同名敵技列數 = %d，期望 2（不同 ES 來源須並存）", n)
	}
	got, err := d.GetSkill("無法控制", "enemy")
	if err != nil {
		t.Fatalf("GetSkill: %v", err)
	}
	if !strings.HasPrefix(got.WikiPage, "Template:ES") {
		t.Errorf("GetSkill 應優先回傳 ES 模板列：%+v", got)
	}
}

func TestGetSkillSlashFallback(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertSkills([]model.Skill{{Name: "聖劍", Kind: "active", Effect: "x"}}); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetSkill("聖劍/2621", "")
	if err != nil {
		t.Fatalf("斜線子頁名應回退到主技能：%v", err)
	}
	if got.Name != "聖劍" {
		t.Errorf("Name = %q，期望 聖劍", got.Name)
	}
}

func TestCardsWithSkillSecondActive(t *testing.T) {
	d := testDB(t)
	cards := []model.Card{
		{ID: 1, Name: "單技卡", ActiveSkill: "甲"},
		{ID: 2, Name: "雙技卡", ActiveSkill: "甲", ActiveSkill2: "乙"},
	}
	if err := d.UpsertCards(cards); err != nil {
		t.Fatal(err)
	}
	owners, err := d.CardsWithSkill("乙", "active", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(owners) != 1 || owners[0].ID != 2 {
		t.Errorf("CardsWithSkill(乙) = %+v，期望只有雙技卡", owners)
	}
}

func TestPruneStages(t *testing.T) {
	d := testDB(t)
	stages := []model.Stage{
		{Page: "某頁", Name: "青龍", Waves: []model.Wave{{Idx: 1, CardID: 1}}},
		{Page: "某頁", Name: "白虎", Waves: []model.Wave{{Idx: 1, CardID: 2}}},
	}
	if err := d.UpsertStages(stages); err != nil {
		t.Fatal(err)
	}
	n, err := d.PruneStages([]string{"某頁"}, []model.Stage{{Page: "某頁", Name: "青龍"}})
	if err != nil {
		t.Fatalf("PruneStages: %v", err)
	}
	if n != 1 {
		t.Errorf("刪除數 = %d，期望 1", n)
	}
	var cnt int
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM stages`).Scan(&cnt); err != nil || cnt != 1 {
		t.Errorf("stages 列數 = %d（%v），期望 1", cnt, err)
	}
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM stage_waves`).Scan(&cnt); err != nil || cnt != 1 {
		t.Errorf("stage_waves 列數 = %d（%v），期望 1", cnt, err)
	}
	hits, err := d.Search(SearchOptions{Query: "白虎", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Errorf("已刪關卡仍可檢索：%+v", hits)
	}
	if hits, _ := d.Search(SearchOptions{Query: "青龍", Kind: "stage", Limit: 5}); len(hits) != 1 {
		t.Errorf("保留關卡應可檢索：%+v", hits)
	}
}

func TestTagsTaxonomyAndCounters(t *testing.T) {
	d := testDB(t)
	tags := []model.Tag{
		{Slug: "fixed-board", Name: "固定版面", Kind: "card", Src: "builtin"},
		{Slug: "attr-rune-shield", Name: "屬性符石盾", Kind: "enemy", Family: "屬性符石盾", Src: "builtin",
			Counters: []model.Counter{
				{Type: "card_tag", Value: "fixed-board", Note: "固定版面直接排好所需符石"},
				{Type: "strategy", Value: "攜帶轉珠技能集中消除指定屬性符石"},
			}},
	}
	if err := d.UpsertTags(tags); err != nil {
		t.Fatalf("UpsertTags: %v", err)
	}
	got, err := d.ResolveTag("固定版面")
	if err != nil || got.Slug != "fixed-board" {
		t.Fatalf("ResolveTag = %+v, %v", got, err)
	}
	enemyTag, err := d.ResolveTag("屬性符石盾")
	if err != nil || len(enemyTag.Counters) != 2 {
		t.Fatalf("敵技標籤 counters = %+v, %v", enemyTag, err)
	}

	// 以中文名反查卡片標籤
	if err := d.UpsertCards([]model.Card{{ID: 2, Name: "排珠卡", Tags: []string{"fixed-board"}}}); err != nil {
		t.Fatal(err)
	}
	cards, err := d.CardsByTag("固定版面", 10)
	if err != nil || len(cards) != 1 || cards[0].ID != 2 {
		t.Errorf("CardsByTag = %+v, %v", cards, err)
	}

	all, err := d.ListTags("")
	if err != nil || len(all) != 2 {
		t.Errorf("ListTags = %d 筆, %v", len(all), err)
	}
}

func TestAliases(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertCards([]model.Card{{ID: 3, Name: "三太子"}}); err != nil {
		t.Fatal(err)
	}
	if err := d.ReplaceAliases("card", map[string]AliasRef{
		"蓮藕仔": {ID: 3, Key: "三太子"},
	}); err != nil {
		t.Fatal(err)
	}
	got, how, err := d.GetCard("蓮藕仔")
	if err != nil || how != "alias" || got.ID != 3 {
		t.Errorf("別名解析 = %+v, %q, %v", got, how, err)
	}
}

func TestStatsKeys(t *testing.T) {
	d := testDB(t)
	stats, err := d.Stats()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"cards", "skills", "stages", "tags", "db_path"} {
		if _, ok := stats[k]; !ok {
			t.Errorf("Stats 缺少 %q", k)
		}
	}
	if !strings.Contains(stats["db_path"].(string), "tos.db") {
		t.Errorf("db_path 異常：%v", stats["db_path"])
	}
}
