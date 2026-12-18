package teamskill

// 龍刻／龍刻武裝解析測試；另含 dragonware_data.go 的重新產生器。

import (
	"go/format"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const testArmedCraftSrc = `// Last modified : 2026.12.10 20:15

// @ts-nocheck
/* prettier-ignore */
export const armedCraftData: IObject[] = [
    {
        'name': '水刀',
        'mode': {
            '龍紋': 3031,
            '龍印': 3032
        },
        'monster': [4, 408],
        'star': 2,
        'charge': '消除水符石',
        'add_hp': 0,
        'add_atk': 10,
        'add_rec': 10,
        'skill_description': ['1 回合內，隊伍回復力提升 50%'],
        'skill_tag': ['增回', '增傷'],
        'armed_description': ['自身主動技能 CD 減少 1'],
        'armed_tag': ['永久減CD'],
    },
    {
        'name': '混寫武裝',
        'mode': {'龍紋': 9001},
        'monster': [1],
        'star': '3',
        'charge': ['多段充能'],
        'attribute': ['木', '暗'],
        'race': ['龍類', '神族'],
        'series': ['SAO'],
    },
    /* 註解掉的元素
    {
        'name': '不該出現',
        'mode': {'龍紋': 2},
    */
]
`

const testCraftSrc = `// Last modified : 2025.11.13 23:48

// @ts-nocheck
/* prettier-ignore */
export const craftData: IObject[] = [
    {
        'name': '虛之狂暴',
        'mode': {
            '龍紋': 1,
            '龍印': 2
        },
        'attribute': '沒有限制',
        'race': '沒有限制',
        'star': '1',
        'charge': '消除符石',
        'description': ['1 回合內，隊伍攻擊力提升 10%'],
        'tag': ['增傷'],
    },
    {
        'name': '龍紋限定',
        'mode': {'龍紋': 7157},
        'attribute': ['光'],
        'race': ['神族'],
        'star': 3,
        'charge': '消除光符石',
        'description': [],
        'tag': ['無視五屬盾'],
    },
]

/* 產生器備註（實檔尾端附有被註解掉的程式碼，掃描器不得執行）
        str += '{'id': '+i+', 'mode': ''+mode+'', 'star': ''+star+''},\n'
*/
`

func TestParseArmedCraft(t *testing.T) {
	got, err := ParseArmedCraft([]byte(testArmedCraftSrc))
	if err != nil {
		t.Fatalf("ParseArmedCraft: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("筆數 = %d，want 2", len(got))
	}
	a := got[0]
	if a.Name != "水刀" || a.Star != 2 || a.Charge != "消除水符石" {
		t.Fatalf("基本欄位錯誤: %+v", a)
	}
	if a.Modes["龍紋"] != 3031 || a.Modes["龍印"] != 3032 {
		t.Fatalf("Modes = %v", a.Modes)
	}
	if len(a.Monsters) != 2 || a.Monsters[0] != 4 || a.Monsters[1] != 408 {
		t.Fatalf("Monsters = %v", a.Monsters)
	}
	if a.AddATK != 10 || a.AddREC != 10 || a.AddHP != 0 {
		t.Fatalf("三圍加成錯誤: %+v", a)
	}
	if len(a.SkillDesc) != 1 || len(a.ArmedDesc) != 1 {
		t.Fatalf("描述錯誤: %+v", a)
	}
	if len(a.SkillTags) != 2 || a.ArmedTags[0] != "永久減CD" {
		t.Fatalf("標籤錯誤: %+v", a)
	}

	b := got[1]
	if b.Star != 3 { // 字串星數
		t.Fatalf("字串 star 未解析: %d", b.Star)
	}
	if b.Charge != "多段充能" { // 陣列充能
		t.Fatalf("陣列 charge 未解析: %q", b.Charge)
	}
	if len(b.Attrs) != 2 || b.Attrs[1] != "暗" {
		t.Fatalf("陣列 attribute 未解析: %v", b.Attrs)
	}
	if len(b.Races) != 2 || b.Races[1] != "神族" {
		t.Fatalf("陣列 race 未解析: %v", b.Races)
	}
	if len(b.Series) != 1 || b.Series[0] != "SAO" {
		t.Fatalf("series 未解析: %v", b.Series)
	}
}

func TestParseCraft(t *testing.T) {
	got, err := ParseCraft([]byte(testCraftSrc))
	if err != nil {
		t.Fatalf("ParseCraft: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("筆數 = %d，want 2", len(got))
	}
	a := got[0]
	if a.Name != "虛之狂暴" || a.Star != 1 || a.Modes["龍紋"] != 1 {
		t.Fatalf("基本欄位錯誤: %+v", a)
	}
	if len(a.Races) != 1 || a.Races[0] != "沒有限制" {
		t.Fatalf("race 應照錄原文: %v", a.Races)
	}
	if len(a.Description) != 1 || a.Tags[0] != "增傷" {
		t.Fatalf("描述／標籤錯誤: %+v", a)
	}
	b := got[1]
	if b.Star != 3 { // 數字星數
		t.Fatalf("數字 star 未解析: %d", b.Star)
	}
	if len(b.Attrs) != 1 || b.Attrs[0] != "光" {
		t.Fatalf("字串 attribute 未解析: %v", b.Attrs)
	}
	if len(b.Races) != 1 || b.Races[0] != "神族" {
		t.Fatalf("陣列 race 未解析: %v", b.Races)
	}
}

func TestParseCraftMarkerMissing(t *testing.T) {
	if _, err := ParseCraft([]byte("export const somethingElse = [];")); err == nil {
		t.Fatal("缺少 craftData 標記時應回傳錯誤")
	}
	if _, err := ParseArmedCraft([]byte("export const craftData = [];")); err == nil {
		t.Fatal("缺少 armedCraftData 標記時應回傳錯誤")
	}
}

// TestGenerateDragonwareData 由 tos-tools 原始檔重新產生 internal/toolapi/dragonware_data.go。
// 預設跳過；設定 TOS_DRAGONWARE_ARMED 與 TOS_DRAGONWARE_CRAFT 指向兩份 .tsx 後執行：
//
//	TOS_DRAGONWARE_ARMED=... TOS_DRAGONWARE_CRAFT=... go test -run TestGenerateDragonwareData ./internal/teamskill
//
// 可用 TOS_DRAGONWARE_OUT 覆寫輸出檔（預設 ../toolapi/dragonware_data.go）。
func TestGenerateDragonwareData(t *testing.T) {
	armedPath := os.Getenv("TOS_DRAGONWARE_ARMED")
	craftPath := os.Getenv("TOS_DRAGONWARE_CRAFT")
	if armedPath == "" || craftPath == "" {
		t.Skip("未設定 TOS_DRAGONWARE_ARMED／TOS_DRAGONWARE_CRAFT，略過重新產生")
	}
	armedRaw, err := os.ReadFile(armedPath)
	if err != nil {
		t.Fatalf("讀取 armedCraftData: %v", err)
	}
	craftRaw, err := os.ReadFile(craftPath)
	if err != nil {
		t.Fatalf("讀取 craftData: %v", err)
	}
	armed, err := ParseArmedCraft(armedRaw)
	if err != nil {
		t.Fatalf("ParseArmedCraft: %v", err)
	}
	craft, err := ParseCraft(craftRaw)
	if err != nil {
		t.Fatalf("ParseCraft: %v", err)
	}

	outPath := os.Getenv("TOS_DRAGONWARE_OUT")
	if outPath == "" {
		outPath = "../toolapi/dragonware_data.go"
	}

	var b strings.Builder
	b.WriteString("// Code generated by internal/teamskill (TestGenerateDragonwareData) from tos-tools armedCraftData.tsx / craftData.tsx; DO NOT EDIT.\n\n")
	b.WriteString("package toolapi\n\n")
	b.WriteString("// DragonwareCodex 收錄 tos-tools 的龍刻武裝（armed）與一般龍刻（normal）資料。\n")
	b.WriteString("// 每筆的 Modes 是「形態名 → FeverID」（例：龍紋#7157）；FeverID 即遊戲內龍刻編號。\n")
	b.WriteString("// 資料版本：armedCraftData ")
	b.WriteString(dataVersion(armedRaw))
	b.WriteString("；craftData ")
	b.WriteString(dataVersion(craftRaw))
	b.WriteString("。\n")
	b.WriteString("var DragonwareCodex = []DragonwareEntry{\n")
	for _, a := range armed {
		b.WriteString("\t" + armedEntryLine(a) + ",\n")
	}
	for _, c := range craft {
		b.WriteString("\t" + craftEntryLine(c) + ",\n")
	}
	b.WriteString("}\n")

	src, err := format.Source([]byte(b.String()))
	if err != nil {
		t.Fatalf("產生結果不是合法 Go：%v", err)
	}
	if err := os.WriteFile(outPath, src, 0o644); err != nil {
		t.Fatalf("寫入 %s: %v", outPath, err)
	}
	t.Logf("已寫入 %s（武裝 %d 筆、一般龍刻 %d 筆）", outPath, len(armed), len(craft))
}

// dataVersion 取檔案檔頭的 Last modified 版本字串。
func dataVersion(raw []byte) string {
	if m := lastModifiedRe.FindSubmatch(raw); m != nil {
		return string(m[1])
	}
	return "未知"
}

// dragonwareModeOrder 是龍刻形態的慣用排序，其餘形態依字典序接在後面。
var dragonwareModeOrder = []string{"龍紋", "龍印", "龍咒", "龍符", "龍璃", "龍刃", "龍丸", "龍玉", "龍結", "龍弦", "龍輝"}

// sortModeNames 依慣用順序回傳形態名。
func sortModeNames(modes map[string]int) []string {
	rank := make(map[string]int, len(dragonwareModeOrder))
	for i, name := range dragonwareModeOrder {
		rank[name] = i
	}
	names := make([]string, 0, len(modes))
	for name := range modes {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		ri, okI := rank[names[i]]
		rj, okJ := rank[names[j]]
		if okI != okJ {
			return okI
		}
		if okI && okJ && ri != rj {
			return ri < rj
		}
		return names[i] < names[j]
	})
	return names
}

// goModeLiteral 產生 map[string]int64 字面量。
func goModeLiteral(modes map[string]int) string {
	if len(modes) == 0 {
		return "nil"
	}
	names := sortModeNames(modes)
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = strconv.Quote(name) + ": " + strconv.Itoa(modes[name])
	}
	return "map[string]int64{" + strings.Join(parts, ", ") + "}"
}

// goStringLiteral 產生 []string 字面量（空集合輸出 nil）。
func goStringLiteral(ss []string) string {
	ss = cleanPlaceholders(ss)
	if len(ss) == 0 {
		return "nil"
	}
	parts := make([]string, len(ss))
	for i, s := range ss {
		parts[i] = strconv.Quote(s)
	}
	return "[]string{" + strings.Join(parts, ", ") + "}"
}

// goIntLiteral 產生 []int 字面量（空集合輸出 nil）。
func goIntLiteral(ns []int) string {
	if len(ns) == 0 {
		return "nil"
	}
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = strconv.Itoa(n)
	}
	return "[]int{" + strings.Join(parts, ", ") + "}"
}

// cleanPlaceholders 去除空字串與「沒有限制」佔位值（保留原始順序，不做去重）。
func cleanPlaceholders(ss []string) []string {
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		s = strings.TrimSpace(s)
		if s == "" || s == "沒有限制" {
			continue
		}
		out = append(out, s)
	}
	return out
}

// mergeTags 合併多組標籤並去重（保留首次出現順序）。
func mergeTags(groups ...[]string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, g := range groups {
		for _, tag := range g {
			tag = strings.TrimSpace(tag)
			if tag == "" || seen[tag] {
				continue
			}
			seen[tag] = true
			out = append(out, tag)
		}
	}
	return out
}

func armedEntryLine(a ArmedCraft) string {
	parts := []string{
		"Name: " + strconv.Quote(a.Name),
		`Kind: "armed"`,
		"Star: " + strconv.Itoa(a.Star),
	}
	if a.Charge != "" {
		parts = append(parts, "Charge: "+strconv.Quote(a.Charge))
	}
	if attr := strings.Join(cleanPlaceholders(a.Attrs), "、"); attr != "" {
		parts = append(parts, "Attr: "+strconv.Quote(attr))
	}
	if races := cleanPlaceholders(a.Races); len(races) > 0 {
		parts = append(parts, "Races: "+goStringLiteral(races))
	}
	if len(a.Monsters) > 0 {
		parts = append(parts, "Monsters: "+goIntLiteral(a.Monsters))
	}
	if a.AddHP != 0 {
		parts = append(parts, "AddHP: "+strconv.Itoa(a.AddHP))
	}
	if a.AddATK != 0 {
		parts = append(parts, "AddATK: "+strconv.Itoa(a.AddATK))
	}
	if a.AddREC != 0 {
		parts = append(parts, "AddREC: "+strconv.Itoa(a.AddREC))
	}
	if len(a.Modes) > 0 {
		parts = append(parts, "Modes: "+goModeLiteral(a.Modes))
	}
	if desc := cleanPlaceholders(a.SkillDesc); len(desc) > 0 {
		parts = append(parts, "SkillDesc: "+goStringLiteral(desc))
	}
	if desc := cleanPlaceholders(a.ArmedDesc); len(desc) > 0 {
		parts = append(parts, "ArmedDesc: "+goStringLiteral(desc))
	}
	if tags := mergeTags(a.SkillTags, a.ArmedTags); len(tags) > 0 {
		parts = append(parts, "Tags: "+goStringLiteral(tags))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func craftEntryLine(c Craft) string {
	parts := []string{
		"Name: " + strconv.Quote(c.Name),
		`Kind: "normal"`,
		"Star: " + strconv.Itoa(c.Star),
	}
	if c.Charge != "" {
		parts = append(parts, "Charge: "+strconv.Quote(c.Charge))
	}
	if attr := strings.Join(cleanPlaceholders(c.Attrs), "、"); attr != "" {
		parts = append(parts, "Attr: "+strconv.Quote(attr))
	}
	if races := cleanPlaceholders(c.Races); len(races) > 0 {
		parts = append(parts, "Races: "+goStringLiteral(races))
	}
	if len(c.Modes) > 0 {
		parts = append(parts, "Modes: "+goModeLiteral(c.Modes))
	}
	if desc := cleanPlaceholders(c.Description); len(desc) > 0 {
		parts = append(parts, "SkillDesc: "+goStringLiteral(desc))
	}
	if tags := mergeTags(c.Tags); len(tags) > 0 {
		parts = append(parts, "Tags: "+goStringLiteral(tags))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}
