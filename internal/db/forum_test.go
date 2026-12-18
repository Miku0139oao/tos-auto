package db

import (
	"path/filepath"
	"strings"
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

func TestForumRepliesFlow(t *testing.T) {
	d := openForumTestDB(t)
	if err := d.UpsertForumThread(&ForumThread{
		ThreadID: 700, Title: "【討論】十二月挑戰 LV.10 通關隊長彙整", Type: "討論",
		Body: "彙整串收錄規則：所有通關記錄一律 0 石論。",
	}); err != nil {
		t.Fatalf("UpsertForumThread: %v", err)
	}
	n, err := d.UpsertForumReplies(700, []ForumReply{
		{Floor: 48, Author: "Azisses123", PostedAt: "2026-12-04 13:46:20", Body: "11201/54/1 排行"},
		{Floor: 49, Author: "a467980903", Body: "代發10048 1 60"},
	}, true)
	if err != nil || n != 2 {
		t.Fatalf("UpsertForumReplies = %d, %v", n, err)
	}
	if c, err := d.ForumReplyCount(700); err != nil || c != 2 {
		t.Fatalf("ForumReplyCount = %d, %v", c, err)
	}
	if mf, err := d.ForumReplyMaxFloor(700); err != nil || mf != 49 {
		t.Fatalf("ForumReplyMaxFloor = %d, %v", mf, err)
	}
	if mf, err := d.ForumReplyMaxFloor(701); err != nil || mf != 0 {
		t.Fatalf("無回文串 ForumReplyMaxFloor = %d, %v", mf, err)
	}
	rs, err := d.ListForumReplies(700, 0)
	if err != nil || len(rs) != 2 || rs[0].Floor != 48 || rs[1].Floor != 49 {
		t.Fatalf("ListForumReplies = %+v, %v", rs, err)
	}

	// FTS 涵蓋回文：以卡片編號命中討論串，並補上命中的回文。
	hits, err := d.SearchForum("11201", "", 10)
	if err != nil || len(hits) != 1 || hits[0].ThreadID != 700 {
		t.Fatalf("以回文編號檢索 = %+v, %v", hits, err)
	}
	if hits[0].ReplyFloor != 48 || !strings.Contains(hits[0].ReplyBody, "11201") {
		t.Fatalf("回文命中資訊 = %+v", hits[0])
	}
	// 第一樓命中時不標回文。
	hits, err = d.SearchForum("收錄規則", "", 10)
	if err != nil || len(hits) != 1 || hits[0].ReplyFloor != 0 {
		t.Fatalf("第一樓命中 = %+v, %v", hits, err)
	}

	// 不完整抓取只更新、不刪除；完整抓取才清掉消失的樓層。
	if _, err := d.UpsertForumReplies(700, []ForumReply{{Floor: 50, Body: "新樓"}}, false); err != nil {
		t.Fatal(err)
	}
	if c, _ := d.ForumReplyCount(700); c != 3 {
		t.Fatalf("不完整抓取後回文數 = %d，預期 3", c)
	}
	if _, err := d.UpsertForumReplies(700, []ForumReply{{Floor: 50, Body: "新樓"}}, true); err != nil {
		t.Fatal(err)
	}
	if c, _ := d.ForumReplyCount(700); c != 1 {
		t.Fatalf("完整抓取後回文數 = %d，預期 1", c)
	}
	// 完整抓取但解析不到任何回文（維護頁／版面改版）時不可清空既有資料。
	if _, err := d.UpsertForumReplies(700, nil, true); err != nil {
		t.Fatal(err)
	}
	if c, _ := d.ForumReplyCount(700); c != 1 {
		t.Fatalf("空回文的完整抓取清掉了既有回文：%d", c)
	}
	// 重建後 FTS 同步：11201 不再命中。
	if hits, err := d.SearchForum("11201", "", 10); err != nil || len(hits) != 0 {
		t.Fatalf("移除回文後仍命中 11201：%+v, %v", hits, err)
	}
}

func TestCardIDsByName(t *testing.T) {
	d := openForumTestDB(t)
	for _, c := range []struct {
		id   int64
		name string
	}{
		{50052, "巡空號"}, {50053, "巡空號"}, {50056, "巡空號"},
		{11201, "司波深雪"},
	} {
		if _, err := d.SQL().Exec(`INSERT INTO cards(id, name) VALUES(?, ?)`, c.id, c.name); err != nil {
			t.Fatal(err)
		}
	}
	// 同名多卡全部展開（不只最小編號）。
	if ids := d.CardIDsByName("巡空號", 3); len(ids) != 3 || ids[0] != 50052 || ids[1] != 50053 || ids[2] != 50056 {
		t.Fatalf("CardIDsByName(巡空號) = %v", ids)
	}
	if ids := d.CardIDsByName("司波深雪", 3); len(ids) != 1 || ids[0] != 11201 {
		t.Fatalf("CardIDsByName(司波深雪) = %v", ids)
	}
	if ids := d.CardIDsByName("不存在", 3); ids != nil {
		t.Fatalf("查無此卡應回 nil：%v", ids)
	}
	if ids := d.CardIDsByName("  ", 3); ids != nil {
		t.Fatalf("空白名稱應回 nil：%v", ids)
	}
}

func TestCardIDsContaining(t *testing.T) {
	d := openForumTestDB(t)
	for _, c := range []struct {
		id   int64
		name string
	}{
		{11201, "司波深雪"},
		{11211, "海邊追憶 ‧ 司波深雪"},
		{20001, "火龍使"}, {20002, "水龍使"}, {20003, "木龍使"},
		{20004, "光龍使"}, {20005, "暗龍使"}, {20006, "龍使王"},
		{20007, "究極龍使"},
		{30001, "地獄三頭犬"}, {30002, "地獄公爵 ‧ 巴尼爾"},
	} {
		if _, err := d.SQL().Exec(`INSERT INTO cards(id, name) VALUES(?, ?)`, c.id, c.name); err != nil {
			t.Fatal(err)
		}
	}
	// 後綴比對：「深雪」對到「司波深雪」「海邊追憶 ‧ 司波深雪」。
	ids := d.CardIDsContaining("深雪", 5)
	if len(ids) != 2 || ids[0] != 11201 || ids[1] != 11211 {
		t.Fatalf("CardIDsContaining(深雪) = %v", ids)
	}
	// 單字查詢不展開。
	if ids := d.CardIDsContaining("龍", 5); ids != nil {
		t.Fatalf("單字查詢不應展開：%v", ids)
	}
	// 命中 6 張（後綴 5 張＋前綴「龍使王」不算、但「究極龍使」後綴命中）超過上限 → 不展開。
	if ids := d.CardIDsContaining("龍使", 5); ids != nil {
		t.Fatalf("命中超過上限應不展開：%v", ids)
	}
	// 泛用詞不誤展開：2 字前綴不算（「地獄」不應對到「地獄三頭犬」）。
	if ids := d.CardIDsContaining("地獄", 5); ids != nil {
		t.Fatalf("2 字前綴不應展開：%v", ids)
	}
	// 3 字前綴可展開。
	if ids := d.CardIDsContaining("地獄三", 5); len(ids) != 1 || ids[0] != 30001 {
		t.Fatalf("CardIDsContaining(地獄三) = %v", ids)
	}
	// 後綴（中間名）：巴尼爾。
	if ids := d.CardIDsContaining("巴尼爾", 5); len(ids) != 1 || ids[0] != 30002 {
		t.Fatalf("CardIDsContaining(巴尼爾) = %v", ids)
	}
}
