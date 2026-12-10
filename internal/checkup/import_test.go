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
		[]db.CheckupCard{{CardID: 5, Level: 99, LevelMax: true}}, "{}"); err != nil {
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
