// Package scraper 是神魔之塔維基的爬取管線（全量／增量），由 cmd/scraper
// 與 internal/refresh（每週排程）共用。
package scraper

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/parser"
	"github.com/Miku0139oao/tos-auto/internal/wiki"
)

// Options 是一次爬取工作的設定；零值即可用。
type Options struct {
	// Only 限制處理的實體類別（cards/skills/enemies/stages）；空集合＝全部。
	Only map[string]bool
	// Limit 是每類實體處理上限（除錯用；0＝不限）。
	Limit int
	// Days 是增量更新的回溯天數（<=0 時用 8）。
	Days int
	// Since 若非零，增量起點以此為準（高頻 delta 排程用；優先於 Days）。
	Since time.Time
	// EnemiesIncremental 為 true 時，敵技只 upsert 本次變更頁面、不做全量刷新
	// （高頻 delta 排程用；全量刷新由每日完整刷新保底）。
	EnemiesIncremental bool
	// SkipScrapeMeta 為 true 時不寫 meta.scrape_inc_at（高頻 delta 用：該鍵是
	// 圖卡資料版本與快取鍵的一部分，每 2 小時變動會讓所有圖卡快取失效）。
	SkipScrapeMeta bool
	// Verbose 開啟 wiki client 的除錯輸出。
	Verbose bool
	// Delay 是兩次維基 API 請求的最小間隔（<=0 時用 250ms）。
	Delay time.Duration
	// BatchSize 是單一寫入交易的最大列數（<=0 時用 300）。分批寫入讓線上
	// daemon 的讀寫不必等待長交易（integration-spec §6「寫交易必須短」）。
	BatchSize int
	// Logf 接收進度訊息（可為 nil）。
	Logf func(format string, args ...any)
}

// want 判斷是否處理某類別（cards/skills/enemies/stages）。
func (o Options) want(kind string) bool {
	if len(o.Only) == 0 {
		return true
	}
	return o.Only[kind]
}

// Result 是本次爬取寫入的列數統計（錯誤中止時為 0）。
type Result struct {
	Cards   int `json:"cards"`
	Skills  int `json:"skills"`
	Enemies int `json:"enemies"`
	Stages  int `json:"stages"`
}

// Scraper 是一次爬取工作的執行環境。
type Scraper struct {
	db     *db.DB
	client *wiki.Client
	opts   Options
	result Result
}

// New 建立爬取器。database 必須是已開啟的可寫資料庫。
func New(database *db.DB, opts Options) *Scraper {
	if opts.Days <= 0 {
		opts.Days = 8
	}
	if opts.Delay <= 0 {
		opts.Delay = 250 * time.Millisecond
	}
	if opts.BatchSize <= 0 {
		opts.BatchSize = 300
	}
	client := wiki.NewClient()
	client.MinInterval = opts.Delay
	s := &Scraper{db: database, client: client, opts: opts}
	if opts.Verbose {
		client.Logf = s.logf
	}
	return s
}

// RunFull 全量重建所有資料（首次建庫或資料異常時使用）。
func (s *Scraper) RunFull(ctx context.Context) (Result, error) {
	s.result = Result{}
	err := s.runFull(ctx)
	return s.result, err
}

// RunIncremental 增量更新自 Days 天前以來的變更（每週排程主路徑）。
func (s *Scraper) RunIncremental(ctx context.Context) (Result, error) {
	s.result = Result{}
	err := s.runIncremental(ctx)
	return s.result, err
}

func (s *Scraper) logf(format string, args ...any) {
	if s.opts.Logf != nil {
		s.opts.Logf(format, args...)
	}
}

var reNumericTitle = regexp.MustCompile(`^\d+$`)

// maxIncrementalTitles 是增量更新一次處理的頁面上限（自我保護）。
const maxIncrementalTitles = 6000

// ───────────────────────── 全量爬取 ─────────────────────────

func (s *Scraper) runFull(ctx context.Context) error {
	s.logf("=== 全量爬取 ===")
	var cards []model.Card
	var skills []model.Skill
	var enemies []model.Skill
	var stages []model.Stage
	var stageTitles []string

	// 任何列舉/抓取失敗都會中止本次全量，避免以殘缺資料覆寫資料庫。
	var fetchErr error
	fail := func(err error) {
		if err != nil && fetchErr == nil {
			fetchErr = err
		}
	}

	if s.opts.want("cards") {
		titles, err := s.discoverCardTitles(ctx)
		if err != nil {
			fail(err)
		} else if cards, err = s.fetchCards(ctx, titles); err != nil {
			fail(err)
		}
	}
	if s.opts.want("skills") {
		titles, err := s.discoverSkillTitles(ctx)
		if err != nil {
			fail(err)
		} else if skills, err = s.fetchSkills(ctx, titles); err != nil {
			fail(err)
		}
	}
	if s.opts.want("enemies") {
		titles, err := s.discoverEnemyTitles(ctx)
		if err != nil {
			fail(err)
		} else if enemies, err = s.fetchEnemies(ctx, titles); err != nil {
			fail(err)
		}
		enemies = preferESTemplates(enemies)
		if extra, err := s.fetchFeatureSceneSkills(ctx, enemies); err == nil && len(extra) > 0 {
			enemies = append(enemies, extra...)
		} else if err != nil {
			s.logf("場景技（Template:特性）補強略過：%v", err)
		}
	}
	if s.opts.want("stages") {
		titles, err := s.discoverStageTitles(ctx)
		if err != nil {
			fail(err)
		} else {
			stageTitles = titles
			if stages, err = s.fetchStages(ctx, titles); err != nil {
				fail(err)
			}
		}
	}
	if fetchErr != nil {
		return fmt.Errorf("全量爬取中止（資料未寫入）: %w", fetchErr)
	}

	// 卡片技能引用可能是維基子頁標題（如「聖劍/2621」），改寫為技能正式名稱。
	s.resolveSkillRefs(cards, skills, enemies)

	// 技能標籤
	for i := range skills {
		skills[i].Tags = skillTags(&skills[i])
	}
	for i := range enemies {
		enemies[i].Tags = enemySkillTags(&enemies[i])
	}

	// 卡片標籤（依主動技/隊長技/昇華文字合成）。
	// 只有技能與敵技都完整抓取時才以本輪文字重算；--only 子集改用資料庫內容，
	// 避免 UpsertCards 全量替換標籤時把缺漏部分的標籤清空。
	if s.opts.want("skills") && s.opts.want("enemies") {
		skillText := make(map[string]string, len(skills)+len(enemies))
		for _, sk := range skills {
			skillText[sk.Name] = sk.Effect
		}
		for _, sk := range enemies {
			skillText[sk.Name] = sk.Effect
		}
		for i := range cards {
			cards[i].Tags = computeCardTags(&cards[i], skillText)
		}
	} else {
		for i := range cards {
			cards[i].Tags = s.computeCardTagsDB(&cards[i])
		}
	}

	allSkills := make([]model.Skill, 0, len(skills)+len(enemies))
	allSkills = append(allSkills, skills...)
	allSkills = append(allSkills, enemies...)

	if err := s.db.UpsertTags(parser.Taxonomy); err != nil {
		return fmt.Errorf("寫入標籤體系: %w", err)
	}
	if err := s.persistSkills(ctx, allSkills); err != nil {
		return err
	}
	if err := s.persistCards(ctx, cards); err != nil {
		return err
	}
	s.resolveESNames(stages)
	if err := s.persistStages(ctx, stages); err != nil {
		return err
	}
	// 清理已解析頁面中已不存在的子關卡（頁面刪除、子關卡被移除）。
	// 只對「解析成功」的頁面清理：解析失敗的頁面保留舊資料，避免解析器
	// 一時失效時把整頁關卡刪光。另外以 DB 既有頁面與本次列舉的關卡頁清單
	// 做差異：已刪除或移動後的舊標題不在清單內，其殘留子關卡一併清除。
	if s.opts.want("stages") && s.opts.Limit == 0 {
		prunePages := stagePagesOf(stages)
		if len(stageTitles) > 0 {
			current := make(map[string]bool, len(stageTitles))
			for _, t := range stageTitles {
				current[t] = true
			}
			if dbPages, perr := s.db.ListStagePages(); perr == nil {
				seen := make(map[string]bool, len(prunePages))
				for _, p := range prunePages {
					seen[p] = true
				}
				for p := range dbPages {
					if !current[p] && !seen[p] {
						seen[p] = true
						prunePages = append(prunePages, p)
					}
				}
			}
		}
		if len(prunePages) > 0 {
			if n, err := s.db.PruneStages(prunePages, stages); err == nil && n > 0 {
				s.logf("關卡：清理 %d 個已不存在的子關卡", n)
			}
		}
	}
	s.ensureFamilyTags(enemies)
	if err := s.rebuildAliasesAll(ctx); err != nil {
		return err
	}

	if n, err := s.db.RecomputeEvoFrom(); err == nil && n > 0 {
		s.logf("進化鏈：更新 %d 張卡的 evo_from", n)
	}
	s.result = Result{Cards: len(cards), Skills: len(skills), Enemies: len(enemies), Stages: len(stages)}
	if len(s.opts.Only) == 0 {
		s.db.SetMeta("scrape_full_at", time.Now().UTC().Format(time.RFC3339))
	}
	s.db.SetMeta("source", wiki.DefaultBaseURL)
	s.report()
	return nil
}

// ───────────────────────── 增量更新 ─────────────────────────

func (s *Scraper) runIncremental(ctx context.Context) error {
	// 僅補抓場景技（--only scene）時不必列舉整週變更，直接讀取既有敵技索引並抓 Template:特性
	if len(s.opts.Only) == 1 && s.opts.Only["scene"] {
		return s.runSceneSkillsOnly(ctx)
	}
	since := s.opts.Since
	if since.IsZero() {
		since = time.Now().AddDate(0, 0, -s.opts.Days)
	}
	s.logf("=== 增量更新（%s 之後的變更）===", since.Format("2006-01-02 15:04"))

	changes, err := s.client.ListRecentChangesSince(ctx, since, []int{0, 10})
	if err != nil {
		return fmt.Errorf("列舉近期變更: %w", err)
	}
	titleSet := map[string]bool{}
	pruneSet := map[string]bool{}
	for _, ch := range changes {
		if ch.Type == "log" {
			// 刪除／移動只出現在 recentchanges 的 log 類型（rctype=log）。
			switch ch.LogType {
			case "delete":
				switch ch.LogAction {
				case "delete", "delete_redir":
					// 頁面已刪除：稍後清理其子關卡（不列入抓取；同窗重建會有 new/edit）。
					pruneSet[ch.Title] = true
				case "restore":
					titleSet[ch.Title] = true
				}
			case "move":
				// 移動：舊標題（Title）的子關卡要清掉；新標題（logparams.target_title）
				// 要抓取。舊標題可能留重定向，不列入抓取以免跟隨重定向重複解析。
				pruneSet[ch.Title] = true
				if target := strings.TrimSpace(ch.LogParams.TargetTitle); target != "" &&
					(ch.LogParams.TargetNS == 0 || ch.LogParams.TargetNS == 10) {
					titleSet[target] = true
				}
			}
			continue
		}
		titleSet[ch.Title] = true
	}
	titles := make([]string, 0, len(titleSet))
	for t := range titleSet {
		titles = append(titles, t)
	}
	sort.Strings(titles)
	if len(titles) > maxIncrementalTitles {
		s.logf("警告：變更頁面 %d 個，超過上限 %d，僅處理前段（建議先 --full 重建）",
			len(titles), maxIncrementalTitles)
		titles = titles[:maxIncrementalTitles]
	}
	s.logf("變更頁面：%d 個", len(titles))

	pages, err := s.client.GetPagesContent(ctx, titles)
	if err != nil {
		return fmt.Errorf("抓取變更頁面（資料未寫入）: %w", err)
	}

	var cards []model.Card
	var skills []model.Skill
	var enemies []model.Skill
	var stages []model.Stage
	var prunePages []string // 本次確認刪除／移走的頁面，稍後一併清理其子關卡
	for t := range pruneSet {
		prunePages = append(prunePages, t)
	}
	sort.Strings(prunePages)
	fail := 0
	for _, title := range titles {
		pc, ok := pages[title]
		if !ok || pc.Missing {
			if !pruneSet[title] {
				prunePages = append(prunePages, title)
			}
			continue
		}
		switch classifyPage(pc) {
		case "card":
			if !s.opts.want("cards") {
				continue
			}
			c, err := wiki.ParseCard(pc)
			if err != nil {
				fail++
				continue
			}
			cards = append(cards, *c)
		case "skill":
			if !s.opts.want("skills") {
				continue
			}
			sk, err := wiki.ParseSkill(pc)
			if err != nil {
				fail++
				continue
			}
			skills = append(skills, *sk)
		case "enemy":
			if !s.opts.want("enemies") {
				continue
			}
			e, err := wiki.ParseEnemySkill(pc)
			if err != nil {
				fail++
				continue
			}
			enemies = append(enemies, *e)
		case "stage":
			if !s.opts.want("stages") {
				continue
			}
			sts, err := wiki.ParseStagePage(pc)
			if err != nil {
				fail++ // 解析失敗保留舊資料，不列入 prune
				continue
			}
			prunePages = append(prunePages, title)
			stages = append(stages, sts...)
		}
	}
	s.logf("解析完成：卡片 %d、技能 %d、敵技 %d、關卡 %d（略過/失敗 %d）",
		len(cards), len(skills), len(enemies), len(stages), fail)

	// 敵技全量刷新（家族與效果對解盾查詢影響大，數量少、成本低）。
	// 以完整集合取代本次解析到的敵技，避免同名敵技只殘留變更頁的版本。
	// 高頻 delta 排程（EnemiesIncremental）跳過全量、只保留上面依變更頁解析的
	// 結果：全量需抓上萬個模板頁，留給每日完整刷新保底。
	if s.opts.want("enemies") && !s.opts.EnemiesIncremental {
		enemyTitles, err := s.discoverEnemyTitles(ctx)
		if err != nil {
			return err
		}
		enemies, err = s.fetchEnemies(ctx, enemyTitles)
		if err != nil {
			return err
		}
		enemies = preferESTemplates(enemies)
		if extra, err := s.fetchFeatureSceneSkills(ctx, enemies); err == nil && len(extra) > 0 {
			enemies = append(enemies, extra...)
		} else if err != nil {
			s.logf("場景技（Template:特性）補強略過：%v", err)
		}
	} else if s.opts.EnemiesIncremental && len(enemies) > 0 {
		// delta：被既有權威 Template:ES<id> 列遮蔽的名稱式（轉引／舊版）頁不得
		// 覆寫；同窗口多頁時以 ES 頁最後寫，結果與全量刷新一致。
		enemies = s.dropShadowedEnemyPages(enemies)
		enemies = preferESTemplates(enemies)
	}

	// 卡片技能引用（子頁標題或空白變體）改寫為正式名稱：增量與 --only cards
	// 也要以本輪＋DB 既有技能解析，否則子頁標題會原樣寫回 DB。
	s.resolveSkillRefs(cards, skills, enemies)

	// 技能標籤
	for i := range skills {
		skills[i].Tags = skillTags(&skills[i])
	}
	for i := range enemies {
		enemies[i].Tags = enemySkillTags(&enemies[i])
	}

	allSkills := make([]model.Skill, 0, len(skills)+len(enemies))
	allSkills = append(allSkills, skills...)
	allSkills = append(allSkills, enemies...)
	if err := s.db.UpsertTags(parser.Taxonomy); err != nil {
		return err
	}
	if err := s.persistSkills(ctx, allSkills); err != nil {
		return err
	}

	// 卡片標籤：以更新後的技能內容計算
	for i := range cards {
		cards[i].Tags = s.computeCardTagsDB(&cards[i])
	}
	if err := s.persistCards(ctx, cards); err != nil {
		return err
	}

	// 技能內容變更 → 持有該技能的卡片標籤需重算
	for i := range skills {
		if skills[i].Kind != "active" && skills[i].Kind != "leader" {
			continue
		}
		owners, err := s.db.CardsWithSkill(skills[i].Name, skills[i].Kind, 500)
		if err != nil {
			continue
		}
		for j := range owners {
			owners[j].Tags = s.computeCardTagsDB(&owners[j])
		}
		if len(owners) > 0 {
			if err := s.persistCards(ctx, owners); err != nil {
				return err
			}
		}
	}

	if s.opts.want("stages") {
		s.resolveESNames(stages)
		if err := s.persistStages(ctx, stages); err != nil {
			return err
		}
		// 清理被刪除頁面／本次頁面中已不存在的子關卡。
		if len(prunePages) > 0 {
			if n, err := s.db.PruneStages(prunePages, stages); err == nil && n > 0 {
				s.logf("關卡：清理 %d 個已不存在的子關卡", n)
			}
		}
	}
	s.ensureFamilyTags(enemies)

	// 別名：只更新本次變更的實體
	var aliasTitles []string
	kindOf := map[string]string{}
	for i := range cards {
		aliasTitles = append(aliasTitles, cards[i].Name)
		kindOf[cards[i].Name] = "card"
	}
	for i := range skills {
		aliasTitles = append(aliasTitles, skills[i].Name)
		kindOf[skills[i].Name] = "skill"
	}
	stagePages := map[string]bool{}
	for i := range stages {
		if !stagePages[stages[i].Page] {
			stagePages[stages[i].Page] = true
			aliasTitles = append(aliasTitles, stages[i].Page)
			kindOf[stages[i].Page] = "stage"
		}
	}
	if len(aliasTitles) > 0 {
		if err := s.applyAliases(ctx, aliasTitles, kindOf, false); err != nil {
			return fmt.Errorf("別名更新: %w", err)
		}
	}

	if n, err := s.db.RecomputeEvoFrom(); err == nil && n > 0 {
		s.logf("進化鏈：更新 %d 張卡的 evo_from", n)
	}
	s.result = Result{Cards: len(cards), Skills: len(skills), Enemies: len(enemies), Stages: len(stages)}
	if !s.opts.SkipScrapeMeta {
		s.db.SetMeta("scrape_inc_at", time.Now().UTC().Format(time.RFC3339))
	}
	s.db.SetMeta("source", wiki.DefaultBaseURL)
	s.report()
	return nil
}

// preferESTemplates 把 Template:ES<id> 版本排到最後：
// 同名技能 upsert 與 id→名稱對照時，以權威 ES 頁為準（名稱式模板可能是轉引或舊版）。
func preferESTemplates(enemies []model.Skill) []model.Skill {
	sort.SliceStable(enemies, func(i, j int) bool {
		ei := strings.HasPrefix(enemies[i].WikiPage, "Template:ES")
		ej := strings.HasPrefix(enemies[j].WikiPage, "Template:ES")
		if ei != ej {
			return !ei // 非 ES 在前，ES 在後
		}
		return enemies[i].WikiPage < enemies[j].WikiPage
	})
	return enemies
}

// dropShadowedEnemyPages 移除「同名同 id 已有權威 Template:ES<id> 列在庫」的
// 名稱式敵技頁，避免 delta 只 upsert 變更頁時，名稱式轉引／舊版頁覆寫 ES 列的
// 內容與標籤（全量刷新因 preferESTemplates 讓 ES 最後寫，不會有此問題）。
// 查詢失敗時原樣回傳——寧可暫時 upsert，由下一次完整刷新校正。
func (s *Scraper) dropShadowedEnemyPages(enemies []model.Skill) []model.Skill {
	type key struct{ id, name string }
	want := map[key]bool{}
	ids := make([]string, 0, len(enemies))
	for _, e := range enemies {
		if e.SrcID == "" || strings.HasPrefix(e.WikiPage, "Template:ES") {
			continue
		}
		k := key{e.SrcID, e.Name}
		if !want[k] {
			want[k] = true
			ids = append(ids, e.SrcID)
		}
	}
	if len(ids) == 0 {
		return enemies
	}
	args := make([]any, len(ids))
	for i := range ids {
		args[i] = ids[i]
	}
	rows, err := s.db.SQL().Query(
		`SELECT src_id, name FROM skills WHERE kind = 'enemy' AND wiki_page LIKE 'Template:ES%' AND src_id IN (?`+
			strings.Repeat(",?", len(ids)-1)+`)`, args...)
	if err != nil {
		return enemies
	}
	defer rows.Close()
	shadowed := map[key]bool{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err == nil {
			shadowed[key{id, name}] = true
		}
	}
	out := make([]model.Skill, 0, len(enemies))
	for _, e := range enemies {
		if e.SrcID != "" && !strings.HasPrefix(e.WikiPage, "Template:ES") && shadowed[key{e.SrcID, e.Name}] {
			s.logf("敵技：略過 %s（同名 ES 權威列已在庫）", e.WikiPage)
			continue
		}
		out = append(out, e)
	}
	return out
}

// ───────────────────────── 列舉 ─────────────────────────

// discoverCardTitles 以數字前綴列出所有卡片模板（Template:NNN）。
func (s *Scraper) discoverCardTitles(ctx context.Context) ([]string, error) {
	seen := map[string]bool{}
	var titles []string
	for _, prefix := range []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9"} {
		names, err := s.client.ListAllPages(ctx, 10, prefix)
		if err != nil {
			return nil, fmt.Errorf("列舉卡片模板（前綴 %s）: %w", prefix, err)
		}
		for _, n := range names {
			// ns10 的 allpages 標題帶 "Template:" 前綴（ns0 不帶）
			name := strings.TrimPrefix(n, "Template:")
			if !reNumericTitle.MatchString(name) {
				continue
			}
			t := "Template:" + name
			if !seen[t] {
				seen[t] = true
				titles = append(titles, t)
			}
		}
	}
	sort.Strings(titles)
	if len(titles) == 0 {
		return nil, fmt.Errorf("列舉卡片模板：沒有任何數字模板（API 可能異常）")
	}
	s.logf("卡片：發現 %d 個數字模板", len(titles))
	return titles, nil
}

func (s *Scraper) discoverSkillTitles(ctx context.Context) ([]string, error) {
	titles, err := s.client.ListEmbeddedIn(ctx, "Template:技能", 10)
	if err != nil {
		return nil, fmt.Errorf("列舉技能模板: %w", err)
	}
	out := make([]string, 0, len(titles))
	for _, t := range titles {
		if t != "Template:技能" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("列舉技能模板：結果為空（API 可能異常）")
	}
	s.logf("技能：發現 %d 個模板", len(out))
	return out, nil
}

func (s *Scraper) discoverEnemyTitles(ctx context.Context) ([]string, error) {
	titles, err := s.client.ListEmbeddedIn(ctx, "Template:敵人技能", 10)
	if err != nil {
		return nil, fmt.Errorf("列舉敵人技能模板: %w", err)
	}
	out := make([]string, 0, len(titles))
	for _, t := range titles {
		if t != "Template:敵人技能" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("列舉敵人技能模板：結果為空（API 可能異常）")
	}
	s.logf("敵技：發現 %d 個模板", len(out))
	return out, nil
}

func (s *Scraper) discoverStageTitles(ctx context.Context) ([]string, error) {
	titles, err := s.client.ListEmbeddedIn(ctx, "Template:關卡數據", 0)
	if err != nil {
		return nil, fmt.Errorf("列舉關卡頁面: %w", err)
	}
	out := make([]string, 0, len(titles))
	for _, t := range titles {
		// 編輯說明與 /doc 是模板文件頁，不是關卡。
		if strings.Contains(t, "編輯說明") || strings.HasSuffix(t, "/doc") {
			continue
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("列舉關卡頁面：結果為空（API 可能異常）")
	}
	s.logf("關卡：發現 %d 個頁面", len(out))
	return out, nil
}

// ───────────────────────── 抓取與解析 ─────────────────────────

func (s *Scraper) fetchCards(ctx context.Context, titles []string) ([]model.Card, error) {
	titles = applyLimit(titles, s.opts.Limit)
	pages, err := s.client.GetPagesContent(ctx, titles)
	if err != nil {
		return nil, fmt.Errorf("抓取卡片頁面: %w", err)
	}
	var cards []model.Card
	fail := 0
	for _, title := range titles {
		pc, ok := pages[title]
		if !ok || pc.Missing {
			continue
		}
		c, err := wiki.ParseCard(pc)
		if err != nil {
			fail++
			if fail <= 5 {
				s.logf("解析失敗 %s：%v", title, err)
			}
			continue
		}
		cards = append(cards, *c)
	}
	if len(cards) == 0 && len(titles) > 0 {
		return nil, fmt.Errorf("卡片：%d 個頁面全部解析失敗", len(titles))
	}
	s.logf("卡片：成功解析 %d 張（失敗 %d）", len(cards), fail)
	return cards, nil
}

func (s *Scraper) fetchSkills(ctx context.Context, titles []string) ([]model.Skill, error) {
	titles = applyLimit(titles, s.opts.Limit)
	pages, err := s.client.GetPagesContent(ctx, titles)
	if err != nil {
		return nil, fmt.Errorf("抓取技能頁面: %w", err)
	}
	var skills []model.Skill
	fail := 0
	for _, title := range titles {
		pc, ok := pages[title]
		if !ok || pc.Missing {
			continue
		}
		sk, err := wiki.ParseSkill(pc)
		if err != nil {
			fail++
			if fail <= 5 {
				s.logf("解析失敗 %s：%v", title, err)
			}
			continue
		}
		skills = append(skills, *sk)
	}
	if len(skills) == 0 && len(titles) > 0 {
		return nil, fmt.Errorf("技能：%d 個頁面全部解析失敗", len(titles))
	}
	s.logf("技能：成功解析 %d 個（失敗 %d）", len(skills), fail)
	return skills, nil
}

func (s *Scraper) fetchEnemies(ctx context.Context, titles []string) ([]model.Skill, error) {
	titles = applyLimit(titles, s.opts.Limit)
	pages, err := s.client.GetPagesContent(ctx, titles)
	if err != nil {
		return nil, fmt.Errorf("抓取敵技頁面: %w", err)
	}
	var enemies []model.Skill
	fail := 0
	for _, title := range titles {
		pc, ok := pages[title]
		if !ok || pc.Missing {
			continue
		}
		e, err := wiki.ParseEnemySkill(pc)
		if err != nil {
			fail++
			if fail <= 5 {
				s.logf("解析失敗 %s：%v", title, err)
			}
			continue
		}
		enemies = append(enemies, *e)
	}
	if len(enemies) == 0 && len(titles) > 0 {
		return nil, fmt.Errorf("敵技：%d 個頁面全部解析失敗", len(titles))
	}
	s.logf("敵技：成功解析 %d 個（失敗 %d）", len(enemies), fail)
	return enemies, nil
}

// fetchFeatureSceneSkills 抓取 Template:特性 中的內嵌場景技能與 WS 轉指別名，
// 補齊未單獨建立 Template:WS* 頁面的場地／場景技能。
func (s *Scraper) fetchFeatureSceneSkills(ctx context.Context, existingEnemies []model.Skill) ([]model.Skill, error) {
	pages, err := s.client.GetPagesContent(ctx, []string{"Template:特性"})
	if err != nil {
		return nil, fmt.Errorf("抓取 Template:特性: %w", err)
	}
	pc, ok := pages["Template:特性"]
	if !ok || pc.Missing {
		return nil, fmt.Errorf("Template:特性 不存在")
	}
	inlines, remaps, err := wiki.ParseFeatureSceneSkills(pc)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]model.Skill, len(existingEnemies)*2)
	for _, e := range existingEnemies {
		if e.SrcID != "" {
			byID[e.SrcID] = e
		}
		if strings.HasPrefix(e.WikiPage, "Template:WS") {
			byID[strings.TrimPrefix(e.WikiPage, "Template:WS")] = e
		}
	}
	var out []model.Skill
	for _, sk := range inlines {
		if _, exists := byID[sk.SrcID]; exists {
			continue
		}
		byID[sk.SrcID] = sk
		out = append(out, sk)
	}
	for fromID, toID := range remaps {
		if _, exists := byID[fromID]; exists {
			continue
		}
		if target, ok := byID[toID]; ok {
			alias := target
			alias.ID = 0
			alias.SrcID = fromID
			alias.Family = "場景技能/" + fromID
			alias.WikiPage = "Template:特性#" + fromID
			alias.UpdatedAt = pc.Timestamp
			out = append(out, alias)
			byID[fromID] = alias
		}
	}
	s.logf("場景技（Template:特性）：補齊 %d 個未獨立建頁的場景技能（轉指 %d 個）", len(out), len(remaps))
	return out, nil
}

func (s *Scraper) runSceneSkillsOnly(ctx context.Context) error {
	s.logf("=== 補抓場景技能（Template:特性）===")
	rows, err := s.db.SQL().Query(`SELECT id, name, kind, subtype, effect, detail, family, src_id, wiki_page FROM skills WHERE kind = 'enemy'`)
	if err != nil {
		return err
	}
	var existing []model.Skill
	for rows.Next() {
		var sk model.Skill
		if err := rows.Scan(&sk.ID, &sk.Name, &sk.Kind, &sk.Subtype, &sk.Effect, &sk.Detail, &sk.Family, &sk.SrcID, &sk.WikiPage); err != nil {
			rows.Close()
			return err
		}
		existing = append(existing, sk)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	extra, err := s.fetchFeatureSceneSkills(ctx, existing)
	if err != nil {
		return err
	}
	for i := range extra {
		extra[i].Tags = enemySkillTags(&extra[i])
	}
	if err := s.db.UpsertTags(parser.Taxonomy); err != nil {
		return err
	}
	if err := s.persistSkills(ctx, extra); err != nil {
		return err
	}
	s.ensureFamilyTags(extra)
	s.result = Result{Enemies: len(extra)}
	s.report()
	return nil
}

func (s *Scraper) fetchStages(ctx context.Context, titles []string) ([]model.Stage, error) {
	titles = applyLimit(titles, s.opts.Limit)
	pages, err := s.client.GetPagesContent(ctx, titles)
	if err != nil {
		return nil, fmt.Errorf("抓取關卡頁面: %w", err)
	}
	var stages []model.Stage
	fail := 0
	for _, title := range titles {
		pc, ok := pages[title]
		if !ok || pc.Missing {
			continue
		}
		sts, err := wiki.ParseStagePage(pc)
		if err != nil {
			fail++
			if fail <= 5 {
				s.logf("解析失敗 %s：%v", title, err)
			}
			continue
		}
		stages = append(stages, sts...)
	}
	// 全部頁面都解析不出子關卡，代表解析器或頁面格式失效；
	// 此時若繼續寫入並清理，會把既有關卡資料整批刪除。
	if len(stages) == 0 && len(titles) > 0 {
		return nil, fmt.Errorf("關卡：%d 個頁面全部解析為 0 個子關卡（解析器可能失效）", len(titles))
	}
	s.logf("關卡：成功解析 %d 個子關卡（失敗頁面 %d）", len(stages), fail)
	return stages, nil
}

// classifyPage 依頁面內容判定實體型別。
func classifyPage(pc wiki.PageContent) string {
	text := wiki.StripComments(wiki.StripNoInclude(pc.Wikitext))
	tp := wiki.ParseFirstTemplate(text)
	if tp != nil {
		switch tp.Name {
		case "召喚獸":
			return "card"
		case "技能":
			return "skill"
		case "敵人技能":
			return "enemy"
		}
	}
	if strings.Contains(text, "{{關卡數據") {
		return "stage"
	}
	return ""
}

// ───────────────────────── 標籤 ─────────────────────────

// skillTags 依技能類型套用對應規則與人工標記覆寫。
func skillTags(s *model.Skill) []string {
	var tags []string
	switch s.Kind {
	case "leader":
		tags = parser.LeaderSkillRules.Extract(s.Effect)
	default: // active / combo / refine
		tags = parser.ActiveSkillRules.Extract(s.Effect)
	}
	merged, _, has := parser.ApplyManualSkillTags(s.Kind, s.SrcID, s.Name, tags)
	if has {
		return merged
	}
	return tags
}

// enemySkillTags 為敵技產生標籤：家族 slug（name>link>effect 判定）＋跨家族機制旗標＋人工覆寫。
func enemySkillTags(s *model.Skill) []string {
	tags := parser.DetectFamilies(s.Name, s.Family, s.Effect+"\n"+s.Detail)
	for _, t := range parser.EnemySkillRules.Extract(s.Name + "\n" + s.Effect + "\n" + s.Detail) {
		tags = appendUniqueStr(tags, t)
	}
	if merged, famOverride, has := parser.ApplyManualSkillTags(s.Kind, s.SrcID, s.Name, tags); has {
		tags = merged
		if famOverride != "" {
			s.Family = famOverride
		}
	}
	// 未策展的維基家族（link= 中文家族頁）保留原名，讓 ensureFamilyTags 建立標籤列
	if fam := strings.TrimSpace(s.Family); fam != "" && !strings.ContainsAny(fam, "/{}") &&
		!strings.HasPrefix(fam, "Template:") && parser.LinkFamilySlug(fam) == "" {
		tags = appendUniqueStr(tags, fam)
	}
	return tags
}

// computeCardTags 由技能文字映射與昇華文字合成卡片標籤（主動/隊長分開套規則，並合併人工標註）。
// 技能文字以卡片引用與正規化名稱查表，容忍維基的空白變體。
func computeCardTags(c *model.Card, skillText map[string]string) []string {
	lookup := func(ref string) string {
		if ref == "" {
			return ""
		}
		if t := skillText[ref]; t != "" {
			return t
		}
		return skillText[wiki.NormalizeSkillName(ref)]
	}
	var activeTexts, leaderTexts []string
	if t := lookup(c.ActiveSkill); t != "" {
		activeTexts = append(activeTexts, t)
	}
	if t := lookup(c.ActiveSkill2); t != "" {
		activeTexts = append(activeTexts, t)
	}
	if t := lookup(c.LeaderSkill); t != "" {
		leaderTexts = append(leaderTexts, t)
	}
	activeTexts = append(activeTexts, refineEffects(c.Refine)...)
	tags := parser.ActiveSkillRules.Extract(strings.Join(activeTexts, "\n"))
	for _, t := range parser.LeaderSkillRules.Extract(strings.Join(leaderTexts, "\n")) {
		tags = appendUniqueStr(tags, t)
	}
	return parser.ApplyCardManualTags(c.ActiveSkill, c.ActiveSkill2, c.LeaderSkill, tags)
}

// skillForCardTags 以卡片技能引用查 DB 技能：先試原值、再以正規化名稱查詢；
// 舊資料庫若仍存未正規化的空白變體，掃描技能名稱以正規化鍵比對後重查。
func (s *Scraper) skillForCardTags(ref string) (*model.Skill, error) {
	if ref == "" {
		return nil, fmt.Errorf("空技能名")
	}
	if sk, err := s.db.GetSkill(ref, ""); err == nil {
		return sk, nil
	}
	norm := wiki.NormalizeSkillName(ref)
	if norm == "" {
		return nil, fmt.Errorf("技能名正規化後為空")
	}
	if norm != ref {
		if sk, err := s.db.GetSkill(norm, ""); err == nil {
			return sk, nil
		}
	}
	rows, err := s.db.SQL().Query(`SELECT name FROM skills WHERE kind IN ('active','leader','combo','other')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		if name == norm || wiki.NormalizeSkillName(name) != norm {
			continue
		}
		if sk, err := s.db.GetSkill(name, ""); err == nil {
			return sk, nil
		}
	}
	return nil, fmt.Errorf("找不到技能 %q", ref)
}

// computeCardTagsDB 以資料庫中的技能內容合成卡片標籤（增量更新用）。
func (s *Scraper) computeCardTagsDB(c *model.Card) []string {
	var activeTexts, leaderTexts []string
	if c.ActiveSkill != "" {
		if sk, err := s.skillForCardTags(c.ActiveSkill); err == nil {
			activeTexts = append(activeTexts, sk.Effect)
		}
	}
	if c.ActiveSkill2 != "" {
		if sk, err := s.skillForCardTags(c.ActiveSkill2); err == nil {
			activeTexts = append(activeTexts, sk.Effect)
		}
	}
	if c.LeaderSkill != "" {
		if sk, err := s.skillForCardTags(c.LeaderSkill); err == nil {
			leaderTexts = append(leaderTexts, sk.Effect)
		}
	}
	activeTexts = append(activeTexts, refineEffects(c.Refine)...)
	tags := parser.ActiveSkillRules.Extract(strings.Join(activeTexts, "\n"))
	for _, t := range parser.LeaderSkillRules.Extract(strings.Join(leaderTexts, "\n")) {
		tags = appendUniqueStr(tags, t)
	}
	return parser.ApplyCardManualTags(c.ActiveSkill, c.ActiveSkill2, c.LeaderSkill, tags)
}

func refineEffects(refineJSON string) []string {
	if refineJSON == "" || refineJSON == "[]" {
		return nil
	}
	var entries []struct {
		Effect string `json:"effect"`
	}
	if err := json.Unmarshal([]byte(refineJSON), &entries); err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Effect != "" {
			out = append(out, e.Effect)
		}
	}
	return out
}

// ensureFamilyTags 為敵技家族建立標籤資料列（已存在者不覆蓋）。
func (s *Scraper) ensureFamilyTags(enemies []model.Skill) {
	existing, err := s.db.ListTags("enemy")
	if err != nil {
		return
	}
	names := map[string]bool{}
	for _, t := range existing {
		names[t.Name] = true
		names[t.Slug] = true
	}
	seen := map[string]bool{}
	var auto []model.Tag
	for _, e := range enemies {
		fam := strings.TrimSpace(e.Family)
		if fam == "" || strings.ContainsAny(fam, "/{}") || strings.HasPrefix(fam, "Template:") ||
			names[fam] || seen[fam] {
			continue
		}
		if parser.LinkFamilySlug(fam) != "" { // 已由策展家族覆蓋
			continue
		}
		seen[fam] = true
		auto = append(auto, model.Tag{Slug: fam, Name: fam, Kind: "enemy", Family: fam, Src: "wiki"})
	}
	if len(auto) > 0 {
		if err := s.db.EnsureTags(auto); err == nil {
			s.logf("標籤：自動建立 %d 個敵技家族標籤", len(auto))
		}
	}
}

// resolveSkillRefs 把卡片上的技能引用（可能是維基模板頁標題，如「聖劍/2621」，
// 或含空白變體的名稱）改寫為技能正式名稱，確保 computeCardTags／標籤重算能對到技能。
// 本輪解析出的技能／敵技優先；其餘以資料庫既有技能（Template:<ref> 頁面標題、
// 去 /subpage 的基底名與正規化名稱）補查，讓增量更新與 --only cards 也能解析子頁引用。
func (s *Scraper) resolveSkillRefs(cards []model.Card, skills, enemies []model.Skill) {
	if len(cards) == 0 {
		return
	}
	canon := make(map[string]string, 4*(len(skills)+len(enemies))+1024)
	add := func(name, wikiPage string, override bool) {
		norm := wiki.NormalizeSkillName(name)
		if norm == "" {
			return
		}
		set := func(key string) {
			if key == "" {
				return
			}
			if override {
				canon[key] = norm
			} else if _, exists := canon[key]; !exists {
				canon[key] = norm
			}
		}
		set(norm)
		if wikiPage != "" {
			title := strings.TrimPrefix(strings.TrimSpace(wikiPage), "Template:")
			set(wiki.NormalizeSkillName(title))
		}
	}
	// 先以 DB 既有技能鋪底（舊資料的名稱可能尚未正規化，鍵以正規化結果比對）。
	if s.db != nil {
		if rows, err := s.db.SQL().Query(
			`SELECT COALESCE(name, ''), COALESCE(wiki_page, '') FROM skills ORDER BY id`); err == nil {
			for rows.Next() {
				var name, wikiPage string
				if err := rows.Scan(&name, &wikiPage); err != nil {
					break
				}
				add(name, wikiPage, false)
			}
			rows.Close()
		}
	}
	// 本輪解析出的技能／敵技是最新版本，覆寫 DB 舊值。
	for _, sk := range skills {
		add(sk.Name, sk.WikiPage, true)
	}
	for _, sk := range enemies {
		add(sk.Name, sk.WikiPage, true)
	}
	lookup := func(ref string) string {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return ref
		}
		key := wiki.NormalizeSkillName(ref)
		if n, ok := canon[key]; ok {
			return n
		}
		// 「名稱/子頁」形式：去掉子頁再查一次。
		if i := strings.IndexByte(key, '/'); i > 0 {
			if n, ok := canon[wiki.NormalizeSkillName(key[:i])]; ok {
				return n
			}
		}
		return key
	}
	for i := range cards {
		cards[i].ActiveSkill = lookup(cards[i].ActiveSkill)
		cards[i].ActiveSkill2 = lookup(cards[i].ActiveSkill2)
		cards[i].LeaderSkill = lookup(cards[i].LeaderSkill)
	}
}

// esPageNumber 取 Template:ES<N> 的頁面編號 N（關卡波次 es=<N> 的權威鍵）。
func esPageNumber(wikiPage string) string {
	wp := strings.TrimSpace(wikiPage)
	num, ok := strings.CutPrefix(wp, "Template:ES")
	if !ok || num == "" {
		return ""
	}
	for _, r := range num {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return num
}

// enemyNamesByESID 建立波次 es=<id> → 敵技名稱對照：
//  1. Template:ES<N> 頁以頁面編號 N 為鍵（模板內 |id= 可能筆誤而與頁面編號不符）。
//  2. 其他敵技頁（Template:WS<N>、名稱式模板）以 src_id 補齊。
//
// 同一鍵以先取得者為準（ES 頁面優先、同類以 id 較小者優先），不讓較晚列覆寫。
func (s *Scraper) enemyNamesByESID() (map[string]string, error) {
	rows, err := s.db.SQL().Query(
		`SELECT COALESCE(wiki_page, ''), COALESCE(src_id, ''), COALESCE(name, '')
		   FROM skills WHERE kind = 'enemy' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type fallback struct{ key, name string }
	var pending []fallback
	seenSrc := map[string]bool{}
	out := map[string]string{}
	for rows.Next() {
		var page, srcID, name string
		if err := rows.Scan(&page, &srcID, &name); err != nil {
			return nil, err
		}
		if n := esPageNumber(page); n != "" {
			if _, exists := out[n]; !exists {
				out[n] = name
			}
			continue
		}
		srcID = strings.TrimSpace(srcID)
		if srcID == "" || seenSrc[srcID] {
			continue
		}
		seenSrc[srcID] = true
		pending = append(pending, fallback{srcID, name})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, p := range pending {
		if _, exists := out[p.key]; !exists {
			out[p.key] = p.name
		}
	}
	return out, nil
}

// resolveESNames 以資料庫中的敵技對照表補上波次的敵技名稱。
// ESNames 與 ESIDs 保持位置對齊：查無名稱時填入空字串，
// 避免名稱與 ID 錯位配對（例如第 1 個 ID 缺名，後續名稱全部前移）。
func (s *Scraper) resolveESNames(stages []model.Stage) {
	names, err := s.enemyNamesByESID()
	if err != nil {
		return
	}
	for i := range stages {
		for j := range stages[i].Waves {
			w := &stages[i].Waves[j]
			if len(w.ESIDs) == 0 {
				w.ESNames = nil
				continue
			}
			w.ESNames = make([]string, 0, len(w.ESIDs))
			for _, id := range w.ESIDs {
				w.ESNames = append(w.ESNames, names[id])
			}
		}
	}
}

// ───────────────────────── 別名 ─────────────────────────

// rebuildAliasesAll 以全部卡片/技能/關卡重建別名表。
func (s *Scraper) rebuildAliasesAll(ctx context.Context) error {
	cardNames, err1 := s.db.ListCardNameID()
	skillNames, err2 := s.db.ListSkillNames()
	stagePages, err3 := s.db.ListStagePages()
	if err1 != nil || err2 != nil || err3 != nil {
		return fmt.Errorf("別名重建：讀取既有名稱失敗（%v / %v / %v）", err1, err2, err3)
	}
	kindOf := map[string]string{}
	var titles []string
	for name := range cardNames {
		if _, dup := kindOf[name]; !dup {
			kindOf[name] = "card"
			titles = append(titles, name)
		}
	}
	for name := range skillNames {
		if _, dup := kindOf[name]; !dup {
			kindOf[name] = "skill"
			titles = append(titles, name)
		}
	}
	for page := range stagePages {
		if _, dup := kindOf[page]; !dup {
			kindOf[page] = "stage"
			titles = append(titles, page)
		}
	}
	sort.Strings(titles)
	s.logf("別名：查詢 %d 個目標頁面的重定向…", len(titles))
	if err := s.applyAliases(ctx, titles, kindOf, true); err != nil {
		return fmt.Errorf("別名重建: %w", err)
	}
	return nil
}

// applyAliases 查詢 targets 的反向重定向並寫入別名表；replace 為真時先清空該類別。
func (s *Scraper) applyAliases(ctx context.Context, titles []string, kindOf map[string]string, replace bool) error {
	cardNames, err := s.db.ListCardNameID()
	if err != nil {
		return err
	}
	redirectMap, err := s.client.RedirectsForTargets(ctx, titles)
	if err != nil {
		return err
	}
	byKind := map[string]map[string]db.AliasRef{"card": {}, "skill": {}, "stage": {}}
	total := 0
	for target, redirects := range redirectMap {
		kind, ok := kindOf[target]
		if !ok {
			continue
		}
		for _, from := range redirects {
			from = strings.TrimPrefix(from, "Template:")
			if from == "" || from == target {
				continue
			}
			switch kind {
			case "card":
				id, ok := cardNames[target]
				if !ok {
					continue
				}
				byKind["card"][from] = db.AliasRef{ID: int64(id), Key: target}
			case "skill":
				byKind["skill"][from] = db.AliasRef{Key: target}
			case "stage":
				byKind["stage"][from] = db.AliasRef{Key: target}
			}
			total++
		}
	}
	for kind, items := range byKind {
		if len(items) == 0 && !replace {
			continue
		}
		if replace {
			if err := s.db.ReplaceAliases(kind, items); err != nil {
				return err
			}
		} else if err := s.db.UpsertAliases(kind, items); err != nil {
			return err
		}
	}
	s.logf("別名：寫入 %d 筆", total)
	return nil
}

// ───────────────────────── 共用 ─────────────────────────

// persistCards / persistSkills / persistStages 以 BatchSize 為單位分批寫入，
// 讓每個寫入交易保持短小；線上 daemon 的寫入（用量、hits）才不必等長交易。
func (s *Scraper) persistCards(ctx context.Context, cards []model.Card) error {
	return s.persistBatches(ctx, len(cards), func(i, j int) error {
		return s.db.UpsertCards(cards[i:j])
	})
}

func (s *Scraper) persistSkills(ctx context.Context, skills []model.Skill) error {
	return s.persistBatches(ctx, len(skills), func(i, j int) error {
		return s.db.UpsertSkills(skills[i:j])
	})
}

func (s *Scraper) persistStages(ctx context.Context, stages []model.Stage) error {
	return s.persistBatches(ctx, len(stages), func(i, j int) error {
		return s.db.UpsertStages(stages[i:j])
	})
}

func (s *Scraper) persistBatches(ctx context.Context, n int, write func(i, j int) error) error {
	for i := 0; i < n; i += s.opts.BatchSize {
		j := i + s.opts.BatchSize
		if j > n {
			j = n
		}
		if err := s.retryBusy(ctx, func() error { return write(i, j) }); err != nil {
			return err
		}
	}
	return nil
}

// retryBusy 對 SQLite 鎖競爭（其他行程寫入中）做退避重試。
func (s *Scraper) retryBusy(ctx context.Context, fn func() error) error {
	backoff := []time.Duration{250 * time.Millisecond, time.Second, 3 * time.Second}
	for attempt := 0; ; attempt++ {
		err := fn()
		if err == nil {
			return nil
		}
		msg := strings.ToLower(err.Error())
		if !strings.Contains(msg, "sqlite_busy") && !strings.Contains(msg, "database is locked") {
			return err
		}
		if attempt >= len(backoff) {
			return err
		}
		t := time.NewTimer(backoff[attempt])
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}
}

func (s *Scraper) report() {
	stats, err := s.db.Stats()
	if err != nil {
		return
	}
	s.logf("資料庫現況：卡片 %v、技能 %v、關卡 %v、波次 %v、標籤 %v、別名 %v",
		stats["cards"], stats["skills"], stats["stages"], stats["waves"], stats["tags"], stats["aliases"])
}

// stagePagesOf 回傳 parsed 中出現過的頁面（維持首次出現順序）。
func stagePagesOf(stages []model.Stage) []string {
	seen := make(map[string]bool, len(stages))
	pages := make([]string, 0, len(stages))
	for i := range stages {
		p := stages[i].Page
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		pages = append(pages, p)
	}
	return pages
}

func applyLimit(titles []string, limit int) []string {
	if limit > 0 && len(titles) > limit {
		return titles[:limit]
	}
	return titles
}

func appendUniqueStr(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}
