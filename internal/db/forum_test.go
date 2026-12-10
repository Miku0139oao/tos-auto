package db

import (
	"path/filepath"
	"testing"
	"time"
)

func openForumTestDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "forum.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestUpsertForumThreadAndGet(t *testing.T) {
	d := openForumTestDB(t)
	th := &ForumThread{
		ThreadID: 1001,
		Title:    "【攻略】新手入塔指南",
		Type:     "攻略",
		SubBoard: "攻略心得",
		Author:   "tester",
		PostedAt: "2026-12-01 10:00:00",
		GP:       88,
		Replies:  12,
		Body:     "這篇整理轉珠、排珠與龍刻的基本觀念。",
	}
	if err := d.UpsertForumThread(th); err != nil {
		t.Fatalf("UpsertForumThread: %v", err)
	}
	got, err := d.GetForumThread(1001)
	if err != nil {
		t.Fatalf("GetForumThread: %v", err)
	}
	if got.Title != th.Title || got.Type != "攻略" || got.GP != 88 || got.Replies != 12 {
		t.Fatalf("讀回內容不符：%+v", got)
	}
	if got.BodyLen != len([]rune(th.Body)) {
		t.Fatalf("BodyLen = %d，預期 %d", got.BodyLen, len([]rune(th.Body)))
	}
	if got.FetchedAt == "" {
		t.Fatal("FetchedAt 應自動填入")
	}

	// 以 ImportOne 補抓時沒有列表欄位：空值不得覆蓋既有分類與回覆數。
	if err := d.UpsertForumThread(&ForumThread{
		ThreadID: 1001, Title: th.Title, Author: "tester",
		Body: "更新的內文提到流光。",
	}); err != nil {
		t.Fatalf("第二次 Upsert: %v", err)
	}
	got, err = d.GetForumThread(1001)
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != "攻略" || got.SubBoard != "攻略心得" || got.GP != 88 || got.Replies != 12 {
		t.Fatalf("空值覆蓋了既有欄位：%+v", got)
	}
	if got.Body != "更新的內文提到流光。" || got.PostedAt != th.PostedAt {
		t.Fatalf("內文／時間不符：%+v", got)
	}

	if _, err := d.GetForumThread(999); err == nil {
		t.Fatal("找不到的討論串應回錯誤")
	}
	if ok, err := d.ForumThreadExists(1001); err != nil || !ok {
		t.Fatalf("ForumThreadExists = %v, %v", ok, err)
	}
}

func TestSearchForumFTS(t *testing.T) {
	d := openForumTestDB(t)
	threads := []*ForumThread{
		{ThreadID: 1, Title: "【討論】遊戲術語整理", Type: "討論", Body: "空轉是指不消除符石直接結束回合；排珠是把版面排成指定形狀。"},
		{ThreadID: 2, Title: "【攻略】龍刻入門", Type: "攻略", Body: "龍刻武裝可以提升三圍，流光系列另有隊伍技能。"},
		{ThreadID: 3, Title: "【閒聊】這期合作", Type: "閒聊", Body: "這次合作卡面很好看。"},
	}
	for _, th := range threads {
		if err := d.UpsertForumThread(th); err != nil {
			t.Fatalf("UpsertForumThread %d: %v", th.ThreadID, err)
		}
	}
	hits, err := d.SearchForum("排珠", "", 10)
	if err != nil {
		t.Fatalf("SearchForum: %v", err)
	}
	if len(hits) != 1 || hits[0].ThreadID != 1 {
		t.Fatalf("hits = %+v，預期只有 thread 1", hits)
	}
	// 文章類型過濾。
	hits, err = d.SearchForum("龍刻", "攻略", 10)
	if err != nil || len(hits) != 1 || hits[0].ThreadID != 2 {
		t.Fatalf("類型過濾 hits = %+v, err = %v", hits, err)
	}
	hits, err = d.SearchForum("龍刻", "閒聊", 10)
	if err != nil || len(hits) != 0 {
		t.Fatalf("閒聊類型不應命中龍刻：%+v, %v", hits, err)
	}
	// 多詞 AND 優先：兩詞都出現在同一篇。
	hits, err = d.SearchForum("空轉 排珠", "", 10)
	if err != nil || len(hits) == 0 || hits[0].ThreadID != 1 {
		t.Fatalf("AND 查詢 hits = %+v, err = %v", hits, err)
	}
	// 更新後 FTS 應同步（舊詞不再命中、新詞命中）。
	if err := d.UpsertForumThread(&ForumThread{ThreadID: 3, Title: threads[2].Title, Body: "這期合作有全新黑金卡。"}); err != nil {
		t.Fatalf("更新 thread 3: %v", err)
	}
	hits, err = d.SearchForum("黑金", "", 10)
	if err != nil || len(hits) != 1 || hits[0].ThreadID != 3 {
		t.Fatalf("更新後黑金 hits = %+v, err = %v", hits, err)
	}
	if hits, err := d.SearchForum("卡面", "", 10); err != nil || len(hits) != 0 {
		t.Fatalf("舊內文的詞仍被命中：%+v, err = %v", hits, err)
	}
}

func TestListAndExportForumThreads(t *testing.T) {
	d := openForumTestDB(t)
	for _, th := range []*ForumThread{
		{ThreadID: 10, Title: "A", Type: "攻略", Body: "甲"},
		{ThreadID: 20, Title: "B", Type: "討論", Body: "乙"},
	} {
		if err := d.UpsertForumThread(th); err != nil {
			t.Fatal(err)
		}
	}
	list, err := d.ListForumThreads("攻略", 10)
	if err != nil || len(list) != 1 || list[0].ThreadID != 10 {
		t.Fatalf("ListForumThreads = %+v, %v", list, err)
	}
	if list[0].Body != "" {
		t.Fatalf("清單不應含內文：%q", list[0].Body)
	}
	exp, err := d.ForumThreadsForExport(0)
	if err != nil || len(exp) != 2 || exp[0].ThreadID != 20 {
		t.Fatalf("ForumThreadsForExport = %+v, %v", exp, err)
	}
	if exp[0].Body == "" {
		t.Fatal("匯出應含內文")
	}
	if err := d.SetMeta("forum_last_crawl_at", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	st, err := d.ForumStats()
	if err != nil {
		t.Fatalf("ForumStats: %v", err)
	}
	if st.Threads != 2 || st.WithBody != 2 || st.LastCrawl == "" {
		t.Fatalf("stats = %+v", st)
	}
	if st.ByType["攻略"] != 1 || st.ByType["討論"] != 1 {
		t.Fatalf("ByType = %+v", st.ByType)
	}
}

func TestCommunityTerms(t *testing.T) {
	d := openForumTestDB(t)
	n, err := d.ReplaceCommunityTerms([]CommunityTerm{
		{Term: "空轉", Category: "轉珠", Meaning: "不消除任何符石直接結束轉珠回合。", Aliases: []string{"空轉洗技"}, Source: "732370", Era: "現行"},
		{Term: "根性", Category: "組隊", Meaning: "受到致命傷害時保留 1 點生命。", Aliases: []string{"不死"}, Era: "不確定"},
	})
	if err != nil || n != 2 {
		t.Fatalf("ReplaceCommunityTerms = %d, %v", n, err)
	}
	terms, err := d.SearchTerms("空轉", "", 10)
	if err != nil || len(terms) != 1 || terms[0].Term != "空轉" {
		t.Fatalf("SearchTerms 空轉 = %+v, %v", terms, err)
	}
	if len(terms[0].Aliases) != 1 || terms[0].Aliases[0] != "空轉洗技" {
		t.Fatalf("aliases 未保留：%+v", terms[0])
	}
	if terms[0].Era != "現行" {
		t.Fatalf("era 未保留：%+v", terms[0])
	}
	// 以別名檢索。
	terms, err = d.SearchTerms("不死", "", 10)
	if err != nil || len(terms) != 1 || terms[0].Term != "根性" {
		t.Fatalf("以別名檢索 = %+v, %v", terms, err)
	}
	// 分類過濾。
	terms, err = d.SearchTerms("", "轉珠", 10)
	if err != nil || len(terms) != 1 || terms[0].Term != "空轉" {
		t.Fatalf("分類過濾 = %+v, %v", terms, err)
	}
	// 全量替換會清掉舊資料。
	if n, err := d.ReplaceCommunityTerms([]CommunityTerm{{Term: "天降", Category: "轉珠", Meaning: "掉落補珠。"}}); err != nil || n != 1 {
		t.Fatalf("第二次 Replace = %d, %v", n, err)
	}
	if terms, err := d.SearchTerms("空轉", "", 10); err != nil || len(terms) != 0 {
		t.Fatalf("全量替換後舊術語仍在：%+v, err = %v", terms, err)
	}
	st, err := d.ForumStats()
	if err != nil || st.Terms != 1 {
		t.Fatalf("stats.Terms = %+v, %v", st, err)
	}
}
