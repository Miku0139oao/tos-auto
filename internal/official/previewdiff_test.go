package official

import (
	"strings"
	"testing"
)

func TestCanonicalPreviewJSON(t *testing.T) {
	a := []byte(`{"enemyInfo":[{"waveStart":"3","hp":1200000}],"waveSkillInfo":[]}`)
	b := []byte(`{"waveSkillInfo":[],"enemyInfo":[{"hp":1200000,"waveStart":"3"}]}`)
	ca, err := CanonicalPreviewJSON(a)
	if err != nil {
		t.Fatalf("canonical a: %v", err)
	}
	cb, err := CanonicalPreviewJSON(b)
	if err != nil {
		t.Fatalf("canonical b: %v", err)
	}
	if string(ca) != string(cb) {
		t.Fatalf("鍵序不同但語意相同的 payload 正規化結果不同：\n%s\n%s", ca, cb)
	}
	if PreviewPayloadSHA256(ca) != PreviewPayloadSHA256(cb) {
		t.Fatalf("SHA-256 不一致")
	}
	// 數字字面值必須保留（UseNumber），不能變成 1.2 或 1.2e+06。
	c, err := CanonicalPreviewJSON([]byte(`{"x":1.20}`))
	if err != nil {
		t.Fatalf("canonical c: %v", err)
	}
	if string(c) != `{"x":1.20}` {
		t.Fatalf("數字字面值被改寫：%s", c)
	}
}

func TestDiffFloorPreviewWaveSkillSwap(t *testing.T) {
	oldRaw := []byte(`{"enemyInfo":[],"waveSkillInfo":[{"waveStart":"3","skillId":"10198"},{"waveStart":"4","skillId":"10245"}]}`)
	newRaw := []byte(`{"enemyInfo":[],"waveSkillInfo":[{"waveStart":"3","skillId":"10245"},{"waveStart":"4","skillId":"10198"}]}`)
	names := map[string]string{"10198": "亡命爆擊", "10245": "無視減傷"}
	diff := DiffFloorPreview(oldRaw, newRaw, func(id string) string { return names[id] })
	if !strings.Contains(diff.Headline, "R3／R4 敵技對調") {
		t.Fatalf("headline 沒有對調描述：%q", diff.Headline)
	}
	if !strings.Contains(diff.Headline, "亡命爆擊") || !strings.Contains(diff.Headline, "無視減傷") {
		t.Fatalf("headline 沒有敵技名稱：%q", diff.Headline)
	}
	if len(diff.Changes) == 0 {
		t.Fatalf("逐欄位差異為空")
	}
	found := false
	for _, ch := range diff.Changes {
		if ch.Path == "waveSkillInfo[0].skillId" {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺少 waveSkillInfo[0].skillId 差異：%+v", diff.Changes)
	}
}

func TestDiffFloorPreviewEnemyNumberChange(t *testing.T) {
	oldRaw := []byte(`{"enemyInfo":[{"waveStart":"3","monsterId":"100","hp":"1200000"}],"waveSkillInfo":[]}`)
	newRaw := []byte(`{"enemyInfo":[{"waveStart":"3","monsterId":"100","hp":"1500000"}],"waveSkillInfo":[]}`)
	diff := DiffFloorPreview(oldRaw, newRaw, nil)
	if !strings.Contains(diff.Headline, "敵人配置 1 處變更") {
		t.Fatalf("headline 缺少敵人配置變更：%q", diff.Headline)
	}
	if len(diff.Changes) != 1 || diff.Changes[0].Path != "enemyInfo[0].hp" ||
		diff.Changes[0].Old != "1200000" || diff.Changes[0].New != "1500000" {
		t.Fatalf("逐欄位差異不符：%+v", diff.Changes)
	}
}

func TestDiffFloorPreviewAddedWave(t *testing.T) {
	oldRaw := []byte(`{"enemyInfo":[{"waveStart":"1","monsterId":"100"}],"waveSkillInfo":[]}`)
	newRaw := []byte(`{"enemyInfo":[{"waveStart":"1","monsterId":"100"},{"waveStart":"2","monsterId":"200"}],"waveSkillInfo":[]}`)
	diff := DiffFloorPreview(oldRaw, newRaw, nil)
	if !strings.Contains(diff.Headline, "波次數 1→2") {
		t.Fatalf("headline 缺少波次數變化：%q", diff.Headline)
	}
	if len(diff.Changes) == 0 {
		t.Fatalf("波次增加應有逐欄位差異")
	}
}

func TestDiffFloorPreviewSkillRemovedWithoutNames(t *testing.T) {
	oldRaw := []byte(`{"enemyInfo":[],"waveSkillInfo":[{"waveStart":"2","skillId":"999"}]}`)
	newRaw := []byte(`{"enemyInfo":[],"waveSkillInfo":[]}`)
	diff := DiffFloorPreview(oldRaw, newRaw, nil)
	if !strings.Contains(diff.Headline, "移除敵技 999") || !strings.Contains(diff.Headline, "原 R2") {
		t.Fatalf("headline 缺少移除描述：%q", diff.Headline)
	}
}

func TestDiffFloorPreviewFirstData(t *testing.T) {
	diff := DiffFloorPreview(nil, []byte(`{"enemyInfo":[],"waveSkillInfo":[]}`), nil)
	if diff.Headline != "首次取得波次資料" {
		t.Fatalf("首次內容 headline = %q", diff.Headline)
	}
	if len(diff.Changes) != 0 {
		t.Fatalf("首次內容不該有差異：%+v", diff.Changes)
	}
}

func TestDiffFloorPreviewNoDifference(t *testing.T) {
	a := []byte(`{"enemyInfo":[{"waveStart":"1","monsterId":"100"}],"waveSkillInfo":[{"waveStart":"1","skillId":"7"}]}`)
	b := []byte(`{"waveSkillInfo":[{"skillId":"7","waveStart":"1"}],"enemyInfo":[{"monsterId":"100","waveStart":"1"}]}`)
	diff := DiffFloorPreview(a, b, nil)
	if len(diff.Changes) != 0 {
		t.Fatalf("鍵序不同不該產生差異：%+v", diff.Changes)
	}
	if diff.Headline != "內容無差異" {
		t.Fatalf("headline = %q", diff.Headline)
	}
}
