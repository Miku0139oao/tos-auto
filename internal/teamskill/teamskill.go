// Package teamskill 抓取與解析 tos-tools 的 monsterData.tsx（隊伍技資料），
// 並寫入 team_skills 表。cmd/tos-tool 的 team-skill 子命令與
// internal/refresh（每週排程）共用此邏輯。
package teamskill

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// DefaultMonsterDataURL 是 tos-tools（蒼曜社群維護）的怪物資料，內含隊伍技。
const DefaultMonsterDataURL = "https://raw.githubusercontent.com/tinghan33704/tos-tools/main/src/constant/monsterData.tsx"

// lastModifiedRe 取 monsterData.tsx 檔頭的資料版本。
var lastModifiedRe = regexp.MustCompile(`Last modified\s*[:：]\s*([0-9][0-9.]*(?:\s+[0-9]{1,2}:[0-9]{2})?)`)

// Skill 是資料內單條隊伍技。陣列欄位用 []any 寬鬆解析：
// 社群資料的 relative 可能混有字串與數字。
type Skill struct {
	Description  string `json:"description"`
	Activate     string `json:"activate"`
	SkillTags    []any  `json:"skill_tags"`
	ActivateTags []any  `json:"activate_tags"`
	Relative     []any  `json:"relative"`
}

// Card 對應 team_skills.json 的 cards[] 元素。
type Card struct {
	ID         int     `json:"id"`
	Name       string  `json:"name"`
	Attribute  string  `json:"attribute,omitempty"`
	Race       string  `json:"race,omitempty"`
	Star       int     `json:"star,omitempty"`
	Version    string  `json:"version,omitempty"`
	TeamSkills []Skill `json:"team_skills"`
}

// monsterDataCard 是 monsterData.tsx 轉成 JSON 後的單張卡（只取需要的欄位）。
type monsterDataCard struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Attribute string `json:"attribute"`
	Race      string `json:"race"`
	Star      int    `json:"star"`
	Version   string `json:"version"`
	TeamSkill []struct {
		Description  string `json:"description"`
		Activate     string `json:"activate"`
		SkillTags    []any  `json:"skill_tag"`
		ActivateTags []any  `json:"activate_tag"`
		Relative     []any  `json:"relative"`
	} `json:"teamSkill"`
}

// flexStrings 把 JSON 陣列元素（字串／數字）轉成去空白的字串清單。
func flexStrings(items []any) []string {
	out := make([]string, 0, len(items))
	for _, v := range items {
		var s string
		switch x := v.(type) {
		case string:
			s = strings.TrimSpace(x)
		case float64:
			s = strconv.FormatInt(int64(x), 10)
		}
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// cleanBlock 逐行去頭尾空白、丟掉空行（保留條列換行結構）。
func cleanBlock(s string) string {
	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// ParseVersionRank 把 tos-tools 版本字串（v1.00、v2024.40）轉成可排序整數。
// 空字串或無法解析回 0（排序時視為最舊）。
func ParseVersionRank(version string) int {
	s := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if s == "" {
		return 0
	}
	parts := strings.Split(s, ".")
	rank := 0
	for i := 0; i < len(parts) && i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return 0
		}
		rank = rank*1000 + n
	}
	return rank
}

// Flatten 把卡片清單攤平成 DB 列（description 先清洗）。
func Flatten(cards []Card) []db.TeamSkill {
	var rows []db.TeamSkill
	for _, c := range cards {
		if c.ID <= 0 {
			continue
		}
		seq := 0
		for _, ts := range c.TeamSkills {
			desc := cleanBlock(ts.Description)
			if desc == "" {
				continue
			}
			rows = append(rows, db.TeamSkill{
				CardID:       c.ID,
				CardName:     strings.TrimSpace(c.Name),
				Seq:          seq,
				Description:  desc,
				Activate:     cleanBlock(ts.Activate),
				SkillTags:    strings.Join(flexStrings(ts.SkillTags), ","),
				ActivateTags: strings.Join(flexStrings(ts.ActivateTags), ","),
				Relative:     strings.Join(flexStrings(ts.Relative), ","),
				Version:      c.Version,
				VersionRank:  ParseVersionRank(c.Version),
			})
			seq++
		}
	}
	return rows
}

// ParseFile 把 team_skills.json 攤平成 DB 列。
func ParseFile(raw []byte) ([]db.TeamSkill, error) {
	var wrapper struct {
		Cards []Card `json:"cards"`
	}
	if err := json.Unmarshal(raw, &wrapper); err != nil {
		return nil, fmt.Errorf("解析隊伍技 JSON: %v", err)
	}
	return Flatten(wrapper.Cards), nil
}

// DistinctCardCount 回傳列資料涉及的卡片數（不重複卡號）。
func DistinctCardCount(rows []db.TeamSkill) int {
	ids := make(map[int]bool, len(rows))
	for _, r := range rows {
		ids[r.CardID] = true
	}
	return len(ids)
}

// ParseMonsterData 把 monsterData.tsx 原文轉成卡片清單，
// 同時取出檔頭的資料版本（Last modified）。
func ParseMonsterData(raw []byte) ([]Card, string, error) {
	updated := ""
	if m := lastModifiedRe.FindSubmatch(raw); m != nil {
		updated = string(m[1])
	}
	jsonBytes, err := ConvertMonsterData(raw)
	if err != nil {
		return nil, "", err
	}
	var entries []monsterDataCard
	if err := json.Unmarshal(jsonBytes, &entries); err != nil {
		return nil, "", fmt.Errorf("解析 monsterData 陣列: %v", err)
	}
	cards := make([]Card, 0, len(entries))
	for _, e := range entries {
		if e.ID <= 0 || strings.TrimSpace(e.Name) == "" {
			continue
		}
		var skills []Skill
		for _, t := range e.TeamSkill {
			if cleanBlock(t.Description) == "" {
				continue
			}
			skills = append(skills, Skill{
				Description:  cleanBlock(t.Description),
				Activate:     cleanBlock(t.Activate),
				SkillTags:    t.SkillTags,
				ActivateTags: t.ActivateTags,
				Relative:     t.Relative,
			})
		}
		if len(skills) == 0 {
			continue
		}
		cards = append(cards, Card{
			ID:         e.ID,
			Name:       strings.TrimSpace(e.Name),
			Attribute:  e.Attribute,
			Race:       e.Race,
			Star:       e.Star,
			Version:    e.Version,
			TeamSkills: skills,
		})
	}
	return cards, updated, nil
}

// FetchOptions 控制 Fetch 的下載來源；零值即可用（預設官方 URL）。
type FetchOptions struct {
	Client *http.Client
	URL    string
}

// FetchResult 是一次下載＋解析的結果。
type FetchResult struct {
	Cards   []Card `json:"cards"`
	Entries int    `json:"team_skills"`
	Updated string `json:"updated"`
}

// Fetch 下載 monsterData.tsx 並解析；不做任何資料庫寫入。
func Fetch(ctx context.Context, opts FetchOptions) (*FetchResult, error) {
	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	u := opts.URL
	if u == "" {
		u = DefaultMonsterDataURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "tos-auto (team-skill fetch)")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下載 monsterData.tsx: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下載 monsterData.tsx: HTTP %d", resp.StatusCode)
	}
	const maxSize = 64 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxSize))
	if err != nil {
		return nil, fmt.Errorf("讀取 monsterData.tsx: %v", err)
	}
	if len(raw) >= maxSize {
		return nil, fmt.Errorf("monsterData.tsx 超過 %d MB，中止（格式可能已變更）", maxSize>>20)
	}
	cards, updated, err := ParseMonsterData(raw)
	if err != nil {
		return nil, err
	}
	if len(cards) == 0 {
		return nil, fmt.Errorf("monsterData.tsx 解析後沒有任何隊伍技（格式可能已變更）")
	}
	entries := 0
	for _, c := range cards {
		entries += len(c.TeamSkills)
	}
	return &FetchResult{Cards: cards, Entries: entries, Updated: updated}, nil
}

// Import 全量替換資料庫中的隊伍技（單一交易）。
func Import(database *db.DB, cards []Card) (int, error) {
	return database.ReplaceTeamSkills(Flatten(cards))
}
