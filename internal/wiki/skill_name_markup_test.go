package wiki

import (
	"testing"
)

// Template:WS 敵技頁的 |name= 常帶維基 HTML（span 色字）與粗體單引號或 <br>：
// ParseEnemySkill 必須正規化為純文字單行名稱，與卡片／波次引用和 FTS 一致。
func TestParseEnemySkillNormalizesHTMLName(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			"場景技能 span＋粗體",
			`{{敵人技能|id=10969|name=<span style="color: yellow;">'''心動臨界'''</span>|effect=悸動指數|link=場景技能/10969}}`,
			"心動臨界",
		},
		{
			"字色 span 無粗體",
			`{{敵人技能|id=10973|name=<span style="color: yellow;">心動臨界</span>|effect=悸動指數|link=場景技能/10973}}`,
			"心動臨界",
		},
		{
			"br 換行併為單行",
			`{{敵人技能|id=6502|name=<br>⓵ 進場⇒吸取龍脈儀<br>⓶ 扣血100%|effect=x}}`,
			"⓵ 進場⇒吸取龍脈儀 ⓶ 扣血100%",
		},
		{
			"HTML entity 與粗體",
			`{{敵人技能|id=7001|name=&lt;br&gt;'''500步詛咒'''|effect=x}}`,
			"500步詛咒",
		},
	}
	for _, tc := range cases {
		s, err := ParseEnemySkill(page("Template:WS"+tc.want, tc.body))
		if err != nil {
			t.Fatalf("%s: ParseEnemySkill: %v", tc.name, err)
		}
		if s.Name != tc.want {
			t.Errorf("%s: Name = %q，期望 %q", tc.name, s.Name, tc.want)
		}
	}
}
