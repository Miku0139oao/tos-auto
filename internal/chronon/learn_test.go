package chronon_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/chronon"
	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

func seedForumReplies(t *testing.T, d *db.DB, threadID int64, replies []db.ForumReply) {
	t.Helper()
	if _, err := d.UpsertForumThreadWithReplies(&db.ForumThread{
		ThreadID: threadID,
		Title:    "【討論】通關隊長彙整",
		Type:     "討論",
	}, replies, true); err != nil {
		t.Fatalf("寫入測試回文: %v", err)
	}
}

func TestLearnRebuildsTimeCardNicknames(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("開啟資料庫: %v", err)
	}
	defer d.Close()

	seedForumReplies(t, d, 900, []db.ForumReply{
		{Floor: 2, Body: "11263火城之內 59莎士比亞牌 1排行榜\n\n11190-59-1"},
		{Floor: 3, Body: "1.隊長編號：10942\n\n2.時光牌編號：32司刻牌"},
		{Floor: 4, Body: "蛾純獸2 心界牌 無新報\n\n10715-62-1"},
		{Floor: 5, Body: "這樓沒有時光牌資訊\n\n10455/32/1 排行 53位"}, // 不含「牌」→ 不進語料
	})

	stamp := time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	sum, err := chronon.Learn(d, toolapi.TimeCardNames(), stamp)
	if err != nil {
		t.Fatalf("Learn: %v", err)
	}
	if sum.Replies != 4 {
		t.Errorf("參與語料的回文數 = %d，want 4", sum.Replies)
	}
	if sum.Learned != 3 {
		t.Errorf("學到簡稱數 = %d，want 3（莎士比亞牌、司刻牌、心界牌）", sum.Learned)
	}

	rows, err := d.ListTimeCardNicknames()
	if err != nil {
		t.Fatalf("ListTimeCardNicknames: %v", err)
	}
	byNick := make(map[string]db.TimeCardNickname, len(rows))
	for _, r := range rows {
		byNick[r.Nickname] = r
	}
	for nick, want := range map[string]int{"莎士比亞牌": 59, "司刻牌": 32, "心界牌": 62} {
		r, ok := byNick[nick]
		if !ok {
			t.Errorf("DB 缺少簡稱 %q", nick)
			continue
		}
		if r.CardID != want {
			t.Errorf("%q card_id = %d，want %d", nick, r.CardID, want)
		}
		if r.UpdatedAt != stamp.Format(time.RFC3339) {
			t.Errorf("%q updated_at = %q，want %q", nick, r.UpdatedAt, stamp.Format(time.RFC3339))
		}
		if len(r.Samples) == 0 {
			t.Errorf("%q 應保存支持原文 samples", nick)
		}
	}

	learned, err := d.LearnedTimeCardNicknames()
	if err != nil {
		t.Fatalf("LearnedTimeCardNicknames: %v", err)
	}
	if got := learned[59]; len(got) != 1 || got[0] != "莎士比亞牌" {
		t.Errorf("learned[59] = %v，want [莎士比亞牌]", got)
	}
	if got := learned[62]; len(got) != 1 || got[0] != "心界牌" {
		t.Errorf("learned[62] = %v，want [心界牌]", got)
	}

	// 幂等：相同語料再跑一次，結果相同。
	sum2, err := chronon.Learn(d, toolapi.TimeCardNames(), stamp.Add(time.Hour))
	if err != nil || sum2.Learned != 3 {
		t.Fatalf("第二次 Learn: sum=%+v err=%v", sum2, err)
	}
	rows2, err := d.ListTimeCardNicknames()
	if err != nil || len(rows2) != len(rows) {
		t.Fatalf("第二次 Learn 後列數 = %d，want %d（err=%v）", len(rows2), len(rows), err)
	}

	// 語料被清空（例如換資料庫）後再跑，表要全量重建為空——不是只追加。
	seedForumReplies(t, d, 900, nil)
	if _, err := d.SQL().Exec(`DELETE FROM forum_replies`); err != nil {
		t.Fatalf("清除回文: %v", err)
	}
	sum3, err := chronon.Learn(d, toolapi.TimeCardNames(), stamp)
	if err != nil {
		t.Fatalf("第三次 Learn: %v", err)
	}
	if sum3.Replies != 0 || sum3.Learned != 0 {
		t.Errorf("無語料時 summary = %+v，want 0／0", sum3)
	}
	rows3, err := d.ListTimeCardNicknames()
	if err != nil {
		t.Fatalf("ListTimeCardNicknames: %v", err)
	}
	if len(rows3) != 0 {
		t.Errorf("無語料時應全量清空簡稱表，got %d 筆", len(rows3))
	}
}

func TestLearnNilDB(t *testing.T) {
	if _, err := chronon.Learn(nil, toolapi.TimeCardNames(), time.Now()); err == nil {
		t.Fatal("Learn(nil) 應回錯")
	}
}

func TestLearnContextCanceled(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("開啟資料庫: %v", err)
	}
	defer d.Close()
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := chronon.LearnContext(cctx, d, toolapi.TimeCardNames(), time.Time{}); err == nil {
		t.Fatal("已取消的 context 應讓 LearnContext 回錯")
	}
}
