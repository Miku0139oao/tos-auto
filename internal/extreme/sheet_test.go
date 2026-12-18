package extreme

import "testing"

func rowWith(vals map[int]string) []string {
	row := make([]string, 23)
	for i, v := range vals {
		row[i] = v
	}
	return row
}

func TestParseMainTabReadsTimeCards(t *testing.T) {
	rows := [][]string{
		rowWith(map[int]string{0: "樓層", 5: "隊長", 16: "卡數", 13: "時光牌"}),
		rowWith(map[int]string{
			0: "84", 5: "11201", 16: "2", 13: "0", 17: "雙隊長", 12: "1.無新報+全片",
			22: "11205",
		}),
		rowWith(map[int]string{
			0: "88", 5: "11203", 16: "2", 13: "20", 17: "雙隊長", 12: "1.無新報+全片",
			22: "11205",
		}),
		// 空白的時光牌欄＝未填，應為 0。
		rowWith(map[int]string{0: "149", 5: "11204", 16: "2", 22: "11205"}),
	}
	teams := ParseMainTab(rows)
	if len(teams) != 3 {
		t.Fatalf("解析到 %d 隊，預期 3 隊", len(teams))
	}
	byFloor := map[int]int{}
	for _, tm := range teams {
		byFloor[tm.Floor] = tm.TimeCards
	}
	if byFloor[84] != 0 || byFloor[88] != 20 || byFloor[149] != 0 {
		t.Fatalf("時光牌數 = %+v，預期 84→0、88→20、149→0", byFloor)
	}
	for _, tm := range teams {
		if tm.Floor == 88 && (tm.CardCount != 2 || tm.LeaderCardID != 11203 || tm.HelperCardID != 11205) {
			t.Fatalf("第 88 樓欄位解析錯誤：%+v", tm)
		}
	}
}
