package refresh

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/forum"
	"github.com/Miku0139oao/tos-auto/internal/official"
)

func TestLockReentry(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "refresh.lock")
	release, err := AcquireLock(lock)
	if err != nil {
		t.Fatalf("第一次取得鎖: %v", err)
	}
	if _, err := AcquireLock(lock); err == nil {
		t.Fatal("鎖被持有時第二次取得應失敗")
	}
	release()
	release2, err := AcquireLock(lock)
	if err != nil {
		t.Fatalf("釋放後應可再次取得: %v", err)
	}
	release2()
}

func TestLockStale(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "refresh.lock")
	if err := os.WriteFile(lock, []byte("pid=1"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-lockStaleAfter - time.Minute)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	release, err := AcquireLock(lock)
	if err != nil {
		t.Fatalf("過期鎖應被清除並重新取得: %v", err)
	}
	release()
}

func TestCanaryOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<a id="snA_123456" href="C.php?bsn=23805&amp;snA=123456"><div class="b-list"><h4>測試文章標題</h4></div></a><!--PARA-->END`)
	}))
	defer srv.Close()

	client := forum.NewClient()
	client.Base = srv.URL
	client.MinInterval = 0
	res, err := canaryWith(context.Background(), client)
	if err != nil {
		t.Fatalf("canary: %v", err)
	}
	if res.Refs != 1 {
		t.Fatalf("Refs = %d，want 1", res.Refs)
	}
}

func TestCanaryEmptyListing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "maintenance")
	}))
	defer srv.Close()

	client := forum.NewClient()
	client.Base = srv.URL
	client.MinInterval = 0
	if _, err := canaryWith(context.Background(), client); err == nil {
		t.Fatal("解析 0 筆應回錯")
	}
}

func TestCanaryHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	client := forum.NewClient()
	client.Base = srv.URL
	client.MinInterval = 0
	if _, err := canaryWith(context.Background(), client); err == nil {
		t.Fatal("HTTP 500 應回錯")
	}
}

func TestWikiKinds(t *testing.T) {
	if kinds, skip := wikiKinds(Options{}); kinds != nil || skip {
		t.Fatalf("預設應處理全部，got kinds=%v skip=%v", kinds, skip)
	}
	if _, skip := wikiKinds(Options{SkipCards: true, SkipStages: true}); !skip {
		t.Fatal("兩者皆跳過時應 skip 整個維基階段")
	}
	kinds, _ := wikiKinds(Options{SkipCards: true})
	if len(kinds) != 1 || !kinds["stages"] {
		t.Fatalf("skip-cards 應只留 stages，got %v", kinds)
	}
	kinds, _ = wikiKinds(Options{SkipStages: true})
	if len(kinds) != 3 || !kinds["cards"] || !kinds["skills"] || !kinds["enemies"] {
		t.Fatalf("skip-stages 應只留 cards/skills/enemies，got %v", kinds)
	}
}

func TestRunWeeklyOfficialSkipped(t *testing.T) {
	dir := t.TempDir()
	sum, err := RunWeekly(context.Background(), Options{
		DBPath:       filepath.Join(dir, "tos.db"),
		SkipCards:    true,
		SkipStages:   true,
		SkipForum:    true,
		SkipTeam:     true,
		SkipOfficial: true,
		Logf:         t.Logf,
	})
	if err != nil {
		t.Fatalf("RunWeekly: %v", err)
	}
	if !sum.OK {
		t.Fatalf("跳過全部階段應成功：%+v", sum)
	}
	want := []string{"wiki", "official", "team_skills", "forum"}
	if len(sum.Stages) != len(want) {
		t.Fatalf("階段數 = %d，want %d（%+v）", len(sum.Stages), len(want), sum.Stages)
	}
	for i, name := range want {
		if sum.Stages[i].Name != name {
			t.Errorf("第 %d 個階段 = %s，want %s（順序 wiki→official→team_skills→forum）", i, sum.Stages[i].Name, name)
		}
		if !sum.Stages[i].Skipped {
			t.Errorf("階段 %s 應為 Skipped", name)
		}
	}
}

func TestRunWeeklyOfficialUnconfigured(t *testing.T) {
	t.Setenv("TOS_OFFICIAL_VERSION", "")
	t.Setenv("TOS_OFFICIAL_VERSION_KEY", "")
	t.Setenv("TOS_OFFICIAL_SOURCE", "")
	dir := t.TempDir()
	sum, err := RunWeekly(context.Background(), Options{
		DBPath:     filepath.Join(dir, "tos.db"),
		SkipCards:  true,
		SkipStages: true,
		SkipForum:  true,
		SkipTeam:   true,
		Logf:       t.Logf,
	})
	if err != nil {
		t.Fatalf("RunWeekly: %v", err)
	}
	if !sum.OK {
		t.Fatalf("未設定官方版本應 skip 而非失敗：%+v", sum)
	}
	for _, st := range sum.Stages {
		if st.Name == "official" && !st.Skipped {
			t.Fatalf("official 應為 Skipped：%+v", st)
		}
	}
}

func TestRunWeeklyOfficialFailureIsolated(t *testing.T) {
	t.Setenv("TOS_OFFICIAL_VERSION", "2026.701")
	t.Setenv("TOS_OFFICIAL_VERSION_KEY", "ZTdhOTc1YjliYzQx")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusNotFound)
	}))
	defer srv.Close()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "tos.db")
	sum, err := RunWeekly(context.Background(), Options{
		DBPath:     dbPath,
		SkipCards:  true,
		SkipStages: true,
		SkipForum:  true,
		SkipTeam:   true,
		Official:   official.Options{Source: srv.URL},
		Logf:       t.Logf,
	})
	if err == nil {
		t.Fatal("official 來源失敗應讓 RunWeekly 回錯")
	}
	if sum.OK {
		t.Fatal("sum.OK 應為 false")
	}
	found := false
	for _, st := range sum.Stages {
		if st.Name == "official" {
			found = true
			if st.Err == "" {
				t.Fatalf("official 階段應有錯誤：%+v", st)
			}
		}
	}
	if !found {
		t.Fatal("Summary 缺少 official 階段")
	}
	q, qerr := db.OpenQuery(dbPath)
	if qerr != nil {
		t.Fatal(qerr)
	}
	defer q.Close()
	var v string
	if err := q.SQL().QueryRow(`SELECT value FROM meta WHERE key = 'refresh_ok_at'`).Scan(&v); err == nil {
		t.Fatalf("失敗時不應寫入 refresh_ok_at（%q）", v)
	}
}

func TestRunOfficialUnconfigured(t *testing.T) {
	t.Setenv("TOS_OFFICIAL_VERSION", "")
	t.Setenv("TOS_OFFICIAL_VERSION_KEY", "")
	t.Setenv("TOS_OFFICIAL_SOURCE", "")
	sum, err := RunOfficial(context.Background(), Options{
		DBPath: filepath.Join(t.TempDir(), "tos.db"),
		Logf:   t.Logf,
	})
	if err != nil {
		t.Fatalf("RunOfficial: %v", err)
	}
	if len(sum.Stages) != 1 || sum.Stages[0].Name != "official" || !sum.Stages[0].Skipped {
		t.Fatalf("未設定版本時應只有一個 Skipped 的 official 階段：%+v", sum.Stages)
	}
}

func TestRunWeeklyRequiresDBPath(t *testing.T) {
	if _, err := RunWeekly(context.Background(), Options{}); err == nil {
		t.Fatal("空 DBPath 應回錯")
	}
}

func TestRunWeeklyLocked(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "refresh.lock")
	release, err := AcquireLock(lock)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := RunWeekly(context.Background(), Options{DBPath: filepath.Join(dir, "x.db"), LockPath: lock}); err == nil {
		t.Fatal("鎖被持有時 RunWeekly 應立即失敗")
	}
}

// TestRunWeeklyTeamOnlyE2E 是需網路的選擇性端到端測試：只跑隊伍技階段
// （維基與論壇皆跳過），驗證鎖、DB 寫入與 meta 標記的整體流程。
// 執行方式：TOS_REFRESH_E2E=1 go test ./internal/refresh -run TeamOnlyE2E -v
func TestRunWeeklyTeamOnlyE2E(t *testing.T) {
	if os.Getenv("TOS_REFRESH_E2E") == "" {
		t.Skip("設 TOS_REFRESH_E2E=1 才跑（需網路）")
	}
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "tos.db")
	sum, err := RunWeekly(context.Background(), Options{
		DBPath:       dbPath,
		SkipCards:    true,
		SkipStages:   true,
		SkipForum:    true,
		SkipOfficial: true,
		Logf:         t.Logf,
	})
	if err != nil {
		t.Fatalf("RunWeekly: %v", err)
	}
	if !sum.OK {
		t.Fatalf("RunWeekly 未成功：%+v", sum)
	}
	q, err := db.OpenQuery(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	var n int64
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM team_skills`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n < 4000 {
		t.Fatalf("team_skills = %d，預期 >= 4000", n)
	}
	var v string
	if err := q.SQL().QueryRow(`SELECT value FROM meta WHERE key = 'refresh_ok_at'`).Scan(&v); err != nil || v == "" {
		t.Fatalf("refresh_ok_at 未寫入（err=%v）", err)
	}
}
