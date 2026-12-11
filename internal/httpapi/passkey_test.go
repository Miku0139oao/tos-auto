package httpapi

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/fxamacker/cbor/v2"
)

// softAuthenticator 以純 Go ECDSA P-256 在記憶體模擬 WebAuthn 驗證器（"none" attestation）。
type softAuthenticator struct {
	priv   *ecdsa.PrivateKey
	credID []byte
	count  uint32
}

func newSoftAuthenticator(t *testing.T) *softAuthenticator {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	cid := make([]byte, 16)
	if _, err := rand.Read(cid); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	return &softAuthenticator{priv: priv, credID: cid}
}

func (a *softAuthenticator) makeRegistration(t *testing.T, rpID, origin, challengeB64 string) []byte {
	t.Helper()
	x := make([]byte, 32)
	y := make([]byte, 32)
	a.priv.PublicKey.X.FillBytes(x)
	a.priv.PublicKey.Y.FillBytes(y)

	coseKey, err := cbor.Marshal(map[int]any{
		1:  2,  // kty: EC2
		3:  -7, // alg: ES256
		-1: 1,  // crv: P-256
		-2: x,
		-3: y,
	})
	if err != nil {
		t.Fatalf("cbor.Marshal coseKey: %v", err)
	}

	a.count++
	rpHash := sha256.Sum256([]byte(rpID))
	var authData bytes.Buffer
	authData.Write(rpHash[:])
	authData.WriteByte(0x45) // UP(0x01) | UV(0x04) | AT(0x40)
	_ = binary.Write(&authData, binary.BigEndian, a.count)
	authData.Write(make([]byte, 16)) // AAGUID
	_ = binary.Write(&authData, binary.BigEndian, uint16(len(a.credID)))
	authData.Write(a.credID)
	authData.Write(coseKey)

	attObj, err := cbor.Marshal(map[string]any{
		"fmt":      "none",
		"attStmt":  map[string]any{},
		"authData": authData.Bytes(),
	})
	if err != nil {
		t.Fatalf("cbor.Marshal attObj: %v", err)
	}

	clientData, _ := json.Marshal(map[string]any{
		"type":        "webauthn.create",
		"challenge":   challengeB64,
		"origin":      origin,
		"crossOrigin": false,
	})

	idB64 := base64.RawURLEncoding.EncodeToString(a.credID)
	body, _ := json.Marshal(map[string]any{
		"id":                      idB64,
		"rawId":                   idB64,
		"type":                    "public-key",
		"authenticatorAttachment": "platform",
		"response": map[string]any{
			"attestationObject": base64.RawURLEncoding.EncodeToString(attObj),
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientData),
			"transports":        []string{"internal", "hybrid"},
		},
	})
	return body
}

func (a *softAuthenticator) makeAssertion(t *testing.T, rpID, origin, challengeB64 string, userHandle []byte) []byte {
	t.Helper()
	a.count++
	rpHash := sha256.Sum256([]byte(rpID))
	var authData bytes.Buffer
	authData.Write(rpHash[:])
	authData.WriteByte(0x05) // UP(0x01) | UV(0x04)
	_ = binary.Write(&authData, binary.BigEndian, a.count)

	clientData, _ := json.Marshal(map[string]any{
		"type":        "webauthn.get",
		"challenge":   challengeB64,
		"origin":      origin,
		"crossOrigin": false,
	})
	cdHash := sha256.Sum256(clientData)
	signed := append(append([]byte(nil), authData.Bytes()...), cdHash[:]...)
	sigDigest := sha256.Sum256(signed)
	sig, err := ecdsa.SignASN1(rand.Reader, a.priv, sigDigest[:])
	if err != nil {
		t.Fatalf("SignASN1: %v", err)
	}

	idB64 := base64.RawURLEncoding.EncodeToString(a.credID)
	body, _ := json.Marshal(map[string]any{
		"id":                      idB64,
		"rawId":                   idB64,
		"type":                    "public-key",
		"authenticatorAttachment": "platform",
		"response": map[string]any{
			"authenticatorData": base64.RawURLEncoding.EncodeToString(authData.Bytes()),
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientData),
			"signature":         base64.RawURLEncoding.EncodeToString(sig),
			"userHandle":        base64.RawURLEncoding.EncodeToString(userHandle),
		},
	})
	return body
}

func postPasskeyJSON(t *testing.T, e *testEnv, path, csrf string, body []byte) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.ts.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw := bodyOf(t, resp)
	return resp, []byte(raw)
}

func TestPasskeyRegisterLoginDeleteAndReplay(t *testing.T) {
	var e *testEnv
	e = newTestEnv(t, func(cfg *Config) {
		// Origin 會等於 httptest.Server URL；先給預設，建好 ts 後再覆寫測試環境 RP 設定不實際，
		// 因此測試先用 localhost origin/RPID 配自訂 Host/Origin，或直接建 testEnv 後補 WebAuthn。
		cfg.WebAuthnRPID = "tos-test.local"
		cfg.WebAuthnOrigins = []string{"https://tos-test.local"}
	})
	const rpID = "tos-test.local"
	const origin = "https://tos-test.local"

	// 建立測試使用者並密碼登入取得 session + CSRF
	hash, err := auth.HashPassword("StrongPass#2026")
	if err != nil {
		t.Fatal(err)
	}
	u, err := e.auth.CreateUser(auth.CreateUserParams{
		Username: "pkuser", Email: "pk@example.com", PasswordHash: hash,
	})
	if err != nil {
		t.Fatal(err)
	}
	loginPage := bodyOf(t, e.get(t, "/account/login"))
	if !strings.Contains(loginPage, `id="pk-login-btn"`) || !strings.Contains(loginPage, `<meta name="csrf-token"`) {
		t.Fatalf("登入頁缺少 Passkey 按鈕或 CSRF meta：\n%s", trunc(loginPage, 500))
	}
	resp := e.postForm(t, "/account/login", url.Values{
		"csrf": {e.csrf(t)}, "username": {"pkuser"}, "password": {"StrongPass#2026"},
	})
	_ = bodyOf(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("登入失敗 = %d", resp.StatusCode)
	}
	csrf := e.csrf(t)

	// 缺少 X-CSRF-Token 必須被拒絕 403
	rBadCSRF, _ := postPasskeyJSON(t, e, "/account/passkey/register/begin", "", []byte(`{"name":"Bad"}`))
	if rBadCSRF.StatusCode != http.StatusForbidden {
		t.Fatalf("無 CSRF header = %d，期望 403", rBadCSRF.StatusCode)
	}

	// 1. 註冊 Passkey (Begin)
	rBegin, beginRaw := postPasskeyJSON(t, e, "/account/passkey/register/begin", csrf, []byte(`{"name":"MacBook Touch ID"}`))
	if rBegin.StatusCode != http.StatusOK {
		t.Fatalf("register/begin = %d: %s", rBegin.StatusCode, string(beginRaw))
	}
	var createOpts struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
			RP        struct {
				ID string `json:"id"`
			} `json:"rp"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(beginRaw, &createOpts); err != nil {
		t.Fatalf("解析 creation options: %v", err)
	}
	if createOpts.PublicKey.RP.ID != rpID || createOpts.PublicKey.Challenge == "" {
		t.Fatalf("creation options 不符：%s", string(beginRaw))
	}

	// 2. 模擬驗證器簽署並完成註冊 (Finish)
	authDev := newSoftAuthenticator(t)
	regPayload := authDev.makeRegistration(t, rpID, origin, createOpts.PublicKey.Challenge)
	rFin, finRaw := postPasskeyJSON(t, e, "/account/passkey/register/finish", csrf, regPayload)
	if rFin.StatusCode != http.StatusOK {
		t.Fatalf("register/finish = %d: %s", rFin.StatusCode, string(finRaw))
	}

	// 同一個註冊挑戰重放必須被拒（單次使用）
	rReplay, _ := postPasskeyJSON(t, e, "/account/passkey/register/finish", csrf, regPayload)
	if rReplay.StatusCode != http.StatusBadRequest {
		t.Fatalf("重放 register/finish = %d，期望 400", rReplay.StatusCode)
	}

	// 確認 DB 與 /account/sessions 畫面顯示新綁定的 Passkey
	pks, err := e.auth.ListPasskeys(u.ID)
	if err != nil || len(pks) != 1 || pks[0].Name != "MacBook Touch ID" {
		t.Fatalf("ListPasskeys = %+v, err=%v", pks, err)
	}
	acctHTML := bodyOf(t, e.get(t, "/account/sessions"))
	if !strings.Contains(acctHTML, "MacBook Touch ID") || !strings.Contains(acctHTML, "裝置內建 / 跨裝置") {
		t.Fatalf("/account/sessions 未顯示 Passkey 清單：\n%s", trunc(acctHTML, 800))
	}

	// 3. 登出並以 Passkey 無密碼登入
	_ = bodyOf(t, e.postForm(t, "/account/logout", url.Values{"csrf": {csrf}}))
	if e.cookie(sessCookie) != "" {
		t.Fatal("登出後 session 應清空")
	}

	// 重新拿登入頁 CSRF
	_ = bodyOf(t, e.get(t, "/account/login"))
	loginCSRF := e.csrf(t)

	rLBegin, lBeginRaw := postPasskeyJSON(t, e, "/account/passkey/login/begin", loginCSRF, []byte(`{}`))
	if rLBegin.StatusCode != http.StatusOK {
		t.Fatalf("login/begin = %d: %s", rLBegin.StatusCode, string(lBeginRaw))
	}
	var reqOpts struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
			RPID      string `json:"rpId"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(lBeginRaw, &reqOpts); err != nil {
		t.Fatalf("解析 request options: %v", err)
	}

	assertPayload := authDev.makeAssertion(t, rpID, origin, reqOpts.PublicKey.Challenge, auth.EncodeWebAuthnUserID(u.ID))
	rLFin, lFinRaw := postPasskeyJSON(t, e, "/account/passkey/login/finish", loginCSRF, assertPayload)
	if rLFin.StatusCode != http.StatusOK {
		t.Fatalf("login/finish = %d: %s", rLFin.StatusCode, string(lFinRaw))
	}
	if e.cookie(sessCookie) == "" {
		t.Fatal("Passkey 登入後未核發 session cookie")
	}

	// 重放登入 assertion 必須被拒
	rLReplay, _ := postPasskeyJSON(t, e, "/account/passkey/login/finish", loginCSRF, assertPayload)
	if rLReplay.StatusCode != http.StatusBadRequest {
		t.Fatalf("重放 login/finish = %d，期望 400", rLReplay.StatusCode)
	}

	// 確認 last_used_at 與計數器已更新，且匯出 JSON 含 passkeys
	pks2, _ := e.auth.ListPasskeys(u.ID)
	if len(pks2) != 1 || pks2[0].LastUsedAt == "" {
		t.Fatalf("登入後未更新 last_used_at：%+v", pks2)
	}
	exportJSON := bodyOf(t, e.get(t, "/account/export"))
	if !strings.Contains(exportJSON, `"passkeys"`) || !strings.Contains(exportJSON, "MacBook Touch ID") {
		t.Fatalf("匯出 JSON 缺少 passkeys：%s", trunc(exportJSON, 400))
	}

	// 4. 停用帳號後不得用 Passkey 登入
	if err := e.auth.SetStatus(u.ID, "disabled"); err != nil {
		t.Fatal(err)
	}
	_ = bodyOf(t, e.get(t, "/account/login"))
	disabledCSRF := e.csrf(t)
	_, dBeginRaw := postPasskeyJSON(t, e, "/account/passkey/login/begin", disabledCSRF, []byte(`{}`))
	_ = json.Unmarshal(dBeginRaw, &reqOpts)
	dAssert := authDev.makeAssertion(t, rpID, origin, reqOpts.PublicKey.Challenge, auth.EncodeWebAuthnUserID(u.ID))
	rDis, disRaw := postPasskeyJSON(t, e, "/account/passkey/login/finish", disabledCSRF, dAssert)
	if rDis.StatusCode != http.StatusForbidden {
		t.Fatalf("停用帳號 Passkey 登入 = %d，期望 403：%s", rDis.StatusCode, string(disRaw))
	}

	// 5. 恢復啟用 → 移除 Passkey → 確認刪除成功
	_ = e.auth.SetStatus(u.ID, "active")
	_ = bodyOf(t, e.get(t, "/account/login"))
	rCSRF := e.csrf(t)
	_, okBeginRaw := postPasskeyJSON(t, e, "/account/passkey/login/begin", rCSRF, []byte(`{}`))
	_ = json.Unmarshal(okBeginRaw, &reqOpts)
	okAssert := authDev.makeAssertion(t, rpID, origin, reqOpts.PublicKey.Challenge, auth.EncodeWebAuthnUserID(u.ID))
	rOK, _ := postPasskeyJSON(t, e, "/account/passkey/login/finish", rCSRF, okAssert)
	if rOK.StatusCode != http.StatusOK {
		t.Fatalf("恢復啟用後 Passkey 登入失敗 = %d", rOK.StatusCode)
	}

	delResp := e.postForm(t, "/account/passkey/delete", url.Values{
		"csrf":       {e.csrf(t)},
		"passkey_id": {strconv.FormatInt(pks2[0].ID, 10)},
	})
	delBody := bodyOf(t, delResp)
	if delResp.StatusCode != http.StatusOK || !strings.Contains(delBody, "已移除 Passkey") {
		t.Fatalf("移除 Passkey 失敗 = %d: %s", delResp.StatusCode, trunc(delBody, 300))
	}
	pks3, _ := e.auth.ListPasskeys(u.ID)
	if len(pks3) != 0 {
		t.Fatalf("移除後應無 Passkey，實際=%+v", pks3)
	}
}
