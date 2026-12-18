package official

// 本檔是「版本金鑰套用」：私有工具 tos-keys（APK 拆包／抽取，不隨本 repo 發布）
// 產出候選 JSON 後，本程式以官方線上端點逐一驗證並落 official_config。
//
// 驗證（oracle）依賴順序：
//
//	versionKey → loginConfigs 200 且 id == version（secretKeyLiteral 沿用內建；
//	             若它也輪替，這裡會明確失敗、需要人工處理）
//	assetKey   → 以索引中最小的一張表解密成功（checksum＋JSON）
//	floorKey   → floorindex 解密成功且 JSON 可解析
//	crypto/sign→ v2/user/login respond 1；respond 6＝伺服器尚未接受新版本
//	             （換版空窗），本次不寫入遊戲金鑰，下輪再試
//
// 套用：official_config 的 version／version_key／asset_key／floor_key／
// game_crypto_key／game_sign_key（DB 是執行時權威；env 只在 DB 無值時作初始值）。

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"golang.org/x/crypto/chacha20"
)

const (
	// KeysAutoEnv 設為 "0" 可停用 canary 的自動抽取（只告警、不套用）。
	KeysAutoEnv = "TOS_OFFICIAL_KEYS_AUTO"
	// KeysBinEnv 覆寫私有抽取工具 tos-keys 的路徑（預設 DefaultKeysBin）。
	KeysBinEnv = "TOS_KEYS_BIN"
	// DefaultKeysBin 是私有工具 tos-keys 的預設安裝路徑。
	DefaultKeysBin = "/usr/local/bin/tos-keys"

	// official_config 鍵：自動抽取落庫的金鑰與紀錄。
	AssetKeyConfig        = "asset_key"
	GameCryptoKeyConfig   = "game_crypto_key"
	GameSignKeyConfig     = "game_sign_key"
	KeysAtConfig          = "keys_at"
	KeysSourceConfig      = "keys_source"
	KeysVersionConfig     = "keys_version"
	KeysVersionCodeConfig = "keys_version_code"
)

// KeyCandidates 是私有工具掃出的金鑰候選（尚未驗證；一個鍵可能有多個候選）。
// JSON 欄位即 tos-keys extract 的輸出契約。
type KeyCandidates struct {
	Version     string   `json:"version"`
	VersionCode int      `json:"version_code,omitempty"`
	VersionKeys []string `json:"version_key"`
	AssetKeys   []string `json:"asset_key"`
	FloorKeys   []string `json:"floor_key"`
	CryptoKeys  []string `json:"crypto"`
	SignKeys    []string `json:"sign"`
}

// CandidatesFile 是 tos-keys extract 的完整輸出（含金鑰本體；檔案應為 0600，
// 驗證套用後即刪）。
type CandidatesFile struct {
	Version     string        `json:"version"`
	VersionCode int           `json:"version_code,omitempty"`
	Source      string        `json:"source"`
	APKSHA256   string        `json:"apk_sha256,omitempty"`
	CertMD5     string        `json:"apk_cert_md5,omitempty"`
	Candidates  KeyCandidates `json:"candidates"`
}

// LoadCandidatesFile 讀取並基本檢查 tos-keys 的候選 JSON。
func LoadCandidatesFile(path string) (*CandidatesFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("讀取候選檔: %w", err)
	}
	var cf CandidatesFile
	if err := json.Unmarshal(b, &cf); err != nil {
		return nil, fmt.Errorf("解析候選檔: %w", err)
	}
	if strings.TrimSpace(cf.Version) == "" {
		return nil, fmt.Errorf("候選檔缺少 version（不是 tos-keys 的輸出？）")
	}
	if len(cf.Candidates.VersionKeys) == 0 && len(cf.Candidates.AssetKeys) == 0 {
		return nil, fmt.Errorf("候選檔沒有任何 versionKey／assetKey 候選（抽取可能失敗）")
	}
	if cf.Candidates.Version == "" {
		cf.Candidates.Version = cf.Version
	}
	if cf.Candidates.VersionCode == 0 {
		cf.Candidates.VersionCode = cf.VersionCode
	}
	return &cf, nil
}

// APKKeySet 是通過線上 oracle 驗證、可落庫的金鑰組（含金鑰本體，僅供內部使用）。
type APKKeySet struct {
	Version       string
	VersionKey    string
	AssetKey      string
	FloorKey      string
	GameCryptoKey string // 空＝未驗證（沿用既有）
	GameSignKey   string
}

// KeyValidateOptions 是金鑰候選驗證設定。
type KeyValidateOptions struct {
	Client  *http.Client
	Version string
	// LoginConfigsBase 覆寫 loginConfigs 基底 URL（測試用；空＝DefaultLoginConfigsBase）。
	LoginConfigsBase string
	Logf             func(format string, args ...any)
}

// KeyValidation 是候選驗證的結果。
type KeyValidation struct {
	Keys             *APKKeySet
	LoginConfigs     *LoginConfigs
	VersionKeyProbes int
	AssetKeyProbes   int
	FloorKeyProbes   int
	GameKeyProbes    int
	// GameDeferred 表示遊戲 API 回應 respond 6（伺服器尚未接受新版本）：
	// CDN 金鑰仍可套用，遊戲金鑰等下輪再驗證。
	GameDeferred bool
	Warnings     []string
}

// ValidateKeyCandidates 依 oracle 依賴順序驗證候選，回傳第一組通過的金鑰。
// versionKey 或 assetKey 全數失敗視為錯誤；floorKey／遊戲金鑰失敗只記警告
// （對應資料線暫時停擺，但其他線仍可前進）。
func ValidateKeyCandidates(ctx context.Context, cands *KeyCandidates, opts KeyValidateOptions) (*KeyValidation, error) {
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	client := NewClient(Options{Client: opts.Client, LoginConfigsBase: opts.LoginConfigsBase, Logf: logf})
	v := &KeyValidation{Keys: &APKKeySet{Version: opts.Version}}
	v.Keys.Version = opts.Version

	// 1) versionKey：loginConfigs 200 且 id 相符。
	var lc *LoginConfigs
	for _, cand := range cands.VersionKeys {
		v.VersionKeyProbes++
		lcTry, err := client.FetchLoginConfigs(ctx, opts.Version, cand)
		if err == nil {
			if lcTry.ID != "" && lcTry.ID != opts.Version {
				logf("official keys：versionKey 候選 %s 取得 id=%s（≠ %s），略過", cand, lcTry.ID, opts.Version)
				continue
			}
			lc, v.Keys.VersionKey = lcTry, cand
			break
		}
		var se *HTTPStatusError
		if errors.As(err, &se) && (se.Code == http.StatusNotFound || se.Code == http.StatusForbidden) {
			continue // 候選錯誤
		}
		return nil, fmt.Errorf("驗證 versionKey：%w", err)
	}
	if lc == nil {
		return nil, fmt.Errorf("versionKey 候選全數無法取得 loginConfigs（%d 個；secretKeyLiteral 可能也已輪替，需人工處理）", v.VersionKeyProbes)
	}
	v.LoginConfigs = lc
	logf("official keys：versionKey 驗證通過（候選 %d）", v.VersionKeyProbes)

	// 2) assetKey：以索引中最小的一張表解密成功。
	idx, err := client.FetchIndex(ctx, lc.GameAssetURL)
	if err != nil {
		return nil, fmt.Errorf("驗證 assetKey：%w", err)
	}
	entry, ok := smallestTable(idx)
	if !ok {
		return nil, fmt.Errorf("驗證 assetKey：gameAsset 索引沒有可下載的表")
	}
	for _, cand := range cands.AssetKeys {
		v.AssetKeyProbes++
		key, derr := deriveGameAssetKey(cand)
		if derr != nil {
			continue
		}
		if _, terr := client.FetchTable(ctx, key, entry); terr == nil {
			v.Keys.AssetKey = cand
			break
		}
	}
	if v.Keys.AssetKey == "" {
		return nil, fmt.Errorf("assetKey 候選全數無法解密表 %s（%d 個候選）", entry.Name, v.AssetKeyProbes)
	}
	logf("official keys：assetKey 驗證通過（候選 %d，測試表 %s）", v.AssetKeyProbes, entry.Name)

	// 3) floorKey：floorindex 解密＋JSON 驗證。
	switch {
	case strings.TrimSpace(lc.FloorScriptsNewURL) == "":
		v.Warnings = append(v.Warnings, "loginConfigs 缺少 floorScriptsNewUrl，跳過 floorKey 驗證")
	default:
		raw, gerr := client.get(ctx, lc.FloorScriptsNewURL, maxFloorIndexBytes)
		if gerr != nil {
			return nil, fmt.Errorf("驗證 floorKey：抓取 floorindex: %w", gerr)
		}
		for _, cand := range cands.FloorKeys {
			v.FloorKeyProbes++
			key, derr := base64.StdEncoding.DecodeString(cand)
			if derr != nil || len(key) != chacha20.KeySize {
				continue
			}
			plain, derr2 := DecryptFloorIndex(key, raw)
			if derr2 != nil {
				continue
			}
			if _, perr := ParseFloorIndex(plain); perr != nil {
				continue
			}
			v.Keys.FloorKey = cand
			break
		}
		if v.Keys.FloorKey == "" {
			v.Warnings = append(v.Warnings, fmt.Sprintf("floorKey 候選全數無法解密 floorindex（%d 個候選）；地板線本輪不套用新金鑰", v.FloorKeyProbes))
		} else {
			logf("official keys：floorKey 驗證通過（候選 %d）", v.FloorKeyProbes)
		}
	}

	// 4) 遊戲 API crypto/sign：實際登入一次。裝置／帳號金鑰（device/unique）
	//    是我們自己的身分、不隨版本輪替，只存在 env。
	if envOr(GameDeviceKeyEnv) == "" || envOr(GameUniqueKeyEnv) == "" {
		v.Warnings = append(v.Warnings, "未設定 "+GameDeviceKeyEnv+"／"+GameUniqueKeyEnv+"，跳過遊戲 API 金鑰驗證")
	} else if strings.TrimSpace(lc.APIURL) == "" {
		v.Warnings = append(v.Warnings, "loginConfigs 缺少 apiUrl，跳過遊戲 API 金鑰驗證")
	} else if len(cands.CryptoKeys) == 0 || len(cands.SignKeys) == 0 {
		v.Warnings = append(v.Warnings, "候選檔沒有遊戲 API crypto/sign 金鑰候選，沿用既有金鑰")
	} else {
		appSig, revision := envOr(GameAppSigEnv), envOr(GameRevisionEnv)
		if appSig == "" {
			appSig = defaultGameAppSignature
		}
		if revision == "" {
			revision = defaultGameRevision
		}
		for _, crypto := range cands.CryptoKeys {
			rawKey, derr := base64.StdEncoding.DecodeString(crypto)
			if derr != nil {
				continue
			}
			folded, derr := FoldGameKey(rawKey)
			if derr != nil {
				continue
			}
			for _, sign := range cands.SignKeys {
				priv, ok := parseSignKeyB64(sign)
				if !ok {
					continue
				}
				v.GameKeyProbes++
				cfg := &GameAPIConfig{
					CryptoKey: folded, SignKey: priv,
					DeviceKey: envOr(GameDeviceKeyEnv), UniqueKey: envOr(GameUniqueKeyEnv),
					AppSignature: appSig, Revision: revision,
				}
				c := NewGameAPIClient(lc.APIURL, cfg, GameAPIOptions{Client: opts.Client, Logf: logf})
				c.SetVersion(opts.Version, v.Keys.VersionKey)
				sess, lerr := c.Login(ctx)
				if lerr == nil {
					v.Keys.GameCryptoKey, v.Keys.GameSignKey = crypto, sign
					logf("official keys：遊戲 API 金鑰驗證通過（uid %d，嘗試 %d 次）", sess.UID, v.GameKeyProbes)
					break
				}
				var apiErr *GameAPIError
				if errors.As(lerr, &apiErr) && apiErr.Respond == 6 {
					v.GameDeferred = true
					v.Warnings = append(v.Warnings, "遊戲伺服器尚未接受新版本（respond 6）；遊戲 API 金鑰下輪再驗證")
					break
				}
				logf("official keys：遊戲 API 登入失敗（crypto %s…／sign %s…）：%v",
					head(crypto, 6), head(sign, 6), lerr)
			}
			if v.Keys.GameCryptoKey != "" || v.GameDeferred {
				break
			}
		}
		if v.Keys.GameCryptoKey == "" && !v.GameDeferred {
			v.Warnings = append(v.Warnings, "遊戲 API 金鑰候選驗證失敗，沿用既有金鑰")
		}
	}
	return v, nil
}

// parseSignKeyB64 解析候選 sign key（單行 base64 的 PKCS#1／PKCS#8 DER）。
func parseSignKeyB64(b64s string) (*rsa.PrivateKey, bool) {
	der, err := base64.StdEncoding.DecodeString(b64s)
	if err != nil {
		return nil, false
	}
	if k, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return k, true
	}
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		if rk, ok := k.(*rsa.PrivateKey); ok {
			return rk, true
		}
	}
	return nil, false
}

// smallestTable 選出索引中最小、且非地板線保留名的一張表作為解密 oracle。
func smallestTable(idx *Index) (IndexEntry, bool) {
	var best IndexEntry
	found := false
	for _, e := range idx.Entries {
		if e.Name == FloorScriptTable || e.Name == FloorIndexTable || e.Name == FloorPreviewTable {
			continue
		}
		if e.Size <= 0 {
			continue
		}
		if !found || e.Size < best.Size {
			best, found = e, true
		}
	}
	return best, found
}

func head(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// ───────────────────────── 套用與狀態 ─────────────────────────

// KeyApplyMeta 是落庫時要一併記錄的來源資訊。
type KeyApplyMeta struct {
	Source      string // APK 路徑或下載 URL
	VersionCode int
}

// ApplyKeySet 把驗證通過的金鑰寫入 official_config。遊戲金鑰只在本次驗證
// 通過（非空）時覆寫；floorKey 未驗證時保留舊值。
func ApplyKeySet(database *db.DB, keys *APKKeySet, meta KeyApplyMeta) error {
	if keys == nil || keys.Version == "" || keys.VersionKey == "" || keys.AssetKey == "" {
		return fmt.Errorf("金鑰組不完整（version／versionKey／assetKey 為必備）")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	versionCode := ""
	if meta.VersionCode > 0 {
		versionCode = fmt.Sprint(meta.VersionCode)
	}
	for _, kv := range []struct{ k, v string }{
		{"version", keys.Version},
		{"version_key", keys.VersionKey},
		{AssetKeyConfig, keys.AssetKey},
		{"floor_key", keys.FloorKey},
		{GameCryptoKeyConfig, keys.GameCryptoKey},
		{GameSignKeyConfig, keys.GameSignKey},
		{KeysAtConfig, now},
		{KeysSourceConfig, meta.Source},
		{KeysVersionConfig, keys.Version},
		{KeysVersionCodeConfig, versionCode},
	} {
		// 選用金鑰（floor／遊戲 API）本次未驗證時保留舊值，不得清空。
		if kv.v == "" && (kv.k == "floor_key" || kv.k == GameCryptoKeyConfig || kv.k == GameSignKeyConfig) {
			continue
		}
		if err := database.SetOfficialConfig(kv.k, kv.v); err != nil {
			return fmt.Errorf("寫入 official_config.%s: %w", kv.k, err)
		}
	}
	if key, err := deriveGameAssetKey(keys.AssetKey); err == nil {
		if err := database.SetOfficialConfig("asset_key_fp", assetKeyFingerprint(key)); err != nil {
			return fmt.Errorf("寫入 official_config.asset_key_fp: %w", err)
		}
	}
	return nil
}

// KeysStatus 是 `official keys` 的狀態檢視（不含金鑰本體）。
type KeysStatus struct {
	Version          string `json:"version"`
	VersionSource    string `json:"version_source"`
	VersionKeySet    bool   `json:"version_key_set"`
	AssetKeySource   string `json:"asset_key_source"`
	AssetKeyFP       string `json:"asset_key_fp,omitempty"`
	FloorKeySource   string `json:"floor_key_source"`
	FloorKeyFP       string `json:"floor_key_fp,omitempty"`
	GameCryptoSource string `json:"game_crypto_source"`
	GameSignSource   string `json:"game_sign_source"`
	KeysAt           string `json:"keys_at,omitempty"`
	KeysSource       string `json:"keys_source,omitempty"`
	KeysVersion      string `json:"keys_version,omitempty"`
	KeysVersionCode  string `json:"keys_version_code,omitempty"`
}

// KeysStatusFromDB 彙整目前生效的金鑰來源（flag 不計；CLI 狀態用）。
func KeysStatusFromDB(database *db.DB) (*KeysStatus, error) {
	st := &KeysStatus{}
	var stored VersionRecord
	if v, ok, _ := database.GetOfficialConfig("version"); ok {
		stored.Version = v
	}
	if k, ok, _ := database.GetOfficialConfig("version_key"); ok {
		stored.VersionKey = k
	}
	st.Version, _, st.VersionSource = ResolveVersion("", "", stored, false)
	st.VersionKeySet = stored.VersionKey != ""
	storedAsset, _, _ := database.GetOfficialConfig(AssetKeyConfig)
	if key, src, err := resolveAssetKey("", storedAsset); err == nil {
		st.AssetKeySource = src
		st.AssetKeyFP = assetKeyFingerprint(key)
	} else {
		st.AssetKeySource = "invalid"
	}
	storedFloor, _, _ := database.GetOfficialConfig("floor_key")
	if key, _, src, err := ResolveFloorKey("", storedFloor); err == nil {
		st.FloorKeySource = src
		st.FloorKeyFP = assetKeyFingerprint(key)
	} else {
		st.FloorKeySource = "unset"
	}
	st.GameCryptoSource = keySource(database, GameCryptoKeyConfig, GameCryptoKeyEnv)
	st.GameSignSource = keySource(database, GameSignKeyConfig, GameSignKeyEnv)
	if v, ok, _ := database.GetOfficialConfig(KeysAtConfig); ok {
		st.KeysAt = v
	}
	if v, ok, _ := database.GetOfficialConfig(KeysSourceConfig); ok {
		st.KeysSource = v
	}
	if v, ok, _ := database.GetOfficialConfig(KeysVersionConfig); ok {
		st.KeysVersion = v
	}
	if v, ok, _ := database.GetOfficialConfig(KeysVersionCodeConfig); ok {
		st.KeysVersionCode = v
	}
	return st, nil
}

// keySource 回報單一遊戲金鑰的生效來源（db > env > unset）。
func keySource(database *db.DB, dbKey, envKey string) string {
	if database != nil {
		if v, ok, _ := database.GetOfficialConfig(dbKey); ok && strings.TrimSpace(v) != "" {
			return "db"
		}
	}
	if envOr(envKey) != "" {
		return "env"
	}
	return "unset"
}

// ───────────────────────── 編排 ─────────────────────────

// AutoKeysResult 是一次自動抽取的結果（不含金鑰本體，可安全輸出）。
type AutoKeysResult struct {
	Version          string         `json:"version"`
	PreviousVersion  string         `json:"previous_version,omitempty"`
	VersionCode      int            `json:"version_code,omitempty"`
	UpToDate         bool           `json:"up_to_date,omitempty"`
	Applied          bool           `json:"applied"`
	GameDeferred     bool           `json:"game_deferred,omitempty"`
	Candidates       map[string]int `json:"candidates,omitempty"`
	VersionKeyProbes int            `json:"version_key_probes,omitempty"`
	AssetKeyProbes   int            `json:"asset_key_probes,omitempty"`
	FloorKeyProbes   int            `json:"floor_key_probes,omitempty"`
	GameKeyProbes    int            `json:"game_key_probes,omitempty"`
	FloorKeySet      bool           `json:"floor_key_set"`
	GameKeysSet      bool           `json:"game_keys_set"`
	AssetKeyFP       string         `json:"asset_key_fp,omitempty"`
	Warnings         []string       `json:"warnings,omitempty"`
}

// ApplyCandidatesOptions 是「驗證候選→套用」的設定。
type ApplyCandidatesOptions struct {
	DBPath         string
	CandidatesPath string // tos-keys extract 的輸出
	Force          bool   // 版本未高於設定時仍驗證並套用（修復金鑰用）
	Client         *http.Client
	// LoginConfigsBase 覆寫 loginConfigs 基底 URL（測試用）。
	LoginConfigsBase string
	Logf             func(format string, args ...any)
}

// ApplyCandidates 讀取 tos-keys 的候選 JSON，版本比較（未高於設定且非 Force
// 即結束）後以 oracle 驗證並寫入 official_config。
func ApplyCandidates(ctx context.Context, opts ApplyCandidatesOptions) (*AutoKeysResult, error) {
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if strings.TrimSpace(opts.DBPath) == "" {
		return nil, fmt.Errorf("缺少 DBPath")
	}
	if strings.TrimSpace(opts.CandidatesPath) == "" {
		return nil, fmt.Errorf("缺少候選檔路徑")
	}
	cf, err := LoadCandidatesFile(opts.CandidatesPath)
	if err != nil {
		return nil, err
	}
	res := &AutoKeysResult{
		Version:     cf.Version,
		VersionCode: cf.VersionCode,
		Candidates: map[string]int{
			"version_key": len(cf.Candidates.VersionKeys),
			"asset_key":   len(cf.Candidates.AssetKeys),
			"floor_key":   len(cf.Candidates.FloorKeys),
			"crypto":      len(cf.Candidates.CryptoKeys),
			"sign":        len(cf.Candidates.SignKeys),
		},
	}
	if d, derr := db.OpenQuery(opts.DBPath); derr == nil {
		if v, ok, _ := d.GetOfficialConfig("version"); ok {
			res.PreviousVersion = v
		}
		d.Close()
	}
	if res.PreviousVersion != "" && !opts.Force && CompareVersions(cf.Version, res.PreviousVersion) <= 0 {
		res.UpToDate = true
		logf("official keys：候選版本 %s 未高於設定 %s（抽取來源可能尚未更新；略過）", cf.Version, res.PreviousVersion)
		return res, nil
	}

	val, err := ValidateKeyCandidates(ctx, &cf.Candidates, KeyValidateOptions{
		Client: opts.Client, Version: cf.Version, LoginConfigsBase: opts.LoginConfigsBase, Logf: logf,
	})
	if err != nil {
		return nil, err
	}
	res.VersionKeyProbes = val.VersionKeyProbes
	res.AssetKeyProbes = val.AssetKeyProbes
	res.FloorKeyProbes = val.FloorKeyProbes
	res.GameKeyProbes = val.GameKeyProbes
	res.GameDeferred = val.GameDeferred
	res.FloorKeySet = val.Keys.FloorKey != ""
	res.GameKeysSet = val.Keys.GameCryptoKey != ""
	res.Warnings = val.Warnings
	if key, derr := deriveGameAssetKey(val.Keys.AssetKey); derr == nil {
		res.AssetKeyFP = assetKeyFingerprint(key)
	}

	database, derr := db.Open(opts.DBPath)
	if derr != nil {
		return nil, fmt.Errorf("開啟資料庫: %w", derr)
	}
	defer database.Close()
	if err := ApplyKeySet(database, val.Keys, KeyApplyMeta{Source: cf.Source, VersionCode: cf.VersionCode}); err != nil {
		return nil, err
	}
	res.Applied = true
	logf("official keys：已套用（版本 %s，floorKey %v、遊戲金鑰 %v）", val.Keys.Version, res.FloorKeySet, res.GameKeysSet)
	return res, nil
}
