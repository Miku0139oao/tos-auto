package render

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestWrapText(t *testing.T) {
	lines := wrapText("這是一段很長的中文技能說明，用來測試換行是否會依照寬度斷行。", 10)
	if len(lines) < 2 {
		t.Fatalf("換行結果 = %v，期望多行", lines)
	}
	for _, ln := range lines {
		if w := textEm(ln); w > 10.001 {
			t.Errorf("行寬 %.2f 超過上限：%q", w, ln)
		}
	}
	// ASCII 詞不應被切開
	lines = wrapText("deal massive damage to all enemies", 12)
	for _, ln := range lines {
		if strings.Contains(ln, "mass") && !strings.Contains(ln, "massive") {
			t.Errorf("ASCII 詞被切開：%q", ln)
		}
	}
}

func TestSVGDeterministicAndEscaped(t *testing.T) {
	spec := CardSpec{
		Kind: "card", Name: "測試 <A&B>", Subtitle: "水 / 人類", Attr: "水", Icon: "水",
		Stats:    []Stat{{Label: "HP", Value: "100"}},
		Sections: []Section{{Title: "效果", Lines: []string{"造成 <傷害> & 回復"}}},
		Chips:    []string{"固定版面", "無視拼圖盾"},
		Footer:   "資料版本 schema=4",
	}
	a := SVG(spec)
	b := SVG(spec)
	if a != b {
		t.Error("同一 spec 兩次渲染結果不同（非確定性）")
	}
	if !strings.Contains(a, "&lt;A&amp;B&gt;") {
		t.Errorf("名稱未做 XML 轉義：%s", a[:200])
	}
	if !strings.Contains(a, "&lt;傷害&gt; &amp; 回復") {
		t.Error("內文未做 XML 轉義")
	}
	if !strings.HasPrefix(a, "<svg") || !strings.HasSuffix(a, "</svg>") {
		t.Error("SVG 結構不完整")
	}
	if !strings.Contains(a, `height="`) || !strings.Contains(a, `viewBox="0 0 900`) {
		t.Error("缺少尺寸資訊")
	}
}

func TestSVGPortraitLayout(t *testing.T) {
	spec := CardSpec{
		Kind: "card", ID: "#001", Name: "莫莉", Subtitle: "#001 · 水 / 人類",
		Attr: "水", Portrait: "data:image/webp;base64,UklGRg==",
		Stats: []Stat{{Label: "HP", Value: "100"}},
	}
	out := SVG(spec)
	if !strings.Contains(out, `<image `) {
		t.Error("有 Portrait 時應輸出 <image>")
	}
	if !strings.Contains(out, `href="data:image/webp;base64,UklGRg=="`) {
		t.Error("角色圖 data URI 未嵌入")
	}
	if !strings.Contains(out, `clip-path="url(#portrait-001)"`) {
		t.Error("角色圖缺少圓角裁切")
	}
	if strings.Contains(out, `<circle cx="78`) {
		t.Error("有角色圖時不應再畫屬性幾何圖徽")
	}

	plain := SVG(CardSpec{Kind: "card", ID: "#001", Name: "莫莉", Attr: "水", Icon: "水"})
	if strings.Contains(plain, `<image `) {
		t.Error("沒有 Portrait 時不應輸出 <image>")
	}
	if !strings.Contains(plain, `<circle cx="78.0" cy="70.0" r="21"`) {
		t.Error("沒有角色圖時應保留屬性幾何圖徽")
	}
}

func TestSVGLongNameCompressed(t *testing.T) {
	long := SVG(CardSpec{Kind: "enemy", ID: "ES1", Name: strings.Repeat("長", 60), Attr: "水"})
	if !strings.Contains(long, `textLength="630"`) || !strings.Contains(long, `lengthAdjust="spacingAndGlyphs"`) {
		t.Error("超長名稱應以 textLength 壓縮")
	}
	short := SVG(CardSpec{Kind: "enemy", ID: "ES1", Name: "短名", Attr: "水"})
	if strings.Contains(short, "textLength=") {
		t.Error("短名稱不應壓縮")
	}
}

func TestUpdateManifestMerges(t *testing.T) {
	dir := t.TempDir()
	m := &Manifest{Items: map[string]ManifestItem{
		"card:1": {File: "card-1.svg", Hash: "a"},
	}}
	if err := m.Save(dir); err != nil {
		t.Fatal(err)
	}
	if err := UpdateManifest(dir, func(m *Manifest) {
		m.Items["card:2"] = ManifestItem{File: "card-2.svg", Hash: "b"}
	}); err != nil {
		t.Fatal(err)
	}
	got, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 2 || got.Items["card:1"].Hash != "a" {
		t.Errorf("UpdateManifest 應保留既有項目：%+v", got.Items)
	}
	if _, err := os.Stat(dir + "/.manifest.lock"); err == nil {
		t.Error("鎖檔應在更新後移除")
	}
}

func TestSVGOpaque(t *testing.T) {
	spec := CardSpec{Kind: "card", ID: "#001", Name: "測試", Attr: "水"}
	opaque, w, h := SVGOpaque(spec)
	if !strings.Contains(opaque, `<rect width="900"`) || !strings.Contains(opaque, `fill="#09090b"`) {
		t.Error("SVGOpaque 應先鋪滿畫布底色")
	}
	plain, w2, h2 := SVGSize(spec)
	if w != w2 || h != h2 || w <= 0 || h <= 0 {
		t.Errorf("尺寸不一致：opaque=%dx%d plain=%dx%d", w, h, w2, h2)
	}
	if strings.Contains(plain, `fill="#09090b"`) {
		t.Error("一般 SVG 不應有滿版底色")
	}
}

func TestReflowSkillText(t *testing.T) {
	raw := "1 回合內\n全隊攻擊力 2 倍；\n將所有符石\n轉化為\n水符石。\nI. 額外增加 2 Combo"
	got := ReflowSkillText(raw)
	want := []string{
		"1 回合內",
		"全隊攻擊力 2 倍；",
		"將所有符石轉化為水符石。",
		"I. 額外增加 2 Combo",
	}
	if len(got) != len(want) {
		t.Fatalf("ReflowSkillText = %#v，期望 %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q，期望 %q", i, got[i], want[i])
		}
	}
}

func TestStructuredBlocksAndWaves(t *testing.T) {
	spec := CardSpec{
		Kind: "stage", ID: "ST-1", Name: "結構化測試", Attr: "暗",
		Badges: []Badge{{Text: "ST-1", Mono: true}, {Text: "暗", Tone: "attr"}},
		Stats:  []Stat{{Label: "體力", Value: "50"}, {Label: "層數", Value: "3", Sub: "含雙血共 4 敵"}},
		Alert:  "入場限制：僅限魔族",
		Waves: []WaveBlock{
			{
				Label: "R7-1", Group: "7", CardID: 99, EnemyName: "Boss", Attr: "暗", HP: "385,000,000,000", ATK: "99,999", CD: "1",
				IsBoss: true, Flags: []string{"雙血"},
				Skills: []EnemySkillTag{{Name: "先攻", Tier: "critical"}, {Name: "拼圖盾", Tier: "shield"}},
			},
			{
				Label: "R7-2", Group: "7", CardID: 99, EnemyName: "Boss", Attr: "暗", HP: "420,000,000,000", ATK: "120,000", CD: "1",
				IsBoss: true,
			},
		},
		WavePortraits: map[int]string{99: "data:image/png;base64,AAAA"},
		Extras: []ExtraList{
			{Tag: "成就", Title: "關卡成就", Tone: "muted", Items: []string{"・成就1"}},
			{Tag: "獎勵", Title: "通關獎勵", Tone: "soft", Items: []string{"・獎勵1"}},
		},
	}
	out, w, h := SVGSize(spec)
	if w != 900 || h <= 220 {
		t.Fatalf("畫布尺寸異常：%dx%d", w, h)
	}
	for _, want := range []string{"ST-1", "入場限制", "僅限魔族", "BOSS", "R7-1", "R7-2", "共 1 層（2 筆敵人）", "385,000,000,000", "先攻", "拼圖盾", "成就1", "獎勵1", `<use href="#wimg-ST-1-99"`, `tos-ai.app`, `url(#boss-wash-`} {
		if !strings.Contains(out, want) {
			t.Errorf("缺少結構元素 %q", want)
		}
	}
	if TemplateVersion == "" {
		t.Error("TemplateVersion 不應為空")
	}

	lightSpec := spec
	lightSpec.Theme = "light"
	lightOut, lw, lh := SVGOpaque(lightSpec)
	if lw != 900 || lh != h {
		t.Errorf("淺色版尺寸不一致：%dx%d vs %dx%d", lw, lh, w, h)
	}
	if !strings.Contains(lightOut, `fill="#fafafa"`) || !strings.Contains(lightOut, `fill="#ffffff"`) {
		t.Error("淺色版應使用淺色背景與白色主卡")
	}
}

func TestManifestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	if m.Items == nil {
		t.Fatal("新 manifest 的 Items 不應為 nil")
	}
	m.Items["card:1"] = ManifestItem{
		File: "card-1.svg", Kind: "card", Key: "card:1",
		Hash: "abc123", DataVersion: "schema=4", GeneratedAt: "2026-12-10T00:00:00Z", Bytes: 10,
	}
	if err := m.Save(dir); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(ManifestPath(dir))
	if err != nil || !json.Valid(raw) {
		t.Fatalf("manifest 不是合法 JSON：%v", err)
	}
	m2, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := m2.Items["card:1"]; got.Hash != "abc123" || got.File != "card-1.svg" {
		t.Errorf("round-trip 後資料不符：%+v", got)
	}
}

func TestStageEnemySkillIconsSVG(t *testing.T) {
	if TemplateVersion != "render-v4" {
		t.Fatalf("TemplateVersion = %q，期望 render-v4", TemplateVersion)
	}
	spec := CardSpec{
		Kind: "stage", ID: "ST-ICON", Name: "敵技圖示測試", Attr: "光",
		Waves: []WaveBlock{
			{
				Label: "R1", Group: "1", EnemyName: "小怪", Attr: "光", HP: "100", ATK: "10",
				Skills: []EnemySkillTag{
					{Name: "單圖示", Tier: "critical", Icons: []string{"SKI089.png"}},
					{Name: "雙圖示三進", Tier: "shield", Icons: []string{"SKI013.png", "SKI089.png", "SKI999.png"}},
					{Name: "缺圖退回", Tier: "hazard", Icons: []string{"MISSING.png"}},
					{Name: "一般點退回", Tier: "normal"},
				},
			},
			{
				Label: "R2", Group: "2", EnemyName: "二層怪", Attr: "暗", HP: "200", ATK: "20",
				Skills: []EnemySkillTag{
					{Name: "複用圖示", Tier: "normal", Icons: []string{"SKI089.png"}},
				},
			},
		},
		SkillIcons: map[string]string{
			"SKI089.png": "data:image/png;base64,ICON89",
			"SKI013.png": "data:image/png;base64,ICON13",
			"SKI999.png": "data:image/png;base64,ICON99",
			"UNUSED.png": "data:image/png;base64,UNUSED",
		},
	}

	out := SVG(spec)
	// SKI013.png < SKI089.png 依字典序對應 esic-ST-ICON-1、esic-ST-ICON-2（含圖卡 cid 避免多圖同頁撞名）
	const id1, id2 = "esic-ST-ICON-1", "esic-ST-ICON-2"
	if strings.Count(out, `id="`+id1+`"`) != 1 || strings.Count(out, `id="`+id2+`"`) != 1 {
		t.Errorf("每個實際使用的敵技圖示應只在 <defs> 定義一次")
	}
	if !strings.Contains(out, `<g id="`+id1+`"><image x="0" y="0" width="16" height="16" href="data:image/png;base64,ICON13"`) {
		t.Error("esic-ST-ICON-1 應對應 SKI013.png 的 data URI")
	}
	if !strings.Contains(out, `<g id="`+id2+`"><image x="0" y="0" width="16" height="16" href="data:image/png;base64,ICON89"`) {
		t.Error("esic-ST-ICON-2 應對應 SKI089.png 的 data URI")
	}
	if strings.Contains(out, "ICON99") || strings.Contains(out, "UNUSED") {
		t.Errorf("超過 2 個的第三圖示與未使用的圖示不應寫入 <defs>")
	}
	if got := strings.Count(out, `<use href="#`+id2+`"`); got != 3 {
		t.Errorf("%s (SKI089.png) 應被 3 個 chip 共用，實際 %d 次", id2, got)
	}
	if got := strings.Count(out, `<use href="#`+id1+`"`); got != 1 {
		t.Errorf("%s (SKI013.png) 應出現 1 次，實際 %d 次", id1, got)
	}
	// 同一份 HTML 內嵌另一張關卡圖時，<defs> id 必須含該卡 cid 而不撞名。
	other := spec
	other.ID = "ST-OTHER"
	if otherOut := SVG(other); !strings.Contains(otherOut, `id="esic-ST-OTHER-1"`) || strings.Contains(otherOut, `id="esic-ST-ICON-1"`) {
		t.Error("不同圖卡應使用各自 cid 的敵技圖示 <defs> id")
	}
	// 退回檢查：hazard（缺圖退回）應畫出菱形向量圖示，有官方圖示的 critical/shield 不應重複畫向量威脅圖示，normal（一般點退回）應畫出 r="3.2" 色點
	if !strings.Contains(out, `fill-opacity="0.22"`) {
		t.Error("缺少圖示時應退回 hazard 向量威脅圖示")
	}
	if strings.Contains(out, `fill-opacity="0.2"`) || strings.Contains(out, `fill-opacity="0.18"`) {
		t.Error("已有官方圖示的 critical/shield chip 不應同時畫向量威脅圖示")
	}
	if strings.Count(out, `r="3.2"`) != 1 {
		t.Errorf("應僅有一個無圖 normal skill 畫出 3.2 色點，實際 %d", strings.Count(out, `r="3.2"`))
	}
	// 確定性測試
	for i := 0; i < 5; i++ {
		if SVG(spec) != out {
			t.Fatal("多圖示 map 渲染應具確定性")
		}
	}
}

func TestLayoutPillsIconWidths(t *testing.T) {
	base := pillItem{Text: "先攻盾", FontSz: 12.5, Height: 27, Radius: 7}
	p0 := layoutPills([]pillItem{base}, 744, 6)

	one := base
	one.IconRefs = []string{"esic-1"}
	p1 := layoutPills([]pillItem{one}, 744, 6)

	two := base
	two.IconRefs = []string{"esic-1", "esic-2"}
	p2 := layoutPills([]pillItem{two}, 744, 6)

	w0 := p0.rows[0][0].w
	w1 := p1.rows[0][0].w
	w2 := p2.rows[0][0].w
	if !(w0 < w1 && w1 < w2) {
		t.Fatalf("期望無圖(%v) < 單圖(%v) < 雙圖(%v)", w0, w1, w2)
	}
	if diff := w2 - w1; diff < 18 || diff > 20 {
		t.Errorf("多一個 16px 圖示 + 3px 間距應增加 ~19px，實際 %.1f", diff)
	}
}

func TestWideTwoColumnStageLayout(t *testing.T) {
	// 短關卡應保持 900px 單欄，避免稀疏寬版
	shortSpec := CardSpec{
		Kind: "stage", ID: "ST-SHORT", Name: "短關卡", Attr: "水",
		Waves: []WaveBlock{
			{Label: "R1", Group: "1", EnemyName: "小怪1", HP: "100", ATK: "10"},
			{Label: "R2", Group: "2", EnemyName: "小怪2", HP: "200", ATK: "20"},
			{Label: "R3", Group: "3", EnemyName: "BOSS", HP: "300", ATK: "30", IsBoss: true},
		},
	}
	if _, sw, _ := SVGSize(shortSpec); sw != 900 {
		t.Errorf("短關卡寬度 = %d，期望維持 900", sw)
	}

	// 15 波（含雙血與同場群組）應啟用 1400px 雙欄佈局，比例不超過 1:1.6，且不拆斷同層群組
	var waves []WaveBlock
	for i := 1; i <= 15; i++ {
		grp := ""
		var flags []string
		lbl := ""
		isBoss := false
		switch i {
		case 7, 8:
			grp = "7"
			flags = []string{"同場"}
			lbl = "R7"
		case 14, 15:
			grp = "14"
			flags = []string{"雙血"}
			isBoss = true
			if i == 14 {
				lbl = "R14-1"
			} else {
				lbl = "R14-2"
			}
		default:
			grp = string(rune('A' + i))
			lbl = "R" + string(rune('0'+i/10)) + string(rune('0'+i%10))
			if i < 10 {
				lbl = "R" + string(rune('0'+i))
			}
		}
		waves = append(waves, WaveBlock{
			Label: lbl, Group: grp, CardID: i, EnemyName: "關卡敵人", Attr: "暗",
			HP: "385,000,000,000", ATK: "99,999", DEF: "790,000,000", CD: "1",
			Flags: flags, IsBoss: isBoss,
			Skills: []EnemySkillTag{
				{Name: "攻前盾", Tier: "critical"},
				{Name: "首消全暗盾", Tier: "shield"},
				{Name: "無法控制", Tier: "hazard"},
			},
		})
	}
	longSpec := CardSpec{
		Kind: "stage", ID: "ST-15", Name: "十五波長關卡測試", Attr: "暗",
		Stats: []Stat{{Label: "體力", Value: "50"}, {Label: "層數", Value: "13", Sub: "含雙血/亂入共 15 敵"}, {Label: "EXP", Value: "5,000"}},
		Waves: waves,
		Extras: []ExtraList{
			{Tag: "成就", Title: "關卡成就", Tone: "muted", Items: []string{"・成就1"}},
			{Tag: "獎勵", Title: "通關獎勵", Tone: "soft", Items: []string{"・獎勵1"}},
		},
	}
	svg, w, h := SVGSize(longSpec)
	if w != 1400 {
		t.Fatalf("15 波關卡寬度 = %d，期望 1400", w)
	}
	ratio := float64(h) / float64(w)
	if ratio > 1.6 {
		t.Errorf("15 波高寬比 = %.2f (%dx%d)，期望 <= 1.60", ratio, w, h)
	}
	// R7 同場與 R14 雙血在切分欄時都不得被拆開：欄內垂直軌道線與圓點應成對存在
	if !strings.Contains(svg, `<circle cx="21.0"`) || !strings.Contains(svg, `<circle cx="703.0"`) {
		t.Errorf("兩欄各自應保留同層群組連接軌道（左欄 cx=21 與右欄 cx=703），實際未同時出現")
	}
	// 第二欄卡片應出現於 x="714.0"，且首張右欄卡片不應是 R14-2（驗證雙血不被拆欄）
	if !strings.Contains(svg, `<rect x="714.0"`) {
		t.Error("未見第二欄波次卡片座標 x=714.0")
	}
	if idxR14_1, idxR14_2 := strings.Index(svg, ">R14-1<"), strings.Index(svg, ">R14-2<"); idxR14_1 < 0 || idxR14_2 < 0 || strings.Contains(svg[idxR14_1:idxR14_2], `<rect x="714.0" y="60`) {
		// 確認 R14-1 與 R14-2 皆在右欄（出現於 x=714.0 之後）
		firstCol2 := strings.Index(svg, `<rect x="714.0"`)
		if idxR14_1 < firstCol2 || idxR14_2 < firstCol2 {
			t.Errorf("R14 雙血應同處右欄：firstCol2=%d, R14-1=%d, R14-2=%d", firstCol2, idxR14_1, idxR14_2)
		}
	}
}

func TestTwoColumnThresholdAndInnerGroupSplit(t *testing.T) {
	makeWaves := func(n int, singleGroup bool) []WaveBlock {
		out := make([]WaveBlock, n)
		for i := 0; i < n; i++ {
			grp := fmt.Sprintf("%d", i+1)
			if singleGroup {
				grp = "same"
			}
			out[i] = WaveBlock{
				Label: fmt.Sprintf("R%d", i+1), Group: grp,
				EnemyName: "測試敵人", Attr: "水", HP: "100,000", ATK: "10,000", CD: "1",
				Skills: []EnemySkillTag{{Name: "先攻", Tier: "critical"}},
			}
		}
		return out
	}

	// 7 波仍維持 900px 單欄；8 波（包含單一群組）應切換 1400px 雙欄且兩欄皆有卡片
	if _, w, _ := SVGSize(CardSpec{Kind: "stage", ID: "7W", Name: "7波", Waves: makeWaves(7, false)}); w != 900 {
		t.Errorf("7 波寬度 = %d，期望 900", w)
	}
	if _, w, _ := SVGSize(CardSpec{Kind: "stage", ID: "8W", Name: "8波", Waves: makeWaves(8, false)}); w != 1400 {
		t.Errorf("8 波寬度 = %d，期望 1400", w)
	}

	singleGrpSVG, sgW, sgH := SVGSize(CardSpec{Kind: "stage", ID: "SG10", Name: "單一群組10波", Waves: makeWaves(10, true)})
	if sgW != 1400 {
		t.Fatalf("單一群組 10 波寬度 = %d，期望 1400", sgW)
	}
	if col1Cnt, col2Cnt := strings.Count(singleGrpSVG, `<rect x="32.0" y="`), strings.Count(singleGrpSVG, `<rect x="714.0" y="`); col1Cnt == 0 || col2Cnt == 0 {
		t.Errorf("單一群組 10 波應內切為兩欄皆有卡，實際 col1=%d col2=%d", col1Cnt, col2Cnt)
	}
	if float64(sgH)/float64(sgW) > 1.3 {
		t.Errorf("單一群組 10 波高寬比 = %.2f (%dx%d)，過高", float64(sgH)/float64(sgW), sgW, sgH)
	}

	// 20 同場 + 2 雙血 BOSS：必須內切同場大群組，讓兩欄大致各半，同時絕不拆開雙血 BOSS
	var waves []WaveBlock
	for i := 1; i <= 20; i++ {
		waves = append(waves, WaveBlock{
			Label: fmt.Sprintf("R1-%d", i), Group: "mob", Flags: []string{"同場"},
			EnemyName: "同場小怪", Attr: "木", HP: "50,000", ATK: "5,000", CD: "1",
		})
	}
	waves = append(waves,
		WaveBlock{Label: "R2-1", Group: "boss", Flags: []string{"雙血"}, IsBoss: true, EnemyName: "頭目一階", Attr: "暗", HP: "100,000", ATK: "9,999", CD: "1"},
		WaveBlock{Label: "R2-2", Group: "boss", Flags: []string{"雙血"}, IsBoss: true, EnemyName: "頭目二階", Attr: "暗", HP: "200,000", ATK: "19,999", CD: "1"},
	)
	out, w, h := SVGSize(CardSpec{Kind: "stage", ID: "M20B2", Name: "大型同場加雙血王", Attr: "暗", Waves: waves})
	if w != 1400 {
		t.Fatalf("22 波寬度 = %d，期望 1400", w)
	}
	if ratio := float64(h) / float64(w); ratio > 1.6 {
		t.Errorf("22 波高寬比 = %.2f (%dx%d)，期望 <= 1.60", ratio, w, h)
	}
	col1Cards := strings.Count(out, `<rect x="32.0"`)
	col2Cards := strings.Count(out, `<rect x="714.0"`)
	if col1Cards < 9 || col2Cards < 9 {
		t.Errorf("20同場+雙血BOSS 應平衡分為 ~11|11 欄，實際 left=%d right=%d", col1Cards, col2Cards)
	}
	// BOSS 兩階必須都在右欄（同於 714.0 之後）
	firstCol2 := strings.Index(out, `<rect x="714.0"`)
	if b1, b2 := strings.Index(out, "頭目一階"), strings.Index(out, "頭目二階"); b1 < firstCol2 || b2 < firstCol2 {
		t.Errorf("雙血 BOSS 應完整保留於右欄，不應拆欄：firstCol2=%d b1=%d b2=%d", firstCol2, b1, b2)
	}
}

func TestWaveCard654PreservesFlagsWithLongName(t *testing.T) {
	waves := make([]WaveBlock, 8)
	for i := range waves {
		waves[i] = WaveBlock{
			Label: fmt.Sprintf("R%d", i+1), Group: fmt.Sprintf("g%d", i+1),
			EnemyName: "普通敵人", Attr: "光", HP: "100", ATK: "10", CD: "1",
		}
	}
	// 真實案例：654 卡寬 + 長名稱 + 雙血 + 掉落:黑金
	waves[6] = WaveBlock{
		Label: "R10-1", Group: "g7", IsBoss: true,
		EnemyName: "全知的支配者 ‧ 猶格索托斯", Attr: "光", HP: "100,000,000", ATK: "99,999", CD: "1",
		Flags: []string{"雙血", "掉落:黑金"},
	}
	// 更極端寬度：多枚旗標＋超長名稱必須換行顯示旗標也不消失
	waves[7] = WaveBlock{
		Label: "R10-2", Group: "g8", IsBoss: true,
		EnemyName: "螺旋王 ‧ 羅傑儂與羅善巖的無盡幻想形態", Attr: "暗", HP: "200,000,000", ATK: "99,999", CD: "10",
		Flags: []string{"雙血", "同場", "掉落:白金"},
	}
	svg, w, _ := SVGSize(CardSpec{Kind: "stage", ID: "FLG654", Name: "旗標保留測試", Attr: "光", Waves: waves})
	if w != 1400 {
		t.Fatalf("寬度 = %d，期望 1400", w)
	}
	for _, want := range []string{"全知的支配者 ‧ 猶格索托斯", "螺旋王 ‧ 羅傑儂與羅善巖的無盡幻想形態", ">雙血<", ">掉落:黑金<", ">同場<", ">掉落:白金<"} {
		if !strings.Contains(svg, want) {
			t.Errorf("654 卡寬不應遺失旗標或名稱 %q", want)
		}
	}
}
