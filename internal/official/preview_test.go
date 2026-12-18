package official

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// TestImportFloorPreviews 以合成資料驗證波次預覽的入庫（列、狀態、pending、invalid）。
func TestImportFloorPreviews(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()

	res := &FloorPreviewFetchResult{
		Version:     "2026.701",
		IndexSHA:    "sha-test",
		IndexFloors: 5,
		Total:       3,
		Previews: []FloorPreviewResult{
			{FloorID: 4051, Bytes: 10, Payload: []byte(`{"enemyInfo":[],"waveSkillInfo":[]}`)},
			{FloorID: 519, Bytes: 11, Payload: []byte(`{"enemyInfo":[],"waveSkillInfo":[{"waveStart":"4","skillId":"10198"}]}`)},
		},
		Failed:        1,
		PendingFailed: []int{3660},
		Invalid:       []int{999},
		NextPending:   []int{3660},
		NextInvalid:   []int{999},
		FetchedAt:     time.Now().UTC(),
	}
	n, err := ImportFloorPreviews(context.Background(), database, res, t.Logf)
	if err != nil {
		t.Fatalf("ImportFloorPreviews: %v", err)
	}
	if n != 2 {
		t.Fatalf("匯入 %d 列, want 2", n)
	}
	count, err := database.CountOfficialRows(FloorPreviewTable)
	if err != nil {
		t.Fatalf("CountOfficialRows: %v", err)
	}
	if count != 2 {
		t.Fatalf("floorPreview 列數 = %d, want 2", count)
	}
	rows, err := database.OfficialRows(FloorPreviewTable, 519, 1, 0)
	if err != nil {
		t.Fatalf("OfficialRows: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("floor 519 列數 = %d, want 1", len(rows))
	}
	var data struct {
		WaveSkillInfo []struct {
			WaveStart string `json:"waveStart"`
			SkillID   string `json:"skillId"`
		} `json:"waveSkillInfo"`
	}
	if err := json.Unmarshal([]byte(rows[0].Data), &data); err != nil {
		t.Fatalf("解析列資料: %v", err)
	}
	if len(data.WaveSkillInfo) != 1 || data.WaveSkillInfo[0].SkillID != "10198" {
		t.Fatalf("waveSkillInfo = %+v", data.WaveSkillInfo)
	}
	pending := PreviewPendingFromDB(database)
	if len(pending) != 1 || pending[0] != 3660 {
		t.Fatalf("preview_pending = %v, want [3660]", pending)
	}
	if invalid := PreviewInvalidFromDB(database); len(invalid) != 1 || invalid[0] != 999 {
		t.Fatalf("preview_invalid = %v, want [999]", invalid)
	}
	if sha, _, _ := database.GetOfficialConfig(previewIndexSHAConfig); sha != "sha-test" {
		t.Fatalf("preview_index_sha = %q, want sha-test", sha)
	}
	meta, ok, err := database.OfficialTableByName(FloorPreviewTable)
	if err != nil || !ok {
		t.Fatalf("OfficialTableByName: ok=%v err=%v", ok, err)
	}
	if meta.IndexRows != 5 {
		t.Fatalf("index_rows = %d, want 5（索引規模，非本輪目標數）", meta.IndexRows)
	}
	if meta.Rows != 2 {
		t.Fatalf("表 rows = %d, want 2", meta.Rows)
	}
	at0, _, _ := database.GetOfficialConfig(previewAtConfig)

	// 非全索引模式（--floor 除錯）：只寫資料列；不得覆寫 pending／invalid／
	// preview_at，也不得動表狀態（failed/last_error 保留給正式掃描處理）。
	res2 := &FloorPreviewFetchResult{
		Version: "2026.701", Total: 1, NextInvalid: []int{7},
		Previews:  []FloorPreviewResult{{FloorID: 777, Bytes: 5, Payload: []byte(`{"enemyInfo":[]}`)}},
		FetchedAt: time.Now().UTC(),
	}
	if _, err := ImportFloorPreviews(context.Background(), database, res2, t.Logf); err != nil {
		t.Fatalf("ImportFloorPreviews（非全索引）: %v", err)
	}
	if invalid := PreviewInvalidFromDB(database); len(invalid) != 1 || invalid[0] != 999 {
		t.Fatalf("非全索引匯入後 preview_invalid = %v, want [999]", invalid)
	}
	if pending := PreviewPendingFromDB(database); len(pending) != 1 || pending[0] != 3660 {
		t.Fatalf("非全索引匯入後 preview_pending = %v, want [3660]（不得清空）", pending)
	}
	if at, _, _ := database.GetOfficialConfig(previewAtConfig); at != at0 {
		t.Fatalf("非全索引匯入後 preview_at = %q, want 不變 %q", at, at0)
	}
	if count, _ := database.CountOfficialRows(FloorPreviewTable); count != 3 {
		t.Fatalf("非全索引匯入後列數 = %d, want 3（資料列仍要寫入）", count)
	}
	if meta, _, _ := database.OfficialTableByName(FloorPreviewTable); meta.Rows != 2 {
		t.Fatalf("非全索引匯入後表 rows = %d, want 2（表狀態不動）", meta.Rows)
	}

	// 部分（--limit 截斷）全索引：pending 可更新，但 invalid 基線／preview_at
	// 不可信、不得覆寫（否則下一輪會把劇情關全部重抓）。
	res3 := &FloorPreviewFetchResult{
		Version: "2026.701", IndexSHA: "sha-test", IndexFloors: 5, Total: 1,
		Partial: true, NextPending: []int{42}, NextInvalid: []int{},
		FetchedAt: time.Now().UTC(),
	}
	if _, err := ImportFloorPreviews(context.Background(), database, res3, t.Logf); err != nil {
		t.Fatalf("ImportFloorPreviews（部分掃描）: %v", err)
	}
	if invalid := PreviewInvalidFromDB(database); len(invalid) != 1 || invalid[0] != 999 {
		t.Fatalf("部分掃描匯入後 preview_invalid = %v, want [999]（不得覆寫基線）", invalid)
	}
	if sha, _, _ := database.GetOfficialConfig(previewIndexSHAConfig); sha != "sha-test" {
		t.Fatalf("部分掃描匯入後 preview_index_sha = %q, want sha-test", sha)
	}
	if at, _, _ := database.GetOfficialConfig(previewAtConfig); at != at0 {
		t.Fatalf("部分掃描匯入後 preview_at = %q, want 不變 %q", at, at0)
	}
	if pending := PreviewPendingFromDB(database); len(pending) != 1 || pending[0] != 42 {
		t.Fatalf("部分掃描匯入後 preview_pending = %v, want [42]", pending)
	}

	// floorPreview 是地板線保留表，不得出現在 gameAsset 增量指紋裡。
	known, err := database.OfficialKnownState()
	if err != nil {
		t.Fatalf("OfficialKnownState: %v", err)
	}
	if _, ok := known.Tables[FloorPreviewTable]; ok {
		t.Fatalf("OfficialKnownState 不應包含 %s", FloorPreviewTable)
	}
}

// TestPreviewInvalidSkip 驗證非戰鬥樓層清單的套用條件（索引 SHA 一致才可信）。
func TestPreviewInvalidSkip(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	if got := PreviewInvalidSkip(database, "sha1", false); got != nil {
		t.Fatalf("未記錄時 skip = %v, want nil", got)
	}
	if err := database.SetOfficialConfig(previewInvalidConfig, `[313,318]`); err != nil {
		t.Fatalf("SetOfficialConfig: %v", err)
	}
	if err := database.SetOfficialConfig(previewIndexSHAConfig, "sha1"); err != nil {
		t.Fatalf("SetOfficialConfig: %v", err)
	}
	got := PreviewInvalidSkip(database, "sha1", false)
	if len(got) != 2 || got[0] != 313 || got[1] != 318 {
		t.Fatalf("skip = %v, want [313 318]", got)
	}
	if got := PreviewInvalidSkip(database, "sha2", false); got != nil {
		t.Fatalf("索引變更後 skip = %v, want nil（整批重查）", got)
	}
	if got := PreviewInvalidSkip(database, "sha1", true); got != nil {
		t.Fatalf("force 時 skip = %v, want nil", got)
	}
	if got := PreviewInvalidSkip(database, "", false); got != nil {
		t.Fatalf("空索引 SHA 時 skip = %v, want nil", got)
	}
}

// setFakeGameAPIEnv 設定一組合成的遊戲 API 環境變數（自簽 RSA 金鑰＋任意 AES 原料），
// 讓 FetchFloorPreviews 能對 httptest 假伺服器跑完整流程（伺服器不驗密文）。
func setFakeGameAPIEnv(t *testing.T) {
	t.Helper()
	raw := make([]byte, 64)
	for i := range raw {
		raw[i] = byte(i*7 + 1)
	}
	t.Setenv(GameCryptoKeyEnv, base64.StdEncoding.EncodeToString(raw))
	priv, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	t.Setenv(GameSignKeyEnv, base64.StdEncoding.EncodeToString(x509.MarshalPKCS1PrivateKey(priv)))
	t.Setenv(GameDeviceKeyEnv, "test-device")
	t.Setenv(GameUniqueKeyEnv, "test-unique")
}

// TestFetchFloorPreviewsInvalid 以假伺服器驗證 Invalid floor 的分類與跳過邏輯：
// respond 3「Invalid floor」記入 invalid、不進待重試；已知無效樓層不再請求。
func TestFetchFloorPreviewsInvalid(t *testing.T) {
	setFakeGameAPIEnv(t)
	var mu sync.Mutex
	requested := map[int]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/v2/user/login"):
			fmt.Fprint(w, `{"respond":1,"token":"tok","user":{"uid":123,"name":"tester","session":"sess"}}`)
		case strings.HasSuffix(r.URL.Path, "/v2/floor/preview"):
			id, _ := strconv.Atoi(r.PostFormValue("floorId"))
			mu.Lock()
			requested[id]++
			mu.Unlock()
			if id == 999 {
				fmt.Fprint(w, `{"respond":3,"errorMessage":"Invalid floor"}`)
			} else {
				fmt.Fprint(w, `{"respond":1,"data":{"enemyInfo":[],"waveSkillInfo":[]}}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res, err := FetchFloorPreviews(context.Background(), FloorPreviewOptions{
		APIURL:     srv.URL,
		Version:    "2026.701",
		VersionKey: "vk",
		Floors:     []int{10, 20, 999},
		Pending:    []int{999, 30}, // 999 併入目標後只抓一次；30 不在索引中，忽略
		Invalid:    []int{20},      // 已知無效：不再請求
		Delay:      time.Millisecond,
		Logf:       t.Logf,
	})
	if err != nil {
		t.Fatalf("FetchFloorPreviews: %v", err)
	}
	if len(res.Previews) != 1 || res.Previews[0].FloorID != 10 {
		t.Fatalf("previews = %+v, want [10]", res.Previews)
	}
	if len(res.Invalid) != 1 || res.Invalid[0] != 999 {
		t.Fatalf("invalid = %v, want [999]", res.Invalid)
	}
	if res.Failed != 0 || len(res.PendingFailed) != 0 {
		t.Fatalf("failed = %d/%v, want 0（invalid 不算失敗）", res.Failed, res.PendingFailed)
	}
	if len(res.NextPending) != 0 {
		t.Fatalf("next_pending = %v, want []", res.NextPending)
	}
	if len(res.NextInvalid) != 2 || res.NextInvalid[0] != 20 || res.NextInvalid[1] != 999 {
		t.Fatalf("next_invalid = %v, want [20 999]", res.NextInvalid)
	}
	if res.SkippedInvalid != 1 {
		t.Fatalf("skipped_invalid = %d, want 1", res.SkippedInvalid)
	}
	if res.Total != 2 {
		t.Fatalf("total = %d, want 2（20 已跳過）", res.Total)
	}
	if res.IndexFloors != 3 {
		t.Fatalf("index_floors = %d, want 3", res.IndexFloors)
	}

	// 第二輪：pending 樓層必須排最前面（--limit 1 只會抓到 pending 的 20）。
	res2, err := FetchFloorPreviews(context.Background(), FloorPreviewOptions{
		APIURL:     srv.URL,
		Version:    "2026.701",
		VersionKey: "vk",
		Floors:     []int{10, 20, 999},
		Pending:    []int{20},
		Limit:      1,
		Delay:      time.Millisecond,
		Logf:       t.Logf,
	})
	if err != nil {
		t.Fatalf("FetchFloorPreviews（pending 優先）: %v", err)
	}
	if len(res2.Previews) != 1 || res2.Previews[0].FloorID != 20 {
		t.Fatalf("pending 優先輪 previews = %+v, want [20]", res2.Previews)
	}
	if res2.Total != 3 || res2.LimitSkipped != 2 || !res2.Partial {
		t.Fatalf("total=%d limit_skipped=%d partial=%v, want 3/2/true", res2.Total, res2.LimitSkipped, res2.Partial)
	}
	// 第三輪：佈告任務發現的活動樓層（索引外）併入抓取；活動樓層的
	// Invalid floor 不進全域無效基線（基線綁索引 SHA）、也不進 pending。
	res3, err := FetchFloorPreviews(context.Background(), FloorPreviewOptions{
		APIURL:     srv.URL,
		Version:    "2026.701",
		VersionKey: "vk",
		Floors:     []int{10},
		Extra:      map[int]string{500: "活動關甲", 999: "誤標活動關"},
		Titles:     map[int]string{10: "索引內的活動關", 500: "活動關甲"},
		Delay:      time.Millisecond,
		Logf:       t.Logf,
	})
	if err != nil {
		t.Fatalf("FetchFloorPreviews（活動樓層）: %v", err)
	}
	if len(res3.Previews) != 2 {
		t.Fatalf("活動樓層輪 previews = %d 筆, want 2（索引 10＋活動 500）", len(res3.Previews))
	}
	if res3.Extra != 2 || res3.ExtraInvalid != 1 || res3.IndexFloors != 1 {
		t.Fatalf("extra=%d extra_invalid=%d index_floors=%d, want 2/1/1",
			res3.Extra, res3.ExtraInvalid, res3.IndexFloors)
	}
	if len(res3.Invalid) != 0 || len(res3.NextInvalid) != 0 || len(res3.NextPending) != 0 {
		t.Fatalf("活動樓層不應進無效／待重試基線：invalid=%v next_invalid=%v next_pending=%v",
			res3.Invalid, res3.NextInvalid, res3.NextPending)
	}
	if res3.ExtraTitles[500] != "活動關甲" || res3.ExtraTitles[10] != "索引內的活動關" {
		t.Fatalf("extra_titles = %v, want 原樣帶回", res3.ExtraTitles)
	}

	mu.Lock()
	defer mu.Unlock()
	if requested[20] != 1 {
		t.Fatalf("floor 20 請求 %d 次, want 1（pending 優先、--limit 1）", requested[20])
	}
	if requested[10] != 2 {
		t.Fatalf("floor 10 請求 %d 次, want 2（第一輪＋活動樓層輪）", requested[10])
	}
	if requested[500] != 1 {
		t.Fatalf("floor 500 請求 %d 次, want 1（活動樓層）", requested[500])
	}
	if requested[999] != 2 {
		t.Fatalf("floor 999 請求 %d 次, want 2（第二輪被 limit 截掉、第三輪為活動樓層）", requested[999])
	}
}

// TestFloorPreviewLive 是選用的實網測試（TOS_OFFICIAL_PREVIEW_LIVE=1）：
// 登入後抓兩關並入庫，驗證整條線（登入→preview→official_assets）。
func TestFloorPreviewLive(t *testing.T) {
	if os.Getenv("TOS_OFFICIAL_PREVIEW_LIVE") != "1" {
		t.Skip("未設 TOS_OFFICIAL_PREVIEW_LIVE=1，跳過實網測試")
	}
	apiURL := os.Getenv("TOS_OFFICIAL_GAME_API_URL")
	ver := os.Getenv("TOS_OFFICIAL_VERSION")
	vk := os.Getenv("TOS_OFFICIAL_VERSION_KEY")
	if apiURL == "" || ver == "" || vk == "" {
		t.Skip("未設 TOS_OFFICIAL_GAME_API_URL／TOS_OFFICIAL_VERSION／TOS_OFFICIAL_VERSION_KEY")
	}
	if err := GameAPIConfigured(); err != nil {
		t.Skipf("遊戲 API 環境變數未齊全：%v", err)
	}
	database, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	res, err := FetchFloorPreviews(ctx, FloorPreviewOptions{
		APIURL:     apiURL,
		Version:    ver,
		VersionKey: vk,
		Floors:     []int{4051, 519},
		Delay:      time.Second,
		Logf:       t.Logf,
	})
	if err != nil {
		t.Fatalf("FetchFloorPreviews: %v", err)
	}
	if len(res.Previews) != 2 {
		t.Fatalf("成功 %d 關, want 2（failed=%d）", len(res.Previews), res.Failed)
	}
	n, err := ImportFloorPreviews(ctx, database, res, t.Logf)
	if err != nil {
		t.Fatalf("ImportFloorPreviews: %v", err)
	}
	if n != 2 {
		t.Fatalf("匯入 %d 列, want 2", n)
	}
	count, _ := database.CountOfficialRows(FloorPreviewTable)
	if count != 2 {
		t.Fatalf("floorPreview 列數 = %d, want 2", count)
	}
}

// TestImportFloorPreviewsDetectsAdjustment 驗證關卡調整偵測：首次匯入只建基線、
// 同內容重匯不算調整、官方臨時改內容則寫入 floor_preview_changes（含新舊原文）。
func TestImportFloorPreviewsDetectsAdjustment(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()

	payloadV1 := []byte(`{"enemyInfo":[{"waveStart":"3","monsterId":"100"},{"waveStart":"4","monsterId":"200"}],"waveSkillInfo":[{"waveStart":"3","skillId":"10198"},{"waveStart":"4","skillId":"10245"}]}`)
	// 同內容、不同鍵序：正規化後 SHA 相同，不該算調整。
	payloadSame := []byte(`{"waveSkillInfo":[{"skillId":"10198","waveStart":"3"},{"waveStart":"4","skillId":"10245"}],"enemyInfo":[{"monsterId":"100","waveStart":"3"},{"waveStart":"4","monsterId":"200"}]}`)
	// 官方把第 3、4 波的敵技對調（即實際公告情境）。
	payloadV2 := []byte(`{"enemyInfo":[{"waveStart":"3","monsterId":"100"},{"waveStart":"4","monsterId":"200"}],"waveSkillInfo":[{"waveStart":"3","skillId":"10245"},{"waveStart":"4","skillId":"10198"}]}`)

	importPayload := func(payload []byte, titles map[int]string) *FloorPreviewFetchResult {
		res := &FloorPreviewFetchResult{
			Version: "2026.701", IndexSHA: "sha-test", IndexFloors: 1, Total: 1,
			Previews:    []FloorPreviewResult{{FloorID: 4051, Bytes: len(payload), Payload: payload}},
			ExtraTitles: titles,
			FetchedAt:   time.Now().UTC(),
		}
		if _, err := ImportFloorPreviews(context.Background(), database, res, t.Logf); err != nil {
			t.Fatalf("ImportFloorPreviews: %v", err)
		}
		return res
	}

	// 首次匯入：建立基線，不算調整。
	if res := importPayload(payloadV1, nil); res.Changes != 0 {
		t.Fatalf("首次匯入 Changes = %d, want 0", res.Changes)
	}
	if states, err := database.FloorPreviewStates(); err != nil {
		t.Fatalf("FloorPreviewStates: %v", err)
	} else if st := states[4051]; st.SHA256 == "" || st.ChangeCount != 0 {
		t.Fatalf("首次匯入後的基線狀態不符：%+v", st)
	}

	// 同內容（鍵序不同）重匯：仍是 0。
	if res := importPayload(payloadSame, nil); res.Changes != 0 {
		t.Fatalf("同內容重匯 Changes = %d, want 0", res.Changes)
	}
	if changes, err := database.FloorPreviewChangesByFloor(4051, 10); err != nil {
		t.Fatalf("FloorPreviewChangesByFloor: %v", err)
	} else if len(changes) != 0 {
		t.Fatalf("同內容重匯產生了 %d 筆調整紀錄", len(changes))
	}

	// 官方調整：一筆紀錄，含摘要與新舊原文；佈告任務解析的關卡名一併入庫。
	titles := map[int]string{4051: "千變萬化的贋造魔女"}
	if res := importPayload(payloadV2, titles); res.Changes != 1 {
		t.Fatalf("調整後 Changes = %d, want 1", res.Changes)
	}
	changes, err := database.FloorPreviewChangesByFloor(4051, 10)
	if err != nil {
		t.Fatalf("FloorPreviewChangesByFloor: %v", err)
	}
	if len(changes) != 1 {
		t.Fatalf("調整紀錄 %d 筆, want 1", len(changes))
	}
	ch := changes[0]
	if !strings.Contains(ch.Headline, "敵技對調") {
		t.Fatalf("調整摘要沒有對調描述：%q", ch.Headline)
	}
	// old_data 保存的是「最後一次入庫的原文」＝上一次重匯的 payloadSame。
	if ch.OldData != string(payloadSame) {
		t.Fatalf("old_data 沒有保存變更前原文：%q", ch.OldData)
	}
	if ch.NewData != string(payloadV2) {
		t.Fatalf("new_data 沒有保存變更後原文：%q", ch.NewData)
	}
	if ch.OldSHA == "" || ch.NewSHA == "" || ch.OldSHA == ch.NewSHA {
		t.Fatalf("新舊 SHA 不符：old=%q new=%q", ch.OldSHA, ch.NewSHA)
	}
	if ch.StageTitle != "千變萬化的贋造魔女" {
		t.Fatalf("stage_title = %q, want 千變萬化的贋造魔女", ch.StageTitle)
	}
	// 關卡詳情以關卡名對回調整紀錄（floorId 不是維基 stage id）。
	if byTitle, err := database.FloorPreviewChangesByTitle("千變萬化的贋造魔女", 10); err != nil {
		t.Fatalf("FloorPreviewChangesByTitle: %v", err)
	} else if len(byTitle) != 1 || byTitle[0].FloorID != 4051 {
		t.Fatalf("依標題查詢 = %+v, want floor 4051 一筆", byTitle)
	}
	if byTitle, err := database.FloorPreviewChangesByTitle("不存在的關卡", 10); err != nil || len(byTitle) != 0 {
		t.Fatalf("不存在的關卡查詢 = %v, err=%v", byTitle, err)
	}
	if states, err := database.FloorPreviewStates(); err != nil {
		t.Fatalf("FloorPreviewStates: %v", err)
	} else if st := states[4051]; st.ChangeCount != 1 || st.ChangedAt == "" {
		t.Fatalf("調整後的狀態不符：%+v", st)
	}
}

// TestImportFloorPreviewsLegacyBaseline 驗證上線首輪的基線語義：狀態表為空
// （本功能剛上線）但 official_assets 已有舊資料列時，以舊列為比較基準，
// 上線前後發生的官方調整不會漏接。
func TestImportFloorPreviewsLegacyBaseline(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()

	payloadV1 := []byte(`{"enemyInfo":[],"waveSkillInfo":[{"waveStart":"3","skillId":"10198"},{"waveStart":"4","skillId":"10245"}]}`)
	payloadV2 := []byte(`{"enemyInfo":[],"waveSkillInfo":[{"waveStart":"3","skillId":"10245"},{"waveStart":"4","skillId":"10198"}]}`)
	importPayload := func(payload []byte) *FloorPreviewFetchResult {
		res := &FloorPreviewFetchResult{
			Version: "2026.701", IndexSHA: "sha-test", IndexFloors: 1, Total: 1,
			Previews:  []FloorPreviewResult{{FloorID: 7194, Bytes: len(payload), Payload: payload}},
			FetchedAt: time.Now().UTC(),
		}
		if _, err := ImportFloorPreviews(context.Background(), database, res, t.Logf); err != nil {
			t.Fatalf("ImportFloorPreviews: %v", err)
		}
		return res
	}

	importPayload(payloadV1)
	// 模擬功能上線前的資料庫：資料列在、狀態表不存在任何列。
	if _, err := database.SQL().Exec(`DELETE FROM floor_preview_state`); err != nil {
		t.Fatalf("清空 floor_preview_state: %v", err)
	}
	if res := importPayload(payloadV2); res.Changes != 1 {
		t.Fatalf("首輪基線比對 Changes = %d, want 1", res.Changes)
	}
	changes, err := database.FloorPreviewChangesByFloor(7194, 10)
	if err != nil {
		t.Fatalf("FloorPreviewChangesByFloor: %v", err)
	}
	if len(changes) != 1 {
		t.Fatalf("調整紀錄 %d 筆, want 1", len(changes))
	}
	ch := changes[0]
	if !strings.Contains(ch.Headline, "敵技對調") {
		t.Fatalf("headline 缺少對調描述：%q", ch.Headline)
	}
	if ch.OldSHA == "" || ch.NewSHA == "" || ch.OldSHA == ch.NewSHA {
		t.Fatalf("首輪比對的新舊 SHA 不符：old=%q new=%q", ch.OldSHA, ch.NewSHA)
	}
	if ch.OldData != string(payloadV1) {
		t.Fatalf("old_data 沒有保存基線原文：%q", ch.OldData)
	}
}
