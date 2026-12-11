// site-stats：輸出網站行銷頁用的即時資料（JSON），供伺服器以固定週期
// （systemd timer）重新產生到靜態站台目錄；訪客端只讀這份檔案，不會每次
// 連資料庫或呼叫 API。
package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// siteExtreme 是 showcase「通關排行」分頁的即時資料。
type siteExtreme struct {
	StageID   int64               `json:"stage_id"`
	StageName string              `json:"stage_name"`
	Teams     int64               `json:"teams"`
	Leaders   []db.ExtremeRankRow `json:"leaders"`
}

func cmdSiteStats(args []string) error {
	fs, dbPath, _ := newFlagSet("site-stats")
	out := fs.String("out", "", "輸出 JSON 路徑（必填）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *out == "" {
		return fmt.Errorf("site-stats: 需要 --out <path>")
	}

	d, err := db.Open(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()

	raw, err := toolapi.New(d).Stats()
	if err != nil {
		return err
	}
	meta, _ := raw["meta"].(map[string]string)
	coverage, _ := raw["enemy_family_coverage"].(map[string]any)
	pct, _ := coverage["pct"].(float64)
	var teamSkills int64
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM team_skills`).Scan(&teamSkills); err != nil {
		return fmt.Errorf("統計隊伍技: %w", err)
	}

	payload := map[string]any{
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"stats": map[string]any{
			"cards":            raw["cards"],
			"skills":           raw["skills"],
			"stages":           raw["stages"],
			"waves":            raw["waves"],
			"aliases":          raw["aliases"],
			"teamSkills":       teamSkills,
			"enemyCoveragePct": math.Round(pct*10) / 10,
			"dbSizeBytes":      raw["db_size_bytes"],
			"schemaVersion":    meta["schema_version"],
			"scrapeFullAt":     meta["scrape_full_at"],
			"forumLastCrawlAt": meta["forum_last_crawl_at"],
		},
	}

	// 熱門關卡：已對位到本機關卡的通關隊伍數最多者，取前三名隊長。
	var (
		stageID   int64
		stageName string
		teams     int64
	)
	err = d.SQL().QueryRow(`SELECT t.stage_id, COALESCE(s.name,''), COUNT(*) AS teams
		FROM extreme_teams t JOIN stages s ON s.id = t.stage_id
		WHERE t.stage_id > 0
		GROUP BY t.stage_id ORDER BY teams DESC, t.stage_id DESC LIMIT 1`).
		Scan(&stageID, &stageName, &teams)
	if err != nil {
		return fmt.Errorf("查詢熱門關卡: %w", err)
	}
	if stageID > 0 {
		leaders, lerr := d.ExtremeLeaderRank(stageID, 3)
		if lerr != nil {
			return lerr
		}
		payload["extreme"] = siteExtreme{StageID: stageID, StageName: stageName, Teams: teams, Leaders: leaders}
	}

	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(*out); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := *out + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, *out)
}
