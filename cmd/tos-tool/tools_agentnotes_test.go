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

func TestServeRememberSharedRole(t *testing.T) {
	base := testWritableAPI(t)
	userAPI := base.ForUser(2, toolapi.DefaultLimits)
	adminAPI := base.ForUser(1, toolapi.DefaultLimits)

	userTools := serveToolsFor(userAPI, false)
	if len(userTools) != 19 {
		t.Fatalf("一般使用者可見工具數 = %d，預期 19", len(userTools))
	}
	adminTools := serveToolsFor(adminAPI, true)
	if len(adminTools) != 24 {
		t.Fatalf("管理員可見工具數 = %d，預期 24", len(adminTools))
	}
	// 一般使用者清單不得含 AdminOnly（5 個）工具。
	for _, name := range []string{
		"tos_extreme_refresh", "tos_forum_refresh", "tos_db_stats",
		"tos_note_promote", "tos_note_demote",
	} {
		if findTool(userTools, name) != nil {
			t.Fatalf("一般使用者不應看得到 %s", name)
		}
	}
	// 圖卡渲染已在遠端服務開放（2026-12-12）：一般使用者也要看得到。
	if findTool(userTools, "tos_render_image") == nil {
		t.Fatal("一般使用者應看得到 tos_render_image")
	}
	// 健檢三工具的 hosted 行為（可見性、未綁定 bound:false、租戶隔離）見 TestServeCheckupToolsHosted。

	userRem := findTool(userTools, "tos_remember")
	if userRem == nil {
		t.Fatal("找不到 tos_remember")
	}
	if _, err := userRem.Handler(map[string]any{"kind": "機制", "key": "test", "text": "不可寫共用", "shared": true}); err == nil {
		t.Fatal("一般使用者呼叫 shared=true 應被拒絕")
	}

	adminRem := findTool(adminTools, "tos_remember")
	out, err := adminRem.Handler(map[string]any{"kind": "機制", "key": "test", "text": "共用層官方規則", "shared": true})
	if err != nil {
		t.Fatalf("管理員 shared=true 失敗: %v", err)
	}
	if shared, _ := out.(map[string]any)["shared"].(bool); !shared {
		t.Fatalf("期望回傳 shared=true: %+v", out)
	}

	// 一般使用者應能從共享層讀到該筆記，但私人配額仍為 0。
	got, err := userAPI.RecallNotes("共用層官方規則", "", 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("user recall 共用筆記 = %+v, err=%v", got, err)
	}
	var noteUID int64
	if err := base.DB.SQL().QueryRow(`SELECT user_id FROM agent_notes WHERE id = ?`, got[0].ID).Scan(&noteUID); err != nil || noteUID != 0 {
		t.Fatalf("共享筆記 user_id = %d, err=%v（預期 0）", noteUID, err)
	}
	if cnt, _, err := base.DB.NoteUsageFor(2); err != nil || cnt != 0 {
		t.Fatalf("共用層筆記不應佔用使用者私人配額: cnt=%d err=%v", cnt, err)
	}
}
