package cardimage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/unityasset"
)

// fakeSource 是可控制的 BundleSource：依 kind/id 回傳假 bundle 或錯誤，並記錄呼叫次數。
type fakeSource struct {
	mu    sync.Mutex
	calls map[string]int
	fn    func(ctx context.Context, kind string, id int) ([]byte, error)
}

func newFakeSource(fn func(ctx context.Context, kind string, id int) ([]byte, error)) *fakeSource {
	return &fakeSource{calls: map[string]int{}, fn: fn}
}

func (f *fakeSource) FetchBundle(ctx context.Context, kind string, id int) ([]byte, error) {
	key := fmt.Sprintf("%s-%d", kind, id)
	f.mu.Lock()
	f.calls[key]++
	f.mu.Unlock()
	if f.fn == nil {
		return []byte("fake-bundle"), nil
	}
	return f.fn(ctx, kind, id)
}

func (f *fakeSource) count(kind string, id int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[fmt.Sprintf("%s-%d", kind, id)]
}

// testRender 是固定的 16×16 測試影像（不解析 bundle，只驗證 Store 邏輯）。
func testRender(kind string, bundle []byte) (*image.NRGBA, error) {
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	return img, nil
}

func assertWebP(t *testing.T, data []byte) {
	t.Helper()
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		t.Fatalf("不是 WebP：% x", data[:min(len(data), 16)])
	}
	if mime, ok := ImageMIME(data); !ok || mime != "image/webp" {
		t.Fatalf("ImageMIME = %q/%v，want image/webp", mime, ok)
	}
}

func TestStoreGetIconAndDiskCache(t *testing.T) {
	dir := t.TempDir()
	src := newFakeSource(nil)
	store := NewStore(dir, src)
	store.render = testRender

	data, mime, err := store.Get(context.Background(), KindIcon, 11128)
	if err != nil {
		t.Fatalf("Get icon 失敗：%v", err)
	}
	if mime != "image/webp" {
		t.Fatalf("mime = %q，want image/webp", mime)
	}
	assertWebP(t, data)
	if len(data) > MaxImageBytes {
		t.Fatalf("WebP 大小 %d 超過上限", len(data))
	}
	// 第二次直接讀磁碟，不再呼叫圖源。
	data2, mime2, err2 := store.Get(context.Background(), KindIcon, 11128)
	if err2 != nil || mime2 != "image/webp" || !bytes.Equal(data, data2) {
		t.Fatalf("第二次 Get 內容不同（err=%v mime=%q）", err2, mime2)
	}
	if got := src.count(KindIcon, 11128); got != 1 {
		t.Fatalf("FetchBundle 次數 = %d，want 1", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "icon-11128.img")); err != nil {
		t.Fatalf("快取檔不存在：%v", err)
	}

	// 非法參數。
	if _, _, err := store.Get(context.Background(), "banner", 1); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("非法圖種應失敗：%v", err)
	}
	if _, _, err := store.Get(context.Background(), KindIcon, 0); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("卡號 0 應失敗：%v", err)
	}
	empty := NewStore("", src)
	if _, _, err := empty.Get(context.Background(), KindIcon, 1); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("空目錄應失敗：%v", err)
	}
}

func TestStoreNoAssetNegativeCache(t *testing.T) {
	dir := t.TempDir()
	src := newFakeSource(func(ctx context.Context, kind string, id int) ([]byte, error) {
		return nil, fmt.Errorf("%w: 測試用缺圖", ErrNoAsset)
	})
	store := NewStore(dir, src)
	store.render = testRender

	if _, _, err := store.Get(context.Background(), KindArt, 5); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("缺圖應回 ErrNoAsset：%v", err)
	}
	failPath := filepath.Join(dir, "art-5.fail")
	if _, err := os.Stat(failPath); err != nil {
		t.Fatalf("應寫負向標記：%v", err)
	}
	// 負向快取期限內不再打圖源。
	if _, _, err := store.Get(context.Background(), KindArt, 5); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("負向快取期間應回 ErrNoAsset：%v", err)
	}
	if got := src.count(KindArt, 5); got != 1 {
		t.Fatalf("負向快取期間仍呼叫圖源：%d 次", got)
	}
	// 讓負向標記過期 → 重試圖源。
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(failPath, old, old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Get(context.Background(), KindArt, 5); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("過期後仍應缺圖：%v", err)
	}
	if got := src.count(KindArt, 5); got != 2 {
		t.Fatalf("負向標記過期後應重試：FetchBundle %d 次，want 2", got)
	}
}

func TestStoreTransientErrorNotNegative(t *testing.T) {
	dir := t.TempDir()
	var n atomic.Int32
	src := newFakeSource(func(ctx context.Context, kind string, id int) ([]byte, error) {
		if n.Add(1) == 1 {
			return nil, errors.New("network down")
		}
		return []byte("fake-bundle"), nil
	})
	store := NewStore(dir, src)
	store.render = testRender

	if _, _, err := store.Get(context.Background(), KindIcon, 7); err == nil || errors.Is(err, ErrNoAsset) {
		t.Fatalf("暫時性錯誤應回非 ErrNoAsset 的錯誤：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "icon-7.fail")); !os.IsNotExist(err) {
		t.Fatalf("暫時性錯誤不應寫負向標記（err=%v）", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "icon-7.img")); !os.IsNotExist(err) {
		t.Fatalf("失敗時不應寫快取檔（err=%v）", err)
	}
	// 下次請求重試成功。
	data, mime, err := store.Get(context.Background(), KindIcon, 7)
	if err != nil || mime != "image/webp" {
		t.Fatalf("重試 = err=%v mime=%q", err, mime)
	}
	assertWebP(t, data)
	if got := n.Load(); got != 2 {
		t.Fatalf("FetchBundle 次數 = %d，want 2", got)
	}
}

func TestStoreRenderErrNoAssetIsNegative(t *testing.T) {
	dir := t.TempDir()
	src := newFakeSource(nil)
	store := NewStore(dir, src)
	store.render = func(kind string, bundle []byte) (*image.NRGBA, error) {
		return nil, fmt.Errorf("%w: bundle 缺貼圖", ErrNoAsset)
	}
	if _, _, err := store.Get(context.Background(), KindArt, 9); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("渲染判定缺圖應回 ErrNoAsset：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "art-9.fail")); err != nil {
		t.Fatalf("渲染缺圖應寫負向標記：%v", err)
	}
	if _, _, err := store.Get(context.Background(), KindArt, 9); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("仍應缺圖：%v", err)
	}
	if got := src.count(KindArt, 9); got != 1 {
		t.Fatalf("負向快取期間不應重抓：%d 次", got)
	}
}

func TestStoreConcurrentSingleflight(t *testing.T) {
	dir := t.TempDir()
	var n atomic.Int32
	src := newFakeSource(func(ctx context.Context, kind string, id int) ([]byte, error) {
		n.Add(1)
		time.Sleep(40 * time.Millisecond)
		return []byte("fake-bundle"), nil
	})
	store := NewStore(dir, src)
	store.render = testRender

	const workers = 10
	var wg sync.WaitGroup
	results := make([][]byte, workers)
	errs := make([]bool, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			data, _, err := store.Get(context.Background(), KindIcon, 42)
			results[i] = data
			errs[i] = err != nil
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] {
			t.Fatalf("worker %d 失敗", i)
		}
		if !bytes.Equal(results[i], results[0]) {
			t.Fatalf("worker %d 內容不同", i)
		}
	}
	if got := n.Load(); got != 1 {
		t.Fatalf("singleflight 應只抓一次：FetchBundle %d 次", got)
	}
}

func TestStoreWarm(t *testing.T) {
	dir := t.TempDir()
	src := newFakeSource(func(ctx context.Context, kind string, id int) ([]byte, error) {
		switch id {
		case 2:
			return nil, fmt.Errorf("%w: 沒有這張", ErrNoAsset)
		case 4:
			return nil, errors.New("temporary failure")
		}
		return []byte("fake-bundle"), nil
	})
	store := NewStore(dir, src)
	store.render = testRender

	// 先預熱 1 號，模擬已在磁碟。
	if _, _, err := store.Get(context.Background(), KindIcon, 1); err != nil {
		t.Fatalf("預先取得 icon-1 失敗：%v", err)
	}
	before1 := src.count(KindIcon, 1)

	stats, err := store.Warm(context.Background(), KindIcon, []int{1, 2, 3, 4, 3, 0, -2}, 3, nil)
	if err != nil {
		t.Fatalf("Warm: %v", err)
	}
	if stats.Requested != 4 || stats.Cached != 1 || stats.Fetched != 1 || stats.Missing != 1 || stats.Failed != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	if stats.Done() != stats.Requested {
		t.Fatalf("Done=%d != Requested=%d", stats.Done(), stats.Requested)
	}
	if got := src.count(KindIcon, 1); got != before1 {
		t.Fatalf("已快取的 1 號被重抓：%d → %d", before1, got)
	}
	if _, err := os.Stat(filepath.Join(dir, "icon-3.img")); err != nil {
		t.Fatalf("icon-3.img 應存在：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "icon-2.fail")); err != nil {
		t.Fatalf("icon-2.fail 應存在：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "icon-4.fail")); !os.IsNotExist(err) {
		t.Fatalf("暫時性失敗不應寫 icon-4.fail（err=%v）", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "icon-4.img")); !os.IsNotExist(err) {
		t.Fatalf("暫時性失敗不應寫 icon-4.img（err=%v）", err)
	}

	// 第二輪：1、3 已快取；2 負向快取；4 重試仍失敗。
	stats2, err := store.Warm(context.Background(), KindIcon, []int{1, 2, 3, 4}, 2, nil)
	if err != nil {
		t.Fatalf("Warm #2: %v", err)
	}
	if stats2.Requested != 4 || stats2.Cached != 2 || stats2.Fetched != 0 || stats2.Missing != 1 || stats2.Failed != 1 {
		t.Fatalf("stats2 = %+v", stats2)
	}
	if got := src.count(KindIcon, 2); got != 1 {
		t.Fatalf("負向快取的 2 號不應重抓：%d 次", got)
	}
	if got := src.count(KindIcon, 4); got != 2 {
		t.Fatalf("暫時性失敗的 4 號應重試：%d 次，want 2", got)
	}

	// 進度回呼：最後一次收到完整統計。
	var last WarmStats
	calls := 0
	if _, err := store.Warm(context.Background(), KindArt, []int{1, 2}, 2, func(st WarmStats) {
		calls++
		last = st
	}); err != nil {
		t.Fatalf("Warm #3: %v", err)
	}
	if calls < 1 || last.Requested != 2 || last.Done() != 2 {
		t.Fatalf("progress calls=%d last=%+v", calls, last)
	}

	// 參數驗證。
	if _, err := store.Warm(context.Background(), "banner", []int{1}, 1, nil); err == nil {
		t.Fatal("非法圖種應報錯")
	}
	if _, err := NewStore("", src).Warm(context.Background(), KindIcon, []int{1}, 1, nil); err == nil {
		t.Fatal("空目錄應報錯")
	}
	if _, err := NewStore(dir, nil).Warm(context.Background(), KindArt, []int{99}, 1, nil); err == nil {
		t.Fatal("未設定圖源應報錯")
	}
}

func TestRenderCardImageRejectsGarbage(t *testing.T) {
	if _, err := renderCardImage(KindIcon, []byte("not a unity bundle")); err == nil {
		t.Fatal("非 bundle 應報錯")
	} else if errors.Is(err, ErrNoAsset) {
		t.Fatalf("解析錯誤應是暫時性，不是 ErrNoAsset：%v", err)
	}
}

func makeTex(name string, w, h int, fn func(x, y int) (r, g, b, a byte)) *unityasset.Texture2D {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*img.Stride + x*4
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = fn(x, y)
		}
	}
	return &unityasset.Texture2D{Name: name, Width: w, Height: h, Format: 34, Image: img}
}

func TestIconFromTextures(t *testing.T) {
	tex := makeTex("11128i", 256, 256, func(x, y int) (byte, byte, byte, byte) {
		return byte(x), byte(y), byte(x + y), 255
	})
	out, err := iconFromTextures([]*unityasset.Texture2D{tex})
	if err != nil {
		t.Fatalf("iconFromTextures: %v", err)
	}
	if out.Bounds() != image.Rect(0, 0, IconSize, IconSize) {
		t.Fatalf("bounds = %v，want 160×160", out.Bounds())
	}
	for _, p := range [][2]int{{0, 0}, {159, 159}, {80, 40}, {100, 0}, {0, 100}} {
		got := out.NRGBAAt(p[0], p[1])
		want := tex.Image.NRGBAAt(p[0], p[1])
		if got != want {
			t.Fatalf("像素 (%d,%d) = %v，want %v", p[0], p[1], got, want)
		}
	}
	// 尺寸太小 → ErrNoAsset。
	small := makeTex("x", 128, 128, func(x, y int) (byte, byte, byte, byte) { return 0, 0, 0, 255 })
	if _, err := iconFromTextures([]*unityasset.Texture2D{small}); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("小貼圖錯誤 = %v，want ErrNoAsset", err)
	}
	if _, err := iconFromTextures(nil); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("空貼圖錯誤 = %v，want ErrNoAsset", err)
	}
}

func TestArtFromPartsCropAndBilinearAlpha(t *testing.T) {
	// RGB 4×4、alpha 2×2：驗證雙線性取樣的具體數值。
	rgb := makeTex("9rgb", 4, 4, func(x, y int) (byte, byte, byte, byte) {
		return byte(x * 40), byte(y * 50), 7, 255
	})
	alphaVals := [2][2]byte{{0, 100}, {200, 255}}
	alpha := makeTex("9a", 2, 2, func(x, y int) (byte, byte, byte, byte) {
		v := alphaVals[y][x]
		return v, v, v, 255
	})
	uvJSON := `{"UV":{"serializedVersion":"2","x":0,"y":0,"width":1,"height":1},"Dimension":{"x":0,"y":0,"width":1,"height":1}}`
	out, err := artFromParts([]*unityasset.Texture2D{alpha, rgb}, map[string]string{"9data": uvJSON})
	if err != nil {
		t.Fatalf("artFromParts: %v", err)
	}
	if out.Bounds() != image.Rect(0, 0, 4, 4) {
		t.Fatalf("bounds = %v", out.Bounds())
	}
	wantAlpha := map[[2]int]byte{
		{0, 0}: 0,
		{3, 0}: 100,
		{1, 1}: 72,
		{2, 2}: 200,
		{3, 3}: 255,
	}
	for p, want := range wantAlpha {
		got := out.NRGBAAt(p[0], p[1])
		if got.A != want {
			t.Errorf("alpha(%d,%d) = %d，want %d", p[0], p[1], got.A, want)
		}
		if got.R != byte(p[0]*40) || got.G != byte(p[1]*50) || got.B != 7 {
			t.Errorf("RGB(%d,%d) = (%d,%d,%d)，want (%d,%d,7)", p[0], p[1], got.R, got.G, got.B, p[0]*40, p[1]*50)
		}
	}
}

func TestArtFromPartsUVCrop(t *testing.T) {
	// 8×8 RGB＋8×8 全白 alpha；UV 矩形 x=0.25、y=0.25、w=0.5、h=0.5 → 裁切 (2,2) 起 4×4。
	rgb := makeTex("12rgb", 8, 8, func(x, y int) (byte, byte, byte, byte) {
		return byte(x * 10), byte(y * 10), 1, 255
	})
	alpha := makeTex("12a", 8, 8, func(x, y int) (byte, byte, byte, byte) { return 255, 255, 255, 255 })
	uvJSON := `{"UV":{"serializedVersion":"2","x":0.25,"y":0.25,"width":0.5,"height":0.5}}`
	out, err := artFromParts([]*unityasset.Texture2D{rgb, alpha}, map[string]string{"12data": uvJSON})
	if err != nil {
		t.Fatalf("artFromParts: %v", err)
	}
	if out.Bounds() != image.Rect(0, 0, 4, 4) {
		t.Fatalf("bounds = %v，want 4×4", out.Bounds())
	}
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			got := out.NRGBAAt(x, y)
			wantR, wantG := byte((x+2)*10), byte((y+2)*10)
			if got.R != wantR || got.G != wantG || got.B != 1 || got.A != 255 {
				t.Fatalf("(%d,%d) = %v，want (%d,%d,1,255)", x, y, got, wantR, wantG)
			}
		}
	}
}

func TestArtFromPartsFallbacks(t *testing.T) {
	// 沒有 UV JSON → 整張 RGB；沒有 alpha → alpha 255。
	rgb := makeTex("5rgb", 5, 3, func(x, y int) (byte, byte, byte, byte) {
		return byte(x), byte(y), 9, 255
	})
	out, err := artFromParts([]*unityasset.Texture2D{rgb}, nil)
	if err != nil {
		t.Fatalf("artFromParts: %v", err)
	}
	if out.Bounds() != image.Rect(0, 0, 5, 3) {
		t.Fatalf("bounds = %v，want 5×3", out.Bounds())
	}
	if got := out.NRGBAAt(4, 2); got.R != 4 || got.G != 2 || got.B != 9 || got.A != 255 {
		t.Fatalf("(4,2) = %v", got)
	}

	// alpha 門檻：<=4 → 0、>=251 → 255。
	for _, tc := range []struct {
		in   byte
		want byte
	}{{3, 0}, {100, 100}, {254, 255}} {
		a := makeTex("6a", 4, 4, func(x, y int) (byte, byte, byte, byte) { return tc.in, tc.in, tc.in, 255 })
		r := makeTex("6rgb", 4, 4, func(x, y int) (byte, byte, byte, byte) { return 1, 2, 3, 255 })
		uv := `{"UV":{"x":0,"y":0,"width":1,"height":1}}`
		o, err := artFromParts([]*unityasset.Texture2D{r, a}, map[string]string{"6data": uv})
		if err != nil {
			t.Fatalf("artFromParts(%d): %v", tc.in, err)
		}
		if got := o.NRGBAAt(1, 1).A; got != tc.want {
			t.Fatalf("alpha in=%d → %d，want %d", tc.in, got, tc.want)
		}
	}

	// 缺少 RGB → ErrNoAsset。
	a := makeTex("7a", 4, 4, func(x, y int) (byte, byte, byte, byte) { return 255, 255, 255, 255 })
	if _, err := artFromParts([]*unityasset.Texture2D{a}, nil); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("缺 RGB 錯誤 = %v，want ErrNoAsset", err)
	}
	if _, err := artFromParts(nil, nil); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("空貼圖錯誤 = %v，want ErrNoAsset", err)
	}
}

func TestBundleName(t *testing.T) {
	cases := []struct {
		kind string
		id   int
		want string
	}{
		{KindIcon, 5, "monstericons/0005i"},
		{KindIcon, 10320, "monstericons/10320i"},
		{KindIcon, 11128, "monstericons/11128i"},
		{KindArt, 11128, "monstertexture2x/11128"},
		{KindArt, 5, "monstertexture2x/5"},
		{"banner", 1, ""},
	}
	for _, c := range cases {
		if got := BundleName(c.kind, c.id); got != c.want {
			t.Errorf("BundleName(%q,%d) = %q，want %q", c.kind, c.id, got, c.want)
		}
	}
}

func TestStoreRenderConcurrencyLimit(t *testing.T) {
	dir := t.TempDir()
	src := newFakeSource(nil)
	store := NewStore(dir, src)
	store.MaxConcurrentRenders = 1
	var mu sync.Mutex
	cur, peak := 0, 0
	store.render = func(kind string, bundle []byte) (*image.NRGBA, error) {
		mu.Lock()
		cur++
		if cur > peak {
			peak = cur
		}
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		cur--
		mu.Unlock()
		return image.NewNRGBA(image.Rect(0, 0, 3, 3)), nil
	}
	var wg sync.WaitGroup
	for id := 1; id <= 4; id++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, _, err := store.Get(context.Background(), KindIcon, id); err != nil {
				t.Errorf("icon-%d 取得失敗：%v", id, err)
			}
		}(id)
	}
	wg.Wait()
	if peak != 1 {
		t.Fatalf("同時 render 峰值 = %d，want 1", peak)
	}
}

func TestStoreConcurrentTransientSharedFailure(t *testing.T) {
	dir := t.TempDir()
	var calls atomic.Int32
	src := newFakeSource(func(ctx context.Context, kind string, id int) ([]byte, error) {
		calls.Add(1)
		time.Sleep(60 * time.Millisecond)
		return nil, errors.New("upstream down")
	})
	store := NewStore(dir, src)
	store.render = testRender
	const workers = 6
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, errs[i] = store.Get(context.Background(), KindIcon, 77)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err == nil || errors.Is(err, ErrNoAsset) {
			t.Fatalf("worker %d err = %v，want 暫時性錯誤", i, err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("同時失敗的等待者應共用結果：FetchBundle %d 次，want 1", got)
	}
}

func TestStoreCanceledLeaderWaiterRetries(t *testing.T) {
	dir := t.TempDir()
	var calls atomic.Int32
	src := newFakeSource(func(ctx context.Context, kind string, id int) ([]byte, error) {
		if calls.Add(1) == 1 {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return []byte("fake-bundle"), nil
	})
	store := NewStore(dir, src)
	store.render = testRender

	leaderCtx, cancel := context.WithCancel(context.Background())
	leaderDone := make(chan error, 1)
	go func() {
		_, _, err := store.Get(leaderCtx, KindIcon, 88)
		leaderDone <- err
	}()
	time.Sleep(30 * time.Millisecond)
	waiterDone := make(chan error, 1)
	go func() {
		_, _, err := store.Get(context.Background(), KindIcon, 88)
		waiterDone <- err
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	if err := <-leaderDone; err == nil {
		t.Fatal("領導者被取消應回錯誤")
	}
	if err := <-waiterDone; err != nil {
		t.Fatalf("等待者應以自己 ctx 重試成功：%v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls = %d，want 2", got)
	}
}

func TestArtFromPartsUVOverflowRejected(t *testing.T) {
	// 惡意巨大 UV（width=4.5e15）過去會在 float→int 轉換與 rx0+rw 溢位後讓
	// image.NewNRGBA panic；現在必須回 ErrNoAsset。
	rgb := makeTex("13rgb", 8, 8, func(x, y int) (byte, byte, byte, byte) { return 1, 2, 3, 255 })
	uv := `{"UV":{"x":0.75,"y":0,"width":4503599627370495.5,"height":1}}`
	if _, err := artFromParts([]*unityasset.Texture2D{rgb}, map[string]string{"13data": uv}); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("巨大 UV 錯誤 = %v，want ErrNoAsset", err)
	}
	uv2 := `{"UV":{"x":-1e300,"y":0,"width":1e300,"height":1e300}}`
	if _, err := artFromParts([]*unityasset.Texture2D{rgb}, map[string]string{"13data": uv2}); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("極端 UV 錯誤 = %v，want ErrNoAsset", err)
	}
}

func TestArtFromPartsSingleRGBAPreservesAlpha(t *testing.T) {
	// 沒有獨立 alpha 貼圖時，單張貼圖自身的 alpha 應保留（RGBA32 可帶透明）。
	rgb := makeTex("14rgb", 4, 4, func(x, y int) (byte, byte, byte, byte) { return 10, 20, 30, 77 })
	out, err := artFromParts([]*unityasset.Texture2D{rgb}, nil)
	if err != nil {
		t.Fatalf("artFromParts: %v", err)
	}
	if got := out.NRGBAAt(2, 1); got.R != 10 || got.G != 20 || got.B != 30 || got.A != 77 {
		t.Fatalf("(2,1) = %v，want (10,20,30,77)", got)
	}
}
