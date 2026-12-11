// Agent 筆記 MCP 工具：MCP 端自學習（tos_remember／tos_recall）。
// 寫入本機 agent_notes 表；卡片詳情（tos_get_card）會自動附掛相關筆記。
package main

import (
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// agentNoteMCPTools 回傳 Agent 筆記相關的 MCP 工具。
func agentNoteMCPTools(api *toolapi.API) []mcp.Tool {
	return []mcp.Tool{
		{
			Name: "tos_remember",
			Description: "把學到的遊戲知識寫入本機知識庫（agent_notes），供之後所有 session 與工具召回。" +
				"適合：術語與官方名對照、機制細節、隊伍判斷、關卡要點、對既有資料的更正。使用者親自確認的事實請設 status=confirmed（source 會自動標「使用者確認 日期」）；AI 自行整理的用預設 unverified。" +
				"同 kind+key+text 會去重更新；要改既有筆記時帶 id（先用 tos_recall 取得）。資料以遊戲內文字為最終權威。",
			InputSchema: obj(map[string]any{
				"kind":   strProp("分類：術語／機制／隊伍／關卡／更正／其他（預設其他）"),
				"key":    strProp("主題鍵：卡號、卡名、關卡名、術語…（方便召回與附掛）"),
				"text":   strProp("筆記內容（必填）"),
				"source": strProp("出處：討論串、網址、使用者口述…"),
				"status": strProp("confirmed（使用者確認）或 unverified（預設）"),
				"ref":    strProp("相關卡號／關卡，逗號分隔（tos_get_card 會依卡號附掛）"),
				"id":     intProp("要更新的既有筆記編號（tos_recall 取得；0 表示新增）"),
				"shared": boolProp("僅管理員：設為 true 時直接寫入共享知識層（所有使用者唯讀可見）"),
			}),
			Handler: func(args map[string]any) (any, error) {
				return mcpRemember(api, args)
			},
		},
		{
			Name:     "tos_recall",
			ReadOnly: true,
			Description: "檢索本機知識庫（agent_notes）：先前寫入的遊戲知識、更正與使用者確認。" +
				"回答前先召回可避免重複犯錯；confirmed 筆記視為使用者已確認，優先用於修正工具資料。",
			InputSchema: obj(map[string]any{
				"query": strProp("關鍵字（比對內容、key、來源、參照）"),
				"kind":  strProp("只看某分類（術語／機制／隊伍／關卡／更正／其他）"),
				"limit": intProp("筆數（預設 20，上限 100）"),
			}),
			Handler: func(args map[string]any) (any, error) {
				return mcpRecall(api, args)
			},
		},
	}
}

func argBool(args map[string]any, key string) bool {
	switch v := args[key].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	}
	return false
}

func mcpRemember(api *toolapi.API, args map[string]any) (any, error) {
	status := strings.TrimSpace(argStr(args, "status"))
	if status != "confirmed" {
		status = "unverified"
	}
	note := db.AgentNote{
		ID:     argInt(args, "id", 0),
		Kind:   strings.TrimSpace(argStr(args, "kind")),
		Key:    strings.TrimSpace(argStr(args, "key")),
		Text:   strings.TrimSpace(argStr(args, "text")),
		Source: strings.TrimSpace(argStr(args, "source")),
		Status: status,
		Ref:    strings.TrimSpace(argStr(args, "ref")),
	}
	shared := argBool(args, "shared")
	var (
		id  int
		err error
	)
	if shared {
		id, err = api.RememberSharedNote(note)
	} else {
		id, err = api.RememberNote(note)
	}
	if err != nil {
		return nil, err
	}
	msg := "已寫入知識庫；之後可用 tos_recall 召回，卡片相關筆記會附在 tos_get_card。"
	if shared {
		msg = "已寫入共享知識層；所有使用者可用 tos_recall／tos_get_card 讀取。"
	}
	return map[string]any{
		"id":     id,
		"saved":  true,
		"shared": shared,
		"status": status,
		"note":   msg,
	}, nil
}

func mcpRecall(api *toolapi.API, args map[string]any) (any, error) {
	notes, err := api.RecallNotes(strings.TrimSpace(argStr(args, "query")),
		strings.TrimSpace(argStr(args, "kind")), argInt(args, "limit", 20))
	if err != nil {
		return nil, err
	}
	out := map[string]any{"count": len(notes), "notes": notes}
	if len(notes) == 0 {
		out["note"] = "知識庫查無相關筆記；可用 tos_remember 寫入學到的事。"
	}
	return out, nil
}
