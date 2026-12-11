package checkup

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

func TestImportRejectsEmptyInventory(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()
	if err := d.SaveCheckupProfile(
		&db.CheckupPlayer{UID: 1, Nickname: "old"},
		[]db.CheckupCard{{CardID: 5, Level: 99, LevelMax: true}}, nil, "{}"); err != nil {
		t.Fatalf("SaveCheckupProfile: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"isNewUser":false,"userData":{"_id":1,"displayName":"new","cards":[]}}`))
	}))
	defer srv.Close()

	c := NewClient()
	c.BaseURL = srv.URL
	c.Token = "tok"
	im := &Importer{DB: d, Client: c}
	if _, err := im.Import(context.Background(), 1); err == nil {
		t.Fatal("空背包應中止匯入")
	}
	prof, err := d.CheckupProfile(1)
	if err != nil {
		t.Fatalf("既有快照不應被刪除：%v", err)
	}
	if prof.Player.Nickname != "old" || len(prof.Cards) != 1 {
		t.Fatalf("既有快照被覆寫：%+v", prof)
	}
}

// 同一張卡的多份副本必須全部保留：張數（Copies）算 API 的筆數，
// 種類數（Cards）才是去重結果。回歸：曾把副本去重後誤報為總張數。
func TestImportKeepsDuplicateCopies(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "tos.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"isNewUser":false,"userData":{"_id":7,"displayName":"多副本","cards":[
			{"index":1,"id":11,"level":99,"skillLevel":12,"enhanceLevel":4,"acquiredAt":1380946493},
			{"index":2,"id":11,"level":1,"skillLevel":1,"acquiredAt":1380946500},
			{"index":3,"id":12,"level":50,"skillLevel":3,"acquiredAt":1380946510},
			{"index":4,"id":12,"level":10,"skillLevel":1,"acquiredAt":1380946520},
			{"index":5,"id":12,"level":1,"skillLevel":1,"acquiredAt":1380946530}
		]}}`))
	}))
	defer srv.Close()

	c := NewClient()
	c.BaseURL = srv.URL
	c.Token = "tok"
	im := &Importer{DB: d, Client: c}
	summary, err := im.Import(context.Background(), 7)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if summary.Copies != 5 || summary.UniqueCards != 2 {
		t.Fatalf("summary = %+v，want copies=5 unique=2", summary)
	}
	prof, err := d.CheckupProfile(7)
	if err != nil {
		t.Fatalf("CheckupProfile: %v", err)
	}
	if prof.Copies != 5 || len(prof.Cards) != 2 {
		t.Fatalf("profile = copies %d / cards %d，want 5 / 2", prof.Copies, len(prof.Cards))
	}
	for _, card := range prof.Cards {
		if card.CardID == 11 && (card.Level != 99 || card.EnhanceLevel != 4) {
			t.Fatalf("去重後應保留育成最高的一份：%+v", card)
		}
	}
}
