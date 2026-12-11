package db

import (
	"strings"
	"testing"
)

// 多租戶筆記：私人筆記彼此隔離，recall／卡片附註只看得到共享層＋自己。
func TestAgentNotesTenantIsolation(t *testing.T) {
	d := testDB(t)
	n1, err := d.SaveAgentNoteFor(1, AgentNote{Kind: "隊伍", Key: "101", Text: "使用者一的私人筆記"})
	if err != nil {
		t.Fatalf("SaveAgentNoteFor(1): %v", err)
	}
	if _, err := d.SaveAgentNoteFor(2, AgentNote{Kind: "隊伍", Key: "101", Text: "使用者二的私人筆記"}); err != nil {
		t.Fatalf("SaveAgentNoteFor(2): %v", err)
	}
	sharedID, err := d.SaveAgentNoteFor(0, AgentNote{Kind: "術語", Key: "拼圖盾", Text: "共享層知識"})
	if err != nil {
		t.Fatalf("SaveAgentNoteFor(0): %v", err)
	}

	notes, err := d.SearchAgentNotesFor(1, "", "", 0)
	if err != nil {
		t.Fatalf("SearchAgentNotesFor(1): %v", err)
	}
	if len(notes) != 2 {
		t.Fatalf("使用者一應看到自己＋共享共 2 則，得到 %d：%+v", len(notes), notes)
	}
	for _, n := range notes {
		if strings.Contains(n.Text, "使用者二") {
			t.Fatalf("使用者一不可看到使用者二的筆記：%+v", n)
		}
	}

	// user_id=0（本機／共享視角）只看得到共享層。
	shared, err := d.SearchAgentNotesFor(0, "", "", 0)
	if err != nil {
		t.Fatalf("SearchAgentNotesFor(0): %v", err)
	}
	if len(shared) != 1 || shared[0].ID != sharedID {
		t.Fatalf("共享視角應只有共享筆記：%+v", shared)
	}

	// 更新他人筆記必須失敗（擁有權檢查）。
	if _, err := d.SaveAgentNoteFor(2, AgentNote{ID: n1, Kind: "隊伍", Text: "竄改"}); err == nil {
		t.Fatal("更新他人筆記應被拒絕")
	}

	// 卡片附註同樣只含共享層＋自己。
	cardNotes, err := d.AgentNotesForCardFor(2, 101, "", 0)
	if err != nil {
		t.Fatalf("AgentNotesForCardFor: %v", err)
	}
	for _, n := range cardNotes {
		if strings.Contains(n.Text, "使用者一") {
			t.Fatalf("使用者二不可看到使用者一的卡片筆記：%+v", n)
		}
	}
}

// promote 只能搬自己的私人筆記；demote 只能還原曾 promote 的共享筆記。
func TestPromoteDemoteNote(t *testing.T) {
	d := testDB(t)
	noteID, err := d.SaveAgentNoteFor(5, AgentNote{Kind: "術語", Text: "管理員的私人筆記"})
	if err != nil {
		t.Fatalf("SaveAgentNoteFor: %v", err)
	}
	// 別人的筆記不能 promote。
	if err := d.PromoteNote(6, noteID); err == nil {
		t.Fatal("promote 他人筆記應被拒絕")
	}
	if err := d.PromoteNote(5, noteID); err != nil {
		t.Fatalf("PromoteNote: %v", err)
	}
	// promote 後進入共享層，任何使用者 recall 都看得到。
	notes, err := d.SearchAgentNotesFor(7, "管理員的私人筆記", "", 0)
	if err != nil || len(notes) != 1 {
		t.Fatalf("promote 後應在共享層：%v %+v", err, notes)
	}
	// 再 promote 一次應失败（已非自己的私人筆記）。
	if err := d.PromoteNote(5, noteID); err == nil {
		t.Fatal("重複 promote 應被拒絕")
	}
	// demote 還原給原擁有者。
	if err := d.DemoteNote(noteID); err != nil {
		t.Fatalf("DemoteNote: %v", err)
	}
	notes, _ = d.SearchAgentNotesFor(7, "管理員的私人筆記", "", 0)
	if len(notes) != 0 {
		t.Fatalf("demote 後不應在共享層：%+v", notes)
	}
	notes, _ = d.SearchAgentNotesFor(5, "管理員的私人筆記", "", 0)
	if len(notes) != 1 {
		t.Fatalf("demote 後應回到原擁有者：%+v", notes)
	}
	// 原生共享筆記不可 demote。
	sharedID, _ := d.SaveAgentNoteFor(0, AgentNote{Kind: "術語", Text: "原生共享知識"})
	if err := d.DemoteNote(sharedID); err == nil {
		t.Fatal("原生共享筆記 demote 應被拒絕")
	}
	// 再次 demote 已還原的筆記也應失敗。
	if err := d.DemoteNote(noteID); err == nil {
		t.Fatal("重複 demote 應被拒絕")
	}
}

// 配額統計與匯出只涵蓋自己的私人筆記。
func TestNoteUsageAndExport(t *testing.T) {
	d := testDB(t)
	if _, err := d.SaveAgentNoteFor(3, AgentNote{Kind: "a", Text: "12345"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveAgentNoteFor(3, AgentNote{Kind: "b", Text: "678"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveAgentNoteFor(4, AgentNote{Kind: "c", Text: "他人的筆記"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveAgentNoteFor(0, AgentNote{Kind: "d", Text: "共享"}); err != nil {
		t.Fatal(err)
	}
	count, bytes, err := d.NoteUsageFor(3)
	if err != nil {
		t.Fatalf("NoteUsageFor: %v", err)
	}
	if count != 2 || bytes != 8 {
		t.Fatalf("usage = (%d, %d)，期望 (2, 8)", count, bytes)
	}
	notes, err := d.NotesForExport(3)
	if err != nil || len(notes) != 2 {
		t.Fatalf("NotesForExport: %v %+v", err, notes)
	}
	for _, n := range notes {
		if n.Kind == "c" || n.Kind == "d" {
			t.Fatalf("匯出不可包含他人／共享筆記：%+v", n)
		}
	}
}
