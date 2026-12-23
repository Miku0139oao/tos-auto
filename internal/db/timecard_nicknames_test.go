package db_test

import (
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func TestTimeCardNicknamesReplaceListLearned(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("開啟資料庫: %v", err)
	}
	defer d.Close()

	// 初始為空。
	empty, err := d.LearnedTimeCardNicknames()
	if err != nil {
		t.Fatalf("LearnedTimeCardNicknames（空表）: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("空表應回空 map，got %v", empty)
	}

	// 全量替換：重複 nickname 保留最後一筆；samples 以 JSON 存取。
	n, err := d.ReplaceTimeCardNicknames([]db.TimeCardNickname{
		{Nickname: "司刻牌", CardID: 32, Score: 10, Support: 2, Samples: []string{"32號司刻牌"}},
		{Nickname: "莎士比亞牌", CardID: 59, Score: 5, Support: 2, Samples: []string{"59莎士比亞牌", "莎士比亞牌好強"}},
		{Nickname: "司刻牌", CardID: 32, Score: 12, Support: 3, Samples: []string{"時光牌編號：32司刻牌"}},
		{Nickname: "  ", CardID: 10},  // 空白略過
		{Nickname: "無效卡號", CardID: 0}, // card_id 非正略過
	}, "2026-12-18T03:00:00Z")
	if err != nil {
		t.Fatalf("ReplaceTimeCardNicknames: %v", err)
	}
	if n != 2 {
		t.Fatalf("寫入筆數 = %d，want 2", n)
	}

	rows, err := d.ListTimeCardNicknames()
	if err != nil {
		t.Fatalf("ListTimeCardNicknames: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("列出 %d 筆，want 2", len(rows))
	}
	// 依 card_id 排序：32 在前、59 在後。
	if rows[0].Nickname != "司刻牌" || rows[0].CardID != 32 {
		t.Fatalf("rows[0] = %+v，want 司刻牌 #32", rows[0])
	}
	if rows[0].Score != 12 || rows[0].Support != 3 || rows[0].UpdatedAt != "2026-12-18T03:00:00Z" {
		t.Errorf("重複 nickname 應保留最後一筆：%+v", rows[0])
	}
	if !reflect.DeepEqual(rows[0].Samples, []string{"時光牌編號：32司刻牌"}) {
		t.Errorf("samples round-trip = %v", rows[0].Samples)
	}
	if rows[1].Nickname != "莎士比亞牌" || rows[1].CardID != 59 ||
		!reflect.DeepEqual(rows[1].Samples, []string{"59莎士比亞牌", "莎士比亞牌好強"}) {
		t.Errorf("rows[1] = %+v", rows[1])
	}

	learned, err := d.LearnedTimeCardNicknames()
	if err != nil {
		t.Fatalf("LearnedTimeCardNicknames: %v", err)
	}
	want := map[int][]string{32: {"司刻牌"}, 59: {"莎士比亞牌"}}
	if !reflect.DeepEqual(learned, want) {
		t.Fatalf("learned = %v，want %v", learned, want)
	}

	// 同卡多簡稱依 score 高者優先；再 Replace 為全量覆蓋（舊資料消失）。
	if _, err := d.ReplaceTimeCardNicknames([]db.TimeCardNickname{
		{Nickname: "曼陀羅牌", CardID: 62, Score: 21, Support: 15},
		{Nickname: "曼牌", CardID: 62, Score: 8, Support: 2},
		{Nickname: "北域牌", CardID: 44, Score: 3, Support: 3},
	}, ""); err != nil {
		t.Fatalf("第二次 Replace: %v", err)
	}
	learned, err = d.LearnedTimeCardNicknames()
	if err != nil {
		t.Fatalf("LearnedTimeCardNicknames: %v", err)
	}
	want2 := map[int][]string{62: {"曼陀羅牌", "曼牌"}, 44: {"北域牌"}}
	if !reflect.DeepEqual(learned, want2) {
		t.Fatalf("learned = %v，want %v（舊簡稱應被全量替換掉）", learned, want2)
	}
	rows, err = d.ListTimeCardNicknames()
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows=%d err=%v，want 3", len(rows), err)
	}
	if rows[0].UpdatedAt == "" {
		t.Errorf("未指定 updatedAt 時應填入時間戳")
	}

	// 空清單把表清空。
	if n, err := d.ReplaceTimeCardNicknames(nil, ""); err != nil || n != 0 {
		t.Fatalf("清空替換: n=%d err=%v", n, err)
	}
	learned, err = d.LearnedTimeCardNicknames()
	if err != nil || len(learned) != 0 {
		t.Fatalf("清空後 learned=%v err=%v", learned, err)
	}
}

func TestTimeCardNicknamesPersistAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟資料庫: %v", err)
	}
	if _, err := d.ReplaceTimeCardNicknames([]db.TimeCardNickname{
		{Nickname: "莎士比亞牌", CardID: 59, Score: 5, Support: 2, Samples: []string{"59莎士比亞牌"}},
	}, ""); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	d.Close()

	d2, err := db.Open(path)
	if err != nil {
		t.Fatalf("重新開啟資料庫: %v", err)
	}
	defer d2.Close()
	learned, err := d2.LearnedTimeCardNicknames()
	if err != nil {
		t.Fatalf("重開後 LearnedTimeCardNicknames: %v", err)
	}
	if got := learned[59]; len(got) != 1 || got[0] != "莎士比亞牌" {
		t.Fatalf("重開後 learned[59] = %v，want [莎士比亞牌]", got)
	}
	var ver string
	if err := d2.SQL().QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&ver); err != nil {
		t.Fatalf("讀 schema_version: %v", err)
	}
	if want := strconv.Itoa(db.CurrentSchemaVersion()); ver != want {
		t.Errorf("schema_version = %q，want %q", ver, want)
	}
}

func TestForumReplyBodiesFilter(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("開啟資料庫: %v", err)
	}
	defer d.Close()

	replies := []db.ForumReply{
		{Floor: 2, Body: "59莎士比亞牌好強"},
		{Floor: 3, Body: "這樓沒有相關資訊"},
		{Floor: 4, Body: "時光牌：32 司刻牌"},
	}
	if _, err := d.UpsertForumThreadWithReplies(&db.ForumThread{ThreadID: 7, Title: "彙整"}, replies, true); err != nil {
		t.Fatalf("寫入回文: %v", err)
	}
	if _, err := d.UpsertForumThreadWithReplies(&db.ForumThread{ThreadID: 8, Title: "別串"}, []db.ForumReply{
		{Floor: 2, Body: "蛾純獸2 心界牌 無新報"},
	}, true); err != nil {
		t.Fatalf("寫入回文: %v", err)
	}

	bodies, err := d.ForumReplyBodies("牌")
	if err != nil {
		t.Fatalf("ForumReplyBodies: %v", err)
	}
	if len(bodies) != 3 {
		t.Fatalf("含「牌」的回文 = %d 筆，want 3：%v", len(bodies), bodies)
	}
	if bodies[0] != "59莎士比亞牌好強" || bodies[1] != "時光牌：32 司刻牌" || bodies[2] != "蛾純獸2 心界牌 無新報" {
		t.Errorf("回文順序／內容不符：%v", bodies)
	}
	if _, err := d.ForumReplyBodies(""); err == nil {
		t.Error("空關鍵字應回錯")
	}
}
