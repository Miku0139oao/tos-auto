// Package secure 提供伺服器端機密的對稱加密（AES-256-GCM）與用途隔離的金鑰派生。
// 目前用於：(1) 帳號中心健檢綁定 token 的加密落庫（主金鑰由服務的 StateKey 派生，
// 每筆密文使用獨立 nonce）；(2) GET /api/session 短效 MCP token 的 HMAC 金鑰
// （同樣由 StateKey 派生，但使用不同用途標籤）。
package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

// DeriveKey 由主金鑰與用途標籤派生 32-byte 金鑰（供 AES-256-GCM 或 HMAC-SHA256 使用）。
// 不同用途標籤得到互不相關的金鑰；變更派生格式會讓既有密文與已簽發 token 全部失效。
func DeriveKey(master []byte, purpose string) []byte {
	h := sha256.New()
	h.Write([]byte("tos-ai/secure/v1\x00"))
	h.Write([]byte(purpose))
	h.Write([]byte{0})
	h.Write(master)
	return h.Sum(nil)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("secure: 金鑰長度須為 32 bytes（實際 %d）", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Seal 以 AES-256-GCM 加密 plaintext；輸出格式為 nonce||ciphertext（含 GCM tag）。
func Seal(key []byte, plaintext string) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, []byte(plaintext), nil), nil
}

// Open 解密 Seal 的輸出；金鑰錯誤或密文被竄改時回傳錯誤。
func Open(key, blob []byte) (string, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	ns := gcm.NonceSize()
	if len(blob) < ns+1 {
		return "", errors.New("secure: 密文長度不足")
	}
	pt, err := gcm.Open(nil, blob[:ns], blob[ns:], nil)
	if err != nil {
		return "", errors.New("secure: 解密失敗（金鑰不符或密文毀損）")
	}
	return string(pt), nil
}
