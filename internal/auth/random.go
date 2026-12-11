// 憑證產生與雜湊的基礎工具：API token、session id、Crockford 邀請碼/恢復碼。
// 資料庫只存 SHA-256 雜湊；明碼僅在建立當下回傳一次。
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// crockford 是 Crockford Base32 字母表（排除 I/L/O/U，避免手抄混淆）。
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// randomCrockford 產生 n 個字元的代碼。每字元取 5 bit（256%32==0，無取模偏差）。
func randomCrockford(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: 產生隨機碼: %w", err)
	}
	out := make([]byte, n)
	for i, b := range buf {
		out[i] = crockford[b%32]
	}
	return string(out), nil
}

// normalizeCode 將使用者輸入的邀請碼/恢復碼正規化：
// 去除空白與連字號、轉大寫、O→0、I/L→1（Crockford 慣例）。
func normalizeCode(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case ' ', '-', '_':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// hashSecret 回傳明碼憑證的 SHA-256 十六進位雜湊（token／session／邀請碼／恢復碼共用）。
func hashSecret(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// newAPIToken 產生 tos_ 前綴的 API token；回傳 (明碼, SHA-256, 顯示前綴)。
func newAPIToken() (raw, hash, prefix string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", "", fmt.Errorf("auth: 產生 token: %w", err)
	}
	raw = "tos_" + base64.RawURLEncoding.EncodeToString(buf)
	hash = hashSecret(raw)
	prefix = raw
	if len(prefix) > 12 {
		prefix = prefix[:12]
	}
	return raw, hash, prefix, nil
}

// newSessionID 產生 web session 明碼（32 bytes base64url）。
func newSessionID() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: 產生 session: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
