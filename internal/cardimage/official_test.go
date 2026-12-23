package cardimage

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func TestOfficialSourceFetchBundle(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer d.Close()

	const iconHash = "abcdef0123456789abcdef0123456789abcdef01"
	const artHash = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	rows := []db.OfficialRow{
		{Idx: 0, RowID: 1, Data: `{"bundleName":"monstericons/11128i","bundleNameHash":"x","category":55,"contentHashHex":"` + iconHash + `","size":100}`},
		{Idx: 1, RowID: 2, Data: `{"bundleName":"monstertexture2x/11128","bundleNameHash":"x","category":55,"contentHashHex":"` + artHash + `","size":200}`},
		{Idx: 2, RowID: 3, Data: `{"bundleName":"9thfloor/other","contentHashHex":"cccc","size":1}`},
	}
	if err := d.ReplaceOfficialTable(db.OfficialTable{
		TableName: patchInfoTable, Kind: "asset", Rows: len(rows), Bytes: 500, Checksum: 4242,
		SHA256: "deadbeef", Version: "2026.701", FetchedAt: "2026-12-22T00:00:00Z",
		State: db.OfficialStateOK, IndexRows: len(rows),
	}, rows); err != nil {
		t.Fatalf("ReplaceOfficialTable: %v", err)
	}

	var mu sync.Mutex
	loginCalls := 0
	assetCalls := []string{}
	assetStatus := http.StatusOK
	assetBody := []byte("hello-bundle-bytes")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		mu.Lock()
		st := assetStatus
		mu.Unlock()
		switch {
		case p == "/index.json":
			_, _ = w.Write([]byte(`{"data":[` +
				`{"name":"monsters","url":"` + srv.URL + `/monsters.json","size":10,"checksum":1,"rows":1},` +
				`{"name":"` + patchInfoTable + `","url":"` + srv.URL + `/patchInfo.json","size":100,"checksum":4242,"rows":3}` +
				`]}`))
		case p == "/patchInfo.json" || p == "/monsters.json":
			t.Errorf("不應線上下載 %s（DB checksum 相符應直接用 official_assets）", p)
			http.Error(w, "unexpected", http.StatusInternalServerError)
		case strings.HasPrefix(p, bundleURLPrefix):
			mu.Lock()
			assetCalls = append(assetCalls, p)
			mu.Unlock()
			if st != http.StatusOK {
				http.Error(w, "err", st)
				return
			}
			_, _ = w.Write(assetBody)
		default: // loginConfigs
			mu.Lock()
			loginCalls++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"gameAssetUrl":"` + srv.URL + `/index.json"}`))
		}
	}))
	defer srv.Close()

	src := NewOfficialSource(d, t.Logf)
	src.Client = srv.Client()
	src.LoginConfigsBase = srv.URL
	src.Version = "2026.701"
	src.VersionKey = "VTEST"
	ctx := context.Background()

	body, err := src.FetchBundle(ctx, KindIcon, 11128)
	if err != nil {
		t.Fatalf("FetchBundle icon: %v", err)
	}
	if string(body) != string(assetBody) {
		t.Fatalf("bundle 內容 = %q", body)
	}
	wantPath := bundleURLPrefix + strings.ToUpper(iconHash) + ".assetbundle"
	if len(assetCalls) != 1 || assetCalls[0] != wantPath {
		t.Fatalf("assetCalls = %v，want [%s]", assetCalls, wantPath)
	}
	if loginCalls != 1 {
		t.Fatalf("loginCalls = %d，want 1", loginCalls)
	}

	// 第二張圖沿用記憶體索引，不再抓 loginConfigs。
	if _, err := src.FetchBundle(ctx, KindArt, 11128); err != nil {
		t.Fatalf("FetchBundle art: %v", err)
	}
	if loginCalls != 1 {
		t.Fatalf("第二次 FetchBundle 重抓 loginConfigs：%d 次", loginCalls)
	}
	wantArt := bundleURLPrefix + strings.ToUpper(artHash) + ".assetbundle"
	if len(assetCalls) != 2 || assetCalls[1] != wantArt {
		t.Fatalf("assetCalls = %v，want 第二個 %s", assetCalls, wantArt)
	}

	// 索引沒有此 bundle 且索引剛刷新（未滿 IndexMinRefresh，不允許再刷）：暫時性錯誤，
	// 不能當成確定沒有（否則新卡會被寫 24h 負向快取）。
	if _, err := src.FetchBundle(ctx, KindArt, 7); err == nil || errors.Is(err, ErrNoAsset) {
		t.Fatalf("索引剛刷新時的缺 bundle 應為暫時性錯誤：%v", err)
	}
	if loginCalls != 1 || len(assetCalls) != 2 {
		t.Fatalf("被節流時不應重抓索引或下載：login=%d assets=%v", loginCalls, assetCalls)
	}
	// 把時間推進超過 IndexMinRefresh（仍 < IndexTTL）→ 允許強制刷新一次；官方索引仍沒有 → ErrNoAsset。
	base := time.Now()
	src.Now = func() time.Time { return base.Add(11 * time.Minute) }
	if _, err := src.FetchBundle(ctx, KindArt, 7); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("刷新後仍缺 bundle 應回 ErrNoAsset：%v", err)
	}
	if loginCalls != 2 || len(assetCalls) != 2 {
		t.Fatalf("應只重抓一次索引、不加下載：login=%d assets=%v", loginCalls, assetCalls)
	}

	// CDN 404 → ErrNoAsset（不重試）。
	mu.Lock()
	assetStatus = http.StatusNotFound
	mu.Unlock()
	before := len(assetCalls)
	if _, err := src.FetchBundle(ctx, KindIcon, 11128); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("404 錯誤 = %v，want ErrNoAsset", err)
	}
	if len(assetCalls) != before+1 {
		t.Fatalf("404 不應重試：assetCalls = %d，want %d", len(assetCalls), before+1)
	}

	// CDN 5xx → 暫時性錯誤（不是 ErrNoAsset），重試共 2 次。
	mu.Lock()
	assetStatus = http.StatusBadGateway
	mu.Unlock()
	before = len(assetCalls)
	_, err = src.FetchBundle(ctx, KindIcon, 11128)
	if err == nil || errors.Is(err, ErrNoAsset) {
		t.Fatalf("500 錯誤 = %v，want 非 ErrNoAsset 的暫時性錯誤", err)
	}
	if len(assetCalls) != before+2 {
		t.Fatalf("5xx 應重試一次（共 2 次）：assetCalls = %d，want %d", len(assetCalls), before+2)
	}
}

func TestOfficialSourceIndexCancelNotPoisoned(t *testing.T) {
	var block atomic.Bool
	block.Store(true)
	var loginCalls atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/index.json":
			_, _ = w.Write([]byte(`{"data":[{"name":"` + patchInfoTable + `","url":"` + srv.URL + `/patchInfo.json","size":100,"checksum":0,"rows":1}]}`))
		case strings.HasPrefix(r.URL.Path, bundleURLPrefix):
			_, _ = w.Write([]byte("bundle"))
		case r.URL.Path == "/patchInfo.json":
			_, _ = w.Write([]byte("{}"))
		default: // loginConfigs
			loginCalls.Add(1)
			if block.Load() {
				<-r.Context().Done()
				return
			}
			_, _ = w.Write([]byte(`{"gameAssetUrl":"` + srv.URL + `/index.json"}`))
		}
	}))
	defer srv.Close()

	src := NewOfficialSource(nil, t.Logf)
	src.Client = srv.Client()
	src.LoginConfigsBase = srv.URL
	src.Version = "2026.701"
	src.VersionKey = "VTEST"
	src.IndexRetry = time.Hour

	// 第一個呼叫者（領導者）的 ctx 在抓 loginConfigs 時被取消。
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	if _, err := src.FetchBundle(ctx, KindIcon, 1); err == nil {
		t.Fatal("被取消的領導者應回錯誤")
	}
	if loginCalls.Load() != 1 {
		t.Fatalf("loginCalls = %d，want 1", loginCalls.Load())
	}
	// 領導者的取消不可被記成共享失敗：下一個呼叫者要能重新連網，而不是立刻拿 context 錯誤。
	block.Store(false)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	_, err := src.FetchBundle(ctx2, KindIcon, 1)
	if loginCalls.Load() != 2 {
		t.Fatalf("取消後下一次呼叫沒有重抓 loginConfigs（loginCalls=%d，err=%v）", loginCalls.Load(), err)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("共享索引錯誤被領導者的 context 污染：%v", err)
	}
}
