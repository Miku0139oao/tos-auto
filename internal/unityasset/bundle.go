// Package unityasset 解析《神魔之塔》官方 AssetBundle（UnityFS）中卡片圖所需的
// 最小子集：解開 UnityFS 區塊、讀 SerializedFile 型別樹、取出 Texture2D／TextAsset，
// 並把 Android 版 ETC1／ETC2 貼圖解成 RGBA 影像。
//
// 只支援官方卡片圖實際使用到的格式（UnityFS v6/v8、SerializedFile 21/22、
// 區塊壓縮 LZ4、貼圖 ETC_RGB4／ETC2_RGBA8／ETC2_RGB／RGBA32／RGB24）；
// 其餘一律回明確錯誤，不猜測版面。資源解密/解包產物不可入 git（本套件只解析呼叫端傳入的位元組）。
package unityasset

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// unityVersion 是引擎版本（來自 UnityFS 標頭第二個字串，例如 "6000.0.68f1"）。
// 舊 bundle 常見 "0.0.0" 或 "5.x.x"，解析失敗時 ok=false。
type unityVersion struct {
	major, minor, patch int
	ok                  bool
}

func parseUnityVersion(s string) unityVersion {
	parts := strings.SplitN(strings.TrimSpace(s), ".", 3)
	if len(parts) != 3 {
		return unityVersion{}
	}
	parseNum := func(p string) int {
		n, digits := 0, 0
		for i := 0; i < len(p); i++ {
			c := p[i]
			if c < '0' || c > '9' {
				break
			}
			n = n*10 + int(c-'0')
			digits++
		}
		if digits == 0 {
			return -1
		}
		return n
	}
	maj, min, pat := parseNum(parts[0]), parseNum(parts[1]), parseNum(parts[2])
	if maj <= 0 || min < 0 || pat < 0 {
		return unityVersion{}
	}
	return unityVersion{major: maj, minor: min, patch: pat, ok: true}
}

// lessThan 回傳 v 是否小於 (maj, min, pat)。
func (v unityVersion) lessThan(maj, min, pat int) bool {
	if v.major != maj {
		return v.major < maj
	}
	if v.minor != min {
		return v.minor < min
	}
	return v.patch < pat
}

// usesNewArchiveFlags 對應 UnityPy 的版本切換：Unity 2020.3.34／2021.3.2／2022.1.1
// 之後 0x200 的意義由加密改為 BlockInfoNeedPaddingAtStart、加密改 0x1400。
func usesNewArchiveFlags(v unityVersion) bool {
	if !v.ok {
		return false
	}
	if v.major < 2020 {
		return false
	}
	if v.major == 2020 && v.lessThan(2020, 3, 34) {
		return false
	}
	if v.major == 2021 && v.lessThan(2021, 3, 2) {
		return false
	}
	if v.major == 2022 && v.lessThan(2022, 1, 1) {
		return false
	}
	return true
}

// usesNewArchiveFlagsForHeader 與 usesNewArchiveFlags 相同，但處理 revision 無法解析
// （例如官方 2887i icon bundle 是 UnityFS v8 卻寫 "0.0.0"）的情況：以檔頭版本 >= 8
// 推斷為新旗標（0x200＝BlockInfoNeedPaddingAtStart，而非舊制的加密旗標）。
func usesNewArchiveFlagsForHeader(v unityVersion, headerVersion uint32) bool {
	if usesNewArchiveFlags(v) {
		return true
	}
	return !v.ok && headerVersion >= 8
}

// binReader 是帶游標的位元組讀取器；錯誤在首次發生時被記住，之後的讀取直接回錯誤。
type binReader struct {
	data []byte
	pos  int
	err  error
}

func (r *binReader) fail(format string, args ...any) {
	if r.err == nil {
		r.err = fmt.Errorf(format, args...)
	}
}

func (r *binReader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || r.pos < 0 || r.pos+n > len(r.data) {
		r.fail("unityasset: 讀取越界（pos=%d n=%d len=%d）", r.pos, n, len(r.data))
		return nil
	}
	b := r.data[r.pos : r.pos+n]
	r.pos += n
	return b
}

func (r *binReader) readBytes(n int) []byte {
	if n < 0 {
		r.fail("unityasset: 負長度 %d", n)
		return nil
	}
	b := r.take(n)
	if b == nil {
		return nil
	}
	out := make([]byte, n)
	copy(out, b)
	return out
}

func (r *binReader) cstr(max int) string {
	if r.err != nil {
		return ""
	}
	if max <= 0 {
		max = 4096
	}
	end := -1
	limit := r.pos + max
	if limit > len(r.data) {
		limit = len(r.data)
	}
	for i := r.pos; i < limit; i++ {
		if r.data[i] == 0 {
			end = i
			break
		}
	}
	if end < 0 {
		r.fail("unityasset: 字串未以 NUL 結尾（pos=%d）", r.pos)
		return ""
	}
	s := string(r.data[r.pos:end])
	r.pos = end + 1
	return s
}

func (r *binReader) u8() byte {
	b := r.take(1)
	if b == nil {
		return 0
	}
	return b[0]
}

func (r *binReader) u16be() uint16 {
	b := r.take(2)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint16(b)
}

func (r *binReader) u32be() uint32 {
	b := r.take(4)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint32(b)
}

func (r *binReader) i64be() int64 {
	b := r.take(8)
	if b == nil {
		return 0
	}
	return int64(binary.BigEndian.Uint64(b))
}

func (r *binReader) align(n int) {
	if r.err != nil || n <= 1 {
		return
	}
	if m := r.pos % n; m != 0 {
		r.pos += n - m
	}
	if r.pos > len(r.data) {
		r.fail("unityasset: 對齊後越界（pos=%d len=%d）", r.pos, len(r.data))
	}
}

// bundleFile 是 UnityFS 內的一個節點（例如 CAB-xxxx 或 CAB-xxxx.resS）。
type bundleFile struct {
	path string
	data []byte
}

// Bundle 是解析後的 UnityFS asset bundle。
type Bundle struct {
	Version       uint32
	UnityVersion  string // UnityFS 標頭第一個字串（多為 "5.x.x"）
	UnityRevision string // UnityFS 標頭第二個字串（引擎版本，例如 "6000.0.68f1"）
	files         []bundleFile
}

// ParseBundle 解析 UnityFS asset bundle。
func ParseBundle(data []byte) (*Bundle, error) {
	r := &binReader{data: data}
	sig := r.cstr(32)
	if r.err != nil {
		return nil, r.err
	}
	if sig != "UnityFS" {
		return nil, fmt.Errorf("unityasset: 非 UnityFS 簽章 %q", sig)
	}
	headerVersion := r.u32be()
	unityVersion := r.cstr(64)
	unityRevision := r.cstr(64)
	_ = r.i64be() // bundle 總大小
	compressedInfoSize := r.u32be()
	uncompressedInfoSize := r.u32be()
	flags := r.u32be()
	if r.err != nil {
		return nil, r.err
	}
	// v9 的 blocksInfo 每列多一個 u64 offset 且區塊 16-byte 對齊，未實作，直接拒絕。
	if headerVersion < 6 || headerVersion > 8 {
		return nil, fmt.Errorf("unityasset: 不支援的 UnityFS 版本 %d", headerVersion)
	}
	eng := parseUnityVersion(unityRevision)
	newFlags := usesNewArchiveFlagsForHeader(eng, headerVersion)
	if newFlags {
		if flags&0x1400 != 0 {
			return nil, fmt.Errorf("unityasset: 不支援加密的 asset bundle（flags=0x%x）", flags)
		}
	} else if flags&0x200 != 0 {
		return nil, fmt.Errorf("unityasset: 不支援加密的 asset bundle（flags=0x%x）", flags)
	}

	// header 版本 7 以上（或 2019.4.15+）在區塊資訊前對齊 16。
	if headerVersion >= 7 || (eng.ok && eng.major == 2019 && !eng.lessThan(2019, 4, 15)) {
		r.align(16)
	}
	start := r.pos
	var infoBytes []byte
	if flags&0x80 != 0 { // BlocksInfoAtTheEnd
		if compressedInfoSize > uint32(len(data)) {
			return nil, fmt.Errorf("unityasset: blocksInfo 大小異常 %d", compressedInfoSize)
		}
		r.pos = len(data) - int(compressedInfoSize)
		infoBytes = r.readBytes(int(compressedInfoSize))
		r.pos = start
	} else {
		infoBytes = r.readBytes(int(compressedInfoSize))
	}
	if r.err != nil {
		return nil, r.err
	}
	infoComp := flags & 0x3F
	infoPlain, err := decompressBlock(infoBytes, infoComp, int(uncompressedInfoSize), "blocksInfo")
	if err != nil {
		return nil, err
	}

	// blocksInfo 的欄位是大端。
	ir := &binReader{data: infoPlain}
	_ = ir.readBytes(16) // data hash
	blockCount := ir.u32be()
	if ir.err != nil {
		return nil, ir.err
	}
	if blockCount > 100_000 {
		return nil, fmt.Errorf("unityasset: 區塊數異常 %d", blockCount)
	}
	type blockInfo struct {
		uncompressed uint32
		compressed   uint32
		flags        uint16
	}
	// 解壓後資料總量上限：官方卡片 bundle 實際 < 數 MB，避免小檔案 LZ4 放大造成 OOM。
	const maxBundleDataBytes = 64 << 20
	blocks := make([]blockInfo, 0, blockCount)
	totalUncompressed := uint64(0)
	for i := 0; i < int(blockCount); i++ {
		b := blockInfo{uncompressed: ir.u32be(), compressed: ir.u32be(), flags: ir.u16be()}
		if b.uncompressed > maxBundleDataBytes {
			return nil, fmt.Errorf("unityasset: 區塊解壓大小異常 %d", b.uncompressed)
		}
		totalUncompressed += uint64(b.uncompressed)
		if totalUncompressed > maxBundleDataBytes {
			return nil, fmt.Errorf("unityasset: 區塊解壓總大小超過上限（%d bytes）", maxBundleDataBytes)
		}
		blocks = append(blocks, b)
	}
	nodeCount := ir.u32be()
	if nodeCount > 100_000 {
		return nil, fmt.Errorf("unityasset: 節點數異常 %d", nodeCount)
	}
	type nodeInfo struct {
		offset int64
		size   int64
		flags  uint32
		path   string
	}
	nodes := make([]nodeInfo, 0, nodeCount)
	for i := 0; i < int(nodeCount); i++ {
		n := nodeInfo{offset: ir.i64be(), size: ir.i64be(), flags: ir.u32be(), path: ir.cstr(1024)}
		if n.offset < 0 || n.size < 0 || n.size > 64<<20 {
			return nil, fmt.Errorf("unityasset: 節點範圍異常 %s（offset=%d size=%d）", n.path, n.offset, n.size)
		}
		nodes = append(nodes, n)
	}
	if ir.err != nil {
		return nil, ir.err
	}

	if newFlags && flags&0x200 != 0 { // BlockInfoNeedPaddingAtStart
		r.align(16)
	}
	if r.err != nil {
		return nil, r.err
	}

	// 依序解壓縮所有資料區塊並串接；節點 offset 相對於這串資料開頭。
	var blocksData []byte
	for i, b := range blocks {
		raw := r.readBytes(int(b.compressed))
		if r.err != nil {
			return nil, r.err
		}
		plain, err := decompressBlock(raw, uint32(b.flags)&0x3F, int(b.uncompressed), fmt.Sprintf("block[%d]", i))
		if err != nil {
			return nil, err
		}
		blocksData = append(blocksData, plain...)
	}

	out := &Bundle{Version: headerVersion, UnityVersion: unityVersion, UnityRevision: unityRevision}
	totalData := int64(len(blocksData))
	for _, n := range nodes {
		// 以減法驗證範圍，避免 offset+size 溢位繞過檢查。
		if n.offset > totalData || n.size > totalData-n.offset {
			return nil, fmt.Errorf("unityasset: 節點 %s 超出資料範圍（offset=%d size=%d blocks=%d）", n.path, n.offset, n.size, totalData)
		}
		end := n.offset + n.size
		out.files = append(out.files, bundleFile{path: n.path, data: blocksData[n.offset:end]})
	}
	return out, nil
}

// Files 回傳 bundle 內所有節點（路徑→內容參照）。
func (b *Bundle) Files() []bundleFile {
	return b.files
}

// node 找指定路徑的節點。
func (b *Bundle) node(path string) ([]byte, bool) {
	for _, f := range b.files {
		if f.path == path {
			return f.data, true
		}
	}
	return nil, false
}

// resS 回傳串流資源節點（.resS）；優先找與 streamPath 結尾相同的節點，
// 否則在只有一個 .resS 時直接採用它。
func (b *Bundle) resS(streamPath string) ([]byte, bool) {
	base := streamPath
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	var only []byte
	count := 0
	for _, f := range b.files {
		if !strings.HasSuffix(strings.ToLower(f.path), ".ress") {
			continue
		}
		count++
		only = f.data
		if base != "" && (f.path == streamPath || strings.HasSuffix(f.path, "/"+base) || strings.HasSuffix(f.path, base)) {
			return f.data, true
		}
	}
	if count == 1 {
		return only, true
	}
	return nil, false
}

// serializedFiles 回傳所有非 .resS 的節點（SerializedFile）。
func (b *Bundle) serializedFiles() [][]byte {
	var out [][]byte
	for _, f := range b.files {
		if strings.HasSuffix(strings.ToLower(f.path), ".ress") {
			continue
		}
		out = append(out, f.data)
	}
	return out
}
