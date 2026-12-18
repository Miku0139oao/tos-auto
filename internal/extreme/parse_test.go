package extreme

import (
	"fmt"
	"testing"
)

func TestParseTabLabel(t *testing.T) {
	cases := []struct {
		label string
		year  int
		month int
		level string
	}{
		{"2026/12月LV10", 2026, 12, "LV.10"},
		{"2025/12月EX.1", 2025, 12, "Extra 1"},
		{"2024/08月EX1", 2024, 8, "Extra 1"},
		{"2025/09月EX.1", 2025, 9, "Extra 1"},
		{"11月隊員出場", 0, 11, ""},
		{"12月-EX.1", 0, 12, "Extra 1"},
		{"2023年LV10統計", 2023, 0, "LV.10"},
		{"Extra 1", 0, 0, "Extra 1"},
		{"12月-LV10", 0, 12, "LV.10"},
		{"隊員出場統計", 0, 0, ""},
	}
	for _, c := range cases {
		y, m, lv := ParseTabLabel(c.label)
		if y != c.year || m != c.month || lv != c.level {
			t.Errorf("ParseTabLabel(%q) = (%d,%d,%q)，預期 (%d,%d,%q)",
				c.label, y, m, lv, c.year, c.month, c.level)
		}
	}
}

func TestParseTitleHintsChallengeLevels(t *testing.T) {
	h := ParseTitleHints("【討論】#67 2026/十二月挑戰任務(師走月) LV.10 /Ex.1 通關隊長彙整")
	if !h.IsChallenge {
		t.Fatal("應判定為挑戰任務")
	}
	if h.Year != 2026 || h.Month != 12 {
		t.Fatalf("年月 = %d/%d，預期 2026/12", h.Year, h.Month)
	}
	if !h.HasLevel("LV.10") || !h.HasLevel("Extra 1") {
		t.Fatalf("難度 = %v，應同時含 LV.10 與 Extra 1", h.Levels)
	}
}

func TestParseTitleHintsExtraSpelledOut(t *testing.T) {
	h := ParseTitleHints("#12 2026/10月挑戰任務 Extra 1 通關隊長彙整")
	if !h.HasLevel("Extra 1") {
		t.Fatalf("難度 = %v，應含 Extra 1", h.Levels)
	}
}

func TestParseTitleHintsYearOnly(t *testing.T) {
	h := ParseTitleHints("#46 2023年挑戰任務 LV.10 通關隊長彙整")
	if h.Year != 2023 || h.Month != 0 {
		t.Fatalf("年月 = %d/%d，預期 2023/0（整年彙總）", h.Year, h.Month)
	}
	if h.IsChallenge == false || !h.HasLevel("LV.10") {
		t.Fatalf("線索 = %+v，應為挑戰任務且含 LV.10", h)
	}
}

func TestMatchTabThreadTieBreakNewest(t *testing.T) {
	mk := func(id int64) *threadCtx {
		title := fmt.Sprintf("#%d 挑戰任務 LV.10「皮耶勇酷雞」", id)
		return &threadCtx{Info: &ThreadInfo{ID: id, Title: title}, Hints: ParseTitleHints(title)}
	}
	a, b := mk(1), mk(2)
	// 分頁名只含頭目名、無年月 → 兩串同分；同分固定取編號較新者，
	// 與切片順序無關，避免重匯時對位漂移。
	if got := matchTabThread("皮耶勇酷雞", []*threadCtx{a, b}); got == nil || got.Info.ID != 2 {
		t.Fatalf("同分（舊,新）應取較新串，得到 %+v", got)
	}
	if got := matchTabThread("皮耶勇酷雞", []*threadCtx{b, a}); got == nil || got.Info.ID != 2 {
		t.Fatalf("同分（新,舊）應取較新串，得到 %+v", got)
	}
}

func TestMatchTabThreadUsesYearAndLevel(t *testing.T) {
	mk := func(id int64, title string) *threadCtx {
		return &threadCtx{Info: &ThreadInfo{ID: id, Title: title}, Hints: ParseTitleHints(title)}
	}
	threads := []*threadCtx{
		mk(1, "#1 2025/12月挑戰任務 LV.10 通關隊長彙整"),
		mk(2, "#2 2025/12月挑戰任務 Ex.1 通關隊長彙整"),
		mk(3, "#3 2026/10月挑戰任務 LV.10 /Ex.1 通關隊長彙整"),
	}
	if got := matchTabThread("2025/12月EX.1", threads); got == nil || got.Info.ID != 2 {
		t.Fatalf("2025/12月EX.1 應對到 Extra 串 #2，得到 %+v", got)
	}
	if got := matchTabThread("2025/12月LV10", threads); got == nil || got.Info.ID != 1 {
		t.Fatalf("2025/12月LV10 應對到 LV.10 串 #1，得到 %+v", got)
	}
	if got := matchTabThread("2026/10月EX.1", threads); got == nil || got.Info.ID != 3 {
		t.Fatalf("2026/10月EX.1 應對到 2026 串 #3，得到 %+v", got)
	}
}

func TestParseThreadID(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"732370", 732370, true},
		{" https://forum.gamer.com.tw/C.php?bsn=23805&snA=732370 ", 732370, true},
		{"0", 0, false},
		{"-5", 0, false},
		{"", 0, false},
		{"abc", 0, false},
	}
	for _, c := range cases {
		id, err := ParseThreadID(c.in)
		if (err == nil) != c.ok || (c.ok && id != c.want) {
			t.Errorf("ParseThreadID(%q) = (%d, %v)，預期 (%d, ok=%v)", c.in, id, err, c.want, c.ok)
		}
	}
}
