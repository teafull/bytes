package bytes

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"math"
	"runtime"
	"testing"
)

// ---------------------------------------------------------------------------
// P0 模糊测试：随机字节输入下守住三条产品侧验收不变量
//
//	① 任何输入要么正确解析、要么明确报错；
//	   绝不 panic，也绝不「err=nil 但字段是补零/截断出来的」。
//	② 不可信长度必须先校验后分配：报文里的长度字段不得触发大额内存分配。
//	③ 解析任意字节输入都不得 panic。
//
// 可复现的运行方式（语料库种子文件固定在 testdata/fuzz/<FuzzName>/ 下）：
//
//	go test -run=^$ -fuzz=FuzzUnmarshalBitfieldConditional -fuzztime=60s
//	go test -run=^$ -fuzz=FuzzUnmarshalCountDrivenSlice      -fuzztime=60s
//	go test -run=^$ -fuzz=FuzzUnmarshalFixedByteArray         -fuzztime=60s
//	go test -run=^$ -fuzz=FuzzUnmarshalNestedStruct           -fuzztime=60s
//
//	go test 只跑语料库里的种子（不进入 fuzz 模式）：
//
//	go test -run=Fuzz -v ./...
//
// 任何一次失败都会把输入写进 testdata/fuzz/<FuzzName>/，
// 之后可以用 `go test -run=FuzzUnmarshalX/<文件名>` 精确复现。
// ---------------------------------------------------------------------------

// fuzzAllocLimit 是「单次解码允许的最大堆分配」上限（1MB）。
//
// 报文里的长度字段（count=/bytes=）如果能触发超过这个量级的分配，
// 就说明「先校验后分配」这条不变量被破坏了。
const fuzzAllocLimit = 1 << 20

// ---------------------------------------------------------------------------
// 测试用的报文形状
// ---------------------------------------------------------------------------

// fuzzBitCondPacket：位域 + 条件字段。
//
// 布局（MSB 优先）：
//
//	字节 0：Version(4 bit) | Kind(4 bit)
//	字节 1：HasExt(1 bit) | Pad(7 bit)
//	[字节 2..3]：Ext(uint16 大端)，仅当 HasExt 为真时存在
//	字节 … ：Sum(uint32 大端)
type fuzzBitCondPacket struct {
	Version uint8  `deku:"bits=4"`
	Kind    uint8  `deku:"bits=4"`
	HasExt  bool   `deku:"bits=1"`
	Pad     uint8  `deku:"bits=7"`
	Ext     uint16 `deku:"cond=HasExt,endian=big"`
	Sum     uint32 `deku:"endian=big"`
}

// fuzzCountPacket：变长数组，元素个数由报文里的 Count 字段驱动。
type fuzzCountPacket struct {
	Kind  uint8
	Count uint16
	Items []uint16 `deku:"count=Count,endian=big"`
}

// fuzzHugeCountPacket：长度字段是 uint32，用来覆盖 MaxCollectionLen 上限这条路径。
type fuzzHugeCountPacket struct {
	Count uint32
	Items []uint16 `deku:"count=Count,endian=big"`
}

// fuzzFixedPacket：定长字节数组。
type fuzzFixedPacket struct {
	Header  uint16 `deku:"endian=big"`
	Count   uint8
	Payload [16]byte
}

// fuzzNestedHeader：嵌套结构体 + 混合端序。
type fuzzNestedHeader struct {
	Len     uint16 `deku:"endian=little"`
	Kind    uint8
	Version uint8
}

// fuzzNestedPacket：嵌套结构体 + count 驱动的变长数组。
type fuzzNestedPacket struct {
	Header fuzzNestedHeader
	Count  uint8
	Items  []uint16 `deku:"count=Count,endian=big"`
}

// ---------------------------------------------------------------------------
// 通用工具
// ---------------------------------------------------------------------------

// fuzzNoPanic 把 panic 转成测试失败（fuzz 引擎本身也会报 panic，这里给出更明确的上下文）。
func fuzzNoPanic(t *testing.T, data []byte, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic while decoding %s: %v", hex.EncodeToString(data), r)
		}
	}()
	fn()
}

// fuzzMeasureAlloc 返回 fn 连续执行若干次中最小的堆分配字节数。
//
// 取最小值是为了滤掉 GC 与其它 goroutine 造成的噪声。
func fuzzMeasureAlloc(runs int, fn func()) uint64 {
	best := uint64(math.MaxUint64)
	for i := 0; i < runs; i++ {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		fn()
		runtime.ReadMemStats(&after)
		if delta := after.TotalAlloc - before.TotalAlloc; delta < best {
			best = delta
		}
	}
	return best
}

// fuzzHex 把输入渲染成可读的十六进制（出错信息里用）。
func fuzzHex(data []byte) string { return hex.EncodeToString(data) }

// ---------------------------------------------------------------------------
// Target 1：位域 + 条件字段
// ---------------------------------------------------------------------------

// FuzzUnmarshalBitfieldConditional 用随机字节喂给「位域 + 条件字段」报文。
func FuzzUnmarshalBitfieldConditional(f *testing.F) {
	// 固定种子：语料库里的每个文件都是一条可复现的起点。
	f.Add([]byte{0x12, 0x80, 0xBE, 0xEF, 0xDE, 0xAD, 0xBE, 0xEF}) // HasExt=true
	f.Add([]byte{0x12, 0x00, 0xDE, 0xAD, 0xBE, 0xEF})             // HasExt=false
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}) // 全 1
	f.Add([]byte{0x12, 0x80})                                     // 截断：Ext 与 Sum 都不全
	f.Add([]byte{0x12})                                           // 截断：连头部都不全
	f.Add([]byte{})                                               // 空输入

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzNoPanic(t, data, func() {
			fuzzCheckBitCond(t, data)
		})
	})
}

// fuzzBitCondNeed 返回解满 fuzzBitCondPacket 所需的最小字节数。
//
// 条件字段是否存在取决于字节 1 的最高位（HasExt），所以这个值依赖输入。
func fuzzBitCondNeed(data []byte) int {
	need := 6 // 2 字节头部 + 4 字节 Sum
	if len(data) >= 2 && data[1]&0x80 != 0 {
		need += 2 // HasExt 为真时还有 2 字节 Ext
	}
	return need
}

// fuzzCheckBitCond 校验「位域 + 条件字段」报文的不变量。
func fuzzCheckBitCond(t *testing.T, data []byte) {
	var v fuzzBitCondPacket
	n, err := Unmarshal(data, &v)
	need := fuzzBitCondNeed(data)

	if len(data) < need {
		// 输入不足以填满结构体：必须明确报错，不允许静默截断/补零。
		if err == nil {
			t.Fatalf("truncated input %s (need %d bytes) decoded without error: %+v", fuzzHex(data), need, v)
		}
		return
	}

	if err != nil {
		t.Fatalf("sufficient input %s (%d >= %d bytes) failed to decode: %v", fuzzHex(data), len(data), need, err)
	}
	if n != need {
		t.Fatalf("Unmarshal consumed %d bytes, want %d (input %s)", n, need, fuzzHex(data))
	}

	// 成功解码后重新编码，必须逐字节还原被消费的报文（不允许静默损坏）。
	out, err := Marshal(v)
	if err != nil {
		t.Fatalf("Marshal of the decoded value failed: %v", err)
	}
	if !bytes.Equal(out, data[:need]) {
		t.Fatalf("round-trip mismatch: got %s, want %s", fuzzHex(out), fuzzHex(data[:need]))
	}

	// 每一个更短的前缀都必须报错。
	for cut := 0; cut < need; cut++ {
		var tv fuzzBitCondPacket
		if _, err := Unmarshal(data[:cut], &tv); err == nil {
			t.Fatalf("prefix of length %d of %s decoded without error: %+v", cut, fuzzHex(data), tv)
		}
	}
}

// ---------------------------------------------------------------------------
// Target 2：count 驱动的变长数组
// ---------------------------------------------------------------------------

// FuzzUnmarshalCountDrivenSlice 用随机字节喂给「count 驱动的变长数组」报文。
func FuzzUnmarshalCountDrivenSlice(f *testing.F) {
	f.Add([]byte{0x01, 0x00, 0x03, 0x00, 0x01, 0x00, 0x02, 0x00, 0x03}) // Count=3，数据齐全
	f.Add([]byte{0x01, 0x00, 0x03, 0x00, 0x01})                         // Count=3，数据不全
	f.Add([]byte{0x01, 0xFF, 0xFF})                                     // Count=65535，数据为空
	f.Add([]byte{0x01, 0x00, 0x00})                                     // Count=0
	f.Add([]byte{0x01})                                                 // 截断
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzNoPanic(t, data, func() {
			fuzzCheckCountDriven(t, data)
		})
	})
}

// fuzzCountNeed 返回解满 fuzzCountPacket 所需的最小字节数。
func fuzzCountNeed(data []byte) int {
	if len(data) < 3 {
		return 3 // 至少要能读出 Kind(1) + Count(2)
	}
	count := int(binary.BigEndian.Uint16(data[1:3]))
	return 3 + 2*count
}

// fuzzCheckCountDriven 校验「count 驱动的变长数组」报文的不变量。
func fuzzCheckCountDriven(t *testing.T, data []byte) {
	var v fuzzCountPacket
	n, err := Unmarshal(data, &v)
	need := fuzzCountNeed(data)

	if len(data) < need {
		if err == nil {
			t.Fatalf("truncated input %s (need %d bytes) decoded without error: %+v", fuzzHex(data), need, v)
		}
		// 解码失败时不得留下「看起来解出来了」的切片。
		if len(v.Items) != 0 {
			t.Fatalf("failed decode left %d items behind (input %s)", len(v.Items), fuzzHex(data))
		}
		return
	}

	if err != nil {
		t.Fatalf("sufficient input %s (%d >= %d bytes) failed to decode: %v", fuzzHex(data), len(data), need, err)
	}
	if n != need {
		t.Fatalf("Unmarshal consumed %d bytes, want %d (input %s)", n, need, fuzzHex(data))
	}
	if len(v.Items) != int(v.Count) {
		t.Fatalf("decoded %d items but Count says %d (input %s)", len(v.Items), v.Count, fuzzHex(data))
	}

	// 分配必须与输入规模相称：元素个数 × 元素大小 ≤ 输入长度。
	// 报文里的长度字段不得凭空放大内存占用。
	if got := len(v.Items) * 2; got > len(data) {
		t.Fatalf("decoded %d bytes worth of elements from a %d byte input", got, len(data))
	}

	out, err := Marshal(v)
	if err != nil {
		t.Fatalf("Marshal of the decoded value failed: %v", err)
	}
	if !bytes.Equal(out, data[:need]) {
		t.Fatalf("round-trip mismatch: got %s, want %s", fuzzHex(out), fuzzHex(data[:need]))
	}

	for cut := 0; cut < need; cut++ {
		var tv fuzzCountPacket
		if _, err := Unmarshal(data[:cut], &tv); err == nil {
			t.Fatalf("prefix of length %d of %s decoded without error: %+v", cut, fuzzHex(data), tv)
		}
	}

	// 恶意输入：报文里的 count 很大但数据很少时，必须快速失败且分配有界。
	if len(data) < 3 {
		return
	}
	count := int(binary.BigEndian.Uint16(data[1:3]))
	if count <= len(data) {
		return // 不是「长度字段大于数据」的形态，不用测分配
	}
	best := fuzzMeasureAlloc(3, func() {
		var av fuzzCountPacket
		_, _ = Unmarshal(data, &av)
	})
	if best >= fuzzAllocLimit {
		t.Fatalf("Unmarshal allocated %d bytes for a %d byte input with count=%d, want < %d",
			best, len(data), count, fuzzAllocLimit)
	}
}

// ---------------------------------------------------------------------------
// Target 3：定长字节数组
// ---------------------------------------------------------------------------

// FuzzUnmarshalFixedByteArray 用随机字节喂给「定长字节数组」报文。
func FuzzUnmarshalFixedByteArray(f *testing.F) {
	f.Add([]byte{0x12, 0x34, 0x05, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	f.Add([]byte{0x12, 0x34, 0x05, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	f.Add([]byte{0x12, 0x34, 0x05, 1, 2, 3}) // 截断
	f.Add([]byte{0x12})
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzNoPanic(t, data, func() {
			fuzzCheckFixedArray(t, data)
		})
	})
}

// fuzzFixedNeed 返回解满 fuzzFixedPacket 所需的最小字节数（固定 19 字节）。
const fuzzFixedNeed = 2 + 1 + 16

// fuzzCheckFixedArray 校验「定长字节数组」报文的不变量。
func fuzzCheckFixedArray(t *testing.T, data []byte) {
	var v fuzzFixedPacket
	n, err := Unmarshal(data, &v)

	if len(data) < fuzzFixedNeed {
		if err == nil {
			t.Fatalf("truncated input %s (need %d bytes) decoded without error: %+v",
				fuzzHex(data), fuzzFixedNeed, v)
		}
		// 定长数组不允许被「截断后补零」：解码器不得凭空造出输入里没有的字节。
		// （失败时已经读进去的那几个字节会保留在结构体里，这是允许的：
		//   错误已经明确返回，调用方不会把这份数据当成有效结果。）
		for i, b := range v.Payload {
			if b == 0 {
				continue
			}
			if 3+i >= len(data) {
				t.Fatalf("failed decode invented payload[%d] = %#x (input %s)", i, b, fuzzHex(data))
			}
			if b != data[3+i] {
				t.Fatalf("failed decode corrupted payload[%d]: got %#x, want %#x (input %s)",
					i, b, data[3+i], fuzzHex(data))
			}
		}
		return
	}

	if err != nil {
		t.Fatalf("sufficient input %s (%d >= %d bytes) failed to decode: %v",
			fuzzHex(data), len(data), fuzzFixedNeed, err)
	}
	if n != fuzzFixedNeed {
		t.Fatalf("Unmarshal consumed %d bytes, want %d (input %s)", n, fuzzFixedNeed, fuzzHex(data))
	}
	if !bytes.Equal(v.Payload[:], data[3:19]) {
		t.Fatalf("payload mismatch: got %s, want %s", fuzzHex(v.Payload[:]), fuzzHex(data[3:19]))
	}

	out, err := Marshal(v)
	if err != nil {
		t.Fatalf("Marshal of the decoded value failed: %v", err)
	}
	if !bytes.Equal(out, data[:fuzzFixedNeed]) {
		t.Fatalf("round-trip mismatch: got %s, want %s", fuzzHex(out), fuzzHex(data[:fuzzFixedNeed]))
	}

	for cut := 0; cut < fuzzFixedNeed; cut++ {
		var tv fuzzFixedPacket
		if _, err := Unmarshal(data[:cut], &tv); err == nil {
			t.Fatalf("prefix of length %d of %s decoded without error: %+v", cut, fuzzHex(data), tv)
		}
	}
}

// ---------------------------------------------------------------------------
// Target 4：嵌套结构体 + 混合端序
// ---------------------------------------------------------------------------

// FuzzUnmarshalNestedStruct 用随机字节喂给「嵌套结构体 + count 数组」报文。
func FuzzUnmarshalNestedStruct(f *testing.F) {
	f.Add([]byte{0x10, 0x00, 0x01, 0x02, 0x02, 0x00, 0x01, 0x00, 0x02}) // 头部齐全
	f.Add([]byte{0x10, 0x00, 0x01, 0x02, 0x02, 0x00, 0x01})             // 数组截断
	f.Add([]byte{0x10, 0x00, 0x01})                                     // 头部截断
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzNoPanic(t, data, func() {
			fuzzCheckNested(t, data)
		})
	})
}

// fuzzNestedNeed 返回解满 fuzzNestedPacket 所需的最小字节数。
func fuzzNestedNeed(data []byte) int {
	if len(data) < 5 {
		return 5 // 4 字节嵌套头 + 1 字节 Count
	}
	return 5 + 2*int(data[4])
}

// fuzzCheckNested 校验「嵌套结构体」报文的不变量。
func fuzzCheckNested(t *testing.T, data []byte) {
	var v fuzzNestedPacket
	n, err := Unmarshal(data, &v)
	need := fuzzNestedNeed(data)

	if len(data) < need {
		if err == nil {
			t.Fatalf("truncated input %s (need %d bytes) decoded without error: %+v", fuzzHex(data), need, v)
		}
		if len(v.Items) != 0 {
			t.Fatalf("failed decode left %d items behind (input %s)", len(v.Items), fuzzHex(data))
		}
		return
	}

	if err != nil {
		t.Fatalf("sufficient input %s (%d >= %d bytes) failed to decode: %v", fuzzHex(data), len(data), need, err)
	}
	if n != need {
		t.Fatalf("Unmarshal consumed %d bytes, want %d (input %s)", n, need, fuzzHex(data))
	}
	// 嵌套头里的 Len 是小端序：0x0010 必须被读成 16。
	if len(data) >= 5 {
		want := binary.LittleEndian.Uint16(data[0:2])
		if v.Header.Len != want {
			t.Fatalf("nested header Len = %d, want %d (little endian, input %s)", v.Header.Len, want, fuzzHex(data))
		}
	}
	if len(v.Items) != int(v.Count) {
		t.Fatalf("decoded %d items but Count says %d (input %s)", len(v.Items), v.Count, fuzzHex(data))
	}
	if got := len(v.Items) * 2; got > len(data) {
		t.Fatalf("decoded %d bytes worth of elements from a %d byte input", got, len(data))
	}

	out, err := Marshal(v)
	if err != nil {
		t.Fatalf("Marshal of the decoded value failed: %v", err)
	}
	if !bytes.Equal(out, data[:need]) {
		t.Fatalf("round-trip mismatch: got %s, want %s", fuzzHex(out), fuzzHex(data[:need]))
	}

	for cut := 0; cut < need; cut++ {
		var tv fuzzNestedPacket
		if _, err := Unmarshal(data[:cut], &tv); err == nil {
			t.Fatalf("prefix of length %d of %s decoded without error: %+v", cut, fuzzHex(data), tv)
		}
	}
}

// ---------------------------------------------------------------------------
// 确定性的配套测试（不进入 fuzz 模式也可以跑）
// ---------------------------------------------------------------------------

// TestFuzzAllocationBoundOnUntrustedCount 断言：报文里的长度字段不得触发大额分配。
func TestFuzzAllocationBoundOnUntrustedCount(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{"count=65535 但没有任何元素数据", []byte{0x01, 0xFF, 0xFF}},
		{"count=65535 但只有 1 个元素", []byte{0x01, 0xFF, 0xFF, 0x00, 0x01}},
		{"count=65535 但只有半个元素", []byte{0x01, 0xFF, 0xFF, 0x00}},
		{"count=0", []byte{0x01, 0x00, 0x00}},
		{"空输入", nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			best := fuzzMeasureAlloc(3, func() {
				var v fuzzCountPacket
				_, _ = Unmarshal(tc.data, &v)
			})
			if best >= fuzzAllocLimit {
				t.Fatalf("Unmarshal allocated %d bytes for a %d byte input, want < %d",
					best, len(tc.data), fuzzAllocLimit)
			}
			t.Logf("input=%s allocated %d bytes (limit %d)", fuzzHex(tc.data), best, fuzzAllocLimit)
		})
	}
}

// TestFuzzAllocationBoundOnHugeCount 断言：uint32 长度字段超过上限时立刻报错，且不分配内存。
func TestFuzzAllocationBoundOnHugeCount(t *testing.T) {
	data := []byte{0xFF, 0xFF, 0xFF, 0xFF, 0x00, 0x01}

	var v fuzzHugeCountPacket
	if _, err := Unmarshal(data, &v); err == nil {
		t.Fatalf("Unmarshal succeeded on count=0xFFFFFFFF, want error")
	}

	best := fuzzMeasureAlloc(3, func() {
		var av fuzzHugeCountPacket
		_, _ = Unmarshal(data, &av)
	})
	if best >= fuzzAllocLimit {
		t.Fatalf("Unmarshal allocated %d bytes for count=0xFFFFFFFF, want < %d", best, fuzzAllocLimit)
	}
	if len(v.Items) != 0 {
		t.Fatalf("failed decode left %d items behind", len(v.Items))
	}
	t.Logf("input=%s allocated %d bytes (limit %d)", fuzzHex(data), best, fuzzAllocLimit)
}

// TestFuzzTruncatedInputNeverSucceeds 是一组确定性的截断回归用例，
// 覆盖三个 target 的最短边界。
func TestFuzzTruncatedInputNeverSucceeds(t *testing.T) {
	full := []byte{0x12, 0x80, 0xBE, 0xEF, 0xDE, 0xAD, 0xBE, 0xEF}
	for cut := 0; cut < len(full); cut++ {
		var v fuzzBitCondPacket
		if _, err := Unmarshal(full[:cut], &v); err == nil {
			t.Errorf("fuzzBitCondPacket: %d byte prefix decoded without error", cut)
		}
	}

	full = []byte{0x01, 0x00, 0x03, 0x00, 0x01, 0x00, 0x02, 0x00, 0x03}
	for cut := 0; cut < len(full); cut++ {
		var v fuzzCountPacket
		if _, err := Unmarshal(full[:cut], &v); err == nil {
			t.Errorf("fuzzCountPacket: %d byte prefix decoded without error", cut)
		}
	}

	full = []byte{0x12, 0x34, 0x05, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	for cut := 0; cut < len(full); cut++ {
		var v fuzzFixedPacket
		if _, err := Unmarshal(full[:cut], &v); err == nil {
			t.Errorf("fuzzFixedPacket: %d byte prefix decoded without error", cut)
		}
	}

	full = []byte{0x10, 0x00, 0x01, 0x02, 0x02, 0x00, 0x01, 0x00, 0x02}
	for cut := 0; cut < len(full); cut++ {
		var v fuzzNestedPacket
		if _, err := Unmarshal(full[:cut], &v); err == nil {
			t.Errorf("fuzzNestedPacket: %d byte prefix decoded without error", cut)
		}
	}
}

// TestFuzzRoundTripIsLossless 断言：解码成功时重新编码必须逐字节还原。
func TestFuzzRoundTripIsLossless(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		// decode 把报文解到 v 里，返回消费掉的字节数。
		decode func(data []byte, v any) (int, error)
		// encode 把 v 重新编码成字节。
		encode func(v any) ([]byte, error)
		// newValue 造一个空的接收者。
		newValue func() any
	}{
		{
			name:     "位域+条件字段（条件成立）",
			data:     []byte{0x12, 0x80, 0xBE, 0xEF, 0xDE, 0xAD, 0xBE, 0xEF},
			decode:   func(data []byte, v any) (int, error) { return Unmarshal(data, v.(*fuzzBitCondPacket)) },
			encode:   func(v any) ([]byte, error) { return Marshal(*v.(*fuzzBitCondPacket)) },
			newValue: func() any { return &fuzzBitCondPacket{} },
		},
		{
			name:     "位域+条件字段（条件不成立）",
			data:     []byte{0x12, 0x00, 0xDE, 0xAD, 0xBE, 0xEF},
			decode:   func(data []byte, v any) (int, error) { return Unmarshal(data, v.(*fuzzBitCondPacket)) },
			encode:   func(v any) ([]byte, error) { return Marshal(*v.(*fuzzBitCondPacket)) },
			newValue: func() any { return &fuzzBitCondPacket{} },
		},
		{
			name:     "count 驱动的数组",
			data:     []byte{0x01, 0x00, 0x03, 0x00, 0x01, 0x00, 0x02, 0x00, 0x03},
			decode:   func(data []byte, v any) (int, error) { return Unmarshal(data, v.(*fuzzCountPacket)) },
			encode:   func(v any) ([]byte, error) { return Marshal(*v.(*fuzzCountPacket)) },
			newValue: func() any { return &fuzzCountPacket{} },
		},
		{
			name:     "定长字节数组",
			data:     []byte{0x12, 0x34, 0x05, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
			decode:   func(data []byte, v any) (int, error) { return Unmarshal(data, v.(*fuzzFixedPacket)) },
			encode:   func(v any) ([]byte, error) { return Marshal(*v.(*fuzzFixedPacket)) },
			newValue: func() any { return &fuzzFixedPacket{} },
		},
		{
			name:     "嵌套结构体",
			data:     []byte{0x10, 0x00, 0x01, 0x02, 0x02, 0x00, 0x01, 0x00, 0x02},
			decode:   func(data []byte, v any) (int, error) { return Unmarshal(data, v.(*fuzzNestedPacket)) },
			encode:   func(v any) ([]byte, error) { return Marshal(*v.(*fuzzNestedPacket)) },
			newValue: func() any { return &fuzzNestedPacket{} },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := tc.newValue()
			n, err := tc.decode(tc.data, v)
			if err != nil {
				t.Fatalf("Unmarshal failed: %v", err)
			}
			out, err := tc.encode(v)
			if err != nil {
				t.Fatalf("Marshal failed: %v", err)
			}
			if !bytes.Equal(out, tc.data[:n]) {
				t.Fatalf("round-trip mismatch: got %s, want %s", fuzzHex(out), fuzzHex(tc.data[:n]))
			}
		})
	}
}
