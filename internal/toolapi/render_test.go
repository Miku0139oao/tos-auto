package toolapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/render"
)

func TestRenderImageCardAndManifest(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{
		{Name: "測試主動技", Kind: "active", Effect: "造成全體傷害並回復生命", MaxCD: 10, MinCD: 4},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertCards([]model.Card{
		{ID: 1, Name: "測試卡", Attr: "水", Race: "人類", Star: 6, Cost: 20,
			ActiveSkill: "測試主動技", HPMax: 3000, ATKMax: 1500, RECMax: 400,
			Tags: []string{"fixed-board"}},
	}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "generated")

	res, err := a.RenderImage("card", "1", dir, false)
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	if res.Cached || res.Hash == "" || res.DataVersion == "" {
		t.Errorf("首次生成結果 = %+v", res)
	}
	if _, err := os.Stat(res.File); err != nil {
		t.Fatalf("圖檔不存在：%v", err)
	}
	if _, err := os.Stat(render.ManifestPath(dir)); err != nil {
		t.Fatalf("manifest 不存在：%v", err)
	}

	// 相同資料應回傳快取
	res2, err := a.RenderImage("card", "1", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res2.Cached || res2.Hash != res.Hash {
		t.Errorf("第二次應為快取：%+v", res2)
	}

	// force 應重新生成
	res3, err := a.RenderImage("card", "1", dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if res3.Cached {
		t.Error("force=true 不應回傳快取")
	}

	// 版本檢查：資料版本一致時不過期
	chk, err := a.CheckImages(dir)
	if err != nil {
		t.Fatal(err)
	}
	if chk.Checked != 1 || chk.StaleCount != 0 {
		t.Errorf("CheckImages = %+v，期望 1 張且無過期", chk)
	}

	// 資料快照更新後應標記為過期
	if err := a.DB.SetMeta("scrape_inc_at", "2026-12-11T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	chk, err = a.CheckImages(dir)
	if err != nil {
		t.Fatal(err)
	}
	if chk.StaleCount != 1 || !chk.Entries[0].Stale {
		t.Errorf("資料版本變更後應過期：%+v", chk)
	}
}

func TestRenderImageEnemy(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{
		{Name: "測試敵技", Kind: "enemy", SrcID: "909", WikiPage: "Template:ES909",
			Family: "屬性符石盾", Effect: "消除所有水符石才能造成傷害", Tags: []string{"attr-rune-shield"}},
	}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	res, err := a.RenderImage("enemy", "測試敵技", dir, false)
	if err != nil {
		t.Fatalf("RenderImage enemy: %v", err)
	}
	base := filepath.Base(res.File)
	if !strings.HasPrefix(base, "enemy-ES909-") || !strings.HasSuffix(base, ".svg") {
		t.Errorf("檔名 = %s，期望 enemy-ES909-<hash>.svg", res.File)
	}
	if _, err := os.Stat(res.File); err != nil {
		t.Fatal(err)
	}
}

func TestRenderImageCardPortrait(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{
		{ID: 1, Name: "測試卡", Attr: "水", Race: "人類", Star: 6, Cost: 20, HPMax: 3000,
			Refine: `[{"level":1,"effect":"回復力 + 20","cost":50}]`},
	}); err != nil {
		t.Fatal(err)
	}
	png := []byte("\x89PNG\r\n\x1a\nfake-image-bytes")
	calls := 0
	a.Portrait = func(ctx context.Context, cardID int) ([]byte, string, error) {
		calls++
		if cardID != 1 {
			t.Errorf("cardID = %d，期望 1", cardID)
		}
		return png, "image/png", nil
	}
	dir := filepath.Join(t.TempDir(), "generated")

	res, err := a.RenderImage("card", "1", dir, false)
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	if !res.Portrait || calls != 1 {
		t.Fatalf("首次生成應嵌入角色圖且抓一次：res=%+v calls=%d", res, calls)
	}
	raw, err := os.ReadFile(res.File)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "data:image/png;base64,") || !strings.Contains(string(raw), `<image `) {
		t.Error("SVG 未嵌入角色圖 data URI")
	}
	for _, want := range []string{"昇華", "Lv.1：回復力 + 20（消耗 50）"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("SVG 缺少昇華內容 %q", want)
		}
	}
	cachePath := filepath.Join(dir, ".cache", "card-001.img")
	if _, err := os.Stat(cachePath); err != nil {
		t.Errorf("角色圖快取不存在：%v", err)
	}

	// 第二次應命中 manifest 快取，不再抓圖
	res2, err := a.RenderImage("card", "1", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res2.Cached || !res2.Portrait || calls != 1 {
		t.Errorf("第二次應為快取且不重抓：res=%+v calls=%d", res2, calls)
	}

	// force 應重新抓圖並重繪
	res4, err := a.RenderImage("card", "1", dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if res4.Cached || calls != 2 {
		t.Errorf("force 應重新抓圖：res=%+v calls=%d", res4, calls)
	}
}

func TestRenderImageStage(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{{ID: 424, Name: "永恆之槍 ‧ 奧丁"}}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertStages([]model.Stage{{
		Page: "測試關卡頁", Name: "測試關卡 地獄級", Category: "地獄級",
		Stamina: 50, Battles: 2, Exp: 5000, LimitText: "需完成前置關卡",
		Rewards: `{"關卡成就":[["隊伍中只有火屬性的成員","隊長與戰友相同"]],"通關獎勵":[{"A1":"424","A1U":"1隻"}]}`,
		Waves: []model.Wave{
			{Idx: 1, EnemyName: "聖殿武士 ‧ 露娜", Attr: "光", HP: "1086570", Damage: "7752", CD: "2", Def: "660",
				ESNames: []string{"無法控制"}},
			{Idx: 2, EnemyName: "王", HP: "9999"},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "generated")

	res, err := a.RenderImage("stage", "測試關卡", dir, false)
	if err != nil {
		t.Fatalf("RenderImage(stage): %v", err)
	}
	if res.Portrait {
		t.Error("關卡圖卡不應有角色圖")
	}
	raw, err := os.ReadFile(res.File)
	if err != nil {
		t.Fatal(err)
	}
	svg := string(raw)
	for _, want := range []string{
		"測試關卡 地獄級", "體力", "聖殿武士 ‧ 露娜", "1,086,570", "敵技", "無法控制",
		"入場限制", "關卡成就", "隊伍中只有火屬性的成員", "通關獎勵", "永恆之槍 ‧ 奧丁", "×1",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("關卡圖卡缺少 %q", want)
		}
	}
}

func TestCommaNum(t *testing.T) {
	cases := map[string]string{
		"":        "",
		"0":       "0",
		"007":     "7",
		"999":     "999",
		"1000":    "1,000",
		"1086570": "1,086,570",
		"12a":     "12a",
	}
	for in, want := range cases {
		if got := commaNum(in); got != want {
			t.Errorf("commaNum(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestRenderImageUnknownKind(t *testing.T) {
	a := testAPI(t)
	if _, err := a.RenderImage("bogus", "x", t.TempDir(), false); err == nil {
		t.Error("未知 kind 應回傳錯誤")
	}
}

func TestRenderImageEnemyFilenameSafety(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertSkills([]model.Skill{
		{Name: "路徑穿越敵技", Kind: "enemy", SrcID: `x/../../evil`},
		{Name: "共用ID敵技A", Kind: "enemy", SrcID: "933"},
		{Name: "共用ID敵技B", Kind: "enemy", SrcID: "933"},
	}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	res, err := a.RenderImage("enemy", "路徑穿越敵技", dir, false)
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	if filepath.Dir(res.File) != dir {
		t.Errorf("輸出檔逃出目錄：%s", res.File)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.svg")); err == nil {
		t.Error("發生路徑穿越：上層目錄出現 evil.svg")
	}
	resA, err := a.RenderImage("enemy", "共用ID敵技A", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	resB, err := a.RenderImage("enemy", "共用ID敵技B", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if resA.File == resB.File {
		t.Errorf("共用 SrcID 的敵技應有不同檔名：%s", resA.File)
	}
}

func TestRenderImageRejectsNonImagePortrait(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{{ID: 1, Name: "測試卡", Attr: "水"}}); err != nil {
		t.Fatal(err)
	}
	a.Portrait = func(ctx context.Context, cardID int) ([]byte, string, error) {
		return []byte("<!doctype html><html>error</html>"), "text/html", nil
	}
	dir := t.TempDir()
	res, err := a.RenderImage("card", "1", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Portrait {
		t.Error("非圖片內容不應嵌入角色圖")
	}
	raw, _ := os.ReadFile(res.File)
	if strings.Contains(string(raw), "data:image/") {
		t.Error("SVG 不應包含圖片 data URI")
	}
	if _, err := os.Stat(filepath.Join(dir, ".cache", "card-001.img")); err == nil {
		t.Error("非圖片內容不應寫入快取")
	}
}

func TestStageRewardsAndAttr(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{
		{ID: 1, Name: "測試卡1", Attr: "火"},
		{ID: 3, Name: "測試卡3", Attr: "水"},
		{ID: 1077, Name: "誓約的象徵 ‧ 華爾", Attr: "火"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.UpsertStages([]model.Stage{{
		Page: "獎勵測試頁", Name: "獎勵測試關卡", Category: "地獄級", Stamina: 50, Battles: 2,
		Series: "[[受紋龍庇佑的城鎮]]",
		Rewards: `{"通關獎勵":[
			{"A1":"1","A1U":"1隻","A2":"靈魂","A2U":"200"},
			{"A3":"3","A3U":"× 50","AC1":"Jojo金幣 1,600 個"},
			{"A1U":"2粒"}
		]}`,
		Waves: []model.Wave{
			{Idx: 1, CardID: 1077, EnemyName: "誓約的象徵 ‧ 華爾", Attr: "光", HP: "8834220"},
			{Idx: 2, ESIDs: []string{"3150"}, ESNames: []string{""}, HP: "1"},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	res, err := a.RenderImage("stage", "獎勵測試關卡", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(res.File)
	if err != nil {
		t.Fatal(err)
	}
	svg := string(raw)
	for _, want := range []string{
		"誓約的象徵 ‧ 華爾", // 波次名稱與屬性徽章獨立呈現
		">光</text>",
		"ES3150（名稱未解析）", // ESID 有名無名時的佔位
		"受紋龍庇佑的城鎮",      // 系列名稱去除維基連結語法
		"#1 測試卡1 ×1",
		"靈魂 ×200",
		"#3 測試卡3 × 50",
		"Jojo金幣 1,600 個",
		"魔法石 ×2粒",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("關卡圖卡缺少 %q", want)
		}
	}
	if strings.Contains(svg, "#靈魂") || strings.Contains(svg, "××") || strings.Contains(svg, "[[") {
		t.Error("非卡片獎勵不應加 #、重複乘號或殘留維基語法")
	}
}

func TestStagePicksLatestDuplicateName(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertStages([]model.Stage{
		{Page: "舊頁", Name: "挑戰任務 LV.1", UpdatedAt: "2021-12-05T00:00:00Z",
			Waves: []model.Wave{{Idx: 1, EnemyName: "舊關卡敵人"}}},
		{Page: "新頁", Name: "挑戰任務 LV.1", UpdatedAt: "2026-12-01T00:00:00Z",
			Waves: []model.Wave{{Idx: 1, EnemyName: "新關卡敵人"}}},
	}); err != nil {
		t.Fatal(err)
	}
	res, err := a.RenderImage("stage", "挑戰任務 LV.1", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(res.File)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "新關卡敵人") || strings.Contains(string(raw), "舊關卡敵人") {
		t.Error("同名關卡應取最近更新的一筆")
	}
}

func TestRenderImageStagePortrait(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{
		{ID: 367, Name: "小怪", Attr: "光"},
		{ID: 1077, Name: "誓約的象徵 ‧ 華爾", Attr: "火"},
	}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	seen := map[int]int{}
	a.Portrait = func(ctx context.Context, cardID int) ([]byte, string, error) {
		mu.Lock()
		seen[cardID]++
		mu.Unlock()
		return []byte("\x89PNG\r\n\x1a\nfake"), "image/png", nil
	}
	if err := a.DB.UpsertStages([]model.Stage{{
		Page: "代表圖測試頁", Name: "代表圖測試關卡",
		Waves: []model.Wave{
			{Idx: 1, CardID: 367, EnemyName: "小怪"},
			{Idx: 2, CardID: 1077, EnemyName: "誓約的象徵 ‧ 華爾"},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	res, err := a.RenderImage("stage", "代表圖測試關卡", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Portrait || seen[1077] != 1 || seen[367] != 1 {
		t.Fatalf("關卡應嵌入 BOSS 與各波敵人縮圖：res=%+v seen=%+v", res, seen)
	}
	raw, _ := os.ReadFile(res.File)
	svg := string(raw)
	if !strings.Contains(svg, `data:image/png;base64,`) || !strings.Contains(svg, `<image `) || !strings.Contains(svg, `<use href="#wimg-`) {
		t.Error("關卡 SVG 未嵌入 BOSS 代表圖或波次縮圖")
	}
	// withImage=false 應改用色塊
	res2, err := a.RenderImageOpt("stage", "代表圖測試關卡", dir, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Portrait {
		t.Error("withImage=false 不應嵌入代表圖")
	}
}

func TestRenderImageCacheDetectsCorruptFile(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{{ID: 1, Name: "測試卡", Attr: "水"}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	res, err := a.RenderImage("card", "1", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(res.File, []byte("<svg"), 0o644); err != nil {
		t.Fatal(err)
	}
	res2, err := a.RenderImage("card", "1", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Cached {
		t.Error("檔案大小不符時不應回報快取")
	}
	fi, err := os.Stat(res2.File)
	if err != nil || fi.Size() <= int64(len("<svg")) {
		t.Errorf("檔案應被重繪：err=%v size=%d", err, fi.Size())
	}
}

func TestRenderImagePNG(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{{ID: 1, Name: "測試卡", Attr: "水"}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	old := rasterizePNG
	t.Cleanup(func() { rasterizePNG = old })
	calls := 0
	var gotW, gotH int
	rasterizePNG = func(svgPath, pngPath string, w, h int) error {
		calls++
		gotW, gotH = w, h
		svgBytes, err := os.ReadFile(svgPath)
		if err != nil {
			t.Errorf("轉檔來源 SVG 不存在：%v", err)
		} else {
			svgStr := string(svgBytes)
			if !strings.Contains(svgStr, `width="1800"`) || !strings.Contains(svgStr, `viewBox="0 0 900 `) {
				t.Errorf("暫存 SVG 應保留 viewBox 900 且設定 width=1800，實際前綴：%.160s", svgStr)
			}
		}
		return os.WriteFile(pngPath, append(append([]byte{}, pngMagic...), make([]byte, 20)...), 0o644)
	}

	res, err := a.Render("card", "1", RenderOptions{OutDir: dir, WithImage: false, PNG: true})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if res.PNGFile == "" || res.PNGError != "" || calls != 1 || res.PNGBytes == 0 {
		t.Fatalf("PNG 結果 = %+v calls=%d", res, calls)
	}
	if gotW != 1800 || gotH <= 0 {
		t.Errorf("2× PNG 尺寸 = %dx%d，期望寬 1800", gotW, gotH)
	}
	if _, err := os.Stat(res.PNGFile); err != nil {
		t.Fatalf("PNG 檔不存在：%v", err)
	}
	m, err := render.LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	item := m.Items["card:1"]
	if item.PNGFile != filepath.Base(res.PNGFile) || item.PNGBytes == 0 {
		t.Errorf("manifest PNG 欄位 = %+v", item)
	}

	// 第二次快取命中時應重用既有 PNG，不再轉檔
	res2, err := a.Render("card", "1", RenderOptions{OutDir: dir, WithImage: false, PNG: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res2.Cached || res2.PNGFile == "" || calls != 1 || res2.PNGBytes != res.PNGBytes {
		t.Errorf("快取時 PNG 應重用：res=%+v calls=%d", res2, calls)
	}
}

func TestRenderImageRemovesStalePNGOnRerender(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{{ID: 1, Name: "測試卡", Attr: "水"}}); err != nil {
		t.Fatal(err)
	}
	old := rasterizePNG
	t.Cleanup(func() { rasterizePNG = old })
	rasterizePNG = func(svgPath, pngPath string, w, h int) error {
		return os.WriteFile(pngPath, append(append([]byte{}, pngMagic...), make([]byte, 20)...), 0o644)
	}
	dir := t.TempDir()
	res, err := a.Render("card", "1", RenderOptions{OutDir: dir, WithImage: false, PNG: true})
	if err != nil || res.PNGFile == "" {
		t.Fatalf("首次 PNG：res=%+v err=%v", res, err)
	}
	// 資料版本變更後不帶 PNG 重繪：舊 PNG 屬過期快照，應被清除。
	if err := a.DB.SetMeta("scrape_inc_at", "2026-12-11T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	res2, err := a.Render("card", "1", RenderOptions{OutDir: dir, WithImage: false})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Cached {
		t.Fatal("資料版本變更後不應回報快取")
	}
	if _, err := os.Stat(res.PNGFile); !os.IsNotExist(err) {
		t.Errorf("過期 PNG 應被移除：%v", err)
	}
	m, err := render.LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Items["card:1"].PNGFile != "" {
		t.Errorf("manifest 不應再記錄 PNG：%+v", m.Items["card:1"])
	}
}

func TestRenderImagePNGError(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{{ID: 1, Name: "測試卡", Attr: "水"}}); err != nil {
		t.Fatal(err)
	}
	old := rasterizePNG
	t.Cleanup(func() { rasterizePNG = old })
	rasterizePNG = func(svgPath, pngPath string, w, h int) error {
		return errors.New("boom")
	}
	res, err := a.Render("card", "1", RenderOptions{OutDir: t.TempDir(), WithImage: false, PNG: true})
	if err != nil {
		t.Fatalf("PNG 失敗不應讓整個渲染失敗：%v", err)
	}
	if res.PNGError == "" || res.PNGFile != "" {
		t.Errorf("PNG 失敗結果 = %+v", res)
	}
	if _, err := os.Stat(res.File); err != nil {
		t.Errorf("SVG 仍應存在：%v", err)
	}
}

func TestRenderImagePNGAdaptiveScaleUnderLimit(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{{ID: 1, Name: "測試卡", Attr: "水"}}); err != nil {
		t.Fatal(err)
	}
	old := rasterizePNG
	t.Cleanup(func() { rasterizePNG = old })
	var widths []int
	rasterizePNG = func(svgPath, pngPath string, w, h int) error {
		widths = append(widths, w)
		sz := pngMaxBytes + 1024
		if w <= 1350 { // 1.5x (900*1.5=1350) 降階後壓進上限內
			sz = pngMaxBytes - 1024
		}
		return os.WriteFile(pngPath, append(append([]byte{}, pngMagic...), make([]byte, sz-len(pngMagic))...), 0o644)
	}
	res, err := a.Render("card", "1", RenderOptions{OutDir: t.TempDir(), WithImage: false, PNG: true})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if res.PNGBytes > pngMaxBytes || res.PNGBytes == 0 {
		t.Fatalf("PNGBytes = %d，應壓在 <= %d", res.PNGBytes, pngMaxBytes)
	}
	if len(widths) != 2 || widths[0] != 1800 || widths[1] != 1350 {
		t.Errorf("預期先試 2× (1800) 超過後降為 1.5× (1350)，實際 widths=%v", widths)
	}
}

func TestWritePNG_RecompressOversizeFailureAndLimits(t *testing.T) {
	// 1. scaleSVGRootDims 保留邏輯 viewBox，只改寫根節點 width/height
	sample := `<svg xmlns="http://www.w3.org/2000/svg" width="900" height="500" viewBox="0 0 900 500"><rect/></svg>`
	scaled := scaleSVGRootDims(sample, 900, 500, 1800, 1000)
	if !strings.Contains(scaled, `width="1800" height="1000" viewBox="0 0 900 500"`) {
		t.Errorf("scaleSVGRootDims 結果錯誤：%s", scaled)
	}

	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{{ID: 1, Name: "測試卡", Attr: "水"}}); err != nil {
		t.Fatal(err)
	}

	// 2. 真可解碼 PNG（NoCompression > 5 MiB），經 BestCompression 無損重壓後 <= 5 MiB，於 2× 短路成功
	old := rasterizePNG
	t.Cleanup(func() { rasterizePNG = old })
	img := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	for y := 0; y < 1200; y++ {
		for x := 0; x < 1600; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 32), G: uint8(y % 32), B: 90, A: 255})
		}
	}
	var rawBuf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&rawBuf, img); err != nil {
		t.Fatal(err)
	}
	if rawBuf.Len() <= pngMaxBytes {
		t.Fatalf("NoCompression 測資應超過 5 MiB，實際 %d", rawBuf.Len())
	}
	var attempts int
	rasterizePNG = func(svgPath, pngPath string, w, h int) error {
		attempts++
		return os.WriteFile(pngPath, rawBuf.Bytes(), 0o644)
	}
	resRe, err := a.Render("card", "1", RenderOptions{OutDir: t.TempDir(), WithImage: false, PNG: true})
	if err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || resRe.PNGError != "" || resRe.PNGBytes <= 0 || resRe.PNGBytes > pngMaxBytes {
		t.Fatalf("重壓後應於首階 2× 短路成功：attempts=%d res=%+v", attempts, resRe)
	}

	// 3. 全部尺度皆超過 5 MiB -> 必須刪除殘留檔案、回報 PNGError、manifest 不記 PNG
	dirOver := t.TempDir()
	attempts = 0
	rasterizePNG = func(svgPath, pngPath string, w, h int) error {
		attempts++
		return os.WriteFile(pngPath, append(append([]byte{}, pngMagic...), make([]byte, pngMaxBytes+512)...), 0o644)
	}
	resOver, err := a.Render("card", "1", RenderOptions{OutDir: dirOver, WithImage: false, PNG: true})
	if err != nil {
		t.Fatal(err)
	}
	if attempts != len(pngScaleLadder) {
		t.Errorf("應完整嘗試 %d 個尺度後失敗，實際 %d", len(pngScaleLadder), attempts)
	}
	if resOver.PNGError == "" || resOver.PNGFile != "" || resOver.PNGBytes != 0 {
		t.Errorf("最後一階仍超限不應假成功：%+v", resOver)
	}
	if _, statErr := os.Stat(strings.TrimSuffix(resOver.File, ".svg") + ".png"); !os.IsNotExist(statErr) {
		t.Errorf("超限 PNG 檔應已刪除：%v", statErr)
	}
	if mOver, err := render.LoadManifest(dirOver); err != nil {
		t.Fatal(err)
	} else if it := mOver.Items["card:1"]; it.PNGFile != "" || it.PNGBytes != 0 {
		t.Errorf("超限 PNG 不應記入 manifest：%+v", it)
	}
	// 若既有 manifest 遺留超限 PNG，快取命中時 attachPNG 亦不得重用
	fakeOversizedPath := filepath.Join(dirOver, "card-1.png")
	if err := os.WriteFile(fakeOversizedPath, make([]byte, pngMaxBytes+10), 0o644); err != nil {
		t.Fatal(err)
	}
	resReuse := &RenderResult{File: resOver.File, Hash: resOver.Hash, DataVersion: resOver.DataVersion}
	a.attachPNG(context.Background(), resReuse, render.CardSpec{Kind: "card", ID: "1", Name: "測試卡"}, dirOver, "card:1", render.ManifestItem{
		File: "card-1.svg", PNGFile: "card-1.png", PNGBytes: pngMaxBytes + 10, Hash: resOver.Hash,
	})
	if resReuse.PNGFile != "" || resReuse.PNGError == "" {
		t.Errorf("attachPNG 不應重用超過 5 MiB 的快取 PNG：%+v", resReuse)
	}

	// 4. 第一階 rasterize 失敗應自動降階至下一階成功
	attempts = 0
	var okWidths []int
	rasterizePNG = func(svgPath, pngPath string, w, h int) error {
		attempts++
		if attempts == 1 {
			return errors.New("backend failed at 2x")
		}
		okWidths = append(okWidths, w)
		return os.WriteFile(pngPath, append(append([]byte{}, pngMagic...), make([]byte, 32)...), 0o644)
	}
	resFall, err := a.Render("card", "1", RenderOptions{OutDir: t.TempDir(), WithImage: false, PNG: true})
	if err != nil || resFall.PNGError != "" || len(okWidths) != 1 || okWidths[0] != 1350 {
		t.Fatalf("2× 失敗後應降階至 1.5×(1350) 成功：err=%v widths=%v res=%+v", err, okWidths, resFall)
	}

	// 5. 空白／截斷 PNG 防護：全白圖應被 verifyPNGContent 攔截並降階重試
	var blankBuf bytes.Buffer
	blankImg := image.NewRGBA(image.Rect(0, 0, 200, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 200; x++ {
			blankImg.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	if err := png.Encode(&blankBuf, blankImg); err != nil {
		t.Fatal(err)
	}
	attempts = 0
	rasterizePNG = func(svgPath, pngPath string, w, h int) error {
		attempts++
		if attempts == 1 {
			return os.WriteFile(pngPath, blankBuf.Bytes(), 0o644)
		}
		return os.WriteFile(pngPath, rawBuf.Bytes(), 0o644) // 非空白可解碼 PNG
	}
	resBlank, err := a.Render("card", "1", RenderOptions{OutDir: t.TempDir(), WithImage: false, PNG: true})
	if err != nil || resBlank.PNGError != "" || attempts != 2 {
		t.Fatalf("純白截斷 PNG 應被拒絕並重試下一階：attempts=%d err=%v res=%+v", attempts, err, resBlank)
	}

	// 6. ctx 取消後應立即中止並回錯
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.writePNG(ctx, render.CardSpec{Kind: "card", ID: "C", Name: "N"}, filepath.Join(t.TempDir(), "c.png")); !errors.Is(err, context.Canceled) {
		t.Errorf("已取消的 ctx 應回傳 context.Canceled，實際 %v", err)
	}

	// 7. 邏輯尺寸 > 16384 高時，2× 超過 cairo 32767 上限應直接跳過不送 rasterizePNG
	var bigWaves []render.WaveBlock
	for i := 1; i <= 260; i++ {
		bigWaves = append(bigWaves, render.WaveBlock{
			Label: fmt.Sprintf("R%d", i), Group: fmt.Sprintf("g%d", i), EnemyName: "怪", Attr: "水", HP: "100", ATK: "10",
		})
	}
	var triedHeights []int
	rasterizePNG = func(svgPath, pngPath string, w, h int) error {
		triedHeights = append(triedHeights, h)
		return os.WriteFile(pngPath, append(append([]byte{}, pngMagic...), make([]byte, 32)...), 0o644)
	}
	bigSpec := render.CardSpec{Kind: "stage", ID: "BIG", Name: "超高測試", Waves: bigWaves}
	_, _ = a.writePNG(context.Background(), bigSpec, filepath.Join(t.TempDir(), "big.png"))
	for _, h := range triedHeights {
		if h > pngMaxSide || int64(1400)*int64(h) > pngMaxPixels {
			t.Errorf("超出安全上限的高度不應送進 rasterizePNG：height=%d", h)
		}
	}
}

func TestVerifyPNG(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.png")
	iend := []byte{0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xAE, 0x42, 0x60, 0x82}
	buf := append([]byte{}, pngMagic...)
	buf = append(buf, make([]byte, 16)...)
	binary.BigEndian.PutUint32(buf[16:20], 10)
	binary.BigEndian.PutUint32(buf[20:24], 20)
	buf = append(buf, iend...)
	if err := os.WriteFile(p, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyPNG(p, 10, 20); err != nil {
		t.Errorf("verifyPNG 合法檔：%v", err)
	}
	if err := verifyPNG(p, 11, 20); err == nil {
		t.Error("尺寸不符應報錯")
	}
	// 缺少 IEND（半截檔）必須被拒絕。
	trunc := filepath.Join(dir, "trunc.png")
	if err := os.WriteFile(trunc, buf[:len(buf)-12], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyPNG(trunc, 10, 20); err == nil {
		t.Error("缺少 IEND 應報錯")
	}
	bad := filepath.Join(dir, "bad.png")
	if err := os.WriteFile(bad, []byte("not png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyPNG(bad, 10, 20); err == nil {
		t.Error("非 PNG 應報錯")
	}
}

func TestCheckImagesReportsOrphanPNG(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{{ID: 1, Name: "測試卡", Attr: "水"}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := a.Render("card", "1", RenderOptions{OutDir: dir, WithImage: false}); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(dir, "orphan.png")
	if err := os.WriteFile(orphan, append(append([]byte{}, pngMagic...), make([]byte, 20)...), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := a.CheckImages(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range res.Entries {
		if e.File == "orphan.png" && e.Stale && strings.Contains(e.Reason, "孤兒") {
			found = true
		}
	}
	if !found || res.StaleCount == 0 {
		t.Errorf("應回報孤兒 PNG：%+v", res)
	}
}

func TestCompactVersionUsesNewerSnapshot(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.SetMeta("scrape_full_at", "2026-12-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.SetMeta("scrape_inc_at", "2026-11-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if v := a.compactVersion(); !strings.Contains(v, "2026-12-01T00:00:00Z") {
		t.Errorf("頁尾應取較新的全量時間：%s", v)
	}
}

func TestRenderStageRoundsAndBossPhases(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertStages([]model.Stage{{
		Page: "測試雙血頁", Name: "測試回合分群", Battles: 3,
		Waves: []model.Wave{
			{Idx: 1, Round: "1", CardID: 1, EnemyName: "左護法", Flags: []string{"同場"}},
			{Idx: 2, Round: "1", CardID: 2, EnemyName: "右護法", Flags: []string{"同場"}},
			{Idx: 3, Round: "2", CardID: 3, EnemyName: "隨機怪", Flags: []string{"隨機"}},
			{Idx: 4, Round: "3-1", CardID: 4, EnemyName: "最終王", Flags: []string{"雙血"}},
			{Idx: 5, Round: "3-2", CardID: 4, EnemyName: "最終王"},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	res, err := a.RenderImage("stage", "測試回合分群", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(res.File)
	if err != nil {
		t.Fatal(err)
	}
	svg := string(raw)
	for _, want := range []string{"R1", "R2", "R3-1", "R3-2", "共 3 層（5 筆敵人）", "同場"} {
		if !strings.Contains(svg, want) {
			t.Errorf("回合圖卡缺少 %q", want)
		}
	}
	// 最終回合 3-1 與 3-2 兩條血都要標記為 BOSS
	if strings.Count(svg, ">BOSS<") != 2 {
		t.Errorf("王關雙血應有 2 枚 BOSS 標記，實際 %d", strings.Count(svg, ">BOSS<"))
	}
}

func TestRenderLightTheme(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{{ID: 1, Name: "淺色測試卡", Attr: "木"}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	darkRes, err := a.Render("card", "1", RenderOptions{OutDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	lightRes, err := a.Render("card", "1", RenderOptions{OutDir: dir, Theme: "light"})
	if err != nil {
		t.Fatal(err)
	}
	if darkRes.File == lightRes.File {
		t.Fatalf("深淺主題輸出檔名不應衝突：%s", lightRes.File)
	}
	if !strings.HasSuffix(lightRes.File, "-light.svg") {
		t.Errorf("淺色檔名應以 -light.svg 結尾：%s", lightRes.File)
	}
	raw, _ := os.ReadFile(lightRes.File)
	if !strings.Contains(string(raw), `fill="#ffffff"`) {
		t.Error("淺色主題 SVG 應包含白色卡片底色")
	}
}
