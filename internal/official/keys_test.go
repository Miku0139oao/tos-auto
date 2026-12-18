package official

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// keysTestServer 模擬官方端點：loginConfigs／gameAsset 索引與單表／floorindex／
// 遊戲 API 登入。金鑰與內容一致，讓 oracle 驗證走完整鏈路。
type keysTestServer struct {
	t            *testing.T
	srv          *httptest.Server
	version      string
	versionKey   string
	assetKey     string // 外層字面值（60 字元）
	assetRaw     []byte // 推導後 32-byte
	floorRaw     []byte
	cryptoRaw    []byte // 64 bytes
	signB64      string // 單行 base64(PKCS#1 DER)
	tableName    string
	loginRespond int
}

func newKeysTestServer(t *testing.T, version string) *keysTestServer {
	t.Helper()
	ts := &keysTestServer{t: t, version: version, tableName: "testTable", loginRespond: 1}
	ts.versionKey = base64.StdEncoding.EncodeToString([]byte("0123456789ab"))
	ts.assetRaw = make([]byte, 32)
	for i := range ts.assetRaw {
		ts.assetRaw[i] = byte(i * 3)
	}
	ts.assetKey = encodeGameAssetKey(ts.assetRaw)
	ts.floorRaw = make([]byte, 32)
	for i := range ts.floorRaw {
		ts.floorRaw[i] = byte(255 - i)
	}
	ts.cryptoRaw = make([]byte, 64)
	for i := range ts.cryptoRaw {
		ts.cryptoRaw[i] = byte(i * 5)
	}
	priv, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("產生測試 RSA 金鑰: %v", err)
	}
	ts.signB64 = base64.StdEncoding.EncodeToString(x509.MarshalPKCS1PrivateKey(priv))

	tablePlain := []byte(`{"data":["x"]}`)
	tableCipher, err := chachaXOR(ts.assetRaw, nonceForCipherLen(len(tablePlain)), tablePlain)
	if err != nil {
		t.Fatal(err)
	}
	tableRaw := base64.StdEncoding.EncodeToString(tableCipher)
	floorPlain := []byte(`{"lastUpdatedAt":"2026-12-14","baseUrl":"https://example.com/floor/","floorScripts":[{"floorId":1,"md5":"0123456789abcdef0123456789abcdef"}]}`)
	floorCipher, err := chachaXOR(ts.floorRaw, nonceForCipherLen(len(floorPlain)), floorPlain)
	if err != nil {
		t.Fatal(err)
	}

	ts.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/loginConfigs/"):
			if !strings.Contains(r.URL.Path, "-"+ts.versionKey+"/") {
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, `{"id":%q,"apiUrl":%q,"gameAssetUrl":%q,"floorScriptsNewUrl":%q}`,
				ts.version, ts.srv.URL+"/api/", ts.srv.URL+"/index.json", ts.srv.URL+"/floorindex.data")
		case r.URL.Path == "/index.json":
			fmt.Fprintf(w, `{"data":[{"name":%q,"url":%q,"size":%d,"checksum":%d,"rows":1}]}`,
				ts.tableName, ts.srv.URL+"/table1", len(tableRaw), crc32.ChecksumIEEE([]byte(tableRaw)))
		case r.URL.Path == "/table1":
			fmt.Fprint(w, tableRaw)
		case r.URL.Path == "/floorindex.data":
			w.Write(floorCipher)
		case r.URL.Path == "/api/v2/user/login":
			if ts.loginRespond == 1 {
				fmt.Fprint(w, `{"respond":1,"token":"tok","user":{"uid":123,"name":"Tester","session":"sess"}}`)
			} else {
				fmt.Fprintf(w, `{"respond":%d,"errorMessage":"Version settings not found"}`, ts.loginRespond)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.srv.Close)
	return ts
}

// writeCandidatesFile 產生 tos-keys extract 格式的候選 JSON（測試用）。
func writeCandidatesFile(t *testing.T, ts *keysTestServer, version string) string {
	t.Helper()
	cf := map[string]any{
		"version":      version,
		"version_code": 27904,
		"source":       "https://example.com/tos.apk",
		"apk_sha256":   strings.Repeat("ab", 32),
		"candidates": map[string]any{
			"version":     version,
			"version_key": []string{ts.versionKey},
			"asset_key":   []string{ts.assetKey},
			"floor_key":   []string{base64.StdEncoding.EncodeToString(ts.floorRaw)},
			"crypto":      []string{base64.StdEncoding.EncodeToString(ts.cryptoRaw)},
			"sign":        []string{ts.signB64},
		},
	}
	b, err := json.Marshal(cf)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "candidates.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// 驗證候選鏈：錯的 versionKey（404）被跳過、錯的 floorKey 被 oracle 排除。
func TestValidateKeyCandidates(t *testing.T) {
	ts := newKeysTestServer(t, "2026.999")
	t.Setenv(GameDeviceKeyEnv, "dev-test")
	t.Setenv(GameUniqueKeyEnv, "uniq-test")
	t.Setenv(GameCryptoKeyEnv, "")
	t.Setenv(GameSignKeyEnv, "")

	wrongFloor := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	cands := &KeyCandidates{
		Version:     "2026.999",
		VersionKeys: []string{"AAAAAAAAAAAAAAAA", ts.versionKey},
		AssetKeys:   []string{ts.assetKey},
		FloorKeys:   []string{wrongFloor, base64.StdEncoding.EncodeToString(ts.floorRaw)},
		CryptoKeys:  []string{base64.StdEncoding.EncodeToString(ts.cryptoRaw)},
		SignKeys:    []string{ts.signB64},
	}
	val, err := ValidateKeyCandidates(context.Background(), cands, KeyValidateOptions{
		Client: ts.srv.Client(), Version: "2026.999", LoginConfigsBase: ts.srv.URL + "/loginConfigs", Logf: t.Logf,
	})
	if err != nil {
		t.Fatalf("ValidateKeyCandidates: %v", err)
	}
	if val.Keys.VersionKey != ts.versionKey {
		t.Fatalf("versionKey = %q", val.Keys.VersionKey)
	}
	if val.Keys.AssetKey != ts.assetKey {
		t.Fatalf("assetKey = %q", val.Keys.AssetKey)
	}
	if val.Keys.FloorKey != base64.StdEncoding.EncodeToString(ts.floorRaw) {
		t.Fatalf("floorKey = %q（錯誤候選應被 oracle 排除）", val.Keys.FloorKey)
	}
	if val.Keys.GameCryptoKey == "" || val.Keys.GameSignKey == "" {
		t.Fatalf("遊戲金鑰未驗證: %+v warnings=%v", val.Keys, val.Warnings)
	}
	if val.GameDeferred {
		t.Fatal("不應延後")
	}
	if val.VersionKeyProbes != 2 || val.FloorKeyProbes != 2 {
		t.Fatalf("probes = vk %d floor %d，want 2/2", val.VersionKeyProbes, val.FloorKeyProbes)
	}
}

// respond 6：遊戲伺服器尚未接受新版本 → GameDeferred，CDN 金鑰仍通過。
func TestValidateKeyCandidatesGameDeferred(t *testing.T) {
	ts := newKeysTestServer(t, "2026.999")
	ts.loginRespond = 6
	t.Setenv(GameDeviceKeyEnv, "dev-test")
	t.Setenv(GameUniqueKeyEnv, "uniq-test")
	cands := &KeyCandidates{
		Version:     "2026.999",
		VersionKeys: []string{ts.versionKey},
		AssetKeys:   []string{ts.assetKey},
		FloorKeys:   []string{base64.StdEncoding.EncodeToString(ts.floorRaw)},
		CryptoKeys:  []string{base64.StdEncoding.EncodeToString(ts.cryptoRaw)},
		SignKeys:    []string{ts.signB64},
	}
	val, err := ValidateKeyCandidates(context.Background(), cands, KeyValidateOptions{
		Client: ts.srv.Client(), Version: "2026.999", LoginConfigsBase: ts.srv.URL + "/loginConfigs",
	})
	if err != nil {
		t.Fatalf("ValidateKeyCandidates: %v", err)
	}
	if !val.GameDeferred {
		t.Fatal("respond 6 應標記 GameDeferred")
	}
	if val.Keys.GameCryptoKey != "" {
		t.Fatal("respond 6 不應寫入遊戲金鑰")
	}
	if val.Keys.VersionKey == "" || val.Keys.AssetKey == "" || val.Keys.FloorKey == "" {
		t.Fatalf("CDN 金鑰仍應驗證通過: %+v", val.Keys)
	}
}

// versionKey 全數失敗（例如 secretKeyLiteral 也輪替）必須是明確錯誤。
func TestValidateKeyCandidatesVersionKeyExhausted(t *testing.T) {
	ts := newKeysTestServer(t, "2026.999")
	cands := &KeyCandidates{
		Version:     "2026.999",
		VersionKeys: []string{"AAAAAAAAAAAAAAAA", "BBBBBBBBBBBBBBBB"},
	}
	_, err := ValidateKeyCandidates(context.Background(), cands, KeyValidateOptions{
		Client: ts.srv.Client(), Version: "2026.999", LoginConfigsBase: ts.srv.URL + "/loginConfigs",
	})
	if err == nil || !strings.Contains(err.Error(), "versionKey") {
		t.Fatalf("want versionKey 錯誤, got %v", err)
	}
}

func TestApplyKeySetAndStatus(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	t.Setenv("TOS_OFFICIAL_ASSET_KEY", "")
	t.Setenv(FloorKeyEnv, "")
	t.Setenv(GameCryptoKeyEnv, "")
	t.Setenv(GameSignKeyEnv, "")

	keys := &APKKeySet{
		Version: "2026.999", VersionKey: "MDEyMzQ1Njc4OWFi",
		AssetKey:      encodeGameAssetKey(testKey()),
		FloorKey:      base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)),
		GameCryptoKey: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 64)),
		GameSignKey:   "c2lnbg==",
	}
	if err := ApplyKeySet(database, keys, KeyApplyMeta{Source: "test.apk", VersionCode: 27904}); err != nil {
		t.Fatalf("ApplyKeySet: %v", err)
	}
	for k, want := range map[string]string{
		"version": "2026.999", "version_key": keys.VersionKey,
		AssetKeyConfig: keys.AssetKey, "floor_key": keys.FloorKey,
		GameCryptoKeyConfig: keys.GameCryptoKey, GameSignKeyConfig: keys.GameSignKey,
		KeysVersionCodeConfig: "27904",
	} {
		if got, ok, _ := database.GetOfficialConfig(k); !ok || got != want {
			t.Fatalf("official_config.%s = %q ok=%v，want %q", k, got, ok, want)
		}
	}
	if fp, ok, _ := database.GetOfficialConfig("asset_key_fp"); !ok || !strings.HasPrefix(fp, "sha256:") {
		t.Fatalf("asset_key_fp = %q", fp)
	}
	st, err := KeysStatusFromDB(database)
	if err != nil {
		t.Fatalf("KeysStatusFromDB: %v", err)
	}
	if st.Version != "2026.999" || st.AssetKeySource != "db" || st.FloorKeySource != "db" {
		t.Fatalf("status = %+v", st)
	}
	if st.GameCryptoSource != "db" || st.GameSignSource != "db" {
		t.Fatalf("遊戲金鑰來源 = %+v", st)
	}
	// 不完整的金鑰組必須拒絕。
	if err := ApplyKeySet(database, &APKKeySet{Version: "2026.999"}, KeyApplyMeta{}); err == nil {
		t.Fatal("不完整金鑰組應回錯")
	}
}

// 遊戲 API 設定：DB（自動抽取）優先於 env；device/unique 只認 env。
func TestGameAPIConfigPrecedence(t *testing.T) {
	t.Setenv(GameCryptoKeyEnv, base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 64)))
	envPriv, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(GameSignKeyEnv, base64.StdEncoding.EncodeToString(x509.MarshalPKCS1PrivateKey(envPriv)))
	t.Setenv(GameDeviceKeyEnv, "dev")
	t.Setenv(GameUniqueKeyEnv, "uniq")

	cfg, err := LoadGameAPIConfigWith(nil)
	if err != nil {
		t.Fatalf("env 載入: %v", err)
	}
	wantEnv, _ := FoldGameKey(bytes.Repeat([]byte{9}, 64))
	if !bytes.Equal(cfg.CryptoKey, wantEnv) {
		t.Fatal("env crypto 未生效")
	}

	database, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	dbPriv, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	dbCrypto := bytes.Repeat([]byte{5}, 64)
	if err := database.SetOfficialConfig(GameCryptoKeyConfig, base64.StdEncoding.EncodeToString(dbCrypto)); err != nil {
		t.Fatal(err)
	}
	if err := database.SetOfficialConfig(GameSignKeyConfig, base64.StdEncoding.EncodeToString(x509.MarshalPKCS1PrivateKey(dbPriv))); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadGameAPIConfigWith(database)
	if err != nil {
		t.Fatalf("DB 載入: %v", err)
	}
	wantDB, _ := FoldGameKey(dbCrypto)
	if !bytes.Equal(cfg.CryptoKey, wantDB) {
		t.Fatal("DB crypto 應優先於 env")
	}
	if cfg.SignKey.N.Cmp(dbPriv.N) != 0 {
		t.Fatal("DB sign 應優先於 env")
	}
	if cfg.DeviceKey != "dev" || cfg.UniqueKey != "uniq" {
		t.Fatalf("device/unique 應來自 env: %q %q", cfg.DeviceKey, cfg.UniqueKey)
	}

	// DB 無值且 env 無值 → 未設定。
	t.Setenv(GameCryptoKeyEnv, "")
	t.Setenv(GameSignKeyEnv, "")
	if err := GameAPIConfiguredWith(nil); err == nil {
		t.Fatal("全空應回未設定")
	}
	if err := GameAPIConfiguredWith(database); err != nil {
		t.Fatalf("DB 有值應視為已設定: %v", err)
	}
}

func TestLoadCandidatesFile(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.json")
	os.WriteFile(good, []byte(`{"version":"2026.999","version_code":27904,"source":"x","candidates":{"version_key":["A"],"asset_key":["B"]}}`), 0o600)
	cf, err := LoadCandidatesFile(good)
	if err != nil {
		t.Fatalf("LoadCandidatesFile: %v", err)
	}
	if cf.Version != "2026.999" || cf.VersionCode != 27904 || len(cf.Candidates.VersionKeys) != 1 {
		t.Fatalf("cf = %+v", cf)
	}
	if cf.Candidates.Version != "2026.999" {
		t.Fatalf("candidates.version 應補上: %+v", cf.Candidates)
	}

	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte(`{"candidates":{}}`), 0o600)
	if _, err := LoadCandidatesFile(bad); err == nil {
		t.Fatal("缺 version 應回錯")
	}
	os.WriteFile(bad, []byte(`not json`), 0o600)
	if _, err := LoadCandidatesFile(bad); err == nil {
		t.Fatal("壞 JSON 應回錯")
	}
	os.WriteFile(bad, []byte(`{"version":"2026.999","candidates":{}}`), 0o600)
	if _, err := LoadCandidatesFile(bad); err == nil {
		t.Fatal("沒有候選應回錯")
	}
}

// 端到端：候選檔 → 驗證（fake 官方端點）→ 套用 official_config。
func TestApplyCandidatesEndToEnd(t *testing.T) {
	ts := newKeysTestServer(t, "2026.999")
	t.Setenv(GameDeviceKeyEnv, "dev-test")
	t.Setenv(GameUniqueKeyEnv, "uniq-test")
	t.Setenv(GameCryptoKeyEnv, "")
	t.Setenv(GameSignKeyEnv, "")
	t.Setenv(FloorKeyEnv, "")
	t.Setenv("TOS_OFFICIAL_ASSET_KEY", "")

	candPath := writeCandidatesFile(t, ts, "2026.999")
	dbPath := filepath.Join(t.TempDir(), "tos.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	database.Close()

	res, err := ApplyCandidates(context.Background(), ApplyCandidatesOptions{
		DBPath: dbPath, CandidatesPath: candPath,
		LoginConfigsBase: ts.srv.URL + "/loginConfigs", Client: ts.srv.Client(), Logf: t.Logf,
	})
	if err != nil {
		t.Fatalf("ApplyCandidates: %v", err)
	}
	if !res.Applied || res.UpToDate || res.Version != "2026.999" {
		t.Fatalf("res = %+v", res)
	}
	if !res.FloorKeySet || !res.GameKeysSet {
		t.Fatalf("floor/game 金鑰應驗證通過: %+v", res)
	}

	q, err := db.OpenQuery(dbPath)
	if err != nil {
		t.Fatalf("OpenQuery: %v", err)
	}
	defer q.Close()
	for k, want := range map[string]string{
		"version": "2026.999", "version_key": ts.versionKey, AssetKeyConfig: ts.assetKey,
		"floor_key":         base64.StdEncoding.EncodeToString(ts.floorRaw),
		GameCryptoKeyConfig: base64.StdEncoding.EncodeToString(ts.cryptoRaw),
		GameSignKeyConfig:   ts.signB64,
	} {
		if got, ok, _ := q.GetOfficialConfig(k); !ok || got != want {
			t.Fatalf("official_config.%s = %q ok=%v", k, got, ok)
		}
	}

	// 同一候選再跑一次：版本未高於設定 → UpToDate、不重複套用。
	res2, err := ApplyCandidates(context.Background(), ApplyCandidatesOptions{
		DBPath: dbPath, CandidatesPath: candPath,
		LoginConfigsBase: ts.srv.URL + "/loginConfigs", Client: ts.srv.Client(),
	})
	if err != nil {
		t.Fatalf("ApplyCandidates（第二次）: %v", err)
	}
	if !res2.UpToDate || res2.Applied {
		t.Fatalf("res2 = %+v，want UpToDate", res2)
	}

	// Force：版本相同仍驗證並套用（修復金鑰）。
	res3, err := ApplyCandidates(context.Background(), ApplyCandidatesOptions{
		DBPath: dbPath, CandidatesPath: candPath, Force: true,
		LoginConfigsBase: ts.srv.URL + "/loginConfigs", Client: ts.srv.Client(),
	})
	if err != nil {
		t.Fatalf("ApplyCandidates（force）: %v", err)
	}
	if !res3.Applied {
		t.Fatalf("res3 = %+v，want Applied", res3)
	}
}

// 端到端：respond 6 時 CDN 金鑰照樣套用、遊戲金鑰保留舊值。
func TestApplyCandidatesGameDeferred(t *testing.T) {
	ts := newKeysTestServer(t, "2026.999")
	ts.loginRespond = 6
	t.Setenv(GameDeviceKeyEnv, "dev-test")
	t.Setenv(GameUniqueKeyEnv, "uniq-test")
	t.Setenv(GameCryptoKeyEnv, "")
	t.Setenv(GameSignKeyEnv, "")
	t.Setenv(FloorKeyEnv, "")
	t.Setenv("TOS_OFFICIAL_ASSET_KEY", "")

	candPath := writeCandidatesFile(t, ts, "2026.999")
	dbPath := filepath.Join(t.TempDir(), "tos.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	// 既有遊戲金鑰（舊版）：respond 6 時不得被覆寫。
	oldCrypto := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 64))
	if err := database.SetOfficialConfig(GameCryptoKeyConfig, oldCrypto); err != nil {
		t.Fatal(err)
	}
	database.Close()

	res, err := ApplyCandidates(context.Background(), ApplyCandidatesOptions{
		DBPath: dbPath, CandidatesPath: candPath,
		LoginConfigsBase: ts.srv.URL + "/loginConfigs", Client: ts.srv.Client(),
	})
	if err != nil {
		t.Fatalf("ApplyCandidates: %v", err)
	}
	if !res.Applied || !res.GameDeferred || res.GameKeysSet {
		t.Fatalf("res = %+v", res)
	}
	q, err := db.OpenQuery(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	if got, _, _ := q.GetOfficialConfig(GameCryptoKeyConfig); got != oldCrypto {
		t.Fatalf("舊遊戲金鑰被覆寫: %q", got)
	}
	if got, _, _ := q.GetOfficialConfig("version"); got != "2026.999" {
		t.Fatalf("version = %q", got)
	}
}

func TestSmallestTable(t *testing.T) {
	idx := &Index{Entries: []IndexEntry{
		{Name: "big", Size: 100},
		{Name: FloorScriptTable, Size: 1},
		{Name: "zero", Size: 0},
		{Name: "small", Size: 10},
	}}
	e, ok := smallestTable(idx)
	if !ok || e.Name != "small" {
		t.Fatalf("smallestTable = %+v ok=%v", e, ok)
	}
	if _, ok := smallestTable(&Index{}); ok {
		t.Fatal("空索引應回 false")
	}
}
