package official

// 本檔是「活動樓層發現」：官方 floorIndex 由官方控制、更新較慢，版本內新開的
// 活動關卡（例如 2026-12-13「千變萬化的贋造魔女」對應的 floor 17247）常常還沒
// 被收進索引，波次線就照不到。missionEvent（gameAsset 佈告任務表）的「通過指定
// 關卡」任務直接帶 floorId（missionValue）與關卡名（標題『』內），可把進行中
// 活動樓層補進波次線，也讓調整紀錄能以關卡名對回維基關卡。
//
// 注意：floorId 與維基 stage id 不是同一編號體系（維基 id 是站內流水號），
// 兩者只能靠名稱對位，名稱取自佈告任務標題。

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// MissionEventTable 是 gameAsset 中佈告任務的表名。
const MissionEventTable = "missionEvent"

// missionTypeFloorClear 是「通過指定關卡」任務型別，missionValue 為 floorId。
const missionTypeFloorClear = 13

// missionTitleRe 取標題中以『』包的關卡名（「通過關卡『X』3 次」「每次通過『X』」）。
var missionTitleRe = regexp.MustCompile(`『([^』]+)』`)

// EventFloor 是從佈告任務發現的一個進行中活動樓層。
type EventFloor struct {
	FloorID int    // 遊戲 floorId（missionValue）
	Title   string // 關卡名（標題『』內；解析不到為空）
	EndTime string // 活動結束時間（UTC RFC3339；永久任務為遠期時間）
}

// MissionEventFloors 從已存的 missionEvent 表發現進行中的活動樓層：missionType
// 13（通過指定關卡）的 missionValue 即 floorId，標題『』內為關卡名。只回傳 now
// 落在 [startTime, endTime] 內的樓層；同一樓層多個任務（3／5／7 次）取第一筆。
func MissionEventFloors(database *db.DB, now time.Time) ([]EventFloor, error) {
	rows, err := database.OfficialRowData(MissionEventTable)
	if err != nil {
		return nil, err
	}
	seen := make(map[int]bool, 32)
	out := make([]EventFloor, 0, 32)
	for _, raw := range rows {
		var m struct {
			MissionType  int    `json:"missionType"`
			MissionValue string `json:"missionValue"`
			Title        string `json:"title"`
			StartTime    string `json:"startTime"`
			EndTime      string `json:"endTime"`
		}
		if json.Unmarshal([]byte(raw), &m) != nil || m.MissionType != missionTypeFloorClear {
			continue
		}
		id, perr := strconv.Atoi(strings.TrimSpace(m.MissionValue))
		if perr != nil || id <= 0 || seen[id] || !timeWindowActive(m.StartTime, m.EndTime, now) {
			continue
		}
		title := ""
		if sm := missionTitleRe.FindStringSubmatch(m.Title); sm != nil {
			title = strings.TrimSpace(sm[1])
		}
		seen[id] = true
		out = append(out, EventFloor{FloorID: id, Title: title, EndTime: m.EndTime})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FloorID < out[j].FloorID })
	return out, nil
}

// timeWindowActive 判斷 now 是否落在 [start, end]。時間缺漏或格式錯誤時視為
// 有效——寧可多抓一關，也不要因配置缺欄位漏掉活動。
func timeWindowActive(start, end string, now time.Time) bool {
	if t, err := time.Parse(time.RFC3339, start); err == nil && now.Before(t) {
		return false
	}
	if t, err := time.Parse(time.RFC3339, end); err == nil && now.After(t) {
		return false
	}
	return true
}
