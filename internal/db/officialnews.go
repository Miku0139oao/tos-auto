package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// 本檔是神魔之塔官方網站消息（official_news）的存取層。
// 資料由 internal/officialnews 從官網（towerofsaviors.com）的 WordPress.com 公開
// REST API 同步：content_html 已以白名單清理、content_text 為純文字；
// 同步流程與清理規則見該套件檔頭。

// OfficialNews 是一則官方網站消息（official_news 一列）。
// 清單查詢（ListOfficialNews）不載入 ContentHTML／ContentText 以省傳輸與記憶體。
type OfficialNews struct {
	ID          int64    `json:"id"`
	Title       string   `json:"title"`
	URL         string   `json:"url"`
	PublishedAt string   `json:"published_at"` // UTC RFC3339
	ModifiedAt  string   `json:"modified_at"`  // UTC RFC3339
	Category    string   `json:"category"`     // 主要顯示分類（慶祝活動｜公告｜新聞稿｜版本更新｜…）
	Categories  []string `json:"categories"`   // 官方分類名稱（全部）
	Summary     string   `json:"summary"`
	CoverURL    string   `json:"cover_url"`
	ContentHTML string   `json:"content_html,omitempty"`
	ContentText string   `json:"content_text,omitempty"`
	Images      []string `json:"images,omitempty"`
	Author      string   `json:"author,omitempty"`
	FetchedAt   string   `json:"fetched_at"`
}

// OfficialNewsCategory 是官方消息分類與符合的文章數（列表篩選用）。
type OfficialNewsCategory struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

// OfficialNewsFilter 是官方消息列表查詢條件；零值＝全部、依發佈時間新到舊。
type OfficialNewsFilter struct {
	Category string // 分類名稱：主要分類（慶祝活動）或任一官方分類（公告／新聞稿／…）
	Query    string // 關鍵字：空白分隔多詞時全部需命中（標題或內文）
	Since    string // published_at >= 此時間（UTC RFC3339，可空）
	Before   string // published_at < 此時間（UTC RFC3339，可空）
	Limit    int    // <=0 或 >100 時用 20
	Offset   int
}

const officialNewsListCols = `id, title, url, published_at, modified_at, category, categories,
	summary, cover_url, images, author, fetched_at`

func encodeNewsList(v []string) string {
	if len(v) == 0 {
		return "[]"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func decodeNewsList(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" || s == "[]" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal([]byte(s), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func (d *DB) scanOfficialNews(sc interface{ Scan(...any) error }, withBody bool) (OfficialNews, error) {
	var n OfficialNews
	var cats, images string
	if withBody {
		err := sc.Scan(&n.ID, &n.Title, &n.URL, &n.PublishedAt, &n.ModifiedAt, &n.Category, &cats,
			&n.Summary, &n.CoverURL, &n.ContentHTML, &n.ContentText, &images, &n.Author, &n.FetchedAt)
		if err != nil {
			return n, err
		}
	} else {
		err := sc.Scan(&n.ID, &n.Title, &n.URL, &n.PublishedAt, &n.ModifiedAt, &n.Category, &cats,
			&n.Summary, &n.CoverURL, &images, &n.Author, &n.FetchedAt)
		if err != nil {
			return n, err
		}
	}
	n.Categories = decodeNewsList(cats)
	n.Images = decodeNewsList(images)
	return n, nil
}

// UpsertOfficialNews 以單一交易寫入或更新一批官方消息（以 WordPress post ID 為主鍵）。
// 回傳新增與更新的筆數（先前不存在＝新增）。
func (d *DB) UpsertOfficialNews(items []OfficialNews) (inserted int, updated int, err error) {
	if len(items) == 0 {
		return 0, 0, nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	for _, n := range items {
		var exists int
		switch err := tx.QueryRow(`SELECT 1 FROM official_news WHERE id = ?`, n.ID).Scan(&exists); err {
		case nil:
		case sql.ErrNoRows:
		default:
			return 0, 0, err
		}
		if _, err := tx.Exec(`INSERT INTO official_news(
				id, title, url, published_at, modified_at, category, categories,
				summary, cover_url, content_html, content_text, images, author, fetched_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				title = excluded.title,
				url = excluded.url,
				published_at = excluded.published_at,
				modified_at = excluded.modified_at,
				category = excluded.category,
				categories = excluded.categories,
				summary = excluded.summary,
				cover_url = excluded.cover_url,
				content_html = excluded.content_html,
				content_text = excluded.content_text,
				images = excluded.images,
				author = excluded.author,
				fetched_at = excluded.fetched_at`,
			n.ID, n.Title, n.URL, n.PublishedAt, n.ModifiedAt, n.Category, encodeNewsList(n.Categories),
			n.Summary, n.CoverURL, n.ContentHTML, n.ContentText, encodeNewsList(n.Images), n.Author, n.FetchedAt); err != nil {
			return 0, 0, fmt.Errorf("寫入 official_news（id=%d）: %w", n.ID, err)
		}
		if exists == 1 {
			updated++
		} else {
			inserted++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return inserted, updated, nil
}

// GetOfficialNews 依 WordPress post ID 讀取單篇官方消息（含清理後的內文）。
func (d *DB) GetOfficialNews(id int64) (OfficialNews, bool, error) {
	row := d.sql.QueryRow(`SELECT id, title, url, published_at, modified_at, category, categories,
		summary, cover_url, content_html, content_text, images, author, fetched_at
		FROM official_news WHERE id = ?`, id)
	n, err := d.scanOfficialNews(row, true)
	if err == sql.ErrNoRows {
		return OfficialNews{}, false, nil
	}
	if err != nil {
		return OfficialNews{}, false, err
	}
	return n, true, nil
}

// officialNewsWhere 組出 ListOfficialNews 的 WHERE 條件（分類、關鍵字、時間窗）。
func officialNewsWhere(f OfficialNewsFilter) (string, []any) {
	conds := []string{"1=1"}
	var args []any
	if cat := strings.TrimSpace(f.Category); cat != "" {
		conds = append(conds, `(category = ? OR EXISTS (
			SELECT 1 FROM json_each(official_news.categories) WHERE json_each.value = ?))`)
		args = append(args, cat, cat)
	}
	for _, term := range strings.Fields(strings.TrimSpace(f.Query)) {
		like := "%" + escapeLikeStr(term) + "%"
		conds = append(conds, `(title LIKE ? ESCAPE '\' OR content_text LIKE ? ESCAPE '\')`)
		args = append(args, like, like)
	}
	if s := strings.TrimSpace(f.Since); s != "" {
		conds = append(conds, "published_at >= ?")
		args = append(args, s)
	}
	if b := strings.TrimSpace(f.Before); b != "" {
		conds = append(conds, "published_at < ?")
		args = append(args, b)
	}
	return strings.Join(conds, " AND "), args
}

// ListOfficialNews 依條件查詢官方消息（新到舊）；回傳清單與符合條件的總筆數。
// 清單不載入內文（ContentHTML／ContentText 留空），詳情請用 GetOfficialNews。
func (d *DB) ListOfficialNews(f OfficialNewsFilter) ([]OfficialNews, int64, error) {
	limit := f.Limit
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	where, args := officialNewsWhere(f)
	var total int64
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM official_news WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + officialNewsListCols + ` FROM official_news WHERE ` + where +
		` ORDER BY published_at DESC, id DESC LIMIT ? OFFSET ?`
	rows, err := d.sql.Query(q, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []OfficialNews{}
	for rows.Next() {
		n, err := d.scanOfficialNews(rows, false)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, n)
	}
	return out, total, rows.Err()
}

// OfficialNewsCategories 回傳官方消息的分類清單（含數量）：主要顯示分類（含
// 由標題衍生的「慶祝活動」系列）＋所有官方分類。同一分類可能重複出現在主要分類
// 與官方分類，數量取兩者較大值（官方分類含跨分類文章）；依數量多到少排序。
func (d *DB) OfficialNewsCategories() ([]OfficialNewsCategory, error) {
	counts := map[string]int64{}
	add := func(rows *sql.Rows) error {
		defer rows.Close()
		for rows.Next() {
			var name string
			var c int64
			if err := rows.Scan(&name, &c); err != nil {
				return err
			}
			if name == "" {
				continue
			}
			if c > counts[name] {
				counts[name] = c
			}
		}
		return rows.Err()
	}
	rows, err := d.sql.Query(`SELECT category, COUNT(*) FROM official_news WHERE category != '' GROUP BY category`)
	if err != nil {
		return nil, err
	}
	if err := add(rows); err != nil {
		return nil, err
	}
	rows2, err := d.sql.Query(`SELECT json_each.value, COUNT(*) FROM official_news, json_each(official_news.categories)
		GROUP BY json_each.value`)
	if err != nil {
		return nil, err
	}
	if err := add(rows2); err != nil {
		return nil, err
	}
	out := make([]OfficialNewsCategory, 0, len(counts))
	for name, c := range counts {
		out = append(out, OfficialNewsCategory{Name: name, Count: c})
	}
	// 依數量多到少、同名依字典序（穩定輸出）。
	sortOfficialNewsCategories(out)
	return out, nil
}

// sortOfficialNewsCategories 依數量多到少排序，同數量依名稱（穩定輸出）。
func sortOfficialNewsCategories(cats []OfficialNewsCategory) {
	sort.Slice(cats, func(i, j int) bool {
		if cats[i].Count != cats[j].Count {
			return cats[i].Count > cats[j].Count
		}
		return cats[i].Name < cats[j].Name
	})
}

// CountOfficialNews 回傳目前已入庫的官方消息筆數。
func (d *DB) CountOfficialNews() (int64, error) {
	var n int64
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM official_news`).Scan(&n)
	return n, err
}

// OfficialNewsIDs 回傳目前入庫的全部 post ID（全量同步對帳用）。
func (d *DB) OfficialNewsIDs() ([]int64, error) {
	rows, err := d.sql.Query(`SELECT id FROM official_news`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// OfficialNewsModified 回傳目前入庫的 post ID → modified_at（UTC RFC3339），
// 供全量 diff 對帳比對哪些文章新增或修改過（只需重抓那些）。
func (d *DB) OfficialNewsModified() (map[int64]string, error) {
	rows, err := d.sql.Query(`SELECT id, modified_at FROM official_news`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var mod string
		if err := rows.Scan(&id, &mod); err != nil {
			return nil, err
		}
		out[id] = mod
	}
	return out, rows.Err()
}

// DeleteOfficialNewsExcept 刪除不在 keep 集合中的官方消息（官方下架／刪文後對帳），
// 回傳刪除筆數。分塊刪除避免超過 SQLite 參數上限。
func (d *DB) DeleteOfficialNewsExcept(keep map[int64]struct{}) (int64, error) {
	ids, err := d.OfficialNewsIDs()
	if err != nil {
		return 0, err
	}
	var gone []int64
	for _, id := range ids {
		if _, ok := keep[id]; !ok {
			gone = append(gone, id)
		}
	}
	if len(gone) == 0 {
		return 0, nil
	}
	var deleted int64
	const chunk = 400
	for start := 0; start < len(gone); start += chunk {
		end := start + chunk
		if end > len(gone) {
			end = len(gone)
		}
		part := gone[start:end]
		ph := make([]string, len(part))
		args := make([]any, len(part))
		for i, id := range part {
			ph[i] = "?"
			args[i] = id
		}
		res, err := d.sql.Exec(`DELETE FROM official_news WHERE id IN (`+strings.Join(ph, ",")+`)`, args...)
		if err != nil {
			return deleted, err
		}
		n, _ := res.RowsAffected()
		deleted += n
	}
	return deleted, nil
}
