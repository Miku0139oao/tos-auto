// Package official 負責抓取、解密與匯入《神魔之塔》官方 gameAsset 資料（第二資料來源）。
//
// 資料流：loginConfigs（版本索引）→ gameAsset 索引（225 張表）→ 逐表下載
// base64＋ChaCha20 密文 → 解密後明文 JSON → 匯入 official_* 原始表。
// 本套件只寫 official_* 表與 meta.official_* 鍵，不碰 wiki 的 cards／skills／stages／
// team_skills／FTS／tags／aliases；解密後內容僅保存在本機 DB 與 data/（不進 git）。
package official

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/chacha20"
)

// ErrNotJSON 表示解密後的明文不是 JSON（金鑰或格式可能已變更）。
var ErrNotJSON = errors.New("官方資產解密後不是 JSON（格式可能已變更）")

const gameAssetKeyLen = 32

// deriveGameAssetKey 依客戶端邏輯推導 GameAssetKey：
// 外層 base64 → 44 個 UTF-8 字元 → 前 21 字反轉、接著 22 字反轉（最後一字不動）
// → 內層 base64 → 32 bytes。
func deriveGameAssetKey(encoded string) ([]byte, error) {
	outer, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, fmt.Errorf("金鑰外層 base64 解碼失敗: %w", err)
	}
	s := string(outer)
	if len(s) != 44 {
		return nil, fmt.Errorf("金鑰外層長度 %d != 44", len(s))
	}
	transformed := reverseString(s[:21]) + reverseString(s[21:43]) + s[43:]
	inner, err := base64.StdEncoding.DecodeString(transformed)
	if err != nil {
		return nil, fmt.Errorf("金鑰內層 base64 解碼失敗: %w", err)
	}
	if len(inner) != gameAssetKeyLen {
		return nil, fmt.Errorf("金鑰長度 %d != %d", len(inner), gameAssetKeyLen)
	}
	return inner, nil
}

func reverseString(s string) string {
	b := []byte(s)
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

// assetKeyFingerprint 回傳不含金鑰明文的指紋（sha256 前 16 碼）。
func assetKeyFingerprint(key []byte) string {
	sum := sha256.Sum256(key)
	return "sha256:" + hex.EncodeToString(sum[:])[:16]
}

// nonceForCipherLen 產生 x/crypto ChaCha20 的 12-byte nonce（RFC 7539 佈局）。
// 遊戲使用原始 DJB 佈局：8-byte nonce = LE32(cipherLen)‖4×00、64-bit counter=0；
// 在 counter=0 下，nonce12 = 4×00‖LE32(cipherLen)‖4×00 會得到完全相同的 state
// （x/crypto：state[12]=counter、state[13..15]=nonce）。payload 遠低於 2^32 blocks。
func nonceForCipherLen(cipherLen int) [12]byte {
	var nonce [12]byte
	binary.LittleEndian.PutUint32(nonce[4:8], uint32(cipherLen))
	return nonce
}

// chachaXOR 以 x/crypto/chacha20 對 in 做 XOR（回傳新 slice，不改動輸入）。
func chachaXOR(key []byte, nonce [12]byte, in []byte) ([]byte, error) {
	if len(key) != chacha20.KeySize {
		return nil, fmt.Errorf("ChaCha20 金鑰長度 %d != %d", len(key), chacha20.KeySize)
	}
	c, err := chacha20.NewUnauthenticatedCipher(key, nonce[:])
	if err != nil {
		return nil, fmt.Errorf("建立 ChaCha20 cipher: %w", err)
	}
	out := make([]byte, len(in))
	c.XORKeyStream(out, in)
	return out, nil
}

// DecryptGameAsset 解密一張 gameAsset 表（ciphertext 為 base64 解碼後、未經解密的位元組）。
// nonce 由密文長度決定；明文首個非空白字元必須是 { 或 [。
func DecryptGameAsset(key, ciphertext []byte) ([]byte, error) {
	out, err := chachaXOR(key, nonceForCipherLen(len(ciphertext)), ciphertext)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimLeft(out, " \t\r\n")
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return nil, ErrNotJSON
	}
	return out, nil
}
