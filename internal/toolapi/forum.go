// 社群文章與術語表的查詢／摘要視圖（CLI 與 MCP 共用）。
package toolapi

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// ForumHitView 是一筆文章檢索結果（內文以摘要片段呈現）。
type ForumHitView struct {
	ThreadID int64  `json:"thread_id"`
	Title    string `json:"title"`
	Type     string `json:"type,omitempty"`
	SubBoard string `json:"subboard,omitempty"`
	Author   string `json:"author,omitempty"`
	PostedAt string `json:"posted_at,omitempty"`
	GP       int    `json:"gp"`
	Replies  int    `json:"replies"`
	Snippet  string `json:"snippet"`
	URL      string `json:"url"`
}

// ForumSearch 檢索本機已收錄的巴哈社群文章。
func (a *API) ForumSearch(query, typ string, limit int) ([]ForumHitView, error) {
	hits, err := a.DB.SearchForum(query, typ, limit)
	if err != nil {
		return nil, err
	}
	out := make([]ForumHitView, 0, len(hits))
	for _, h := range hits {
		out = append(out, ForumHitView{
			ThreadID: h.ThreadID,
			Title:    h.Title,
			Type:     h.Type,
			SubBoard: h.SubBoard,
			Author:   h.Author,
			PostedAt: h.PostedAt,
			GP:       h.GP,
			Replies:  h.Replies,
			Snippet:  forumSnippet(h.Body, query, 160),
			URL:      h.URL,
		})
	}
	return out, nil
}

var snARe = regexp.MustCompile(`snA=(\d+)`)

// ForumThread 依編號、巴哈網址（snA=…）或標題關鍵字取一篇完整文章。
// maxChars > 0 時內文截斷至該字數（附截斷提示）。
func (a *API) ForumThread(ident string, maxChars int) (*db.ForumThread, error) {
	ident = strings.TrimSpace(ident)
	if ident == "" {
		return nil, fmt.Errorf("請提供討論串編號、網址或標題關鍵字")
	}
	var id int64
	if n, err := strconv.ParseInt(ident, 10, 64); err == nil {
		if n <= 0 {
			return nil, fmt.Errorf("討論串編號無效：%s", ident)
		}
		id = n
	} else if m := snARe.FindStringSubmatch(ident); len(m) > 1 {
		if id, _ = strconv.ParseInt(m[1], 10, 64); id <= 0 {
			return nil, fmt.Errorf("討論串編號無效：%s", ident)
		}
	}
	var th *db.ForumThread
	if id > 0 {
		t, err := a.DB.GetForumThread(id)
		if err != nil {
			return nil, err
		}
		th = t
	} else {
		hits, err := a.DB.SearchForum(ident, "", 1)
		if err != nil {
			return nil, err
		}
		if len(hits) == 0 {
			return nil, fmt.Errorf("找不到與 %q 相關的討論串（可用 tos_forum_refresh 抓取板上新文章）", ident)
		}
		t, err := a.DB.GetForumThread(hits[0].ThreadID)
		if err != nil {
			return nil, err
		}
		th = t
	}
	if maxChars <= 0 {
		maxChars = 6000
	}
	if maxChars > 20000 {
		maxChars = 20000
	}
	th.Body = truncateRunes(th.Body, maxChars, "\n……（內文過長已截斷，完整內容見 url）")
	return th, nil
}

// Terms 檢索社群術語表。
func (a *API) Terms(query, category string, limit int) ([]db.CommunityTerm, error) {
	return a.DB.SearchTerms(query, category, limit)
}

func truncateRunes(s string, max int, note string) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max]) + note
}

// forumSnippet 截取內文中最能代表命中位置的片段：
// 先找完整查詢字串，再找相鄰雙字，取最早出現的位置開視窗。
func forumSnippet(body, query string, width int) string {
	body = strings.Join(strings.Fields(body), " ")
	if body == "" {
		return ""
	}
	r := []rune(body)
	idx := -1
	if q := []rune(strings.TrimSpace(query)); len(q) > 0 {
		if i := strings.Index(body, string(q)); i >= 0 {
			idx = utf8.RuneCountInString(body[:i])
		} else {
			for i := 0; i+1 < len(q); i++ {
				tok := string(q[i : i+2])
				if strings.ContainsAny(tok, " \t") {
					continue
				}
				if j := strings.Index(body, tok); j >= 0 {
					pos := utf8.RuneCountInString(body[:j])
					if idx < 0 || pos < idx {
						idx = pos
					}
				}
			}
		}
	}
	if idx < 0 {
		idx = 0
	}
	start := idx - width/3
	if start < 0 {
		start = 0
	}
	end := start + width
	if end > len(r) {
		end = len(r)
		if start = end - width; start < 0 {
			start = 0
		}
	}
	s := string(r[start:end])
	if start > 0 {
		s = "…" + s
	}
	if end < len(r) {
		s += "…"
	}
	return s
}
