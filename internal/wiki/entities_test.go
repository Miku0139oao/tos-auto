package wiki

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

const card001 = `{{召喚獸
|{{{1|}}}
|name = 莫莉
|attr = 水
|rare = 2
|id = 001
|cost = 1
|race = 人類
|series = 主角

|lvMax = 5
|exptype = 1
|stats0 = 76,42,13
|stats = 86,47,15
|statsMax = 129,71,24
|exp = 150+120
|sell = 100+100

|skill = 符石解放 ‧ 水
|lskill = 海之力
|bp = 50
|dskill = 首消水符石盾

|evo = 264
|evoto = 002

|friend = 1
|diamond = 0
|newbie = 0
|source = 首選主角<br>20級抽獎
|stage = [[第一階段封印]]<br/>[[第二階段封印]]<br/>[[天界的門廊#涓滴堆積希望]]

|turn = 2
|def = 20
}}`

const card227 = `{{召喚獸
|{{{1|}}}
|name = 美猴王
|attr = 光
|rare = 5
|id = 227
|cost = 5
|race = 妖精類
|series = 中國神
|skill = 金睛火眼
|lskill = 金剛不壞
|refine1 = 召喚獸攻擊力 + 120
|refcost1 = 100
|refine2 = 召喚獸隊長技變為 金剛不壞 ‧ 強
|refcost2 = 200
|refine3 = 召喚獸生命力 + 380
|refcost3 = 350
|refine4 = 召喚獸主動技變為 金睛真火
|refcost4 = 600
|refstage = 金剛不壞孫大聖
|evo = 266,269,263,259,259
|evoto = 228
}}`

const skillActive = `{{技能
|{{{1|}}}
|type = skill

|name = 符石解放 ‧ 水
|effect = 引爆木符石造成敵全體水屬性傷害

|turn = 14
|minTurn = 5

|pet = 001,002,003,211
|rpet=
}}`

const skillLeader = `{{技能
|{{{1|}}}
|type = lskill

|name = 海之力
|effect = 水屬性攻擊力 1.5 倍

|pet = 001,002,176,177
}}`

const skillEnemy = `{{敵人技能
|{{{1|}}}
|id=909
|name=首消水符石盾
|effect=消除場上所有水符石才能對敵人造成攻擊傷害 (需要消除水符石及只計算首批消除的符石)
|detail=召喚師需要在首次消除符石時消除版面上所有的水符石及消除水符石，才能對敵人造成正常的攻擊傷害，未消除所有的水符石時，我方攻擊傷害減至 1 。
|icon=SI031.png
|link=屬性符石盾
}}<noinclude>[[Category:敵人技能模版]]</noinclude>`

const stagePage = `{{關卡名稱}}
{{地下城子關卡數據|name=誓言的重量 地獄級|attr={{A|A}}|sta=50|battle=7|exp=5000|limit=需完成一個聖地阿斯嘉特 Extra 關卡}}
{{系列關卡|name=聖地阿斯嘉特|stage={{DIcon1|1057|弗爾克范格女皇}}}}

==開放時間記錄==
{{開放時間記錄}}
{{Event2||2016/03/18 22:00|2016/03/19 23:59}}
{{Event2|遺跡特許|2017/09/01|2017/11/30}}

=={{TitleIcon|1077}} 誓言的重量 地獄級==
{{地下城信息|sta=50|battle=7|exp=5000}}
{{關卡數據標題}}
{{關卡數據|367|stage=1|damage=7752|turn=2{{初始CD|2}}|hp=1086570|def=660|coin=100|es=853}}
{{關卡數據|355|stage=|damage=3636|turn=1{{初始CD|1}}|hp=1655890|def=720|coin=2142|es=852}}
{{關卡數據|481|stage=2{{隨機}}|damage=15543|turn=2|hp=3452300|def=1020|coin=5543|es=428}}
{{關卡數據|482|stage=|damage=38642|turn=4{{初始CD|4}}|hp=3389470|def=950|coin=5543|es=937}}
{{關卡數據|1077|stage=7{{掉落|白金}}{{雙血}}|damage=17896|turn=2{{初始CD|2}}|hp=4609870|def=3670|coin=0|es=605}}
{{關卡數據|1077|stage=|damage=10363|turn=1|hp=8834220|def=3670|coin=15400|lv=1|es=622|attr=光}}
{{通關獎勵}}
{{通關獎勵|EV=Y|RE=Y|A1=424|A1U=1隻|A2=292|A2U=1隻}}
{{關卡成就|隊伍中只有火屬性的成員 (不包括隊伍技能)|隊長與戰友相同|隊伍中有 3 個或以上屬性的成員 (不包括隊伍技能)|}`

func page(title, text string) PageContent {
	return PageContent{Title: title, Wikitext: text, Timestamp: "2026-12-01T00:00:00Z"}
}

func TestParseCard001(t *testing.T) {
	c, err := ParseCard(page("Template:001", card001))
	if err != nil {
		t.Fatal(err)
	}
	if c.ID != 1 || c.Name != "莫莉" || c.Attr != "水" || c.Race != "人類" {
		t.Errorf("基本欄位錯誤：%+v", c)
	}
	if c.Star != 2 || c.Cost != 1 || c.MaxLevel != 5 || c.Series != "主角" {
		t.Errorf("星數/空間/等級/系列錯誤：%+v", c)
	}
	if c.HPMin != 76 || c.ATKMin != 42 || c.RECMin != 13 || c.HPMax != 129 || c.RECMax != 24 {
		t.Errorf("三圍錯誤：%+v", c)
	}
	if c.ActiveSkill != "符石解放 ‧ 水" || c.LeaderSkill != "海之力" {
		t.Errorf("技能名稱錯誤：%+v", c)
	}
	if c.EnemySkill != "首消水符石盾" || c.EnemyCD != 2 || c.EnemyDef != 20 {
		t.Errorf("敵方資訊錯誤：%+v", c)
	}
	if c.EvoTo != 2 {
		t.Errorf("EvoTo = %d，期望 2", c.EvoTo)
	}
	var mats []string
	json.Unmarshal([]byte(c.EvoMaterials), &mats)
	if len(mats) != 1 || mats[0] != "264" {
		t.Errorf("進化素材 = %v", mats)
	}
	var stages []string
	json.Unmarshal([]byte(c.SourceStages), &stages)
	if len(stages) != 3 || stages[2] != "天界的門廊" {
		t.Errorf("取得關卡 = %v", stages)
	}
	if c.Source != "首選主角\n20級抽獎" {
		t.Errorf("取得方式 = %q", c.Source)
	}
}

func TestParseCard227Refine(t *testing.T) {
	c, err := ParseCard(page("Template:227", card227))
	if err != nil {
		t.Fatal(err)
	}
	var refines []map[string]any
	if err := json.Unmarshal([]byte(c.Refine), &refines); err != nil {
		t.Fatalf("Refine JSON 解析失敗：%v", err)
	}
	if len(refines) != 4 {
		t.Fatalf("昇華條目 = %d，期望 4", len(refines))
	}
	if !strings.Contains(refines[3]["effect"].(string), "金睛真火") {
		t.Errorf("昇華4 效果 = %v", refines[3]["effect"])
	}
}

func TestParseSkills(t *testing.T) {
	s, err := ParseSkill(page("Template:符石解放 ‧ 水", skillActive))
	if err != nil {
		t.Fatal(err)
	}
	if s.Kind != "active" || s.Name != "符石解放 ‧ 水" || s.MaxCD != 14 || s.MinCD != 5 {
		t.Errorf("主動技錯誤：%+v", s)
	}
	var pets []string
	json.Unmarshal([]byte(s.Refs), &pets)
	if len(pets) != 4 {
		t.Errorf("pet = %v", pets)
	}

	ls, err := ParseSkill(page("Template:海之力", skillLeader))
	if err != nil {
		t.Fatal(err)
	}
	if ls.Kind != "leader" || ls.Name != "海之力" {
		t.Errorf("隊長技錯誤：%+v", ls)
	}
}

func TestParseEnemySkill(t *testing.T) {
	s, err := ParseEnemySkill(page("Template:首消水符石盾", skillEnemy))
	if err != nil {
		t.Fatal(err)
	}
	if s.Kind != "enemy" || s.SrcID != "909" || s.Family != "屬性符石盾" || s.Icon != "SI031.png" {
		t.Errorf("敵技錯誤：%+v", s)
	}
	if !strings.Contains(s.Detail, "我方攻擊傷害減至 1") {
		t.Errorf("詳細說明 = %q", s.Detail)
	}
}

func TestParseRejectsUnresolvedTemplateNames(t *testing.T) {
	// 存取器模板：name 由呼叫端參數展開，原文含 {{#switch}}，不是具體技能。
	acc := `{{技能|type=skill|name={{#switch:{{{id|}}}|1=變身|#default=變身}}|effect=變身}}`
	if _, err := ParseSkill(page("Template:變身", acc)); err == nil {
		t.Error("含未展開模板語法的技能名稱應被拒絕")
	}
	accEnemy := `{{敵人技能|id={{#if:{{{2|}}}|1}}|name=問號符石{{#switch:{{{2}}}|97=4 ‧ 5%}}|effect=x}}`
	if _, err := ParseEnemySkill(page("Template:問號符石", accEnemy)); err == nil {
		t.Error("含未展開模板語法的敵技名稱應被拒絕")
	}

	// link 指向自身模板頁（link=Template:XXX）時不是家族頁，Family 應清空。
	selfLink := `{{敵人技能|id=1509|name=(3回攻擊減半)|effect=攻擊力減半|link=Template:(3回攻擊減半)}}`
	s, err := ParseEnemySkill(page("Template:(3回攻擊減半)", selfLink))
	if err != nil {
		t.Fatal(err)
	}
	if s.Family != "" {
		t.Errorf("self link 應清空，得到 Family=%q", s.Family)
	}

	// link=敵人技能/NNN 是轉引頁，不是家族頁。
	transclusion := `{{敵人技能|id=50|name=轉引敵技|effect=x|link=敵人技能/50}}`
	s2, err := ParseEnemySkill(page("Template:轉引敵技", transclusion))
	if err != nil {
		t.Fatal(err)
	}
	if s2.Family != "" {
		t.Errorf("敵人技能/NNN 轉引應清空，得到 Family=%q", s2.Family)
	}
}

func TestParseStagePage(t *testing.T) {
	stages, err := ParseStagePage(page("一諾千金", stagePage))
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 1 {
		t.Fatalf("子關卡數 = %d，期望 1", len(stages))
	}
	st := stages[0]
	if st.Name != "誓言的重量 地獄級" || st.Category != "地獄級" {
		t.Errorf("關卡名稱/分類錯誤：%+v", st)
	}
	if st.Stamina != 50 || st.Battles != 7 || st.Exp != 5000 {
		t.Errorf("體力/層數/經驗錯誤：%+v", st)
	}
	if !strings.Contains(st.LimitText, "Extra") {
		t.Errorf("限制 = %q", st.LimitText)
	}
	if st.Series != "聖地阿斯嘉特" {
		t.Errorf("系列 = %q", st.Series)
	}
	if st.Attr != "全" {
		t.Errorf("關卡屬性 = %q（{{A|A}} 應對映 全）", st.Attr)
	}
	if len(st.Waves) != 6 {
		t.Fatalf("波次 = %d，期望 6", len(st.Waves))
	}
	wantRounds := []string{"1", "1", "2", "2", "7-1", "7-2"}
	for i, wantR := range wantRounds {
		if st.Waves[i].Round != wantR {
			t.Errorf("Wave[%d].Round = %q，期望 %q", i, st.Waves[i].Round, wantR)
		}
	}
	// R1 同場雙敵應標記「同場」，R2 兩候選都應標記「隨機」
	if !hasWaveFlag(st.Waves[0], "同場") || !hasWaveFlag(st.Waves[1], "同場") {
		t.Errorf("R1 兩隻敵人應都標記「同場」：%v / %v", st.Waves[0].Flags, st.Waves[1].Flags)
	}
	if !hasWaveFlag(st.Waves[2], "隨機") || !hasWaveFlag(st.Waves[3], "隨機") {
		t.Errorf("R2 兩個候選都應標記「隨機」：%v / %v", st.Waves[2].Flags, st.Waves[3].Flags)
	}
	w := st.Waves[0]
	if w.CardID != 367 || w.HP != "1086570" || w.Damage != "7752" || w.Def != "660" || w.CD != "2" {
		t.Errorf("W1 數值錯誤：%+v", w)
	}
	if len(w.ESIDs) != 1 || w.ESIDs[0] != "853" {
		t.Errorf("W1 es = %v", w.ESIDs)
	}
	if !strings.Contains(w.Note, "初始CD 2") {
		t.Errorf("W1 note = %q", w.Note)
	}
	last := st.Waves[5]
	if last.Attr != "光" || len(last.ESIDs) != 1 || last.ESIDs[0] != "622" {
		t.Errorf("BOSS 波次錯誤：%+v", last)
	}
	boss := st.Waves[4]
	found := false
	for _, f := range boss.Flags {
		if f == "雙血" {
			found = true
		}
	}
	if !found {
		t.Errorf("BOSS 缺少雙血標記：%v", boss.Flags)
	}
	if st.OpenRecord == "" || !strings.Contains(st.OpenRecord, "2016/03/18") {
		t.Errorf("開放記錄 = %q", st.OpenRecord)
	}
	if !strings.Contains(st.Rewards, "424") {
		t.Errorf("獎勵 = %q", st.Rewards)
	}
}

func TestParseStageMultiSubstage(t *testing.T) {
	// 兩個子關卡（地獄級＋Extra）共用一頁
	multi := `{{地下城子關卡數據|name=某地獄級|sta=50|battle=4}}
{{關卡數據|100|stage=1|damage=1000|turn=1|hp=100}}
{{關卡數據|101|stage=2|damage=2000|turn=2|hp=200}}
{{地下城子關卡數據|name=某Extra|sta=30|battle=2}}
{{關卡數據|102|stage=1|damage=3000|turn=1|hp=300}}`
	stages, err := ParseStagePage(page("某關卡", multi))
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 2 {
		t.Fatalf("子關卡數 = %d，期望 2", len(stages))
	}
	if stages[0].Name != "某地獄級" || len(stages[0].Waves) != 2 {
		t.Errorf("第一關：%+v", stages[0])
	}
	if stages[1].Name != "某Extra" || len(stages[1].Waves) != 1 {
		t.Errorf("第二關：%+v", stages[1])
	}
	if stages[0].Category != "地獄級" {
		t.Errorf("分類 = %q", stages[0].Category)
	}
}

func TestParseCardSpecialForms(t *testing.T) {
	transform := `{{召喚獸|id=2049|name=變身卡|attr=暗|race=神族|rare=7|skill=幽冥結界|skill2=變身|change=2050|evofrom=1174|lskill=海之力}}`
	c, err := ParseCard(page("Template:2049", transform))
	if err != nil {
		t.Fatal(err)
	}
	if c.ActiveSkill != "幽冥結界" || c.ActiveSkill2 != "" {
		t.Errorf("變身卡技能 = %q / %q", c.ActiveSkill, c.ActiveSkill2)
	}
	if c.TransformTo != 2050 || c.EvoFrom != 1174 {
		t.Errorf("TransformTo=%d EvoFrom=%d，期望 2050/1174", c.TransformTo, c.EvoFrom)
	}

	dual := `{{召喚獸|id=2760|name=雙技卡|attr=暗|race=魔族|rare=8|skill=幽冥結界 ‧ 魔之加冕|skill2=烈毒魔境}}`
	c2, err := ParseCard(page("Template:2760", dual))
	if err != nil {
		t.Fatal(err)
	}
	if c2.ActiveSkill2 != "烈毒魔境" {
		t.Errorf("ActiveSkill2 = %q", c2.ActiveSkill2)
	}

	merged := `{{召喚獸|id=1720|name=貝塔|attr=火|race=機械族|rare=6|skill=A|merge=1723|mergeto=1725}}`
	c3, err := ParseCard(page("Template:1720", merged))
	if err != nil {
		t.Fatal(err)
	}
	if c3.MergeTo != 1725 {
		t.Errorf("MergeTo = %d", c3.MergeTo)
	}

	result := `{{召喚獸|id=1725|name=合體卡|attr=火|race=機械族|rare=7|skill=A|mergefrom=1720,1723}}`
	c4, err := ParseCard(page("Template:1725", result))
	if err != nil {
		t.Fatal(err)
	}
	var parts []string
	if err := json.Unmarshal([]byte(c4.MergeFrom), &parts); err != nil || len(parts) != 2 || parts[0] != "1720" {
		t.Errorf("MergeFrom = %q（%v）", c4.MergeFrom, err)
	}
}

func TestParseSkillKindsAndEP(t *testing.T) {
	cskill := `{{技能|type=cskill|name=強化傳承 ‧ 火|effect=全隊攻擊力提升|level=50|pet1=101|pet2=201,202}}`
	s, err := ParseSkill(page("Template:強化傳承 ‧ 火", cskill))
	if err != nil {
		t.Fatal(err)
	}
	if s.Kind != "combo" || s.Subtype != "cskill" {
		t.Errorf("cskill kind = %q", s.Kind)
	}
	var refs []string
	if err := json.Unmarshal([]byte(s.Refs), &refs); err != nil || len(refs) != 3 {
		t.Errorf("cskill refs = %v（%v）", refs, err)
	}

	refskill := `{{技能|type=refskill|name=菩提梵天 ‧ 強|effect=引爆木符石|turn=21|minTurn=10|rpet=749}}`
	rs, err := ParseSkill(page("Template:菩提梵天 ‧ 強", refskill))
	if err != nil {
		t.Fatal(err)
	}
	if rs.Kind != "active" || rs.MaxCD != 21 || rs.MinCD != 10 {
		t.Errorf("refskill = %+v", rs)
	}

	epSkill := `{{技能|type=skill|name=EP技|effect=造成傷害|turn=0|minTurn=0|ep=12|minEp=7}}`
	ep, err := ParseSkill(page("Template:EP技", epSkill))
	if err != nil {
		t.Fatal(err)
	}
	if ep.MaxEP != 12 || ep.MinEP != 7 || ep.MaxCD != 0 {
		t.Errorf("EP 技能 = %+v", ep)
	}
}

func TestParseStageVariants(t *testing.T) {
	// 簡體模板名、{{A|0,1}} 屬性代碼、esk 誤字、note 內 {{ES|n}}、煉獄級分類
	text := `{{地下城子关卡数据|name=測試 煉獄級|attr={{A|0,1}}|sta=40|battle=2}}
{{地下城信息|sta=40|battle=2}}
{{關卡數據|100|stage=1|damage=1000|turn=1{{初始CD|2}}|hp=100|es=11,12|esk=13|note=開場{{ES|14}}}}
{{關卡數據|101|stage=2|damage=2000|turn=2|hp=200|attr={{A|4}}}}`
	stages, err := ParseStagePage(page("測試關卡", text))
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 1 {
		t.Fatalf("子關卡數 = %d", len(stages))
	}
	st := stages[0]
	if st.Name != "測試 煉獄級" || st.Category != "煉獄級" {
		t.Errorf("名稱/分類 = %q / %q", st.Name, st.Category)
	}
	if st.Attr != "水/火" {
		t.Errorf("關卡屬性 = %q", st.Attr)
	}
	if len(st.Waves) != 2 {
		t.Fatalf("波次 = %d", len(st.Waves))
	}
	w := st.Waves[0]
	esSet := map[string]bool{}
	for _, id := range w.ESIDs {
		esSet[id] = true
	}
	for _, want := range []string{"11", "12", "13", "14"} {
		if !esSet[want] {
			t.Errorf("ESIDs = %v，缺少 %s", w.ESIDs, want)
		}
	}
	if !strings.Contains(w.Note, "初始CD 2") || !strings.Contains(w.Note, "開場") {
		t.Errorf("note = %q", w.Note)
	}
	if st.Waves[1].Attr != "暗" {
		t.Errorf("W2 屬性 = %q", st.Waves[1].Attr)
	}
}

func TestParseStageCorridor(t *testing.T) {
	text := `{{無限迴廊關卡名稱|name=信念之路}}
{{無限迴廊關卡數據|name=信念之路|attr={{A|A}}|battle=3}}
{{關卡數據|100|stage=1|damage=1|turn=1|hp=1}}
{{關卡數據|101|stage=2|damage=1|turn=1|hp=1}}
{{關卡數據|102|stage=3|damage=1|turn=1|hp=1}}`
	stages, err := ParseStagePage(page("信念之路", text))
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 1 {
		t.Fatalf("子關卡數 = %d", len(stages))
	}
	st := stages[0]
	if st.Battles != 3 || st.Attr != "全" || len(st.Waves) != 3 {
		t.Errorf("輪迴關卡 = %+v", st)
	}
}

func TestParseStageEnhanceSegments(t *testing.T) {
	// 昇華關卡頁：外層昇華關卡數據＋多段地下城信息；nowiki 內容須忽略；
	// 獎勵只屬於所在段落，不可累積到後面的子關卡。
	text := `<nowiki>
==不存在的段落==
{{關卡數據|999|stage=1|damage=9999|turn=9|hp=9999}}
</nowiki>
{{昇華關卡數據|name=金剛不壞孫大聖|sta=25|battle=2}}
==第一階段==
{{地下城信息|sta=25|battle=2|limit=只可出戰 5 隻召喚獸}}
{{關卡數據|501|stage=1|damage=100|turn=1|hp=1000}}
{{關卡數據|502|stage=2|damage=200|turn=2|hp=2000}}
{{通關獎勵|A1=10|A1U=1隻}}
==第二階段==
{{地下城信息|sta=30|battle=2}}
{{關卡數據|503|stage=1|damage=300|turn=1|hp=3000}}
{{關卡數據|504|stage=2|damage=400|turn=2|hp=4000}}
{{通關獎勵|A1=20|A1U=1隻}}`
	stages, err := ParseStagePage(page("昇華關卡", text))
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 2 {
		t.Fatalf("子關卡數 = %d，期望 2（nowiki 內容不得算入）", len(stages))
	}
	first := stages[0]
	if first.Name != "金剛不壞孫大聖" {
		t.Errorf("第一段名稱 = %q（應配對外層子關卡名）", first.Name)
	}
	if first.Stamina != 25 || first.Battles != 2 || len(first.Waves) != 2 {
		t.Errorf("第一段 = %+v", first)
	}
	if first.Waves[0].CardID != 501 {
		t.Errorf("第一段 W1 = %+v（nowiki 波次不得混入）", first.Waves[0])
	}
	if !strings.Contains(first.LimitText, "只可出戰 5 隻召喚獸") {
		t.Errorf("第一段限制 = %q", first.LimitText)
	}
	if !strings.Contains(first.Rewards, `"A1":"10"`) {
		t.Errorf("第一段獎勵 = %q", first.Rewards)
	}
	second := stages[1]
	if second.Name != "第二階段" || second.Stamina != 30 || len(second.Waves) != 2 {
		t.Errorf("第二段 = %+v", second)
	}
	if strings.Contains(second.Rewards, `"A1":"10"`) {
		t.Errorf("第一段獎勵不應累積到第二段：%q", second.Rewards)
	}
	if !strings.Contains(second.Rewards, `"A1":"20"`) {
		t.Errorf("第二段獎勵 = %q", second.Rewards)
	}
}

func TestParseStageHeadingPairing(t *testing.T) {
	// 外層子關卡列顺序與內層段落順序不同：以標題配對，避免名稱位移。
	text := `{{地下城子關卡數據|name=甲 地獄級|sta=50|battle=1}}
{{地下城子關卡數據|name=乙 夢魘級|sta=60|battle=1}}
==乙 夢魘級==
{{地下城信息|sta=60|battle=1}}
{{關卡數據|1|stage=1|damage=1|turn=1|hp=1}}
==甲 地獄級==
{{地下城信息|sta=50|battle=1}}
{{關卡數據|2|stage=1|damage=1|turn=1|hp=1}}`
	stages, err := ParseStagePage(page("多版本關卡", text))
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 2 {
		t.Fatalf("子關卡數 = %d，期望 2", len(stages))
	}
	if stages[0].Name != "乙 夢魘級" || stages[0].Waves[0].CardID != 1 {
		t.Errorf("第一段 = %q / 波次 %+v", stages[0].Name, stages[0].Waves)
	}
	if stages[1].Name != "甲 地獄級" || stages[1].Waves[0].CardID != 2 {
		t.Errorf("第二段 = %q / 波次 %+v", stages[1].Name, stages[1].Waves)
	}
}

func TestParseStageTabberDedupNames(t *testing.T) {
	// 同名段落（tabber 多版本）以序號區分 (page,name) 唯一鍵。
	text := `==同一版本==
{{地下城信息|sta=10|battle=1}}
{{關卡數據|1|stage=1|damage=1|turn=1|hp=1}}
==同一版本==
{{地下城信息|sta=10|battle=1}}
{{關卡數據|2|stage=1|damage=1|turn=1|hp=1}}`
	stages, err := ParseStagePage(page("Tabber頁", text))
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 2 {
		t.Fatalf("子關卡數 = %d，期望 2", len(stages))
	}
	if stages[0].Name != "同一版本" || stages[1].Name != "同一版本（2）" {
		t.Errorf("名稱去重 = %q / %q", stages[0].Name, stages[1].Name)
	}
}

func TestParseStageGuildCorridor(t *testing.T) {
	text := `{{公會無限迴廊關卡數據|name=公會輪迴|sta2=10|battle=2}}
{{關卡數據|1|stage=1|damage=1|turn=1|hp=1}}
{{關卡數據|2|stage=2|damage=1|turn=1|hp=1}}`
	stages, err := ParseStagePage(page("公會輪迴頁", text))
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 1 {
		t.Fatalf("子關卡數 = %d", len(stages))
	}
	st := stages[0]
	if st.Name != "公會輪迴" || st.Stamina != 10 || st.Battles != 2 || len(st.Waves) != 2 {
		t.Errorf("公會輪迴 = %+v", st)
	}
}

func TestParseStageLimits(t *testing.T) {
	// limit 內的 RL 回合上限、非數字 sta（道具消耗）、回合上限模板。
	text := `{{地下城子關卡數據|name=限制關卡|sta={{Item|9|1}}|battle=1|limit={{RL|30|2}}}}
{{回合上限|20}}
{{關卡數據|1|stage=1|damage=1|turn=1|hp=1}}`
	stages, err := ParseStagePage(page("限制頁", text))
	if err != nil {
		t.Fatal(err)
	}
	st := stages[0]
	for _, want := range []string{"回合上限 30，每層 +2", "道具9×1", "回合上限 20"} {
		if !strings.Contains(st.LimitText, want) {
			t.Errorf("LimitText = %q，缺少 %q", st.LimitText, want)
		}
	}
	if st.Stamina != 0 {
		t.Errorf("Stamina = %d，期望 0（非數字消耗應轉入 LimitText）", st.Stamina)
	}
}

func TestParseStageAnnotations(t *testing.T) {
	// {{關卡數據注釋}} 引用場景技能（{{特性|技能|<id>}}）與敵技（{{ES|n}}）。
	text := `{{地下城子關卡數據|name=注記 災厄級|sta=60|battle=4}}
{{地下城信息|sta=60|battle=4}}
{{關卡數據注釋|R1-R3 {{特性|技能|10964}}}}
{{關卡數據|100|stage=1|damage=1|turn=1|hp=1}}
{{關卡數據|101|stage=2|damage=1|turn=1|hp=1}}
{{關卡數據注釋|R4 {{特性|技能|10965}}|{{ES|842}} 進場額外注記}}
{{關卡數據|102|stage=3|damage=1|turn=1|hp=1}}
{{關卡數據|103|stage=4|damage=1|turn=1|hp=1}}`
	stages, err := ParseStagePage(page("注記關卡", text))
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 1 {
		t.Fatalf("子關卡數 = %d，期望 1", len(stages))
	}
	st := stages[0]
	if len(st.Waves) != 4 {
		t.Fatalf("注記不得佔用波次：波次 = %d", len(st.Waves))
	}
	if st.Raw == "" {
		t.Fatal("含注記的關卡 Raw 不應為空")
	}
	var ann struct {
		Notes      []string `json:"notes"`
		SceneESIDs []string `json:"scene_es_ids"`
		ESIDs      []string `json:"es_ids"`
	}
	if err := json.Unmarshal([]byte(st.Raw), &ann); err != nil {
		t.Fatalf("Raw 不是合法 JSON：%v（%q）", err, st.Raw)
	}
	if len(ann.SceneESIDs) != 2 || ann.SceneESIDs[0] != "10964" || ann.SceneESIDs[1] != "10965" {
		t.Errorf("場景技能 id = %v，期望 [10964 10965]", ann.SceneESIDs)
	}
	if len(ann.ESIDs) != 1 || ann.ESIDs[0] != "842" {
		t.Errorf("注記敵技 id = %v，期望 [842]", ann.ESIDs)
	}
	joined := strings.Join(ann.Notes, "｜")
	if !strings.Contains(joined, "R1-R3") || !strings.Contains(joined, "10964") {
		t.Errorf("第一段注記 = %v", ann.Notes)
	}
	if !strings.Contains(joined, "進場額外注記") {
		t.Errorf("第二段注記 = %v", ann.Notes)
	}
}

func TestParseStageAnnotationMarkers(t *testing.T) {
	// 頂層場景技能標記、裸 ES<id> 文字，以及注記不得累積到下一段。
	text := `{{地下城子關卡數據|name=甲 地獄級|sta=50|battle=1}}
{{地下城信息|sta=50|battle=1}}
{{場景技能|11001}}
{{關卡數據注釋|開場壓力 ES10999}}
{{關卡數據|1|stage=1|damage=1|turn=1|hp=1}}
{{地下城子關卡數據|name=乙 夢魘級|sta=60|battle=1}}
{{地下城信息|sta=60|battle=1}}
{{關卡數據|2|stage=1|damage=1|turn=1|hp=1}}`
	stages, err := ParseStagePage(page("標記關卡", text))
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 2 {
		t.Fatalf("子關卡數 = %d，期望 2", len(stages))
	}
	var first struct {
		Notes      []string `json:"notes"`
		SceneESIDs []string `json:"scene_es_ids"`
		ESIDs      []string `json:"es_ids"`
	}
	if err := json.Unmarshal([]byte(stages[0].Raw), &first); err != nil {
		t.Fatalf("第一段 Raw = %q（%v）", stages[0].Raw, err)
	}
	if len(first.SceneESIDs) != 1 || first.SceneESIDs[0] != "11001" {
		t.Errorf("場景技能標記 = %v", first.SceneESIDs)
	}
	if len(first.ESIDs) != 1 || first.ESIDs[0] != "10999" {
		t.Errorf("裸 ES 標記 = %v", first.ESIDs)
	}
	if !strings.Contains(strings.Join(first.Notes, "｜"), "開場壓力") {
		t.Errorf("注記 = %v", first.Notes)
	}
	if stages[1].Raw != "" {
		t.Errorf("第二段不應繼承第一段注記：%q", stages[1].Raw)
	}
}

func TestParseStageWithoutAnnotations(t *testing.T) {
	text := `{{地下城子關卡數據|name=無注記|sta=10|battle=1}}
{{地下城信息|sta=10|battle=1}}
{{關卡數據|1|stage=1|damage=1|turn=1|hp=1}}`
	stages, err := ParseStagePage(page("無注記頁", text))
	if err != nil {
		t.Fatal(err)
	}
	if stages[0].Raw != "" {
		t.Errorf("無注記關卡的 Raw 應為空，得到 %q", stages[0].Raw)
	}
}

func TestParseCardInvalid(t *testing.T) {
	_, err := ParseCard(page("Template:123", "{{技能|name=X}}"))
	if err == nil {
		t.Error("非召喚獸模板應回傳錯誤")
	}
	_, err = ParseSkill(page("Template:123", "{{召喚獸|name=X}}"))
	if err == nil {
		t.Error("非技能模板應回傳錯誤")
	}
	_ = model.Card{} // 保持 model 匯入
}

func TestParseFeatureSceneSkills(t *testing.T) {
	raw := `{{{{{1|}}}
|#switch:{{{1|}}}
|迷霧=其他說明
|技能='''「場景技能」'''：<font color=yellow>{{#switch:{{{2|}}}
  |#default={{ {{{2|}}}}}
  |10007=每回合隨機霧化 1 個位置
  |10097=
  |10401={{WS10401}}
  |10537={{WS10550}}
  |10659=• 若移動符石前<br>  隊伍生命力為 <80%<br>⇒ 全隊攻擊力變 0
}}</font>
|枯藤=不應被當成場景技
}}`
	skills, remaps, err := ParseFeatureSceneSkills(page("Template:特性", raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 2 {
		t.Fatalf("ParseFeatureSceneSkills 筆數 = %d，want 2 (%+v)", len(skills), skills)
	}
	if skills[0].SrcID != "10007" || skills[0].WikiPage != "Template:特性#10007" || skills[0].Name != "每回合隨機霧化 1 個位置" {
		t.Errorf("10007 解析異常：%+v", skills[0])
	}
	if skills[1].SrcID != "10659" || !strings.Contains(skills[1].Effect, "<80%") {
		t.Errorf("10659 不應遺失 <80%%：%+v", skills[1])
	}
	if remaps["10537"] != "10550" || len(remaps) != 1 {
		t.Errorf("remaps = %v，want map[10537:10550]", remaps)
	}
}
