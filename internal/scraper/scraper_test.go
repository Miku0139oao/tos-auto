package scraper

import (
	"path/filepath"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
)

// TestDropShadowedEnemyPages 驗證 delta 敵技的遮蔽規則：同名同 id 已有權威
// Template:ES 列時，名稱式（轉引／舊版）頁要被略過；ES 頁本身、無 ES 列的
// 新敵技、無 src_id、改名頁都要保留且順序不變。
func TestDropShadowedEnemyPages(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.UpsertSkills([]model.Skill{
		{Name: "累積20+水符石盾", Kind: "enemy", SrcID: "1631", WikiPage: "Template:ES1631", Effect: "權威"},
	}); err != nil {
		t.Fatal(err)
	}

	s := &Scraper{db: database}
	in := []model.Skill{
		{Name: "累積20+水符石盾", Kind: "enemy", SrcID: "1631", WikiPage: "Template:累積20+水符石盾", Effect: "舊版"},
		{Name: "累積20+水符石盾", Kind: "enemy", SrcID: "1631", WikiPage: "Template:ES1631", Effect: "新版"},
		{Name: "心靈焚噬", Kind: "enemy", SrcID: "9001", WikiPage: "Template:心靈焚噬", Effect: "新敵技"},
		{Name: "無 id 敵技", Kind: "enemy", WikiPage: "Template:無id", Effect: "x"},
		{Name: "改名的頁", Kind: "enemy", SrcID: "1631", WikiPage: "Template:改名", Effect: "y"},
	}
	out := s.dropShadowedEnemyPages(in)
	if len(out) != 4 {
		t.Fatalf("保留 %d 筆，want 4（僅遮蔽名稱式同鍵頁）", len(out))
	}
	for _, e := range out {
		if e.WikiPage == "Template:累積20+水符石盾" {
			t.Fatalf("名稱式同鍵頁未被遮蔽：%+v", e)
		}
	}
	if out[0].WikiPage != "Template:ES1631" || out[1].WikiPage != "Template:心靈焚噬" ||
		out[2].WikiPage != "Template:無id" || out[3].WikiPage != "Template:改名" {
		t.Fatalf("保留順序不符：%v, %v, %v, %v", out[0].WikiPage, out[1].WikiPage, out[2].WikiPage, out[3].WikiPage)
	}
}

// TestDropShadowedEnemyPagesQueryError 資料庫查詢失敗時應原樣回傳（由下次完整刷新校正）。
func TestDropShadowedEnemyPagesQueryError(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	database.Close() // 關閉後查詢必失敗
	s := &Scraper{db: database}
	in := []model.Skill{{Name: "x", Kind: "enemy", SrcID: "1", WikiPage: "Template:x"}}
	out := s.dropShadowedEnemyPages(in)
	if len(out) != 1 || out[0].WikiPage != "Template:x" {
		t.Fatalf("查詢失敗時應原樣回傳，got %+v", out)
	}
}
