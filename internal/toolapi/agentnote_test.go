package toolapi

import (
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
)

func TestRememberAndRecallNotes(t *testing.T) {
	a := testAPI(t)
	id, err := a.RememberNote(db.AgentNote{Kind: "術語", Key: "拼圖盾", Text: "玩家統稱＝官方「指定形狀盾」", Status: "confirmed"})
	if err != nil || id <= 0 {
		t.Fatalf("RememberNote: id=%d err=%v", id, err)
	}
	notes, err := a.RecallNotes("拼圖盾", "", 0)
	if err != nil || len(notes) != 1 {
		t.Fatalf("RecallNotes: %v %+v", err, notes)
	}
	if notes[0].Status != "confirmed" || !strings.HasPrefix(notes[0].Source, "使用者確認 ") {
		t.Fatalf("confirmed 筆記內容不符：%+v", notes[0])
	}
	// 召回會累計 hits。
	notes, _ = a.RecallNotes("拼圖盾", "", 0)
	if len(notes) != 1 || notes[0].Hits != 1 {
		t.Fatalf("hits 應累計：%+v", notes)
	}
	// 分類篩選。
	if notes, _ := a.RecallNotes("", "術語", 0); len(notes) != 1 {
		t.Fatalf("分類篩選不符：%+v", notes)
	}
	if notes, _ := a.RecallNotes("", "關卡", 0); len(notes) != 0 {
		t.Fatalf("其他分類不應命中：%+v", notes)
	}
}

func TestCardAttachesNotes(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{{ID: 11201, Name: "司波深雪"}}); err != nil {
		t.Fatalf("UpsertCards: %v", err)
	}
	must := func(n db.AgentNote) {
		t.Helper()
		if _, err := a.RememberNote(n); err != nil {
			t.Fatalf("RememberNote: %v", err)
		}
	}
	must(db.AgentNote{Kind: "隊伍", Key: "11201", Text: "需以司波深雪作隊長＋魔法科戰友"})
	must(db.AgentNote{Kind: "隊伍", Ref: "11201,2999", Text: "另有共享流光連動"})
	view, err := a.Card("11201")
	if err != nil {
		t.Fatalf("Card: %v", err)
	}
	if len(view.Notes) != 2 {
		t.Fatalf("卡片應附掛 2 則筆記：%+v", view.Notes)
	}
}
