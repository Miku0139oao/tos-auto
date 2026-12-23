package official

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// ErrNotConfigured 表示官方資料版本尚未設定（refresh 階段據此 skip，不算錯誤）。
var ErrNotConfigured = errors.New("官方資料版本尚未設定")

// ErrVersionMismatch 表示 loginConfigs 回應的版本與設定不同：依 Q9 決策只警示、
// 沿用既有資料、不自動改抓新版（需更新版本常數／env 後再執行）。
var ErrVersionMismatch = errors.New("官方資料遠端版本與設定不符")

// 必要表：缺少、0 列或列數與索引不符時，整次 Fetch 失敗（不做任何 DB 寫入）。
var requiredTables = []string{"monsters", "normalSkills", "teamSkills", "monsterEvolutionInfo"}

// Options 是官方資料抓取設定；零值可用。
type Options struct {
	Client     *http.Client // nil＝內建（Timeout 120s、UA、重試 2 次）
	Source     string
	Version    string
	VersionKey string
	AssetKey   string
	// StoredAssetKey 是 official_config.asset_key（自動抽取落庫值）：
	// AssetKey 為空且 env 未設定時的最後一層來源。
	StoredAssetKey string
	BundleID       string
	// LoginConfigsBase 覆寫 loginConfigs 基底 URL（測試用；空＝DefaultLoginConfigsBase）。
	LoginConfigsBase string
	OutDir           string
	Known            KnownState
	Force            bool
	// IncludeIOSPatch 預設 false：排除與 Android 重複的 patchInfo@ios；
	// patchInfo@android 仍會抓取（僅在 checksum 變更時下載），標記為 asset 類。
	IncludeIOSPatch bool
	// Tables 非空時只抓這些表（除錯用），且不套必要表檢查。
	Tables []string
	// FloorKey 是地板索引金鑰（旗標值）；空值時依 TOS_OFFICIAL_FLOOR_KEY →
	// official_config（floor_key）決定。地板腳本線不使用 gameAsset 金鑰。
	FloorKey string
	Delay    time.Duration
	Logf     func(format string, args ...any)
}

// KnownState 是上次成功匯入的指紋。
type KnownState struct {
	IndexSHA256 string
	Tables      map[string]Fingerprint
}

// Fingerprint 是單表增量指紋。
type Fingerprint struct {
	Checksum  int64
	SHA256    string
	Rows      int
	Kind      string
	State     string
	IndexRows int
}

// 表狀態（對應 db.OfficialTable.State）。
const (
	TableStateOK       = "ok"       // 索引有表且有資料（已下載或 checksum 未變）
	TableStateEmpty    = "empty"    // 索引宣告 rows=0（活動／條件式表未啟用）
	TableStateExcluded = "excluded" // 刻意不下載（預設的 patchInfo@ios）
	TableStateMissing  = "missing"  // 上次有、本次索引已無此表
)

// FetchResult 是一次抓取的結果；Fetch 全程零 DB 寫入。
type FetchResult struct {
	Version       string
	VersionKey    string
	VersionSource string // flag|env|db|default|url
	IndexURL      string
	IndexSHA256   string
	IndexTables   int // 索引中的表數（含空表與排除表）
	AssetKeyFP    string
	FetchedAt     time.Time
	Unchanged     bool
	OutDir        string
	// Subset 表示這是 --tables 除錯子集抓取（只得一張／部分表）：Import 不得
	// 改寫完整索引的 version／index_sha256 等指紋。
	Subset bool
	Tables []TableResult
}

// TableResult 是單表的抓取結果。Payload 只在 Changed 時保留（解密後明文）。
type TableResult struct {
	Name      string
	Kind      string // table|asset
	State     string // ok|empty|excluded|missing
	Rows      int
	IndexRows int // 索引宣告的 rows
	Bytes     int
	SHA256    string
	Checksum  int64
	SourceURL string
	Changed   bool
	Skipped   bool
	Err       error
	Payload   []byte
}

func (t TableResult) String() string {
	switch {
	case t.State == TableStateMissing:
		return t.Name + ": 索引已無此表（保留舊資料，標記 missing）"
	case t.State == TableStateExcluded:
		return fmt.Sprintf("%s: 已排除（索引 %d 列，未下載）", t.Name, t.IndexRows)
	case t.State == TableStateEmpty:
		return t.Name + ": 空表（索引 rows=0）"
	case t.Skipped:
		return t.Name + ": 未變（checksum 相同）"
	case t.Err != nil:
		return t.Name + ": 失敗 " + t.Err.Error()
	case t.Changed:
		return fmt.Sprintf("%s: %d 列 / %d bytes（已變更）", t.Name, t.Rows, t.Bytes)
	default:
		return fmt.Sprintf("%s: %d 列（內容相同）", t.Name, t.Rows)
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func tableKind(name string) string {
	if IsAssetTable(name) {
		return "asset"
	}
	return "table"
}

// parseDataPayload 取出 {"data":[...]} 的每一列原文：
// 字串列還原字串內容，物件列保留 JSON 原文（供 official_assets 直接保存）。
func parseDataPayload(payload []byte) ([]string, error) {
	var doc struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(payload, &doc); err != nil {
		return nil, fmt.Errorf("解析官方 JSON: %w", err)
	}
	out := make([]string, len(doc.Data))
	for i, raw := range doc.Data {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) > 0 && trimmed[0] == '"' {
			var s string
			if err := json.Unmarshal(trimmed, &s); err != nil {
				return nil, fmt.Errorf("解析第 %d 列字串: %w", i, err)
			}
			out[i] = s
			continue
		}
		out[i] = string(trimmed)
	}
	return out, nil
}

// ParseDataPayload 是 parseDataPayload 的公開入口：把解密後的官方表 JSON
// （{"data":[...]}）拆成每一列原文，供需要自行下載官方表（例如 patchInfo@android）的套件共用。
func ParseDataPayload(payload []byte) ([]string, error) {
	return parseDataPayload(payload)
}

// knownComplete 表示上次匯入的指紋足以安全走「無變更」快路徑。
func knownComplete(known KnownState) bool {
	for _, name := range requiredTables {
		if fp, ok := known.Tables[name]; !ok || fp.SHA256 == "" {
			return false
		}
	}
	return true
}

// knownCompleteForFetch 回報 known 是否足以走無變更快路徑：必要表齊全；
// 若本次要求 IncludeIOSPatch，索引中的 patchInfo@ios（非空表）也必須已匯入成功。
func knownCompleteForFetch(known KnownState, index *Index, includeIOSPatch bool) bool {
	if !knownComplete(known) {
		return false
	}
	if !includeIOSPatch {
		return true
	}
	for _, e := range index.Entries {
		if e.Name != "patchInfo@ios" {
			continue
		}
		if e.Rows == 0 {
			return true
		}
		fp, ok := known.Tables[e.Name]
		if !ok || fp.SHA256 == "" {
			return false
		}
		switch fp.State {
		case TableStateExcluded, TableStateMissing, "failed":
			return false
		}
		return true
	}
	return true // 索引沒有 patchInfo@ios：無需下載
}

// Fetch 兩段式抓取：loginConfigs／索引→逐表下載／解密／驗證；全部完成才回傳結果。
// 整個過程不做任何 DB 寫入；必要表失敗時回傳 error，既有官方資料不受影響。
func Fetch(ctx context.Context, opts Options) (*FetchResult, error) {
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	source := resolveSource(opts.Source)

	// 本機快照目錄（離線匯入）。子集／--all 不可被無變更快路徑短路。
	if source != "" {
		if fi, err := os.Stat(source); err == nil && fi.IsDir() {
			force := opts.Force || len(opts.Tables) > 0 || opts.IncludeIOSPatch
			res, err := LoadSnapshot(source, opts.Known, force)
			if err != nil {
				return nil, err
			}
			subset := map[string]bool{}
			for _, name := range opts.Tables {
				name = strings.TrimSpace(name)
				if name == "" {
					continue
				}
				if !assetNameRe.MatchString(name) {
					return nil, fmt.Errorf("非法表名 %q", name)
				}
				subset[name] = true
			}
			if len(subset) > 0 {
				kept := res.Tables[:0]
				for _, tr := range res.Tables {
					if subset[tr.Name] {
						kept = append(kept, tr)
					}
				}
				res.Tables = kept
				res.Subset = true
			}
			return res, nil
		}
	}

	key, _, err := resolveAssetKey(opts.AssetKey, opts.StoredAssetKey)
	if err != nil {
		return nil, err
	}
	version, versionKey, versionSource := ResolveVersion(opts.Version, opts.VersionKey, VersionRecord{}, true)
	if version == "" || versionKey == "" {
		return nil, ErrNotConfigured
	}

	client := NewClient(opts)
	res := &FetchResult{
		Version:       version,
		VersionKey:    versionKey,
		VersionSource: versionSource,
		AssetKeyFP:    assetKeyFingerprint(key),
		FetchedAt:     time.Now().UTC(),
	}

	var index *Index
	var indexURL string
	if source != "" {
		body, err := client.get(ctx, source, maxIndexBytes)
		if err != nil {
			return nil, fmt.Errorf("抓取官方來源 %s: %w", source, err)
		}
		if lc, lerr := parseLoginConfigs(body); lerr == nil {
			// 來源是 loginConfigs：版本必須與設定一致，不自動升級（Q9）。
			if lc.ID != "" && version != "" && lc.ID != version {
				return nil, fmt.Errorf("%w：遠端 %q、設定 %q（沿用既有資料；請更新 TOS_OFFICIAL_VERSION／常數後再抓）",
					ErrVersionMismatch, lc.ID, version)
			}
			indexURL = lc.GameAssetURL
			index, err = client.FetchIndex(ctx, indexURL)
			if err != nil {
				return nil, err
			}
		} else {
			index, err = parseIndex(body, sha256Hex(body))
			if err != nil {
				return nil, err
			}
			indexURL = source
			if len(index.Entries) > 0 {
				if v, k := inferVersionFromURL(index.Entries[0].URL); v != "" {
					res.Version, res.VersionKey, res.VersionSource = v, k, "url"
				}
			}
		}
	} else {
		lc, err := client.FetchLoginConfigs(ctx, version, versionKey)
		if err != nil {
			return nil, err
		}
		if lc.ID != "" && lc.ID != version {
			return nil, fmt.Errorf("%w：遠端 %q、設定 %q（沿用既有資料；請更新 TOS_OFFICIAL_VERSION／常數後再抓）",
				ErrVersionMismatch, lc.ID, version)
		}
		indexURL = lc.GameAssetURL
		index, err = client.FetchIndex(ctx, indexURL)
		if err != nil {
			return nil, err
		}
	}
	res.IndexURL = indexURL
	res.IndexSHA256 = index.SHA256
	res.IndexTables = len(index.Entries)

	// 表子集（除錯）：非空時不套必要表檢查。
	subset := map[string]bool{}
	for _, name := range opts.Tables {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !assetNameRe.MatchString(name) {
			return nil, fmt.Errorf("非法表名 %q", name)
		}
		subset[name] = true
	}
	res.Subset = len(subset) > 0

	// 全域無變更快路徑：索引相同且上次匯入完整時，只請求 loginConfigs＋索引。
	// 子集（--tables）與 IncludeIOSPatch 不能在此短路：否則除錯子集或 --all
	// 會被當成「無變更」而一表都不抓（除非同時 --force）。
	if !opts.Force && len(subset) == 0 && opts.Known.IndexSHA256 != "" &&
		opts.Known.IndexSHA256 == index.SHA256 &&
		knownCompleteForFetch(opts.Known, index, opts.IncludeIOSPatch) {
		res.Unchanged = true
		return res, nil
	}

	isRequired := func(name string) bool {
		if len(subset) > 0 {
			return false
		}
		for _, r := range requiredTables {
			if r == name {
				return true
			}
		}
		return false
	}
	included := func(name string) bool {
		if len(subset) > 0 {
			return subset[name]
		}
		if name == "patchInfo@ios" && !opts.IncludeIOSPatch {
			return false
		}
		return true
	}

	// 必要表必須存在且有資料。
	if len(subset) == 0 {
		present := make(map[string]IndexEntry, len(index.Entries))
		for _, e := range index.Entries {
			present[e.Name] = e
		}
		var missing []string
		for _, name := range requiredTables {
			e, ok := present[name]
			if !ok {
				missing = append(missing, name+"（索引缺少）")
				continue
			}
			if e.Rows == 0 {
				missing = append(missing, name+"（索引 0 列）")
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("必要官方表不可用：%s", strings.Join(missing, "、"))
		}
	}

	var requiredErrs []string
	var tables []TableResult
	for _, e := range index.Entries {
		if !included(e.Name) {
			if len(subset) == 0 {
				// 讓「刻意排除」在 list／status／快照中可見（patchInfo@ios）。
				tables = append(tables, TableResult{
					Name: e.Name, Kind: tableKind(e.Name), State: TableStateExcluded,
					IndexRows: e.Rows, Checksum: e.Checksum, SourceURL: e.URL,
				})
			}
			continue
		}
		if e.Rows == 0 {
			// 空表不下載（size 16 bytes 的 {"data":[]}）；記入狀態，讓 status 看得到 225 表中的 74 張空表。
			tr := TableResult{
				Name: e.Name, Kind: tableKind(e.Name), State: TableStateEmpty,
				IndexRows: 0, Checksum: e.Checksum, SourceURL: e.URL,
			}
			if fp, ok := opts.Known.Tables[e.Name]; !ok || fp.Checksum != e.Checksum || fp.Rows != 0 || (fp.State != "" && fp.State != TableStateEmpty) {
				tr.Changed = true
			}
			tables = append(tables, tr)
			continue
		}
		requiredTable := isRequired(e.Name)
		tr := TableResult{
			Name:      e.Name,
			Kind:      tableKind(e.Name),
			State:     TableStateOK,
			Rows:      e.Rows,
			IndexRows: e.Rows,
			Checksum:  e.Checksum,
			SourceURL: e.URL,
		}
		fail := func(err error) {
			if requiredTable {
				requiredErrs = append(requiredErrs, e.Name+": "+err.Error())
				return
			}
			tr.Err = err
			logf("official：表 %s 失敗：%v（保留舊資料）", e.Name, err)
			tables = append(tables, tr)
		}

		if fp, ok := opts.Known.Tables[e.Name]; ok && !opts.Force && !res.Subset && fp.SHA256 != "" && fp.Checksum == e.Checksum {
			tr.Skipped = true
			tables = append(tables, tr)
			continue
		}
		payload, err := client.FetchTable(ctx, key, e)
		if err != nil {
			fail(err)
			continue
		}
		rows, err := parseDataPayload(payload)
		if err != nil {
			fail(err)
			continue
		}
		if len(rows) == 0 {
			fail(fmt.Errorf("解密後 0 筆（期望 %d 列）", e.Rows))
			continue
		}
		tr.Rows = len(rows)
		tr.Bytes = len(payload)
		tr.SHA256 = sha256Hex(payload)
		if requiredTable && len(rows) != e.Rows {
			fail(fmt.Errorf("列數 %d != 索引 rows %d", len(rows), e.Rows))
			continue
		}
		if len(rows) != e.Rows {
			logf("official：表 %s 列數 %d != 索引 rows %d（非必要表，仍採用實際內容）", e.Name, len(rows), e.Rows)
		}
		if fp, ok := opts.Known.Tables[e.Name]; ok && !opts.Force && !res.Subset && fp.SHA256 == tr.SHA256 {
			tr.Changed = false
		} else {
			tr.Changed = true
			tr.Payload = payload
		}
		tables = append(tables, tr)
		if err := sleepCtx(ctx, client.delay); err != nil {
			return nil, err
		}
	}
	if len(requiredErrs) > 0 {
		return nil, fmt.Errorf("必要官方表失敗：%s", strings.Join(requiredErrs, "；"))
	}
	// 上次匯入過、但本次索引已不存在的表：保留資料並標記 missing（不再靜默殘留）。
	if len(subset) == 0 {
		present := make(map[string]bool, len(tables))
		for _, tr := range tables {
			present[tr.Name] = true
		}
		var missing []string
		for name := range opts.Known.Tables {
			if !present[name] {
				missing = append(missing, name)
			}
		}
		sort.Strings(missing)
		for _, name := range missing {
			fp := opts.Known.Tables[name]
			tables = append(tables, TableResult{
				Name: name, Kind: fp.Kind, State: TableStateMissing,
				Rows: fp.Rows, Checksum: fp.Checksum, SHA256: fp.SHA256,
			})
		}
	}
	res.Tables = tables
	if opts.OutDir != "" {
		if err := WriteSnapshot(opts.OutDir, res); err != nil {
			return nil, err
		}
		res.OutDir = opts.OutDir
	}
	return res, nil
}
