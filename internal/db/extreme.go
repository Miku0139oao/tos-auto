// 極限通關彙整：巴哈「通關隊長彙整」串與 Google 試算表的存取層。
// 資料形狀見 schema.sql 的 extreme_* 資料表註解。
package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ExtremeSeriesMarker 是「通關隊長彙整」系列討論串的標題標記。
// 極限通關資料只收錄此系列（「自設關卡彙整分享」「流光災厄級通關彙整」等
// 其他含「彙整」字樣的討論串不屬於本管線）。
const ExtremeSeriesMarker = "通關隊長彙整"

// IsExtremeSeriesTitle 回報討論串標題是否屬於「通關隊長彙整」系列。
func IsExtremeSeriesTitle(title string) bool {
	return strings.Contains(title, ExtremeSeriesMarker)
}

// ForumThreadTitle 以編號查論壇討論串的標題（還沒被論壇快照收錄時 ok=false）。
func (d *DB) ForumThreadTitle(threadID int64) (title string, ok bool, err error) {
	err = d.sql.QueryRow(`SELECT COALESCE(title,'') FROM forum_threads WHERE thread_id=?`, threadID).Scan(&title)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return title, true, nil
}

// ExtremeThread 是巴哈彙整串與其對應工作表的摘要。
type ExtremeThread struct {
	ThreadID        int64  `json:"thread_id"`
	Title           string `json:"title"`
	Author          string `json:"author"`
	PostedAt        string `json:"posted_at,omitempty"`
	SheetID         string `json:"sheet_id,omitempty"`
	StageHint       string `json:"stage_hint,omitempty"`
	StageID         int64  `json:"stage_id"`
	OfficialStageID int64  `json:"official_stage_id,omitempty"`
	RecordCount     int    `json:"record_count"`
	Status          string `json:"status"`
	Error           string `json:"error,omitempty"`
	FetchedAt       string `json:"fetched_at,omitempty"`
}

// ExtremeTab 是試算表中的一個分頁（主表或出場統計）。
type ExtremeTab struct {
	SheetID         string `json:"sheet_id"`
	GID             string `json:"gid"`
	Name            string `json:"name"`
	Kind            string `json:"kind"` // main | stats | other
	ThreadID        int64  `json:"thread_id,omitempty"`
	StageID         int64  `json:"stage_id"`
	OfficialStageID int64  `json:"official_stage_id,omitempty"`
	RecordCount     int    `json:"record_count"`
	FetchedAt       string `json:"fetched_at,omitempty"`
}

// ExtremeTeam 是一筆投稿的極限通關隊伍。
// FloorAuthor 是該樓層的巴哈回文作者（join forum_replies；唯讀查詢填入，寫入忽略）。
type ExtremeTeam struct {
	ID              int64   `json:"id,omitempty"`
	ThreadID        int64   `json:"thread_id,omitempty"`
	SheetID         string  `json:"sheet_id,omitempty"`
	GID             string  `json:"gid,omitempty"`
	TabName         string  `json:"tab_name,omitempty"`
	Section         string  `json:"section,omitempty"`
	StageID         int64   `json:"stage_id"`
	OfficialStageID int64   `json:"official_stage_id,omitempty"`
	Floor           int     `json:"floor,omitempty"`
	FloorAuthor     string  `json:"floor_author,omitempty"`
	LeaderCardID    int64   `json:"leader_card_id"`
	MemberIDs       []int64 `json:"member_ids,omitempty"`
	HelperCardID    int64   `json:"helper_card_id,omitempty"`
	CardCount       int     `json:"card_count,omitempty"`
	TimeCards       int     `json:"time_cards,omitempty"`
	TeamType        string  `json:"team_type,omitempty"`
	GroupLabel      string  `json:"group_label,omitempty"`
	RecordType      string  `json:"record_type,omitempty"`
	AttrComp        string  `json:"attr_comp,omitempty"`
	RaceComp        string  `json:"race_comp,omitempty"`
	Note            string  `json:"note,omitempty"`
}

// ExtremeCardStat 是「出場統計」分頁中的卡片出場次數。
type ExtremeCardStat struct {
	SheetID     string `json:"sheet_id"`
	GID         string `json:"gid"`
	StageID     int64  `json:"stage_id"`
	CardID      int64  `json:"card_id"`
	Appearances int    `json:"appearances"`
}

// ExtremeRankRow 是一列排行（隊長或卡片）。
type ExtremeRankRow struct {
	CardID      int64  `json:"card_id"`
	Name        string `json:"name,omitempty"`
	Attr        string `json:"attr,omitempty"`
	Race        string `json:"race,omitempty"`
	Star        int    `json:"star,omitempty"`
	Teams       int    `json:"teams,omitempty"`
	Stages      int    `json:"stages,omitempty"`
	Appearances int    `json:"appearances,omitempty"`
}

// StageBrief 是關卡的最小資訊，供彙整資料對位使用。
type StageBrief struct {
	ID         int64  `json:"id"`
	Page       string `json:"page"`
	Name       string `json:"name"`
	Category   string `json:"category"`
	OpenRecord string `json:"open_record,omitempty"`
}

// UpsertExtremeThread 寫入或更新一筆彙整串摘要。
func (d *DB) UpsertExtremeThread(t *ExtremeThread) error {
	_, err := d.sql.Exec(`INSERT INTO extreme_threads
		(thread_id, title, author, posted_at, sheet_id, stage_hint, stage_id, official_stage_id,
		 record_count, status, error, fetched_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(thread_id) DO UPDATE SET
			title=excluded.title, author=excluded.author, posted_at=excluded.posted_at,
			sheet_id=excluded.sheet_id, stage_hint=excluded.stage_hint, stage_id=excluded.stage_id,
			official_stage_id=excluded.official_stage_id, record_count=excluded.record_count,
			status=excluded.status, error=excluded.error, fetched_at=excluded.fetched_at`,
		t.ThreadID, t.Title, t.Author, t.PostedAt, t.SheetID, t.StageHint, t.StageID,
		t.OfficialStageID, t.RecordCount, t.Status, t.Error, t.FetchedAt)
	return err
}

// ListExtremeThreads 依編號列出全部彙整串。
func (d *DB) ListExtremeThreads() ([]ExtremeThread, error) {
	rows, err := d.sql.Query(`SELECT thread_id, title, author, posted_at, sheet_id, stage_hint,
		stage_id, official_stage_id, record_count, status, error, fetched_at
		FROM extreme_threads ORDER BY thread_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExtremeThread
	for rows.Next() {
		var t ExtremeThread
		if err := rows.Scan(&t.ThreadID, &t.Title, &t.Author, &t.PostedAt, &t.SheetID, &t.StageHint,
			&t.StageID, &t.OfficialStageID, &t.RecordCount, &t.Status, &t.Error, &t.FetchedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ReplaceExtremeTab 以交易重建一個分頁的隊伍與統計資料（重跑冪等）。
func (d *DB) ReplaceExtremeTab(tab *ExtremeTab, teams []ExtremeTeam, stats []ExtremeCardStat) error {
	return d.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM extreme_teams WHERE sheet_id=? AND gid=?`, tab.SheetID, tab.GID); err != nil {
			return fmt.Errorf("清除隊伍 %s/%s: %w", tab.SheetID, tab.GID, err)
		}
		if _, err := tx.Exec(`DELETE FROM extreme_card_stats WHERE sheet_id=? AND gid=?`, tab.SheetID, tab.GID); err != nil {
			return fmt.Errorf("清除統計 %s/%s: %w", tab.SheetID, tab.GID, err)
		}
		for i := range teams {
			t := teams[i]
			members, err := json.Marshal(t.MemberIDs)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO extreme_teams
				(thread_id, sheet_id, gid, tab_name, section, stage_id, official_stage_id, floor,
				 leader_card_id, member_ids, helper_card_id, card_count, time_cards, team_type, group_label,
				 record_type, attr_comp, race_comp, note)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				t.ThreadID, t.SheetID, t.GID, t.TabName, t.Section, t.StageID, t.OfficialStageID,
				t.Floor, t.LeaderCardID, string(members), t.HelperCardID, t.CardCount, t.TimeCards, t.TeamType,
				t.GroupLabel, t.RecordType, t.AttrComp, t.RaceComp, t.Note); err != nil {
				return fmt.Errorf("寫入隊伍 %s/%s 樓層 %d: %w", t.SheetID, t.GID, t.Floor, err)
			}
		}
		for _, s := range stats {
			if _, err := tx.Exec(`INSERT OR REPLACE INTO extreme_card_stats
				(sheet_id, gid, stage_id, card_id, appearances) VALUES (?,?,?,?,?)`,
				s.SheetID, s.GID, s.StageID, s.CardID, s.Appearances); err != nil {
				return fmt.Errorf("寫入出場統計 %s/%s 卡片 %d: %w", s.SheetID, s.GID, s.CardID, err)
			}
		}
		_, err := tx.Exec(`INSERT INTO extreme_tabs
			(sheet_id, gid, name, kind, thread_id, stage_id, official_stage_id, record_count, fetched_at)
			VALUES (?,?,?,?,?,?,?,?,?)
			ON CONFLICT(sheet_id, gid) DO UPDATE SET
				name=excluded.name, kind=excluded.kind, thread_id=excluded.thread_id,
				stage_id=excluded.stage_id, official_stage_id=excluded.official_stage_id,
				record_count=excluded.record_count, fetched_at=excluded.fetched_at`,
			tab.SheetID, tab.GID, tab.Name, tab.Kind, tab.ThreadID, tab.StageID,
			tab.OfficialStageID, tab.RecordCount, tab.FetchedAt)
		if err != nil {
			return fmt.Errorf("寫入分頁 %s/%s: %w", tab.SheetID, tab.GID, err)
		}
		return nil
	})
}

// ListExtremeTabs 依工作表列出已匯入的分頁。
func (d *DB) ListExtremeTabs(sheetID string) ([]ExtremeTab, error) {
	q := `SELECT sheet_id, gid, name, kind, thread_id, stage_id, official_stage_id, record_count, fetched_at
		FROM extreme_tabs`
	args := []any{}
	if sheetID != "" {
		q += ` WHERE sheet_id=?`
		args = append(args, sheetID)
	}
	q += ` ORDER BY sheet_id, name`
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExtremeTab
	for rows.Next() {
		var t ExtremeTab
		if err := rows.Scan(&t.SheetID, &t.GID, &t.Name, &t.Kind, &t.ThreadID, &t.StageID,
			&t.OfficialStageID, &t.RecordCount, &t.FetchedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ExtremeTabHasTeams 回報某工作表分頁目前是否已有隊伍資料
// （用來區分「上游清空分頁」與「匯出端點回錯誤頁」）。
func (d *DB) ExtremeTabHasTeams(sheetID, gid string) (bool, error) {
	var n int
	err := d.sql.QueryRow(
		`SELECT COUNT(*) FROM extreme_teams WHERE sheet_id=? AND gid=?`, sheetID, gid).Scan(&n)
	return n > 0, err
}

// KnownSheetIDs 回傳 extreme_tabs 出現過的所有工作表編號（供重新對位用）。
func (d *DB) KnownSheetIDs() ([]string, error) {
	rows, err := d.sql.Query(`SELECT DISTINCT sheet_id FROM extreme_tabs WHERE sheet_id <> '' ORDER BY sheet_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ExtremeTeamsForStage 回傳指定關卡（stages.id）的全部極限通關隊伍。
// 樓層對應的巴哈回文作者由 forum_replies 帶出（author→floor_author；查無回文時為空）。
func (d *DB) ExtremeTeamsForStage(stageID int64) ([]ExtremeTeam, error) {
	rows, err := d.sql.Query(`SELECT t.id, t.thread_id, t.sheet_id, t.gid, t.tab_name, t.section, t.stage_id,
		t.official_stage_id, t.floor, COALESCE(r.author,''), t.leader_card_id, t.member_ids, t.helper_card_id,
		t.card_count, t.time_cards, t.team_type, t.group_label, t.record_type, t.attr_comp, t.race_comp, t.note
		FROM extreme_teams t
		LEFT JOIN forum_replies r ON r.thread_id = t.thread_id AND r.floor = t.floor
		WHERE t.stage_id=? ORDER BY t.leader_card_id, t.floor`, stageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExtremeTeam
	for rows.Next() {
		var t ExtremeTeam
		var members string
		if err := rows.Scan(&t.ID, &t.ThreadID, &t.SheetID, &t.GID, &t.TabName, &t.Section,
			&t.StageID, &t.OfficialStageID, &t.Floor, &t.FloorAuthor, &t.LeaderCardID, &members, &t.HelperCardID,
			&t.CardCount, &t.TimeCards, &t.TeamType, &t.GroupLabel, &t.RecordType, &t.AttrComp, &t.RaceComp,
			&t.Note); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(members), &t.MemberIDs)
		out = append(out, t)
	}
	return out, rows.Err()
}

// ExtremeReplyBrief 是一則彙整串回文的摘要（極限通關新鮮度提示用）。
type ExtremeReplyBrief struct {
	Floor    int    `json:"floor"`
	Author   string `json:"author,omitempty"`
	PostedAt string `json:"posted_at,omitempty"`
	Excerpt  string `json:"excerpt"`
}

// ExtremeThreadFreshness 描述一個彙整串「回文比試算表新」的落差：
// forum_replies（背景每 5 分鐘從巴哈補抓）中比 extreme_teams 最後入庫樓層（LastTeamFloor）
// 更新的回文。試算表由串主更新、通常晚於回文，這些回文往往包含尚未入表的投稿。
type ExtremeThreadFreshness struct {
	ThreadID      int64               `json:"thread_id"`
	LastTeamFloor int                 `json:"last_team_floor"`
	LatestReply   *ExtremeReplyBrief  `json:"latest_reply,omitempty"`
	NewReplyCount int                 `json:"new_reply_count"`
	NewReplies    []ExtremeReplyBrief `json:"new_replies,omitempty"`
}

// ExtremeThreadFreshness 查詢各彙整串的最新回文與「比已入庫隊伍更新」的回文摘要。
// 沒有可比較基準（LastTeamFloor<=0）時不列 new_replies，避免雜訊。
func (d *DB) ExtremeThreadFreshness(threadIDs []int64) (map[int64]ExtremeThreadFreshness, error) {
	out := make(map[int64]ExtremeThreadFreshness, len(threadIDs))
	seen := make(map[int64]bool, len(threadIDs))
	for _, id := range threadIDs {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		var lastFloor int
		if err := d.sql.QueryRow(`SELECT COALESCE(MAX(floor), 0) FROM extreme_teams WHERE thread_id=?`, id).Scan(&lastFloor); err != nil {
			return out, err
		}
		f := ExtremeThreadFreshness{ThreadID: id, LastTeamFloor: lastFloor}
		var latest ExtremeReplyBrief
		var latestBody string
		err := d.sql.QueryRow(`SELECT floor, COALESCE(author,''), COALESCE(posted_at,''), COALESCE(body,'')
			FROM forum_replies WHERE thread_id=? ORDER BY floor DESC LIMIT 1`, id).
			Scan(&latest.Floor, &latest.Author, &latest.PostedAt, &latestBody)
		if err == nil {
			latest.Excerpt = compactReplyExcerpt(latestBody, 140)
			f.LatestReply = &latest
		} else if !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		if lastFloor > 0 {
			if err := d.sql.QueryRow(`SELECT COUNT(*) FROM forum_replies WHERE thread_id=? AND floor > ?`, id, lastFloor).
				Scan(&f.NewReplyCount); err != nil {
				return out, err
			}
			if f.NewReplyCount > 0 {
				rows, err := d.sql.Query(`SELECT floor, COALESCE(author,''), COALESCE(posted_at,''), COALESCE(body,'')
					FROM forum_replies WHERE thread_id=? AND floor > ? ORDER BY floor DESC LIMIT 6`, id, lastFloor)
				if err != nil {
					return out, err
				}
				var briefs []ExtremeReplyBrief
				for rows.Next() {
					var b ExtremeReplyBrief
					var body string
					if err := rows.Scan(&b.Floor, &b.Author, &b.PostedAt, &body); err != nil {
						rows.Close()
						return out, err
					}
					b.Excerpt = compactReplyExcerpt(body, 140)
					briefs = append(briefs, b)
				}
				if err := rows.Err(); err != nil {
					rows.Close()
					return out, err
				}
				rows.Close()
				for i, j := 0, len(briefs)-1; i < j; i, j = i+1, j-1 {
					briefs[i], briefs[j] = briefs[j], briefs[i]
				}
				f.NewReplies = briefs
			}
		}
		out[id] = f
	}
	return out, nil
}

// compactReplyExcerpt 把回文壓成單行摘要並截斷（保留樓層資訊所需的卡號／連結）。
func compactReplyExcerpt(body string, maxRunes int) string {
	s := strings.Join(strings.Fields(body), " ")
	r := []rune(s)
	if maxRunes > 0 && len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return s
}

// CardNamesByIDs 以卡號批次查卡名（查無略過）。
func (d *DB) CardNamesByIDs(ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	rows, err := d.sql.Query(`SELECT id, name FROM cards WHERE id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// ExtremeForumLink 是一篇標題含「通關隊長彙整」的論壇討論串與其對應的極限通關匯入列。
type ExtremeForumLink struct {
	ThreadID       int64
	Title          string
	ForumFetchedAt string
	// Extreme 為 nil 表示這篇彙整串尚未匯入 extreme_threads。
	Extreme *ExtremeThread
}

// ExtremeForumLinks 列出論壇（forum_threads）中所有標題含「通關隊長彙整」的討論串，
// 並 LEFT JOIN 對應的 extreme_threads 列；依論壇最後更新（fetched_at）新到舊排序。
// 供高頻彙整快照挑出「有新回文／上次匯入失敗／尚未匯入」的串重抓試算表。
// 只比對 ExtremeSeriesMarker，避免把其他「彙整」字樣的討論串（自設關卡、流光災厄級等）
// 匯入極限通關資料表。
func (d *DB) ExtremeForumLinks() ([]ExtremeForumLink, error) {
	rows, err := d.sql.Query(`SELECT f.thread_id, f.title, f.fetched_at,
		e.thread_id, COALESCE(e.title,''), COALESCE(e.author,''), COALESCE(e.posted_at,''),
		COALESCE(e.sheet_id,''), COALESCE(e.stage_hint,''), COALESCE(e.stage_id,0),
		COALESCE(e.official_stage_id,0), COALESCE(e.record_count,0), COALESCE(e.status,''),
		COALESCE(e.error,''), COALESCE(e.fetched_at,'')
		FROM forum_threads f LEFT JOIN extreme_threads e ON e.thread_id = f.thread_id
		WHERE f.title LIKE ?
		ORDER BY f.fetched_at DESC, f.thread_id DESC`, "%"+ExtremeSeriesMarker+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExtremeForumLink
	for rows.Next() {
		var l ExtremeForumLink
		var eid sql.NullInt64
		var title, author, postedAt, sheetID, stageHint, status, errText, fetchedAt string
		var stageID, officialStageID int64
		var recordCount int
		if err := rows.Scan(&l.ThreadID, &l.Title, &l.ForumFetchedAt,
			&eid, &title, &author, &postedAt, &sheetID, &stageHint, &stageID,
			&officialStageID, &recordCount, &status, &errText, &fetchedAt); err != nil {
			return nil, err
		}
		if eid.Valid {
			l.Extreme = &ExtremeThread{
				ThreadID: eid.Int64, Title: title, Author: author, PostedAt: postedAt,
				SheetID: sheetID, StageHint: stageHint, StageID: stageID,
				OfficialStageID: officialStageID, RecordCount: recordCount,
				Status: status, Error: errText, FetchedAt: fetchedAt,
			}
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ParseExtremeTime 解析 extreme_*／forum_* 的 RFC3339 UTC 時間戳（時區一律 UTC）。
func ParseExtremeTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// ExtremeLeaderRank 依隊長統計指定關卡的隊伍數（附卡片基本資料）。
func (d *DB) ExtremeLeaderRank(stageID int64, limit int) ([]ExtremeRankRow, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := d.sql.Query(`SELECT t.leader_card_id, COALESCE(c.name,''), COALESCE(c.attr,''),
		COALESCE(c.race,''), COALESCE(c.star,0), COUNT(*) AS teams
		FROM extreme_teams t LEFT JOIN cards c ON c.id = t.leader_card_id
		WHERE t.stage_id=? AND t.leader_card_id > 0
		GROUP BY t.leader_card_id
		ORDER BY teams DESC, t.leader_card_id LIMIT ?`, stageID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExtremeRankRow
	for rows.Next() {
		var r ExtremeRankRow
		if err := rows.Scan(&r.CardID, &r.Name, &r.Attr, &r.Race, &r.Star, &r.Teams); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ExtremeMemberRank 統計指定關卡中每張卡（含隊長、成員、戰友）的隊伍出現次數。
func (d *DB) ExtremeMemberRank(stageID int64, limit int) ([]ExtremeRankRow, error) {
	teams, err := d.ExtremeTeamsForStage(stageID)
	if err != nil {
		return nil, err
	}
	counts := map[int64]int{}
	for _, t := range teams {
		seen := map[int64]bool{}
		add := func(id int64) {
			if id <= 0 || seen[id] {
				return
			}
			seen[id] = true
			counts[id]++
		}
		add(t.LeaderCardID)
		for _, m := range t.MemberIDs {
			add(m)
		}
		add(t.HelperCardID)
	}
	return d.cardRankRows(counts, limit)
}

// ExtremeStatsForStage 彙整「出場統計」分頁的卡片次數（同一關卡多分頁時加總）。
func (d *DB) ExtremeStatsForStage(stageID int64, limit int) ([]ExtremeRankRow, error) {
	rows, err := d.sql.Query(`SELECT card_id, SUM(appearances) AS n
		FROM extreme_card_stats WHERE stage_id=? GROUP BY card_id ORDER BY n DESC, card_id`, stageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		counts[id] = n
	}
	return d.cardRankRows(counts, limit)
}

// ExtremeGlobalLeaderRank 統計各隊長在全部已對位關卡中的戰績：
// 通關關卡數（stage_id>0 去重）與隊伍總數。
func (d *DB) ExtremeGlobalLeaderRank(limit int) ([]ExtremeRankRow, error) {
	if limit <= 0 {
		limit = 30
	}
	rows, err := d.sql.Query(`SELECT t.leader_card_id, COALESCE(c.name,''), COALESCE(c.attr,''),
		COALESCE(c.race,''), COALESCE(c.star,0), COUNT(*) AS teams,
		COUNT(DISTINCT t.stage_id) AS stages
		FROM extreme_teams t LEFT JOIN cards c ON c.id = t.leader_card_id
		WHERE t.stage_id > 0 AND t.leader_card_id > 0
		GROUP BY t.leader_card_id
		ORDER BY stages DESC, teams DESC, t.leader_card_id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExtremeRankRow
	for rows.Next() {
		var r ExtremeRankRow
		if err := rows.Scan(&r.CardID, &r.Name, &r.Attr, &r.Race, &r.Star, &r.Teams, &r.Stages); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ExtremeCardStageRow 是某張卡在單一關卡的出現次數。
type ExtremeCardStageRow struct {
	StageID  int64  `json:"stage_id"`
	Name     string `json:"name,omitempty"`
	Category string `json:"category,omitempty"`
	Teams    int    `json:"teams"`
}

// ExtremeCardStages 回傳某張卡作為隊長、成員或戰友出現過的關卡與次數（依關卡彙總）。
// 成員比對用 json_each 精確比對卡片編號，避免 `LIKE '%123%'` 誤中 1123、1234。
func (d *DB) ExtremeCardStages(cardID int64, limit int) ([]ExtremeCardStageRow, error) {
	if limit <= 0 {
		limit = 30
	}
	rows, err := d.sql.Query(`SELECT t.stage_id, COALESCE(s.name,''), COALESCE(s.category,''),
		COUNT(*) AS n FROM extreme_teams t LEFT JOIN stages s ON s.id = t.stage_id
		WHERE t.stage_id > 0 AND (t.leader_card_id=? OR t.helper_card_id=?
			OR EXISTS (SELECT 1 FROM json_each(t.member_ids) WHERE json_each.value=?))
		GROUP BY t.stage_id ORDER BY n DESC, t.stage_id DESC LIMIT ?`,
		cardID, cardID, cardID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExtremeCardStageRow
	for rows.Next() {
		var r ExtremeCardStageRow
		if err := rows.Scan(&r.StageID, &r.Name, &r.Category, &r.Teams); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// cardRankRows 把 card_id→次數 轉成依次數排序、附卡片資料的排行。
func (d *DB) cardRankRows(counts map[int64]int, limit int) ([]ExtremeRankRow, error) {
	if limit <= 0 {
		limit = 20
	}
	ids := make([]int64, 0, len(counts))
	for id := range counts {
		ids = append(ids, id)
	}
	rows, err := d.sql.Query(`SELECT id, name, attr, race, star FROM cards`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type info struct {
		name, attr, race string
		star             int
	}
	infos := map[int64]info{}
	for rows.Next() {
		var id int64
		var f info
		if err := rows.Scan(&id, &f.name, &f.attr, &f.race, &f.star); err != nil {
			return nil, err
		}
		infos[id] = f
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]ExtremeRankRow, 0, len(ids))
	for _, id := range ids {
		f := infos[id]
		out = append(out, ExtremeRankRow{
			CardID: id, Name: f.name, Attr: f.attr, Race: f.race, Star: f.star, Appearances: counts[id],
		})
	}
	// 以次數遞減、卡片編號遞增排序。
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && (out[j].Appearances > out[j-1].Appearances ||
			(out[j].Appearances == out[j-1].Appearances && out[j].CardID < out[j-1].CardID)); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// FindStagesByName 以關卡名稱查詢（先精確、再前綴、再包含），供彙整串對位。
func (d *DB) FindStagesByName(name string, limit int) ([]StageBrief, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 10
	}
	rows, err := d.sql.Query(`SELECT id, page, name, category, open_record FROM stages
		WHERE name = ? OR name LIKE ? OR name LIKE ?
		ORDER BY CASE WHEN name = ? THEN 0 WHEN name LIKE ? THEN 1 ELSE 2 END, id DESC
		LIMIT ?`,
		name, name+" %", "%"+name+"%", name, name+" %", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StageBrief
	for rows.Next() {
		var s StageBrief
		if err := rows.Scan(&s.ID, &s.Page, &s.Name, &s.Category, &s.OpenRecord); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// StagesByExactName 以完全相同的名稱查全部關卡（挑戰任務等跨月份同名關卡會有多筆）。
func (d *DB) StagesByExactName(name string) ([]StageBrief, error) {
	rows, err := d.sql.Query(`SELECT id, page, name, category, open_record FROM stages
		WHERE name = ? ORDER BY id`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StageBrief
	for rows.Next() {
		var s StageBrief
		if err := rows.Scan(&s.ID, &s.Page, &s.Name, &s.Category, &s.OpenRecord); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// StageByID 以編號查單一關卡。
func (d *DB) StageByID(id int64) (*StageBrief, error) {
	var s StageBrief
	err := d.sql.QueryRow(`SELECT id, page, name, category, open_record FROM stages WHERE id = ?`, id).
		Scan(&s.ID, &s.Page, &s.Name, &s.Category, &s.OpenRecord)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// StagesByBossCard 以卡片名稱反查「該卡作為敵人登場」的關卡（依編號新到舊）。
// 供彙整表分頁以頭目名對位（例如分頁「6/16 皮耶勇酷雞」）。
// name 可比卡片全名長（如「(皮耶勇酷雞)出場統計」），此時只要卡片名
// 出現在 name 中且長度 ≥3 字也算命中。
func (d *DB) StagesByBossCard(name string, limit int) ([]StageBrief, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 30
	}
	cardRows, err := d.sql.Query(`SELECT id FROM cards
		WHERE name = ? OR name LIKE ? OR (length(name) >= 3 AND ? LIKE '%' || name || '%')
		ORDER BY CASE WHEN name = ? THEN 0 ELSE 1 END, length(name) DESC LIMIT 20`,
		name, "%"+name+"%", name, name)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for cardRows.Next() {
		var id int64
		if err := cardRows.Scan(&id); err != nil {
			cardRows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := cardRows.Err(); err != nil {
		cardRows.Close()
		return nil, err
	}
	cardRows.Close()
	if len(ids) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(ids)+1)
	for _, id := range ids {
		args = append(args, id)
	}
	args = append(args, limit)
	rows, err := d.sql.Query(`SELECT DISTINCT s.id, s.page, s.name, s.category, s.open_record
		FROM stage_waves w
		JOIN stages s ON s.id = w.stage_id
		WHERE w.card_id IN (?`+strings.Repeat(",?", len(ids)-1)+`)
		ORDER BY s.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StageBrief
	for rows.Next() {
		var s StageBrief
		if err := rows.Scan(&s.ID, &s.Page, &s.Name, &s.Category, &s.OpenRecord); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ExtremeTeamCount 回傳指定關卡的彙整隊伍數（供排序／挑選同名關卡）。
func (d *DB) ExtremeTeamCount(stageID int64) (int, error) {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM extreme_teams WHERE stage_id=?`, stageID).Scan(&n)
	return n, err
}

// ExtremeTotals 回傳彙整資料的總量（供狀態輸出）。
func (d *DB) ExtremeTotals() (threads, teams, stages int, err error) {
	if err = d.sql.QueryRow(`SELECT COUNT(*) FROM extreme_threads`).Scan(&threads); err != nil {
		return
	}
	if err = d.sql.QueryRow(`SELECT COUNT(*) FROM extreme_teams`).Scan(&teams); err != nil {
		return
	}
	if err = d.sql.QueryRow(`SELECT COUNT(DISTINCT stage_id) FROM extreme_teams WHERE stage_id > 0`).Scan(&stages); err != nil {
		return
	}
	return
}
