package extreme

// 分頁／區段自帶年月卻對不上資料庫時，不得退回彙整串的預設關卡
// （否則 2023 年彙總或他月資料會被記成本月）；統計分頁同理，
// 不得繼承年份不同的彙整串關卡。

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

const importTestSheetID = "SHEETTEST0000000000000001"

func TestImportSheetIgnoresYearLabelMismatch(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "extreme.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	stages := []struct {
		id   int64
		page string
		name string
		open string
	}{
		{101, "2025 十二月挑戰", "挑戰任務 LV.10", `[{"start":"2025/12/01","end":"2025/12/31"}]`},
		{102, "2026 十月挑戰", "挑戰任務 LV.10", `[{"start":"2026/10/01","end":"2026/10/31"}]`},
	}
	for _, s := range stages {
		if _, err := d.SQL().Exec(
			`INSERT INTO stages(id, page, name, category, open_record) VALUES (?,?,?,?,?)`,
			s.id, s.page, s.name, "", s.open); err != nil {
			t.Fatalf("寫入測試關卡 %d: %v", s.id, err)
		}
	}

	mainCSV := func(section, leader string) string {
		rows := [][]string{make([]string, 23), make([]string, 23)}
		rows[1][colFloor] = "1"
		rows[1][colSection] = section
		rows[1][colLeader] = leader
		var buf bytes.Buffer
		if err := csv.NewWriter(&buf).WriteAll(rows); err != nil {
			t.Fatalf("組 CSV: %v", err)
		}
		return buf.String()
	}
	statsCSV := func(card, n string) string {
		rows := [][]string{{"卡片", "", "次數"}, {card, "", n}}
		var buf bytes.Buffer
		if err := csv.NewWriter(&buf).WriteAll(rows); err != nil {
			t.Fatalf("組 CSV: %v", err)
		}
		return buf.String()
	}

	tabs := []Tab{
		{GID: "1", Name: "2025/09月皮耶勇酷雞"},     // DB 無 2025/09
		{GID: "2", Name: "2025年皮耶勇酷雞"},        // 區段 9月-LV10，DB 無 2025/09
		{GID: "3", Name: "2026/10月皮耶勇酷雞"},     // 區段 10月-LV10 → 102
		{GID: "4", Name: "2025/09月皮耶勇酷雞出場統計"}, // 年份與彙整串不符
		{GID: "5", Name: "10月皮耶勇酷雞出場統計"},      // 同月主表 → 102
		{GID: "6", Name: "2026年出場統計"},         // 整年彙總 → 未對位
	}
	var page strings.Builder
	for _, tab := range tabs {
		fmt.Fprintf(&page, "items.push({name: %q, foo: 1, gid=%s});\n", tab.Name, tab.GID)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/htmlview"):
			io.WriteString(w, page.String())
		case strings.Contains(r.URL.Path, "/export"):
			switch r.URL.Query().Get("gid") {
			case "1":
				io.WriteString(w, mainCSV("", "2001"))
			case "2":
				io.WriteString(w, mainCSV("9月-LV10", "2002"))
			case "3":
				io.WriteString(w, mainCSV("10月-LV10", "2003"))
			case "4":
				io.WriteString(w, statsCSV("3001", "5"))
			case "5":
				io.WriteString(w, statsCSV("3002", "7"))
			case "6":
				io.WriteString(w, statsCSV("3003", "9"))
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	title := "#45 2026/10月挑戰任務 LV.10「皮耶勇酷雞」通關隊長彙整"
	im := &Importer{
		DB:     d,
		Client: &Client{HTTP: srv.Client(), SheetsBase: srv.URL, MinInterval: 0},
	}
	tc := &threadCtx{Info: &ThreadInfo{ID: 42, Title: title}, Hints: ParseTitleHints(title), StageID: 102}
	summary := &ImportSummary{}
	if err := im.importSheet(context.Background(), importTestSheetID, []*threadCtx{tc}, summary, ImportOptions{}); err != nil {
		t.Fatalf("匯入分頁: %v", err)
	}
	if summary.Tabs != len(tabs) || summary.Teams != 3 || summary.Stats != 3 {
		t.Fatalf("統計 = tabs %d teams %d stats %d，預期 %d/3/3",
			summary.Tabs, summary.Teams, summary.Stats, len(tabs))
	}

	teamStage := func(gid string) int64 {
		t.Helper()
		var id int64
		err := d.SQL().QueryRow(`SELECT stage_id FROM extreme_teams WHERE gid=? ORDER BY id LIMIT 1`, gid).Scan(&id)
		if err != nil {
			t.Fatalf("查詢 gid %s 隊伍: %v", gid, err)
		}
		return id
	}
	if got := teamStage("1"); got != 0 {
		t.Fatalf("2025/09 分頁（DB 無關卡）stage_id = %d，預期 0（不回退彙整串）", got)
	}
	if got := teamStage("2"); got != 0 {
		t.Fatalf("2025 年分頁的 9月-LV10 區段 stage_id = %d，預期 0（不回退彙整串）", got)
	}
	if got := teamStage("3"); got != 102 {
		t.Fatalf("2026/10 分頁的 10月-LV10 區段 stage_id = %d，預期 102", got)
	}

	statsStages := func(gid string) []int64 {
		t.Helper()
		rows, err := d.SQL().Query(`SELECT DISTINCT stage_id FROM extreme_card_stats WHERE gid=? ORDER BY stage_id`, gid)
		if err != nil {
			t.Fatalf("查詢 gid %s 統計: %v", gid, err)
		}
		defer rows.Close()
		var out []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatalf("scan: %v", err)
			}
			out = append(out, id)
		}
		return out
	}
	if got := statsStages("4"); len(got) != 1 || got[0] != 0 {
		t.Fatalf("2025/09 出場統計 stage = %v，預期 [0]（不繼承 2026 彙整串）", got)
	}
	if got := statsStages("5"); len(got) != 1 || got[0] != 102 {
		t.Fatalf("10月出場統計 stage = %v，預期 [102]", got)
	}
	if got := statsStages("6"); len(got) != 1 || got[0] != 0 {
		t.Fatalf("整年彙總統計 stage = %v，預期 [0]（不繼承彙整串關卡）", got)
	}
}
