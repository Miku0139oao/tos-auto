package official

import "testing"

func TestBuildLoginConfigsURL(t *testing.T) {
	got := BuildLoginConfigsURL("https://cf.tosconfig.com/loginConfigs/", DefaultBundleID, DefaultVersion, DefaultVersionKey)
	want := "https://cf.tosconfig.com/loginConfigs/com.madhead.tos.zh/2026.701-ZTdhOTc1YjliYzQx/9631797e0a04b235b5013068b3af5365.json"
	if got != want {
		t.Fatalf("URL = %s\nwant %s", got, want)
	}
	if f := loginConfigsFileName(DefaultBundleID, DefaultVersion, DefaultVersionKey); f != "9631797e0a04b235b5013068b3af5365" {
		t.Fatalf("檔名 = %s", f)
	}
}

func TestResolveVersion(t *testing.T) {
	t.Setenv("TOS_OFFICIAL_VERSION", "")
	t.Setenv("TOS_OFFICIAL_VERSION_KEY", "")
	stored := VersionRecord{Version: "2025.100", VersionKey: "storedkey"}

	// flag > env > DB > builtin
	v, k, src := ResolveVersion("2026.701", "flagkey", stored, true)
	if v != "2026.701" || k != "flagkey" || src != "flag" {
		t.Fatalf("flag 優先失敗: %q %q %q", v, k, src)
	}

	t.Setenv("TOS_OFFICIAL_VERSION", "2025.200")
	t.Setenv("TOS_OFFICIAL_VERSION_KEY", "envkey")
	v, k, src = ResolveVersion("", "", stored, true)
	if v != "2025.200" || k != "envkey" || src != "env" {
		t.Fatalf("env 優先失敗: %q %q %q", v, k, src)
	}

	t.Setenv("TOS_OFFICIAL_VERSION", "")
	t.Setenv("TOS_OFFICIAL_VERSION_KEY", "")
	v, k, src = ResolveVersion("", "", stored, true)
	if v != "2025.100" || k != "storedkey" || src != "db" {
		t.Fatalf("DB 優先失敗: %q %q %q", v, k, src)
	}

	// 內建預設只在 allowBuiltin=true 時使用（CLI fetch）；refresh 不用。
	if v, k, src := ResolveVersion("", "", VersionRecord{}, false); v != "" || k != "" || src != "" {
		t.Fatalf("未設定且 allowBuiltin=false 應回空: %q %q %q", v, k, src)
	}
	v, k, src = ResolveVersion("", "", VersionRecord{}, true)
	if v != DefaultVersion || k != DefaultVersionKey || src != "default" {
		t.Fatalf("內建預設失敗: %q %q %q", v, k, src)
	}
}

func TestInferVersionFromURL(t *testing.T) {
	v, k := inferVersionFromURL("https://cf.tosconfig.com/gameAssets/com.madhead.tos.zh/2026.701-ZTdhOTc1YjliYzQx/public/x.json")
	if v != "2026.701" || k != "ZTdhOTc1YjliYzQx" {
		t.Fatalf("推回版本失敗: %q %q", v, k)
	}
	if v, k := inferVersionFromURL("https://example.com/nothing"); v != "" || k != "" {
		t.Fatalf("不應推出版本: %q %q", v, k)
	}
}

func TestResolveAssetKey(t *testing.T) {
	t.Setenv("TOS_OFFICIAL_ASSET_KEY", "")
	key, src, err := resolveAssetKey("", "")
	if err != nil || src != "default" || len(key) != 32 {
		t.Fatalf("預設金鑰: len=%d src=%s err=%v", len(key), src, err)
	}
	encoded := encodeGameAssetKey(testKey())
	key, src, err = resolveAssetKey(encoded, "")
	if err != nil || src != "flag" || len(key) != 32 {
		t.Fatalf("flag 金鑰: len=%d src=%s err=%v", len(key), src, err)
	}
	t.Setenv("TOS_OFFICIAL_ASSET_KEY", encoded)
	key, src, err = resolveAssetKey("", "")
	if err != nil || src != "env" || len(key) != 32 {
		t.Fatalf("env 金鑰: len=%d src=%s err=%v", len(key), src, err)
	}
	// env 未設定時，已存 DB 值優先於內建預設（自動抽取落庫）。
	t.Setenv("TOS_OFFICIAL_ASSET_KEY", "")
	stored := encodeGameAssetKey(testKey())
	key, src, err = resolveAssetKey("", stored)
	if err != nil || src != "db" || len(key) != 32 {
		t.Fatalf("DB 金鑰: len=%d src=%s err=%v", len(key), src, err)
	}
}
