package db

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

// ───────────────────────── 校準／等價圖（F16–F20） ─────────────────────────

func reviewMonstersRow(id int64, overrides map[int]string) string {
	parts := make([]string, 85)
	for i := range parts {
		parts[i] = "0"
	}
	parts[0] = strconv.FormatInt(id, 10)
	for idx, v := range overrides {
		parts[idx] = v
	}
	return strings.Join(parts, "|")
}

func reviewSkinsRow(base, skin int64) string {
	parts := make([]string, 21)
	for i := range parts {
		parts[i] = "0"
	}
	parts[1] = strconv.FormatInt(base, 10)
	parts[18] = strconv.FormatInt(skin, 10)
	return strings.Join(parts, "|")
}

func insertOfficialAssetRow(t *testing.T, d *DB, table string, idx int, rowID int64, data string) {
	t.Helper()
	if _, err := d.sql.Exec(`INSERT INTO official_assets(table_name, idx, row_id, data) VALUES (?, ?, ?, ?)`,
		table, idx, rowID, data); err != nil {
		t.Fatalf("insert official_assets %s idx=%d: %v", table, idx, err)
	}
}

func idSetOf(ids []int64) map[int64]bool {
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}

// F16：形態切換配對讀 monsters swapMonsterId（欄位 51），不得讀 skip34（欄位 34，進化下一階）。
func TestReviewFixSwitchPairUsesSwapMonsterColumn(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertCards([]model.Card{
		{ID: 1021, Name: "費雷", Attr: "水", Race: "神族", Star: 7},
		{ID: 1022, Name: "提爾", Attr: "火", Race: "神族", Star: 7},
		{ID: 1, Name: "進化一", Attr: "水", Race: "人類", Star: 5},
		{ID: 2, Name: "進化二", Attr: "水", Race: "人類", Star: 6},
		{ID: 3, Name: "進化三", Attr: "水", Race: "人類", Star: 7},
		{ID: 4, Name: "進化四", Attr: "水", Race: "人類", Star: 8},
		{ID: 408, Name: "進化五", Attr: "水", Race: "人類", Star: 9},
	}); err != nil {
		t.Fatal(err)
	}
	insertOfficialAssetRow(t, d, "monsters", 0, 1021, reviewMonstersRow(1021, map[int]string{51: "1022"}))
	insertOfficialAssetRow(t, d, "monsters", 1, 1022, reviewMonstersRow(1022, map[int]string{51: "1021"}))
	// 模擬實際資料：p[34] 全是進化鏈下一階（非切換形態）。
	insertOfficialAssetRow(t, d, "monsters", 2, 1, reviewMonstersRow(1, map[int]string{34: "2"}))
	insertOfficialAssetRow(t, d, "monsters", 3, 2, reviewMonstersRow(2, map[int]string{34: "3"}))
	insertOfficialAssetRow(t, d, "monsters", 4, 3, reviewMonstersRow(3, map[int]string{34: "4"}))
	insertOfficialAssetRow(t, d, "monsters", 5, 4, reviewMonstersRow(4, map[int]string{34: "408"}))

	eq, err := d.EquivalentCardMap([]int64{1021})
	if err != nil {
		t.Fatal(err)
	}
	if got := eq[1021]; len(got) != 1 || got[0] != 1022 {
		t.Fatalf("EquivalentCardMap(1021) = %v，want [1022]", got)
	}
	eq2, err := d.EquivalentCardMap([]int64{1022})
	if err != nil || len(eq2[1022]) != 1 || eq2[1022][0] != 1021 {
		t.Fatalf("EquivalentCardMap(1022) = %v, err=%v，want [1021]", eq2[1022], err)
	}
	for _, id := range []int64{1, 2, 3, 4, 408} {
		eqBad, err := d.EquivalentCardMap([]int64{id})
		if err != nil {
			t.Fatal(err)
		}
		if len(eqBad[id]) != 0 {
			t.Fatalf("skip34 進化欄位不可被當成形態切換：EquivalentCardMap(%d) = %v", id, eqBad[id])
		}
	}
	if ids := d.loadSwitchPairIDs(1021); len(ids) != 1 || ids[0] != 1022 {
		t.Fatalf("loadSwitchPairIDs(1021) = %v，want [1022]", ids)
	}
	if ids := d.loadSwitchPairIDs(2); len(ids) != 0 {
		t.Fatalf("loadSwitchPairIDs(2) = %v，want 空（p[34] 不是 swap 欄）", ids)
	}

	c1021, _, err := d.GetCard("1021")
	if err != nil {
		t.Fatal(err)
	}
	syn, err := d.LoadCardSynergy(c1021)
	if err != nil {
		t.Fatal(err)
	}
	if syn == nil || len(syn.SwitchForms) != 1 || syn.SwitchForms[0].ID != 1022 {
		t.Fatalf("1021 SwitchForms = %+v，want [1022]", syn)
	}
	c2, _, err := d.GetCard("2")
	if err != nil {
		t.Fatal(err)
	}
	syn2, err := d.LoadCardSynergy(c2)
	if err != nil {
		t.Fatal(err)
	}
	if syn2 != nil && len(syn2.SwitchForms) != 0 {
		t.Fatalf("卡片 2 不應有切換形態：%+v", syn2.SwitchForms)
	}
}

// F17：combinedNormalSkills 的 partner 是欄位 4 typeValues（可逗號多值）；欄位 5 是技能 ID。
func TestReviewFixComboPartnersFromTypeValues(t *testing.T) {
	d := testDB(t)
	var cards []model.Card
	for _, id := range []int64{287, 202, 286, 651, 597, 656, 738, 2121, 2112, 2111, 2641} {
		cards = append(cards, model.Card{ID: int(id), Name: "卡" + strconv.FormatInt(id, 10), Attr: "火", Race: "神族", Star: 6})
	}
	if err := d.UpsertCards(cards); err != nil {
		t.Fatal(err)
	}
	insertOfficialAssetRow(t, d, "combinedNormalSkills", 0, 0, "1|287|50|specific|202|286|3.10")
	insertOfficialAssetRow(t, d, "combinedNormalSkills", 1, 0, "33|651|1|merge|597,656|738|7.20")
	insertOfficialAssetRow(t, d, "combinedNormalSkills", 2, 0, "225|2121|50|specific|2112,2111|2641|17.20")

	if ids := d.loadComboPartnerIDs(287); len(ids) != 1 || ids[0] != 202 {
		t.Fatalf("loadComboPartnerIDs(287) = %v，want [202]（不含技能 ID 286）", ids)
	}
	if ids := d.loadComboPartnerIDs(651); len(ids) != 2 || ids[0] != 597 || ids[1] != 656 {
		t.Fatalf("loadComboPartnerIDs(651) = %v，want [597 656]（不含技能 ID 738）", ids)
	}
	if ids := d.loadComboPartnerIDs(597); len(ids) != 1 || ids[0] != 651 {
		t.Fatalf("loadComboPartnerIDs(597) = %v，want [651]（反向多值查詢）", ids)
	}
	if ids := d.loadComboPartnerIDs(2121); len(ids) != 2 || ids[0] != 2112 || ids[1] != 2111 {
		t.Fatalf("loadComboPartnerIDs(2121) = %v，want [2112 2111]", ids)
	}
	if ids := d.loadComboPartnerIDs(2111); len(ids) != 1 || ids[0] != 2121 {
		t.Fatalf("loadComboPartnerIDs(2111) = %v，want [2121]", ids)
	}

	c287, _, err := d.GetCard("287")
	if err != nil {
		t.Fatal(err)
	}
	syn, err := d.LoadCardSynergy(c287)
	if err != nil {
		t.Fatal(err)
	}
	if syn == nil || len(syn.ComboPartners) != 1 || syn.ComboPartners[0].ID != 202 {
		t.Fatalf("287 ComboPartners = %+v，want [202]", syn)
	}
	c651, _, err := d.GetCard("651")
	if err != nil {
		t.Fatal(err)
	}
	syn651, err := d.LoadCardSynergy(c651)
	if err != nil {
		t.Fatal(err)
	}
	if syn651 == nil || len(syn651.ComboPartners) != 2 {
		t.Fatalf("651 ComboPartners = %+v，want 597、656", syn651)
	}
	for _, b := range syn651.ComboPartners {
		if b.ID == 738 {
			t.Fatalf("技能 ID 738 不可進 ComboPartners：%+v", syn651.ComboPartners)
		}
	}
}

// F18＋F19：merge_from 是 JSON 字串陣列，且合體關係必須進無向鄰接表。
func TestReviewFixMergeFromJSONAndEdges(t *testing.T) {
	// 解析器本身相容字串／數字陣列與空值。
	cases := []struct {
		raw  string
		want []int64
	}{
		{`["163","166"]`, []int64{163, 166}},
		{`[163,166]`, []int64{163, 166}},
		{``, nil},
		{`[]`, nil},
		{`not-json`, nil},
	}
	for _, c := range cases {
		got := parseMergeFromIDs(c.raw)
		if len(got) != len(c.want) {
			t.Fatalf("parseMergeFromIDs(%q) = %v，want %v", c.raw, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("parseMergeFromIDs(%q) = %v，want %v", c.raw, got, c.want)
			}
		}
	}

	d := testDB(t)
	if err := d.UpsertCards([]model.Card{
		{ID: 163, Name: "變異機械鯨鯊", Attr: "水", Race: "機械族", Star: 6, MergeTo: 620},
		{ID: 166, Name: "狂暴機械獅子", Attr: "火", Race: "機械族", Star: 6, MergeTo: 620},
		{ID: 169, Name: "野蠻機械犀牛", Attr: "木", Race: "機械族", Star: 6, MergeTo: 620},
		{ID: 172, Name: "重甲機械狼", Attr: "光", Race: "機械族", Star: 6, MergeTo: 620},
		{ID: 175, Name: "掠奪機械豹", Attr: "暗", Race: "機械族", Star: 6, MergeTo: 620},
		{ID: 620, Name: "超獸魔神", Attr: "水", Race: "機械族", Star: 7, MergeFrom: `["163","166","169","172","175"]`},
	}); err != nil {
		t.Fatal(err)
	}
	wantMaterials := []int64{163, 166, 169, 172, 175}

	eq620, err := d.EquivalentCardMap([]int64{620})
	if err != nil {
		t.Fatal(err)
	}
	set620 := idSetOf(eq620[620])
	for _, id := range wantMaterials {
		if !set620[id] {
			t.Fatalf("EquivalentCardMap(620) 缺少合體材料 %d：%v", id, eq620[620])
		}
	}
	eq163, err := d.EquivalentCardMap([]int64{163})
	if err != nil {
		t.Fatal(err)
	}
	if !idSetOf(eq163[163])[620] {
		t.Fatalf("EquivalentCardMap(163) 應含合體結果 620：%v", eq163[163])
	}

	c620, _, err := d.GetCard("620")
	if err != nil {
		t.Fatal(err)
	}
	syn620, err := d.LoadCardSynergy(c620)
	if err != nil {
		t.Fatal(err)
	}
	if syn620 == nil || len(syn620.MergeFrom) != len(wantMaterials) {
		t.Fatalf("620 MergeFrom = %+v，want 5 張材料", syn620)
	}
	gotMaterials := map[int64]bool{}
	for _, b := range syn620.MergeFrom {
		gotMaterials[b.ID] = true
	}
	for _, id := range wantMaterials {
		if !gotMaterials[id] {
			t.Fatalf("620 MergeFrom 缺少 %d：%+v", id, syn620.MergeFrom)
		}
	}
	c163, _, err := d.GetCard("163")
	if err != nil {
		t.Fatal(err)
	}
	syn163, err := d.LoadCardSynergy(c163)
	if err != nil {
		t.Fatal(err)
	}
	if syn163 == nil || syn163.MergeTo == nil || syn163.MergeTo.ID != 620 {
		t.Fatalf("163 MergeTo = %+v，want 620", syn163)
	}
}

// F20：查詢單一造型卡時，同本尊的其他造型卡也要互相連通。
func TestReviewFixMonsterSkinsAllVariantsConnected(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertCards([]model.Card{
		{ID: 408, Name: "莫莉", Attr: "水", Race: "人類", Star: 5},
		{ID: 6011, Name: "賢明魔導‧主任莫莉", Attr: "水", Race: "人類", Star: 6},
		{ID: 6016, Name: "女媧天石‧莫莉", Attr: "水", Race: "人類", Star: 6},
		{ID: 6043, Name: "破幻水術士‧莫莉", Attr: "水", Race: "人類", Star: 6},
	}); err != nil {
		t.Fatal(err)
	}
	insertOfficialAssetRow(t, d, "monsterSkins", 0, 0, reviewSkinsRow(408, 6011))
	insertOfficialAssetRow(t, d, "monsterSkins", 1, 0, reviewSkinsRow(408, 6016))
	insertOfficialAssetRow(t, d, "monsterSkins", 2, 0, reviewSkinsRow(408, 6043))

	want := []int64{408, 6011, 6016, 6043}
	for _, root := range want {
		eq, err := d.EquivalentCardMap([]int64{root})
		if err != nil {
			t.Fatal(err)
		}
		got := idSetOf(eq[root])
		for _, id := range want {
			if id == root {
				continue
			}
			if !got[id] {
				t.Fatalf("EquivalentCardMap(%d) 缺少同本尊造型 %d：%v", root, id, eq[root])
			}
		}
	}

	c6011, _, err := d.GetCard("6011")
	if err != nil {
		t.Fatal(err)
	}
	syn, err := d.LoadCardSynergy(c6011)
	if err != nil {
		t.Fatal(err)
	}
	if syn == nil {
		t.Fatal("LoadCardSynergy(6011) 回 nil，應含其他造型")
	}
	variants := map[int64]bool{}
	for _, v := range syn.SkinVariants {
		variants[v.ID] = true
	}
	for _, id := range []int64{408, 6016, 6043} {
		if !variants[id] {
			t.Fatalf("6011 SkinVariants 缺少 %d：%+v", id, syn.SkinVariants)
		}
	}
}

// ───────────────────────── 檢索／修剪／稽核 digest（F22–F25） ─────────────────────────

// F22：1F 只命中部分查詢詞時仍要補回文摘要（只用尚未在 1F 出現的詞查回文）。
func TestReviewFixFillReplyMatchesUsesMissingNeedles(t *testing.T) {
	d := openForumTestDB(t)
	if err := d.UpsertForumThread(&ForumThread{
		ThreadID: 800, Title: "【討論】十二月挑戰 LV.10 通關隊長彙整", Type: "討論",
		Body: "本月排行彙整：請大家留言補上通關紀錄。",
	}); err != nil {
		t.Fatalf("UpsertForumThread: %v", err)
	}
	if _, err := d.UpsertForumReplies(800, []ForumReply{
		{Floor: 48, Author: "A", Body: "11201/54/1 排行"},
	}, true); err != nil {
		t.Fatalf("UpsertForumReplies: %v", err)
	}
	hits, err := d.SearchForum("11201 排行", "", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("SearchForum = %+v, err=%v", hits, err)
	}
	if hits[0].ReplyFloor != 48 || !strings.Contains(hits[0].ReplyBody, "11201") {
		t.Fatalf("1F 只含「排行」時仍應以「11201」補回文：%+v", hits[0])
	}
}

// F23：PruneUsageBefore 的保留期 DELETE 失敗與非法日期不再靜默。
func TestReviewFixSaveAgentNoteConcurrentDedupe(t *testing.T) {
	d := testDB(t)
	// 公開子集沒有 users 表；agent_notes.user_id 無外鍵，直接以 user_id=7 測試去重。
	const workers = 16
	ids := make([]int, workers)
	errs := make([]error, workers)
	for round := 0; round < 5; round++ {
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				ids[i], errs[i] = d.SaveAgentNoteFor(7, AgentNote{Kind: "機制", Key: "拼圖盾", Text: "同內容並行去重", Source: "test"})
			}(i)
		}
		wg.Wait()
		for i := 0; i < workers; i++ {
			if errs[i] != nil {
				t.Fatalf("round %d worker %d: %v", round, i, errs[i])
			}
			if ids[i] != ids[0] {
				t.Fatalf("round %d 並行儲存同內容應回同一筆：%v", round, ids)
			}
		}
	}
	var n int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM agent_notes WHERE user_id = 7 AND kind = ? AND key = ? AND text = ?`,
		"機制", "拼圖盾", "同內容並行去重").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("去重後應只剩 1 列，得到 %d", n)
	}
}

// F28：極限關卡數不可把未對位 sentinel stage_id=0 當成一關。
func TestReviewFixTxReleasesConnectionOnPanic(t *testing.T) {
	d := testDB(t)
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("fn panic 應向外傳遞")
			}
		}()
		_ = d.Tx(func(tx *sql.Tx) error {
			if _, err := tx.Exec(`INSERT INTO meta(key, value) VALUES('tx_panic', 'x')`); err != nil {
				panic(err)
			}
			panic("boom")
		})
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var n int
	if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM meta WHERE key = 'tx_panic'`).Scan(&n); err != nil {
		t.Fatalf("panic 後交易未釋放連線（唯一連線被佔住）：%v", err)
	}
	if n != 0 {
		t.Fatalf("panic 的交易應回滾，meta 筆數 = %d", n)
	}
	if err := d.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO meta(key, value) VALUES('tx_ok', '1')`)
		return err
	}); err != nil {
		t.Fatalf("後續交易應可執行：%v", err)
	}
}
