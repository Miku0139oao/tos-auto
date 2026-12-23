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
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// F51：partial／必要表失敗／子集匯入都不得改寫 version 與 index_sha256 等指紋。
func TestImportFailureKeepsConfigFingerprint(t *testing.T) {
	seed := func(t *testing.T) *db.DB {
		d := openTestDB(t)
		for k, v := range map[string]string{
			"version": "v-old", "version_key": "vk-old", "index_sha256": "idx-old",
			"asset_key_fp": "fp-old", "imported_at": "t-old",
		} {
			if err := d.SetOfficialConfig(k, v); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	checkOld := func(t *testing.T, d *db.DB, wantStatus string) {
		t.Helper()
		for k, want := range map[string]string{
			"version": "v-old", "version_key": "vk-old", "index_sha256": "idx-old",
			"asset_key_fp": "fp-old", "imported_at": "t-old",
		} {
			if got, _, _ := d.GetOfficialConfig(k); got != want {
				t.Errorf("official_config.%s = %q，want 保留 %q", k, got, want)
			}
		}
		if got, _, _ := d.GetOfficialConfig("import_status"); got != wantStatus {
			t.Errorf("import_status = %q，want %q", got, wantStatus)
		}
	}

	// 非必要表失敗（partial）。
	t.Run("partial", func(t *testing.T) {
		d := seed(t)
		res := &FetchResult{
			Version: "v-new", VersionKey: "vk-new", IndexSHA256: "idx-new", AssetKeyFP: "fp-new",
			Tables: []TableResult{
				changedTable("normalSkills", `{"data":["80|5|14|10|0|0|0"]}`),
				{Name: "extraTable", Kind: "table", Checksum: 2, Err: errors.New("下載失敗")},
			},
		}
		stats, err := Import(context.Background(), d, res, nil)
		if err != nil {
			t.Fatalf("partial 不應回錯：%v", err)
		}
		if !stats.Partial {
			t.Fatalf("stats = %+v", stats)
		}
		checkOld(t, d, "partial")
	})

	// 必要表失敗（failed）。
	t.Run("required", func(t *testing.T) {
		d := seed(t)
		res := &FetchResult{
			Version: "v-new", VersionKey: "vk-new", IndexSHA256: "idx-new", AssetKeyFP: "fp-new",
			Tables: []TableResult{
				{Name: "monsters", Kind: "table", Checksum: 2, Err: errors.New("壞資料")},
			},
		}
		if _, err := Import(context.Background(), d, res, nil); err == nil {
			t.Fatal("必要表失敗應回錯")
		}
		checkOld(t, d, "failed")
		if _, ok, _ := d.GetMeta("official_imported_at"); ok {
			t.Fatal("失敗時不應寫入 meta.official_imported_at")
		}
	})

	// --tables 子集匯入。
	t.Run("subset", func(t *testing.T) {
		d := seed(t)
		res := &FetchResult{
			Version: "v-new", VersionKey: "vk-new", IndexSHA256: "idx-new", AssetKeyFP: "fp-new",
			Subset: true,
			Tables: []TableResult{changedTable("normalSkills", `{"data":["80|5|14|10|0|0|0"]}`)},
		}
		if _, err := Import(context.Background(), d, res, nil); err != nil {
			t.Fatalf("子集匯入: %v", err)
		}
		checkOld(t, d, "ok")
		if v, ok, _ := d.GetMeta("official_version"); ok && v == "v-new" {
			t.Fatal("子集匯入不應更新 meta.official_version")
		}
	})
}

// F55：索引未變時，--tables 子集與 --all（IncludeIOSPatch）不得被無變更快路徑吃掉。
func TestFetchSubsetBypassesUnchanged(t *testing.T) {
	c := newTestCDN(t, syntheticTables(), nil)
	first, err := Fetch(context.Background(), fetchOpts(c, "", KnownState{}))
	if err != nil {
		t.Fatalf("首次 Fetch: %v", err)
	}
	known := KnownState{IndexSHA256: first.IndexSHA256, Tables: map[string]Fingerprint{}}
	for _, tr := range first.Tables {
		known.Tables[tr.Name] = Fingerprint{Checksum: tr.Checksum, SHA256: tr.SHA256, Rows: tr.Rows}
	}
	before := c.tableHits.Load()
	opts := fetchOpts(c, "", known)
	opts.Tables = []string{"monsters"}
	res, err := Fetch(context.Background(), opts)
	if err != nil {
		t.Fatalf("子集 Fetch: %v", err)
	}
	if res.Unchanged {
		t.Fatal("--tables 子集不應被無變更快路徑短路")
	}
	if !res.Subset || len(res.Tables) != 1 || res.Tables[0].Name != "monsters" || !res.Tables[0].Changed {
		t.Fatalf("子集結果 = %+v subset=%v", res.Tables, res.Subset)
	}
	if c.tableHits.Load() <= before {
		t.Fatal("--tables 子集應實際下載指定的表")
	}
}

func TestFetchIncludeIOSPatchBypassesExcluded(t *testing.T) {
	tables := syntheticTables()
	tables["patchInfo@ios"] = `{"data":["ios|1"]}`
	c := newTestCDN(t, tables, nil)
	first, err := Fetch(context.Background(), fetchOpts(c, "", KnownState{}))
	if err != nil {
		t.Fatalf("首次 Fetch: %v", err)
	}
	database := openTestDB(t)
	if _, err := Import(context.Background(), database, first, nil); err != nil {
		t.Fatalf("首次 Import: %v", err)
	}
	known := KnownFromDB(database)
	if fp, ok := known.Tables["patchInfo@ios"]; !ok || fp.State != TableStateExcluded || fp.SHA256 != "" {
		t.Fatalf("預設應排除 patchInfo@ios：%+v ok=%v", fp, ok)
	}

	opts := fetchOpts(c, "", known)
	opts.IncludeIOSPatch = true
	res, err := Fetch(context.Background(), opts)
	if err != nil {
		t.Fatalf("IncludeIOSPatch Fetch: %v", err)
	}
	if res.Unchanged {
		t.Fatal("--all 要求 patchInfo@ios，不得被無變更快路徑短路")
	}
	var found bool
	for _, tr := range res.Tables {
		if tr.Name == "patchInfo@ios" {
			found = true
			if tr.Err != nil || !tr.Changed || tr.State != TableStateOK {
				t.Fatalf("patchInfo@ios = %+v，want 下載成功且 Changed", tr)
			}
		}
	}
	if !found {
		t.Fatal("IncludeIOSPatch 結果沒有 patchInfo@ios")
	}
	if _, err := Import(context.Background(), database, res, nil); err != nil {
		t.Fatalf("第二次 Import: %v", err)
	}
	// 已成功匯入後，同樣參數再抓一次應恢復無變更快路徑。
	opts2 := fetchOpts(c, "", KnownFromDB(database))
	opts2.IncludeIOSPatch = true
	res2, err := Fetch(context.Background(), opts2)
	if err != nil {
		t.Fatalf("第三次 Fetch: %v", err)
	}
	if !res2.Unchanged {
		t.Fatal("patchInfo@ios 已匯入後，索引未變應為 Unchanged")
	}
}

// F54：ApplyKeySet 全部設定鍵同一交易寫入；中途失敗不得留下新 version／舊金鑰。
func TestApplyKeySetAtomicOnFailure(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.SetOfficialConfig("version", "v-old"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SQL().Exec(`CREATE TRIGGER fail_fp BEFORE INSERT ON official_config
		WHEN NEW.key = 'asset_key_fp' BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatalf("建立 trigger: %v", err)
	}
	keys := &APKKeySet{
		Version: "2026.999", VersionKey: "MDEyMzQ1Njc4OWFi",
		AssetKey: encodeGameAssetKey(testKey()),
	}
	if err := ApplyKeySet(d, keys, KeyApplyMeta{Source: "test.apk", VersionCode: 1}); err == nil {
		t.Fatal("觸發失敗時 ApplyKeySet 應回錯")
	}
	if got, _, _ := d.GetOfficialConfig("version"); got != "v-old" {
		t.Fatalf("交易應回滾：version = %q，want v-old", got)
	}
	for _, k := range []string{"version_key", AssetKeyConfig, "asset_key_fp", "keys_at", "version"} {
		if k == "version" {
			continue
		}
		if _, ok, _ := d.GetOfficialConfig(k); ok {
			t.Errorf("交易未回滾：official_config.%s 不應存在", k)
		}
	}
}

// F54：同版本但已存金鑰不符（上次套用中斷）時，ApplyCandidates 不得誤判 UpToDate。
func TestApplyCandidatesRepairsInconsistentKeys(t *testing.T) {
	ts := newKeysTestServer(t, "2026.999")
	t.Setenv(GameDeviceKeyEnv, "")
	t.Setenv(GameUniqueKeyEnv, "")
	t.Setenv(FloorKeyEnv, "")
	t.Setenv("TOS_OFFICIAL_ASSET_KEY", "")
	candPath := writeCandidatesFile(t, ts, "2026.999")

	dbPath := filepath.Join(t.TempDir(), "tos.db")
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	// 模擬上次套用中斷：version 已是新版，但 version_key 停留在舊版。
	if err := d.SetOfficialConfig("version", "2026.999"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetOfficialConfig("version_key", "stale-key"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetOfficialConfig(AssetKeyConfig, DefaultAssetKey); err != nil {
		t.Fatal(err)
	}
	d.Close()

	res, err := ApplyCandidates(context.Background(), ApplyCandidatesOptions{
		DBPath: dbPath, CandidatesPath: candPath,
		LoginConfigsBase: ts.srv.URL + "/loginConfigs", Client: ts.srv.Client(), Logf: t.Logf,
	})
	if err != nil {
		t.Fatalf("ApplyCandidates: %v", err)
	}
	if res.UpToDate || !res.Applied {
		t.Fatalf("金鑰不一致時應重新驗證套用：%+v", res)
	}
	q, err := db.OpenQuery(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	if got, _, _ := q.GetOfficialConfig("version_key"); got != ts.versionKey {
		t.Fatalf("version_key = %q，want %q", got, ts.versionKey)
	}
	if got, _, _ := q.GetOfficialConfig(AssetKeyConfig); got != ts.assetKey {
		t.Fatalf("asset_key = %q，want %q", got, ts.assetKey)
	}
}

// F52：明文首字元為 { 但不是合法 JSON（錯誤金鑰亂數明文）必須被拒絕。
func TestFetchTableRejectsInvalidJSONPlaintext(t *testing.T) {
	key := testKey()
	plain := []byte(`{not valid json at all`)
	ciphertext, err := chachaXOR(key, nonceForCipherLen(len(plain)), plain)
	if err != nil {
		t.Fatal(err)
	}
	raw := base64.StdEncoding.EncodeToString(ciphertext)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, raw)
	}))
	defer srv.Close()
	entry := IndexEntry{
		Name: "t1", URL: srv.URL + "/t1", Size: int64(len(raw)),
		Checksum: int64(crc32.ChecksumIEEE([]byte(raw))), Rows: 1,
	}
	c := NewClient(Options{Client: srv.Client(), Delay: time.Microsecond})
	_, err = c.FetchTable(context.Background(), key, entry)
	if !errors.Is(err, ErrNotJSON) {
		t.Fatalf("want ErrNotJSON，got %v", err)
	}
}

// F52：assetKey oracle 不可接受解密後僅首字元為 { 的錯誤候選。
func TestValidateKeyCandidatesRejectsBraceGarbageCandidate(t *testing.T) {
	ts := newKeysTestServer(t, "2026.999")
	t.Setenv(GameDeviceKeyEnv, "")
	t.Setenv(GameUniqueKeyEnv, "")
	plain := []byte(`{"data":["x"]}`)
	nonce := nonceForCipherLen(len(plain))
	ksCorrect, err := chachaXOR(ts.assetRaw, nonce, make([]byte, len(plain)))
	if err != nil {
		t.Fatal(err)
	}
	cipher := make([]byte, len(plain))
	for i := range plain {
		cipher[i] = plain[i] ^ ksCorrect[i]
	}
	// 找一個解出的明文首字元為 '{' 但非合法 JSON 的錯誤金鑰候選。
	var wrongCand string
	for i := 0; i < 100000; i++ {
		var kb [32]byte
		kb[0] = byte(i)
		kb[1] = byte(i >> 8)
		kb[2] = byte(i >> 16)
		ks, err := chachaXOR(kb[:], nonce, make([]byte, len(plain)))
		if err != nil {
			t.Fatal(err)
		}
		wrongPlain := make([]byte, len(plain))
		for j := range cipher {
			wrongPlain[j] = cipher[j] ^ ks[j]
		}
		if len(wrongPlain) > 0 && wrongPlain[0] == '{' && !json.Valid(wrongPlain) {
			wrongCand = encodeGameAssetKey(kb[:])
			break
		}
	}
	if wrongCand == "" {
		t.Fatal("找不到首字元為 { 的錯誤金鑰候選（測試建構失敗）")
	}
	cands := &KeyCandidates{
		Version:     "2026.999",
		VersionKeys: []string{ts.versionKey},
		AssetKeys:   []string{wrongCand, ts.assetKey},
	}
	val, err := ValidateKeyCandidates(context.Background(), cands, KeyValidateOptions{
		Client: ts.srv.Client(), Version: "2026.999", LoginConfigsBase: ts.srv.URL + "/loginConfigs",
	})
	if err != nil {
		t.Fatalf("ValidateKeyCandidates: %v", err)
	}
	if val.AssetKeyProbes != 2 || val.Keys.AssetKey != ts.assetKey {
		t.Fatalf("錯誤候選應被 oracle 排除並選到正確金鑰：probes=%d assetKey=%q", val.AssetKeyProbes, val.Keys.AssetKey)
	}
}

// F53：floorindex 抓取失敗只記警告，不得否決已驗證的 versionKey／assetKey。
func TestValidateKeyCandidatesFloorFetchFailureOnlyWarns(t *testing.T) {
	version := "2026.999"
	versionKey := base64.StdEncoding.EncodeToString([]byte("0123456789ab"))
	key := testKey()
	assetKey := encodeGameAssetKey(key)
	tablePlain := []byte(`{"data":["x"]}`)
	ct, err := chachaXOR(key, nonceForCipherLen(len(tablePlain)), tablePlain)
	if err != nil {
		t.Fatal(err)
	}
	tableRaw := base64.StdEncoding.EncodeToString(ct)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/loginConfigs/"):
			if !strings.Contains(r.URL.Path, "-"+versionKey+"/") {
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, `{"id":%q,"gameAssetUrl":%q,"floorScriptsNewUrl":%q}`,
				version, srv.URL+"/index.json", srv.URL+"/floorindex.data")
		case r.URL.Path == "/index.json":
			fmt.Fprintf(w, `{"data":[{"name":"t1","url":%q,"size":%d,"checksum":%d,"rows":1}]}`,
				srv.URL+"/t1", len(tableRaw), crc32.ChecksumIEEE([]byte(tableRaw)))
		case r.URL.Path == "/t1":
			fmt.Fprint(w, tableRaw)
		default:
			http.NotFound(w, r) // floorindex.data 回 404
		}
	}))
	defer srv.Close()
	t.Setenv(GameDeviceKeyEnv, "")
	t.Setenv(GameUniqueKeyEnv, "")

	cands := &KeyCandidates{
		Version:     version,
		VersionKeys: []string{versionKey},
		AssetKeys:   []string{assetKey},
		FloorKeys:   []string{base64.StdEncoding.EncodeToString(make([]byte, 32))},
	}
	val, err := ValidateKeyCandidates(context.Background(), cands, KeyValidateOptions{
		Client: srv.Client(), Version: version, LoginConfigsBase: srv.URL + "/loginConfigs",
	})
	if err != nil {
		t.Fatalf("floorindex 抓取失敗不應讓整批驗證失敗：%v", err)
	}
	if val.Keys.VersionKey != versionKey || val.Keys.AssetKey != assetKey {
		t.Fatalf("已驗證金鑰不應被否決：%+v", val.Keys)
	}
	if val.Keys.FloorKey != "" {
		t.Fatalf("FloorKey 應保持未驗證，got %q", val.Keys.FloorKey)
	}
	var warned bool
	for _, w := range val.Warnings {
		if strings.Contains(w, "floorindex") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("應記錄 floorindex 抓取警告：%v", val.Warnings)
	}
}
