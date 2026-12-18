// Package levelcalc 實作召喚師等級／經驗值計算機。
//
// 資料與演算法對齊巴哈姆特 TW2417「召喚師等級/公會任務計算機」Google 試算表 v2.7
// （1–2000 等的升等所需經驗、累計經驗、體力上限、隊伍空間；公會等級 1–30 經驗加成）。
// 逐級模擬升等所需場次與回體次數，升等回體以「上一級體力上限＋溢出體力」近似，
// 因此回體次數是約數（與原試算表「目標等級」「目標場次」分頁同法）。
package levelcalc

import (
	"fmt"
	"math"
	"sort"
)

// LevelInfo 是單一等級的資料列。
type LevelInfo struct {
	Level         int   `json:"level"`
	ExpToNext     int64 `json:"exp_to_next"`
	CumulativeExp int64 `json:"cumulative_exp"`
	StaminaCap    int   `json:"stamina_cap"`
	TeamSpace     int   `json:"team_space"`
}

// Info 回傳指定等級的資料；超出 1..MaxLevel 回傳 false。
func Info(level int) (LevelInfo, bool) {
	if level < 1 || level > MaxLevel {
		return LevelInfo{}, false
	}
	i := level - 1
	return LevelInfo{
		Level:         level,
		ExpToNext:     expToNext[i],
		CumulativeExp: cumExp[i],
		StaminaCap:    staminaCap[i],
		TeamSpace:     teamSpace[i],
	}, true
}

// LevelForCumExp 回傳累計經驗 cum 所落在的等級：最大的 l 使 cumExp(l) <= cum。
// 結果夾在 1..MaxLevel（超過 2000 等資料上限一律回傳 MaxLevel）。
func LevelForCumExp(cum int64) int {
	// sort.Search 找第一個 cumExp[i] > cum 的位置，等級即為該位置（因 index0 = 1 等）。
	i := sort.Search(MaxLevel, func(i int) bool { return cumExp[i] > cum })
	if i < 1 {
		return 1
	}
	if i > MaxLevel {
		return MaxLevel
	}
	return i
}

// MinLevelForSpace 回傳隊伍空間首次 >= space 的最小等級。
// 超過 MaxLevel 的隊伍空間回傳 false。
func MinLevelForSpace(space int) (int, bool) {
	i := sort.Search(MaxLevel, func(i int) bool { return teamSpace[i] >= space })
	if i >= MaxLevel {
		return 0, false
	}
	return i + 1, true
}

// GuildXPBonus 回傳公會等級（1–30）的經驗加成百分比；guildLevel 為 0 視為無加成。
func GuildXPBonus(guildLevel int) (int, error) {
	if guildLevel == 0 {
		return 0, nil
	}
	if guildLevel < 1 || guildLevel > len(guildXPBonus) {
		return 0, fmt.Errorf("guild_level 需在 1–%d 之間（收到 %d）", len(guildXPBonus), guildLevel)
	}
	return guildXPBonus[guildLevel-1], nil
}

// 數值上限：確保逐級模擬過程中的 int64 乘加（場次×每場經驗、場次×每場體力）不會溢位。
// 2000 等內單級升等經驗最多約 3.1e6，1e15 × 2000 級仍遠小於 MaxInt64。
const (
	maxExpPerRun     int64 = 1_000_000_000_000_000 // 1e15
	maxStaminaPerRun int   = 1_000_000_000         // 1e9
)

// ExpPerRun 以關卡基礎經驗值換算單場獲得經驗：
// 基礎經驗 ×（1＋公會加成%）×（Terry 頭尾加成 1.2）×（經驗值瓶 1.5），四捨五入（.5 進位）至整數。
// 以整數分子／分母精確計算，避免 float64 在 .5 邊界捨下（例如加成 15% 的 1.15 無法精確表示）。
func ExpPerRun(baseExp int64, guildLevel int, terry, expBottle bool) (int64, error) {
	if baseExp <= 0 {
		return 0, fmt.Errorf("base_exp 需大於 0（收到 %d）", baseExp)
	}
	if baseExp > maxExpPerRun {
		return 0, fmt.Errorf("base_exp 過大（上限 %d，收到 %d）", maxExpPerRun, baseExp)
	}
	bonus, err := GuildXPBonus(guildLevel)
	if err != nil {
		return 0, err
	}
	num := baseExp * int64(100+bonus) // 分母 100
	den := int64(100)
	if terry {
		num *= 6 // ×1.2 = ×6/5
		den *= 5
	}
	if expBottle {
		num *= 3 // ×1.5 = ×3/2
		den *= 2
	}
	// den 恆為偶數（100 的倍數），(num + den/2) / den 即四捨五入；num 最大 2.52e18 不會溢位。
	out := (num + den/2) / den
	if out > maxExpPerRun {
		return 0, fmt.Errorf("base_exp 過大（換算後每場經驗超過上限 %d）", maxExpPerRun)
	}
	return out, nil
}

// ExpFromPercent 把等級內的經驗百分比換算為經驗值（四捨五入至整數，夾在 0..ExpToNext-1）。
// pct 需在 [0, 100)。先乘後除以降低浮點誤差；結果上限夾在 ExpToNext-1，確保與 ExpPercent
// 互為反運算時不會因四捨五入得到「等於升等所需經驗」而落到下一級。
func ExpFromPercent(level int, pct float64) (int64, error) {
	info, ok := Info(level)
	if !ok {
		return 0, fmt.Errorf("level 需在 1–%d 之間（收到 %d）", MaxLevel, level)
	}
	if math.IsNaN(pct) || pct < 0 || pct >= 100 {
		return 0, fmt.Errorf("exp_percent 需在 0（含）到 100（不含）之間（收到 %v）", pct)
	}
	exp := int64(math.Round(pct * float64(info.ExpToNext) / 100))
	if exp >= info.ExpToNext {
		exp = info.ExpToNext - 1
	}
	if exp < 0 {
		exp = 0
	}
	return exp, nil
}

// pctOf 回傳 exp / total 的百分比（四捨五入至小數 2 位）；先乘後除以降低浮點誤差
// （exp×10000 最大約 3.1e10，仍在 float64 精確整數範圍內）。
func pctOf(exp, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return math.Round(float64(exp)*10000/float64(total)) / 100
}

// ExpPercent 回傳等級內經驗值佔升等所需經驗的百分比（四捨五入至小數 2 位）。
func ExpPercent(level int, exp int64) float64 {
	info, ok := Info(level)
	if !ok || info.ExpToNext <= 0 {
		return 0
	}
	return pctOf(exp, info.ExpToNext)
}

// SimInput 是模擬的輸入。StaminaPerRun 必須 > 0；
// CurrentStaminaSet 為 false 時，起始體力採目前等級的體力上限（同試算表「目前體力留空」）。
type SimInput struct {
	Level             int
	Exp               int64
	ExpPerRun         int64
	StaminaPerRun     int
	CurrentStamina    int
	CurrentStaminaSet bool
}

func (in SimInput) validate() error {
	if _, ok := Info(in.Level); !ok {
		return fmt.Errorf("level 需在 1–%d 之間（收到 %d）", MaxLevel, in.Level)
	}
	info, _ := Info(in.Level)
	if in.Exp < 0 {
		return fmt.Errorf("exp 不可為負（收到 %d）", in.Exp)
	}
	if in.Exp >= info.ExpToNext {
		return fmt.Errorf("exp（%d）需小於 %d 等的升等所需經驗（%d）；若已升等請更新 level", in.Exp, in.Level, info.ExpToNext)
	}
	if in.ExpPerRun <= 0 {
		return fmt.Errorf("exp_per_run 需大於 0（收到 %d）", in.ExpPerRun)
	}
	if in.ExpPerRun > maxExpPerRun {
		return fmt.Errorf("exp_per_run 過大（上限 %d，收到 %d）", maxExpPerRun, in.ExpPerRun)
	}
	if in.StaminaPerRun <= 0 {
		return fmt.Errorf("stamina_per_run 需大於 0（收到 %d）", in.StaminaPerRun)
	}
	if in.StaminaPerRun > maxStaminaPerRun {
		return fmt.Errorf("stamina_per_run 過大（上限 %d，收到 %d）", maxStaminaPerRun, in.StaminaPerRun)
	}
	if in.CurrentStaminaSet && in.CurrentStamina < 0 {
		return fmt.Errorf("current_stamina 不可為負（收到 %d）", in.CurrentStamina)
	}
	return nil
}

func (in SimInput) startStamina() int {
	if in.CurrentStaminaSet {
		return in.CurrentStamina
	}
	info, _ := Info(in.Level)
	return info.StaminaCap
}

// ReachResult 是「升到指定等級」的計算結果。
type ReachResult struct {
	AlreadyMet         bool    `json:"already_met,omitempty"`
	TargetLevel        int     `json:"target_level"`
	Runs               int64   `json:"runs"`
	RefillsApprox      int     `json:"refills_approx"`
	StaminaCost        int64   `json:"stamina_cost"`
	ExpNeeded          int64   `json:"exp_needed"`
	TotalExp           int64   `json:"total_exp"`
	ExtraExp           int64   `json:"extra_exp"`
	ReachedLevel       int     `json:"reached_level"`
	ReachedProgressPct float64 `json:"reached_progress_pct"`
	// LevelCapped 為 true 表示最後一場的經驗已超過 2000 等（資料上限），
	// 進度以 2000 等 100% 計。
	LevelCapped bool `json:"level_capped,omitempty"`
}

// SimulateToLevel 計算從目前等級（含目前經驗）升到 targetLevel 所需場次、體力與回體次數（約）。
//
// 演算同試算表：逐級由目前等級算到 targetLevel-1，每級所需場次 = ceil(剩餘經驗/每場經驗)，
// 溢出經驗帶到下一級；每級體力不足時以「體力上限」為單位回體，升等後以
// 「該級體力上限＋回體後溢餘體力」作為下一級起始體力（扣除升等回體獎勵的近似）。
func SimulateToLevel(in SimInput, targetLevel int) (ReachResult, error) {
	if err := in.validate(); err != nil {
		return ReachResult{}, err
	}
	if targetLevel < 1 || targetLevel > MaxLevel {
		return ReachResult{}, fmt.Errorf("target_level 需在 1–%d 之間（收到 %d）", MaxLevel, targetLevel)
	}
	if targetLevel < in.Level {
		return ReachResult{}, fmt.Errorf("目標等級（%d）不可低於目前等級（%d）", targetLevel, in.Level)
	}
	targetInfo, _ := Info(targetLevel)
	curInfo, _ := Info(in.Level)
	out := ReachResult{TargetLevel: targetLevel}
	if targetLevel == in.Level {
		// 已在目標等級：不需場次；進度即目前等級內進度。
		out.ReachedLevel = in.Level
		out.ReachedProgressPct = ExpPercent(in.Level, in.Exp)
		return out, nil
	}

	rem := curInfo.ExpToNext - in.Exp // 目前等級還差的經驗
	carry := int64(in.startStamina()) // 可動用的體力（回體後溢餘 ＋ 等級體力上限）
	for v := in.Level; v < targetLevel; v++ {
		info, _ := Info(v)
		runs := ceilDiv(rem, in.ExpPerRun)
		overshoot := rem - runs*in.ExpPerRun // <= 0，帶到下一級
		need := runs*int64(in.StaminaPerRun) - carry
		var refills int64
		if need > 0 {
			refills = ceilDiv(need, int64(info.StaminaCap))
		}
		// 回體後溢餘 ＋ 升等回體（以該級體力上限近似）。
		carry = int64(info.StaminaCap)*refills - need + int64(info.StaminaCap)
		out.Runs += runs
		out.RefillsApprox += int(refills)
		out.StaminaCost += runs * int64(in.StaminaPerRun)
		rem = expToNext[v] + overshoot // 下一級所需經驗（index v = 等級 v+1）
	}
	out.ExpNeeded = targetInfo.CumulativeExp - curInfo.CumulativeExp - in.Exp
	out.TotalExp = out.Runs * in.ExpPerRun
	out.ExtraExp = out.TotalExp - out.ExpNeeded
	totalCum := curInfo.CumulativeExp + in.Exp + out.TotalExp
	out.ReachedLevel = LevelForCumExp(totalCum)
	rl, _ := Info(out.ReachedLevel)
	expInto := totalCum - rl.CumulativeExp
	if out.ReachedLevel == MaxLevel && expInto >= rl.ExpToNext {
		// 經驗越過 2000 等（資料上限）：與 SimulateRuns 相同，夾在 100%。
		expInto = rl.ExpToNext
		out.LevelCapped = true
	}
	out.ReachedProgressPct = pctOf(expInto, rl.ExpToNext)
	return out, nil
}

// SimulateToSpace 計算升到隊伍空間首次 >= targetSpace 的最小等級所需場次與回體次數。
// 若目前等級的隊伍空間已達標，回傳 AlreadyMet=true、Runs=0（TargetLevel=目前等級）。
func SimulateToSpace(in SimInput, targetSpace int) (ReachResult, error) {
	if err := in.validate(); err != nil {
		return ReachResult{}, err
	}
	if targetSpace <= 0 {
		return ReachResult{}, fmt.Errorf("target_space 需大於 0（收到 %d）", targetSpace)
	}
	curInfo, _ := Info(in.Level)
	if targetSpace <= curInfo.TeamSpace {
		out := ReachResult{TargetLevel: in.Level, AlreadyMet: true, ReachedLevel: in.Level}
		out.ReachedProgressPct = ExpPercent(in.Level, in.Exp)
		return out, nil
	}
	lv, ok := MinLevelForSpace(targetSpace)
	if !ok {
		maxInfo, _ := Info(MaxLevel)
		return ReachResult{}, fmt.Errorf("隊伍空間 %d 超過資料上限（%d 等的隊伍空間為 %d）", targetSpace, MaxLevel, maxInfo.TeamSpace)
	}
	return SimulateToLevel(in, lv)
}

// RunsResult 是「打 N 場會到幾等」的計算結果。
type RunsResult struct {
	TargetRuns         int64   `json:"target_runs"`
	ResultLevel        int     `json:"result_level"`
	ResultProgressPct  float64 `json:"result_progress_pct"`
	ExpIntoLevel       int64   `json:"exp_into_level"`
	ExpToNext          int64   `json:"exp_to_next"`
	RunsToReachLevel   int64   `json:"runs_to_reach_level"`
	RefillsToReach     int     `json:"refills_to_reach_level"`
	StaminaCostToReach int64   `json:"stamina_cost_to_reach_level"`
	RunsToNextLevel    int64   `json:"runs_to_next_level"`
	LevelCapped        bool    `json:"level_capped,omitempty"`
}

// SimulateRuns 計算打 runs 場（每場 expPerRun 經驗）後所在等級與進度，
// 以及到達該等級所需場次與回體次數（約；同試算表「目標場次」欄位的需回體次數）。
func SimulateRuns(in SimInput, runs int64) (RunsResult, error) {
	if err := in.validate(); err != nil {
		return RunsResult{}, err
	}
	if runs <= 0 {
		return RunsResult{}, fmt.Errorf("runs 需大於 0（收到 %d）", runs)
	}
	curInfo, _ := Info(in.Level)
	maxInfo, _ := Info(MaxLevel)
	baseCum := curInfo.CumulativeExp + in.Exp
	maxCum := maxInfo.CumulativeExp + maxInfo.ExpToNext
	// 先以除法判斷乘積是否超過 2000 等上限（同時避免 runs*ExpPerRun 的 int64 溢位）。
	var totalCum int64
	if runs > (maxCum-baseCum)/in.ExpPerRun {
		totalCum = maxCum
	} else {
		totalCum = baseCum + runs*in.ExpPerRun
		if totalCum > maxCum {
			totalCum = maxCum
		}
	}
	lv := LevelForCumExp(totalCum)
	li, _ := Info(lv)
	out := RunsResult{TargetRuns: runs, ResultLevel: lv}
	expInto := totalCum - li.CumulativeExp
	if lv == MaxLevel && expInto >= maxInfo.ExpToNext {
		// 經驗已超過 2000 等（資料上限）：夾住進度。
		expInto = maxInfo.ExpToNext
		out.LevelCapped = true
	}
	out.ExpIntoLevel = expInto
	out.ExpToNext = li.ExpToNext
	out.ResultProgressPct = pctOf(expInto, li.ExpToNext)
	if lv > in.Level {
		reach, err := SimulateToLevel(in, lv)
		if err != nil {
			return RunsResult{}, err
		}
		out.RunsToReachLevel = reach.Runs
		out.RefillsToReach = reach.RefillsApprox
		out.StaminaCostToReach = reach.StaminaCost
	} else {
		// 尚未升級：到達目前等級不需場次，回體次數 0。
		out.RunsToReachLevel = 0
		out.RefillsToReach = 0
	}
	if !out.LevelCapped {
		// 含結果落在 2000 等但尚未觸頂的情況：以 2000 等的升等經驗計算還差幾場。
		remain := li.ExpToNext - expInto
		out.RunsToNextLevel = ceilDiv(remain, in.ExpPerRun)
	}
	return out, nil
}

func ceilDiv(a, b int64) int64 {
	if a <= 0 {
		return 0
	}
	// 不用 (a+b-1)/b，避免 a、b 很大時相加溢位。
	q := a / b
	if a%b != 0 {
		q++
	}
	return q
}

func round2(x float64) float64 {
	return math.Round(x*100) / 100
}
