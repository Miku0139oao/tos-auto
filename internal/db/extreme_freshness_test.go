package db

import (
	"strings"
	"testing"
)

func TestExtremeThreadFreshness(t *testing.T) {
	d := testDB(t)
	if _, err := d.SQL().Exec(`INSERT INTO extreme_teams(thread_id, stage_id, floor, leader_card_id) VALUES
		(100, 1, 3, 11), (100, 1, 10, 12)`); err != nil {
		t.Fatalf("insert teams: %v", err)
	}
	if _, err := d.SQL().Exec(`INSERT INTO forum_replies(thread_id, floor, author, posted_at, body) VALUES
		(100, 3, 'a', '2026-12-21 01:00:00', 'old'),
		(100, 10, 'b', '2026-12-21 02:00:00', 'in sheet'),
		(100, 11, 'c', '2026-12-22 02:10:00', '11111/1/1  排行
第二行 [影片]'),
		(100, 12, 'Azisses123', '2026-12-22 02:14:39', '11288/47/1 全片 沒救了 [圖片]'),
		(200, 5, 'x', '2026-12-20 00:00:00', 'no teams thread')`); err != nil {
		t.Fatalf("insert replies: %v", err)
	}

	got, err := d.ExtremeThreadFreshness([]int64{100, 200, 0, 100, 300})
	if err != nil {
		t.Fatalf("ExtremeThreadFreshness: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("應回 3 串（去重、略過非正數），得到 %d", len(got))
	}

	f := got[100]
	if f.LastTeamFloor != 10 || f.NewReplyCount != 2 {
		t.Fatalf("thread 100 = %+v，預期 lastTeamFloor=10 newReplyCount=2", f)
	}
	if f.LatestReply == nil || f.LatestReply.Floor != 12 || f.LatestReply.Author != "Azisses123" ||
		f.LatestReply.PostedAt != "2026-12-22 02:14:39" || f.LatestReply.Excerpt != "11288/47/1 全片 沒救了 [圖片]" {
		t.Fatalf("thread 100 latest = %+v", f.LatestReply)
	}
	if len(f.NewReplies) != 2 || f.NewReplies[0].Floor != 11 || f.NewReplies[1].Floor != 12 {
		t.Fatalf("new_replies 應由舊到新列 11、12：%+v", f.NewReplies)
	}
	if !strings.HasPrefix(f.NewReplies[0].Excerpt, "11111/1/1 排行 第二行") {
		t.Fatalf("回文摘要應壓成單行：%q", f.NewReplies[0].Excerpt)
	}

	// 沒有隊伍樓層基準的串：只給最新回文，不列「比表新」避免雜訊。
	f2 := got[200]
	if f2.LastTeamFloor != 0 || f2.NewReplyCount != 0 || f2.NewReplies != nil || f2.LatestReply == nil || f2.LatestReply.Floor != 5 {
		t.Fatalf("thread 200 = %+v", f2)
	}
	// 完全沒有回文的串。
	if f3 := got[300]; f3.LatestReply != nil || f3.NewReplyCount != 0 || f3.NewReplies != nil {
		t.Fatalf("thread 300 = %+v", f3)
	}
}

func TestCompactReplyExcerpt(t *testing.T) {
	long := strings.Repeat("字", 200)
	got := compactReplyExcerpt("  a\n\tb  ", 140)
	if got != "a b" {
		t.Fatalf("壓單行 = %q", got)
	}
	got = compactReplyExcerpt(long, 140)
	if r := []rune(got); len(r) != 141 || !strings.HasSuffix(got, "…") {
		t.Fatalf("截斷長度 = %d, %q", len(r), got)
	}
}
