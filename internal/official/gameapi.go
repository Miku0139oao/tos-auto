package official

// 本檔是「官方遊戲 API 線」的客戶端：裝置帳號登入（v2/user/login）與單關波次
// 預覽（v2/floor/preview）。與 gameAsset／floorScript 的 CDN 線不同，這條線
// 走遊戲主 API（loginConfigs.apiUrl），需要一組裝置帳號身分。
//
// 請求協議（逆向自客戶端 Network.APIRequestService.APIRequest）：
//   - 所有參數序列化成 JSON → AES-256-CBC（PKCS7）加密 → HMAC-SHA256(cipher)
//     → base64(IV‖HMAC‖cipher) 即 head；GET ?hash=md5hex(uuid)；
//   - mad = base64(RSA-PKCS1v15-MD5-Sign(UTF8(GenerateApiHash(head))))；
//   - 伺服器的「版本設定」查找只讀明文表單欄位，而認證（uid/session/token）
//     同時依賴 head 與明文，因此同一組參數必須「head 與明文都送」（hybrid），
//     缺一不可（head-only → "Version settings not found"；明文-only → #MissH）。
//
// 金鑰與帳號身分一律由環境變數提供，repo 不內建任何字面值：
//   - TOS_OFFICIAL_GAME_CRYPTO_KEY：base64(AES 金鑰原料，fold 後 32 bytes)
//   - TOS_OFFICIAL_GAME_SIGN_KEY：base64(PKCS#1 DER RSA 私鑰，用於 mad)
//   - TOS_OFFICIAL_DEVICE_KEY：裝置帳號的 deviceKey
//   - TOS_OFFICIAL_UNIQUE_KEY：裝置帳號的 uniqueKey
//
// 選用：
//   - TOS_OFFICIAL_GAME_APP_SIGNATURE：APK 簽章憑證的 MD5（預設見 defaultGameAppSignature）
//   - TOS_OFFICIAL_GAME_REVISION：SharedParameters.revision（BuildVersion；遊戲改版後需更新）

import (
	"bytes"
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// cryptoMD5 是 rsa.SignPKCS1v15 使用的雜湊常數（mad 以 MD5 簽章）。
var cryptoMD5 = crypto.MD5

// 遊戲 API 線的環境變數名稱。
const (
	GameCryptoKeyEnv = "TOS_OFFICIAL_GAME_CRYPTO_KEY"
	GameSignKeyEnv   = "TOS_OFFICIAL_GAME_SIGN_KEY"
	GameDeviceKeyEnv = "TOS_OFFICIAL_DEVICE_KEY"
	GameUniqueKeyEnv = "TOS_OFFICIAL_UNIQUE_KEY"
	GameAppSigEnv    = "TOS_OFFICIAL_GAME_APP_SIGNATURE"
	GameRevisionEnv  = "TOS_OFFICIAL_GAME_REVISION"
)

const (
	gameAPIHashSalt = "v191hash"
	gameAESIV       = "1234567812345678"
	// defaultGameAppSignature 是 com.madhead.tos.zh APK 簽章憑證 DER 的 MD5
	// （由 SystemInformation.GetSignatureMD5Hash 同法計算；公開資訊，非密鑰）。
	defaultGameAppSignature = "ebdbe35506922c1f68b7c1c661e6e5f8"
	// defaultGameRevision 是 2026.701 的 BuildVersion；遊戲改版後以
	// TOS_OFFICIAL_GAME_REVISION 覆寫。
	defaultGameRevision = "27904"
	// defaultGameDeviceName / gameSysInfo 是登入時回報的裝置資訊（伺服器僅記錄，
	// 不影響資料）。
	defaultGameDeviceName = "Pixel 7"
	gameSysInfo           = "Android OS 14 / API-34 / 8 cores / 8000MB"
)

// ErrGameAPIConfigMissing 表示遊戲 API 線的必要環境變數未設定：對應階段據此 skip。
var ErrGameAPIConfigMissing = errors.New("官方遊戲 API 金鑰／帳號未設定（" + GameCryptoKeyEnv + "、" + GameSignKeyEnv + "、" + GameDeviceKeyEnv + "、" + GameUniqueKeyEnv + "）")

// ErrInvalidFloor 表示該 floorId 不是可戰鬥樓層（respond 3「Invalid floor」）：
// 地板索引含有純劇情關，屬永久性狀態，不列入待重試（由 preview_invalid 記錄、
// 樓層索引變更時再重查）。
var ErrInvalidFloor = errors.New("invalid floor（非戰鬥樓層）")

// GameAPIError 是遊戲 API 的語意錯誤（respond != 1）。
type GameAPIError struct {
	Path    string
	Respond int
	Message string
	Wait    int
}

func (e *GameAPIError) Error() string {
	return fmt.Sprintf("%s: respond %d: %s", e.Path, e.Respond, e.Message)
}

// GameAPIConfig 是遊戲 API 線的靜態設定。
type GameAPIConfig struct {
	CryptoKey    []byte // fold 後的 32-byte AES 金鑰
	SignKey      *rsa.PrivateKey
	DeviceKey    string
	UniqueKey    string
	AppSignature string
	Revision     string
}

// GameAPIConfigured 檢查必要金鑰是否齊全（僅 env；等價於 GameAPIConfiguredWith(nil)）。
func GameAPIConfigured() error {
	return GameAPIConfiguredWith(nil)
}

// GameAPIConfiguredWith 檢查必要金鑰是否齊全：crypto／sign 依 official_config（DB）
// > env（DB 是執行時權威，自動抽取會寫入；env 只在 DB 無值時作初始值）；
// 裝置身分 device／unique 是我們自己的帳號、不隨版本輪替，只認 env。
// database 可為 nil（僅 env）。
func GameAPIConfiguredWith(database *db.DB) error {
	have := func(dbKey, envKey string) bool {
		if database != nil {
			if v, ok, _ := database.GetOfficialConfig(dbKey); ok && strings.TrimSpace(v) != "" {
				return true
			}
		}
		return envOr(envKey) != ""
	}
	var missing []string
	if !have(GameCryptoKeyConfig, GameCryptoKeyEnv) {
		missing = append(missing, "official_config."+GameCryptoKeyConfig+"／"+GameCryptoKeyEnv)
	}
	if !have(GameSignKeyConfig, GameSignKeyEnv) {
		missing = append(missing, "official_config."+GameSignKeyConfig+"／"+GameSignKeyEnv)
	}
	if envOr(GameDeviceKeyEnv) == "" {
		missing = append(missing, GameDeviceKeyEnv)
	}
	if envOr(GameUniqueKeyEnv) == "" {
		missing = append(missing, GameUniqueKeyEnv)
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w：缺少 %s", ErrGameAPIConfigMissing, strings.Join(missing, "、"))
	}
	return nil
}

// LoadGameAPIConfig 從環境變數載入並驗證設定（等價於 LoadGameAPIConfigWith(nil)）。
func LoadGameAPIConfig() (*GameAPIConfig, error) {
	return LoadGameAPIConfigWith(nil)
}

// LoadGameAPIConfigWith 載入並驗證設定：crypto／sign 取 official_config（DB）>
// env；device／unique 僅 env；appSignature／revision 取 env > 內建預設。
func LoadGameAPIConfigWith(database *db.DB) (*GameAPIConfig, error) {
	if err := GameAPIConfiguredWith(database); err != nil {
		return nil, err
	}
	pick := func(dbKey, envKey string) string {
		if database != nil {
			if v, ok, _ := database.GetOfficialConfig(dbKey); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return envOr(envKey)
	}
	rawKey, err := base64.StdEncoding.DecodeString(pick(GameCryptoKeyConfig, GameCryptoKeyEnv))
	if err != nil {
		return nil, fmt.Errorf("解析遊戲 API crypto 金鑰: %w", err)
	}
	key, err := FoldGameKey(rawKey)
	if err != nil {
		return nil, fmt.Errorf("遊戲 API crypto 金鑰: %w", err)
	}
	der, err := base64.StdEncoding.DecodeString(pick(GameSignKeyConfig, GameSignKeyEnv))
	if err != nil {
		return nil, fmt.Errorf("解析遊戲 API sign 金鑰: %w", err)
	}
	priv, err := x509.ParsePKCS1PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("解析遊戲 API sign 金鑰（需 PKCS#1 DER）: %w", err)
	}
	cfg := &GameAPIConfig{
		CryptoKey:    key,
		SignKey:      priv,
		DeviceKey:    envOr(GameDeviceKeyEnv),
		UniqueKey:    envOr(GameUniqueKeyEnv),
		AppSignature: envOr(GameAppSigEnv),
		Revision:     envOr(GameRevisionEnv),
	}
	if cfg.AppSignature == "" {
		cfg.AppSignature = defaultGameAppSignature
	}
	if cfg.Revision == "" {
		cfg.Revision = defaultGameRevision
	}
	return cfg, nil
}

// FoldGameKey 依客戶端 ApiHelper.DecodeKey 的方式把金鑰原料折成 AES key：
// key[i] = raw[i] ^ raw[len/2+i]，長度取一半（64 → 32 bytes）。
func FoldGameKey(raw []byte) ([]byte, error) {
	if len(raw) < 2 || len(raw)%2 != 0 {
		return nil, fmt.Errorf("金鑰原料長度 %d 不合法（需偶數且 >=2）", len(raw))
	}
	h := len(raw) / 2
	out := make([]byte, h)
	for i := 0; i < h; i++ {
		out[i] = raw[i] ^ raw[h+i]
	}
	return out, nil
}

// GenerateGameAPIHash 對應客戶端 ApiHelper.GenerateApiHash：
// md5hex( md5hex(s+salt)[3:15] + md5hex(s)[14:30] )，全小寫十六進位。
func GenerateGameAPIHash(s string) string {
	h1 := md5HexString(s)
	h2 := md5HexString(h1 + gameAPIHashSalt)
	return md5HexString(h2[3:15] + h1[14:30])
}

func md5HexString(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// buildGameHead 依客戶端 APIRequest 的方式組 head：
// base64(IV ‖ HMAC-SHA256(key, cipher) ‖ cipher)，cipher 為 AES-256-CBC(PKCS7(JSON))。
func buildGameHead(key []byte, params map[string]string) (string, error) {
	plain, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	// PKCS7 pad
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)
	iv := []byte(gameAESIV)
	cipherText := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(cipherText, padded)
	mac := hmac.New(sha256.New, key)
	mac.Write(cipherText)
	packed := make([]byte, 0, len(iv)+mac.Size()+len(cipherText))
	packed = append(packed, iv...)
	packed = append(packed, mac.Sum(nil)...)
	packed = append(packed, cipherText...)
	return base64.StdEncoding.EncodeToString(packed), nil
}

// signGameMad 對 GenerateGameAPIHash(head) 做 RSA-PKCS#1v1.5 MD5 簽章，回傳 base64。
func signGameMad(priv *rsa.PrivateKey, head string) (string, error) {
	digest := md5.Sum([]byte(GenerateGameAPIHash(head)))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, cryptoMD5, digest[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// GameSession 是一次登入取得的認證（uid＋session 走 head、token 走明文）。
type GameSession struct {
	UID     int
	Session string
	Token   string
	Name    string
}

// GameAPIClient 是遊戲主 API 的 HTTP 客戶端（節流、上限）。
type GameAPIClient struct {
	hc         *http.Client
	apiURL     string
	cfg        *GameAPIConfig
	version    string
	versionKey string
	delay      time.Duration
	logf       func(string, ...any)
}

// GameAPIOptions 是客戶端設定；零值可用。
type GameAPIOptions struct {
	Client *http.Client
	Delay  time.Duration
	Logf   func(string, ...any)
}

// NewGameAPIClient 建立客戶端；apiURL 取自 loginConfigs.apiUrl（結尾斜線可有可無）。
func NewGameAPIClient(apiURL string, cfg *GameAPIConfig, opts GameAPIOptions) *GameAPIClient {
	hc := opts.Client
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	delay := opts.Delay
	if delay <= 0 {
		delay = 250 * time.Millisecond
	}
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &GameAPIClient{
		hc:     hc,
		apiURL: strings.TrimRight(apiURL, "/"),
		cfg:    cfg,
		delay:  delay,
		logf:   logf,
	}
}

// gameAPIResponse 是遊戲 API 的通用回應外殼（HTTP.Json.BaseJson）。
type gameAPIResponse struct {
	Respond      int             `json:"respond"`
	ErrorMessage string          `json:"errorMessage"`
	Wait         int             `json:"wait"`
	Token        string          `json:"token"`
	User         json.RawMessage `json:"user"`
	Data         json.RawMessage `json:"data"`
}

// randomUUIDv4 產生小寫 UUID v4 字串（僅用於 GET hash 參數）。
func randomUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// sharedParams 是客戶端 GameClient.CreateSystems 建立的 SharedParameters。
func (c *GameAPIClient) sharedParams() map[string]string {
	return map[string]string{
		"mac":             "02:00:00:00:00:00",
		"language":        "zh_TW",
		"timezone":        "8",
		"deviceKey":       c.cfg.DeviceKey,
		"revision":        c.cfg.Revision,
		"tutorialVersion": "0",
		"tosLang":         "cht",
		"external":        "False",
	}
}

// antiCheatParams 是客戶端 _AddAntiCheatingParams 的欄位（timestamp 為毫秒）。
func (c *GameAPIClient) antiCheatParams() map[string]string {
	return map[string]string{
		"appSignature":  c.cfg.AppSignature,
		"timestamp":     strconv.FormatInt(time.Now().UnixMilli(), 10),
		"signRandomNum": strconv.FormatInt(1_000_000+time.Now().UnixNano()%998_999_999, 10),
	}
}

// post 送出一次 hybrid 請求（head＋mad＋全部明文參數）並回傳解析後的回應。
func (c *GameAPIClient) post(ctx context.Context, path string, params map[string]string) (*gameAPIResponse, error) {
	merged := map[string]string{
		"platform":    "android",
		"version":     c.version,
		"versionKey":  c.versionKey,
		"deviceModel": defaultGameDeviceName,
	}
	for k, v := range c.sharedParams() {
		merged[k] = v
	}
	for k, v := range c.antiCheatParams() {
		merged[k] = v
	}
	for k, v := range params {
		merged[k] = v
	}
	head, err := buildGameHead(c.cfg.CryptoKey, merged)
	if err != nil {
		return nil, fmt.Errorf("組 head: %w", err)
	}
	mad, err := signGameMad(c.cfg.SignKey, head)
	if err != nil {
		return nil, fmt.Errorf("簽 mad: %w", err)
	}
	form := url.Values{}
	for k, v := range merged {
		form.Set(k, v)
	}
	form.Set("head", head)
	form.Set("mad", mad)
	uuid, err := randomUUIDv4()
	if err != nil {
		return nil, err
	}
	u := c.apiURL + "/" + strings.TrimLeft(path, "/") + "?hash=" + md5HexString(uuid)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "BestHTTP/2 (UnityPlayer)")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d: %s", path, resp.StatusCode, truncateForLog(body, 200))
	}
	var out gameAPIResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("%s: 解析回應: %w（body: %s）", path, err, truncateForLog(body, 200))
	}
	if out.Respond != 1 {
		return &out, &GameAPIError{Path: path, Respond: out.Respond, Message: out.ErrorMessage, Wait: out.Wait}
	}
	return &out, nil
}

func truncateForLog(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "…"
}

// SetVersion 設定 head 內的 version／versionKey（登入前由 loginConfigs 提供）。
func (c *GameAPIClient) SetVersion(version, versionKey string) {
	c.version, c.versionKey = version, versionKey
}

// Login 以裝置帳號登入，回傳 uid／session／token。
func (c *GameAPIClient) Login(ctx context.Context) (*GameSession, error) {
	sess, _, err := c.login(ctx)
	return sess, err
}

// LoginData 與 Login 相同，但額外回傳登入回應的 data 原文（stageList／
// floorList 等伺服器下發設定；供關卡行事曆資料線解析，見 stages.go）。
func (c *GameAPIClient) LoginData(ctx context.Context) (*GameSession, json.RawMessage, error) {
	return c.login(ctx)
}

func (c *GameAPIClient) login(ctx context.Context) (*GameSession, json.RawMessage, error) {
	params := map[string]string{
		"type":             "device",
		"uniqueKey":        c.cfg.UniqueKey,
		"deviceKey":        c.cfg.DeviceKey,
		"session":          "",
		"loginToken":       "",
		"notificationData": "",
		"lastFloorHash":    "",
		"mac":              "",
		"deviceName":       defaultGameDeviceName,
		"sysInfo":          gameSysInfo,
	}
	resp, err := c.post(ctx, "v2/user/login", params)
	if err != nil {
		// respond 6 = 伺服器找不到此版本的設定（head 的 version／versionKey 不被接受）：
		// 幾乎都是遊戲已改版、設定版本過時，直接給可操作的提示。
		var apiErr *GameAPIError
		if errors.As(err, &apiErr) && apiErr.Respond == 6 {
			return nil, nil, fmt.Errorf("%w（respond 6：伺服器找不到此版本設定——遊戲版本可能已過時，請更新 TOS_OFFICIAL_VERSION／VERSION_KEY，或用 tos-tool official version --check 比對商店最新版本）", err)
		}
		return nil, nil, err
	}
	var user struct {
		UID     json.Number `json:"uid"`
		Name    string      `json:"name"`
		Session string      `json:"session"`
	}
	if len(resp.User) > 0 {
		_ = json.Unmarshal(resp.User, &user)
	}
	if resp.Token == "" || user.Session == "" {
		return nil, nil, fmt.Errorf("登入回應缺少 token／session")
	}
	uid64, uerr := user.UID.Int64()
	if uerr != nil || uid64 <= 0 {
		return nil, nil, fmt.Errorf("登入回應 uid 不合法: %q", user.UID.String())
	}
	return &GameSession{UID: int(uid64), Session: user.Session, Token: resp.Token, Name: user.Name}, resp.Data, nil
}

// FloorPreview 是單關波次預覽（enemyInfo／waveSkillInfo 保留原文，逐欄位型別
// 依官方版本可能演進，不在此處強型別化）。
type FloorPreview struct {
	FloorID       int
	EnemyInfo     json.RawMessage
	WaveSkillInfo json.RawMessage
}

// Preview 取得單關的波次組成；session 需來自 Login。
func (c *GameAPIClient) Preview(ctx context.Context, sess *GameSession, floorID int) (*FloorPreview, error) {
	params := map[string]string{
		"uid":     strconv.Itoa(sess.UID),
		"session": sess.Session,
		"token":   sess.Token,
		"floorId": strconv.Itoa(floorID),
	}
	resp, err := c.post(ctx, "v2/floor/preview", params)
	if err != nil {
		var apiErr *GameAPIError
		if errors.As(err, &apiErr) && apiErr.Respond == 3 && apiErr.Message == "Invalid floor" {
			return nil, fmt.Errorf("floor %d: %w", floorID, ErrInvalidFloor)
		}
		return nil, err
	}
	var data struct {
		EnemyInfo     json.RawMessage `json:"enemyInfo"`
		WaveSkillInfo json.RawMessage `json:"waveSkillInfo"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		return nil, fmt.Errorf("floor %d: 解析 data: %w", floorID, err)
	}
	if data.EnemyInfo == nil {
		return nil, fmt.Errorf("floor %d: 回應缺少 enemyInfo", floorID)
	}
	return &FloorPreview{FloorID: floorID, EnemyInfo: data.EnemyInfo, WaveSkillInfo: data.WaveSkillInfo}, nil
}

// Call 以登入後的裝置帳號對任意端點送一次認證請求（除錯與端點探索用；
// 一般流程請用專用方法如 Preview／StageList）。
func (c *GameAPIClient) Call(ctx context.Context, sess *GameSession, path string, extra map[string]string) (*gameAPIResponse, error) {
	params := map[string]string{
		"uid":     strconv.Itoa(sess.UID),
		"session": sess.Session,
		"token":   sess.Token,
	}
	for k, v := range extra {
		params[k] = v
	}
	return c.post(ctx, path, params)
}

// StageList 查詢使用者可見的關卡清單（v2/user/stage/list）：含目前開放中的
// 活動樓層，可補官方 floorIndex 尚未收錄的新樓層（索引由官方控制、更新較慢）。
func (c *GameAPIClient) StageList(ctx context.Context, sess *GameSession) (json.RawMessage, error) {
	resp, err := c.Call(ctx, sess, "v2/user/stage/list", nil)
	if err != nil {
		return nil, err
	}
	return resp.Data, nil
}

// RawData 回傳可落庫的資料 JSON（{enemyInfo, waveSkillInfo}）。
func (p *FloorPreview) RawData() []byte {
	wave := p.WaveSkillInfo
	if wave == nil {
		wave = json.RawMessage("[]")
	}
	b, _ := json.Marshal(map[string]json.RawMessage{
		"enemyInfo":     p.EnemyInfo,
		"waveSkillInfo": wave,
	})
	return b
}
