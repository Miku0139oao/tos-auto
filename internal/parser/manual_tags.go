package parser

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed manual_tags.json
var embeddedManualTagsJSON []byte

// ManualSkillEntry 是人工校正／手動標記單一技能的覆寫紀錄。
// 透過 (kind, src_id, name) 與資料庫 skills 表唯一鍵對應，讓後續 retag 與爬蟲重跑也不會洗掉人工標註。
type ManualSkillEntry struct {
	Key        string   `json:"key"`
	Kind       string   `json:"kind"`
	SrcID      string   `json:"src_id,omitempty"`
	Name       string   `json:"name"`
	AddTags    []string `json:"add_tags,omitempty"`
	RemoveTags []string `json:"remove_tags,omitempty"`
	Family     string   `json:"family,omitempty"`
	Skip       bool     `json:"skip,omitempty"`
	Note       string   `json:"note,omitempty"`
	UpdatedAt  string   `json:"updated_at,omitempty"`
}

// ManualTagsFile 是持久化於 internal/parser/manual_tags.json 的 JSON 格式。
type ManualTagsFile struct {
	Version int                         `json:"version"`
	Entries map[string]ManualSkillEntry `json:"entries"`
}

var (
	manualMu      sync.RWMutex
	manualEntries = map[string]ManualSkillEntry{}
)

func init() {
	if m, err := parseManualTagsBytes(embeddedManualTagsJSON); err == nil {
		manualEntries = m
	}
}

// ManualSkillKey 回傳對應 skills 表 UNIQUE(name, kind, src_id) 的穩定鍵值。
func ManualSkillKey(kind, srcID, name string) string {
	return strings.TrimSpace(kind) + "|" + strings.TrimSpace(srcID) + "|" + strings.TrimSpace(name)
}

func parseManualTagsBytes(raw []byte) (map[string]ManualSkillEntry, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]ManualSkillEntry{}, nil
	}
	var doc ManualTagsFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	out := make(map[string]ManualSkillEntry, len(doc.Entries))
	for k, e := range doc.Entries {
		normKey := ManualSkillKey(e.Kind, e.SrcID, e.Name)
		if normKey == "||" {
			normKey = strings.TrimSpace(k)
		}
		if normKey == "" || normKey == "||" {
			continue
		}
		e.Key = normKey
		e.Kind = strings.TrimSpace(e.Kind)
		e.SrcID = strings.TrimSpace(e.SrcID)
		e.Name = strings.TrimSpace(e.Name)
		e.Family = strings.TrimSpace(e.Family)
		e.Note = strings.TrimSpace(e.Note)
		e.AddTags = cleanStrSet(e.AddTags)
		e.RemoveTags = cleanStrSet(e.RemoveTags)
		if e.isEmpty() {
			continue
		}
		out[normKey] = e
	}
	return out, nil
}

func (e ManualSkillEntry) isEmpty() bool {
	return len(e.AddTags) == 0 && len(e.RemoveTags) == 0 &&
		e.Family == "" && !e.Skip && e.Note == ""
}

// LoadManualTagsFile 從磁碟載入 manual_tags.json 並更新記憶體中的覆寫快取。
func LoadManualTagsFile(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			manualMu.Lock()
			manualEntries = map[string]ManualSkillEntry{}
			manualMu.Unlock()
			return nil
		}
		return fmt.Errorf("讀取 manual_tags %s: %w", path, err)
	}
	m, err := parseManualTagsBytes(raw)
	if err != nil {
		return fmt.Errorf("解析 manual_tags %s: %w", path, err)
	}
	manualMu.Lock()
	manualEntries = m
	manualMu.Unlock()
	return nil
}

// SaveManualEntriesFile 將一組人工標註寫入記憶體快取並原子寫回磁碟 JSON（供 tag-ui 與測試使用）。
func SaveManualEntriesFile(path string, updates []ManualSkillEntry) error {
	manualMu.Lock()
	defer manualMu.Unlock()

	if path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			if onDisk, perr := parseManualTagsBytes(raw); perr == nil {
				manualEntries = onDisk
			}
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for _, u := range updates {
		u.Kind = strings.TrimSpace(u.Kind)
		u.SrcID = strings.TrimSpace(u.SrcID)
		u.Name = strings.TrimSpace(u.Name)
		u.Key = ManualSkillKey(u.Kind, u.SrcID, u.Name)
		u.Family = strings.TrimSpace(u.Family)
		u.Note = strings.TrimSpace(u.Note)
		u.AddTags = cleanStrSet(u.AddTags)
		u.RemoveTags = cleanStrSet(u.RemoveTags)
		if u.Key == "||" {
			continue
		}
		if u.isEmpty() {
			delete(manualEntries, u.Key)
			continue
		}
		if u.UpdatedAt == "" {
			u.UpdatedAt = now
		}
		manualEntries[u.Key] = u
	}

	if path != "" {
		doc := ManualTagsFile{
			Version: 1,
			Entries: manualEntries,
		}
		data, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		data = append(data, '\n')
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(dir, ".manual_tags.*.tmp")
		if err != nil {
			return err
		}
		tmpName := tmp.Name()
		if _, err := tmp.Write(data); err != nil {
			tmp.Close()
			_ = os.Remove(tmpName)
			return err
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpName)
			return err
		}
		if err := os.Rename(tmpName, path); err != nil {
			_ = os.Remove(tmpName)
			return err
		}
	}
	return nil
}

// ListManualEntries 回傳目前所有人工標記紀錄的排序複本。
func ListManualEntries() []ManualSkillEntry {
	manualMu.RLock()
	defer manualMu.RUnlock()
	out := make([]ManualSkillEntry, 0, len(manualEntries))
	for _, e := range manualEntries {
		out = append(out, cloneManualEntry(e))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// LookupManualSkillTag 依技能鍵查詢人工覆寫紀錄。
func LookupManualSkillTag(kind, srcID, name string) (ManualSkillEntry, bool) {
	manualMu.RLock()
	defer manualMu.RUnlock()
	e, ok := manualEntries[ManualSkillKey(kind, srcID, name)]
	if !ok {
		return ManualSkillEntry{}, false
	}
	return cloneManualEntry(e), true
}

// ApplyManualSkillTags 套用人工增減標籤與家族覆寫（若有）；回傳合併後標籤、覆寫家族與是否有紀錄。
func ApplyManualSkillTags(kind, srcID, name string, baseTags []string) ([]string, string, bool) {
	e, ok := LookupManualSkillTag(kind, srcID, name)
	if !ok {
		return append([]string(nil), baseTags...), "", false
	}
	return applyEntryToTags(baseTags, e), e.Family, true
}

// ApplyCardManualTags 將卡片所持主動技／雙主動技／隊長技上的人工覆寫同步套用至卡片標籤。
func ApplyCardManualTags(active1, active2, leader string, baseTags []string) []string {
	out := append([]string(nil), baseTags...)
	pairs := [][2]string{
		{"active", active1},
		{"active", active2},
		{"leader", leader},
	}
	manualMu.RLock()
	defer manualMu.RUnlock()
	for _, p := range pairs {
		kind, skillName := p[0], strings.TrimSpace(p[1])
		if skillName == "" {
			continue
		}
		candidates := []string{skillName}
		if i := strings.IndexByte(skillName, '/'); i > 0 {
			candidates = append(candidates, strings.TrimSpace(skillName[:i]))
		}
		for _, nm := range candidates {
			if e, ok := manualEntries[ManualSkillKey(kind, "", nm)]; ok {
				out = applyEntryToTags(out, e)
				break
			}
		}
	}
	return out
}

func applyEntryToTags(base []string, e ManualSkillEntry) []string {
	removeSet := make(map[string]bool, len(e.RemoveTags))
	for _, r := range e.RemoveTags {
		removeSet[r] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, t := range base {
		if removeSet[t] || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	for _, t := range e.AddTags {
		if removeSet[t] || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

func cleanStrSet(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func cloneManualEntry(e ManualSkillEntry) ManualSkillEntry {
	e.AddTags = append([]string(nil), e.AddTags...)
	e.RemoveTags = append([]string(nil), e.RemoveTags...)
	return e
}
