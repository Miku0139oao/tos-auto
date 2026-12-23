package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/extreme"
)

// cmdExtreme 處理「極限通關彙整」：匯入巴哈彙整串與排行榜。
func cmdExtreme(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：tos-tool extreme import|reimport|list|rank ...（import --keyword 通關隊長彙整；reimport 以既有資料重算對位；rank --stage 名稱|--global|--card 編號）")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "import":
		return cmdExtremeImport(rest)
	case "reimport":
		return cmdExtremeReimport(rest)
	case "list":
		return cmdExtremeList(rest)
	case "rank":
		return cmdExtremeRank(rest)
	default:
		return fmt.Errorf("未知 extreme 子命令：%s（可用 import / reimport / list / rank）", sub)
	}
}

// openAPIWrite 以可寫模式開啟資料庫（會套用 schema 與遷移）；供匯入指令使用。
func openAPIWrite(path string) (*db.DB, error) {
	if path == "" {
		path = os.Getenv("TOS_DB")
	}
	if path == "" {
		path = "data/tos.db"
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("找不到資料庫 %s（請先執行 tos-scraper 建立，或以上 --db / TOS_DB 指定）", path)
	}
	return db.Open(path)
}

func cmdExtremeImport(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("extreme import")
	keyword := fs.String("keyword", "通關隊長彙整", "巴哈搜尋關鍵字")
	maxPages := fs.Int("max-pages", 60, "搜尋結果最多翻幾頁")
	maxThreads := fs.Int("max-threads", 0, "最多匯入幾串（0＝全部）")
	maxSheets := fs.Int("max-sheets", 0, "最多處理幾本試算表（0＝全部）")
	threadArg := fs.String("thread", "", "只匯入指定討論串（編號或網址）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	d, err := openAPIWrite(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	client := extreme.NewClient()
	im := &extreme.Importer{DB: d, Client: client}
	progress := func(msg string) { fmt.Fprintln(os.Stderr, msg) }

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()

	var summary *extreme.ImportSummary
	if *threadArg != "" {
		id, perr := extreme.ParseThreadID(*threadArg)
		if perr != nil {
			return perr
		}
		summary, err = im.ImportOne(ctx, id)
	} else {
		summary, err = im.Import(ctx, extreme.ImportOptions{
			Keyword: *keyword, MaxPages: *maxPages, MaxThreads: *maxThreads,
			MaxSheets: *maxSheets, Progress: progress,
		})
	}
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(summary)
	}
	fmt.Printf("匯入完成：討論串 %d、試算表 %d、分頁 %d、隊伍 %d、統計 %d 筆、未對位 %d\n",
		summary.Threads, summary.Sheets, summary.Tabs, summary.Teams, summary.Stats, summary.Unresolved)
	if len(summary.Errors) > 0 {
		fmt.Printf("錯誤 %d 筆（前 20）：\n", len(summary.Errors))
		for _, e := range summary.Errors {
			fmt.Println("- " + e)
		}
	}
	return nil
}

func cmdExtremeReimport(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("extreme reimport")
	sheet := fs.String("sheet", "", "只重跑指定工作表編號")
	maxSheets := fs.Int("max-sheets", 0, "最多處理幾本試算表（0＝全部）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	d, err := openAPIWrite(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	im := &extreme.Importer{DB: d, Client: extreme.NewClient()}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	summary, err := im.Reimport(ctx, extreme.ImportOptions{
		SheetID: *sheet, MaxSheets: *maxSheets,
		Progress: func(msg string) { fmt.Fprintln(os.Stderr, msg) },
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(summary)
	}
	fmt.Printf("重新對位完成：討論串 %d、試算表 %d、分頁 %d、隊伍 %d、統計 %d 筆、未對位 %d\n",
		summary.Threads, summary.Sheets, summary.Tabs, summary.Teams, summary.Stats, summary.Unresolved)
	if len(summary.Errors) > 0 {
		fmt.Printf("錯誤 %d 筆（前 20）：\n", len(summary.Errors))
		for _, e := range summary.Errors {
			fmt.Println("- " + e)
		}
	}
	return nil
}

func cmdExtremeList(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("extreme list")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	threads, err := api.DB.ListExtremeThreads()
	if err != nil {
		return err
	}
	threadsN, teamsN, stagesN, err := api.DB.ExtremeTotals()
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(map[string]any{
			"threads": threads, "thread_count": threadsN, "team_count": teamsN, "stage_count": stagesN,
		})
	}
	fmt.Printf("彙整串 %d、隊伍 %d 筆、已對位關卡 %d 個\n", threadsN, teamsN, stagesN)
	for _, t := range threads {
		status := t.Status
		if t.StageID > 0 {
			status = fmt.Sprintf("stage %d", t.StageID)
		}
		fmt.Printf("#%d %s（%s，%d 隊）\n", t.ThreadID, t.Title, status, t.RecordCount)
	}
	return nil
}

func cmdExtremeRank(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("extreme rank")
	stageArg := fs.String("stage", "", "關卡名稱或編號")
	global := fs.Bool("global", false, "全域隊長排行（依通關關卡數）")
	cardArg := fs.String("card", "", "卡片編號：查此卡在哪些關卡出現")
	limit := fs.Int("limit", 20, "排行筆數")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()

	if *global {
		rows, err := api.DB.ExtremeGlobalLeaderRank(*limit)
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJSON(map[string]any{"mode": "global", "leaders": rows})
		}
		fmt.Println("極限通關全域隊長排行（依通關關卡數）：")
		printLeaderRows(rows)
		return nil
	}
	if *cardArg != "" {
		id, err := strconv.ParseInt(strings.TrimSpace(*cardArg), 10, 64)
		if err != nil {
			return fmt.Errorf("--card 需為卡片編號：%q", *cardArg)
		}
		rows, err := api.DB.ExtremeCardStages(id, *limit)
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJSON(map[string]any{"mode": "card", "card_id": id, "stages": rows})
		}
		fmt.Printf("卡片 #%d 的極限通關紀錄（依關卡）：\n", id)
		for i, r := range rows {
			fmt.Printf("%2d. stage %d %s：%d 隊\n", i+1, r.StageID, r.Name, r.Teams)
		}
		return nil
	}
	if strings.TrimSpace(*stageArg) == "" {
		return fmt.Errorf("請指定 --stage、--global 或 --card")
	}
	stage, err := resolveStageArg(api.DB, *stageArg)
	if err != nil {
		return err
	}
	teams, err := api.DB.ExtremeTeamsForStage(stage.ID)
	if err != nil {
		return err
	}
	leaders, err := api.DB.ExtremeLeaderRank(stage.ID, *limit)
	if err != nil {
		return err
	}
	members, err := api.DB.ExtremeMemberRank(stage.ID, *limit)
	if err != nil {
		return err
	}
	stats, err := api.DB.ExtremeStatsForStage(stage.ID, *limit)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(map[string]any{
			"mode": "stage", "stage": stage, "team_count": len(teams),
			"leaders": leaders, "members": members, "stats": stats,
		})
	}
	if stage.Category != "" {
		fmt.Printf("關卡：%s（stage %d，%s）\n", stage.Name, stage.ID, stage.Category)
	} else {
		fmt.Printf("關卡：%s（stage %d）\n", stage.Name, stage.ID)
	}
	fmt.Printf("彙整：%d 隊\n", len(teams))
	fmt.Println("\n隊長排行（各卡擔任隊長的投稿紀錄數；同一隊長可能因特殊分組如純種族／單隊長／雙隊長或不同打法有多筆，不代表使用人數）：")
	printLeaderRows(leaders)
	fmt.Println("\n成員出場排行（含隊長與戰友；每隊每卡只算一次；僅代表此關投稿樣本，不代表全遊戲人氣）：")
	printCardRows(members)
	if len(stats) > 0 {
		fmt.Println("\n出場統計（試算表）：")
		printCardRows(stats)
	}
	return nil
}

func resolveStageArg(d *db.DB, arg string) (*db.StageBrief, error) {
	arg = strings.TrimSpace(arg)
	if id, err := strconv.ParseInt(arg, 10, 64); err == nil {
		if s, err := d.StageByID(id); err == nil {
			return s, nil
		}
	}
	stages, err := d.FindStagesByName(arg, 50)
	if err != nil {
		return nil, err
	}
	if len(stages) == 0 {
		return nil, fmt.Errorf("找不到關卡 %q：stage 接受關卡名稱（可部分比對）或數字 stage_id（搜尋結果的 id），不接受活動／合作名稱；可先用 tos_search kind=stage 查正確關卡名（新開關卡可能尚未收錄，稍後再試）", arg)
	}
	// 同名關卡（挑戰任務跨月份）優先挑有名稱完全相同且有彙整資料者，其次編號較新者。
	var exact []db.StageBrief
	for _, s := range stages {
		if s.Name == arg || s.Page == arg {
			exact = append(exact, s)
		}
	}
	pool := stages
	if len(exact) > 0 {
		pool = exact
	}
	best := pool[0]
	bestN := -1
	for _, s := range pool {
		n, _ := d.ExtremeTeamCount(s.ID)
		if n > bestN || (n == bestN && s.ID > best.ID) {
			best = s
			bestN = n
		}
	}
	return &best, nil
}

func printLeaderRows(rows []db.ExtremeRankRow) {
	if len(rows) == 0 {
		fmt.Println("（尚無資料，先執行 tos-tool extreme import）")
		return
	}
	for i, r := range rows {
		name := r.Name
		if name == "" {
			name = "（資料庫無此卡）"
		}
		extra := ""
		if r.Stages > 0 {
			extra = fmt.Sprintf("、%d 關", r.Stages)
		}
		fmt.Printf("%2d. #%d %s（%s／%s %d★）— %d 隊%s\n",
			i+1, r.CardID, name, r.Attr, r.Race, r.Star, r.Teams, extra)
	}
}

func printCardRows(rows []db.ExtremeRankRow) {
	if len(rows) == 0 {
		fmt.Println("（尚無資料）")
		return
	}
	for i, r := range rows {
		name := r.Name
		if name == "" {
			name = "（資料庫無此卡）"
		}
		n := r.Appearances
		unit := "次"
		if r.Teams > 0 {
			n = r.Teams
			unit = "隊"
		}
		fmt.Printf("%2d. #%d %s（%s／%s %d★）— %d %s\n",
			i+1, r.CardID, name, r.Attr, r.Race, r.Star, n, unit)
	}
}
