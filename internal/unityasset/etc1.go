package unityasset

import "fmt"

// ETC1（Unity TextureFormat 34 = ETC_RGB4）解碼器：移植自 Android
// frameworks/native/opengl/libs/ETC1/etc1.cpp 的 etc1_decode_block（Apache-2.0）。
// 每個區塊 8 bytes：big-endian 64 位元；輸出 RGBA（alpha 固定 255），
// 列順序與壓縮資料列順序一致（未翻轉）。

var kModifierTable = [8][4]int{
	{2, 8, -2, -8},
	{5, 17, -5, -17},
	{9, 29, -9, -29},
	{13, 42, -13, -42},
	{18, 60, -18, -60},
	{24, 80, -24, -80},
	{33, 106, -33, -106},
	{47, 183, -47, -183},
}

var kLookup = [8]int{0, 1, 2, 3, -4, -3, -2, -1}

func etc1Clamp(x int) byte {
	if x < 0 {
		return 0
	}
	if x > 255 {
		return 255
	}
	return byte(x)
}

func convert4To8(b int) int {
	c := b & 0xf
	return (c << 4) | c
}

func convert5To8(b int) int {
	c := b & 0x1f
	return (c << 3) | (c >> 2)
}

func convertDiff(base, diff int) int {
	return convert5To8((0x1f & base) + kLookup[0x7&diff])
}

// etc1DecodeSubblock 把 8 個像素寫入 dst（4x4 區塊的 RGBA，共 64 bytes）。
func etc1DecodeSubblock(dst []byte, r, g, b int, table *[4]int, low uint32, second, flipped bool) {
	baseX, baseY := 0, 0
	if second {
		if flipped {
			baseY = 2
		} else {
			baseX = 2
		}
	}
	for i := 0; i < 8; i++ {
		var x, y int
		if flipped {
			x = baseX + (i >> 1)
			y = baseY + (i & 1)
		} else {
			x = baseX + (i >> 2)
			y = baseY + (i & 3)
		}
		k := uint(y + x*4)
		offset := ((low >> k) & 1) | ((low >> (k + 15)) & 2)
		delta := table[offset]
		q := (x + 4*y) * 4
		dst[q] = etc1Clamp(r + delta)
		dst[q+1] = etc1Clamp(g + delta)
		dst[q+2] = etc1Clamp(b + delta)
		dst[q+3] = 255
	}
}

// etc1DecodeBlock 解一個 4x4 區塊（8 bytes → 64 bytes RGBA）。
func etc1DecodeBlock(pIn []byte, pOut []byte) {
	high := uint32(pIn[0])<<24 | uint32(pIn[1])<<16 | uint32(pIn[2])<<8 | uint32(pIn[3])
	low := uint32(pIn[4])<<24 | uint32(pIn[5])<<16 | uint32(pIn[6])<<8 | uint32(pIn[7])
	var r1, r2, g1, g2, b1, b2 int
	if high&2 != 0 {
		// differential
		rBase := int(high >> 27)
		gBase := int(high >> 19)
		bBase := int(high >> 11)
		r1 = convert5To8(rBase)
		r2 = convertDiff(rBase, int(high>>24))
		g1 = convert5To8(gBase)
		g2 = convertDiff(gBase, int(high>>16))
		b1 = convert5To8(bBase)
		b2 = convertDiff(bBase, int(high>>8))
	} else {
		r1 = convert4To8(int(high >> 28))
		r2 = convert4To8(int(high >> 24))
		g1 = convert4To8(int(high >> 20))
		g2 = convert4To8(int(high >> 16))
		b1 = convert4To8(int(high >> 12))
		b2 = convert4To8(int(high >> 8))
	}
	tableA := &kModifierTable[(high>>5)&7]
	tableB := &kModifierTable[(high>>2)&7]
	flipped := high&1 != 0
	etc1DecodeSubblock(pOut, r1, g1, b1, tableA, low, false, flipped)
	etc1DecodeSubblock(pOut, r2, g2, b2, tableB, low, true, flipped)
}

// decodeETC1 解整張 ETC1 貼圖為 RGBA（列順序同來源，未翻轉）。
func decodeETC1(data []byte, width, height int) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("unityasset: ETC1 尺寸無效 %dx%d", width, height)
	}
	blocksX := (width + 3) / 4
	blocksY := (height + 3) / 4
	need := blocksX * blocksY * 8
	if len(data) < need {
		return nil, fmt.Errorf("unityasset: ETC1 資料不足（%d < %d）", len(data), need)
	}
	out := make([]byte, width*height*4)
	var block [64]byte
	for by := 0; by < blocksY; by++ {
		for bx := 0; bx < blocksX; bx++ {
			off := (by*blocksX + bx) * 8
			etc1DecodeBlock(data[off:off+8], block[:])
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
