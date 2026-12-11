package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/checkup"
	"github.com/Miku0139oao/tos-auto/internal/db"
)

// cmdCheckup 處理神魔健檢中心：登入、匯入背包、常用隊長與個人化排行。
func cmdCheckup(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：tos-tool checkup login|logout|status|import|show|popular|rank ...")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "login":
		return cmdCheckupLogin(rest)
	case "logout":
		return cmdCheckupLogout(rest)
	case "status":
		return cmdCheckupStatus(rest)
	case "import":
		return cmdCheckupImport(rest)
	case "show":
		return cmdCheckupShow(rest)
	case "popular":
		return cmdCheckupPopular(rest)
	case "rank":
		return cmdCheckupRank(rest)
	default:
		return fmt.Errorf("未知 checkup 子命令：%s（可用 login / logout / status / import / show / popular / rank）", sub)
	}
}

// ───────────────────────── 登入狀態 ─────────────────────────

func cmdCheckupLogin(args []string) error {
	fs, _, jsonOut := newFlagSet("checkup login")
	uid := fs.Int64("uid", 0, "神魔 UID")
	note := fs.String("note", "", "登入狀態註記（可省略）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *uid <= 0 {
		return fmt.Errorf("請以 --uid 指定神魔 UID")
	}
	auth, err := readCheckupAuth()
	if err != nil {
		return err
	}
	client := checkup.NewClient()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := client.Login(ctx, *uid, auth)
	if err != nil {
		return fmt.Errorf("登入失敗（活動驗證碼可能已過期或無效，請在遊戲內確認）：%w", err)
	}
	session := &checkup.Session{UID: *uid, Token: res.Token, Note: *note}
	if err := checkup.SaveSession(session); err != nil {
		return fmt.Errorf("保存登入狀態: %w", err)
	}
	path, _ := checkup.SessionPath()
	if *jsonOut {
		return printJSON(map[string]any{"ok": true, "uid": *uid, "session_path": path})
	}
	fmt.Printf("登入成功：UID %d\n", *uid)
	fmt.Printf("登入狀態已保存於 %s（僅本機，Unix 權限 0600；token 不會寫入資料庫）\n", path)
	fmt.Println("接著執行：tos-tool checkup import")
	return nil
}

// readCheckupAuth 取得活動驗證碼：TOS_CHECKUP_AUTH 環境變數優先，否則由 stdin 讀取。
// 驗證碼只在遊戲內顯示，且不寫入任何檔案或命令列參數（避免留在 shell history）。
func readCheckupAuth() (string, error) {
	if v := strings.TrimSpace(os.Getenv("TOS_CHECKUP_AUTH")); v != "" {
		return v, nil
	}
	fmt.Fprint(os.Stderr, "請輸入遊戲內「活動驗證碼」（設定 → 其他 → 遊戲公告，左上角）：")
	r := bufio.NewReader(os.Stdin)
	line, err := r.ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		return "", fmt.Errorf("讀取驗證碼: %w", err)
	}
	auth := strings.TrimSpace(line)
	if auth == "" {
		return "", fmt.Errorf("未輸入活動驗證碼")
	}
	return auth, nil
}

func cmdCheckupLogout(args []string) error {
	fs, _, jsonOut := newFlagSet("checkup logout")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	path, _ := checkup.SessionPath()
	if err := checkup.ClearSession(); err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(map[string]any{"ok": true, "session_path": path})
	}
	fmt.Printf("已登出（刪除 %s）。資料庫中的背包快照仍保留。\n", path)
	return nil
}

// loadCheckupClient 讀取已保存的登入狀態並建立客戶端。
func loadCheckupClient() (*checkup.Client, *checkup.Session, error) {
	s, err := checkup.LoadSession()
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("尚未登入，請先執行：tos-tool checkup login --uid <UID>")
		}
		return nil, nil, fmt.Errorf("讀取登入狀態: %w", err)
	}
	c := checkup.NewClient()
	c.Token, c.UID = s.Token, s.UID
	return c, s, nil
}

// newCheckupPopularClient 建立匿名客戶端：popular 端點不需要登入，
// 刻意不帶既有 token，避免過期 token 讓匿名查詢失敗。
func newCheckupPopularClient() *checkup.Client {
	return checkup.NewClient()
}

// withCheckupRefresh 在 token 失效時自動以 /newTokenAuth 換發一次。
func withCheckupRefresh[T any](ctx context.Context, c *checkup.Client, s *checkup.Session, fn func() (T, error)) (T, error) {
	v, err := fn()
	if err == nil || !checkup.IsAuthError(err) || s == nil || s.Token == "" {
		return v, err
	}
	nr, rerr := c.NewTokenAuth(ctx, s.Token)
	if rerr != nil || nr.Token == "" {
		var zero T
		return zero, fmt.Errorf("登入已失效且無法自動換發（%v），請重新執行 tos-tool checkup login", err)
	}
	s.Token = nr.Token
	if nr.UID > 0 {
		s.UID = nr.UID
	}
	s.SavedAt = ""
	if serr := checkup.SaveSession(s); serr == nil {
		c.Token, c.UID = s.Token, s.UID
		return fn()
	}
	return v, err
}

func cmdCheckupStatus(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("checkup status")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	path, _ := checkup.SessionPath()
	out := map[string]any{"session_path": path, "logged_in": false}
	if s, err := checkup.LoadSession(); err == nil {
		out["logged_in"] = true
		out["uid"] = s.UID
		out["saved_at"] = s.SavedAt
		if s.Note != "" {
			out["note"] = s.Note
		}
	}
	if api, err := openAPI(*dbPath); err == nil {
		defer api.DB.Close()
		if uid, ok := out["uid"]; ok {
			if prof, err := api.DB.CheckupProfile(uid.(int64)); err == nil {
				levelMax := 0
				for _, c := range prof.Cards {
					if c.LevelMax {
						levelMax++
					}
				}
				out["profile"] = map[string]any{
					"uid": prof.Player.UID, "nickname": prof.Player.Nickname,
					"cards": len(prof.Cards), "level_max": levelMax,
					"cards_updated_at": prof.Player.CardsUpdatedAt,
					"fetched_at":       prof.Player.FetchedAt,
				}
			}
		}
	}
	if *jsonOut {
		return printJSON(out)
	}
	if logged, _ := out["logged_in"].(bool); !logged {
		fmt.Println("尚未登入（先執行 tos-tool checkup login --uid <UID>）")
		fmt.Printf("登入狀態檔：%s\n", path)
		return nil
	}
	fmt.Printf("已登入：UID %v（%s 保存）\n", out["uid"], dash(fmt.Sprint(out["saved_at"])))
	if note, _ := out["note"].(string); note != "" {
		fmt.Printf("註記：%s\n", note)
	}
	if prof, ok := out["profile"].(map[string]any); ok {
		fmt.Printf("背包快照：%v 張卡（滿等 %v），資料更新 %v，匯入於 %v\n",
			prof["cards"], prof["level_max"], dash(fmt.Sprint(prof["cards_updated_at"])), dash(fmt.Sprint(prof["fetched_at"])))
		if nick, _ := prof["nickname"].(string); nick != "" {
			fmt.Printf("顯示名稱：%s\n", nick)
		}
	} else {
		fmt.Println("背包尚未匯入（執行 tos-tool checkup import）")
	}
	return nil
}

// ───────────────────────── 匯入 ─────────────────────────

func cmdCheckupImport(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("checkup import")
	target := fs.Int64("uid", 0, "要匯入的 UID（預設登入帳號）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	client, session, err := loadCheckupClient()
	if err != nil {
		return err
	}
	d, err := openAPIWrite(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	im := &checkup.Importer{DB: d, Client: client}
	summary, err := withCheckupRefresh(ctx, client, session, func() (*checkup.ImportSummary, error) {
		return im.Import(ctx, *target)
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(summary)
	}
	nick := summary.Nickname
	if nick == "" {
		nick = "（未提供顯示名稱）"
	}
	fmt.Printf("匯入完成：UID %d %s\n", summary.UID, nick)
	fmt.Printf("背包：%d 張 · %d 種（滿等 %d 種；副本逐份保存）\n",
		summary.Copies, summary.UniqueCards, summary.LevelMax)
	fmt.Printf("遊戲內資料更新：%s\n", dash(summary.CardsUpdatedAt))
	return nil
}

// ───────────────────────── 背包 ─────────────────────────

func cmdCheckupShow(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("checkup show")
	uidFlag := fs.Int64("uid", 0, "玩家 UID（預設登入帳號）")
	limit := fs.Int("limit", 40, "顯示筆數")
	all := fs.Bool("all", false, "顯示全部卡片")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	uid, err := resolveCheckupUID(uidFlag)
	if err != nil {
		return err
	}
	prof, err := api.DB.CheckupProfile(uid)
	if err != nil {
		return fmt.Errorf("找不到 UID %d 的背包快照（先執行 tos-tool checkup import）: %w", uid, err)
	}
	cards := prof.Cards
	sort.SliceStable(cards, func(i, j int) bool {
		if cards[i].Star != cards[j].Star {
			return cards[i].Star > cards[j].Star
		}
		return cards[i].CardID > cards[j].CardID
	})
	levelMax := 0
	for _, c := range cards {
		if c.LevelMax {
			levelMax++
		}
	}
	n := len(cards)
	if !*all && *limit > 0 && n > *limit {
		n = *limit
	}
	if *jsonOut {
		return printJSON(map[string]any{
			"player": prof.Player, "card_count": len(cards), "copy_count": prof.Copies,
			"level_max": levelMax, "cards": cards[:n],
		})
	}
	fmt.Printf("UID %d %s：%d 張 · %d 種（滿等 %d 種）\n", prof.Player.UID, dash(prof.Player.Nickname), prof.Copies, len(cards), levelMax)
	if n < len(cards) {
		fmt.Printf("（顯示前 %d 張；--all 顯示全部）\n", n)
	}
	for _, c := range cards[:n] {
		name := c.Name
		if name == "" {
			name = "（資料庫無此卡）"
		}
		flag := ""
		if c.LevelMax {
			flag = "・滿等"
		}
		fmt.Printf("#%d %s（%s／%s %d★）LV %d/%d・SLv %d・昇華 %d%s\n",
			c.CardID, name, dash(c.Attr), dash(c.Race), c.Star, c.Level, c.MaxLevel, c.SkillLevel, c.EnhanceLevel, flag)
	}
	return nil
}

// resolveCheckupUID 決定要操作的 UID：旗標優先，其次登入狀態。
func resolveCheckupUID(flagUID *int64) (int64, error) {
	if *flagUID > 0 {
		return *flagUID, nil
	}
	s, err := checkup.LoadSession()
	if err != nil {
		return 0, fmt.Errorf("未指定 --uid 且沒有登入狀態（先執行 tos-tool checkup login --uid <UID>）")
	}
	return s.UID, nil
}

// ───────────────────────── 常用隊長／建議組合 ─────────────────────────

func cmdCheckupPopular(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：tos-tool checkup popular leaders|members|floors|teams ...")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "leaders":
		return cmdCheckupPopularLeaders(rest)
	case "members":
		return cmdCheckupPopularMembers(rest)
	case "floors":
		return cmdCheckupPopularFloors(rest)
	case "teams":
		return cmdCheckupPopularTeams(rest)
	default:
		return fmt.Errorf("未知 popular 子命令：%s（可用 leaders / members / floors / teams）", sub)
	}
}

func cmdCheckupPopularLeaders(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("checkup popular leaders")
	limit := fs.Int("limit", 30, "顯示筆數")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	client := newCheckupPopularClient()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	leaders, err := withCheckupRefresh(ctx, client, nil, func() ([]checkup.PopularLeader, error) {
		return client.PopularLeaders(ctx)
	})
	if err != nil {
		return err
	}
	// API 的 count 欄位其實是名次（1＝最常用），由小到大排序。
	sort.SliceStable(leaders, func(i, j int) bool { return leaders[i].Rank < leaders[j].Rank })
	n := len(leaders)
	if *limit > 0 && n > *limit {
		n = *limit
	}
	leaders = leaders[:n]
	ids := make([]int64, len(leaders))
	for i, l := range leaders {
		ids[i] = l.CardID
	}
	names, _ := api.DB.CardsByIDs(ids)
	if *jsonOut {
		return printJSON(map[string]any{"popular_leaders": leaders})
	}
	fmt.Println("健檢中心常用隊長排行（全體玩家投稿）：")
	for _, l := range leaders {
		fmt.Printf("第 %2d 名  %s\n", l.Rank, checkupCardLabel(names, l.CardID))
	}
	return nil
}

func cmdCheckupPopularMembers(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("checkup popular members")
	leaderID := fs.Int64("leader", 0, "隊長卡片編號")
	limit := fs.Int("limit", 20, "顯示筆數")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *leaderID <= 0 {
		return fmt.Errorf("請以 --leader 指定隊長卡片編號")
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	client := newCheckupPopularClient()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	members, err := withCheckupRefresh(ctx, client, nil, func() ([]checkup.PopularMember, error) {
		return client.PopularMembers(ctx, *leaderID)
	})
	if err != nil {
		return err
	}
	// count 欄位是名次（同分同名次），由小到大排序。
	sort.SliceStable(members, func(i, j int) bool { return members[i].Rank < members[j].Rank })
	n := len(members)
	if *limit > 0 && n > *limit {
		n = *limit
	}
	members = members[:n]
	var ids []int64
	for _, m := range members {
		ids = append(ids, m.IDs...)
	}
	names, _ := api.DB.CardsByIDs(ids)
	if *jsonOut {
		return printJSON(map[string]any{"leader_id": *leaderID, "popular_members": members})
	}
	fmt.Printf("隊長 %s 的常見隊員組合：\n", checkupCardLabel(names, *leaderID))
	for _, m := range members {
		parts := make([]string, len(m.IDs))
		for j, id := range m.IDs {
			parts[j] = checkupCardLabel(names, id)
		}
		fmt.Printf("第 %2d 名  %s\n", m.Rank, strings.Join(parts, "、"))
	}
	return nil
}

func cmdCheckupPopularFloors(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("checkup popular floors")
	limit := fs.Int("limit", 50, "顯示筆數")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	_ = dbPath
	client := newCheckupPopularClient()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	floors, err := withCheckupRefresh(ctx, client, nil, func() ([]checkup.PopularFloor, error) {
		return client.PopularFloors(ctx)
	})
	if err != nil {
		return err
	}
	n := len(floors)
	if *limit > 0 && n > *limit {
		n = *limit
	}
	floors = floors[:n]
	if *jsonOut {
		return printJSON(map[string]any{"popular_floors": floors})
	}
	fmt.Println("健檢中心建議通關組合關卡（floorId｜名稱）：")
	for _, f := range floors {
		fmt.Printf("%d｜%s\n", f.FloorID, f.FloorName)
	}
	return nil
}

func cmdCheckupPopularTeams(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("checkup popular teams")
	floorID := fs.Int64("floor", 0, "關卡 floorId（可用 popular floors 查詢）")
	limit := fs.Int("limit", 20, "顯示筆數")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *floorID <= 0 {
		return fmt.Errorf("請以 --floor 指定關卡 floorId")
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	client := newCheckupPopularClient()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	teams, err := withCheckupRefresh(ctx, client, nil, func() ([]checkup.PopularTeam, error) {
		return client.PopularTeams(ctx, *floorID)
	})
	if err != nil {
		return err
	}
	total := len(teams)
	n := total
	if *limit > 0 && n > *limit {
		n = *limit
	}
	teams = teams[:n]
	var ids []int64
	for _, t := range teams {
		ids = append(ids, t.Team...)
	}
	names, _ := api.DB.CardsByIDs(ids)
	if *jsonOut {
		return printJSON(map[string]any{"floor_id": *floorID, "popular_teams": teams})
	}
	fmt.Printf("關卡 %d 的建議通關隊伍（共 %d 隊，顯示 %d）：\n", *floorID, total, n)
	for i, t := range teams {
		var parts []string
		for _, id := range t.Team {
			if id <= 0 { // -1 等於空位
				continue
			}
			parts = append(parts, checkupCardLabel(names, id))
		}
		extra := ""
		if t.AchievedStars != "" {
			extra = "（成就 " + t.AchievedStars + "）"
		}
		fmt.Printf("%2d. %s%s\n", i+1, strings.Join(parts, "、"), extra)
	}
	return nil
}

func checkupCardLabel(names map[int64]db.CardBrief, id int64) string {
	c, ok := names[id]
	if !ok || c.Name == "" {
		return fmt.Sprintf("#%d", id)
	}
	return fmt.Sprintf("#%d %s", id, c.Name)
}

// ───────────────────────── 個人化排行 ─────────────────────────

func cmdCheckupRank(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("checkup rank")
	stageArg := fs.String("stage", "", "關卡名稱或編號")
	uidFlag := fs.Int64("uid", 0, "玩家 UID（預設登入帳號）")
	top := fs.Int("top", 10, "顯示的隊長數")
	topTeams := fs.Int("teams", 2, "每位隊長顯示的隊伍數")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*stageArg) == "" {
		return fmt.Errorf("請以 --stage 指定關卡")
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	defer api.DB.Close()
	uid, err := resolveCheckupUID(uidFlag)
	if err != nil {
		return err
	}
	prof, err := api.DB.CheckupProfile(uid)
	if err != nil {
		return fmt.Errorf("找不到 UID %d 的背包快照（先執行 tos-tool checkup import）: %w", uid, err)
	}
	stage, err := resolveStageArg(api.DB, *stageArg)
	if err != nil {
		return err
	}
	teams, err := api.DB.ExtremeTeamsForStage(stage.ID)
	if err != nil {
		return err
	}
	if len(teams) == 0 {
		return fmt.Errorf("關卡 %s（stage %d）尚無極限通關彙整資料", stage.Name, stage.ID)
	}
	owned := checkup.OwnedByCardID(prof.Cards)
	buildable, lacking := checkup.RankStage(teams, owned, *topTeams)
	fullTeams := 0
	for _, g := range buildable {
		fullTeams += g.FullTeams
	}
	if *top > 0 {
		if len(buildable) > *top {
			buildable = buildable[:*top]
		}
		if len(lacking) > *top {
			lacking = lacking[:*top]
		}
	}

	// 補上卡片名稱（含戰友）。
	var ids []int64
	collect := func(g checkup.LeaderCoverage) {
		ids = append(ids, g.LeaderCardID)
		for _, t := range g.Teams {
			if t.HelperCardID > 0 {
				ids = append(ids, t.HelperCardID)
			}
			for _, r := range t.Required {
				ids = append(ids, r.CardID)
			}
		}
	}
	for _, g := range buildable {
		collect(g)
	}
	for _, g := range lacking {
		collect(g)
	}
	names, _ := api.DB.CardsByIDs(ids)
	nameOut := make(map[int64]string, len(names))
	for id, c := range names {
		nameOut[id] = c.Name
	}
	levelMax := 0
	for _, c := range owned {
		if c.LevelMax {
			levelMax++
		}
	}
	if *jsonOut {
		return printJSON(map[string]any{
			"stage": stage, "uid": uid, "card_count": len(owned), "level_max": levelMax,
			"teams": len(teams), "full_teams": fullTeams,
			"buildable": buildable, "lacking": lacking, "names": nameOut,
		})
	}
	fmt.Printf("關卡：%s（stage %d）\n", stage.Name, stage.ID)
	fmt.Printf("背包：%d 張卡（滿等 %d）\n", len(owned), levelMax)
	fmt.Printf("投稿列出卡片皆持有（戰友可借；彙整表不一定列滿 6 張）：%d / %d 隊\n", fullTeams, len(teams))

	if len(buildable) == 0 {
		fmt.Println("\n沒有列出卡片皆持有的隊伍；以下列出缺卡最少的隊長：")
	} else {
		fmt.Println("\n你可以組出的隊長（依附合隊伍數）：")
	}
	printCheckupLeaderGroups(buildable, names, *top)
	if len(lacking) > 0 {
		fmt.Println("\n熱門但列出卡片尚未齊全的隊長：")
		printCheckupLackingGroups(lacking, names, *top)
	}
	return nil
}

func printCheckupLeaderGroups(groups []checkup.LeaderCoverage, names map[int64]db.CardBrief, top int) {
	if len(groups) == 0 {
		fmt.Println("（無）")
		return
	}
	n := len(groups)
	if top > 0 && n > top {
		n = top
	}
	for i, g := range groups[:n] {
		fmt.Printf("%2d. %s — 可組 %d / %d 隊\n", i+1, checkupCardLabel(names, g.LeaderCardID), g.FullTeams, g.TotalTeams)
		for _, t := range g.Teams {
			if !t.Full {
				continue
			}
			printCheckupTeam(t, names)
		}
	}
}

func printCheckupLackingGroups(groups []checkup.LeaderCoverage, names map[int64]db.CardBrief, top int) {
	n := len(groups)
	if top > 0 && n > top {
		n = top
	}
	for i, g := range groups[:n] {
		best := g.Best
		var missing []string
		for _, r := range best.Required {
			if !r.Owned {
				missing = append(missing, checkupCardLabel(names, r.CardID))
			}
		}
		fmt.Printf("%2d. %s — 最佳 %d / %d（缺 %s）\n",
			i+1, checkupCardLabel(names, g.LeaderCardID), best.OwnedCount, best.RequiredCount, strings.Join(missing, "、"))
	}
}

func printCheckupTeam(t checkup.TeamCoverage, names map[int64]db.CardBrief) {
	floor := ""
	if t.Floor > 0 {
		floor = fmt.Sprintf("巴哈 #%d", t.Floor)
	}
	note := ""
	if t.CardCount > 0 {
		note = fmt.Sprintf("，投稿 %d 張", t.CardCount)
	}
	if !t.RecordComplete {
		note += "，部分名單"
	}
	fmt.Printf("     隊伍（%s%s）：\n", dash(floor), note)
	for _, r := range t.Required {
		if !r.Owned {
			continue
		}
		flag := fmt.Sprintf("LV %d", r.Level)
		if r.LevelMax {
			flag += "・滿等"
		}
		fmt.Printf("       ✔ %s（%s）\n", checkupCardLabel(names, r.CardID), flag)
	}
	if t.HelperCardID > 0 {
		fmt.Printf("       戰友 %s（可借用）\n", checkupCardLabel(names, t.HelperCardID))
	}
}
