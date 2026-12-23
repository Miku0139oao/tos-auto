package official

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// 資料版本常數（2026.701）。換版時更新此處或改用 env／旗標覆寫。
const (
	DefaultVersion          = "2026.701"
	DefaultVersionKey       = "ZTdhOTc1YjliYzQx"
	DefaultBundleID         = "com.madhead.tos.zh"
	DefaultLoginConfigsBase = "https://cf.tosconfig.com/loginConfigs"

	// DefaultAssetKey 是客戶端內嵌的 GameAssetKey（外層 base64 字串）。
	// 使用者已同意將此常數放在公開 repo；仍可用 TOS_OFFICIAL_ASSET_KEY／--asset-key 覆寫。
	DefaultAssetKey = "OVpHUW9WWHlSa1lHdC9FajJIOFhzNFZYZmJVN3hBa2t2NUY0REpwblVFVD0="

	// secretKeyLiteral 是 loginConfigs 檔名公式的內嵌常數（反向後參與 MD5）。
	secretKeyLiteral = "0gRwgKAFYfURffPfkS19"
)

// VersionRecord 是已存的版本設定（通常來自 official_config）。
type VersionRecord struct {
	Version    string
	VersionKey string
}

var versionFromURLRe = regexp.MustCompile(`/(\d{4}\.\d+)-([A-Za-z0-9]+)/`)

// BuildLoginConfigsURL 依客戶端公式組出 loginConfigs URL：
// {base}/{bundle}/{version}-{versionKey}/{md5(secret)}.json
func BuildLoginConfigsURL(base, bundle, version, versionKey string) string {
	if base == "" {
		base = DefaultLoginConfigsBase
	}
	base = strings.TrimRight(base, "/")
	return fmt.Sprintf("%s/%s/%s-%s/%s.json",
		base, bundle, version, versionKey, loginConfigsFileName(bundle, version, versionKey))
}

// loginConfigsFileName 是逆向自客戶端的檔名公式：
// MD5(reverse(secretKeyLiteral) + "/" + version + "/" + versionKey + "/" + bundle)。
func loginConfigsFileName(bundle, version, versionKey string) string {
	secret := reverseString(secretKeyLiteral) + "/" + version + "/" + versionKey + "/" + bundle
	sum := md5.Sum([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// inferVersionFromURL 從 gameAsset URL 路徑推回版本（如 /2026.701-ZTdhOTc1YjliYzQx/）。
// 只在呼叫端沒有版本設定又直接給 URL 時使用；推不出來回空字串。
func inferVersionFromURL(rawURL string) (version, versionKey string) {
	m := versionFromURLRe.FindStringSubmatch(rawURL)
	if len(m) == 3 {
		return m[1], m[2]
	}
	return "", ""
}

func envOr(key string) string { return strings.TrimSpace(os.Getenv(key)) }

// resolveVersionField 依序取 flag > env > stored > builtin。
func resolveVersionField(flag, env, stored, builtin string) string {
	switch {
	case flag != "":
		return flag
	case env != "":
		return env
	case stored != "":
		return stored
	case builtin != "":
		return builtin
	}
	return ""
}

// ResolveVersion 依序：flag > env（TOS_OFFICIAL_VERSION／_VERSION_KEY）> 已存 DB 值；
// allowBuiltin=true（僅 CLI offline 抓取）時最後落 DefaultVersion／DefaultVersionKey。
// 回傳 source 標示來源（flag|env|db|default）；全部未設定回空字串與 ""。
func ResolveVersion(flagVersion, flagKey string, stored VersionRecord, allowBuiltin bool) (version, versionKey, source string) {
	builtinV, builtinK := "", ""
	if allowBuiltin {
		builtinV, builtinK = DefaultVersion, DefaultVersionKey
	}
	envV, envK := envOr("TOS_OFFICIAL_VERSION"), envOr("TOS_OFFICIAL_VERSION_KEY")
	version = resolveVersionField(flagVersion, envV, stored.Version, builtinV)
	versionKey = resolveVersionField(flagKey, envK, stored.VersionKey, builtinK)

	switch {
	case flagVersion != "" || flagKey != "":
		source = "flag"
	case envV != "" || envK != "":
		source = "env"
	case stored.Version != "" || stored.VersionKey != "":
		source = "db"
	case allowBuiltin:
		source = "default"
	}
	if version == "" && versionKey == "" {
		return "", "", ""
	}
	return version, versionKey, source
}

// resolveAssetKey 依序取 flag > TOS_OFFICIAL_ASSET_KEY > 已存值（official_config
// asset_key）> DefaultAssetKey，並推導為 32-byte 金鑰。
func resolveAssetKey(flag, stored string) (key []byte, source string, err error) {
	encoded := strings.TrimSpace(flag)
	source = "flag"
	if encoded == "" {
		encoded = envOr("TOS_OFFICIAL_ASSET_KEY")
		source = "env"
	}
	if encoded == "" {
		encoded = strings.TrimSpace(stored)
		source = "db"
	}
	if encoded == "" {
		encoded = DefaultAssetKey
		source = "default"
	}
	key, err = deriveGameAssetKey(encoded)
	if err != nil {
		return nil, source, fmt.Errorf("解析 GameAssetKey（來源 %s）: %w", source, err)
	}
	return key, source, nil
}

// ResolveGameAssetKey 是 resolveAssetKey 的公開入口：依 flag > TOS_OFFICIAL_ASSET_KEY >
// stored > DefaultAssetKey 解析並推導 32-byte GameAssetKey。給卡片圖等需要自行
// 下載／解密官方表的套件共用（例如 internal/cardimage 的 patchInfo 備援）。
func ResolveGameAssetKey(flag, stored string) (key []byte, source string, err error) {
	return resolveAssetKey(flag, stored)
}

// StoredAssetKeyFromDB 讀取 official_config.asset_key（自動抽取落庫的值）；
// 空值或讀取失敗回空字串。
func StoredAssetKeyFromDB(database *db.DB) string {
	if database == nil {
		return ""
	}
	if v, ok, _ := database.GetOfficialConfig(AssetKeyConfig); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// resolveSource 依序取 flag（Options.Source）> TOS_OFFICIAL_SOURCE。
func resolveSource(flag string) string {
	if flag != "" {
		return flag
	}
	return envOr("TOS_OFFICIAL_SOURCE")
}

// ConfiguredSource 回傳目前生效的來源設定（flag > TOS_OFFICIAL_SOURCE），供
// refresh 階段判斷 skip 語義——必須與 Fetch 內部一致，否則 env 設定的來源
// 會被當成「線上模式」而誤抓地板線。
func ConfiguredSource(flag string) string {
	return resolveSource(flag)
}
