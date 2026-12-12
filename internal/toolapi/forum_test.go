package toolapi

import (
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func TestForumSearchViewSnippet(t *testing.T) {
	a := testAPI(t)
	body := strings.Repeat("前言說明。", 40) + "這裡談到排珠與疊珠的實戰技巧，疊珠可以穩定版面。" + strings.Repeat("後記補充。", 40)
	if err := a.DB.UpsertForumThread(&db.ForumThread{
		ThreadID: 1, Title: "【心得】轉珠技巧總整理", Type: "心得", SubBoard: "攻略心得",
		Author: "tester", PostedAt: "2026-12-01 10:00:00", GP: 30, Replies: 5, Body: body,
	}); err != nil {
		t.Fatalf("UpsertForumThread: %v", err)
	}
	hits, _, err := a.ForumSearch("疊珠", "", 5)
	if err != nil {
		t.Fatalf("ForumSearch: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("hits = %d，預期 1", len(hits))
	}
	h := hits[0]
	if !strings.Contains(h.Snippet, "疊珠") {
		t.Fatalf("摘要未命中查詢詞：%q", h.Snippet)
	}
	if !strings.HasPrefix(h.Snippet, "…") || !strings.HasSuffix(h.Snippet, "…") {
		t.Fatalf("摘要應為中間片段：%q", h.Snippet)
	}
	if h.URL == "" || h.Title != "【心得】轉珠技巧總整理" || h.Type != "心得" || h.GP != 30 {
		t.Fatalf("檢索結果欄位不符：%+v", h)
	}
}

func TestForumThreadByIDAndKeyword(t *testing.T) {
	a := testAPI(t)
	body := strings.Repeat("字", 200) + "結尾"
	if err := a.DB.UpsertForumThread(&db.ForumThread{
		ThreadID: 2, Title: "【攻略】超長文章", Type: "攻略", Body: body,
	}); err != nil {
		t.Fatalf("UpsertForumThread: %v", err)
	}
	th, err := a.ForumThread("2", 50, 0)
	if err != nil {
		t.Fatalf("ForumThread(2): %v", err)
	}
	if !strings.Contains(th.Body, "已截斷") {
		t.Fatalf("超過 maxChars 應截斷：%q", th.Body)
	}
	if !strings.HasPrefix(th.Body, strings.Repeat("字", 50)) {
		t.Fatalf("截斷位置不符：%q", th.Body)
	}
	// 巴哈網址。
	if _, err := a.ForumThread("https://forum.gamer.com.tw/C.php?bsn=23805&snA=2", 0, 0); err != nil {
		t.Fatalf("以網址取文章: %v", err)
	}
	// 標題關鍵字。
	th2, err := a.ForumThread("超長文章", 0, 0)
	if err != nil || th2.ThreadID != 2 {
		t.Fatalf("以標題關鍵字取文章 = %+v, %v", th2, err)
	}
	// 找不到。
	if _, err := a.ForumThread("不存在的主題", 0, 0); err == nil {
		t.Fatal("找不到時應回錯誤")
	}
	if _, err := a.ForumThread("", 0, 0); err == nil {
		t.Fatal("空識別碼應回錯誤")
	}
}

func TestTermsView(t *testing.T) {
	a := testAPI(t)
	if _, err := a.DB.ReplaceCommunityTerms([]db.CommunityTerm{
		{Term: "空轉", Category: "轉珠", Meaning: "不消除符石直接結束回合。"},
	}); err != nil {
		t.Fatalf("ReplaceCommunityTerms: %v", err)
	}
	terms, err := a.Terms("空轉", "", 10)
	if err != nil || len(terms) != 1 || terms[0].Term != "空轉" {
		t.Fatalf("Terms = %+v, %v", terms, err)
	}
}

func TestForumThreadRepliesAndCardExpansion(t *testing.T) {
	a := testAPI(t)
	if _, err := a.DB.SQL().Exec(`INSERT INTO cards(id, name) VALUES(11201, '深雪')`); err != nil {
		t.Fatalf("預置卡片: %v", err)
	}
	if err := a.DB.UpsertForumThread(&db.ForumThread{
		ThreadID: 700, Title: "【討論】十二月挑戰 LV.10 通關隊長彙整", Type: "討論",
		Body: "彙整串收錄規則：所有通關記錄一律 0 石論。", Replies: 69,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.DB.UpsertForumReplies(700, []db.ForumReply{
		{Floor: 48, Author: "Azisses123", Body: "11201/54/1 排行"},
	}, true); err != nil {
		t.Fatal(err)
	}
	th, err := a.ForumThread("700", 0, 0)
	if err != nil {
		t.Fatalf("ForumThread: %v", err)
	}
	if th.RepliesStored != 1 || len(th.ReplyPosts) != 1 || th.ReplyPosts[0].Floor != 48 {
		t.Fatalf("回文未附上：%+v", th)
	}
	hits, expanded, err := a.ForumSearch("深雪", "", 5)
	if err != nil {
		t.Fatalf("ForumSearch: %v", err)
	}
	if len(expanded) != 1 || expanded[0].ID != 11201 || expanded[0].Name != "深雪" {
		t.Fatalf("角色名未展開：%+v", expanded)
	}
	if len(hits) != 1 || hits[0].ThreadID != 700 {
		t.Fatalf("展開後檢索 = %+v", hits)
	}
	if hits[0].ReplyFloor != 48 || !strings.Contains(hits[0].ReplySnippet, "11201") {
		t.Fatalf("回文摘要 = %+v", hits[0])
	}
}

func TestForumSearchExpandsPartialCardName(t *testing.T) {
	a := testAPI(t)
	if _, err := a.DB.SQL().Exec(`INSERT INTO cards(id, name) VALUES(11201, '司波深雪')`); err != nil {
		t.Fatalf("預置卡片: %v", err)
	}
	if err := a.DB.UpsertForumThread(&db.ForumThread{
		ThreadID: 701, Title: "【討論】十二月挑戰 LV.10 通關隊長彙整", Type: "討論",
		Body: "彙整串收錄規則。", Replies: 69,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.DB.UpsertForumReplies(701, []db.ForumReply{
		{Floor: 48, Author: "Azisses123", Body: "11201/54/1 排行"},
	}, true); err != nil {
		t.Fatal(err)
	}
	hits, expanded, err := a.ForumSearch("深雪", "", 5)
	if err != nil {
		t.Fatalf("ForumSearch: %v", err)
	}
	if len(expanded) != 1 || expanded[0].ID != 11201 {
		t.Fatalf("部分名稱未展開：%+v", expanded)
	}
	if len(hits) != 1 || hits[0].ThreadID != 701 || hits[0].ReplyFloor != 48 {
		t.Fatalf("部分名稱展開後檢索 = %+v", hits)
	}
}
