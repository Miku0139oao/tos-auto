package official

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// TestGenerateGameAPIHash 驗證 GenerateApiHash 公式（與客戶端逆向結果一致；
// 測試向量由獨立 Python 實作產生）。
func TestGenerateGameAPIHash(t *testing.T) {
	cases := []struct{ in, want string }{
		{"hello", "aefa6c5bffe3a6492fe9d00e02a43f02"},
		{"v2/user/login", "4cc02c7b7d8fe579d6f9fd49e28e90ba"},
		{"abc", "adbfa5d251d337a934fa26b3d0520268"},
	}
	for _, c := range cases {
		if got := GenerateGameAPIHash(c.in); got != c.want {
			t.Errorf("GenerateGameAPIHash(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

// TestFoldGameKey 驗證 fold（XOR 前後半）。
func TestFoldGameKey(t *testing.T) {
	raw := make([]byte, 64)
	for i := range raw {
		raw[i] = byte(i)
	}
	key, err := FoldGameKey(raw)
	if err != nil {
		t.Fatalf("FoldGameKey: %v", err)
	}
	if len(key) != 32 {
		t.Fatalf("len = %d, want 32", len(key))
	}
	for i := 0; i < 32; i++ {
		if want := raw[i] ^ raw[32+i]; key[i] != want {
			t.Errorf("key[%d] = %#x, want %#x", i, key[i], want)
		}
	}
	if _, err := FoldGameKey([]byte{1, 2, 3}); err == nil {
		t.Error("奇數長度應回錯")
	}
}

// TestBuildGameHeadRoundTrip 以合成金鑰驗證 head 結構：
// base64(IV‖HMAC-SHA256(cipher)‖cipher)，cipher 為 AES-256-CBC(PKCS7(JSON))。
func TestBuildGameHeadRoundTrip(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	params := map[string]string{"platform": "android", "version": "2026.701", "uid": "1"}
	head, err := buildGameHead(key, params)
	if err != nil {
		t.Fatalf("buildGameHead: %v", err)
	}
	packed, err := base64.StdEncoding.DecodeString(head)
	if err != nil {
		t.Fatalf("base64: %v", err)
	}
	iv := packed[:aes.BlockSize]
	mac := packed[aes.BlockSize : aes.BlockSize+sha256.Size]
	cipherText := packed[aes.BlockSize+sha256.Size:]
	if !bytes.Equal(iv, []byte(gameAESIV)) {
		t.Errorf("IV = %q, want %q", iv, gameAESIV)
	}
	h := hmac.New(sha256.New, key)
	h.Write(cipherText)
	if !hmac.Equal(mac, h.Sum(nil)) {
		t.Error("HMAC 不符")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("aes: %v", err)
	}
	plain := make([]byte, len(cipherText))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, cipherText)
	pad := int(plain[len(plain)-1])
	if pad <= 0 || pad > aes.BlockSize {
		t.Fatalf("PKCS7 padding 不合法: %d", pad)
	}
	plain = plain[:len(plain)-pad]
	var got map[string]string
	if err := json.Unmarshal(plain, &got); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	for k, v := range params {
		if got[k] != v {
			t.Errorf("param %s = %q, want %q", k, got[k], v)
		}
	}
}

// TestGameAPILive 是選用的實網測試：需 TOS_OFFICIAL_PREVIEW_LIVE=1 且
// TOS_OFFICIAL_GAME_* 環境變數齊全；以 loginConfigs 的 apiUrl 登入並抓一關，
// 驗證 enemyInfo 非空。預設跳過（CI 不打外網）。
func TestGameAPILive(t *testing.T) {
	if os.Getenv("TOS_OFFICIAL_PREVIEW_LIVE") != "1" {
		t.Skip("未設 TOS_OFFICIAL_PREVIEW_LIVE=1，跳過實網測試")
	}
	if err := GameAPIConfigured(); err != nil {
		t.Skipf("遊戲 API 環境變數未齊全：%v", err)
	}
	apiURL := os.Getenv("TOS_OFFICIAL_GAME_API_URL")
	if apiURL == "" {
		t.Skip("未設 TOS_OFFICIAL_GAME_API_URL（loginConfigs.apiUrl）")
	}
	ver := os.Getenv("TOS_OFFICIAL_VERSION")
	vk := os.Getenv("TOS_OFFICIAL_VERSION_KEY")
	if ver == "" || vk == "" {
		t.Skip("未設 TOS_OFFICIAL_VERSION／TOS_OFFICIAL_VERSION_KEY")
	}
	cfg, err := LoadGameAPIConfig()
	if err != nil {
		t.Fatalf("LoadGameAPIConfig: %v", err)
	}
	client := NewGameAPIClient(apiURL, cfg, GameAPIOptions{Delay: time.Second, Logf: t.Logf})
	client.SetVersion(ver, vk)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	sess, err := client.Login(ctx)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if sess.UID <= 0 || sess.Session == "" || sess.Token == "" {
		t.Fatalf("登入回應不完整：%+v", sess)
	}
	floorID := 4051
	pv, err := client.Preview(ctx, sess, floorID)
	if err != nil {
		t.Fatalf("Preview(%d): %v", floorID, err)
	}
	var enemies []map[string]any
	if err := json.Unmarshal(pv.EnemyInfo, &enemies); err != nil {
		t.Fatalf("enemyInfo: %v", err)
	}
	if len(enemies) == 0 {
		t.Fatalf("floor %d enemyInfo 為空", floorID)
	}
	t.Logf("floor %d：%d 條 enemyInfo、waveSkillInfo=%s", floorID, len(enemies), truncateForLog(pv.WaveSkillInfo, 200))
}
