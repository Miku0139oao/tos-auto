package cardimage

import (
	"bytes"
	"errors"
	"image/png"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/unityasset"
)

func TestSkillIconBundleName(t *testing.T) {
	cases := map[int]string{
		1:    "gameplayicons/icon001",
		11:   "gameplayicons/icon011",
		164:  "gameplayicons/icon164",
		999:  "gameplayicons/icon999",
		1687: "gameplayicons/icon1687",
		0:    "",
		-3:   "",
	}
	for n, want := range cases {
		if got := SkillIconBundleName(n); got != want {
			t.Errorf("SkillIconBundleName(%d) = %q，期望 %q", n, got, want)
		}
	}
}

func TestSkillIconNumber(t *testing.T) {
	cases := map[string]int{
		"SKI011.png":   11,
		"SKI164.png":   164,
		"SKI1687.png":  1687,
		"ski030.PNG":   30,
		"SI011.png":    0,
		"SKI.png":      0,
		"SKI0.png":     0,
		"SKI00000.png": 0,
		"SKI12a.png":   0,
		"SKI12.jpg":    0,
		"":             0,
	}
	for in, want := range cases {
		if got := SkillIconNumber(in); got != want {
			t.Errorf("SkillIconNumber(%q) = %d，期望 %d", in, got, want)
		}
	}
}

func TestSkillIconPNGFromTextures(t *testing.T) {
	tex := makeTex("ICON030", 64, 64, func(x, y int) (byte, byte, byte, byte) {
		return byte(x * 4), byte(y * 4), 0x80, 0xff
	})
	out, err := skillIconPNGFromTextures([]*unityasset.Texture2D{tex})
	if err != nil {
		t.Fatalf("skillIconPNGFromTextures: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("輸出不是有效 PNG：%v", err)
	}
	if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
		t.Fatalf("PNG 尺寸 = %dx%d，期望 64x64", b.Dx(), b.Dy())
	}
	r, g, bb, a := img.At(10, 20).RGBA()
	if byte(r>>8) != 40 || byte(g>>8) != 80 || byte(bb>>8) != 0x80 || byte(a>>8) != 0xff {
		t.Errorf("像素 (10,20) = (%d,%d,%d,%d)，期望 (40,80,128,255)", r>>8, g>>8, bb>>8, a>>8)
	}
	// 沒有影像或尺寸過大的貼圖都略過；全部不合格回 ErrNoAsset。
	if _, err := skillIconPNGFromTextures(nil); !errors.Is(err, ErrNoAsset) {
		t.Errorf("空貼圖應回 ErrNoAsset，得到 %v", err)
	}
	huge := &unityasset.Texture2D{Name: "HUGE", Width: 1024, Height: 1024, Image: makeTex("HUGE", 1024, 1024, func(int, int) (byte, byte, byte, byte) { return 0, 0, 0, 255 }).Image}
	if _, err := skillIconPNGFromTextures([]*unityasset.Texture2D{nil, huge}); !errors.Is(err, ErrNoAsset) {
		t.Errorf("過大貼圖應略過並回 ErrNoAsset，得到 %v", err)
	}
}
