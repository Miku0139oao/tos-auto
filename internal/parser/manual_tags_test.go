package parser

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestManualSkillTagsSaveLoadAndApply(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manual_tags.json")
	t.Cleanup(func() {
		_ = LoadManualTagsFile(filepath.Join(t.TempDir(), "missing.json"))
	})

	updates := []ManualSkillEntry{
		{
			Kind:       "enemy",
			SrcID:      "10007",
			Name:       "每回合隨機霧化 1 個位置",
			AddTags:    []string{"hidden-runes", "fog-remove"},
			RemoveTags: []string{"attack-down"},
			Family:     "迷霧",
			Note:       "手動測試",
		},
		{
			Kind:    "active",
			Name:    "測試主動技",
			AddTags: []string{"cd-reduce", "attack-up"},
		},
	}
	if err := SaveManualEntriesFile(path, updates); err != nil {
		t.Fatal(err)
	}
	if err := LoadManualTagsFile(path); err != nil {
		t.Fatal(err)
	}

	got, fam, ok := ApplyManualSkillTags("enemy", "10007", "每回合隨機霧化 1 個位置", []string{"attack-down", "combo-shield"})
	if !ok || fam != "迷霧" {
		t.Fatalf("ApplyManualSkillTags ok=%v fam=%q", ok, fam)
	}
	want := []string{"combo-shield", "hidden-runes", "fog-remove"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ApplyManualSkillTags = %v, want %v", got, want)
	}

	cardGot := ApplyCardManualTags("測試主動技/2621", "", "", []string{"water-convert"})
	wantCard := []string{"water-convert", "cd-reduce", "attack-up"}
	if !reflect.DeepEqual(cardGot, wantCard) {
		t.Fatalf("ApplyCardManualTags = %v, want %v", cardGot, wantCard)
	}

	// 空覆寫會移除該條目
	if err := SaveManualEntriesFile(path, []ManualSkillEntry{{Kind: "active", Name: "測試主動技"}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := LookupManualSkillTag("active", "", "測試主動技"); ok {
		t.Fatal("清除後不應再存在 測試主動技 覆寫")
	}
}
