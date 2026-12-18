package main

import (
	"strings"
	"testing"
	"time"

	"github.com/robfig/cron/v3"
)

func TestNewsSlotsSchedule(t *testing.T) {
	scheds := make([]cron.Schedule, len(newsSlots))
	labels := map[string]bool{}
	for i, s := range newsSlots {
		sc, err := cron.ParseStandard(s.Spec)
		if err != nil {
			t.Fatalf("newsSlots[%d] spec %q 無法解析：%v", i, s.Spec, err)
		}
		scheds[i] = sc
		if s.Label == "" || labels[s.Label] {
			t.Errorf("newsSlots[%d] label 空白或重複：%q", i, s.Label)
		}
		labels[s.Label] = true
	}

	// 以週一 00:00 起算一整週：共 25 次觸發。
	start := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC) // 週一
	end := start.Add(7 * 24 * time.Hour)
	var whens []string
	for _, sc := range scheds {
		for tm := sc.Next(start.Add(-time.Second)); tm.Before(end); tm = sc.Next(tm) {
			whens = append(whens, tm.Format("Mon 15:04"))
		}
	}
	if len(whens) != 25 {
		t.Errorf("每週觸發 %d 次，期望 25（%v）", len(whens), whens)
	}
	set := map[string]bool{}
	for _, w := range whens {
		set[w] = true
	}
	for _, want := range []string{
		"Thu 17:05",
		"Fri 18:05", "Fri 18:35", "Fri 19:05",
		"Mon 09:55", "Mon 11:50", "Mon 12:05", "Mon 13:05",
		"Mon 10:05", "Tue 10:05", "Wed 10:05", "Thu 10:05", "Fri 10:05",
		"Mon 15:05", "Fri 15:05",
		"Mon 21:05", "Sat 21:05", "Sun 21:05",
	} {
		if !set[want] {
			t.Errorf("缺少時段 %s（實際：%v）", want, whens)
		}
	}
	// 週末不排（除每日 21:05）。
	for _, w := range whens {
		if (strings.HasPrefix(w, "Sat ") || strings.HasPrefix(w, "Sun ")) && !strings.HasSuffix(w, " 21:05") {
			t.Errorf("週末不應有時段 %s", w)
		}
	}
	// 平日每天：10:05、15:05、21:05（週五另加 18:05/18:35/19:05、週一另加 4 個）。
	for _, day := range []string{"Mon", "Tue", "Wed", "Thu", "Fri"} {
		for _, hm := range []string{"10:05", "15:05", "21:05"} {
			if !set[day+" "+hm] {
				t.Errorf("平日缺少 %s %s", day, hm)
			}
		}
	}

	// registerNewsSlots：11 條全部註冊、錯誤 spec 回錯。
	c := cron.New()
	if err := registerNewsSlots(c, func(string) {}); err != nil {
		t.Fatalf("registerNewsSlots: %v", err)
	}
	if got := len(c.Entries()); got != len(newsSlots) {
		t.Errorf("註冊 %d 條，期望 %d", got, len(newsSlots))
	}

	// 說明文字包含所有時段摘要。
	desc := newsSlotsDescription()
	for _, want := range []string{"週四 17:05", "週五 18:05", "週一 09:55", "平日 10:05", "每日 21:05", "每週 25 次"} {
		if !strings.Contains(desc, want) {
			t.Errorf("newsSlotsDescription 缺少 %q：%s", want, desc)
		}
	}
}
