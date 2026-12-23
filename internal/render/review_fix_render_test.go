package render

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestLayoutBlocksZeroSpanIsFullWidth 驗證 Block.Span 零值（文件定義為全寬）
// 不再被 layoutBlocks 當成半寬排入雙欄。
func TestLayoutBlocksZeroSpanIsFullWidth(t *testing.T) {
	lay := resolveCanvasLayout(CardSpec{Kind: "card"})
	blocks := []Block{
		{Title: "區塊一", Lines: []string{"內容"}},
		{Title: "區塊二", Lines: []string{"內容"}},
	}
	placed, _ := layoutBlocks(blocks, 0, lay)
	if len(placed) != 2 {
		t.Fatalf("placed = %d，期望 2", len(placed))
	}
	for i, p := range placed {
		if p.pb.w != float64(lay.contentW) {
			t.Errorf("零值 Span 區塊 %d 寬度 = %.1f，期望全寬 %d", i, p.pb.w, lay.contentW)
		}
		if p.x != float64(lay.padding) {
			t.Errorf("零值 Span 區塊 %d x = %.1f，期望 %d", i, p.x, lay.padding)
		}
	}

	// 明確 Span=1 仍維持半寬雙欄。
	half := []Block{
		{Title: "半寬一", Lines: []string{"內容"}, Span: 1},
		{Title: "半寬二", Lines: []string{"內容"}, Span: 1},
	}
	placed, _ = layoutBlocks(half, 0, lay)
	if len(placed) != 2 || placed[0].pb.w != lay.halfW || placed[1].pb.w != lay.halfW {
		t.Fatalf("Span=1 應維持半寬：%+v", placed)
	}
}

// TestPrepareWaveLongRowGapHeight 驗證多個 longRows 之間的 6px 間距計入卡片高度，
// 最後一列不會超出卡片底框。
func TestPrepareWaveLongRowGapHeight(t *testing.T) {
	skills := make([]EnemySkillTag, 0, 5)
	for i := 0; i < 5; i++ {
		skills = append(skills, EnemySkillTag{Name: strings.Repeat("超長敵技名稱", 10), Tier: "shield"})
	}
	wb := WaveBlock{
		Label: "R1", Group: "1", EnemyName: "測試敵人", Attr: "水",
		HP: "100", ATK: "10", CD: "1", Skills: skills,
	}
	pw := prepareWave(wb, 654, darkPalette, nil)
	if len(pw.longRows) != 5 {
		t.Fatalf("longRows = %d，期望 5（技能都應超過膠囊寬度）", len(pw.longRows))
	}
	// 依 renderWaveCard 的實際排版起點計算最後一列底邊。
	sy := 100.0 + pw.headerInfo.extraFlagH
	if pw.skillPL.height > 0 {
		sy += pw.skillPL.height + 6
	}
	bottom := sy
	for _, lr := range pw.longRows {
		bh := float64(len(lr))*18.5 + 12
		bottom = sy + bh
		sy += bh + 6
	}
	if bottom > pw.h {
		t.Errorf("最後一列底邊 %.1f 超出卡片高度 %.1f（差 %.1f）", bottom, pw.h, bottom-pw.h)
	}
}

// TestSVGEscRejectsXMLControlChars 驗證含 XML 1.0 控制字元的文字會被換成 U+FFFD，
// 輸出仍是合法 XML。
func TestSVGEscRejectsXMLControlChars(t *testing.T) {
	if got := esc("a\x01b\x0bc\x0cd\x1fe\uFFFEf"); strings.ContainsAny(got, "\x01\x0b\x0c\x1f") || strings.ContainsRune(got, '\uFFFE') {
		t.Fatalf("esc 未過濾非法控制字元：%q", got)
	}
	spec := CardSpec{
		Kind: "card", ID: "#001", Name: "壞\x01字\x0b元", Subtitle: "副\x00標", Attr: "水",
		Stats:    []Stat{{Label: "HP", Value: "1\x1f"}},
		Sections: []Section{{Title: "效果", Lines: []string{"x\x0cy"}}},
	}
	out := SVG(spec)
	for _, bad := range []string{"\x00", "\x01", "\x0b", "\x0c", "\x1f"} {
		if strings.Contains(out, bad) {
			t.Errorf("SVG 仍含非法控制字元 %q", bad)
		}
	}
	if !strings.Contains(out, "壞\uFFFD字\uFFFD元") {
		t.Error("非法控制字元應替換為 U+FFFD")
	}
	var v any
	if err := xml.Unmarshal([]byte(out), &v); err != nil {
		t.Errorf("含控制字元的 SVG 應仍是合法 XML：%v", err)
	}
}

// TestManifestLockStaleFileReclaimed 驗證殘留（過期）鎖檔可直接取得鎖並在結束後移除。
func TestManifestLockStaleFileReclaimed(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, ".manifest.lock")
	if err := os.WriteFile(lock, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	if err := UpdateManifest(dir, func(m *Manifest) {
		m.Items["card:1"] = ManifestItem{File: "card-1.svg", Hash: "x"}
	}); err != nil {
		t.Fatalf("UpdateManifest: %v", err)
	}
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Errorf("更新結束後鎖檔應移除，stat err=%v", err)
	}
	got, err := LoadManifest(dir)
	if err != nil || got.Items["card:1"].Hash != "x" {
		t.Fatalf("manifest = %+v, err=%v", got, err)
	}
}

// TestManifestLockDirectoryRejected 驗證鎖檔路徑為非空目錄（無法刪除的殘留鎖）時
// 會立刻回錯而不是陷入無限緊湊迴圈。
func TestManifestLockDirectoryRejected(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, ".manifest.lock")
	inner := filepath.Join(lock, "keep")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- UpdateManifest(dir, func(m *Manifest) {
			m.Items["x"] = ManifestItem{Hash: "y"}
		})
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("鎖檔路徑是目錄時應回錯")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("UpdateManifest 未在期限內回錯（疑似無限迴圈）")
	}
	if _, err := os.Stat(inner); err != nil {
		t.Errorf("不應刪除目錄鎖內的檔案：%v", err)
	}
}

// TestManifestLockWaitsForHolder 驗證鎖被其他持有者占用時會等待釋放再進入臨界區。
func TestManifestLockWaitsForHolder(t *testing.T) {
	dir := t.TempDir()
	lf, err := acquireFileLock(filepath.Join(dir, ".manifest.lock"))
	if err != nil {
		t.Fatalf("acquireFileLock: %v", err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(150 * time.Millisecond)
		lf.release()
		close(released)
	}()
	start := time.Now()
	if err := UpdateManifest(dir, func(m *Manifest) {
		m.Items["x"] = ManifestItem{Hash: "y"}
	}); err != nil {
		t.Fatalf("UpdateManifest: %v", err)
	}
	<-released
	if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
		t.Errorf("UpdateManifest 應等待鎖釋放（耗時 %v）", elapsed)
	}
}

// TestUpdateManifestConcurrentMerges 驗證並發 UpdateManifest 不會 lost update。
func TestUpdateManifestConcurrentMerges(t *testing.T) {
	dir := t.TempDir()
	const workers = 8
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := UpdateManifest(dir, func(m *Manifest) {
				n, _ := strconv.Atoi(m.Items["counter"].Hash)
				m.Items["counter"] = ManifestItem{File: "counter", Hash: strconv.Itoa(n + 1)}
			}); err != nil {
				t.Errorf("UpdateManifest: %v", err)
			}
		}()
	}
	wg.Wait()
	got, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Items["counter"].Hash != strconv.Itoa(workers) {
		t.Fatalf("並發更新後計數 = %q，期望 %d", got.Items["counter"].Hash, workers)
	}
}
