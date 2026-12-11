package toolapi

import "testing"

func TestExpandQuery(t *testing.T) {
	cases := []struct {
		q    string
		want []string
	}{
		{"塗珠", []string{"塗珠", "轉化"}},
		{"拼圖盾", []string{"拼圖盾", "指定形狀盾"}},
		{"紅綠燈", []string{"紅綠燈", "起結有序"}},
		{"  ", nil},
		{"不存在的詞", []string{"不存在的詞"}},
	}
	for _, c := range cases {
		got := expandQuery(c.q)
		if len(got) != len(c.want) {
			t.Fatalf("expandQuery(%q) = %v，預期 %v", c.q, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("expandQuery(%q)[%d] = %q，預期 %q", c.q, i, got[i], c.want[i])
			}
		}
	}
}

func TestExpandTermsDedupes(t *testing.T) {
	got := expandTerms("塗珠", "轉化")
	want := []string{"塗珠", "轉化"}
	if len(got) != len(want) {
		t.Fatalf("expandTerms = %v，預期去重後 %v", got, want)
	}
}

// 2026-12 校準：加護／聖果／機制消耗／靈魂值／破壞輪／龍刻武裝的雙向統稱展開。
func TestExpandQueryCalibrationAliases(t *testing.T) {
	cases := []struct {
		q    string
		want []string
	}{
		{"加護珠", []string{"加護珠", "加護", "加護符石", "加護符石盾"}},
		{"加護符石", []string{"加護符石", "加護符石盾", "加護珠"}},
		{"加護符石盾", []string{"加護符石盾", "加護符石", "加護珠"}},
		{"毒蝕聖果", []string{"毒蝕聖果", "不朽聖果", "聖果"}},
		{"不朽聖果", []string{"不朽聖果", "毒蝕聖果", "聖果"}},
		{"聖果", []string{"聖果", "毒蝕聖果", "不朽聖果"}},
		{"兩相消耗", []string{"兩相消耗", "機制殺", "敵技減傷", "無視兩相消耗"}},
		{"機制殺", []string{"機制殺", "兩相消耗", "敵技減傷"}},
		{"敵技減傷", []string{"敵技減傷", "兩相消耗", "機制殺", "敵技減傷至 0"}},
		{"生命枯竭", []string{"生命枯竭", "靈魂值", "LP"}},
		{"靈魂值", []string{"靈魂值", "生命枯竭", "LP"}},
		{"破壞輪", []string{"破壞輪", "破壞輪圖示"}},
		{"破壞輪圖示", []string{"破壞輪圖示", "破壞輪"}},
		{"龍刻武裝", []string{"龍刻武裝", "武裝龍刻", "龍刻"}},
		{"武裝龍刻", []string{"武裝龍刻", "龍刻武裝", "龍刻"}},
		{"龍刻", []string{"龍刻", "龍刻武裝"}},
	}
	for _, c := range cases {
		got := expandQuery(c.q)
		if len(got) != len(c.want) {
			t.Fatalf("expandQuery(%q) = %v，預期 %v", c.q, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("expandQuery(%q)[%d] = %q，預期 %q", c.q, i, got[i], c.want[i])
			}
		}
	}
}
