// 隊伍技 CLI：抓取（tos-tools monsterData.tsx，純 Go、不需 Node）、
// 匯入與查詢（卡名／卡號／關鍵字）。
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// fileTeamSkill 是 team_skills.json 內單條隊伍技。
type fileTeamSkill struct {
	Description  string `json:"description"`
	Activate     string `json:"activate"`
	SkillTags    []any  `json:"skill_tags"`
	ActivateTags []any  `json:"activate_tags"`
	Relative     []any  `json:"relative"`
}

// teamSkillFileCard 對應 data/tos-tools/team_skills.json 的 cards[] 元素。
// 陣列欄位用 []any 寬鬆解析：社群資料的 relative 可能混有字串。
type teamSkillFileCard struct {
	ID         int             `json:"id"`
	Name       string          `json:"name"`
	Attribute  string          `json:"attribute,omitempty"`
	Race       string          `json:"race,omitempty"`
	Star       int             `json:"star,omitempty"`
	Version    string          `json:"version,omitempty"`
	TeamSkills []fileTeamSkill `json:"team_skills"`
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

// parseVersionRank 把 tos-tools 版本字串（v1.00、v2024.40）轉成可排序整數。
// 空字串或無法解析回 0（排序時視為最舊）。
func parseVersionRank(version string) int {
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

// flattenTeamSkillCards 把 JSON 卡片清單攤平成 DB 列（description 先清洗）。
func flattenTeamSkillCards(cards []teamSkillFileCard) []db.TeamSkill {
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
				VersionRank:  parseVersionRank(c.Version),
			})
			seq++
		}
	}
	return rows
}

// parseTeamSkillFile 把 team_skills.json 攤平成 DB 列。
func parseTeamSkillFile(raw []byte) ([]db.TeamSkill, error) {
	var wrapper struct {
		Cards []teamSkillFileCard `json:"cards"`
	}
	if err := json.Unmarshal(raw, &wrapper); err != nil {
		return nil, fmt.Errorf("解析隊伍技 JSON: %v", err)
	}
	return flattenTeamSkillCards(wrapper.Cards), nil
}

// cmdTeamSkill 查詢隊伍技；子命令 fetch 抓取資料、import 匯入 JSON。
func cmdTeamSkill(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "fetch":
			return cmdTeamSkillFetch(args[1:])
		case "import":
			return cmdTeamSkillImport(args[1:])
		}
	}
	fs, dbPath, jsonOut := newFlagSet("team-skill")
	query := fs.String("query", "", "以關鍵字檢索隊伍技描述、發動條件與卡名")
	limit := fs.Int("limit", 10, "關鍵字檢索筆數")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ident := strings.Join(fs.Args(), " ")
	if ident == "" && *query == "" {
		return fmt.Errorf("用法：tos-tool team-skill <卡片編號|名稱|別名>，或 team-skill --query <關鍵字>")
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	views, err := api.TeamSkill(ident, *query, *limit)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(views)
	}
	for _, v := range views {
		fmt.Printf("%s（#%d）\n", dash(v.CardName), v.CardID)
		if v.Activate != "" {
			fmt.Printf("  發動條件：%s\n", indentLines(v.Activate, "    "))
		}
		for _, line := range strings.Split(v.Description, "\n") {
			fmt.Printf("  %s\n", line)
		}
		if len(v.SkillTags) > 0 {
			fmt.Printf("  效果標籤：%s\n", strings.Join(v.SkillTags, "、"))
		}
		if len(v.Relative) > 0 {
			fmt.Printf("  關聯卡：%s\n", formatRelative(v.Relative))
		}
		if len(v.AlsoOn) > 0 {
			fmt.Printf("  亦收錄於：%s\n", formatRelative(v.AlsoOn))
		}
		fmt.Println()
	}
	if len(views) == 0 {
		fmt.Println("查無隊伍技（可用 tos-tool team-skill fetch 下載並匯入）")
	}
	return nil
}

// indentLines 讓多行文字後續行帶縮排。
func indentLines(s, pad string) string {
	lines := strings.Split(s, "\n")
	for i := 1; i < len(lines); i++ {
		lines[i] = pad + lines[i]
	}
	return strings.Join(lines, "\n")
}

// formatRelative 格式化關聯卡清單（最多列 10 項；系列名沒有卡號）。
func formatRelative(rel []toolapi.RelatedCard) string {
	names := make([]string, 0, len(rel))
	for i, r := range rel {
		if i >= 10 {
			names = append(names, fmt.Sprintf("…共 %d 項", len(rel)))
			break
		}
		switch {
		case r.ID > 0 && r.Name != "":
			names = append(names, fmt.Sprintf("%s(#%d)", r.Name, r.ID))
		case r.ID > 0:
			names = append(names, fmt.Sprintf("#%d", r.ID))
		default:
			names = append(names, r.Name)
		}
	}
	return strings.Join(names, "、")
}

// distinctCardCount 回傳列資料涉及的卡片數（不重複卡號）。
func distinctCardCount(rows []db.TeamSkill) int {
	ids := make(map[int]bool, len(rows))
	for _, r := range rows {
		ids[r.CardID] = true
	}
	return len(ids)
}

// cmdTeamSkillImport 匯入既有 JSON（全量替換 team_skills）。
func cmdTeamSkillImport(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("team-skill import")
	file := fs.String("file", "data/tos-tools/team_skills.json", "隊伍技 JSON（tos-tools monsterData 轉出，含 cards[].team_skills[]）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	raw, err := os.ReadFile(*file)
	if err != nil {
		return fmt.Errorf("讀取 %s: %v（先執行 tos-tool team-skill fetch 下載）", *file, err)
	}
	rows, err := parseTeamSkillFile(raw)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return fmt.Errorf("隊伍技 JSON %s 沒有有效條目（cards[].team_skills[].description 全為空？）", *file)
	}
	d, err := openAPIWrite(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	n, err := d.ReplaceTeamSkills(rows)
	if err != nil {
		return err
	}
	cardIDs := distinctCardCount(rows)
	if *jsonOut {
		return printJSON(map[string]any{"imported": n, "cards": cardIDs, "file": *file})
	}
	fmt.Printf("已匯入 %d 條隊伍技（%d 張卡；來源：%s）\n", n, cardIDs, *file)
	return nil
}

// monsterDataURL 是 tos-tools（蒼曜社群維護）的怪物資料，內含隊伍技。
const monsterDataURL = "https://raw.githubusercontent.com/tinghan33704/tos-tools/main/src/constant/monsterData.tsx"

var lastModifiedRe = regexp.MustCompile(`Last modified\s*[:：]\s*([0-9][0-9.]*(?:\s+[0-9]{1,2}:[0-9]{2})?)`)

// parseMonsterData 把 monsterData.tsx 原文轉成 team_skills.json 的卡片清單，
// 同時取出檔頭的資料版本（Last modified）。
func parseMonsterData(raw []byte) ([]teamSkillFileCard, string, error) {
	updated := ""
	if m := lastModifiedRe.FindSubmatch(raw); m != nil {
		updated = string(m[1])
	}
	jsonBytes, err := convertMonsterData(raw)
	if err != nil {
		return nil, "", err
	}
	var entries []monsterDataCard
	if err := json.Unmarshal(jsonBytes, &entries); err != nil {
		return nil, "", fmt.Errorf("解析 monsterData 陣列: %v", err)
	}
	cards := make([]teamSkillFileCard, 0, len(entries))
	for _, e := range entries {
		if e.ID <= 0 || strings.TrimSpace(e.Name) == "" {
			continue
		}
		var skills []fileTeamSkill
		for _, t := range e.TeamSkill {
			if cleanBlock(t.Description) == "" {
				continue
			}
			skills = append(skills, fileTeamSkill{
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
		cards = append(cards, teamSkillFileCard{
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

// cmdTeamSkillFetch 下載 monsterData.tsx、轉出 team_skills.json，預設並匯入資料庫。
func cmdTeamSkillFetch(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("team-skill fetch")
	out := fs.String("out", "data/tos-tools/team_skills.json", "輸出 JSON 路徑")
	doImport := fs.Bool("import", true, "抓取後直接匯入資料庫（--import=false 只寫檔）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	client := &http.Client{Timeout: 120 * time.Second}
	req, err := http.NewRequest(http.MethodGet, monsterDataURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "tos-auto (team-skill fetch)")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("下載 monsterData.tsx: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下載 monsterData.tsx: HTTP %d", resp.StatusCode)
	}
	const maxSize = 64 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxSize))
	if err != nil {
		return fmt.Errorf("讀取 monsterData.tsx: %v", err)
	}
	if len(raw) >= maxSize {
		return fmt.Errorf("monsterData.tsx 超過 %d MB，中止（格式可能已變更）", maxSize>>20)
	}
	cards, updated, err := parseMonsterData(raw)
	if err != nil {
		return err
	}
	if len(cards) == 0 {
		return fmt.Errorf("monsterData.tsx 解析後沒有任何隊伍技（格式可能已變更）")
	}
	entries := 0
	for _, c := range cards {
		entries += len(c.TeamSkills)
	}
	payload, err := json.Marshal(map[string]any{
		"source":  "https://github.com/tinghan33704/tos-tools (monsterData.tsx)",
		"updated": updated,
		"cards":   cards,
	})
	if err != nil {
		return err
	}
	if dir := filepath.Dir(*out); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("建立目錄 %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(*out, payload, 0o644); err != nil {
		return fmt.Errorf("寫入 %s: %v", *out, err)
	}
	imported := -1
	if *doImport {
		d, err := openAPIWrite(*dbPath)
		if err != nil {
			return err
		}
		imported, err = d.ReplaceTeamSkills(flattenTeamSkillCards(cards))
		d.Close()
		if err != nil {
			return err
		}
	}
	if *jsonOut {
		m := map[string]any{"cards": len(cards), "team_skills": entries, "updated": updated, "file": *out}
		if imported >= 0 {
			m["imported"] = imported
		}
		return printJSON(m)
	}
	ver := updated
	if ver == "" {
		ver = "未知"
	}
	fmt.Printf("已抓取 %d 張卡、%d 條隊伍技（資料版本 %s）→ %s\n", len(cards), entries, ver, *out)
	if imported >= 0 {
		fmt.Printf("已匯入 %d 條隊伍技（資料庫：%s）\n", imported, *dbPath)
	}
	return nil
}
