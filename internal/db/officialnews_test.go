package db

import (
	"fmt"
	"sort"
	"testing"
)

func newsItem(id int64, title, pub, cat string, cats []string, html, text string) OfficialNews {
	return OfficialNews{
		ID:          id,
		Title:       title,
		URL:         fmt.Sprintf("https://towerofsaviors.com/%d/", id),
		PublishedAt: pub,
		ModifiedAt:  pub,
		Category:    cat,
		Categories:  cats,
		Summary:     text,
		ContentHTML: html,
		ContentText: text,
		Images:      []string{},
		FetchedAt:   "2026-12-17T00:00:00Z",
	}
}

func TestOfficialNewsUpsertAndGet(t *testing.T) {
	d := testDB(t)
	if ins, upd, err := d.UpsertOfficialNews(nil); err != nil || ins != 0 || upd != 0 {
		t.Fatalf("空清單 = (%d, %d, %v)", ins, upd, err)
	}
	item := newsItem(70236, "慶祝活動 2026.12.14~12.20", "2026-12-11T10:00:00Z", "慶祝活動", []string{"公告"},
		`<p>慶祝活動</p><img src="https://i0.wp.com/towerofsaviors.com/a.png?ssl=1&w=1200"/>`, "★ 第一彈")
	item.CoverURL = "https://i0.wp.com/towerofsaviors.com/cover.png?ssl=1&w=640"
	item.Images = []string{"https://i0.wp.com/towerofsaviors.com/a.png?ssl=1&w=1200"}
	item.Author = "小編"
	item.ModifiedAt = "2026-12-12T00:00:00Z"
	ins, upd, err := d.UpsertOfficialNews([]OfficialNews{item})
	if err != nil || ins != 1 || upd != 0 {
		t.Fatalf("Upsert = (%d, %d, %v)", ins, upd, err)
	}
	got, ok, err := d.GetOfficialNews(70236)
	if err != nil || !ok {
		t.Fatalf("GetOfficialNews ok=%v err=%v", ok, err)
	}
	if got.Title != item.Title || got.URL != item.URL || got.PublishedAt != item.PublishedAt || got.ModifiedAt != item.ModifiedAt ||
		got.Category != item.Category || got.Summary != item.Summary || got.CoverURL != item.CoverURL ||
		got.ContentHTML != item.ContentHTML || got.ContentText != item.ContentText || got.Author != item.Author || got.FetchedAt != item.FetchedAt {
		t.Errorf("欄位不符：\ngot  %+v\nwant %+v", got, item)
	}
	if len(got.Categories) != 1 || got.Categories[0] != "公告" || len(got.Images) != 1 || got.Images[0] != item.Images[0] {
		t.Errorf("切片欄位不符：%v / %v", got.Categories, got.Images)
	}

	// 同 ID 再寫＝更新，內容與切片都覆蓋。
	item.Title = "慶祝活動（更正）"
	item.Categories = []string{"公告", "遊戲新聞"}
	item.ContentText = "更正後"
	item.Images = []string{}
	ins, upd, err = d.UpsertOfficialNews([]OfficialNews{item})
	if err != nil || ins != 0 || upd != 1 {
		t.Fatalf("更新 = (%d, %d, %v)", ins, upd, err)
	}
	got, _, _ = d.GetOfficialNews(70236)
	if got.Title != "慶祝活動（更正）" || len(got.Categories) != 2 || got.ContentText != "更正後" || len(got.Images) != 0 {
		t.Errorf("更新後 = %+v", got)
	}

	// 清單查詢不載入內文。
	rows, total, err := d.ListOfficialNews(OfficialNewsFilter{})
	if err != nil || total != 1 || len(rows) != 1 {
		t.Fatalf("List = (%d, %d, %v)", len(rows), total, err)
	}
	if rows[0].ContentHTML != "" || rows[0].ContentText != "" {
		t.Errorf("清單不應載入內文：%q / %q", rows[0].ContentHTML, rows[0].ContentText)
	}
	if rows[0].Title != "慶祝活動（更正）" || len(rows[0].Categories) != 2 {
		t.Errorf("清單列 = %+v", rows[0])
	}

	// 不存在。
	if _, ok, err := d.GetOfficialNews(1); err != nil || ok {
		t.Errorf("GetOfficialNews(1) ok=%v err=%v，期望不存在", ok, err)
	}

	// 多筆一批：1 新增＋1 更新。
	item2 := newsItem(70237, "另一篇", "2026-12-12T10:00:00Z", "公告", nil, "<p>x</p>", "x")
	ins, upd, err = d.UpsertOfficialNews([]OfficialNews{item, item2})
	if err != nil || ins != 1 || upd != 1 {
		t.Fatalf("批次 = (%d, %d, %v)", ins, upd, err)
	}
	got, _, _ = d.GetOfficialNews(70237)
	if got.Categories == nil || len(got.Categories) != 0 {
		t.Errorf("空分類應解成空切片：%#v", got.Categories)
	}
}

func TestOfficialNewsListOrderAndPagination(t *testing.T) {
	d := testDB(t)
	var items []OfficialNews
	for i := 1; i <= 25; i++ {
		items = append(items, newsItem(int64(1000+i), fmt.Sprintf("文章 %02d", i),
			fmt.Sprintf("2026-12-%02dT10:00:00Z", i), "公告", []string{"公告"}, "", fmt.Sprintf("內文 %d", i)))
	}
	if _, _, err := d.UpsertOfficialNews(items); err != nil {
		t.Fatal(err)
	}
	// 預設新到舊、limit 20。
	rows, total, err := d.ListOfficialNews(OfficialNewsFilter{})
	if err != nil || total != 25 || len(rows) != 20 {
		t.Fatalf("預設 List = (%d, %d, %v)", len(rows), total, err)
	}
	if rows[0].ID != 1025 || rows[19].ID != 1006 {
		t.Errorf("排序不符：first=%d last=%d", rows[0].ID, rows[19].ID)
	}
	// limit > 100 一律回預設 20；負 limit 同。
	rows, _, _ = d.ListOfficialNews(OfficialNewsFilter{Limit: 101})
	if len(rows) != 20 {
		t.Errorf("limit=101 應回 20 筆，實得 %d", len(rows))
	}
	rows, _, _ = d.ListOfficialNews(OfficialNewsFilter{Limit: -1})
	if len(rows) != 20 {
		t.Errorf("limit=-1 應回 20 筆，實得 %d", len(rows))
	}
	// 分頁。
	rows, total, _ = d.ListOfficialNews(OfficialNewsFilter{Limit: 5, Offset: 20})
	if total != 25 || len(rows) != 5 || rows[0].ID != 1005 || rows[4].ID != 1001 {
		t.Errorf("Offset 20 = %d 筆 total=%d first=%v", len(rows), total, rows)
	}
	// 負 Offset 視為 0。
	rows, _, _ = d.ListOfficialNews(OfficialNewsFilter{Limit: 2, Offset: -5})
	if len(rows) != 2 || rows[0].ID != 1025 {
		t.Errorf("負 Offset = %+v", rows)
	}
	// Offset 超過總數 → 空清單（非 nil）、total 仍正確。
	rows, total, err = d.ListOfficialNews(OfficialNewsFilter{Limit: 5, Offset: 100})
	if err != nil || rows == nil || len(rows) != 0 || total != 25 {
		t.Errorf("超出範圍 rows=%#v total=%d err=%v", rows, total, err)
	}

	// 同發佈時間：依 id 由大到小。
	if _, _, err := d.UpsertOfficialNews([]OfficialNews{
		newsItem(2001, "同日 A", "2027-01-01T00:00:00Z", "公告", nil, "", "a"),
		newsItem(2002, "同日 B", "2027-01-01T00:00:00Z", "公告", nil, "", "b"),
	}); err != nil {
		t.Fatal(err)
	}
	rows, _, _ = d.ListOfficialNews(OfficialNewsFilter{Limit: 2})
	if len(rows) != 2 || rows[0].ID != 2002 || rows[1].ID != 2001 {
		t.Errorf("同日排序 = %v", []int64{rows[0].ID, rows[1].ID})
	}
}

func TestOfficialNewsFilters(t *testing.T) {
	d := testDB(t)
	if _, _, err := d.UpsertOfficialNews([]OfficialNews{
		newsItem(1, "慶祝活動 第一彈", "2026-12-01T10:00:00Z", "慶祝活動", []string{"公告"}, "", "登入送魔法石 折扣 50% 優惠"),
		newsItem(2, "公告 系統維護", "2026-12-05T10:00:00Z", "公告", []string{"公告", "遊戲新聞"}, "", "慶祝 魔法石 折扣 500 優惠"),
		newsItem(3, "新聞稿 新角色", "2026-12-10T10:00:00Z", "新聞稿", []string{"新聞稿", "遊戲新聞"}, "", "全新角色登場"),
		newsItem(4, "舊文", "2014-01-01T10:00:00Z", "其他", nil, "", "久久以前"),
	}); err != nil {
		t.Fatal(err)
	}
	ids := func(rows []OfficialNews) []int64 {
		out := make([]int64, 0, len(rows))
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	cases := []struct {
		name string
		f    OfficialNewsFilter
		want []int64
	}{
		{"全部", OfficialNewsFilter{}, []int64{3, 2, 1, 4}},
		{"主要分類 慶祝活動", OfficialNewsFilter{Category: "慶祝活動"}, []int64{1}},
		{"官方分類 公告（含 json_each）", OfficialNewsFilter{Category: "公告"}, []int64{2, 1}},
		{"官方分類 遊戲新聞", OfficialNewsFilter{Category: "遊戲新聞"}, []int64{3, 2}},
		{"官方分類 新聞稿", OfficialNewsFilter{Category: "新聞稿"}, []int64{3}},
		{"不存在的分類", OfficialNewsFilter{Category: "不存在"}, []int64{}},
		{"分類去空白", OfficialNewsFilter{Category: "  公告  "}, []int64{2, 1}},
		{"單詞（標題命中）", OfficialNewsFilter{Query: "維護"}, []int64{2}},
		{"單詞（內文命中）", OfficialNewsFilter{Query: "角色"}, []int64{3}},
		{"多詞全部需命中", OfficialNewsFilter{Query: "慶祝 魔法石"}, []int64{2, 1}},
		{"多詞其一不中", OfficialNewsFilter{Query: "慶祝 角色"}, []int64{}},
		{"LIKE 萬用字元被跳脫 %", OfficialNewsFilter{Query: "50%"}, []int64{1}},
		{"LIKE 底線被跳脫", OfficialNewsFilter{Query: "慶_活動"}, []int64{}},
		{"反斜線", OfficialNewsFilter{Query: `\`}, []int64{}},
		{"since 含當日", OfficialNewsFilter{Since: "2026-12-05T10:00:00Z"}, []int64{3, 2}},
		{"before 不含當日", OfficialNewsFilter{Before: "2026-12-05T10:00:00Z"}, []int64{1, 4}},
		{"時間窗", OfficialNewsFilter{Since: "2026-12-02T00:00:00Z", Before: "2026-12-10T10:00:00Z"}, []int64{2}},
		{"分類＋關鍵字", OfficialNewsFilter{Category: "遊戲新聞", Query: "魔法石"}, []int64{2}},
		{"分類＋since", OfficialNewsFilter{Category: "公告", Since: "2026-12-03T00:00:00Z"}, []int64{2}},
	}
	for _, c := range cases {
		rows, total, err := d.ListOfficialNews(c.f)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		got := ids(rows)
		if int(total) != len(c.want) || fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: got %v total=%d，want %v", c.name, got, total, c.want)
		}
	}
}

func TestOfficialNewsCategories(t *testing.T) {
	d := testDB(t)
	if _, _, err := d.UpsertOfficialNews([]OfficialNews{
		newsItem(1, "慶祝活動 一", "2026-12-01T10:00:00Z", "慶祝活動", []string{"公告"}, "", "a"),
		newsItem(2, "公告 一", "2026-12-02T10:00:00Z", "公告", []string{"公告", "遊戲新聞"}, "", "b"),
		newsItem(3, "公告 二", "2026-12-03T10:00:00Z", "公告", []string{"公告"}, "", "c"),
		newsItem(4, "新聞稿", "2026-12-04T10:00:00Z", "新聞稿", []string{"新聞稿", "遊戲新聞"}, "", "d"),
	}); err != nil {
		t.Fatal(err)
	}
	cats, err := d.OfficialNewsCategories()
	if err != nil {
		t.Fatal(err)
	}
	// 公告：主要 2、官方分類 3 → 取 3；遊戲新聞：2；慶祝活動 1、新聞稿 1（同量依名稱，慶 U+6176 < 新 U+65B0）。
	want := []OfficialNewsCategory{
		{Name: "公告", Count: 3},
		{Name: "遊戲新聞", Count: 2},
		{Name: "慶祝活動", Count: 1},
		{Name: "新聞稿", Count: 1},
	}
	if fmt.Sprint(cats) != fmt.Sprint(want) {
		t.Errorf("categories = %v，期望 %v", cats, want)
	}
	// 空資料庫回空切片不是 nil。
	empty := testDB(t)
	if cats, err := empty.OfficialNewsCategories(); err != nil || cats == nil || len(cats) != 0 {
		t.Errorf("空庫 categories = %#v err=%v", cats, err)
	}
}

func TestOfficialNewsIDsCountAndDeleteExcept(t *testing.T) {
	d := testDB(t)
	if n, err := d.CountOfficialNews(); err != nil || n != 0 {
		t.Fatalf("空庫 Count = (%d, %v)", n, err)
	}
	var items []OfficialNews
	for i := int64(1); i <= 5; i++ {
		items = append(items, newsItem(i, fmt.Sprintf("n%d", i), "2026-12-01T10:00:00Z", "公告", nil, "", "x"))
	}
	if _, _, err := d.UpsertOfficialNews(items); err != nil {
		t.Fatal(err)
	}
	if n, err := d.CountOfficialNews(); err != nil || n != 5 {
		t.Fatalf("Count = (%d, %v)", n, err)
	}
	ids, err := d.OfficialNewsIDs()
	if err != nil || len(ids) != 5 {
		t.Fatalf("IDs = %v err=%v", ids, err)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if fmt.Sprint(ids) != "[1 2 3 4 5]" {
		t.Errorf("IDs = %v", ids)
	}
	// 保留 1、3 → 刪 3 筆。
	del, err := d.DeleteOfficialNewsExcept(map[int64]struct{}{1: {}, 3: {}})
	if err != nil || del != 3 {
		t.Fatalf("DeleteExcept = (%d, %v)", del, err)
	}
	ids, _ = d.OfficialNewsIDs()
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if fmt.Sprint(ids) != "[1 3]" {
		t.Errorf("刪除後 IDs = %v", ids)
	}
	// 全部保留 → 刪 0。
	if del, err := d.DeleteOfficialNewsExcept(map[int64]struct{}{1: {}, 3: {}, 99: {}}); err != nil || del != 0 {
		t.Errorf("全保留 = (%d, %v)", del, err)
	}
	// 空集合 → 全刪。
	if del, err := d.DeleteOfficialNewsExcept(map[int64]struct{}{}); err != nil || del != 2 {
		t.Errorf("空集合 = (%d, %v)", del, err)
	}
	if n, _ := d.CountOfficialNews(); n != 0 {
		t.Errorf("全刪後剩 %d", n)
	}

	// 分塊刪除（> 400 筆）。
	var many []OfficialNews
	for i := int64(1); i <= 450; i++ {
		many = append(many, newsItem(i, fmt.Sprintf("m%d", i), "2026-12-01T10:00:00Z", "公告", nil, "", "x"))
	}
	if _, _, err := d.UpsertOfficialNews(many); err != nil {
		t.Fatal(err)
	}
	del, err = d.DeleteOfficialNewsExcept(map[int64]struct{}{450: {}})
	if err != nil || del != 449 {
		t.Fatalf("分塊刪除 = (%d, %v)", del, err)
	}
	if ids, _ := d.OfficialNewsIDs(); len(ids) != 1 || ids[0] != 450 {
		t.Errorf("分塊刪除後 IDs = %v", ids)
	}
}

func TestOfficialNewsModified(t *testing.T) {
	d := testDB(t)
	empty, err := d.OfficialNewsModified()
	if err != nil || len(empty) != 0 {
		t.Fatalf("空表 = (%v, %v)", empty, err)
	}
	a := newsItem(101, "甲", "2026-12-10T10:00:00Z", "公告", nil, "<p>a</p>", "a")
	b := newsItem(102, "乙", "2026-12-11T10:00:00Z", "公告", nil, "<p>b</p>", "b")
	b.ModifiedAt = "2026-12-12T08:30:00Z"
	if _, _, err := d.UpsertOfficialNews([]OfficialNews{a, b}); err != nil {
		t.Fatal(err)
	}
	got, err := d.OfficialNewsModified()
	if err != nil {
		t.Fatalf("OfficialNewsModified: %v", err)
	}
	if len(got) != 2 || got[101] != "2026-12-10T10:00:00Z" || got[102] != "2026-12-12T08:30:00Z" {
		t.Errorf("got = %v", got)
	}
	// 更新後 modified_at 隨之改變。
	b.ModifiedAt = "2026-12-13T00:00:00Z"
	if _, upd, err := d.UpsertOfficialNews([]OfficialNews{b}); err != nil || upd != 1 {
		t.Fatalf("更新 = (%d, %v)", upd, err)
	}
	got, _ = d.OfficialNewsModified()
	if got[102] != "2026-12-13T00:00:00Z" || got[101] != "2026-12-10T10:00:00Z" {
		t.Errorf("更新後 got = %v", got)
	}
}
