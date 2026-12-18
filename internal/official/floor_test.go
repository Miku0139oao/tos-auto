package official

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func testFloorKey() []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(200 - i)
	}
	return key
}

func testFloorKeyEncoded() string {
	return base64.StdEncoding.EncodeToString(testFloorKey())
}

// encryptFloorIndex 以正式方案（nonce＝int32 LE(長度)＋4 零）合成索引密文。
func encryptFloorIndex(t *testing.T, key []byte, plain string) []byte {
	t.Helper()
	nonce := nonceForCipherLen(len(plain))
	ct, err := chachaXOR(key, nonce, []byte(plain))
	if err != nil {
		t.Fatalf("合成索引密文: %v", err)
	}
	return ct
}

func floorMD5(seed byte) string {
	// md5 欄位是 32 個十六進位字元（16 bytes 的十六進位表示）。
	return strings.Repeat(hex.EncodeToString([]byte{seed}), 16)
}

func floorIndexJSON(baseURL string, entries ...[2]any) string {
	var parts []string
	for _, e := range entries {
		parts = append(parts, fmt.Sprintf(`{"floorId":%d,"md5":%q}`, e[0], e[1]))
	}
	return fmt.Sprintf(`{"lastUpdatedAt":"2026-12-07T08:18:49.784Z","baseUrl":%q,"floorScripts":[%s]}`,
		baseURL, strings.Join(parts, ","))
}

func TestResolveFloorKey(t *testing.T) {
	enc := testFloorKeyEncoded()
	t.Setenv(FloorKeyEnv, "")
	cases := []struct {
		name       string
		flag       string
		stored     string
		env        string
		wantSource string
		wantErr    error
	}{
		{"flag", enc, "stored", "envv", "flag", nil},
		{"env", "", "stored", enc, "env", nil},
		{"stored", "", enc, "", "db", nil},
		{"missing", "", "", "", "", ErrFloorKeyMissing},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(FloorKeyEnv, c.env)
			key, encoded, source, err := ResolveFloorKey(c.flag, c.stored)
			if c.wantErr != nil {
				if !errors.Is(err, c.wantErr) {
					t.Fatalf("err = %v，want %v", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveFloorKey: %v", err)
			}
			if source != c.wantSource {
				t.Errorf("source = %s，want %s", source, c.wantSource)
			}
			if encoded != enc {
				t.Errorf("encoded = %q，want %q", encoded, enc)
			}
			if len(key) != 32 {
				t.Errorf("金鑰長度 = %d，want 32", len(key))
			}
		})
	}
	t.Run("bad-base64", func(t *testing.T) {
		t.Setenv(FloorKeyEnv, "")
		if _, _, _, err := ResolveFloorKey("not-base64!", ""); err == nil || errors.Is(err, ErrFloorKeyMissing) {
			t.Fatalf("非法 base64 應回一般錯誤，got %v", err)
		}
	})
	t.Run("wrong-length", func(t *testing.T) {
		t.Setenv(FloorKeyEnv, "")
		short := base64.StdEncoding.EncodeToString([]byte("short"))
		if _, _, _, err := ResolveFloorKey(short, ""); err == nil || errors.Is(err, ErrFloorKeyMissing) {
			t.Fatalf("長度錯誤應回一般錯誤，got %v", err)
		}
	})
}

func TestDecryptFloorIndexRoundtrip(t *testing.T) {
	key := testFloorKey()
	plain := floorIndexJSON("https://example.com/data", [2]any{17243, floorMD5(0xab)})
	ct := encryptFloorIndex(t, key, plain)
	got, err := DecryptFloorIndex(key, ct)
	if err != nil {
		t.Fatalf("DecryptFloorIndex: %v", err)
	}
	if string(got) != plain {
		t.Fatalf("明文不符：%q", got)
	}
	idx, err := ParseFloorIndex(got)
	if err != nil {
		t.Fatalf("ParseFloorIndex: %v", err)
	}
	if len(idx.FloorScripts) != 1 || idx.FloorScripts[0].FloorID != 17243 {
		t.Fatalf("解析結果不符：%+v", idx)
	}
}

func TestParseFloorIndexValidation(t *testing.T) {
	md5a := floorMD5(0xaa)
	cases := []struct {
		name string
		body string
	}{
		{"no-json", `not json`},
		{"bad-base-url", fmt.Sprintf(`{"baseUrl":"ftp://x","floorScripts":[{"floorId":1,"md5":%q}]}`, md5a)},
		{"empty-floors", `{"baseUrl":"https://x","floorScripts":[]}`},
		{"bad-md5", `{"baseUrl":"https://x","floorScripts":[{"floorId":1,"md5":"ABC"}]}`},
		{"zero-id", `{"baseUrl":"https://x","floorScripts":[{"floorId":0,"md5":"` + md5a + `"}]}`},
		{"dup-id", fmt.Sprintf(`{"baseUrl":"https://x","floorScripts":[{"floorId":1,"md5":%q},{"floorId":1,"md5":%q}]}`, md5a, md5a)},
	}
	for _, c := range cases {
		if _, err := ParseFloorIndex([]byte(c.body)); err == nil {
			t.Errorf("%s 應回錯", c.name)
		}
	}
}

func TestFetchFloorsIncremental(t *testing.T) {
	key := testFloorKey()
	enc := base64.StdEncoding.EncodeToString(key)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/index.data":
			plain := floorIndexJSON(srv.URL+"/data",
				[2]any{11, floorMD5(0x11)}, [2]any{22, floorMD5(0x22)}, [2]any{33, floorMD5(0x33)})
			w.Write(encryptFloorIndex(t, key, plain))
		case strings.HasPrefix(r.URL.Path, "/data/"):
			name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/data/"), ".json")
			id, _ := strconv.Atoi(name[strings.LastIndex(name, "-")+1:])
			fmt.Fprintf(w, `{"floorId":%d,"startScript":"s"}`, id)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	known := FloorState{
		Floors: map[int]string{11: floorMD5(0x11), 22: floorMD5(0x00)}, // 11 相同；22 md5 已變
	}
	res, err := FetchFloors(context.Background(), FloorOptions{
		FloorKey: enc, Known: known, Delay: time.Millisecond,
	}, srv.URL+"/index.data")
	if err != nil {
		t.Fatalf("FetchFloors: %v", err)
	}
	if res.Total != 3 || !res.IndexChanged || len(res.IndexPayload) == 0 {
		t.Fatalf("索引結果不符：%+v", res)
	}
	if len(res.Scripts) != 2 || res.Scripts[0].FloorID != 22 || res.Scripts[1].FloorID != 33 {
		t.Fatalf("應抓 22、33 兩關，got %+v", res.Scripts)
	}
	if res.Unchanged != 1 || res.Failed != 0 {
		t.Fatalf("Unchanged=%d Failed=%d，want 1/0", res.Unchanged, res.Failed)
	}
	if !strings.Contains(string(res.Scripts[0].Payload), `"floorId":22`) {
		t.Fatalf("22 腳本內容不符：%s", res.Scripts[0].Payload)
	}

	// 以同樣索引再抓：應全部未變（快路徑）。
	known2 := FloorState{IndexSHA256: res.IndexSHA256, Floors: map[int]string{
		11: floorMD5(0x11), 22: floorMD5(0x22), 33: floorMD5(0x33),
	}}
	res2, err := FetchFloors(context.Background(), FloorOptions{FloorKey: enc, Known: known2, Delay: time.Millisecond}, srv.URL+"/index.data")
	if err != nil {
		t.Fatalf("第二次 FetchFloors: %v", err)
	}
	if len(res2.Scripts) != 0 || res2.Unchanged != 3 || res2.IndexChanged {
		t.Fatalf("第二次應全部未變：%+v", res2)
	}
}

func TestFetchFloorsLimitPartialDoesNotAdvanceIndex(t *testing.T) {
	key := testFloorKey()
	enc := base64.StdEncoding.EncodeToString(key)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.data" {
			plain := floorIndexJSON(srv.URL+"/data",
				[2]any{11, floorMD5(0x11)}, [2]any{22, floorMD5(0x22)}, [2]any{33, floorMD5(0x33)})
			w.Write(encryptFloorIndex(t, key, plain))
			return
		}
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/data/"), ".json")
		id, _ := strconv.Atoi(name[strings.LastIndex(name, "-")+1:])
		fmt.Fprintf(w, `{"floorId":%d}`, id)
	}))
	defer srv.Close()

	res, err := FetchFloors(context.Background(), FloorOptions{FloorKey: enc, Limit: 1, Delay: time.Millisecond}, srv.URL+"/index.data")
	if err != nil {
		t.Fatalf("FetchFloors: %v", err)
	}
	if !res.Partial || res.LimitSkipped != 2 || len(res.Scripts) != 1 {
		t.Fatalf("Limit 截斷應標記 partial：%+v", res)
	}

	// 匯入時索引不得前進，rows 以實際列數計（1 關）。
	d := openTestDB(t)
	if _, err := ImportFloors(context.Background(), d, res, t.Logf); err != nil {
		t.Fatalf("ImportFloors: %v", err)
	}
	st := FloorStateFromDB(d)
	if st.IndexSHA256 != "" {
		t.Fatalf("部分抓取不應前進索引，got sha=%q", st.IndexSHA256)
	}
	if len(st.Floors) != 0 {
		t.Fatalf("部分抓取不應寫入索引列：%v", st.Floors)
	}
	meta, ok, err := d.OfficialTableByName(FloorScriptTable)
	if err != nil || !ok {
		t.Fatalf("floorScript 表狀態：%v %v", ok, err)
	}
	if meta.Rows != 1 {
		t.Fatalf("rows 應以實際列數校正為 1，got %d", meta.Rows)
	}
	if st.Pending != nil && len(st.Pending) != 0 {
		t.Fatalf("被 Limit 略過的關卡不應標記 pending：%v", st.Pending)
	}
}

func TestFetchFloorsPendingRetry(t *testing.T) {
	key := testFloorKey()
	enc := base64.StdEncoding.EncodeToString(key)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.data" {
			plain := floorIndexJSON(srv.URL+"/data",
				[2]any{11, floorMD5(0x11)}, [2]any{22, floorMD5(0x22)})
			w.Write(encryptFloorIndex(t, key, plain))
			return
		}
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/data/"), ".json")
		id, _ := strconv.Atoi(name[strings.LastIndex(name, "-")+1:])
		fmt.Fprintf(w, `{"floorId":%d}`, id)
	}))
	defer srv.Close()

	// md5 全部相同、但 22 在上輪失敗（pending）→ 仍要重抓 22；44 不在索引 → 靜默丟棄。
	known := FloorState{
		IndexSHA256: "other",
		Floors:      map[int]string{11: floorMD5(0x11), 22: floorMD5(0x22)},
		Pending:     []int{22, 44},
	}
	res, err := FetchFloors(context.Background(), FloorOptions{FloorKey: enc, Known: known, Delay: time.Millisecond}, srv.URL+"/index.data")
	if err != nil {
		t.Fatalf("FetchFloors: %v", err)
	}
	if len(res.Scripts) != 1 || res.Scripts[0].FloorID != 22 {
		t.Fatalf("應只重抓 pending 22，got %+v", res.Scripts)
	}
}

func TestFetchFloorsScriptFailure(t *testing.T) {
	key := testFloorKey()
	enc := base64.StdEncoding.EncodeToString(key)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.data" {
			plain := floorIndexJSON(srv.URL+"/data",
				[2]any{11, floorMD5(0x11)}, [2]any{22, floorMD5(0x22)})
			w.Write(encryptFloorIndex(t, key, plain))
			return
		}
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/data/"), ".json")
		id, _ := strconv.Atoi(name[strings.LastIndex(name, "-")+1:])
		if id == 22 {
			http.NotFound(w, r) // 404 不重試，測試跑得快
			return
		}
		fmt.Fprintf(w, `{"floorId":%d}`, id)
	}))
	defer srv.Close()

	res, err := FetchFloors(context.Background(), FloorOptions{FloorKey: enc, Delay: time.Millisecond}, srv.URL+"/index.data")
	if err != nil {
		t.Fatalf("FetchFloors: %v", err)
	}
	if res.Failed != 1 || len(res.PendingFailed) != 1 || res.PendingFailed[0] != 22 {
		t.Fatalf("22 應失敗並進 pending：%+v", res)
	}
	if len(res.Scripts) != 1 || res.Scripts[0].FloorID != 11 {
		t.Fatalf("11 應成功：%+v", res.Scripts)
	}
}

func TestFetchFloorsBadScriptFloorID(t *testing.T) {
	key := testFloorKey()
	enc := base64.StdEncoding.EncodeToString(key)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.data" {
			plain := floorIndexJSON(srv.URL+"/data", [2]any{11, floorMD5(0x11)})
			w.Write(encryptFloorIndex(t, key, plain))
			return
		}
		fmt.Fprint(w, `{"floorId":999}`) // 與索引不符
	}))
	defer srv.Close()

	res, err := FetchFloors(context.Background(), FloorOptions{FloorKey: enc, Delay: time.Millisecond}, srv.URL+"/index.data")
	if err != nil {
		t.Fatalf("FetchFloors: %v", err)
	}
	if res.Failed != 1 || len(res.Scripts) != 0 {
		t.Fatalf("floorId 不符應視為失敗：%+v", res)
	}
}

func TestFetchFloorsKeyMissing(t *testing.T) {
	t.Setenv(FloorKeyEnv, "")
	_, err := FetchFloors(context.Background(), FloorOptions{}, "https://example.com/index.data")
	if !errors.Is(err, ErrFloorKeyMissing) {
		t.Fatalf("want ErrFloorKeyMissing，got %v", err)
	}
}

func TestFetchFloorsOnlyUnknownID(t *testing.T) {
	key := testFloorKey()
	enc := base64.StdEncoding.EncodeToString(key)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plain := floorIndexJSON(srv.URL+"/data", [2]any{11, floorMD5(0x11)})
		w.Write(encryptFloorIndex(t, key, plain))
	}))
	defer srv.Close()
	_, err := FetchFloors(context.Background(), FloorOptions{FloorKey: enc, Only: []int{999}}, srv.URL+"/index.data")
	if err == nil {
		t.Fatal("Only 指定不存在的 floorId 應回錯")
	}
}

func TestImportFloorsRoundtrip(t *testing.T) {
	d := openTestDB(t)
	key := testFloorKey()
	enc := base64.StdEncoding.EncodeToString(key)
	indexPlain := floorIndexJSON("https://example.com/data",
		[2]any{11, floorMD5(0x11)}, [2]any{22, floorMD5(0x22)}, [2]any{33, floorMD5(0x33)})
	res := &FloorFetchResult{
		Version: "2026.701", IndexSHA256: sha256Hex([]byte(indexPlain)),
		UpdatedAt: "2026-12-07T08:18:49.784Z", BaseURL: "https://example.com/data",
		Total: 3, IndexChanged: true, IndexPayload: []byte(indexPlain),
		Scripts: []FloorScriptResult{
			{FloorID: 22, MD5: floorMD5(0x22), Bytes: 21, Payload: []byte(`{"floorId":22,"startScript":"hi"}`)},
			{FloorID: 33, MD5: floorMD5(0x33), Bytes: 20, Payload: []byte(`{"floorId":33,"startScript":"yo"}`)},
		},
		Unchanged: 1, FloorKeyEncoded: enc, FloorKeySource: "flag",
		FloorKeyFP: assetKeyFingerprint(key),
	}
	stats, err := ImportFloors(context.Background(), d, res, t.Logf)
	if err != nil {
		t.Fatalf("ImportFloors: %v", err)
	}
	if !stats.IndexChanged || stats.Scripts != 2 || stats.Total != 3 || stats.Failed != 0 {
		t.Fatalf("stats 不符：%+v", stats)
	}

	st := FloorStateFromDB(d)
	if st.IndexSHA256 != res.IndexSHA256 || st.UpdatedAt != res.UpdatedAt {
		t.Fatalf("索引狀態未落地：%+v", st)
	}
	if len(st.Floors) != 3 || st.Floors[22] != floorMD5(0x22) {
		t.Fatalf("FloorStateFromDB floors 不符：%+v", st.Floors)
	}
	if len(st.Pending) != 0 {
		t.Fatalf("pending 應為空：%v", st.Pending)
	}
	if st.KeyEncoded != enc {
		t.Fatalf("金鑰未落地：%q", st.KeyEncoded)
	}
	rows, err := d.OfficialRows(FloorScriptTable, 22, 1, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("讀取 floor 22 腳本：%v %+v", err, rows)
	}
	if !strings.Contains(rows[0].Data, `"floorId":22`) {
		t.Fatalf("floor 22 腳本內容不符：%s", rows[0].Data)
	}
	if v, ok, _ := d.GetOfficialConfig("floor_count"); !ok || v != "3" {
		t.Fatalf("floor_count = %q", v)
	}

	// 第二輪：索引未變、22 失敗 → pending 記錄、既有列保留。
	res2 := &FloorFetchResult{
		Version: "2026.701", IndexSHA256: res.IndexSHA256, Total: 3,
		IndexChanged: false, Unchanged: 2, Failed: 1, PendingFailed: []int{22},
		FloorKeySource: "db",
	}
	if _, err := ImportFloors(context.Background(), d, res2, t.Logf); err != nil {
		t.Fatalf("第二輪 ImportFloors: %v", err)
	}
	st2 := FloorStateFromDB(d)
	if len(st2.Pending) != 1 || st2.Pending[0] != 22 {
		t.Fatalf("pending 應為 [22]：%v", st2.Pending)
	}
	rows, err = d.OfficialRows(FloorScriptTable, 22, 1, 0)
	if err != nil || len(rows) != 1 || !strings.Contains(rows[0].Data, `"floorId":22`) {
		t.Fatalf("失敗輪不應清掉既有腳本：%v %+v", err, rows)
	}
	if meta, ok, err := d.OfficialTableByName(FloorScriptTable); err != nil || !ok || meta.State != db.OfficialStateFailed {
		t.Fatalf("本輪全數失敗應標 failed：ok=%v state=%q err=%v", ok, meta.State, err)
	}

	// 第三輪：22 重試成功 → 狀態回 ok、pending 清空。
	res3 := &FloorFetchResult{
		Version: "2026.701", IndexSHA256: res.IndexSHA256, Total: 3,
		IndexChanged: false, Unchanged: 2,
		Scripts: []FloorScriptResult{
			{FloorID: 22, MD5: floorMD5(0x22), Bytes: 16, Payload: []byte(`{"floorId":22}`)},
		},
		FloorKeySource: "db",
	}
	if _, err := ImportFloors(context.Background(), d, res3, t.Logf); err != nil {
		t.Fatalf("第三輪 ImportFloors: %v", err)
	}
	st3 := FloorStateFromDB(d)
	if len(st3.Pending) != 0 {
		t.Fatalf("第三輪後 pending 應清空：%v", st3.Pending)
	}
	if meta, _, err := d.OfficialTableByName(FloorScriptTable); err != nil || meta.State != db.OfficialStateOK {
		t.Fatalf("第三輪成功後狀態應回 ok：state=%q err=%v", meta.State, err)
	}
}

func TestFloorStateEmptyDB(t *testing.T) {
	d := openTestDB(t)
	st := FloorStateFromDB(d)
	if st.IndexSHA256 != "" || len(st.Floors) != 0 || len(st.Pending) != 0 || st.KeyEncoded != "" {
		t.Fatalf("空 DB 應回零值狀態：%+v", st)
	}
}

// Only 模式（--floor 除錯）不得清掉先前待重試的 pending 關卡。
func TestFetchFloorsOnlyKeepsOtherPending(t *testing.T) {
	key := testFloorKey()
	enc := base64.StdEncoding.EncodeToString(key)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.data" {
			plain := floorIndexJSON(srv.URL+"/data",
				[2]any{11, floorMD5(0x11)}, [2]any{22, floorMD5(0x22)})
			w.Write(encryptFloorIndex(t, key, plain))
			return
		}
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/data/"), ".json")
		id, _ := strconv.Atoi(name[strings.LastIndex(name, "-")+1:])
		fmt.Fprintf(w, `{"floorId":%d}`, id)
	}))
	defer srv.Close()

	known := FloorState{
		Floors:  map[int]string{11: floorMD5(0x11), 22: floorMD5(0x22)},
		Pending: []int{22},
	}
	res, err := FetchFloors(context.Background(), FloorOptions{
		FloorKey: enc, Known: known, Only: []int{11}, Delay: time.Millisecond,
	}, srv.URL+"/index.data")
	if err != nil {
		t.Fatalf("FetchFloors: %v", err)
	}
	if len(res.Scripts) != 1 || res.Scripts[0].FloorID != 11 || !res.Partial {
		t.Fatalf("Only 11 結果不符：%+v", res)
	}
	if len(res.NextPending) != 1 || res.NextPending[0] != 22 {
		t.Fatalf("未嘗試的既有 pending 22 應保留，got %v", res.NextPending)
	}

	d := openTestDB(t)
	if _, err := ImportFloors(context.Background(), d, res, t.Logf); err != nil {
		t.Fatalf("ImportFloors: %v", err)
	}
	st := FloorStateFromDB(d)
	if len(st.Pending) != 1 || st.Pending[0] != 22 {
		t.Fatalf("匯入後 pending 應保留 [22]，got %v", st.Pending)
	}
}

// 單輪下載預算：超過即延後其餘關卡（記 pending），下一輪補抓完畢。
func TestFetchFloorsBudgetDefersAndRetriesNextRound(t *testing.T) {
	old := maxFloorRoundBytes
	maxFloorRoundBytes = 10
	t.Cleanup(func() { maxFloorRoundBytes = old })

	key := testFloorKey()
	enc := base64.StdEncoding.EncodeToString(key)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.data" {
			plain := floorIndexJSON(srv.URL+"/data",
				[2]any{11, floorMD5(0x11)}, [2]any{22, floorMD5(0x22)}, [2]any{33, floorMD5(0x33)})
			w.Write(encryptFloorIndex(t, key, plain))
			return
		}
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/data/"), ".json")
		id, _ := strconv.Atoi(name[strings.LastIndex(name, "-")+1:])
		fmt.Fprintf(w, `{"floorId":%d}`, id) // 每筆 > 10 bytes，抓一關即達預算
	}))
	defer srv.Close()

	res, err := FetchFloors(context.Background(), FloorOptions{FloorKey: enc, Delay: time.Millisecond}, srv.URL+"/index.data")
	if err != nil {
		t.Fatalf("FetchFloors: %v", err)
	}
	if len(res.Scripts) != 1 || res.Scripts[0].FloorID != 11 || res.Deferred != 2 {
		t.Fatalf("首輪應只抓 11、延後 2 關：%+v", res)
	}
	if res.Failed != 0 {
		t.Fatalf("預算延後不應計入失敗，got %d", res.Failed)
	}
	if len(res.NextPending) != 2 || res.NextPending[0] != 22 || res.NextPending[1] != 33 {
		t.Fatalf("延後關卡應進 pending：%v", res.NextPending)
	}

	d := openTestDB(t)
	if _, err := ImportFloors(context.Background(), d, res, t.Logf); err != nil {
		t.Fatalf("首輪 ImportFloors: %v", err)
	}
	st := FloorStateFromDB(d)
	if len(st.Pending) != 2 || st.IndexSHA256 != res.IndexSHA256 {
		t.Fatalf("首輪後 pending／索引不符：%+v", st)
	}

	// 第二輪（預算恢復）：pending 關卡補抓完畢、pending 清空。
	maxFloorRoundBytes = old
	res2, err := FetchFloors(context.Background(), FloorOptions{
		FloorKey: enc, Known: FloorStateFromDB(d), Delay: time.Millisecond,
	}, srv.URL+"/index.data")
	if err != nil {
		t.Fatalf("第二輪 FetchFloors: %v", err)
	}
	if len(res2.Scripts) != 2 || res2.Scripts[0].FloorID != 22 || res2.Scripts[1].FloorID != 33 {
		t.Fatalf("第二輪應補抓 22、33：%+v", res2.Scripts)
	}
	if _, err := ImportFloors(context.Background(), d, res2, t.Logf); err != nil {
		t.Fatalf("第二輪 ImportFloors: %v", err)
	}
	st2 := FloorStateFromDB(d)
	if len(st2.Pending) != 0 {
		t.Fatalf("第二輪後 pending 應清空：%v", st2.Pending)
	}
	if n, err := d.CountOfficialRows(FloorScriptTable); err != nil || n != 3 {
		t.Fatalf("三關腳本都應在庫：n=%d err=%v", n, err)
	}
}

// 索引列損毀／缺失時應丟棄已存 SHA，下一輪以官方索引自癒重建。
func TestFloorStateDropsSHAWhenIndexCorrupt(t *testing.T) {
	d := openTestDB(t)
	indexPlain := floorIndexJSON("https://example.com/data", [2]any{11, floorMD5(0x11)})
	res := &FloorFetchResult{
		Version: "2026.701", IndexSHA256: sha256Hex([]byte(indexPlain)),
		UpdatedAt: "2026-12-07T08:18:49.784Z", BaseURL: "https://example.com/data",
		Total: 1, IndexChanged: true, IndexPayload: []byte(indexPlain),
		FloorKeySource: "db",
	}
	if _, err := ImportFloors(context.Background(), d, res, t.Logf); err != nil {
		t.Fatalf("ImportFloors: %v", err)
	}
	if st := FloorStateFromDB(d); st.IndexSHA256 == "" {
		t.Fatalf("前置：索引 SHA 應已落地：%+v", st)
	}

	// 損毀：索引列內容不是合法 JSON。
	if err := d.ReplaceOfficialTable(
		db.OfficialTable{TableName: FloorIndexTable, Kind: floorKind, State: db.OfficialStateOK},
		[]db.OfficialRow{{TableName: FloorIndexTable, Idx: 0, Data: "not-json"}},
	); err != nil {
		t.Fatalf("損毀索引列: %v", err)
	}
	st := FloorStateFromDB(d)
	if st.IndexSHA256 != "" || len(st.Floors) != 0 {
		t.Fatalf("索引損毀應丟棄 SHA：%+v", st)
	}

	// 缺失：整個索引列被刪除。
	if err := d.ReplaceOfficialTable(
		db.OfficialTable{TableName: FloorIndexTable, Kind: floorKind, State: db.OfficialStateOK}, nil,
	); err != nil {
		t.Fatalf("刪除索引列: %v", err)
	}
	if st := FloorStateFromDB(d); st.IndexSHA256 != "" {
		t.Fatalf("索引缺失應丟棄 SHA：%+v", st)
	}
}

// gameAsset 索引不得含地板線保留表名（整表替換會清掉地板資料）。
func TestParseIndexRejectsFloorReservedNames(t *testing.T) {
	for _, name := range []string{FloorScriptTable, FloorIndexTable, FloorPreviewTable} {
		body := fmt.Sprintf(`{"data":[{"name":%q,"url":"https://example.com/t","size":1}]}`, name)
		if _, err := parseIndex([]byte(body), "x"); err == nil || !strings.Contains(err.Error(), "保留") {
			t.Errorf("表名 %s 應被拒絕，got err=%v", name, err)
		}
	}
	ok := `{"data":[{"name":"datalist","url":"https://example.com/t","size":1}]}`
	if _, err := parseIndex([]byte(ok), "x"); err != nil {
		t.Errorf("一般表名不應受影響：%v", err)
	}
}
