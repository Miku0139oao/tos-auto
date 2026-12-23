package official

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// ImportStats 是一次匯入的統計。
type ImportStats struct {
	Version        string
	TablesChanged  int
	TablesSkipped  int
	TablesFailed   int
	TablesEmpty    int
	TablesExcluded int
	TablesMissing  int
	Rows           int
	Bytes          int64
	Partial        bool
}

// KnownFromDB 讀取上次成功匯入的指紋（供 Fetch 的增量比對）。
func KnownFromDB(database *db.DB) KnownState {
	known, err := database.OfficialKnownState()
	if err != nil {
		return KnownState{}
	}
	out := KnownState{IndexSHA256: known.IndexSHA256, Tables: map[string]Fingerprint{}}
	for name, fp := range known.Tables {
		out.Tables[name] = Fingerprint{
			Checksum: fp.Checksum, SHA256: fp.SHA256, Rows: fp.Rows,
			Kind: fp.Kind, State: fp.State, IndexRows: fp.IndexRows,
		}
	}
	return out
}

func isRequiredTable(name string) bool {
	for _, r := range requiredTables {
		if r == name {
			return true
		}
	}
	return false
}

func isBusyError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "sqlite_busy") || strings.Contains(s, "database is locked") ||
		strings.Contains(s, "database table is locked")
}

// retryBusy 對 SQLITE_BUSY 做 250ms／1s／3s 退避重試（單表交易很短，通常第一次就成功）。
func retryBusy(fn func() error) error {
	delays := []time.Duration{250 * time.Millisecond, time.Second, 3 * time.Second}
	err := fn()
	for i := 0; err != nil && i < len(delays) && isBusyError(err); i++ {
		time.Sleep(delays[i])
		err = fn()
	}
	return err
}

// Import 把 Fetch 結果匯入 official_* 表：逐表一個短交易（不跨網路請求持鎖）。
// 無變更（Unchanged）只更新 config；單表失敗保留舊資料並記錄 last_error；
// 必要表寫入失敗回傳 error（import_status=failed）。
func Import(ctx context.Context, database *db.DB, res *FetchResult, logf func(string, ...any)) (ImportStats, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	stats := ImportStats{Version: res.Version}
	now := time.Now().UTC().Format(time.RFC3339)
	_ = ctx // 交易本身很短；ctx 僅供未來擴充（例如可取消的長匯入）

	if res.Unchanged {
		// 只更新抓取時間與版本指紋，不動 imported_at／任何資料表。
		updates := [][2]string{
			{"version", res.Version},
			{"version_key", res.VersionKey},
			{"index_sha256", res.IndexSHA256},
			{"source_url", res.IndexURL},
			{"asset_key_fp", res.AssetKeyFP},
			{"fetched_at", now},
		}
		if res.IndexTables > 0 {
			updates = append(updates, [2]string{"index_tables", strconv.Itoa(res.IndexTables)})
		}
		for _, kv := range updates {
			if kv[1] == "" {
				continue
			}
			if err := retryBusy(func() error { return database.SetOfficialConfig(kv[0], kv[1]) }); err != nil {
				return stats, err
			}
		}
		if res.Version != "" {
			_ = database.SetMeta("official_version", res.Version)
		}
		return stats, nil
	}

	if err := retryBusy(func() error { return database.SetOfficialConfig("import_status", "importing") }); err != nil {
		return stats, err
	}
	_ = database.SetOfficialConfig("last_error", "")
	_ = database.SetOfficialConfig("last_error_at", "")

	var requiredErr error
	var failedNames []string
	for _, tr := range res.Tables {
		switch {
		case tr.Err != nil:
			stats.TablesFailed++
			failedNames = append(failedNames, tr.Name)
			if err := retryBusy(func() error { return database.SetOfficialTableError(tr.Name, tr.Err.Error()) }); err != nil {
				logf("official：記錄表 %s 錯誤失敗：%v", tr.Name, err)
			}
			if isRequiredTable(tr.Name) && requiredErr == nil {
				requiredErr = fmt.Errorf("必要表 %s 匯入失敗: %w", tr.Name, tr.Err)
			}
		case tr.State == TableStateMissing:
			stats.TablesMissing++
			t := db.OfficialTable{
				TableName: tr.Name, Kind: tr.Kind, Rows: tr.Rows, Checksum: tr.Checksum,
				SHA256: tr.SHA256, Version: res.Version, SkippedAt: now,
				State: db.OfficialStateMissing, IndexRows: 0,
			}
			if err := retryBusy(func() error { return database.SetOfficialTableMeta(t) }); err != nil {
				logf("official：標記表 %s missing 失敗：%v", tr.Name, err)
			}
		case tr.State == TableStateExcluded:
			stats.TablesExcluded++
			t := db.OfficialTable{
				TableName: tr.Name, Kind: tr.Kind, Checksum: tr.Checksum,
				Version: res.Version, SkippedAt: now,
				State: db.OfficialStateExcluded, IndexRows: tr.IndexRows,
			}
			if err := retryBusy(func() error { return database.SetOfficialTableMeta(t) }); err != nil {
				logf("official：標記表 %s excluded 失敗：%v", tr.Name, err)
			}
		case tr.State == TableStateEmpty:
			stats.TablesEmpty++
			// 索引宣告 0 列：清空舊列（活動表 N→0 時不再留下過期資料），並記錄狀態。
			t := db.OfficialTable{
				TableName: tr.Name, Kind: tr.Kind, Rows: 0, Checksum: tr.Checksum,
				Version: res.Version, FetchedAt: now,
				State: db.OfficialStateEmpty, IndexRows: 0,
			}
			if err := retryBusy(func() error { return database.ReplaceOfficialTable(t, nil) }); err != nil {
				stats.TablesFailed++
				failedNames = append(failedNames, tr.Name)
				_ = retryBusy(func() error { return database.SetOfficialTableError(tr.Name, err.Error()) })
				if isRequiredTable(tr.Name) && requiredErr == nil {
					requiredErr = fmt.Errorf("必要表 %s 清空失敗: %w", tr.Name, err)
				}
			}
		case tr.Skipped:
			stats.TablesSkipped++
			t := db.OfficialTable{
				TableName: tr.Name, Kind: tr.Kind, Rows: tr.Rows, Checksum: tr.Checksum,
				Version: res.Version, SkippedAt: now,
				State: db.OfficialStateOK, IndexRows: tr.IndexRows,
			}
			if err := retryBusy(func() error { return database.TouchOfficialTable(t) }); err != nil {
				logf("official：更新表狀態 %s 失敗：%v", tr.Name, err)
				if isRequiredTable(tr.Name) && requiredErr == nil {
					requiredErr = err
				}
			}
		case tr.Changed:
			rows, err := parseDataPayload(tr.Payload)
			if err != nil {
				stats.TablesFailed++
				failedNames = append(failedNames, tr.Name)
				_ = retryBusy(func() error { return database.SetOfficialTableError(tr.Name, err.Error()) })
				if isRequiredTable(tr.Name) && requiredErr == nil {
					requiredErr = fmt.Errorf("必要表 %s 解析失敗: %w", tr.Name, err)
				}
				continue
			}
			dbRows := make([]db.OfficialRow, len(rows))
			for i, raw := range rows {
				dbRows[i] = db.OfficialRow{TableName: tr.Name, Idx: i, RowID: RowID(tr.Name, raw), Data: raw}
			}
			t := db.OfficialTable{
				TableName: tr.Name, Kind: tr.Kind, Rows: len(rows), Bytes: tr.Bytes,
				Checksum: tr.Checksum, SHA256: tr.SHA256, Version: res.Version, FetchedAt: now,
				State: db.OfficialStateOK, IndexRows: tr.IndexRows,
			}
			if err := retryBusy(func() error { return database.ReplaceOfficialTable(t, dbRows) }); err != nil {
				stats.TablesFailed++
				failedNames = append(failedNames, tr.Name)
				_ = retryBusy(func() error { return database.SetOfficialTableError(tr.Name, err.Error()) })
				if isRequiredTable(tr.Name) && requiredErr == nil {
					requiredErr = fmt.Errorf("必要表 %s 寫入失敗: %w", tr.Name, err)
				}
				continue
			}
			stats.TablesChanged++
			stats.Rows += len(rows)
			stats.Bytes += int64(tr.Bytes)
		default:
			// 下載後內容 sha 相同：只更新狀態。
			stats.TablesSkipped++
			t := db.OfficialTable{
				TableName: tr.Name, Kind: tr.Kind, Rows: tr.Rows, Bytes: tr.Bytes,
				Checksum: tr.Checksum, SHA256: tr.SHA256, Version: res.Version, FetchedAt: now,
				State: db.OfficialStateOK, IndexRows: tr.IndexRows,
			}
			if err := retryBusy(func() error { return database.TouchOfficialTable(t) }); err != nil {
				logf("official：更新表狀態 %s 失敗：%v", tr.Name, err)
				if isRequiredTable(tr.Name) && requiredErr == nil {
					requiredErr = err
				}
			}
		}
	}

	stats.Partial = stats.TablesFailed > 0
	if stats.TablesFailed > 0 {
		logf("official：%d 表失敗（保留舊資料）：%s", stats.TablesFailed, strings.Join(failedNames, "、"))
	}
	if stats.TablesMissing > 0 {
		logf("official：%d 表不在本次索引（標記 missing、保留舊資料；索引移除或版本切換後可能出現）", stats.TablesMissing)
	}
	status := "ok"
	lastErr := ""
	if stats.Partial {
		status = "partial"
		lastErr = fmt.Sprintf("%d 表失敗：%s", stats.TablesFailed, strings.Join(failedNames, "、"))
	}
	if requiredErr != nil {
		status = "failed"
		lastErr = requiredErr.Error()
	}

	// 只有完整匯入（必要表無誤、沒有任何表失敗、且非 --tables 除錯子集）才
	// 更新 version／version_key／index_sha256／asset_key_fp／imported_at。
	// partial／failed／子集時保留舊版本與舊 index_sha256，下一輪 Fetch 才會重新
	// 比對並只補抓失敗的表（否則 Unchanged 快路徑會讓失敗的表永遠不再重試；
	// 子集匯入也不得把完整索引指紋改成新值）。
	complete := requiredErr == nil && stats.TablesFailed == 0 && !res.Subset
	configs := [][2]string{
		{"source_url", res.IndexURL},
		{"fetched_at", now},
		{"import_status", status},
		{"last_error", lastErr},
	}
	if res.IndexTables > 0 {
		configs = append(configs, [2]string{"index_tables", strconv.Itoa(res.IndexTables)})
	}
	if complete {
		configs = append(configs,
			[2]string{"version", res.Version},
			[2]string{"version_key", res.VersionKey},
			[2]string{"index_sha256", res.IndexSHA256},
			[2]string{"asset_key_fp", res.AssetKeyFP},
			[2]string{"imported_at", now},
			[2]string{"last_error_at", ""},
		)
	} else if requiredErr != nil {
		configs = append(configs, [2]string{"last_error_at", now})
	} else {
		configs = append(configs, [2]string{"last_error_at", ""})
	}
	for _, kv := range configs {
		if kv[1] == "" && kv[0] != "last_error" && kv[0] != "last_error_at" {
			continue
		}
		if err := retryBusy(func() error { return database.SetOfficialConfig(kv[0], kv[1]) }); err != nil {
			if requiredErr != nil {
				return stats, fmt.Errorf("%w（另：寫入官方設定失敗：%v）", requiredErr, err)
			}
			return stats, err
		}
	}
	if requiredErr != nil {
		return stats, requiredErr
	}
	if complete && res.Version != "" {
		_ = database.SetMeta("official_version", res.Version)
		_ = database.SetMeta("official_imported_at", now)
	}
	return stats, nil
}
