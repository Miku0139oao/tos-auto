package main

import (
	"path/filepath"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

func testWritableAPI(t *testing.T) *toolapi.API {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return toolapi.New(d)
}

func TestMCPAgentNotes(t *testing.T) {
	api := testWritableAPI(t)
	out, err := mcpRemember(api, map[string]any{
		"kind": "術語", "key": "拼圖盾", "text": "玩家統稱＝官方「指定形狀盾」", "status": "confirmed",
	})
	if err != nil {
		t.Fatalf("mcpRemember: %v", err)
	}
	m := out.(map[string]any)
	if m["id"].(int) <= 0 || m["status"] != "confirmed" {
		t.Fatalf("remember 回應不符：%+v", m)
	}
	id := m["id"].(int)
	out, err = mcpRecall(api, map[string]any{"query": "拼圖盾"})
	if err != nil {
		t.Fatalf("mcpRecall: %v", err)
	}
	if out.(map[string]any)["count"] != 1 {
		t.Fatalf("recall count = %v，預期 1", out.(map[string]any)["count"])
	}
	// 依 id 更新內容。
	if _, err := mcpRemember(api, map[string]any{"id": id, "kind": "術語", "key": "拼圖盾", "text": "更正：官方「指定形狀盾」", "status": "confirmed"}); err != nil {
		t.Fatalf("更新筆記: %v", err)
	}
	out, _ = mcpRecall(api, map[string]any{"query": "更正"})
	if out.(map[string]any)["count"] != 1 {
		t.Fatalf("更新後應查得到：%+v", out)
	}
	if _, err := mcpRemember(api, map[string]any{}); err == nil {
		t.Fatalf("空內容應回錯")
	}
	if out, err := mcpRecall(api, map[string]any{"query": "不存在的主題"}); err != nil || out.(map[string]any)["count"] != 0 {
		t.Fatalf("查無筆記應回 0：%v %+v", err, out)
	}
}

// TestLocalModeNotesAndProposal 驗證本機 stdio 模式（userID=0）：筆記直接寫入
// 共享層，投稿與撤回工具回傳說明而不寫入待審核狀態。
func TestLocalModeNotesAndProposal(t *testing.T) {
	api := testWritableAPI(t)
	if api.UserID() != 0 {
		t.Fatalf("本機 API userID = %d，預期 0", api.UserID())
	}
	out, err := mcpRemember(api, map[string]any{
		"kind": "機制", "key": "本機投稿", "text": "本機模式寫入的就是共用層", "propose": true,
	})
	if err != nil {
		t.Fatalf("mcpRemember: %v", err)
	}
	m := out.(map[string]any)
	if m["proposed"] != false {
		t.Fatalf("本機模式不應進入投稿流程：%+v", m)
	}
	id := m["id"].(int)
	var uid int64
	if err := api.DB.SQL().QueryRow(`SELECT user_id FROM agent_notes WHERE id = ?`, id).Scan(&uid); err != nil || uid != 0 {
		t.Fatalf("本機筆記 user_id = %d, err=%v（預期 0＝共用層）", uid, err)
	}
	if pending, err := api.DB.ListNoteProposals(10); err != nil || len(pending) != 0 {
		t.Fatalf("本機寫入不應產生待審核投稿：%+v err=%v", pending, err)
	}
	res, err := mcpProposeNote(api, map[string]any{"id": id})
	if err != nil {
		t.Fatalf("mcpProposeNote: %v", err)
	}
	if rm := res.(map[string]any); rm["submitted"] != false || rm["shared"] != true {
		t.Fatalf("本機投稿回應不符：%+v", rm)
	}
	if _, err := mcpProposeNote(api, map[string]any{"id": 0}); err == nil {
		t.Fatal("缺少有效 id 應回錯")
	}
}
