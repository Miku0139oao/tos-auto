// 召喚師等級計算機 CLI：薄包裝與 MCP tos_level_calc 相同的 mcpLevelCalc。
package main

import (
	"flag"
	"fmt"

	"github.com/Miku0139oao/tos-auto/internal/levelcalc"
)

func cmdLevelCalc(args []string) error {
	fs, _, jsonOut := newFlagSet("level-calc")
	mode := fs.String("mode", "", "lookup | to_level | to_space | to_runs（省略時依參數自動判斷）")
	level := fs.Int("level", 0, "目前召喚師等級（1–2000，必填）")
	exp := fs.Int64("exp", 0, "目前等級已累積經驗值")
	expPercent := fs.Float64("exp-percent", -1, "目前等級進度百分比（0–100）")
	targetLevel := fs.Int("target-level", 0, "to_level：目標等級")
	targetSpace := fs.Int("target-space", 0, "to_space：目標隊伍空間")
	runs := fs.Int64("runs", 0, "to_runs：目標場次")
	expPerRun := fs.Int64("exp-per-run", 0, "每場獲得經驗值")
	baseExp := fs.Int64("base-exp", 0, "關卡基礎經驗值（與 exp-per-run 擇一）")
	guildLevel := fs.Int("guild-level", 0, "公會等級 1–30（經驗加成）")
	terry := fs.Bool("terry", false, "頭尾 Terry 加成 +20%")
	expBottle := fs.Bool("exp-bottle", false, "經驗值瓶 ×1.5")
	staminaPerRun := fs.Int("stamina-per-run", 0, "每場消耗體力")
	currentStamina := fs.Int("current-stamina", -1, "目前體力（省略＝目前等級體力上限）")
	count := fs.Int("count", 1, "lookup：列出連續等級數（1–20）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *level == 0 {
		return fmt.Errorf("用法：tos-tool level-calc --level 1062 [--exp 126382 | --exp-percent 9.43] --target-level 1089 --exp-per-run 160380 --stamina-per-run 120 [--json]")
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["exp"] && set["exp-percent"] {
		return fmt.Errorf("--exp 與 --exp-percent 只能擇一")
	}
	call := map[string]any{"level": *level}
	if *mode != "" {
		call["mode"] = *mode
	}
	if set["exp"] {
		call["exp"] = *exp
	}
	if set["exp-percent"] {
		call["exp_percent"] = *expPercent
	}
	if *targetLevel > 0 {
		call["target_level"] = *targetLevel
	}
	if *targetSpace > 0 {
		call["target_space"] = *targetSpace
	}
	if *runs > 0 {
		call["runs"] = *runs
	}
	if *expPerRun > 0 {
		call["exp_per_run"] = *expPerRun
	}
	if *baseExp > 0 {
		call["base_exp"] = *baseExp
	}
	if *guildLevel > 0 {
		call["guild_level"] = *guildLevel
	}
	if *terry {
		call["terry"] = true
	}
	if *expBottle {
		call["exp_bottle"] = true
	}
	if *staminaPerRun > 0 {
		call["stamina_per_run"] = *staminaPerRun
	}
	if set["current-stamina"] {
		call["current_stamina"] = *currentStamina
	}
	if *count != 1 {
		call["count"] = *count
	}

	out, err := mcpLevelCalc(call)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(out)
	}
	m := out.(map[string]any)
	cur := m["current"].(map[string]any)
	fmt.Printf("目前 %v 等 · 經驗 %v（%v%%）· 體力上限 %v · 隊伍空間 %v\n",
		cur["level"], cur["exp"], cur["exp_percent"], cur["stamina_cap"], cur["team_space"])
	switch m["mode"] {
	case "lookup":
		for _, li := range m["levels"].([]levelcalc.LevelInfo) {
			fmt.Printf("%d 等：升等經驗 %d · 累計經驗 %d · 體力上限 %d · 隊伍空間 %d\n",
				li.Level, li.ExpToNext, li.CumulativeExp, li.StaminaCap, li.TeamSpace)
		}
	default:
		if t, ok := m["target"].(levelcalc.LevelInfo); ok {
			fmt.Printf("目標 %d 等：體力上限 %d · 隊伍空間 %d\n", t.Level, t.StaminaCap, t.TeamSpace)
		}
		res := m["result"].(map[string]any)
		if v, ok := res["runs"]; ok {
			fmt.Printf("所需場次 %v 場 · 體力 %v · 需回體次數（約）%v 次\n", v, res["stamina_cost"], res["refills_approx"])
		}
		if v, ok := res["result_level"]; ok {
			fmt.Printf("結果 %v 等（進度 %v%%）· 到達該等級需 %v 場／回體約 %v 次 · 升級還需 %v 場\n",
				v, res["result_progress_pct"], res["runs_to_reach_level"], res["refills_to_reach_level"], res["runs_to_next_level"])
		}
	}
	if notes, ok := m["notes"].([]string); ok {
		for _, n := range notes {
			fmt.Printf("註：%s\n", n)
		}
	}
	return nil
}
