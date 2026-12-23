// official 子命令：官方 gameAsset 第二資料來源的抓取、匯入、檢視與差異報告。
// 與 wiki 查詢完全分離；解密內容只落本機 DB／data/，不進 git、不進 tos-seed。
package main

import (
	"bytes"
	"context"
	"encoding/json"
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
		return fmt.Errorf("official 需要子命令：fetch|list|show|status|diff|floors|preview|adjustments|api|version|keys")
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
	case "floors":
		return cmdOfficialFloors(rest)
	case "preview":
		return cmdOfficialPreview(rest)
	case "adjustments":
		return cmdOfficialAdjustments(rest)
	case "api":
		return cmdOfficialAPI(rest)
	case "version":
		return cmdOfficialVersion(rest)
	case "keys":
		return cmdOfficialKeys(rest)
	default:
		return fmt.Errorf("未知 official 子命令：%s（可用：fetch|list|show|status|diff|floors|preview|adjustments|api|version|keys）", sub)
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

// officialSecretConfigKeys 是 official_config 內屬於金鑰本體的欄位。status／list
// 輸出常被貼進 issue／CI log，這些值不得原樣輸出，只以 *_set／*_fp 表示。
var officialSecretConfigKeys = map[string]bool{
	"version_key":                true,
	official.AssetKeyConfig:      true,
	"floor_key":                  true,
	official.GameCryptoKeyConfig: true,
	official.GameSignKeyConfig:   true,
}

func isOfficialSecretConfigKey(k string) bool { return officialSecretConfigKeys[k] }

// keySetNote 回傳金鑰是否已設定的文字（不顯示金鑰本體）。
func keySetNote(v string) string {
	if strings.TrimSpace(v) != "" {
		return "已設定"
	}
	return "未設定"
}

// ───────────────────────── fetch ─────────────────────────

type officialFetchJSON struct {
	Version       string                   `json:"version"`
	VersionKeySet bool                     `json:"version_key_set"`
	Tables        int                      `json:"tables"`
	Rows          int                      `json:"rows"`
	Bytes         int64                    `json:"bytes"`
	Changed       int                      `json:"changed"`
	Skipped       int                      `json:"skipped"`
	Failed        int                      `json:"failed"`
	Empty         int                      `json:"empty"`
	Excluded      int                      `json:"excluded"`
	Missing       int                      `json:"missing"`
	Imported      bool                     `json:"imported"`
	Unchanged     bool                     `json:"unchanged"`
	OutDir        string                   `json:"out_dir,omitempty"`
	Diff          *officialDiffSummaryJSON `json:"diff,omitempty"`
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
		StoredAssetKey:  storedAssetKey(database, path),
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
		Version: res.Version, VersionKeySet: res.VersionKey != "", Unchanged: res.Unchanged,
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
			"version":         config["version"],
			"version_key_set": strings.TrimSpace(config["version_key"]) != "",
			"imported_at":     config["imported_at"],
			"import_status":   config["import_status"],
			"tables":          tables,
		})
	}
	fmt.Printf("官方資料版本：%s（version_key %s）\n", dash(config["version"]), keySetNote(config["version_key"]))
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
		// 金鑰不得原樣輸出：version_key／asset_key／floor_key／game_crypto_key／
		// game_sign_key 都是金鑰本體（floor_key 為 base64 地板解密金鑰、game_sign_key
		// 為 PKCS#1 RSA 私鑰）；status 輸出常被貼進 issue／CI log，改以 *_set 與
		// *_fp 指紋保留可辨識性。
		configOut := make(map[string]string, len(config))
		for k, v := range config {
			if isOfficialSecretConfigKey(k) {
				configOut[k+"_set"] = strconv.FormatBool(strings.TrimSpace(v) != "")
				continue
			}
			configOut[k] = v
		}
		return printJSON(map[string]any{
			"config":           configOut,
			"table_count":      len(tables),
			"index_tables":     indexTables,
			"states":           states,
			"failed":           failed,
			"stale":            stale,
			"missing":          missing,
			"stale_hours":      staleHours,
			"latest_version":   config[official.LatestVersionConfig],
			"version_check_at": config[official.VersionCheckedAtConfig],
			"latest_diff":      latest,
		})
	}
	fmt.Printf("版本：%s（version_key %s，來源=%s）\n",
		dash(version), keySetNote(config["version_key"]), dash(config["source_url"]))
	fmt.Printf("抓取：%s　匯入：%s　狀態：%s\n",
		dash(config["fetched_at"]), dash(config["imported_at"]), dash(config["import_status"]))
	fmt.Printf("金鑰指紋：%s　索引 SHA-256：%s\n",
		dash(config["asset_key_fp"]), dash(config["index_sha256"]))
	if latest := config[official.LatestVersionConfig]; latest != "" {
		fmt.Printf("商店最新版本：%s（檢查於 %s）", latest, dash(config[official.VersionCheckedAtConfig]))
		if version != "" && official.CompareVersions(latest, version) > 0 {
			fmt.Printf("　⚠ 設定版本 %s 已落後：請從新 APK 重取金鑰並更新版本設定", version)
		}
		fmt.Println()
	}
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

// ───────────────────────── floors（地板劇情腳本線） ─────────────────────────

func cmdOfficialFloors(args []string) error {
	sub, rest := "status", args
	if len(args) > 0 {
		switch args[0] {
		case "fetch", "show", "status":
			sub, rest = args[0], args[1:]
		default:
			if !strings.HasPrefix(args[0], "-") {
				return fmt.Errorf("official floors：未知子命令 %q（可用：status、fetch、show）", args[0])
			}
		}
	}
	switch sub {
	case "fetch":
		return cmdOfficialFloorsFetch(rest)
	case "show":
		return cmdOfficialFloorsShow(rest)
	default:
		return cmdOfficialFloorsStatus(rest)
	}
}

func cmdOfficialFloorsStatus(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official floors")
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
	meta, ok, err := d.OfficialTableByName(official.FloorScriptTable)
	if err != nil {
		return officialQueryErr(err)
	}
	if *jsonOut {
		out := map[string]any{
			"index_sha256":   config["floor_index_sha256"],
			"updated_at":     config["floor_updated_at"],
			"base_url":       config["floor_base_url"],
			"count":          config["floor_count"],
			"scripts_at":     config["floor_scripts_at"],
			"pending":        config["floor_pending"],
			"key_fp":         config["floor_key_fp"],
			"key_configured": config["floor_key"] != "",
			"table":          meta,
			"imported":       ok,
		}
		return printJSON(out)
	}
	if !ok {
		fmt.Println("地板劇情腳本尚未同步；請執行 tos-tool official floors fetch（需 TOS_OFFICIAL_FLOOR_KEY）")
		return nil
	}
	fmt.Printf("地板腳本：%d 關（索引 %s 關），索引時間 %s\n",
		meta.Rows, dash(config["floor_count"]), dash(config["floor_updated_at"]))
	fmt.Printf("同步：%s　狀態：%s　金鑰指紋：%s\n",
		dash(config["floor_scripts_at"]), dash(meta.State), dash(config["floor_key_fp"]))
	if config["floor_pending"] != "" && config["floor_pending"] != "[]" {
		fmt.Printf("待重試：%s\n", config["floor_pending"])
	}
	if meta.LastError != "" {
		fmt.Printf("最近錯誤：%s\n", oneLine(meta.LastError))
	}
	return nil
}

func cmdOfficialFloorsFetch(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official floors fetch")
	floorKey := fs.String("floor-key", "", "地板索引金鑰（預設 TOS_OFFICIAL_FLOOR_KEY → official_config.floor_key）")
	version := fs.String("version", "", "遊戲版本（預設 TOS_OFFICIAL_VERSION → official_config → 內建）")
	versionKey := fs.String("version-key", "", "版本金鑰（預設 TOS_OFFICIAL_VERSION_KEY → official_config → 內建值）")
	force := fs.Bool("force", false, "忽略索引 SHA 與 md5 差異，全部重抓")
	limit := fs.Int("limit", 0, "本次最多抓幾關（除錯用）")
	floorList := fs.String("floor", "", "只抓指定 floorId（逗號分隔，除錯用）")
	doImport := fs.Bool("import", true, "抓取後匯入 official_* 表")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	path := resolveRefreshDBPath(*dbPath)
	progress := func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
	}

	var database *db.DB
	if *doImport {
		release, err := refresh.AcquireLock(path + ".refresh.lock")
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
	if v, ok := getStoredVersion(database, path); ok {
		stored = v
	}
	ver, vk, _ := official.ResolveVersion(*version, *versionKey, stored, true)

	var known official.FloorState
	if database != nil {
		known = official.FloorStateFromDB(database)
	} else if _, statErr := os.Stat(path); statErr == nil {
		if q, qerr := db.OpenQuery(path); qerr == nil {
			known = official.FloorStateFromDB(q)
			q.Close()
		}
	}

	only, err := parseFloorIDs(*floorList)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	o := official.Options{FloorKey: *floorKey, Logf: progress}
	client := official.NewClient(o)
	lc, err := client.FetchLoginConfigs(ctx, ver, vk)
	if err != nil {
		return err
	}
	if lc.ID != "" && lc.ID != ver {
		return fmt.Errorf("%w：遠端 %q、設定 %q（沿用既有資料；請更新版本設定後再抓）", official.ErrVersionMismatch, lc.ID, ver)
	}
	if strings.TrimSpace(lc.FloorScriptsNewURL) == "" {
		return fmt.Errorf("loginConfigs 缺少 floorScriptsNewUrl")
	}
	res, err := official.FetchFloors(ctx, official.FloorOptions{
		FloorKey: *floorKey,
		Known:    known,
		Force:    *force,
		Only:     only,
		Limit:    *limit,
		Logf:     progress,
	}, lc.FloorScriptsNewURL)
	if err != nil {
		return err
	}
	res.Version = ver

	out := map[string]any{
		"version":        res.Version,
		"index_sha256":   res.IndexSHA256,
		"updated_at":     res.UpdatedAt,
		"total":          res.Total,
		"index_changed":  res.IndexChanged,
		"changed":        len(res.Scripts),
		"unchanged":      res.Unchanged,
		"failed":         res.Failed,
		"deferred":       res.Deferred,
		"partial":        res.Partial,
		"limit_skipped":  res.LimitSkipped,
		"pending_failed": res.PendingFailed,
		"next_pending":   res.NextPending,
		"key_source":     res.FloorKeySource,
		"key_fp":         res.FloorKeyFP,
		"imported":       false,
	}
	if *doImport {
		stats, ierr := official.ImportFloors(ctx, database, res, progress)
		if ierr != nil {
			return ierr
		}
		out["imported"] = true
		out["stored_scripts"] = stats.Scripts
	}
	if *jsonOut {
		return printJSON(out)
	}
	fmt.Printf("official floors：索引 %d 關（%s，lastUpdatedAt=%s）\n",
		res.Total, map[bool]string{true: "索引有變更", false: "索引未變"}[res.IndexChanged], dash(res.UpdatedAt))
	fmt.Printf("本次更新 %d 關、未變 %d、失敗 %d", len(res.Scripts), res.Unchanged, res.Failed)
	if res.Deferred > 0 {
		fmt.Printf("、延後 %d", res.Deferred)
	}
	if *doImport {
		fmt.Printf("（已匯入）")
	}
	fmt.Println()
	if res.Failed > 0 {
		fmt.Printf("失敗待重試：%v\n", res.PendingFailed)
	}
	if res.Partial {
		fmt.Printf("部分抓取（除錯模式）：索引未前進；變更關卡下次會重新比對、本次略過 %d 關，待重試清單保留\n", res.LimitSkipped)
	}
	return nil
}

// storedAssetKey 讀取 official_config.asset_key（自動抽取落庫值）；可讀 DB 或
// 以唯讀連線開啟（database 為 nil 時）。
func storedAssetKey(database *db.DB, path string) string {
	if database != nil {
		return official.StoredAssetKeyFromDB(database)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		return ""
	}
	q, qerr := db.OpenQuery(path)
	if qerr != nil {
		return ""
	}
	defer q.Close()
	return official.StoredAssetKeyFromDB(q)
}

// getStoredVersion 從 DB（可為 nil，退回唯讀開啟）讀取已存版本設定。
func getStoredVersion(database *db.DB, path string) (official.VersionRecord, bool) {
	var rec official.VersionRecord
	read := func(d *db.DB) bool {
		okAny := false
		if v, ok, _ := d.GetOfficialConfig("version"); ok {
			rec.Version, okAny = v, true
		}
		if k, ok, _ := d.GetOfficialConfig("version_key"); ok {
			rec.VersionKey, okAny = k, true
		}
		return okAny
	}
	if database != nil {
		return rec, read(database)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		return rec, false
	}
	q, qerr := db.OpenQuery(path)
	if qerr != nil {
		return rec, false
	}
	defer q.Close()
	return rec, read(q)
}

func parseFloorIDs(s string) ([]int, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []int
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("--floor 需為正整數清單：%q", part)
		}
		out = append(out, n)
	}
	return out, nil
}

func cmdOfficialFloorsShow(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official floors show")
	raw := fs.Bool("raw", false, "輸出原始列文字（不縮排）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) == 0 {
		return fmt.Errorf("用法：tos-tool official floors show <floorId> [--raw]")
	}
	floorID, err := strconv.Atoi(strings.TrimSpace(pos[0]))
	if err != nil || floorID <= 0 {
		return fmt.Errorf("floorId 必須是正整數：%q", pos[0])
	}
	d, err := openOfficialQuery(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	rows, err := d.OfficialRows(official.FloorScriptTable, int64(floorID), 1, 0)
	if err != nil {
		return officialQueryErr(err)
	}
	if len(rows) == 0 {
		return fmt.Errorf("地板 %d 尚無腳本（尚未同步或該關卡沒有劇情腳本）", floorID)
	}
	data := rows[0].Data
	if *raw {
		fmt.Println(data)
		return nil
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, []byte(data), "", "  "); err != nil {
		fmt.Println(data)
		return nil
	}
	if *jsonOut {
		fmt.Println(pretty.String())
		return nil
	}
	fmt.Println(pretty.String())
	return nil
}

// ───────────────────────── preview（官方波次資料線） ─────────────────────────

func cmdOfficialPreview(args []string) error {
	sub, rest := "status", args
	if len(args) > 0 {
		switch args[0] {
		case "fetch", "show", "status":
			sub, rest = args[0], args[1:]
		default:
			if !strings.HasPrefix(args[0], "-") {
				return fmt.Errorf("official preview：未知子命令 %q（可用：status、fetch、show）", args[0])
			}
		}
	}
	switch sub {
	case "fetch":
		return cmdOfficialPreviewFetch(rest)
	case "show":
		return cmdOfficialPreviewShow(rest)
	default:
		return cmdOfficialPreviewStatus(rest)
	}
}

func cmdOfficialPreviewStatus(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official preview")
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
	meta, ok, err := d.OfficialTableByName(official.FloorPreviewTable)
	if err != nil {
		return officialQueryErr(err)
	}
	if *jsonOut {
		out := map[string]any{
			"preview_at":   config["preview_at"],
			"pending":      config["preview_pending"],
			"invalid":      config["preview_invalid"],
			"index_sha256": config["preview_index_sha"],
			"configured":   official.GameAPIConfigured() == nil,
			"floor_count":  config["floor_count"],
			"table":        meta,
			"imported":     ok,
		}
		return printJSON(out)
	}
	if !ok {
		fmt.Println("波次預覽尚未同步；請執行 tos-tool official preview fetch（需 TOS_OFFICIAL_GAME_*／DEVICE_KEY／UNIQUE_KEY）")
		return nil
	}
	fmt.Printf("波次預覽：%d 關（樓層索引 %s 關）\n", meta.Rows, dash(config["floor_count"]))
	fmt.Printf("同步：%s　狀態：%s\n", dash(config["preview_at"]), dash(meta.State))
	if config["preview_pending"] != "" && config["preview_pending"] != "[]" {
		fmt.Printf("待重試：%s\n", config["preview_pending"])
	}
	if config["preview_invalid"] != "" && config["preview_invalid"] != "[]" {
		fmt.Printf("非戰鬥樓層（不再重試，索引 %s）：%s\n",
			dash(config["preview_index_sha"]), oneLine(config["preview_invalid"]))
	}
	if meta.LastError != "" {
		fmt.Printf("最近錯誤：%s\n", oneLine(meta.LastError))
	}
	return nil
}

func cmdOfficialPreviewFetch(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official preview fetch")
	version := fs.String("version", "", "遊戲版本（預設 TOS_OFFICIAL_VERSION → official_config → 內建）")
	versionKey := fs.String("version-key", "", "版本金鑰（預設 TOS_OFFICIAL_VERSION_KEY → official_config → 內建值）")
	limit := fs.Int("limit", 0, "本次最多抓幾關（除錯用）")
	floorList := fs.String("floor", "", "只抓指定 floorId（逗號分隔，除錯用）")
	force := fs.Bool("force", false, "忽略非戰鬥樓層記錄，全部重試")
	doImport := fs.Bool("import", true, "抓取後匯入 official_* 表")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	path := resolveRefreshDBPath(*dbPath)
	progress := func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
	}

	var database *db.DB
	if *doImport {
		release, err := refresh.AcquireLock(path + ".refresh.lock")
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

	// 遊戲 API 設定：crypto／sign 取 official_config（DB）> env，讓自動抽取生效。
	gameCfg, err := loadGameConfigCLI(database, path)
	if err != nil {
		return err
	}

	// 版本解析：flag > env > official_config > 內建（僅 CLI）。
	var stored official.VersionRecord
	if v, ok := getStoredVersion(database, path); ok {
		stored = v
	}
	ver, vk, _ := official.ResolveVersion(*version, *versionKey, stored, true)

	only, err := parseFloorIDs(*floorList)
	if err != nil {
		return err
	}

	// 全索引約 5 千關、每關節流 250ms 起跳，30 分鐘不夠（逾時會整輪丟棄）；
	// 與 refresh 排程的 3 小時預算對齊。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
	defer cancel()
	o := official.Options{Logf: progress}
	client := official.NewClient(o)
	lc, err := client.FetchLoginConfigs(ctx, ver, vk)
	if err != nil {
		return err
	}
	if lc.ID != "" && lc.ID != ver {
		return fmt.Errorf("%w：遠端 %q、設定 %q（請更新版本設定後再抓）", official.ErrVersionMismatch, lc.ID, ver)
	}
	if strings.TrimSpace(lc.APIURL) == "" {
		return fmt.Errorf("loginConfigs 缺少 apiUrl")
	}

	var floors, pending, invalid []int
	var indexSHA string
	if len(only) > 0 {
		floors = only
	} else {
		var known official.FloorState
		read := func(d *db.DB) {
			known = official.FloorStateFromDB(d)
			pending = official.PreviewPendingFromDB(d)
			invalid = official.PreviewInvalidSkip(d, known.IndexSHA256, *force)
		}
		if database != nil {
			read(database)
		} else if _, statErr := os.Stat(path); statErr == nil {
			if q, qerr := db.OpenQuery(path); qerr == nil {
				read(q)
				q.Close()
			}
		}
		floors = official.PreviewFloorIDs(known.Floors)
		if len(floors) == 0 {
			return fmt.Errorf("沒有樓層索引（先執行 tos-tool official floors fetch，或改用 --floor 指定樓層）")
		}
		indexSHA = known.IndexSHA256
	}

	// 活動樓層：與 refresh 排程同契約——索引外加 missionEvent 發現的進行中活動
	// 樓層；調整紀錄帶關卡名（--floor 除錯模式不加樓層、但同樣標得到名稱）。
	extra := map[int]string{}
	titles := map[int]string{}
	if database != nil {
		if events, eerr := official.MissionEventFloors(database, time.Now()); eerr != nil {
			progress("official preview：讀取 missionEvent 失敗：%v（本次不加活動樓層）", eerr)
		} else {
			knownSet := make(map[int]bool, len(floors))
			for _, id := range floors {
				knownSet[id] = true
			}
			for _, ev := range events {
				if ev.Title != "" {
					titles[ev.FloorID] = ev.Title
				}
				if len(only) == 0 && !knownSet[ev.FloorID] {
					extra[ev.FloorID] = ev.Title
				}
			}
		}
	}

	res, err := official.FetchFloorPreviews(ctx, official.FloorPreviewOptions{
		APIURL:     lc.APIURL,
		Version:    ver,
		VersionKey: vk,
		GameConfig: gameCfg,
		Floors:     floors,
		Extra:      extra,
		Titles:     titles,
		Pending:    pending,
		Invalid:    invalid,
		Limit:      *limit,
		Logf:       progress,
	})
	if err != nil {
		return err
	}
	res.Version = ver
	res.IndexSHA = indexSHA

	out := map[string]any{
		"version":         res.Version,
		"index_sha256":    res.IndexSHA,
		"total":           res.Total,
		"extra_floors":    res.Extra,
		"changed":         len(res.Previews),
		"failed":          res.Failed,
		"invalid":         res.Invalid,
		"next_invalid":    res.NextInvalid,
		"skipped_invalid": res.SkippedInvalid,
		"partial":         res.Partial,
		"limit_skipped":   res.LimitSkipped,
		"pending_failed":  res.PendingFailed,
		"next_pending":    res.NextPending,
		"imported":        false,
	}
	if *doImport {
		n, ierr := official.ImportFloorPreviews(ctx, database, res, progress)
		if ierr != nil {
			return ierr
		}
		out["imported"] = true
		out["stored_previews"] = n
	}
	if *jsonOut {
		return printJSON(out)
	}
	fmt.Printf("official preview：樓層 %d 關、活動樓層 %d 關，本次更新 %d、失敗 %d", res.IndexFloors, res.Extra, len(res.Previews), res.Failed)
	if len(res.Invalid) > 0 {
		fmt.Printf("、非戰鬥 %d", len(res.Invalid))
	}
	if res.SkippedInvalid > 0 {
		fmt.Printf("、略過無效 %d", res.SkippedInvalid)
	}
	if res.LimitSkipped > 0 {
		fmt.Printf("、延後 %d", res.LimitSkipped)
	}
	fmt.Println()
	if res.Failed > 0 {
		fmt.Printf("失敗待重試：%v\n", res.PendingFailed)
	}
	if len(res.Invalid) > 0 {
		fmt.Printf("非戰鬥樓層（不再重試）：%v\n", res.Invalid)
	}
	return nil
}

func cmdOfficialPreviewShow(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official preview show")
	raw := fs.Bool("raw", false, "輸出原始列文字（不縮排）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) == 0 {
		return fmt.Errorf("用法：tos-tool official preview show <floorId> [--raw]")
	}
	floorID, err := strconv.Atoi(strings.TrimSpace(pos[0]))
	if err != nil || floorID <= 0 {
		return fmt.Errorf("floorId 必須是正整數：%q", pos[0])
	}
	d, err := openOfficialQuery(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	rows, err := d.OfficialRows(official.FloorPreviewTable, int64(floorID), 1, 0)
	if err != nil {
		return officialQueryErr(err)
	}
	if len(rows) == 0 {
		return fmt.Errorf("樓層 %d 尚無波次預覽（尚未同步）", floorID)
	}
	data := rows[0].Data
	if *raw {
		fmt.Println(data)
		return nil
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, []byte(data), "", "  "); err != nil {
		fmt.Println(data)
		return nil
	}
	_ = jsonOut
	fmt.Println(pretty.String())
	return nil
}

// ───────────────────────── version（版本新鮮度） ─────────────────────────

// cmdOfficialVersion 顯示設定版本（flag/env/DB）與商店最新版本；
// --check 立即抓公開商店頁比對，並把觀測結果寫回 official_config（與每日
// canary 相同），讓 `official status` 立刻看得到。
func cmdOfficialVersion(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official version")
	check := fs.Bool("check", false, "立即抓取公開商店頁比對最新版本（並記錄觀測結果）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	path := resolveRefreshDBPath(*dbPath)
	var stored official.VersionRecord
	var latest, checkedAt, storeURL string
	if d, derr := db.OpenQuery(path); derr == nil {
		if v, ok := getStoredVersion(d, path); ok {
			stored = v
		}
		if cfg, cerr := d.OfficialConfigAll(); cerr == nil {
			latest = cfg[official.LatestVersionConfig]
			checkedAt = cfg[official.VersionCheckedAtConfig]
		}
		d.Close()
	}
	ver, vk, source := official.ResolveVersion("", "", stored, false)

	out := map[string]any{
		"version":         ver,
		"version_key_set": vk != "",
		"source":          source,
		"latest_version":  latest,
		"checked_at":      checkedAt,
	}
	if *check {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		vres, err := official.ProbeLatestVersion(ctx, nil)
		if err != nil {
			return err
		}
		latest, checkedAt, storeURL = vres.Latest, vres.CheckedAt.Format(time.RFC3339), vres.Source
		// 寫回觀測結果（OpenQuery 為唯讀，這裡另開可寫連線；失敗只忽略）。
		if d, derr := db.Open(path); derr == nil {
			_ = d.SetOfficialConfig(official.LatestVersionConfig, latest)
			_ = d.SetOfficialConfig(official.VersionCheckedAtConfig, checkedAt)
			d.Close()
		}
		out["latest_version"] = latest
		out["checked_at"] = checkedAt
		out["store_url"] = storeURL
		out["outdated"] = ver != "" && official.CompareVersions(latest, ver) > 0
	}
	if *jsonOut {
		return printJSON(out)
	}
	if ver == "" {
		fmt.Println("官方版本：未設定（TOS_OFFICIAL_VERSION／TOS_OFFICIAL_VERSION_KEY 或 official_config）")
	} else {
		keyNote := "未設定"
		if vk != "" {
			keyNote = "已設定"
		}
		fmt.Printf("官方版本：%s（來源 %s，version_key %s）\n", ver, dash(source), keyNote)
	}
	if latest == "" {
		fmt.Println("商店最新：（尚未檢查；用 --check 立即比對，或等每日 06:30 canary）")
		return nil
	}
	note := ""
	if ver != "" && official.CompareVersions(latest, ver) > 0 {
		note = "　⚠ 設定版本已落後：請從新 APK 重取金鑰並更新版本設定"
	}
	fmt.Printf("商店最新：%s（%s）%s\n", latest, dash(checkedAt), note)
	return nil
}

// ───────────────────────── keys（版本金鑰驗證套用） ─────────────────────────

// loadGameConfigCLI 以 DB（可為 nil，退回唯讀）載入遊戲 API 設定，讓自動抽取
// 落庫的金鑰生效。
func loadGameConfigCLI(database *db.DB, path string) (*official.GameAPIConfig, error) {
	if database != nil {
		return official.LoadGameAPIConfigWith(database)
	}
	if _, statErr := os.Stat(path); statErr == nil {
		if q, qerr := db.OpenQuery(path); qerr == nil {
			cfg, cerr := official.LoadGameAPIConfigWith(q)
			q.Close()
			return cfg, cerr
		}
	}
	return official.LoadGameAPIConfig()
}

// cmdOfficialKeys 分派 official keys 子命令：status（預設）與 apply。
func cmdOfficialKeys(args []string) error {
	sub, rest := "status", args
	if len(args) > 0 {
		switch args[0] {
		case "apply", "status":
			sub, rest = args[0], args[1:]
		default:
			if !strings.HasPrefix(args[0], "-") {
				return fmt.Errorf("official keys：未知子命令 %q（可用：status、apply）", args[0])
			}
		}
	}
	switch sub {
	case "apply":
		return cmdOfficialKeysApply(rest)
	default:
		return cmdOfficialKeysStatus(rest)
	}
}

func cmdOfficialKeysStatus(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official keys")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	d, err := openOfficialQuery(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	st, err := official.KeysStatusFromDB(d)
	if err != nil {
		return officialQueryErr(err)
	}
	if *jsonOut {
		return printJSON(st)
	}
	vkNote := "未設定"
	if st.VersionKeySet {
		vkNote = "已設定"
	}
	fmt.Printf("版本：%s（來源 %s，version_key %s）\n", dash(st.Version), dash(st.VersionSource), vkNote)
	fmt.Printf("assetKey：%s（來源 %s）　floorKey：%s（來源 %s）\n",
		dash(st.AssetKeyFP), dash(st.AssetKeySource), dash(st.FloorKeyFP), dash(st.FloorKeySource))
	fmt.Printf("遊戲 API crypto：%s　sign：%s\n", dash(st.GameCryptoSource), dash(st.GameSignSource))
	if st.KeysAt != "" {
		fmt.Printf("最近自動抽取：%s（%s，版本 %s，versionCode %s）\n",
			st.KeysAt, dash(st.KeysSource), dash(st.KeysVersion), dash(st.KeysVersionCode))
	} else {
		fmt.Println("最近自動抽取：（尚無紀錄）")
	}
	return nil
}

// cmdOfficialKeysApply 驗證私有工具 tos-keys 產出的候選 JSON 並套用。
// 拆包／抽取本身不在本 repo（見 tos-keys），這裡只做線上驗證與落庫。
func cmdOfficialKeysApply(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official keys apply")
	candPath := fs.String("candidates", "", "tos-keys extract 產出的候選 JSON（必填）")
	force := fs.Bool("force", false, "版本未高於設定時仍驗證並套用（修復金鑰用）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*candPath) == "" {
		return fmt.Errorf("缺少 --candidates（tos-keys extract --out 的輸出檔）")
	}
	path := resolveRefreshDBPath(*dbPath)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("找不到資料庫 %s", path)
	}
	progress := func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	res, err := official.ApplyCandidates(ctx, official.ApplyCandidatesOptions{
		DBPath:         path,
		CandidatesPath: *candPath,
		Force:          *force,
		Logf:           progress,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(res)
	}
	fmt.Printf("候選版本：%s（versionCode %d）\n", dash(res.Version), res.VersionCode)
	if res.PreviousVersion != "" {
		fmt.Printf("原設定版本：%s\n", res.PreviousVersion)
	}
	if res.UpToDate {
		fmt.Println("結果：候選版本未高於設定（抽取來源可能尚未換檔）；未套用（--force 可強制）")
		return nil
	}
	fmt.Printf("驗證：versionKey %d 次、assetKey %d 次、floorKey %d 次、遊戲金鑰 %d 次\n",
		res.VersionKeyProbes, res.AssetKeyProbes, res.FloorKeyProbes, res.GameKeyProbes)
	floorNote, gameNote := "未驗證", "未驗證"
	if res.FloorKeySet {
		floorNote = "已驗證"
	}
	if res.GameKeysSet {
		gameNote = "已驗證"
	}
	fmt.Printf("floorKey %s、遊戲金鑰 %s、assetKey 指紋 %s\n", floorNote, gameNote, dash(res.AssetKeyFP))
	for _, w := range res.Warnings {
		fmt.Printf("警告：%s\n", w)
	}
	if res.GameDeferred {
		fmt.Println("注意：遊戲伺服器尚未接受新版本（respond 6）；遊戲金鑰下輪再驗證")
	}
	if res.Applied {
		fmt.Println("結果：已套用到 official_config")
	} else {
		fmt.Println("結果：未套用")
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
			return printDiffSummary(*jsonOut, run, filterAllDiffs(diffs, *severity, *entity, *field))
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
		return printDiffSummary(*jsonOut, run, filterAllDiffs(cr.Diffs, *severity, *entity, *field))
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
	return filterDiffList(diffs, severity, entity, field, limit, offset)
}

// filterAllDiffs 與 filterDiffs 相同但不受明細 5000 列上限（--summary 彙總用；
// 逐欄位差異可能達數千列，截斷會讓摘要與 run.Errors／run.Infos 不一致）。
func filterAllDiffs(diffs []db.OfficialDiff, severity, entity, field string) []db.OfficialDiff {
	return filterDiffList(diffs, severity, entity, field, -1, 0)
}

// filterDiffList 依條件過濾；limit < 0 表示不設上限。
func filterDiffList(diffs []db.OfficialDiff, severity, entity, field string, limit, offset int) []db.OfficialDiff {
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
		if limit >= 0 && len(out) >= limit {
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

// ───────────────────────── adjustments ─────────────────────────

// officialAdjustmentJSON 是 official adjustments --json 的一筆紀錄
// （diff 以原始 JSON 嵌入，逐欄位差異的結構見 internal/official/previewdiff.go）。
type officialAdjustmentJSON struct {
	ID         int64           `json:"id"`
	FloorID    int             `json:"floor_id"`
	StageTitle string          `json:"stage_title,omitempty"`
	DetectedAt string          `json:"detected_at"`
	Headline   string          `json:"headline"`
	OldSHA     string          `json:"old_sha,omitempty"`
	NewSHA     string          `json:"new_sha,omitempty"`
	Diff       json.RawMessage `json:"diff,omitempty"`
}

// cmdOfficialAdjustments 列出波次線偵測到的關卡調整：官方偶爾會在版本號不變時
// 臨時調整關卡（例如把兩波的敵技對調），波次線每次重抓 v2/floor/preview 都比對
// 內容 SHA-256，變更寫入 floor_preview_changes（cron 也會即時 Discord 告警）。
func cmdOfficialAdjustments(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official adjustments")
	floor := fs.Int("floor", 0, "只看指定樓層 floorId（0＝全部）")
	since := fs.Duration("since", 30*24*time.Hour, "回溯時間（Go duration，例如 72h、720h）")
	limit := fs.Int("limit", 20, "最多列幾筆")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	d, err := openOfficialQuery(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()

	var changes []db.FloorPreviewChange
	if *floor > 0 {
		changes, err = d.FloorPreviewChangesByFloor(*floor, *limit)
		if err != nil {
			return officialQueryErr(err)
		}
	} else {
		sinceStr := time.Now().UTC().Add(-*since).Format(time.RFC3339)
		// 列表介面一律新到舊：查詢即降冪取最新 limit 筆，避免先升冪截斷舊紀錄。
		changes, err = floorPreviewChangesSinceNewest(d, sinceStr, *limit)
		if err != nil {
			return officialQueryErr(err)
		}
	}

	if *jsonOut {
		out := make([]officialAdjustmentJSON, 0, len(changes))
		for _, c := range changes {
			item := officialAdjustmentJSON{
				ID: c.ID, FloorID: c.FloorID, StageTitle: c.StageTitle, DetectedAt: c.DetectedAt,
				Headline: c.Headline, OldSHA: c.OldSHA, NewSHA: c.NewSHA,
			}
			if strings.TrimSpace(c.DiffJSON) != "" {
				item.Diff = json.RawMessage(c.DiffJSON)
			}
			out = append(out, item)
		}
		return printJSON(out)
	}

	if len(changes) == 0 {
		if *floor > 0 {
			fmt.Printf("floor %d：沒有偵測到關卡調整\n", *floor)
		} else {
			fmt.Printf("最近 %s 內沒有偵測到關卡調整\n", since.String())
		}
		return nil
	}
	for _, c := range changes {
		if c.StageTitle != "" {
			fmt.Printf("%s  floor %-6d  【%s】%s\n", c.DetectedAt, c.FloorID, c.StageTitle, c.Headline)
		} else {
			fmt.Printf("%s  floor %-6d  %s\n", c.DetectedAt, c.FloorID, c.Headline)
		}
	}
	return nil
}

// floorPreviewChangesSinceNewest 回傳 since 之後的關卡調整紀錄，新到舊（最多
// limit 筆）。與 internal/db 的 FloorPreviewChangesSince（舊到新，供告警游標
// 批次回報）方向相反：列表要先截取最新的 limit 筆，不能先取最舊再反轉。
func floorPreviewChangesSinceNewest(d *db.DB, since string, limit int) ([]db.FloorPreviewChange, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := d.SQL().Query(`SELECT id, floor_id, stage_title, detected_at, old_sha, new_sha, headline, diff_json, old_data, new_data
		FROM floor_preview_changes WHERE detected_at > ? ORDER BY detected_at DESC, id DESC LIMIT ?`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []db.FloorPreviewChange
	for rows.Next() {
		var c db.FloorPreviewChange
		if err := rows.Scan(&c.ID, &c.FloorID, &c.StageTitle, &c.DetectedAt, &c.OldSHA, &c.NewSHA,
			&c.Headline, &c.DiffJSON, &c.OldData, &c.NewData); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ───────────────────────── api（除錯） ─────────────────────────

// cmdOfficialAPI 以裝置帳號對任意端點送一次認證請求並印出回應 data，
// 供端點探索與除錯（例：tos-tool official api v2/user/stage/list）。
func cmdOfficialAPI(args []string) error {
	fs, dbPath, jsonOut := newFlagSet("official api")
	floor := fs.Int("floor", 0, "額外帶 floorId 參數（端點需要時）")
	version := fs.String("version", "", "遊戲版本（預設 TOS_OFFICIAL_VERSION → official_config → 內建）")
	versionKey := fs.String("version-key", "", "版本金鑰（預設 TOS_OFFICIAL_VERSION_KEY → official_config → 內建值）")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	pathArg := ""
	if fs.NArg() > 0 {
		pathArg = strings.TrimSpace(fs.Arg(0))
	}
	if pathArg == "" {
		return fmt.Errorf("用法：official api <path>（例：v2/user/stage/list）")
	}
	path := resolveRefreshDBPath(*dbPath)
	progress := func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
	}
	gameCfg, err := loadGameConfigCLI(nil, path)
	if err != nil {
		return err
	}
	var stored official.VersionRecord
	if v, ok := getStoredVersion(nil, path); ok {
		stored = v
	}
	ver, vk, _ := official.ResolveVersion(*version, *versionKey, stored, true)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client := official.NewClient(official.Options{Logf: progress})
	lc, err := client.FetchLoginConfigs(ctx, ver, vk)
	if err != nil {
		return err
	}
	if lc.ID != "" && lc.ID != ver {
		return fmt.Errorf("%w：遠端 %q、設定 %q（請更新版本設定）", official.ErrVersionMismatch, lc.ID, ver)
	}
	if strings.TrimSpace(lc.APIURL) == "" {
		return fmt.Errorf("loginConfigs 缺少 apiUrl")
	}
	gc := official.NewGameAPIClient(lc.APIURL, gameCfg, official.GameAPIOptions{Logf: progress})
	gc.SetVersion(ver, vk)
	sess, err := gc.Login(ctx)
	if err != nil {
		return fmt.Errorf("裝置帳號登入: %w", err)
	}
	extra := map[string]string{}
	if *floor > 0 {
		extra["floorId"] = strconv.Itoa(*floor)
	}
	resp, err := gc.Call(ctx, sess, pathArg, extra)
	if resp != nil && len(resp.Data) > 0 {
		var pretty bytes.Buffer
		if indentErr := json.Indent(&pretty, resp.Data, "", "  "); indentErr == nil {
			if *jsonOut {
				return printJSON(json.RawMessage(pretty.Bytes()))
			}
			fmt.Println(pretty.String())
		} else if err == nil {
			return fmt.Errorf("回應 data 不是合法 JSON：%v", indentErr)
		}
	}
	return err
}
