package refresh

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/extreme"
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
	want := []string{"wiki", "official", "floor_scripts", "floor_preview", "team_skills", "forum"}
	if len(sum.Stages) != len(want) {
		t.Fatalf("階段數 = %d，want %d（%+v）", len(sum.Stages), len(want), sum.Stages)
	}
	for i, name := range want {
		if sum.Stages[i].Name != name {
			t.Errorf("第 %d 個階段 = %s，want %s（順序 wiki→official→floor_scripts→floor_preview→team_skills→forum）", i, sum.Stages[i].Name, name)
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
	if len(sum.Stages) != 2 || sum.Stages[0].Name != "official" || !sum.Stages[0].Skipped {
		t.Fatalf("未設定版本時應有 Skipped 的 official 階段：%+v", sum.Stages)
	}
	if sum.Stages[1].Name != "floor_scripts" || !sum.Stages[1].Skipped {
		t.Fatalf("未設定版本時 floor_scripts 應為 Skipped：%+v", sum.Stages)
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

func TestDeltaSince(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	overlap := 6 * time.Hour

	// 從未成功 → 回退 Days 天窗（預設 8 天）。
	if got, want := deltaSince(time.Time{}, now, 0, overlap), now.AddDate(0, 0, -8); !got.Equal(want) {
		t.Fatalf("never: got %v, want %v", got, want)
	}
	// 上次 2 小時前 → 起點＝上次往前 6 小時。
	last := now.Add(-2 * time.Hour)
	if got, want := deltaSince(last, now, 8, overlap), last.Add(-overlap); !got.Equal(want) {
		t.Fatalf("recent: got %v, want %v", got, want)
	}
	// 上次 20 天前 → 夾到 days 天窗底線。
	old := now.AddDate(0, 0, -20)
	if got, want := deltaSince(old, now, 8, overlap), now.AddDate(0, 0, -8); !got.Equal(want) {
		t.Fatalf("stale: got %v, want %v", got, want)
	}
	// days 自訂 → 底線跟着調整。
	if got, want := deltaSince(old, now, 2, overlap), now.AddDate(0, 0, -2); !got.Equal(want) {
		t.Fatalf("custom days: got %v, want %v", got, want)
	}
	// 未來時間超過 overlap（時鐘偏移）→ 夾到 now；未超過則仍取 last-overlap。
	if got := deltaSince(now.Add(7*time.Hour), now, 8, overlap); !got.Equal(now) {
		t.Fatalf("future: got %v, want %v", got, now)
	}
	if got, want := deltaSince(now.Add(time.Hour), now, 8, overlap), now.Add(-5*time.Hour); !got.Equal(want) {
		t.Fatalf("near future: got %v, want %v", got, want)
	}
}

// TestSyncEventFloorsNoEvents 驗證沒有進行中的佈告任務樓層時，活動快掃直接
// 略過、不發任何網路請求。
func TestSyncEventFloorsNoEvents(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	var logs []string
	n, err := syncEventFloors(context.Background(), database, Options{},
		"2026.701", "vk", func(format string, args ...any) {
			logs = append(logs, fmt.Sprintf(format, args...))
		})
	if err != nil {
		t.Fatalf("syncEventFloors: %v", err)
	}
	if n != 0 {
		t.Fatalf("沒有活動樓層時 rows = %d, want 0", n)
	}
	if len(logs) == 0 || !strings.Contains(logs[0], "沒有進行中") {
		t.Fatalf("缺少略過日誌：%v", logs)
	}
}

// TestRunEventsUnconfigured 驗證未設定官方版本時活動快掃為 Skipped（不告警）。
func TestRunEventsUnconfigured(t *testing.T) {
	t.Setenv("TOS_OFFICIAL_VERSION", "")
	t.Setenv("TOS_OFFICIAL_VERSION_KEY", "")
	t.Setenv("TOS_OFFICIAL_SOURCE", "")
	sum, err := RunEvents(context.Background(), Options{
		DBPath: filepath.Join(t.TempDir(), "tos.db"),
		Logf:   t.Logf,
	})
	if err != nil {
		t.Fatalf("RunEvents: %v", err)
	}
	if len(sum.Stages) != 1 || sum.Stages[0].Name != "events" || !sum.Stages[0].Skipped {
		t.Fatalf("未設定版本時 events 應為 Skipped：%+v", sum.Stages)
	}
}

// TestRunForumHotRefreshesAndSkips 驗證彙整串快掃的整體流程：最新列表中的彙整串
// 有新回文 → 增量抓取入庫並回報新回文數；回覆數未變的下一趟不再送文章頁請求；
// 與其他 refresh 模式共用鎖。
func TestRunForumHotRefreshesAndSkips(t *testing.T) {
	var articleHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/ajax/MB_B_2k14.php"):
			fmt.Fprint(w, `<a id="snA_900" href="C.php?bsn=23805&amp;snA=900"><p class="blist1">討論<span class="blist-good">2</span></p>`+
				`<div><h4>【討論】#1『測試關』夢魘級 通關隊長彙整</h4>`+
				`<p class="blist2"><span>12-14 22:04・綜合討論</span><span><i class="fa fa-commenting"></i>1</span></p></div></a><!--PARA-->END`)
		case strings.HasPrefix(r.URL.Path, "/forum/C.php"):
			atomic.AddInt32(&articleHits, 1)
			fmt.Fprint(w, `<html><head><title>【討論】#1『測試關』夢魘級 通關隊長彙整 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>`+
				`<div class="cbox_man "><a href="/home/home.php?owner=op">op</a><span>2026-12-13 23:50:43</span><span class="cbox_man-floor">#1</span></div>`+
				`<article class="cbox_txt" id="cf1">彙整串第一樓。</article>`+
				`<div class="cbox_man "><a href="/home/home.php?owner=u2">u2</a><span>2026-12-14 22:04:01</span><span class="cbox_man-floor">#2</span></div>`+
				`<article class="cbox_txt" id="cf2">11201/62/1 排行 蛾純獸2 心界牌 無新報</article></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := newForumClient
	newForumClient = func() *forum.Client {
		return &forum.Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	}
	t.Cleanup(func() { newForumClient = old })

	dbPath := filepath.Join(t.TempDir(), "tos.db")
	var logs []string
	sum, err := RunForumHot(context.Background(), Options{DBPath: dbPath, Logf: func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}})
	if err != nil {
		t.Fatalf("RunForumHot: %v", err)
	}
	if !sum.OK || len(sum.Stages) != 1 || sum.Stages[0].Name != "forum_hot" || sum.Stages[0].Rows != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "新回文 1 則") || !strings.Contains(joined, "刷新 1") {
		t.Fatalf("日誌缺少刷新摘要：\n%s", joined)
	}
	q, qerr := db.OpenQuery(dbPath)
	if qerr != nil {
		t.Fatal(qerr)
	}
	defer q.Close()
	var replies, stored int
	if err := q.SQL().QueryRow(`SELECT replies FROM forum_threads WHERE thread_id = 900`).Scan(&replies); err != nil {
		t.Fatalf("讀取討論串列: %v", err)
	}
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM forum_replies WHERE thread_id = 900`).Scan(&stored); err != nil {
		t.Fatalf("讀取回文列: %v", err)
	}
	if replies != 1 || stored != 1 {
		t.Fatalf("入庫狀態 replies=%d stored=%d，預期 1／1", replies, stored)
	}
	// 論壇快掃後自動重建社群時光牌簡稱（回文「蛾純獸2 心界牌 無新報」搭配 rank 62）。
	var learned int
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM timecard_nicknames WHERE nickname = '心界牌' AND card_id = 62`).Scan(&learned); err != nil {
		t.Fatalf("讀取時光牌簡稱表: %v", err)
	}
	if learned != 1 {
		t.Fatalf("forum-hot 後應學到 心界牌→#62，got %d 筆", learned)
	}

	// 第二趟：列表回覆數沒變 → 略過，不再送任何文章頁請求。
	hitsBefore := atomic.LoadInt32(&articleHits)
	sum2, err := RunForumHot(context.Background(), Options{DBPath: dbPath})
	if err != nil {
		t.Fatalf("第二次 RunForumHot: %v", err)
	}
	if sum2.Stages[0].Rows != 0 || atomic.LoadInt32(&articleHits) != hitsBefore {
		t.Fatalf("無變化的趟次應略過且不抓文章頁：%+v（文章請求 %d → %d）", sum2.Stages, hitsBefore, atomic.LoadInt32(&articleHits))
	}

	// 鎖被其他工作佔用時回傳「已在執行中」，供 cron 視為略過。
	release, lerr := AcquireLock(dbPath + ".refresh.lock")
	if lerr != nil {
		t.Fatal(lerr)
	}
	defer release()
	if _, err := RunForumHot(context.Background(), Options{DBPath: dbPath}); err == nil || !strings.Contains(err.Error(), "已在執行中") {
		t.Fatalf("鎖被持有時應回錯（已在執行中），got %v", err)
	}
}

// TestRunExtremeHotRefreshesOnNewReplies 驗證極限通關彙整快掃：
// 新開的彙整串（極限資料尚未匯入）→ 抓第一樓連結的 Google 試算表並重建 extreme_*；
// 沒有變化的下一趟只查 DB、不發任何網路請求；論壇再出現新回文（fetched_at 更新）
// → 再次刷新；與其他 refresh 模式共用鎖。
func TestRunExtremeHotRefreshesOnNewReplies(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tos.db")
	w, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("建立資料庫: %v", err)
	}
	if _, err := w.SQL().Exec(`INSERT INTO stages(id, page, name, category, open_record) VALUES (9001, '測試頁', '測試關 夢魘級', '', '')`); err != nil {
		t.Fatalf("寫入關卡: %v", err)
	}
	const threadID = 500
	title := "【討論】#48『測試關』夢魘級 通關隊長彙整"
	if err := w.UpsertForumThread(&db.ForumThread{
		ThreadID: threadID, Title: title, Replies: 5,
		FetchedAt: time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("預置論壇討論串: %v", err)
	}
	// 其他含「彙整」但不是「通關隊長彙整」系列的討論串（例如自設關卡彙整分享）
	// 不得被快掃選中、也不得匯入 extreme_*。
	const noiseID = 501
	if err := w.UpsertForumThread(&db.ForumThread{
		ThreadID: noiseID, Title: "【討論】自設關卡彙整分享", Replies: 9,
		FetchedAt: time.Now().UTC().Add(-1 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("預置雜訊討論串: %v", err)
	}
	w.Close()

	rows := [][]string{make([]string, 23), make([]string, 23)}
	rows[0][15] = "header" // 欄位對齊
	rows[1][0] = "35"
	rows[1][5] = "11201"
	rows[1][22] = "11205"
	var csvBuf bytes.Buffer
	if err := csv.NewWriter(&csvBuf).WriteAll(rows); err != nil {
		t.Fatalf("組 CSV: %v", err)
	}
	var threadHits, noiseHits, exportHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/forum/C.php":
			if r.URL.Query().Get("snA") == fmt.Sprint(noiseID) {
				atomic.AddInt32(&noiseHits, 1)
			}
			atomic.AddInt32(&threadHits, 1)
			fmt.Fprintf(rw, `<html><head><title>%s @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>`+
				`<div class="cbox_man "><a href="/home/home.php?owner=op">op</a><span>2026-12-15 10:00:00</span></div>`+
				`<article class="cbox_txt"><a href="https://docs.google.com/spreadsheets/d/HOTEXTREME0000000000001/edit">表單</a></article></body></html>`, title)
		case strings.HasSuffix(r.URL.Path, "/htmlview"):
			io.WriteString(rw, `items.push({name: "測試關", foo: 1, gid=9});`+"\n")
		case strings.Contains(r.URL.Path, "/export"):
			atomic.AddInt32(&exportHits, 1)
			io.WriteString(rw, csvBuf.String())
		default:
			http.NotFound(rw, r)
		}
	}))
	defer srv.Close()
	old := newExtremeClient
	newExtremeClient = func() *extreme.Client {
		return &extreme.Client{HTTP: srv.Client(), BahamutBase: srv.URL, SheetsBase: srv.URL, MinInterval: 0}
	}
	t.Cleanup(func() { newExtremeClient = old })

	var logs []string
	logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	sum, err := RunExtremeHot(context.Background(), Options{DBPath: dbPath, Logf: logf})
	if err != nil {
		t.Fatalf("第一次 RunExtremeHot: %v", err)
	}
	if !sum.OK || len(sum.Stages) != 1 || sum.Stages[0].Name != "extreme_hot" || sum.Stages[0].Rows != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	if atomic.LoadInt32(&threadHits) != 1 || atomic.LoadInt32(&exportHits) != 1 {
		t.Fatalf("首次快掃應抓 1 次討論串頁、1 次 CSV：threads=%d exports=%d", threadHits, exportHits)
	}
	if atomic.LoadInt32(&noiseHits) != 0 {
		t.Fatalf("非「通關隊長彙整」系列的彙整串不應被選中：noiseHits=%d", noiseHits)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "本輪刷新 1 串") || !strings.Contains(joined, "隊伍 1") {
		t.Fatalf("日誌缺少刷新摘要：\n%s", joined)
	}
	q, qerr := db.OpenQuery(dbPath)
	if qerr != nil {
		t.Fatal(qerr)
	}
	defer q.Close()
	var stageID int64
	var recordCount int
	var status, fetchedAt string
	if err := q.SQL().QueryRow(`SELECT stage_id, record_count, status, fetched_at FROM extreme_threads WHERE thread_id=?`, threadID).
		Scan(&stageID, &recordCount, &status, &fetchedAt); err != nil {
		t.Fatalf("讀取 extreme_threads: %v", err)
	}
	if stageID != 9001 || recordCount != 1 || status != "ok" || fetchedAt == "" {
		t.Fatalf("extreme_threads = stage %d／records %d／status %s／fetched_at %q", stageID, recordCount, status, fetchedAt)
	}
	var teams, teamsFloor int
	if err := q.SQL().QueryRow(`SELECT COUNT(*), COALESCE(SUM(floor),0) FROM extreme_teams WHERE stage_id=9001 AND thread_id=? AND leader_card_id=11201`, threadID).
		Scan(&teams, &teamsFloor); err != nil {
		t.Fatalf("讀取 extreme_teams: %v", err)
	}
	if teams != 1 || teamsFloor != 35 {
		t.Fatalf("extreme_teams = %d 隊（樓層和 %d），預期 1 隊樓層 35", teams, teamsFloor)
	}
	var noiseRows int
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM extreme_threads WHERE thread_id=?`, noiseID).Scan(&noiseRows); err != nil {
		t.Fatalf("讀取 extreme_threads（雜訊串）: %v", err)
	}
	if noiseRows != 0 {
		t.Fatalf("非系列串不應寫入 extreme_threads：%d", noiseRows)
	}

	// 第二趟：沒有任何變化 → 不發網路請求。
	thBefore, exBefore := atomic.LoadInt32(&threadHits), atomic.LoadInt32(&exportHits)
	logs = nil
	sum2, err := RunExtremeHot(context.Background(), Options{DBPath: dbPath, Logf: logf})
	if err != nil {
		t.Fatalf("第二次 RunExtremeHot: %v", err)
	}
	if !sum2.OK || sum2.Stages[0].Rows != 0 {
		t.Fatalf("無變化的趟次應為 0 列：%+v", sum2.Stages)
	}
	if atomic.LoadInt32(&threadHits) != thBefore || atomic.LoadInt32(&exportHits) != exBefore {
		t.Fatalf("無變化的趟次仍發請求：threads %d→%d exports %d→%d",
			thBefore, threadHits, exBefore, exportHits)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "沒有需要刷新") {
		t.Fatalf("無變化的趟次日誌 = %v", logs)
	}

	// 第三趟：論壇出現新回文（fetched_at 更新）→ 重抓試算表。
	w2, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := w2.UpsertForumThread(&db.ForumThread{
		ThreadID: threadID, Title: title, Replies: 6,
		FetchedAt: time.Now().UTC().Add(1 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("更新論壇討論串: %v", err)
	}
	w2.Close()
	sum3, err := RunExtremeHot(context.Background(), Options{DBPath: dbPath})
	if err != nil {
		t.Fatalf("第三次 RunExtremeHot: %v", err)
	}
	if !sum3.OK || sum3.Stages[0].Rows != 1 || atomic.LoadInt32(&threadHits) != thBefore+1 {
		t.Fatalf("新回文應觸發重抓：summary=%+v threads=%d", sum3.Stages, atomic.LoadInt32(&threadHits))
	}

	// 鎖被其他工作佔用時回傳「已在執行中」，供 cron 視為略過。
	release, lerr := AcquireLock(dbPath + ".refresh.lock")
	if lerr != nil {
		t.Fatal(lerr)
	}
	defer release()
	if _, err := RunExtremeHot(context.Background(), Options{DBPath: dbPath}); err == nil || !strings.Contains(err.Error(), "已在執行中") {
		t.Fatalf("鎖被持有時應回錯（已在執行中），got %v", err)
	}
}

// TestRunExtremeHotFailureAlerting 驗證失敗判定與告警去重：
// htmlview 成功但所有分頁 CSV 都失敗也要算失敗；同一串（先前已失敗）重試仍失敗
// 時只記日誌不重複回錯告警；新出現的失敗串才回錯讓 cron 告警。
func TestRunExtremeHotFailureAlerting(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tos.db")
	w, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("建立資料庫: %v", err)
	}
	if _, err := w.SQL().Exec(`INSERT INTO stages(id, page, name, category, open_record) VALUES (9301, '測試頁', '測試關 夢魘級', '', '')`); err != nil {
		t.Fatalf("寫入關卡: %v", err)
	}
	const oldID, newID = 600, 601
	now := time.Now().UTC()
	// 600：先前已失敗過（15 分鐘重試冷卻已過）。
	if err := w.UpsertForumThread(&db.ForumThread{
		ThreadID: oldID, Title: "【討論】#6『測試關』夢魘級 通關隊長彙整", Replies: 3,
		FetchedAt: now.Add(-30 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("預置論壇討論串: %v", err)
	}
	if err := w.UpsertExtremeThread(&db.ExtremeThread{
		ThreadID: oldID, Title: "【討論】#6『測試關』夢魘級 通關隊長彙整", Author: "op",
		SheetID: "BADEXTREME0000000000001", StageID: 9301, Status: "ok", Error: "試算表 BADEXTREME0000000000001：boom",
		FetchedAt: now.Add(-20 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("預置 extreme_threads: %v", err)
	}
	w.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/forum/C.php":
			snA := r.URL.Query().Get("snA")
			link := "BADEXTREME0000000000001"
			if snA == fmt.Sprint(newID) {
				link = "NEWEXTREME0000000000001"
			}
			fmt.Fprintf(rw, `<html><head><title>【討論】『測試關』夢魘級 通關隊長彙整 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>`+
				`<div class="cbox_man "><a href="/home/home.php?owner=op">op</a><span>2026-12-15 10:00:00</span></div>`+
				`<article class="cbox_txt"><a href="https://docs.google.com/spreadsheets/d/%s/edit">表單</a></article></body></html>`, link)
		case strings.HasSuffix(r.URL.Path, "/htmlview"):
			io.WriteString(rw, `items.push({name: "測試關", foo: 1, gid=9});`+"\n")
		case strings.Contains(r.URL.Path, "/export"):
			// 所有分頁 CSV 都失敗（htmlview 成功、export 500）。
			http.Error(rw, "boom", http.StatusInternalServerError)
		default:
			http.NotFound(rw, r)
		}
	}))
	defer srv.Close()
	oldClient := newExtremeClient
	newExtremeClient = func() *extreme.Client {
		return &extreme.Client{HTTP: srv.Client(), BahamutBase: srv.URL, SheetsBase: srv.URL, MinInterval: 0}
	}
	t.Cleanup(func() { newExtremeClient = oldClient })

	// 第一趟：只有先前已失敗的 600 → 重試仍失敗，但不回錯（不重複告警）。
	var logs []string
	logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	sum, err := RunExtremeHot(context.Background(), Options{DBPath: dbPath, Logf: logf})
	if err != nil {
		t.Fatalf("先前已失敗的串重試仍失敗不應回錯（避免告警洗版）：%v", err)
	}
	if sum.OK || len(sum.Stages) != 1 || sum.Stages[0].Err == "" || !strings.Contains(sum.Stages[0].Err, "全部失敗") {
		t.Fatalf("全部 CSV 失敗應記為失敗回合：%+v", sum.Stages)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "不重複告警") {
		t.Fatalf("日誌應說明不重複告警：%v", logs)
	}

	// 第二趟：出現新的失敗串 601 → 要回錯讓 cron 告警。
	w2, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := w2.UpsertForumThread(&db.ForumThread{
		ThreadID: newID, Title: "【討論】#7『測試關』夢魘級 通關隊長彙整", Replies: 1,
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("預置新討論串: %v", err)
	}
	w2.Close()
	sum, err = RunExtremeHot(context.Background(), Options{DBPath: dbPath, Logf: logf})
	if err == nil || !strings.Contains(err.Error(), "全部失敗") {
		t.Fatalf("新的失敗串應回錯告警，got err=%v sum=%+v", err, sum.Stages)
	}
	if sum.OK {
		t.Fatalf("失敗回合 OK 應為 false：%+v", sum.Stages)
	}
}

// 討論串頁本身讀取失敗的新候選串：第一次要告警，失敗嘗試要留下 parse_error
// 紀錄（舊無此列時），之後重試仍失敗只記日誌、不重複回錯。
func TestRunExtremeHotThreadFetchFailureNotRepeatedAlert(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tos.db")
	w, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("建立資料庫: %v", err)
	}
	const threadID = 700
	title := "【討論】#70『測試關』夢魘級 通關隊長彙整"
	if err := w.UpsertForumThread(&db.ForumThread{
		ThreadID: threadID, Title: title, Replies: 1,
		FetchedAt: time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("預置論壇討論串: %v", err)
	}
	w.Close()

	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		http.Error(rw, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	oldClient := newExtremeClient
	newExtremeClient = func() *extreme.Client {
		return &extreme.Client{HTTP: srv.Client(), BahamutBase: srv.URL, SheetsBase: srv.URL, MinInterval: 0}
	}
	t.Cleanup(func() { newExtremeClient = oldClient })

	sum, err := RunExtremeHot(context.Background(), Options{DBPath: dbPath})
	if err == nil || !strings.Contains(err.Error(), "全部失敗") {
		t.Fatalf("新的討論串頁失敗應回錯告警，got err=%v sum=%+v", err, sum.Stages)
	}
	w2, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	threads, lerr := w2.ListExtremeThreads()
	if lerr != nil {
		t.Fatalf("ListExtremeThreads: %v", lerr)
	}
	if len(threads) != 1 || threads[0].ThreadID != threadID || threads[0].Status != "parse_error" || threads[0].Error == "" {
		t.Fatalf("失敗嘗試應留下 parse_error 紀錄：%+v", threads)
	}
	// 把上次嘗試時間往回撥到超過 15 分鐘冷卻，模擬下一輪重試仍失敗。
	oldStamp := time.Now().UTC().Add(-20 * time.Minute).Format(time.RFC3339)
	if _, err := w2.SQL().Exec(`UPDATE extreme_threads SET fetched_at=? WHERE thread_id=?`, oldStamp, threadID); err != nil {
		t.Fatalf("調整 fetched_at: %v", err)
	}
	w2.Close()

	var logs []string
	logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	sum, err = RunExtremeHot(context.Background(), Options{DBPath: dbPath, Logf: logf})
	if err != nil {
		t.Fatalf("先前已失敗的串重試仍失敗不應回錯（避免每輪告警）：%v", err)
	}
	if sum.OK || len(sum.Stages) != 1 || sum.Stages[0].Err == "" {
		t.Fatalf("重試仍失敗應記為失敗回合（不重複告警）：%+v", sum.Stages)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "不重複告警") {
		t.Fatalf("日誌應說明不重複告警：%v", logs)
	}
	if atomic.LoadInt32(&hits) < 2 {
		t.Fatalf("第二輪應實際重試討論串頁：hits=%d", hits)
	}
}
