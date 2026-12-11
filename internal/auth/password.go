// argon2id 密碼雜湊（design-spec §5）：m=32MiB、t=3、p=1，全域併發上限 2。
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemory  = 32 * 1024 // KiB＝32MiB
	argonTime    = 3
	argonThreads = 1
	argonKeyLen  = 32
	argonSaltLen = 16
)

// argon2 每次雜湊需 32MiB 記憶體；1 vCPU 上限制 2 個併發，避免登入風暴打爆機器。
var argonSem = make(chan struct{}, 2)

// HashPassword 以 argon2id 產生編碼字串（PHC 格式）。
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: 產生 salt: %w", err)
	}
	argonSem <- struct{}{}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	<-argonSem
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword 驗證密碼是否符合編碼字串（常數時間比較）。
// 雜湊參數由編碼字串決定，因此日後調整 argonMemory 等常數不影響舊雜湊。
func VerifyPassword(encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("auth: 無法解析密碼雜湊")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return false, fmt.Errorf("auth: 解析雜湊版本: %w", err)
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, fmt.Errorf("auth: 解析雜湊參數: %w", err)
	}
	if m == 0 || m > 256*1024 || t == 0 || t > 16 || p == 0 {
		return false, errors.New("auth: 雜湊參數超出合理範圍")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return false, errors.New("auth: 無法解析雜湊 salt")
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) == 0 || len(want) > 64 {
		return false, errors.New("auth: 無法解析雜湊值")
	}
	argonSem <- struct{}{}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	<-argonSem
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// ValidatePassword 檢查密碼政策（≥10 字元、上限 1024）。
func ValidatePassword(password string) error {
	n := len([]rune(password))
	if n < 10 {
		return errors.New("auth: 密碼需至少 10 個字元")
	}
	if n > 1024 {
		return errors.New("auth: 密碼過長")
	}
	return nil
}
