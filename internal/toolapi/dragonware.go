// 龍刻／龍刻武裝（fever craft）圖鑑與檢索。
//
// 資料由 internal/teamskill 解析 tos-tools 的 craftData.tsx／armedCraftData.tsx
// 後產生（見 dragonware_data.go）；本檔只負責型別、索引與檢索。
package toolapi

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// DragonwareEntry 是一筆龍刻（Kind "normal"）或龍刻武裝（Kind "armed"）資料。
//
// Modes 是「形態名 → FeverID」，例如 {"龍紋": 7157}；FeverID 就是遊戲內
// 龍刻編號（社群與攻略常以 #7157 指稱）。龍刻武裝另有可裝備卡片清單
// Monsters、三圍加成與「脈動技能（SkillDesc）／武裝常駐能力（ArmedDesc）」。
type DragonwareEntry struct {
	Name      string           `json:"name"`
	Kind      string           `json:"kind"` // "armed"（武裝）｜"normal"（一般龍刻）
	Star      int              `json:"star"`
	Charge    string           `json:"charge,omitempty"`
	Attr      string           `json:"attr,omitempty"`
	Races     []string         `json:"races,omitempty"`
	Monsters  []int            `json:"monsters,omitempty"`
	AddHP     int              `json:"add_hp,omitempty"`
	AddATK    int              `json:"add_atk,omitempty"`
	AddREC    int              `json:"add_rec,omitempty"`
	Modes     map[string]int64 `json:"modes,omitempty"`
	SkillDesc []string         `json:"skill_desc,omitempty"`
	ArmedDesc []string         `json:"armed_desc,omitempty"`
	Tags      []string         `json:"tags,omitempty"`
}

// KindLabel 回傳「龍刻武裝」或「龍刻」。
func (d DragonwareEntry) KindLabel() string {
	if d.Kind == "armed" {
		return "龍刻武裝"
	}
	return "龍刻"
}

// dragonwareModeOrder 是形態名的慣用排序；未列出的形態依字典序接在後面。
var dragonwareModeOrder = []string{"龍紋", "龍印", "龍咒", "龍符", "龍璃", "龍刃", "龍丸", "龍玉", "龍結", "龍弦", "龍輝"}

// ModeNames 依慣用順序回傳此龍刻具備的形態名。
func (d DragonwareEntry) ModeNames() []string {
	rank := make(map[string]int, len(dragonwareModeOrder))
	for i, name := range dragonwareModeOrder {
		rank[name] = i
	}
	names := make([]string, 0, len(d.Modes))
	for name := range d.Modes {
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

// stats 回傳非零的三圍加成摘要（龍刻武裝才有）。
func (d DragonwareEntry) stats() string {
	var parts []string
	if d.AddHP != 0 {
		parts = append(parts, fmt.Sprintf("HP +%d", d.AddHP))
	}
	if d.AddATK != 0 {
		parts = append(parts, fmt.Sprintf("攻 +%d", d.AddATK))
	}
	if d.AddREC != 0 {
		parts = append(parts, fmt.Sprintf("回 +%d", d.AddREC))
	}
	if len(parts) == 0 {
		return ""
	}
	return "三圍：" + strings.Join(parts, "、")
}

// Summary 回傳精簡可讀的一行摘要（含各形態 FeverID）。
func (d DragonwareEntry) Summary() string {
	var traits []string
	traits = append(traits, strconv.Itoa(d.Star)+"★")
	if d.Attr != "" {
		traits = append(traits, d.Attr)
	}
	if len(d.Races) > 0 {
		traits = append(traits, strings.Join(d.Races, "／"))
	}
	line := fmt.Sprintf("%s｜%s（%s）", d.KindLabel(), d.Name, strings.Join(traits, "・"))
	if d.Charge != "" {
		line += "｜充能：" + d.Charge
	}
	if s := d.stats(); s != "" {
		line += "｜" + s
	}
	if len(d.Modes) > 0 {
		names := d.ModeNames()
		modes := make([]string, len(names))
		for i, name := range names {
			modes[i] = fmt.Sprintf("%s#%d", name, d.Modes[name])
		}
		line += "｜形態：" + strings.Join(modes, "、")
	}
	if len(d.SkillDesc) > 0 {
		line += "｜脈動：" + strings.Join(d.SkillDesc, "；")
	}
	if len(d.ArmedDesc) > 0 {
		line += "｜武裝：" + strings.Join(d.ArmedDesc, "；")
	}
	if len(d.Tags) > 0 {
		line += "｜" + strings.Join(d.Tags, "、")
	}
	return line
}

var (
	dragonwareIndexOnce sync.Once
	dragonwareByID      map[int64]int    // FeverID → DragonwareCodex 索引
	dragonwareFormByID  map[int64]string // FeverID → 形態名
)

// buildDragonwareIndex 建立 FeverID → 項目索引（同一 FeverID 重複時以先出現者為準）。
func buildDragonwareIndex() {
	dragonwareByID = make(map[int64]int, len(DragonwareCodex)*4)
	dragonwareFormByID = make(map[int64]string, len(DragonwareCodex)*4)
	for i, entry := range DragonwareCodex {
		for form, id := range entry.Modes {
			if _, exists := dragonwareByID[id]; exists {
				continue
			}
			dragonwareByID[id] = i
			dragonwareFormByID[id] = form
		}
	}
}

// DragonwareByFeverID 以 FeverID（遊戲內龍刻編號，如 7157）查表，回傳該龍刻
// 與該編號所屬的形態名（如「龍紋」）。查表為 O(1)。
func DragonwareByFeverID(id int64) (*DragonwareEntry, string, bool) {
	dragonwareIndexOnce.Do(buildDragonwareIndex)
	idx, ok := dragonwareByID[id]
	if !ok {
		return nil, "", false
	}
	return &DragonwareCodex[idx], dragonwareFormByID[id], true
}

// SearchDragonware 依關鍵字檢索龍刻／龍刻武裝。
//
// 每個 term 會與名稱、純數字 FeverID、可裝備卡片 ID（Monsters）、
// 脈動與武裝效果原文、標籤、充能條件比對；分數高者優先，同名時星數高者優先。
// term 含「龍刻」「龍刻武裝」「fever」「dragonware」時視為列出全部。
func SearchDragonware(terms []string, limit int) []DragonwareEntry {
	if limit <= 0 {
		limit = 8
	}
	clean := make([]string, 0, len(terms))
	for _, t := range terms {
		if nt := normalizeMatchText(t); nt != "" {
			clean = append(clean, nt)
		}
	}
	if len(clean) == 0 {
		return nil
	}
	listAll := false
	for _, nt := range clean {
		switch nt {
		case "龍刻", "龍刻武裝", "武裝龍刻", "fever", "dragonware":
			listAll = true
		}
	}
	dragonwareIndexOnce.Do(buildDragonwareIndex)

	type scored struct {
		entry DragonwareEntry
		score int
	}
	var matches []scored
	joinedNorm := normalizeMatchText(strings.Join(terms, " "))
	for i, e := range DragonwareCodex {
		nName := normalizeMatchText(e.Name)
		nSkill := normalizeMatchText(strings.Join(e.SkillDesc, " "))
		nArmed := normalizeMatchText(strings.Join(e.ArmedDesc, " "))
		nEffect := nSkill + " " + nArmed
		nTags := normalizeMatchText(strings.Join(e.Tags, " "))
		nCharge := normalizeMatchText(e.Charge)
		nAttr := normalizeMatchText(e.Attr + " " + strings.Join(e.Races, " "))

		score := 0
		if listAll {
			score = 1
		}
		if len([]rune(joinedNorm)) >= 3 && strings.Contains(nEffect, joinedNorm) {
			score += 45
		}
		for _, nt := range clean {
			switch {
			case nName == nt:
				score += 120
			case strings.Contains(nName, nt):
				score += 40
			}
			// 社群常以「#7157」指稱 FeverID：數值解析前先去除半形／全形井號。
			numTok := strings.TrimPrefix(strings.TrimPrefix(nt, "#"), "＃")
			if n, err := strconv.Atoi(numTok); err == nil {
				if idx, ok := dragonwareByID[int64(n)]; ok && idx == i {
					score += 90
				}
				if containsInt(e.Monsters, n) {
					score += 70
				}
			}
			if strings.Contains(nArmed, nt) {
				score += 25
			}
			if strings.Contains(nSkill, nt) {
				score += 18
			} else if !strings.Contains(nArmed, nt) && (strings.Contains(nTags, nt) || strings.Contains(nCharge, nt) || strings.Contains(nAttr, nt)) {
				score += 15
			}
			// 標籤與查詢完全相同時視為精準命中（例：「無視五屬盾」）。
			for _, tag := range e.Tags {
				if normalizeMatchText(tag) == nt {
					score += 30
					break
				}
			}
		}
		if score > 0 {
			if e.Kind == "armed" {
				score += 3
			}
			matches = append(matches, scored{entry: e, score: score})
		}
	}

	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		if matches[i].entry.Star != matches[j].entry.Star {
			return matches[i].entry.Star > matches[j].entry.Star
		}
		return matches[i].entry.Name < matches[j].entry.Name
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]DragonwareEntry, len(matches))
	for i := range matches {
		out[i] = matches[i].entry
	}
	return out
}

// FirstFeverID 回傳這筆龍刻圖鑑條目最具代表性的 FeverID（按慣用形態順序取第一個）。
func (d DragonwareEntry) FirstFeverID() int64 {
	for _, form := range d.ModeNames() {
		if id, ok := d.Modes[form]; ok && id > 0 {
			return id
		}
	}
	for _, id := range d.Modes {
		if id > 0 {
			return id
		}
	}
	return 0
}

// DragonwareCounterMatches 以解盾條件關鍵字反查適配龍刻／武裝（過濾掉「龍刻」等泛用詞以免列出全表）。
func DragonwareCounterMatches(terms []string, limit int) []DragonwareEntry {
	var specific []string
	for _, t := range terms {
		nt := normalizeMatchText(t)
		switch nt {
		case "", "龍刻", "龍刻武裝", "武裝龍刻", "fever", "dragonware",
			"無視", "解除", "消除", "還原", "反制", "針對", "技能":
			continue
		}
		if len([]rune(nt)) < 2 {
			continue
		}
		specific = append(specific, t)
	}
	if len(specific) == 0 {
		return nil
	}
	return SearchDragonware(specific, limit)
}

// DragonwareForCard 綜合官方 PreferredDragonware 與武裝 Monsters 適用表，回傳卡片可裝備的龍刻詳情（已去重）。
func DragonwareForCard(cardID int64, preferred []db.DragonwareHint) []DragonwareEntry {
	var out []DragonwareEntry
	seen := map[string]bool{}
	add := func(e DragonwareEntry) {
		if e.Name == "" || seen[e.Name] {
			return
		}
		seen[e.Name] = true
		out = append(out, e)
	}
	for _, h := range preferred {
		if e, _, ok := DragonwareByFeverID(h.FeverID); ok {
			add(*e)
		}
	}
	if cardID > 0 {
		dragonwareIndexOnce.Do(buildDragonwareIndex)
		for _, e := range DragonwareCodex {
			if containsInt(e.Monsters, int(cardID)) {
				add(e)
				if len(out) >= 8 {
					break
				}
			}
		}
	}
	return out
}

// containsInt 回報 slice 是否含 n。
func containsInt(slice []int, n int) bool {
	for _, v := range slice {
		if v == n {
			return true
		}
	}
	return false
}
