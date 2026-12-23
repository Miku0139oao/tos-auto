package unityasset

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
)

const (
	classIDTexture2D = 28
	classIDTextAsset = 49

	// ttAlignBytes 是 TypeTreeNode 的 m_MetaFlag 位元：讀完該節點後對齊 4。
	ttAlignBytes = 0x4000

	ttMaxObjects = 1_000_000
	ttMaxNodes   = 200_000
)

// sr 是 SerializedFile 的讀取器（有界、記憶首次錯誤、大小端依檔案標頭）。
type sr struct {
	data []byte
	pos  int
	err  error
	be   bool
}

func (r *sr) order() binary.ByteOrder {
	if r.be {
		return binary.BigEndian
	}
	return binary.LittleEndian
}

func (r *sr) fail(format string, args ...any) {
	if r.err == nil {
		r.err = fmt.Errorf(format, args...)
	}
}

func (r *sr) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || r.pos < 0 || r.pos > len(r.data) || n > len(r.data)-r.pos {
		r.fail("unityasset: SerializedFile 讀取越界（pos=%d n=%d len=%d）", r.pos, n, len(r.data))
		return nil
	}
	b := r.data[r.pos : r.pos+n]
	r.pos += n
	return b
}

func (r *sr) skip(n int) {
	_ = r.take(n)
}

func (r *sr) bytes(n int) []byte {
	b := r.take(n)
	if b == nil {
		return nil
	}
	out := make([]byte, n)
	copy(out, b)
	return out
}

func (r *sr) u8() uint8 {
	b := r.take(1)
	if b == nil {
		return 0
	}
	return b[0]
}

func (r *sr) u16() uint16 {
	b := r.take(2)
	if b == nil {
		return 0
	}
	return r.order().Uint16(b)
}

func (r *sr) u32() uint32 {
	b := r.take(4)
	if b == nil {
		return 0
	}
	return r.order().Uint32(b)
}

func (r *sr) i32() int32 { return int32(r.u32()) }

func (r *sr) u64() uint64 {
	b := r.take(8)
	if b == nil {
		return 0
	}
	return r.order().Uint64(b)
}

func (r *sr) i64() int64 { return int64(r.u64()) }

func (r *sr) f32() float32 { return math.Float32frombits(r.u32()) }

func (r *sr) f64() float64 { return math.Float64frombits(r.u64()) }

func (r *sr) cstr() string {
	if r.err != nil {
		return ""
	}
	i := bytes.IndexByte(r.data[r.pos:], 0)
	if i < 0 {
		r.fail("unityasset: 字串未以 NUL 結尾（pos=%d）", r.pos)
		return ""
	}
	s := string(r.data[r.pos : r.pos+i])
	r.pos += i + 1
	return s
}

func (r *sr) align(n int) {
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

// alignedString 對應 Unity 型別樹的 string：i32 長度；0 < len <= 剩餘時讀 len bytes
// 後對齊 4；否則回空字串且不另外對齊（與 UnityPy read_aligned_string 相同）。
func (r *sr) alignedString() string {
	n := int(r.i32())
	if r.err != nil {
		return ""
	}
	if n > 0 && n <= len(r.data)-r.pos {
		s := string(r.data[r.pos : r.pos+n])
		r.pos += n
		r.align(4)
		return s
	}
	return ""
}

// ttNode 是型別樹節點（只保留讀值與除錯需要的欄位）。
type ttNode struct {
	Type     string
	Name     string
	Level    int
	MetaFlag uint32
	ByteSize int32
	children []*ttNode
}

// parseTypeTreeBlob 解析 SerializedFile 版本 12–22 的型別樹 blob
// （版本 23+ 有 "mhtt" 魔術與額外欄位，官方 bundle 未使用，直接拒絕）。
func parseTypeTreeBlob(r *sr, version uint32) (*ttNode, error) {
	if version >= 23 {
		return nil, fmt.Errorf("unityasset: 不支援型別樹 blob 版本 %d", version)
	}
	nodeCount := int(r.i32())
	strBufSize := int(r.i32())
	if r.err != nil {
		return nil, r.err
	}
	if nodeCount <= 0 || nodeCount > ttMaxNodes {
		return nil, fmt.Errorf("unityasset: 型別樹節點數異常 %d", nodeCount)
	}
	if strBufSize < 0 || strBufSize > 64<<20 {
		return nil, fmt.Errorf("unityasset: 型別樹字串表大小異常 %d", strBufSize)
	}
	nodeSize := 24
	if version >= 19 {
		nodeSize = 32 // 多出 m_RefTypeHash (u64)
	}
	raw := r.take(nodeCount * nodeSize)
	if r.err != nil {
		return nil, r.err
	}
	strBuf := r.bytes(strBufSize)
	if r.err != nil {
		return nil, r.err
	}
	order := r.order()
	readStr := func(off uint32) string {
		if off&0x80000000 == 0 {
			i := int(off)
			if i >= len(strBuf) {
				return ""
			}
			end := bytes.IndexByte(strBuf[i:], 0)
			if end < 0 {
				return string(strBuf[i:])
			}
			return string(strBuf[i : i+end])
		}
		idx := off & 0x7fffffff
		if s, ok := commonStrings[idx]; ok {
			return s
		}
		return strconv.FormatUint(uint64(idx), 10)
	}

	fakeRoot := &ttNode{Level: -1}
	stack := []*ttNode{fakeRoot}
	parent := fakeRoot
	prev := fakeRoot
	for i := 0; i < nodeCount; i++ {
		b := raw[i*nodeSize : (i+1)*nodeSize]
		// hBBIIiii(Q): m_Version u16、m_Level u8、m_TypeFlags u8、
		// m_TypeStrOffset u32、m_NameStrOffset u32、m_ByteSize i32、m_Index i32、m_MetaFlag i32
		level := int(b[2])
		typeOff := order.Uint32(b[4:8])
		nameOff := order.Uint32(b[8:12])
		byteSize := int32(order.Uint32(b[12:16]))
		metaFlag := order.Uint32(b[20:24])
		n := &ttNode{
			Type:     readStr(typeOff),
			Name:     readStr(nameOff),
			Level:    level,
			MetaFlag: metaFlag,
			ByteSize: byteSize,
		}
		if n.Level > prev.Level {
			stack = append(stack, parent)
			parent = prev
		} else if n.Level < prev.Level {
			for n.Level <= parent.Level {
				if len(stack) == 0 {
					return nil, fmt.Errorf("unityasset: 型別樹層級異常（level=%d）", n.Level)
				}
				parent = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
			}
		}
		parent.children = append(parent.children, n)
		prev = n
	}
	if len(fakeRoot.children) == 0 {
		return nil, fmt.Errorf("unityasset: 型別樹為空")
	}
	return fakeRoot.children[0], nil
}

type serializedType struct {
	classID int32
	node    *ttNode
}

func readSerializedType(r *sr, version uint32, enableTypeTree, isRef bool) (serializedType, error) {
	var st serializedType
	st.classID = r.i32()
	if version >= 16 {
		_ = r.u8() // is_stripped_type
	}
	scriptTypeIndex := int16(-1)
	if version >= 17 {
		scriptTypeIndex = int16(r.u16())
	}
	if version >= 13 {
		if (isRef && scriptTypeIndex >= 0) || (version < 16 && st.classID < 0) || (version >= 16 && st.classID == 114) {
			r.skip(16) // script_id (Hash128)
		}
		r.skip(16) // old_type_hash (Hash128)
	}
	if enableTypeTree {
		if version < 12 && version != 10 {
			return st, fmt.Errorf("unityasset: 不支援舊型別樹格式版本 %d", version)
		}
		node, err := parseTypeTreeBlob(r, version)
		if err != nil {
			return st, err
		}
		st.node = node
		if version >= 21 {
			if isRef {
				_ = r.cstr() // m_ClassName
				_ = r.cstr() // m_NameSpace
				_ = r.cstr() // m_AssemblyName
			} else {
				n := int(r.i32())
				if n < 0 || n > 10_000 {
					r.fail("unityasset: type_dependencies 數量異常 %d", n)
				} else {
					for i := 0; i < n; i++ {
						_ = r.u32()
					}
				}
			}
		}
	}
	if r.err != nil {
		return st, r.err
	}
	return st, nil
}

type serializedObject struct {
	pathID    int64
	byteStart int64
	byteSize  int
	typeID    int32
	classID   int32
}

// serializedFile 是解析後的 SerializedFile（CAB 節點）。
type serializedFile struct {
	data       []byte
	version    uint32
	dataOffset int64
	be         bool
	types      []serializedType
	objects    []serializedObject
}

func parseSerializedFile(data []byte) (*serializedFile, error) {
	// SerializedFile 標頭固定大端；讀到 endian 旗標後才切換（LE 檔案為 "<"）。
	r := &sr{data: data, be: true}
	_ = r.u32() // metadata_size
	_ = r.u32() // file_size
	version := r.u32()
	dataOffset := int64(r.u32())
	if version < 16 {
		return nil, fmt.Errorf("unityasset: 不支援 SerializedFile 版本 %d（需要 >= 16）", version)
	}
	be := false
	if version >= 9 {
		be = r.u8() != 0
		r.skip(3)
		if version >= 22 {
			// 這幾個欄位仍以標頭大端讀取（UnityPy 在切換 endian 前讀）。
			_ = r.u32() // metadata_size
			_ = r.i64() // file_size
			dataOffset = r.i64()
			_ = r.i64() // unknown
		}
		r.be = be
	}
	if r.err != nil {
		return nil, r.err
	}
	if dataOffset < 0 || dataOffset > int64(len(data)) {
		return nil, fmt.Errorf("unityasset: data_offset 異常 %d（len=%d）", dataOffset, len(data))
	}
	if version >= 7 {
		_ = r.cstr() // unity version
	}
	if version >= 8 {
		_ = r.u32() // target platform
	}
	enableTypeTree := true
	if version >= 13 {
		enableTypeTree = r.u8() != 0
	}
	typeCount := int(r.i32())
	if r.err != nil {
		return nil, r.err
	}
	if typeCount < 0 || typeCount > 100_000 {
		return nil, fmt.Errorf("unityasset: 型別數異常 %d", typeCount)
	}
	sf := &serializedFile{data: data, version: version, dataOffset: dataOffset, be: be}
	sf.types = make([]serializedType, typeCount)
	for i := 0; i < typeCount; i++ {
		st, err := readSerializedType(r, version, enableTypeTree, false)
		if err != nil {
			return nil, err
		}
		sf.types[i] = st
	}
	bigID := false
	if version >= 7 && version < 14 {
		bigID = r.i32() != 0
	}
	objectCount := int(r.i32())
	if r.err != nil {
		return nil, r.err
	}
	if objectCount < 0 || objectCount > ttMaxObjects {
		return nil, fmt.Errorf("unityasset: 物件數異常 %d", objectCount)
	}
	sf.objects = make([]serializedObject, 0, objectCount)
	for i := 0; i < objectCount; i++ {
		var o serializedObject
		if bigID {
			o.pathID = r.i64()
		} else if version < 14 {
			o.pathID = int64(r.i32())
		} else {
			r.align(4)
			o.pathID = r.i64()
		}
		if version >= 22 {
			o.byteStart = r.i64()
		} else {
			o.byteStart = int64(r.u32())
		}
		if r.err != nil {
			return nil, r.err
		}
		if o.byteStart < 0 || o.byteStart > int64(len(data))-dataOffset {
			return nil, fmt.Errorf("unityasset: 物件起始位址異常（rel=%d len=%d）", o.byteStart, len(data))
		}
		o.byteStart += dataOffset
		o.byteSize = int(r.u32())
		o.typeID = r.i32()
		if r.err != nil {
			return nil, r.err
		}
		if o.typeID < 0 || int(o.typeID) >= len(sf.types) {
			return nil, fmt.Errorf("unityasset: typeID %d 超出範圍（types=%d）", o.typeID, len(sf.types))
		}
		o.classID = sf.types[o.typeID].classID
		if version >= 11 && version < 17 {
			r.skip(2) // script_type_index
		}
		if version == 15 || version == 16 {
			r.skip(1) // is_stripped
		}
		if o.byteSize < 0 || o.byteStart > int64(len(data)) || int64(o.byteSize) > int64(len(data))-o.byteStart {
			return nil, fmt.Errorf("unityasset: 物件範圍超出檔案（start=%d size=%d len=%d）", o.byteStart, o.byteSize, len(data))
		}
		sf.objects = append(sf.objects, o)
	}
	if version >= 11 {
		scriptCount := int(r.i32())
		if r.err != nil {
			return nil, r.err
		}
		if scriptCount < 0 || scriptCount > ttMaxObjects {
			return nil, fmt.Errorf("unityasset: script 數異常 %d", scriptCount)
		}
		for i := 0; i < scriptCount; i++ {
			_ = r.i32() // local_serialized_file_index
			if version < 14 {
				_ = r.i32()
			} else {
				r.align(4)
				_ = r.i64()
			}
		}
	}
	extCount := int(r.i32())
	if r.err != nil {
		return nil, r.err
	}
	if extCount < 0 || extCount > ttMaxObjects {
		return nil, fmt.Errorf("unityasset: externals 數異常 %d", extCount)
	}
	for i := 0; i < extCount; i++ {
		if version >= 6 {
			_ = r.cstr() // temp_empty
		}
		if version >= 5 {
			r.skip(16) // guid
			_ = r.i32()
		}
		_ = r.cstr() // path
	}
	if version >= 20 {
		refCount := int(r.i32())
		if r.err != nil {
			return nil, r.err
		}
		if refCount < 0 || refCount > 100_000 {
			return nil, fmt.Errorf("unityasset: ref types 數異常 %d", refCount)
		}
		for i := 0; i < refCount; i++ {
			if _, err := readSerializedType(r, version, enableTypeTree, true); err != nil {
				return nil, err
			}
		}
	}
	if version >= 5 {
		_ = r.cstr() // userInformation
	}
	if r.err != nil {
		return nil, r.err
	}
	return sf, nil
}

// readObject 以物件的 byteStart 為起點、依其型別樹讀成 map（欄位名→值）。
func (sf *serializedFile) readObject(r *sr, o serializedObject) (map[string]any, error) {
	st := sf.types[o.typeID]
	if st.node == nil {
		return nil, fmt.Errorf("unityasset: classID %d 沒有型別樹", st.classID)
	}
	r.err = nil
	r.pos = int(o.byteStart)
	v := sf.readValue(r, st.node)
	if r.err != nil {
		return nil, r.err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("unityasset: classID %d 頂層不是結構", st.classID)
	}
	return m, nil
}

// readValue 依節點讀值，並在節點（或向量子 Array）帶 0x4000 旗標時對齊 4。
func (sf *serializedFile) readValue(r *sr, n *ttNode) any {
	return sf.readValueWithAlign(r, n, true)
}

func (sf *serializedFile) readValueWithAlign(r *sr, n *ttNode, applyOwnAlign bool) any {
	align := applyOwnAlign && n.MetaFlag&ttAlignBytes != 0
	isVector := len(n.children) > 0 && n.children[0].Type == "Array"
	if applyOwnAlign && isVector && n.children[0].MetaFlag&ttAlignBytes != 0 {
		align = true
	}
	v := sf.readValueCore(r, n)
	if align && r.err == nil {
		r.align(4)
	}
	return v
}

func (sf *serializedFile) readValueCore(r *sr, n *ttNode) any {
	switch n.Type {
	case "SInt8":
		return int8(r.u8())
	case "UInt8", "char":
		return r.u8()
	case "short", "SInt16":
		return int16(r.u16())
	case "unsigned short", "UInt16":
		return r.u16()
	case "int", "SInt32":
		return r.i32()
	case "unsigned int", "UInt32", "Type*":
		return r.u32()
	case "long long", "SInt64":
		return r.i64()
	case "unsigned long long", "UInt64", "FileSize":
		return r.u64()
	case "float":
		return r.f32()
	case "double":
		return r.f64()
	case "bool":
		return r.u8() != 0
	case "string":
		return r.alignedString()
	case "TypelessData":
		length := int(r.i32())
		if r.err != nil {
			return nil
		}
		if length < 0 || length > len(r.data)-r.pos {
			r.fail("unityasset: TypelessData 長度異常 %d（pos=%d len=%d）", length, r.pos, len(r.data))
			return nil
		}
		return r.bytes(length)
	case "pair":
		if len(n.children) < 2 {
			r.fail("unityasset: pair 缺少子節點（%s）", n.Name)
			return nil
		}
		a := sf.readValue(r, n.children[0])
		b := sf.readValue(r, n.children[1])
		return [2]any{a, b}
	}
	if len(n.children) > 0 && n.children[0].Type == "Array" {
		return sf.readVector(r, n)
	}
	// 一般結構（class / struct）
	m := make(map[string]any, len(n.children))
	for _, c := range n.children {
		m[c.Name] = sf.readValue(r, c)
		if r.err != nil {
			break
		}
	}
	return m
}

// readVector 讀 vector<subtype>：i32 長度 + 元素；subtype 對齊時整批讀完才對齊一次。
func (sf *serializedFile) readVector(r *sr, n *ttNode) any {
	arr := n.children[0]
	size := int(r.i32())
	if r.err != nil {
		return []any(nil)
	}
	const maxVectorElems = 4 << 20
	if size < 0 || size > maxVectorElems {
		r.fail("unityasset: 陣列長度異常 %d（%s）", size, n.Name)
		return []any(nil)
	}
	if len(arr.children) < 2 {
		r.fail("unityasset: Array 節點缺少資料子節點（%s）", n.Name)
		return []any(nil)
	}
	sub := arr.children[1]
	// 在配置 []any 前先確認剩餘位元組足夠容納 size 個元素，避免惡意長度造成巨量配置。
	remaining := len(r.data) - r.pos
	if remaining < 0 {
		r.fail("unityasset: 陣列讀取越界（%s）", n.Name)
		return []any(nil)
	}
	if sub.ByteSize > 0 {
		if int64(size) > int64(remaining)/int64(sub.ByteSize) {
			r.fail("unityasset: 陣列長度 %d 超出剩餘資料 %d bytes（%s）", size, remaining, n.Name)
			return []any(nil)
		}
	} else if size > remaining {
		r.fail("unityasset: 陣列長度 %d 超出剩餘資料 %d bytes（%s）", size, remaining, n.Name)
		return []any(nil)
	}
	out := make([]any, size)
	subAligned := sub.MetaFlag&ttAlignBytes != 0
	for i := 0; i < size; i++ {
		// 整批陣列不逐元素套用 subtype 自身對齊，最後統一對齊一次。
		out[i] = sf.readValueWithAlign(r, sub, false)
		if r.err != nil {
			return out[:i]
		}
	}
	if subAligned && r.err == nil {
		r.align(4)
	}
	return out
}
