package levelcalc

import (
	"math"
	"strings"
	"testing"
)

func TestDataInvariants(t *testing.T) {
	if len(expToNext) != MaxLevel || len(cumExp) != MaxLevel || len(staminaCap) != MaxLevel || len(teamSpace) != MaxLevel {
		t.Fatalf("資料表長度不符：exp=%d cum=%d cap=%d space=%d", len(expToNext), len(cumExp), len(staminaCap), len(teamSpace))
	}
	if len(guildXPBonus) != 30 {
		t.Fatalf("公會加成表應有 30 級，實得 %d", len(guildXPBonus))
	}
	for i := 0; i < MaxLevel; i++ {
		if expToNext[i] <= 0 {
			t.Fatalf("等級 %d 的升等經驗應為正：%d", i+1, expToNext[i])
		}
		if i > 0 {
			if cumExp[i] != cumExp[i-1]+expToNext[i-1] {
				t.Fatalf("等級 %d 累計經驗不連續：%d != %d + %d", i+1, cumExp[i], cumExp[i-1], expToNext[i-1])
			}
			if staminaCap[i] < staminaCap[i-1] {
				t.Fatalf("體力上限在等級 %d 下降：%d < %d", i+1, staminaCap[i], staminaCap[i-1])
			}
			if teamSpace[i] < teamSpace[i-1] {
				t.Fatalf("隊伍空間在等級 %d 下降：%d < %d", i+1, teamSpace[i], teamSpace[i-1])
			}
		}
	}
}

// 關鍵級距取自原試算表 data_level（v2.7）的 A:F 欄。
func TestDataMilestones(t *testing.T) {
	cases := []LevelInfo{
		{Level: 1, ExpToNext: 10, CumulativeExp: 0, StaminaCap: 80, TeamSpace: 85},
		{Level: 2, ExpToNext: 15, CumulativeExp: 10, StaminaCap: 80, TeamSpace: 85},
		{Level: 6, ExpToNext: 45, CumulativeExp: 100, StaminaCap: 80, TeamSpace: 86},
		{Level: 1062, ExpToNext: 1340545, CumulativeExp: 561297611, StaminaCap: 250, TeamSpace: 262},
		{Level: 1089, ExpToNext: 1387462, CumulativeExp: 598101698, StaminaCap: 252, TeamSpace: 264},
		{Level: 1501, ExpToNext: 2133523, CumulativeExp: 1321109400, StaminaCap: 280, TeamSpace: 313},
		{Level: 1723, ExpToNext: 2559268, CumulativeExp: 1841481123, StaminaCap: 294, TeamSpace: 350},
		{Level: 1800, ExpToNext: 2710954, CumulativeExp: 2044294862, StaminaCap: 300, TeamSpace: 362},
		{Level: 1801, ExpToNext: 2712937, CumulativeExp: 2047005816, StaminaCap: 300, TeamSpace: 363},
		{Level: 2000, ExpToNext: 3114718, CumulativeExp: 2626429894, StaminaCap: 313, TeamSpace: 396},
	}
	for _, want := range cases {
		got, ok := Info(want.Level)
		if !ok {
			t.Fatalf("Info(%d) 應存在", want.Level)
		}
		if got != want {
			t.Errorf("Info(%d) = %+v，want %+v", want.Level, got, want)
		}
	}
	if _, ok := Info(0); ok {
		t.Error("Info(0) 應不存在")
	}
	if _, ok := Info(MaxLevel + 1); ok {
		t.Error("Info(2001) 應不存在")
	}
}

func TestLevelForCumExp(t *testing.T) {
	cases := []struct {
		cum  int64
		want int
	}{
		{-5, 1}, {0, 1}, {9, 1}, {10, 2}, {24, 2}, {25, 3}, {99, 5}, {100, 6},
		{561297611, 1062}, {561297610, 1061}, {598101698, 1089}, {598101697, 1088},
		{2626429894, 2000}, {1 << 40, 2000},
	}
	for _, c := range cases {
		if got := LevelForCumExp(c.cum); got != c.want {
			t.Errorf("LevelForCumExp(%d) = %d，want %d", c.cum, got, c.want)
		}
	}
}

func TestMinLevelForSpace(t *testing.T) {
	cases := []struct {
		space int
		want  int
		ok    bool
	}{
		{85, 1, true}, {86, 5, true}, {350, 1723, true}, {396, 1999, true},
		{397, 0, false}, {84, 1, true},
	}
	for _, c := range cases {
		got, ok := MinLevelForSpace(c.space)
		if ok != c.ok || got != c.want {
			t.Errorf("MinLevelForSpace(%d) = (%d,%v)，want (%d,%v)", c.space, got, ok, c.want, c.ok)
		}
	}
}

func TestGuildXPBonus(t *testing.T) {
	cases := map[int]int{0: 0, 1: 5, 2: 10, 10: 25, 11: 30, 22: 30, 23: 35, 30: 40}
	for lv, want := range cases {
		got, err := GuildXPBonus(lv)
		if err != nil || got != want {
			t.Errorf("GuildXPBonus(%d) = (%d,%v)，want %d", lv, got, err, want)
		}
	}
	for _, bad := range []int{-1, 31, 99} {
		if _, err := GuildXPBonus(bad); err == nil {
			t.Errorf("GuildXPBonus(%d) 應回錯誤", bad)
		}
	}
}

func TestExpPerRun(t *testing.T) {
	// 試算表 calculator 分頁 G11/G12/G13：基礎 36000、公會 25 等（+35%）。
	cases := []struct {
		base          int64
		guild         int
		terry, bottle bool
		want          int64
	}{
		{36000, 25, true, false, 58320},
		{36000, 25, false, true, 72900},
		{36000, 25, true, true, 87480},
		{36000, 0, false, false, 36000},
		{200000, 30, true, true, 200000 * 1.4 * 1.2 * 1.5},
		{10000, 1, true, false, 12600},
		// 精確 .5 邊界（+15% 的 1.15 無法以 float64 精確表示）：一律進位，與文件「四捨五入」一致。
		{1300, 4, false, true, 2243}, // 1300 × 1.15 × 1.5 = 2242.5
		{50, 4, false, false, 58},    // 57.5
		{100, 4, false, true, 173},   // 172.5
		{25, 4, true, false, 35},     // 34.5
	}
	for _, c := range cases {
		got, err := ExpPerRun(c.base, c.guild, c.terry, c.bottle)
		if err != nil || got != c.want {
			t.Errorf("ExpPerRun(%d,%d,%v,%v) = (%d,%v)，want %d", c.base, c.guild, c.terry, c.bottle, got, err, c.want)
		}
	}
	if _, err := ExpPerRun(0, 0, false, false); err == nil {
		t.Error("base_exp=0 應回錯誤")
	}
	if _, err := ExpPerRun(1000, 31, false, false); err == nil {
		t.Error("guild_level=31 應回錯誤")
	}
	if _, err := ExpPerRun(maxExpPerRun+1, 0, false, false); err == nil {
		t.Error("base_exp 超過上限應回錯誤")
	}
	if _, err := ExpPerRun(1_000_000_000_000_000, 30, true, true); err == nil {
		t.Error("換算後超過上限應回錯誤")
	}
}

func TestExpPercentRoundTrip(t *testing.T) {
	// 試算表 C4=126382、C13=0.09427658154（等級 1062）。
	exp, err := ExpFromPercent(1062, 9.427658154)
	if err != nil || exp != 126382 {
		t.Fatalf("ExpFromPercent(1062, 9.427658154) = (%d,%v)，want 126382", exp, err)
	}
	if got := ExpPercent(1062, 126382); got != 9.43 {
		t.Errorf("ExpPercent(1062,126382) = %v，want 9.43", got)
	}
	if _, err := ExpFromPercent(1062, 100); err == nil {
		t.Error("exp_percent=100 應回錯誤")
	}
	if _, err := ExpFromPercent(1062, -1); err == nil {
		t.Error("exp_percent=-1 應回錯誤")
	}
	if _, err := ExpFromPercent(0, 50); err == nil {
		t.Error("level=0 應回錯誤")
	}
}

func TestExpFromPercentClampsToExpToNextMinusOne(t *testing.T) {
	// 四捨五入不得得到等於升等所需經驗的值（否則會被當成下一等 0%）。
	cases := []struct {
		level int
		pct   float64
		want  int64
	}{
		{1, 0, 0},
		{1, 95, 9},         // 0.95*10 = 9.5 → 10 → 夾成 9
		{1, 99.999, 9},     // 10 → 9
		{2, 97, 14},        // 0.97*15 = 14.55 → 15 → 14
		{4, 98, 24},        // 0.98*25 = 24.5 → 25 → 24
		{1062, 50, 670273}, // 0.5*1340545 = 670272.5 → 670273（未觸上限）
		{1062, 99.9999999, 1340544},
		// 精確 .5 邊界：先乘後除才不會因浮點誤差捨下。
		{4, 58, 15},    // 58% × 25 = 14.5
		{6, 70, 32},    // 70% × 45 = 31.5
		{80, 35, 3616}, // 35% × 10330 = 3615.5
	}
	for _, c := range cases {
		got, err := ExpFromPercent(c.level, c.pct)
		if err != nil {
			t.Errorf("ExpFromPercent(%d,%v): %v", c.level, c.pct, err)
			continue
		}
		info, _ := Info(c.level)
		if got != c.want || got >= info.ExpToNext || got < 0 {
			t.Errorf("ExpFromPercent(%d,%v) = %d，want %d（需 < %d）", c.level, c.pct, got, c.want, info.ExpToNext)
		}
	}
}

func sampleInput() SimInput {
	// 試算表 calculator 分頁範例：目前 1062 等、經驗 126382、目前體力 0、
	// 每場經驗 160380、每場體力 120。
	return SimInput{Level: 1062, Exp: 126382, ExpPerRun: 160380, StaminaPerRun: 120, CurrentStamina: 0, CurrentStaminaSet: true}
}

func TestSimulateToLevelMatchesSpreadsheet(t *testing.T) {
	// 試算表 data_level Q 分頁（目標場次 231 → 目標等級 1089）：V2002=229、Y2002=84。
	in := sampleInput()
	got, err := SimulateToLevel(in, 1089)
	if err != nil {
		t.Fatal(err)
	}
	if got.Runs != 229 || got.RefillsApprox != 84 {
		t.Errorf("到 1089 等：runs=%d refills=%d，want 229/84", got.Runs, got.RefillsApprox)
	}
	if got.StaminaCost != 229*120 {
		t.Errorf("stamina_cost=%d，want %d", got.StaminaCost, 229*120)
	}
	if got.ExpNeeded != 598101698-561297611-126382 {
		t.Errorf("exp_needed=%d", got.ExpNeeded)
	}
	if got.TotalExp != 229*160380 || got.ExtraExp != got.TotalExp-got.ExpNeeded {
		t.Errorf("total_exp=%d extra_exp=%d", got.TotalExp, got.ExtraExp)
	}
	if got.ReachedLevel != 1089 || got.ReachedProgressPct != 3.55 {
		t.Errorf("reached=%d pct=%v，want 1089 / 3.55", got.ReachedLevel, got.ReachedProgressPct)
	}
}

func TestSimulateToLevelCarryAndDefaultStamina(t *testing.T) {
	in := sampleInput()
	// 到 1723 等：逐級模擬（起始體力 0）得 7982 場、2836 次回體；
	// 未指定目前體力時以 1062 等體力上限 250 起算，回體少 1 次（與 Python 參考實作一致）。
	got, err := SimulateToLevel(in, 1723)
	if err != nil {
		t.Fatal(err)
	}
	if got.Runs != 7982 || got.RefillsApprox != 2836 {
		t.Errorf("到 1723 等（起始體力 0）：runs=%d refills=%d，want 7982/2836", got.Runs, got.RefillsApprox)
	}
	in2 := in
	in2.CurrentStaminaSet = false
	got2, err := SimulateToLevel(in2, 1723)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Runs != 7982 || got2.RefillsApprox != 2835 {
		t.Errorf("到 1723 等（預設滿體 250）：runs=%d refills=%d，want 7982/2835", got2.Runs, got2.RefillsApprox)
	}
	// 起始體力 250 應等於「體力 0 起算但少回 1 次」的結果。
	if got2.RefillsApprox > got.RefillsApprox {
		t.Errorf("預設滿體的回體次數不應多於起始 0：%d > %d", got2.RefillsApprox, got.RefillsApprox)
	}
}

func TestExpPercentTiesRoundUp(t *testing.T) {
	// 精確 x.xx5 邊界（先除後乘會因浮點誤差捨下）。
	cases := []struct {
		level int
		exp   int64
		want  float64
	}{
		{64, 943, 14.38},   // 943/6560 = 14.375%
		{169, 6739, 14.38}, // 6739/... = 14.375%
		{64, 1681, 25.63},  // 1681/6560 = 25.625%
	}
	for _, c := range cases {
		if got := ExpPercent(c.level, c.exp); got != c.want {
			t.Errorf("ExpPercent(%d,%d) = %v，want %v", c.level, c.exp, got, c.want)
		}
	}
}

func TestSimulateToLevelSameAndInvalid(t *testing.T) {
	in := sampleInput()
	got, err := SimulateToLevel(in, 1062)
	if err != nil {
		t.Fatal(err)
	}
	if got.Runs != 0 || got.RefillsApprox != 0 || got.ReachedLevel != 1062 || got.ReachedProgressPct != 9.43 {
		t.Errorf("同級結果 = %+v", got)
	}
	if _, err := SimulateToLevel(in, 1061); err == nil {
		t.Error("目標低於目前等級應回錯誤")
	}
	if _, err := SimulateToLevel(in, MaxLevel+1); err == nil {
		t.Error("目標超過 2000 應回錯誤")
	}
	bad := in
	bad.Exp = 1340545
	if _, err := SimulateToLevel(bad, 1089); err == nil {
		t.Error("exp 大於等於升等經驗應回錯誤")
	}
	bad = in
	bad.ExpPerRun = 0
	if _, err := SimulateToLevel(bad, 1089); err == nil {
		t.Error("exp_per_run=0 應回錯誤")
	}
	bad = in
	bad.StaminaPerRun = 0
	if _, err := SimulateToLevel(bad, 1089); err == nil {
		t.Error("stamina_per_run=0 應回錯誤")
	}
	bad = in
	bad.Level = 2001
	if _, err := SimulateToLevel(bad, 2001); err == nil {
		t.Error("level=2001 應回錯誤")
	}
	bad = in
	bad.ExpPerRun = maxExpPerRun + 1
	if _, err := SimulateToLevel(bad, 1089); err == nil {
		t.Error("exp_per_run 超過上限應回錯誤")
	}
	bad = in
	bad.StaminaPerRun = maxStaminaPerRun + 1
	if _, err := SimulateToLevel(bad, 1089); err == nil {
		t.Error("stamina_per_run 超過上限應回錯誤")
	}
}

func TestExpPerRunOverflowGuard(t *testing.T) {
	// 基礎經驗 1e18 換算後超過上限：應回錯誤而不是溢位成負數。
	if got, err := ExpPerRun(1_000_000_000_000_000_000, 0, true, true); err == nil {
		t.Errorf("超大 base_exp 應回錯誤，卻得到 %d", got)
	}
	// 上限內的極大值仍可換算。
	if got, err := ExpPerRun(1_000_000_000_000, 30, true, true); err != nil || got <= 0 {
		t.Errorf("base_exp=1e12 換算 = (%d,%v)，應成功", got, err)
	}
}

func TestSimulateToLevelCappedAtMaxLevel(t *testing.T) {
	// 每場經驗極大：最後一場直接越過 2000 等，進度夾在 100% 並標記 LevelCapped。
	in := SimInput{Level: 1, Exp: 0, ExpPerRun: 1_000_000_000_000, StaminaPerRun: 10}
	got, err := SimulateToLevel(in, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got.ReachedLevel != MaxLevel || !got.LevelCapped || got.ReachedProgressPct != 100 {
		t.Errorf("越過上限的結果 = %+v", got)
	}
	// 目標接近上限（1999），每場 1e7 經驗：溢出到 2000 等之後仍不得超過 100%。
	in2 := SimInput{Level: 1, Exp: 0, ExpPerRun: 10_000_000, StaminaPerRun: 120}
	got2, err := SimulateToLevel(in2, 1999)
	if err != nil {
		t.Fatal(err)
	}
	if got2.ReachedLevel != MaxLevel || !got2.LevelCapped || got2.ReachedProgressPct != 100 {
		t.Errorf("1999 等溢出結果 = %+v", got2)
	}
	// 一般的升級不應標記 LevelCapped，且進度正常。
	if base, _ := SimulateToLevel(sampleInput(), 1089); base.LevelCapped || base.ReachedProgressPct != 3.55 {
		t.Errorf("一般升級不應觸頂：%+v", base)
	}
}

func TestSimulateRunsOverflowGuard(t *testing.T) {
	// runs × exp_per_run 超過 int64：不得回繞成負數，應視為觸及 2000 等上限。
	in := SimInput{Level: 1062, Exp: 0, ExpPerRun: 10_000_000_000, StaminaPerRun: 120}
	got, err := SimulateRuns(in, 1_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	maxInfo, _ := Info(MaxLevel)
	if got.ResultLevel != MaxLevel || !got.LevelCapped || got.ResultProgressPct != 100 || got.ExpIntoLevel != maxInfo.ExpToNext || got.RunsToNextLevel != 0 {
		t.Errorf("溢位場次結果 = %+v", got)
	}
	reach, _ := SimulateToLevel(in, MaxLevel)
	if got.RunsToReachLevel != reach.Runs || got.RefillsToReach != reach.RefillsApprox {
		t.Errorf("runs_to_reach/refills = %d/%d，want %d/%d", got.RunsToReachLevel, got.RefillsToReach, reach.Runs, reach.RefillsApprox)
	}
	// 接近 MaxInt64 的場次也應安全夾住。
	got2, err := SimulateRuns(sampleInput(), math.MaxInt64)
	if err != nil {
		t.Fatal(err)
	}
	if got2.ResultLevel != MaxLevel || !got2.LevelCapped || got2.ResultProgressPct != 100 {
		t.Errorf("MaxInt64 場次結果 = %+v", got2)
	}
}

func TestSimulateRunsAtMaxLevelNotCapped(t *testing.T) {
	// 1999 等 3,000,000 經驗再打 1 場剛好進入 2000 等但未觸頂：
	// runs_to_next_level 應以 2000 等的升等經驗計算，而非錯誤回 0。
	in := SimInput{Level: 1999, Exp: 3_000_000, ExpPerRun: 160380, StaminaPerRun: 120}
	got, err := SimulateRuns(in, 1)
	if err != nil {
		t.Fatal(err)
	}
	maxInfo, _ := Info(MaxLevel)
	if got.ResultLevel != MaxLevel || got.LevelCapped {
		t.Fatalf("結果 = %+v，want 2000 等未觸頂", got)
	}
	if got.ExpIntoLevel <= 0 || got.ExpIntoLevel >= maxInfo.ExpToNext {
		t.Fatalf("exp_into_level = %d，want 在 (0,%d) 內", got.ExpIntoLevel, maxInfo.ExpToNext)
	}
	remain := maxInfo.ExpToNext - got.ExpIntoLevel
	want := (remain + in.ExpPerRun - 1) / in.ExpPerRun
	if got.RunsToNextLevel != want || want <= 0 {
		t.Errorf("runs_to_next_level = %d，want %d", got.RunsToNextLevel, want)
	}
}

func TestSimulateToSpaceCappedAtMaxLevel(t *testing.T) {
	// 目標空間 396 搭配超大每場經驗：溢出到 2000 等時進度夾在 100%。
	in := SimInput{Level: 1, Exp: 0, ExpPerRun: 10_000_000, StaminaPerRun: 120}
	got, err := SimulateToSpace(in, 396)
	if err != nil {
		t.Fatal(err)
	}
	if got.ReachedLevel != MaxLevel || !got.LevelCapped || got.ReachedProgressPct != 100 {
		t.Errorf("空間 396 溢出結果 = %+v", got)
	}
}

func TestSimulateToLevelLowLevelOvershoot(t *testing.T) {
	// 低等＋超高每場經驗：1 等 1 場就拿 100 經驗，會直接跳過目標等級（累計 100 = 6 等起點）。
	in := SimInput{Level: 1, Exp: 0, ExpPerRun: 100, StaminaPerRun: 10}
	got, err := SimulateToLevel(in, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got.Runs != 1 {
		t.Errorf("runs=%d，want 1", got.Runs)
	}
	if got.ReachedLevel != 6 || got.ReachedProgressPct != 0 {
		t.Errorf("reached=%d pct=%v，want 6 / 0", got.ReachedLevel, got.ReachedProgressPct)
	}
	if got.ExtraExp != 75 {
		t.Errorf("extra_exp=%d，want 75", got.ExtraExp)
	}
	// 起始體力 = 1 等上限 80，一場 10 體不需回體。
	if got.RefillsApprox != 0 {
		t.Errorf("refills=%d，want 0", got.RefillsApprox)
	}
}

func TestSimulateToSpace(t *testing.T) {
	in := sampleInput()
	got, err := SimulateToSpace(in, 350)
	if err != nil {
		t.Fatal(err)
	}
	if got.TargetLevel != 1723 || got.Runs != 7982 || got.RefillsApprox != 2836 {
		t.Errorf("隊伍空間 350：target=%d runs=%d refills=%d，want 1723/7982/2836", got.TargetLevel, got.Runs, got.RefillsApprox)
	}
	// 已達標（1062 等空間 262）。
	met, err := SimulateToSpace(in, 262)
	if err != nil {
		t.Fatal(err)
	}
	if !met.AlreadyMet || met.Runs != 0 || met.TargetLevel != 1062 {
		t.Errorf("已達標結果 = %+v", met)
	}
	met, err = SimulateToSpace(in, 100)
	if err != nil || !met.AlreadyMet || met.Runs != 0 {
		t.Errorf("低於目前空間應 AlreadyMet：%+v err=%v", met, err)
	}
	if _, err := SimulateToSpace(in, 397); err == nil {
		t.Error("隊伍空間 397 超過資料上限應回錯誤")
	}
	if _, err := SimulateToSpace(in, 0); err == nil {
		t.Error("target_space=0 應回錯誤")
	}
}

func TestSimulateRunsMatchesSpreadsheet(t *testing.T) {
	// 試算表 calculator 分頁範例：目標場次 231 → 目標等級 1089、進度 0.2667280257、需回體 84。
	in := sampleInput()
	got, err := SimulateRuns(in, 231)
	if err != nil {
		t.Fatal(err)
	}
	if got.ResultLevel != 1089 || got.ResultProgressPct != 26.67 {
		t.Errorf("result=%d pct=%v，want 1089 / 26.67", got.ResultLevel, got.ResultProgressPct)
	}
	if got.ExpIntoLevel != 598471773-598101698 {
		t.Errorf("exp_into_level=%d，want %d", got.ExpIntoLevel, 598471773-598101698)
	}
	if got.RunsToReachLevel != 229 || got.RefillsToReach != 84 {
		t.Errorf("runs_to_reach=%d refills=%d，want 229/84", got.RunsToReachLevel, got.RefillsToReach)
	}
	if got.StaminaCostToReach != 229*120 {
		t.Errorf("stamina_cost_to_reach=%d，want %d", got.StaminaCostToReach, 229*120)
	}
	// 還差 (1387462-370075)/160380 = 6.34 → 7 場升到 1090 等。
	if got.RunsToNextLevel != 7 {
		t.Errorf("runs_to_next_level=%d，want 7", got.RunsToNextLevel)
	}
	if got.LevelCapped {
		t.Error("231 場不應觸頂")
	}
}

func TestSimulateRunsSmallAndCapped(t *testing.T) {
	in := sampleInput()
	// 1 場不足以升等：結果仍在 1062 等，到達目前等級不需場次、不需回體。
	got, err := SimulateRuns(in, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.ResultLevel != 1062 || got.RunsToReachLevel != 0 || got.RefillsToReach != 0 {
		t.Errorf("1 場結果 = %+v", got)
	}
	wantPct := round2(float64(126382+160380) / 1340545 * 100)
	if got.ResultProgressPct != wantPct {
		t.Errorf("1 場進度=%v，want %v", got.ResultProgressPct, wantPct)
	}
	if got.RunsToNextLevel != 7 {
		t.Errorf("1 場後升級還需 %d 場，want 7", got.RunsToNextLevel)
	}
	// 場次遠超 2000 等上限：等級夾在 2000、進度 100%、標記 level_capped。
	big, err := SimulateRuns(in, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if big.ResultLevel != MaxLevel || !big.LevelCapped || big.ResultProgressPct != 100 || big.RunsToNextLevel != 0 {
		t.Errorf("超量場次結果 = %+v", big)
	}
	if _, err := SimulateRuns(in, 0); err == nil {
		t.Error("runs=0 應回錯誤")
	}
}

func TestSourceConstants(t *testing.T) {
	if DataVersion != "v2.7" || !strings.Contains(DataSource, "4132168") || EstimatedAfterLevel != 1800 || MaxLevel != 2000 {
		t.Errorf("來源常數不符：%q %q %d %d", DataVersion, DataSource, EstimatedAfterLevel, MaxLevel)
	}
}

func TestRound2(t *testing.T) {
	if got := round2(math.Pi); got != 3.14 {
		t.Errorf("round2(pi)=%v", got)
	}
}
