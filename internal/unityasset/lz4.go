package unityasset

import "fmt"

// decompressLZ4 解開原始 LZ4 block（UnityFS 區塊／blocksInfo 用；無 frame 標頭、
// 無大小前綴）。dstSize 是預期解壓大小，不符就報錯。
func decompressLZ4(src []byte, dstSize int) ([]byte, error) {
	if dstSize < 0 || dstSize > 64<<20 {
		return nil, fmt.Errorf("unityasset: LZ4 目標大小異常 %d", dstSize)
	}
	dst := make([]byte, 0, dstSize)
	i := 0
	for i < len(src) {
		token := src[i]
		i++
		// 字面量長度
		litLen := int(token >> 4)
		if litLen == 15 {
			for {
				if i >= len(src) {
					return nil, fmt.Errorf("unityasset: LZ4 字面量長度截斷")
				}
				b := src[i]
				i++
				litLen += int(b)
				if b != 255 {
					break
				}
			}
		}
		if litLen > 0 {
			if i+litLen > len(src) {
				return nil, fmt.Errorf("unityasset: LZ4 字面量超出來源")
			}
			if len(dst)+litLen > cap(dst) {
				return nil, fmt.Errorf("unityasset: LZ4 解壓超出目標大小（%d > %d）", len(dst)+litLen, dstSize)
			}
			dst = append(dst, src[i:i+litLen]...)
			i += litLen
		}
		if i >= len(src) {
			break // 最後一段只有字面量
		}
		if i+2 > len(src) {
			return nil, fmt.Errorf("unityasset: LZ4 位移截斷")
		}
		offset := int(src[i]) | int(src[i+1])<<8
		i += 2
		if offset == 0 || offset > len(dst) {
			return nil, fmt.Errorf("unityasset: LZ4 位移無效（offset=%d dst=%d）", offset, len(dst))
		}
		matchLen := int(token & 0x0F)
		if matchLen == 15 {
			for {
				if i >= len(src) {
					return nil, fmt.Errorf("unityasset: LZ4 配對長度截斷")
				}
				b := src[i]
				i++
				matchLen += int(b)
				if b != 255 {
					break
				}
			}
		}
		matchLen += 4
		if len(dst)+matchLen > cap(dst) {
			return nil, fmt.Errorf("unityasset: LZ4 配對超出目標大小（%d > %d）", len(dst)+matchLen, dstSize)
		}
		for k := 0; k < matchLen; k++ {
			dst = append(dst, dst[len(dst)-offset])
		}
	}
	if len(dst) != dstSize {
		return nil, fmt.Errorf("unityasset: LZ4 解壓後大小 %d != 預期 %d", len(dst), dstSize)
	}
	return dst, nil
}

// decompressBlock 依 UnityFS 壓縮旗標（低 6 位）解開一個區塊。
// 0=不壓縮、1=LZMA（未支援）、2=LZ4、3=LZ4HC（同 LZ4 block）。
func decompressBlock(src []byte, comp uint32, dstSize int, what string) ([]byte, error) {
	switch comp {
	case 0:
		if len(src) != dstSize {
			return nil, fmt.Errorf("unityasset: %s 未壓縮大小 %d != 預期 %d", what, len(src), dstSize)
		}
		out := make([]byte, len(src))
		copy(out, src)
		return out, nil
	case 1:
		return nil, fmt.Errorf("unityasset: %s 使用 LZMA 壓縮（未支援）", what)
	case 2, 3:
		out, err := decompressLZ4(src, dstSize)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unityasset: %s 未知壓縮旗標 %d", what, comp)
	}
}
