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
