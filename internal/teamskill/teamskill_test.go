package teamskill

// 隊伍技：版本排序與 JSON 攤平測試（tsx 轉換測試見 tsxconv_test.go）。

import (
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func TestParseVersionRank(t *testing.T) {
	cases := map[string]int{
		"":         0,
		"v1.00":    1000,
		"v9.25":    9025,
		"v2024.40": 2024040,
		"壞資料":      0,
	}
	for in, want := range cases {
		if got := ParseVersionRank(in); got != want {
			t.Errorf("ParseVersionRank(%q) = %d，want %d", in, got, want)
		}
	}
	if ParseVersionRank("v2024.40") <= ParseVersionRank("v9.25") {
		t.Errorf("新式版本應大於舊式")
	}
}

func TestParseFile(t *testing.T) {
	raw := []byte(`{
	  "source": "test",
	  "cards": [
	    {
	      "id": 11201,
	      "name": "司波深雪",
	      "team_skills": [
	        {"description": "第一條\n第二行", "activate": "作隊長", "skill_tags": ["增攻"], "activate_tags": ["指定隊長戰友"], "relative": [11201, 11202]},
	        {"description": "   ", "activate": ""},
	        {"description": "第二條", "activate": "", "skill_tags": [], "activate_tags": [], "relative": []}
	      ]
	    },
	    {"id": 0, "name": "壞卡", "team_skills": [{"description": "不該收"}]}
	  ]
	}`)
	rows, err := ParseFile(raw)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d，預期 2（空白描述與無卡號應跳過）", len(rows))
	}
	if rows[0].CardID != 11201 || rows[0].CardName != "司波深雪" || rows[0].Seq != 0 {
		t.Fatalf("第一筆不符：%+v", rows[0])
	}
	if rows[0].Relative != "11201,11202" || rows[0].SkillTags != "增攻" {
		t.Fatalf("欄位串接不符：%+v", rows[0])
	}
	if !strings.Contains(rows[0].Description, "第一條\n第二行") {
		t.Fatalf("描述換行應保留：%q", rows[0].Description)
	}
	if rows[1].Seq != 1 {
		t.Fatalf("seq 應連續編號（跳過空白後仍遞增）：%+v", rows[1])
	}
	if _, err := ParseFile([]byte("not json")); err == nil {
		t.Fatalf("壞 JSON 應回錯")
	}
}

func TestDistinctCardCount(t *testing.T) {
	rows := []db.TeamSkill{{CardID: 1}, {CardID: 1}, {CardID: 2}, {CardID: 2}, {CardID: 3}}
	if got := DistinctCardCount(rows); got != 3 {
		t.Fatalf("DistinctCardCount = %d，want 3", got)
	}
	if got := DistinctCardCount(nil); got != 0 {
		t.Fatalf("空清單 = %d，want 0", got)
	}
}
