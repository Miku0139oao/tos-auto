// Agent 筆記 MCP 工具：MCP 端自學習（tos_remember／tos_recall）。
// 寫入本機 agent_notes 表；卡片詳情（tos_get_card）會自動附掛相關筆記。
package main

import (
	"fmt"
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
				"同 kind+key+text 會去重更新；要改既有筆記時帶 id（先用 tos_recall 取得）。" +
				"遠端 tos-ai.app 模式寫入的是呼叫者私人筆記；要提供給所有人使用請設 propose=true 投稿共用層（或稍後用 tos_propose_note），由達人／管理員審核，採納後全體可用。資料以遊戲內文字為最終權威。",
			InputSchema: obj(map[string]any{
				"kind":    strProp("分類：術語／機制／隊伍／關卡／更正／其他（預設其他）"),
				"key":     strProp("主題鍵：卡號、卡名、關卡名、術語…（方便召回與附掛）"),
				"text":    strProp("筆記內容（必填）"),
				"source":  strProp("出處：討論串、網址、使用者口述…"),
				"status":  strProp("confirmed（使用者確認）或 unverified（預設）"),
				"ref":     strProp("相關卡號／關卡，逗號分隔（tos_get_card 會依卡號附掛）"),
				"id":      intProp("要更新的既有筆記編號（tos_recall 取得；0 表示新增）"),
				"shared":  boolProp("僅管理員：設為 true 時直接寫入共享知識層（所有使用者唯讀可見）"),
				"propose": boolProp("寫入後投稿共用層審核（遠端 tos-ai.app 模式；由達人／管理員審核採納；管理員 shared=true 直接共用不需投稿）"),
			}),
			Handler: func(args map[string]any) (any, error) {
				return mcpRemember(api, args)
			},
		},
		{
			Name: "tos_propose_note",
			Description: "把你自己的私人筆記投稿到共用知識層審核佇列（遠端 tos-ai.app 模式）：投稿後系統會通知達人／管理員審核，" +
				"採納後所有使用者可用 tos_recall／tos_get_card 讀取；退回則維持私人。action=submit（預設）或 withdraw（撤回）。" +
				"可先用 tos_recall 找到想分享的私人筆記 id；投稿當下也可用 tos_remember(propose=true) 一步完成。",
			InputSchema: obj(map[string]any{
				"id":     intProp("私人筆記編號（tos_remember／tos_recall 回傳的 id）"),
				"action": strProp("submit（預設，投稿共用）或 withdraw（撤回投稿）"),
			}, "id"),
			Handler: func(args map[string]any) (any, error) {
				return mcpProposeNote(api, args)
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
	out := map[string]any{
		"id":     id,
		"saved":  true,
		"shared": shared,
		"status": status,
		"note":   msg,
	}
	if argBool(args, "propose") && !shared {
		if api.UserID() <= 0 {
			out["proposed"] = false
			out["note"] = msg + "（本機模式寫入的筆記本來就屬於共用層，不需要投稿審核。）"
			return out, nil
		}
		notified, err := proposeNoteAndNotify(api, id)
		if err != nil {
			return nil, fmt.Errorf("筆記已儲存為 #%d，但投稿共用層失敗：%w", id, err)
		}
		out["proposed"] = true
		out["proposal_status"] = "pending_review"
		out["reviewers_notified"] = notified
		out["note"] = "已寫入並投稿共用層（待達人／管理員審核）；採納後所有使用者可用 tos_recall／tos_get_card 讀取，審核結果會以站內通知告知。"
	}
	return out, nil
}

// proposeNoteAndNotify 投稿共用層並以站內通知＋Discord webhook 通知審核者（best-effort）。
func proposeNoteAndNotify(api *toolapi.API, id int) (int, error) {
	if err := api.ProposeNote(id); err != nil {
		return 0, err
	}
	return 0, nil
}

// mcpProposeNote 處理 tos_propose_note（submit／withdraw）。
func mcpProposeNote(api *toolapi.API, args map[string]any) (any, error) {
	id := argInt(args, "id", 0)
	if id <= 0 {
		return nil, fmt.Errorf("請提供有效的筆記編號（id）")
	}
	action := strings.ToLower(strings.TrimSpace(argStr(args, "action")))
	if action == "" {
		action = "submit"
	}
	switch action {
	case "submit", "propose":
		if api.UserID() <= 0 {
			return map[string]any{
				"id":        id,
				"submitted": false,
				"shared":    true,
				"note":      "本機模式寫入的筆記本來就屬於共用層，不需要投稿審核；遠端 tos-ai.app 模式才需要投稿。",
			}, nil
		}
		notified, err := proposeNoteAndNotify(api, id)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"id":                 id,
			"submitted":          true,
			"proposal_status":    "pending_review",
			"reviewers_notified": notified,
			"note":               "已投稿共用層，待達人／管理員審核；採納後所有使用者可用，審核結果會以站內通知告知。",
		}, nil
	case "withdraw":
		if err := api.WithdrawProposal(id); err != nil {
			return nil, err
		}
		return map[string]any{
			"id":        id,
			"withdrawn": true,
			"note":      "已撤回共用層投稿；筆記維持私人。",
		}, nil
	default:
		return nil, fmt.Errorf("action 只能是 submit 或 withdraw")
	}
}

func mcpRecall(api *toolapi.API, args map[string]any) (any, error) {
	q := strings.TrimSpace(argStr(args, "query"))
	notes, err := api.RecallNotes(q, strings.TrimSpace(argStr(args, "kind")), argInt(args, "limit", 20))
	if err != nil {
		return nil, err
	}
	out := map[string]any{"count": len(notes), "notes": notes}
	if len(notes) == 0 {
		out["note"] = "知識庫查無相關筆記；可用 tos_remember 寫入學到的事。"
	}
	return out, nil
}
