package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/officialnews"
	"github.com/Miku0139oao/tos-auto/internal/refresh"
)

// captureNewsStdout 在測試中攔截命令寫到 os.Stdout 的輸出（並行讀取，避免管線緩衝塞滿）。
func captureNewsStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	outCh := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		outCh <- string(b)
	}()
	os.Stdout = w
	defer func() { os.Stdout = old }()
	ferr := fn()
	_ = w.Close()
	os.Stdout = old
	out := <-outCh
	_ = r.Close()
	return out, ferr
}

func seedNewsDB(t *testing.T, items []db.OfficialNews) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tos.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	if _, _, err := d.UpsertOfficialNews(items); err != nil {
		d.Close()
		t.Fatalf("UpsertOfficialNews: %v", err)
	}
	d.Close()
	return path
}

type newsListJSON struct {
	Total int64             `json:"total"`
	Page  int               `json:"page"`
	Limit int               `json:"limit"`
	Since string            `json:"since"`
	Items []db.OfficialNews `json:"items"`
}

func runNewsListJSON(t *testing.T, args ...string) newsListJSON {
	t.Helper()
	out, err := captureNewsStdout(t, func() error { return cmdNewsList(args) })
	if err != nil {
		t.Fatalf("cmdNewsList(%v): %v", args, err)
	}
	var got newsListJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("解析 JSON：%v\n輸出：%s", err, out)
	}
	return got
}

func TestCmdNewsListJSON(t *testing.T) {
	path := seedNewsDB(t, sampleNews())

	got := runNewsListJSON(t, "--db", path, "--json")
	if got.Total != 4 || got.Page != 1 || got.Limit != 20 || got.Since != "" || len(got.Items) != 4 {
		t.Fatalf("預設列表 = %+v", got)
	}
	if got.Items[0].ID != 70236 || got.Items[1].ID != 70376 || got.Items[2].ID != 70251 || got.Items[3].ID != 70999 {
		t.Errorf("排序 = %d %d %d %d", got.Items[0].ID, got.Items[1].ID, got.Items[2].ID, got.Items[3].ID)
	}
	if got.Items[0].Title != "慶祝活動 2026.12.14~12.20" || got.Items[0].Category != "慶祝活動" {
		t.Errorf("第一筆 = %+v", got.Items[0])
	}

	// --since（SKILL.md 範例）：YYYY-MM-DD 台灣時間 → UTC RFC3339。
	// 2026-12-16 台灣時間 = 2026-12-15T16:00:00Z；70236（台灣 12-17 00:30）與 70376（台灣 12-16 23:30）都在之後。
	got = runNewsListJSON(t, "--db", path, "--since", "2026-12-16", "--json")
	if got.Total != 2 || len(got.Items) != 2 || got.Items[0].ID != 70236 || got.Items[1].ID != 70376 || got.Since != "2026-12-15T16:00:00Z" {
		t.Errorf("--since 2026-12-16 = %+v", got)
	}
	got = runNewsListJSON(t, "--db", path, "--since", "2026-12-16T15:30:01Z", "--json")
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != 70236 {
		t.Errorf("--since RFC3339 = %+v", got)
	}

	// --category 與 --q。
	got = runNewsListJSON(t, "--db", path, "--category", "慶祝活動", "--json")
	if got.Total != 1 || got.Items[0].ID != 70236 {
		t.Errorf("--category = %+v", got)
	}
	got = runNewsListJSON(t, "--db", path, "--q", "魔法石", "--json")
	if got.Total != 1 || got.Items[0].ID != 70236 {
		t.Errorf("--q = %+v", got)
	}

	// 非法 --since → 錯誤（不是靜默忽略）。
	if _, err := captureNewsStdout(t, func() error { return cmdNewsList([]string{"--db", path, "--since", "2026/12/16"}) }); err == nil || !strings.Contains(err.Error(), "since") {
		t.Errorf("非法 since err = %v", err)
	}

	// 文字輸出。
	out, err := captureNewsStdout(t, func() error { return cmdNewsList([]string{"--db", path, "--category", "慶祝活動"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "官方消息 1 筆") || !strings.Contains(out, "2026-12-17 00:30") || !strings.Contains(out, "慶祝活動 2026.12.14~12.20") {
		t.Errorf("文字輸出 = %q", out)
	}
}

func TestCmdNewsListLimitClampAndPaging(t *testing.T) {
	var items []db.OfficialNews
	for i := 1; i <= 35; i++ {
		pub := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC).Add(time.Duration(i-1) * time.Hour).Format(time.RFC3339)
		items = append(items, newsRow(int64(i), fmt.Sprintf("文章 %02d", i), pub, "公告", []string{"公告"}, "摘要", "內文", ""))
	}
	path := seedNewsDB(t, items)

	// --limit 0 → 生效 limit 20（與 DB 一致），offset 也以 20 計算 → 第 2 頁是 21–35 筆中的 15 筆。
	for _, lim := range []string{"0", "-5", "150", "20"} {
		got := runNewsListJSON(t, "--db", path, "--limit", lim, "--page", "2", "--json")
		if got.Limit != 20 || got.Page != 2 || len(got.Items) != 15 || got.Items[0].ID != 15 || got.Items[14].ID != 1 {
			t.Errorf("--limit %s --page 2 = page %d limit %d n=%d first=%v", lim, got.Page, got.Limit, len(got.Items), got.Items[0].ID)
		}
	}

	// 第 1 頁 20 筆（最新 35..16）。
	got := runNewsListJSON(t, "--db", path, "--json")
	if got.Limit != 20 || len(got.Items) != 20 || got.Items[0].ID != 35 || got.Items[19].ID != 16 {
		t.Errorf("第 1 頁 = %d 筆 first=%v", len(got.Items), got.Items[0].ID)
	}

	// 超大頁碼被夾限，不會溢位回傳第 1 頁。
	got = runNewsListJSON(t, "--db", path, "--page", "100000000", "--json")
	if got.Page != 1000000 || len(got.Items) != 0 || got.Total != 35 {
		t.Errorf("超大頁碼 = page %d n=%d", got.Page, len(got.Items))
	}
}

func TestCmdNewsGet(t *testing.T) {
	path := seedNewsDB(t, sampleNews())

	out, err := captureNewsStdout(t, func() error { return cmdNewsGet([]string{"70236", "--db", path, "--json"}) })
	if err != nil {
		t.Fatalf("news get --json: %v", err)
	}
	var n db.OfficialNews
	if err := json.Unmarshal([]byte(out), &n); err != nil {
		t.Fatalf("解析 JSON：%v\n%s", err, out)
	}
	if n.ID != 70236 || n.Title != "慶祝活動 2026.12.14~12.20" || !strings.Contains(n.ContentText, "魔法石") {
		t.Errorf("get = %+v", n)
	}

	out, err = captureNewsStdout(t, func() error { return cmdNewsGet([]string{"70236", "--db", path}) })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"#70236 慶祝活動 2026.12.14~12.20", "發佈：2026-12-17 00:30", "官方分類：公告", "原文：https://towerofsaviors.com/70236/", "★ 第一彈"} {
		if !strings.Contains(out, want) {
			t.Errorf("文字輸出缺少 %q：\n%s", want, out)
		}
	}

	if _, err := captureNewsStdout(t, func() error { return cmdNewsGet([]string{"999999", "--db", path}) }); err == nil || !strings.Contains(err.Error(), "找不到官方消息 #999999") {
		t.Errorf("找不到 err = %v", err)
	}
	for _, bad := range []string{"abc", "0", "1.5"} {
		if _, err := captureNewsStdout(t, func() error { return cmdNewsGet([]string{bad, "--db", path}) }); err == nil || !strings.Contains(err.Error(), "正整數") {
			t.Errorf("非法 id %q err = %v", bad, err)
		}
	}
}

func TestCmdNewsStatus(t *testing.T) {
	path := seedNewsDB(t, sampleNews())
	out, err := captureNewsStdout(t, func() error { return cmdNewsStatus([]string{"--db", path, "--json"}) })
	if err != nil {
		t.Fatal(err)
	}
	var st officialnews.Info
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("解析 JSON：%v\n%s", err, out)
	}
	if st.Total != 4 || len(st.Categories) == 0 {
		t.Errorf("status = %+v", st)
	}
	out, err = captureNewsStdout(t, func() error { return cmdNewsStatus([]string{"--db", path}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "官方消息：4 篇") || !strings.Contains(out, "分類：") {
		t.Errorf("文字輸出 = %q", out)
	}
}

func TestCmdNewsOldDBWithoutTable(t *testing.T) {
	// 舊版（v27）DB 沒有 official_news 表：唯讀子命令要給可行動的提示，不是原始 SQLite 錯誤。
	old := filepath.Join(t.TempDir(), "old.db")
	if err := os.WriteFile(old, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for name, fn := range map[string]func() error{
		"status": func() error { return cmdNewsStatus([]string{"--db", old}) },
		"list":   func() error { return cmdNewsList([]string{"--db", old}) },
		"get":    func() error { return cmdNewsGet([]string{"1", "--db", old}) },
	} {
		_, err := captureNewsStdout(t, fn)
		if err == nil || !strings.Contains(err.Error(), "official_news 表") || !strings.Contains(err.Error(), "news fetch") {
			t.Errorf("%s: 舊 DB 提示 = %v", name, err)
		}
	}
}

func TestCmdNewsFetchRespectsRefreshLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tos.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	release, err := refresh.AcquireLock(path + ".refresh.lock")
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	defer release()
	if err := cmdNewsFetch([]string{"--db", path}); err == nil || !strings.Contains(err.Error(), "已在執行中") {
		t.Errorf("撞鎖應回「已在執行中」，實得 %v", err)
	}
}
