package main

// monsterData.tsx → JSON 轉換器與隊伍技抓取解析測試。

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestConvertMonsterData(t *testing.T) {
	src := "// 檔頭註解\n/* 區塊註解 */\nexport const monsterData: IObject[] = [\n" +
		"{ 'id': 1, 'name': 'It\\'s \"quoted\"', 'n': -1.5e3, 'ok': true, 'none': null, " +
		"'arr': ['a', 2,], 'desc': `第一行\n第二行`, 'obj': {'k': [],}, },\n" +
		"];"
	out, err := convertMonsterData([]byte(src))
	if err != nil {
		t.Fatalf("convertMonsterData: %v", err)
	}
	var got []struct {
		ID   int     `json:"id"`
		Name string  `json:"name"`
		N    float64 `json:"n"`
		OK   bool    `json:"ok"`
		None any     `json:"none"`
		Arr  []any   `json:"arr"`
		Desc string  `json:"desc"`
		Obj  struct {
			K []any `json:"k"`
		} `json:"obj"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("輸出不是合法 JSON: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("卡片數 = %d，want 1", len(got))
	}
	g := got[0]
	if g.ID != 1 || g.Name != `It's "quoted"` {
		t.Errorf("id/name = %d/%q", g.ID, g.Name)
	}
	if g.N != -1500 {
		t.Errorf("n = %v，want -1500", g.N)
	}
	if !g.OK || g.None != nil || len(g.Arr) != 2 || len(g.Obj.K) != 0 {
		t.Errorf("基本值解析錯誤：%+v", g)
	}
	if g.Desc != "第一行\n第二行" {
		t.Errorf("樣板字串 = %q", g.Desc)
	}
}

func TestConvertMonsterDataRejects(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"缺少標記", "const x = [];", "找不到 monsterData 標記"},
		{"插值", "export const monsterData: IObject[] = [{ 'a': `x${y}` }];", "插值"},
		{"未加引號的鍵", "export const monsterData: IObject[] = [{ id: 1 }];", "物件鍵不是字串"},
		{"未結束字串", "export const monsterData: IObject[] = ['abc];", "字串未結束"},
		{"識別字", "export const monsterData: IObject[] = [foo];", "不支援的識別字"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := convertMonsterData([]byte(c.src))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v，want 含 %q", err, c.want)
			}
		})
	}
}

// TestParseMonsterDataRealFile 以專案內實際下載的 monsterData.tsx 驗證轉換，
// 並與 Node 版腳本產生的 team_skills.json 對照（兩者都在 data/ 下、不入版控）。
func TestParseMonsterDataRealFile(t *testing.T) {
	raw, err := os.ReadFile("../../data/tos-tools/monsterData.tsx")
	if err != nil {
		t.Skip("找不到 data/tos-tools/monsterData.tsx，略過實檔驗證")
	}
	cards, updated, err := parseMonsterData(raw)
	if err != nil {
		t.Fatalf("parseMonsterData: %v", err)
	}
	if len(cards) == 0 {
		t.Fatal("實檔解析後沒有任何隊伍技")
	}
	if updated == "" {
		t.Errorf("未取到 Last modified 版本")
	}
	fresh := flattenTeamSkillCards(cards)

	oldRaw, err := os.ReadFile("../../data/tos-tools/team_skills.json")
	if err != nil {
		t.Skip("找不到 data/tos-tools/team_skills.json，只驗證實檔可解析")
	}
	old, err := parseTeamSkillFile(oldRaw)
	if err != nil {
		t.Fatalf("parseTeamSkillFile（Node 版產物）: %v", err)
	}
	if len(fresh) != len(old) {
		t.Fatalf("Go 轉換 %d 條，Node 版 %d 條，不一致", len(fresh), len(old))
	}
	for _, i := range []int{0, len(old) / 2, len(old) - 1} {
		if fresh[i] != old[i] {
			t.Fatalf("第 %d 條不一致：\nGo:   %+v\nNode: %+v", i, fresh[i], old[i])
		}
	}
}
