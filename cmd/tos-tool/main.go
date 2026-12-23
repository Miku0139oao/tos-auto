// tos-tool 是提供給 AI Agent（與人類）呼叫的神魔之塔攻略查詢工具。
// 同一份查詢邏輯同時支援 CLI 子命令與 MCP stdio server（tos-tool mcp）。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
	"github.com/Miku0139oao/tos-auto/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "search":
		err = cmdSearch(args)
	case "card":
		err = cmdCard(args)
	case "skill":
		err = cmdSkill(args)
	case "enemy":
		err = cmdEnemy(args)
	case "families":
		err = cmdFamilies(args)
	case "stage":
		err = cmdStage(args)
	case "stages":
		err = cmdStages(args)
	case "tag":
		err = cmdTag(args)
	case "tags":
		err = cmdTags(args)
	case "retag":
		err = cmdRetag(args)
	case "tag-ui":
		err = cmdTagUI(args)
	case "seed-notes":
		err = cmdSeedNotes(args)
	case "counters":
		err = cmdCounters(args)
	case "stats":
		err = cmdStats(args)
	case "image":
		err = cmdImage(args)
	case "extreme":
		err = cmdExtreme(args)
	case "forum":
		err = cmdForum(args)
	case "term":
		err = cmdTerm(args)
	case "team-skill":
		err = cmdTeamSkill(args)
	case "level-calc":
		err = cmdLevelCalc(args)
	case "checkup":
		err = cmdCheckup(args)
	case "mcp":
		err = cmdMCP(args)
	case "refresh":
		err = cmdRefresh(args)
	case "official":
		err = cmdOfficial(args)
	case "news":
		err = cmdNews(args)
	case "cron":
		err = cmdCron(args)
	case "version", "--version", "-v":
		fmt.Println("tos-tool", version.Version)
		return
	case "help", "--help", "-h":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "未知子命令：%s\n\n", cmd)
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "錯誤："+err.Error())
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `tos-tool — 神魔之塔攻略查詢工具（CLI / MCP）

用法：
  tos-tool <子命令> [參數...] [--db 路徑] [--json]

子命令：
  search <關鍵字...>     全文檢索卡片/技能/關卡/時光牌/龍刻（--kind card|skill|stage|chronon|dragonware、--attr 水、--race 人類、--min-star N、--max-cost N、--limit N）
  card <編號|名稱|別名>  卡片詳情（含主動技/隊長技/標籤/龍刻/切換形態）
  skill <技能名>         技能詳情（--kind active|leader|enemy|team）
  enemy [關鍵字]         敵人技能檢索（--family 家族、--limit N）
  families               敵技家族清單（依成員數排序）
  stage <名稱|頁面>      關卡詳情（含逐波敵人與敵技解析）
  stages                 關卡列表（--category 地獄、--since 2026-12-01、--limit N）
  tag <名稱|slug>        標籤詳情（定義、解盾對策、持有卡片/技能）
  tags                   標籤清單（--kind card|enemy|leader|team）
  retag                  依最新規則離線重算 tags／skill_tags／card_tags／FTS（--dry-run、--json）
  tag-ui                 啟動本機互動式網頁工作台手動標記技能（--addr 127.0.0.1:18787、--open）
  seed-notes             冪等寫入共用記憶庫預設高價值戰術筆記（user_id=0）
  counters <敵技關鍵字>  解盾對照查詢（敵技家族 → 可用卡片標籤與策略）
  stats                  資料庫統計與資料新鮮度
  image card|enemy <名稱> 生成攻略圖卡 SVG（--out-dir DIR、--force、--json）
  image check            檢查已生成圖卡是否與目前資料版本一致
  extreme import         匯入巴哈「通關隊長彙整」與 Google 試算表（--keyword、--max-threads、--thread）
  extreme reimport       以資料庫既有討論串重算關卡對位（--sheet；不動巴哈）
  extreme list           列出已匯入的彙整串與隊伍數
  extreme rank           極限通關排行（--stage 名稱|編號、--global、--card 編號、--limit N）
  forum crawl            爬取巴哈神魔板文章（--keywords、--latest-pages、--max-pages、--max-threads、--refresh）
  forum search <關鍵字>  檢索社群文章：術語、技巧、玩法、隊伍類型（--type 攻略|心得|密技…、--limit N）
  forum thread <識別碼>  單篇討論串（第一樓＋已收錄回文；編號|網址|標題關鍵字；--max-chars N、--fetch 即時抓取含全部回文）
  forum list             已收錄文章清單（--type、--limit N）
  forum stats            社群語料統計（篇數、字數、回文數、類型分布、最近爬取）
  forum backfill         補抓已收錄討論串的回文（--filter 彙整、--limit N、--max-pages N）
  forum seed-terms       匯入社群術語表 JSON（--file path）
  forum export           匯出語料 Markdown 批次（--out DIR、--batch N、--max-chars N）
  term [關鍵字]          查詢社群術語表（--category、--limit N）
  team-skill <卡片>      查隊伍技原文與發動條件（--query 關鍵字檢索、--limit N）
  level-calc             召喚師等級計算機（--level、--exp|--exp-percent、--target-level|--target-space|--runs、--exp-per-run|--base-exp／--guild-level／--terry／--exp-bottle、--stamina-per-run、--current-stamina；巴哈 TW2417 試算表 v2.7 資料）
  team-skill fetch       下載 tos-tools 隊伍技資料並匯入（--import=false 只寫檔；純 Go、免 Node）
  team-skill import      匯入既有 team_skills.json（--file 路徑）
  checkup login          以 UID＋遊戲內活動驗證碼登入健檢中心（--uid；驗證碼由 stdin 或 TOS_CHECKUP_AUTH 讀取）
  checkup import         匯入自己的背包到資料庫（--uid 可指定他人公開資料）
  checkup show           列出背包卡片（--uid、--limit、--all）
  checkup popular        常用隊長／建議組合（leaders、members --leader N、floors、teams --floor N）
  checkup rank           你的背包能組出哪些極限通關隊伍（--stage、--top N、--teams N）
  checkup status         登入狀態與背包快照摘要
  checkup logout         刪除本機登入狀態
  mcp                    以 MCP stdio server 模式執行
  refresh weekly         完整資料刷新（維基增量→官方 gameAsset→隊伍技→論壇；--forum-pages N、--skip-cards/--skip-stages/--skip-forum/--skip-team/--skip-official、--official-version K、--json）
  refresh delta          高頻維基增量（卡片／技能／敵技／關卡；起點＝上次成功往前 6 小時、--days N 上限、--json）
  refresh official       官方 gameAsset 更新（與 cron 00:05／05:15 同路徑；--official-version K、--json）
  refresh preview        波次預覽專項掃描（與 cron 10:30／16:30／22:30 同路徑；偵測官方臨時關卡調整、比對內容差異）
  refresh events         活動樓層快掃（與 cron 22:00／00:00 起每 5 分鐘同路徑；只抓 missionEvent 發現的進行中活動樓層、數秒完成）
  refresh forum-hot      彙整串快掃（與 cron 整日每 5 分鐘同路徑；只看板最新列表中的「通關隊長彙整」串，有新增回文的才增量補抓尾端頁面、數秒完成；快掃後重建社群時光牌簡稱）
  refresh nicknames      社群時光牌簡稱學習（只讀既有 forum_replies 語料重建 timecard_nicknames；不發網路請求；完整刷新與 forum-hot 也會自動執行）
  refresh extreme-hot    極限通關彙整快掃（與 cron 每 5 分鐘同路徑；挑出活躍且新開／有新回文／逾 24 小時／上次失敗的「通關隊長彙整」串，重抓第一樓連結的 Google 試算表）
  refresh news           官方網站消息同步（與 cron 依發佈時段增量／每週 diff 全量對帳同路徑；official_news）
  news fetch             同步官方網站消息（--full 強制全量對帳、--delay、--json；第一次整頁全量、之後增量、每 7 天自動 diff 全量對帳）
  news status            官方消息狀態（篇數、分類、上次同步／全量、水位）
  news list              官方消息列表（--category 分類、--q 關鍵字、--since 日期、--limit N、--page N、--json）
  news get <id>          單篇官方消息全文（--json）
  official fetch         抓取官方 gameAsset 資料並匯入（--source URL|DIR、--out DIR、--import=false、--version、--version-key、--all、--force）
  official list          列出官方表狀態與版本
  official show <表> [id] 檢視官方原始列（--limit N、--fields a,b、--raw、--json）
  official status        官方資料新鮮度、失敗／落後表與最近比對
  official diff          立即比對官方與 wiki（--run N 看歷史、--history、--severity error|info）
  official floors        地板劇情腳本線（status；fetch 抓取並解密 floorindex＋增量腳本、show <floorId> 檢視）
  official preview       官方波次資料線（status；fetch 逐關抓 v2/floor/preview、show <floorId> 檢視；需 TOS_OFFICIAL_GAME_*／DEVICE_KEY／UNIQUE_KEY）
  official adjustments   關卡調整偵測紀錄（官方在版本號不變時臨時改關卡；--floor N、--since 720h、--json）
  official api <path>    以裝置帳號對任意遊戲 API 端點送一次請求（除錯／端點探索；--floor N 附 floorId）
  official version       版本新鮮度：設定版本 vs 商店最新（--check 立即抓商店頁比對）
  official keys          版本金鑰驗證套用（status 檢視來源；apply --candidates FILE 驗證 tos-keys 抽出的候選並套用 official_config；--force）
  cron                   長駐排程器：每 2 小時維基增量、每日 04:30 完整刷新、每日 00:05＋05:15 官方更新、每日 10:30／16:30／22:30 波次預覽掃描（關卡調整偵測 → Discord webhook）、每日 22:00／00:00 起每 5 分鐘活動樓層快掃（新開活動關即時更新）、整日每 5 分鐘彙整串快掃（通關隊長彙整回文即時更新）、每 5 分鐘極限通關彙整快掃（重抓有新回文／逾 24 小時的彙整串試算表）、官方網站消息依發佈時段同步（official_news：週四 17:05、週五 18:05／18:35／19:05、週一 09:55／11:50／12:05／13:05、平日 10:05／15:05、每日 21:05；每週 25 次）、每日 06:30 巴哈 canary＋版本檢查（改版時自動從 APK 抽取金鑰；失敗／改版 → Discord webhook）、開機補跑；排程工作以行程內佇列依序執行（同時觸發會排隊，不撞鎖略過）

全域環境變數：
  TOS_DB     資料庫路徑（預設 data/tos.db，可用 --db 覆寫）
  TOS_IMG_DIR 圖卡輸出目錄（預設 assets/generated）
  TOS_CONFIG_DIR 設定目錄（預設 %AppData%\\tos-auto；健檢登入狀態存於此）
  TOS_CHECKUP_AUTH 活動驗證碼（僅 checkup login；未設時由 stdin 讀取）
  TOS_DISCORD_WEBHOOK cron 用告警 webhook 網址（選用；未設時只寫日誌）

資料來源：神魔之塔繁體中文維基（tos.fandom.com/zh）；
社群文章與術語來自巴哈姆特神魔之塔哈啦板（手機版，bsn=23805）；
官方遊戲資料（gameAsset，第二來源；解密內容僅本機保存）；
官方網站消息來自神魔之塔官網（towerofsaviors.com，WordPress.com 公開 REST API 同步；著作權屬官方）。`)
}

// ───────────────────────── 共用工具 ─────────────────────────

// newFlagSet 建立子命令旗標集（含 --db 與 --json）。
func newFlagSet(name string) (*flag.FlagSet, *string, *bool) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	dbPath := fs.String("db", "", "SQLite 資料庫路徑（預設 data/tos.db 或環境變數 TOS_DB）")
	jsonOut := fs.Bool("json", false, "以 JSON 輸出")
	return fs, dbPath, jsonOut
}

// parseFlags 允許旗標與位置參數交錯（例如 card 莫莉 --json）。
func parseFlags(fs *flag.FlagSet, args []string) error {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			name := strings.TrimLeft(a, "-")
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				name = name[:eq]
				continue
			}
			if f := fs.Lookup(name); f != nil {
				if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !bf.IsBoolFlag() {
					if i+1 < len(args) {
						i++
						flags = append(flags, args[i])
					}
				}
			}
		} else {
			positional = append(positional, a)
		}
	}
	return fs.Parse(append(flags, positional...))
}

// openAPI 依 --db / TOS_DB / 預設路徑開啟資料庫。
func openAPI(path string) (*toolapi.API, error) {
	if path == "" {
		path = os.Getenv("TOS_DB")
	}
	if path == "" {
		path = filepath.Join("data", "tos.db")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("找不到資料庫 %s（請先執行 tos-scraper 建立，或以上 --db / TOS_DB 指定）", path)
	}
	d, err := db.OpenQuery(path)
	if err != nil {
		return nil, err
	}
	api := toolapi.New(d)
	api.Portrait = toolapi.WikiPortrait()
	api.SkillIcon = toolapi.OfficialSkillIcon(d)
	return api, nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func kindLabel(kind string) string {
	switch kind {
	case "active":
		return "主動技"
	case "leader":
		return "隊長技"
	case "combo":
		return "組合技"
	case "enemy":
		return "敵人技能"
	case "team":
		return "隊伍技能"
	case "dragoncore":
		return "龍刻技能"
	default:
		return kind
	}
}

// cdLabel 依 CD/EP 顯示技能消耗。
func cdLabel(maxCD, minCD, maxEP, minEP int) string {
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

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "；")
	return strings.TrimSpace(s)
}

func joinArgs(args []string) string { return strings.TrimSpace(strings.Join(args, " ")) }

// ───────────────────────── search ─────────────────────────

func cmdSearch(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("search")
	kind := fs.String("kind", "", "限制類型：card|skill|stage|chronon|dragonware")
	attr := fs.String("attr", "", "屬性（水/火/木/光/暗/無）")
	race := fs.String("race", "", "種族（人類/獸類/妖精類/龍類/神族/魔族/機械族…）")
	minStar := fs.Int("min-star", 0, "最低星數（僅卡片）")
	maxStar := fs.Int("max-star", 0, "最高星數（僅卡片）")
	maxCost := fs.Int("max-cost", 0, "最大隊伍空間（僅卡片）")
	limit := fs.Int("limit", 15, "結果數量上限（≤100）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	q := joinArgs(fs.Args())
	if q == "" && *attr == "" && *race == "" && *minStar == 0 && *maxStar == 0 && *maxCost == 0 {
		return fmt.Errorf("請提供查詢字串或過濾條件（例：tos-tool search 減傷 --attr 水）")
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	hits, err := api.Search(db.SearchOptions{
		Query: q, Kind: *kind, Attr: *attr, Race: *race,
		MinStar: *minStar, MaxStar: *maxStar, MaxCost: *maxCost, Limit: *limit,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(hits)
	}
	if len(hits) == 0 {
		fmt.Println("（無結果）可嘗試更短的關鍵字，或以 counters / enemy 查詢敵技。")
		return nil
	}
	for _, h := range hits {
		fmt.Println(formatHit(h))
	}
	return nil
}

func formatHit(h db.Hit) string {
	switch h.Kind {
	case "card":
		return fmt.Sprintf("【卡片】#%d %s（%s/%s %d★ 空間%d）%s",
			h.ID, h.Name, dash(h.Attr), dash(h.Race), h.Star, h.Cost, prefixIf(h.Extra, "｜"))
	case "skill":
		return fmt.Sprintf("【%s】%s%s — %s", kindLabel(h.Category), h.Name, familySuffix(h.Family), h.Extra)
	case "stage":
		return fmt.Sprintf("【關卡】%s（%s）%s", h.Name, dash(h.Category), prefixIf(h.Extra, "｜"))
	case "chronon":
		return fmt.Sprintf("【時光牌】#%d %s（%d★）%s", h.ID, h.Name, h.Star, prefixIf(h.Extra, "｜"))
	case "dragoncore":
		return fmt.Sprintf("【%s】%s（%d★ #%d）%s", dash(h.Category), h.Name, h.Star, h.ID, prefixIf(h.Extra, "｜"))
	}
	return h.Name
}

func prefixIf(s, prefix string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return prefix + s
}

// familySuffix 以「 [家族]」形式附加技能家族（空值不輸出）。
func familySuffix(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return " [" + s + "]"
}

// ───────────────────────── card ─────────────────────────

func cmdCard(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("card")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ident := joinArgs(fs.Args())
	if ident == "" {
		return fmt.Errorf("請提供卡片編號、名稱或別名（例：tos-tool card 莫莉）")
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	v, err := api.Card(ident)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(v)
	}
	c := v.Card
	var b strings.Builder
	fmt.Fprintf(&b, "#%d %s\n", c.ID, c.Name)
	fmt.Fprintf(&b, "屬性/種族：%s / %s　稀有度：%d★　空間：%d　滿等：%d\n",
		dash(c.Attr), dash(c.Race), c.Star, c.Cost, c.MaxLevel)
	if c.HPMax > 0 || c.ATKMax > 0 || c.RECMax > 0 {
		fmt.Fprintf(&b, "滿等三圍：HP %d / ATK %d / REC %d\n", c.HPMax, c.ATKMax, c.RECMax)
	}
	if c.Series != "" {
		fmt.Fprintf(&b, "系列：%s\n", c.Series)
	}
	if v.ActiveSkill != nil {
		fmt.Fprintf(&b, "主動技：%s", v.ActiveSkill.Name)
		if cd := cdLabel(v.ActiveSkill.MaxCD, v.ActiveSkill.MinCD, v.ActiveSkill.MaxEP, v.ActiveSkill.MinEP); cd != "" {
			fmt.Fprintf(&b, "（%s）", cd)
		}
		b.WriteString("\n  ")
		b.WriteString(oneLine(v.ActiveSkill.Effect))
		b.WriteString("\n")
	}
	if v.ActiveSkill2 != nil {
		fmt.Fprintf(&b, "主動技2：%s", v.ActiveSkill2.Name)
		if cd := cdLabel(v.ActiveSkill2.MaxCD, v.ActiveSkill2.MinCD, v.ActiveSkill2.MaxEP, v.ActiveSkill2.MinEP); cd != "" {
			fmt.Fprintf(&b, "（%s）", cd)
		}
		b.WriteString("\n  ")
		b.WriteString(oneLine(v.ActiveSkill2.Effect))
		b.WriteString("\n")
	}
	if v.LeaderSkill != nil {
		fmt.Fprintf(&b, "隊長技：%s\n  %s\n", v.LeaderSkill.Name, oneLine(v.LeaderSkill.Effect))
	}
	if len(v.TagNames) > 0 {
		fmt.Fprintf(&b, "功能標籤：%s\n", strings.Join(v.TagNames, "、"))
	}
	if c.EvoTo > 0 {
		fmt.Fprintf(&b, "進化：→ #%d\n", c.EvoTo)
	}
	if c.EvoFrom > 0 {
		fmt.Fprintf(&b, "由 #%d 進化而來\n", c.EvoFrom)
	}
	if c.TransformTo > 0 {
		fmt.Fprintf(&b, "變身：→ #%d\n", c.TransformTo)
	}
	if c.MergeTo > 0 {
		fmt.Fprintf(&b, "合體：→ #%d\n", c.MergeTo)
	}
	if c.Source != "" {
		fmt.Fprintf(&b, "取得：%s\n", oneLine(c.Source))
	}
	if c.EnemySkill != "" {
		fmt.Fprintf(&b, "（作為敵人：技能「%s」CD %d 防 %d）\n", c.EnemySkill, c.EnemyCD, c.EnemyDef)
	}
	if v.MatchedBy == "fuzzy" {
		fmt.Fprintf(&b, "（以模糊比對命中：%q）\n", ident)
	}
	if len(v.TeamSkills) > 0 {
		fmt.Fprintf(&b, "隊伍技：%d 條（可用 team-skill %d 查看）\n", len(v.TeamSkills), c.ID)
	}
	if len(v.Variants) > 0 {
		var vars []string
		for _, vc := range v.Variants {
			vars = append(vars, fmt.Sprintf("#%d %s(%d★)", vc.ID, vc.Name, vc.Star))
		}
		fmt.Fprintf(&b, "同角色變體：%s\n", strings.Join(vars, "、"))
	}
	if len(v.TransformedSkills) > 0 {
		var tsNames []string
		for _, sk := range v.TransformedSkills {
			tsNames = append(tsNames, fmt.Sprintf("[%s] %s — %s", kindLabel(sk.Kind), sk.Name, oneLine(sk.Effect)))
		}
		fmt.Fprintf(&b, "變身後技能：\n  %s\n", strings.Join(tsNames, "\n  "))
	}
	if v.Synergy != nil {
		if len(v.Synergy.SwitchForms) > 0 {
			var sfs []string
			for _, sf := range v.Synergy.SwitchForms {
				sfs = append(sfs, fmt.Sprintf("#%d %s(%s/%s)", sf.ID, sf.Name, dash(sf.Attr), dash(sf.Race)))
			}
			fmt.Fprintf(&b, "形態切換：%s\n", strings.Join(sfs, "、"))
		}
		if len(v.Synergy.BondingPartners) > 0 {
			var bps []string
			for _, bp := range v.Synergy.BondingPartners {
				nm := bp.CardName
				if nm == "" {
					nm = fmt.Sprintf("#%d", bp.CardID)
				} else {
					nm = fmt.Sprintf("#%d %s", bp.CardID, nm)
				}
				bps = append(bps, nm)
			}
			fmt.Fprintf(&b, "羈絆搭檔：%s\n", strings.Join(bps, "、"))
		}
	}
	if len(v.Dragonware) > 0 {
		fmt.Fprintf(&b, "推薦／專屬龍刻：\n")
		for _, dw := range v.Dragonware {
			fmt.Fprintf(&b, "  - %s\n", dw.Summary())
		}
	} else if v.Synergy != nil && len(v.Synergy.PreferredDragonware) > 0 {
		fmt.Fprintf(&b, "推薦龍刻數：%d 個（# %d…）\n", len(v.Synergy.PreferredDragonware), v.Synergy.PreferredDragonware[0].FeverID)
	}
	if len(v.TimeCards) > 0 {
		var tcs []string
		for _, tc := range v.TimeCards {
			tcs = append(tcs, fmt.Sprintf("%s(%d★)", tc.Name, tc.Star))
		}
		fmt.Fprintf(&b, "適配時光牌：%s\n", strings.Join(tcs, "、"))
	}
	fmt.Print(b.String())
	return nil
}

// ───────────────────────── skill ─────────────────────────

func cmdSkill(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("skill")
	kind := fs.String("kind", "", "技能類型：active|leader|enemy|team|dragoncore")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	name := joinArgs(fs.Args())
	if name == "" {
		return fmt.Errorf("請提供技能名稱（例：tos-tool skill 首消水符石盾）")
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	v, err := api.Skill(name, *kind)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(v)
	}
	s := v.Skill
	var b strings.Builder
	fmt.Fprintf(&b, "【%s】%s\n", kindLabel(s.Kind), s.Name)
	if s.Family != "" {
		fmt.Fprintf(&b, "家族：%s\n", s.Family)
	}
	if cd := cdLabel(s.MaxCD, s.MinCD, s.MaxEP, s.MinEP); cd != "" {
		fmt.Fprintf(&b, "%s\n", cd)
	}
	if s.Effect != "" {
		fmt.Fprintf(&b, "效果：%s\n", oneLine(s.Effect))
	}
	if s.Detail != "" {
		fmt.Fprintf(&b, "詳細：%s\n", oneLine(s.Detail))
	}
	if len(v.TagNames) > 0 {
		fmt.Fprintf(&b, "標籤：%s\n", strings.Join(v.TagNames, "、"))
	}
	if len(v.Owners) > 0 {
		var names []string
		for _, o := range v.Owners {
			names = append(names, fmt.Sprintf("#%d %s", o.ID, o.Name))
		}
		fmt.Fprintf(&b, "持有卡片：%s\n", strings.Join(names, "、"))
	}
	fmt.Print(b.String())
	return nil
}

// ───────────────────────── enemy / families ─────────────────────────

func cmdEnemy(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("enemy")
	family := fs.String("family", "", "敵技家族（如 屬性符石盾）")
	limit := fs.Int("limit", 20, "結果數量上限")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	q := joinArgs(fs.Args())
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	skills, err := api.EnemySkills(q, *family, *limit)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(skills)
	}
	if len(skills) == 0 {
		fmt.Println("（無結果）可先以 tos-tool families 查看家族清單。")
		return nil
	}
	for _, s := range skills {
		fmt.Printf("- %s%s：%s\n", s.Name, familySuffix(s.Family), oneLine(s.Effect))
	}
	return nil
}

func cmdFamilies(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("families")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	fams, err := api.Families()
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(fams)
	}
	for _, f := range fams {
		fmt.Printf("%s（%d）\n", f.Family, f.Count)
	}
	return nil
}

// ───────────────────────── stage / stages ─────────────────────────

func cmdStage(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("stage")
	limit := fs.Int("limit", 10, "同名/模糊命中上限")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ident := joinArgs(fs.Args())
	if ident == "" {
		return fmt.Errorf("請提供關卡名稱或頁面名（例：tos-tool stage 誓言的重量）")
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	stages, err := api.Stage(ident, *limit)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(stages)
	}
	for i, sv := range stages {
		if i > 0 {
			fmt.Println(strings.Repeat("─", 40))
		}
		printStage(sv)
	}
	return nil
}

func printStage(sv toolapi.StageView) {
	st := sv.Stage
	fmt.Printf("關卡：%s（%s）\n", st.Name, dash(st.Category))
	fmt.Printf("頁面：%s　體力：%d　層數：%d", st.Page, st.Stamina, st.Battles)
	if st.Exp > 0 {
		fmt.Printf("　經驗：%d", st.Exp)
	}
	fmt.Println()
	if st.Series != "" {
		fmt.Printf("系列：%s\n", st.Series)
	}
	if st.LimitText != "" {
		fmt.Printf("限制：%s\n", oneLine(st.LimitText))
	}
	if len(sv.SceneSkills) > 0 {
		for _, sc := range sv.SceneSkills {
			fmt.Printf("場景技：%s — %s\n", sc.Name, oneLine(sc.Effect))
		}
	}
	if sv.Briefing != nil && len(sv.Briefing.Gimmicks) > 0 {
		fmt.Printf("機制總覽：%s\n", strings.Join(sv.Briefing.Gimmicks, "、"))
	}
	for _, w := range sv.Waves {
		var b strings.Builder
		fmt.Fprintf(&b, "W%d %s", w.Idx, dash(w.EnemyName))
		if w.CardID > 0 {
			fmt.Fprintf(&b, "（#%d %s）", w.CardID, dash(w.CardAttr))
		}
		if w.HP != "" {
			fmt.Fprintf(&b, " HP=%s", w.HP)
		}
		if w.Damage != "" {
			fmt.Fprintf(&b, " ATK=%s", w.Damage)
		}
		if w.Def != "" {
			fmt.Fprintf(&b, " DEF=%s", w.Def)
		}
		if w.CD != "" {
			fmt.Fprintf(&b, " CD=%s", w.CD)
		}
		if len(w.Flags) > 0 {
			fmt.Fprintf(&b, " [%s]", strings.Join(w.Flags, ","))
		}
		fmt.Println(b.String())
		for _, s := range w.Skills {
			if s.Effect != "" {
				fmt.Printf("    敵技：%s — %s\n", s.Name, oneLine(s.Effect))
			} else {
				fmt.Printf("    敵技：%s\n", s.Name)
			}
		}
	}
}

func cmdStages(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("stages")
	category := fs.String("category", "", "關卡分類（地獄級/夢魘級/雙周/公會任務…可為子字串）")
	since := fs.String("since", "", "只列出此時點後更新者（RFC3339，如 2026-12-01T00:00:00Z）")
	limit := fs.Int("limit", 30, "結果數量上限")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	stages, err := api.Stages(*category, *since, *limit)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(stages)
	}
	if len(stages) == 0 {
		fmt.Println("（無結果）")
		return nil
	}
	for _, st := range stages {
		fmt.Printf("%s｜%s｜%d波｜%s", dash(st.Category), st.Name, st.Battles, st.Page)
		if st.Series != "" {
			fmt.Printf("｜%s", st.Series)
		}
		fmt.Println()
	}
	return nil
}

// ───────────────────────── tag / tags / counters ─────────────────────────

func cmdTag(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("tag")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	q := joinArgs(fs.Args())
	if q == "" {
		return fmt.Errorf("請提供標籤名稱（例：tos-tool tag 固定版面）")
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	td, err := api.Tag(q)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(td)
	}
	t := td.Tag
	fmt.Printf("標籤：%s（%s）\n", t.Name, t.Slug)
	fmt.Printf("類型：%s", kindLabel(t.Kind))
	if t.Family != "" {
		fmt.Printf("　家族：%s", t.Family)
	}
	fmt.Println()
	if t.Description != "" {
		fmt.Printf("說明：%s\n", t.Description)
	}
	for _, c := range t.Counters {
		if c.Type == "strategy" {
			fmt.Printf("策略：%s\n", c.Value)
		} else if c.Note != "" {
			fmt.Printf("對策（%s）：%s\n", c.Value, c.Note)
		} else {
			fmt.Printf("對策（%s）\n", c.Value)
		}
	}
	if len(td.Cards) > 0 {
		var names []string
		for _, c := range td.Cards {
			names = append(names, fmt.Sprintf("#%d %s", c.ID, c.Name))
		}
		fmt.Printf("持有此標籤的卡片：%s\n", strings.Join(names, "、"))
	}
	if len(td.Skills) > 0 {
		var names []string
		for _, s := range td.Skills {
			names = append(names, s.Name)
		}
		fmt.Printf("持有此標籤的技能：%s\n", strings.Join(names, "、"))
	}
	return nil
}

func cmdTags(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("tags")
	kind := fs.String("kind", "", "類型：card|enemy|leader|team")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	tags, err := api.Tags(*kind)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(tags)
	}
	for _, t := range tags {
		fmt.Printf("[%s] %s（%s）", kindLabel(t.Kind), t.Name, t.Slug)
		if t.Description != "" {
			fmt.Printf(" — %s", t.Description)
		}
		fmt.Println()
	}
	return nil
}

func cmdCounters(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("counters")
	limit := fs.Int("limit", 10, "命中上限")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	q := joinArgs(fs.Args())
	if q == "" {
		return fmt.Errorf("請提供敵技名稱或家族（例：tos-tool counters 首消水符石盾）")
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	cv, err := api.Counters(q, *limit)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(cv)
	}
	if len(cv.Matches) == 0 && len(cv.TeamSkills) == 0 && len(cv.TimeCards) == 0 && len(cv.Dragonware) == 0 {
		fmt.Println("（找不到對應的敵技家族；可先用 tos-tool enemy 或 families 查詢）")
		return nil
	}
	for _, m := range cv.Matches {
		fmt.Printf("◆ %s", m.Tag.Name)
		if m.Tag.Family != "" && m.Tag.Family != m.Tag.Name {
			fmt.Printf("（家族：%s）", m.Tag.Family)
		}
		fmt.Println()
		if m.Tag.Description != "" {
			fmt.Printf("  機制：%s\n", m.Tag.Description)
		}
		for _, c := range m.Tag.Counters {
			switch c.Type {
			case "card_tag":
				fmt.Printf("  硬解（卡片標籤 %s）：%s\n", c.Value, dash(c.Note))
				for _, card := range m.CounterCards[c.Value] {
					fmt.Printf("    - #%d %s（%s/%s %d★）\n", card.ID, card.Name, dash(card.Attr), dash(card.Race), card.Star)
				}
			case "strategy":
				fmt.Printf("  軟解：%s\n", c.Value)
			}
		}
		for _, ts := range m.TeamSkillCounters {
			fmt.Printf("  隊伍技解盾：#%d %s（條件：%s）— %s\n", ts.CardID, ts.CardName, dash(ts.Activate), oneLine(ts.Description))
		}
		for _, tc := range m.TimeCardCounters {
			fmt.Printf("  時光牌對策：%s — %s\n", tc.Name, tc.Summary())
		}
		for _, dw := range m.DragonwareCounters {
			fmt.Printf("  龍刻對策：%s\n", dw.Summary())
		}
		if len(m.EnemySkills) > 0 {
			var names []string
			for _, s := range m.EnemySkills {
				names = append(names, s.Name)
			}
			fmt.Printf("  家族成員：%s\n", strings.Join(names, "、"))
		}
	}
	if len(cv.Matches) == 0 {
		for _, ts := range cv.TeamSkills {
			fmt.Printf("隊伍技對策：#%d %s（條件：%s）— %s\n", ts.CardID, ts.CardName, dash(ts.Activate), oneLine(ts.Description))
		}
		for _, tc := range cv.TimeCards {
			fmt.Printf("時光牌對策：%s — %s\n", tc.Name, tc.Summary())
		}
		for _, dw := range cv.Dragonware {
			fmt.Printf("龍刻對策：%s\n", dw.Summary())
		}
	}
	return nil
}

// ───────────────────────── stats / mcp ─────────────────────────

func cmdStats(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("stats")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	stats, err := api.Stats()
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(stats)
	}
	fmt.Printf("資料庫：%v（%d bytes）\n", stats["db_path"], stats["db_size_bytes"])
	fmt.Printf("卡片：%v　技能：%v　關卡：%v　波次：%v　標籤：%v\n",
		stats["cards"], stats["skills"], stats["stages"], stats["waves"], stats["tags"])
	if byKind, ok := stats["skills_by_kind"].(map[string]int64); ok && len(byKind) > 0 {
		keys := make([]string, 0, len(byKind))
		for k := range byKind {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s=%d", kindLabel(k), byKind[k]))
		}
		fmt.Printf("技能分佈：%s\n", strings.Join(parts, "，"))
	}
	if cov, ok := stats["enemy_family_coverage"].(map[string]any); ok {
		if pct, ok := cov["pct"].(float64); ok {
			fmt.Printf("敵技家族覆蓋：%v/%v（%.1f%%）\n", cov["tagged"], cov["total"], pct)
		}
	}
	if meta, ok := stats["meta"].(map[string]string); ok && len(meta) > 0 {
		for _, k := range []string{"scrape_full_at", "scrape_inc_at", "schema_version", "official_version", "official_imported_at"} {
			if v, ok := meta[k]; ok {
				fmt.Printf("%s：%s\n", k, v)
			}
		}
	}
	return nil
}

func cmdMCP(args []string) error {
	fs, dbPath, _ := newFlagSet("mcp")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	// 以可寫模式開啟：tos_remember 需要寫入 agent_notes，且啟動時補上 schema 遷移。
	d, err := openAPIWrite(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	api := toolapi.New(d)
	api.Portrait = toolapi.WikiPortrait()
	api.SkillIcon = toolapi.OfficialSkillIcon(d)
	server := &mcp.Server{
		Name:         "tos-copilot",
		Version:      version.Version,
		Instructions: mcpInstructions,
		Tools:        mcpTools(api),
		Logf: func(format string, a ...any) {
			fmt.Fprintf(os.Stderr, format+"\n", a...)
		},
	}
	serveErr := server.Serve(os.Stdin, os.Stdout)
	// stdio client 斷線／stdin EOF 時取消並等待背景刷新子行程，之後才關閉 DB。
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	_ = refreshMCPShutdown(shutdownCtx)
	cancel()
	return serveErr
}
