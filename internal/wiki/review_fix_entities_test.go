package wiki

import (
	"testing"
)

// F58：Template:ES<N> 以頁面編號 N 為 SrcID（關卡波次 es=N 的鍵），不採用
// 模板內偶爾誤植的 |id=；非 ES 頁則維持以 |id= 為準。
func TestParseEnemySkillESPageSrcID(t *testing.T) {
	cases := []struct {
		title string
		body  string
		want  string
	}{
		{"Template:ES7094", "{{敵人技能|id=7093|name=首消29顆符石盾|effect=x}}", "7094"},
		{"Template:ES3144", "{{敵人技能|id=3142|name=火禁消-火引爆增攻|effect=x}}", "3144"},
		{"Template:ES909", "{{敵人技能|id=908|name=首消全水盾|effect=x}}", "909"},
		{"Template:首消水符石盾", "{{敵人技能|id=909|name=首消水符石盾|effect=x}}", "909"},
	}
	for _, tc := range cases {
		s, err := ParseEnemySkill(page(tc.title, tc.body))
		if err != nil {
			t.Fatalf("%s: %v", tc.title, err)
		}
		if s.SrcID != tc.want {
			t.Errorf("%s: SrcID = %q，want %q", tc.title, s.SrcID, tc.want)
		}
	}
}

// F60：卡片技能引用與技能名稱共用空白正規化（U+3000／NBSP／連續空白／底線）。
func TestNormalizeSkillWhitespace(t *testing.T) {
	cases := []struct{ in, want string }{
		{"刪除\u3000終末", "刪除 終末"},
		{"狂妄發展\u3000黃色休止符", "狂妄發展 黃色休止符"},
		{"木葉 ‧  妖幻", "木葉 ‧ 妖幻"},
		{"獸之呼吸\u00a0‧\u00a0叁之牙\u00a0‧\u00a0徹底撕裂", "獸之呼吸 ‧ 叁之牙 ‧ 徹底撕裂"},
		{"十刑之怒_‧_神", "十刑之怒 ‧ 神"},
		{"  多  空白\t測試 ", "多 空白 測試"},
	}
	for _, tc := range cases {
		if got := NormalizeSkillName(tc.in); got != tc.want {
			t.Errorf("NormalizeSkillName(%q) = %q，want %q", tc.in, got, tc.want)
		}
		s, err := ParseSkill(page("Template:測試", "{{技能|type=skill|name="+tc.in+"|effect=x}}"))
		if err != nil {
			t.Fatalf("ParseSkill(%q): %v", tc.in, err)
		}
		if s.Name != tc.want {
			t.Errorf("ParseSkill name(%q) = %q，want %q", tc.in, s.Name, tc.want)
		}
	}

	card := `{{召喚獸|id=999|name=測試卡|skill=刪除　終末|lskill=十刑之怒_‧_神|skill2=木葉 ‧  妖幻；第二技能}}`
	c, err := ParseCard(page("Template:999", card))
	if err != nil {
		t.Fatalf("ParseCard: %v", err)
	}
	if c.ActiveSkill != "刪除 終末" || c.LeaderSkill != "十刑之怒 ‧ 神" || c.ActiveSkill2 != "木葉 ‧ 妖幻" {
		t.Fatalf("卡片引用未正規化：active=%q active2=%q leader=%q", c.ActiveSkill, c.ActiveSkill2, c.LeaderSkill)
	}
}
