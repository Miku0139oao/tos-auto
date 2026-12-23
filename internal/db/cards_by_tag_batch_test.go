package db

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

// CardsByTagBatch 必須與逐標籤 CardsByTag 的結果（含排序與 limit）完全一致。
func TestCardsByTagBatchMatchesCardsByTag(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertTags([]model.Tag{
		{Slug: "ignore-puzzle-shield", Name: "無視拼圖盾", Kind: "card", Src: "builtin"},
		{Slug: "ignore-cross-shield", Name: "無視十字盾", Kind: "card", Src: "builtin"},
		{Slug: "empty-tag", Name: "空標籤", Kind: "card", Src: "builtin"},
		// 名稱等於另一個標籤的 slug：tagSlugs 會展開成多 slug，走單標籤退回路徑。
		{Slug: "cross-alias", Name: "ignore-cross-shield", Kind: "card", Src: "builtin"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertCards([]model.Card{
		{ID: 1, Name: "排珠甲", Star: 6, Tags: []string{"ignore-puzzle-shield"}},
		{ID: 2, Name: "排珠乙", Star: 7, Tags: []string{"ignore-puzzle-shield"}},
		{ID: 3, Name: "排珠丙 ‧ 造型", Star: 8, Tags: []string{"ignore-puzzle-shield"}},
		{ID: 4, Name: "十字丁", Star: 5, Tags: []string{"ignore-cross-shield"}},
		{ID: 5, Name: "十字戊", Star: 8, Tags: []string{"ignore-cross-shield"}},
	}); err != nil {
		t.Fatal(err)
	}
	// 通關次數：卡 1 的總出場數最高卻有造型以外排序；改以卡 4 驗證 appearances 優先於星數。
	if _, err := d.SQL().Exec(`INSERT INTO extreme_card_stats(sheet_id, gid, stage_id, card_id, appearances) VALUES
		('s','g',1,4,50), ('s','g',1,5,3), ('s','g',2,4,7)`); err != nil {
		t.Fatal(err)
	}
	tags := []string{"ignore-puzzle-shield", "ignore-cross-shield", "empty-tag", "cross-alias", "ignore-puzzle-shield", "不存在的標籤"}
	got, err := d.CardsByTagBatch(tags, 2)
	if err != nil {
		t.Fatalf("CardsByTagBatch: %v", err)
	}
	for _, tag := range []string{"ignore-puzzle-shield", "ignore-cross-shield", "empty-tag", "cross-alias", "不存在的標籤"} {
		want, err := d.CardsByTag(tag, 2)
		if err != nil {
			t.Fatalf("CardsByTag(%s): %v", tag, err)
		}
		gotList := got[tag]
		if len(gotList) != len(want) {
			t.Fatalf("tag %s: 筆數 %d，期望 %d（want=%+v got=%+v）", tag, len(gotList), len(want), want, gotList)
		}
		for i := range want {
			if gotList[i].ID != want[i].ID {
				t.Errorf("tag %s [%d]: ID %d，期望 %d", tag, i, gotList[i].ID, want[i].ID)
			}
		}
	}
	// 排序：卡 3（造型）排最後，卡 2（7★）先於卡 1（6★）→ 卡 2、卡 1 為前 2。
	if cs := got["ignore-puzzle-shield"]; len(cs) != 2 || cs[0].ID != 2 || cs[1].ID != 1 {
		t.Errorf("ignore-puzzle-shield 前 2 名 = %+v，期望 [2 1]", cs)
	}
	// 排珠丙為造型卡，即使 8★ 也不應進前 2。
	if cs := got["ignore-cross-shield"]; len(cs) != 2 || cs[0].ID != 4 || cs[1].ID != 5 {
		t.Errorf("ignore-cross-shield 前 2 名 = %+v，期望 [4 5]（appearances 優先）", cs)
	}
}

// 「場景技能/<id>」「敵人技能/<id>」「Template:WS<N>」「Template:ES<N>」等維基頁面式
// 引用應以數字部分（skills.src_id）解析；查無此編號回 sql.ErrNoRows。
func TestGetSkillResolvesWikiPageRefs(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertSkills([]model.Skill{
		{Name: "心動臨界", Kind: "enemy", SrcID: "10973", Family: "場景技能/10973", WikiPage: "Template:WS10973", Effect: "悸動指數 -20"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, ident := range []string{"場景技能/10973", "敵人技能/10973", "Template:WS10973", "Template:ES10973"} {
		for _, kind := range []string{"", "enemy"} {
			got, err := d.GetSkill(ident, kind)
			if err != nil || got == nil || got.Name != "心動臨界" {
				t.Errorf("GetSkill(%q, %q) = %+v, %v，期望 心動臨界", ident, kind, got, err)
			}
		}
	}
	if _, err := d.GetSkill("場景技能/99999", "enemy"); err != sql.ErrNoRows {
		t.Errorf("查無此場景技能編號應 ErrNoRows，得到 %v", err)
	}
	// kind 硬過濾仍作用於頁面式引用。
	if _, err := d.GetSkill("場景技能/10973", "active"); err != sql.ErrNoRows {
		t.Errorf("kind=active 不應命中 enemy 場景技：%v", err)
	}
}

func TestSkillByID(t *testing.T) {
	d := testDB(t)
	skills := []model.Skill{
		{Name: "甲技", Kind: "enemy", SrcID: "301"},
		{Name: "乙技", Kind: "enemy", SrcID: "302"},
	}
	if err := d.UpsertSkills(skills); err != nil {
		t.Fatal(err)
	}
	s1 := skills[0].ID
	if s1 == 0 {
		t.Fatal("UpsertSkills 未回填 id")
	}
	got, err := d.SkillByID(s1)
	if err != nil || got == nil || got.Name != "甲技" {
		t.Fatalf("SkillByID(%d) = %+v, %v", s1, got, err)
	}
	if got, err := d.SkillByID(999999); err != nil || got != nil {
		t.Errorf("SkillByID(不存在) = %+v, %v，期望 nil, nil", got, err)
	}
	if got, err := d.SkillByID(0); err != nil || got != nil {
		t.Errorf("SkillByID(0) = %+v, %v，期望 nil, nil", got, err)
	}
}

// 舊庫（v31）→ v35：skills.name 的維基 HTML／粗體標記應被正規化且同步重寫 FTS；
// 若同鍵已有正規化列則不改寫（避免 UNIQUE 衝突）。
func TestMigrateCleansSkillNameMarkup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertSkills([]model.Skill{
		{Name: `<span style="color: yellow;">'''心動臨界'''</span>`, Kind: "enemy", SrcID: "10973",
			WikiPage: "Template:WS10973", Family: "場景技能/10973", Effect: "悸動指數 -20"},
		{Name: "<br>⓵ 進場⇒吸取龍脈儀<br>⓶ 扣血100%", Kind: "enemy", SrcID: "6502",
			WikiPage: "Template:ES6502", Effect: "封王核心"},
	}); err != nil {
		t.Fatal(err)
	}
	// 模擬舊庫（v31）：名稱尚未清理。
	if _, err := d.SQL().Exec(`UPDATE meta SET value = '31' WHERE key = 'schema_version'`); err != nil {
		t.Fatal(err)
	}
	d.Close()

	d2, err := Open(path)
	if err != nil {
		t.Fatalf("重新 Open（觸發 v35 遷移）: %v", err)
	}
	defer d2.Close()

	var name string
	if err := d2.SQL().QueryRow(`SELECT name FROM skills WHERE src_id = '10973'`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "心動臨界" {
		t.Errorf("skills.name = %q，期望 心動臨界", name)
	}
	if got, err := d2.GetSkill("心動臨界", "enemy"); err != nil || got == nil || got.SrcID != "10973" {
		t.Errorf("清理後 GetSkill(心動臨界) = %+v, %v", got, err)
	}
	if err := d2.SQL().QueryRow(`SELECT name FROM skills WHERE src_id = '6502'`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if want := "⓵ 進場⇒吸取龍脈儀 ⓶ 扣血100%"; name != want {
		t.Errorf("多行名稱正規化 = %q，期望 %q", name, want)
	}
	// FTS 的 ref_key 與可檢索性同步（不殘留 HTML 名稱）。
	hits, err := d2.Search(SearchOptions{Query: "心動臨界", Kind: "skill", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Name != "心動臨界" {
		t.Errorf("FTS 檢索未同步清理：%+v", hits)
	}
	var ftsHTML int
	if err := d2.SQL().QueryRow(`SELECT COUNT(*) FROM fts WHERE kind = 'skill' AND (ref_key LIKE '%<%' OR ref_key LIKE '%''''%')`).Scan(&ftsHTML); err != nil {
		t.Fatal(err)
	}
	if ftsHTML != 0 {
		t.Errorf("FTS 仍殘留 %d 列 HTML 名稱", ftsHTML)
	}
	var ver string
	if err := d2.SQL().QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&ver); err != nil || ver != strconv.Itoa(schemaVersion) {
		t.Errorf("schema_version = %q, %v，期望 %d", ver, err, schemaVersion)
	}
}

// 若同 (name, kind, src_id) 已有正規化後的列，遷移應略過舊 HTML 列而不是報 UNIQUE 錯。
func TestMigrateCleansSkillNameMarkupSkipsExistingCleanRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertSkills([]model.Skill{
		{Name: "心動臨界", Kind: "enemy", SrcID: "10973", WikiPage: "Template:WS10973"},
		{Name: `<span style="color: yellow;">心動臨界</span>`, Kind: "enemy", SrcID: "10973", WikiPage: "Template:WS10973-old"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SQL().Exec(`UPDATE meta SET value = '31' WHERE key = 'schema_version'`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d2, err := Open(path)
	if err != nil {
		t.Fatalf("遷移不應因同鍵衝突失敗：%v", err)
	}
	defer d2.Close()
	var dirty int
	if err := d2.SQL().QueryRow(`SELECT COUNT(*) FROM skills WHERE name LIKE '%<%'`).Scan(&dirty); err != nil {
		t.Fatal(err)
	}
	if dirty != 1 {
		t.Errorf("衝突列應保留原樣（1 列），實際 %d", dirty)
	}
	var leftover string
	if err := d2.SQL().QueryRow(`SELECT name FROM skills WHERE name LIKE '%<%'`).Scan(&leftover); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(leftover, "<span") {
		t.Errorf("衝突時應保留舊列不改寫，實際 %q", leftover)
	}
}
