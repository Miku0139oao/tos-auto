package official

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// testCDN 是合成的官方 CDN：loginConfigs → 索引 → 加密表。
type testCDN struct {
	srv              *httptest.Server
	key              []byte
	assetKey         string
	loginID          string
	indexSHA         string
	loginHits        atomic.Int32
	indexHits        atomic.Int32
	tableHits        atomic.Int32
	perTable         map[string]*atomic.Int32
	failTable        map[string]bool
	checksumOverride map[string]int64
}

func newTestCDN(t *testing.T, tables map[string]string, rowsOverride map[string]int) *testCDN {
	t.Helper()
	key := testKey()
	c := &testCDN{key: key, assetKey: encodeGameAssetKey(key), loginID: "test-1.0",
		perTable: map[string]*atomic.Int32{}, failTable: map[string]bool{},
		checksumOverride: map[string]int64{}}
	// 索引在啟動前一次建好（map 迭代順序不定，必須固定才能測 Unchanged）。
	names := make([]string, 0, len(tables))
	for name := range tables {
		names = append(names, name)
	}
	sort.Strings(names)
	type entry struct {
		Name     string `json:"name"`
		URL      string `json:"url"`
		Size     int64  `json:"size"`
		Checksum int64  `json:"checksum"`
		Rows     int    `json:"rows"`
	}
	var srv *httptest.Server
	indexEntries := make([]entry, 0, len(names))
	for _, name := range names {
		plain := []byte(tables[name])
		ciphertext, err := chachaXOR(key, nonceForCipherLen(len(plain)), plain)
		if err != nil {
			t.Fatalf("加密 %s: %v", name, err)
		}
		body := base64.StdEncoding.EncodeToString(ciphertext)
		rows := len(mustRows(t, tables[name]))
		if n, ok := rowsOverride[name]; ok {
			rows = n
		}
		sum := int64(crc32.ChecksumIEEE([]byte(body)))
		indexEntries = append(indexEntries, entry{
			Name:     name,
			Size:     int64(len(body)),
			Checksum: sum, Rows: rows,
		})
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login":
			c.loginHits.Add(1)
			fmt.Fprintf(w, `{"id":%q,"gameAssetUrl":%q}`, c.loginID, srv.URL+"/index.json")
		case r.URL.Path == "/index.json":
			c.indexHits.Add(1)
			entries := make([]entry, len(indexEntries))
			copy(entries, indexEntries)
			for i := range entries {
				entries[i].URL = srv.URL + "/table/" + entries[i].Name
				if n, ok := c.checksumOverride[entries[i].Name]; ok {
					entries[i].Checksum = n
				}
			}
			body, _ := json.Marshal(map[string]any{"data": entries})
			w.Write(body)
		case strings.HasPrefix(r.URL.Path, "/table/"):
			name := strings.TrimPrefix(r.URL.Path, "/table/")
			ctr := c.perTable[name]
			if ctr == nil {
				ctr = &atomic.Int32{}
				c.perTable[name] = ctr
			}
			ctr.Add(1)
			c.tableHits.Add(1)
			payload, ok := tables[name]
			if !ok || c.failTable[name] {
				http.NotFound(w, r)
				return
			}
			plain := []byte(payload)
			ciphertext, _ := chachaXOR(key, nonceForCipherLen(len(plain)), plain)
			fmt.Fprint(w, base64.StdEncoding.EncodeToString(ciphertext))
		default:
			http.NotFound(w, r)
		}
	}))
	c.srv = srv
	t.Cleanup(srv.Close)
	return c
}

func mustRows(t *testing.T, payload string) []string {
	t.Helper()
	rows, err := parseDataPayload([]byte(payload))
	if err != nil {
		t.Fatalf("合成 payload: %v", err)
	}
	return rows
}

func syntheticTables() map[string]string {
	return map[string]string{
		"monsters":             `{"data":["` + monsterRow85() + `"]}`,
		"normalSkills":         `{"data":["80|5|14|10|0|0|0"]}`,
		"teamSkills":           `{"data":["1|2|1|1|1.00"]}`,
		"monsterEvolutionInfo": `{"data":[{"monsterId":1,"targetMonsterId":2}]}`,
		"extraTable":           `{"data":["a|b","c|d"]}`,
	}
}

func fetchOpts(c *testCDN, outDir string, known KnownState) Options {
	return Options{
		Source:     c.srv.URL + "/login",
		Version:    c.loginID,
		VersionKey: "vk-test",
		AssetKey:   c.assetKey,
		Client:     c.srv.Client(),
		OutDir:     outDir,
		Known:      known,
		Delay:      time.Millisecond,
		Logf:       func(string, ...any) {},
	}
}

func TestFetchVersionMismatch(t *testing.T) {
	c := newTestCDN(t, syntheticTables(), nil)
	opts := fetchOpts(c, "", KnownState{})
	opts.Version = "2025.100" // 與 loginConfigs 回應的 test-1.0 不同
	res, err := Fetch(context.Background(), opts)
	if !errors.Is(err, ErrVersionMismatch) {
		t.Fatalf("want ErrVersionMismatch, got %v（res=%+v）", err, res)
	}
	if c.tableHits.Load() != 0 {
		t.Fatal("版本不符時不應下載任何表")
	}
}

func TestFetchFullFlowAndImport(t *testing.T) {
	c := newTestCDN(t, syntheticTables(), nil)
	dir := t.TempDir()
	outDir := filepath.Join(dir, "snapshot")
	res, err := Fetch(context.Background(), fetchOpts(c, outDir, KnownState{}))
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.Version != "test-1.0" {
		t.Fatalf("Version = %q，want loginConfigs 的 id", res.Version)
	}
	if res.Unchanged {
		t.Fatal("首次抓取不應 Unchanged")
	}
	if len(res.Tables) != 5 {
		t.Fatalf("Tables = %d，want 5", len(res.Tables))
	}
	changed := 0
	for _, tr := range res.Tables {
		if tr.Err != nil {
			t.Fatalf("表 %s 失敗: %v", tr.Name, tr.Err)
		}
		if tr.Changed {
			changed++
		}
	}
	if changed != 5 {
		t.Fatalf("changed = %d，want 5", changed)
	}
	if res.IndexSHA256 == "" {
		t.Fatal("IndexSHA256 不可為空")
	}
	// 快照 round-trip。
	snap, err := LoadSnapshot(outDir, KnownState{}, false)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	if len(snap.Tables) != 5 {
		t.Fatalf("快照表數 = %d，want 5", len(snap.Tables))
	}
	if _, err := os.Stat(filepath.Join(outDir, "manifest.json")); err != nil {
		t.Fatalf("manifest.json 未寫出: %v", err)
	}

	// 匯入。
	database, err := db.Open(filepath.Join(dir, "tos.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	stats, err := Import(context.Background(), database, res, nil)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if stats.TablesChanged != 5 || stats.Rows != 1+1+1+1+2 || stats.Partial {
		t.Fatalf("ImportStats = %+v", stats)
	}
	tables, err := database.OfficialTables()
	if err != nil || len(tables) != 5 {
		t.Fatalf("official_tables = %d（err=%v），want 5", len(tables), err)
	}
	var assets int
	if err := database.SQL().QueryRow(`SELECT COUNT(*) FROM official_assets`).Scan(&assets); err != nil || assets != 6 {
		t.Fatalf("official_assets = %d（err=%v），want 6", assets, err)
	}
	if v, ok, _ := database.GetOfficialConfig("version"); !ok || v != "test-1.0" {
		t.Fatalf("config.version = %q ok=%v", v, ok)
	}
	if v, ok, _ := database.GetOfficialConfig("import_status"); !ok || v != "ok" {
		t.Fatalf("import_status = %q ok=%v", v, ok)
	}
	if v, ok, _ := database.GetMeta("official_version"); !ok || v != "test-1.0" {
		t.Fatalf("meta.official_version = %q ok=%v", v, ok)
	}
	// row_id 抽取（monsters 第一欄、物件表 monsterId）。
	var rowID int64
	if err := database.SQL().QueryRow(`SELECT row_id FROM official_assets WHERE table_name='monsters'`).Scan(&rowID); err != nil || rowID != 1 {
		t.Fatalf("monsters row_id = %d（err=%v）", rowID, err)
	}
	if err := database.SQL().QueryRow(`SELECT row_id FROM official_assets WHERE table_name='monsterEvolutionInfo'`).Scan(&rowID); err != nil || rowID != 1 {
		t.Fatalf("evolution row_id = %d（err=%v）", rowID, err)
	}

	// 第二次抓取：索引未變 → Unchanged，且不再下載任何表。
	before := c.tableHits.Load()
	known := KnownFromDB(database)
	res2, err := Fetch(context.Background(), fetchOpts(c, "", known))
	if err != nil {
		t.Fatalf("第二次 Fetch: %v", err)
	}
	if !res2.Unchanged {
		t.Fatal("索引未變應 Unchanged")
	}
	if c.tableHits.Load() != before {
		t.Fatalf("Unchanged 時仍下載了表（%d → %d）", before, c.tableHits.Load())
	}
	stats2, err := Import(context.Background(), database, res2, nil)
	if err != nil || stats2.Rows != 0 {
		t.Fatalf("Unchanged Import = %+v（err=%v）", stats2, err)
	}
	// imported_at 不應被 Unchanged 更新。
	var importedAt string
	if v, ok, _ := database.GetOfficialConfig("imported_at"); !ok || v == "" {
		t.Fatal("imported_at 不應消失")
	} else {
		importedAt = v
	}
	// Unchanged 的第二次 Import 也不應更新 imported_at。
	if _, err := Import(context.Background(), database, res2, nil); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := database.GetOfficialConfig("imported_at"); v != importedAt {
		t.Fatalf("Unchanged 不應更新 imported_at（%q → %q）", importedAt, v)
	}
}

func TestFetchChecksumSkip(t *testing.T) {
	c := newTestCDN(t, syntheticTables(), nil)
	// 先取得索引與 checksum。
	first, err := Fetch(context.Background(), fetchOpts(c, "", KnownState{}))
	if err != nil {
		t.Fatal(err)
	}
	known := KnownState{Tables: map[string]Fingerprint{}}
	for _, tr := range first.Tables {
		known.Tables[tr.Name] = Fingerprint{Checksum: tr.Checksum, SHA256: tr.SHA256}
	}
	before := c.tableHits.Load()
	res, err := Fetch(context.Background(), fetchOpts(c, "", known))
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range res.Tables {
		if !tr.Skipped {
			t.Errorf("表 %s 應 Skipped", tr.Name)
		}
	}
	if c.tableHits.Load() != before {
		t.Fatal("checksum 未變時不應下載表")
	}
}

func TestFetchShaSame(t *testing.T) {
	c := newTestCDN(t, syntheticTables(), nil)
	first, err := Fetch(context.Background(), fetchOpts(c, "", KnownState{}))
	if err != nil {
		t.Fatal(err)
	}
	known := KnownState{Tables: map[string]Fingerprint{}}
	for _, tr := range first.Tables {
		// 故意讓 checksum 不同（強制下載），但 sha 相同（內容未變）。
		known.Tables[tr.Name] = Fingerprint{Checksum: tr.Checksum - 1, SHA256: tr.SHA256}
	}
	res, err := Fetch(context.Background(), fetchOpts(c, "", known))
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range res.Tables {
		if tr.Skipped {
			t.Errorf("表 %s 不應 Skipped（checksum 不同）", tr.Name)
		}
		if tr.Changed {
			t.Errorf("表 %s sha 相同應 Changed=false", tr.Name)
		}
		if tr.Payload != nil {
			t.Errorf("表 %s 未變不應保留 payload", tr.Name)
		}
	}
}

func TestFetchRequiredMissing(t *testing.T) {
	tables := syntheticTables()
	delete(tables, "teamSkills")
	c := newTestCDN(t, tables, nil)
	_, err := Fetch(context.Background(), fetchOpts(c, "", KnownState{}))
	if err == nil || !strings.Contains(err.Error(), "teamSkills") {
		t.Fatalf("缺少必要表應回錯並列出表名，got %v", err)
	}
}

func TestFetchRequiredRowMismatch(t *testing.T) {
	c := newTestCDN(t, syntheticTables(), map[string]int{"monsters": 9})
	_, err := Fetch(context.Background(), fetchOpts(c, "", KnownState{}))
	if err == nil || !strings.Contains(err.Error(), "monsters") {
		t.Fatalf("必要表列數不符應回錯，got %v", err)
	}
}

func TestFetchNonRequiredFailure(t *testing.T) {
	c := newTestCDN(t, syntheticTables(), nil)
	c.failTable["extraTable"] = true
	res, err := Fetch(context.Background(), fetchOpts(c, "", KnownState{}))
	if err != nil {
		t.Fatalf("非必要表失敗不應讓 Fetch 失敗: %v", err)
	}
	var failed int
	for _, tr := range res.Tables {
		if tr.Err != nil {
			failed++
			if tr.Name != "extraTable" {
				t.Fatalf("不應有非預期失敗：%+v", tr)
			}
		}
	}
	if failed != 1 {
		t.Fatalf("failed = %d，want 1", failed)
	}
}

func TestParseIndexValidation(t *testing.T) {
	if _, err := parseIndex([]byte(`{"data":[]}`), "x"); err == nil {
		t.Fatal("空索引應回錯")
	}
	bad := `{"data":[{"name":"a b","url":"https://x/1"}]}`
	if _, err := parseIndex([]byte(bad), "x"); err == nil {
		t.Fatal("非法表名應回錯")
	}
	dup := `{"data":[{"name":"a","url":"https://x/1"},{"name":"a","url":"https://x/2"}]}`
	if _, err := parseIndex([]byte(dup), "x"); err == nil || !strings.Contains(err.Error(), "重複") {
		t.Fatalf("重複表名應回錯，got %v", err)
	}
	badURL := `{"data":[{"name":"a","url":"file:///etc/passwd"}]}`
	if _, err := parseIndex([]byte(badURL), "x"); err == nil {
		t.Fatal("非 http(s) URL 應回錯")
	}
}

func TestLoadSnapshotTampered(t *testing.T) {
	c := newTestCDN(t, syntheticTables(), nil)
	dir := t.TempDir()
	if _, err := Fetch(context.Background(), fetchOpts(c, dir, KnownState{})); err != nil {
		t.Fatal(err)
	}
	// 改動快照檔內容 → SHA-256 不符。
	path := filepath.Join(dir, "monsters.json")
	if err := os.WriteFile(path, []byte(`{"data":["tampered"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(dir, KnownState{}, false); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("快照被竄改應回錯，got %v", err)
	}
}

// 空表、排除表與索引已無的表都必須留下狀態（不再靜默消失），且空表／排除表不下載。
func TestFetchRecordsEmptyExcludedMissing(t *testing.T) {
	tables := syntheticTables()
	tables["emptyTable"] = `{"data":[]}`
	tables["patchInfo@ios"] = `{"data":["ios|1"]}`
	c := newTestCDN(t, tables, nil)
	dir := t.TempDir()
	known := KnownState{Tables: map[string]Fingerprint{
		"goneTable": {Checksum: 7, SHA256: "old", Rows: 3, Kind: "table"},
	}}
	res, err := Fetch(context.Background(), fetchOpts(c, dir, known))
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	byName := map[string]TableResult{}
	for _, tr := range res.Tables {
		byName[tr.Name] = tr
	}
	if tr := byName["emptyTable"]; tr.State != TableStateEmpty || tr.IndexRows != 0 || tr.Changed != true {
		t.Fatalf("emptyTable = %+v", tr)
	}
	if tr := byName["patchInfo@ios"]; tr.State != TableStateExcluded || tr.IndexRows != 1 {
		t.Fatalf("patchInfo@ios = %+v", tr)
	}
	if tr := byName["goneTable"]; tr.State != TableStateMissing || tr.Rows != 3 {
		t.Fatalf("goneTable = %+v", tr)
	}
	if hits := c.perTable["emptyTable"]; hits != nil && hits.Load() != 0 {
		t.Fatal("空表不應下載")
	}
	if hits := c.perTable["patchInfo@ios"]; hits != nil && hits.Load() != 0 {
		t.Fatal("排除表不應下載")
	}
	if c.tableHits.Load() != 5 { // 必要 4 表＋extraTable
		t.Fatalf("下載表數 = %d，want 5", c.tableHits.Load())
	}
	if res.IndexTables != len(tables) {
		t.Fatalf("IndexTables = %d，want %d", res.IndexTables, len(tables))
	}

	// 快照 round-trip：狀態必須保留，空表／排除表不需要檔案。
	snap, err := LoadSnapshot(dir, KnownState{}, false)
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	snapStates := map[string]string{}
	for _, tr := range snap.Tables {
		snapStates[tr.Name] = tr.State
	}
	if snapStates["emptyTable"] != TableStateEmpty || snapStates["patchInfo@ios"] != TableStateExcluded || snapStates["goneTable"] != TableStateMissing {
		t.Fatalf("快照狀態 = %+v", snapStates)
	}
}

// 索引 checksum 與下載原文 CRC32 不符時：必要表讓整次抓取失敗，非必要表只讓該表失敗。
func TestFetchChecksumMismatch(t *testing.T) {
	c := newTestCDN(t, syntheticTables(), nil)
	c.checksumOverride["monsters"] = 12345
	if _, err := Fetch(context.Background(), fetchOpts(c, "", KnownState{})); err == nil || !strings.Contains(err.Error(), "checksum 不符") {
		t.Fatalf("必要表 checksum 不符應回錯，got %v", err)
	}

	c2 := newTestCDN(t, syntheticTables(), nil)
	c2.checksumOverride["extraTable"] = 12345
	res, err := Fetch(context.Background(), fetchOpts(c2, "", KnownState{}))
	if err != nil {
		t.Fatalf("非必要表 checksum 不符不應讓整次抓取失敗: %v", err)
	}
	var failed int
	for _, tr := range res.Tables {
		if tr.Err != nil {
			failed++
			if tr.Name != "extraTable" || !strings.Contains(tr.Err.Error(), "checksum 不符") {
				t.Fatalf("非預期失敗：%+v", tr)
			}
		}
	}
	if failed != 1 {
		t.Fatalf("failed = %d，want 1", failed)
	}
}

// 非必要表索引列數不符時仍採用實際內容（只提示），不讓整輪失敗。
func TestFetchNonRequiredRowMismatchAdoptsActual(t *testing.T) {
	c := newTestCDN(t, syntheticTables(), map[string]int{"extraTable": 9})
	res, err := Fetch(context.Background(), fetchOpts(c, "", KnownState{}))
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	var found bool
	for _, tr := range res.Tables {
		if tr.Name != "extraTable" {
			continue
		}
		found = true
		if tr.Err != nil {
			t.Fatalf("非必要表列數不符不應失敗：%v", tr.Err)
		}
		if tr.Rows != 2 || tr.IndexRows != 9 || tr.State != TableStateOK {
			t.Fatalf("extraTable = %+v，want 實際 2 列、索引 9 列", tr)
		}
	}
	if !found {
		t.Fatal("找不到 extraTable 結果")
	}
}
