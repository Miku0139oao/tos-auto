package teamskill

import (
	"path/filepath"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
)

func TestBuildCardSkillFills(t *testing.T) {
	monsterRaw := []byte(`
export const monsterData: IObject[] = [
	{
		'id': 11307,
		'name': '淨世聖恩 ‧ 伊登與尼德霍格',
		'skill': [
			{
				'name': '永世之眷',
				'type': 'normal',
				'charge': 'EP',
				'num': 5,
				'description': ` + "`" + `
				I. 解除「暴風」及「連環光牢」
				II. 掉落的隊長屬性及心符石添加為「加護」符石
				` + "`" + `
			},
			{
				'name': '聖果永祭',
				'type': 'normal',
				'charge': 'EP',
				'num': 10,
				'description': ` + "`" + `
				獲得「敵技減傷」至 0
				` + "`" + `
			}
		]
	},
	{
		'id': 10742,
		'name': '利姆路',
		'skill': [
			{'name': '捕食者', 'type': 'normal', 'charge': 'CD', 'num': 5, 'description': ` + "`" + `吸取效果` + "`" + `},
			{'name': '變身', 'type': 'normal', 'charge': 'CD', 'num': 6, 'description': ` + "`" + `變身` + "`" + `},
			{'name': '暴食者', 'type': 'changed', 'charge': 'CD', 'num': 6, 'description': ` + "`" + `變身後` + "`" + `}
		]
	}
];`)
	leaderRaw := []byte(`
export const leaderSkillData: IObject[] = [
	{
		'name': '聖果使命',
		'description': ` + "`" + `
		光屬性攻擊力 10 倍
		` + "`" + `,
		'changedSkill': false,
		'monster': [11307]
	},
	{
		'name': '變身後隊長',
		'description': ` + "`變身後`" + `,
		'changedSkill': true,
		'monster': [11307]
	}
];`)

	fills, err := BuildCardSkillFills(monsterRaw, leaderRaw)
	if err != nil {
		t.Fatalf("BuildCardSkillFills: %v", err)
	}
	f := fills[11307]
	if f.ActiveSkill == nil || f.ActiveSkill.Name != "永世之眷" || f.ActiveSkill.MinEP != 5 {
		t.Fatalf("11307 ActiveSkill = %+v", f.ActiveSkill)
	}
	if f.ActiveSkill2 == nil || f.ActiveSkill2.Name != "聖果永祭" || f.ActiveSkill2.MinEP != 10 {
		t.Fatalf("11307 ActiveSkill2 = %+v", f.ActiveSkill2)
	}
	if f.LeaderSkill == nil || f.LeaderSkill.Name != "聖果使命" {
		t.Fatalf("11307 LeaderSkill = %+v, want non-changedSkill 聖果使命", f.LeaderSkill)
	}
	f2 := fills[10742]
	if f2.ActiveSkill == nil || f2.ActiveSkill.Name != "捕食者" || f2.ActiveSkill2 != nil {
		t.Fatalf("10742 should skip 變身 and changed, got %+v", f2)
	}
}

func TestSyncBlankCardSkillsPreservesNonEmpty(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	err = d.UpsertCards([]model.Card{
		{ID: 11307, Name: "淨世聖恩 ‧ 伊登與尼德霍格", Attr: "光", Race: "神族", Star: 7},
		{ID: 1, Name: "已有維基技能卡", Attr: "水", Race: "人類", Star: 6, ActiveSkill: "維基原文技", LeaderSkill: "維基隊長技"},
	})
	if err != nil {
		t.Fatal(err)
	}

	monsterRaw := []byte(`export const monsterData = [
		{'id': 11307, 'name': '淨世聖恩', 'skill': [
			{'name': '永世之眷', 'type': 'normal', 'charge': 'EP', 'num': 5, 'description': ` + "`掉落的隊長屬性及心符石添加為「加護」符石`" + `},
			{'name': '聖果永祭', 'type': 'normal', 'charge': 'EP', 'num': 10, 'description': ` + "`獲得「敵技減傷」至 0`" + `}
		]},
		{'id': 1, 'name': '已有維基技能卡', 'skill': [
			{'name': '不該覆蓋', 'type': 'normal', 'charge': 'CD', 'num': 3, 'description': ` + "`不該覆蓋`" + `}
		]}
	];`)
	leaderRaw := []byte(`export const leaderSkillData = [
		{'name': '聖果使命', 'description': ` + "`神族攻擊力 10 倍`" + `, 'monster': [11307]},
		{'name': '不該覆蓋隊長', 'description': ` + "`不該覆蓋`" + `, 'monster': [1]}
	];`)

	res, err := SyncBlankCardSkills(d, monsterRaw, leaderRaw)
	if err != nil {
		t.Fatalf("SyncBlankCardSkills: %v", err)
	}
	if res.CardsUpdated != 1 || res.SkillsAdded != 3 {
		t.Fatalf("unexpected res = %+v", res)
	}

	c11307, _, err := d.GetCard("11307")
	if err != nil {
		t.Fatal(err)
	}
	if c11307.ActiveSkill != "永世之眷" || c11307.ActiveSkill2 != "聖果永祭" || c11307.LeaderSkill != "聖果使命" {
		t.Fatalf("11307 skills not filled: %+v", c11307)
	}
	hasTag := func(tags []string, want string) bool {
		for _, t := range tags {
			if t == want {
				return true
			}
		}
		return false
	}
	if !hasTag(c11307.Tags, "blessing-rune-create") || !hasTag(c11307.Tags, "enemy-skill-dmg-zero") {
		t.Fatalf("11307 expected blessing-rune-create & enemy-skill-dmg-zero tags, got %v", c11307.Tags)
	}

	c1, _, err := d.GetCard("1")
	if err != nil {
		t.Fatal(err)
	}
	if c1.ActiveSkill != "維基原文技" || c1.LeaderSkill != "維基隊長技" {
		t.Fatalf("existing card overwritten: %+v", c1)
	}
}
