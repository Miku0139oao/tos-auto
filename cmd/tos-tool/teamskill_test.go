package main

// 隊伍技：MCP 工具端到端測試（解析邏輯測試在 internal/teamskill）。

import (
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func TestMCPTeamSkill(t *testing.T) {
	api, path := testQueryAPI(t)
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := d.ReplaceTeamSkills([]db.TeamSkill{
		{CardID: 11201, CardName: "司波深雪", Seq: 0, Description: "塗珠與無視盾", Activate: "作隊長", SkillTags: "無視攻前盾", Relative: "11201"},
	}); err != nil {
		t.Fatalf("ReplaceTeamSkills: %v", err)
	}
	d.Close()

	out, err := mcpTeamSkill(api, map[string]any{"card": "11201"})
	if err != nil {
		t.Fatalf("mcpTeamSkill: %v", err)
	}
	m := out.(map[string]any)
	if m["count"] != 1 {
		t.Fatalf("count = %v，預期 1", m["count"])
	}
	out, err = mcpTeamSkill(api, map[string]any{"query": "無視"})
	if err != nil {
		t.Fatalf("mcpTeamSkill query: %v", err)
	}
	if out.(map[string]any)["count"] != 1 {
		t.Fatalf("關鍵字 count = %v，預期 1", out.(map[string]any)["count"])
	}
	if _, err := mcpTeamSkill(api, map[string]any{}); err == nil {
		t.Fatalf("空參數應回錯")
	}
}
