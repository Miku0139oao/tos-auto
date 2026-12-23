package unityasset

import (
	"encoding/binary"
	"fmt"
)

// ETC2／EAC 解碼：移植自 etcpack 系 ETC2 解碼實作（OpenGL ES 3.0 ETC2 規格），
// 用於 Unity TextureFormat 47（ETC2_RGBA8：每區塊 16 bytes＝8 bytes EAC alpha
// ＋8 bytes ETC2 色彩）。輸出 RGBA、列順序同壓縮資料（未翻轉），與 etc1.go 相同。

var etc2DistanceTable = [8]int{3, 6, 11, 16, 23, 32, 41, 64}

var etc2ModifierTable = [8][2]int{
	{2, 8}, {5, 17}, {9, 29}, {13, 42}, {18, 60}, {24, 80}, {33, 106}, {47, 183},
}

var etc1SubblockTable = [2][16]int{
	{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1},
	{0, 0, 1, 1, 0, 0, 1, 1, 0, 0, 1, 1, 0, 0, 1, 1},
}

var etc2AlphaModTable = [16][8]int{
	{-3, -6, -9, -15, 2, 5, 8, 14},
	{-3, -7, -10, -13, 2, 6, 9, 12},
	{-2, -5, -8, -13, 1, 4, 7, 12},
	{-2, -4, -6, -13, 1, 3, 5, 12},
	{-3, -6, -8, -12, 2, 5, 7, 11},
	{-3, -7, -9, -11, 2, 6, 8, 10},
	{-4, -7, -8, -11, 3, 6, 7, 10},
	{-3, -5, -8, -11, 2, 4, 7, 10},
	{-2, -6, -8, -10, 1, 5, 7, 9},
	{-2, -5, -8, -10, 1, 4, 7, 9},
	{-2, -4, -8, -10, 1, 3, 7, 9},
	{-2, -5, -7, -10, 1, 4, 6, 9},
	{-3, -4, -7, -10, 2, 3, 6, 9},
	{-1, -2, -3, -10, 0, 1, 2, 9},
	{-4, -6, -8, -9, 3, 5, 7, 8},
	{-3, -5, -7, -9, 2, 4, 6, 8},
}

// ETC2 像素索引次序（欄優先）對應 4x4 row-major 區塊位置。
var etc2WriteOrder = [16]int{0, 4, 8, 12, 1, 5, 9, 13, 2, 6, 10, 14, 3, 7, 11, 15}
var etc2WriteOrderRev = [16]int{15, 11, 7, 3, 14, 10, 6, 2, 13, 9, 5, 1, 12, 8, 4, 0}

func etc2SetPixel(dst []byte, pos, r, g, b, a int) {
	q := pos * 4
	dst[q] = etc1Clamp(r)
	dst[q+1] = etc1Clamp(g)
	dst[q+2] = etc1Clamp(b)
	dst[q+3] = etc1Clamp(a)
}

func etc2Color(c [3]int, m int) [4]byte {
	return [4]byte{etc1Clamp(c[0] + m), etc1Clamp(c[1] + m), etc1Clamp(c[2] + m), 255}
}

func etc2Raw(c [3]int) [4]byte {
	return [4]byte{etc1Clamp(c[0]), etc1Clamp(c[1]), etc1Clamp(c[2]), 255}
}

// etc2DecodeBlock 解一個 8 bytes ETC2 色彩區塊（含 T／H／planar／差分／individual）
// 到 pOut（64 bytes RGBA row-major）。
func etc2DecodeBlock(pIn []byte, pOut []byte) {
	j := int(pIn[6])<<8 | int(pIn[7])
	k := int(pIn[4])<<8 | int(pIn[5])

	if pIn[3]&2 != 0 {
		r := int(pIn[0] & 0xf8)
		dr := (int(pIn[0]) << 3 & 0x18) - (int(pIn[0]) << 3 & 0x20)
		g := int(pIn[1] & 0xf8)
		dg := (int(pIn[1]) << 3 & 0x18) - (int(pIn[1]) << 3 & 0x20)
		b := int(pIn[2] & 0xf8)
		db := (int(pIn[2]) << 3 & 0x18) - (int(pIn[2]) << 3 & 0x20)

		switch {
		case r+dr < 0 || r+dr > 255:
			// T mode
			c0 := [3]int{
				(int(pIn[0]) << 3 & 0xc0) | (int(pIn[0]) << 4 & 0x30) | (int(pIn[0]) >> 1 & 0xc) | (int(pIn[0]) & 3),
				(int(pIn[1]) & 0xf0) | int(pIn[1])>>4,
				((int(pIn[1]) & 0x0f) | int(pIn[1])<<4) & 0xff,
			}
			c1 := [3]int{
				(int(pIn[2]) & 0xf0) | int(pIn[2])>>4,
				((int(pIn[2]) & 0x0f) | int(pIn[2])<<4) & 0xff,
				(int(pIn[3]) & 0xf0) | int(pIn[3])>>4,
			}
			d := etc2DistanceTable[(int(pIn[3])>>1&6)|(int(pIn[3])&1)]
			cs := [4][4]byte{etc2Raw(c0), etc2Color(c1, d), etc2Raw(c1), etc2Color(c1, -d)}
			k <<= 1
			for i := 0; i < 16; i++ {
				idx := (k & 2) | (j & 1)
				q := etc2WriteOrder[i] * 4
				copy(pOut[q:q+4], cs[idx][:])
				j >>= 1
				k >>= 1
			}
		case g+dg < 0 || g+dg > 255:
			// H mode
			c0 := [3]int{
				(int(pIn[0]) << 1 & 0xf0) | (int(pIn[0]) >> 3 & 0xf),
				(int(pIn[0]) << 5 & 0xe0) | (int(pIn[1]) & 0x10),
				(int(pIn[1]) & 8) | (int(pIn[1]) << 1 & 6) | int(pIn[2])>>7,
			}
			c0[1] |= c0[1] >> 4
			c0[2] |= c0[2] << 4
			c1 := [3]int{
				(int(pIn[2]) << 1 & 0xf0) | (int(pIn[2]) >> 3 & 0xf),
				(int(pIn[2]) << 5 & 0xe0) | (int(pIn[3]) >> 3 & 0x10),
				(int(pIn[3]) << 1 & 0xf0) | (int(pIn[3]) >> 3 & 0xf),
			}
			c1[1] |= c1[1] >> 4
			d := (int(pIn[3]) & 4) | (int(pIn[3]) << 1 & 2)
			if c0[0] > c1[0] ||
				(c0[0] == c1[0] && (c0[1] > c1[1] || (c0[1] == c1[1] && c0[2] >= c1[2]))) {
				d++
			}
			dist := etc2DistanceTable[d]
			cs := [4][4]byte{etc2Color(c0, dist), etc2Color(c0, -dist), etc2Color(c1, dist), etc2Color(c1, -dist)}
			k <<= 1
			for i := 0; i < 16; i++ {
				idx := (k & 2) | (j & 1)
				q := etc2WriteOrder[i] * 4
				copy(pOut[q:q+4], cs[idx][:])
				j >>= 1
				k >>= 1
			}
		case b+db < 0 || b+db > 255:
			// planar
			c0 := [3]int{
				(int(pIn[0]) << 1 & 0xfc) | (int(pIn[0]) >> 5 & 3),
				(int(pIn[0]) << 7 & 0x80) | (int(pIn[1]) & 0x7e) | (int(pIn[0]) & 1),
				(int(pIn[1]) << 7 & 0x80) | (int(pIn[2]) << 2 & 0x60) | (int(pIn[2]) << 3 & 0x18) | (int(pIn[3]) >> 5 & 4),
			}
			c0[2] |= c0[2] >> 6
			c1 := [3]int{
				(int(pIn[3]) << 1 & 0xf8) | (int(pIn[3]) << 2 & 4) | (int(pIn[3]) >> 5 & 3),
				(int(pIn[4]) & 0xfe) | int(pIn[4])>>7,
				(int(pIn[4]) << 7 & 0x80) | (int(pIn[5]) >> 1 & 0x7c),
			}
			c1[2] |= c1[2] >> 6
			c2 := [3]int{
				(int(pIn[5]) << 5 & 0xe0) | (int(pIn[6]) >> 3 & 0x1c) | (int(pIn[5]) >> 1 & 3),
				(int(pIn[6]) << 3 & 0xf8) | (int(pIn[7]) >> 5 & 6) | (int(pIn[6]) >> 4 & 1),
				(int(pIn[7])<<2 | (int(pIn[7]) >> 4 & 3)) & 0xff,
			}
			for y := 0; y < 4; y++ {
				for x := 0; x < 4; x++ {
					r := etc1Clamp((x*(c1[0]-c0[0]) + y*(c2[0]-c0[0]) + 4*c0[0] + 2) >> 2)
					g := etc1Clamp((x*(c1[1]-c0[1]) + y*(c2[1]-c0[1]) + 4*c0[1] + 2) >> 2)
					b := etc1Clamp((x*(c1[2]-c0[2]) + y*(c2[2]-c0[2]) + 4*c0[2] + 2) >> 2)
					etc2SetPixel(pOut, y*4+x, int(r), int(g), int(b), 255)
				}
			}
		default:
			// differential（ETC1 相容）
			code := [2]int{int(pIn[3] >> 5), int(pIn[3] >> 2 & 7)}
			table := &etc1SubblockTable[pIn[3]&1]
			c0 := [3]int{r | r>>5, g | g>>5, b | b>>5}
			c1 := [3]int{(r + dr), (g + dg), (b + db)}
			c1[0] |= c1[0] >> 5
			c1[1] |= c1[1] >> 5
			c1[2] |= c1[2] >> 5
			etc2DecodeModifierLoop(pOut, j, k, table, code, c0, c1)
		}
	} else {
		// individual（diff bit == 0）
		code := [2]int{int(pIn[3] >> 5), int(pIn[3] >> 2 & 7)}
		table := &etc1SubblockTable[pIn[3]&1]
		c0 := [3]int{
			int(pIn[0]&0xf0) | int(pIn[0])>>4,
			int(pIn[1]&0xf0) | int(pIn[1])>>4,
			int(pIn[2]&0xf0) | int(pIn[2])>>4,
		}
		c1 := [3]int{
			((int(pIn[0]) & 0x0f) | int(pIn[0])<<4) & 0xff,
			((int(pIn[1]) & 0x0f) | int(pIn[1])<<4) & 0xff,
			((int(pIn[2]) & 0x0f) | int(pIn[2])<<4) & 0xff,
		}
		etc2DecodeModifierLoop(pOut, j, k, table, code, c0, c1)
	}
}

func etc2DecodeModifierLoop(pOut []byte, j, k int, table *[16]int, code [2]int, c0, c1 [3]int) {
	for i := 0; i < 16; i++ {
		s := table[i]
		m := etc2ModifierTable[code[s]][j&1]
		if k&1 != 0 {
			m = -m
		}
		c := c0
		if s == 1 {
			c = c1
		}
		etc2SetPixel(pOut, etc2WriteOrder[i], c[0]+m, c[1]+m, c[2]+m, 255)
		j >>= 1
		k >>= 1
	}
}

// etc2A8ApplyAlpha 把 8 bytes EAC alpha 區塊套到已解出的 4x4 RGBA 區塊（pOut 的 alpha 通道）。
func etc2A8ApplyAlpha(block []byte, pOut []byte) {
	if block[1]&0xf0 != 0 {
		multiplier := int(block[1] >> 4)
		table := &etc2AlphaModTable[block[1]&0x0f]
		l := binary.BigEndian.Uint64(block)
		for i := 0; i < 16; i++ {
			idx := int(l & 7)
			l >>= 3
			pOut[etc2WriteOrderRev[i]*4+3] = etc1Clamp(int(block[0]) + multiplier*table[idx])
		}
	} else {
		for i := 0; i < 16; i++ {
			pOut[etc2WriteOrderRev[i]*4+3] = block[0]
		}
	}
}

func decodeETC2WithBlockSize(data []byte, width, height, blockSize int, alpha bool) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("unityasset: ETC2 尺寸無效 %dx%d", width, height)
	}
	blocksX := (width + 3) / 4
	blocksY := (height + 3) / 4
	need := blocksX * blocksY * blockSize
	if len(data) < need {
		return nil, fmt.Errorf("unityasset: ETC2 資料不足（%d < %d）", len(data), need)
	}
	out := make([]byte, width*height*4)
	var block [64]byte
	for by := 0; by < blocksY; by++ {
		for bx := 0; bx < blocksX; bx++ {
			off := (by*blocksX + bx) * blockSize
			if alpha {
				etc2DecodeBlock(data[off+8:off+16], block[:])
				etc2A8ApplyAlpha(data[off:off+8], block[:])
			} else {
				etc2DecodeBlock(data[off:off+8], block[:])
			}
			for py := 0; py < 4; py++ {
				y := by*4 + py
				if y >= height {
					break
				}
				for px := 0; px < 4; px++ {
					x := bx*4 + px
					if x >= width {
						break
					}
					s := (py*4 + px) * 4
					d := (y*width + x) * 4
					copy(out[d:d+4], block[s:s+4])
				}
			}
		}
	}
	return out, nil
}

// decodeETC2RGBA8 解 ETC2_RGBA8（Unity TextureFormat 47，16 bytes／區塊）為 RGBA（未翻轉）。
func decodeETC2RGBA8(data []byte, width, height int) ([]byte, error) {
	return decodeETC2WithBlockSize(data, width, height, 16, true)
}

// decodeETC2RGB 解 ETC2_RGB（Unity TextureFormat 45，8 bytes／區塊）為 RGBA（未翻轉）。
func decodeETC2RGB(data []byte, width, height int) ([]byte, error) {
	return decodeETC2WithBlockSize(data, width, height, 8, false)
}
