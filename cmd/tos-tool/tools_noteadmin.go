// 管理員筆記工具：tos_note_promote／tos_note_demote（僅 admin 可見、可呼叫）。
// promote 只能搬「自己的」私人筆記到共享層；demote 只能還原曾 promote 的共享筆記。
package main

import (
	"fmt"

	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

func noteAdminMCPTools(api *toolapi.API) []mcp.Tool {
	return []mcp.Tool{
		{
			Name: "tos_note_promote",
			Description: "把管理員自己的私人筆記發布到共享知識層（所有使用者可見）。" +
				"只能 promote 自己以 tos_remember 寫入的筆記；成功後該筆記的 id 不變、對所有人可見。僅管理員可用。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "integer", "description": "筆記編號（tos_remember／tos_recall 回傳的 id）"},
				},
				"required": []string{"id"},
			},
			AdminOnly: true,
			Handler: func(args map[string]any) (any, error) {
				id := argInt(args, "id", 0)
				if id <= 0 {
					return nil, fmt.Errorf("請提供有效的筆記編號（id）")
				}
				if err := api.PromoteNote(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "promoted": id, "note": "已發布到共享知識層"}, nil
			},
		},
		{
			Name: "tos_note_demote",
			Description: "將共享層一則曾由私人 promote 上來的筆記還原給原擁有者（僅管理員）。" +
				"原生共享筆記（非 promote）不可 demote。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "integer", "description": "共享層筆記編號"},
				},
				"required": []string{"id"},
			},
			AdminOnly: true,
			Handler: func(args map[string]any) (any, error) {
				id := argInt(args, "id", 0)
				if id <= 0 {
					return nil, fmt.Errorf("請提供有效的筆記編號（id）")
				}
				if err := api.DemoteNote(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "demoted": id, "note": "已還原給原擁有者"}, nil
			},
		},
	}
}
