package wiki

import (
	"strings"
	"testing"
)

func TestParseFirstTemplate(t *testing.T) {
	src := `{{召喚獸
|{{{1|}}}
|name = 莫莉
|attr = 水
|rare = 2
|skill = 符石解放 ‧ 水
}}`
	tp := ParseFirstTemplate(src)
	if tp == nil {
		t.Fatal("ParseFirstTemplate 回傳 nil")
	}
	if tp.Name != "召喚獸" {
		t.Errorf("Name = %q，期望 召喚獸", tp.Name)
	}
	if got := tp.Get("name"); got != "莫莉" {
		t.Errorf("Get(name) = %q，期望 莫莉", got)
	}
	if got := tp.Get("skill"); got != "符石解放 ‧ 水" {
		t.Errorf("Get(skill) = %q", got)
	}
	if got := tp.Get("missing"); got != "" {
		t.Errorf("不存在的參數應為空字串，得到 %q", got)
	}
	if pos := tp.Positional(); len(pos) != 1 || pos[0] != "{{{1|}}}" {
		t.Errorf("Positional = %q", pos)
	}
}

func TestParseTemplateNestedValue(t *testing.T) {
	src := `{{關卡數據|367|stage=2{{隨機}}|turn=2{{初始CD|2}}|hp=1086570}}`
	tp := ParseFirstTemplate(src)
	if tp == nil {
		t.Fatal("nil")
	}
	if got := tp.Get("stage"); got != "2{{隨機}}" {
		t.Errorf("stage = %q，期望 2{{隨機}}", got)
	}
	if got := tp.Get("turn"); got != "2{{初始CD|2}}" {
		t.Errorf("turn = %q", got)
	}
	if pos := tp.Positional(); len(pos) != 1 || pos[0] != "367" {
		t.Errorf("Positional = %q，期望 [367]", pos)
	}
}

func TestFindTemplatesNamed(t *testing.T) {
	src := `{{地下城信息|sta=50|battle=7}}
{{關卡數據|1|stage=1}}
{{關卡數據|2|stage=2}}
{{通關獎勵}}`
	got := FindTemplatesNamed(src, "關卡數據")
	if len(got) != 2 {
		t.Fatalf("找到 %d 個關卡數據，期望 2", len(got))
	}
	if got[0].Positional()[0] != "1" || got[1].Positional()[0] != "2" {
		t.Errorf("模板內容錯位：%q / %q", got[0].Positional(), got[1].Positional())
	}
}

func TestStripComments(t *testing.T) {
	in := "a<!-- 註解 -->b<!--多行\n註解-->c"
	if got := StripComments(in); got != "abc" {
		t.Errorf("StripComments = %q，期望 abc", got)
	}
}

func TestStripNoInclude(t *testing.T) {
	in := "{{敵人技能|id=909}}<noinclude>[[Category:X]]</noinclude>"
	got := StripNoInclude(in)
	if strings.Contains(got, "noinclude") || strings.Contains(got, "Category") {
		t.Errorf("StripNoInclude 未清除：%q", got)
	}
	if !strings.Contains(got, "{{敵人技能") {
		t.Errorf("StripNoInclude 誤刪主體：%q", got)
	}
}
