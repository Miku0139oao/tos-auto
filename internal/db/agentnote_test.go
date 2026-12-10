package db

import (
	"strings"
	"testing"
)

func TestSaveAgentNoteAndDedupe(t *testing.T) {
	d := testDB(t)
	id, err := d.SaveAgentNote(AgentNote{Kind: "術語", Key: "拼圖盾", Text: "玩家統稱，官方名為指定形狀盾", Source: "巴哈討論串 1"})
	if err != nil || id <= 0 {
		t.Fatalf("SaveAgentNote: id=%d err=%v", id, err)
	}
	// 同 kind+key+text 去重：回同一筆，更新來源與狀態。
	id2, err := d.SaveAgentNote(AgentNote{Kind: "術語", Key: "拼圖盾", Text: "玩家統稱，官方名為指定形狀盾", Source: "使用者口述", Status: "confirmed"})
	if err != nil || id2 != id {
		t.Fatalf("去重失敗：id=%d id2=%d err=%v", id, id2, err)
	}
	notes, err := d.SearchAgentNotes("指定形狀盾", "", 10)
	if err != nil || len(notes) != 1 {
		t.Fatalf("SearchAgentNotes: %v %+v", err, notes)
	}
	if notes[0].Status != "confirmed" || notes[0].Source != "使用者口述" {
		t.Fatalf("去重後內容不符：%+v", notes[0])
	}
	// 空內容應回錯。
	if _, err := d.SaveAgentNote(AgentNote{Text: "   "}); err == nil {
		t.Fatalf("空白內容應回錯")
	}
	// 預設分類為其他。
	id3, err := d.SaveAgentNote(AgentNote{Text: "未分類筆記"})
	if err != nil {
		t.Fatalf("SaveAgentNote(預設分類): %v", err)
	}
	notes, _ = d.SearchAgentNotes("未分類", "其他", 10)
	if len(notes) != 1 || notes[0].ID != id3 {
		t.Fatalf("預設分類不符：%+v", notes)
	}
}

func TestSaveAgentNoteConfirmedAutoSource(t *testing.T) {
	d := testDB(t)
	if _, err := d.SaveAgentNote(AgentNote{Key: "11201", Text: "以司波深雪作隊長＋魔法科戰友才觸發", Status: "confirmed"}); err != nil {
		t.Fatalf("SaveAgentNote: %v", err)
	}
	notes, _ := d.SearchAgentNotes("11201", "", 10)
	if len(notes) != 1 || !strings.HasPrefix(notes[0].Source, "使用者確認 ") {
		t.Fatalf("confirmed 應自動補來源日期：%+v", notes)
	}
}

func TestUpdateAgentNoteByID(t *testing.T) {
	d := testDB(t)
	id, err := d.SaveAgentNote(AgentNote{Kind: "機制", Text: "舊內容"})
	if err != nil {
		t.Fatalf("SaveAgentNote: %v", err)
	}
	if _, err := d.SaveAgentNote(AgentNote{ID: id, Kind: "機制", Text: "新內容"}); err != nil {
		t.Fatalf("更新: %v", err)
	}
	if notes, _ := d.SearchAgentNotes("新內容", "", 10); len(notes) != 1 || notes[0].ID != id {
		t.Fatalf("更新後查詢不符：%+v", notes)
	}
	if _, err := d.SaveAgentNote(AgentNote{ID: 999999, Text: "x"}); err == nil {
		t.Fatalf("更新不存在的筆記應回錯")
	}
}

func TestAgentNotesForCard(t *testing.T) {
	d := testDB(t)
	must := func(n AgentNote) {
		t.Helper()
		if _, err := d.SaveAgentNote(n); err != nil {
			t.Fatalf("SaveAgentNote: %v", err)
		}
	}
	must(AgentNote{Kind: "隊伍", Key: "11201", Text: "key 以卡號"})
	must(AgentNote{Kind: "隊伍", Key: "", Ref: "11201,2999", Text: "ref 含卡號"})
	must(AgentNote{Kind: "隊伍", Key: "", Ref: "112011", Text: "相近卡號不該中"})
	must(AgentNote{Kind: "機制", Key: "司波深雪", Text: "key 以卡名"})
	notes, err := d.AgentNotesForCard(11201, "", 10)
	if err != nil || len(notes) != 2 {
		t.Fatalf("以卡號附掛：%v %+v", err, notes)
	}
	notes, err = d.AgentNotesForCard(11201, "司波深雪", 10)
	if err != nil || len(notes) != 3 {
		t.Fatalf("以卡名附掛：%v %+v", err, notes)
	}
	// confirmed 優先於 unverified。
	must(AgentNote{Kind: "隊伍", Key: "11201", Text: "已確認", Status: "confirmed"})
	notes, _ = d.AgentNotesForCard(11201, "", 10)
	if len(notes) == 0 || notes[0].Status != "confirmed" {
		t.Fatalf("confirmed 應排最前：%+v", notes)
	}
}

func TestIncrementAgentNoteHits(t *testing.T) {
	d := testDB(t)
	id, _ := d.SaveAgentNote(AgentNote{Text: "計次"})
	if err := d.IncrementAgentNoteHits([]int{id}); err != nil {
		t.Fatalf("IncrementAgentNoteHits: %v", err)
	}
	notes, _ := d.SearchAgentNotes("計次", "", 10)
	if len(notes) != 1 || notes[0].Hits != 1 {
		t.Fatalf("hits 不符：%+v", notes)
	}
	if err := d.IncrementAgentNoteHits(nil); err != nil {
		t.Fatalf("空清單應 no-op：%v", err)
	}
}
