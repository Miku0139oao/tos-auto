package toolapi

import (
	"strings"
	"sync"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// 每個請求以 ForUser 取得獨立身分；不同身分的筆記互不可見。
func TestForUserTenantIsolation(t *testing.T) {
	base := testAPI(t)
	a1 := base.ForUser(1, DefaultLimits)
	a2 := base.ForUser(2, DefaultLimits)

	if _, err := a1.RememberNote(db.AgentNote{Kind: "隊伍", Text: "使用者一的筆記"}); err != nil {
		t.Fatalf("a1.RememberNote: %v", err)
	}
	if _, err := a2.RememberNote(db.AgentNote{Kind: "隊伍", Text: "使用者二的筆記"}); err != nil {
		t.Fatalf("a2.RememberNote: %v", err)
	}

	notes, err := a1.RecallNotes("", "", 0)
	if err != nil || len(notes) != 1 {
		t.Fatalf("a1.RecallNotes: %v %+v", err, notes)
	}
	if strings.Contains(notes[0].Text, "使用者二") {
		t.Fatalf("使用者一看到使用者二的筆記：%+v", notes)
	}
	// base（userID=0）是共享視角：不應看到任何私人筆記。
	shared, _ := base.RecallNotes("", "", 0)
	if len(shared) != 0 {
		t.Fatalf("共享視角不應看到私人筆記：%+v", shared)
	}
}

// 配額：單則字元上限、則數上限、總量上限。
func TestRememberNoteLimits(t *testing.T) {
	a := testAPI(t).ForUser(9, &Limits{MaxNotes: 2, MaxNoteChars: 10, MaxNoteBytes: 1 << 20})
	if _, err := a.RememberNote(db.AgentNote{Text: strings.Repeat("長", 11)}); err == nil {
		t.Fatal("超過字元上限應被拒絕")
	}
	if _, err := a.RememberNote(db.AgentNote{Text: "第一則"}); err != nil {
		t.Fatalf("第一則: %v", err)
	}
	if _, err := a.RememberNote(db.AgentNote{Text: "第二則"}); err != nil {
		t.Fatalf("第二則: %v", err)
	}
	if _, err := a.RememberNote(db.AgentNote{Text: "第三則"}); err == nil {
		t.Fatal("超過則數上限應被拒絕")
	}

	small := testAPI(t).ForUser(10, &Limits{MaxNotes: 100, MaxNoteChars: 100, MaxNoteBytes: 10})
	if _, err := small.RememberNote(db.AgentNote{Text: "0123456789"}); err != nil {
		t.Fatalf("總量第一則: %v", err)
	}
	if _, err := small.RememberNote(db.AgentNote{Text: "x"}); err == nil {
		t.Fatal("超過總量上限應被拒絕")
	}
}

// 併發使用多個 ForUser 實例不得互相污染（配合 go test -race）。
func TestForUserConcurrent(t *testing.T) {
	base := testAPI(t)
	var wg sync.WaitGroup
	for u := int64(1); u <= 8; u++ {
		u := u
		wg.Add(1)
		go func() {
			defer wg.Done()
			api := base.ForUser(u, DefaultLimits)
			for i := 0; i < 5; i++ {
				if _, err := api.RememberNote(db.AgentNote{Kind: "隊伍", Text: "併發筆記"}); err != nil {
					t.Errorf("user %d RememberNote: %v", u, err)
					return
				}
				notes, err := api.RecallNotes("", "", 0)
				if err != nil {
					t.Errorf("user %d RecallNotes: %v", u, err)
					return
				}
				for _, n := range notes {
					_ = n.Text
				}
			}
		}()
	}
	wg.Wait()
	// 每個身分都只看得到自己的（每位使用者 1 則去重後筆記）。
	for u := int64(1); u <= 8; u++ {
		notes, err := base.ForUser(u, DefaultLimits).RecallNotes("", "", 0)
		if err != nil || len(notes) != 1 {
			t.Fatalf("user %d 筆記數 = %d err=%v", u, len(notes), err)
		}
	}
}
