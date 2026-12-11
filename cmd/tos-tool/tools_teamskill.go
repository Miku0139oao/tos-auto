// 隊伍技 MCP 工具：查詢卡片隊伍技原文與發動條件。
// 註冊於 tools.go 的 mcpTools（append teamSkillMCPTools(api)），本檔可獨立測試。
package main

import (
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// teamSkillMCPTools 回傳隊伍技相關的 MCP 工具。
func teamSkillMCPTools(api *toolapi.API) []mcp.Tool {
	return []mcp.Tool{
		{
			Name:     "tos_team_skill",
			ReadOnly: true,
			Description: "查詢隊伍技（團隊被動技能）原文與發動條件：無視盾、增傷、轉化（社群稱塗珠）、擋死、延秒等，常由隊長／戰友／系列成員條件觸發。" +
				"以卡片查該卡全部隊伍技，或以關鍵字檢索描述、條件與效果標籤（如「無視拼圖盾」「轉化」）；card 與 query 擇一。" +
				"關鍵字檢索會把同內容技能合併成一筆（現行版本卡為代表，其他卡列 also_on）。" +
				"組隊時先確認哪些盾由隊伍技內建解決，再配解盾卡。資料來源為 tos-tools 社群整理（每日更新），最終以遊戲內文字為準。",
			InputSchema: obj(map[string]any{
				"card":  strProp("卡片編號／名稱／別名（查該卡的全部隊伍技）"),
				"query": strProp("關鍵字（檢索隊伍技描述、發動條件與卡名）"),
				"limit": intProp("關鍵字檢索筆數（預設 10，上限 50）"),
			}),
			Handler: func(args map[string]any) (any, error) {
				return mcpTeamSkill(api, args)
			},
		},
	}
}

func mcpTeamSkill(api *toolapi.API, args map[string]any) (any, error) {
	views, err := api.TeamSkill(strings.TrimSpace(argStr(args, "card")),
		strings.TrimSpace(argStr(args, "query")), argInt(args, "limit", 10))
	if err != nil {
		return nil, err
	}
	out := map[string]any{"count": len(views), "team_skills": views}
	if len(views) == 0 {
		out["note"] = "查無隊伍技；可換關鍵字或確認已執行 tos-tool team-skill fetch（資料來源 tos-tools）。"
	}
	return out, nil
}
