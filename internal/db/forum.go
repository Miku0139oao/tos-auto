// 巴哈社群文章（forum_threads）與社群術語表（community_terms）的存取層。
package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	entsql "entgo.io/ent/dialect/sql"

	"github.com/Miku0139oao/tos-auto/internal/db/ent"
	"github.com/Miku0139oao/tos-auto/internal/db/ent/communityterm"
	"github.com/Miku0139oao/tos-auto/internal/db/ent/forumthread"
	"github.com/Miku0139oao/tos-auto/internal/db/ent/predicate"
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

	// 以下欄位由查詢層（toolapi／ImportOne）視需要填入，不參與掃描。
	ReplyPosts     []ForumReply `json:"reply_posts,omitempty"`     // 已收錄的回文（依樓層）
	RepliesStored  int          `json:"replies_stored,omitempty"`  // 本機已收錄的回文數（實際入庫數）
	RepliesPartial bool         `json:"replies_partial,omitempty"` // 抓取中途失敗，只收錄了部分回文
	RepliesHint    string       `json:"replies_hint,omitempty"`    // 回文缺漏或截斷時的提示
}

// ForumReply 是一則已收錄的回文（樓層 >= 2）。
type ForumReply struct {
	Floor    int    `json:"floor"`
	Author   string `json:"author,omitempty"`
	PostedAt string `json:"posted_at,omitempty"`
	Body     string `json:"body"`
}

// ForumThreadExists 回報討論串是否已收錄。
func (d *DB) ForumThreadExists(id int64) (bool, error) {
	return d.ent.ForumThread.Query().Where(forumthread.ID(id)).Exist(context.Background())
}

// ForumThreadHasBody 回報討論串是否已收錄且有內文；內文為空的列應重新抓取。
func (d *DB) ForumThreadHasBody(id int64) (bool, error) {
	t, err := d.ent.ForumThread.Query().Where(forumthread.ID(id)).
		Select(forumthread.FieldBodyLen).Only(context.Background())
	if ent.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return t.BodyLen > 0, nil
}

// UpsertForumThread 寫入（或更新）一篇討論串並刷新其 FTS 列。
// 空字串／零值欄位不覆蓋既有資料（例如以 ImportOne 補抓時沒有列表的分類與回覆數）。
func (d *DB) UpsertForumThread(t *ForumThread) error {
	return d.Tx(func(tx *sql.Tx) error {
		if err := upsertForumThreadTx(tx, t); err != nil {
			return err
		}
		// FTS 以「實際存回資料庫的內容」重建（內文為空時 upsert 會保留舊內文），
		// 並一併納入已收錄的回文。
		return rebuildForumFTS(tx, t.ThreadID)
	})
}

// UpsertForumThreadWithReplies 在同一個交易內寫入討論串與回文，只重建一次 FTS。
// 匯入流程（Crawl／ImportOne）應優先使用：先 UpsertForumThread（以舊回文重建 FTS）
// 再 UpsertForumReplies（再重建一次）會重複重建，且中間狀態的 FTS 與實際內容短暫不一致。
func (d *DB) UpsertForumThreadWithReplies(t *ForumThread, replies []ForumReply, complete bool) (int, error) {
	n := 0
	err := d.Tx(func(tx *sql.Tx) error {
		if err := upsertForumThreadTx(tx, t); err != nil {
			return err
		}
		var err error
		if n, err = upsertForumRepliesTx(tx, t.ThreadID, replies, complete); err != nil {
			return err
		}
		return rebuildForumFTS(tx, t.ThreadID)
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// upsertForumThreadTx 是 UpsertForumThread 的交易內版本（不重建 FTS）。
// 以 ent 寫入討論串；空字串／零值欄位不覆蓋既有資料，語意與原本的
// INSERT ... ON CONFLICT DO UPDATE 逐欄 CASE 相同。
func upsertForumThreadTx(tx *sql.Tx, t *ForumThread) error {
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
	ctx := context.Background()
	ec := entForTx(tx)
	exists, err := ec.ForumThread.Query().Where(forumthread.ID(t.ThreadID)).Exist(ctx)
	if err != nil {
		return fmt.Errorf("查詢討論串 %d: %w", t.ThreadID, err)
	}
	if !exists {
		_, err := ec.ForumThread.Create().
			SetID(t.ThreadID).
			SetTitle(t.Title).
			SetType(t.Type).
			SetSubboard(t.SubBoard).
			SetAuthor(t.Author).
			SetPostedAt(t.PostedAt).
			SetGp(t.GP).
			SetReplies(t.Replies).
			SetPinned(t.Pinned).
			SetBody(t.Body).
			SetBodyLen(t.BodyLen).
			SetURL(t.URL).
			SetFetchedAt(t.FetchedAt).
			Save(ctx)
		if err != nil {
			return fmt.Errorf("寫入討論串 %d: %w", t.ThreadID, err)
		}
		return nil
	}
	upd := ec.ForumThread.UpdateOneID(t.ThreadID).
		SetTitle(t.Title).
		SetURL(t.URL).
		SetFetchedAt(t.FetchedAt)
	if t.Type != "" {
		upd.SetType(t.Type)
	}
	if t.SubBoard != "" {
		upd.SetSubboard(t.SubBoard)
	}
	if t.Author != "" {
		upd.SetAuthor(t.Author)
	}
	if t.PostedAt != "" {
		upd.SetPostedAt(t.PostedAt)
	}
	if t.GP != 0 {
		upd.SetGp(t.GP)
	}
	if t.Replies != 0 {
		upd.SetReplies(t.Replies)
	}
	if t.Pinned {
		upd.SetPinned(true)
	}
	if t.Body != "" {
		upd.SetBody(t.Body).SetBodyLen(t.BodyLen)
	}
	if _, err := upd.Save(ctx); err != nil {
		return fmt.Errorf("寫入討論串 %d: %w", t.ThreadID, err)
	}
	return nil
}

// UpsertForumReplies 寫入（或更新）一篇討論串的回文並重建其 FTS 文件。
// complete 為 true 表示所有頁面都已抓取：本次沒出現的樓層（站方刪文）一併移除；
// false（只抓了第一頁或中途失敗）只更新、不刪除，避免把先前抓到的回文清掉。
// 本次解析不到任何回文時一律不刪除既有資料：寧可留下舊回文，也不因頁面異常清空整串。
func (d *DB) UpsertForumReplies(threadID int64, replies []ForumReply, complete bool) (int, error) {
	n := 0
	err := d.Tx(func(tx *sql.Tx) error {
		var err error
		if n, err = upsertForumRepliesTx(tx, threadID, replies, complete); err != nil {
			return err
		}
		return rebuildForumFTS(tx, threadID)
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// upsertForumRepliesTx 是 UpsertForumReplies 的交易內版本（不重建 FTS）。
func upsertForumRepliesTx(tx *sql.Tx, threadID int64, replies []ForumReply, complete bool) (int, error) {
	if threadID <= 0 {
		return 0, fmt.Errorf("討論串編號無效：%d", threadID)
	}
	stamp := nowStamp()
	n := 0
	floors := make([]int, 0, len(replies))
	for _, r := range replies {
		if r.Floor <= 1 || strings.TrimSpace(r.Body) == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO forum_replies(thread_id, floor, author, posted_at, body, body_len, fetched_at)
			VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(thread_id, floor) DO UPDATE SET
			  author     = excluded.author,
			  posted_at  = excluded.posted_at,
			  body       = excluded.body,
			  body_len   = excluded.body_len,
			  fetched_at = excluded.fetched_at`,
			threadID, r.Floor, r.Author, r.PostedAt, r.Body, utf8.RuneCountInString(r.Body), stamp); err != nil {
			return 0, fmt.Errorf("寫入討論串 %d 回文 #%d: %w", threadID, r.Floor, err)
		}
		n++
		floors = append(floors, r.Floor)
	}
	// 只在「完整抓取且本次確實解析到回文」時修剪；空集合代表頁面異常（維護頁、
	// 版面改版、站方忽略分頁參數），不是「回文全被刪光」，不可據此清空整串。
	if complete && len(floors) > 0 {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(floors)), ",")
		args := make([]any, 0, len(floors)+1)
		args = append(args, threadID)
		for _, f := range floors {
			args = append(args, f)
		}
		if _, err := tx.Exec(`DELETE FROM forum_replies WHERE thread_id = ? AND floor NOT IN (`+ph+`)`, args...); err != nil {
			return 0, err
		}
	}
	return n, nil
}

// rebuildForumFTS 以標題＋第一樓＋全部回文重建討論串的 FTS 文件（kind='forum'）。
// 回文以「#樓層 作者：內文」串接，讓以卡片編號記載的通關紀錄可被搜尋命中。
func rebuildForumFTS(tx *sql.Tx, threadID int64) error {
	var title, body string
	if err := tx.QueryRow(`SELECT title, body FROM forum_threads WHERE thread_id = ?`, threadID).
		Scan(&title, &body); err != nil {
		return fmt.Errorf("讀回討論串 %d: %w", threadID, err)
	}
	var sb strings.Builder
	sb.WriteString(title)
	sb.WriteString("\n")
	sb.WriteString(body)
	rows, err := tx.Query(`SELECT floor, author, body FROM forum_replies WHERE thread_id = ? ORDER BY floor`, threadID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var floor int
		var author, text string
		if err := rows.Scan(&floor, &author, &text); err != nil {
			rows.Close()
			return err
		}
		sb.WriteString("\n#")
		sb.WriteString(strconv.Itoa(floor))
		if author != "" {
			sb.WriteString(" ")
			sb.WriteString(author)
		}
		sb.WriteString("：")
		sb.WriteString(text)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	return refreshFTS(tx, "forum", threadID, strconv.FormatInt(threadID, 10), sb.String())
}

// ListForumReplies 讀取討論串的回文（依樓層遞增）；limit <= 0 時用預設 200、上限 1000。
func (d *DB) ListForumReplies(threadID int64, limit int) ([]ForumReply, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	rows, err := d.sql.Query(`SELECT floor, author, posted_at, body FROM forum_replies
		WHERE thread_id = ? ORDER BY floor LIMIT ?`, threadID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ForumReply
	for rows.Next() {
		var r ForumReply
		if err := rows.Scan(&r.Floor, &r.Author, &r.PostedAt, &r.Body); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ForumReplyCount 回傳討論串已收錄的回文數。
func (d *DB) ForumReplyCount(threadID int64) (int, error) {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM forum_replies WHERE thread_id = ?`, threadID).Scan(&n)
	return n, err
}

// ForumReplyMaxFloor 回傳討論串已收錄回文的最高樓層（沒有任何回文時為 0）。
// 增量刷新（forum.Importer.RefreshHot）以它決定從哪一頁開始補抓。
func (d *DB) ForumReplyMaxFloor(threadID int64) (int, error) {
	var n sql.NullInt64
	err := d.sql.QueryRow(`SELECT MAX(floor) FROM forum_replies WHERE thread_id = ?`, threadID).Scan(&n)
	return int(n.Int64), err
}

// forumThreadFromEnt 把 ent 實體轉回領域結構。
func forumThreadFromEnt(e *ent.ForumThread) *ForumThread {
	return &ForumThread{
		ThreadID:  e.ID,
		Title:     e.Title,
		Type:      e.Type,
		SubBoard:  e.Subboard,
		Author:    e.Author,
		PostedAt:  e.PostedAt,
		GP:        e.Gp,
		Replies:   e.Replies,
		Pinned:    e.Pinned,
		Body:      e.Body,
		BodyLen:   e.BodyLen,
		URL:       e.URL,
		FetchedAt: e.FetchedAt,
	}
}

// GetForumThread 讀取單篇討論串（含內文）。
func (d *DB) GetForumThread(id int64) (*ForumThread, error) {
	e, err := d.ent.ForumThread.Get(context.Background(), id)
	if ent.IsNotFound(err) {
		return nil, fmt.Errorf("找不到巴哈討論串 %d（尚未收錄；先用 tos_forum_refresh 或 tos-tool forum crawl 抓取）", id)
	}
	if err != nil {
		return nil, err
	}
	return forumThreadFromEnt(e), nil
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

	// 命中位置在第一樓以外時，補上第一則命中的回文（供摘要使用）。
	ReplyFloor  int
	ReplyBody   string
	ReplyNeedle string // 實際命中的查詢詞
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
// 索引涵蓋第一樓與回文；命中位置在回文時會補上該則回文供摘要。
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
	hits, err := d.searchForumOnce(query, typ, limit)
	if err != nil {
		return nil, err
	}
	d.fillReplyMatches(hits, query)
	return hits, nil
}

// searchForumOnce 執行單次檢索（不含回文命中補強）。
func (d *DB) searchForumOnce(query, typ string, limit int) ([]ForumHit, error) {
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

// fillReplyMatches 為第一樓未命中的結果補上第一則命中的回文（樓層＋內文），
// 讓以卡片編號記載的通關紀錄（如「11201/54/1 排行」）能出現在摘要裡。
// 每個 hit 只發一次查詢（所有查詢詞以 OR 併入），避免「hit 數×詞數」次 LIKE。
func (d *DB) fillReplyMatches(hits []ForumHit, query string) {
	needles := make([]string, 0, 4)
	for _, n := range strings.Fields(query) {
		if len([]rune(n)) >= 2 {
			needles = append(needles, n)
		}
	}
	if len(needles) == 0 {
		return
	}
	for i := range hits {
		// 只有當所有查詢詞都已出現在第一樓內文才略過；若第一樓只含部分查詢詞
		// （例：「排行」在 1F、「11201」在回文），仍要以尚未出現的詞查回文補摘要。
		missing := missingNeedles(hits[i].Body, needles)
		if len(missing) == 0 {
			continue
		}
		floor, body, needle, ok := d.firstReplyLike(hits[i].ThreadID, missing)
		if ok {
			hits[i].ReplyFloor = floor
			hits[i].ReplyBody = body
			hits[i].ReplyNeedle = needle
		}
	}
}

// missingNeedles 回傳尚未出現在 text 的查詢詞；全部已出現時回 nil。
func missingNeedles(text string, needles []string) []string {
	var missing []string
	for _, n := range needles {
		if n != "" && !strings.Contains(text, n) {
			missing = append(missing, n)
		}
	}
	return missing
}

// firstReplyLike 找出討論串中第一則內文包含任一 needle 的回文（單一查詢），
// 並回報實際命中的詞供摘要使用。
func (d *DB) firstReplyLike(threadID int64, needles []string) (int, string, string, bool) {
	if len(needles) == 0 {
		return 0, "", "", false
	}
	conds := make([]string, len(needles))
	args := make([]any, 0, len(needles)+1)
	args = append(args, threadID)
	for i, n := range needles {
		conds[i] = `body LIKE ? ESCAPE '\'`
		args = append(args, likeContains(n))
	}
	var floor int
	var body string
	err := d.sql.QueryRow(`SELECT floor, body FROM forum_replies
		WHERE thread_id = ? AND (`+strings.Join(conds, " OR ")+`) ORDER BY floor LIMIT 1`,
		args...).Scan(&floor, &body)
	if err != nil {
		return 0, "", "", false
	}
	needle := needles[0]
	for _, n := range needles {
		if strings.Contains(body, n) {
			needle = n
			break
		}
	}
	return floor, body, needle, true
}

// CardIDsByName 以卡片完整名稱（或卡片別名）查所有同名的卡片編號（依編號遞增、最多 limit 筆）。
// 通關隊長彙整的回文只寫卡片編號，搜尋角色名時要先展開成編號才對得上；
// 同名多卡（例如不同星數形態共用名稱）全部都要展開，只取最小編號會漏掉其他形態。
func (d *DB) CardIDsByName(name string, limit int) []int64 {
	name = strings.TrimSpace(name)
	if name == "" || limit <= 0 {
		return nil
	}
	ids := make([]int64, 0, limit)
	appendRows := func(q string) {
		rows, err := d.sql.Query(q, name, limit-len(ids))
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return
			}
			if id > 0 {
				ids = append(ids, id)
			}
		}
	}
	appendRows(`SELECT id FROM cards WHERE name = ? ORDER BY id LIMIT ?`)
	if len(ids) < limit {
		appendRows(`SELECT ref_id FROM aliases WHERE kind = 'card' AND alias = ? AND ref_id > 0 ORDER BY ref_id LIMIT ?`)
	}
	// 去重（名稱命中與別名可能重疊）。
	seen := make(map[int64]bool, len(ids))
	out := ids[:0]
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// CardIDsContaining 以「名稱包含」查卡片編號（例如「深雪」對到「司波深雪」）。
// 只接受 2 字以上的查詢；為避免泛用詞誤展開（「地獄 攻略」的「地獄」對到
// 「地獄三頭犬」），只接受查詢是名稱的結尾（後綴，如「深雪」之於「司波深雪」）
// 或至少 3 字的名稱開頭（前綴）；命中超過 limit 張視為過於寬鬆，回 nil。
func (d *DB) CardIDsContaining(name string, limit int) []int64 {
	name = strings.TrimSpace(name)
	if len([]rune(name)) < 2 || limit <= 0 {
		return nil
	}
	rows, err := d.sql.Query(`SELECT id FROM cards
		WHERE name LIKE ? ESCAPE '\'
		  AND (substr(name, -length(?)) = ? OR (length(?) >= 3 AND substr(name, 1, length(?)) = ?))
		ORDER BY id LIMIT ?`,
		likeContains(name), name, name, name, name, name, limit+1)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil
		}
		ids = append(ids, id)
	}
	if len(ids) > limit {
		return nil
	}
	return ids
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
	// FTS 對不上時（全形數字、罕字）連回文一起退路檢索：卡片編號多半只寫在回文裡。
	q := `SELECT ` + forumHitCols + ` FROM forum_threads
	      WHERE (title LIKE ? ESCAPE '\' OR body LIKE ? ESCAPE '\'
	             OR EXISTS (SELECT 1 FROM forum_replies r
	                        WHERE r.thread_id = forum_threads.thread_id AND r.body LIKE ? ESCAPE '\'))`
	args := []any{like, like, like}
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

// ForumThreadsByTitleNeedles 回傳標題（去空白並轉小寫）同時包含所有 needles
// （不分大小寫、忽略空白）的已收錄討論串；postedFrom／postedTo 非空時以
// posted_at（YYYY-MM-DD HH:MM:SS，postedTo 為不含上限）過濾。
// 依 GP 遞減、thread_id 遞減排序，最多 limit 筆；回傳含 body 供摘要使用。
func (d *DB) ForumThreadsByTitleNeedles(needles []string, postedFrom, postedTo string, limit int) ([]ForumHit, error) {
	if limit <= 0 {
		limit = 10
	}
	normTitle := `lower(replace(replace(title, ' ', ''), char(12288), ''))`
	q := `SELECT ` + forumHitCols + ` FROM forum_threads WHERE 1=1`
	var args []any
	for _, n := range needles {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" {
			continue
		}
		q += ` AND ` + normTitle + ` LIKE ? ESCAPE '\'`
		args = append(args, likeContains(n))
	}
	if postedFrom != "" {
		q += ` AND posted_at >= ?`
		args = append(args, postedFrom)
	}
	if postedTo != "" {
		q += ` AND posted_at < ?`
		args = append(args, postedTo)
	}
	q += ` ORDER BY gp DESC, thread_id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("檢索社群文章標題: %w", err)
	}
	return d.scanForumHits(rows)
}

// ListForumThreads 列出已收錄文章（不含內文，供清單／匯出索引）。
func (d *DB) ListForumThreads(typ string, limit int) ([]ForumThread, error) {
	if limit <= 0 {
		limit = 50
	}
	q := d.ent.ForumThread.Query().
		Select(forumthread.FieldID, forumthread.FieldTitle, forumthread.FieldType,
			forumthread.FieldSubboard, forumthread.FieldAuthor, forumthread.FieldPostedAt,
			forumthread.FieldGp, forumthread.FieldReplies, forumthread.FieldPinned,
			forumthread.FieldBodyLen, forumthread.FieldURL, forumthread.FieldFetchedAt).
		Order(ent.Desc(forumthread.FieldID)).
		Limit(limit)
	if typ != "" {
		q.Where(forumthread.TypeEQ(typ))
	}
	nodes, err := q.All(context.Background())
	if err != nil {
		return nil, err
	}
	var out []ForumThread
	for _, e := range nodes {
		out = append(out, *forumThreadFromEnt(e))
	}
	return out, nil
}

// ForumThreadsForExport 依時間新→舊回傳完整文章（含內文），供語料匯出。
func (d *DB) ForumThreadsForExport(limit int) ([]ForumThread, error) {
	q := d.ent.ForumThread.Query().Order(ent.Desc(forumthread.FieldID))
	if limit > 0 {
		q.Limit(limit)
	}
	nodes, err := q.All(context.Background())
	if err != nil {
		return nil, err
	}
	var out []ForumThread
	for _, e := range nodes {
		out = append(out, *forumThreadFromEnt(e))
	}
	return out, nil
}

// ForumThreadsMatchingTitle 列出標題含 filter 的已收錄討論串（新→舊），供回文回填。
// filter 為空字串時列出全部；limit <= 0 時不限制。
// TitleContains 會轉義 LIKE 萬用字元（%、_、\）並附 ESCAPE '\'，語意與原 likeContains 相同。
func (d *DB) ForumThreadsMatchingTitle(filter string, limit int) ([]ForumThread, error) {
	q := d.ent.ForumThread.Query().Order(ent.Desc(forumthread.FieldID))
	if filter != "" {
		q.Where(forumthread.TitleContains(filter))
	}
	if limit > 0 {
		q.Limit(limit)
	}
	nodes, err := q.All(context.Background())
	if err != nil {
		return nil, err
	}
	var out []ForumThread
	for _, e := range nodes {
		out = append(out, *forumThreadFromEnt(e))
	}
	return out, nil
}

// ForumStats 是論壇語料統計。
type ForumStats struct {
	Threads   int            `json:"threads"`
	WithBody  int            `json:"with_body"`
	BodyChars int            `json:"body_chars"`
	Replies   int            `json:"replies"`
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
	_ = d.sql.QueryRow(`SELECT COUNT(*) FROM forum_replies`).Scan(&s.Replies)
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
		ctx := context.Background()
		ec := entForTx(tx)
		if _, err := ec.CommunityTerm.Delete().Exec(ctx); err != nil {
			return err
		}
		stamp := nowStamp()
		for _, term := range order {
			t := latest[term]
			if _, err := ec.CommunityTerm.Create().
				SetID(term).
				SetCategory(t.Category).
				SetMeaning(t.Meaning).
				SetAliases(JSONOr(t.Aliases, "[]")).
				SetExamples(t.Examples).
				SetSource(t.Source).
				SetEra(t.Era).
				SetUpdatedAt(stamp).
				Save(ctx); err != nil {
				return fmt.Errorf("寫入術語 %q: %w", term, err)
			}
			n++
		}
		return nil
	})
	return n, err
}

// SearchTerms 以 LIKE 檢索術語（term／aliases／meaning）；q 為空時列出分類下所有術語。
// *Contains 會轉義 LIKE 萬用字元並附 ESCAPE '\'，語意與原 likeContains 相同。
func (d *DB) SearchTerms(q, category string, limit int) ([]CommunityTerm, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	query := d.ent.CommunityTerm.Query()
	if s := strings.TrimSpace(q); s != "" {
		// 主鍵 term 是字串 id 欄位，ent 不對 id 產生 Contains 述詞，改用 FieldContains 組合。
		query.Where(communityterm.Or(
			predicate.CommunityTerm(entsql.FieldContains(communityterm.FieldID, s)),
			communityterm.AliasesContains(s),
			communityterm.MeaningContains(s),
		))
	}
	if category != "" {
		query.Where(communityterm.CategoryEQ(category))
	}
	nodes, err := query.
		Order(ent.Asc(communityterm.FieldCategory), ent.Asc(communityterm.FieldID)).
		Limit(limit).
		All(context.Background())
	if err != nil {
		return nil, fmt.Errorf("檢索術語表: %w", err)
	}
	var out []CommunityTerm
	for _, e := range nodes {
		t := CommunityTerm{
			Term:     e.ID,
			Category: e.Category,
			Meaning:  e.Meaning,
			Examples: e.Examples,
			Source:   e.Source,
			Era:      e.Era,
		}
		_ = json.Unmarshal([]byte(e.Aliases), &t.Aliases)
		out = append(out, t)
	}
	return out, nil
}
