package db

import "testing"

// 更新時內文為空：DB 保留舊內文，FTS 也必須保留舊內文的索引。
func TestUpsertEmptyBodyKeepsFTS(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertForumThread(&ForumThread{ThreadID: 1, Title: "排珠心得", Body: "排珠與龍刻的基本觀念"}); err != nil {
		t.Fatalf("第一次寫入: %v", err)
	}
	if err := d.UpsertForumThread(&ForumThread{ThreadID: 1, Title: "排珠心得（更新）"}); err != nil {
		t.Fatalf("空內文更新: %v", err)
	}
	th, err := d.GetForumThread(1)
	if err != nil {
		t.Fatalf("GetForumThread: %v", err)
	}
	if th.Body != "排珠與龍刻的基本觀念" {
		t.Fatalf("DB 內文被清空：%q", th.Body)
	}
	// 另一篇只含「龍刻」：若 FTS 用空內文重建，AND 查詢會落空並退到 OR，
	// 結果只剩第二篇，這條測試就會抓到第一篇不見了。
	if err := d.UpsertForumThread(&ForumThread{ThreadID: 2, Title: "龍刻入門", Body: "龍刻的種類與用法"}); err != nil {
		t.Fatalf("第二篇寫入: %v", err)
	}
	hits, err := d.SearchForum("排珠 龍刻", "", 10)
	if err != nil {
		t.Fatalf("SearchForum: %v", err)
	}
	found := false
	for _, h := range hits {
		if h.ThreadID == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("空內文更新後，舊內文從索引消失：hits=%+v", hits)
	}
}

// 沒有列表旗標的 upsert 不應把既有置頂清掉。
func TestUpsertPreservesPinned(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertForumThread(&ForumThread{ThreadID: 3, Title: "置頂文", Body: "x", Pinned: true}); err != nil {
		t.Fatalf("寫入: %v", err)
	}
	if err := d.UpsertForumThread(&ForumThread{ThreadID: 3, Title: "置頂文", Body: "y"}); err != nil {
		t.Fatalf("更新: %v", err)
	}
	th, err := d.GetForumThread(3)
	if err != nil {
		t.Fatalf("GetForumThread: %v", err)
	}
	if !th.Pinned {
		t.Fatal("pinned 被清成 false")
	}
	if th.Body != "y" {
		t.Fatalf("內文未更新：%q", th.Body)
	}
}

// 更新時只帶部分欄位：空字串／零值不覆蓋既有資料（與原 ON CONFLICT CASE 語意相同）。
func TestUpsertForumThreadKeepsExistingFields(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertForumThread(&ForumThread{
		ThreadID: 7, Title: "完整", Type: "攻略", SubBoard: "攻略心得",
		Author: "小明", PostedAt: "2026-01-02", GP: 12, Replies: 34, Body: "內文",
	}); err != nil {
		t.Fatalf("第一次寫入: %v", err)
	}
	first, err := d.GetForumThread(7)
	if err != nil {
		t.Fatalf("GetForumThread: %v", err)
	}
	if err := d.UpsertForumThread(&ForumThread{ThreadID: 7, Title: "部分更新"}); err != nil {
		t.Fatalf("部分更新: %v", err)
	}
	th, err := d.GetForumThread(7)
	if err != nil {
		t.Fatalf("GetForumThread: %v", err)
	}
	if th.Title != "部分更新" {
		t.Fatalf("標題應更新：%q", th.Title)
	}
	if th.Type != "攻略" || th.SubBoard != "攻略心得" || th.Author != "小明" || th.PostedAt != "2026-01-02" ||
		th.GP != 12 || th.Replies != 34 || th.Body != "內文" || th.BodyLen != first.BodyLen {
		t.Fatalf("空值覆蓋了既有欄位：%+v", th)
	}
	// URL 與原 SQL 相同：空 URL 一律補回預設討論串網址（不是保留原值）。
	if want := "https://forum.gamer.com.tw/C.php?bsn=23805&snA=7"; th.URL != want {
		t.Fatalf("URL 應為預設值 %q：%q", want, th.URL)
	}
	// 非零值則要覆蓋。
	if err := d.UpsertForumThread(&ForumThread{ThreadID: 7, Title: "再更新", Type: "心得", GP: 5, Replies: 6, Body: "新內文"}); err != nil {
		t.Fatalf("覆蓋更新: %v", err)
	}
	th, err = d.GetForumThread(7)
	if err != nil {
		t.Fatalf("GetForumThread: %v", err)
	}
	if th.Type != "心得" || th.GP != 5 || th.Replies != 6 || th.Body != "新內文" {
		t.Fatalf("非零值未覆蓋：%+v", th)
	}
}

// LIKE 退路要跳脫 % 與 _，不能讓使用者輸入變成萬用字元。
func TestLikeForumEscapesWildcards(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertForumThread(&ForumThread{ThreadID: 4, Title: "達成率", Body: "達成率 100% 的配置"}); err != nil {
		t.Fatalf("寫入: %v", err)
	}
	if err := d.UpsertForumThread(&ForumThread{ThreadID: 5, Title: "一般", Body: "abc 沒有特殊符號"}); err != nil {
		t.Fatalf("寫入: %v", err)
	}
	hits, err := d.likeForum("100%", "", 10)
	if err != nil {
		t.Fatalf("likeForum: %v", err)
	}
	if len(hits) != 1 || hits[0].ThreadID != 4 {
		t.Fatalf("100%% 應只命中含字面 100%% 的文章：%+v", hits)
	}
	hits, err = d.likeForum("%", "", 10)
	if err != nil {
		t.Fatalf("likeForum: %v", err)
	}
	if len(hits) != 1 || hits[0].ThreadID != 4 {
		t.Fatalf("單一 %% 不應命中全部：%+v", hits)
	}
}

func TestForumThreadHasBody(t *testing.T) {
	d := testDB(t)
	if err := d.UpsertForumThread(&ForumThread{ThreadID: 6, Title: "空內文"}); err != nil {
		t.Fatalf("寫入: %v", err)
	}
	has, err := d.ForumThreadHasBody(6)
	if err != nil || has {
		t.Fatalf("空內文 has=%v err=%v，預期 false", has, err)
	}
	if err := d.UpsertForumThread(&ForumThread{ThreadID: 6, Title: "空內文", Body: "有內文了"}); err != nil {
		t.Fatalf("補內文: %v", err)
	}
	has, err = d.ForumThreadHasBody(6)
	if err != nil || !has {
		t.Fatalf("補內文後 has=%v err=%v，預期 true", has, err)
	}
}

// 重複 term 保留最後一筆，回傳值為實際寫入筆數；空 term 略過。
func TestReplaceCommunityTermsDedupCount(t *testing.T) {
	d := testDB(t)
	n, err := d.ReplaceCommunityTerms([]CommunityTerm{
		{Term: "空轉", Category: "轉珠", Meaning: "舊意思"},
		{Term: " 空轉 ", Category: "轉珠", Meaning: "新意思"},
		{Term: "", Category: "轉珠", Meaning: "無效"},
	})
	if err != nil {
		t.Fatalf("ReplaceCommunityTerms: %v", err)
	}
	if n != 1 {
		t.Fatalf("寫入筆數 = %d，預期 1（去重後）", n)
	}
	terms, err := d.SearchTerms("空轉", "", 5)
	if err != nil {
		t.Fatalf("SearchTerms: %v", err)
	}
	if len(terms) != 1 || terms[0].Meaning != "新意思" {
		t.Fatalf("術語 = %+v，預期保留最後一筆", terms)
	}
}
