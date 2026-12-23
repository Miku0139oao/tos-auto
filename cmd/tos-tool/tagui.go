package main

import (
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/parser"
)

//go:embed tagui.html
var tagUIHTML string

var (
	reNormDigits = regexp.MustCompile(`\d+(?:\.\d+)?`)
	reValidSlug  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
)

func cmdTagUI(args []string) error {
	fs, dbPathFlag, _ := newFlagSet("tag-ui")
	addr := fs.String("addr", "127.0.0.1:18787", "本機 HTTP 監聽位址")
	manualFlag := fs.String("manual", "", "manual_tags.json 檔案路徑（預設自動偵測 internal/parser/manual_tags.json）")
	openBrowser := fs.Bool("open", false, "啟動後自動開啟瀏覽器")
	if err := parseFlags(fs, args); err != nil {
		return err
	}

	dbPath := *dbPathFlag
	if dbPath == "" {
		dbPath = os.Getenv("TOS_DB")
	}
	if dbPath == "" {
		dbPath = filepath.Join("data", "tos.db")
	}
	if _, err := os.Stat(dbPath); err != nil {
		return fmt.Errorf("找不到資料庫 %s", dbPath)
	}

	manualPath := strings.TrimSpace(*manualFlag)
	if manualPath == "" {
		defaultRepoPath := filepath.Join("internal", "parser", "manual_tags.json")
		if _, err := os.Stat(defaultRepoPath); err == nil {
			manualPath = defaultRepoPath
		} else {
			manualPath = filepath.Join(filepath.Dir(dbPath), "manual_tags.json")
		}
	}

	d, err := db.Open(dbPath)
	if err != nil {
		return err
	}
	defer d.Close()

	if err := parser.LoadManualTagsFile(manualPath); err != nil {
		return err
	}

	srv, err := newTagUIServer(d, dbPath, manualPath)
	if err != nil {
		return err
	}
	// 記住監聽主機（防 DNS rebinding：瀏覽器來源僅允許本機或實際監聽位址）。
	if host, _, herr := net.SplitHostPort(*addr); herr == nil {
		srv.listenHost = host
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("監聽 %s 失敗：%w", *addr, err)
	}
	url := "http://" + ln.Addr().String()
	fmt.Fprintf(os.Stderr, "神魔技能手動標記工作台已啟動：%s\n", url)
	fmt.Fprintf(os.Stderr, "資料庫：%s\n", dbPath)
	fmt.Fprintf(os.Stderr, "持久覆寫檔：%s\n", manualPath)
	if *openBrowser {
		_ = launchBrowser(url)
	}
	return http.Serve(ln, srv.routes())
}

func launchBrowser(url string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}

type tagUISkill struct {
	ID            int64                    `json:"id"`
	SrcID         string                   `json:"src_id,omitempty"`
	Kind          string                   `json:"kind"`
	IsScene       bool                     `json:"is_scene,omitempty"`
	IsNonTactical bool                     `json:"is_non_tactical,omitempty"`
	Name          string                   `json:"name"`
	DisplayName   string                   `json:"display_name"`
	Family        string                   `json:"family,omitempty"`
	Effect        string                   `json:"effect"`
	Detail        string                   `json:"detail,omitempty"`
	WikiPage      string                   `json:"wiki_page,omitempty"`
	AutoTags      []string                 `json:"auto_tags,omitempty"`
	Tags          []string                 `json:"tags,omitempty"`
	Manual        *parser.ManualSkillEntry `json:"manual,omitempty"`
	Skip          bool                     `json:"skip,omitempty"`
	UsedCount     int                      `json:"used_count"`
	UsedBy        []string                 `json:"used_by,omitempty"`
	Stem          string                   `json:"-"`
}

type tagCatalogItem struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Group       string `json:"group"`
	Description string `json:"description,omitempty"`
	Src         string `json:"src,omitempty"`
}

type tagUICounts struct {
	UntaggedAll    int `json:"untagged_all"`
	UntaggedEnemy  int `json:"untagged_enemy"`
	UntaggedScene  int `json:"untagged_scene"`
	SceneSkills    int `json:"scene_skills"`
	NonTactical    int `json:"non_tactical"`
	UntaggedActive int `json:"untagged_active"`
	UntaggedLeader int `json:"untagged_leader"`
	Manual         int `json:"manual"`
	Skipped        int `json:"skipped"`
	EmptyEffect    int `json:"empty_effect"`
	Total          int `json:"total"`
}

type tagUIServer struct {
	db         *db.DB
	dbPath     string
	manualPath string
	// listenHost 是實際監聽的主機部分（cmdTagUI 由 --addr 設定；空值視為 127.0.0.1）。
	// 只用於驗證瀏覽器寫入請求的 Host／Origin（阻擋 DNS rebinding）。
	listenHost string

	mu     sync.Mutex
	skills []tagUISkill
	byID   map[int64]int
	counts tagUICounts
}

func newTagUIServer(d *db.DB, dbPath, manualPath string) (*tagUIServer, error) {
	s := &tagUIServer{
		db:         d,
		dbPath:     dbPath,
		manualPath: manualPath,
		listenHost: "127.0.0.1",
		byID:       map[int64]int{},
	}
	if err := s.reloadCache(); err != nil {
		return nil, err
	}
	return s, nil
}

// normalizeEnemySrcID 正規化敵技維基編號：波次 stage_waves.es_ids／stages.raw 保留
// 前導零（如 "07777"），而 skills.src_id 與 wiki_page 後綴可能不帶（"7777"）；
// 建立 enemyUsage 與查表都用同一鍵，避免兩邊形式不同導致使用次數恆為 0。
// 全為 0（"0"、"00"）時保留原值，避免變成空字串。
func normalizeEnemySrcID(id string) string {
	s := strings.TrimSpace(id)
	if s == "" {
		return ""
	}
	if trimmed := strings.TrimLeft(s, "0"); trimmed != "" {
		return trimmed
	}
	return s
}

func (s *tagUIServer) reloadCache() error {
	// 1) 一次掃描 cards、stage_waves 與 stages.raw 建立每個技能的實戰使用次數索引
	type usageRec struct {
		count   int
		samples []string
		seen    map[string]bool
	}
	addUsage := func(m map[string]*usageRec, key, label string) {
		if key == "" {
			return
		}
		rec := m[key]
		if rec == nil {
			rec = &usageRec{seen: map[string]bool{}}
			m[key] = rec
		}
		rec.count++
		if label != "" && !rec.seen[label] && len(rec.samples) < 8 {
			rec.seen[label] = true
			rec.samples = append(rec.samples, label)
		}
	}

	cardUsage := map[string]*usageRec{}
	cRows, err := s.db.SQL().Query(`SELECT id, name, COALESCE(active_skill,''), COALESCE(active_skill2,''), COALESCE(leader_skill,'') FROM cards ORDER BY id DESC`)
	if err != nil {
		return err
	}
	for cRows.Next() {
		var cid int
		var cname, a1, a2, l1 string
		if err := cRows.Scan(&cid, &cname, &a1, &a2, &l1); err != nil {
			cRows.Close()
			return err
		}
		label := fmt.Sprintf("#%d %s", cid, cname)
		for _, pair := range [][2]string{{"active", a1}, {"active", a2}, {"leader", l1}} {
			k := pair[0]
			sn := strings.TrimSpace(pair[1])
			if sn == "" {
				continue
			}
			addUsage(cardUsage, k+"|"+sn, label)
			if i := strings.IndexByte(sn, '/'); i > 0 {
				addUsage(cardUsage, k+"|"+strings.TrimSpace(sn[:i]), label)
			}
		}
	}
	cRows.Close()

	enemyUsage := map[string]*usageRec{}
	stageNames := map[int64]string{}
	stRows, err := s.db.SQL().Query(`SELECT id, name, COALESCE(raw,'') FROM stages`)
	if err != nil {
		return err
	}
	for stRows.Next() {
		var sid int64
		var sname, raw string
		if err := stRows.Scan(&sid, &sname, &raw); err != nil {
			stRows.Close()
			return err
		}
		stageNames[sid] = sname
		if raw != "" && strings.Contains(raw, "{") {
			var ann struct {
				SceneESIDs []string `json:"scene_es_ids"`
				ESIDs      []string `json:"es_ids"`
			}
			if json.Unmarshal([]byte(raw), &ann) == nil {
				for _, eid := range ann.SceneESIDs {
					addUsage(enemyUsage, normalizeEnemySrcID(eid), sname+" [場景]")
				}
				for _, eid := range ann.ESIDs {
					addUsage(enemyUsage, normalizeEnemySrcID(eid), sname+" [注釋]")
				}
			}
		}
	}
	stRows.Close()

	wRows, err := s.db.SQL().Query(`SELECT stage_id, COALESCE(es_ids,'') FROM stage_waves WHERE es_ids != '' AND es_ids != '[]'`)
	if err != nil {
		return err
	}
	for wRows.Next() {
		var sid int64
		var rawIDs string
		if err := wRows.Scan(&sid, &rawIDs); err != nil {
			wRows.Close()
			return err
		}
		var ids []string
		if json.Unmarshal([]byte(rawIDs), &ids) == nil {
			sn := stageNames[sid]
			for _, id := range ids {
				id = normalizeEnemySrcID(id)
				if id != "" {
					addUsage(enemyUsage, id, sn)
				}
			}
		}
	}
	wRows.Close()

	// 2) 讀取現有 skill_tags
	dbTagsBySkill := map[int64][]string{}
	tRows, err := s.db.SQL().Query(`SELECT skill_id, tag FROM skill_tags ORDER BY skill_id, tag`)
	if err != nil {
		return err
	}
	for tRows.Next() {
		var sid int64
		var tg string
		if err := tRows.Scan(&sid, &tg); err == nil {
			dbTagsBySkill[sid] = append(dbTagsBySkill[sid], tg)
		}
	}
	tRows.Close()

	// 3) 讀取所有技能並計算自動標籤、人工覆寫、使用次數與結構詞幹
	rows, err := s.db.SQL().Query(`SELECT id, src_id, kind, name, family, effect, detail, wiki_page FROM skills ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()

	var list []tagUISkill
	byID := map[int64]int{}
	var cnt tagUICounts
	for rows.Next() {
		var sk tagUISkill
		if err := rows.Scan(&sk.ID, &sk.SrcID, &sk.Kind, &sk.Name, &sk.Family, &sk.Effect, &sk.Detail, &sk.WikiPage); err != nil {
			return err
		}
		sk.DisplayName = parser.NormalizeWikiText(sk.Name)
		if sk.DisplayName == "" {
			sk.DisplayName = sk.Name
		}
		sk.IsScene = sk.Kind == "enemy" && (strings.HasPrefix(sk.WikiPage, "Template:WS") ||
			strings.HasPrefix(sk.WikiPage, "Template:特性#") ||
			strings.HasPrefix(sk.Family, "場景技能/"))
		sk.IsNonTactical = isNonTacticalSkill(sk)

		sk.AutoTags = computeAutoTagsOnly(sk.Kind, sk.SrcID, sk.Name, sk.Family, sk.Effect, sk.Detail)
		sk.Tags = dbTagsBySkill[sk.ID]
		if entry, ok := parser.LookupManualSkillTag(sk.Kind, sk.SrcID, sk.Name); ok {
			sk.Manual = &entry
			sk.Skip = entry.Skip
		}

		// 使用次數與來源樣本
		switch sk.Kind {
		case "enemy":
			var rec *usageRec
			if sk.SrcID != "" {
				rec = enemyUsage[normalizeEnemySrcID(sk.SrcID)]
			}
			if rec == nil {
				for _, prefix := range []string{"Template:WS", "Template:特性#", "Template:ES"} {
					if strings.HasPrefix(sk.WikiPage, prefix) {
						if r := enemyUsage[normalizeEnemySrcID(strings.TrimPrefix(sk.WikiPage, prefix))]; r != nil {
							rec = r
							break
						}
					}
				}
			}
			if rec != nil {
				sk.UsedCount = rec.count
				sk.UsedBy = rec.samples
			}
		case "active", "leader", "combo":
			k := sk.Kind
			if k == "combo" {
				k = "active"
			}
			if rec := cardUsage[k+"|"+sk.Name]; rec != nil {
				sk.UsedCount = rec.count
				sk.UsedBy = rec.samples
			}
		}

		sk.Stem = structuralStem(sk.Effect, sk.DisplayName)

		cnt.Total++
		if sk.IsScene {
			cnt.SceneSkills++
		}
		if sk.IsNonTactical {
			cnt.NonTactical++
		}
		if strings.TrimSpace(sk.Effect) == "" {
			cnt.EmptyEffect++
		}
		if sk.Manual != nil && !sk.Skip && (len(sk.Manual.AddTags) > 0 || len(sk.Manual.RemoveTags) > 0 || sk.Manual.Family != "" || sk.Manual.Note != "") {
			cnt.Manual++
		}
		if sk.Skip {
			cnt.Skipped++
		}
		if len(sk.Tags) == 0 && !sk.Skip && strings.TrimSpace(sk.Effect) != "" {
			if sk.IsScene {
				cnt.UntaggedScene++
			}
			if !sk.IsNonTactical {
				// 場景技能、掉落【…】與「沒有技能」屬於免標非戰術項目，不計入待標佇列。
				cnt.UntaggedAll++
				switch sk.Kind {
				case "enemy":
					cnt.UntaggedEnemy++
				case "leader":
					cnt.UntaggedLeader++
				default:
					cnt.UntaggedActive++
				}
			}
		}

		byID[sk.ID] = len(list)
		list = append(list, sk)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	s.skills = list
	s.byID = byID
	s.counts = cnt
	return nil
}

func computeAutoTagsOnly(kind, srcID, name, family, effect, detail string) []string {
	switch kind {
	case "enemy":
		tags := parser.DetectFamilies(name, family, effect+"\n"+detail)
		for _, t := range parser.EnemySkillRules.Extract(name + "\n" + effect + "\n" + detail) {
			tags = appendUniqueStrSliceUI(tags, t)
		}
		if fam := strings.TrimSpace(family); fam != "" && !strings.ContainsAny(fam, "/{}") &&
			!strings.HasPrefix(fam, "Template:") && parser.LinkFamilySlug(fam) == "" {
			tags = appendUniqueStrSliceUI(tags, fam)
		}
		return tags
	case "leader":
		return parser.LeaderSkillRules.Extract(effect)
	default:
		return parser.ActiveSkillRules.Extract(effect)
	}
}

func structuralStem(effect, displayName string) string {
	src := strings.TrimSpace(effect)
	if src == "" {
		src = strings.TrimSpace(displayName)
	}
	src = strings.ReplaceAll(src, "\n", " ")
	src = strings.Join(strings.Fields(src), "")
	src = reNormDigits.ReplaceAllString(src, "#")
	for _, pair := range [][2]string{
		{"水", "X"}, {"火", "X"}, {"木", "X"}, {"光", "X"}, {"暗", "X"}, {"心", "X"},
		{"神族", "R"}, {"魔族", "R"}, {"人類", "R"}, {"獸類", "R"}, {"龍類", "R"}, {"妖精類", "R"}, {"機械族", "R"},
	} {
		src = strings.ReplaceAll(src, pair[0], pair[1])
	}
	runes := []rune(src)
	if len(runes) > 36 {
		return string(runes[:36])
	}
	return src
}

func (s *tagUIServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/api/meta", s.handleMeta)
	mux.HandleFunc("/api/skills", s.handleSkills)
	mux.HandleFunc("/api/skill", s.handleSkillDetail)
	mux.HandleFunc("/api/skill/save", s.handleSave)
	mux.HandleFunc("/api/retag", s.handleRetag)
	return mux
}

// hostAllowed 回報 Host／Origin 的主機部分是否為本機或實際監聽位址：
// 防 DNS rebinding 把外部網域解析到 127.0.0.1 後以同源頁面呼叫寫入端點。
func (s *tagUIServer) hostAllowed(hostport string) bool {
	host := strings.TrimSpace(hostport)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "" {
		return false
	}
	if host == "localhost" || host == "::1" || strings.HasPrefix(host, "127.") {
		return true
	}
	listen := strings.ToLower(strings.Trim(strings.TrimSpace(s.listenHost), "[]"))
	if listen == "" {
		listen = "127.0.0.1"
	}
	if listen == "0.0.0.0" || listen == "::" {
		// 綁定全部介面時允許直接用 IP 連線（仍拒絕任意網域，防 DNS rebinding）。
		return net.ParseIP(host) != nil
	}
	return host == listen
}

// validateWriteRequest 驗證本機寫入端點的本源，擋下跨站 CSRF 與 DNS rebinding：
//   - requireJSON 時強制 Content-Type: application/json：跨站簡單請求無法帶這個
//     類型（會觸發 CORS 預檢，本機服務不回應），同源前端 fetch 本來就帶此檔頭。
//   - 瀏覽器送出的 Origin／Referer／Sec-Fetch-Site 必須指向同源且 Host 為本機。
//   - 三者皆無（curl、CLI、既有測試）視為非瀏覽器本機呼叫，維持可用；
//     現代瀏覽器的跨站 POST 必定帶 Origin（或至少 Referer／Sec-Fetch-Site）。
func (s *tagUIServer) validateWriteRequest(r *http.Request, requireJSON bool) (int, error) {
	if requireJSON {
		mt, _, err := mime.ParseMediaType(strings.TrimSpace(r.Header.Get("Content-Type")))
		if err != nil || mt != "application/json" {
			return http.StatusUnsupportedMediaType, errors.New("Content-Type 需為 application/json")
		}
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	referer := strings.TrimSpace(r.Header.Get("Referer"))
	site := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))
	if origin == "" && referer == "" && site == "" {
		return 0, nil
	}
	if !s.hostAllowed(r.Host) {
		return http.StatusForbidden, fmt.Errorf("拒絕非本機 Host（%s）的寫入請求", r.Host)
	}
	if site != "" && site != "same-origin" && site != "none" {
		return http.StatusForbidden, fmt.Errorf("拒絕跨站（Sec-Fetch-Site=%s）的寫入請求", site)
	}
	expected := "http://" + r.Host
	switch {
	case origin != "":
		if origin == "null" || !strings.EqualFold(origin, expected) {
			return http.StatusForbidden, fmt.Errorf("拒絕跨來源（%s）的寫入請求", origin)
		}
	case referer != "":
		u, err := url.Parse(referer)
		if err != nil || !strings.EqualFold(u.Scheme+"://"+u.Host, expected) {
			return http.StatusForbidden, errors.New("拒絕跨來源（Referer）的寫入請求")
		}
	case site == "none":
		// 導覽型請求（無 Origin／Referer）不是本頁的 fetch；寫入端點不接受。
		return http.StatusForbidden, errors.New("缺少 Origin／Referer，拒絕寫入請求")
	}
	return 0, nil
}

func (s *tagUIServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(tagUIHTML))
}

func (s *tagUIServer) handleMeta(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	catalog, families, err := s.buildTagCatalog()
	if err != nil {
		writeJSONErr(w, 500, err)
		return
	}
	writeJSONOK(w, map[string]any{
		"db_path":     s.dbPath,
		"manual_path": s.manualPath,
		"counts":      s.counts,
		"tags":        catalog,
		"families":    families,
	})
}

func (s *tagUIServer) buildTagCatalog() ([]tagCatalogItem, []string, error) {
	famGroup := map[string]string{}
	var families []string
	famSeen := map[string]bool{}
	for _, f := range parser.EnemyFamilies {
		famGroup[f.Slug] = "敵技・Group " + f.Group
		if f.Name != "" && !famSeen[f.Name] {
			famSeen[f.Name] = true
			families = append(families, f.Name)
		}
	}

	seen := map[string]bool{}
	var out []tagCatalogItem
	for _, t := range parser.Taxonomy {
		if seen[t.Slug] {
			continue
		}
		seen[t.Slug] = true
		grp := famGroup[t.Slug]
		if grp == "" {
			grp = classifyCardTagGroup(t.Slug, t.Kind)
		}
		out = append(out, tagCatalogItem{
			Slug:        t.Slug,
			Name:        t.Name,
			Kind:        t.Kind,
			Group:       grp,
			Description: t.Description,
			Src:         t.Src,
		})
	}
	// 加入跨家族敵技旗標
	for _, extra := range []tagCatalogItem{
		{Slug: "enemy-uncontrollable", Name: "無法控制", Kind: "enemy", Group: "敵技・跨家族旗標", Description: "敵人不受控制技能影響", Src: "rules"},
		{Slug: "enemy-ignores-reduction", Name: "敵方無視減傷", Kind: "enemy", Group: "敵技・跨家族旗標", Description: "敵人攻擊無視減傷效果", Src: "rules"},
		{Slug: "enemy-ignores-undying", Name: "敵方無視意志", Kind: "enemy", Group: "敵技・跨家族旗標", Description: "敵人攻擊無視意志不死", Src: "rules"},
	} {
		if !seen[extra.Slug] {
			seen[extra.Slug] = true
			out = append(out, extra)
		}
	}

	rows, err := s.db.SQL().Query(`SELECT slug, name, kind, family, description, src FROM tags ORDER BY kind, slug`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var slug, name, kind, fam, desc, src string
		if rows.Scan(&slug, &name, &kind, &fam, &desc, &src) == nil {
			if seen[slug] {
				continue
			}
			seen[slug] = true
			grp := "其他標籤"
			if kind == "enemy" {
				grp = "敵技・維基家族 / 自訂"
			} else if kind == "card" || kind == "active" || kind == "leader" {
				grp = classifyCardTagGroup(slug, kind)
			}
			out = append(out, tagCatalogItem{
				Slug:        slug,
				Name:        name,
				Kind:        kind,
				Group:       grp,
				Description: desc,
				Src:         src,
			})
		}
	}
	sort.Strings(families)
	return out, families, nil
}

func classifyCardTagGroup(slug, kind string) string {
	switch {
	case strings.HasPrefix(slug, "ignore-"):
		return "卡片・無視敵技"
	case strings.HasSuffix(slug, "-remove") || strings.HasSuffix(slug, "-handle") ||
		strings.HasSuffix(slug, "-protect") || strings.HasSuffix(slug, "-restore") ||
		strings.HasSuffix(slug, "-resistance") || slug == "unlock":
		return "卡片・解除 / 防護 / 處理"
	case strings.Contains(slug, "convert") || strings.HasPrefix(slug, "board-") ||
		strings.HasPrefix(slug, "attr-share-") || strings.HasPrefix(slug, "guaranteed-drop-") ||
		strings.Contains(slug, "rune") || slug == "free-arrange" || slug == "fixed-board" ||
		slug == "drop-lock" || slug == "restore-board":
		return "卡片・轉珠 / 版面 / 符石"
	case strings.Contains(slug, "damage") || strings.Contains(slug, "attack") ||
		strings.Contains(slug, "chase") || strings.Contains(slug, "defense-break") ||
		slug == "enemy-defense-down" || slug == "execute" || slug == "enemy-hp-drain" ||
		strings.Contains(slug, "combo") || strings.Contains(slug, "crit") ||
		strings.Contains(slug, "direct-") || slug == "single-to-all":
		return "卡片・攻勢 / 追打 / Combo"
	case strings.Contains(slug, "cd") || strings.Contains(slug, "ep") ||
		strings.Contains(slug, "heal") || strings.Contains(slug, "reduction") ||
		slug == "undying" || slug == "dodge" || slug == "lifesteal" ||
		strings.Contains(slug, "hp") || slug == "delay" || slug == "control" ||
		slug == "shield" || slug == "excited-status":
		return "卡片・CD / 回復 / 減傷生存"
	case kind == "leader":
		return "卡片・隊長技"
	default:
		return "卡片・其他"
	}
}

func (s *tagUIServer) handleSkills(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	scope := q.Get("scope")
	if scope == "" {
		scope = "untagged_enemy"
	}
	kw := strings.ToLower(strings.TrimSpace(q.Get("q")))
	sortBy := q.Get("sort")
	if sortBy == "" {
		sortBy = "usage"
	}
	usedOnly := q.Get("used_only") == "1" || q.Get("used_only") == "true"
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 300 {
		limit = 80
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var matched []tagUISkill
	for _, sk := range s.skills {
		if !matchScope(sk, scope) {
			continue
		}
		if usedOnly && sk.UsedCount == 0 {
			continue
		}
		if kw != "" {
			hay := strings.ToLower(sk.Name + "\n" + sk.DisplayName + "\n" + sk.SrcID + "\n" + sk.Family + "\n" + sk.Effect + "\n" + sk.Detail + "\n" + strings.Join(sk.Tags, " "))
			if !strings.Contains(hay, kw) {
				continue
			}
		}
		matched = append(matched, sk)
	}

	sort.Slice(matched, func(i, j int) bool {
		switch sortBy {
		case "id":
			return matched[i].ID < matched[j].ID
		case "src_id":
			ai, _ := strconv.Atoi(matched[i].SrcID)
			aj, _ := strconv.Atoi(matched[j].SrcID)
			if ai != aj {
				return ai < aj
			}
			return matched[i].ID < matched[j].ID
		default: // usage desc -> scene priority -> id desc
			if matched[i].UsedCount != matched[j].UsedCount {
				return matched[i].UsedCount > matched[j].UsedCount
			}
			if matched[i].IsScene != matched[j].IsScene {
				return matched[i].IsScene
			}
			return matched[i].ID > matched[j].ID
		}
	})

	total := len(matched)
	// 先夾制 offset 再算 end：否則 offset=MaxInt 時 offset+limit 會溢位成負數，
	// 繞過 end > total 的夾制而使 matched[offset:end] 越界 panic。
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end < offset || end > total {
		end = total
	}
	page := matched[offset:end]

	writeJSONOK(w, map[string]any{
		"total":  total,
		"offset": offset,
		"limit":  limit,
		"counts": s.counts,
		"items":  page,
	})
}

func isNonTacticalSkill(sk tagUISkill) bool {
	if sk.IsScene {
		return true
	}
	name := strings.TrimSpace(sk.DisplayName)
	rawName := strings.TrimSpace(sk.Name)
	return strings.HasPrefix(name, "掉落【") || strings.HasPrefix(rawName, "掉落【") ||
		name == "沒有技能" || rawName == "沒有技能"
}

func matchScope(sk tagUISkill, scope string) bool {
	hasEffect := strings.TrimSpace(sk.Effect) != ""
	untaggedTactical := len(sk.Tags) == 0 && !sk.Skip && hasEffect && !sk.IsNonTactical
	switch scope {
	case "untagged_all":
		return untaggedTactical
	case "untagged_enemy":
		return untaggedTactical && sk.Kind == "enemy"
	case "untagged_scene":
		return len(sk.Tags) == 0 && !sk.Skip && hasEffect && sk.IsScene
	case "scene":
		return sk.IsScene
	case "non_tactical":
		return sk.IsNonTactical
	case "untagged_active":
		return untaggedTactical && (sk.Kind == "active" || sk.Kind == "combo")
	case "untagged_leader":
		return untaggedTactical && sk.Kind == "leader"
	case "manual":
		return sk.Manual != nil && !sk.Skip
	case "skipped":
		return sk.Skip
	case "empty_effect":
		return !hasEffect
	case "all":
		return true
	default:
		return untaggedTactical
	}
}

func (s *tagUIServer) handleSkillDetail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONErr(w, 400, errors.New("缺少有效的技能 id"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	idx, ok := s.byID[id]
	if !ok {
		writeJSONErr(w, 404, fmt.Errorf("找不到技能 %d", id))
		return
	}
	sk := s.skills[idx]

	var similar []tagUISkill
	if sk.Stem != "" {
		for _, cand := range s.skills {
			if cand.ID == sk.ID || cand.Kind != sk.Kind {
				continue
			}
			if cand.Stem == sk.Stem || (utf8.RuneCountInString(sk.Stem) >= 8 && strings.HasPrefix(cand.Stem, string([]rune(sk.Stem)[:8]))) {
				similar = append(similar, cand)
				if len(similar) >= 40 {
					break
				}
			}
		}
	}

	catalog, _, _ := s.buildTagCatalog()
	suggested := suggestTagsForSkill(sk, catalog)

	writeJSONOK(w, map[string]any{
		"skill":          sk,
		"similar":        similar,
		"suggested_tags": suggested,
	})
}

func suggestTagsForSkill(sk tagUISkill, catalog []tagCatalogItem) []tagCatalogItem {
	text := strings.ToLower(sk.DisplayName + "\n" + sk.Effect + "\n" + sk.Detail)
	normText := strings.ReplaceAll(strings.ReplaceAll(text, " ", ""), "\n", "")

	type scored struct {
		item  tagCatalogItem
		score int
	}
	var res []scored
	for _, it := range catalog {
		if sk.Kind == "enemy" && it.Kind != "enemy" {
			continue
		}
		if sk.Kind != "enemy" && it.Kind == "enemy" {
			continue
		}
		score := 0
		nm := strings.ToLower(strings.TrimSpace(it.Name))
		if nm != "" {
			if strings.Contains(normText, nm) {
				score += 10
			} else {
				// 比對常見短詞根（無視X、解除X、每回X）
				for _, prefix := range []string{"無視", "解除", "防", "每回合", "隨機"} {
					nm = strings.TrimPrefix(nm, prefix)
				}
				if utf8.RuneCountInString(nm) >= 2 && strings.Contains(normText, nm) {
					score += 5
				}
			}
		}
		// 補充語意聯想（例如 霧化 -> 迷霧 / 隱藏；減半 -> 弱攻；禁消 -> 符石禁消）
		for _, hint := range semanticHints {
			if it.Slug == hint.slug {
				for _, kw := range hint.kws {
					if strings.Contains(normText, kw) {
						score += 6
					}
				}
			}
		}
		if score > 0 {
			if it.Src != "wiki" {
				score += 5
			}
			res = append(res, scored{item: it, score: score})
		}
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].score != res[j].score {
			return res[i].score > res[j].score
		}
		return res[i].item.Slug < res[j].item.Slug
	})
	var out []tagCatalogItem
	for i := 0; i < len(res) && i < 10; i++ {
		out = append(out, res[i].item)
	}
	return out
}

var semanticHints = []struct {
	slug string
	kws  []string
}{
	{"hidden-runes", []string{"霧化", "迷霧", "漆黑"}},
	{"fog-remove", []string{"霧化", "迷霧"}},
	{"burning", []string{"燃燒", "煉獄之火", "燒"}},
	{"damage-down", []string{"攻擊減半", "攻擊力減至", "弱攻"}},
	{"skill-lock", []string{"封鎖", "技能封印", "無法使用主動"}},
	{"member-attack-restrict", []string{"攻擊封印", "無法發動攻擊", "不能發動攻擊"}},
	{"heal-zero", []string{"無法提升當前生命力", "無法進行回復", "回復力變0", "回復力變為0"}},
	{"percent-hp-drain", []string{"扣除召喚師", "扣血"}},
	{"self-hp-drain", []string{"扣除總生命力", "消耗召喚師"}},
	{"electrified-rune", []string{"電擊"}},
	{"frozen-rune", []string{"凍結", "結冰"}},
	{"petrified-rune", []string{"石化"}},
	{"weathered-rune", []string{"風化"}},
	{"attack-up", []string{"攻擊力提升", "攻擊力倍增", "攻擊力變"}},
	{"damage-reduction", []string{"所受傷害減少", "減少所受傷害"}},
	{"move-time-extend", []string{"移動符石時間延長", "延長移動符石時間"}},
	{"enemy-cd-change", []string{"首次攻擊變為cd", "攻擊頻率變為cd", "首攻cd"}},
	{"delay", []string{"行動cd+", "延遲"}},
	{"illusion", []string{"迷惑", "偽裝成", "無法看透符石", "移形換影"}},
	{"ignore-shadow-shift", []string{"移形換影"}},
	{"enemy-damage-reduction-state", []string{"減傷99", "減傷95", "減傷90", "減傷狀態", "減少99%所受傷害"}},
	{"ignore-enemy-damage-reduction", []string{"減傷狀態"}},
	{"leader-skill-nullify", []string{"隊長技失效", "隊長技封鎖", "不能發動隊長"}},
	{"startup-defense-shield", []string{"啟動盾", "啟動防禦盾"}},
	{"enemy-defense-down", []string{"防禦力減少", "防禦力減至0", "防禦力變0"}},
	{"execute", []string{"即殺"}},
	{"enemy-hp-drain", []string{"消耗敵方", "消耗敵人"}},
	{"race-rune-convert", []string{"機械族符石", "人族符石", "神族符石", "魔族符石", "妖族符石", "龍類符石", "獸類符石", "種族符石"}},
	{"enemy-invincible", []string{"無敵", "攻擊傷害無效", "不會受到任何傷害"}},
	{"enemy-regen-eternal", []string{"無限回復", "即效永生", "攻後復甦", "移除復甦"}},
	{"board-obstacle", []string{"墨汁", "咖啡噴發"}},
	{"status-slot-occupy", []string{"精靈守護狀態", "寶石狀態"}},
	{"reducible-hp-drain", []string{"嗜血狂刀", "受減傷或增傷效果影響"}},
}

type saveSkillReq struct {
	SkillIDs   []int64  `json:"skill_ids"`
	AddTags    []string `json:"add_tags"`
	RemoveTags []string `json:"remove_tags"`
	Family     string   `json:"family"`
	Skip       bool     `json:"skip"`
	Note       string   `json:"note"`
	Clear      bool     `json:"clear"`
	NewTag     *struct {
		Slug        string `json:"slug"`
		Name        string `json:"name"`
		Kind        string `json:"kind"`
		Description string `json:"description"`
	} `json:"new_tag,omitempty"`
}

func (s *tagUIServer) handleSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONErr(w, 405, errors.New("請使用 POST"))
		return
	}
	if status, verr := s.validateWriteRequest(r, true); verr != nil {
		writeJSONErr(w, status, verr)
		return
	}
	var req saveSkillReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONErr(w, 400, fmt.Errorf("JSON 格式錯誤: %w", err))
		return
	}
	if len(req.SkillIDs) == 0 {
		writeJSONErr(w, 400, errors.New("請提供至少一個 skill_ids"))
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if req.NewTag != nil && strings.TrimSpace(req.NewTag.Slug) != "" {
		slug := strings.TrimSpace(strings.ToLower(req.NewTag.Slug))
		name := strings.TrimSpace(req.NewTag.Name)
		kind := strings.TrimSpace(req.NewTag.Kind)
		if !reValidSlug.MatchString(slug) {
			writeJSONErr(w, 400, errors.New("標籤 slug 需為小寫英文、數字或連字號（2–63 字元）"))
			return
		}
		if name == "" {
			writeJSONErr(w, 400, errors.New("請輸入標籤中文名稱"))
			return
		}
		if kind != "enemy" && kind != "card" {
			kind = "card"
		}
		if err := s.db.EnsureTags([]model.Tag{{
			Slug:        slug,
			Name:        name,
			Kind:        kind,
			Family:      name,
			Description: strings.TrimSpace(req.NewTag.Description),
			Src:         "manual",
		}}); err != nil {
			writeJSONErr(w, 500, err)
			return
		}
		req.AddTags = appendUniqueStrSliceUI(req.AddTags, slug)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	var updates []parser.ManualSkillEntry
	var refreshedIDs []int64
	for _, sid := range req.SkillIDs {
		idx, ok := s.byID[sid]
		if !ok {
			continue
		}
		sk := s.skills[idx]
		refreshedIDs = append(refreshedIDs, sid)
		if req.Clear {
			updates = append(updates, parser.ManualSkillEntry{
				Kind:  sk.Kind,
				SrcID: sk.SrcID,
				Name:  sk.Name,
			})
			continue
		}
		updates = append(updates, parser.ManualSkillEntry{
			Kind:       sk.Kind,
			SrcID:      sk.SrcID,
			Name:       sk.Name,
			AddTags:    req.AddTags,
			RemoveTags: req.RemoveTags,
			Family:     strings.TrimSpace(req.Family),
			Skip:       req.Skip,
			Note:       strings.TrimSpace(req.Note),
			UpdatedAt:  now,
		})
	}
	if len(refreshedIDs) == 0 {
		writeJSONErr(w, 404, errors.New("找不到對應的技能 ID"))
		return
	}

	if err := parser.SaveManualEntriesFile(s.manualPath, updates); err != nil {
		writeJSONErr(w, 500, err)
		return
	}
	updatedCards, err := s.db.RefreshSkillsIncremental(refreshedIDs)
	if err != nil {
		writeJSONErr(w, 500, err)
		return
	}
	if err := s.reloadCache(); err != nil {
		writeJSONErr(w, 500, err)
		return
	}
	writeJSONOK(w, map[string]any{
		"saved":         len(refreshedIDs),
		"updated_cards": updatedCards,
		"counts":        s.counts,
	})
}

func (s *tagUIServer) handleRetag(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONErr(w, 405, errors.New("請使用 POST"))
		return
	}
	if status, verr := s.validateWriteRequest(r, false); verr != nil {
		writeJSONErr(w, status, verr)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := parser.LoadManualTagsFile(s.manualPath); err != nil {
		writeJSONErr(w, 500, err)
		return
	}
	sum, err := s.db.RetagAll(db.RetagOptions{})
	if err != nil {
		writeJSONErr(w, 500, err)
		return
	}
	if err := s.reloadCache(); err != nil {
		writeJSONErr(w, 500, err)
		return
	}
	writeJSONOK(w, map[string]any{
		"summary": sum,
		"counts":  s.counts,
	})
}

func writeJSONOK(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeJSONErr(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func appendUniqueStrSliceUI(list []string, v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return list
	}
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

var _ = sql.ErrNoRows
var _ embed.FS
