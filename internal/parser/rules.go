package parser

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// TagRule 是靜態標籤規則：文字同時滿足條件時命中。
//   - Not 任一出現即不命中（排除過度寬鬆的誤判）
//   - All 必須全部出現
//   - Any 至少出現一個（All 與 Any 同時給定時兩者都要滿足）
//   - Re 若給定，必須在原句或「清單展開」後的輔助字串命中（與 Any 擇一即可）；
//     用於「增加 10 連擊 (Ex. Combo)」這類數字夾在動詞與名詞之間、無法用固定子字串描述的寫法。
type TagRule struct {
	Tag string // 標籤 slug（小寫英文 kebab-case）
	All []string
	Any []string
	Not []string
	Re  *regexp.Regexp
}

// DynamicRule 是動態標籤規則：正規表示式找出片語後，以片語本身（或指定群組）作為標籤。
// 用於「無視XX盾」這類開放集合：新盾名出現時不必修改規則。
type DynamicRule struct {
	Prefix string         // 標籤前綴（加在擷取文字前），可空
	Re     *regexp.Regexp // 擷取用的正規表示式（FindAllString）
	Group  int            // 取第 Group 個捕捉群組（0=整個匹配）
	Max    int            // 每次擷取最多產生幾個標籤（0=不限）
}

// RuleSet 是一組標籤抽取規則，套用於已正規化的純文字。
type RuleSet struct {
	Static  []TagRule
	Dynamic []DynamicRule
}

// matchReplacer 去除空白與引號，讓規則片語不必顧慮排版差異。
var matchReplacer = strings.NewReplacer(
	" ", "", "　", "", "\n", "", "\t", "", "\r", "",
	"「", "", "」", "", "『", "", "』", "",
	"“", "", "”", "", "‘", "", "’", "", "\"", "",
)

// matchNorm 是規則比對用的正規化（去掉空白與引號）。
func matchNorm(s string) string { return matchReplacer.Replace(s) }

// 清單展開：官方卡面常把同一個動詞套在一串項目上，例如
//
//	解除「疲憊」，「休眠」，「風壓」，「麻痺」，「沉默」及「技能封鎖」狀態
//	隊伍成員無視「十字限盾」，「T字限盾」及「L字限盾」
//	全隊無視「⓵二屬盾、三屬盾、四屬盾、五屬盾⓶全消盾」
//
// 規則比對的是「動詞＋項目」的完整片語，因此先把動詞依分隔符展開到每個項目，
// 產生輔助字串（不改變原句）。展開只在同一句內進行：遇到句號、分號、換行、
// 版面分隔符（◆▍▶ 等）就停止，避免跨句誤配。
var listVerbs = []string{"解除", "無視", "消除", "還原", "取代"}

// listVerbOut 把展開時使用的動詞正規化：「以亢奮狀態取代疲憊」語意上是解除該狀態。
func listVerbOut(verb string) string {
	if verb == "取代" {
		return "解除"
	}
	return verb
}

// isListSep 回傳是否為「同一清單內」的項目分隔符。
func isListSep(r rune) bool {
	switch r {
	case '，', '、', '及', '和', '與',
		'⓵', '⓶', '⓷', '⓸', '⓹':
		return true
	}
	return false
}

// isListMarker 回傳是否為純列舉標記（本身不是項目內容）。
func isListMarker(r rune) bool {
	switch r {
	case '⓵', '⓶', '⓷', '⓸', '⓹':
		return true
	}
	return false
}

// isListStop 回傳是否為清單邊界（不得跨越）。
func isListStop(r rune) bool {
	switch r {
	case '。', '；', ';', '\n', '!', '?', '！', '？',
		'◆', '▍', '▶', '▷', '⇒', '⏵', '(', '（':
		return true
	}
	return false
}

// maxListItems / maxListItemLen 限制展開規模，避免把長段落誤當清單。
const (
	maxListItems   = 12
	maxListItemLen = 16
)

// scanListItems 從 r[start:] 掃描一串以分隔符連接的項目；回傳項目與結束位置。
// 少於 2 個項目（或任何項目過長）即視為不是清單，回傳 nil。
func scanListItems(r []rune, start int) ([]string, int) {
	i := start
	for i < len(r) && isListMarker(r[i]) {
		i++
	}
	itemStart := i
	var items []string
	flush := func(end int) bool {
		item := strings.TrimSpace(string(r[itemStart:end]))
		if item == "" || utf8.RuneCountInString(item) > maxListItemLen {
			return false
		}
		items = append(items, item)
		return true
	}
	for i < len(r) {
		c := r[i]
		if isListSep(c) {
			if !flush(i) {
				return nil, i
			}
			i++
			for i < len(r) && isListMarker(r[i]) {
				i++
			}
			itemStart = i
			if len(items) >= maxListItems {
				return items, i
			}
			continue
		}
		if isListStop(c) {
			flush(i)
			return items, i
		}
		if i-itemStart >= maxListItemLen {
			return nil, i // 單一項目過長：不是清單
		}
		i++
	}
	flush(len(r))
	return items, i
}

// expandRuleLists 針對每個「動詞＋清單」產生「動詞＋項目」的輔助字串（以換行分隔）。
// 只保留真正含分隔符的清單；單一項目不展開，避免製造原文沒有的片語。
func expandRuleLists(s string) string {
	if s == "" {
		return ""
	}
	r := []rune(s)
	var b strings.Builder
	for _, verb := range listVerbs {
		vr := []rune(verb)
		for i := 0; i+len(vr) <= len(r); i++ {
			if string(r[i:i+len(vr)]) != verb {
				continue
			}
			items, _ := scanListItems(r, i+len(vr))
			if len(items) < 2 {
				continue
			}
			for _, item := range items {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(listVerbOut(verb))
				b.WriteString(item)
			}
		}
	}
	return b.String()
}

// Extract 回傳文字命中的全部標籤（保序去重）。
func (rs RuleSet) Extract(text string) []string {
	if text == "" {
		return nil
	}
	text = matchNorm(text)
	expanded := expandRuleLists(text)
	var tags []string
	add := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" {
			return
		}
		for _, x := range tags {
			if x == t {
				return
			}
		}
		tags = append(tags, t)
	}
	for _, rule := range rs.Static {
		if ruleMatch(rule, text, expanded) {
			add(rule.Tag)
		}
	}
	for _, rule := range rs.Dynamic {
		matches := rule.Re.FindAllStringSubmatch(text, -1)
		count := 0
		for _, m := range matches {
			if rule.Max > 0 && count >= rule.Max {
				break
			}
			val := m[0]
			if rule.Group > 0 && rule.Group < len(m) && m[rule.Group] != "" {
				val = m[rule.Group]
			}
			add(rule.Prefix + val)
			count++
		}
	}
	return tags
}

// ruleMatch 以原句（text）與清單展開字串（expanded）共同比對：
// Not 對兩者都生效（寧可漏標也不要誤標）；All 必須滿足；
// Any 與 Re 擇一命中即可。
func ruleMatch(rule TagRule, text, expanded string) bool {
	for _, n := range rule.Not {
		nn := matchNorm(n)
		if strings.Contains(text, nn) || strings.Contains(expanded, nn) {
			return false
		}
	}
	has := func(s string) bool {
		ns := matchNorm(s)
		return strings.Contains(text, ns) || strings.Contains(expanded, ns)
	}
	reHit := false
	if rule.Re != nil {
		reHit = rule.Re.MatchString(text) || rule.Re.MatchString(expanded)
		if !reHit {
			return false
		}
	}
	for _, a := range rule.All {
		if !has(a) {
			return false
		}
	}
	if len(rule.Any) > 0 {
		if reHit {
			return true
		}
		for _, a := range rule.Any {
			if has(a) {
				return true
			}
		}
		return false
	}
	return len(rule.All) > 0 || reHit
}

// ───────────────────────── 內建規則集 ─────────────────────────
// 詞彙對齊社群 tos-tools filterConstants 的官方卡面功能標籤（304 主動 / 111 隊長），
// slug 使用英文 kebab-case，中文顯示名見 taxonomy.go 的 CardTagDefs。
// 標籤引擎只是初篩；真正決策由 SKILL.md 的思考框架負責。

// reExComboAdd 比對 Ex.Combo 增量寫法（2024+ 卡面幾乎都把數字夾在中間）：
//
//	增加 10 連擊 (Ex. Combo)
//	增加 3 連擊 (Combo、Ex. Combo)
//	額外增加 30 個 Ex. Combo
//	連擊 (Ex. Combo) 數目增加 3
var reExComboAdd = regexp.MustCompile(`增加[^，。；;\n◆▍▶]{0,12}?Ex\.Combo|Ex\.Combo[^，。；;\n◆▍▶]{0,12}?增加`)
var reComboAdd = regexp.MustCompile(`(?:增加|額外增加|提升)(?:\d+個?)?(?:連擊|Combo)|Combo數(?:目)?增加`)
var reEnemyDefDown = regexp.MustCompile(`(?:敵人|敵方|敵方全體|全體敵人|受影響目標)[^。；;◆▍▶]{0,28}?防禦力(?:減少|降低|減至0|變0)`)
var reEnemyHPDrain = regexp.MustCompile(`(?:消耗|消秏)(?:敵方|敵人)[^。；;\n◆▍▶]{0,16}?生命力`)
var reRaceRuneConvert = regexp.MustCompile(`(?:轉化為|轉換為|添加為|產生|掉落|變成)[^。；;\n◆▍▶]{0,18}?(?:(?:神族|魔族|人類|人族|獸類|龍類|妖精類|妖族|機械族|種族)(?:強化)?符石|種族符石)|(?:人族|神族|魔族|機械族|妖族|龍類|獸類|妖精類|種族)(?:強化)?符石代替`)

func attrShareRule(slug, zh string) TagRule {
	return TagRule{
		Tag: slug,
		Re: regexp.MustCompile(
			zh + `符石兼具|(?:所有|其他)(?:屬性)?符石兼具[^，。；;\n]{0,14}(?:所有屬性|其他屬性|` + zh + `)` +
				`|(?:` + zh + `[^，。；;\n]{0,6}互相兼具|互相兼具[^，。；;\n]{0,6}` + zh + `)`),
	}
}

// reBlessingRuneAdd 比對「添加為／附加為／轉化為／掉落…加護符石」的製造敘述。
// 只認製造動詞，讓「場上每新增 1 粒加護符石」「場上有加護符石」「增加護盾」等
// 被動／無關字串不會誤中（新增只出現在被動偵測條件，故不列入動詞）。
var reBlessingRuneAdd = regexp.MustCompile(`(?:添加為|附加為|轉化為|掉落)[^，。；;\n◆▍▶⓵⓶⓷⓸⓹]{0,12}加護`)

// reIgnoreHolyFruit 比對「無視…不朽聖果／毒蝕聖果」的隊伍技寫法。
var reIgnoreHolyFruit = regexp.MustCompile(`無視[^，。；;\n]{0,20}(?:不朽聖果|毒蝕聖果)`)

// ── 進攻 ──

var ruleOffense = []TagRule{
	{Tag: "direct-damage", Any: []string{"砲擊", "直接造成", "無屬性傷害", "對敵人造成", "對敵方造成", "對全體敵人造成", "造成所有敵"}},
	{Tag: "execute", Any: []string{"即殺"}},
	{Tag: "enemy-hp-drain", Re: reEnemyHPDrain},
	{Tag: "defense-break", Any: []string{"無視防禦力", "無視敵人防禦", "無視敵方防禦", "無視防禦"}},
	{Tag: "damage-up", All: []string{"攻擊力"}, Any: []string{"倍", "提升"}, Not: []string{"敵人攻擊力", "敵人的攻擊力", "敵方攻擊力", "攻擊力減少", "攻擊力下降", "攻擊力越低", "攻擊力歸零"}},
	{Tag: "king-fist", All: []string{"自身攻擊力"}, Any: []string{"倍"}},
	{Tag: "hp-up", All: []string{"生命力"}, Any: []string{"倍", "提升"}, Not: []string{"敵人生命力", "敵人的生命力", "敵方生命力", "生命力減少", "生命力下降", "生命力扣除", "生命力減至"}},
	{Tag: "recovery-up", All: []string{"回復力"}, Any: []string{"倍", "提升"}, Not: []string{"敵人回復力", "敵人的回復力", "敵方回復力", "回復力變0", "回復力歸零", "回復力減少", "回復力下降"}},
	{Tag: "damage-reduction", Any: []string{"所受傷害減少", "受到傷害減少", "減少所受傷害", "受到的傷害減少", "所受傷害降低"}},
	{Tag: "hard-reduction", Any: []string{"所受傷害減至0", "受到的傷害減至0", "傷害無效"}},
	{Tag: "enemy-skill-dmg-zero", Any: []string{"敵技減傷至0"}},
	{Tag: "undying", Any: []string{"不會死亡", "不會使你死亡"}},
	{Tag: "dodge", Any: []string{"迴避"}},
	{Tag: "heal", Any: []string{"回復生命", "生命力回復", "回復自身", "回復隊伍", "回復我方"}},
	{Tag: "lifesteal", Any: []string{"轉化為生命力", "吸血"}},
	{Tag: "overheal-attack", Any: []string{"溢補", "回復溢出", "回血溢出"}},
	{Tag: "counterattack", Any: []string{"反擊"}, Not: []string{"防反擊", "反擊傷害"}},
	{Tag: "counter-relation-change", Any: []string{"無視屬性相剋", "屬性相剋無效", "無視相剋"}},
	{Tag: "attack-convert-attribute", Any: []string{"攻擊轉化為", "攻擊屬性轉為"}},
	{Tag: "enemy-vulnerability", Any: []string{"敵人所受傷害", "敵人受到傷害增加", "敵人受到的傷害增加", "敵人受到的傷害提升", "目標受到的傷害", "擴散到其他敵人", "擴散至其他敵人"}},
	{Tag: "combo-damage-up", Any: []string{"連擊(Combo)時攻擊力", "連擊時攻擊力", "Combo時攻擊力"}},
	{Tag: "combo-recovery-up", Any: []string{"連擊(Combo)時回復力", "Combo時回復力"}},
	{Tag: "extra-hit-water", All: []string{"追打"}, Any: []string{"水屬性"}},
	{Tag: "extra-hit-fire", All: []string{"追打"}, Any: []string{"火屬性"}},
	{Tag: "extra-hit-earth", All: []string{"追打"}, Any: []string{"木屬性"}},
	{Tag: "extra-hit-light", All: []string{"追打"}, Any: []string{"光屬性"}},
	{Tag: "extra-hit-dark", All: []string{"追打"}, Any: []string{"暗屬性"}},
	{Tag: "extra-hit-none", All: []string{"追打"}, Any: []string{"無屬性"}},
	{Tag: "extra-hit-five", Any: []string{"五屬追打", "五種屬性追打", "追打五屬", "追打五屬性", "追打五種屬性"}},
	{Tag: "extra-hit-self", All: []string{"追打"}, Any: []string{"自身"}},
	{Tag: "extra-hit-team", All: []string{"追打"}, Any: []string{"全隊", "所有成員"}},
	{Tag: "damage-inherit", Any: []string{"攻擊力與此回合相同", "攻擊力為此回合"}},
	{Tag: "resonance", Any: []string{"跟隨攻擊力最高", "跟隨回復力最高", "轉換為全隊"}},
	{Tag: "attack-absorption", All: []string{"攻擊力"}, Any: []string{"吸收"}, Not: []string{"敵人", "傷害吸收", "龍脈"}},
	{Tag: "re-burst", Any: []string{"再爆發", "再次爆發"}},
	{Tag: "trail-convert", Any: []string{"移動符石時所觸碰的符石", "移動符石時觸碰的符石"}},
	{Tag: "enemy-freeze", Any: []string{"凍結敵方", "凍結敵人", "使敵人凍結"}},
	{Tag: "enemy-ignite", Any: []string{"點燃敵方", "點燃敵人", "使敵人點燃"}},
	{Tag: "enemy-petrify", Any: []string{"石化敵方", "石化敵人"}},
	{Tag: "enemy-electrify", Any: []string{"電擊敵方", "電擊敵人"}},
	{Tag: "parasite", Any: []string{"寄生"}},
	{Tag: "poison-enemy", Any: []string{"使敵人中毒", "敵人中毒", "令敵人中毒", "敵方全體中毒", "敵全體中毒"}},
	{Tag: "delay", Any: []string{"延遲敵方", "使敵人延遲", "延遲所有敵人", "延遲敵人", "延遲其行動", "延遲目標行動", "敵人行動CD+", "敵方行動CD+", "目標行動CD+", "行動CD+"}},
	{Tag: "immobilize", Any: []string{"使敵人無法行動", "敵人無法行動", "使受影響目標無法行動", "受影響目標無法行動", "敵方無法行動"}},
	{Tag: "charm-enemy", Any: []string{"魅惑", "敵方互相或自我進行"}},
	{Tag: "stun-enemy", Any: []string{"暈擊"}},
	{Tag: "nether-control", Any: []string{"冥控"}},
	{Tag: "sleep-enemy", All: []string{"敵人"}, Any: []string{"睡眠"}},
	{Tag: "oppress-enemy", Any: []string{"威壓"}},
	{Tag: "bind-enemy", Any: []string{"束縛"}},
	{Tag: "storm-bind", Any: []string{"暴風牽制"}},
	{Tag: "bleed", Any: []string{"刀傷"}},
	{Tag: "enemy-attack-down", Any: []string{"敵人攻擊力減少", "敵人攻擊力降低", "降低敵人攻擊力"}},
	{Tag: "enemy-defense-down", Re: reEnemyDefDown},
	{Tag: "crit-status", Any: []string{"暴擊"}},
	{Tag: "excited-status", Any: []string{"亢奮狀態", "亢奮"}},
}

// ── 版面與符石 ──

var ruleBoard = []TagRule{
	{Tag: "rune-convert", All: []string{"符石"}, Any: []string{"轉化為", "轉換為", "變成"}},
	{Tag: "race-rune-convert", Re: reRaceRuneConvert},
	{Tag: "rune-enhance", Any: []string{"強化符石", "符石強化", "添加為強化"}},
	{Tag: "blessing-rune-create", Re: reBlessingRuneAdd},
	{Tag: "board-five-attr-heart", Any: []string{"五屬及心", "五屬性及心", "水火木光暗及心"}},
	{Tag: "board-five-attr", Any: []string{"五屬", "五種屬性"}, Not: []string{"屬盾"}},
	{Tag: "fixed-board", Any: []string{"固定版面", "版面固定", "將版面固定", "固定成", "指定版面", "固定數量"}},
	{Tag: "restore-board", Any: []string{"還原版面", "將版面還原", "還原所有符石", "變回原始模樣"}},
	{Tag: "record-board", Any: []string{"記錄符石", "變回發動技能時"}},
	{Tag: "free-arrange", Any: []string{"任意移動符石", "排珠", "不會發動消除"}},
	{Tag: "move-time-extend", All: []string{"移動符石時間"}, Any: []string{"延長"}},
	{Tag: "move-time-reduce", All: []string{"移動符石時間"}, Any: []string{"減少"}},
	{Tag: "explode", Any: []string{"引爆"}},
	{Tag: "rune-remove", Any: []string{"移除符石", "將符石移除", "移除所有符石"}},
	attrShareRule("attr-share-water", "水"),
	attrShareRule("attr-share-fire", "火"),
	attrShareRule("attr-share-earth", "木"),
	attrShareRule("attr-share-light", "光"),
	attrShareRule("attr-share-dark", "暗"),
	attrShareRule("attr-share-heart", "心"),
	{Tag: "dissolve-two", Any: []string{"2粒相連", "兩粒相連"}},
	{Tag: "dissolve-three", Any: []string{"3粒相連", "三粒相連"}},
	{Tag: "dissolve-four", Any: []string{"4粒相連", "四粒相連"}},
	{Tag: "drop-increase", Any: []string{"金幣增加", "物品掉落增加", "掉落率提升", "掉落機率提升"}},
	{Tag: "drop-ban", Any: []string{"掉落機率降至0", "不會掉落"}},
	{Tag: "mass-board-convert", Any: []string{"將所有符石", "移除所有符石轉化"}},
}

// ── Combat/Combo 節奏 ──

var ruleTempo = []TagRule{
	{Tag: "add-combo", Re: reComboAdd, Not: []string{"Ex"}},
	{Tag: "add-ex-combo", Any: []string{"增加Ex.Combo", "增加ExCombo", "Ex.Combo數目增加", "Ex.Combo數目額外增加"}, Re: reExComboAdd},
	{Tag: "cd-reduce", Any: []string{"CD減少", "CD降低", "減少CD", "技能CD減少", "冷卻時間減少"}},
	{Tag: "ep-recover", Any: []string{"EP增加", "EP回復", "回復EP", "EP提升"}},
	{Tag: "ep-cost-reduce", Any: []string{"EP消耗減少", "EP減少"}},
	{Tag: "dragoncore-charge", Any: []string{"儲滿龍脈儀", "龍脈儀全滿", "龍脈儀蓄能", "蓄滿龍脈儀"}},
	{Tag: "dragoncore-restore", Any: []string{"還原龍脈儀"}},
	{Tag: "action-point-up", Any: []string{"行動值提升"}},
	{Tag: "transform", Any: []string{"變身成", "變身為"}},
	{Tag: "combine", Any: []string{"可以合體"}},
	{Tag: "devour", Any: []string{"吞併"}},
	{Tag: "shield-refresh", Any: []string{"刷新護盾"}},
	{Tag: "toggle-off", Any: []string{"可隨時關閉"}},
	{Tag: "status-immune", Any: []string{"不會中毒", "不受中毒", "無視中毒"}},
}

// ── 無視（硬解詞彙；slug 直接作為解盾對照的鍵） ──

var ruleIgnore = []TagRule{
	{Tag: "ignore-enhanced-shield", Any: []string{"無視強化盾", "強化突破"}},
	{Tag: "ignore-enhanced-break", Any: []string{"無視強化突破", "強化突破敵技"}},
	{Tag: "ignore-accumulated-rune-shield", Any: []string{"無視累積符石盾", "無視累積符石"}},
	{Tag: "ignore-puzzle-shield", Any: []string{"無視拼圖盾", "無視指定形狀盾"}},
	{Tag: "ignore-cross-shield", Any: []string{"無視十字盾", "十字限盾"}},
	{Tag: "ignore-l-shield", Any: []string{"無視L字盾", "L字限盾"}},
	{Tag: "ignore-t-shield", Any: []string{"無視T字盾", "T字限盾"}},
	{Tag: "ignore-number-shield", Any: []string{"無視數字盾", "首消粒數盾"}},
	{Tag: "ignore-fixed-combo-shield", Any: []string{"無視固定連擊盾"}},
	{Tag: "ignore-equal-combo-shield", Any: []string{"無視連擊相等盾"}},
	{Tag: "ignore-combo-seal", Any: []string{"無視連擊法印", "指定連擊法印"}},
	{Tag: "ignore-attack-count-shield", Any: []string{"無視攻擊次數盾", "連擊護盾"}},
	{Tag: "ignore-first-kill-shield", Any: []string{"無視首殺盾"}},
	{Tag: "ignore-pre-attack-shield", Any: []string{"無視攻前盾"}},
	{Tag: "ignore-two-attr-shield", Any: []string{"無視二屬盾"}},
	{Tag: "ignore-three-attr-shield", Any: []string{"無視三屬盾"}},
	{Tag: "ignore-four-attr-shield", Any: []string{"無視四屬盾"}},
	{Tag: "ignore-five-attr-shield", Any: []string{"無視五屬盾"}},
	{Tag: "ignore-reverse-first-clear-shield", Any: []string{"無視反首消盾", "反首消符石盾"}},
	{Tag: "ignore-full-first-clear-shield", Any: []string{"無視全首消盾", "全消盾"}},
	{Tag: "ignore-first-clear-full-board-shield", Any: []string{"無視首消全版盾", "全版消除盾"}},
	{Tag: "ignore-first-clear-group-attr-shield", Any: []string{"無視首消組數屬性盾", "首消組數屬性符石盾", "組屬性符石盾"}},
	{Tag: "ignore-first-clear-same-type-shield", Any: []string{"無視首消相同種類盾", "首消相同種類盾"}},
	{Tag: "ignore-first-clear-different-type-shield", Any: []string{"無視首消不同種類盾", "首消不同種類盾"}},
	{Tag: "ignore-chase-zero", Any: []string{"無視追擊零化", "符石連擊零化"}},
	{Tag: "ignore-force-mark", Any: []string{"無視力的印記"}},
	{Tag: "ignore-yang-qi", Any: []string{"無視陽之氣"}},
	{Tag: "ignore-flame-qi", Any: []string{"無視炎之氣"}},
	{Tag: "ignore-thunder-qi", Any: []string{"無視雷之氣"}},
	{Tag: "ignore-instant-eternal", Any: []string{"無視即效永生"}},
	{Tag: "ignore-blessing-law", Any: []string{"無視佑律"}},
	{Tag: "ignore-buff-strip", Any: []string{"無視附加消除"}},
	{Tag: "ignore-rune-ban", Any: []string{"無視符石禁消", "符石禁咒"}},
	{Tag: "ignore-first-clear-only", Any: []string{"無視只能首消"}},
	{Tag: "ignore-stone-prison", Any: []string{"無視石牢"}},
	{Tag: "ignore-heal-reversal", Any: []string{"無視回復顛倒"}},
	{Tag: "ignore-corrosion", Any: []string{"無視腐化"}},
	{Tag: "ignore-evil-rune", Any: []string{"無視邪惡符石"}},
	{Tag: "ignore-blood-pierce-rune", Any: []string{"無視刺血符石"}},
	{Tag: "ignore-burning", Any: []string{"無視燃燒"}},
	{Tag: "ignore-sticky-corrode", Any: []string{"無視黏腐"}},
	{Tag: "ignore-electrified-rune", Any: []string{"無視電擊"}},
	{Tag: "ignore-storm", Any: []string{"無視暴風"}},
	{Tag: "ignore-shot", Any: []string{"無視射擊"}},
	{Tag: "ignore-miasma", Any: []string{"無視瘴氣"}},
	{Tag: "ignore-blackhole", Any: []string{"無視黑洞"}},
	{Tag: "ignore-per-step-damage", Any: []string{"無視一步一傷"}},
	{Tag: "ignore-scorching-terrain", Any: []string{"無視灼熱地型"}},
	{Tag: "ignore-flame-terrain", Any: []string{"無視火焰地型"}},
	{Tag: "ignore-bloodbath-terrain", Any: []string{"無視血浴地型"}},
	{Tag: "ignore-time-shrink-terrain", Any: []string{"無視縮時地型"}},
	{Tag: "ignore-character-rune-terrain", Any: []string{"無視角色符石地型"}},
	{Tag: "ignore-defense-terrain", Any: []string{"無視防禦地型"}},
	{Tag: "ignore-enemy-damage-reduction", Any: []string{"無視敵身減傷", "無視敵人減傷", "無視敵方減傷", "無視敵人的減傷", "無視減傷狀態", "無視敵人減傷狀態", "無視敵方減傷狀態"}},
	{Tag: "ignore-damage-reduction-resistance", Any: []string{"無視減傷抗性", "指定減傷抗性敵技"}},
	{Tag: "ignore-skill-hp-cost", Any: []string{"無視開技扣血", "開技消耗代價"}},
	{Tag: "ignore-ability-point-cost", Any: []string{"無視能力點消耗"}},
	{Tag: "ignore-two-phase-cost", Any: []string{"無視兩相消耗"}},
	{Tag: "ignore-holy-fruit", Re: reIgnoreHolyFruit},
	{Tag: "ignore-traffic-light", Any: []string{"無視紅綠燈"}},
	{Tag: "ignore-step-limit", Any: []string{"無視步數限制"}},
	{Tag: "ignore-shadow-shift", Any: []string{"無視移形換影", "解除移形換影", "不受移形換影"}},
	{Tag: "ignore-percent-shield", Any: []string{"無視%數盾", "無視%盾", "無視％數盾", "%防禦盾", "％防禦盾"}},
	{Tag: "ignore-start-end", Any: []string{"無視起結有序", "起結有序"}},
	{Tag: "ignore-multiplier-and-enemy-skill", Any: []string{"無視加乘及敵人技能"}},
	{Tag: "ignore-status-slot-damage-down", Any: []string{"無視效果欄狀態減攻"}},
	{Tag: "unlock", Any: []string{"解除被封鎖", "解除所有封鎖", "此技能無視封鎖", "解鎖", "解除技能封鎖", "無視技能封鎖"}},
	{Tag: "lock-protect", Any: []string{"不會被封鎖", "不受封鎖", "防鎖"}},
}

// ── 符石/場地「處理」與解除 ──

var ruleHandle = []TagRule{
	{Tag: "weathered-rune-handle", All: []string{"風化符石"}, Any: []string{"轉化", "消除", "移除", "引爆"}},
	{Tag: "electrified-rune-handle", All: []string{"電擊符石"}, Any: []string{"轉化", "消除", "移除", "引爆"}},
	{Tag: "petrified-rune-handle", All: []string{"石化符石"}, Any: []string{"轉化", "消除", "移除", "引爆"}},
	{Tag: "frozen-rune-handle", All: []string{"凍結符石"}, Any: []string{"轉化", "消除", "移除", "引爆"}},
	{Tag: "weakened-rune-handle", All: []string{"弱化符石"}, Any: []string{"轉化", "消除", "移除", "引爆"}},
	{Tag: "blood-rune-handle", All: []string{"化血符石"}, Any: []string{"轉化", "消除", "移除", "引爆"}},
	{Tag: "condensed-rune-handle", All: []string{"凝結符石"}, Any: []string{"轉化", "消除", "移除", "引爆"}},
	{Tag: "bomb-rune-handle", Any: []string{"爆破炸彈"}},
	{Tag: "foam-rune-handle", Any: []string{"泡沫符石"}},
	{Tag: "crack-restore", Any: []string{"還原碎裂", "碎裂還原", "還原所有碎裂的位置", "解除碎裂"}},
	{Tag: "blackwhite-restore", Any: []string{"還原黑白", "黑白還原", "將黑白符石變回原來色調"}},
	{Tag: "poison-protect", Any: []string{"不受中毒", "防毒"}},
	{Tag: "counter-protect", Any: []string{"防反擊"}},
	{Tag: "feedback-protect", Any: []string{"防反饋"}},
	{Tag: "shock-protect", Any: []string{"防觸電"}},
	{Tag: "dark-protect", Any: []string{"防漆黑"}},
	{Tag: "fatigue-remove", Any: []string{"解除疲憊"}},
	{Tag: "sleep-remove", Any: []string{"解除休眠", "解除自身休眠"}},
	{Tag: "wind-pressure-remove", Any: []string{"解除風壓"}},
	{Tag: "paralysis-remove", Any: []string{"解除麻痺", "解除痲痺"}},
	{Tag: "silence-remove", Any: []string{"解除沉默"}},
	{Tag: "pulse-seal-remove", Any: []string{"解除封脈"}},
	{Tag: "selfdestruct-remove", Any: []string{"解除自爆", "解除亡命爆擊"}},
	{Tag: "hp-prison-remove", Any: []string{"解除血量囚錮", "解除生命力囚錮"}},
	{Tag: "countdown-remove", Any: []string{"解除終結倒數"}},
	{Tag: "death-cycle-remove", Any: []string{"解除殞命輪迴"}},
	{Tag: "death-cycle-protect", Any: []string{"防殞命輪迴"}},
	{Tag: "stone-prison-remove", Any: []string{"解除石牢"}},
	{Tag: "buoy-remove", Any: []string{"解除起動浮標"}},
	{Tag: "storm-remove", Any: []string{"解除暴風"}},
	{Tag: "shot-remove", Any: []string{"解除射擊"}},
	{Tag: "barrier-remove", Any: []string{"解除結界地型"}},
	{Tag: "light-prison-remove", Any: []string{"解除連環光牢"}},
	{Tag: "confined-remove", Any: []string{"解除幽閉空間"}},
	{Tag: "fog-remove", Any: []string{"解除迷霧"}},
	{Tag: "stealth-remove", Any: []string{"解除隱身"}},
	{Tag: "decay-resistance", Any: []string{"崩壞值抗性"}},
	{Tag: "rust-resistance", Any: []string{"鏽化值抗性"}},
	{Tag: "chaos-resistance", Any: []string{"混沌值抗性"}},
}

// ── 隊長技專屬 ──

var ruleLeader = []TagRule{
	{Tag: "attack-up", All: []string{"攻擊力"}, Any: []string{"倍"}, Not: []string{"敵人", "攻擊力減少", "攻擊力下降", "攻擊力越低", "攻擊力歸零"}},
	{Tag: "single-to-all", Any: []string{"單體攻擊轉化為全體攻擊"}},
	{Tag: "move-time-reduce", All: []string{"移動符石時間"}, Any: []string{"減少"}},
	{Tag: "max-hp-reduce", All: []string{"總生命力"}, Any: []string{"減少", "扣除"}},
	{Tag: "self-attack-down", Any: []string{"我方攻擊力減少", "隊伍攻擊力減少", "成員攻擊力減少"}},
	{Tag: "self-recovery-down", Any: []string{"我方回復力減少", "隊伍回復力減少"}},
	{Tag: "self-hp-drain", Any: []string{"扣除總生命力", "消耗總生命力"}},
	{Tag: "self-incoming-damage-up", All: []string{"受到的傷害"}, Any: []string{"倍"}, Not: []string{"敵人", "敵方", "目標"}},
	{Tag: "member-attack-restrict", Any: []string{"無法發動攻擊", "不能發動攻擊"}},
	{Tag: "shield", Any: []string{"護盾"}},
	{Tag: "crit", Any: []string{"爆擊"}},
	{Tag: "drop-increase", Any: []string{"金幣增加", "物品掉落增加"}},
	{Tag: "guaranteed-drop-water", Any: []string{"水符石產生", "水符石掉落"}},
	{Tag: "guaranteed-drop-fire", Any: []string{"火符石產生", "火符石掉落"}},
	{Tag: "guaranteed-drop-earth", Any: []string{"木符石產生", "木符石掉落"}},
	{Tag: "guaranteed-drop-light", Any: []string{"光符石產生", "光符石掉落"}},
	{Tag: "guaranteed-drop-dark", Any: []string{"暗符石產生", "暗符石掉落"}},
	{Tag: "guaranteed-drop-heart", Any: []string{"心符石產生", "心符石掉落"}},
}

func concatRules(groups ...[]TagRule) []TagRule {
	var out []TagRule
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

// ActiveSkillRules 套用於主動技能效果文字的規則。
var ActiveSkillRules = RuleSet{
	Static: concatRules(ruleOffense, ruleBoard, ruleTempo, ruleIgnore, ruleHandle),
}

// LeaderSkillRules 套用於隊長技能效果文字的規則。
var LeaderSkillRules = RuleSet{
	Static: concatRules(ruleOffense, ruleBoard, ruleTempo, ruleIgnore, ruleHandle, ruleLeader),
}

// EnemySkillRules 是敵技的跨家族機制旗標（家族判定見 taxonomy.go DetectFamilies）。
var EnemySkillRules = RuleSet{
	Static: []TagRule{
		{Tag: "enemy-uncontrollable", Any: []string{"無法控制", "不受任何控制"}},
		{Tag: "enemy-ignores-reduction", Any: []string{"無視所有減傷", "無視減傷效果", "無視減傷"}},
		{Tag: "enemy-ignores-undying", Any: []string{"無視意志", "無視所有意志", "無視所有減傷及意志", "無視減傷及意志"}},
	},
}

// CardSkillRules 是卡片層級的合併規則（主動技 + 隊長技 + 昇華）。
var CardSkillRules = RuleSet{
	Static: concatRules(ActiveSkillRules.Static, LeaderSkillRules.Static),
}

// TeamSkillTags 從隊伍技能描述（team_skills.description）抽取標籤。
// 隊伍技能寫法混合主動技（解盾、版面、狀態）與隊長技（生存、Combo、掉珠）語彙，
// 因此兩套規則都套用，並保序去重。供 db/toolapi/scraper 等下游套件共用。
func TeamSkillTags(desc string) []string {
	if strings.TrimSpace(desc) == "" {
		return nil
	}
	tags := ActiveSkillRules.Extract(desc)
	for _, t := range LeaderSkillRules.Extract(desc) {
		dup := false
		for _, x := range tags {
			if x == t {
				dup = true
				break
			}
		}
		if !dup {
			tags = append(tags, t)
		}
	}
	return tags
}
