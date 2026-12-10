package main

// 隊伍技：JSON 攤平與 MCP 工具端到端測試。

import (
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func TestParseVersionRank(t *testing.T) {
	cases := map[string]int{
		"":         0,
		"v1.00":    1000,
		"v9.25":    9025,
		"v2024.40": 2024040,
		"壞資料":      0,
	}
	for in, want := range cases {
		if got := parseVersionRank(in); got != want {
			t.Errorf("parseVersionRank(%q) = %d，want %d", in, got, want)
		}
	}
	if parseVersionRank("v2024.40") <= parseVersionRank("v9.25") {
		t.Errorf("新式版本應大於舊式")
	}
}

func TestParseTeamSkillFile(t *testing.T) {
	raw := []byte(`{
	  "source": "test",
	  "cards": [
	    {
	      "id": 11201,
	      "name": "司波深雪",
	      "team_skills": [
	        {"description": "第一條\n第二行", "activate": "作隊長", "skill_tags": ["增攻"], "activate_tags": ["指定隊長戰友"], "relative": [11201, 11202]},
	        {"description": "   ", "activate": ""},
	        {"description": "第二條", "activate": "", "skill_tags": [], "activate_tags": [], "relative": []}
	      ]
	    },
	    {"id": 0, "name": "壞卡", "team_skills": [{"description": "不該收"}]}
	  ]
	}`)
	rows, err := parseTeamSkillFile(raw)
	if err != nil {
		t.Fatalf("parseTeamSkillFile: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d，預期 2（空白描述與無卡號應跳過）", len(rows))
	}
	if rows[0].CardID != 11201 || rows[0].CardName != "司波深雪" || rows[0].Seq != 0 {
		t.Fatalf("第一筆不符：%+v", rows[0])
	}
	if rows[0].Relative != "11201,11202" || rows[0].SkillTags != "增攻" {
		t.Fatalf("欄位串接不符：%+v", rows[0])
	}
	if !strings.Contains(rows[0].Description, "第一條\n第二行") {
		t.Fatalf("描述換行應保留：%q", rows[0].Description)
	}
	if rows[1].Seq != 1 {
		t.Fatalf("seq 應連續編號（跳過空白後仍遞增）：%+v", rows[1])
	}
	if _, err := parseTeamSkillFile([]byte("not json")); err == nil {
		t.Fatalf("壞 JSON 應回錯")
	}
}

func TestDistinctCardCount(t *testing.T) {
	rows := []db.TeamSkill{{CardID: 1}, {CardID: 1}, {CardID: 2}, {CardID: 2}, {CardID: 3}}
	if got := distinctCardCount(rows); got != 3 {
		t.Fatalf("distinctCardCount = %d，want 3", got)
	}
	if got := distinctCardCount(nil); got != 0 {
		t.Fatalf("空清單 = %d，want 0", got)
	}
}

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
