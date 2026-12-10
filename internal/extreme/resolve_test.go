package extreme

import (
	"path/filepath"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func newResolveTestDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	stages := []struct {
		id   int64
		page string
		name string
		open string
	}{
		{101, "十二月挑戰任務 2025", "挑戰任務 LV.10", `[{"start":"2025/12/01","end":"2025/12/31"}]`},
		{102, "十二月挑戰任務 2025 Extra", "挑戰任務 Extra 1", `[{"start":"2025/12/15","end":"2025/12/31"}]`},
		{103, "2026 十月挑戰", "挑戰任務 LV.10", `[{"start":"2026/10/01 00:00","end":"2026/10/31 23:59"}]`},
		{104, "2026 十月挑戰 Extra", "挑戰任務 Extra 1", `[{"start":"2026/10/15 00:00","end":"2026/10/31 23:59"}]`},
		{105, "2026 十二月挑戰", "挑戰任務 LV.10", `[{"start":"2026/12/01 00:00","end":"2026/12/31 23:59"}]`},
		{106, "月月挑戰之夜長月 2025/6~10", "挑戰任務 LV.10", `[]`},
	}
	for _, s := range stages {
		if _, err := d.SQL().Exec(
			`INSERT INTO stages(id, page, name, category, open_record) VALUES (?,?,?,?,?)`,
			s.id, s.page, s.name, "", s.open); err != nil {
			t.Fatalf("寫入測試關卡 %d: %v", s.id, err)
		}
	}
	return d
}

func TestResolveSectionUsesLabelYear(t *testing.T) {
	r := NewResolver(newResolveTestDB(t))
	// 標題屬於 2026/10（跨年度歷史總表），label 自帶 2025/12 → 以 label 為準。
	h := TitleHints{IsChallenge: true, Year: 2026, Month: 10}
	if got := r.ResolveSection(h, "2025/12月EX.1"); got != 102 {
		t.Fatalf("2025/12月EX.1 = %d，預期 102", got)
	}
	if got := r.ResolveSection(h, "2025/12月LV10"); got != 101 {
		t.Fatalf("2025/12月LV10 = %d，預期 101", got)
	}
	if got := r.ResolveSection(h, "2026/10月EX.1"); got != 104 {
		t.Fatalf("2026/10月EX.1 = %d，預期 104", got)
	}
}

func TestResolveSectionFallsBackToThreadMonth(t *testing.T) {
	r := NewResolver(newResolveTestDB(t))
	h := TitleHints{IsChallenge: true, Year: 2026, Month: 10}
	// 區段只有難度時，沿用標題的年月。
	if got := r.ResolveSection(h, "Extra 1"); got != 104 {
		t.Fatalf("Extra 1（2026/10）= %d，預期 104", got)
	}
	if got := r.ResolveSection(h, "LV.10"); got != 103 {
		t.Fatalf("LV.10（2026/10）= %d，預期 103", got)
	}
}

func TestResolveSectionRejectsYearAggregateAndNonChallenge(t *testing.T) {
	r := NewResolver(newResolveTestDB(t))
	h := TitleHints{IsChallenge: true, Year: 2026, Month: 10}
	if got := r.ResolveSection(h, "2023年LV10統計"); got != 0 {
		t.Fatalf("整年彙總應回 0，得到 %d", got)
	}
	if got := r.ResolveSection(TitleHints{Year: 2026, Month: 10}, "2026/10月LV10"); got != 0 {
		t.Fatalf("非挑戰任務應回 0，得到 %d", got)
	}
}

func TestResolveSectionUnknownYearMonth(t *testing.T) {
	r := NewResolver(newResolveTestDB(t))
	h := TitleHints{IsChallenge: true, Year: 2024, Month: 3}
	if got := r.ResolveSection(h, "2024/03月LV10"); got != 0 {
		t.Fatalf("資料庫無 2024/03，應回 0（不猜），得到 %d", got)
	}
}

func TestBossTokenFromTab(t *testing.T) {
	cases := map[string]string{
		"6/16 皮耶勇酷雞":    "皮耶勇酷雞",
		"「10/25 辛西亞」":   "辛西亞",
		"「12/2 斯維塔」的副本": "斯維塔",
		"10/17 波羅斯(夢魘)": "波羅斯",
		"(皮耶勇酷雞)出場統計":   "(皮耶勇酷雞)出場統計",
		"2025/12月EX.1":  "2025/12月EX.1", // 年份不誤刪（非 M/D）
	}
	for in, want := range cases {
		if got := bossTokenFromTab(in); got != want {
			t.Errorf("bossTokenFromTab(%q) = %q，預期 %q", in, got, want)
		}
	}
}

func TestResolveTabBoss(t *testing.T) {
	d := newResolveTestDB(t)
	addBoss := func(cardID int64, name string, stageIDs ...int64) {
		if _, err := d.SQL().Exec(`INSERT INTO cards(id,name,attr,race,star,cost,max_level)
			VALUES (?,?,?,?,?,?,?)`, cardID, name, "暗", "魔族", 6, 20, 99); err != nil {
			t.Fatalf("寫入測試卡片 %d: %v", cardID, err)
		}
		for _, sid := range stageIDs {
			if _, err := d.SQL().Exec(`INSERT INTO stage_waves(stage_id, idx, card_id, enemy_name)
				VALUES (?,?,?,?)`, sid, cardID, cardID, name); err != nil {
				t.Fatalf("寫入測試波次 %d/%d: %v", sid, cardID, err)
			}
		}
	}
	addBoss(9001, "皮耶勇酷雞", 101)
	addBoss(9002, "辛西亞", 101, 102)  // 不同關卡名 → 不猜
	addBoss(9003, "米斯特汀", 101, 105) // 同名關卡（挑戰任務 LV.10）→ 取最新 105
	r := NewResolver(d)
	if got := r.ResolveTabBoss("6/16 皮耶勇酷雞"); got != 101 {
		t.Fatalf("唯一頭目應對到 101，得到 %d", got)
	}
	if got := r.ResolveTabBoss("(皮耶勇酷雞)出場統計"); got != 101 {
		t.Fatalf("統計分頁應由括號內頭目對到 101，得到 %d", got)
	}
	if got := r.ResolveTabBoss("「10/25 辛西亞」"); got != 0 {
		t.Fatalf("跨不同關卡應回 0，得到 %d", got)
	}
	if got := r.ResolveTabBoss("7/23 米斯特汀"); got != 105 {
		t.Fatalf("同名關卡應取最新 105，得到 %d", got)
	}
	if got := r.ResolveTabBoss("通關進度"); got != 0 {
		t.Fatalf("非頭目分頁應回 0，得到 %d", got)
	}
}

func TestResolveSectionYearUsesFallback(t *testing.T) {
	r := NewResolver(newResolveTestDB(t))
	h := TitleHints{IsChallenge: true, Year: 2026, Month: 10}
	// 只有月份時以 fallbackYear（分頁名年份）為準，優先於標題年份。
	if got := r.ResolveSectionYear(h, "12月-LV10", 2025); got != 101 {
		t.Fatalf("12月-LV10（fallback 2025）= %d，預期 101", got)
	}
	if got := r.ResolveSectionYear(h, "12月-LV10", 0); got != 105 {
		t.Fatalf("12月-LV10（fallback 0，用標題 2026）= %d，預期 105", got)
	}
	// 區段自帶年份時仍以區段為準。
	if got := r.ResolveSectionYear(h, "2025/12月LV10", 2026); got != 101 {
		t.Fatalf("2025/12月LV10 = %d，預期 101", got)
	}
}

func TestResolveThreadPartialDateNoGuess(t *testing.T) {
	r := NewResolver(newResolveTestDB(t))
	// 只有年份（整年彙總）：不猜任何一筆。
	if id, _ := r.ResolveThread(ParseTitleHints("#46 2023年挑戰任務 LV.10 彙整")); id != 0 {
		t.Fatalf("2023 年彙總應回 0，得到 %d", id)
	}
	// 只有月份沒有年份：不猜「今年同月」或「最新同月」。
	if id, _ := r.ResolveThread(ParseTitleHints("#47 十二月挑戰任務 LV.10 彙整")); id != 0 {
		t.Fatalf("只有月份應回 0，得到 %d", id)
	}
	// 年月齊全但資料庫沒有該月：不猜。
	if id, _ := r.ResolveThread(ParseTitleHints("#48 2024/03月挑戰任務 LV.10 彙整")); id != 0 {
		t.Fatalf("資料庫無 2024/03 應回 0，得到 %d", id)
	}
	// 對照：年月齊全且有資料 → 命中。
	if id, _ := r.ResolveThread(ParseTitleHints("#49 2025/12月挑戰任務 LV.10 彙整")); id != 101 {
		t.Fatalf("2025/12 LV.10 應回 101，得到 %d", id)
	}
}

func TestPostedYearForMonth(t *testing.T) {
	cases := []struct {
		month  int
		posted string
		want   int
	}{
		{11, "2021-10-31 17:28:38", 2021}, // 月底先開串
		{12, "2021-11-29 19:59:57", 2021},
		{1, "2021-12-30 12:00:00", 2022},  // 跨年
		{12, "2022-01-05 12:00:00", 2021}, // 事後回顧
		{5, "2021-05-01 14:02:38", 2021},
		{5, "2023-11-01 12:00:00", 0}, // 差太遠：不猜
		{0, "2021-05-01 14:02:38", 0},
	}
	for _, c := range cases {
		posted, ok := ParsePostedAt(c.posted)
		if !ok {
			t.Fatalf("ParsePostedAt(%q) 失敗", c.posted)
		}
		if got := PostedYearForMonth(c.month, posted); got != c.want {
			t.Errorf("PostedYearForMonth(%d, %s) = %d，預期 %d", c.month, c.posted, got, c.want)
		}
	}
}

func TestResolveChallengeMultiMonthPage(t *testing.T) {
	r := NewResolver(newResolveTestDB(t))
	// 106 的 open_record 為空，但頁名「2025/6~10」涵蓋 6～10 月。
	for _, m := range []int{6, 8, 10} {
		if got := r.resolveChallenge(2025, m, "LV.10"); got != 106 {
			t.Fatalf("2025/%d LV.10 = %d，預期多月關卡 106", m, got)
		}
	}
	if got := r.resolveChallenge(2025, 5, "LV.10"); got != 0 {
		t.Fatalf("2025/05 不在範圍內，應回 0，得到 %d", got)
	}
	if got := r.resolveChallenge(2025, 11, "LV.10"); got != 0 {
		t.Fatalf("2025/11 不在範圍內，應回 0，得到 %d", got)
	}
	// open_record 有值時仍以精確月份優先。
	if got := r.resolveChallenge(2025, 12, "LV.10"); got != 101 {
		t.Fatalf("2025/12 = %d，預期 101", got)
	}
}

func TestStagePageRange(t *testing.T) {
	cases := []struct {
		page       string
		start, end int
		ok         bool
	}{
		{"月月挑戰之夜長月 2025/6~10", 2025*12 + 6, 2025*12 + 10, true},
		{"跨年活動 2025/12~2026/1", 2025*12 + 12, 2026*12 + 1, true},
		{"月月挑戰之睦月 2025", 0, 0, false},
		{"2025/13~14", 0, 0, false},
		{"2025/10~6", 0, 0, false},
	}
	for _, c := range cases {
		start, end, ok := stagePageRange(c.page)
		if ok != c.ok || start != c.start || end != c.end {
			t.Errorf("stagePageRange(%q) = (%d,%d,%v)，預期 (%d,%d,%v)",
				c.page, start, end, ok, c.start, c.end, c.ok)
		}
	}
}
