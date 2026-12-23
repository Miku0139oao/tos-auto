// 社群文章與術語表的查詢／摘要視圖（CLI 與 MCP 共用）。
package toolapi

import (
	"encoding/json"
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
	// 命中位置在回文時，附上該則回文的摘要與樓層。
	ReplySnippet string `json:"reply_snippet,omitempty"`
	ReplyFloor   int    `json:"reply_floor,omitempty"`
	URL          string `json:"url"`
}

// ForumCardExpansion 記錄查詢中的角色名被展開成的卡片編號。
type ForumCardExpansion struct {
	Name string `json:"name"`
	ID   int64  `json:"id"`
}

// ForumSearch 檢索本機已收錄的巴哈社群文章。
// 查詢若含角色名（整句或任一個以空白分隔的詞），會自動以對應的卡片編號再檢索一次：
// 通關隊長彙整的回文只寫卡片編號（例如「11201/54/1 排行」），用角色名搜不到。
func (a *API) ForumSearch(query, typ string, limit int) ([]ForumHitView, []ForumCardExpansion, error) {
	if limit <= 0 {
		limit = 10
	}
	hits, err := a.DB.SearchForum(query, typ, limit)
	if err != nil {
		return nil, nil, err
	}
	expanded := a.expandCardNames(query)
	if len(expanded) > 0 {
		hits = a.mergeExpandedHits(hits, expanded, typ, limit)
	}
	out := make([]ForumHitView, 0, len(hits))
	for _, h := range hits {
		v := ForumHitView{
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
		}
		if h.ReplyFloor > 0 {
			needle := h.ReplyNeedle
			if needle == "" {
				needle = query
			}
			v.ReplyFloor = h.ReplyFloor
			v.ReplySnippet = forumSnippet(h.ReplyBody, needle, 200)
		}
		out = append(out, v)
	}
	return out, expanded, nil
}

// mergeExpandedHits 把卡片編號的檢索結果併入主結果（去重）。
// 主結果未滿 limit 時，展開結果補滿剩餘名額（總數不超過 limit）；主結果已滿 limit 時
// 才為展開結果保留一小段名額（limit/4、最多 5 筆）：
// 否則「主查詢命中很多文章、彙整串只在回文寫編號」時展開結果永遠被丟棄，
// 深雪→11201 這類核心情境就看不到彙整串。
// 主結果已含同一串但沒帶回文命中時（例如第一樓含查詢詞），改用展開結果的
// 回文命中就地升級：查「通關 深雪」時主結果因標題命中而不帶 ReplyFloor，
// 但展開 11201 的檢索命中同串第 48 樓，這正是使用者要看的紀錄。
func (a *API) mergeExpandedHits(hits []db.ForumHit, expanded []ForumCardExpansion, typ string, limit int) []db.ForumHit {
	reserve := limit / 4
	if reserve > 5 {
		reserve = 5
	}
	// 主結果未滿 limit 時，展開結果可補滿剩餘名額（不必被 reserve 截斷）；
	// 主結果已滿（剩餘 <= 0）時才只保留 reserve 名額，由下方截掉主結果尾端騰出。
	extraCap := limit - len(hits)
	if extraCap < reserve {
		extraCap = reserve
	}
	if extraCap > limit {
		extraCap = limit
	}
	if extraCap <= 0 {
		return hits
	}
	// index：主結果 → 在 hits 的位置；已加入的展開結果記 -1（只做去重）。
	index := make(map[int64]int, len(hits))
	for i, h := range hits {
		index[h.ThreadID] = i
	}
	var extra []db.ForumHit
	for _, ex := range expanded {
		if len(extra) >= extraCap {
			break
		}
		more, err := a.DB.SearchForum(strconv.FormatInt(ex.ID, 10), typ, limit)
		if err != nil {
			continue
		}
		for _, h := range more {
			if i, ok := index[h.ThreadID]; ok {
				if i >= 0 && hits[i].ReplyFloor == 0 && h.ReplyFloor > 0 {
					hits[i] = h
				}
				continue
			}
			index[h.ThreadID] = -1
			extra = append(extra, h)
			if len(extra) >= extraCap {
				break
			}
		}
	}
	if len(extra) == 0 {
		return hits
	}
	if len(hits)+len(extra) > limit {
		hits = hits[:limit-len(extra)]
	}
	return append(hits, extra...)
}

// expandCardNames 把查詢（整句與各詞）對應到卡片編號，最多展開 3 張。
// 先比對完整名稱／別名（同名多卡全數展開）；查無時退回受限的「名稱包含」
// （查詢需為名稱後綴，或至少 3 字的名稱前綴，例如「深雪」對到「司波深雪」；
// 「地獄」這類泛用詞不會誤展開成「地獄三頭犬」）。
func (a *API) expandCardNames(query string) []ForumCardExpansion {
	var out []ForumCardExpansion
	seen := map[int64]bool{}
	add := func(name string, id int64) {
		if seen[id] {
			return
		}
		seen[id] = true
		out = append(out, ForumCardExpansion{Name: name, ID: id})
	}
	try := func(name string) {
		if len(out) >= 3 {
			return
		}
		if ids := a.DB.CardIDsByName(name, 3-len(out)); len(ids) > 0 {
			for _, id := range ids {
				add(name, id)
			}
			return
		}
		for _, id := range a.DB.CardIDsContaining(name, 5) {
			if len(out) >= 3 {
				return
			}
			add(name, id)
		}
	}
	q := strings.TrimSpace(query)
	try(q)
	for _, tok := range strings.Fields(q) {
		if tok != q {
			try(tok)
		}
	}
	return out
}

var snARe = regexp.MustCompile(`snA=(\d+)`)

// ForumThread 依編號、巴哈網址（snA=…）或標題關鍵字取一篇完整文章（第一樓＋已收錄回文）。
// maxChars > 0 時內文截斷至該字數；maxReplyChars > 0 時回文總字數截斷至該值（附截斷提示）。
func (a *API) ForumThread(ident string, maxChars, maxReplyChars int) (*db.ForumThread, error) {
	return a.ForumThreadBounded(ident, maxChars, maxReplyChars, 0)
}

// ForumThreadBounded 同 ForumThread；maxBytes > 0 時再保證回傳值序列化後不超過
// maxBytes：超過時從尾端減少回文並改寫提示。MCP 單次輸出上限為 64 KiB，
// MCP 路徑應傳入略小於該上限的預算，避免 transport 在 hint 計算後才截斷陣列。
func (a *API) ForumThreadBounded(ident string, maxChars, maxReplyChars, maxBytes int) (*db.ForumThread, error) {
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
			return nil, fmt.Errorf("找不到與 %q 相關的討論串（可用 tos_forum_refresh 抓取板上新文章；遠端站台為管理員權限）", ident)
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
	a.attachForumReplies(th, maxReplyChars)
	if maxBytes > 0 {
		TrimRepliesToBytes(th, maxBytes)
	}
	return th, nil
}

// TrimRepliesToBytes 以實際 JSON 大小（含提示文字）從尾端修剪回文，
// 直到序列化結果不超過 maxBytes；提示會如實反映最終回傳的筆數。
// 以二分搜尋找最大可容納筆數，避免逐一嘗試的 O(n²) 序列化。
// 供 DB 討論串（ForumThreadBounded）與即時抓取的討論串共用。
func TrimRepliesToBytes(th *db.ForumThread, maxBytes int) {
	if raw, err := json.Marshal(th); err == nil && len(raw) <= maxBytes {
		return
	}
	all := th.ReplyPosts
	origHint := th.RepliesHint
	set := func(k int) {
		th.ReplyPosts = all[:k]
		if k < len(all) {
			th.RepliesHint = fmt.Sprintf("回文共 %d 則，已回傳前 %d 則（依樓層序；受 MCP 單次輸出上限，可縮小 max_chars／max_reply_chars）。", th.RepliesStored, k)
		}
	}
	set(0)
	if raw, err := json.Marshal(th); err != nil || len(raw) > maxBytes {
		// 第一樓本身就超過預算（max_chars 設很大且全中文）：維持原提示，
		// 交由 MCP 層的通用截斷處理並標記 truncated。
		th.ReplyPosts = nil
		if origHint != "" {
			th.RepliesHint = origHint
		}
		return
	}
	lo, hi := 0, len(all)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		set(mid)
		if raw, err := json.Marshal(th); err == nil && len(raw) <= maxBytes {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	// 提示文字長度會隨筆數位數微變，二分結果再往回收斂一次。
	for lo > 0 {
		set(lo)
		if raw, err := json.Marshal(th); err == nil && len(raw) <= maxBytes {
			break
		}
		lo--
	}
	set(lo)
}

// attachForumReplies 附上已收錄的回文（依樓層）；總字數超過 maxReplyChars 時截斷。
// 讀取上限與 DB 一致（1000 則；單串最多約 600 樓），不會再有「調大參數也拿不到」的死角。
func (a *API) attachForumReplies(th *db.ForumThread, maxReplyChars int) {
	if maxReplyChars <= 0 {
		maxReplyChars = 20000
	}
	if maxReplyChars > 60000 {
		maxReplyChars = 60000
	}
	n, err := a.DB.ForumReplyCount(th.ThreadID)
	if err != nil || n == 0 {
		if th.Replies > 0 {
			th.RepliesHint = "回文尚未收錄；可用 tos_forum_refresh（thread=<編號>；遠端站台為管理員權限）抓取。"
		}
		return
	}
	th.RepliesStored = n
	replies, err := a.DB.ListForumReplies(th.ThreadID, 1000)
	if err != nil {
		return
	}
	const ellipsis = "……"
	kept := make([]db.ForumReply, 0, len(replies))
	used := 0
	cut := false
	for _, r := range replies {
		rn := utf8.RuneCountInString(r.Body)
		if used+rn > maxReplyChars {
			if remain := maxReplyChars - used - utf8.RuneCountInString(ellipsis); remain >= 50 {
				r.Body = truncateRunes(r.Body, remain, ellipsis)
				kept = append(kept, r)
			}
			cut = true
			break
		}
		kept = append(kept, r)
		used += rn
	}
	th.ReplyPosts = kept
	switch {
	case len(kept) < n:
		th.RepliesHint = fmt.Sprintf("回文共 %d 則，已回傳前 %d 則（依樓層序；受 max_reply_chars 字數上限，可用 max_reply_chars 調整）。", n, len(kept))
	case cut:
		th.RepliesHint = fmt.Sprintf("回文共 %d 則，最後一則因 max_reply_chars 字數上限截斷（可用 max_reply_chars 調整）。", n)
	}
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
