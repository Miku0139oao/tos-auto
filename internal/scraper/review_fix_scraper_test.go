package scraper

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/wiki"
)

func openScraperTestDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// F58：波次 es=<N> 對應以 Template:ES<N> 頁面編號為權威，舊版錯誤的 src_id
// 不得再覆寫其他 ES 鍵；非 ES 頁才退回 src_id。
func TestResolveESNamesUsesESPageNumber(t *testing.T) {
	d := openScraperTestDB(t)
	if err := d.UpsertSkills([]model.Skill{
		{Name: "首消28顆符石盾", Kind: "enemy", SrcID: "7093", WikiPage: "Template:ES7093"},
		{Name: "首消29顆符石盾", Kind: "enemy", SrcID: "7093", WikiPage: "Template:ES7094"}, // 舊版誤植 src_id
		{Name: "首消水符石盾", Kind: "enemy", SrcID: "909", WikiPage: "Template:首消水符石盾"},
		{Name: "首消全水盾", Kind: "enemy", SrcID: "908", WikiPage: "Template:ES909"},
		{Name: "場景技能X", Kind: "enemy", SrcID: "3150", WikiPage: "Template:WS3150"},
	}); err != nil {
		t.Fatalf("UpsertSkills: %v", err)
	}
	s := &Scraper{db: d}
	stages := []model.Stage{{Waves: []model.Wave{{ESIDs: []string{"7093", "7094", "909", "3150", "9999"}}}}}
	s.resolveESNames(stages)
	want := []string{"首消28顆符石盾", "首消29顆符石盾", "首消全水盾", "場景技能X", ""}
	got := stages[0].Waves[0].ESNames
	if len(got) != len(want) {
		t.Fatalf("ESNames = %v，want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("ESNames[%d] = %q，want %q（全部：%v）", i, got[i], want[i], got)
		}
	}
}

// F59/F60：子頁引用與空白變體以 DB 既有技能解析為正式名稱（不依賴本輪批次）。
func TestResolveSkillRefsUsesDB(t *testing.T) {
	d := openScraperTestDB(t)
	if err := d.UpsertSkills([]model.Skill{
		{Name: "聖劍", Kind: "active", WikiPage: "Template:聖劍/2621", Effect: "x"},
		{Name: "十刑之怒 ‧ 神", Kind: "leader", WikiPage: "Template:十刑之怒 ‧ 神", Effect: "y"},
	}); err != nil {
		t.Fatalf("UpsertSkills: %v", err)
	}
	cards := []model.Card{
		{ID: 1, ActiveSkill: "聖劍/2621", LeaderSkill: "十刑之怒_‧_神", ActiveSkill2: "未知\u3000技能"},
		{ID: 2, LeaderSkill: "聖劍"}, // 去 /subpage 基底名
	}
	s := &Scraper{db: d}
	s.resolveSkillRefs(cards, nil, nil)
	if cards[0].ActiveSkill != "聖劍" || cards[0].LeaderSkill != "十刑之怒 ‧ 神" || cards[0].ActiveSkill2 != "未知 技能" {
		t.Fatalf("resolveSkillRefs cards[0] = %+v", cards[0])
	}
	if cards[1].LeaderSkill != "聖劍" {
		t.Fatalf("resolveSkillRefs cards[1] = %+v", cards[1])
	}
}

// F59：增量更新（只處理變更卡片）也要解析子頁技能引用，不能把「聖劍/2621」原樣寫回 DB。
func TestRunIncrementalResolvesSubpageSkillRefs(t *testing.T) {
	d := openScraperTestDB(t)
	if err := d.UpsertSkills([]model.Skill{
		{Name: "聖劍", Kind: "active", WikiPage: "Template:聖劍/2621", Effect: "造成傷害"},
	}); err != nil {
		t.Fatalf("UpsertSkills: %v", err)
	}
	cardPage := `{{召喚獸|id=999|name=測試卡|attr=水|skill=聖劍/2621|lskill=十刑之怒_‧_神}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.PostForm.Get("list") {
		case "recentchanges":
			io.WriteString(w, `{"query":{"recentchanges":[{"type":"edit","ns":10,"title":"Template:999","timestamp":"2026-12-20T00:00:00Z"}]}}`)
			return
		}
		switch r.PostForm.Get("prop") {
		case "revisions":
			fmt.Fprintf(w, `{"query":{"pages":[{"title":"Template:999","revisions":[{"timestamp":"2026-12-20T00:00:00Z","slots":{"main":{"content":%q}}}]}]}}`, cardPage)
		case "redirects":
			io.WriteString(w, `{"query":{"pages":[]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s := New(d, Options{Only: map[string]bool{"cards": true}, Days: 1, Logf: t.Logf})
	s.client = &wiki.Client{BaseURL: srv.URL, HTTP: srv.Client(), MinInterval: 0, MaxRetries: 0, UserAgent: "test"}
	if _, err := s.RunIncremental(context.Background()); err != nil {
		t.Fatalf("RunIncremental: %v", err)
	}
	var active, leader string
	if err := d.SQL().QueryRow(`SELECT active_skill, leader_skill FROM cards WHERE id = 999`).Scan(&active, &leader); err != nil {
		t.Fatalf("讀取卡片: %v", err)
	}
	if active != "聖劍" {
		t.Errorf("cards.active_skill = %q，want 聖劍（子頁引用應解析）", active)
	}
	if leader != "十刑之怒 ‧ 神" {
		t.Errorf("cards.leader_skill = %q，want 十刑之怒 ‧ 神（空白應正規化）", leader)
	}
}

const newStagePage = `{{地下城子關卡數據|name=新關卡 地獄級|attr={{A|A}}|sta=50|battle=7|exp=5000}}
==新關卡 地獄級==
{{地下城信息|sta=50|battle=7|exp=5000}}
{{關卡數據標題}}
{{關卡數據|367|stage=1|damage=7752|turn=2|hp=1086570|def=660|coin=100|es=853}}
{{通關獎勵}}`

func seedStage(t *testing.T, d *db.DB, page, name string) {
	t.Helper()
	if err := d.UpsertStages([]model.Stage{{
		Page: page, Name: name, Category: "地獄級",
		Waves: []model.Wave{{Idx: 0, EnemyName: "x", ESIDs: []string{"853"}}},
	}}); err != nil {
		t.Fatalf("UpsertStages: %v", err)
	}
}

func stageExists(t *testing.T, d *db.DB, page string) bool {
	t.Helper()
	var n int
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM stages WHERE page = ?`, page).Scan(&n); err != nil {
		t.Fatalf("查詢 stages: %v", err)
	}
	return n > 0
}

// F61：recentchanges 的 log 類型（刪除）要清掉被刪頁面的子關卡。
func TestRunIncrementalDeleteLogPrunesStages(t *testing.T) {
	d := openScraperTestDB(t)
	seedStage(t, d, "OldPage", "舊關卡 地獄級")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("list") == "recentchanges" {
			io.WriteString(w, `{"query":{"recentchanges":[{"type":"log","ns":0,"title":"OldPage","timestamp":"2026-12-20T00:00:00Z","logtype":"delete","logaction":"delete","logparams":{}}]}}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	s := New(d, Options{Only: map[string]bool{"stages": true}, Days: 1, Logf: t.Logf})
	s.client = &wiki.Client{BaseURL: srv.URL, HTTP: srv.Client(), MinInterval: 0, MaxRetries: 0, UserAgent: "test"}
	if _, err := s.RunIncremental(context.Background()); err != nil {
		t.Fatalf("RunIncremental: %v", err)
	}
	if stageExists(t, d, "OldPage") {
		t.Fatal("刪除日誌頁面的子關卡未被清理")
	}
}

// F61：移動日誌要清掉舊標題、抓取新標題。
func TestRunIncrementalMoveLogPrunesOldAndFetchesNew(t *testing.T) {
	d := openScraperTestDB(t)
	seedStage(t, d, "OldPage", "舊關卡 地獄級")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.PostForm.Get("list") {
		case "recentchanges":
			io.WriteString(w, `{"query":{"recentchanges":[{"type":"log","ns":0,"title":"OldPage","timestamp":"2026-12-20T00:00:00Z","logtype":"move","logaction":"move","logparams":{"target_ns":0,"target_title":"NewPage"}}]}}`)
			return
		}
		switch r.PostForm.Get("prop") {
		case "revisions":
			fmt.Fprintf(w, `{"query":{"pages":[{"title":"NewPage","revisions":[{"timestamp":"2026-12-20T00:00:00Z","slots":{"main":{"content":%q}}}]}]}}`, newStagePage)
		case "redirects":
			io.WriteString(w, `{"query":{"pages":[]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s := New(d, Options{Only: map[string]bool{"stages": true}, Days: 1, Logf: t.Logf})
	s.client = &wiki.Client{BaseURL: srv.URL, HTTP: srv.Client(), MinInterval: 0, MaxRetries: 0, UserAgent: "test"}
	if _, err := s.RunIncremental(context.Background()); err != nil {
		t.Fatalf("RunIncremental: %v", err)
	}
	if stageExists(t, d, "OldPage") {
		t.Fatal("移動後的舊標題子關卡未清理")
	}
	if !stageExists(t, d, "NewPage") {
		t.Fatal("移動後的新標題子關卡未寫入")
	}
}

// F61：全量抓取的清理也要清掉 DB 中已不在維基關卡頁清單的舊頁面（刪除／移動殘留）。
func TestRunFullPrunesStagePagesNoLongerListed(t *testing.T) {
	d := openScraperTestDB(t)
	seedStage(t, d, "GonePage", "已刪關卡 地獄級")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.PostForm.Get("list") {
		case "allpages": // discoverCardTitles（Only stages 不會呼叫，但保留相容）
			io.WriteString(w, `{"query":{"allpages":[]}}`)
			return
		case "embeddedin": // discoverStageTitles → 只剩 NewPage
			io.WriteString(w, `{"query":{"embeddedin":[{"title":"NewPage","ns":0}]}}`)
			return
		}
		switch r.PostForm.Get("prop") {
		case "revisions":
			fmt.Fprintf(w, `{"query":{"pages":[{"title":"NewPage","revisions":[{"timestamp":"2026-12-20T00:00:00Z","slots":{"main":{"content":%q}}}]}]}}`, newStagePage)
		case "redirects":
			io.WriteString(w, `{"query":{"pages":[]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s := New(d, Options{Only: map[string]bool{"stages": true}, Logf: t.Logf})
	s.client = &wiki.Client{BaseURL: srv.URL, HTTP: srv.Client(), MinInterval: 0, MaxRetries: 0, UserAgent: "test"}
	if _, err := s.RunFull(context.Background()); err != nil {
		t.Fatalf("RunFull: %v", err)
	}
	if stageExists(t, d, "GonePage") {
		t.Fatal("全量抓取未清掉已不在維基頁面清單的舊子關卡")
	}
	if !stageExists(t, d, "NewPage") {
		t.Fatal("全量抓取未寫入目前列舉的 NewPage")
	}
}
