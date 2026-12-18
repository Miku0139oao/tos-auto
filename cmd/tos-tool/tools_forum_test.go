// 巴哈社群知識 MCP 工具的形狀與端到端測試。
package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/forum"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
)

func findForumTool(tools []mcp.Tool, name string) *mcp.Tool {
	for i := range tools {
		if tools[i].Name == name {
			return &tools[i]
		}
	}
	return nil
}

// callForumCtx 以 MCP server 相同的方式呼叫工具：優先 ContextHandler（live 查詢需要 ctx），否則退回 Handler。
func callForumCtx(t *testing.T, tool *mcp.Tool, ctx context.Context, args map[string]any) (any, error) {
	t.Helper()
	if tool.ContextHandler != nil {
		return tool.ContextHandler(ctx, args)
	}
	if tool.Handler != nil {
		return tool.Handler(args)
	}
	t.Fatalf("%s 沒有可呼叫的 handler", tool.Name)
	return nil, nil
}

func TestForumMCPToolsShape(t *testing.T) {
	api, _ := testQueryAPI(t)
	tools := forumMCPTools(api)
	if len(tools) != 4 {
		t.Fatalf("forum 工具數 = %d，預期 4", len(tools))
	}
	for _, want := range []string{"tos_forum_search", "tos_forum_get", "tos_forum_refresh", "tos_terms"} {
		if findForumTool(tools, want) == nil {
			t.Fatalf("缺少工具 %s", want)
		}
	}
	props := func(name string) map[string]any {
		tool := findForumTool(tools, name)
		p, _ := tool.InputSchema["properties"].(map[string]any)
		return p
	}
	for _, key := range []string{"query", "type", "limit", "live"} {
		if _, ok := props("tos_forum_search")[key]; !ok {
			t.Fatalf("tos_forum_search 缺少參數 %q", key)
		}
	}
	for _, key := range []string{"thread", "max_chars", "max_reply_chars", "live", "all_replies", "max_pages"} {
		if _, ok := props("tos_forum_get")[key]; !ok {
			t.Fatalf("tos_forum_get 缺少參數 %q", key)
		}
	}
	for _, key := range []string{"thread", "keywords", "latest_pages", "max_pages", "max_threads"} {
		if _, ok := props("tos_forum_refresh")[key]; !ok {
			t.Fatalf("tos_forum_refresh 缺少參數 %q", key)
		}
	}
	for _, key := range []string{"query", "category", "limit"} {
		if _, ok := props("tos_terms")[key]; !ok {
			t.Fatalf("tos_terms 缺少參數 %q", key)
		}
	}
	// search 需要 query、get 需要 thread。
	if req, _ := findForumTool(tools, "tos_forum_search").InputSchema["required"].([]string); len(req) != 1 || req[0] != "query" {
		t.Fatalf("tos_forum_search required = %v", req)
	}
	if req, _ := findForumTool(tools, "tos_forum_get").InputSchema["required"].([]string); len(req) != 1 || req[0] != "thread" {
		t.Fatalf("tos_forum_get required = %v", req)
	}
}

func TestMCPForumSearchGetTerms(t *testing.T) {
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatalf("開啟可寫資料庫: %v", err)
	}
	if err := w.UpsertForumThread(&db.ForumThread{
		ThreadID: 900, Title: "【心得】轉珠入門", Type: "心得", Body: "排珠是把符石排成指定形狀，空轉則不消除。",
	}); err != nil {
		t.Fatalf("預置文章: %v", err)
	}
	if _, err := w.ReplaceCommunityTerms([]db.CommunityTerm{
		{Term: "空轉", Category: "轉珠", Meaning: "不消除符石直接結束回合。"},
	}); err != nil {
		t.Fatalf("預置術語: %v", err)
	}
	w.Close()

	tools := forumMCPTools(api)
	search := findForumTool(tools, "tos_forum_search")
	out, err := callForumCtx(t, search, context.Background(), map[string]any{"query": "排珠"})
	if err != nil {
		t.Fatalf("tos_forum_search: %v", err)
	}
	m := out.(map[string]any)
	if m["count"] != 1 {
		t.Fatalf("search 結果 = %#v", m)
	}
	if _, err := callForumCtx(t, search, context.Background(), map[string]any{"query": ""}); err == nil {
		t.Fatal("空 query 應回錯誤")
	}

	get := findForumTool(tools, "tos_forum_get")
	out, err = callForumCtx(t, get, context.Background(), map[string]any{"thread": float64(900)})
	if err != nil {
		t.Fatalf("tos_forum_get: %v", err)
	}
	th, ok := out.(*db.ForumThread)
	if !ok || th.ThreadID != 900 || !strings.Contains(th.Body, "排珠") {
		t.Fatalf("tos_forum_get 結果 = %#v", out)
	}
	if _, err := callForumCtx(t, get, context.Background(), map[string]any{}); err == nil {
		t.Fatal("缺少 thread 應回錯誤")
	}

	terms := findForumTool(tools, "tos_terms")
	out, err = terms.Handler(map[string]any{"query": "空轉"})
	if err != nil {
		t.Fatalf("tos_terms: %v", err)
	}
	tm := out.(map[string]any)
	if tm["count"] != 1 {
		t.Fatalf("terms 結果 = %#v", tm)
	}
	out, err = terms.Handler(map[string]any{"query": "不存在"})
	if err != nil {
		t.Fatalf("tos_terms 空結果: %v", err)
	}
	if out.(map[string]any)["count"] != 0 {
		t.Fatalf("空結果 = %#v", out)
	}
}

func TestMCPForumRefreshFetches(t *testing.T) {
	api, _ := testQueryAPI(t)
	listing := `<li><a id="snA_910" href="C.php?bsn=23805&snA=910&bpage=1&ltype=">` +
		`<p class="blist1">攻略<span class="blist-good">9</span></p>` +
		`<div><h4>【攻略】最新轉珠教學</h4>` +
		`<p class="blist2"><span>12-10 12:00・攻略心得</span>` +
		`<span><i class="fa fa-commenting"></i>2</span></p></div></a>` + "<!--PARA-->END"
	article := `<html><head><title>【攻略】最新轉珠教學 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>` +
		`<div class="cbox_man"><a href="home.php?owner=tester">tester</a>` +
		`<span>2026-12-10 12:34:56</span><span class="tool-num gp-count" id="gp_910">9</span></div>` +
		`<article class="cbox_txt" id="cf910">疊珠可以穩定版面。</article></body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/ajax/") {
			fmt.Fprint(w, listing)
			return
		}
		fmt.Fprint(w, article)
	}))
	defer srv.Close()
	old := newForumClient
	newForumClient = func() *forum.Client {
		return &forum.Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	}
	t.Cleanup(func() { newForumClient = old })

	tools := forumMCPTools(api)
	refresh := findForumTool(tools, "tos_forum_refresh")
	if refresh.ContextHandler == nil {
		t.Fatal("tos_forum_refresh 應註冊 ContextHandler（長時工作可取消）")
	}
	out, err := refresh.ContextHandler(context.Background(),
		map[string]any{"latest_pages": float64(1), "max_threads": float64(5)})
	if err != nil {
		t.Fatalf("tos_forum_refresh: %v", err)
	}
	m := out.(map[string]any)
	summary, ok := m["summary"].(*forum.Summary)
	if !ok || summary.Stored != 1 || len(summary.Errors) != 0 {
		t.Fatalf("summary = %#v", m["summary"])
	}
	// MCP server 的唯讀連線應能立刻讀到刷新結果。
	th, err := api.DB.GetForumThread(910)
	if err != nil || th.Title != "【攻略】最新轉珠教學" || !strings.Contains(th.Body, "疊珠") {
		t.Fatalf("刷新後讀取 = %+v, %v", th, err)
	}
	if th.Type != "攻略" || th.SubBoard != "攻略心得" {
		t.Fatalf("列表欄位未寫入：%+v", th)
	}
}

// 確認新工具不影響既有工具的資料庫路徑處理（api.DB.Path 指向同一個檔）。
func TestForumRefreshUsesAPIDBPath(t *testing.T) {
	api, path := testQueryAPI(t)
	if filepath.Clean(api.DB.Path()) != filepath.Clean(path) {
		t.Fatalf("API DB 路徑 = %q，預期 %q", api.DB.Path(), path)
	}
}

func TestMCPForumRefreshSingleThread(t *testing.T) {
	api, _ := testQueryAPI(t)
	article := `<html><head><title>【討論】十二月挑戰 LV.10 通關隊長彙整 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>` +
		`<div class="cbox_man "><a href="/home/home.php?owner=op">op</a><span>2026-11-30 12:00:00</span><span class="cbox_man-floor">#1</span></div>` +
		`<article class="cbox_txt" id="cf1">彙整串收錄規則。</article>` +
		`<div class="cbox_man "><a href="/home/home.php?owner=a1">a1</a><span>2026-12-04 13:46:20</span><span class="cbox_man-floor">#48</span></div>` +
		`<article class="cbox_txt" id="cf48">11201/54/1 排行</article></body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, article)
	}))
	defer srv.Close()
	old := newForumClient
	newForumClient = func() *forum.Client {
		return &forum.Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	}
	t.Cleanup(func() { newForumClient = old })

	tools := forumMCPTools(api)
	refresh := findForumTool(tools, "tos_forum_refresh")
	if _, err := refresh.ContextHandler(context.Background(), map[string]any{"thread": "abc"}); err == nil {
		t.Fatal("無效的 thread 應回錯誤")
	}
	out, err := refresh.ContextHandler(context.Background(), map[string]any{"thread": float64(911)})
	if err != nil {
		t.Fatalf("單串刷新: %v", err)
	}
	th, ok := out.(map[string]any)["thread"].(*db.ForumThread)
	if !ok || th.ThreadID != 911 || len(th.ReplyPosts) != 1 || th.ReplyPosts[0].Floor != 48 {
		t.Fatalf("單串刷新結果 = %+v", out)
	}
	// 已寫入資料庫，唯讀連線可讀。
	got, err := api.DB.GetForumThread(911)
	if err != nil || got.Title != "【討論】十二月挑戰 LV.10 通關隊長彙整" {
		t.Fatalf("刷新後讀取 = %+v, %v", got, err)
	}
	if c, err := api.DB.ForumReplyCount(911); err != nil || c != 1 {
		t.Fatalf("回文數 = %d, %v", c, err)
	}
}
