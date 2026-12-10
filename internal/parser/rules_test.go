package parser

import "testing"

func TestRuleSetExtract(t *testing.T) {
	rs := RuleSet{
		Static: []TagRule{
			{Tag: "fixed-board", Any: []string{"固定版面", "版面固定"}},
			{Tag: "explode", Any: []string{"引爆"}, Not: []string{"不可引爆"}},
			{Tag: "dual", All: []string{"水", "火"}},
		},
	}
	got := rs.Extract("將版面固定，並引爆所有木符石")
	want := []string{"fixed-board", "explode"}
	if len(got) != len(want) {
		t.Fatalf("Extract = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("第 %d 個標籤 = %q，期望 %q", i, got[i], want[i])
		}
	}
	if out := rs.Extract("不可引爆符石"); len(out) != 0 {
		t.Errorf("Not 條件失效：%v", out)
	}
	if out := rs.Extract("水與火的洗禮"); len(out) != 1 || out[0] != "dual" {
		t.Errorf("All 條件：%v", out)
	}
}

// 空白與引號不應影響規則比對（官方卡面常寫成 無視「拼圖盾」）。
func TestRuleMatchNormalizesSpacesAndQuotes(t *testing.T) {
	tags := ActiveSkillRules.Extract("無視「拼圖盾」及 無視 三屬盾")
	found := map[string]bool{}
	for _, tg := range tags {
		found[tg] = true
	}
	for _, want := range []string{"ignore-puzzle-shield", "ignore-three-attr-shield"} {
		if !found[want] {
			t.Errorf("缺少標籤 %q，得到 %v", want, tags)
		}
	}
}

func TestIgnoreShieldSlugs(t *testing.T) {
	tags := ActiveSkillRules.Extract("無視拼圖盾及無視三屬盾，並無視減傷抗性")
	found := map[string]bool{}
	for _, tg := range tags {
		found[tg] = true
	}
	for _, want := range []string{"ignore-puzzle-shield", "ignore-three-attr-shield", "ignore-damage-reduction-resistance"} {
		if !found[want] {
			t.Errorf("缺少標籤 %q，得到 %v", want, tags)
		}
	}
	if found["ignore-five-attr-shield"] {
		t.Errorf("不應命中五屬盾：%v", tags)
	}
}

// 解盾計數器引用的卡片標籤都必須有定義（避免 counters 指向不存在的 slug）。
func TestCounterCardTagsDefined(t *testing.T) {
	defs := map[string]bool{}
	for _, d := range CardTagDefs {
		defs[d.Slug] = true
	}
	for _, f := range EnemyFamilies {
		for _, c := range f.Counters {
			if c.Type == "card_tag" && !defs[c.Value] {
				t.Errorf("家族 %s 的 counter %q 沒有 CardTagDefs 定義", f.Slug, c.Value)
			}
		}
	}
}

// 所有靜態規則產出的 slug 都應有中文定義（CLI 顯示用）。
func TestRuleSlugsDefined(t *testing.T) {
	defs := map[string]bool{}
	for _, d := range CardTagDefs {
		defs[d.Slug] = true
	}
	for _, rs := range []RuleSet{ActiveSkillRules, LeaderSkillRules} {
		for _, r := range rs.Static {
			if !defs[r.Tag] {
				t.Errorf("規則 slug %q 缺少 CardTagDefs 定義", r.Tag)
			}
		}
	}
}

// 複合否定條件：敵人減攻／降血不應被誤判為我方增攻。
func TestRuleNegativeContexts(t *testing.T) {
	has := func(tags []string, slug string) bool {
		for _, tg := range tags {
			if tg == slug {
				return true
			}
		}
		return false
	}
	positives := []struct {
		text string
		rs   RuleSet
		want string
	}{
		{"使敵人所受傷害增加 2 倍", ActiveSkillRules, "enemy-vulnerability"},
		{"受到的傷害提升 3 倍", LeaderSkillRules, "self-incoming-damage-up"},
	}
	for _, c := range positives {
		if tags := c.rs.Extract(c.text); !has(tags, c.want) {
			t.Errorf("Extract(%q) = %v，缺少 %q", c.text, tags, c.want)
		}
	}
	negatives := []struct {
		text string
		rs   RuleSet
		slug string
	}{
		{"敵人攻擊力減少 50%", ActiveSkillRules, "damage-up"},
		{"自身攻擊力越低，攻擊力越高", ActiveSkillRules, "damage-up"},
		{"我方生命力減至 1", ActiveSkillRules, "hp-up"},
		{"我方回復力變 0", ActiveSkillRules, "recovery-up"},
		{"使敵人所受傷害增加 2 倍", LeaderSkillRules, "self-incoming-damage-up"},
	}
	for _, c := range negatives {
		if tags := c.rs.Extract(c.text); has(tags, c.slug) {
			t.Errorf("Extract(%q) = %v，不應含 %q", c.text, tags, c.slug)
		}
	}
}

func TestDetectFamiliesRegression(t *testing.T) {
	has := func(tags []string, slug string) bool {
		for _, tg := range tags {
			if tg == slug {
				return true
			}
		}
		return false
	}
	// 反首消／反全消是反向機制，不應判成首消盾或屬性符石盾。
	tags := DetectFamilies("反首消水符石盾", "", "")
	if !has(tags, "reverse-first-clear") {
		t.Errorf("反首消水符石盾 = %v，缺少 reverse-first-clear", tags)
	}
	for _, bad := range []string{"first-clear-all-shield", "attr-rune-shield"} {
		if has(tags, bad) {
			t.Errorf("反首消水符石盾 = %v，不應含 %q", tags, bad)
		}
	}
	// Anti 關鍵字：拼圖／追擊不應誤判為攻擊次數盾。
	if tags := DetectFamilies("拼圖擊盾", "", ""); has(tags, "attack-count-shield") {
		t.Errorf("拼圖擊盾 = %v，不應含 attack-count-shield", tags)
	}
	if tags := DetectFamilies("隨機3~5Combo追擊盾", "", ""); has(tags, "attack-count-shield") || !has(tags, "combo-shield") {
		t.Errorf("隨機Combo追擊盾 = %v", tags)
	}
	// 強化三屬盾＝強化盾＋三屬盾，兩家族都要命中。
	tags = DetectFamilies("強化三屬盾", "", "")
	for _, want := range []string{"enhanced-shield", "spec-attr-shield"} {
		if !has(tags, want) {
			t.Errorf("強化三屬盾 = %v，缺少 %q", tags, want)
		}
	}
}

func TestDetectFamilies(t *testing.T) {
	cases := []struct {
		name, link string
		want       []string
	}{
		{"中毒", "", []string{"poison"}},
		{"首消水符石盾", "屬性符石盾", []string{"first-clear-all-shield", "attr-rune-shield"}},
		{"拼圖盾", "拼圖盾", []string{"puzzle-shield"}},
		{"技能封鎖", "技能封鎖", []string{"skill-lock"}},
		{"三屬盾", "三屬盾", []string{"spec-attr-shield"}},
		{"隨機3~5Combo追擊盾", "", []string{"combo-shield"}},
		{"越攻越強", "", []string{"scaling-attack"}},
		{"敵人技能/123", "", nil}, // 轉引 link 不帶家族語意
	}
	for _, c := range cases {
		got := DetectFamilies(c.name, c.link, "")
		for _, want := range c.want {
			found := false
			for _, g := range got {
				if g == want {
					found = true
				}
			}
			if !found {
				t.Errorf("DetectFamilies(%q,%q) = %v，缺少 %q", c.name, c.link, got, want)
			}
		}
		if c.want == nil && len(got) != 0 {
			t.Errorf("DetectFamilies(%q) = %v，期望空", c.name, got)
		}
	}
}

// 效果文字只在 name/link 都無法判定時作為退路。
func TestDetectFamiliesEffectFallback(t *testing.T) {
	got := DetectFamilies("某攻擊強化", "", "敵人會令全隊中毒，每回合扣除生命力")
	found := false
	for _, g := range got {
		if g == "poison" {
			found = true
		}
	}
	if !found {
		t.Errorf("效果退路未命中中毒：%v", got)
	}
}

func TestEnemySkillRules(t *testing.T) {
	tags := EnemySkillRules.Extract("此傷害無視所有減傷及意志技能")
	found := map[string]bool{}
	for _, tg := range tags {
		found[tg] = true
	}
	if !found["enemy-ignores-reduction"] || !found["enemy-ignores-undying"] {
		t.Errorf("敵技機制旗標 = %v", tags)
	}
}
