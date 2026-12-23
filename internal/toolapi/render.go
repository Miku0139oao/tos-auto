package toolapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/parser"
	"github.com/Miku0139oao/tos-auto/internal/render"
	"github.com/Miku0139oao/tos-auto/internal/version"
)

// RenderResult 是一次圖卡生成的結果（含版本資訊）。
type RenderResult struct {
	Kind        string `json:"kind"`
	Key         string `json:"key"`
	File        string `json:"file"`
	Hash        string `json:"hash"`
	DataVersion string `json:"data_version"`
	ToolVersion string `json:"tool_version"`
	GeneratedAt string `json:"generated_at,omitempty"`
	Cached      bool   `json:"cached"`
	Portrait    bool   `json:"portrait"`           // 是否嵌入了角色圖／代表圖
	PNGFile     string `json:"png_file,omitempty"` // --png 產生的點陣圖
	PNGBytes    int    `json:"png_bytes,omitempty"`
	PNGError    string `json:"png_error,omitempty"`
	// ImageError 說明為什麼沒有隨結果附上圖檔本體（讀取失敗或超過大小上限）。
	ImageError string `json:"image_error,omitempty"`
}

// RenderOptions 是一次圖卡生成的選項。
type RenderOptions struct {
	OutDir    string
	Force     bool
	WithImage bool   // 是否嵌入維基圖片
	PNG       bool   // 是否同時輸出 PNG
	Theme     string // "dark"（預設）| "light"
	// Context 可中止長時間的抓圖與渲染（例如 MCP 呼叫被取消）；零值為
	// context.Background()。
	Context context.Context
}

func (o RenderOptions) ctx() context.Context {
	if o.Context != nil {
		return o.Context
	}
	return context.Background()
}

// CheckEntry 是 manifest 中單一圖卡的狀態。
type CheckEntry struct {
	Key         string `json:"key"`
	File        string `json:"file"`
	Stale       bool   `json:"stale"`
	Reason      string `json:"reason,omitempty"`
	DataVersion string `json:"data_version"`
}

// CheckResult 是圖卡版本檢查結果。
type CheckResult struct {
	OutDir      string       `json:"out_dir"`
	DataVersion string       `json:"data_version"`
	Checked     int          `json:"checked"`
	StaleCount  int          `json:"stale_count"`
	Entries     []CheckEntry `json:"entries"`
}

func cdText(maxCD, minCD, maxEP, minEP int) string {
	if maxEP > 0 {
		return fmt.Sprintf("EP %d→%d", maxEP, minEP)
	}
	if minEP > 0 {
		return fmt.Sprintf("EP %d", minEP)
	}
	if maxCD > 0 {
		return fmt.Sprintf("CD %d→%d", maxCD, minCD)
	}
	if minCD > 0 {
		return fmt.Sprintf("CD %d", minCD)
	}
	return ""
}

func (a *API) buildCardSpec(cv *CardView) render.CardSpec {
	c := cv.Card
	idStr := fmt.Sprintf("#%03d", c.ID)
	badges := []render.Badge{{Text: idStr, Tone: "muted", Mono: true}}
	if c.Attr != "" {
		badges = append(badges, render.Badge{Text: c.Attr, Tone: "attr"})
	}
	if c.Race != "" {
		badges = append(badges, render.Badge{Text: c.Race})
	}
	if c.Star > 0 {
		badges = append(badges, render.Badge{Text: fmt.Sprintf("%d★", c.Star), Tone: "soft", Mono: true})
	}
	if c.Cost > 0 {
		badges = append(badges, render.Badge{Text: fmt.Sprintf("空間 %d", c.Cost), Mono: true})
	}
	if c.MaxLevel > 0 {
		badges = append(badges, render.Badge{Text: fmt.Sprintf("滿等 Lv.%d", c.MaxLevel), Mono: true})
	}
	if series := parser.NormalizeWikiText(strings.TrimSpace(c.Series)); series != "" {
		badges = append(badges, render.Badge{Text: series, Tone: "muted"})
	}

	hpStat := render.Stat{Label: "HP", Value: commaNum(strconv.Itoa(c.HPMax))}
	if c.HPMin > 0 && c.HPMin != c.HPMax {
		hpStat.Sub = "Lv.1 " + commaNum(strconv.Itoa(c.HPMin))
	}
	atkStat := render.Stat{Label: "ATK", Value: commaNum(strconv.Itoa(c.ATKMax))}
	if c.ATKMin > 0 && c.ATKMin != c.ATKMax {
		atkStat.Sub = "Lv.1 " + commaNum(strconv.Itoa(c.ATKMin))
	}
	recStat := render.Stat{Label: "REC", Value: commaNum(strconv.Itoa(c.RECMax))}
	if c.RECMin > 0 && c.RECMin != c.RECMax {
		recStat.Sub = "Lv.1 " + commaNum(strconv.Itoa(c.RECMin))
	}

	name := parser.NormalizeWikiText(strings.TrimSpace(c.Name))
	if name == "" {
		name = c.Name
	}

	spec := render.CardSpec{
		Kind:   "card",
		ID:     idStr,
		Name:   name,
		Attr:   c.Attr,
		Icon:   c.Attr,
		Badges: badges,
		Stats:  []render.Stat{hpStat, atkStat, recStat},
	}

	addSkillBlock := func(tag, tone string, sk *SkillBrief, maxLines int) {
		if sk == nil {
			return
		}
		skName := parser.NormalizeWikiText(strings.TrimSpace(sk.Name))
		if skName == "" {
			skName = sk.Name
		}
		eff := parser.NormalizeWikiText(sk.Effect)
		lines := render.ReflowSkillText(eff)
		if len(lines) == 0 && strings.TrimSpace(sk.Effect) != "" {
			lines = []string{sk.Effect}
		}
		spec.Blocks = append(spec.Blocks, render.Block{
			Tag:      tag,
			Title:    skName,
			Meta:     cdText(sk.MaxCD, sk.MinCD, sk.MaxEP, sk.MinEP),
			Tone:     tone,
			Lines:    lines,
			Span:     2,
			MaxLines: maxLines,
		})
	}

	addSkillBlock("主動技", "accent", cv.ActiveSkill, 14)
	addSkillBlock("主動技 2", "accent", cv.ActiveSkill2, 12)
	addSkillBlock("隊長技", "leader", cv.LeaderSkill, 10)

	// 隊伍技（若存在，最多展示前 3 條並呈現連動對象與發動條件）
	if len(cv.TeamSkills) > 0 {
		limit := len(cv.TeamSkills)
		if limit > 3 {
			limit = 3
		}
		items := make([]render.BlockItem, 0, limit+1)
		for i := 0; i < limit; i++ {
			ts := cv.TeamSkills[i]
			desc := parser.NormalizeWikiText(ts.Description)
			lines := render.ReflowSkillText(desc)
			var subs []string
			if act := strings.Join(render.ReflowSkillText(parser.NormalizeWikiText(ts.Activate)), " "); act != "" {
				subs = append(subs, "條件："+act)
			}
			if len(ts.Relative) > 0 {
				var rel []string
				for j, rc := range ts.Relative {
					if j >= 4 {
						rel = append(rel, fmt.Sprintf("…等 %d 項", len(ts.Relative)))
						break
					}
					if rc.ID > 0 && rc.Name != "" {
						rel = append(rel, fmt.Sprintf("#%d %s", rc.ID, rc.Name))
					} else if rc.Name != "" {
						rel = append(rel, rc.Name)
					} else if rc.ID > 0 {
						rel = append(rel, fmt.Sprintf("#%d", rc.ID))
					}
				}
				if len(rel) > 0 {
					subs = append(subs, "連動："+strings.Join(rel, "、"))
				}
			}
			items = append(items, render.BlockItem{
				Badge: fmt.Sprintf("第 %d 條", i+1),
				Lines: lines,
				Sub:   strings.Join(subs, " ｜ "),
			})
		}
		if len(cv.TeamSkills) > limit {
			items = append(items, render.BlockItem{
				Sub: fmt.Sprintf("※ 另含 %d 條隊伍技（可用 CLI/MCP 查全文）", len(cv.TeamSkills)-limit),
			})
		}
		spec.Blocks = append(spec.Blocks, render.Block{
			Tag:   "隊伍技",
			Title: "隊伍技能",
			Meta:  fmt.Sprintf("%d 條", len(cv.TeamSkills)),
			Tone:  "team",
			Items: items,
			Span:  2,
		})
	}

	// 昇華效果
	if c.Refine != "" {
		var rows []struct {
			Level  int             `json:"level"`
			Effect string          `json:"effect"`
			Cost   json.RawMessage `json:"cost"`
		}
		if json.Unmarshal([]byte(c.Refine), &rows) == nil && len(rows) > 0 {
			lines := make([]string, 0, len(rows))
			for _, r := range rows {
				eff := parser.NormalizeWikiText(r.Effect)
				if eff == "" {
					continue
				}
				line := fmt.Sprintf("Lv.%d：%s", r.Level, eff)
				if cost := strings.Trim(strings.TrimSpace(string(r.Cost)), `"`); cost != "" && cost != "null" {
					line += "（消耗 " + cost + "）"
				}
				lines = append(lines, line)
			}
			if len(lines) > 0 {
				spec.Blocks = append(spec.Blocks, render.Block{
					Tag:      "昇華",
					Title:    "昇華強化",
					Meta:     fmt.Sprintf("%d 階", len(lines)),
					Tone:     "refine",
					Lines:    lines,
					Span:     2,
					MaxLines: 12,
				})
			}
		}
	}

	spec.Chips = capStrings(cv.TagNames, 18)
	return spec
}

func (a *API) counterBlocks(s model.Skill) []render.Block {
	candidate := strings.TrimSpace(s.Family)
	if candidate == "" {
		candidate = s.Name
	}
	cv, err := a.Counters(candidate, 3)
	if err != nil {
		return nil
	}
	var hardItems []render.BlockItem
	var softLines []string
	for _, m := range cv.Matches {
		if m.Tag.Kind != "enemy" {
			continue
		}
		for _, ctr := range m.Tag.Counters {
			switch ctr.Type {
			case "card_tag":
				if len(hardItems) >= 6 {
					continue
				}
				note := ctr.Note
				if note == "" {
					note = ctr.Value
				}
				var sampleText string
				if cards := m.CounterCards[ctr.Value]; len(cards) > 0 {
					sorted := append([]CardMini(nil), cards...)
					sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID > sorted[j].ID })
					limit := len(sorted)
					if limit > 3 {
						limit = 3
					}
					parts := make([]string, 0, limit)
					for i := 0; i < limit; i++ {
						parts = append(parts, fmt.Sprintf("#%d %s", sorted[i].ID, sorted[i].Name))
					}
					sampleText = "代表卡：" + strings.Join(parts, "、")
				}
				hardItems = append(hardItems, render.BlockItem{
					Badge:   "硬解",
					Heading: note,
					Sub:     sampleText,
				})
			case "strategy":
				if len(softLines) >= 6 {
					continue
				}
				for _, ln := range render.ReflowSkillText(ctr.Value) {
					softLines = append(softLines, "・"+ln)
				}
			}
		}
		break // 只取第一個敵技家族
	}

	span := 2
	if len(hardItems) > 0 && len(softLines) > 0 {
		span = 1
	}
	var blocks []render.Block
	if len(hardItems) > 0 {
		blocks = append(blocks, render.Block{
			Tag:   "硬解",
			Title: "破盾對策卡標籤",
			Meta:  fmt.Sprintf("%d 類", len(hardItems)),
			Tone:  "hard",
			Items: hardItems,
			Span:  span,
		})
	}
	if len(softLines) > 0 {
		blocks = append(blocks, render.Block{
			Tag:   "軟解",
			Title: "走位／通關策略",
			Meta:  fmt.Sprintf("%d 條", len(softLines)),
			Tone:  "soft",
			Lines: softLines,
			Span:  span,
		})
	}
	return blocks
}

func (a *API) buildEnemySpec(sv *SkillView) render.CardSpec {
	s := sv.Skill
	name := parser.NormalizeWikiText(s.Name)
	if name == "" {
		name = s.Name
	}
	badges := make([]render.Badge, 0, 4)
	if s.SrcID != "" {
		badges = append(badges, render.Badge{Text: "ES" + s.SrcID, Tone: "muted", Mono: true})
	} else {
		badges = append(badges, render.Badge{Text: "名稱式敵技", Tone: "muted"})
	}
	if fam := parser.NormalizeWikiText(strings.TrimSpace(s.Family)); fam != "" {
		badges = append(badges, render.Badge{Text: "家族：" + fam, Tone: "soft"})
	}
	if slugs := parser.DetectFamilies(s.Name, s.Family, s.Effect); len(slugs) > 0 {
		if f, ok := parser.FamilyBySlug(slugs[0]); ok && f.Name != "" {
			badges = append(badges, render.Badge{Text: f.Name, Tone: "danger"})
		}
	}

	spec := render.CardSpec{
		Kind:   "enemy",
		ID:     "ES" + s.SrcID,
		Name:   name,
		Icon:   "敵技",
		Badges: badges,
	}
	if s.Effect != "" {
		eff := parser.NormalizeWikiText(s.Effect)
		lines := render.ReflowSkillText(eff)
		if len(lines) == 0 {
			lines = []string{s.Effect}
		}
		spec.Blocks = append(spec.Blocks, render.Block{
			Tag:      "效果",
			Title:    "敵技效果",
			Tone:     "danger",
			Lines:    lines,
			Span:     2,
			MaxLines: 14,
		})
	}
	if s.Detail != "" {
		det := parser.NormalizeWikiText(s.Detail)
		lines := render.ReflowSkillText(det)
		if len(lines) == 0 {
			lines = []string{s.Detail}
		}
		spec.Blocks = append(spec.Blocks, render.Block{
			Tag:      "說明",
			Title:    "機制補充",
			Tone:     "muted",
			Lines:    lines,
			Span:     2,
			MaxLines: 10,
		})
	}
	spec.Blocks = append(spec.Blocks, a.counterBlocks(s)...)
	spec.Chips = displayChips(capStrings(sv.TagNames, 18))
	return spec
}

// enemyFlagNames 將未定義中文標籤的跨家族機制 slug 轉為可讀名稱。
var enemyFlagNames = map[string]string{
	"enemy-uncontrollable":    "無法控制",
	"enemy-ignores-reduction": "無視減傷",
	"enemy-ignores-undying":   "無視意志",
}

// ───────────────────────── 關卡圖卡 ─────────────────────────

// isDigits 判斷字串是否全為 ASCII 數字。
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// commaNum 為純數字字串加上千分位；非數字原樣回傳。
func commaNum(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if !isDigits(s) {
		return s
	}
	digits := strings.TrimLeft(s, "0")
	if digits == "" {
		return "0"
	}
	var b strings.Builder
	if pre := len(digits) % 3; pre > 0 {
		b.WriteString(digits[:pre])
	}
	for i := len(digits) % 3; i < len(digits); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}

// waveLine 產生單一波次的一行摘要：敵人（屬性）｜ HP · ATK · CD · DEF。
// 波次若有標註屬性（例如「敵轉光」），優先於卡片本身屬性。
func waveLine(w WaveView) string {
	name := parser.NormalizeWikiText(strings.TrimSpace(w.EnemyName))
	if name == "" {
		name = "未知敵人"
	}
	attr := strings.TrimSpace(w.Attr)
	if attr == "" {
		attr = strings.TrimSpace(w.CardAttr)
	}
	if attr != "" {
		name += "（" + attr + "）"
	}
	parts := make([]string, 0, 4)
	if v := strings.TrimSpace(w.HP); v != "" {
		parts = append(parts, "HP "+commaNum(v))
	}
	if v := strings.TrimSpace(w.Damage); v != "" {
		parts = append(parts, "ATK "+commaNum(v))
	}
	if v := strings.TrimSpace(w.CD); v != "" {
		parts = append(parts, "CD "+v)
	}
	if v := strings.TrimSpace(w.Def); v != "" {
		parts = append(parts, "DEF "+commaNum(v))
	}
	if len(parts) > 0 {
		name += " ｜ " + strings.Join(parts, " · ")
	}
	return name
}

// cardLabel 把純數字的卡片編號轉成「#編號 名稱」；非數字原樣回傳。
func (a *API) cardLabel(id string) string {
	id = strings.TrimSpace(id)
	if !isDigits(id) {
		return id
	}
	if c, _, err := a.DB.GetCard(id); err == nil && c != nil && c.Name != "" {
		return fmt.Sprintf("#%s %s", id, parser.NormalizeWikiText(c.Name))
	}
	return "#" + id
}

var reRewardKey = regexp.MustCompile(`^(A|AC)(\d+)$`)

// rewardKeyLess 讓獎勵鍵依 A1…A10、AC1…AC5 的數字順序排列。
func rewardKeyLess(a, b string) bool {
	ma := reRewardKey.FindStringSubmatch(a)
	mb := reRewardKey.FindStringSubmatch(b)
	if ma == nil || mb == nil {
		return a < b
	}
	if ma[1] != mb[1] {
		return ma[1] == "A" // A 系列排在 AC 系列前
	}
	na, _ := strconv.Atoi(ma[2])
	nb, _ := strconv.Atoi(mb[2])
	return na < nb
}

// rewardUnit 正規化獎勵數量：去掉「隻」、避免重複乘號。
func rewardUnit(v any) string {
	u := strings.TrimSpace(fmt.Sprint(v))
	if u == "" || u == "<nil>" {
		return ""
	}
	if strings.HasSuffix(u, "隻") {
		u = strings.TrimSpace(strings.TrimSuffix(u, "隻"))
	}
	if u == "" {
		return ""
	}
	if strings.HasPrefix(u, "×") {
		return u
	}
	return "×" + u
}

// parseStageExtras 解析 stages.rewards JSON 中的關卡成就與通關獎勵。
// 通關獎勵涵蓋 A1–A10（含數量 A1U–A10U）與 AC1–AC5；純數字視為卡片編號，
// 其餘（靈魂、回體劑、金幣…）原樣輸出。A1 缺漏但有 A1U 時依模板預設為魔法石。
func (a *API) parseStageExtras(raw string) (achievements, rewards []string) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, nil
	}
	var groups [][]string
	if b, ok := m["關卡成就"]; ok && json.Unmarshal(b, &groups) == nil {
		for _, g := range groups {
			if len(g) == 0 {
				continue
			}
			achievements = append(achievements, strings.Join(g, "；"))
		}
	}
	var entries []map[string]any
	if b, ok := m["通關獎勵"]; ok && json.Unmarshal(b, &entries) == nil {
		seen := make(map[string]bool)
		add := func(label string) {
			label = strings.TrimSpace(label)
			if label == "" || seen[label] {
				return
			}
			seen[label] = true
			rewards = append(rewards, label)
		}
		for _, e := range entries {
			keys := make([]string, 0, len(e))
			for k := range e {
				keys = append(keys, k)
			}
			sort.Slice(keys, func(i, j int) bool { return rewardKeyLess(keys[i], keys[j]) })
			for _, k := range keys {
				if !reRewardKey.MatchString(k) {
					continue
				}
				v := strings.TrimSpace(fmt.Sprint(e[k]))
				if v == "" || v == "<nil>" {
					continue
				}
				label := v
				if isDigits(v) {
					label = a.cardLabel(v)
				}
				if u := rewardUnit(e[k+"U"]); u != "" {
					label += " " + u
				}
				add(label)
			}
			if _, ok := e["A1"]; !ok {
				if u := rewardUnit(e["A1U"]); u != "" {
					add("魔法石 " + u)
				}
			}
		}
	}
	return achievements, rewards
}

// classifyEnemySkillTier 依敵技效果關鍵詞回傳視覺威脅等級（critical / shield / hazard / normal）。
func classifyEnemySkillTier(name string) string {
	switch {
	case strings.Contains(name, "先攻"),
		strings.Contains(name, "突擊"),
		strings.Contains(name, "即死"),
		strings.Contains(name, "必殺"),
		strings.Contains(name, "滅襲"),
		strings.Contains(name, "自爆"),
		strings.Contains(name, "血量越低"),
		strings.Contains(name, "無法控制"),
		strings.Contains(name, "無視減傷"),
		strings.Contains(name, "無視意志"),
		strings.Contains(name, "連擊追打"),
		strings.Contains(name, "追打"),
		strings.Contains(name, "反彈"),
		strings.Contains(name, "反擊"),
		strings.Contains(name, "中毒"),
		strings.Contains(name, "毒害"),
		strings.Contains(name, "燃燒"),
		strings.Contains(name, "扣血"):
		return "critical"
	case strings.Contains(name, "盾"),
		strings.Contains(name, "Combo"),
		strings.Contains(name, "首消"),
		strings.Contains(name, "攻前"),
		strings.Contains(name, "減傷"),
		strings.Contains(name, "強化"),
		strings.Contains(name, "迴避"),
		strings.Contains(name, "敵轉"),
		strings.Contains(name, "固防"),
		strings.Contains(name, "防禦"),
		strings.Contains(name, "零化"),
		strings.Contains(name, "能力繼承"),
		strings.Contains(name, "越攻越強"),
		strings.Contains(name, "癒攻"):
		return "shield"
	case strings.Contains(name, "風化"),
		strings.Contains(name, "冰凍"),
		strings.Contains(name, "凍結"),
		strings.Contains(name, "冰封"),
		strings.Contains(name, "石化"),
		strings.Contains(name, "電擊"),
		strings.Contains(name, "粘腐"),
		strings.Contains(name, "隱藏"),
		strings.Contains(name, "黑白"),
		strings.Contains(name, "弱化"),
		strings.Contains(name, "問號"),
		strings.Contains(name, "腐蝕"),
		strings.Contains(name, "鎖定"),
		strings.Contains(name, "爆破"),
		strings.Contains(name, "禁消"),
		strings.Contains(name, "轉珠減"),
		strings.Contains(name, "減秒"),
		strings.Contains(name, "回復力變0"),
		strings.Contains(name, "回復顛倒"),
		strings.Contains(name, "印記"),
		strings.Contains(name, "轉珠技無效"),
		strings.Contains(name, "扣除"),
		strings.Contains(name, "重置"):
		return "hazard"
	default:
		return "normal"
	}
}

// resolveWaveGroups 回傳與 waves 等長的回合群組鍵，將雙血／三血（如 "7-1"、"7-2"）歸為同一組 "7"，
// 並保留獨立範圍（如 "1-3"）與同場雙敵共組語意。
func resolveWaveGroups(waves []WaveView) []string {
	groups := make([]string, len(waves))
	for i, w := range waves {
		r := strings.TrimSpace(w.Round)
		if r == "" {
			groups[i] = strconv.Itoa(w.Idx)
			continue
		}
		if dash := strings.LastIndexByte(r, '-'); dash > 0 {
			suf := r[dash+1:]
			base := r[:dash]
			isHP := hasWaveFlag(w.Flags, "雙血") || hasWaveFlag(w.Flags, "三血")
			if !isHP && (suf == "2" || suf == "3") && i > 0 && groups[i-1] == base {
				isHP = true
			}
			if isHP {
				groups[i] = base
				continue
			}
		}
		groups[i] = r
	}
	return groups
}

func hasWaveFlag(flags []string, target string) bool {
	for _, f := range flags {
		if f == target {
			return true
		}
	}
	return false
}

// buildStageSpec 把關卡詳情組成結構化圖卡內容（屬性層徽章、體力／層數／EXP、波次卡片、成就與獎勵）。
func (a *API) buildStageSpec(sv StageView) render.CardSpec {
	st := sv.Stage
	// 官方敵技圖示以波次 ESID 精確對位：SkillsByNames 同名技能可能取到不同 src_id 的列
	// （例如同名「25%盾」有不同 ES 模板與圖示），只有 ESID 對應的 skills 列才是這個敵技的圖示。
	esIconByID := map[string]string{}
	{
		var ids []string
		seen := map[string]bool{}
		for _, w := range sv.Waves {
			for _, raw := range w.ESIDs {
				id := strings.TrimSpace(raw)
				if id != "" && !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
		}
		if len(ids) > 0 && a.DB != nil {
			if m, err := a.DB.SceneSkillsByIDs(ids); err == nil {
				for id, s := range m {
					if s == nil {
						continue
					}
					if files := SkillIconFiles(s); len(files) > 0 {
						esIconByID[id] = strings.Join(files, ",")
					}
				}
			}
		}
	}
	idStr := fmt.Sprintf("ST-%d", st.ID)
	badges := []render.Badge{{Text: idStr, Tone: "muted", Mono: true}}
	if st.Category != "" {
		tone := ""
		if strings.Contains(st.Category, "地獄") || strings.Contains(st.Category, "夢魘") || strings.Contains(st.Category, "災厄") {
			tone = "danger"
		}
		badges = append(badges, render.Badge{Text: st.Category, Tone: tone})
	}
	if st.Attr != "" {
		badges = append(badges, render.Badge{Text: st.Attr, Tone: "attr"})
	}
	if st.Series != "" {
		if s := parser.NormalizeWikiText(st.Series); s != "" {
			badges = append(badges, render.Badge{Text: s, Tone: "muted"})
		}
	}

	name := parser.NormalizeWikiText(st.Name)
	if name == "" {
		name = st.Name
	}
	spec := render.CardSpec{
		Kind:   "stage",
		ID:     idStr,
		Name:   name,
		Attr:   st.Attr,
		Icon:   "關卡",
		Badges: badges,
	}
	if st.Stamina > 0 {
		spec.Stats = append(spec.Stats, render.Stat{Label: "體力", Value: strconv.Itoa(st.Stamina)})
	}
	if st.Battles > 0 {
		battleStat := render.Stat{Label: "層數", Value: strconv.Itoa(st.Battles)}
		if len(sv.Waves) > 0 && len(sv.Waves) != st.Battles {
			battleStat.Sub = fmt.Sprintf("含雙血／亂入共 %d 敵", len(sv.Waves))
		}
		spec.Stats = append(spec.Stats, battleStat)
	}
	if st.Exp > 0 {
		spec.Stats = append(spec.Stats, render.Stat{Label: "EXP", Value: commaNum(strconv.Itoa(st.Exp))})
	}
	if strings.TrimSpace(st.LimitText) != "" {
		spec.Alert = "入場限制：" + parser.NormalizeWikiText(st.LimitText)
	}

	groups := resolveWaveGroups(sv.Waves)
	lastGroup := ""
	if len(groups) > 0 {
		lastGroup = groups[len(groups)-1]
	}
	for idx, w := range sv.Waves {
		eName := parser.NormalizeWikiText(strings.TrimSpace(w.EnemyName))
		if eName == "" {
			eName = "未知敵人"
		}
		wAttr := strings.TrimSpace(w.Attr)
		if wAttr == "" {
			wAttr = strings.TrimSpace(w.CardAttr)
		}
		var skills []render.EnemySkillTag
		for i, rawName := range w.ESNames {
			normName := parser.NormalizeWikiText(strings.TrimSpace(rawName))
			if normName == "" && i < len(w.ESIDs) && strings.TrimSpace(w.ESIDs[i]) != "" {
				skills = append(skills, render.EnemySkillTag{
					Name: "ES" + strings.TrimSpace(w.ESIDs[i]) + "（名稱未解析）",
					Tier: "normal",
				})
				continue
			}
			if normName == "" {
				continue
			}
			var parts []string
			for _, part := range strings.Split(normName, " ‧ ") {
				part = strings.TrimSpace(part)
				if part != "" {
					parts = append(parts, part)
				}
			}
			var rawIcons string
			if i < len(w.Skills) {
				if len(w.Skills[i].Icons) > 0 {
					rawIcons = strings.Join(w.Skills[i].Icons, ",")
				} else {
					rawIcons = w.Skills[i].Icon
				}
			}
			if i < len(w.ESIDs) {
				if exact := esIconByID[strings.TrimSpace(w.ESIDs[i])]; exact != "" {
					rawIcons = exact
				}
			}
			partIcons := assignSkillIcons(parts, parseSkillIcons(rawIcons))
			for j, part := range parts {
				var icons []string
				if j < len(partIcons) {
					icons = partIcons[j]
				}
				skills = append(skills, render.EnemySkillTag{
					Name:  part,
					Tier:  classifyEnemySkillTier(part),
					Icons: icons,
				})
			}
		}

		isBoss := lastGroup != "" && groups[idx] == lastGroup
		for _, fl := range w.Flags {
			if strings.Contains(fl, "BOSS") || strings.Contains(fl, "王關") {
				isBoss = true
			}
		}
		label := fmt.Sprintf("R%d", w.Idx)
		if strings.TrimSpace(w.Round) != "" {
			label = "R" + strings.TrimSpace(w.Round)
		}
		spec.Waves = append(spec.Waves, render.WaveBlock{
			Label:     label,
			Group:     groups[idx],
			CardID:    w.CardID,
			EnemyName: eName,
			Attr:      wAttr,
			HP:        commaNum(strings.TrimSpace(w.HP)),
			ATK:       commaNum(strings.TrimSpace(w.Damage)),
			DEF:       commaNum(strings.TrimSpace(w.Def)),
			CD:        strings.TrimSpace(w.CD),
			Note:      parser.NormalizeWikiText(strings.TrimSpace(w.Note)),
			Flags:     w.Flags,
			IsBoss:    isBoss,
			Skills:    skills,
		})
	}

	achievements, rewards := a.parseStageExtras(st.Rewards)
	if len(achievements) > 0 {
		for i, ln := range achievements {
			achievements[i] = "・" + ln
		}
		spec.Extras = append(spec.Extras, render.ExtraList{
			Tag: "成就", Title: "關卡成就", Tone: "muted", Items: achievements,
		})
	}
	if len(rewards) > 0 {
		for i, ln := range rewards {
			rewards[i] = "・" + ln
		}
		spec.Extras = append(spec.Extras, render.ExtraList{
			Tag: "獎勵", Title: "通關獎勵", Tone: "soft", Items: rewards,
		})
	}
	return spec
}

func displayChips(items []string) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		if n, ok := enemyFlagNames[it]; ok {
			it = n
		}
		out = append(out, it)
	}
	return out
}

// compactVersion 產生圖卡頁尾用的簡短版本字串（資料快照＋schema＋工具版本）。
// 全量與增量時間戳取較新者，避免全量重建後仍顯示較舊的增量日期。
func (a *API) compactVersion() string {
	schema, _, _ := a.DB.GetMeta("schema_version")
	full, _, _ := a.DB.GetMeta("scrape_full_at")
	inc, _, _ := a.DB.GetMeta("scrape_inc_at")
	snap := full
	if inc > snap { // RFC3339 UTC 字串可直接比較
		snap = inc
	}
	parts := make([]string, 0, 3)
	if snap != "" {
		parts = append(parts, "資料快照 "+snap)
	}
	if schema != "" {
		parts = append(parts, "schema "+schema)
	}
	parts = append(parts, "tos-copilot v"+version.Version)
	return strings.Join(parts, " ｜ ")
}

func capStrings(items []string, n int) []string {
	if len(items) <= n {
		return items
	}
	return append(append([]string{}, items[:n]...), "…")
}

func sha256hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:8]
}

// stagePortraitCardID 取關卡代表圖用的卡片：最後一波（BOSS）的卡片編號；
// 最後一波沒有卡片時往前找（例如收尾波是特殊機制的情形）。
func stagePortraitCardID(sv StageView) int {
	for i := len(sv.Waves) - 1; i >= 0; i-- {
		if sv.Waves[i].CardID > 0 {
			return sv.Waves[i].CardID
		}
	}
	return 0
}

// stageWavePortraits 並發取得關卡各波次敵人的不重複縮圖 data URI，
// 復用已取得的 BOSS 代表圖避免重複抓取或寫檔。
func (a *API) stageWavePortraits(ctx context.Context, sv StageView, outDir string, force bool, bossID int, bossURI string) map[int]string {
	if a.Portrait == nil {
		return nil
	}
	unique := make([]int, 0, len(sv.Waves))
	seen := make(map[int]bool, len(sv.Waves))
	out := make(map[int]string, len(sv.Waves))
	if bossID > 0 && bossURI != "" {
		out[bossID] = bossURI
		seen[bossID] = true
	}
	for _, w := range sv.Waves {
		if w.CardID <= 0 || seen[w.CardID] {
			continue
		}
		seen[w.CardID] = true
		unique = append(unique, w.CardID)
	}
	if len(unique) == 0 {
		return out
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, cid := range unique {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if uri, ok := a.portraitDataURI(ctx, id, outDir, force); ok {
				mu.Lock()
				out[id] = uri
				mu.Unlock()
			}
		}(cid)
	}
	wg.Wait()
	return out
}

// enemyFileBase 產生敵技檔名：數字 SrcID 保留可讀前綴，並加上名稱雜湊避免
// 共用同一 SrcID 的不同敵技互相覆寫；非數字 SrcID 不進檔名（避免路徑穿越與
// Windows 非法字元，例如未展開的 {{#if:…}} 模板）。
func enemyFileBase(s model.Skill) string {
	h := shortHash(s.Name)
	if id := strings.TrimSpace(s.SrcID); isDigits(id) {
		return "enemy-ES" + id + "-" + h
	}
	return "enemy-" + h
}

// safeManifestFile 只接受輸出目錄內的單純檔名（拒絕路徑穿越）。
func safeManifestFile(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	return filepath.Base(name) == name
}

// RenderImage 將卡片、敵技或關卡渲染成 SVG 攻略圖卡，並以 manifest 記錄版本。
// 同一份資料重複呼叫會回傳快取（Cached=true）；force=true 時強制重寫
// （卡片圖檔也會重新抓取）。卡片會嵌入維基角色圖（需 API.Portrait）。
func (a *API) RenderImage(kind, key, outDir string, force bool) (*RenderResult, error) {
	return a.Render(kind, key, RenderOptions{OutDir: outDir, Force: force, WithImage: true})
}

// RenderImageOpt 同 RenderImage；withImage=false 時不抓角色圖，改用屬性色塊。
func (a *API) RenderImageOpt(kind, key, outDir string, force, withImage bool) (*RenderResult, error) {
	return a.Render(kind, key, RenderOptions{OutDir: outDir, Force: force, WithImage: withImage})
}

// Render 是圖卡生成的完整入口，可同時輸出 PNG（opt.PNG）。
func (a *API) Render(kind, key string, opt RenderOptions) (*RenderResult, error) {
	outDir := opt.OutDir
	force := opt.Force
	withImage := opt.WithImage
	ctx := opt.ctx()
	kind = strings.ToLower(strings.TrimSpace(kind))
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, fmt.Errorf("缺少要渲染的卡片、敵技或關卡名稱")
	}
	if outDir == "" {
		outDir = filepath.Join("assets", "generated")
	}
	var spec render.CardSpec
	var fileBase, manifestKey string
	portrait := false
	switch kind {
	case "card":
		cv, err := a.Card(key)
		if err != nil {
			return nil, err
		}
		spec = a.buildCardSpec(cv)
		if withImage {
			if uri, ok := a.portraitDataURI(ctx, cv.Card.ID, outDir, force); ok {
				spec.Portrait = uri
				portrait = true
			}
		}
		fileBase = fmt.Sprintf("card-%d", cv.Card.ID)
		manifestKey = "card:" + strconv.Itoa(cv.Card.ID)
	case "enemy":
		sv, err := a.Skill(key, "enemy")
		if err != nil {
			return nil, err
		}
		spec = a.buildEnemySpec(sv)
		fileBase = enemyFileBase(sv.Skill)
		manifestKey = "enemy:" + sv.Skill.Name
	case "stage":
		// 同名關卡可能有很多筆（例如每月「挑戰任務 LV.1」），取最近更新的一筆。
		views, err := a.Stage(key, 200)
		if err != nil {
			return nil, err
		}
		if len(views) == 0 {
			return nil, fmt.Errorf("找不到關卡 %q", key)
		}
		best := views[0]
		for _, v := range views[1:] {
			if v.Stage.UpdatedAt > best.Stage.UpdatedAt ||
				(v.Stage.UpdatedAt == best.Stage.UpdatedAt && v.Stage.ID > best.Stage.ID) {
				best = v
			}
		}
		spec = a.buildStageSpec(best)
		if withImage {
			boss := stagePortraitCardID(best)
			if boss > 0 {
				if uri, ok := a.portraitDataURI(ctx, boss, outDir, force); ok {
					spec.Portrait = uri
					portrait = true
				}
			}
			if wavePortraits := a.stageWavePortraits(ctx, best, outDir, force, boss, spec.Portrait); len(wavePortraits) > 0 {
				spec.WavePortraits = wavePortraits
				portrait = true
			}
			if skillIcons := a.stageSkillIcons(ctx, spec, outDir, force); len(skillIcons) > 0 {
				spec.SkillIcons = skillIcons
			}
		}
		fileBase = fmt.Sprintf("stage-%d", best.Stage.ID)
		manifestKey = "stage:" + strconv.FormatInt(best.Stage.ID, 10)
	default:
		return nil, fmt.Errorf("kind 只能是 card、enemy 或 stage")
	}
	// 抓圖途中被取消（逾時／客戶端斷線）時不要寫出缺圖的半成品，也不更新 manifest。
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	dataVersion := a.DB.DataVersion()
	spec.Footer = a.compactVersion()
	if strings.EqualFold(strings.TrimSpace(opt.Theme), "light") {
		spec.Theme = "light"
		fileBase += "-light"
		manifestKey += ":light"
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	hashInput := make([]byte, 0, len(render.TemplateVersion)+1+len(raw))
	hashInput = append(hashInput, render.TemplateVersion...)
	hashInput = append(hashInput, '\n')
	hashInput = append(hashInput, raw...)
	hash := sha256hex(hashInput)

	m, err := render.LoadManifest(outDir)
	if err != nil {
		return nil, err
	}
	if !force {
		if it, ok := m.Items[manifestKey]; ok && it.Hash == hash && it.DataVersion == dataVersion && safeManifestFile(it.File) {
			path := filepath.Join(outDir, it.File)
			if fi, statErr := os.Stat(path); statErr == nil && (it.Bytes <= 0 || fi.Size() == int64(it.Bytes)) {
				res := &RenderResult{
					Kind: kind, Key: manifestKey, File: path, Hash: hash,
					DataVersion: dataVersion, ToolVersion: version.Version,
					GeneratedAt: it.GeneratedAt, Cached: true, Portrait: portrait,
				}
				if opt.PNG {
					a.attachPNG(ctx, res, spec, outDir, manifestKey, it)
				}
				return res, nil
			}
		}
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	svg := render.SVG(spec)
	fileName := fileBase + ".svg"
	path := filepath.Join(outDir, fileName)
	if err := writeFileAtomic(path, []byte(svg)); err != nil {
		return nil, err
	}
	var pngName, pngErr string
	var pngBytes int
	if opt.PNG {
		pngPath := strings.TrimSuffix(path, ".svg") + ".png"
		size, err := a.writePNG(ctx, spec, pngPath)
		if err != nil {
			pngErr = err.Error()
		} else {
			pngName = filepath.Base(pngPath)
			pngBytes = size
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	item := render.ManifestItem{
		File: fileName, Kind: kind, Key: manifestKey, Hash: hash,
		DataVersion: dataVersion, GeneratedAt: now, Bytes: len(svg),
		PNGFile: pngName, PNGBytes: pngBytes,
	}
	// 記錄舊版 PNG，稍後在新版沒有 PNG 時清掉，避免同路徑留下過期快照。
	oldPNG := ""
	if old, ok := m.Items[manifestKey]; ok && safeManifestFile(old.PNGFile) {
		oldPNG = old.PNGFile
	}
	if err := render.UpdateManifest(outDir, func(m *render.Manifest) {
		m.Tool = "tos-tool"
		m.Version = version.Version
		m.DataVersion = dataVersion
		m.UpdatedAt = now
		m.Items[manifestKey] = item
	}); err != nil {
		return nil, err
	}
	if pngName == "" && oldPNG != "" {
		referenced := false
		for k, other := range m.Items {
			if k != manifestKey && other.PNGFile == oldPNG {
				referenced = true
				break
			}
		}
		if !referenced {
			_ = os.Remove(filepath.Join(outDir, oldPNG))
		}
	}
	res := &RenderResult{
		Kind: kind, Key: manifestKey, File: path, Hash: hash,
		DataVersion: dataVersion, ToolVersion: version.Version,
		GeneratedAt: now, Cached: false, Portrait: portrait,
	}
	if pngName != "" {
		res.PNGFile = strings.TrimSuffix(path, ".svg") + ".png"
		res.PNGBytes = pngBytes
	}
	res.PNGError = pngErr
	return res, nil
}

// rasterizePNG 可被測試替換，避免測試依賴本機瀏覽器（nil 時走生產路徑 RasterizePNGContext）。
var rasterizePNG func(svgPath, pngPath string, width, height int) error

const (
	// pngMaxBytes 對齊 MCP 工具圖片傳輸上限（5 MiB）。
	pngMaxBytes = 5 << 20
	// pngMaxSide 為 cairo / librsvg 單邊像素上限。
	pngMaxSide = 32767
	// pngMaxPixels 限制單張 PNG 最大總像素（24MP；RGBA 約 96 MiB，避免 384 MiB 容器 OOM 與瀏覽器超高視窗空白截斷）。
	pngMaxPixels = 24_000_000
	// pngRecompressMaxPx 限制僅 <= 16MP 時才執行 lossless BestCompression 重壓，避免大圖解碼記憶體飆高與逾時。
	pngRecompressMaxPx = 16_000_000
	// pngRenderBudget 控制多階 PNG 轉檔總時限（低於 MCP 工具 2 分鐘逾時）。
	pngRenderBudget = 90 * time.Second
)

var pngScaleLadder = []float64{2.0, 1.5, 1.25, 1.0}

// scaleSVGRootDims 維持原本向量 viewBox（邏輯座標），僅改寫根節點 width/height 供高解析光柵化。
func scaleSVGRootDims(svg string, logicalW, logicalH, outW, outH int) string {
	oldAttr := fmt.Sprintf(`width="%d" height="%d" viewBox="0 0 %d %d"`, logicalW, logicalH, logicalW, logicalH)
	newAttr := fmt.Sprintf(`width="%d" height="%d" viewBox="0 0 %d %d"`, outW, outH, logicalW, logicalH)
	return strings.Replace(svg, oldAttr, newAttr, 1)
}

func recompressPNGFile(pngPath string) (int, bool) {
	raw, err := os.ReadFile(pngPath)
	if err != nil {
		return 0, false
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return len(raw), false
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return len(raw), false
	}
	if buf.Len() >= len(raw) {
		return len(raw), false
	}
	if err := writeFileAtomic(pngPath, buf.Bytes()); err != nil {
		return len(raw), false
	}
	return buf.Len(), true
}

// writePNG 以滿版 SVG 依安全尺寸與像素上限採 2× 高解析度（必要時降階）產生 PNG，
// 受 ctx 與總時限控制；超過 5 MiB 或全階失敗時刪除殘留檔案並回錯（不假成功）。
func (a *API) writePNG(ctx context.Context, spec render.CardSpec, pngPath string) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	budgetCtx, cancel := context.WithTimeout(ctx, pngRenderBudget)
	defer cancel()

	baseSVG, logicalW, logicalH := render.SVGOpaque(spec)
	dir := filepath.Dir(pngPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}

	renderAt := func(outW, outH int) (int, error) {
		svg := scaleSVGRootDims(baseSVG, logicalW, logicalH, outW, outH)
		tmp, err := os.CreateTemp(dir, ".png-src-*.svg")
		if err != nil {
			return 0, err
		}
		tmpName := tmp.Name()
		if _, err := tmp.WriteString(svg); err != nil {
			tmp.Close()
			os.Remove(tmpName)
			return 0, err
		}
		if err := tmp.Close(); err != nil {
			os.Remove(tmpName)
			return 0, err
		}
		defer os.Remove(tmpName)
		if rasterizePNG != nil {
			if err := rasterizePNG(tmpName, pngPath, outW, outH); err != nil {
				return 0, err
			}
		} else {
			if err := RasterizePNGContext(budgetCtx, tmpName, pngPath, outW, outH); err != nil {
				return 0, err
			}
		}
		if err := budgetCtx.Err(); err != nil {
			return 0, err
		}
		fi, err := os.Stat(pngPath)
		if err != nil {
			return 0, err
		}
		if fi.Size() == 0 {
			return 0, fmt.Errorf("PNG 檔案為空：%s", pngPath)
		}
		if err := verifyPNGContent(pngPath, true); err != nil {
			return 0, err
		}
		return int(fi.Size()), nil
	}

	var lastErr error
	for _, scale := range pngScaleLadder {
		if err := budgetCtx.Err(); err != nil {
			_ = os.Remove(pngPath)
			return 0, err
		}
		outW := int(math.Round(float64(logicalW) * scale))
		outH := int(math.Round(float64(logicalH) * scale))
		if outW < 1 {
			outW = 1
		}
		if outH < 1 {
			outH = 1
		}
		px := int64(outW) * int64(outH)
		if outW > pngMaxSide || outH > pngMaxSide || px > pngMaxPixels {
			lastErr = fmt.Errorf("PNG 尺寸 %dx%d（%.1fMP）超出安全上限（單邊<=%d、總像素<=%d）",
				outW, outH, float64(px)/1e6, pngMaxSide, pngMaxPixels)
			continue
		}

		size, err := renderAt(outW, outH)
		if err != nil {
			_ = os.Remove(pngPath)
			if budgetCtx.Err() != nil {
				return 0, budgetCtx.Err()
			}
			lastErr = err
			continue
		}
		if size <= pngMaxBytes {
			return size, nil
		}
		if px <= pngRecompressMaxPx {
			if reSize, ok := recompressPNGFile(pngPath); ok {
				size = reSize
				if size <= pngMaxBytes {
					return size, nil
				}
			}
		}
		lastErr = fmt.Errorf("PNG 檔案 %d bytes 超過 %d bytes 上限（%dx%d）", size, pngMaxBytes, outW, outH)
		_ = os.Remove(pngPath)
	}

	_ = os.Remove(pngPath)
	if lastErr == nil {
		lastErr = fmt.Errorf("無法產生符合尺寸與大小上限的 PNG")
	}
	return 0, lastErr
}

// attachPNG 在快取命中時補上 PNG：manifest 有記錄且檔案完整（且未超 5 MiB 上限）就重用，
// 否則重新轉檔並把 PNG 資訊寫回 manifest。
// 寫回前會確認 manifest 中的項目仍與本次渲染的 hash／資料版本一致，
// 避免轉檔期間被其他行程以不同 spec 覆寫時，把舊 PNG 綁到新項目上。
func (a *API) attachPNG(ctx context.Context, res *RenderResult, spec render.CardSpec, outDir, manifestKey string, it render.ManifestItem) {
	pngPath := strings.TrimSuffix(res.File, ".svg") + ".png"
	if it.PNGFile != "" && safeManifestFile(it.PNGFile) && it.PNGBytes > 0 && it.PNGBytes <= pngMaxBytes &&
		it.PNGFile == filepath.Base(pngPath) {
		if fi, err := os.Stat(filepath.Join(outDir, it.PNGFile)); err == nil && fi.Size() == int64(it.PNGBytes) && fi.Size() <= pngMaxBytes {
			res.PNGFile = filepath.Join(outDir, it.PNGFile)
			res.PNGBytes = it.PNGBytes
			return
		}
	}
	size, err := a.writePNG(ctx, spec, pngPath)
	if err != nil {
		res.PNGError = err.Error()
		return
	}
	res.PNGFile = pngPath
	res.PNGBytes = size
	_ = render.UpdateManifest(outDir, func(m *render.Manifest) {
		cur, ok := m.Items[manifestKey]
		if !ok || cur.Hash != res.Hash || cur.DataVersion != res.DataVersion {
			return // 期間已被其他行程以不同 spec 覆寫：丟棄本次 PNG 綁定
		}
		cur.PNGFile = filepath.Base(pngPath)
		cur.PNGBytes = size
		m.Items[manifestKey] = cur
	})
}

// CheckImages 檢查輸出目錄中的圖卡是否與目前資料版本一致。
func (a *API) CheckImages(outDir string) (*CheckResult, error) {
	if outDir == "" {
		outDir = filepath.Join("assets", "generated")
	}
	m, err := render.LoadManifest(outDir)
	if err != nil {
		return nil, err
	}
	cur := a.DB.DataVersion()
	res := &CheckResult{OutDir: outDir, DataVersion: cur, Checked: len(m.Items)}
	keys := make([]string, 0, len(m.Items))
	for k := range m.Items {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		it := m.Items[k]
		entry := CheckEntry{Key: k, File: it.File, DataVersion: it.DataVersion}
		if !safeManifestFile(it.File) {
			entry.Stale = true
			entry.Reason = "檔名不合法"
		} else if fi, err := os.Stat(filepath.Join(outDir, it.File)); err != nil {
			entry.Stale = true
			entry.Reason = "檔案不存在"
		} else if it.Bytes > 0 && fi.Size() != int64(it.Bytes) {
			entry.Stale = true
			entry.Reason = "檔案大小不符（可能損毀）"
		} else if it.DataVersion != cur {
			entry.Stale = true
			entry.Reason = "資料版本已更新"
		}
		if !entry.Stale && it.PNGFile != "" {
			if !safeManifestFile(it.PNGFile) {
				entry.Stale = true
				entry.Reason = "PNG 檔名不合法"
			} else if fi, err := os.Stat(filepath.Join(outDir, it.PNGFile)); err != nil {
				entry.Stale = true
				entry.Reason = "PNG 檔案不存在"
			} else if it.PNGBytes > 0 && fi.Size() != int64(it.PNGBytes) {
				entry.Stale = true
				entry.Reason = "PNG 大小不符（可能損毀）"
			}
		}
		if entry.Stale {
			res.StaleCount++
		}
		res.Entries = append(res.Entries, entry)
	}
	// 掃描目錄中未被 manifest 引用的 PNG（重繪或轉檔失敗後可能遺留舊快照）。
	referenced := make(map[string]bool, len(m.Items))
	for _, it := range m.Items {
		if it.PNGFile != "" {
			referenced[it.PNGFile] = true
		}
	}
	if files, globErr := filepath.Glob(filepath.Join(outDir, "*.png")); globErr == nil {
		for _, p := range files {
			name := filepath.Base(p)
			if referenced[name] {
				continue
			}
			res.Entries = append(res.Entries, CheckEntry{
				File: name, Stale: true, Reason: "孤兒 PNG（未被 manifest 引用）",
			})
			res.StaleCount++
		}
	}
	return res, nil
}
