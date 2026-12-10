// 巴哈社群文章（forum_threads）與社群術語表（community_terms）的存取層。
package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/parser"
)

// ForumThread 是一篇已收錄的巴哈討論串（第一樓）。
type ForumThread struct {
	ThreadID  int64  `json:"thread_id"`
	Title     string `json:"title"`
	Type      string `json:"type"`     // 討論／攻略／心得／密技／情報／閒聊…
	SubBoard  string `json:"subboard"` // 綜合討論／攻略心得／官方情報／健檢專區…
	Author    string `json:"author"`
	PostedAt  string `json:"posted_at"`
	GP        int    `json:"gp"`
	Replies   int    `json:"replies"`
	Pinned    bool   `json:"pinned"`
	Body      string `json:"body,omitempty"`
	BodyLen   int    `json:"body_len"`
	URL       string `json:"url"`
	FetchedAt string `json:"fetched_at"`
}

const forumThreadCols = `thread_id, title, type, subboard, author, posted_at, gp, replies, pinned, body, body_len, url, fetched_at`

// ForumThreadExists 回報討論串是否已收錄。
func (d *DB) ForumThreadExists(id int64) (bool, error) {
	var one int
	err := d.sql.QueryRow(`SELECT 1 FROM forum_threads WHERE thread_id = ?`, id).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// ForumThreadHasBody 回報討論串是否已收錄且有內文；內文為空的列應重新抓取。
func (d *DB) ForumThreadHasBody(id int64) (bool, error) {
	var n int
	err := d.sql.QueryRow(`SELECT body_len FROM forum_threads WHERE thread_id = ?`, id).Scan(&n)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// UpsertForumThread 寫入（或更新）一篇討論串並刷新其 FTS 列。
// 空字串／零值欄位不覆蓋既有資料（例如以 ImportOne 補抓時沒有列表的分類與回覆數）。
func (d *DB) UpsertForumThread(t *ForumThread) error {
	if t.ThreadID <= 0 {
		return fmt.Errorf("討論串編號無效：%d", t.ThreadID)
	}
	if strings.TrimSpace(t.Title) == "" {
		return fmt.Errorf("討論串 %d 缺少標題", t.ThreadID)
	}
	if t.FetchedAt == "" {
		t.FetchedAt = nowStamp()
	}
	if t.URL == "" {
		t.URL = fmt.Sprintf("https://forum.gamer.com.tw/C.php?bsn=23805&snA=%d", t.ThreadID)
	}
	t.BodyLen = utf8.RuneCountInString(t.Body)
	pinned := 0
	if t.Pinned {
		pinned = 1
	}
	return d.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO forum_threads(`+forumThreadCols+`)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(thread_id) DO UPDATE SET
			  title      = excluded.title,
			  type       = CASE WHEN excluded.type = '' THEN forum_threads.type ELSE excluded.type END,
			  subboard   = CASE WHEN excluded.subboard = '' THEN forum_threads.subboard ELSE excluded.subboard END,
			  author     = CASE WHEN excluded.author = '' THEN forum_threads.author ELSE excluded.author END,
			  posted_at  = CASE WHEN excluded.posted_at = '' THEN forum_threads.posted_at ELSE excluded.posted_at END,
			  gp         = CASE WHEN excluded.gp = 0 THEN forum_threads.gp ELSE excluded.gp END,
			  replies    = CASE WHEN excluded.replies = 0 THEN forum_threads.replies ELSE excluded.replies END,
			  pinned     = CASE WHEN excluded.pinned = 0 THEN forum_threads.pinned ELSE excluded.pinned END,
			  body       = CASE WHEN excluded.body = '' THEN forum_threads.body ELSE excluded.body END,
			  body_len   = CASE WHEN excluded.body = '' THEN forum_threads.body_len ELSE excluded.body_len END,
			  url        = excluded.url,
			  fetched_at = excluded.fetched_at`,
			t.ThreadID, t.Title, t.Type, t.SubBoard, t.Author, t.PostedAt,
			t.GP, t.Replies, pinned, t.Body, t.BodyLen, t.URL, t.FetchedAt)
		if err != nil {
			return fmt.Errorf("寫入討論串 %d: %w", t.ThreadID, err)
		}
		// 以「實際存回資料庫的內容」重建 FTS：內文為空時 upsert 會保留舊內文，
		// FTS 也必須用舊內文，否則舊內容會從索引消失。
		var effTitle, effBody string
		if err := tx.QueryRow(`SELECT title, body FROM forum_threads WHERE thread_id = ?`, t.ThreadID).
			Scan(&effTitle, &effBody); err != nil {
			return fmt.Errorf("讀回討論串 %d: %w", t.ThreadID, err)
		}
		return refreshFTS(tx, "forum", t.ThreadID, strconv.FormatInt(t.ThreadID, 10), effTitle+"\n"+effBody)
	})
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanForumThread(sc rowScanner) (*ForumThread, error) {
	var t ForumThread
	var pinned int
	if err := sc.Scan(&t.ThreadID, &t.Title, &t.Type, &t.SubBoard, &t.Author, &t.PostedAt,
		&t.GP, &t.Replies, &pinned, &t.Body, &t.BodyLen, &t.URL, &t.FetchedAt); err != nil {
		return nil, err
	}
	t.Pinned = pinned != 0
	return &t, nil
}

// GetForumThread 讀取單篇討論串（含內文）。
func (d *DB) GetForumThread(id int64) (*ForumThread, error) {
	t, err := scanForumThread(d.sql.QueryRow(`SELECT `+forumThreadCols+` FROM forum_threads WHERE thread_id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("找不到巴哈討論串 %d（尚未收錄；先用 tos_forum_refresh 或 tos-tool forum crawl 抓取）", id)
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

// ForumHit 是一筆文章檢索結果（含內文供上層擷取摘要）。
type ForumHit struct {
	ThreadID int64
	Title    string
	Type     string
	SubBoard string
	Author   string
	PostedAt string
	GP       int
	Replies  int
	Body     string
	URL      string
}

const forumHitCols = `thread_id, title, type, subboard, author, posted_at, gp, replies, body, url`

func (d *DB) scanForumHits(rows *sql.Rows) ([]ForumHit, error) {
	defer rows.Close()
	var out []ForumHit
	for rows.Next() {
		var h ForumHit
		if err := rows.Scan(&h.ThreadID, &h.Title, &h.Type, &h.SubBoard, &h.Author,
			&h.PostedAt, &h.GP, &h.Replies, &h.Body, &h.URL); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SearchForum 全文檢索已收錄的文章（AND 精確優先，無結果退回 OR；再無才 LIKE）。
func (d *DB) SearchForum(query, typ string, limit int) ([]ForumHit, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("查詢字串不可為空")
	}
	andExpr, orExpr := parser.FTSQuery(query)
	if andExpr == "" {
		return d.likeForum(query, typ, limit)
	}
	hits, err := d.ftsForum(andExpr, typ, limit)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 && orExpr != andExpr {
		hits, err = d.ftsForum(orExpr, typ, limit)
		if err != nil {
			return nil, err
		}
	}
	if len(hits) == 0 {
		// FTS 斷詞對不上（例如全形符號、單一罕字）時退回 LIKE。
		return d.likeForum(query, typ, limit)
	}
	return hits, nil
}

func (d *DB) ftsForum(match, typ string, limit int) ([]ForumHit, error) {
	q := `SELECT ` + forumHitCols + `
	      FROM fts JOIN forum_threads ON forum_threads.thread_id = fts.ref_id
	      WHERE fts MATCH ? AND fts.kind = 'forum'`
	args := []any{match}
	if typ != "" {
		q += ` AND forum_threads.type = ?`
		args = append(args, typ)
	}
	q += ` ORDER BY bm25(fts) LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("全文檢索（社群文章）: %w", err)
	}
	return d.scanForumHits(rows)
}

// likeContains 把使用者輸入包成 LIKE 的「包含」pattern，跳脫 %、_ 與反斜線。
// 搭配 SQL 的 ESCAPE '\' 使用，避免輸入被當成萬用字元。
func likeContains(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

func (d *DB) likeForum(query, typ string, limit int) ([]ForumHit, error) {
	like := likeContains(query)
	q := `SELECT ` + forumHitCols + ` FROM forum_threads WHERE (title LIKE ? ESCAPE '\' OR body LIKE ? ESCAPE '\')`
	args := []any{like, like}
	if typ != "" {
		q += ` AND type = ?`
		args = append(args, typ)
	}
	q += ` ORDER BY gp DESC, thread_id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("檢索（社群文章）: %w", err)
	}
	return d.scanForumHits(rows)
}

// ListForumThreads 列出已收錄文章（不含內文，供清單／匯出索引）。
func (d *DB) ListForumThreads(typ string, limit int) ([]ForumThread, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT thread_id, title, type, subboard, author, posted_at, gp, replies, pinned, '' AS body, body_len, url, fetched_at
	      FROM forum_threads`
	args := []any{}
	if typ != "" {
		q += ` WHERE type = ?`
		args = append(args, typ)
	}
	q += ` ORDER BY thread_id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ForumThread
	for rows.Next() {
		t, err := scanForumThread(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ForumThreadsForExport 依時間新→舊回傳完整文章（含內文），供語料匯出。
func (d *DB) ForumThreadsForExport(limit int) ([]ForumThread, error) {
	q := `SELECT ` + forumThreadCols + ` FROM forum_threads ORDER BY thread_id DESC`
	args := []any{}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ForumThread
	for rows.Next() {
		t, err := scanForumThread(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ForumStats 是論壇語料統計。
type ForumStats struct {
	Threads   int            `json:"threads"`
	WithBody  int            `json:"with_body"`
	BodyChars int            `json:"body_chars"`
	LastCrawl string         `json:"last_crawl,omitempty"`
	ByType    map[string]int `json:"by_type,omitempty"`
	Terms     int            `json:"terms"`
}

// ForumStats 回傳論壇語料與術語表的統計。
func (d *DB) ForumStats() (*ForumStats, error) {
	s := &ForumStats{ByType: map[string]int{}}
	if err := d.sql.QueryRow(`SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN body_len > 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(body_len), 0) FROM forum_threads`).Scan(&s.Threads, &s.WithBody, &s.BodyChars); err != nil {
		return nil, err
	}
	rows, err := d.sql.Query(`SELECT type, COUNT(*) FROM forum_threads GROUP BY type ORDER BY COUNT(*) DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var typ string
		var n int
		if err := rows.Scan(&typ, &n); err != nil {
			return nil, err
		}
		if typ == "" {
			typ = "（未分類）"
		}
		s.ByType[typ] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if v, ok, err := d.GetMeta("forum_last_crawl_at"); err == nil && ok {
		s.LastCrawl = v
	}
	_ = d.sql.QueryRow(`SELECT COUNT(*) FROM community_terms`).Scan(&s.Terms)
	return s, nil
}

// ───────────────────────── 社群術語表 ─────────────────────────

// CommunityTerm 是一筆社群術語（黑話、簡稱、玩法用語）。
type CommunityTerm struct {
	Term     string   `json:"term"`
	Category string   `json:"category"` // 轉珠／組隊／養成／關卡／資源／卡片／社群…
	Meaning  string   `json:"meaning"`
	Aliases  []string `json:"aliases,omitempty"`
	Examples string   `json:"examples,omitempty"`
	Source   string   `json:"source,omitempty"` // 出處（巴哈 thread_id 或「整併」）
	Era      string   `json:"era,omitempty"`    // 現行｜歷史｜不確定
}

// ReplaceCommunityTerms 以給定清單全量替換術語表（重複的 term 保留最後一筆）。
func (d *DB) ReplaceCommunityTerms(terms []CommunityTerm) (int, error) {
	// 先依 term 去重（後者覆蓋前者），回傳值才是實際寫入的筆數。
	latest := make(map[string]CommunityTerm, len(terms))
	order := make([]string, 0, len(terms))
	for _, t := range terms {
		term := strings.TrimSpace(t.Term)
		if term == "" {
			continue
		}
		if _, ok := latest[term]; !ok {
			order = append(order, term)
		}
		t.Term = term
		latest[term] = t
	}
	n := 0
	err := d.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM community_terms`); err != nil {
			return err
		}
		stmt, err := tx.Prepare(`INSERT INTO community_terms(term, category, meaning, aliases, examples, source, era, updated_at)
			VALUES(?,?,?,?,?,?,?,?)
			ON CONFLICT(term) DO UPDATE SET
			  category = excluded.category, meaning = excluded.meaning, aliases = excluded.aliases,
			  examples = excluded.examples, source = excluded.source, era = excluded.era, updated_at = excluded.updated_at`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		stamp := nowStamp()
		for _, term := range order {
			t := latest[term]
			if _, err := stmt.Exec(term, t.Category, t.Meaning, JSONOr(t.Aliases, "[]"),
				t.Examples, t.Source, t.Era, stamp); err != nil {
				return fmt.Errorf("寫入術語 %q: %w", term, err)
			}
			n++
		}
		return nil
	})
	return n, err
}

// SearchTerms 以 LIKE 檢索術語（term／aliases／meaning）；q 為空時列出分類下所有術語。
func (d *DB) SearchTerms(q, category string, limit int) ([]CommunityTerm, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	conds := []string{"1=1"}
	args := []any{}
	if q = strings.TrimSpace(q); q != "" {
		like := likeContains(q)
		conds = append(conds, `(term LIKE ? ESCAPE '\' OR aliases LIKE ? ESCAPE '\' OR meaning LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like)
	}
	if category != "" {
		conds = append(conds, "category = ?")
		args = append(args, category)
	}
	rows, err := d.sql.Query(`SELECT term, category, meaning, aliases, examples, source, era
		FROM community_terms WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY category, term LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("檢索術語表: %w", err)
	}
	defer rows.Close()
	var out []CommunityTerm
	for rows.Next() {
		var t CommunityTerm
		var aliases string
		if err := rows.Scan(&t.Term, &t.Category, &t.Meaning, &aliases, &t.Examples, &t.Source, &t.Era); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(aliases), &t.Aliases)
		out = append(out, t)
	}
	return out, rows.Err()
}
