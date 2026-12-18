package official

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// TestMissionEventFloors 驗證從 missionEvent 佈告任務發現活動樓層：只取通過
// 指定關卡任務（missionType 13）、解析 title『』內關卡名、進行中時間窗過濾、
// 同樓層去重，並忽略壞資料。
func TestMissionEventFloors(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()

	rows := []string{
		// 進行中活動：同樓層三個任務，取第一筆標題。
		`{"id":1,"missionType":13,"missionValue":"17247","title":"通過關卡『千變萬化的贋造魔女』3 次","startTime":"2026-12-13T16:00:00.000Z","endTime":"2027-01-03T15:59:59.000Z"}`,
		// 永久任務（遠期 endTime）。
		`{"id":2,"missionType":13,"missionValue":"8935","title":"每次通過『週四資源關』","startTime":"2024-12-01T16:00:00.000Z","endTime":"2038-01-19T03:14:07.000Z"}`,
		// 已結束。
		`{"id":3,"missionType":13,"missionValue":"16000","title":"通過關卡『過期關卡』1 次","startTime":"2026-11-01T16:00:00.000Z","endTime":"2026-11-10T15:59:59.000Z"}`,
		// 尚未開始。
		`{"id":4,"missionType":13,"missionValue":"18000","title":"通過關卡『未來關卡』1 次","startTime":"2030-01-01T00:00:00.000Z","endTime":"2030-02-01T00:00:00.000Z"}`,
		// 非「通過指定關卡」型別：missionValue 不是 floorId，忽略。
		`{"id":5,"missionType":17,"missionValue":"17247","title":"簽到 3 天","startTime":"2026-12-01T00:00:00.000Z","endTime":"2027-01-01T00:00:00.000Z"}`,
		// 壞資料：值非數字、樓層 0、缺標題（仍保留樓層、名稱為空）。
		`{"id":6,"missionType":13,"missionValue":"abc","title":"壞資料","startTime":"","endTime":""}`,
		`{"id":7,"missionType":13,"missionValue":"0","title":"零樓層","startTime":"","endTime":""}`,
		`{"id":8,"missionType":13,"missionValue":"13425","title":"","startTime":"","endTime":""}`,
		// 同樓層重複任務（去重）。
		`{"id":9,"missionType":13,"missionValue":"17247","title":"通過關卡『千變萬化的贋造魔女』7 次","startTime":"2026-12-13T16:00:00.000Z","endTime":"2027-01-03T15:59:59.000Z"}`,
	}
	officialRows := make([]db.OfficialRow, len(rows))
	for i, r := range rows {
		officialRows[i] = db.OfficialRow{TableName: MissionEventTable, Idx: i, RowID: int64(i), Data: r}
	}
	if err := database.UpsertOfficialRowsOnly(MissionEventTable, officialRows); err != nil {
		t.Fatalf("UpsertOfficialRowsOnly: %v", err)
	}

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	floors, err := MissionEventFloors(database, now)
	if err != nil {
		t.Fatalf("MissionEventFloors: %v", err)
	}
	want := []EventFloor{
		{FloorID: 8935, Title: "週四資源關", EndTime: "2038-01-19T03:14:07.000Z"},
		{FloorID: 13425, Title: "", EndTime: ""},
		{FloorID: 17247, Title: "千變萬化的贋造魔女", EndTime: "2027-01-03T15:59:59.000Z"},
	}
	if len(floors) != len(want) {
		t.Fatalf("發現 %d 個樓層, want %d：%+v", len(floors), len(want), floors)
	}
	for i := range want {
		if floors[i] != want[i] {
			t.Fatalf("第 %d 筆 = %+v, want %+v", i, floors[i], want[i])
		}
	}
}
