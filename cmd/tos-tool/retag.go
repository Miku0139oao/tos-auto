package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func cmdRetag(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("retag")
	dryRun := fs.Bool("dry-run", false, "只試算統計，不寫入資料庫")
	skipFTS := fs.Bool("skip-fts", false, "只更新標籤與隊伍技標籤，不重建 FTS 索引")
	skipTeam := fs.Bool("skip-team", false, "不補寫 team_skills.skill_tags")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	path := *dbPath
	if path == "" {
		path = os.Getenv("TOS_DB")
	}
	if path == "" {
		path = filepath.Join("data", "tos.db")
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("找不到資料庫 %s", path)
	}
	var (
		d   *db.DB
		err error
	)
	if *dryRun {
		d, err = db.OpenQuery(path)
	} else {
		d, err = db.Open(path)
	}
	if err != nil {
		return err
	}
	defer d.Close()

	sum, err := d.RetagAll(db.RetagOptions{
		DryRun:         *dryRun,
		SkipFTS:        *skipFTS,
		SkipTeamSkills: *skipTeam,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(sum)
	}
	mode := "完成"
	if sum.DryRun {
		mode = "試算（未寫入）"
	}
	fmt.Printf("離線重打標%s：tags=%d，技能=%d（%d 筆標籤），卡片=%d（%d 筆標籤），隊伍技補標=%d/%d，FTS 刷新=%d\n",
		mode, sum.TagsUpserted, sum.SkillsScanned, sum.SkillTagsWritten,
		sum.CardsScanned, sum.CardTagsWritten, sum.TeamSkillsEnriched, sum.TeamSkillsScanned, sum.FTSRefreshed)
	return nil
}

func cmdSeedNotes(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("seed-notes")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	d, err := openAPIWrite(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()

	res, err := d.SeedBaselineNotes()
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(res)
	}
	fmt.Printf("已寫入／同步 %d/%d 則共用戰術筆記（user_id=0，資料庫：%s）\n", res.Written, res.Total, *dbPath)
	return nil
}
