// 隊伍技 CLI：查詢；fetch／import 是 internal/teamskill 的薄包裝。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/teamskill"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// cmdTeamSkill 查詢隊伍技；子命令 fetch 抓取資料、import 匯入 JSON、sync-cards 補齊空白卡片技能。
func cmdTeamSkill(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "fetch":
			return cmdTeamSkillFetch(args[1:])
		case "import":
			return cmdTeamSkillImport(args[1:])
		case "sync-cards":
			return cmdTeamSkillSyncCards(args[1:])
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
	rows, err := teamskill.ParseFile(raw)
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
	cardIDs := teamskill.DistinctCardCount(rows)
	if *jsonOut {
		return printJSON(map[string]any{"imported": n, "cards": cardIDs, "file": *file})
	}
	fmt.Printf("已匯入 %d 條隊伍技（%d 張卡；來源：%s）\n", n, cardIDs, *file)
	return nil
}

// cmdTeamSkillFetch 下載 monsterData.tsx、轉出 team_skills.json，預設並匯入資料庫。
func cmdTeamSkillFetch(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("team-skill fetch")
	out := fs.String("out", "data/tos-tools/team_skills.json", "輸出 JSON 路徑")
	doImport := fs.Bool("import", true, "抓取後直接匯入資料庫（--import=false 只寫檔）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	res, err := teamskill.Fetch(context.Background(), teamskill.FetchOptions{})
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{
		"source":  "https://github.com/tinghan33704/tos-tools (monsterData.tsx)",
		"updated": res.Updated,
		"cards":   res.Cards,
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
		imported, err = d.ReplaceTeamSkills(teamskill.Flatten(res.Cards))
		d.Close()
		if err != nil {
			return err
		}
	}
	if *jsonOut {
		m := map[string]any{"cards": len(res.Cards), "team_skills": res.Entries, "updated": res.Updated, "file": *out}
		if imported >= 0 {
			m["imported"] = imported
		}
		return printJSON(m)
	}
	ver := res.Updated
	if ver == "" {
		ver = "未知"
	}
	fmt.Printf("已抓取 %d 張卡、%d 條隊伍技（資料版本 %s）→ %s\n", len(res.Cards), res.Entries, ver, *out)
	if imported >= 0 {
		fmt.Printf("已匯入 %d 條隊伍技（資料庫：%s）\n", imported, *dbPath)
	}
	return nil
}

func cmdTeamSkillSyncCards(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("team-skill sync-cards")
	monFile := fs.String("monster", "", "本地 monsterData.tsx 路徑（預設讀 data/tos-tools/monsterData.tsx 或線上抓取）")
	ldrFile := fs.String("leader", "", "本地 leaderData.tsx 路徑（預設線上抓取）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	monsterRaw, leaderRaw, err := teamskill.LoadCardSkillSources(context.Background(), teamskill.CardSyncOptions{
		MonsterFile: *monFile,
		LeaderFile:  *ldrFile,
	})
	if err != nil {
		return err
	}
	d, err := openAPIWrite(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()

	res, err := teamskill.SyncBlankCardSkills(d, monsterRaw, leaderRaw)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(res)
	}
	fmt.Printf("已比對 %d 張卡：補齊卡片 %d 張，新增技能 %d 筆，補齊空效果 %d 筆，補齊關聯 %d 筆（資料庫：%s）\n",
		res.CardsChecked, res.CardsUpdated, res.SkillsAdded, res.SkillsFilled, res.SkillsLinked, *dbPath)
	return nil
}
