package secure

import (
	"bytes"
	"testing"
)

func TestSealOpenRoundTrip(t *testing.T) {
	key := DeriveKey([]byte("master-key-0123456789abcdef012345"), "checkup-token")
	blob, err := Seal(key, "checkup-token-value-123")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	got, err := Open(key, blob)
	if err != nil || got != "checkup-token-value-123" {
		t.Fatalf("Open = %q, err=%v", got, err)
	}
	// 每次 nonce 不同
	blob2, _ := Seal(key, "checkup-token-value-123")
	if bytes.Equal(blob, blob2) {
		t.Fatal("兩次 Seal 不應相同（nonce 須隨機）")
	}
	// 錯誤金鑰
	other := DeriveKey([]byte("master-key-0123456789abcdef012345"), "other")
	if _, err := Open(other, blob); err == nil {
		t.Fatal("錯誤金鑰應解密失敗")
	}
	// 竄改密文
	bad := append([]byte(nil), blob...)
	bad[len(bad)-1] ^= 0xFF
	if _, err := Open(key, bad); err == nil {
		t.Fatal("竄改密文應解密失敗")
	}
}

func TestSealRejectsBadKey(t *testing.T) {
	if _, err := Seal([]byte("short"), "x"); err == nil {
		t.Fatal("非 32-byte 金鑰應被拒")
	}
}
