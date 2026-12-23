package cardimage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/unityasset"
	"github.com/gen2brain/webp"
)

// renderCardImage 把官方 bundle 轉成正向 NRGBA 卡片圖：
//   - icon：monstericons bundle 的 256×256 貼圖 → 左上 160×160 卡面圖示
//   - art ：monstertexture2x bundle 的 <id>rgb／<id>a 貼圖＋<id>data UV → 合成卡面圖
func renderCardImage(kind string, bundleData []byte) (*image.NRGBA, error) {
	b, err := unityasset.ParseBundle(bundleData)
	if err != nil {
		return nil, fmt.Errorf("解析官方 bundle: %w", err)
	}
	switch kind {
	case KindIcon:
		return renderIcon(b)
	case KindArt:
		return renderArt(b)
	}
	return nil, fmt.Errorf("不支援的圖種 %q", kind)
}

func renderIcon(b *unityasset.Bundle) (*image.NRGBA, error) {
	texs, err := b.Textures()
	if err != nil {
		return nil, err
	}
	return iconFromTextures(texs)
}

// iconFromTextures 從 icon bundle 的貼圖清單取出 160×160 卡面圖示。
func iconFromTextures(texs []*unityasset.Texture2D) (*image.NRGBA, error) {
	if len(texs) == 0 {
		return nil, fmt.Errorf("%w: icon bundle 沒有貼圖", ErrNoAsset)
	}
	// 官方 icon bundle 只有一張 256×256 貼圖：左上 160×160 是乾淨卡面圖示
	// （左下 80×80 是未擁有的剪影、其餘灰底，皆不用）。
	tex := texs[0]
	if tex.Image == nil {
		return nil, fmt.Errorf("%w: icon 貼圖沒有影像", ErrNoAsset)
	}
	if tex.Width < IconSize || tex.Height < IconSize {
		return nil, fmt.Errorf("%w: icon 貼圖尺寸 %dx%d 小於 %d", ErrNoAsset, tex.Width, tex.Height, IconSize)
	}
	return cropNRGBA(tex.Image, image.Rect(0, 0, IconSize, IconSize)), nil
}

// artUV 是 <id>data TextAsset 的 UV 矩形（Unity 貼圖座標：原點在左下）。
//   - x、y、width、height 為 0..1 比例：RGB 貼圖裁切左上角像素座標為
//     (x*W, (1-y-height)*H)，大小 round(width*W) × round(height*H)。
type artUV struct {
	UV struct {
		X      float64 `json:"x"`
		Y      float64 `json:"y"`
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	} `json:"UV"`
}

func renderArt(b *unityasset.Bundle) (*image.NRGBA, error) {
	texs, err := b.Textures()
	if err != nil {
		return nil, err
	}
	tas, _ := b.TextAssets() // 沒有 UV 文字資產時退回整張貼圖
	return artFromParts(texs, tas)
}

// artFromParts 以 RGB／alpha 貼圖與 UV JSON 合成卡面圖。
func artFromParts(texs []*unityasset.Texture2D, tas map[string]string) (*image.NRGBA, error) {
	if len(texs) == 0 {
		return nil, fmt.Errorf("%w: art bundle 沒有貼圖", ErrNoAsset)
	}
	var rgb, alpha *unityasset.Texture2D
	for _, t := range texs {
		lname := strings.ToLower(t.Name)
		switch {
		case strings.HasSuffix(lname, "rgb"):
			if rgb == nil {
				rgb = t
			}
		case strings.HasSuffix(lname, "a"):
			if alpha == nil {
				alpha = t
			}
		}
	}
	if rgb == nil {
		// 名稱不符慣例時退回：最大的一張當 RGB、其餘最大的一張當 alpha。
		// 唯一貼圖名稱卻以 a 結尾（明顯是 alpha 圖）→ 視為缺少 RGB。
		if len(texs) == 1 && strings.HasSuffix(strings.ToLower(texs[0].Name), "a") {
			return nil, fmt.Errorf("%w: art bundle 缺少 RGB 貼圖", ErrNoAsset)
		}
		for _, t := range texs {
			if rgb == nil || t.Width*t.Height > rgb.Width*rgb.Height {
				rgb = t
			}
		}
		for _, t := range texs {
			if t == rgb {
				continue
			}
			if alpha == nil || t.Width*t.Height > alpha.Width*alpha.Height {
				alpha = t
			}
		}
	}
	if rgb.Image == nil {
		return nil, fmt.Errorf("%w: art RGB 貼圖沒有影像", ErrNoAsset)
	}
	if alpha != nil && alpha.Image == nil {
		alpha = nil
	}

	var uv *artUV
	for _, text := range tas {
		var parsed artUV
		if json.Unmarshal([]byte(text), &parsed) == nil && parsed.UV.Width > 0 && parsed.UV.Height > 0 {
			uv = &parsed
			break
		}
	}

	W, H := rgb.Width, rgb.Height
	rx0, ry0, rw, rh := 0, 0, W, H
	if uv != nil {
		// 先以浮點數檢查有限值與合理範圍，再轉 int；避免 NaN/Inf/巨量值
		// 在 float→int 轉換與 rx0+rw 加法溢位後讓 image.NewNRGBA panic。
		const maxUVCoord = 1 << 20
		fx0 := uv.UV.X * float64(W)
		fy0 := (1 - uv.UV.Y - uv.UV.Height) * float64(H)
		fw := uv.UV.Width * float64(W)
		fh := uv.UV.Height * float64(H)
		for _, v := range []float64{fx0, fy0, fw, fh} {
			if math.IsNaN(v) || math.IsInf(v, 0) || v > maxUVCoord || v < -maxUVCoord {
				return nil, fmt.Errorf("%w: art UV 數值無效", ErrNoAsset)
			}
		}
		rx0 = int(math.Round(fx0))
		ry0 = int(math.Round(fy0))
		rw = int(math.Round(fw))
		rh = int(math.Round(fh))
		if rw <= 0 || rh <= 0 {
			return nil, fmt.Errorf("%w: art UV 尺寸無效（%g×%g）", ErrNoAsset, uv.UV.Width, uv.UV.Height)
		}
	}
	if rx0 < 0 {
		rx0 = 0
	}
	if ry0 < 0 {
		ry0 = 0
	}
	if rx0 > W {
		rx0 = W
	}
	if ry0 > H {
		ry0 = H
	}
	if rw > W-rx0 {
		rw = W - rx0
	}
	if rh > H-ry0 {
		rh = H - ry0
	}
	if rx0 >= W || ry0 >= H || rw <= 0 || rh <= 0 {
		return nil, fmt.Errorf("%w: art UV 超出貼圖（%dx%d，裁切 %d,%d %dx%d）", ErrNoAsset, W, H, rx0, ry0, rw, rh)
	}

	out := image.NewNRGBA(image.Rect(0, 0, rw, rh))
	src := rgb.Image
	var aImg *image.NRGBA
	sx, sy := 0.0, 0.0
	if alpha != nil && alpha.Width > 0 && alpha.Height > 0 {
		aImg = alpha.Image
		sx = float64(alpha.Width) / float64(W)
		sy = float64(alpha.Height) / float64(H)
	}
	for j := 0; j < rh; j++ {
		dstRow := out.Pix[j*out.Stride:]
		srcRow := src.Pix[src.PixOffset(rx0, ry0+j):]
		for i := 0; i < rw; i++ {
			sp := srcRow[i*4 : i*4+4]
			dp := dstRow[i*4 : i*4+4]
			dp[0], dp[1], dp[2] = sp[0], sp[1], sp[2]
			if aImg == nil {
				// 單一貼圖時保留其自身 alpha（RGBA32 可帶透明；ETC1／RGB24 為 255）。
				dp[3] = sp[3]
			} else {
				dp[3] = sampleArtAlpha(aImg, sx, sy, float64(rx0+i), float64(ry0+j))
			}
		}
	}
	return out, nil
}

// sampleArtAlpha 在 alpha 貼圖上以雙線性取樣 RGB 像素座標 (x, y) 對應的透明度：
// 兩貼圖像素中心對齊（ax = (x+0.5)*aW/W - 0.5）。ETC1 灰階雜訊以門檻吸收
// （<=4 → 0、>=251 → 255）。
func sampleArtAlpha(a *image.NRGBA, sx, sy, x, y float64) byte {
	w, h := a.Rect.Dx(), a.Rect.Dy()
	ax := (x+0.5)*sx - 0.5
	ay := (y+0.5)*sy - 0.5
	if ax < 0 {
		ax = 0
	} else if ax > float64(w-1) {
		ax = float64(w - 1)
	}
	if ay < 0 {
		ay = 0
	} else if ay > float64(h-1) {
		ay = float64(h - 1)
	}
	x0 := int(math.Floor(ax))
	y0 := int(math.Floor(ay))
	x1 := x0 + 1
	if x1 > w-1 {
		x1 = w - 1
	}
	y1 := y0 + 1
	if y1 > h-1 {
		y1 = h - 1
	}
	fx := ax - float64(x0)
	fy := ay - float64(y0)
	row0 := a.Pix[y0*a.Stride:]
	row1 := a.Pix[y1*a.Stride:]
	v00 := float64(row0[x0*4])
	v10 := float64(row0[x1*4])
	v01 := float64(row1[x0*4])
	v11 := float64(row1[x1*4])
	v := (v00*(1-fx)+v10*fx)*(1-fy) + (v01*(1-fx)+v11*fx)*fy
	iv := int(math.Round(v))
	switch {
	case iv <= 4:
		return 0
	case iv >= 251:
		return 255
	}
	return byte(iv)
}

func cropNRGBA(src *image.NRGBA, r image.Rectangle) *image.NRGBA {
	r = r.Intersect(src.Bounds())
	w, h := r.Dx(), r.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		srcOff := src.PixOffset(r.Min.X, r.Min.Y+y)
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+w*4], src.Pix[srcOff:srcOff+w*4])
	}
	return dst
}

// encodeWebP 以 libwebp（gen2brain/webp，WASM 轉純 Go）編碼 NRGBA 為 WebP。
func encodeWebP(img *image.NRGBA, quality int) ([]byte, error) {
	if quality <= 0 {
		quality = 80
	}
	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, webp.Options{Quality: quality, Method: webpMethod}); err != nil {
		return nil, fmt.Errorf("WebP 編碼失敗: %w", err)
	}
	return buf.Bytes(), nil
}
