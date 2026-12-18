package main

import (
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/levelcalc"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
)

func TestLevelCalcToolRegistered(t *testing.T) {
	tools := levelCalcMCPTools(nil)
	if len(tools) != 1 {
		t.Fatalf("應只有 1 個工具，實得 %d", len(tools))
	}
	tool := tools[0]
	if tool.Name != "tos_level_calc" || !tool.ReadOnly || tool.AdminOnly || tool.ServerDisabled || tool.V1Disabled {
		t.Fatalf("工具旗標不符：%+v", tool)
	}
	req, _ := tool.InputSchema["required"].([]string)
	if len(req) != 1 || req[0] != "level" {
		t.Fatalf("required 應為 [level]，實得 %v", tool.InputSchema["required"])
	}
	props := tool.InputSchema["properties"].(map[string]any)
	for _, key := range []string{"mode", "level", "exp", "exp_percent", "target_level", "target_space", "runs", "exp_per_run", "base_exp", "guild_level", "terry", "exp_bottle", "stamina_per_run", "current_stamina", "count"} {
		if _, ok := props[key]; !ok {
			t.Errorf("InputSchema 缺少 %s", key)
		}
	}
	// 非管理員的可見工具集應包含它（go-agent guest allow-list 需要 ReadOnly）。
	visible := false
	for _, v := range mcp.FilterVisible(tools, false) {
		if v.Name == "tos_level_calc" {
			visible = true
		}
	}
	if !visible {
		t.Error("非管理員應可見 tos_level_calc")
	}
}

func levelCalcResult(t *testing.T, args map[string]any) (map[string]any, map[string]any) {
	t.Helper()
	out, err := mcpLevelCalc(args)
	if err != nil {
		t.Fatalf("mcpLevelCalc(%v): %v", args, err)
	}
	m := out.(map[string]any)
	res, _ := m["result"].(map[string]any)
	return m, res
}

func TestMCPLevelCalcToLevel(t *testing.T) {
	// 試算表範例：1062 等 126382 經驗、目前體力 0、每場 160380 經驗／120 體 → 升到 1089 等。
	m, res := levelCalcResult(t, map[string]any{
		"level": 1062, "exp": 126382, "target_level": 1089,
		"exp_per_run": 160380, "stamina_per_run": 120, "current_stamina": 0,
	})
	if m["mode"] != "to_level" {
		t.Fatalf("mode 應自動判斷為 to_level，實得 %v", m["mode"])
	}
	if res["runs"].(int64) != 229 || res["refills_approx"].(int) != 84 {
		t.Errorf("runs/refills = %v/%v，want 229/84", res["runs"], res["refills_approx"])
	}
	if res["stamina_cost"].(int64) != 229*120 {
		t.Errorf("stamina_cost = %v", res["stamina_cost"])
	}
	if res["reached_level"].(int) != 1089 || res["reached_progress_pct"].(float64) != 3.55 {
		t.Errorf("reached = %v / %v", res["reached_level"], res["reached_progress_pct"])
	}
	target := m["target"].(levelcalc.LevelInfo)
	if target.Level != 1089 || target.StaminaCap != 252 || target.TeamSpace != 264 {
		t.Errorf("target = %+v", target)
	}
	if m["exp_per_run"].(int64) != 160380 || m["stamina_per_run"].(int) != 120 || m["starting_stamina"].(int) != 0 {
		t.Errorf("回顯輸入不符：%v %v %v", m["exp_per_run"], m["stamina_per_run"], m["starting_stamina"])
	}
	if notes, _ := m["notes"].([]string); len(notes) == 0 || !strings.Contains(strings.Join(notes, "\n"), "回體次數") {
		t.Errorf("應附回體次數約數說明，notes=%v", m["notes"])
	}
}

func TestMCPLevelCalcExpPercentAndBaseExp(t *testing.T) {
	// exp_percent 9.427658% 換算 = 126382，結果應與直接給 exp 相同。
	m, res := levelCalcResult(t, map[string]any{
		"level": 1062, "exp_percent": 9.427658, "target_level": 1089,
		"exp_per_run": 160380, "stamina_per_run": 120, "current_stamina": 0,
	})
	if cur := m["current"].(map[string]any); cur["exp"].(int64) != 126382 {
		t.Errorf("exp_percent 換算 exp = %v，want 126382", cur["exp"])
	}
	if res["runs"].(int64) != 229 || res["refills_approx"].(int) != 84 {
		t.Errorf("runs/refills = %v/%v，want 229/84", res["runs"], res["refills_approx"])
	}

	// base_exp 換算：36000 × 公會 25 等（+35%）× Terry 1.2 × 經驗瓶 1.5 = 87480。
	m2, _ := levelCalcResult(t, map[string]any{
		"level": 1062, "exp": 0, "target_level": 1063,
		"base_exp": 36000, "guild_level": 25, "terry": true, "exp_bottle": true,
		"stamina_per_run": 120,
	})
	if m2["exp_per_run"].(int64) != 87480 {
		t.Errorf("exp_per_run = %v，want 87480", m2["exp_per_run"])
	}
	// 未指定 current_stamina 時以目前等級體力上限 250 起算。
	if m2["starting_stamina"].(int) != 250 {
		t.Errorf("starting_stamina = %v，want 250", m2["starting_stamina"])
	}
}

func TestMCPLevelCalcToSpace(t *testing.T) {
	m, res := levelCalcResult(t, map[string]any{
		"level": 1062, "exp": 126382, "target_space": 350,
		"exp_per_run": 160380, "stamina_per_run": 120, "current_stamina": 0,
	})
	if m["mode"] != "to_space" {
		t.Fatalf("mode = %v，want to_space", m["mode"])
	}
	if res["target_level"].(int) != 1723 || res["runs"].(int64) != 7982 || res["refills_approx"].(int) != 2836 {
		t.Errorf("to_space result = %+v", res)
	}
	if target := m["target"].(levelcalc.LevelInfo); target.TeamSpace != 350 {
		t.Errorf("target team_space = %d，want 350", target.TeamSpace)
	}
	notes, _ := m["notes"].([]string)
	if !strings.Contains(strings.Join(notes, "\n"), "首次達成於 1723 等") {
		t.Errorf("notes 應說明首次達成等級：%v", notes)
	}
	if !strings.Contains(strings.Join(notes, "\n"), "目標隊伍空間") || !strings.Contains(strings.Join(notes, "\n"), "與原表不同") {
		t.Errorf("to_space 應說明沿用跨級累計模型、與原表「目標隊伍空間」分頁不同：%v", notes)
	}

	// 已達標：1062 等隊伍空間 262。
	m2, res2 := levelCalcResult(t, map[string]any{
		"level": 1062, "target_space": 262, "exp_per_run": 160380, "stamina_per_run": 120,
	})
	if res2["already_met"] != true || res2["runs"].(int64) != 0 {
		t.Errorf("已達標結果 = %+v", res2)
	}
	if notes := m2["notes"].([]string); !strings.Contains(strings.Join(notes, "\n"), "已達到目標") {
		t.Errorf("已達標應附說明：%v", notes)
	}
}

func TestMCPLevelCalcToRuns(t *testing.T) {
	m, res := levelCalcResult(t, map[string]any{
		"level": 1062, "exp": 126382, "runs": 231,
		"exp_per_run": 160380, "stamina_per_run": 120, "current_stamina": 0,
	})
	if m["mode"] != "to_runs" {
		t.Fatalf("mode = %v，want to_runs", m["mode"])
	}
	if res["result_level"].(int) != 1089 || res["result_progress_pct"].(float64) != 26.67 {
		t.Errorf("result = %v 等 %v%%", res["result_level"], res["result_progress_pct"])
	}
	if res["runs_to_reach_level"].(int64) != 229 || res["refills_to_reach_level"].(int) != 84 || res["runs_to_next_level"].(int64) != 7 {
		t.Errorf("runs_to_reach/refills/next = %v/%v/%v", res["runs_to_reach_level"], res["refills_to_reach_level"], res["runs_to_next_level"])
	}
	if _, has := res["refills_approx"]; has {
		t.Error("to_runs 不應再回傳語義不同的 refills_approx（已改名 refills_to_reach_level）")
	}
	if notes := strings.Join(m["notes"].([]string), "\n"); !strings.Contains(notes, "只計到結算等級") {
		t.Errorf("to_runs 應說明 *_to_reach_level 只計到結算等級：%v", m["notes"])
	}
	if res["result_stamina_cap"].(int) != 252 || res["result_team_space"].(int) != 264 {
		t.Errorf("result cap/space = %v/%v", res["result_stamina_cap"], res["result_team_space"])
	}
	if res["level_capped"] != false {
		t.Errorf("level_capped = %v，want false", res["level_capped"])
	}
}

func TestMCPLevelCalcLookup(t *testing.T) {
	out, err := mcpLevelCalc(map[string]any{"level": 1723, "count": 2})
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	if m["mode"] != "lookup" {
		t.Fatalf("mode = %v，want lookup", m["mode"])
	}
	levels := m["levels"].([]levelcalc.LevelInfo)
	if len(levels) != 2 || levels[0].Level != 1723 || levels[1].Level != 1724 {
		t.Fatalf("levels = %+v", levels)
	}
	if levels[0].TeamSpace != 350 || levels[0].StaminaCap != 294 || levels[0].ExpToNext != 2559268 {
		t.Errorf("1723 等資料 = %+v", levels[0])
	}
	if _, has := m["result"]; has {
		t.Error("lookup 不應有 result")
	}
	// count 超過上限會被夾住但不報錯（1723 + 20 - 1 <= 2000）。
	out, err = mcpLevelCalc(map[string]any{"level": 1723, "count": 50})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(out.(map[string]any)["levels"].([]levelcalc.LevelInfo)); got != 20 {
		t.Errorf("count 應夾在 20，實得 %d", got)
	}
	if _, err := mcpLevelCalc(map[string]any{"level": 2000, "count": 2}); err == nil {
		t.Error("超過 2000 等應報錯")
	} else if !strings.Contains(err.Error(), "最多只能連續列出 1 級") {
		t.Errorf("錯誤訊息應說明可用級數：%v", err)
	}
	// 1995 等起最多 6 級：要求 6 級成功、要求 10 級報錯且訊息保留原始 count。
	if out, err := mcpLevelCalc(map[string]any{"level": 1995, "count": 6}); err != nil {
		t.Errorf("1995 等起 6 級應成功：%v", err)
	} else if got := len(out.(map[string]any)["levels"].([]levelcalc.LevelInfo)); got != 6 {
		t.Errorf("應列出 6 級，實得 %d", got)
	}
	if _, err := mcpLevelCalc(map[string]any{"level": 1995, "count": 10}); err == nil {
		t.Error("1995 等起 10 級應報錯")
	} else if !strings.Contains(err.Error(), "要求 count=10") {
		t.Errorf("錯誤訊息應保留原始 count：%v", err)
	}
}

func TestMCPLevelCalcExplicitModeAndErrors(t *testing.T) {
	// 明確指定 mode 時以 mode 為準（即使同時給了其他模式的參數）。
	out, err := mcpLevelCalc(map[string]any{"mode": "lookup", "level": 1089, "target_level": 1200, "runs": 5})
	if err != nil {
		t.Fatal(err)
	}
	if out.(map[string]any)["mode"] != "lookup" {
		t.Errorf("明確 mode=lookup 應優先")
	}

	bad := []map[string]any{
		{},              // 缺 level
		{"level": 0},    // 缺 level
		{"level": 2001}, // 超過上限
		{"level": 1062, "mode": "weird", "target_level": 1089},                                           // 未知 mode
		{"level": 1062, "mode": "to_level", "exp_per_run": 100, "stamina_per_run": 10},                   // 缺 target_level
		{"level": 1062, "target_level": 1000, "exp_per_run": 100, "stamina_per_run": 10},                 // 目標低於目前
		{"level": 1062, "target_level": 1089, "exp_per_run": 100},                                        // 缺 stamina_per_run
		{"level": 1062, "target_level": 1089, "stamina_per_run": 10},                                     // 缺 exp_per_run/base_exp
		{"level": 1062, "exp": 1340545, "target_level": 1089, "exp_per_run": 100, "stamina_per_run": 10}, // exp 過大
		{"level": 1062, "exp_percent": 100, "target_level": 1089, "exp_per_run": 100, "stamina_per_run": 10},
		{"level": 1062, "target_space": 397, "exp_per_run": 100, "stamina_per_run": 10},          // 空間超過上限
		{"level": 1062, "runs": 0, "mode": "to_runs", "exp_per_run": 100, "stamina_per_run": 10}, // 缺 runs
		{"level": 1062, "base_exp": 1000, "guild_level": 31, "target_level": 1089, "stamina_per_run": 10},
		{"level": 1062, "target_level": 1089, "exp_per_run": 0, "stamina_per_run": 10},
		{"level": 1062, "target_level": 1089, "exp_per_run": -5, "stamina_per_run": 10},
		// 嚴格解析：非整數、無法解析的字串與非數值型別一律報錯（不得靜默當 0）。
		{"level": 1062.5, "target_level": 1089, "exp_per_run": 100, "stamina_per_run": 10},
		{"level": "abc"},
		{"level": 1062, "exp": "126,382", "target_level": 1089, "exp_per_run": 160380, "stamina_per_run": 120},
		{"level": 1062, "exp_percent": "9.43%", "target_level": 1089, "exp_per_run": 160380, "stamina_per_run": 120},
		{"level": 1062, "exp_percent": -0.1, "target_level": 1089, "exp_per_run": 160380, "stamina_per_run": 120},
		{"level": 1062, "target_level": 1089, "exp_per_run": 160380, "stamina_per_run": 120, "current_stamina": "full"},
		{"level": 1062, "target_level": 1089, "exp_per_run": 160380, "stamina_per_run": 120, "current_stamina": -3},
		{"level": 1062, "target_level": "x", "exp_per_run": 160380, "stamina_per_run": 120},
		{"level": 1062, "runs": 231.9, "exp_per_run": 160380, "stamina_per_run": 120},
		{"level": 1062, "exp": true, "target_level": 1089, "exp_per_run": 160380, "stamina_per_run": 120},
		{"level": 1062, "target_level": 1089, "exp_per_run": 2e15, "stamina_per_run": 120}, // 超過 maxExpPerRun
		{"level": 1062, "target_level": 1089, "base_exp": 1000000000000000, "terry": true, "exp_bottle": true, "stamina_per_run": 120},
	}
	for _, args := range bad {
		if out, err := mcpLevelCalc(args); err == nil {
			t.Errorf("args %v 應回錯誤，卻得到 %v", args, out)
		}
	}
}

func TestMCPLevelCalcEstimateNotes(t *testing.T) {
	// 目標超過 1800 等：附推估說明。
	m, _ := levelCalcResult(t, map[string]any{
		"level": 1799, "target_level": 1801, "exp_per_run": 160380, "stamina_per_run": 120,
	})
	if notes := strings.Join(m["notes"].([]string), "\n"); !strings.Contains(notes, "推估") {
		t.Errorf("超過 1800 等應附推估說明：%v", notes)
	}
	// 低等 + 超高每場經驗造成溢出：應提示實際會高於目標等級。
	m2, res2 := levelCalcResult(t, map[string]any{
		"level": 1, "target_level": 3, "exp_per_run": 100, "stamina_per_run": 10,
	})
	if res2["reached_level"].(int) != 6 {
		t.Errorf("reached_level = %v，want 6", res2["reached_level"])
	}
	if notes := strings.Join(m2["notes"].([]string), "\n"); !strings.Contains(notes, "高於目標等級") {
		t.Errorf("溢出時應提示：%v", notes)
	}
}

func TestMCPLevelCalcToRunsCapped(t *testing.T) {
	m, res := levelCalcResult(t, map[string]any{
		"level": 1999, "runs": 1000000, "exp_per_run": 160380, "stamina_per_run": 120,
	})
	if res["result_level"].(int) != 2000 || res["level_capped"] != true || res["result_progress_pct"].(float64) != 100 {
		t.Errorf("超量結果 = %+v", res)
	}
	if notes := strings.Join(m["notes"].([]string), "\n"); !strings.Contains(notes, "資料上限") {
		t.Errorf("應提示資料上限：%v", m["notes"])
	}
	// 極大場次×每場經驗（超過 int64 乘積）也不得溢位回繞：同樣夾在 2000 等 100%。
	m2, res2 := levelCalcResult(t, map[string]any{
		"level": 1062, "runs": 1e9, "exp_per_run": 1e10, "stamina_per_run": 120,
	})
	if res2["result_level"].(int) != 2000 || res2["level_capped"] != true || res2["result_progress_pct"].(float64) != 100 || res2["runs_to_next_level"].(int64) != 0 {
		t.Errorf("溢位場次結果 = %+v", res2)
	}
	if res2["exp_into_level"].(int64) != 3114718 {
		t.Errorf("exp_into_level = %v，want 3114718（2000 等上限）", res2["exp_into_level"])
	}
	if notes := strings.Join(m2["notes"].([]string), "\n"); !strings.Contains(notes, "資料上限") {
		t.Errorf("應提示資料上限：%v", m2["notes"])
	}
	// 結算落在 2000 等但尚未觸頂：runs_to_next_level 以 2000 等升等經驗計算，不應回 0。
	m3, res3 := levelCalcResult(t, map[string]any{
		"level": 1999, "exp": 3000000, "runs": 1, "exp_per_run": 160380, "stamina_per_run": 120,
	})
	if res3["result_level"].(int) != 2000 || res3["level_capped"] != false || res3["runs_to_next_level"].(int64) != 20 {
		t.Errorf("2000 等未觸頂結果 = %+v", res3)
	}
	if notes := strings.Join(m3["notes"].([]string), "\n"); !strings.Contains(notes, "資料上限") {
		t.Errorf("應提示資料上限：%v", m3["notes"])
	}
}

func TestMCPLevelCalcStrictArgsAndNulls(t *testing.T) {
	// 字串數字（含小數點的整數與前後空白）可正常解析，且 null 不應蓋掉 exp_percent。
	m, res := levelCalcResult(t, map[string]any{
		"level": " 1062 ", "exp": " 126382 ", "target_level": "1089.0",
		"exp_per_run": "160380", "stamina_per_run": "120", "current_stamina": "0",
	})
	if res["runs"].(int64) != 229 || res["refills_approx"].(int) != 84 {
		t.Errorf("字串參數結果 = %v/%v，want 229/84", res["runs"], res["refills_approx"])
	}
	if cur := m["current"].(map[string]any); cur["exp"].(int64) != 126382 {
		t.Errorf("exp = %v，want 126382", cur["exp"])
	}
	for _, expVal := range []any{nil, "", "  "} {
		m2, res2 := levelCalcResult(t, map[string]any{
			"level": 1062, "exp": expVal, "exp_percent": 9.427658, "target_level": 1089,
			"exp_per_run": 160380, "stamina_per_run": 120, "current_stamina": 0,
		})
		if cur := m2["current"].(map[string]any); cur["exp"].(int64) != 126382 {
			t.Errorf("exp=%#v 時應改用 exp_percent（exp 126382），實得 %v", expVal, cur["exp"])
		}
		if res2["runs"].(int64) != 229 {
			t.Errorf("exp=%#v 時 runs = %v，want 229", expVal, res2["runs"])
		}
	}
	// exp_percent 字串也可解析。
	m3, _ := levelCalcResult(t, map[string]any{
		"level": 1062, "exp_percent": "9.427658", "target_level": 1089,
		"exp_per_run": 160380, "stamina_per_run": 120, "current_stamina": 0,
	})
	if cur := m3["current"].(map[string]any); cur["exp"].(int64) != 126382 {
		t.Errorf("exp_percent 字串換算 exp = %v，want 126382", cur["exp"])
	}
	// exp 明確給 0 時仍以 exp 為準（不 fallback 到 exp_percent）。
	m4, _ := levelCalcResult(t, map[string]any{
		"level": 1062, "exp": 0, "exp_percent": 50, "runs": 1,
		"exp_per_run": 160380, "stamina_per_run": 120,
	})
	if cur := m4["current"].(map[string]any); cur["exp"].(int64) != 0 {
		t.Errorf("exp=0 應優先於 exp_percent，實得 exp=%v", cur["exp"])
	}
}

func TestMCPLevelCalcExpPercentNearHundredAndCapped(t *testing.T) {
	// 合法百分比（2 等 97% = 14.55）四捨五入不得變成升等經驗 15 而被拒。
	m, res := levelCalcResult(t, map[string]any{
		"level": 2, "exp_percent": 97, "target_level": 3, "exp_per_run": 100, "stamina_per_run": 10,
	})
	if cur := m["current"].(map[string]any); cur["exp"].(int64) != 14 {
		t.Errorf("2 等 97%% 換算 exp = %v，want 14（夾在 ExpToNext-1）", cur["exp"])
	}
	if res["runs"].(int64) != 1 {
		t.Errorf("runs = %v，want 1", res["runs"])
	}
	// 每場經驗極大時 to_level 溢出到 2000 等：進度夾在 100% 並標記 level_capped。
	m2, res2 := levelCalcResult(t, map[string]any{
		"level": 1, "target_level": 3, "exp_per_run": 1_000_000_000_000, "stamina_per_run": 10,
	})
	if res2["reached_level"].(int) != 2000 || res2["reached_progress_pct"].(float64) != 100 || res2["level_capped"] != true {
		t.Errorf("溢出結果 = %+v", res2)
	}
	notes := strings.Join(m2["notes"].([]string), "\n")
	if !strings.Contains(notes, "資料上限") || !strings.Contains(notes, "高於目標等級") {
		t.Errorf("notes 應同時提示溢出與資料上限：%v", m2["notes"])
	}
}

func TestCmdLevelCalcExpVsPercentConflict(t *testing.T) {
	// CLI 與 MCP 契約一致：--exp 與 --exp-percent 同時給時報錯（不再以百分比優先）。
	err := cmdLevelCalc([]string{
		"--level", "1062", "--exp", "1000", "--exp-percent", "50",
		"--target-level", "1063", "--exp-per-run", "160380", "--stamina-per-run", "120",
	})
	if err == nil || !strings.Contains(err.Error(), "只能擇一") {
		t.Errorf("同時給 --exp 與 --exp-percent 應報錯，實得 %v", err)
	}
	// --exp 0 視為明確指定 exp=0（仍與 exp-percent 衝突）。
	err = cmdLevelCalc([]string{
		"--level", "1062", "--exp", "0", "--exp-percent", "50",
		"--target-level", "1063", "--exp-per-run", "160380", "--stamina-per-run", "120",
	})
	if err == nil || !strings.Contains(err.Error(), "只能擇一") {
		t.Errorf("--exp 0 與 --exp-percent 同時給應報錯，實得 %v", err)
	}
}
