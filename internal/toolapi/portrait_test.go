package toolapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

func TestPNGThumbURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"https://static.wikia.nocookie.net/x/scale-to-width-down/320", "https://static.wikia.nocookie.net/x/scale-to-width-down/320?format=png"},
		{"https://static.wikia.nocookie.net/x/scale-to-width-down/320?cb=20240101", "https://static.wikia.nocookie.net/x/scale-to-width-down/320?cb=20240101&format=png"},
	}
	for _, c := range cases {
		if got := pngThumbURL(c.in); got != c.want {
			t.Errorf("pngThumbURL(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestImageMIME(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nfake")
	jpeg := []byte("\xff\xd8\xff\xe0fake")
	gif := []byte("GIF89afake")
	// RIFF <4B 長度> WEBP VP8 ：Go 的 http.DetectContentType 會判為 image/webp。
	webp := []byte("RIFF\x24\x00\x00\x00WEBPVP8 fake")
	for _, c := range []struct {
		name string
		b    []byte
		want string
		ok   bool
	}{
		{"png", png, "image/png", true},
		{"jpeg", jpeg, "image/jpeg", true},
		{"gif", gif, "image/gif", true},
		{"webp", webp, "", false}, // librsvg 常見環境沒有 webp loader，必須退回色塊
		{"html", []byte("<!doctype html><html></html>"), "", false},
	} {
		mime, ok := imageMIME(c.b)
		if ok != c.ok || mime != c.want {
			t.Errorf("%s: imageMIME = (%q,%v)，期望 (%q,%v)", c.name, mime, ok, c.want, c.ok)
		}
	}
}

// WebP 角色圖不得嵌入 SVG（否則無 webp loader 的轉檔環境會得到靜默空白框），
// 也不得寫入快取。
func TestRenderImageRejectsWebPPortrait(t *testing.T) {
	a := testAPI(t)
	if err := a.DB.UpsertCards([]model.Card{{ID: 1, Name: "測試卡", Attr: "水"}}); err != nil {
		t.Fatal(err)
	}
	a.Portrait = func(ctx context.Context, cardID int) ([]byte, string, error) {
		return []byte("RIFF\x24\x00\x00\x00WEBPVP8 fake"), "image/webp", nil
	}
	dir := t.TempDir()
	res, err := a.RenderImage("card", "1", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Portrait {
		t.Error("WebP 角色圖不應嵌入")
	}
	raw, _ := os.ReadFile(res.File)
	if strings.Contains(string(raw), "data:image/") {
		t.Error("SVG 不應包含圖片 data URI")
	}
	if _, err := os.Stat(filepath.Join(dir, ".cache", "card-001.img")); err == nil {
		t.Error("WebP 不應寫入快取")
	}
}
