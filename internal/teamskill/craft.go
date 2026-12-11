// tos-tools 龍刻（craftData.tsx）與龍刻武裝（armedCraftData.tsx）資料解析。
//
// 兩個檔案與 monsterData.tsx 同為 JS 資料字面量，先以 ConvertExportArray
// 轉成 JSON，再用寬鬆欄位型別解碼：社群資料的 race／attribute 偶有字串與
// 陣列混用、craftData 的 star 多數寫成字串 '1'，欄位缺漏也屬常態。
package teamskill

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// 龍刻資料來源（tos-tools，蒼曜社群維護）。
const (
	DefaultArmedCraftDataURL = "https://raw.githubusercontent.com/tinghan33704/tos-tools/main/src/constant/armedCraftData.tsx"
	DefaultCraftDataURL      = "https://raw.githubusercontent.com/tinghan33704/tos-tools/main/src/constant/craftData.tsx"
)

// ArmedCraft 是一筆龍刻武裝資料（armedCraftData.tsx 的單一元素）。
// Modes 是「形態名 → FeverID」，例如 龍紋: 3031。
type ArmedCraft struct {
	Name      string
	Modes     map[string]int
	Monsters  []int // 可裝備此武裝的卡片 ID
	Star      int
	Charge    string
	Attrs     []string // attribute，通常 0–1 個，偶有陣列
	Races     []string // race，通常 0–1 個，偶有陣列
	Series    []string
	AddHP     int
	AddATK    int
	AddREC    int
	SkillDesc []string // 脈動技能（開龍刻時發動）
	SkillTags []string
	ArmedDesc []string // 武裝常駐能力
	ArmedTags []string
}

// Craft 是一筆一般龍刻資料（craftData.tsx 的單一元素）。
type Craft struct {
	Name        string
	Modes       map[string]int
	Star        int
	Charge      string
	Attrs       []string
	Races       []string
	Description []string // 脈動技能
	Tags        []string
}

// ParseArmedCraft 解析 armedCraftData.tsx。
func ParseArmedCraft(raw []byte) ([]ArmedCraft, error) {
	js, err := ConvertExportArray(raw, "armedCraftData")
	if err != nil {
		return nil, err
	}
	var rows []rawArmedCraft
	if err := json.Unmarshal(js, &rows); err != nil {
		return nil, fmt.Errorf("armedCraftData 解碼失敗: %w", err)
	}
	out := make([]ArmedCraft, 0, len(rows))
	for _, r := range rows {
		if strings.TrimSpace(r.Name) == "" {
			continue
		}
		out = append(out, ArmedCraft{
			Name:      r.Name,
			Modes:     toModeInts(r.Mode),
			Monsters:  toInts(r.Monster),
			Star:      int(r.Star),
			Charge:    strings.Join(r.Charge, "、"),
			Attrs:     append([]string(nil), r.Attribute...),
			Races:     append([]string(nil), r.Race...),
			Series:    append([]string(nil), r.Series...),
			AddHP:     int(r.AddHP),
			AddATK:    int(r.AddATK),
			AddREC:    int(r.AddREC),
			SkillDesc: append([]string(nil), r.SkillDescription...),
			SkillTags: append([]string(nil), r.SkillTag...),
			ArmedDesc: append([]string(nil), r.ArmedDescription...),
			ArmedTags: append([]string(nil), r.ArmedTag...),
		})
	}
	return out, nil
}

// ParseCraft 解析 craftData.tsx。
func ParseCraft(raw []byte) ([]Craft, error) {
	js, err := ConvertExportArray(raw, "craftData")
	if err != nil {
		return nil, err
	}
	var rows []rawCraft
	if err := json.Unmarshal(js, &rows); err != nil {
		return nil, fmt.Errorf("craftData 解碼失敗: %w", err)
	}
	out := make([]Craft, 0, len(rows))
	for _, r := range rows {
		if strings.TrimSpace(r.Name) == "" {
			continue
		}
		out = append(out, Craft{
			Name:        r.Name,
			Modes:       toModeInts(r.Mode),
			Star:        int(r.Star),
			Charge:      strings.Join(r.Charge, "、"),
			Attrs:       append([]string(nil), r.Attribute...),
			Races:       append([]string(nil), r.Race...),
			Description: append([]string(nil), r.Description...),
			Tags:        append([]string(nil), r.Tag...),
		})
	}
	return out, nil
}

// rawArmedCraft 是 armedCraftData.tsx 單一元素的寬鬆解碼目標。
type rawArmedCraft struct {
	Name             string            `json:"name"`
	Mode             map[string]laxInt `json:"mode"`
	Monster          []laxInt          `json:"monster"`
	Star             laxInt            `json:"star"`
	Charge           laxStrings        `json:"charge"`
	Attribute        laxStrings        `json:"attribute"`
	Race             laxStrings        `json:"race"`
	Series           laxStrings        `json:"series"`
	AddHP            laxInt            `json:"add_hp"`
	AddATK           laxInt            `json:"add_atk"`
	AddREC           laxInt            `json:"add_rec"`
	SkillDescription laxStrings        `json:"skill_description"`
	SkillTag         laxStrings        `json:"skill_tag"`
	ArmedDescription laxStrings        `json:"armed_description"`
	ArmedTag         laxStrings        `json:"armed_tag"`
}

// rawCraft 是 craftData.tsx 單一元素的寬鬆解碼目標。
type rawCraft struct {
	Name        string            `json:"name"`
	Mode        map[string]laxInt `json:"mode"`
	Star        laxInt            `json:"star"`
	Charge      laxStrings        `json:"charge"`
	Attribute   laxStrings        `json:"attribute"`
	Race        laxStrings        `json:"race"`
	Description laxStrings        `json:"description"`
	Tag         laxStrings        `json:"tag"`
}

// laxStrings 接受字串或字串陣列，統一成 []string。
type laxStrings []string

func (f *laxStrings) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = nil
		return nil
	}
	switch b[0] {
	case '[':
		var ss []string
		if err := json.Unmarshal(b, &ss); err != nil {
			return err
		}
		*f = ss
	case '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		if s == "" {
			*f = nil
		} else {
			*f = []string{s}
		}
	default:
		return fmt.Errorf("laxStrings: 無法解析 %q", string(b))
	}
	return nil
}

// laxInt 接受數字或數字字串（craftData 的 star 多為 '1' 這種寫法），空字串視為 0。
type laxInt int

func (f *laxInt) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return fmt.Errorf("laxInt: %q 不是整數", s)
		}
		*f = laxInt(n)
		return nil
	}
	var n int
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*f = laxInt(n)
	return nil
}

func toModeInts(m map[string]laxInt) map[string]int {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = int(v)
	}
	return out
}

func toInts(vs []laxInt) []int {
	if len(vs) == 0 {
		return nil
	}
	out := make([]int, len(vs))
	for i, v := range vs {
		out[i] = int(v)
	}
	return out
}
