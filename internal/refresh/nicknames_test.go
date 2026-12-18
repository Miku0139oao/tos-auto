package refresh

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func TestRunNicknamesRebuildsTable(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tos.db")
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("開啟資料庫: %v", err)
	}
	if _, err := d.UpsertForumThreadWithReplies(&db.ForumThread{ThreadID: 900, Title: "彙整"}, []db.ForumReply{
		{Floor: 2, Body: "11263火城之內 59莎士比亞牌 1排行榜\n\n11190-59-1"},
		{Floor: 3, Body: "1.時光牌編號：32司刻牌"},
		{Floor: 4, Body: "蛾純獸2 心界牌 無新報\n\n10715-62-1"},
		{Floor: 5, Body: "這樓只是聊天，沒有時光牌"},
	}, true); err != nil {
		t.Fatalf("寫入測試回文: %v", err)
	}
	d.Close()

	var logs []string
	sum, err := RunNicknames(context.Background(), Options{DBPath: dbPath, Logf: func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}})
	if err != nil {
		t.Fatalf("RunNicknames: %v", err)
	}
	if !sum.OK || len(sum.Stages) != 1 || sum.Stages[0].Name != "timecard_nicknames" || sum.Stages[0].Rows != 3 {
		t.Fatalf("summary = %+v", sum)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "學到 3 個簡稱") {
		t.Errorf("日誌應含學習摘要：\n%s", joined)
	}

	q, err := db.OpenQuery(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	learned, err := q.LearnedTimeCardNicknames()
	if err != nil {
		t.Fatalf("LearnedTimeCardNicknames: %v", err)
	}
	if got := learned[59]; len(got) != 1 || got[0] != "莎士比亞牌" {
		t.Errorf("learned[59] = %v，want [莎士比亞牌]", got)
	}
	if got := learned[32]; len(got) != 1 || got[0] != "司刻牌" {
		t.Errorf("learned[32] = %v，want [司刻牌]", got)
	}
	if got := learned[62]; len(got) != 1 || got[0] != "心界牌" {
		t.Errorf("learned[62] = %v，want [心界牌]", got)
	}

	// 幂等：再跑一次筆數不變、不累積重複列。
	sum2, err := RunNicknames(context.Background(), Options{DBPath: dbPath})
	if err != nil || !sum2.OK || sum2.Stages[0].Rows != 3 {
		t.Fatalf("第二次 RunNicknames: sum=%+v err=%v", sum2, err)
	}
	var count int
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM timecard_nicknames`).Scan(&count); err != nil || count != 3 {
		t.Fatalf("簡稱表列數 = %d err=%v，want 3", count, err)
	}

	// 與其他 refresh 模式共用防重入鎖。
	release, lerr := AcquireLock(dbPath + ".refresh.lock")
	if lerr != nil {
		t.Fatal(lerr)
	}
	defer release()
	if _, err := RunNicknames(context.Background(), Options{DBPath: dbPath}); err == nil || !strings.Contains(err.Error(), "已在執行中") {
		t.Fatalf("鎖被持有時應回「已在執行中」，got %v", err)
	}
	// 缺 DBPath 立即回錯。
	if _, err := RunNicknames(context.Background(), Options{}); err == nil {
		t.Fatal("缺少 DBPath 應回錯")
	}
	// 已取消的 context 立即回錯。
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RunNicknames(cctx, Options{DBPath: dbPath}); err == nil {
		t.Fatal("已取消的 context 應回錯")
	}
}
