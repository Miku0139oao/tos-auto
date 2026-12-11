package db

import (
	"bytes"
	"testing"
)

func TestCheckupBindingCRUD(t *testing.T) {
	d := testDB(t)
	insertTestUser(t, d, 7, "u7")
	enc := []byte("sealed-token-bytes")
	if err := d.SaveCheckupBinding(7, 123456, enc, "2026-01-02T00:00:00Z", ""); err != nil {
		t.Fatalf("SaveCheckupBinding: %v", err)
	}
	b, err := d.GetCheckupBinding(7)
	if err != nil || b.UID != 123456 || !bytes.Equal(b.TokenEnc, enc) || b.TokenState != "ok" {
		t.Fatalf("GetCheckupBinding = %+v, err=%v", b, err)
	}
	if uid, ok := d.CheckupBindingUID(7); !ok || uid != 123456 {
		t.Fatalf("CheckupBindingUID = %d,%v", uid, ok)
	}
	// 成功同步可更新密文
	if err := d.MarkCheckupSyncOK(7, []byte("new-sealed"), "2026-01-03T00:00:00Z"); err != nil {
		t.Fatalf("MarkCheckupSyncOK: %v", err)
	}
	if b, _ := d.GetCheckupBinding(7); b.LastSyncAt != "2026-01-03T00:00:00Z" || !bytes.Equal(b.TokenEnc, []byte("new-sealed")) {
		t.Fatalf("同步後 = %+v", b)
	}
	// 失效標記保留資料
	if err := d.MarkCheckupExpired(7, "驗證碼已失效"); err != nil {
		t.Fatalf("MarkCheckupExpired: %v", err)
	}
	if b, _ := d.GetCheckupBinding(7); b.TokenState != "expired" || b.LastError == "" {
		t.Fatalf("失效後 = %+v", b)
	}
	if n, _ := d.CountCheckupBindingsForUID(123456); n != 1 {
		t.Fatalf("bindings for uid = %d", n)
	}
	uid, err := d.DeleteCheckupBinding(7)
	if err != nil || uid != 123456 {
		t.Fatalf("DeleteCheckupBinding = %d, %v", uid, err)
	}
	if _, err := d.GetCheckupBinding(7); err == nil {
		t.Fatal("刪除後仍可取得綁定")
	}
}
