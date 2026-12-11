package teamskill

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// DefaultLeaderDataURL 是 tos-tools 上游的隊長技能原始檔位置。
const DefaultLeaderDataURL = "https://raw.githubusercontent.com/tinghan33704/tos-tools/main/src/constant/leaderData.tsx"

// DefaultLocalMonsterData 是專案快取的 monsterData.tsx 預設路徑。
const DefaultLocalMonsterData = "data/tos-tools/monsterData.tsx"

// RawMonsterSkill 對應 monsterData.tsx 內 skill 陣列條目。
type RawMonsterSkill struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Charge      string `json:"charge"`
	Num         int    `json:"num"`
	Description string `json:"description"`
}

// RawMonsterCard 對應 monsterData.tsx 內單張召喚獸的主動技能部分。
type RawMonsterCard struct {
	ID    int               `json:"id"`
	Name  string            `json:"name"`
	Skill []RawMonsterSkill `json:"skill"`
}

// RawLeaderSkill 對應 leaderData.tsx 內單條隊長技能及其適用召喚獸 ID。
type RawLeaderSkill struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ChangedSkill bool   `json:"changedSkill"`
	Monster      []int  `json:"monster"`
}

// ParseMonsterSkills 從 monsterData.tsx 抽出每張卡片的正規主動技定義。
func ParseMonsterSkills(raw []byte) (map[int][]RawMonsterSkill, error) {
	jsonBytes, err := ConvertExportArray(raw, "monsterData")
	if err != nil {
		return nil, fmt.Errorf("轉換 monsterData 失敗: %w", err)
	}
	var cards []RawMonsterCard
	if err := json.Unmarshal(jsonBytes, &cards); err != nil {
		return nil, fmt.Errorf("解析 monsterData JSON 失敗: %w", err)
	}
	out := make(map[int][]RawMonsterSkill, len(cards))
	for _, c := range cards {
		if c.ID <= 0 || len(c.Skill) == 0 {
			continue
		}
		out[c.ID] = c.Skill
	}
	return out, nil
}

// ParseLeaderSkills 從 leaderData.tsx 抽出「召喚獸編號 -> 隊長技能」對應（基礎形態優先）。
func ParseLeaderSkills(raw []byte) (map[int]db.SkillFill, error) {
	jsonBytes, err := ConvertExportArray(raw, "leaderSkillData")
	if err != nil {
		return nil, fmt.Errorf("轉換 leaderData 失敗: %w", err)
	}
	var items []RawLeaderSkill
	if err := json.Unmarshal(jsonBytes, &items); err != nil {
		return nil, fmt.Errorf("解析 leaderData JSON 失敗: %w", err)
	}
	// 先寫 changedSkill == false；只有該卡尚未設定非變身隊長技時才以 changedSkill == true 補底。
	out := make(map[int]db.SkillFill, 4096)
	for _, it := range items {
		name := strings.TrimSpace(it.Name)
		if !isUsableSkillName(name) {
			continue
		}
		sf := db.SkillFill{
			Name:    name,
			Kind:    "leader",
			Subtype: "lskill",
			Effect:  cleanBlock(it.Description),
		}
		for _, id := range it.Monster {
			if id <= 0 {
				continue
			}
			_, exists := out[id]
			if !it.ChangedSkill || !exists {
				out[id] = sf
			}
		}
	}
	return out, nil
}

// BuildCardSkillFills 合併 monsterData.tsx 與 leaderData.tsx 的主動技及隊長技映射。
func BuildCardSkillFills(monsterRaw, leaderRaw []byte) (map[int]db.CardSkillFill, error) {
	monSkills, err := ParseMonsterSkills(monsterRaw)
	if err != nil {
		return nil, err
	}
	ldrSkills, err := ParseLeaderSkills(leaderRaw)
	if err != nil {
		return nil, err
	}

	out := make(map[int]db.CardSkillFill, len(monSkills))
	for id, skills := range monSkills {
		a1, a2 := pickPrimaryActiveSkills(skills)
		var fill db.CardSkillFill
		if a1 != nil {
			fill.ActiveSkill = a1
		}
		if a2 != nil {
			fill.ActiveSkill2 = a2
		}
		if l, ok := ldrSkills[id]; ok {
			lc := l
			fill.LeaderSkill = &lc
		}
		if fill.ActiveSkill != nil || fill.ActiveSkill2 != nil || fill.LeaderSkill != nil {
			out[id] = fill
		}
	}
	for id, l := range ldrSkills {
		if _, exists := out[id]; exists {
			continue
		}
		lc := l
		out[id] = db.CardSkillFill{LeaderSkill: &lc}
	}
	return out, nil
}

// SyncBlankCardSkills 解析原始 tsx 資料並只補齊資料庫空白技能欄位。
func SyncBlankCardSkills(database *db.DB, monsterRaw, leaderRaw []byte) (db.CardSkillFillResult, error) {
	fills, err := BuildCardSkillFills(monsterRaw, leaderRaw)
	if err != nil {
		return db.CardSkillFillResult{}, err
	}
	return database.FillBlankCardSkills(fills)
}

// CardSyncOptions 控制外部技能來源檔的載入方式。
type CardSyncOptions struct {
	MonsterFile string
	MonsterURL  string
	LeaderFile  string
	LeaderURL   string
	Client      *http.Client
}

// LoadCardSkillSources 讀取或下載 monsterData.tsx 與 leaderData.tsx 原文。
func LoadCardSkillSources(ctx context.Context, opts CardSyncOptions) (monsterRaw, leaderRaw []byte, err error) {
	if opts.MonsterFile != "" {
		monsterRaw, err = os.ReadFile(opts.MonsterFile)
		if err != nil {
			return nil, nil, fmt.Errorf("讀取 %s: %w", opts.MonsterFile, err)
		}
	} else if b, rerr := os.ReadFile(DefaultLocalMonsterData); rerr == nil && len(b) > 0 {
		monsterRaw = b
	} else {
		url := opts.MonsterURL
		if url == "" {
			url = DefaultMonsterDataURL
		}
		monsterRaw, err = downloadBytes(ctx, opts.Client, url)
		if err != nil {
			return nil, nil, fmt.Errorf("下載 monsterData: %w", err)
		}
	}

	if opts.LeaderFile != "" {
		leaderRaw, err = os.ReadFile(opts.LeaderFile)
		if err != nil {
			return nil, nil, fmt.Errorf("讀取 %s: %w", opts.LeaderFile, err)
		}
	} else {
		url := opts.LeaderURL
		if url == "" {
			url = DefaultLeaderDataURL
		}
		leaderRaw, err = downloadBytes(ctx, opts.Client, url)
		if err != nil {
			return nil, nil, fmt.Errorf("下載 leaderData: %w", err)
		}
	}
	return monsterRaw, leaderRaw, nil
}

func downloadBytes(ctx context.Context, client *http.Client, rawURL string) ([]byte, error) {
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "tos-auto/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}

func pickPrimaryActiveSkills(skills []RawMonsterSkill) (first, second *db.SkillFill) {
	// 只採認通常主動技／合體技（避免將 changed 變身後技或 refine/recall 昇華混入基礎主動技）；
	// 僅當完全沒有 normal 時才退回其他可用主動技。
	var primary, fallback []db.SkillFill
	for _, s := range skills {
		name := strings.TrimSpace(s.Name)
		if !isUsableSkillName(name) {
			continue
		}
		sf := rawSkillToFill(s)
		switch s.Type {
		case "", "normal", "combine":
			primary = append(primary, sf)
		case "changed":
			fallback = append(fallback, sf)
		}
	}
	list := primary
	if len(list) == 0 {
		list = fallback
	}
	if len(list) == 0 {
		return nil, nil
	}
	a1 := list[0]
	first = &a1
	for i := 1; i < len(list); i++ {
		if list[i].Name != a1.Name {
			a2 := list[i]
			second = &a2
			break
		}
	}
	return first, second
}

func rawSkillToFill(s RawMonsterSkill) db.SkillFill {
	sf := db.SkillFill{
		Name:    strings.TrimSpace(s.Name),
		Kind:    "active",
		Subtype: "skill",
		Effect:  cleanBlock(s.Description),
	}
	switch strings.ToUpper(strings.TrimSpace(s.Charge)) {
	case "EP":
		sf.MinEP = s.Num
	default:
		if s.Num > 0 {
			sf.MinCD = s.Num
		}
	}
	return sf
}

func isUsableSkillName(name string) bool {
	return name != "" && name != "沒有技能" && name != "無" && name != "變身"
}
