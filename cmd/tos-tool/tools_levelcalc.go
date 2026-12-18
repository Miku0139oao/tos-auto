// 召喚師等級／經驗值計算機 MCP 工具（資料來源：巴哈姆特 TW2417 試算表 v2.7）。
// 註冊於 tools.go 的 mcpTools（append levelCalcMCPTools(api)），本檔可獨立測試。
package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/levelcalc"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

const levelCalcDescription = "召喚師等級／經驗值計算機（巴哈姆特 TW2417「召喚師等級/公會任務計算機」試算表 v2.7 資料：1–2000 等的升等所需經驗、累計經驗、體力上限與隊伍空間）。" +
	"依 mode 計算：" +
	"to_level＝從目前等級與經驗升到目標等級所需場次、所需體力與需回體次數（約；已扣升等回體獎勵，即約需自備的大水／石頭數）；" +
	"to_space＝升到隊伍空間首次達到目標值的最小等級（單場資訊同 to_level）；" +
	"to_runs＝打 N 場後會到幾等、進度百分比、還差幾場升級，以及到達該等級所需場次／體力／回體次數（runs_to_reach_level、refills_to_reach_level、stamina_cost_to_reach_level 只計到結算等級，不含之後剩餘場次）；" +
	"lookup＝查詢等級（可連續 count 級）的升等經驗、累計經驗、體力上限、隊伍空間；省略 mode 時依給的參數自動判斷。" +
	"每場經驗可直接給 exp_per_run，或給 base_exp＋guild_level（公會等級 1–30 的經驗加成）＋terry（頭尾 Terry 加成 +20%）＋exp_bottle（經驗值瓶 ×1.5）換算；" +
	"目前經驗可用 exp（遊戲內點擊經驗%數看到的數值）或 exp_percent（0 ≤ pct < 100，可含小數）。" +
	"to_level／to_space／to_runs 必須提供 exp_per_run（或 base_exp）與 stamina_per_run；未指定 current_stamina 時以目前等級的體力上限起算。" +
	"回體次數為近似值（以各級體力上限為一單位，與原表「目標等級」「目標場次」分頁同法）；1801 等以上的體力上限與隊伍空間為原表推估值（原表註：回體次數約 0.3% 偏差）；" +
	"to_space 沿用與 to_level 相同的跨級累計體力模型，原表「目標隊伍空間」分頁不累計跨級溢餘體力，回體次數會與原表不同。"

// levelCalcMCPTools 回傳召喚師等級計算機的 MCP 工具。
func levelCalcMCPTools(api *toolapi.API) []mcp.Tool {
	return []mcp.Tool{
		{
			Name:        "tos_level_calc",
			ReadOnly:    true,
			Description: levelCalcDescription,
			InputSchema: obj(map[string]any{
				"mode":            strProp("lookup | to_level | to_space | to_runs（省略時依給的參數自動判斷）"),
				"level":           intProp("目前召喚師等級（1–2000，必填）"),
				"exp":             intProp("目前等級已累積的經驗值（0 ≤ exp < 升等所需經驗；遊戲內點擊經驗%數可見）"),
				"exp_percent":     numProp("目前等級進度百分比（0 ≤ exp_percent < 100，可含小數；與 exp 擇一，exp 優先）"),
				"target_level":    intProp("to_level：目標等級（≥ 目前等級）"),
				"target_space":    intProp("to_space：目標隊伍空間（例如 350）"),
				"runs":            intProp("to_runs：要打的場次數"),
				"exp_per_run":     intProp("每場可獲得經驗值（與 base_exp 擇一）"),
				"base_exp":        intProp("關卡基礎經驗值；搭配 guild_level／terry／exp_bottle 換算 exp_per_run"),
				"guild_level":     intProp("公會等級 1–30（經驗加成 5%–40%；省略＝無公會加成）"),
				"terry":           boolProp("頭尾 Terry 加成（經驗 ×1.2）"),
				"exp_bottle":      boolProp("使用經驗值瓶（經驗 ×1.5）"),
				"stamina_per_run": intProp("每場消耗體力（to_level／to_space／to_runs 必填）"),
				"current_stamina": intProp("目前體力（省略時以目前等級的體力上限起算）"),
				"count":           intProp("lookup：列出從 level 起連續 count 個等級（預設 1，上限 20）"),
			}, "level"),
			Handler: func(args map[string]any) (any, error) {
				return mcpLevelCalc(args)
			},
		},
	}
}

func numProp(desc string) map[string]any {
	return map[string]any{"type": "number", "description": desc}
}

// strictNumArg 解析數值參數，回傳（值、是否有提供、錯誤）。
// 缺鍵、null 與空白字串視為未提供；其餘無法解析為有限數字的值一律回錯，
// 不靜默當成 0（MCP 層沒有 JSON Schema 驗證，字串數值是預期的輸入形式之一）。
func strictNumArg(args map[string]any, key string) (float64, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false, nil
	}
	switch t := v.(type) {
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return 0, false, fmt.Errorf("%s 需為有限數字（收到 %v）", key, t)
		}
		return t, true, nil
	case int:
		return float64(t), true, nil
	case int64:
		return float64(t), true, nil
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0, false, nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false, fmt.Errorf("%s 需為數字（收到 %q）", key, t)
		}
		return f, true, nil
	default:
		return 0, false, fmt.Errorf("%s 需為數字（收到 %v）", key, v)
	}
}

// strictIntArg 解析整數參數：浮點數必須是整數值（1062.5 會報錯而非截斷），
// 字串允許 "1062"、"1062.0" 與前後空白。
func strictIntArg(args map[string]any, key string) (int64, bool, error) {
	f, ok, err := strictNumArg(args, key)
	if err != nil || !ok {
		return 0, ok, err
	}
	if f != math.Trunc(f) {
		return 0, false, fmt.Errorf("%s 需為整數（收到 %v）", key, f)
	}
	if f < -9223372036854775808.0 || f >= 9223372036854775808.0 {
		return 0, false, fmt.Errorf("%s 超出整數範圍（收到 %v）", key, f)
	}
	return int64(f), true, nil
}

// toIntArg 把 int64 參數轉為平台 int（超出 int32 範圍的值直接報錯）。
func toIntArg(key string, v int64) (int, error) {
	if v < -(1<<31) || v > 1<<31-1 {
		return 0, fmt.Errorf("%s 超出範圍（收到 %d）", key, v)
	}
	return int(v), nil
}

// levelCalcExpPerRun 解析每場經驗：exp_per_run 優先，其次由 base_exp 與加成換算。
func levelCalcExpPerRun(args map[string]any, expPerRun int64, hasExpPerRun bool, baseExp int64, hasBaseExp bool, guildLevel int64, hasGuildLevel bool) (int64, int, error) {
	if hasExpPerRun && expPerRun > 0 {
		return expPerRun, 0, nil
	}
	if hasBaseExp && baseExp > 0 {
		gl := 0
		if hasGuildLevel {
			var err error
			if gl, err = toIntArg("guild_level", guildLevel); err != nil {
				return 0, 0, err
			}
		}
		epr, err := levelcalc.ExpPerRun(baseExp, gl, argBool(args, "terry"), argBool(args, "exp_bottle"))
		return epr, gl, err
	}
	if hasExpPerRun {
		return 0, 0, fmt.Errorf("exp_per_run 需大於 0（收到 %d）", expPerRun)
	}
	if hasBaseExp {
		return 0, 0, fmt.Errorf("base_exp 需大於 0（收到 %d）", baseExp)
	}
	return 0, 0, fmt.Errorf("需要 exp_per_run（每場獲得經驗），或提供 base_exp（可搭配 guild_level、terry、exp_bottle）換算")
}

func mcpLevelCalc(args map[string]any) (any, error) {
	level64, hasLevel, err := strictIntArg(args, "level")
	if err != nil {
		return nil, err
	}
	if !hasLevel {
		return nil, fmt.Errorf("缺少 level 參數（目前召喚師等級 1–%d）", levelcalc.MaxLevel)
	}
	if level64 < 1 || level64 > levelcalc.MaxLevel {
		return nil, fmt.Errorf("level 需在 1–%d 之間（收到 %d）", levelcalc.MaxLevel, level64)
	}
	level := int(level64)
	curInfo, _ := levelcalc.Info(level)

	// 其餘數值參數一律嚴格解析：字串數字可接受，無法解析或非整數（整數欄位）一律報錯。
	expArg, hasExp, err := strictIntArg(args, "exp")
	if err != nil {
		return nil, err
	}
	pctArg, hasPct, err := strictNumArg(args, "exp_percent")
	if err != nil {
		return nil, err
	}
	targetLevelArg, hasTargetLevel, err := strictIntArg(args, "target_level")
	if err != nil {
		return nil, err
	}
	targetSpaceArg, hasTargetSpace, err := strictIntArg(args, "target_space")
	if err != nil {
		return nil, err
	}
	runsArg, hasRuns, err := strictIntArg(args, "runs")
	if err != nil {
		return nil, err
	}
	expPerRunArg, hasExpPerRun, err := strictIntArg(args, "exp_per_run")
	if err != nil {
		return nil, err
	}
	baseExpArg, hasBaseExp, err := strictIntArg(args, "base_exp")
	if err != nil {
		return nil, err
	}
	guildLevelArg, hasGuildLevel, err := strictIntArg(args, "guild_level")
	if err != nil {
		return nil, err
	}
	staminaArg, hasStaminaPerRun, err := strictIntArg(args, "stamina_per_run")
	if err != nil {
		return nil, err
	}
	curStamArg, hasCurStam, err := strictIntArg(args, "current_stamina")
	if err != nil {
		return nil, err
	}
	countArg, hasCount, err := strictIntArg(args, "count")
	if err != nil {
		return nil, err
	}

	// 目前經驗：exp 優先，其次 exp_percent（null／空白視為未提供）。
	var exp int64
	if hasExp {
		exp = expArg
	} else if hasPct {
		e, err := levelcalc.ExpFromPercent(level, pctArg)
		if err != nil {
			return nil, err
		}
		exp = e
	}
	if exp < 0 || exp >= curInfo.ExpToNext {
		return nil, fmt.Errorf("exp（%d）需在 0 到 %d 之間（%d 等的升等所需經驗為 %d）；若已升等請更新 level", exp, curInfo.ExpToNext-1, level, curInfo.ExpToNext)
	}

	mode := strings.ToLower(strings.TrimSpace(argStr(args, "mode")))
	if mode == "" {
		switch {
		case hasTargetLevel && targetLevelArg > 0:
			mode = "to_level"
		case hasTargetSpace && targetSpaceArg > 0:
			mode = "to_space"
		case hasRuns && runsArg > 0:
			mode = "to_runs"
		default:
			mode = "lookup"
		}
	}

	out := map[string]any{
		"mode": mode,
		"current": map[string]any{
			"level":          curInfo.Level,
			"exp":            exp,
			"exp_percent":    levelcalc.ExpPercent(level, exp),
			"exp_to_next":    curInfo.ExpToNext,
			"cumulative_exp": curInfo.CumulativeExp,
			"stamina_cap":    curInfo.StaminaCap,
			"team_space":     curInfo.TeamSpace,
		},
		"data_version": levelcalc.DataVersion,
		"source":       levelcalc.DataSource,
	}
	var notes []string
	finish := func() (any, error) {
		if len(notes) > 0 {
			out["notes"] = notes
		}
		return out, nil
	}

	if mode == "lookup" {
		rawCount := int64(1)
		if hasCount {
			rawCount = countArg
		}
		count := rawCount
		if count < 1 {
			count = 1
		}
		if count > 20 {
			count = 20
		}
		if maxFromLevel := int64(levelcalc.MaxLevel - level + 1); count > maxFromLevel {
			return nil, fmt.Errorf("lookup 從 %d 等起最多只能連續列出 %d 級（資料上限 %d 等；要求 count=%d）", level, maxFromLevel, levelcalc.MaxLevel, rawCount)
		}
		levels := make([]levelcalc.LevelInfo, 0, count)
		for lv := level; int64(lv) < int64(level)+count; lv++ {
			li, _ := levelcalc.Info(lv)
			levels = append(levels, li)
		}
		out["levels"] = levels
		return finish()
	}

	switch mode {
	case "to_level", "to_space", "to_runs":
	default:
		return nil, fmt.Errorf("mode 只能是 lookup、to_level、to_space 或 to_runs（收到 %q）", mode)
	}

	epr, guildLevel, err := levelCalcExpPerRun(args, expPerRunArg, hasExpPerRun, baseExpArg, hasBaseExp, guildLevelArg, hasGuildLevel)
	if err != nil {
		return nil, err
	}
	if !hasStaminaPerRun || staminaArg <= 0 {
		return nil, fmt.Errorf("需要 stamina_per_run（每場消耗體力，大於 0）")
	}
	spr, err := toIntArg("stamina_per_run", staminaArg)
	if err != nil {
		return nil, err
	}
	in := levelcalc.SimInput{Level: level, Exp: exp, ExpPerRun: epr, StaminaPerRun: spr}
	if hasCurStam {
		cs, err := toIntArg("current_stamina", curStamArg)
		if err != nil {
			return nil, err
		}
		in.CurrentStamina = cs
		in.CurrentStaminaSet = true
	}
	startStamina := curInfo.StaminaCap
	if in.CurrentStaminaSet {
		startStamina = in.CurrentStamina
	}
	out["exp_per_run"] = epr
	out["stamina_per_run"] = spr
	out["starting_stamina"] = startStamina
	if hasBaseExp && baseExpArg > 0 && !(hasExpPerRun && expPerRunArg > 0) {
		parts := []string{fmt.Sprintf("基礎 %d × 公會加成 %d%%", baseExpArg, guildLevelBonus(guildLevel))}
		if argBool(args, "terry") {
			parts = append(parts, "× Terry 1.2")
		}
		if argBool(args, "exp_bottle") {
			parts = append(parts, "× 經驗瓶 1.5")
		}
		notes = append(notes, "每場經驗換算："+strings.Join(parts, " "))
	}

	estimateNote := "1801 等以上的體力上限與隊伍空間為原試算表推估值，回體次數約有 0.3% 偏差。"
	cappedNote := fmt.Sprintf("場次經驗超過資料上限（%d 等），等級與進度以 %d 等 100%% 計", levelcalc.MaxLevel, levelcalc.MaxLevel)
	refillsNote := "回體次數（refills_approx）為約數：已扣升等回體獎勵，並以各級體力上限為一單位回體（與原試算表 v2.7「目標等級」「目標場次」分頁同法），實際依存量與溢出略有誤差。"
	targetIsEstimated := func(lv int) bool { return lv > levelcalc.EstimatedAfterLevel }

	switch mode {
	case "to_level":
		if !hasTargetLevel || targetLevelArg <= 0 {
			return nil, fmt.Errorf("to_level 需要 target_level（目標等級）")
		}
		target, err := toIntArg("target_level", targetLevelArg)
		if err != nil {
			return nil, err
		}
		res, err := levelcalc.SimulateToLevel(in, target)
		if err != nil {
			return nil, err
		}
		targetInfo, _ := levelcalc.Info(target)
		out["target"] = targetInfo
		out["result"] = map[string]any{
			"target_level":         res.TargetLevel,
			"runs":                 res.Runs,
			"refills_approx":       res.RefillsApprox,
			"stamina_cost":         res.StaminaCost,
			"exp_needed":           res.ExpNeeded,
			"total_exp":            res.TotalExp,
			"extra_exp":            res.ExtraExp,
			"reached_level":        res.ReachedLevel,
			"reached_progress_pct": res.ReachedProgressPct,
			"level_capped":         res.LevelCapped,
		}
		if res.Runs == 0 {
			notes = append(notes, fmt.Sprintf("已在目標等級（%d 等），不需場次", level))
		}
		if res.LevelCapped {
			notes = append(notes, cappedNote)
		}
		if res.ReachedLevel > res.TargetLevel {
			notes = append(notes, fmt.Sprintf("每場經驗較高，最後一場經驗溢出：實際會升到 %d 等（進度 %v%%），高於目標等級 %d 等", res.ReachedLevel, res.ReachedProgressPct, res.TargetLevel))
		}
		if res.RefillsApprox > 0 {
			notes = append(notes, refillsNote)
		}
		if targetIsEstimated(target) {
			notes = append(notes, estimateNote)
		}
	case "to_space":
		if !hasTargetSpace || targetSpaceArg <= 0 {
			return nil, fmt.Errorf("to_space 需要 target_space（目標隊伍空間）")
		}
		space, err := toIntArg("target_space", targetSpaceArg)
		if err != nil {
			return nil, err
		}
		res, err := levelcalc.SimulateToSpace(in, space)
		if err != nil {
			return nil, err
		}
		targetInfo, _ := levelcalc.Info(res.TargetLevel)
		out["target"] = targetInfo
		result := map[string]any{
			"target_space":         space,
			"target_level":         res.TargetLevel,
			"runs":                 res.Runs,
			"refills_approx":       res.RefillsApprox,
			"stamina_cost":         res.StaminaCost,
			"exp_needed":           res.ExpNeeded,
			"total_exp":            res.TotalExp,
			"extra_exp":            res.ExtraExp,
			"reached_level":        res.ReachedLevel,
			"reached_progress_pct": res.ReachedProgressPct,
			"level_capped":         res.LevelCapped,
		}
		if res.AlreadyMet {
			result["already_met"] = true
			notes = append(notes, fmt.Sprintf("目前等級 %d 的隊伍空間 %d 已達到目標 %d，不需升等", level, curInfo.TeamSpace, space))
		} else {
			notes = append(notes, fmt.Sprintf("隊伍空間 %d 首次達成於 %d 等（該等隊伍空間為 %d）", space, res.TargetLevel, targetInfo.TeamSpace))
			notes = append(notes, "to_space 沿用與 to_level／to_runs 相同的跨級累計體力模型（同原表「目標等級」「目標場次」分頁）；原表「目標隊伍空間」分頁每級改用固定目前體力重算、不累計跨級溢餘，回體次數會與原表不同。")
		}
		if res.LevelCapped {
			notes = append(notes, cappedNote)
		}
		if res.RefillsApprox > 0 {
			notes = append(notes, refillsNote)
		}
		out["result"] = result
		if targetIsEstimated(res.TargetLevel) {
			notes = append(notes, estimateNote)
		}
	case "to_runs":
		if !hasRuns || runsArg <= 0 {
			return nil, fmt.Errorf("to_runs 需要 runs（目標場次，大於 0）")
		}
		res, err := levelcalc.SimulateRuns(in, runsArg)
		if err != nil {
			return nil, err
		}
		li, _ := levelcalc.Info(res.ResultLevel)
		out["result"] = map[string]any{
			"target_runs":                 res.TargetRuns,
			"result_level":                res.ResultLevel,
			"result_progress_pct":         res.ResultProgressPct,
			"exp_into_level":              res.ExpIntoLevel,
			"exp_to_next":                 res.ExpToNext,
			"runs_to_reach_level":         res.RunsToReachLevel,
			"refills_to_reach_level":      res.RefillsToReach,
			"stamina_cost_to_reach_level": res.StaminaCostToReach,
			"runs_to_next_level":          res.RunsToNextLevel,
			"result_stamina_cap":          li.StaminaCap,
			"result_team_space":           li.TeamSpace,
			"level_capped":                res.LevelCapped,
		}
		notes = append(notes, "to_runs 的 runs_to_reach_level／refills_to_reach_level／stamina_cost_to_reach_level 只計到結算等級（不含之後剩餘場次）；整段 target_runs 的總消耗體力＝target_runs × stamina_per_run。")
		if res.LevelCapped {
			notes = append(notes, cappedNote)
		} else if res.ResultLevel == levelcalc.MaxLevel {
			notes = append(notes, fmt.Sprintf("結算落在 %d 等（資料上限）；runs_to_next_level 為以 %d 等升等經驗計算、打滿進度超過資料上限所需的場次。", levelcalc.MaxLevel, levelcalc.MaxLevel))
		}
		if res.RefillsToReach > 0 {
			notes = append(notes, "回體次數（refills_to_reach_level）為約數：已扣升等回體獎勵，並以各級體力上限為一單位回體（與原試算表 v2.7「目標等級」「目標場次」分頁同法），實際依存量與溢出略有誤差。")
		}
		if targetIsEstimated(res.ResultLevel) {
			notes = append(notes, estimateNote)
		}
	}
	return finish()
}

// guildLevelBonus 回傳已驗證過的公會等級加成百分比（供換算說明用）。
func guildLevelBonus(guildLevel int) int {
	bonus, _ := levelcalc.GuildXPBonus(guildLevel)
	return bonus
}
