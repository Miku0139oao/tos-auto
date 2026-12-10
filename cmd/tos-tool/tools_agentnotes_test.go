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
