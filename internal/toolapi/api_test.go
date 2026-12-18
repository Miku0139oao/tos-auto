package toolapi

import (
	"path/filepath"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/parser"
)

func testAPI(t *testing.T) *API {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.UpsertTags(parser.Taxonomy); err != nil {
		t.Fatalf("UpsertTags: %v", err)
	}
	return New(d)
}

// limit=1 時仍應優先回傳敵技家族（含 counters），
// 而不是名稱較短的卡片標籤（例如「無視拼圖盾」）。
func TestCountersPrefersEnemyFamilyAtSmallLimit(t *testing.T) {
	a := testAPI(t)
	cv, err := a.Counters("拼圖盾", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(cv.Matches) != 1 {
		t.Fatalf("matches = %d，期望 1", len(cv.Matches))
	}
	m := cv.Matches[0]
	if m.Tag.Kind != "enemy" || m.Tag.Slug != "puzzle-shield" {
		t.Errorf("match = %s/%s，期望 enemy/puzzle-shield", m.Tag.Kind, m.Tag.Slug)
	}
	if len(m.Tag.Counters) == 0 {
		t.Errorf("敵技家族 counters 不應為空")
	}
}

// 明確查卡片標籤（無同名敵技家族）時，仍回傳卡片標籤。
func TestCountersFallsBackToCardTag(t *testing.T) {
	a := testAPI(t)
	cv, err := a.Counters("無視拼圖盾", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(cv.Matches) == 0 {
		t.Fatal("沒有 matches")
	}
	if cv.Matches[0].Tag.Slug != "ignore-puzzle-shield" {
		t.Errorf("match = %s，期望 ignore-puzzle-shield", cv.Matches[0].Tag.Slug)
	}
}
