package unityasset

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"testing"
)

func TestDecompressLZ4(t *testing.T) {
	// 只有字面量："hello" → token 0x50 + 5 bytes。
	out, err := decompressLZ4([]byte{0x50, 'h', 'e', 'l', 'l', 'o'}, 5)
	if err != nil || string(out) != "hello" {
		t.Fatalf("字面量 = %q, %v", out, err)
	}
	// 字面量 "abc" + offset 3 配對 9 bytes（low nibble 5 → 5+4）→ "abcabcabcabc"。
	block := []byte{0x35, 'a', 'b', 'c', 3, 0}
	out, err = decompressLZ4(block, 12)
	if err != nil || string(out) != "abcabcabcabc" {
		t.Fatalf("配對 = %q, %v", out, err)
	}
	// 目標大小不符。
	if _, err := decompressLZ4([]byte{0x50, 'h', 'i'}, 3); err == nil {
		t.Fatal("大小不符應報錯")
	}
	// 位移為 0。
	if _, err := decompressLZ4([]byte{0x00, 0, 0}, 4); err == nil {
		t.Fatal("offset=0 應報錯")
	}
	// 字面量截斷。
	if _, err := decompressLZ4([]byte{0x50, 'h'}, 5); err == nil {
		t.Fatal("截斷應報錯")
	}
}

func TestDecompressBlock(t *testing.T) {
	src := []byte{1, 2, 3}
	out, err := decompressBlock(src, 0, 3, "t")
	if err != nil || !bytes.Equal(out, src) {
		t.Fatalf("未壓縮 = %v, %v", out, err)
	}
	if _, err := decompressBlock(src, 1, 3, "t"); err == nil {
		t.Fatal("LZMA 應報未支援")
	}
	lz4 := []byte{0x50, 'h', 'e', 'l', 'l', 'o'}
	if out, err := decompressBlock(lz4, 3, 5, "t"); err != nil || string(out) != "hello" {
		t.Fatalf("LZ4HC 應同 LZ4：%q, %v", out, err)
	}
	if _, err := decompressBlock(src, 9, 3, "t"); err == nil {
		t.Fatal("未知壓縮旗標應報錯")
	}
}

func TestETC1DecodeBlock(t *testing.T) {
	// 參考向量：texture2ddecoder 的 decode_etc1 輸出（BGRA 位元組序）轉成 RGBA
	//（每像素 R/B 互換）後當作預期。涵蓋 individual／differential／flipped。
	vectors := []struct {
		name string
		in   string
		want string
	}{
		{"individual", "123456709abcdef0", "1e4062ff00092bff345678ff00082aff1e4062ff00092bff00082aff345678ff042648ff3b5d7fff5e80a2ff5e80a2ff042648ff00092bff00082aff00082aff"},
		{"differential-flipped", "8c3a5f037f1e2d4c", "8e3b5cff8a3758ff843152ff8a3758ff8a3758ff8e3b5cff8a3758ff843152ff63424aff73525aff63424aff694850ff63424aff6d4c54ff63424aff6d4c54ff"},
		{"differential", "3b6d99020f0f0f0f", "316394ff3b6d9eff4a4a9dff5454a7ff316394ff3b6d9eff4a4a9dff5454a7ff316394ff3b6d9eff4a4a9dff5454a7ff316394ff3b6d9eff4a4a9dff5454a7ff"},
		{"zero", "0000000000000000", "020202ff020202ff020202ff020202ff020202ff020202ff020202ff020202ff020202ff020202ff020202ff020202ff020202ff020202ff020202ff020202ff"},
	}
	for _, v := range vectors {
		in, _ := hex.DecodeString(v.in)
		want, _ := hex.DecodeString(v.want)
		got := make([]byte, 64)
		etc1DecodeBlock(in, got)
		if !bytes.Equal(got, want) {
			t.Errorf("%s: got %s want %s", v.name, hex.EncodeToString(got), v.want)
		}
	}
}

func TestDecodeETC1Image(t *testing.T) {
	block, _ := hex.DecodeString("3b6d99020f0f0f0f")
	out, err := decodeETC1(block, 4, 4)
	if err != nil {
		t.Fatalf("decodeETC1: %v", err)
	}
	if len(out) != 64 || out[0] != 0x31 || out[1] != 0x63 || out[2] != 0x94 || out[3] != 0xff {
		t.Fatalf("像素 (0,0) = % x", out[:4])
	}
	// 非 4 倍數尺寸：5×5 需要 2×2 區塊 = 32 bytes，只保留左上 5×5。
	blocks := make([]byte, 32)
	copy(blocks, block)
	img, err := decodeETC1(blocks, 5, 5)
	if err != nil {
		t.Fatalf("decodeETC1 5×5: %v", err)
	}
	if len(img) != 5*5*4 {
		t.Fatalf("5×5 輸出大小 %d", len(img))
	}
	// (4,4) 來自右下區塊（全 0 → (2,2,2)）。
	off := (4*5 + 4) * 4
	if img[off] != 2 || img[off+1] != 2 || img[off+2] != 2 || img[off+3] != 255 {
		t.Fatalf("(4,4) = % x", img[off:off+4])
	}
	// 資料不足。
	if _, err := decodeETC1(block, 8, 8); err == nil {
		t.Fatal("資料不足應報錯")
	}
}

// ttDef 是產生合成型別樹 blob 用的節點描述。
type ttDef struct {
	typ, name string
	level     uint8
	metaFlag  uint32
}

func buildTypeTreeBlob(t *testing.T, nodes []ttDef) []byte {
	t.Helper()
	rev := make(map[string]uint32, len(commonStrings))
	for off, s := range commonStrings {
		rev[s] = off
	}
	var strbuf []byte
	strOff := map[string]uint32{}
	offFor := func(s string) uint32 {
		if o, ok := rev[s]; ok {
			return o | 0x80000000
		}
		if o, ok := strOff[s]; ok {
			return o
		}
		o := uint32(len(strbuf))
		strbuf = append(strbuf, s...)
		strbuf = append(strbuf, 0)
		strOff[s] = o
		return o
	}
	var nb bytes.Buffer
	for _, n := range nodes {
		typOff := offFor(n.typ)
		nameOff := offFor(n.name)
		_ = binary.Write(&nb, binary.LittleEndian, uint16(1))
		nb.WriteByte(n.level)
		nb.WriteByte(0)
		_ = binary.Write(&nb, binary.LittleEndian, typOff)
		_ = binary.Write(&nb, binary.LittleEndian, nameOff)
		_ = binary.Write(&nb, binary.LittleEndian, int32(-1))
		_ = binary.Write(&nb, binary.LittleEndian, int32(-1))
		_ = binary.Write(&nb, binary.LittleEndian, int32(n.metaFlag))
		_ = binary.Write(&nb, binary.LittleEndian, uint64(0))
	}
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, int32(len(nodes)))
	_ = binary.Write(&out, binary.LittleEndian, int32(len(strbuf)))
	out.Write(nb.Bytes())
	out.Write(strbuf)
	return out.Bytes()
}

// buildSerializedFileV22 產生單一物件的最小 SerializedFile（版本 22、小端）。
// objData 的內容由呼叫端依型別樹編碼；物件 record 的 byteStart 指向 data_offset 之後。
func buildSerializedFileV22(t *testing.T, classID int32, blob []byte, objData []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	le := binary.LittleEndian
	w := func(v any) { _ = binary.Write(&buf, le, v) }
	buf.Write(make([]byte, 48)) // 標頭保留
	buf.WriteString("6000.0.68f1\x00")
	w(int32(13)) // target platform
	buf.WriteByte(1)
	w(int32(1)) // typeCount
	w(classID)
	buf.WriteByte(0) // isStrippedType
	w(uint16(0))     // scriptTypeIndex
	buf.Write(make([]byte, 16))
	buf.Write(blob)
	w(int32(0)) // type_dependencies
	w(int32(1)) // objectCount
	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
	w(int64(12345)) // pathID（物件記錄開頭對齊 4）
	startPos := buf.Len()
	w(int64(0)) // byteStart（稍後回填）
	w(uint32(len(objData)))
	w(int32(0))      // typeID
	w(int32(0))      // scriptCount
	w(int32(0))      // externals
	w(int32(0))      // refTypes
	buf.WriteByte(0) // userInformation ""
	for buf.Len()%16 != 0 {
		buf.WriteByte(0)
	}
	objStart := buf.Len()
	buf.Write(objData)
	total := buf.Len()
	data := buf.Bytes()

	be := binary.BigEndian
	be.PutUint32(data[0:4], uint32(total-objStart)) // metadata_size（本解析器不依賴）
	be.PutUint32(data[4:8], uint32(total))          // file_size
	be.PutUint32(data[8:12], 22)                    // version
	be.PutUint32(data[12:16], 0)
	data[16] = 0 // endian：小端
	// 17..19 reserved 保持 0
	be.PutUint32(data[20:24], uint32(total-objStart))
	be.PutUint64(data[24:32], uint64(total))
	be.PutUint64(data[32:40], uint64(objStart))
	be.PutUint64(data[40:48], 0)
	// byteStart 是相對於 data_offset 的位移：物件緊接 data_offset，所以寫 0。
	le.PutUint64(data[startPos:startPos+8], 0)
	return data
}

func encodeAlignedString(s string) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, int32(len(s)))
	b.WriteString(s)
	for b.Len()%4 != 0 {
		b.WriteByte(0)
	}
	return b.Bytes()
}

func TestParseSerializedFileV22(t *testing.T) {
	blob := buildTypeTreeBlob(t, []ttDef{
		{typ: "Texture2D", name: "Base", level: 0},
		{typ: "string", name: "m_Name", level: 1, metaFlag: 0x8001},
		{typ: "int", name: "m_Width", level: 1, metaFlag: 0x10},
	})
	var obj bytes.Buffer
	obj.Write(encodeAlignedString("hello"))
	_ = binary.Write(&obj, binary.LittleEndian, int32(256))
	sfData := buildSerializedFileV22(t, 28, blob, obj.Bytes())

	sf, err := parseSerializedFile(sfData)
	if err != nil {
		t.Fatalf("parseSerializedFile: %v", err)
	}
	if len(sf.objects) != 1 || sf.objects[0].classID != 28 {
		t.Fatalf("objects = %+v", sf.objects)
	}
	r := &sr{data: sf.data, be: sf.be}
	m, err := sf.readObject(r, sf.objects[0])
	if err != nil {
		t.Fatalf("readObject: %v", err)
	}
	if m["m_Name"] != "hello" || m["m_Width"] != int32(256) {
		t.Fatalf("object = %#v", m)
	}
}

// buildUnityFSBundle 產生未壓縮的最小 UnityFS（版本 6），內含一個 CAB 節點。
func buildUnityFSBundle(sfData []byte) []byte {
	var info bytes.Buffer
	be := binary.BigEndian
	info.Write(make([]byte, 16))
	_ = binary.Write(&info, be, uint32(1))
	_ = binary.Write(&info, be, uint32(len(sfData)))
	_ = binary.Write(&info, be, uint32(len(sfData)))
	_ = binary.Write(&info, be, uint16(0))
	_ = binary.Write(&info, be, uint32(1))
	_ = binary.Write(&info, be, int64(0))
	_ = binary.Write(&info, be, int64(len(sfData)))
	_ = binary.Write(&info, be, uint32(0))
	info.WriteString("CAB-test\x00")

	var hdr bytes.Buffer
	hdr.WriteString("UnityFS\x00")
	_ = binary.Write(&hdr, be, uint32(6))
	hdr.WriteString("5.x.x\x00")
	hdr.WriteString("2019.4.0f1\x00")
	headerLen := hdr.Len() + 8 + 4 + 4 + 4
	total := headerLen + info.Len() + len(sfData)
	_ = binary.Write(&hdr, be, int64(total))
	_ = binary.Write(&hdr, be, uint32(info.Len()))
	_ = binary.Write(&hdr, be, uint32(info.Len()))
	_ = binary.Write(&hdr, be, uint32(0))

	var out bytes.Buffer
	out.Write(hdr.Bytes())
	out.Write(info.Bytes())
	out.Write(sfData)
	return out.Bytes()
}

func TestParseBundleAndTexturesRGBA32(t *testing.T) {
	// 2×2 RGBA32 貼圖；原始列序由下到上，解碼後翻轉成正向。
	// 正向像素：左上紅、右上綠、左下藍、右下白。
	raw := []byte{
		0, 0, 255, 255, 255, 255, 255, 255, // 下排：藍、白
		255, 0, 0, 255, 0, 255, 0, 255, // 上排：紅、綠
	}
	blob := buildTypeTreeBlob(t, []ttDef{
		{typ: "Texture2D", name: "Base", level: 0},
		{typ: "string", name: "m_Name", level: 1, metaFlag: 0x8001},
		{typ: "int", name: "m_Width", level: 1, metaFlag: 0x10},
		{typ: "int", name: "m_Height", level: 1, metaFlag: 0x10},
		{typ: "int", name: "m_TextureFormat", level: 1, metaFlag: 0x1},
		{typ: "TypelessData", name: "image data", level: 1, metaFlag: 0x4001},
	})
	var obj bytes.Buffer
	obj.Write(encodeAlignedString("testtex"))
	le := binary.LittleEndian
	_ = binary.Write(&obj, le, int32(2)) // m_Width
	_ = binary.Write(&obj, le, int32(2)) // m_Height
	_ = binary.Write(&obj, le, int32(4)) // m_TextureFormat = RGBA32
	_ = binary.Write(&obj, le, int32(len(raw)))
	obj.Write(raw)
	for obj.Len()%4 != 0 {
		obj.WriteByte(0)
	}
	sfData := buildSerializedFileV22(t, 28, blob, obj.Bytes())
	bundleData := buildUnityFSBundle(sfData)

	b, err := ParseBundle(bundleData)
	if err != nil {
		t.Fatalf("ParseBundle: %v", err)
	}
	if len(b.Files()) != 1 || b.Files()[0].path != "CAB-test" {
		t.Fatalf("files = %+v", b.Files())
	}
	texs, err := b.Textures()
	if err != nil {
		t.Fatalf("Textures: %v", err)
	}
	if len(texs) != 1 {
		t.Fatalf("textures = %d", len(texs))
	}
	tex := texs[0]
	if tex.Name != "testtex" || tex.Width != 2 || tex.Height != 2 || tex.Format != 4 {
		t.Fatalf("texture = %s %dx%d fmt %d", tex.Name, tex.Width, tex.Height, tex.Format)
	}
	want := []byte{
		255, 0, 0, 255, 0, 255, 0, 255,
		0, 0, 255, 255, 255, 255, 255, 255,
	}
	if !bytes.Equal(tex.Image.Pix, want) {
		t.Fatalf("pix = % x，want % x", tex.Image.Pix, want)
	}
	// 非 UnityFS。
	if _, err := ParseBundle([]byte("nope")); err == nil {
		t.Fatal("非 UnityFS 應報錯")
	}
	if _, err := ParseBundle(nil); err == nil {
		t.Fatal("空輸入應報錯")
	}
}

func TestParseUnityVersion(t *testing.T) {
	if v := parseUnityVersion("6000.0.68f1"); !v.ok || v.major != 6000 || v.minor != 0 || v.patch != 68 {
		t.Fatalf("6000.0.68f1 = %+v", v)
	}
	if v := parseUnityVersion("0.0.0"); v.ok {
		t.Fatalf("0.0.0 應不合法：%+v", v)
	}
	if v := parseUnityVersion("5.x.x"); v.ok {
		t.Fatalf("5.x.x 應不合法：%+v", v)
	}
	if !usesNewArchiveFlags(parseUnityVersion("2022.3.36f1")) {
		t.Fatal("2022.3 應使用新 archive flags")
	}
	if usesNewArchiveFlags(parseUnityVersion("2019.4.0f1")) {
		t.Fatal("2019.4 應使用舊 archive flags")
	}
	if usesNewArchiveFlags(parseUnityVersion("0.0.0")) {
		t.Fatal("解析失敗應使用舊 archive flags")
	}
}

var _ = errors.Is

func TestParseBundleNodeOverflowRejected(t *testing.T) {
	sfData := buildSerializedFileV22(t, 28, nil, nil)
	bundle := buildUnityFSBundle(sfData)
	// 把節點 offset 改成 MaxInt64（offset+size 會溢位）；必須回錯誤而不是 panic。
	idx := bytes.Index(bundle, []byte("CAB-test\x00"))
	if idx < 0 {
		t.Fatal("找不到測試節點路徑")
	}
	offPos := idx - 20
	binary.BigEndian.PutUint64(bundle[offPos:offPos+8], 0x7fffffffffffffff)
	if _, err := ParseBundle(bundle); err == nil {
		t.Fatal("節點 offset 溢位應報錯")
	}
}

func TestParseBundleRejectsHeaderVersion9(t *testing.T) {
	sfData := buildSerializedFileV22(t, 28, nil, nil)
	bundle := buildUnityFSBundle(sfData)
	binary.BigEndian.PutUint32(bundle[8:12], 9)
	if _, err := ParseBundle(bundle); err == nil {
		t.Fatal("UnityFS v9 尚未支援，應報錯")
	}
}

func TestReadVectorRejectsOversizedLength(t *testing.T) {
	sf := &serializedFile{}
	arr := &ttNode{Type: "Array", children: []*ttNode{
		{Type: "int"},
		{Type: "UInt8", ByteSize: 1},
	}}
	vec := &ttNode{Name: "data", children: []*ttNode{arr}}
	// 長度 0x01000000（16M）→ 超過上限即拒絕，不先配置巨量 []any。
	r := &sr{data: []byte{0x00, 0x00, 0x00, 0x01}}
	if sf.readVector(r, vec); r.err == nil {
		t.Fatal("巨量長度應被拒絕")
	}
	// 長度 100 但剩餘位元組為 0 → 也要拒絕。
	r = &sr{data: []byte{100, 0, 0, 0}}
	if sf.readVector(r, vec); r.err == nil {
		t.Fatal("超出剩餘位元組應被拒絕")
	}
	// sr.take 的 pos+n 溢位也不得 panic。
	rt := &sr{data: []byte{1, 2, 3}, pos: 1 << 60}
	if b := rt.take(4); b != nil || rt.err == nil {
		t.Fatal("越界 take 應回錯誤")
	}
}
