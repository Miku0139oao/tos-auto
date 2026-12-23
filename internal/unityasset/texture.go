package unityasset

import (
	"fmt"
	"image"
	"math"
)

const maxTexDim = 8192

// Texture2D 是解碼後的正向貼圖（原點在左上；已做 Unity 的垂直翻轉）。
type Texture2D struct {
	Name   string
	Width  int
	Height int
	Format int // Unity TextureFormat：34=ETC_RGB4、47=ETC2_RGBA8、45=ETC2_RGB、4=RGBA32、3=RGB24
	Image  *image.NRGBA
}

// TextAsset 是 bundle 內的文字資產（例如 monstertexture2x 的 UV JSON）。
type TextAsset struct {
	Name string
	Text string
}

// Textures 解出 bundle 內所有 Texture2D（支援格式：ETC_RGB4／ETC2_RGBA8／ETC2_RGB／RGBA32／RGB24）。
func (b *Bundle) Textures() ([]*Texture2D, error) {
	textures, _, err := b.assets()
	return textures, err
}

// TextAssets 回傳 bundle 內所有 TextAsset（Name→Text）。
func (b *Bundle) TextAssets() (map[string]string, error) {
	_, tas, err := b.assets()
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(tas))
	for _, t := range tas {
		out[t.Name] = t.Text
	}
	return out, nil
}

func (b *Bundle) assets() ([]*Texture2D, []TextAsset, error) {
	var textures []*Texture2D
	var textAssets []TextAsset
	for _, raw := range b.serializedFiles() {
		sf, err := parseSerializedFile(raw)
		if err != nil {
			return nil, nil, err
		}
		r := &sr{data: sf.data, be: sf.be}
		for _, o := range sf.objects {
			switch o.classID {
			case classIDTexture2D:
				m, err := sf.readObject(r, o)
				if err != nil {
					return nil, nil, fmt.Errorf("unityasset: 讀 Texture2D: %w", err)
				}
				tex, err := b.textureFromObject(m)
				if err != nil {
					return nil, nil, err
				}
				textures = append(textures, tex)
			case classIDTextAsset:
				m, err := sf.readObject(r, o)
				if err != nil {
					return nil, nil, fmt.Errorf("unityasset: 讀 TextAsset: %w", err)
				}
				name, _ := m["m_Name"].(string)
				script, _ := m["m_Script"].(string)
				textAssets = append(textAssets, TextAsset{Name: name, Text: script})
			}
		}
	}
	return textures, textAssets, nil
}

func (b *Bundle) textureFromObject(m map[string]any) (*Texture2D, error) {
	name, _ := m["m_Name"].(string)
	width, _ := asInt64(m["m_Width"])
	height, _ := asInt64(m["m_Height"])
	format, _ := asInt64(m["m_TextureFormat"])
	tex := &Texture2D{Name: name, Width: int(width), Height: int(height), Format: int(format)}
	if tex.Width <= 0 || tex.Height <= 0 || tex.Width > maxTexDim || tex.Height > maxTexDim {
		return nil, fmt.Errorf("unityasset: 貼圖 %q 尺寸異常 %dx%d", tex.Name, tex.Width, tex.Height)
	}
	raw, err := b.textureData(m, tex)
	if err != nil {
		return nil, err
	}
	img, err := decodeTexture(raw, tex.Width, tex.Height, tex.Format)
	if err != nil {
		return nil, fmt.Errorf("unityasset: 貼圖 %q: %w", tex.Name, err)
	}
	tex.Image = img
	return tex, nil
}

// textureData 取得貼圖原始位元組：優先 m_StreamData（.resS 串流），否則內嵌 image data。
func (b *Bundle) textureData(m map[string]any, tex *Texture2D) ([]byte, error) {
	var offset, size uint64
	path := ""
	if sm, ok := m["m_StreamData"].(map[string]any); ok {
		offset, _ = asUint64(sm["offset"])
		size, _ = asUint64(sm["size"])
		path, _ = sm["path"].(string)
	}
	if size > 0 && path != "" {
		stream, ok := b.resS(path)
		if !ok {
			return nil, fmt.Errorf("unityasset: 貼圖 %q 找不到串流檔 %q", tex.Name, path)
		}
		if offset > uint64(len(stream)) || size > uint64(len(stream))-offset {
			return nil, fmt.Errorf("unityasset: 貼圖 %q 串流範圍超出（offset=%d size=%d len=%d）", tex.Name, offset, size, len(stream))
		}
		return stream[offset : offset+size], nil
	}
	if inline, ok := m["image data"].([]byte); ok && len(inline) > 0 {
		return inline, nil
	}
	return nil, fmt.Errorf("unityasset: 貼圖 %q 沒有影像資料", tex.Name)
}

// decodeTexture 解碼貼圖並轉成正向 NRGBA（Unity 原始列序為下到上，需垂直翻轉）。
func decodeTexture(data []byte, width, height, format int) (*image.NRGBA, error) {
	switch format {
	case 34: // ETC_RGB4（ETC1）
		rgba, err := decodeETC1(data, width, height)
		if err != nil {
			return nil, err
		}
		flipVerticalRows(rgba, width, height, 4)
		return rgbaImage(rgba, width, height), nil
	case 47: // ETC2_RGBA8（EAC alpha + ETC2 color）
		rgba, err := decodeETC2RGBA8(data, width, height)
		if err != nil {
			return nil, err
		}
		flipVerticalRows(rgba, width, height, 4)
		return rgbaImage(rgba, width, height), nil
	case 45: // ETC2_RGB
		rgba, err := decodeETC2RGB(data, width, height)
		if err != nil {
			return nil, err
		}
		flipVerticalRows(rgba, width, height, 4)
		return rgbaImage(rgba, width, height), nil
	case 4: // RGBA32
		need := width * height * 4
		if len(data) < need {
			return nil, fmt.Errorf("unityasset: RGBA32 資料不足（%d < %d）", len(data), need)
		}
		pix := make([]byte, need)
		row := width * 4
		for y := 0; y < height; y++ {
			copy(pix[y*row:(y+1)*row], data[(height-1-y)*row:(height-y)*row])
		}
		return rgbaImage(pix, width, height), nil
	case 3: // RGB24
		need := width * height * 3
		if len(data) < need {
			return nil, fmt.Errorf("unityasset: RGB24 資料不足（%d < %d）", len(data), need)
		}
		pix := make([]byte, width*height*4)
		for y := 0; y < height; y++ {
			srcRow := data[(height-1-y)*width*3 : (height-y)*width*3]
			dst := pix[y*width*4 : (y+1)*width*4]
			for x := 0; x < width; x++ {
				dst[x*4] = srcRow[x*3]
				dst[x*4+1] = srcRow[x*3+1]
				dst[x*4+2] = srcRow[x*3+2]
				dst[x*4+3] = 255
			}
		}
		return rgbaImage(pix, width, height), nil
	default:
		return nil, fmt.Errorf("unityasset: 不支援的貼圖格式 %d（%dx%d）", format, width, height)
	}
}

func rgbaImage(pix []byte, width, height int) *image.NRGBA {
	return &image.NRGBA{Pix: pix, Stride: width * 4, Rect: image.Rect(0, 0, width, height)}
}

func flipVerticalRows(pix []byte, width, height, bpp int) {
	row := width * bpp
	tmp := make([]byte, row)
	for y := 0; y < height/2; y++ {
		a := pix[y*row : (y+1)*row]
		b := pix[(height-1-y)*row : (height-y)*row]
		copy(tmp, a)
		copy(a, b)
		copy(b, tmp)
	}
}

func asInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int8:
		return int64(n), true
	case uint8:
		return int64(n), true
	case int16:
		return int64(n), true
	case uint16:
		return int64(n), true
	case int32:
		return int64(n), true
	case uint32:
		return int64(n), true
	case int64:
		return n, true
	case uint64:
		if n > math.MaxInt64 {
			return 0, false
		}
		return int64(n), true
	}
	return 0, false
}

func asUint64(v any) (uint64, bool) {
	n, ok := asInt64(v)
	if !ok || n < 0 {
		return 0, false
	}
	return uint64(n), true
}
