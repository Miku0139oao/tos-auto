package toolapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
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
}

// RenderOptions 是一次圖卡生成的選項。
type RenderOptions struct {
	OutDir    string
	Force     bool
	WithImage bool // 是否嵌入維基圖片
	PNG       bool // 是否同時輸出 PNG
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
	if maxCD > 0 {
		return fmt.Sprintf("CD %d→%d", maxCD, minCD)
	}
	return ""
}

func (a *API) buildCardSpec(cv *CardView) render.CardSpec {
	c := cv.Card
	parts := make([]string, 0, 5)
	parts = append(parts, fmt.Sprintf("#%03d", c.ID))
	if c.Attr != "" || c.Race != "" {
		parts = append(parts, strings.TrimSpace(c.Attr+" / "+c.Race))
	}
	if c.Star > 0 {
		parts = append(parts, fmt.Sprintf("%d★", c.Star))
	}
	parts = append(parts, fmt.Sprintf("空間 %d", c.Cost))
	if c.MaxLevel > 0 {
		parts = append(parts, fmt.Sprintf("滿等 %d", c.MaxLevel))
	}
	spec := render.CardSpec{
		Kind:     "card",
		ID:       fmt.Sprintf("#%03d", c.ID),
		Name:     c.Name,
		Subtitle: strings.Join(parts, " · "),
		Attr:     c.Attr,
		Icon:     c.Attr,
		Stats: []render.Stat{
			{Label: "HP", Value: strconv.Itoa(c.HPMax)},
			{Label: "ATK", Value: strconv.Itoa(c.ATKMax)},
			{Label: "REC", Value: strconv.Itoa(c.RECMax)},
		},
	}
	if cv.ActiveSkill != nil {
		lines := make([]string, 0, 2)
		if cd := cdText(cv.ActiveSkill.MaxCD, cv.ActiveSkill.MinCD, cv.ActiveSkill.MaxEP, cv.ActiveSkill.MinEP); cd != "" {
			lines = append(lines, cd)
		}
		lines = append(lines, cv.ActiveSkill.Effect)
		spec.Sections = append(spec.Sections, render.Section{
			Title: "主動技：" + cv.ActiveSkill.Name, Lines: lines, MaxLines: 16,
		})
	}
	if cv.ActiveSkill2 != nil {
		lines := make([]string, 0, 2)
		if cd := cdText(cv.ActiveSkill2.MaxCD, cv.ActiveSkill2.MinCD, cv.ActiveSkill2.MaxEP, cv.ActiveSkill2.MinEP); cd != "" {
			lines = append(lines, cd)
		}
		lines = append(lines, cv.ActiveSkill2.Effect)
		spec.Sections = append(spec.Sections, render.Section{
			Title: "主動技 2：" + cv.ActiveSkill2.Name, Lines: lines, MaxLines: 12,
		})
	}
	if cv.LeaderSkill != nil {
		lines := make([]string, 0, 2)
		if cd := cdText(cv.LeaderSkill.MaxCD, cv.LeaderSkill.MinCD, cv.LeaderSkill.MaxEP, cv.LeaderSkill.MinEP); cd != "" {
			lines = append(lines, cd)
		}
		lines = append(lines, cv.LeaderSkill.Effect)
		spec.Sections = append(spec.Sections, render.Section{
			Title: "隊長技：" + cv.LeaderSkill.Name, Lines: lines, MaxLines: 10,
		})
	}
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
				spec.Sections = append(spec.Sections, render.Section{Title: "昇華", Lines: lines, MaxLines: 12})
			}
		}
	}
	spec.Chips = capStrings(cv.TagNames, 18)
	return spec
}

func (a *API) countersLines(s model.Skill) []string {
	candidate := strings.TrimSpace(s.Family)
	if candidate == "" {
		candidate = s.Name
	}
	cv, err := a.Counters(candidate, 3)
	if err != nil {
		return nil
	}
	var lines []string
	for _, m := range cv.Matches {
		if m.Tag.Kind != "enemy" {
			continue
		}
		for _, ctr := range m.Tag.Counters {
			switch ctr.Type {
			case "card_tag":
				note := ctr.Note
				if note == "" {
					note = ctr.Value
				}
				lines = append(lines, "硬解："+note)
			case "strategy":
				lines = append(lines, "軟解："+ctr.Value)
			}
			if len(lines) >= 8 {
				return lines
			}
		}
		break // 只取第一個敵技家族
	}
	return lines
}

func (a *API) buildEnemySpec(sv *SkillView) render.CardSpec {
	s := sv.Skill
	name := parser.NormalizeWikiText(s.Name)
	if name == "" {
		name = s.Name
	}
	subParts := make([]string, 0, 3)
	if s.SrcID != "" {
		subParts = append(subParts, "ES"+s.SrcID)
	} else {
		subParts = append(subParts, "名稱式敵技")
	}
	if fam := parser.NormalizeWikiText(strings.TrimSpace(s.Family)); fam != "" {
		subParts = append(subParts, "家族："+fam)
	}
	spec := render.CardSpec{
		Kind:     "enemy",
		ID:       "ES" + s.SrcID,
		Name:     name,
		Subtitle: strings.Join(subParts, " · "),
		Icon:     "敵",
	}
	if s.Effect != "" {
		spec.Sections = append(spec.Sections, render.Section{
			Title: "效果", Lines: []string{s.Effect}, MaxLines: 14,
		})
	}
	if s.Detail != "" {
		spec.Sections = append(spec.Sections, render.Section{
			Title: "詳細說明", Lines: []string{s.Detail}, MaxLines: 10, Muted: true,
		})
	}
	if lines := a.countersLines(s); len(lines) > 0 {
		spec.Sections = append(spec.Sections, render.Section{
			Title: "解盾對策", Lines: lines, MaxLines: 10,
		})
	}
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

// buildStageSpec 把关卡詳情組成圖卡內容（逐波敵人、敵技、限制、成就與獎勵）。
func (a *API) buildStageSpec(sv StageView) render.CardSpec {
	st := sv.Stage
	parts := make([]string, 0, 5)
	if st.Category != "" {
		parts = append(parts, st.Category)
	}
	if st.Stamina > 0 {
		parts = append(parts, fmt.Sprintf("體力 %d", st.Stamina))
	}
	if st.Battles > 0 {
		parts = append(parts, fmt.Sprintf("%d 層", st.Battles))
	}
	if st.Exp > 0 {
		parts = append(parts, fmt.Sprintf("EXP %d", st.Exp))
	}
	if st.Series != "" {
		if s := parser.NormalizeWikiText(st.Series); s != "" {
			parts = append(parts, s)
		}
	}
	name := parser.NormalizeWikiText(st.Name)
	if name == "" {
		name = st.Name
	}
	spec := render.CardSpec{
		Kind:     "stage",
		ID:       fmt.Sprintf("ST-%d", st.ID),
		Name:     name,
		Subtitle: strings.Join(parts, " · "),
		Attr:     st.Attr,
		Icon:     "關",
	}
	if st.Stamina > 0 {
		spec.Stats = append(spec.Stats, render.Stat{Label: "體力", Value: strconv.Itoa(st.Stamina)})
	}
	if st.Battles > 0 {
		spec.Stats = append(spec.Stats, render.Stat{Label: "層數", Value: strconv.Itoa(st.Battles)})
	}
	if st.Exp > 0 {
		spec.Stats = append(spec.Stats, render.Stat{Label: "EXP", Value: commaNum(strconv.Itoa(st.Exp))})
	}
	if st.LimitText != "" {
		spec.Sections = append(spec.Sections, render.Section{
			Title: "入場限制", Lines: []string{parser.NormalizeWikiText(st.LimitText)}, MaxLines: 4, Muted: true,
		})
	}
	for _, w := range sv.Waves {
		title := fmt.Sprintf("第 %d 波", w.Idx)
		if len(w.Flags) > 0 {
			title += "（" + strings.Join(w.Flags, "、") + "）"
		}
		lines := []string{waveLine(w)}
		for i, n := range w.ESNames {
			name := parser.NormalizeWikiText(strings.TrimSpace(n))
			if name == "" && i < len(w.ESIDs) && strings.TrimSpace(w.ESIDs[i]) != "" {
				name = "ES" + strings.TrimSpace(w.ESIDs[i]) + "（名稱未解析）"
			}
			if name != "" {
				lines = append(lines, "敵技："+name)
			}
		}
		if w.Note != "" {
			lines = append(lines, "備註："+parser.NormalizeWikiText(w.Note))
		}
		spec.Sections = append(spec.Sections, render.Section{
			Title: title, Lines: lines, MaxLines: 12,
		})
	}
	achievements, rewards := a.parseStageExtras(st.Rewards)
	if len(achievements) > 0 {
		for i, ln := range achievements {
			achievements[i] = "・" + ln
		}
		spec.Sections = append(spec.Sections, render.Section{
			Title: "關卡成就", Lines: achievements, MaxLines: 8, Muted: true,
		})
	}
	if len(rewards) > 0 {
		spec.Sections = append(spec.Sections, render.Section{
			Title: "通關獎勵", Lines: rewards, MaxLines: 6,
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
			if uri, ok := a.portraitDataURI(cv.Card.ID, outDir, force); ok {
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
			if boss := stagePortraitCardID(best); boss > 0 {
				if uri, ok := a.portraitDataURI(boss, outDir, force); ok {
					spec.Portrait = uri
					portrait = true
				}
			}
		}
		fileBase = fmt.Sprintf("stage-%d", best.Stage.ID)
		manifestKey = "stage:" + strconv.FormatInt(best.Stage.ID, 10)
	default:
		return nil, fmt.Errorf("kind 只能是 card、enemy 或 stage")
	}

	dataVersion := a.DB.DataVersion()
	spec.Footer = a.compactVersion()
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	hash := sha256hex(raw)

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
					a.attachPNG(res, spec, outDir, manifestKey, it)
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
		size, err := a.writePNG(spec, pngPath)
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

// rasterizePNG 可被測試替換，避免測試依賴本機瀏覽器。
var rasterizePNG = RasterizePNG

// writePNG 以深色滿版 SVG 產生 PNG（圓角外不露白邊），回傳檔案大小。
func (a *API) writePNG(spec render.CardSpec, pngPath string) (int, error) {
	svg, width, height := render.SVGOpaque(spec)
	dir := filepath.Dir(pngPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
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
	if err := rasterizePNG(tmpName, pngPath, width, height); err != nil {
		return 0, err
	}
	fi, err := os.Stat(pngPath)
	if err != nil {
		return 0, err
	}
	if fi.Size() == 0 {
		return 0, fmt.Errorf("PNG 檔案為空：%s", pngPath)
	}
	return int(fi.Size()), nil
}

// attachPNG 在快取命中時補上 PNG：manifest 有記錄且檔案完整就重用，
// 否則重新轉檔並把 PNG 資訊寫回 manifest。
// 寫回前會確認 manifest 中的項目仍與本次渲染的 hash／資料版本一致，
// 避免轉檔期間被其他行程以不同 spec 覆寫時，把舊 PNG 綁到新項目上。
func (a *API) attachPNG(res *RenderResult, spec render.CardSpec, outDir, manifestKey string, it render.ManifestItem) {
	pngPath := strings.TrimSuffix(res.File, ".svg") + ".png"
	if it.PNGFile != "" && safeManifestFile(it.PNGFile) && it.PNGBytes > 0 &&
		it.PNGFile == filepath.Base(pngPath) {
		if fi, err := os.Stat(filepath.Join(outDir, it.PNGFile)); err == nil && fi.Size() == int64(it.PNGBytes) {
			res.PNGFile = filepath.Join(outDir, it.PNGFile)
			res.PNGBytes = it.PNGBytes
			return
		}
	}
	size, err := a.writePNG(spec, pngPath)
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
