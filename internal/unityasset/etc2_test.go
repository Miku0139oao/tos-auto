package unityasset

import (
	"encoding/hex"
	"testing"
)

// 真實 bundle（monstericons/2397i、2405i，format 47）抽出的區塊向量：涵蓋
// ETC2 T／H／planar／differential／individual 五種模式與 EAC alpha 常數／乘數兩種情況，
// 期望值與 texture2ddecoder decode_etc2a8 逐位元組一致（BGRA 轉 RGBA，未翻轉）。
func TestDecodeETC2RGBA8Vectors(t *testing.T) {
	cases := []struct {
		name    string
		inHex   string
		wantHex string
	}{
		{
			name:    "T/alpha-const",
			inHex:   "ff000000000000000400ffce0f000fff",
			wantHex: "fffff5fffffff5ffd6d6a3ff000000fffffff5fffffff5ffd6d6a3ff000000fffffff5fffffff5ffd6d6a3ff000000fffffff5fffffff5ffd6d6a3ff000000ff",
		},
		{
			name:    "T/alpha-mult",
			inHex:   "245e492492490497fbffdca388008880",
			wantHex: "ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00e3d2b000d7c6a410d7c6a44c",
		},
		{
			name:    "H/alpha-const",
			inHex:   "ff00000000000000881476e70137fd8c",
			wantHex: "fffff5fffffff5ffc5b4a3ff000000fffffff5fffffff5ff3a3a29ff000000ffc5b4a3ff3a3a29ff000000ff000000ff000000ff000000ff000000ff000000ff",
		},
		{
			name:    "H/alpha-mult",
			inHex:   "2cf224924924826f6507fffe3fff8800",
			wantHex: "ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00e3c18e68ffffff00ffffff00e8e8e80eb59360e0",
		},
		{
			name:    "planar/alpha-const",
			inHex:   "ff00000000000000587a0ed26a55d090",
			wantHex: "b27a34ffae7631ffaa722effa66e2bffb47d37ffb07934ffac7531ffa8712effb6803bffb27c38ffae7835ffaa7432ffb8823effb47e3bffb07a38ffac7635ff",
		},
		{
			name:    "planar/alpha-mult",
			inHex:   "e213d6c00a0090098e92050f12110243",
			wantHex: "1c1208e71c1208e01c1208e01c1208e01d1209e51d1209e01d1209e01d1209e01e120ae51e120ade1e120ade1e120ade1f120be31f120bdc1f120bde1f120bde",
		},
		{
			name:    "differential/alpha-const",
			inHex:   "cd00000000000000c8c8c802ffff0000",
			wantHex: "cccccccdcccccccdcccccccdcccccccdcccccccdcccccccdcccccccdcccccccdcccccccdcccccccdcccccccdcccccccdcccccccdcccccccdcccccccdcccccccd",
		},
		{
			name:    "differential/alpha-mult",
			inHex:   "3d676de6de6de6defffdfc0b8888ccc4",
			wantHex: "ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00fffffb00fffffb00fffffb00fffffb00eeded567dacac167dacac167dacac167",
		},
		{
			name:    "individual/alpha-const",
			inHex:   "ff000000000000001807063d13fffb7f",
			wantHex: "000000ff000000ff000000ff000000ff000000ff000000ff000000ff221111ff000000ff000000ffb7a695ffffffffff000000ff594837ffffffffffffffffff",
		},
		{
			name:    "individual/alpha-mult",
			inHex:   "3d676de6de6de6defdfcfc1588884444",
			wantHex: "ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00ffffff00c5b4b467c5b4b467c5b4b467c5b4b467",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, err := hex.DecodeString(tc.inHex)
			if err != nil {
				t.Fatal(err)
			}
			want, err := hex.DecodeString(tc.wantHex)
			if err != nil {
				t.Fatal(err)
			}
			got, err := decodeETC2RGBA8(in, 4, 4)
			if err != nil {
				t.Fatalf("decodeETC2RGBA8: %v", err)
			}
			if string(got) != string(want) {
				t.Fatalf("got  %x\nwant %x", got, want)
			}
		})
	}
}

func TestDecodeETC2ShortData(t *testing.T) {
	if _, err := decodeETC2RGBA8(make([]byte, 15), 4, 4); err == nil {
		t.Fatal("資料不足應報錯")
	}
	if _, err := decodeETC2RGBA8(nil, 0, 0); err == nil {
		t.Fatal("尺寸無效應報錯")
	}
}

func TestUsesNewArchiveFlagsForHeader(t *testing.T) {
	if !usesNewArchiveFlagsForHeader(parseUnityVersion("0.0.0"), 8) {
		t.Fatal("v8 + 0.0.0 應視為新旗標（0x200＝padding，不是加密）")
	}
	if usesNewArchiveFlagsForHeader(parseUnityVersion("0.0.0"), 6) {
		t.Fatal("v6 + 0.0.0 應維持舊旗標")
	}
	if !usesNewArchiveFlagsForHeader(parseUnityVersion("2022.3.36f1"), 6) {
		t.Fatal("2022.3 應為新旗標")
	}
}
