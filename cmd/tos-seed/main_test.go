package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// TestSeedCopiesContentOnly 驗證：
//   - 遊戲／論壇內容與 FTS（含 rowid 對照）完整複製；
//   - agent_notes／checkup_* 與 meta（schema_version 除外）不被複製；
//   - 重複執行 idempotent；同檔來源＝目標會被拒絕。
func TestSeedCopiesContentOnly(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.db")

	old, err := db.Open(oldPath)
	if err != nil {
		t.Fatalf("建立來源資料庫: %v", err)
	}
	inserts := []string{
		`INSERT INTO cards(id, name) VALUES(1, '莫莉')`,
		`INSERT INTO skills(id, name, kind) VALUES(10, '測試技能', 'active')`,
		`INSERT INTO stages(id, page, name) VALUES(1, 'p', '關卡')`,
		`INSERT INTO stage_waves(stage_id, idx) VALUES(1, 1)`,
		`INSERT INTO tags(slug, name, kind) VALUES('t', 'T', 'card')`,
		`INSERT INTO card_tags(card_id, tag) VALUES(1, 't')`,
		`INSERT INTO skill_tags(skill_id, tag) VALUES(10, 't')`,
		`INSERT INTO aliases(alias, kind) VALUES('moli', 'card')`,
		`INSERT INTO extreme_threads(thread_id, title) VALUES(99, '彙整')`,
		`INSERT INTO extreme_tabs(sheet_id, gid) VALUES('sheet', 'gid')`,
		`INSERT INTO extreme_teams(leader_card_id) VALUES(1)`,
		`INSERT INTO extreme_card_stats(sheet_id, gid, card_id) VALUES('sheet', 'gid', 1)`,
		`INSERT INTO forum_threads(thread_id, title) VALUES(7, '文章')`,
		`INSERT INTO forum_replies(thread_id, floor, body) VALUES(7, 48, '11201/54/1 排行')`,
		`INSERT INTO community_terms(term) VALUES('拼圖盾')`,
		`INSERT INTO timecard_nicknames(nickname, card_id, score, support, samples, updated_at) VALUES('司刻牌', 32, 10, 2, '["x"]', 't')`,
		`INSERT INTO team_skills(card_id, seq, description) VALUES(1, 1, '隊伍技')`,
		`INSERT INTO fts(rowid, kind, ref_id, ref_key, name, tokens) VALUES(42, 'card', 1, '莫莉', '莫莉', '莫 莉')`,
		`INSERT INTO fts_rowids(kind, ref_id, fts_rowid) VALUES('card', 1, 42)`,
		// 以下三表與 meta 都不得被複製：
		`INSERT INTO agent_notes(kind, text) VALUES('機制', '私有筆記')`,
		`INSERT INTO checkup_players(uid, nickname) VALUES(123, '玩家')`,
		`INSERT INTO checkup_cards(uid, card_id) VALUES(123, 1)`,
		// 官方 raw 資料（可重抓、授權敏感）同樣不得被複製：
		`INSERT INTO official_assets(table_name, idx, row_id, data) VALUES('monsters', 0, 1, '1|1')`,
		`INSERT INTO official_tables(table_name, rows) VALUES('monsters', 1)`,
	}
	for _, stmt := range inserts {
		if _, err := old.SQL().Exec(stmt); err != nil {
			t.Fatalf("插入來源資料 %q: %v", stmt, err)
		}
	}
	if err := old.SetMeta("scrape_full_at", "2026-12-10T00:00:00Z"); err != nil {
		t.Fatalf("寫入來源 meta: %v", err)
	}
	old.Close()

	toPath := filepath.Join(dir, "new.db")
	sum, err := seed(context.Background(), oldPath, toPath, false)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	if len(sum.Tables) != len(copyTables) {
		t.Fatalf("表格數 = %d，want %d", len(sum.Tables), len(copyTables))
	}

	q, err := db.OpenQuery(toPath)
	if err != nil {
		t.Fatalf("開啟目標: %v", err)
	}
	defer q.Close()

	want := map[string]int{
		"cards": 1, "skills": 1, "stages": 1, "stage_waves": 1,
		"tags": 1, "card_tags": 1, "skill_tags": 1, "aliases": 1,
		"extreme_threads": 1, "extreme_tabs": 1, "extreme_teams": 1, "extreme_card_stats": 1,
		"forum_threads": 1, "forum_replies": 1, "community_terms": 1, "timecard_nicknames": 1, "team_skills": 1,
		"agent_notes": 0, "checkup_players": 0, "checkup_cards": 0,
		"official_assets": 0, "official_tables": 0, "official_config": 0,
	}
	for table, n := range want {
		var got int
		if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&got); err != nil {
			t.Fatalf("統計 %s: %v", table, err)
		}
		if got != n {
			t.Errorf("%s 列數 = %d，want %d", table, got, n)
		}
	}

	// FTS rowid 必須原樣保留（fts_rowids 對照依賴它）。
	var rowid int64
	if err := q.SQL().QueryRow(`SELECT rowid FROM fts WHERE kind = 'card' AND ref_id = 1`).Scan(&rowid); err != nil {
		t.Fatalf("查詢 fts: %v", err)
	}
	if rowid != 42 {
		t.Errorf("fts rowid = %d，want 42", rowid)
	}
	var ftsRowid int64
	if err := q.SQL().QueryRow(`SELECT fts_rowid FROM fts_rowids WHERE kind = 'card' AND ref_id = 1`).Scan(&ftsRowid); err != nil {
		t.Fatalf("查詢 fts_rowids: %v", err)
	}
	if ftsRowid != 42 {
		t.Errorf("fts_rowids.fts_rowid = %d，want 42", ftsRowid)
	}

	// meta 只允許 schema_version（由 db.Open 寫入）；來源的 scrape_full_at 不應過來。
	var v string
	err = q.SQL().QueryRow(`SELECT value FROM meta WHERE key = 'scrape_full_at'`).Scan(&v)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("meta.scrape_full_at 不應被複製（err=%v, value=%q）", err, v)
	}
	if err := q.SQL().QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&v); err != nil || v != strconv.Itoa(db.CurrentSchemaVersion()) {
		t.Errorf("schema_version = %q（err=%v），want %d", v, err, db.CurrentSchemaVersion())
	}

	// 重複執行 idempotent。
	if _, err := seed(context.Background(), oldPath, toPath, false); err != nil {
		t.Fatalf("第二次 seed: %v", err)
	}
	var n int
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM cards`).Scan(&n); err != nil || n != 1 {
		t.Errorf("重跑後 cards 列數 = %d（err=%v），want 1", n, err)
	}

	// 同檔來源＝目標必須被拒絕。
	if _, err := seed(context.Background(), oldPath, oldPath, false); err == nil {
		t.Error("from == to 未被拒絕")
	}
}

// TestSeedOldSourceWithoutForumReplies 驗證較舊來源（v21 之前，例如 v10 純淨種子）
// 沒有 forum_replies 時，非 --skip-forum 模式仍可完成 seed（該表視為可選）。
func TestSeedOldSourceWithoutForumReplies(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "old21.db")
	s, err := db.Open(src)
	if err != nil {
		t.Fatalf("建立來源資料庫: %v", err)
	}
	if _, err := s.SQL().Exec(`INSERT INTO cards(id, name) VALUES(1, '莫莉')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SQL().Exec(`DROP TABLE forum_replies`); err != nil {
		t.Fatal(err)
	}
	// v30 才新增的 timecard_nicknames：舊來源沒有這張表也要能 seed。
	if _, err := s.SQL().Exec(`DROP TABLE timecard_nicknames`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SQL().Exec(`UPDATE meta SET value = '21' WHERE key = 'schema_version'`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	to := filepath.Join(dir, "to.db")
	sum, err := seed(context.Background(), src, to, false)
	if err != nil {
		t.Fatalf("seed v21 來源: %v", err)
	}
	for _, tr := range sum.Tables {
		if tr.Name == "forum_replies" || tr.Name == "timecard_nicknames" {
			t.Fatalf("v21 來源不應有 %s 複製結果", tr.Name)
		}
	}
	q, err := db.OpenQuery(to)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	var n int
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM forum_replies`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("forum_replies = %d, %v（want 0）", n, err)
	}
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM timecard_nicknames`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("timecard_nicknames = %d, %v（want 0）", n, err)
	}
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM cards`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("cards = %d, %v（want 1）", n, err)
	}
}

// TestSeedSameFileHardlink 驗證字串不同但實體相同的路徑（硬連結）
// 也會被 os.SameFile 擋下。
func TestSeedSameFileHardlink(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "seed.db")
	if err := os.WriteFile(from, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias.db")
	if err := os.Link(from, alias); err != nil {
		t.Skipf("此檔案系統不支援硬連結: %v", err)
	}
	if _, err := seed(context.Background(), from, alias, false); err == nil {
		t.Fatal("硬連結指向同一檔案未被拒絕")
	}
}

// TestSeedTwoPhaseValidation 驗證所有表的欄位會在第一次 DELETE 之前驗完：
// 來源較晚的表缺欄時，目標先前 seed 的資料必須原樣保留。
func TestSeedTwoPhaseValidation(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.db")
	s, err := db.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SQL().Exec(`INSERT INTO cards(id, name) VALUES(1, '莫莉')`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	to := filepath.Join(dir, "to.db")
	if _, err := seed(context.Background(), src, to, false); err != nil {
		t.Fatalf("第一次 seed: %v", err)
	}
	// 在目標留下標記列：若兩階段驗證失效，cards 會先被清空而留下半殘狀態。
	tgt, err := db.Open(to)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tgt.SQL().Exec(`INSERT INTO cards(id, name) VALUES(2, '標記卡')`); err != nil {
		t.Fatal(err)
	}
	tgt.Close()

	// 壞來源：把較晚複製的 team_skills.description 改名，製造缺欄。
	bad := filepath.Join(dir, "bad.db")
	copyFile(t, src, bad)
	b, err := db.Open(bad)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.SQL().Exec(`ALTER TABLE team_skills RENAME COLUMN description TO description_x`); err != nil {
		t.Fatalf("改名欄位: %v", err)
	}
	b.Close()

	_, err = seed(context.Background(), bad, to, false)
	if err == nil || !strings.Contains(err.Error(), "team_skills") {
		t.Fatalf("缺欄來源應在複製前失敗（got %v）", err)
	}

	q, err := db.OpenQuery(to)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	var n int
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM cards WHERE name = '標記卡'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("驗證失敗前目標不應被改動（標記卡 n=%d, err=%v）", n, err)
	}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestSeedSkipForumPreservesTargetForum 驗證 --skip-forum：目標的論壇表與 forum 的
// FTS 文件（含 rowid 對應）原樣保留；非 forum 的 FTS 文件以來源替換、rowid 重新配號
// 且 fts_rowids 對應一致。
func TestSeedSkipForumPreservesTargetForum(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.db")
	old, err := db.Open(oldPath)
	if err != nil {
		t.Fatalf("建立來源資料庫: %v", err)
	}
	for _, stmt := range []string{
		`INSERT INTO cards(id, name) VALUES(1, '莫莉')`,
		`INSERT INTO forum_threads(thread_id, title) VALUES(7, '本機舊串')`,
		`INSERT INTO forum_replies(thread_id, floor, body) VALUES(7, 2, '本機回文')`,
		`INSERT INTO community_terms(term) VALUES('本機術語')`,
		`INSERT INTO timecard_nicknames(nickname, card_id, score, support, samples, updated_at) VALUES('來源牌', 32, 10, 2, '[]', 't')`,
		`INSERT INTO fts(rowid, kind, ref_id, ref_key, name, tokens) VALUES(42, 'card', 1, '莫莉', '莫莉', '莫 莉')`,
		`INSERT INTO fts_rowids(kind, ref_id, fts_rowid) VALUES('card', 1, 42)`,
		`INSERT INTO fts(kind, ref_id, ref_key, name, tokens) VALUES('forum', 7, '7', '本機舊串', '本 機 舊 串')`,
	} {
		if _, err := old.SQL().Exec(stmt); err != nil {
			t.Fatalf("插入來源資料 %q: %v", stmt, err)
		}
	}
	old.Close()

	toPath := filepath.Join(dir, "new.db")
	target, err := db.Open(toPath)
	if err != nil {
		t.Fatalf("建立目標資料庫: %v", err)
	}
	for _, stmt := range []string{
		`INSERT INTO forum_threads(thread_id, title) VALUES(500, '遠端新串')`,
		`INSERT INTO forum_replies(thread_id, floor, body) VALUES(500, 48, '11201/54/1 排行')`,
		`INSERT INTO community_terms(term) VALUES('遠端術語')`,
		`INSERT INTO timecard_nicknames(nickname, card_id, score, support, samples, updated_at) VALUES('遠端牌', 54, 10, 2, '[]', 't')`,
		`INSERT INTO fts(kind, ref_id, ref_key, name, tokens) VALUES('card', 9, '舊卡', '舊卡', '舊 卡')`,
		`INSERT INTO fts_rowids(kind, ref_id, fts_rowid) SELECT 'card', 9, rowid FROM fts WHERE kind = 'card'`,
		`INSERT INTO fts(kind, ref_id, ref_key, name, tokens) VALUES('forum', 500, '500', '遠端新串', '遠 端 新 串')`,
		`INSERT INTO fts_rowids(kind, ref_id, fts_rowid) SELECT 'forum', 500, rowid FROM fts WHERE kind = 'forum'`,
	} {
		if _, err := target.SQL().Exec(stmt); err != nil {
			t.Fatalf("插入目標資料 %q: %v", stmt, err)
		}
	}
	target.Close()

	sum, err := seed(context.Background(), oldPath, toPath, true)
	if err != nil {
		t.Fatalf("seed --skip-forum: %v", err)
	}
	for _, tr := range sum.Tables {
		if tr.Name == "forum_threads" || tr.Name == "forum_replies" || tr.Name == "community_terms" || tr.Name == "timecard_nicknames" || tr.Name == "fts_rowids" {
			t.Fatalf("--skip-forum 不應複製 %s", tr.Name)
		}
	}

	q, err := db.OpenQuery(toPath)
	if err != nil {
		t.Fatalf("開啟目標: %v", err)
	}
	defer q.Close()

	// 目標的論壇文章與術語原樣保留（來源的不會進來）。
	var title string
	if err := q.SQL().QueryRow(`SELECT title FROM forum_threads WHERE thread_id = 500`).Scan(&title); err != nil || title != "遠端新串" {
		t.Fatalf("遠端論壇文章被動到：%q, %v", title, err)
	}
	var n int
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM forum_threads`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("forum_threads 列數 = %d, %v（來源的論壇文章不應進來）", n, err)
	}
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM community_terms WHERE term = '遠端術語'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("community_terms 遠端資料遺失：%d, %v", n, err)
	}
	// 回文同樣保留遠端（來源的回文不應進來）。
	var body string
	if err := q.SQL().QueryRow(`SELECT body FROM forum_replies WHERE thread_id = 500 AND floor = 48`).Scan(&body); err != nil || body != "11201/54/1 排行" {
		t.Fatalf("遠端回文被動到：%q, %v", body, err)
	}
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM forum_replies`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("forum_replies 列數 = %d, %v（來源的回文不應進來）", n, err)
	}
	// 學到的簡稱同樣保留遠端（來源的簡稱不應進來）。
	var nick string
	if err := q.SQL().QueryRow(`SELECT nickname FROM timecard_nicknames WHERE card_id = 54`).Scan(&nick); err != nil || nick != "遠端牌" {
		t.Fatalf("遠端簡稱表被動到：%q, %v", nick, err)
	}
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM timecard_nicknames`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("timecard_nicknames 列數 = %d, %v（來源的簡稱不應進來）", n, err)
	}

	// fts：forum 文件仍是遠端的；card 文件已換成來源（舊卡 ref 9 消失）。
	var refID int64
	if err := q.SQL().QueryRow(`SELECT ref_id FROM fts WHERE kind = 'forum'`).Scan(&refID); err != nil || refID != 500 {
		t.Fatalf("forum FTS 文件被動到：ref_id=%d, %v", refID, err)
	}
	if err := q.SQL().QueryRow(`SELECT ref_id FROM fts WHERE kind = 'card'`).Scan(&refID); err != nil || refID != 1 {
		t.Fatalf("card FTS 文件未替換：ref_id=%d, %v", refID, err)
	}
	if err := q.SQL().QueryRow(`SELECT COUNT(*) FROM fts WHERE kind = 'card' AND ref_id = 9`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("舊 card FTS 文件仍在：%d, %v", n, err)
	}

	// fts_rowids：card 對應指向實際 rowid；forum 對應維持遠端原值。
	var mapped, actual int64
	if err := q.SQL().QueryRow(`SELECT fts_rowid FROM fts_rowids WHERE kind = 'card' AND ref_id = 1`).Scan(&mapped); err != nil {
		t.Fatalf("查詢 card fts_rowids: %v", err)
	}
	if err := q.SQL().QueryRow(`SELECT rowid FROM fts WHERE kind = 'card' AND ref_id = 1`).Scan(&actual); err != nil {
		t.Fatalf("查詢 card fts rowid: %v", err)
	}
	if mapped != actual {
		t.Fatalf("card fts_rowids 對應不一致：mapped=%d actual=%d", mapped, actual)
	}
	if err := q.SQL().QueryRow(`SELECT fts_rowid FROM fts_rowids WHERE kind = 'forum' AND ref_id = 500`).Scan(&mapped); err != nil {
		t.Fatalf("查詢 forum fts_rowids: %v", err)
	}
	if err := q.SQL().QueryRow(`SELECT rowid FROM fts WHERE kind = 'forum' AND ref_id = 500`).Scan(&actual); err != nil || mapped != actual {
		t.Fatalf("forum fts_rowids 對應不一致：mapped=%d actual=%d err=%v", mapped, actual, err)
	}
}
