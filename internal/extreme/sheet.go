// Google 試算表：分頁列舉、CSV 下載與極限通關表格解析。
package extreme

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// Tab 是試算表的一個分頁。
type Tab struct {
	GID  string `json:"gid"`
	Name string `json:"name"`
}

var tabPushRe = regexp.MustCompile(`items\.push\(\{name:\s*"((?:[^"\\]|\\.)*)"[\s\S]{0,600}?gid=(\d+)`)

// SheetTabs 由 htmlview 頁面列出全部分頁（名稱與 gid）。
func (c *Client) SheetTabs(ctx context.Context, sheetID string) ([]Tab, error) {
	u := fmt.Sprintf("%s/spreadsheets/d/%s/htmlview", c.SheetsBase, sheetID)
	body, err := c.get(ctx, u, "")
	if err != nil {
		return nil, err
	}
	var tabs []Tab
	seen := map[string]bool{}
	for _, m := range tabPushRe.FindAllStringSubmatch(string(body), -1) {
		name := m[1]
		var decoded string
		if err := json.Unmarshal([]byte(`"`+name+`"`), &decoded); err == nil {
			name = decoded
		}
		if !seen[m[2]] {
			seen[m[2]] = true
			tabs = append(tabs, Tab{GID: m[2], Name: name})
		}
	}
	return tabs, nil
}

// TabCSV 下載單一分頁的 CSV。
func (c *Client) TabCSV(ctx context.Context, sheetID, gid string) ([][]string, error) {
	u := fmt.Sprintf("%s/spreadsheets/d/%s/export?format=csv&gid=%s", c.SheetsBase, sheetID, gid)
	body, err := c.get(ctx, u, "")
	if err != nil {
		return nil, err
	}
	r := csv.NewReader(bytes.NewReader(body))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("解析 CSV %s/%s: %w", sheetID, gid, err)
	}
	return rows, nil
}

// TabKindByName 依分頁名稱粗分：stats＝出場統計；other＝已知非隊伍表；""＝待解析主表。
func TabKindByName(name string) string {
	n := strings.TrimSpace(name)
	switch {
	case strings.Contains(n, "出場統計"), strings.Contains(n, "隊員出場"):
		return "stats"
	case strings.Contains(n, "連結"), strings.Contains(n, "大統計"), strings.Contains(n, "結算"),
		strings.Contains(n, "水火木"), strings.Contains(n, "光暗"), strings.Contains(n, "登龍"),
		strings.Contains(n, "考古"), strings.Contains(n, "表單"), strings.Contains(n, ">>>"):
		return "other"
	}
	return ""
}

// 主表欄位（0 基）：沿用歷屆彙整表的固定配置。
// A=樓層、B=關卡編號或區段、D=屬性組成、E=種族組成、F=隊長、
// M=註記、N=時光牌數、P=分組、Q=卡數、R=隊伍類型、S–V=成員、W=戰友。
const (
	colFloor     = 0
	colSection   = 1
	colAttrComp  = 3
	colRaceComp  = 4
	colLeader    = 5
	colRecord    = 12
	colTimeCards = 13
	colGroup     = 15
	colCardNum   = 16
	colTeamType  = 17
	colMember0   = 18
	colMember3   = 21
	colHelper    = 22
)

// sentinelCardID 以上的編號視為表格哨兵（例如 99999＝無單一隊長），不是卡片。
const sentinelCardID = 90000

// cell 安全取值並去除空白。
func cell(row []string, i int) string {
	if i >= 0 && i < len(row) {
		return strings.TrimSpace(row[i])
	}
	return ""
}

// atoi 解析欄位中的整數（允許前後空白）。
func atoi(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// ParseMainTab 解析「彙整」主分頁，回傳每筆投稿隊伍。
// 同一個分頁可能以 B 欄分區段（挑戰任務的 LV.10／EX.1），區段字串保留在 Section。
func ParseMainTab(rows [][]string) []db.ExtremeTeam {
	if len(rows) < 2 {
		return nil
	}
	var out []db.ExtremeTeam
	section := ""
	official := int64(0)
	seen := map[string]bool{}
	for i := 1; i < len(rows); i++ {
		row := rows[i]
		if s := cell(row, colSection); s != "" {
			section = s
		}
		if v := int64(atoi(cell(row, colSection))); v >= 1000 {
			official = v
		}
		floor := atoi(cell(row, colFloor))
		leader := int64(atoi(cell(row, colLeader)))
		helper := int64(atoi(cell(row, colHelper)))
		if leader == 0 {
			leader, helper = helper, 0
		}
		// 99999 之類的編號是彙整表的「無單一隊長」哨兵值（例如合體／獨立隊長軸），
		// 不當成卡片；隊伍仍保留其成員紀錄。
		if leader >= sentinelCardID {
			leader = 0
		}
		if helper >= sentinelCardID {
			helper = 0
		}
		var members []int64
		for c := colMember0; c <= colMember3; c++ {
			if v := int64(atoi(cell(row, c))); v > 0 && v < sentinelCardID {
				members = append(members, v)
			}
		}
		cardCount := atoi(cell(row, colCardNum))
		if floor <= 0 {
			continue
		}
		if leader == 0 && len(members) == 0 && helper == 0 {
			continue
		}
		key := fmt.Sprintf("%s|%d|%d", section, floor, leader)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, db.ExtremeTeam{
			Section:         section,
			OfficialStageID: official,
			Floor:           floor,
			LeaderCardID:    leader,
			MemberIDs:       members,
			HelperCardID:    helper,
			CardCount:       cardCount,
			TimeCards:       atoi(cell(row, colTimeCards)),
			TeamType:        cell(row, colTeamType),
			GroupLabel:      cell(row, colGroup),
			RecordType:      cell(row, colRecord),
			AttrComp:        cell(row, colAttrComp),
			RaceComp:        cell(row, colRaceComp),
		})
	}
	return out
}

// ParseStatsTab 解析「出場統計」：對每個標題含「次數」的欄位，
// 取其左二欄為卡片編號（例如 Q/S、U/W 成對；A/C 那種 NO./圖/次數 群組會因
// 標題為 NO. 而跳過）。同一卡片取最大值。
func ParseStatsTab(rows [][]string) map[int64]int {
	counts := map[int64]int{}
	if len(rows) == 0 {
		return counts
	}
	header := rows[0]
	for c, h := range header {
		if !strings.Contains(h, "次數") {
			continue
		}
		idCol := c - 2
		if idCol < 0 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(cell(header, idCol)), "NO.") {
			continue
		}
		for _, row := range rows[1:] {
			id := int64(atoi(cell(row, idCol)))
			n := atoi(cell(row, c))
			if id > 0 && n > 0 && n < 1_000_000 && n > counts[id] {
				counts[id] = n
			}
		}
	}
	return counts
}
