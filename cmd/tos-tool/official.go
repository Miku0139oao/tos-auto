// official 子命令：官方 gameAsset 第二資料來源的抓取、匯入、檢視與差異報告。
// 與 wiki 查詢完全分離；解密內容只落本機 DB／data/，不進 git、不進 tos-seed。
package main

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/official"
	"github.com/Miku0139oao/tos-auto/internal/refresh"
)

// cmdOfficial 分派 official 子命令。
func cmdOfficial(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("official 需要子命令：fetch|list|show|status|diff")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "fetch":
		return cmdOfficialFetch(rest)
	case "list":
		return cmdOfficialList(rest)
	case "show":
		return cmdOfficialShow(rest)
	case "status":
		return cmdOfficialStatus(rest)
	case "diff":
		return cmdOfficialDiff(rest)
	default:
		return fmt.Errorf("未知 official 子命令：%s（可用：fetch|list|show|status|diff）", sub)
	}
}

func officialQueryErr(err error) error {
	if err != nil && strings.Contains(err.Error(), "no such table: official_") {
		return fmt.Errorf("官方資料尚未初始化；請執行 tos-tool official fetch --import，或讓 refresh 的 official 階段執行（原始錯誤：%v）", err)
	}
	return err
}

func openOfficialQuery(dbPath string) (*db.DB, error) {
	path := resolveRefreshDBPath(dbPath)
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("找不到資料庫 %s（請先執行 tos-tool official fetch --import）", path)
	}
	d, err := db.OpenQuery(path)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// ───────────────────────── fetch ─────────────────────────

type officialFetchJSON struct {
	Version    string                   `json:"version"`
	VersionKey string                   `json:"version_key"`
	Tables     int                      `json:"tables"`
	Rows       int                      `json:"rows"`
	Bytes      int64                    `json:"bytes"`
	Changed    int                      `json:"changed"`
	Skipped    int                      `json:"skipped"`
	Failed     int                      `json:"failed"`
	Empty      int                      `json:"empty"`
	Excluded   int                      `json:"excluded"`
	Missing    int                      `json:"missing"`
	Imported   bool                     `json:"imported"`
	Unchanged  bool                     `json:"unchanged"`
	OutDir     string                   `json:"out_dir,omitempty"`
	Diff       *officialDiffSummaryJSON `json:"diff,omitempty"`
}

type officialDiffSummaryJSON struct {
	RunID        int64 `json:"run_id"`
	CardsChecked int   `json:"cards_checked"`
	Errors       int   `json:"errors"`
	Infos        int   `json:"infos"`
}

func cmdOfficialFetch(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official fetch")
	source := fs.String("source", "", "完整 loginConfigs URL、gameAsset 索引 URL 或本機快照目錄")
	outDir := fs.String("out", "", "成功後寫出檔案快照的目錄（manifest.json＋<table>.json）")
	doImport := fs.Bool("import", true, "抓取後匯入 official_* 表")
	version := fs.String("version", "", "遊戲版本（預設 TOS_OFFICIAL_VERSION → official_config → 內建 2026.701）")
	versionKey := fs.String("version-key", "", "版本金鑰（預設 TOS_OFFICIAL_VERSION_KEY → official_config → 內建值）")
	assetKey := fs.String("asset-key", "", "GameAssetKey（預設 TOS_OFFICIAL_ASSET_KEY → 內建值）")
	tables := fs.String("tables", "", "只抓指定表（逗號分隔，除錯用；不套必要表檢查）")
	includeAll := fs.Bool("all", false, "包含 patchInfo@ios（預設排除，僅保留 patchInfo@android）")
	force := fs.Bool("force", false, "忽略索引／checksum／sha 無變更快路徑，強制重新下載")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	path := resolveRefreshDBPath(*dbPath)
	progress := func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
	}

	var database *db.DB
	var release func()
	var err error
	if *doImport {
		release, err = refresh.AcquireLock(path + ".refresh.lock")
		if err != nil {
			return err
		}
		defer release()
		database, err = db.Open(path)
		if err != nil {
			return err
		}
		defer database.Close()
	}

	// 版本解析：flag > env > official_config > 內建（僅 CLI）。
	var stored official.VersionRecord
	if database != nil {
		if v, ok, _ := database.GetOfficialConfig("version"); ok {
			stored.Version = v
		}
		if k, ok, _ := database.GetOfficialConfig("version_key"); ok {
			stored.VersionKey = k
		}
	} else if _, statErr := os.Stat(path); statErr == nil {
		if q, qerr := db.OpenQuery(path); qerr == nil {
			if v, ok, _ := q.GetOfficialConfig("version"); ok {
				stored.Version = v
			}
			if k, ok, _ := q.GetOfficialConfig("version_key"); ok {
				stored.VersionKey = k
			}
			q.Close()
		}
	}
	ver, vk, _ := official.ResolveVersion(*version, *versionKey, stored, true)

	var known official.KnownState
	if database != nil {
		known = official.KnownFromDB(database)
	} else if _, statErr := os.Stat(path); statErr == nil {
		if q, qerr := db.OpenQuery(path); qerr == nil {
			known = official.KnownFromDB(q)
			q.Close()
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	opts := official.Options{
		Source:          *source,
		Version:         ver,
		VersionKey:      vk,
		AssetKey:        *assetKey,
		OutDir:          *outDir,
		Known:           known,
		Force:           *force,
		IncludeIOSPatch: *includeAll,
		Tables:          splitCSV(*tables),
		Logf:            progress,
	}
	res, err := official.Fetch(ctx, opts)
	if err != nil {
		return err
	}

	out := officialFetchJSON{
		Version: res.Version, VersionKey: res.VersionKey, Unchanged: res.Unchanged,
		Tables: len(res.Tables), OutDir: res.OutDir,
	}
	for _, tr := range res.Tables {
		switch {
		case tr.State == official.TableStateMissing:
			out.Missing++
		case tr.State == official.TableStateExcluded:
			out.Excluded++
		case tr.State == official.TableStateEmpty:
			out.Empty++
		case tr.Skipped:
			out.Skipped++
		case tr.Err != nil:
			out.Failed++
		case tr.Changed:
			out.Changed++
		default:
			out.Skipped++
		}
	}
	if *doImport {
		stats, err := official.Import(ctx, database, res, progress)
		if err != nil {
			return err
		}
		out.Imported = true
		out.Rows = stats.Rows
		out.Bytes = stats.Bytes
		out.Changed = stats.TablesChanged
		out.Skipped = stats.TablesSkipped
		out.Failed = stats.TablesFailed
		out.Empty = stats.TablesEmpty
		out.Excluded = stats.TablesExcluded
		out.Missing = stats.TablesMissing
		// 有遊戲資料表變更時自動做差異比對（patchInfo 等 asset 表不觸發）。
		cardsChanged := false
		for _, tr := range res.Tables {
			if tr.Changed && tr.Kind != "asset" {
				cardsChanged = true
				break
			}
		}
		if cardsChanged {
			cr, cerr := official.Compare(database, official.CompareOptions{Version: res.Version, Logf: progress})
			if cerr != nil {
				progress("official：差異比對失敗：%v", cerr)
			} else {
				out.Diff = &officialDiffSummaryJSON{
					RunID: cr.RunID, CardsChecked: cr.CardsChecked, Errors: cr.Errors, Infos: cr.Infos,
				}
			}
		}
	} else {
		for _, tr := range res.Tables {
			if tr.Changed {
				out.Rows += tr.Rows
				out.Bytes += int64(tr.Bytes)
			}
		}
	}

	if *jsonOut {
		return printJSON(out)
	}
	for _, tr := range res.Tables {
		fmt.Println("  " + tr.String())
	}
	if res.Unchanged {
		fmt.Printf("official：資料無變更（版本 %s）\n", res.Version)
		return nil
	}
	if *doImport {
		fmt.Printf("official：版本 %s，%d 表更新／%d 表未變／%d 表失敗；空表 %d、排除 %d、索引已無 %d（%d 列、%d bytes）\n",
			res.Version, out.Changed, out.Skipped, out.Failed, out.Empty, out.Excluded, out.Missing, out.Rows, out.Bytes)
		if out.Diff != nil {
			fmt.Printf("差異比對 run %d：error %d、info %d（共同卡片 %d）\n",
				out.Diff.RunID, out.Diff.Errors, out.Diff.Infos, out.Diff.CardsChecked)
		}
	} else {
		fmt.Printf("official：抓取完成（%d 表、%d 列、%d bytes）；未匯入\n", out.Tables, out.Rows, out.Bytes)
	}
	if out.OutDir != "" {
		fmt.Printf("快照：%s\n", out.OutDir)
	}
	return nil
}

// ───────────────────────── list ─────────────────────────

func cmdOfficialList(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official list")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	d, err := openOfficialQuery(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	tables, err := d.OfficialTables()
	if err != nil {
		return officialQueryErr(err)
	}
	config, err := d.OfficialConfigAll()
	if err != nil {
		return officialQueryErr(err)
	}
	if *jsonOut {
		return printJSON(map[string]any{
			"version":       config["version"],
			"version_key":   config["version_key"],
			"imported_at":   config["imported_at"],
			"import_status": config["import_status"],
			"tables":        tables,
		})
	}
	fmt.Printf("官方資料版本：%s（version_key=%s）\n", dash(config["version"]), dash(config["version_key"]))
	fmt.Printf("匯入時間：%s　狀態：%s　索引表數：%s\n",
		dash(config["imported_at"]), dash(config["import_status"]), dash(config["index_tables"]))
	fmt.Printf("%-32s %-6s %-9s %8s %8s  %s\n", "表名", "類型", "狀態", "列數", "索引列", "最後更新")
	for _, t := range tables {
		note := t.FetchedAt
		if t.SkippedAt != "" && (note == "" || t.SkippedAt > note) {
			note = t.SkippedAt + "（未下載）"
		}
		if t.LastError != "" {
			note += "  錯誤：" + oneLine(t.LastError)
		}
		idxRows := "-"
		if t.IndexRows >= 0 {
			idxRows = fmt.Sprint(t.IndexRows)
		}
		fmt.Printf("%-32s %-6s %-9s %8d %8s  %s\n",
			t.TableName, dash(t.Kind), dash(t.State), t.Rows, idxRows, dash(note))
	}
	return nil
}

// ───────────────────────── show ─────────────────────────

func cmdOfficialShow(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official show")
	limit := fs.Int("limit", 10, "列數上限（1..1000）")
	offset := fs.Int("offset", 0, "略過前 N 列（分頁瀏覽大表）")
	fields := fs.String("fields", "", "只顯示指定欄位（逗號分隔）")
	raw := fs.Bool("raw", false, "輸出原始列文字")
	id := fs.Int64("id", 0, "以數字主鍵（row_id）過濾")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) == 0 {
		return fmt.Errorf("用法：tos-tool official show <table> [id] [--limit N] [--offset N] [--fields a,b] [--raw]")
	}
	table := pos[0]
	if len(pos) > 1 && *id == 0 {
		if n, err := parseInt64Arg(pos[1]); err == nil {
			*id = n
		} else {
			return fmt.Errorf("id 必須是整數：%q", pos[1])
		}
	}
	d, err := openOfficialQuery(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	meta, ok, err := d.OfficialTableByName(table)
	if err != nil {
		return officialQueryErr(err)
	}
	if !ok {
		return fmt.Errorf("官方表 %q 尚未匯入；請執行 tos-tool official fetch --import", table)
	}
	rows, err := d.OfficialRows(table, *id, *limit, *offset)
	if err != nil {
		return officialQueryErr(err)
	}
	fieldList := splitCSV(*fields)
	showFields := map[string]bool{}
	for _, f := range fieldList {
		showFields[f] = true
	}

	if *jsonOut {
		type rowJSON struct {
			Idx         int    `json:"idx"`
			RowID       int64  `json:"row_id"`
			Fields      any    `json:"fields,omitempty"`
			Raw         string `json:"raw,omitempty"`
			DecodeError string `json:"decode_error,omitempty"`
		}
		out := make([]rowJSON, 0, len(rows))
		for _, r := range rows {
			rj := rowJSON{Idx: r.Idx, RowID: r.RowID, Raw: r.Data}
			if !*raw {
				rv, derr := official.DecodeRow(table, r.Data)
				if derr != nil {
					rj.DecodeError = derr.Error()
				} else {
					rj.Fields = filterFields(rv.Fields, showFields, fieldList)
					rj.DecodeError = rv.DecodeError
					rj.Raw = ""
				}
			}
			out = append(out, rj)
		}
		return printJSON(map[string]any{
			"table": table, "kind": meta.Kind, "total_rows": meta.Rows,
			"version": meta.Version, "fetched_at": meta.FetchedAt, "rows": out,
		})
	}

	fmt.Printf("官方表 %s（%s）：%d 列，版本 %s，更新 %s\n",
		table, dash(meta.Kind), meta.Rows, dash(meta.Version), dash(meta.FetchedAt))
	if len(rows) == 0 {
		fmt.Println("（沒有符合的列）")
		return nil
	}
	for _, r := range rows {
		if *raw {
			fmt.Printf("[%d] id=%d %s\n", r.Idx, r.RowID, r.Data)
			continue
		}
		rv, err := official.DecodeRow(table, r.Data)
		if err != nil {
			fmt.Printf("[%d] id=%d raw=%s（解析失敗：%v）\n", r.Idx, r.RowID, r.Data, err)
			continue
		}
		if rv.DecodeError != "" {
			fmt.Printf("[%d] id=%d raw=%s（%s）\n", r.Idx, r.RowID, r.Data, rv.DecodeError)
			continue
		}
		fmt.Printf("[%d] id=%d %s\n", r.Idx, r.RowID, formatFields(table, rv.Fields, showFields, fieldList))
	}
	return nil
}

func parseInt64Arg(s string) (int64, error) {
	var n int64
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n)
	return n, err
}

func filterFields(fields map[string]any, show map[string]bool, order []string) map[string]any {
	if len(show) == 0 {
		return fields
	}
	out := make(map[string]any, len(order))
	for _, k := range order {
		if v, ok := fields[k]; ok {
			out[k] = v
		}
	}
	return out
}

func formatFields(table string, fields map[string]any, show map[string]bool, order []string) string {
	if len(show) > 0 {
		var parts []string
		for _, k := range order {
			if v, ok := fields[k]; ok {
				parts = append(parts, fmt.Sprintf("%s=%v", k, v))
			}
		}
		return strings.Join(parts, " ")
	}
	// 無指定欄位：管線表按宣告順序、物件表按 JSON 順序。
	var parts []string
	seen := map[string]bool{}
	if cols := official.Columns(table); len(cols) > 0 {
		for _, k := range cols {
			if v, ok := fields[k]; ok {
				parts = append(parts, fmt.Sprintf("%s=%v", k, v))
				seen[k] = true
			}
		}
	}
	var rest []string
	for k := range fields {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sortStrings(rest)
	for _, k := range rest {
		parts = append(parts, fmt.Sprintf("%s=%v", k, fields[k]))
	}
	return strings.Join(parts, " ")
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// ───────────────────────── status ─────────────────────────

func cmdOfficialStatus(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official status")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	d, err := openOfficialQuery(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	config, err := d.OfficialConfigAll()
	if err != nil {
		return officialQueryErr(err)
	}
	tables, err := d.OfficialTables()
	if err != nil {
		return officialQueryErr(err)
	}
	runs, _ := d.OfficialDiffRuns(1)

	version := config["version"]
	states := map[string]int{}
	var failed, stale, missing []string
	for _, t := range tables {
		st := t.State
		if st == "" {
			st = db.OfficialStateOK
		}
		states[st]++
		if t.LastError != "" || st == db.OfficialStateFailed {
			failed = append(failed, t.TableName)
		}
		if st == db.OfficialStateMissing {
			missing = append(missing, t.TableName)
			continue
		}
		if version != "" && t.Version != "" && t.Version != version {
			stale = append(stale, t.TableName)
		}
	}
	// 心跳：日更 cron 正常時 fetched_at 不應超過 48 小時。
	staleHours := -1
	if ts := config["fetched_at"]; ts != "" {
		if t, err := time.Parse(time.RFC3339, ts); err == nil {
			age := time.Since(t)
			if age > 48*time.Hour {
				staleHours = int(age.Hours())
			}
		}
	}
	indexTables := 0
	if v := config["index_tables"]; v != "" {
		indexTables, _ = strconv.Atoi(v)
	}
	if *jsonOut {
		var latest any
		if len(runs) > 0 {
			latest = runs[0]
		}
		return printJSON(map[string]any{
			"config":       config,
			"table_count":  len(tables),
			"index_tables": indexTables,
			"states":       states,
			"failed":       failed,
			"stale":        stale,
			"missing":      missing,
			"stale_hours":  staleHours,
			"latest_diff":  latest,
		})
	}
	fmt.Printf("版本：%s（version_key=%s，來源=%s）\n",
		dash(version), dash(config["version_key"]), dash(config["source_url"]))
	fmt.Printf("抓取：%s　匯入：%s　狀態：%s\n",
		dash(config["fetched_at"]), dash(config["imported_at"]), dash(config["import_status"]))
	fmt.Printf("金鑰指紋：%s　索引 SHA-256：%s\n",
		dash(config["asset_key_fp"]), dash(config["index_sha256"]))
	fmt.Printf("表紀錄：%d", len(tables))
	if indexTables > 0 {
		fmt.Printf("（索引 %d 表）", indexTables)
	}
	fmt.Printf("　ok %d、empty %d、excluded %d、missing %d",
		states[db.OfficialStateOK], states[db.OfficialStateEmpty],
		states[db.OfficialStateExcluded], states[db.OfficialStateMissing])
	if states[db.OfficialStateFailed] > 0 {
		fmt.Printf("、failed %d", states[db.OfficialStateFailed])
	}
	fmt.Println()
	if len(failed) > 0 {
		fmt.Printf("失敗 %d：%s\n", len(failed), strings.Join(failed, "、"))
	}
	if len(missing) > 0 {
		fmt.Printf("索引已無 %d（保留舊資料）：%s\n", len(missing), strings.Join(missing, "、"))
	}
	if len(stale) > 0 {
		fmt.Printf("版本落後 %d：%s\n", len(stale), strings.Join(stale, "、"))
	}
	if staleHours >= 0 {
		fmt.Printf("⚠ 官方資料已約 %d 小時未更新（日更 cron 可能未執行）\n", staleHours)
	}
	if config["last_error"] != "" {
		fmt.Printf("最近錯誤（%s）：%s\n", dash(config["last_error_at"]), oneLine(config["last_error"]))
	}
	if len(runs) > 0 {
		r := runs[0]
		fmt.Printf("最近比對：run %d（%s）error %d、info %d、共同卡片 %d\n",
			r.ID, dash(r.FinishedAt), r.Errors, r.Infos, r.CardsChecked)
	}
	return nil
}

// ───────────────────────── diff ─────────────────────────

func cmdOfficialDiff(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official diff")
	runID := fs.Int64("run", 0, "顯示既有比對 run 的明細（省略＝立即執行一次比對）")
	history := fs.Bool("history", false, "列出最近的比對紀錄")
	severity := fs.String("severity", "", "只顯示 error 或 info")
	entity := fs.String("entity", "", "只顯示指定實體（card|evolution|evo_materials|skill_cd|coverage）")
	field := fs.String("field", "", "只顯示指定欄位（如 hp_max、active_skill）")
	limit := fs.Int("limit", 50, "明細列數上限（1..5000）")
	offset := fs.Int("offset", 0, "略過前 N 列（分頁）")
	summary := fs.Bool("summary", false, "按 entity／field／severity 聚合，不列逐筆明細")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	path := resolveRefreshDBPath(*dbPath)

	if *history || *runID > 0 {
		d, err := openOfficialQuery(*dbPath)
		if err != nil {
			return err
		}
		defer d.Close()
		if *history {
			runs, err := d.OfficialDiffRuns(20)
			if err != nil {
				return officialQueryErr(err)
			}
			if *jsonOut {
				return printJSON(runs)
			}
			for _, r := range runs {
				fmt.Printf("run %-4d %s  error %-4d info %-4d 共同 %-5d 版本 %s\n",
					r.ID, dash(r.FinishedAt), r.Errors, r.Infos, r.CardsChecked, dash(r.OfficialVersion))
			}
			return nil
		}
		run, ok, err := d.OfficialDiffRunByID(*runID)
		if err != nil {
			return officialQueryErr(err)
		}
		if !ok {
			return fmt.Errorf("找不到比對 run %d", *runID)
		}
		diffs, err := d.OfficialDiffs(*runID)
		if err != nil {
			return officialQueryErr(err)
		}
		if *summary {
			return printDiffSummary(*jsonOut, run, filterDiffs(diffs, *severity, *entity, *field, len(diffs)+1, 0))
		}
		return printOfficialDiffs(*jsonOut, run, filterDiffs(diffs, *severity, *entity, *field, *limit, *offset))
	}

	// 立即比對（寫入差異歷史）。
	d, err := db.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	cr, err := official.Compare(d, official.CompareOptions{Logf: func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
	}})
	if err != nil {
		return err
	}
	run := db.OfficialDiffRun{
		ID: cr.RunID, StartedAt: cr.StartedAt, FinishedAt: cr.FinishedAt,
		OfficialVersion: cr.OfficialVersion, WikiStamp: cr.WikiStamp,
		CardsChecked: cr.CardsChecked, OfficialCards: cr.OfficialCards, WikiCards: cr.WikiCards,
		Errors: cr.Errors, Infos: cr.Infos, Status: "ok",
	}
	if *summary {
		return printDiffSummary(*jsonOut, run, filterDiffs(cr.Diffs, *severity, *entity, *field, len(cr.Diffs)+1, 0))
	}
	return printOfficialDiffs(*jsonOut, run, filterDiffs(cr.Diffs, *severity, *entity, *field, *limit, *offset))
}

func filterDiffs(diffs []db.OfficialDiff, severity, entity, field string, limit, offset int) []db.OfficialDiff {
	if limit <= 0 {
		limit = 50
	}
	if limit > 5000 {
		limit = 5000
	}
	if offset < 0 {
		offset = 0
	}
	var out []db.OfficialDiff
	for _, df := range diffs {
		if severity != "" && df.Severity != severity {
			continue
		}
		if entity != "" && df.Entity != entity {
			continue
		}
		if field != "" && df.Field != field {
			continue
		}
		if offset > 0 {
			offset--
			continue
		}
		out = append(out, df)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// printDiffSummary 依 entity／field／severity 聚合明細，讓數千筆差異可快速判讀。
func printDiffSummary(jsonOut bool, run db.OfficialDiffRun, diffs []db.OfficialDiff) error {
	type bucket struct {
		Entity    string `json:"entity"`
		Field     string `json:"field"`
		Severity  string `json:"severity"`
		Count     int    `json:"count"`
		Aggregate bool   `json:"aggregate,omitempty"`
		Value     string `json:"value,omitempty"` // 彙總列（entity_id 為空）的數值
	}
	counts := map[[3]string]*bucket{}
	order := [][3]string{}
	for _, df := range diffs {
		key := [3]string{df.Entity, df.Field, df.Severity}
		b, ok := counts[key]
		if !ok {
			b = &bucket{Entity: df.Entity, Field: df.Field, Severity: df.Severity}
			counts[key] = b
			order = append(order, key)
		}
		b.Count++
		if df.EntityID == "" {
			b.Aggregate = true
			if df.OfficialValue != "" {
				b.Value = df.OfficialValue
			} else {
				b.Value = df.WikiValue
			}
		}
	}
	out := make([]bucket, 0, len(counts))
	for _, key := range order {
		out = append(out, *counts[key])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Entity != out[j].Entity {
			return out[i].Entity < out[j].Entity
		}
		if out[i].Field != out[j].Field {
			return out[i].Field < out[j].Field
		}
		return out[i].Severity < out[j].Severity
	})
	if jsonOut {
		return printJSON(map[string]any{"run": run, "summary": out})
	}
	fmt.Printf("比對 run %d：error %d、info %d（共同卡片 %d）\n",
		run.ID, run.Errors, run.Infos, run.CardsChecked)
	for _, b := range out {
		value := ""
		if b.Aggregate {
			value = "  彙總值 " + dash(b.Value)
		}
		fmt.Printf("  %-14s %-24s %-5s %6d%s\n", b.Entity, b.Field, b.Severity, b.Count, value)
	}
	return nil
}

func printOfficialDiffs(jsonOut bool, run db.OfficialDiffRun, diffs []db.OfficialDiff) error {
	if jsonOut {
		return printJSON(map[string]any{"run": run, "diffs": diffs})
	}
	fmt.Printf("比對 run %d：官方 %d 張／wiki %d 張／共同 %d 張；error %d、info %d\n",
		run.ID, run.OfficialCards, run.WikiCards, run.CardsChecked, run.Errors, run.Infos)
	fmt.Printf("官方版本 %s　wiki 戳記 %s\n", dash(run.OfficialVersion), dash(run.WikiStamp))
	for _, df := range diffs {
		id := df.EntityID
		if id == "" {
			id = "—"
		}
		note := ""
		if df.Note != "" {
			note = "（" + oneLine(df.Note) + "）"
		}
		fmt.Printf("  [%s] %s %s %s：官方 %s／wiki %s%s\n",
			df.Severity, df.Entity, id, df.Field, dash(df.OfficialValue), dash(df.WikiValue), note)
	}
	return nil
}
