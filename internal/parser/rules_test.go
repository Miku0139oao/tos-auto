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
		// 首消系是獨立家族；attr-rune-shield 不得再吃掉首消寫法（含 link 家族頁）。
		{"首消水符石盾", "屬性符石盾", []string{"first-clear-all-shield"}},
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

func tagSet(tags []string) map[string]bool {
	m := make(map[string]bool, len(tags))
	for _, t := range tags {
		m[t] = true
	}
	return m
}

// 官方卡面把同一個動詞套在一串項目上；清單展開必須讓每個項目都能命中，
// 且不得跨句（句號／換行／版面分隔符）誤配。
func TestRuleListExpansion(t *testing.T) {
	// 真實卡面（角之幻象）：解除技能封鎖＋以亢奮取代五種狀態。
	text := "◆ 隊伍成員\n▍解除「技能封鎖」狀態\n" +
		"▍以「亢奮」狀態取代「疲憊」，「休眠」，「風壓」，「麻痺」及「沉默」狀態\n" +
		"◆ 此技能無視「休眠」，「風壓」，「沉默」及「技能封鎖」狀態"
	got := tagSet(ActiveSkillRules.Extract(text))
	for _, want := range []string{
		"unlock", "fatigue-remove", "sleep-remove", "wind-pressure-remove",
		"paralysis-remove", "silence-remove",
	} {
		if !got[want] {
			t.Errorf("清單解除缺少 %q：%v", want, got)
		}
	}

	// 「無視⓵…⓶…」與「，」「及」混用的清單。
	ignoreText := "▶隊伍成員無視十字限盾，T字限盾及L字限盾\n" +
		"▶全隊無視⓵二屬盾、三屬盾、四屬盾、五屬盾⓶全消盾"
	got = tagSet(ActiveSkillRules.Extract(ignoreText))
	for _, want := range []string{
		"ignore-cross-shield", "ignore-l-shield", "ignore-t-shield",
		"ignore-two-attr-shield", "ignore-three-attr-shield",
		"ignore-four-attr-shield", "ignore-five-attr-shield",
		"ignore-full-first-clear-shield",
	} {
		if !got[want] {
			t.Errorf("清單展開缺少 %q：%v", want, got)
		}
	}

	// 跨句不得展開：下一句的「敵人」不能讓上一句的無視清單續接。
	if tags := tagSet(ActiveSkillRules.Extract("無視防禦力。敵人受到傷害增加")); tags["enemy-vulnerability"] != true {
		t.Errorf("原句規則失效：%v", tags)
	}
}

// 2024+ 卡面常見「增加 10 連擊 (Ex. Combo)」把數字夾在中間。
func TestAddExComboModernWording(t *testing.T) {
	positives := []string{
		"每消除 1 組符石\n⇒ 額外計算多 1 連擊 (Ex. Combo)\n⇒ 最多可額外增加 10 連擊 (Ex. Combo)",
		"連擊 (Ex. Combo) 數目增加 3",
		"最多可額外增加 30 個 Ex. Combo",
		"增加 3 連擊 (Combo、Ex. Combo)",
		"每 2 組符石\n⇒ 增加 1 連擊 (Ex. Combo)",
	}
	for _, text := range positives {
		if !tagSet(ActiveSkillRules.Extract(text))["add-ex-combo"] {
			t.Errorf("Extract(%q) 缺少 add-ex-combo", text)
		}
	}
	// 只是提到 Ex. Combo 門檻，不是增加 Ex.Combo 數。
	negatives := []string{
		"達至 ≥6 連擊 (Combo 或 Ex. Combo) 時\n⇒ 全隊攻擊力額外 2 倍",
		"下回合追加上回合的 Ex. Combo 數目",
	}
	for _, text := range negatives {
		if tagSet(ActiveSkillRules.Extract(text))["add-ex-combo"] {
			t.Errorf("Extract(%q) 不應命中 add-ex-combo", text)
		}
	}
}

// 現代無視寫法（限盾、粒數盾、連擊護盾、禁咒、法印、減傷抗性、代價、起結有序…）。
func TestModernIgnoreWordings(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"自身無視十字限盾，T字限盾及L字限盾", []string{"ignore-cross-shield", "ignore-t-shield", "ignore-l-shield"}},
		{"人類及機械族成員無視首消粒數盾", []string{"ignore-number-shield"}},
		{"全隊無視連擊護盾", []string{"ignore-attack-count-shield"}},
		{"隊伍成員無視反首消符石盾及符石連擊零化", []string{"ignore-reverse-first-clear-shield", "ignore-chase-zero"}},
		{"無視全版消除盾及全消盾", []string{"ignore-first-clear-full-board-shield", "ignore-full-first-clear-shield"}},
		{"無視首消組數屬性符石盾", []string{"ignore-first-clear-group-attr-shield"}},
		{"無視首消相同種類盾及首消不同種類盾", []string{"ignore-first-clear-same-type-shield", "ignore-first-clear-different-type-shield"}},
		{"隊伍成員無視符石禁咒", []string{"ignore-rune-ban"}},
		{"自身無視指定連擊法印", []string{"ignore-combo-seal"}},
		{"無視指定減傷抗性敵技及減傷狀態", []string{"ignore-damage-reduction-resistance"}},
		{"此技能無視開技消耗代價", []string{"ignore-skill-hp-cost"}},
		{"傷害無視起結有序", []string{"ignore-start-end"}},
		{"神族成員無視%防禦盾", []string{"ignore-percent-shield"}},
		{"此傷害無視加乘及敵人技能", []string{"ignore-multiplier-and-enemy-skill"}},
		{"此傷害無視防禦力及強化突破敵技", []string{"ignore-enhanced-shield", "ignore-enhanced-break"}},
	}
	for _, c := range cases {
		got := tagSet(ActiveSkillRules.Extract(c.text))
		for _, want := range c.want {
			if !got[want] {
				t.Errorf("Extract(%q) 缺少 %q（得到 %v）", c.text, want, got)
			}
		}
	}
}

// 現代解除／還原寫法。
func TestModernDispelRestoreWordings(t *testing.T) {
	cases := []struct{ text, want string }{
		{"將場上的符石變回原始模樣", "restore-board"},
		{"還原所有碎裂的位置", "crack-restore"},
		{"解除碎裂", "crack-restore"},
		{"將黑白符石變回原來色調", "blackwhite-restore"},
		{"解除「亡命爆擊」", "selfdestruct-remove"},
		{"解除「連環光牢」", "light-prison-remove"},
		{"解除「結界地型」", "barrier-remove"},
		{"解除「幽閉空間」", "confined-remove"},
		{"敵方全體中毒，每回合將受到自身攻擊力的傷害", "poison-enemy"},
		{"自身額外追打五屬攻擊各 1 次", "extra-hit-five"},
	}
	for _, c := range cases {
		if !tagSet(ActiveSkillRules.Extract(c.text))[c.want] {
			t.Errorf("Extract(%q) 缺少 %q", c.text, c.want)
		}
	}
}

// 敵技家族：新家族命中與 Anti 反例（皆取自 data/tos.db 真實名稱）。
func TestDetectFamiliesModern(t *testing.T) {
	cases := []struct {
		name, link, effect string
		want, not          []string
	}{
		{"召喚小怪 ‧ 2秒轉珠", "", "", []string{"summon-minion"}, nil},
		{"召喚師即死", "", "", nil, []string{"summon-minion"}},
		{"首消≥10組屬性符石盾", "", "", []string{"first-clear-group-attr-shield"}, []string{"attr-rune-shield"}},
		{"首消≥4組屬性符石盾", "", "", []string{"first-clear-group-attr-shield"}, []string{"attr-rune-shield", "number-shield"}},
		{"首消≥3組5顆十字盾", "", "", []string{"letter-shape-shield"}, []string{"number-shield"}},
		{"首消17顆符石盾", "", "", []string{"number-shield"}, nil},
		{"首消隨機11~15符石追擊盾", "", "", []string{"number-shield"}, nil},
		{"首消水符石盾", "", "", []string{"first-clear-all-shield"}, []string{"attr-rune-shield"}},
		{"首消不同種類盾【5Combo】", "", "達成首消「指定連擊」條件\n⇒ 才會對敵人造成傷害", []string{"first-clear-different-type-shield"}, []string{"combo-attack"}},
		{"首消相同種類盾【2Combo】", "", "達成首消「指定連擊」條件", []string{"first-clear-same-type-shield"}, []string{"combo-attack"}},
		{"20%盾", "", "", []string{"percent-shield"}, []string{"family-defense"}},
		{"【防禦盾 20%】", "", "", []string{"percent-shield"}, []string{"family-defense"}},
		{"暗屬防禦盾95%", "", "", []string{"family-defense"}, []string{"percent-shield"}},
		{"始終盾-左上右下", "", "", []string{"start-end-shield"}, nil},
		{"全版消除盾", "", "", []string{"first-clear-full-board-shield"}, nil},
		{"首消多種減傷盾20%", "", "", []string{"damage-reduction-resistance"}, nil},
		{"轉珠技無效", "", "", []string{"convert-skill-nullify"}, nil},
		{"封界石陣【1x6格】1回", "", "", []string{"seal-stone-array"}, nil},
		{"攻後⏵第1個成員頭像附加⏵【魂暈狀態】", "", "", []string{"soul-stun"}, nil},
		{"脈流 - 發動技能成員屬性", "", "", []string{"mana-pulse"}, nil},
		{"消除【正方 3x3】+ 1 重「靈罩」", "", "", []string{"spirit-shield"}, nil},
		{"【能力點代價 - 回復 250 點】", "", "", []string{"ability-point-cost"}, nil},
		{"技能霜禁1次", "", "", []string{"skill-count-limit"}, nil},
		{"符石護盾【水】90粒", "", "", []string{"accumulated-rune-barrier"}, nil},
		{"隱身 ‧ 隱攻封鎖 ‧ 4回", "", "", []string{"stealth"}, nil},
	}
	for _, c := range cases {
		got := tagSet(DetectFamilies(c.name, c.link, c.effect))
		for _, want := range c.want {
			if !got[want] {
				t.Errorf("DetectFamilies(%q) = %v，缺少 %q", c.name, got, want)
			}
		}
		for _, bad := range c.not {
			if got[bad] {
				t.Errorf("DetectFamilies(%q) = %v，不應含 %q", c.name, got, bad)
			}
		}
	}
}

// 2026-12 校準：加護符石製造、敵技減傷至 0、無視聖果、機制消耗與反饋分離、新家族與舊家族修補。
func TestDetectFamiliesCalibration(t *testing.T) {
	cases := []struct {
		name, link, effect string
		want, not          []string
	}{
		{"進場&每回⏵水符石加護", "", "", []string{"blessing-rune-shield"}, nil},
		{"進場&每回⏵1顆加護", "", "", []string{"blessing-rune-shield"}, nil},
		{"增加護盾", "", "", nil, []string{"blessing-rune-shield"}},
		{"大魔女的加護", "", "", nil, []string{"blessing-rune-shield"}},
		{"毒蝕聖果【≥1個】", "", "", []string{"holy-fruit-shield"}, nil},
		{"不朽聖果【≥4個】", "", "", []string{"holy-fruit-shield"}, nil},
		{"聖果凝實【光】(3x3)", "", "", []string{"holy-fruit-shield"}, nil},
		{"毒果凝實【木】(3x3)", "", "", []string{"holy-fruit-shield"}, nil},
		{"兩相消耗100%", "", "", []string{"two-phase-consume"}, []string{"feedback-damage"}},
		{"敵攻⏵消耗100%", "", "", []string{"two-phase-consume"}, nil},
		{"兩相消耗100% ‧ 封王核心(封閉)︰本體0血時⇒張開核心 ‧ 封王核心(張開)︰首消≥9組屬性符石盾", "", "", []string{"two-phase-consume", "first-clear-group-attr-shield"}, []string{"feedback-damage"}},
		{"首消暗傷害化血-反饋100%", "", "", []string{"feedback-damage"}, []string{"two-phase-consume"}},
		{"50擊盾 ‧ 受傷連續反饋200% ‧ 無法控制", "", "", []string{"feedback-damage"}, nil},
		{"生命枯竭【靈魂值】", "", "", []string{"life-drain-lp"}, nil},
		{"生命枯竭", "", "", []string{"life-drain-lp"}, nil},
		{"靈魂值【火成員/每個1000點】", "", "", []string{"life-drain-lp"}, nil},
		{"破壞輪100%", "", "", []string{"destruction-wheel"}, nil},
		{"10步限制", "", "", []string{"step-limit"}, nil},
		{"轉珠技無效 ‧ 9格黑洞 ‧ 90步限制 ‧ 每回⇒轉化：暗心各3顆-其餘各6顆", "", "", []string{"step-limit", "convert-skill-nullify", "hazard"}, nil},
		{"温律臨界(35-65°C)【進埸50°C‧1粒水⏷減2°C‧1粒火⏶升2°C】", "", "", []string{"temperature-critical"}, nil},
		{"【十】形之詛咒10% ‧ 生命禁咒", "", "", []string{"shape-curse", "hp-cost-skill"}, nil},
		{"空間震 50%", "", "", []string{"space-quake"}, nil},
		{"心動臨界", "", "", []string{"heart-throbbing-threshold"}, nil},
		// 舊家族修補
		{"首消 ≥1 組 ≥5 粒【T】字盾", "", "", []string{"letter-shape-shield"}, nil},
		{"首消 ≥1 組 ≥5 粒【十】字盾", "", "", []string{"letter-shape-shield"}, nil},
		{"進場⏵回復 250 點能力點", "", "", []string{"ability-point-cost"}, nil},
		{"暗屬防禦盾95%", "", "", []string{"family-defense"}, []string{"percent-shield"}},
	}
	for _, c := range cases {
		got := tagSet(DetectFamilies(c.name, c.link, c.effect))
		for _, want := range c.want {
			if !got[want] {
				t.Errorf("DetectFamilies(%q) = %v，缺少 %q", c.name, got, want)
			}
		}
		for _, bad := range c.not {
			if got[bad] {
				t.Errorf("DetectFamilies(%q) = %v，不應含 %q", c.name, got, bad)
			}
		}
	}
}

// 加護符石製造只認製造動詞，被動偵測條件與無關字串不得誤中。
func TestBlessingRuneCreate(t *testing.T) {
	positives := []string{
		"將心符石添加為「加護」符石",
		"直行掉落「加護」符石",
		"將最頂 1 橫行的符石 ⇒ 添加為「加護符石」",
		"掉落的木符石添加為「加護」符石",
		"轉化為火魔族強化符石「加護」符石",
		"將木及暗符石添加為 ⇒「人族加護符石」",
	}
	for _, text := range positives {
		if !tagSet(ActiveSkillRules.Extract(text))["blessing-rune-create"] {
			t.Errorf("Extract(%q) 缺少 blessing-rune-create", text)
		}
	}
	negatives := []string{
		"場上每新增 1 粒加護符石 ⇒ 回復 20,000 點護盾",
		"場上有「加護符石」⇒ 我方所受傷害減少 20%",
		"每首批消除 1 粒「加護符石」",
		"每消除 1 粒【唯美白紗】成員屬性符石或「加護」符石",
		"以回血溢出值的 1.5% 增加護盾",
		"大魔女的加護",
		"消除「加護」符石",
	}
	for _, text := range negatives {
		if tagSet(ActiveSkillRules.Extract(text))["blessing-rune-create"] {
			t.Errorf("Extract(%q) 不應命中 blessing-rune-create", text)
		}
	}
}

// 敵技減傷至 0 與強減傷是不同機制；無視聖果敵技為隊伍技專屬寫法。
func TestEnemySkillDamageZeroAndHolyFruit(t *testing.T) {
	got := tagSet(ActiveSkillRules.Extract("獲得「敵技減傷」至 0"))
	if !got["enemy-skill-dmg-zero"] {
		t.Errorf("Extract(敵技減傷至0) 缺少 enemy-skill-dmg-zero：%v", got)
	}
	if tagSet(ActiveSkillRules.Extract("獲得「強減傷」至 0"))["enemy-skill-dmg-zero"] {
		t.Errorf("強減傷不應命中 enemy-skill-dmg-zero")
	}

	fruit := tagSet(TeamSkillTags("◆ 全隊無視「不朽聖果」及「毒蝕聖果」敵技"))
	if !fruit["ignore-holy-fruit"] {
		t.Errorf("TeamSkillTags(無視聖果) 缺少 ignore-holy-fruit：%v", fruit)
	}
	for _, text := range []string{
		"場上有 ≥1 個「不朽聖果」 ⇒ 才能對敵人造成傷害",
		"「金穗聖果」≥1 ⇒ 回合結束時，回復 1000 億點生命力",
	} {
		if tagSet(ActiveSkillRules.Extract(text))["ignore-holy-fruit"] {
			t.Errorf("Extract(%q) 不應命中 ignore-holy-fruit", text)
		}
	}
}

// TeamSkillTags 同時涵蓋主動式解盾與隊長式生存／Combo 語彙。
func TestTeamSkillTags(t *testing.T) {
	desc := "◆「主角」系列角色的回復力基值提升\n⇒ 最大 1.5 倍"
	got := tagSet(TeamSkillTags(desc))
	if !got["recovery-up"] {
		t.Errorf("TeamSkillTags(%q) = %v，缺少 recovery-up", desc, got)
	}

	desc = "▶隊伍成員無視「十字限盾」及「T字限盾」\n▶回合結束時⇒回復生命力"
	got = tagSet(TeamSkillTags(desc))
	for _, want := range []string{"ignore-cross-shield", "ignore-t-shield", "heal"} {
		if !got[want] {
			t.Errorf("TeamSkillTags(%q) = %v，缺少 %q", desc, got, want)
		}
	}

	// 隊伍技能原文常以 ◆▍▶ 分隔，清單不得跨段展開成不存在的片語。
	if tags := TeamSkillTags("◆ 全隊攻擊力 2 倍\n◆ 消除所有符石"); tagSet(tags)["unlock"] {
		t.Errorf("不應命中 unlock：%v", tags)
	}
	if tags := TeamSkillTags("   "); tags != nil {
		t.Errorf("空白 desc 應回傳 nil，得到 %v", tags)
	}
}

func TestUserFeedbackMechanicsAndRules(t *testing.T) {
	// 1) 迷惑符石歸類於移形換影 (illusion)，並由「無視／解除／不受移形換影」應對
	if got := DetectFamilies("迷惑符石", "", "將水符石偽裝成火符石；無法看透符石的本質"); len(got) == 0 || got[0] != "illusion" {
		t.Errorf("DetectFamilies(迷惑符石) = %v，預期 illusion", got)
	}
	for _, effect := range []string{
		"解除「移形換影」狀態，同時無視移形換影",
		"1 回合內不受「移形換影」技能影響",
		"無視「移形換影」",
	} {
		if !tagSet(ActiveSkillRules.Extract(effect))["ignore-shadow-shift"] {
			t.Errorf("ActiveSkillRules.Extract(%q) 缺少 ignore-shadow-shift", effect)
		}
	}

	// 2) 敵方改變 CD (CD1–CD9 / 首次攻擊變為 CD N) vs 玩家技能 CD+N 區分
	if got := DetectFamilies("CD1", "", "敵人首次攻擊變為 CD 1。"); len(got) == 0 || got[0] != "enemy-cd-change" {
		t.Errorf("DetectFamilies(CD1) = %v，預期 enemy-cd-change", got)
	}
	if got := DetectFamilies("CD9", "", "敵人首次攻擊變為 CD 9。"); len(got) == 0 || got[0] != "enemy-cd-change" {
		t.Errorf("DetectFamilies(CD9) = %v，預期 enemy-cd-change", got)
	}
	if got := DetectFamilies("技能回復", "", "進場⏵CD+5"); len(got) == 0 || got[0] != "cd-increase" {
		t.Errorf("DetectFamilies(進場 CD+5) = %v，預期 cd-increase", got)
	}
	for _, effect := range []string{
		"使敵人行動 CD + 2",
		"延遲所有敵人行動 1 回合",
		"目標行動CD+3",
	} {
		if !tagSet(ActiveSkillRules.Extract(effect))["delay"] {
			t.Errorf("ActiveSkillRules.Extract(%q) 缺少 delay", effect)
		}
	}

	// 3) damage-up / hp-up / recovery-up 不應被一般「對敵人…」文字誤排除，仍排除真正負向敵技
	if !tagSet(ActiveSkillRules.Extract("全隊攻擊力 2.5 倍，對敵人造成火屬性傷害"))["damage-up"] {
		t.Errorf("含「對敵人」的一般增傷應保留 damage-up")
	}
	if !tagSet(LeaderSkillRules.Extract("火屬性攻擊力 6 倍、生命力及回復力 1.5 倍"))["hp-up"] {
		t.Errorf("火屬性生命力倍率應命中 hp-up")
	}
	for _, neg := range []string{
		"敵人攻擊力減少 50% 2 倍回合",
		"敵人攻擊力變為 0 並提升防禦 2 倍",
	} {
		if tagSet(ActiveSkillRules.Extract(neg))["damage-up"] {
			t.Errorf("負向句 %q 不應誤命中 damage-up", neg)
		}
	}

	// 4) 兼具語法與數字分隔 Add Combo
	allShare := tagSet(LeaderSkillRules.Extract("所有符石兼具 50% 其他屬性符石效果"))
	for _, want := range []string{"attr-share-water", "attr-share-fire", "attr-share-earth", "attr-share-light", "attr-share-dark"} {
		if !allShare[want] {
			t.Errorf("所有符石兼具應命中 %s，got=%v", want, allShare)
		}
	}
	mutual := tagSet(LeaderSkillRules.Extract("光及暗符石互相兼具效果"))
	if !mutual["attr-share-light"] || !mutual["attr-share-dark"] {
		t.Errorf("光暗互相兼具應命中光與暗，got=%v", mutual)
	}
	if !tagSet(ActiveSkillRules.Extract("1 回合內，增加 16 連擊 (Combo)"))["add-combo"] {
		t.Errorf("增加 16 連擊 (Combo) 應命中 add-combo")
	}
	if !tagSet(ActiveSkillRules.Extract("1 回合內，增加連擊"))["add-combo"] {
		t.Errorf("不帶數字的「增加連擊」應命中 add-combo")
	}
	if tagSet(ActiveSkillRules.Extract("增加 2 Ex.Combo"))["add-combo"] {
		t.Errorf("純 Ex.Combo 不應誤命中 add-combo")
	}

	// 5) 敵方減傷狀態、隊長技失效、啟動盾與裝甲破壞（敵方減防）
	for _, tc := range []struct {
		name, effect, want string
	}{
		{"3回減傷99%", "• 3 回合內 ⇒ 敵人減少 99% 所受傷害", "enemy-damage-reduction-state"},
		{"減傷90%", "所有傷害減至 10%", "enemy-damage-reduction-state"},
		{"100%減傷盾-越攻越弱", "敵人為 100% 減傷狀態", "enemy-damage-reduction-state"},
		{"隊長技失效", "召喚師不能發動隊長技能", "leader-skill-nullify"},
		{"啟動盾", "每回合發動主動技能的次數愈多...", "startup-defense-shield"},
	} {
		got := DetectFamilies(tc.name, "", tc.effect)
		found := false
		for _, s := range got {
			if s == tc.want {
				found = true
			}
		}
		if !found {
			t.Errorf("DetectFamilies(%q) = %v，缺少 %s", tc.name, got, tc.want)
		}
	}

	if !tagSet(ActiveSkillRules.Extract("1 回合內，無視「減傷狀態」"))["ignore-enemy-damage-reduction"] {
		t.Errorf("無視「減傷狀態」應命中 ignore-enemy-damage-reduction")
	}

	// 裝甲破壞：掛於敵人身上的減防狀態（enemy-defense-down），不同於無視防禦力（defense-break）
	armor := tagSet(ActiveSkillRules.Extract("3 回合內，敵人的防禦力減少 75%"))
	if !armor["enemy-defense-down"] || armor["defense-break"] {
		t.Errorf("裝甲破壞應只命中 enemy-defense-down：%v", armor)
	}
	reviveDef := tagSet(ActiveSkillRules.Extract("II. 將全體敵人的攻擊力\n及防禦力減至 0，持續 1 回合"))
	if !reviveDef["enemy-defense-down"] {
		t.Errorf("返魂秘術跨行防禦力減至 0 應命中 enemy-defense-down：%v", reviveDef)
	}
	chainDef := tagSet(ActiveSkillRules.Extract("全體敵人的防禦力減少 90%，持續 3 回合；並延遲其行動 1 回合"))
	if !chainDef["enemy-defense-down"] || !chainDef["delay"] {
		t.Errorf("一髮千鈞應同時命中 enemy-defense-down 與 delay：%v", chainDef)
	}
	igniteCtrl := tagSet(ActiveSkillRules.Extract("點燃敵方全體，使受影響目標無法行動並轉為火屬性；效果期間，敵方全體的防禦力減少 80%"))
	if !igniteCtrl["enemy-defense-down"] || !igniteCtrl["immobilize"] {
		t.Errorf("傲視之燄應同時命中 enemy-defense-down 與 immobilize：%v", igniteCtrl)
	}
	bypass := tagSet(ActiveSkillRules.Extract("此傷害無視敵人防禦力"))
	if !bypass["defense-break"] || bypass["enemy-defense-down"] {
		t.Errorf("無視防禦力應只命中 defense-break：%v", bypass)
	}

	// 6) 使用者第二輪裁決：無敵／即效永生／障礙／狀態欄／可減傷嗜血狂刀／換皮／斬殺／敵扣血／擴散／種族符石
	for _, tc := range []struct {
		name, effect, want string
	}{
		{"墨汁噴發", "【墨汁】• 噴發墨汁", "board-obstacle"},
		{"攻擊傷害無效", "所有攻擊傷害無效 (包括所有技能)", "enemy-invincible"},
		{"無敵", "• 敵人不會受到任何傷害", "enemy-invincible"},
		{"無限回復", "敵人每回合會完全回復生命力", "enemy-regen-eternal"},
		{"即效永生", "• 敵人每回合及每次受到非致命傷害 ⇒ 完全回復生命力", "enemy-regen-eternal"},
		{"左方附加⏵【光精靈守護狀態】", "施加光精靈守護狀態", "status-slot-occupy"},
		{"25~30步數盾", "• 於 25-30 步數結束轉珠 ⇒ 才會對敵人造成傷害", "step-limit"},
		{"嗜血狂刀180%", "扣除召喚師 180% 生命力 (受減傷或增傷效果影響)", "reducible-hp-drain"},
		{"食物盾-【飯團】", "食材累積盾", "accumulated-rune-barrier"},
		{"每回⏵心附機械族符石", "每回合將心符石添加為機械族符石", "rune-conversion"},
		{"進場⏵全版引爆掉心", "入場時引爆所有符石 ⇒ 掉落心符石", "siege"},
	} {
		got := DetectFamilies(tc.name, "", tc.effect)
		found := false
		for _, s := range got {
			if s == tc.want {
				found = true
			}
		}
		if !found {
			t.Errorf("DetectFamilies(%q) = %v，缺少 %s", tc.name, got, tc.want)
		}
	}

	if !tagSet(ActiveSkillRules.Extract("敵方生命力 20% 以下時，即殺"))["execute"] {
		t.Errorf("即殺應命中 execute")
	}
	if !tagSet(ActiveSkillRules.Extract("消秏敵方現有 30% 生命力"))["enemy-hp-drain"] {
		t.Errorf("敵方百分比扣血（含異體「消秏」）應命中 enemy-hp-drain")
	}
	if tagSet(ActiveSkillRules.Extract("消耗自身現有 50% 生命力"))["enemy-hp-drain"] {
		t.Errorf("消耗自身生命力不應誤中 enemy-hp-drain")
	}
	if !tagSet(ActiveSkillRules.Extract("3 回合內，敵方所受傷害的 50% 分別擴散到其他敵人身上"))["enemy-vulnerability"] {
		t.Errorf("傷害擴散應命中 enemy-vulnerability")
	}
	if !tagSet(ActiveSkillRules.Extract("水符石添加為機械族符石"))["race-rune-convert"] {
		t.Errorf("機械配置應命中 race-rune-convert")
	}
	if !tagSet(ActiveSkillRules.Extract("1 回合內 I. 敵方互相或自我進行 1 次攻擊 II. 效果期間，敵人防禦力變 0"))["enemy-defense-down"] {
		t.Errorf("敵人防禦力變 0 應命中 enemy-defense-down")
	}
}
