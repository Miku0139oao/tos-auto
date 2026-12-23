package wiki

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/parser"
)

var (
	reDigits     = regexp.MustCompile(`^\d+$`)
	reDigitRuns  = regexp.MustCompile(`\d+`)
	reCategory   = regexp.MustCompile(`\[\[(?:Category|分類):([^\]|]+)`)
	reWikiLink   = regexp.MustCompile(`\[\[([^\[\]|#]+)`)
	reBraceOrTag = regexp.MustCompile(`\{\{[^{}]*\}\}|<[^>]*>`)
	reNoteES     = regexp.MustCompile(`\{\{\s*ES\s*\|?\s*(\d+)`)
	reAttrCode   = regexp.MustCompile(`\{\{[Aa]\|([^}|]+)\}\}`)
	// 關卡數據注釋中的裸 ES10xxx 形標記（如「R1-R3 ES10964」）。
	reBareESID     = regexp.MustCompile(`\bES\s*(\d{3,6})\b`)
	reFeatureEntry = regexp.MustCompile(`^\s*\|(\d+)\s*=\s*(.*)$`)
	reFeatureWSRef = regexp.MustCompile(`^\{\{\s*WS(\d+)(?:\|[^}]*)?\}\}$`)
	// reESPage 對應權威敵技頁 Template:ES<N>：N 才是關卡波次 es=<N> 使用的鍵。
	reESPage = regexp.MustCompile(`^Template:ES(\d+)$`)
)

// stageAnnotation 是單一子關卡的關卡層級注記（{{關卡數據注釋}}／場景技能標記）。
// 僅在頁面出現注記時才會序列化進 model.Stage.Raw；否則 Raw 保持空字串。
type stageAnnotation struct {
	Notes      []string `json:"notes,omitempty"`
	SceneESIDs []string `json:"scene_es_ids,omitempty"`
	// ESIDs 是注記中以 {{ES|n}}／ES<id> 形式引用的敵技 id（與場景技能 id 不同命名空間）。
	ESIDs []string `json:"es_ids,omitempty"`
}

// JSON 回傳緊湊 JSON；沒有任何內容時回傳空字串。
func (a stageAnnotation) JSON() string {
	if len(a.Notes) == 0 && len(a.SceneESIDs) == 0 && len(a.ESIDs) == 0 {
		return ""
	}
	b, err := json.Marshal(a)
	if err != nil {
		return ""
	}
	return string(b)
}

// addAnnotationTemplate 解析一個 {{關卡數據注釋|…}} 模板並累積注記。
// 位置參數可含巢狀 {{特性|技能|<id>}}（場景技能／<id>）、{{場景技能|<id>}}、
// {{ES|<id>}} 與裸「ES<id>」文字；其餘文字正規化後作為可讀注記。
func (a *stageAnnotation) addAnnotationTemplate(tp *Template) {
	params := tp.Positional()
	if len(params) == 0 {
		for _, p := range tp.Params {
			params = append(params, strings.TrimSpace(p.Value))
		}
	}
	for _, param := range params {
		text := param
		for _, raw := range FindTemplates(param) {
			inner := ParseTemplateBody(raw[2:len(raw)-2], raw)
			if inner == nil {
				continue
			}
			switch inner.Name {
			case "特性":
				pos := inner.Positional()
				if len(pos) >= 2 && isSceneSkillKind(pos[0]) {
					if id := numericID(pos[1]); id != "" {
						a.SceneESIDs = appendUnique(a.SceneESIDs, id)
					}
				}
				text = strings.ReplaceAll(text, raw, strings.Join(pos, " "))
			case "場景技能", "場地技能", "場景技":
				pos := inner.Positional()
				for _, p := range pos {
					if id := numericID(p); id != "" {
						a.SceneESIDs = appendUnique(a.SceneESIDs, id)
					}
				}
				text = strings.ReplaceAll(text, raw, strings.Join(pos, " "))
			case "ES":
				for _, p := range inner.Positional() {
					if id := numericID(p); id != "" {
						a.ESIDs = appendUnique(a.ESIDs, id)
					}
				}
				text = strings.ReplaceAll(text, raw, "")
			}
		}
		for _, m := range reBareESID.FindAllStringSubmatch(param, -1) {
			a.ESIDs = appendUnique(a.ESIDs, m[1])
		}
		if note := strings.TrimSpace(parser.NormalizeWikiText(text)); note != "" {
			a.Notes = appendUnique(a.Notes, note)
		}
	}
}

// addSceneSkillMarker 解析頂層的 {{場景技能|…}}／{{場地技能|…}}／{{場景技|…}} 標記。
func (a *stageAnnotation) addSceneSkillMarker(tp *Template) {
	for _, p := range tp.Positional() {
		if id := numericID(p); id != "" {
			a.SceneESIDs = appendUnique(a.SceneESIDs, id)
		}
	}
}

// isSceneSkillKind 判斷 {{特性|kind|id}} 的 kind 是否指向場景技能。
func isSceneSkillKind(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "技能", "場景技能", "場地技能", "場景技":
		return true
	}
	return false
}

// numericID 取出字串中的第一段數字（容忍前導空白／「場景技能/<id>」等寫法）。
func numericID(s string) string {
	return reDigitRuns.FindString(s)
}

// ───────────────────────── 卡片 ─────────────────────────

// ParseCard 解析卡片模板頁 Template:NNN（內容為 {{召喚獸|…}}）。
func ParseCard(pc PageContent) (*model.Card, error) {
	text := StripComments(StripNoInclude(pc.Wikitext))
	tp := ParseFirstTemplate(text)
	if tp == nil {
		return nil, fmt.Errorf("頁面 %s 不含任何模板", pc.Title)
	}
	if tp.Name != "召喚獸" {
		return nil, fmt.Errorf("頁面 %s 的第一個模板為 %s，不是召喚獸", pc.Title, tp.Name)
	}
	c := &model.Card{WikiPage: pc.Title, UpdatedAt: pc.Timestamp}
	if n, err := strconv.Atoi(tp.Get("id")); err == nil {
		c.ID = n
	} else if title := strings.TrimPrefix(pc.Title, "Template:"); reDigits.MatchString(title) {
		c.ID, _ = strconv.Atoi(title)
	}
	if c.ID < 0 {
		return nil, fmt.Errorf("頁面 %s 的卡片編號無效", pc.Title)
	}
	c.Name = tp.Get("name")
	if c.Name == "" {
		return nil, fmt.Errorf("卡片 %d 缺少名稱", c.ID)
	}
	if isUnresolvedName(c.Name) {
		return nil, fmt.Errorf("卡片 %d 的名稱含未展開的模板語法", c.ID)
	}
	c.Attr = parser.TrimAttr(tp.Get("attr"))
	c.Race = tp.Get("race")
	c.Star = atoiSafe(tp.Get("rare"))
	c.Cost = atoiSafe(tp.Get("cost"))
	c.Series = tp.Get("series")
	c.MaxLevel = atoiSafe(tp.Get("lvMax"))

	if s := splitStats(tp.Get("stats0")); len(s) == 3 {
		c.HPMin, c.ATKMin, c.RECMin = s[0], s[1], s[2]
	}
	if s := splitStats(tp.Get("statsMax")); len(s) == 3 {
		c.HPMax, c.ATKMax, c.RECMax = s[0], s[1], s[2]
	} else if s := splitStats(tp.Get("stats")); len(s) == 3 {
		// 部分卡（素材/小怪）沒有 statsMax，退化用 stats
		c.HPMax, c.ATKMax, c.RECMax = s[0], s[1], s[2]
	}

	c.ActiveSkill = firstSkillName(tp.Get("skill"))
	if s2 := strings.TrimSpace(tp.Get("skill2")); s2 != "" && s2 != "變身" {
		c.ActiveSkill2 = firstSkillName(s2)
	}
	c.LeaderSkill = firstSkillName(tp.Get("lskill"))
	c.EnemySkill = strings.TrimSpace(tp.Get("dskill"))
	c.EnemyCD = atoiSafe(tp.Get("turn"))
	c.EnemyDef = atoiSafe(tp.Get("def"))
	c.EvoFrom = atoiSafe(tp.Get("evofrom"))
	c.EvoTo = atoiSafe(tp.Get("evoto"))
	c.TransformTo = atoiSafe(tp.Get("change"))
	c.MergeTo = atoiSafe(tp.Get("mergeto"))
	c.Source = parser.NormalizeWikiText(tp.Get("source"))

	// 合體參與者清單（結果卡上的 mergefrom）
	if mf := tp.Get("mergefrom"); mf != "" {
		var parts []string
		for _, f := range strings.Split(mf, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(f)); err == nil && n > 0 {
				parts = append(parts, strconv.Itoa(n))
			}
		}
		if len(parts) > 0 {
			b, _ := json.Marshal(parts)
			c.MergeFrom = string(b)
		}
	}

	var mats []string
	for _, f := range strings.Split(tp.Get("evo"), ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(f)); err == nil && n > 0 {
			mats = append(mats, strconv.Itoa(n))
		}
	}
	if len(mats) > 0 {
		b, _ := json.Marshal(mats)
		c.EvoMaterials = string(b)
	}

	var stages []string
	for _, m := range reWikiLink.FindAllStringSubmatch(tp.Get("stage"), -1) {
		name := strings.TrimSpace(m[1])
		if name != "" {
			stages = appendUnique(stages, name)
		}
	}
	if len(stages) > 0 {
		b, _ := json.Marshal(stages)
		c.SourceStages = string(b)
	}

	type refineEntry struct {
		Level  int    `json:"level"`
		Effect string `json:"effect"`
		Cost   int    `json:"cost,omitempty"`
	}
	var refines []refineEntry
	for i := 1; i <= 8; i++ {
		eff := tp.Get("refine" + strconv.Itoa(i))
		if eff == "" {
			continue
		}
		refines = append(refines, refineEntry{
			Level:  i,
			Effect: parser.NormalizeWikiText(eff),
			Cost:   atoiSafe(tp.Get("refcost" + strconv.Itoa(i))),
		})
	}
	if len(refines) > 0 {
		b, _ := json.Marshal(refines)
		c.Refine = string(b)
	}

	c.Raw = rawParamsJSON(tp)
	return c, nil
}

// ───────────────────────── 技能（主動/隊長）─────────────────────────

// isUnresolvedName 回報名稱是否仍含未展開的模板語法（例如 {{#switch:…}}）。
// 維基上有些「存取器模板」把參數留給呼叫端展開，抓到的原文不是具體實體名稱，
// 這類頁面必須跳過，否則會污染名稱、別名與家族標籤。
func isUnresolvedName(name string) bool {
	return strings.Contains(name, "{{") || strings.Contains(name, "}}") ||
		strings.ContainsAny(name, "|\n\r")
}

// ParseSkill 解析技能模板頁 Template:<技能名>（內容為 {{技能|type=…}}）。
func ParseSkill(pc PageContent) (*model.Skill, error) {
	tp := ParseFirstTemplate(StripComments(StripNoInclude(pc.Wikitext)))
	if tp == nil || tp.Name != "技能" {
		if tp == nil {
			return nil, fmt.Errorf("頁面 %s 不含任何模板", pc.Title)
		}
		return nil, fmt.Errorf("頁面 %s 的第一個模板為 %s，不是技能", pc.Title, tp.Name)
	}
	s := &model.Skill{WikiPage: pc.Title, UpdatedAt: pc.Timestamp}
	s.Name = NormalizeSkillName(tp.Get("name"))
	if s.Name == "" {
		s.Name = NormalizeSkillName(strings.TrimPrefix(pc.Title, "Template:"))
	}
	if isUnresolvedName(s.Name) {
		return nil, fmt.Errorf("頁面 %s 的技能名稱含未展開的模板語法（存取器模板，非具體技能）", pc.Title)
	}
	s.Subtype = tp.Get("type")
	switch s.Subtype {
	case "skill", "":
		s.Kind = "active"
	case "lskill":
		s.Kind = "leader"
	case "cskill":
		s.Kind = "combo"
	case "refskill": // 主動技‧昇華
		s.Kind = "active"
	case "reflskill": // 隊長技‧昇華
		s.Kind = "leader"
	default:
		s.Kind = "other"
	}
	s.Effect = parser.NormalizeWikiText(tp.Get("effect"))
	s.MaxCD = atoiSafe(tp.Get("turn"))
	s.MinCD = atoiSafe(tp.Get("minTurn"))
	s.MaxEP = atoiSafe(tp.Get("ep"))
	s.MinEP = atoiSafe(tp.Get("minEp"))
	// 關聯卡片：pet（主動/隊長持有者）、rpet（昇華卡）、pet1/pet2（組合技雙方）
	var refs []string
	for _, key := range []string{"pet", "rpet", "pet1", "pet2"} {
		for _, p := range strings.Split(tp.Get(key), ",") {
			if p = strings.TrimSpace(p); p != "" {
				refs = appendUnique(refs, p)
			}
		}
	}
	if len(refs) > 0 {
		b, _ := json.Marshal(refs)
		s.Refs = string(b)
	}
	s.Raw = rawParamsJSON(tp)
	return s, nil
}

// ───────────────────────── 敵人技能 ─────────────────────────

// ParseEnemySkill 解析敵技模板頁 Template:<敵技名>（內容為 {{敵人技能|…}}）。
func ParseEnemySkill(pc PageContent) (*model.Skill, error) {
	tp := ParseFirstTemplate(StripComments(StripNoInclude(pc.Wikitext)))
	if tp == nil || tp.Name != "敵人技能" {
		if tp == nil {
			return nil, fmt.Errorf("頁面 %s 不含任何模板", pc.Title)
		}
		return nil, fmt.Errorf("頁面 %s 的第一個模板為 %s，不是敵人技能", pc.Title, tp.Name)
	}
	s := &model.Skill{Kind: "enemy", WikiPage: pc.Title, UpdatedAt: pc.Timestamp}
	rawName := tp.Get("name")
	if rawName == "" {
		rawName = strings.TrimPrefix(pc.Title, "Template:")
	}
	if isUnresolvedName(rawName) {
		return nil, fmt.Errorf("頁面 %s 的敵技名稱含未展開的模板語法（存取器模板，非具體敵技）", pc.Title)
	}
	// |name= 常帶維基 HTML／粗體（場景技 Template:WS 的 <span style="color: yellow;">'''…'''</span>）
	// 或 <br>；正規化成純文字單行名稱，與卡片／波次引用和 FTS 一致。
	s.Name = NormalizeSkillName(parser.NormalizeWikiText(rawName))
	s.SrcID = strings.TrimSpace(tp.Get("id"))
	// Template:ES<N> 的頁面編號 N 才是關卡波次 es=<N> 使用的鍵；模板內 |id=
	// 偶有與頁面編號不一致的筆誤（如 ES7094 的 id=7093），以頁面編號為準，
	// 避免波次查無名稱或不同 ES 頁互相覆寫 src_id。
	if m := reESPage.FindStringSubmatch(strings.TrimSpace(pc.Title)); m != nil {
		s.SrcID = m[1]
	}
	s.Effect = parser.NormalizeWikiText(tp.Get("effect"))
	s.Detail = parser.NormalizeWikiText(tp.Get("detail"))
	s.Icon = strings.TrimSpace(tp.Get("icon"))
	s.Family = strings.TrimSpace(tp.Get("link"))
	// link 指向自身模板頁（Template:XXX）或「敵人技能/NNN」轉引頁時不是家族頁。
	if strings.HasPrefix(s.Family, "Template:") || strings.HasPrefix(s.Family, "敵人技能/") || isUnresolvedName(s.Family) {
		s.Family = ""
	}
	s.Raw = rawParamsJSON(tp)
	return s, nil
}

// ParseFeatureSceneSkills 解析 Template:特性 中的 |技能={{#switch:…}} 區塊，
// 抽取出未另建 Template:WS* 頁面的內嵌場景技能，並記錄轉指映射（如 10537 → 10550）。
func ParseFeatureSceneSkills(pc PageContent) (skills []model.Skill, remaps map[string]string, err error) {
	text := StripComments(StripNoInclude(pc.Wikitext))
	idx := strings.Index(text, "|技能=")
	if idx < 0 {
		return nil, nil, fmt.Errorf("頁面 %s 找不到 |技能= 區塊", pc.Title)
	}
	sub := text[idx+len("|技能="):]
	sw := strings.Index(sub, "{{#switch:")
	if sw < 0 {
		return nil, nil, fmt.Errorf("頁面 %s |技能= 內找不到 {{#switch:", pc.Title)
	}
	// 以單層大括號深度定位 {{#switch:...}} 的結尾（容納 |#default={{ {{{2|}}}}} 等分支）
	depth := 0
	end := len(sub)
	for i := sw; i < len(sub); i++ {
		switch sub[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = i + 1
				i = len(sub) // break
			}
		}
	}
	block := sub[sw:end]
	remaps = map[string]string{}
	for _, rawLine := range strings.Split(block, "\n") {
		m := reFeatureEntry.FindStringSubmatch(rawLine)
		if m == nil {
			continue
		}
		id := strings.TrimSpace(m[1])
		val := strings.TrimSpace(m[2])
		if val == "" {
			continue
		}
		if ws := reFeatureWSRef.FindStringSubmatch(val); ws != nil {
			if ws[1] != id {
				remaps[id] = ws[1]
			}
			continue
		}
		eff := parser.NormalizeWikiText(val)
		if eff == "" {
			continue
		}
		rawBytes, _ := json.Marshal(map[string]string{
			"source":   pc.Title,
			"scene_id": id,
		})
		skills = append(skills, model.Skill{
			Name:      summarizeSceneSkillName(id, eff),
			Kind:      "enemy",
			Effect:    eff,
			Family:    "場景技能/" + id,
			SrcID:     id,
			WikiPage:  pc.Title + "#" + id,
			Raw:       string(rawBytes),
			UpdatedAt: pc.Timestamp,
		})
	}
	return skills, remaps, nil
}

func summarizeSceneSkillName(id, eff string) string {
	line := eff
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimSpace(strings.TrimLeft(line, "•·▶▷⇒ "))
	if line == "" {
		return "場景技能 " + id
	}
	if utf8.RuneCountInString(line) <= 32 {
		return line
	}
	for _, sep := range []string{"。", "；", "：", "，"} {
		if idx := strings.Index(line, sep); idx > 0 {
			head := strings.TrimSpace(line[:idx])
			if n := utf8.RuneCountInString(head); n >= 4 && n <= 32 {
				return head
			}
		}
	}
	runes := []rune(line)
	if len(runes) > 31 {
		return string(runes[:31]) + "…"
	}
	return line
}

// ───────────────────────── 關卡 ─────────────────────────

// 關卡分類偵測用的關鍵字（順序即優先序）。
var stageCategoryKeys = []string{
	"夢魘級", "地獄級", "戰慄級", "煉獄級", "災厄級", "修羅場", "討伐戰", "競技場",
	"公會任務", "雙週", "輪迴", "遺跡", "Extra", "主線", "迎擊戰", "魔神戰",
}

// ParseStagePage 解析關卡頁面，回傳其中所有子關卡（含波次）。
//
// 事件依原文順序處理：外層子關卡列（地下城子關卡數據／昇華關卡數據／無限迴廊）
// 先排入佇列，內層以 {{地下城信息}} 分段；分段命名優先以「最近的標題」與外層
// name 配對（避免多難度頁面名稱位移），配不到才依序取用。
func ParseStagePage(pc PageContent) ([]model.Stage, error) {
	text := StripNowiki(StripComments(pc.Wikitext))
	cats := extractCategories(text)

	// 依位置合併「標題」與「模板」事件。
	type stageEvent struct {
		pos     int
		heading string
		tp      *Template
	}
	var events []stageEvent
	for _, m := range reHeading.FindAllStringSubmatchIndex(text, -1) {
		// 前後等號數量必須相同才是合法標題（RE2 不支援反向參照，於此檢查）。
		if m[2] < 0 || m[6] < 0 || m[3]-m[2] != m[7]-m[6] {
			continue
		}
		title := strings.TrimSpace(parser.NormalizeWikiText(text[m[4]:m[5]]))
		title = strings.TrimSpace(strings.Trim(title, "="))
		if title != "" {
			events = append(events, stageEvent{pos: m[0], heading: title})
		}
	}
	for _, sp := range FindTemplateSpans(text) {
		if tp := ParseTemplateBody(sp.Raw[2:len(sp.Raw)-2], sp.Raw); tp != nil {
			events = append(events, stageEvent{pos: sp.Start, tp: tp})
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].pos < events[j].pos })

	var stages []model.Stage
	var cur *model.Stage
	var curPrefixes []string
	var pendingMetas []*model.Stage // 外層子關卡列：頁面頂部會先全部出現，內層再依序出現
	var openRecords []map[string]string
	var ann stageAnnotation // 目前段落的關卡層級注記／場景技能
	rewards := map[string][]any{}
	heading := ""

	closeStage := func() {
		rawAnnotations := ann.JSON()
		ann = stageAnnotation{}
		if cur == nil {
			curPrefixes = nil
			return
		}
		if len(cur.Waves) == 0 {
			cur = nil // 沒有波次的空段落不入庫
			curPrefixes = nil
			return
		}
		assignWaveRounds(cur.Waves, curPrefixes)
		curPrefixes = nil
		if cur.Name == "" {
			cur.Name = heading
			if cur.Name == "" {
				cur.Name = pc.Title
			}
		}
		// 同名子關卡（例如無標題的 tabber 版本）加序號，避免 (page,name) 唯一鍵互撞。
		used := make(map[string]bool, len(stages))
		for _, s := range stages {
			used[s.Name] = true
		}
		if used[cur.Name] {
			baseName := cur.Name
			for i := 2; ; i++ {
				cand := fmt.Sprintf("%s（%d）", baseName, i)
				if !used[cand] {
					cur.Name = cand
					break
				}
			}
		}
		cur.Page = pc.Title
		cur.UpdatedAt = pc.Timestamp
		cur.Category = classifyStageCategory(cats, cur.Name, pc.Title)
		if len(openRecords) > 0 {
			if b, err := json.Marshal(openRecords); err == nil {
				cur.OpenRecord = string(b)
			}
		}
		// 獎勵只屬於本段落：快照後清空，避免累積到後面的子關卡。
		if len(rewards) > 0 {
			cur.Rewards = mergeRewards(cur.Rewards, rewards)
			rewards = map[string][]any{}
		}
		if rawAnnotations != "" {
			cur.Raw = rawAnnotations
		}
		stages = append(stages, *cur)
		cur = nil
	}
	pickMeta := func(hint string) *model.Stage {
		hintKey := matchNameKey(hint)
		if hintKey != "" {
			for i, m := range pendingMetas {
				mk := matchNameKey(m.Name)
				if mk == "" {
					continue
				}
				if strings.Contains(mk, hintKey) || strings.Contains(hintKey, mk) {
					pendingMetas = append(pendingMetas[:i], pendingMetas[i+1:]...)
					return m
				}
			}
		}
		if len(pendingMetas) > 0 {
			m := pendingMetas[0]
			pendingMetas = pendingMetas[1:]
			return m
		}
		return nil
	}
	startStage := func(hint string) *model.Stage {
		if m := pickMeta(hint); m != nil {
			if m.Name == "" {
				m.Name = hint
			}
			cur = m
		} else {
			name := hint
			if name == "" {
				name = pc.Title
			}
			cur = &model.Stage{Name: name}
		}
		return cur
	}
	ensure := func() *model.Stage {
		if cur == nil {
			startStage(heading)
		}
		return cur
	}
	metaFrom := func(tp *Template, staminaKey string) *model.Stage {
		st := &model.Stage{
			Name:      strings.TrimSpace(tp.Get("name")),
			Attr:      normalizeStageAttr(tp.Get("attr")),
			Stamina:   atoiSafe(tp.Get(staminaKey)),
			Battles:   atoiSafe(tp.Get("battle")),
			Exp:       atoiSafe(tp.Get("exp")),
			LimitText: renderLimit(tp.Get("limit")),
		}
		if raw := strings.TrimSpace(tp.Get(staminaKey)); raw != "" && st.Stamina == 0 {
			if consume := renderStamina(raw); consume != "" {
				st.LimitText = appendLimit(st.LimitText, "消耗："+consume)
			}
		}
		return st
	}

	for _, ev := range events {
		if ev.heading != "" {
			heading = ev.heading
			continue
		}
		tp := ev.tp
		switch tp.Name {
		case "地下城子關卡數據", "地下城子关卡数据", "昇華關卡數據": // 後者為昇華關卡頁的外層
			if cur != nil && len(cur.Waves) > 0 {
				closeStage()
			}
			pendingMetas = append(pendingMetas, metaFrom(tp, "sta"))
		case "地下城信息":
			// 已經有波次 → 這是下一個段落（tabber 多版本、昇華多段）。
			if cur != nil && len(cur.Waves) > 0 {
				closeStage()
			}
			if cur == nil {
				startStage(heading)
			}
			if v := tp.Get("sta"); v != "" {
				cur.Stamina = atoiSafe(v)
			}
			if v := tp.Get("battle"); v != "" {
				cur.Battles = atoiSafe(v)
			}
			if v := tp.Get("exp"); v != "" {
				cur.Exp = atoiSafe(v)
			}
			if v := strings.TrimSpace(tp.Get("limit")); v != "" {
				cur.LimitText = appendLimit(cur.LimitText, renderLimit(v))
			}
		case "無限迴廊關卡數據":
			// 輪迴（無限迴廊）變體：外層改用自己的模板（sta 固定 0）
			if cur != nil && len(cur.Waves) > 0 {
				closeStage()
			}
			pendingMetas = append(pendingMetas, metaFrom(tp, "sta"))
			if cur == nil {
				startStage(heading)
			}
		case "公會無限迴廊關卡數據":
			if cur != nil && len(cur.Waves) > 0 {
				closeStage()
			}
			pendingMetas = append(pendingMetas, metaFrom(tp, "sta2")) // sta2 = 鑰匙消耗
			if cur == nil {
				startStage(heading)
			}
		case "回合上限":
			if v := strings.Join(tp.Positional(), ""); strings.TrimSpace(v) != "" {
				st := ensure()
				st.LimitText = appendLimit(st.LimitText, "回合上限 "+strings.TrimSpace(v))
			}
		case "關卡數據注釋", "关卡数据注释":
			// 關卡層級注記（場景技能標記、機制說明），不佔波次。
			ann.addAnnotationTemplate(tp)
		case "場景技能", "場地技能", "場景技":
			ann.addSceneSkillMarker(tp)
		case "關卡數據":
			st := ensure()
			w, prefix, err := parseWave(tp)
			if err != nil {
				continue
			}
			w.Idx = len(st.Waves) + 1
			st.Waves = append(st.Waves, w)
			curPrefixes = append(curPrefixes, prefix)
		case "系列關卡":
			st := ensure()
			if name := strings.TrimSpace(tp.Get("name")); name != "" {
				st.Series = name
			}
		case "Event2":
			pos := tp.Positional()
			ev := map[string]string{}
			if len(pos) > 0 && pos[0] != "" {
				ev["label"] = pos[0]
			}
			if len(pos) > 1 {
				ev["start"] = pos[1]
			}
			if len(pos) > 2 {
				ev["end"] = pos[2]
			}
			if len(ev) > 0 {
				openRecords = append(openRecords, ev)
			}
		case "通關獎勵":
			m := map[string]string{}
			for _, p := range tp.Params {
				if p.Key != "" {
					m[p.Key] = strings.TrimSpace(p.Value)
				}
			}
			if len(m) > 0 {
				rewards["通關獎勵"] = append(rewards["通關獎勵"], m)
			}
		case "關卡成就":
			var conds []string
			for _, p := range tp.Positional() {
				p = strings.TrimSpace(p)
				if p != "" {
					conds = append(conds, parser.NormalizeWikiText(p))
				}
			}
			if len(conds) > 0 {
				rewards["關卡成就"] = append(rewards["關卡成就"], conds)
			}
		case "成就獎勵":
			m := map[string]string{}
			for _, p := range tp.Params {
				m[p.Key] = strings.TrimSpace(p.Value)
			}
			if len(m) > 0 {
				rewards["成就獎勵"] = append(rewards["成就獎勵"], m)
			}
		}
	}
	closeStage()

	// 頁尾（最後一段之後）的獎勵掛到最後一個子關卡。
	if len(rewards) > 0 && len(stages) > 0 {
		stages[len(stages)-1].Rewards = mergeRewards(stages[len(stages)-1].Rewards, rewards)
	}

	// 跳過名稱含未展開模板語法的子關卡（動態/存取器頁面）。
	valid := stages[:0]
	for _, st := range stages {
		if !isUnresolvedName(st.Name) {
			valid = append(valid, st)
		}
	}
	stages = valid

	if len(stages) == 0 {
		return nil, fmt.Errorf("頁面 %s 找不到關卡資料", pc.Title)
	}
	return stages, nil
}

// mergeRewards 將 add 併入既有 rewards JSON（同名 key 的陣列串接）。
func mergeRewards(existing string, add map[string][]any) string {
	merged := map[string][]any{}
	if strings.TrimSpace(existing) != "" && existing != "{}" && existing != "[]" {
		_ = json.Unmarshal([]byte(existing), &merged)
	}
	for k, v := range add {
		merged[k] = append(merged[k], v...)
	}
	b, err := json.Marshal(merged)
	if err != nil {
		return existing
	}
	return string(b)
}

// matchNameKey 是關卡名稱配對用的正規化（去除空白）。
func matchNameKey(s string) string {
	r := strings.NewReplacer(" ", "", "　", "", "\t", "", "\n", "")
	return r.Replace(strings.TrimSpace(s))
}

// appendLimit 以「；」串接入場限制文字。
func appendLimit(existing, add string) string {
	add = strings.TrimSpace(add)
	if add == "" {
		return existing
	}
	if strings.TrimSpace(existing) == "" {
		return add
	}
	return existing + "；" + add
}

var (
	reHeading  = regexp.MustCompile(`(?m)^(={1,6})[ \t]*(.+?)[ \t]*(={1,6})[ \t]*$`)
	reRL       = regexp.MustCompile(`\{\{\s*RL\s*\|([^}]*)\}\}`)
	reNR       = regexp.MustCompile(`\{\{\s*NR\s*\|([^}]*)\}\}`)
	reItemTmpl = regexp.MustCompile(`\{\{\s*Item\s*\|([^}]*)\}\}`)
)

// templatePositional 取出模板呼叫的位置參數。
func templatePositional(raw string) []string {
	tp := ParseTemplateBody(raw[2:len(raw)-2], raw)
	if tp == nil {
		return nil
	}
	return tp.Positional()
}

// renderGameTemplates 將入場限制/體力欄位常用模板轉成可讀文字。
func renderGameTemplates(raw string) string {
	out := reRL.ReplaceAllStringFunc(raw, func(m string) string {
		args := templatePositional(m)
		if len(args) == 0 {
			return "回合上限"
		}
		s := "回合上限 " + args[0]
		if len(args) >= 2 && args[1] != "" {
			s += "，每層 +" + args[1]
		}
		return s
	})
	out = reNR.ReplaceAllStringFunc(out, func(m string) string {
		args := templatePositional(m)
		if len(args) == 0 {
			return "不掉落指定符石"
		}
		return "不掉落" + args[0] + "符石"
	})
	out = reItemTmpl.ReplaceAllStringFunc(out, func(m string) string {
		args := templatePositional(m)
		switch len(args) {
		case 0:
			return "道具"
		case 1:
			return "道具" + args[0]
		default:
			return "道具" + args[0] + "×" + args[1]
		}
	})
	return strings.TrimSpace(parser.NormalizeWikiText(out))
}

// renderLimit 將 limit= 原文轉為可讀限制文字。
func renderLimit(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	return renderGameTemplates(raw)
}

// renderStamina 將非數字的 sta= 原文（碎片消耗等）轉為可讀文字。
func renderStamina(raw string) string {
	if !strings.Contains(raw, "{{") {
		return ""
	}
	return renderGameTemplates(raw)
}

// parseWave 解析一列 {{關卡數據|敵人編號|stage=…|damage=…|…}}，同時回傳 stage= 的前導回合文字（空表示延續前一波）。
func parseWave(tp *Template) (model.Wave, string, error) {
	w := model.Wave{}
	pos := tp.Positional()
	if len(pos) == 0 {
		return w, "", fmt.Errorf("關卡數據缺少敵人編號")
	}
	cardID := pos[0]
	if n, err := strconv.Atoi(cardID); err == nil {
		w.CardID = n
	} else if m := reDigitRuns.FindString(cardID); m != "" {
		w.CardID, _ = strconv.Atoi(m)
	}

	w.Attr = normalizeStageAttr(tp.Get("attr"))
	w.HP = cleanNumber(tp.Get("hp"))
	w.Damage = cleanNumber(tp.Get("damage"))
	w.Def = cleanNumber(tp.Get("def"))
	w.CD = cleanNumber(tp.Get("turn"))
	w.Coin = atoiSafe(tp.Get("coin"))

	// stage= 承載波次群組（如 "1"、"2"、"1-3"、""）與標記（{{隨機}}、{{雙血}}、{{三血}}、{{亂入}}、{{掉落|白金}}、{{初始CD|2}}）
	stageRaw := tp.Get("stage")
	roundPrefix := extractRoundPrefix(stageRaw)
	var notes []string
	for _, raw := range FindTemplates(stageRaw) {
		inner := ParseTemplateBody(raw[2:len(raw)-2], raw)
		if inner == nil {
			continue
		}
		switch inner.Name {
		case "隨機":
			w.Flags = appendUnique(w.Flags, "隨機")
		case "雙血":
			w.Flags = appendUnique(w.Flags, "雙血")
		case "三血":
			w.Flags = appendUnique(w.Flags, "三血")
		case "亂入":
			w.Flags = appendUnique(w.Flags, "亂入")
		case "掉落":
			w.Flags = appendUnique(w.Flags, "掉落:"+strings.Join(inner.Positional(), ""))
		case "初始CD":
			if v := strings.Join(inner.Positional(), ""); v != "" {
				notes = append(notes, "初始CD "+v)
			}
		}
	}
	if num := strings.TrimSpace(tp.Get("num")); num != "" && num != "1" {
		w.Flags = appendUnique(w.Flags, "×"+num)
	}
	// turn= 中也可能夾帶 {{初始CD|…}}
	for _, raw := range FindTemplates(tp.Get("turn")) {
		inner := ParseTemplateBody(raw[2:len(raw)-2], raw)
		if inner != nil && inner.Name == "初始CD" {
			if v := strings.Join(inner.Positional(), ""); v != "" {
				notes = append(notes, "初始CD "+v)
			}
		}
	}
	// note= 為顯示用（非權威），但可能夾帶 {{ES<id>}} 補充敵技 → 一併收錄
	noteRaw := tp.Get("note")
	for _, m := range reNoteES.FindAllStringSubmatch(noteRaw, -1) {
		w.ESIDs = appendUnique(w.ESIDs, m[1])
	}
	if nt := strings.TrimSpace(parser.NormalizeWikiText(noteRaw)); nt != "" {
		notes = append(notes, nt)
	}
	// NormalizeWikiText 會丟棄「無參數模板」（例如 {{強化盾}}、{{4+Combo盾}}），
	// 把模板名稱補回 Note，避免整段敵技資訊消失。
	for _, raw := range FindTemplates(noteRaw) {
		inner := ParseTemplateBody(raw[2:len(raw)-2], raw)
		if inner == nil || len(inner.Params) > 0 {
			continue
		}
		name := strings.TrimSpace(inner.Name)
		if name == "" || strings.HasPrefix(name, "ES") || name == "初始CD" {
			continue
		}
		notes = appendUnique(notes, name)
	}
	w.Note = strings.Join(notes, "；")

	// es= 敵技 id（容忍逗號/分號/空白/巢狀模板等各種分隔）；esk= 為常見誤字別名
	esRaw := tp.Get("es") + "," + tp.Get("esk")
	for _, id := range reDigitRuns.FindAllString(esRaw, -1) {
		w.ESIDs = appendUnique(w.ESIDs, id)
	}
	return w, roundPrefix, nil
}

// extractRoundPrefix 從 stage= 參數移除 {{...}} 模板後取出回合／範圍標記（如 "2"、"1-3"）。
func extractRoundPrefix(stageRaw string) string {
	stripped := stageRaw
	for _, raw := range FindTemplates(stageRaw) {
		stripped = strings.ReplaceAll(stripped, raw, "")
	}
	s := strings.TrimSpace(stripped)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "R"), "r")
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	return strings.TrimSpace(s)
}

func hasWaveFlag(w model.Wave, target string) bool {
	for _, f := range w.Flags {
		if f == target {
			return true
		}
	}
	return false
}

// assignWaveRounds 依維基 stage= 群組語意指派每筆波次的 Round（例如 2-1/2-2、同場多敵、隨機候選）。
func assignWaveRounds(waves []model.Wave, prefixes []string) {
	if len(waves) == 0 || len(waves) != len(prefixes) {
		return
	}
	var (
		curBase    string
		curMode    string // "hp" | "random" | "coexist"
		hpTotal    int
		hpPhase    int
		groupStart = -1
	)
	for i := range waves {
		prefix := strings.TrimSpace(prefixes[i])
		hasDouble := hasWaveFlag(waves[i], "雙血")
		hasTriple := hasWaveFlag(waves[i], "三血")
		hasRandom := hasWaveFlag(waves[i], "隨機")

		if prefix != "" {
			curBase = prefix
			groupStart = i
			switch {
			case hasTriple:
				curMode, hpTotal, hpPhase = "hp", 3, 1
				waves[i].Round = curBase + "-1"
			case hasDouble:
				curMode, hpTotal, hpPhase = "hp", 2, 1
				waves[i].Round = curBase + "-1"
			case hasRandom:
				curMode, hpTotal, hpPhase = "random", 0, 0
				waves[i].Round = curBase
			default:
				curMode, hpTotal, hpPhase = "coexist", 0, 0
				waves[i].Round = curBase
			}
			continue
		}

		// prefix == ""：延續上一個回合編號
		if curBase == "" {
			curBase = strconv.Itoa(i + 1)
			groupStart = i
		}
		switch {
		case hasTriple:
			curMode, hpTotal, hpPhase = "hp", 3, 1
			waves[i].Round = curBase + "-1"
		case hasDouble:
			curMode, hpTotal, hpPhase = "hp", 2, 1
			waves[i].Round = curBase + "-1"
		case curMode == "hp" && hpPhase < hpTotal:
			hpPhase++
			waves[i].Round = fmt.Sprintf("%s-%d", curBase, hpPhase)
		case curMode == "random":
			waves[i].Round = curBase
			waves[i].Flags = appendUnique(waves[i].Flags, "隨機")
		default:
			waves[i].Round = curBase
			waves[i].Flags = appendUnique(waves[i].Flags, "同場")
			if groupStart >= 0 && groupStart < i {
				waves[groupStart].Flags = appendUnique(waves[groupStart].Flags, "同場")
			}
		}
	}
}

// ───────────────────────── 共用工具 ─────────────────────────

func atoiSafe(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func splitStats(s string) []int {
	var out []int
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if n, err := strconv.Atoi(f); err == nil {
			out = append(out, n)
		} else {
			return nil
		}
	}
	return out
}

// NormalizeSkillName 正規化技能名與卡片技能引用的空白變體：底線（MediaWiki
// 標題與空格等價）、不換行空格（U+00A0）、全形空格（U+3000）與連續空白
// 壓成單一 ASCII 空格，並去除前後空白。ParseCard 的引用與 ParseSkill 的名稱
// 共用此規則，確保查表與標籤比對一致。
func NormalizeSkillName(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "_", " ")), " ")
}

// firstSkillName 取技能參數中的第一個技能名（多技能卡以 ；/; 分隔）。
func firstSkillName(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	for _, sep := range []string{"；", ";", "\n"} {
		if i := strings.Index(v, sep); i > 0 {
			v = v[:i]
		}
	}
	return NormalizeSkillName(v)
}

// normalizeStageAttr 將 {{A|0}} 等屬性代碼轉為中文屬性；無代碼模板時用正規化原文。
// 代碼：0=水 1=火 2=木 3=光 4=暗；W/F/E/L/D 為英文首碼；A=全。
func normalizeStageAttr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var out []string
	for _, m := range reAttrCode.FindAllStringSubmatch(raw, -1) {
		for _, code := range strings.Split(m[1], ",") {
			if a := attrCodeToZh(strings.TrimSpace(code)); a != "" {
				out = appendUnique(out, a)
			}
		}
	}
	if len(out) > 0 {
		return strings.Join(out, "/")
	}
	return parser.TrimAttr(parser.NormalizeWikiText(raw))
}

func attrCodeToZh(code string) string {
	switch code {
	case "0", "W", "w":
		return "水"
	case "1", "F", "f":
		return "火"
	case "2", "E", "e":
		return "木"
	case "3", "L", "l":
		return "光"
	case "4", "D", "d":
		return "暗"
	case "A", "a":
		return "全"
	}
	return ""
}

// cleanNumber 去除巢狀模板與裝飾字元，只保留數字/小數點/×與百分比。
func cleanNumber(s string) string {
	s = reBraceOrTag.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, " ", "")
	return strings.TrimSpace(s)
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func extractCategories(text string) []string {
	var out []string
	for _, m := range reCategory.FindAllStringSubmatch(text, -1) {
		if c := strings.TrimSpace(m[1]); c != "" {
			out = appendUnique(out, c)
		}
	}
	return out
}

// classifyStageCategory 依關卡名稱與分類連結判定關卡分類。
// 名稱後綴優先（同一頁面可能同時有地獄級與夢魘級子關卡），找不到才用頁面分類。
func classifyStageCategory(cats []string, name, page string) string {
	for _, key := range stageCategoryKeys {
		if strings.Contains(name, key) {
			return key
		}
	}
	for _, key := range stageCategoryKeys {
		for _, c := range cats {
			if strings.Contains(c, key) {
				return key
			}
		}
	}
	for _, key := range stageCategoryKeys {
		if strings.Contains(page, key) {
			return key
		}
	}
	return ""
}

// rawParamsJSON 將模板具名參數序列化為 JSON（原始值，含巢狀模板）。
func rawParamsJSON(tp *Template) string {
	m := make(map[string]string, len(tp.Params))
	for _, p := range tp.Params {
		if p.Key != "" {
			m[p.Key] = strings.TrimSpace(p.Value)
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}
