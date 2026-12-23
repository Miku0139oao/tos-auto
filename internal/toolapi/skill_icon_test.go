package toolapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/wiki"
)

func TestParseSkillIcons(t *testing.T) {
	got := parseSkillIcons(" SKI089.png , 風化珠_1.PNG, , SKI089.png, {{Icon|foo.png}}, a/b.png, a\\b.png, File:SKI001.png, SI Bread.png, bad\tname.png, noext, .png, a|b.png, x=y.png, #h.png, ../up.png, good.jpeg, anim.GIF ")
	want := []string{"SKI089.png", "風化珠_1.PNG", "SI Bread.png", "good.jpeg", "anim.GIF"}
	if len(got) != len(want) {
		t.Fatalf("parseSkillIcons = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("parseSkillIcons = %v，期望 %v", got, want)
		}
	}
	if parseSkillIcons("") != nil || parseSkillIcons("  , , ") != nil {
		t.Error("空字串應回傳 nil")
	}
}

func TestCapitalizeFirst(t *testing.T) {
	cases := map[string]string{
		"road-roller.png": "Road-roller.png",
		"SKI001.png":      "SKI001.png",
		"風化珠.png":         "風化珠.png",
		"":                "",
	}
	for in, want := range cases {
		if got := capitalizeFirst(in); got != want {
			t.Errorf("capitalizeFirst(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestAssignSkillIcons(t *testing.T) {
	// 單段單圖示
	got := assignSkillIcons([]string{"先攻盾"}, []string{"A.png"})
	want := [][]string{{"A.png"}}
	if len(got) != 1 || len(got[0]) != 1 || got[0][0] != "A.png" {
		t.Errorf("單段單圖示 = %v，期望 %v", got, want)
	}

	// 單段多圖示 -> 最多取前 2 個
	got = assignSkillIcons([]string{"光暗盾-限"}, []string{"L.png", "D.png", "LIM.png"})
	want = [][]string{{"L.png", "D.png"}}
	if len(got) != 1 || len(got[0]) != 2 || got[0][0] != "L.png" || got[0][1] != "D.png" {
		t.Errorf("單段多圖示 = %v，期望 %v", got, want)
	}

	// 多段技能：整組圖示放在第一段開頭（最多 2 個），其餘分段不重複。
	// 圖示順序與分段名稱沒有可靠對應（ES284「無限回復 ‧ 越攻越強」清單順序相反），
	// 不逐一分配到各分段，避免把圖示掛錯。
	for _, tc := range []struct {
		parts []string
		icons []string
		want  [][]string
	}{
		{[]string{"無限回復", "越攻越強"}, []string{"SKI018.png", "SKI082.png"}, [][]string{{"SKI018.png", "SKI082.png"}, nil}},
		{[]string{"先攻", "燃燒", "風化"}, []string{"A.png"}, [][]string{{"A.png"}, nil, nil}},
		{[]string{"先攻", "盾"}, []string{"A.png", "B.png", "C.png"}, [][]string{{"A.png", "B.png"}, nil}},
	} {
		got := assignSkillIcons(tc.parts, tc.icons)
		if len(got) != len(tc.want) {
			t.Errorf("assignSkillIcons(%v, %v) = %v，期望 %v", tc.parts, tc.icons, got, tc.want)
			continue
		}
		for i := range tc.want {
			if strings.Join(got[i], ",") != strings.Join(tc.want[i], ",") {
				t.Errorf("assignSkillIcons(%v, %v)[%d] = %v，期望 %v", tc.parts, tc.icons, i, got[i], tc.want[i])
			}
		}
	}
	if got := assignSkillIcons(nil, []string{"A.png"}); got != nil {
		t.Errorf("空分段應回 nil，得到 %v", got)
	}
	if got := assignSkillIcons([]string{"先攻"}, nil); got != nil {
		t.Errorf("空圖示應回 nil，得到 %v", got)
	}
}

func TestSkillIconFiles(t *testing.T) {
	cases := []struct {
		name string
		s    *model.Skill
		want []string
	}{
		{"nil", nil, nil},
		{"只有 icon 欄", &model.Skill{Icon: "SI011.png"}, []string{"SI011.png"}},
		{"raw icon..icon4 依序", &model.Skill{
			Icon: "SI121.png",
			Raw:  `{"name":"CD重置","icon":"SI121.png","icon2":"ESE008.png","icon3":"SI106.png","icon4":"SI124.png"}`,
		}, []string{"SI121.png", "ESE008.png", "SI106.png", "SI124.png"}},
		{"raw 單一參數逗號清單", &model.Skill{
			Icon: "SKI589.png,SKI018.png,SKI436.png",
			Raw:  `{"icon":"SKI589.png,SKI018.png,SKI436.png"}`,
		}, []string{"SKI589.png", "SKI018.png", "SKI436.png"}},
		{"raw 壞掉退回 Icon", &model.Skill{Icon: "A.png", Raw: `not-json`}, []string{"A.png"}},
		{"重複與非法值過濾", &model.Skill{
			Icon: "A.png",
			Raw:  `{"icon":"A.png","icon2":"bad/name.png","icon3":"B.png","icon4":"A.png"}`,
		}, []string{"A.png", "B.png"}},
	}
	for _, tc := range cases {
		got := SkillIconFiles(tc.s)
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: SkillIconFiles = %v，期望 %v", tc.name, got, tc.want)
		}
	}
}

func TestBriefFromSkillIncludesIcon(t *testing.T) {
	b := BriefFromSkill(&model.Skill{Name: "測試敵技", Kind: "enemy", Icon: " SKI001.png "})
	if b == nil || b.Icon != "SKI001.png" {
		t.Fatalf("BriefFromSkill Icon = %+v", b)
	}
}

func TestSkillIconsForDisplay(t *testing.T) {
	cases := []struct {
		name, raw string
		want      []string
	}{
		{"先攻盾", "A.png", []string{"A.png"}},
		{"光暗盾-限", "L.png,D.png,LIM.png", []string{"L.png", "D.png"}},
		{"無限回復 ‧ 越攻越強", "SKI018.png,SKI082.png", []string{"SKI018.png", "SKI082.png"}},
		{"CD重置 ‧ 無法控制", "SI121.png,ESE008.png,SI106.png,SI124.png", []string{"SI121.png", "ESE008.png"}},
		{"", "A.png", nil},
		{"技能", "bad|name.png,A.png", []string{"A.png"}},
		{"技能", "", nil},
		{"暗禁消", "SI042.png", []string{"SI042.png"}},
	}
	for _, tc := range cases {
		got := SkillIconsForDisplay(tc.name, tc.raw)
		if len(got) != len(tc.want) {
			t.Errorf("SkillIconsForDisplay(%q, %q) = %v，期望 %v", tc.name, tc.raw, got, tc.want)
			continue
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Errorf("SkillIconsForDisplay(%q, %q) = %v，期望 %v", tc.name, tc.raw, got, tc.want)
			}
		}
	}
}

func TestWikiSkillIconBatchesRequests(t *testing.T) {
	fakePNG := []byte("\x89PNG\r\n\x1a\nfake-body")
	var apiCalls, downloads atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api.php":
			apiCalls.Add(1)
			_ = r.ParseForm()
			if got := r.Form.Get("iiurlwidth"); got != "64" {
				t.Errorf("iiurlwidth = %q, want 64", got)
			}
			var pages []any
			for _, title := range strings.Split(r.Form.Get("titles"), "|") {
				name := strings.TrimPrefix(title, "File:")
				page := map[string]any{"ns": 6, "title": title}
				switch name {
				case "SI001.png", "SI002.png", "si-lower.png":
					page["imageinfo"] = []any{map[string]any{
						"url":      srv.URL + "/orig/" + name,
						"thumburl": srv.URL + "/thumb/" + name,
						"mime":     "image/png",
					}}
				default:
					page["missing"] = true
				}
				pages = append(pages, page)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"batchcomplete": true,
				"query":         map[string]any{"pages": pages},
			})
		case "/thumb/SI001.png", "/thumb/SI002.png", "/thumb/si-lower.png":
			downloads.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(fakePNG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := wiki.NewClient()
	c.BaseURL = srv.URL + "/api.php"
	c.MinInterval = 0
	c.MaxRetries = 0
	c.HTTP = srv.Client()
	fn := wikiSkillIconWithClient(c)

	type res struct {
		img []byte
		err error
	}
	results := make(chan res, 5)
	for _, name := range []string{"SI001.png", "SI002.png", "SI001.png", "si-lower.png", "missing.png"} {
		go func(name string) {
			img, _, err := fn(context.Background(), name)
			results <- res{img, err}
		}(name)
	}
	okCount, errCount := 0, 0
	for i := 0; i < 5; i++ {
		r := <-results
		switch {
		case r.err != nil:
			errCount++
		case bytes.Equal(r.img, fakePNG):
			okCount++
		}
	}
	if okCount != 4 || errCount != 1 {
		t.Fatalf("ok=%d err=%d，期望 4/1", okCount, errCount)
	}
	if got := apiCalls.Load(); got != 1 {
		t.Errorf("api.php 呼叫次數 = %d，期望 1（同批合併查圖資）", got)
	}
	if got := downloads.Load(); got != 3 {
		t.Errorf("下載次數 = %d，期望 3（同檔名只下載一次）", got)
	}
}

func sha12(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

func TestRenderStageSkillIcons_CacheHashAndFallback(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{
		{Name: "兩段技A ‧ 兩段技B", Kind: "enemy", SrcID: "100", Icon: "SKI089.png,SKI013.png"},
		{Name: "多圖光暗盾", Kind: "enemy", SrcID: "101", Icon: "風化珠.png,B.png,C.png"},
		{Name: "缺圖技能", Kind: "enemy", SrcID: "102", Icon: "FAIL.png"},
		{Name: "同名盾", Kind: "enemy", SrcID: "103", Icon: "EXACT.png", WikiPage: "Template:ES103"},
		{Name: "同名盾", Kind: "enemy", SrcID: "104", Icon: "WRONG.png", WikiPage: "Template:ES104"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertStages([]model.Stage{{
		Page: "圖示關卡頁", Name: "圖示測試關卡", Category: "測試",
		Waves: []model.Wave{
			{
				Idx: 1, EnemyName: "測試敵", Attr: "暗", HP: "1000",
				ESIDs:   []string{"100", "101", "102", "103"},
				ESNames: []string{"兩段技A ‧ 兩段技B", "多圖光暗盾", "缺圖技能", "同名盾"},
			},
		},
	}}); err != nil {
		t.Fatal(err)
	}

	png1 := []byte("\x89PNG\r\n\x1a\nICON_ONE_BYTES")
	png2 := []byte("\x89PNG\r\n\x1a\nICON_TWO_BYTES")
	var calls atomic.Int32
	var failCalls atomic.Int32
	var reqMu sync.Mutex
	requested := map[string]int{}
	useAltPNG := false
	a.SkillIcon = func(ctx context.Context, filename string) ([]byte, string, error) {
		calls.Add(1)
		reqMu.Lock()
		requested[filename]++
		reqMu.Unlock()
		if filename == "FAIL.png" {
			failCalls.Add(1)
			if !useAltPNG {
				return nil, "", errors.New("not found")
			}
		}
		if useAltPNG {
			return png2, "image/png", nil
		}
		return png1, "image/png", nil
	}

	dir := t.TempDir()
	resA, err := a.Render("stage", "圖示測試關卡", RenderOptions{OutDir: dir, WithImage: true})
	if err != nil {
		t.Fatalf("Render(WithImage=true): %v", err)
	}
	rawA, err := os.ReadFile(resA.File)
	if err != nil {
		t.Fatal(err)
	}
	svgA := string(rawA)
	defRe := regexp.MustCompile(`id="esic-ST-[0-9]+-[0-9]+"`)
	if ids := defRe.FindAllString(svgA, -1); len(ids) != 5 {
		t.Errorf("應為 5 個成功取得的敵技圖示各定義一次 <defs> id（含 cid），實際 %v", ids)
	}
	if got := strings.Count(svgA, `<use href="#esic-ST-`); got != 5 {
		t.Errorf("SKI089、SKI013（第一段代表圖示）、風化珠、B、EXACT 應各被 1 個 chip 引用，實際 <use> %d 次", got)
	}
	// 依序：兩段技（第一段帶 2 圖）、多圖光暗盾（前 2 圖）、缺圖技能（FAIL）、同名盾（以 ESID 103 對位 EXACT.png）
	if calls.Load() != 6 {
		t.Fatalf("首次應抓取 6 個圖示（C.png 超過上限、WRONG.png 非本 ESID 皆略過），實際 calls=%d requested=%v", calls.Load(), requested)
	}
	for _, fn := range []string{"SKI089.png", "SKI013.png", "風化珠.png", "B.png", "FAIL.png", "EXACT.png"} {
		if requested[fn] != 1 {
			t.Errorf("應抓取 %s 一次，實際 %d", fn, requested[fn])
		}
	}
	for _, fn := range []string{"C.png", "WRONG.png"} {
		if requested[fn] != 0 {
			t.Errorf("不應抓取 %s，實際 %d 次", fn, requested[fn])
		}
	}
	if failCalls.Load() != 1 {
		t.Fatalf("FAIL.png 首次 failCalls = %d，期望 1", failCalls.Load())
	}
	// 快取檔名：ASCII 前綴（純中文則無）＋檔名 sha256 前 12 碼，獨立於被測 helper 驗證。
	imgPath := filepath.Join(dir, ".cache", "esicon-"+sha12("風化珠.png")+".img")
	if _, err := os.Stat(imgPath); err != nil {
		t.Errorf("應寫入安全檔名的圖示快取 %s：%v", imgPath, err)
	}
	exactPath := filepath.Join(dir, ".cache", "esicon-EXACT-"+sha12("EXACT.png")+".img")
	if _, err := os.Stat(exactPath); err != nil {
		t.Errorf("ASCII 檔名應保留前綴與雜湊，缺少 %s：%v", exactPath, err)
	}
	failPath := filepath.Join(dir, ".cache", "esicon-FAIL-"+sha12("FAIL.png")+".fail")
	if _, err := os.Stat(failPath); err != nil {
		t.Errorf("失敗後應寫入 .fail 負向快取 %s：%v", failPath, err)
	}

	// force=false 清掉 manifest 觸發重建：應完全走快取與負向快取，SkillIcon calls 不增加
	calls.Store(0)
	failCalls.Store(0)
	if err := os.Remove(filepath.Join(dir, "manifest.json")); err != nil {
		t.Fatalf("移除 manifest 失敗：%v", err)
	}
	resB, err := a.Render("stage", "圖示測試關卡", RenderOptions{OutDir: dir, WithImage: true})
	if err != nil {
		t.Fatal(err)
	}
	if resB.Cached {
		t.Error("移除 manifest 後重建不應回報 Cached=true")
	}
	if resB.Hash != resA.Hash {
		t.Errorf("重建後 hash 應與首次相同：%s vs %s", resB.Hash, resA.Hash)
	}
	if calls.Load() != 0 {
		t.Errorf("快取命中與 24h 負向快取期間不應重打 SkillIcon，calls=%d", calls.Load())
	}

	// --no-image 應跳過抓取並產生不同 hash
	calls.Store(0)
	resNoImg, err := a.Render("stage", "圖示測試關卡", RenderOptions{OutDir: dir, WithImage: false})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Errorf("WithImage=false 不應呼叫 SkillIcon，calls=%d", calls.Load())
	}
	if resNoImg.Hash == resA.Hash {
		t.Errorf("WithImage=false 與 WithImage=true 的 hash 不應相同")
	}
	rawNoImg, _ := os.ReadFile(resNoImg.File)
	if strings.Contains(string(rawNoImg), "esic-") {
		t.Error("WithImage=false 不應嵌入敵技圖示")
	}

	// useAltPNG + Force=true：FAIL.png 成功後移除 .fail，且圖片位元組變更會讓 spec Hash 改變
	useAltPNG = true
	resForce, err := a.Render("stage", "圖示測試關卡", RenderOptions{OutDir: dir, WithImage: true, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(failPath); !os.IsNotExist(err) {
		t.Error("Force 重抓成功後應移除 .fail 標記")
	}
	if resForce.Hash == resA.Hash {
		t.Error("SkillIcons 內容變更後 hash 應改變")
	}

	// Force=true 若重抓失敗，仍保留舊快取圖示不應遺失
	a.SkillIcon = func(ctx context.Context, filename string) ([]byte, string, error) {
		return nil, "", errors.New("temporary outage")
	}
	resKept, err := a.Render("stage", "圖示測試關卡", RenderOptions{OutDir: dir, WithImage: true, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	rawKept, _ := os.ReadFile(resKept.File)
	if !defRe.Match(rawKept) {
		t.Error("Force 重抓失敗時應保留既有磁碟圖示快取")
	}
}

func TestRenderStageSkillIconsTimeoutNegativeCache(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{
		{Name: "慢圖示", Kind: "enemy", SrcID: "200", Icon: "SLOW.png"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertStages([]model.Stage{{
		Page: "逾時頁", Name: "逾時測試關卡", Category: "測試",
		Waves: []model.Wave{{Idx: 1, EnemyName: "敵", HP: "1", ESIDs: []string{"200"}, ESNames: []string{"慢圖示"}}},
	}}); err != nil {
		t.Fatal(err)
	}
	oldTimeout := skillIconTimeout
	skillIconTimeout = 25 * time.Millisecond
	defer func() { skillIconTimeout = oldTimeout }()

	var calls atomic.Int32
	a.SkillIcon = func(ctx context.Context, filename string) ([]byte, string, error) {
		calls.Add(1)
		<-ctx.Done()
		return nil, "", ctx.Err()
	}
	dir := t.TempDir()
	if _, err := a.Render("stage", "逾時測試關卡", RenderOptions{OutDir: dir, WithImage: true}); err != nil {
		t.Fatalf("單一圖示逾時應退回向量圖示而非讓 Render 失敗：%v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("首次應嘗試抓 1 次，實際 %d", calls.Load())
	}
	failPath := filepath.Join(dir, ".cache", "esicon-SLOW-"+sha12("SLOW.png")+".fail")
	if _, err := os.Stat(failPath); err != nil {
		t.Errorf("單一圖示逾時應寫入 .fail 負向快取 %s：%v", failPath, err)
	}
	// 負向快取生效：清掉 manifest 重建時不再重打（否則每次 Render 都要再等一次逾時）。
	calls.Store(0)
	if err := os.Remove(filepath.Join(dir, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Render("stage", "逾時測試關卡", RenderOptions{OutDir: dir, WithImage: true}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Errorf("24h 負向快取期間不應重試逾時圖示，calls=%d", calls.Load())
	}
}

func TestRenderStageSkillIconsCanceled(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{
		{Name: "慢圖示二", Kind: "enemy", SrcID: "201", Icon: "SLOW2.png"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertStages([]model.Stage{{
		Page: "取消頁", Name: "取消測試關卡", Category: "測試",
		Waves: []model.Wave{{Idx: 1, EnemyName: "敵", HP: "1", ESIDs: []string{"201"}, ESNames: []string{"慢圖示二"}}},
	}}); err != nil {
		t.Fatal(err)
	}
	oldTimeout := skillIconTimeout
	skillIconTimeout = 500 * time.Millisecond
	defer func() { skillIconTimeout = oldTimeout }()

	var calls atomic.Int32
	a.SkillIcon = func(ctx context.Context, filename string) ([]byte, string, error) {
		calls.Add(1)
		<-ctx.Done()
		return nil, "", ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	dir := t.TempDir()
	if _, err := a.Render("stage", "取消測試關卡", RenderOptions{OutDir: dir, WithImage: true, Context: ctx}); err == nil {
		t.Fatal("抓圖途中被取消時 Render 應回傳錯誤，不寫出缺圖半成品")
	}
	if calls.Load() != 1 {
		t.Errorf("應只嘗試抓取 1 次後隨取消結束，實際 %d", calls.Load())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("取消後不應留下任何輸出（SVG／manifest／.fail），實際 %v", entries)
	}
}
