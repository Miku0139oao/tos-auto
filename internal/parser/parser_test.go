package parser

import (
	"strings"
	"testing"
)

func TestFTSTokens(t *testing.T) {
	toks := FTSTokens("符石解放 ‧ 水")
	for _, want := range []string{"符", "符石", "石解", "解放", "水"} {
		if !strings.Contains(" "+toks+" ", " "+want+" ") {
			t.Errorf("FTSTokens(%q) 缺少 token %q，得到 %q", "符石解放 ‧ 水", want, toks)
		}
	}
	if strings.Contains(toks, "‧") || strings.Contains(toks, "·") {
		t.Errorf("分隔符不應成為 token，得到 %q", toks)
	}
}

func TestFTSTokensEnglishAndDigits(t *testing.T) {
	toks := FTSTokens("攻擊力 1.5 倍 中毒90%")
	for _, want := range []string{"中毒", "90"} {
		if !strings.Contains(" "+toks+" ", " "+want+" ") {
			t.Errorf("缺少 token %q，得到 %q", want, toks)
		}
	}
}

func TestFTSQuery(t *testing.T) {
	and, or := FTSQuery("減傷")
	if and == "" || or == "" {
		t.Fatalf("FTSQuery(減傷) 回傳空表達式")
	}
	if !strings.Contains(and, `"減傷"`) {
		t.Errorf("AND 表達式應含雙字 token 減傷：%s", and)
	}
	if !strings.Contains(and, " AND ") {
		t.Errorf("AND 表達式應以 AND 串接：%s", and)
	}
	// 兩個字的查詢只有一個強 token，OR 表達式即為該 token
	if or != `"減傷"` {
		t.Errorf("OR 表達式 = %s，期望 \"減傷\"", or)
	}
	// 長查詢的 OR 表達式應以 OR 串接多個雙字 token（不含單字）
	_, orLong := FTSQuery("首消水符石盾")
	if !strings.Contains(orLong, " OR ") {
		t.Errorf("長查詢 OR 表達式應以 OR 串接：%s", orLong)
	}
	if strings.Contains(orLong, `"首" `) || orLong == `"首"` {
		t.Errorf("OR 表達式不應含單字 token：%s", orLong)
	}
}

func TestFTSQueryEmpty(t *testing.T) {
	and, or := FTSQuery("   ，。  ")
	if and != "" || or != "" {
		t.Errorf("無可索引字元時應回傳空字串，得到 %q / %q", and, or)
	}
}

func TestNormalizeWikiText(t *testing.T) {
	cases := []struct{ in, want string }{
		{"{{初始CD|2}}", "2"},
		{"[[莫莉]]", "莫莉"},
		{"[[天界的門廊#涓滴堆積希望]]", "天界的門廊"},
		{"[[目標頁|顯示文字]]", "顯示文字"},
		{"'''粗體'''", "粗體"},
		{"a<br>b<br />c", "a\nb\nc"},
		{"{{A|水}}攻擊力 1.5 倍", "水攻擊力 1.5 倍"},
		{`<span style="color:red">紅</span>`, "紅"},
		{"[[File:x.png|thumb]]文字", "文字"},
		{"傷害 &amp; 回復", "傷害 & 回復"},
		{"&lt;br&gt;換行", "換行"},
	}
	for _, c := range cases {
		if got := NormalizeWikiText(c.in); got != c.want {
			t.Errorf("NormalizeWikiText(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestNormalizeWikiTextRealSkillText(t *testing.T) {
	in := "消除場上所有水符石才能對敵人造成攻擊傷害 (需要消除水符石及只計算首批消除的符石)"
	got := NormalizeWikiText(in)
	if !strings.Contains(got, "水符石") {
		t.Errorf("正規化後遺失內容：%q", got)
	}
}

func TestSplitParamsNested(t *testing.T) {
	parts := SplitParams("關卡數據|367|stage=2{{隨機}}|hp=1086570")
	want := []string{"關卡數據", "367", "stage=2{{隨機}}", "hp=1086570"}
	if len(parts) != len(want) {
		t.Fatalf("SplitParams 得到 %d 段：%q", len(parts), parts)
	}
	for i := range want {
		if parts[i] != want[i] {
			t.Errorf("第 %d 段 = %q，期望 %q", i, parts[i], want[i])
		}
	}
}
