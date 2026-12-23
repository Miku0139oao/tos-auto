package official

// 本檔是「關卡調整偵測」的差異引擎：波次預覽（v2/floor/preview）每次重抓後，
// 以正規化 JSON 的 SHA-256 與上次入庫內容比對；內容有變就產生逐欄位差異與
// 一句話摘要，由 ImportFloorPreviews 寫進 floor_preview_changes。
//
// 背景：官方偶爾會在版本號不變的情況下調整關卡（例：公告「亡命爆擊與無屬性
// 傷害效果未能有效配合，將第三層與第四層掉換」）。這種調整不會反映在任何熱修
// 檔案或版本號上，只有重新抓 v2/floor/preview 才看得到。

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// previewDiffMaxChanges 是單一樓層差異最多保留幾處（防爆量；headline 另行彙總）。
const previewDiffMaxChanges = 120

// CanonicalPreviewJSON 以 UseNumber 解碼後重編碼：物件鍵由 encoding/json 排序、
// 數字保留原始字面值（1.20 不會變成 1.2），讓語意相同的 payload 得到相同位元組。
func CanonicalPreviewJSON(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// PreviewPayloadSHA256 回傳正規化 payload 的 SHA-256（hex）。
func PreviewPayloadSHA256(canonical []byte) string {
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

// PreviewFieldChange 是一處欄位差異；Path 形如 enemyInfo[2].hp。
type PreviewFieldChange struct {
	Path string `json:"path"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

// PreviewDiff 是單一樓層的差異紀錄（存 floor_preview_changes.diff_json）。
type PreviewDiff struct {
	Headline  string               `json:"headline"`
	Changes   []PreviewFieldChange `json:"changes"`
	Truncated bool                 `json:"truncated,omitempty"`
}

// DiffFloorPreview 比對兩份波次預覽 payload，回傳逐欄位差異與一句話摘要。
// skillName 把官方敵技 id 映到名稱（可為 nil／未知 id 時摘要改顯示 id）。
func DiffFloorPreview(oldRaw, newRaw []byte, skillName func(string) string) PreviewDiff {
	if len(bytes.TrimSpace(oldRaw)) == 0 {
		return PreviewDiff{Headline: "首次取得波次資料"}
	}
	oldV, err := decodePreviewAny(oldRaw)
	if err != nil {
		return PreviewDiff{Headline: fmt.Sprintf("舊資料無法解析（%v），已以新內容覆蓋", err)}
	}
	newV, err := decodePreviewAny(newRaw)
	if err != nil {
		return PreviewDiff{Headline: fmt.Sprintf("新資料無法解析（%v），僅記錄 SHA 變更", err)}
	}
	c := &previewChangeCollector{}
	collectPreviewDiff("", oldV, newV, c)
	diff := PreviewDiff{Changes: c.changes, Truncated: c.truncated}
	diff.Headline = previewHeadline(oldV, newV, c.changes, skillName)
	return diff
}

func decodePreviewAny(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

type previewChangeCollector struct {
	changes   []PreviewFieldChange
	truncated bool
}

func (c *previewChangeCollector) add(path string, oldV, newV any) {
	if len(c.changes) >= previewDiffMaxChanges {
		c.truncated = true
		return
	}
	c.changes = append(c.changes, PreviewFieldChange{
		Path: path, Old: previewScalarString(oldV), New: previewScalarString(newV),
	})
}

func (c *previewChangeCollector) full() bool { return len(c.changes) >= previewDiffMaxChanges }

// previewScalarString 把 JSON 純量轉成穩定的顯示字串。
func previewScalarString(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}

func joinPreviewPath(parent, key string) string {
	if parent == "" {
		return key
	}
	return parent + "." + key
}

// collectPreviewDiff 遞迴比對兩個 JSON 值的差異。物件依鍵名排序走訪（輸出穩定），
// 陣列依索引對齊；長度不同時多出的元素整段記為新增／移除。
func collectPreviewDiff(path string, a, b any, c *previewChangeCollector) {
	if c.full() {
		c.truncated = true
		return
	}
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok {
			c.add(path, a, b)
			return
		}
		keys := make([]string, 0, len(av)+len(bv))
		seen := make(map[string]bool, len(av)+len(bv))
		for k := range av {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
		for k := range bv {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			avk, aok := av[k]
			bvk, bok := bv[k]
			child := joinPreviewPath(path, k)
			switch {
			case aok && bok:
				collectPreviewDiff(child, avk, bvk, c)
			case bok:
				c.add(child, nil, bvk)
			default:
				c.add(child, avk, nil)
			}
		}
	case []any:
		bv, ok := b.([]any)
		if !ok {
			c.add(path, a, b)
			return
		}
		n := len(av)
		if len(bv) < n {
			n = len(bv)
		}
		for i := 0; i < n; i++ {
			collectPreviewDiff(fmt.Sprintf("%s[%d]", path, i), av[i], bv[i], c)
		}
		for i := n; i < len(av); i++ {
			c.add(fmt.Sprintf("%s[%d]", path, i), av[i], nil)
		}
		for i := n; i < len(bv); i++ {
			c.add(fmt.Sprintf("%s[%d]", path, i), nil, bv[i])
		}
	default:
		if previewScalarString(a) != previewScalarString(b) {
			c.add(path, a, b)
		}
	}
}

// previewWaveSkills 抽出 payload 的 waveSkillInfo：skillId → 出現波次集合。
func previewWaveSkills(v any) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	root, ok := v.(map[string]any)
	if !ok {
		return out
	}
	list, ok := root["waveSkillInfo"].([]any)
	if !ok {
		return out
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		wave := previewScalarString(m["waveStart"])
		skill := previewScalarString(m["skillId"])
		if wave == "" || skill == "" || wave == "null" || skill == "null" {
			continue
		}
		if out[skill] == nil {
			out[skill] = map[string]bool{}
		}
		out[skill][wave] = true
	}
	return out
}

// previewEnemyWaveCount 回傳 enemyInfo 的波次數（非陣列時為 -1）。
func previewEnemyWaveCount(v any) int {
	root, ok := v.(map[string]any)
	if !ok {
		return -1
	}
	list, ok := root["enemyInfo"].([]any)
	if !ok {
		return -1
	}
	return len(list)
}

// sortWaveLabels 把波次標籤排成穩定順序（數字優先，其餘字典序）。
func sortWaveLabels(labels []string) []string {
	out := append([]string(nil), labels...)
	sort.Slice(out, func(i, j int) bool {
		ni, ei := strconv.Atoi(out[i])
		nj, ej := strconv.Atoi(out[j])
		if ei == nil && ej == nil && ni != nj {
			return ni < nj
		}
		return out[i] < out[j]
	})
	return out
}

// previewWaveRefs 把波次標籤（如 "3"、"4"）轉成 R 格式：「R3」、「R3、R4」。
func previewWaveRefs(labels []string) string {
	out := make([]string, len(labels))
	for i, l := range labels {
		out[i] = "R" + strings.TrimSpace(l)
	}
	return strings.Join(out, "、")
}

// previewSkillRef 把敵技 id 渲染成摘要用參照：有名稱用「名稱」，否則顯示 id。
func previewSkillRef(id string, skillName func(string) string) string {
	if skillName != nil {
		if n := strings.TrimSpace(skillName(id)); n != "" {
			return "「" + n + "」"
		}
	}
	return "敵技 " + id
}

// previewHeadline 產生一句話摘要：優先描述敵技的波次移動／增減（對調會特判），
// 其次敵人配置變更與波次數變化。
func previewHeadline(oldV, newV any, changes []PreviewFieldChange, skillName func(string) string) string {
	var parts []string

	oldSkills := previewWaveSkills(oldV)
	newSkills := previewWaveSkills(newV)
	ids := make([]string, 0, len(oldSkills)+len(newSkills))
	seen := map[string]bool{}
	for id := range oldSkills {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for id := range newSkills {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)

	type move struct {
		id         string
		oldW, newW []string
	}
	var moves []move
	for _, id := range ids {
		ow, nw := oldSkills[id], newSkills[id]
		switch {
		case ow != nil && nw != nil && !sameWaveSet(ow, nw):
			moves = append(moves, move{id: id, oldW: sortWaveLabels(setKeys(ow)), newW: sortWaveLabels(setKeys(nw))})
		case ow != nil && nw == nil:
			parts = append(parts, fmt.Sprintf("移除%s（原 %s）", previewSkillRef(id, skillName), previewWaveRefs(sortWaveLabels(setKeys(ow)))))
		case ow == nil && nw != nil:
			parts = append(parts, fmt.Sprintf("新增%s（%s）", previewSkillRef(id, skillName), previewWaveRefs(sortWaveLabels(setKeys(nw)))))
		}
	}
	// 兩兩對調特判：兩個敵技各自只出現在一波、且互換波次。
	if len(moves) == 2 && len(moves[0].oldW) == 1 && len(moves[0].newW) == 1 &&
		len(moves[1].oldW) == 1 && len(moves[1].newW) == 1 &&
		moves[0].oldW[0] == moves[1].newW[0] && moves[1].oldW[0] == moves[0].newW[0] {
		parts = append(parts, fmt.Sprintf("%s／%s 敵技對調：%s⇄%s",
			previewWaveRefs(moves[0].oldW), previewWaveRefs(moves[0].newW),
			previewSkillRef(moves[0].id, skillName), previewSkillRef(moves[1].id, skillName)))
	} else {
		for _, m := range moves {
			parts = append(parts, fmt.Sprintf("%s %s→%s",
				previewSkillRef(m.id, skillName),
				previewWaveRefs(m.oldW), previewWaveRefs(m.newW)))
		}
	}

	enemyChanges := 0
	for _, ch := range changes {
		if ch.Path == "enemyInfo" || strings.HasPrefix(ch.Path, "enemyInfo.") || strings.HasPrefix(ch.Path, "enemyInfo[") {
			enemyChanges++
		}
	}
	if ow, nw := previewEnemyWaveCount(oldV), previewEnemyWaveCount(newV); ow >= 0 && nw >= 0 && ow != nw {
		parts = append(parts, fmt.Sprintf("波次數 %d→%d", ow, nw))
		enemyChanges = 0 // 長度差異已彙總，避免重複計數
	}
	if enemyChanges > 0 {
		parts = append(parts, fmt.Sprintf("敵人配置 %d 處變更", enemyChanges))
	}

	if len(parts) == 0 {
		if len(changes) > 0 {
			parts = append(parts, fmt.Sprintf("內容變更（%d 處）", len(changes)))
		} else {
			return "內容無差異"
		}
	}
	headline := strings.Join(parts, "；")
	if r := []rune(headline); len(r) > 300 {
		headline = string(r[:300]) + "…"
	}
	return headline
}

func setKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func sameWaveSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}
