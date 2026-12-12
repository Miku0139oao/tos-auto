package toolapi

import (
	"encoding/json"
	"fmt"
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

func TestForumSearchDoesNotExpandGenericWords(t *testing.T) {
	a := testAPI(t)
	for _, c := range []struct {
		id   int64
		name string
	}{
		{30001, "地獄三頭犬"}, {30002, "地獄公爵 ‧ 巴尼爾"},
	} {
		if _, err := a.DB.SQL().Exec(`INSERT INTO cards(id, name) VALUES(?, ?)`, c.id, c.name); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.DB.UpsertForumThread(&db.ForumThread{
		ThreadID: 703, Title: "【攻略】地獄級攻略整理", Type: "攻略", Body: "地獄級關卡的通關心得。",
	}); err != nil {
		t.Fatal(err)
	}
	// 「地獄」是卡片名稱的前綴但只有 2 字：不可誤展開成地獄三頭犬等卡片。
	_, expanded, err := a.ForumSearch("地獄 攻略", "", 5)
	if err != nil {
		t.Fatalf("ForumSearch: %v", err)
	}
	if len(expanded) != 0 {
		t.Fatalf("泛用詞不應展開：%+v", expanded)
	}
}

func TestForumSearchReservesSlotsForExpansion(t *testing.T) {
	a := testAPI(t)
	if _, err := a.DB.SQL().Exec(`INSERT INTO cards(id, name) VALUES(11201, '司波深雪')`); err != nil {
		t.Fatal(err)
	}
	// 五篇第一樓提到「深雪」的文章把主結果塞滿。
	for i := int64(1); i <= 5; i++ {
		if err := a.DB.UpsertForumThread(&db.ForumThread{
			ThreadID: 800 + i, Title: fmt.Sprintf("深雪攻略 %d", i), Type: "攻略",
			Body: "司波深雪的配置心得。",
		}); err != nil {
			t.Fatal(err)
		}
	}
	// 只在回文寫編號的彙整串：主查詢不會命中，只能靠卡片編號展開找到。
	if err := a.DB.UpsertForumThread(&db.ForumThread{
		ThreadID: 900, Title: "【討論】十二月挑戰 通關隊長彙整", Type: "討論", Body: "收錄規則。",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.DB.UpsertForumReplies(900, []db.ForumReply{{Floor: 48, Body: "11201/54/1 排行"}}, true); err != nil {
		t.Fatal(err)
	}
	hits, expanded, err := a.ForumSearch("深雪", "", 4)
	if err != nil {
		t.Fatalf("ForumSearch: %v", err)
	}
	if len(expanded) != 1 || expanded[0].ID != 11201 {
		t.Fatalf("expanded = %+v", expanded)
	}
	found := false
	for _, h := range hits {
		if h.ThreadID == 900 && h.ReplyFloor == 48 {
			found = true
		}
	}
	if !found {
		t.Fatalf("主結果飽和時展開結果被丟棄：%+v", hits)
	}
	if len(hits) != 4 {
		t.Fatalf("hits = %d，預期 4（limit）", len(hits))
	}
}

// 主結果因第一樓命中而不帶回文時，展開結果要就地補上回文命中（不重複、不佔名額）。
func TestForumSearchUpgradesReplyMatchOnExistingHit(t *testing.T) {
	a := testAPI(t)
	if _, err := a.DB.SQL().Exec(`INSERT INTO cards(id, name) VALUES(11201, '司波深雪')`); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertForumThread(&db.ForumThread{
		ThreadID: 704, Title: "【討論】十二月挑戰 通關隊長彙整", Type: "討論",
		Body: "彙整串收錄規則：所有通關記錄一律 0 石論。",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.DB.UpsertForumReplies(704, []db.ForumReply{{Floor: 48, Body: "11201/54/1 排行"}}, true); err != nil {
		t.Fatal(err)
	}
	hits, expanded, err := a.ForumSearch("通關 深雪", "", 5)
	if err != nil {
		t.Fatalf("ForumSearch: %v", err)
	}
	if len(expanded) != 1 || expanded[0].ID != 11201 {
		t.Fatalf("expanded = %+v", expanded)
	}
	if len(hits) != 1 || hits[0].ThreadID != 704 {
		t.Fatalf("hits = %+v", hits)
	}
	if hits[0].ReplyFloor != 48 || !strings.Contains(hits[0].ReplySnippet, "11201") {
		t.Fatalf("既有主結果未升級回文命中：%+v", hits[0])
	}
}

// MCP 路徑的 byte 預算：序列化後不得超過預算，且 hint 要如實反映實際回傳筆數。
func TestForumThreadBoundedTrimsReplies(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertForumThread(&db.ForumThread{
		ThreadID: 705, Title: "【討論】超大彙整串", Type: "討論", Replies: 300,
	}); err != nil {
		t.Fatal(err)
	}
	replies := make([]db.ForumReply, 0, 300)
	for i := 2; i <= 301; i++ {
		replies = append(replies, db.ForumReply{Floor: i, Body: strings.Repeat("通關紀錄", 20)})
	}
	if _, err := a.DB.UpsertForumReplies(705, replies, true); err != nil {
		t.Fatal(err)
	}
	const budget = 32 * 1024
	th, err := a.ForumThreadBounded("705", 0, 60000, budget)
	if err != nil {
		t.Fatalf("ForumThreadBounded: %v", err)
	}
	raw, err := json.Marshal(th)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > budget {
		t.Fatalf("序列化 %d bytes 超過預算 %d", len(raw), budget)
	}
	if len(th.ReplyPosts) == 0 || len(th.ReplyPosts) >= 300 {
		t.Fatalf("應保留部分回文並修剪尾端：%d 則", len(th.ReplyPosts))
	}
	want := fmt.Sprintf("已回傳前 %d 則", len(th.ReplyPosts))
	if !strings.Contains(th.RepliesHint, want) || !strings.Contains(th.RepliesHint, "MCP 單次輸出上限") {
		t.Fatalf("提示未反映實際筆數（%s）：%q", want, th.RepliesHint)
	}
	// 未給 byte 預算時（CLI 路徑）不受影響。
	th2, err := a.ForumThread("705", 0, 60000)
	if err != nil {
		t.Fatalf("ForumThread: %v", err)
	}
	if len(th2.ReplyPosts) != 300 {
		t.Fatalf("CLI 路徑不應被 byte 預算修剪：%d 則", len(th2.ReplyPosts))
	}
}

func TestForumThreadReplyLimitAndHint(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertForumThread(&db.ForumThread{
		ThreadID: 702, Title: "【討論】超大彙整串", Type: "討論", Replies: 310,
	}); err != nil {
		t.Fatal(err)
	}
	replies := make([]db.ForumReply, 0, 310)
	for i := 2; i <= 311; i++ {
		replies = append(replies, db.ForumReply{Floor: i, Body: "11201/54/1 排行"})
	}
	if _, err := a.DB.UpsertForumReplies(702, replies, true); err != nil {
		t.Fatal(err)
	}
	// 預設字數上限內：310 則全部回傳（不受舊有 300 則硬上限影響）、無提示。
	th, err := a.ForumThread("702", 0, 0)
	if err != nil {
		t.Fatalf("ForumThread: %v", err)
	}
	if th.RepliesStored != 310 || len(th.ReplyPosts) != 310 {
		t.Fatalf("回文未完整回傳：stored=%d posts=%d", th.RepliesStored, len(th.ReplyPosts))
	}
	if th.RepliesHint != "" {
		t.Fatalf("未截斷時不應有提示：%q", th.RepliesHint)
	}
	// 字數上限截斷時提示需說明筆數與樓層序。
	th2, err := a.ForumThread("702", 0, 1000)
	if err != nil {
		t.Fatalf("ForumThread(1000): %v", err)
	}
	if len(th2.ReplyPosts) >= 310 || th2.RepliesHint == "" {
		t.Fatalf("字數上限截斷 = %d 則、hint=%q", len(th2.ReplyPosts), th2.RepliesHint)
	}
}
