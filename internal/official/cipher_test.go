package official

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func testKey() []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	return key
}

// TestChachaXORKnownVector 以已知 keystream 釘死 DJB 佈局等價性：
// key=00..1f、nonce=全零（counter=0）的前 64 bytes keystream。
func TestChachaXORKnownVector(t *testing.T) {
	const want = "39fd2b7dd9c5196a8dbd0377b8dc4a498a35d86fbcde6accb2cc7d4cd8ea2492" +
		"2b23cce7a26023ab3f0eef693ac87f64258235eab1f7a32dc22762a0485b410c"
	var nonce [12]byte
	out, err := chachaXOR(testKey(), nonce, make([]byte, 64))
	if err != nil {
		t.Fatalf("chachaXOR: %v", err)
	}
	if got := hex.EncodeToString(out); got != want {
		t.Fatalf("keystream = %s，want %s", got, want)
	}
}

// TestChachaXORTranslation 驗證 12-byte nonce 佈局與遊戲的 8-byte nonce 等價：
// nonce12 = 4×00 ‖ LE32(cipherLen) ‖ 4×00 的前 16 bytes keystream 為已知值。
func TestChachaXORTranslation(t *testing.T) {
	nonce := nonceForCipherLen(64)
	out, err := chachaXOR(testKey(), nonce, make([]byte, 16))
	if err != nil {
		t.Fatalf("chachaXOR: %v", err)
	}
	if got := hex.EncodeToString(out); got != "1a70b9ef5736e9041b0024527c25027c" {
		t.Fatalf("translated keystream = %s", got)
	}
}

func TestNonceForCipherLen(t *testing.T) {
	cases := []struct {
		n    int
		want [12]byte
	}{
		{0, [12]byte{}},
		{1, [12]byte{0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0}},
		{64, [12]byte{0, 0, 0, 0, 0x40, 0, 0, 0, 0, 0, 0, 0}},
		{0x01020304, [12]byte{0, 0, 0, 0, 0x04, 0x03, 0x02, 0x01, 0, 0, 0, 0}},
	}
	for _, c := range cases {
		if got := nonceForCipherLen(c.n); got != c.want {
			t.Errorf("nonceForCipherLen(%d) = %x，want %x", c.n, got, c.want)
		}
	}
}

// encodeGameAssetKey 以推導公式的反向操作包裝 32-byte 金鑰（測試端合成用）。
func encodeGameAssetKey(key []byte) string {
	inner := base64.StdEncoding.EncodeToString(key)
	outer := reverseString(inner[:21]) + reverseString(inner[21:43]) + inner[43:]
	return base64.StdEncoding.EncodeToString([]byte(outer))
}

func TestDeriveGameAssetKey(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i * 7)
	}
	got, err := deriveGameAssetKey(encodeGameAssetKey(key))
	if err != nil {
		t.Fatalf("deriveGameAssetKey: %v", err)
	}
	if !bytes.Equal(got, key) {
		t.Fatalf("round-trip 金鑰 = %x，want %x", got, key)
	}
	// 內建金鑰必須推導出 2026.701 的 32 bytes。
	builtin, err := deriveGameAssetKey(DefaultAssetKey)
	if err != nil {
		t.Fatalf("內建金鑰: %v", err)
	}
	if hex.EncodeToString(builtin) != "b17f07da313fb466244725d5a10199f531149e9243e05e6f924031ed46df5d5e" {
		t.Fatalf("內建金鑰 = %x", builtin)
	}
	if _, err := deriveGameAssetKey("not-base64!"); err == nil {
		t.Fatal("非法 base64 應回錯")
	}
	if _, err := deriveGameAssetKey(base64.StdEncoding.EncodeToString([]byte("short"))); err == nil {
		t.Fatal("長度錯誤應回錯")
	}
}

func TestAssetKeyFingerprint(t *testing.T) {
	fp := assetKeyFingerprint(testKey())
	if !strings.HasPrefix(fp, "sha256:") || len(fp) != len("sha256:")+16 {
		t.Fatalf("指紋格式錯誤: %q", fp)
	}
	if strings.Contains(fp, hex.EncodeToString(testKey())) {
		t.Fatalf("指紋不應含金鑰明文: %q", fp)
	}
}

func TestDecryptGameAssetRoundTrip(t *testing.T) {
	key := testKey()
	base := []byte(`{"data":["測試 中文 UTF-8"]}`)
	for _, size := range []int{1, 63, 64, 65, 10000} {
		plain := make([]byte, size)
		copy(plain, base)
		for i := len(base); i < size; i++ {
			plain[i] = ' '
		}
		if size > 0 && plain[0] != '{' {
			plain[0] = '{'
		}
		nonce := nonceForCipherLen(len(plain))
		ciphertext, err := chachaXOR(key, nonce, plain)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecryptGameAsset(key, ciphertext)
		if err != nil {
			t.Fatalf("size %d 解密失敗: %v", size, err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("size %d 明文不符", size)
		}
	}
}

func TestDecryptGameAssetRejectsNonJSON(t *testing.T) {
	key := testKey()
	plain := []byte("not json at all")
	nonce := nonceForCipherLen(len(plain))
	ciphertext, err := chachaXOR(key, nonce, plain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecryptGameAsset(key, ciphertext); !errors.Is(err, ErrNotJSON) {
		t.Fatalf("want ErrNotJSON, got %v", err)
	}
	if _, err := DecryptGameAsset(key, nil); !errors.Is(err, ErrNotJSON) {
		t.Fatalf("空密文 want ErrNotJSON, got %v", err)
	}
}

// 確保 JSON 物件列的解析行為（columns.go 的物件表路徑）符合預期。
func TestDecodeJSONObjectRow(t *testing.T) {
	raw := `{"monsterId": 1, "targetMonsterId": 2, "recipes": [{"recipeId": 1}], "startTime": null}`
	rv, err := DecodeRow("monsterEvolutionInfo", raw)
	if err != nil {
		t.Fatal(err)
	}
	if rv.DecodeError != "" {
		t.Fatalf("DecodeError = %q", rv.DecodeError)
	}
	if got := RowID("monsterEvolutionInfo", raw); got != 1 {
		t.Fatalf("RowID = %d，want 1", got)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		t.Fatal(err)
	}
}
