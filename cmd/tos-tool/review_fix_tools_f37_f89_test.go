package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/refresh"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// ───────────────────────── F38：論壇刷新與 cron 共用 .refresh.lock ─────────────────────────

func TestReviewFixF38ForumRefreshRespectsRefreshLock(t *testing.T) {
	api, path := testQueryAPI(t)
	release, err := refresh.AcquireLock(path + ".refresh.lock")
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	defer release()

	tool := findForumTool(forumMCPTools(api), "tos_forum_refresh")
	if tool == nil || tool.ContextHandler == nil {
		t.Fatal("找不到 tos_forum_refresh ContextHandler")
	}
	_, err = tool.ContextHandler(context.Background(), map[string]any{"thread": float64(910)})
	if err == nil || !strings.Contains(err.Error(), "正在執行") {
		t.Fatalf("鎖被占用時應回忙碌：err=%v", err)
	}
}

func TestReviewFixF38ForumCLIRespectsRefreshLock(t *testing.T) {
	_, path := testQueryAPI(t)
	release, err := refresh.AcquireLock(path + ".refresh.lock")
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	defer release()

	for name, fn := range map[string]func([]string) error{
		"crawl":    cmdForumCrawl,
		"backfill": cmdForumBackfill,
		"thread":   cmdForumThread,
	} {
		args := []string{"--db", path}
		if name == "thread" {
			args = append(args, "--fetch", "910")
		}
		if err := fn(args); err == nil || !strings.Contains(err.Error(), "正在執行") {
			t.Errorf("%s 鎖被占用時應回忙碌：err=%v", name, err)
		}
	}
}

// ───────────────────────── F39／F89：official news live 查詢可取消、有排隊上限 ─────────────────────────

func TestReviewFixF39OfficialNewsLiveHonorsContext(t *testing.T) {
	tool := officialNewsMCPTools(nil)[0]
	if tool.ContextHandler == nil {
		t.Fatal("tos_official_news 應註冊 ContextHandler 才能把取消／逾時傳入 live 查詢")
	}

	oldGap, oldAcquire := officialNewsLiveMinGap, officialNewsLiveAcquireTimeout
	officialNewsLiveMinGap = 0
	officialNewsLiveAcquireTimeout = 5 * time.Second
	t.Cleanup(func() {
		officialNewsLiveMinGap, officialNewsLiveAcquireTimeout = oldGap, oldAcquire
		officialNewsLiveMu.Lock()
		officialNewsLiveCache = map[string]officialNewsLiveCacheEntry{}
		officialNewsLiveLastCall = time.Time{}
		officialNewsLiveMu.Unlock()
	})
	// 清掉測試殘留的快取／節流狀態。
	officialNewsLiveMu.Lock()
	officialNewsLiveCache = map[string]officialNewsLiveCacheEntry{}
	officialNewsLiveLastCall = time.Time{}
	officialNewsLiveMu.Unlock()

	// 1) 已有 caller 持有 semaphore：short ctx 應在排隊中取消，不執行 fn。
	officialNewsLiveSem <- struct{}{}
	var ran int32
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := officialNewsLiveDo(ctx, "f39-blocked", func(context.Context) (any, error) {
		atomic.AddInt32(&ran, 1)
		return nil, nil
	})
	<-officialNewsLiveSem
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("排隊逾時應回 deadline exceeded，實得 %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("排隊等待未隨 ctx 取消：%v", time.Since(start))
	}
	if atomic.LoadInt32(&ran) != 0 {
		t.Fatal("ctx 已取消仍執行 fn")
	}

	// 2) 最小間隔等待可被 ctx 取消。
	officialNewsLiveMinGap = time.Second
	officialNewsLiveMu.Lock()
	officialNewsLiveLastCall = time.Now()
	officialNewsLiveMu.Unlock()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel2()
	start = time.Now()
	_, err = officialNewsLiveDo(ctx2, "f39-gap", func(context.Context) (any, error) {
		atomic.AddInt32(&ran, 1)
		return nil, nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("節流等待逾時應回 deadline exceeded，實得 %v", err)
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatalf("節流等待未隨 ctx 取消：%v", time.Since(start))
	}
	if atomic.LoadInt32(&ran) != 0 {
		t.Fatal("ctx 取消後仍執行 fn")
	}

	// 3) 工具入口把 ctx 傳到 live 查詢：已取消的 ctx 直接回錯，不打官方 API。
	canceled, cancel3 := context.WithCancel(context.Background())
	cancel3()
	if _, err := mcpOfficialNews(canceled, nil, map[string]any{"live": true}); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消的 live 查詢應回 context.Canceled，實得 %v", err)
	}
}

// ───────────────────────── F40：tagui 敵技使用次數前導零正規化 ─────────────────────────

func TestReviewFixF40TagUIEnemyUsageLeadingZeros(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.UpsertSkills([]model.Skill{
		{Name: "前導零敵技", Kind: "enemy", SrcID: "7777", WikiPage: "Template:ES7777", Effect: "每回合隨機霧化 1 個位置"},
		{Name: "模板回退敵技", Kind: "enemy", SrcID: "", WikiPage: "Template:WS77788", Effect: "首消水符石盾"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertStages([]model.Stage{{
		Page: "測試頁",
		Name: "前導零關卡",
		Waves: []model.Wave{
			{Idx: 1, ESIDs: []string{"07777"}},
			{Idx: 2, ESIDs: []string{"077788"}},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	srv, err := newTagUIServer(d, dbPath, filepath.Join(t.TempDir(), "manual_tags.json"))
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, httptest.NewRequest("GET", "/api/skills?scope=all&limit=100", nil))
	if rec.Code != 200 {
		t.Fatalf("GET /api/skills = %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Items []tagUISkill `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	got := map[string]tagUISkill{}
	for _, it := range resp.Items {
		got[it.Name] = it
	}
	if sk := got["前導零敵技"]; sk.UsedCount != 1 {
		t.Fatalf("src_id=7777 應對到 es_ids=07777（UsedCount=1），實得 %+v", sk)
	}
	if sk := got["模板回退敵技"]; sk.UsedCount != 1 {
		t.Fatalf("Template:WS077788 應正規化對到 077788（UsedCount=1），實得 %+v", sk)
	}
}

func TestReviewFixF40NormalizeEnemySrcID(t *testing.T) {
	cases := map[string]string{
		"07777":  "7777",
		" 0077 ": "77",
		"7777":   "7777",
		"0":      "0",
		"00":     "00",
		"":       "",
	}
	for in, want := range cases {
		if got := normalizeEnemySrcID(in); got != want {
			t.Errorf("normalizeEnemySrcID(%q) = %q，期望 %q", in, got, want)
		}
	}
}

// ───────────────────────── F41：handleSkills 巨大 offset 不可溢位 panic ─────────────────────────

func TestReviewFixF41TagUIOffsetOverflowDoesNotPanic(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.UpsertSkills([]model.Skill{{Name: "測試主動", Kind: "active", Effect: "測試"}}); err != nil {
		t.Fatal(err)
	}
	srv, err := newTagUIServer(d, dbPath, filepath.Join(t.TempDir(), "manual_tags.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, offset := range []string{"9223372036854775807", "9223372036854775000", "99999999999999999999999"} {
		rec := httptest.NewRecorder()
		h := srv.routes()
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("offset=%s panic：%v", offset, p)
				}
			}()
			h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/skills?scope=all&offset="+offset, nil))
		}()
		if rec.Code != 200 {
			t.Fatalf("offset=%s 應回 200，實得 %d", offset, rec.Code)
		}
		var resp struct {
			Total  int          `json:"total"`
			Offset int          `json:"offset"`
			Items  []tagUISkill `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Total != 1 || resp.Offset != 1 || len(resp.Items) != 0 {
			t.Fatalf("offset=%s 回應不符：%+v", offset, resp)
		}
	}
}

// ───────────────────────── F42：tagui 寫入端點 Origin／Host／Content-Type 驗證 ─────────────────────────

func TestReviewFixF42TagUIWriteOriginChecks(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	srv, err := newTagUIServer(d, dbPath, filepath.Join(t.TempDir(), "manual_tags.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := srv.routes()

	newReq := func(path, body string) *http.Request {
		req := httptest.NewRequest("POST", path, bytes.NewReader([]byte(body)))
		req.Host = "127.0.0.1:18787"
		return req
	}
	do := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1) 跨站 Origin → 403（save 與 retag）。
	req := newReq("/api/skill/save", `{"skill_ids":[1]}`)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://evil.example")
	if rec := do(req); rec.Code != http.StatusForbidden {
		t.Errorf("跨站 save = %d，期望 403", rec.Code)
	}
	req = newReq("/api/retag", "")
	req.Header.Set("Origin", "http://evil.example")
	if rec := do(req); rec.Code != http.StatusForbidden {
		t.Errorf("跨站 retag = %d，期望 403", rec.Code)
	}

	// 2) 跨站 simple request（text/plain）→ 415；無 Content-Type → 415。
	req = newReq("/api/skill/save", `{"skill_ids":[1]}`)
	req.Header.Set("Content-Type", "text/plain")
	if rec := do(req); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain save = %d，期望 415", rec.Code)
	}
	req = newReq("/api/skill/save", `{"skill_ids":[1]}`)
	if rec := do(req); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("無 Content-Type save = %d，期望 415", rec.Code)
	}

	// 3) DNS rebinding：Host 與 Origin 皆為惡意網域 → 403。
	req = newReq("/api/retag", "")
	req.Host = "evil.example:18787"
	req.Header.Set("Origin", "http://evil.example:18787")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if rec := do(req); rec.Code != http.StatusForbidden {
		t.Errorf("DNS rebinding retag = %d，期望 403", rec.Code)
	}

	// 4) Sec-Fetch-Site: cross-site → 403。
	req = newReq("/api/retag", "")
	req.Header.Set("Origin", "http://127.0.0.1:18787")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if rec := do(req); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site retag = %d，期望 403", rec.Code)
	}

	// 5) 跨站 Referer → 403；同源 Origin → 通過驗證。
	req = newReq("/api/retag", "")
	req.Header.Set("Referer", "http://evil.example/page")
	if rec := do(req); rec.Code != http.StatusForbidden {
		t.Errorf("跨站 Referer retag = %d，期望 403", rec.Code)
	}
	req = newReq("/api/retag", "")
	req.Header.Set("Origin", "http://127.0.0.1:18787")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if rec := do(req); rec.Code != http.StatusOK {
		t.Errorf("同源 retag = %d（%s），期望 200", rec.Code, rec.Body.String())
	}
}

// ───────────────────────── F43：argIdent 接受 JSON 數字 ─────────────────────────

func TestReviewFixF43ArgIdent(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{"1234", "1234"},
		{" 1234 ", "1234"},
		{float64(1234), "1234"},
		{float64(1234.5), ""},
		{1234, "1234"},
		{int64(1234), "1234"},
		{nil, ""},
		{true, ""},
	}
	for _, c := range cases {
		if got := argIdent(map[string]any{"k": c.in}, "k"); got != c.want {
			t.Errorf("argIdent(%#v) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestReviewFixF43ToolsAcceptNumericIdentifiers(t *testing.T) {
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.UpsertCards([]model.Card{{ID: 7777, Name: "數值識別卡", Attr: "光", Race: "神族", Star: 7}}); err != nil {
		t.Fatal(err)
	}
	if err := w.UpsertSkills([]model.Skill{{Name: "數值識別敵技", Kind: "enemy", SrcID: "7777", Effect: "測試"}}); err != nil {
		t.Fatal(err)
	}
	if err := w.UpsertStages([]model.Stage{{Page: "測試頁", Name: "數值識別關卡"}}); err != nil {
		t.Fatal(err)
	}
	w.Close()

	tools := mcpTools(api)
	cardTool := findTool(tools, "tos_get_card")
	if out, err := cardTool.Handler(map[string]any{"card": float64(7777)}); err != nil {
		t.Errorf("tos_get_card 數字 card: %v", err)
	} else if cv, ok := out.(*toolapi.CardView); !ok || cv.Card.ID != 7777 {
		t.Errorf("tos_get_card 數字 card 回傳 = %#v", out)
	}
	skillTool := findTool(tools, "tos_get_skill")
	if out, err := skillTool.Handler(map[string]any{"skill": float64(7777)}); err != nil {
		t.Errorf("tos_get_skill 數字 skill: %v", err)
	} else if sv, ok := out.(*toolapi.SkillView); !ok || sv.Skill.Name != "數值識別敵技" {
		t.Errorf("tos_get_skill 數字 skill 回傳 = %#v", out)
	}
	stageTool := findTool(tools, "tos_get_stage")
	if _, err := stageTool.Handler(map[string]any{"stage": float64(1)}); err != nil {
		t.Errorf("tos_get_stage 數字 stage: %v", err)
	}
	teamTool := findTool(tools, "tos_team_skill")
	// 測試資料沒有隊伍技：回「找不到卡片 7777 的隊伍技」即證明數字 card 已被解析
	// （未解析時會是缺少 card／query 的參數錯誤）。
	if _, err := teamTool.Handler(map[string]any{"card": float64(7777)}); err != nil && !strings.Contains(err.Error(), "7777") {
		t.Errorf("tos_team_skill 數字 card 未被解析：%v", err)
	}
	// 健檢排行：數字 stage 應通過參數檢查（進入找背包階段），不可誤報缺少 stage。
	rankTool := findTool(tools, "tos_checkup_rank")
	if _, err := rankTool.Handler(map[string]any{"stage": float64(1), "uid": 1}); err == nil || strings.Contains(err.Error(), "缺少 stage 參數") {
		t.Errorf("tos_checkup_rank 數字 stage 應已解析：err=%v", err)
	}
}

// ───────────────────────── F88：tos_refresh 背景作業可取消並等待 ─────────────────────────

func TestReviewFixF88RefreshShutdownCancelsAndWaits(t *testing.T) {
	resetRefreshMCPForTest(t)
	api := testWritableAPI(t)
	started := make(chan struct{})
	canceled := make(chan struct{})
	var calls int32
	refreshMCPRunner = func(ctx context.Context, job, dbPath string, logf func(string, ...any)) (refresh.Summary, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			close(started)
			<-ctx.Done()
			close(canceled)
			return refresh.Summary{}, fmt.Errorf("已取消：%w", ctx.Err())
		}
		return refresh.Summary{OK: true, Stages: []refresh.Stage{{Name: "wiki", Rows: 1}}}, nil
	}
	tool := findTool(mcpTools(api), "tos_refresh")
	if _, err := tool.Handler(map[string]any{"job": "weekly"}); err != nil {
		t.Fatalf("start: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("背景作業未啟動")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := refreshMCPShutdown(ctx); err != nil {
		t.Fatalf("refreshMCPShutdown: %v", err)
	}
	select {
	case <-canceled:
	default:
		t.Fatal("背景作業未收到取消")
	}
	if st := refreshMCPStatusSnapshot(); st.Running {
		t.Fatalf("關閉後狀態仍為 running：%+v", st)
	}
	// 關閉過一次後仍可啟動新的背景作業（lifetime context 會重建）。
	if _, err := tool.Handler(map[string]any{"job": "delta"}); err != nil {
		t.Fatalf("重啟 start: %v", err)
	}
	st := waitRefreshIdle(t)
	if !st.OK || st.Job != "delta" {
		t.Fatalf("重啟後作業狀態不符：%+v", st)
	}
}
