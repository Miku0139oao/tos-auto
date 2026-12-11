package render

import (
	"encoding/json"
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
	if strings.Contains(out, `<circle cx="76"`) {
		t.Error("有角色圖時不應再畫屬性幾何圖徽")
	}

	plain := SVG(CardSpec{Kind: "card", ID: "#001", Name: "莫莉", Attr: "水", Icon: "水"})
	if strings.Contains(plain, `<image `) {
		t.Error("沒有 Portrait 時不應輸出 <image>")
	}
	if !strings.Contains(plain, `<circle cx="76.0" cy="64.0" r="20"`) {
		t.Error("沒有角色圖時應保留屬性幾何圖徽")
	}
}

func TestSVGLongNameCompressed(t *testing.T) {
	long := SVG(CardSpec{Kind: "enemy", ID: "ES1", Name: strings.Repeat("長", 60), Attr: "水"})
	if !strings.Contains(long, `textLength="654"`) || !strings.Contains(long, `lengthAdjust="spacingAndGlyphs"`) {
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
	for _, want := range []string{"ST-1", "入場限制", "僅限魔族", "BOSS", "R7-1", "R7-2", "共 1 層（2 筆敵人）", "385,000,000,000", "先攻", "拼圖盾", "成就1", "獎勵1", `<use href="#wimg-ST-1-99"`} {
		if !strings.Contains(out, want) {
			t.Errorf("缺少結構元素 %q", want)
		}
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
