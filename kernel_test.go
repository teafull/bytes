package bytes

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// ---------------------------------------------------------------------------
// A19 / D18：count= 路径对所有元素类型都先校验后分配
// ---------------------------------------------------------------------------

type d18Item64 struct{ A, B, C, D, E, F, G, H uint64 }

// kernelAllocDelta 返回 fn 连续执行 runs 次中最小的一次堆分配字节数（滤掉 GC 噪声）。
func kernelAllocDelta(runs int, fn func()) uint64 {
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

// TestA19_CountDrivenAllocationIsBounded 三种元素类型 × 8 字节输入 × count=1<<20：
// 必须报错，且报错之前的堆分配 < 1MB（① 只对定长元素有预检，结构体元素会先分配 64MB）。
func TestA19_CountDrivenAllocationIsBounded(t *testing.T) {
	type fixedElems struct {
		Count uint32
		Items []uint16 `deku:"count=Count"`
	}
	type structElems struct {
		Count uint32
		Items []d18Item64 `deku:"count=Count"`
	}
	type stringElems struct {
		Count uint32
		Items []string `deku:"count=Count"`
	}
	type byteElems struct {
		Count uint32
		Items []byte `deku:"count=Count"`
	}
	// count = 1<<20（恰好等于默认上限，不会被 ErrTooManyElements 拦下），后面只有 4 字节数据。
	input := []byte{0x00, 0x10, 0x00, 0x00, 0xDE, 0xAD, 0xBE, 0xEF}

	cases := []struct {
		name   string
		decode func() error
	}{
		{"定长元素 []uint16", func() error { var p fixedElems; _, err := Unmarshal(input, &p); return err }},
		{"结构体元素 []d18Item64（64 字节）", func() error { var p structElems; _, err := Unmarshal(input, &p); return err }},
		{"字符串元素 []string", func() error { var p stringElems; _, err := Unmarshal(input, &p); return err }},
		{"字节元素 []byte", func() error { var p byteElems; _, err := Unmarshal(input, &p); return err }},
	}
	for _, tc := range cases {
		var lastErr error
		best := kernelAllocDelta(3, func() { lastErr = tc.decode() })
		if lastErr == nil {
			t.Errorf("%s: Unmarshal succeeded with count=1<<20 and 4 bytes of data", tc.name)
			continue
		}
		if !errors.Is(lastErr, io.ErrUnexpectedEOF) || !errors.Is(lastErr, ErrCountMismatch) {
			t.Errorf("%s: error %v must match both io.ErrUnexpectedEOF and ErrCountMismatch", tc.name, lastErr)
		}
		if errors.Is(lastErr, io.EOF) {
			t.Errorf("%s: error %v must not be a bare io.EOF", tc.name, lastErr)
		}
		var fe *FieldError
		if !errors.As(lastErr, &fe) {
			t.Errorf("%s: error %v is not a *FieldError", tc.name, lastErr)
		}
		if best >= 1<<20 {
			t.Errorf("%s: allocated %d bytes before reporting the error, want < 1MB", tc.name, best)
		}
		t.Logf("%s: allocated %d bytes before the error", tc.name, best)
	}
}

// TestD18_StructElementPrecheckNamesTheFirstElementThatDoesNotFit 结构体元素只能按最小字节数预检：
// 错误指向第一个放不下的元素，路径形如 Items[1]。
func TestD18_StructElementPrecheckNamesTheFirstElementThatDoesNotFit(t *testing.T) {
	type item struct {
		ID   uint16 `deku:"endian=big"`
		Name string `deku:"bytes=4"`
	}
	type P struct {
		Count uint8
		Items []item `deku:"count=Count"`
	}
	// 一个完整元素（6 字节）+ 2 字节：第二个元素放不下。
	var p P
	_, err := Unmarshal([]byte{0x02, 0x00, 0x01, 'a', 'b', 'c', 'd', 0x00, 0x02}, &p)
	if err == nil {
		t.Fatal("Unmarshal succeeded with a truncated second element, want error")
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Items[1]" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Items[1]")
	}
	if !strings.Contains(err.Error(), "2 elements of 6 bytes need 12 bytes, but only 8 bytes are left") {
		t.Errorf("error %v does not explain the pre-check", err)
	}
	if len(p.Items) != 0 {
		t.Errorf("failed decode left %d items behind, want 0", len(p.Items))
	}
}

// TestD18_StreamDecodeGrowsInBoundedBatches 流模式下预检只能按帧内上限做；
// 无界流改用分批增长：帧体声明得很大、实际只有几字节时，分配量仍然有界。
func TestD18_StreamDecodeGrowsInBoundedBatches(t *testing.T) {
	type P struct {
		Count uint32
		Items []d18Item64 `deku:"count=Count"`
	}
	// count = 65536（帧体上限之内不会被 ErrFrameTooLarge 拦下），流上只有一个元素的数据。
	var body []byte
	body = binary.BigEndian.AppendUint32(body, 65536)
	body = append(body, make([]byte, 64)...)
	stream := append([]byte{0x00, 0x00, 0xFF, 0xFF}, body...) // 帧体上限 64KB，只来了 68 字节

	var lastErr error
	best := kernelAllocDelta(3, func() {
		d := NewDecoder(bytes.NewReader(stream), WithMaxFrameBytes(1<<20))
		var p P
		lastErr = d.DecodeFrame(&p, FramePrefix{Size: 4})
	})
	if lastErr == nil {
		t.Fatal("DecodeFrame succeeded on a truncated frame, want error")
	}
	if !errors.Is(lastErr, io.ErrUnexpectedEOF) {
		t.Errorf("error %v does not match io.ErrUnexpectedEOF", lastErr)
	}
	if best >= 1<<20 {
		t.Errorf("allocated %d bytes for a 72 byte stream, want < 1MB", best)
	}
	t.Logf("stream decode allocated %d bytes before the error", best)
}

// ---------------------------------------------------------------------------
// 结构体级 endian（裁定书：新增 deku:"endian=big|little"，字段级显式值优先）
// ---------------------------------------------------------------------------

func TestStructLevelEndianAppliesToFieldsWithoutExplicitTag(t *testing.T) {
	type P struct {
		_    struct{} `deku:"endian=little"`
		A    uint16
		B    uint32
		Keep uint16 `deku:"endian=big"` // 字段级显式值优先于结构体级
	}
	data, err := Marshal(P{A: 0x0102, B: 0x03040506, Keep: 0x0102})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	want := []byte{0x02, 0x01, 0x06, 0x05, 0x04, 0x03, 0x01, 0x02}
	if !bytes.Equal(data, want) {
		t.Fatalf("Marshal = %x, want %x", data, want)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.A != 0x0102 || got.B != 0x03040506 || got.Keep != 0x0102 {
		t.Errorf("decoded %+v", got)
	}
}

func TestStructLevelEndianIsInheritedBySliceElements(t *testing.T) {
	type P struct {
		_      struct{} `deku:"endian=big"`
		Count  uint8
		Values []uint16 `deku:"count=Count"`
		Text   string   `deku:"bytes=4"`
	}
	data, err := Marshal(P{Count: 2, Values: []uint16{0x0102, 0x0304}, Text: "ab"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte{2, 0x01, 0x02, 0x03, 0x04, 'a', 'b', 0, 0}) {
		t.Fatalf("Marshal = %x", data)
	}
}

func TestStructLevelEndianIgnoredOnBitFields(t *testing.T) {
	type P struct {
		_     struct{} `deku:"endian=little"`
		High  uint8    `deku:"bits=4"`
		Low   uint8    `deku:"bits=4"`
		Value uint16
	}
	// 继承到 bits 字段：忽略、不报错；位域仍然 MSB-first。
	if err := Validate(P{}); err != nil {
		t.Fatalf("Validate rejected a struct-level endian next to bit fields: %v", err)
	}
	data, err := Marshal(P{High: 0xA, Low: 0x5, Value: 0x0102})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte{0xA5, 0x02, 0x01}) {
		t.Fatalf("Marshal = %x, want a5 0201", data)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.High != 0xA || got.Low != 0x5 || got.Value != 0x0102 {
		t.Errorf("decoded %+v", got)
	}
}

func TestFieldLevelBitsAndEndianIsConfigErrorEvenWithStructLevelEndian(t *testing.T) {
	type P struct {
		_ struct{} `deku:"endian=little"`
		V uint8    `deku:"bits=4,endian=big"`
	}
	err := Validate(P{})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("Validate error = %v, want *ConfigError", err)
	}
	if !strings.Contains(ce.Msg, "byte order") {
		t.Errorf("ConfigError.Msg = %q, want it to mention the byte order conflict", ce.Msg)
	}
	if ce.Field != "V" {
		t.Errorf("ConfigError.Field = %q, want %q", ce.Field, "V")
	}
	if _, err := Marshal(P{}); !errors.As(err, &ce) {
		t.Errorf("Marshal error = %v, want *ConfigError", err)
	}
}

func TestWithEndianIsTheDefaultBehindStructAndFieldTags(t *testing.T) {
	type little struct {
		_ struct{} `deku:"endian=little"`
		A uint16
		B uint16 `deku:"endian=big"`
	}
	type plain struct {
		A uint16
		B uint16 `deku:"endian=big"`
	}

	// 没有任何声明：WithEndian 决定；字段级显式值仍然优先。
	data, err := Marshal(plain{A: 0x0102, B: 0x0304}, WithEndian(LittleEndian))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte{0x02, 0x01, 0x03, 0x04}) {
		t.Fatalf("WithEndian(little) + explicit big: Marshal = %x", data)
	}
	// 结构体级 tag 优先于 WithEndian。
	data, err = Marshal(little{A: 0x0102, B: 0x0304}, WithEndian(BigEndian))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte{0x02, 0x01, 0x03, 0x04}) {
		t.Fatalf("struct-level little + WithEndian(big): Marshal = %x", data)
	}
	// 默认（不传 Option）仍然是大端。
	data, err = Marshal(plain{A: 0x0102})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data[:2], []byte{0x01, 0x02}) {
		t.Fatalf("default endian must be big, got %x", data[:2])
	}
	// 解码侧对称。
	var got plain
	if _, err := Unmarshal([]byte{0x02, 0x01, 0x03, 0x04}, &got, WithEndian(LittleEndian)); err != nil {
		t.Fatal(err)
	}
	if got.A != 0x0102 || got.B != 0x0304 {
		t.Errorf("decoded %+v", got)
	}
	if _, err := Unmarshal([]byte{0x02, 0x01, 0x03, 0x04}, &got); err != nil {
		t.Fatal(err)
	}
	if got.A != 0x0201 {
		t.Errorf("default endian must be big, decoded A = %#x", got.A)
	}

	// Option 非法取值在编码与解码两侧都报错。
	if _, err := Marshal(plain{}, WithEndian(ByteOrder(9))); err == nil {
		t.Error("Marshal accepted an invalid WithEndian, want error")
	}
	if _, err := Unmarshal(nil, &got, WithEndian(ByteOrder(9))); err == nil {
		t.Error("Unmarshal accepted an invalid WithEndian, want error")
	}
}

func TestNestedStructUsesItsOwnStructLevelEndian(t *testing.T) {
	type inner struct {
		_ struct{} `deku:"endian=little"`
		V uint16
	}
	type outer struct {
		_     struct{} `deku:"endian=big"`
		Inner inner
		W     uint16
	}
	data, err := Marshal(outer{Inner: inner{V: 0x0102}, W: 0x0304})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte{0x02, 0x01, 0x03, 0x04}) {
		t.Fatalf("Marshal = %x, want 0201 0304 (inner little, outer big)", data)
	}
}

func TestStructLevelCarrierRejectsAnythingButEndian(t *testing.T) {
	type unknown struct {
		_ struct{} `deku:"endian=little,bits=4"`
	}
	err := Validate(unknown{})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("Validate error = %v, want *ConfigError", err)
	}
	if !strings.Contains(ce.Msg, "unknown struct-level option") || ce.Field != "_" {
		t.Errorf("ConfigError = %+v, want it to name the unknown struct-level option", ce)
	}

	type badValue struct {
		_ struct{} `deku:"endian=middle"`
	}
	if err := Validate(badValue{}); err == nil || !strings.Contains(err.Error(), "invalid endian") {
		t.Errorf("Validate error = %v, want invalid endian", err)
	}

	type duplicated struct {
		_ struct{} `deku:"endian=little"`
		_ struct{} `deku:"endian=big"`
	}
	if err := Validate(duplicated{}); err == nil || !strings.Contains(err.Error(), "more than once") {
		t.Errorf("Validate error = %v, want a duplicate declaration error", err)
	}

	// 普通的空白字段（没有标签）不受影响，也不占字节。
	type blank struct {
		_ [0]byte
		A uint8
	}
	data, err := Marshal(blank{A: 7})
	if err != nil || !bytes.Equal(data, []byte{7}) {
		t.Errorf("Marshal = %x, %v; want 07, <nil>", data, err)
	}
}

// ---------------------------------------------------------------------------
// C3：float32 / float64
// ---------------------------------------------------------------------------

func TestFloat32AndFloat64RoundTrip(t *testing.T) {
	type P struct {
		A float32
		B float64 `deku:"endian=little"`
		C float32 `deku:"endian=little"`
	}
	original := P{A: 1.5, B: -2.25, C: math.MaxFloat32}
	data, err := Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var want []byte
	want = binary.BigEndian.AppendUint32(want, math.Float32bits(1.5))
	want = binary.LittleEndian.AppendUint64(want, math.Float64bits(-2.25))
	want = binary.LittleEndian.AppendUint32(want, math.Float32bits(math.MaxFloat32))
	if !bytes.Equal(data, want) {
		t.Fatalf("Marshal = %x, want %x", data, want)
	}
	var got P
	if n, err := Unmarshal(data, &got); err != nil || n != len(data) {
		t.Fatalf("Unmarshal: n=%d err=%v", n, err)
	}
	if got != original {
		t.Fatalf("decoded %+v, want %+v", got, original)
	}
}

func TestFloatBitsIsConfigError(t *testing.T) {
	type P struct {
		V float32 `deku:"bits=4"`
	}
	err := Validate(P{})
	var ce *ConfigError
	if !errors.As(err, &ce) || !strings.Contains(ce.Msg, "only supported for integer and boolean") {
		t.Fatalf("Validate error = %v, want a ConfigError about bits= on floats", err)
	}
}

// ---------------------------------------------------------------------------
// Validate / MarshalAppend / Option
// ---------------------------------------------------------------------------

func TestValidateBuildsThePlanWithoutEncoding(t *testing.T) {
	type good struct {
		A uint8  `deku:"bits=4"`
		B []byte `deku:"bytes=2"`
	}
	if err := Validate(good{}); err != nil {
		t.Errorf("Validate(good{}) = %v, want nil", err)
	}
	if err := Validate(&good{}); err != nil {
		t.Errorf("Validate(&good{}) = %v, want nil", err)
	}

	type badNested struct {
		Inner struct {
			V uint8 `deku:"bits=0"`
		}
	}
	err := Validate(badNested{})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("Validate error = %v, want *ConfigError", err)
	}
	if ce.Type != reflect.TypeOf(badNested{}.Inner) {
		t.Errorf("ConfigError.Type = %v, want the nested struct type", ce.Type)
	}

	// 计划缓存：Validate 之后编码直接命中缓存。
	misses := cacheMisses.Load()
	if err := Validate(good{}); err != nil || cacheMisses.Load() != misses {
		t.Errorf("Validate must reuse the cached plan: err=%v misses=%d→%d", err, misses, cacheMisses.Load())
	}

	for _, v := range []any{42, nil, (*good)(nil)} {
		if err := Validate(v); err == nil {
			t.Errorf("Validate(%v) succeeded, want error", v)
		}
	}
}

func TestMarshalAppendAppendsInPlace(t *testing.T) {
	pkt := streamPacket{Magic: 0x1234, Version: 1, Type: 2, Length: 16}
	dst := make([]byte, 3, 64)
	copy(dst, "abc")

	out, err := MarshalAppend(dst, pkt)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 3+len(streamFrame) {
		t.Fatalf("len = %d, want %d", len(out), 3+len(streamFrame))
	}
	if !bytes.Equal(out, append([]byte("abc"), streamFrame...)) {
		t.Fatalf("out = %x", out)
	}
	if &out[0] != &dst[0] {
		t.Error("MarshalAppend reallocated although dst had enough capacity")
	}
	// 追加两帧。
	out2, err := MarshalAppend(out, &pkt)
	if err != nil || len(out2) != 3+2*len(streamFrame) {
		t.Fatalf("second append: len=%d err=%v", len(out2), err)
	}

	// 出错时返回的切片与 dst 相同。
	// 余量足够时不分配（传指针：按值传给 any 形参本身会把值装箱，那是调用方的开销）。
	allocs := testing.AllocsPerRun(100, func() {
		_, _ = MarshalAppend(dst[:3], &pkt)
	})
	if allocs != 0 {
		t.Errorf("MarshalAppend allocated %.0f times per run with enough capacity, want 0", allocs)
	}
}

func TestMarshalAppendLeavesDstUntouchedOnError(t *testing.T) {
	dst := []byte{9, 9}
	out, err := MarshalAppend(dst, streamPacket{Magic: 0xFFFF, Version: 16, Type: 0, Length: 0})
	if err == nil {
		t.Fatal("MarshalAppend accepted a 4 bit field holding 16, want error")
	}
	if !bytes.Equal(out, []byte{9, 9}) {
		t.Errorf("out = %x on error, want the original dst", out)
	}
	if len(dst) != 2 || !bytes.Equal(dst, []byte{9, 9}) {
		t.Errorf("dst = %x on error, want it unchanged", dst)
	}
}

func TestOptionsArePerCall(t *testing.T) {
	type P struct {
		Count uint8
		Items []uint16 `deku:"count=Count"`
	}
	data, err := Marshal(P{Count: 3, Items: []uint16{1, 2, 3}})
	if err != nil {
		t.Fatal(err)
	}
	var p P
	if _, err := Unmarshal(data, &p, WithMaxElements(2)); !errors.Is(err, ErrTooManyElements) {
		t.Errorf("WithMaxElements(2): error = %v, want ErrTooManyElements", err)
	}
	if _, err := Unmarshal(data, &p); err != nil {
		t.Errorf("default limits rejected 3 elements: %v", err)
	}
	if _, err := Unmarshal(data, &p, WithMaxElements(2), WithMaxElements(4)); err != nil {
		t.Errorf("the last WithMaxElements must win: %v", err)
	}

	type outer struct {
		Inner struct{ V uint8 }
	}
	type deeper struct {
		A outer
	}
	nested, _ := Marshal(outer{})
	deep, _ := Marshal(deeper{})
	// MaxDepth 是允许的嵌套层数：1 层在 WithMaxDepth(1) 之内，2 层超限。
	if _, err := Unmarshal(nested, new(outer), WithMaxDepth(1)); err != nil {
		t.Errorf("WithMaxDepth(1) rejected one level of nesting: %v", err)
	}
	if _, err := Unmarshal(deep, new(deeper), WithMaxDepth(1)); !errors.Is(err, ErrTooDeep) {
		t.Errorf("WithMaxDepth(1): error = %v, want ErrTooDeep for two levels", err)
	}
	if _, err := Marshal(deeper{}, WithMaxDepth(1)); !errors.Is(err, ErrTooDeep) {
		t.Errorf("WithMaxDepth(1) on encode: error = %v, want ErrTooDeep", err)
	}
	if _, err := Unmarshal(deep, new(deeper)); err != nil {
		t.Errorf("default depth rejected two levels: %v", err)
	}

	for name, opt := range map[string]Option{
		"WithMaxElements": WithMaxElements(0), "WithMaxDepth": WithMaxDepth(-1),
		"WithMaxFrameBytes": WithMaxFrameBytes(0), "WithBufioSize": WithBufioSize(0),
	} {
		err := Validate(outer{})
		_ = err
		if _, err := Marshal(outer{}, opt); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: Marshal error = %v, want an error naming the option", name, err)
		}
		if _, err := Unmarshal(nested, new(outer), opt); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: Unmarshal error = %v, want an error naming the option", name, err)
		}
	}
}

func TestWithDisallowTrailing(t *testing.T) {
	data := append(append([]byte{}, streamFrame...), 0xEE)
	var pkt streamPacket
	if n, err := Unmarshal(data, &pkt); err != nil || n != len(streamFrame) {
		t.Errorf("default: n=%d err=%v, want %d, <nil>", n, err, len(streamFrame))
	}
	if _, err := Unmarshal(data, &pkt, WithDisallowTrailing()); !errors.Is(err, ErrTrailingBytes) {
		t.Errorf("WithDisallowTrailing: error = %v, want ErrTrailingBytes", err)
	}
	if _, err := Unmarshal(streamFrame, &pkt, WithDisallowTrailing()); err != nil {
		t.Errorf("WithDisallowTrailing without trailing bytes: %v", err)
	}
}

func TestSetLimitsIsTheDefaultBehindOptions(t *testing.T) {
	old := GetLimits()
	defer SetLimits(old)

	type P struct {
		Count uint8
		Items []uint16 `deku:"count=Count"`
	}
	data, _ := Marshal(P{Count: 3, Items: []uint16{1, 2, 3}})
	var p P

	SetLimits(Limits{MaxCollectionLen: 2})
	if _, err := Unmarshal(data, &p); !errors.Is(err, ErrTooManyElements) {
		t.Errorf("global limit 2: error = %v, want ErrTooManyElements", err)
	}
	if _, err := Unmarshal(data, &p, WithMaxElements(8)); err != nil {
		t.Errorf("WithMaxElements(8) must override the global limit: %v", err)
	}
	SetLimits(old)
	if _, err := Unmarshal(data, &p); err != nil {
		t.Errorf("restored global limit: %v", err)
	}
}

// ---------------------------------------------------------------------------
// 内核细节：字节数组整块读写、自定义类型切片、计划缓存的并发
// ---------------------------------------------------------------------------

type myByte uint8

func TestByteArraysAreCopiedInBulk(t *testing.T) {
	type P struct {
		Data  [4]byte
		Small [2]myByte
		Empty [0]byte
		After uint8
	}
	original := P{Data: [4]byte{1, 2, 3, 4}, Small: [2]myByte{5, 6}, After: 7}
	data, err := Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte{1, 2, 3, 4, 5, 6, 7}) {
		t.Fatalf("Marshal = %x", data)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got != original {
		t.Fatalf("decoded %+v, want %+v", got, original)
	}
	// 按值编码（不可寻址）走同一条字节路径。
	data2, err := Marshal(original)
	if err != nil || !bytes.Equal(data2, data) {
		t.Fatalf("Marshal by value = %x, %v", data2, err)
	}

	// 截断：不发明输入里没有的字节。
	var short P
	if _, err := Unmarshal([]byte{1, 2, 3}, &short); err == nil {
		t.Fatal("Unmarshal succeeded on a truncated array, want error")
	}
	if short.Data != [4]byte{1, 2, 3, 0} {
		t.Errorf("partially decoded array = %v", short.Data)
	}
}

// TestSliceOfCustomTypeUsesThePlainStructLayout 固定一条 ① 的既有行为：
// 自定义序列化类型的切片按普通结构体布局逐元素编解码（① 的编码侧本来就是这样），
// 不要求 bytes=N。解码侧 ① 会把剩余字节全部交给第一个元素，② 改为与编码侧对称。
func TestSliceOfCustomTypeUsesThePlainStructLayout(t *testing.T) {
	type P struct {
		Count  uint8
		Values []d7Custom `deku:"count=Count"`
		After  uint8
	}
	original := P{Count: 2, Values: []d7Custom{{Value: 0x0102}, {Value: 0x0304}}, After: 9}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	// d7Custom 的字段按普通结构体编码：uint16 默认大端，每个元素 2 字节。
	if !bytes.Equal(data, []byte{2, 0x01, 0x02, 0x03, 0x04, 9}) {
		t.Fatalf("Marshal = %x", data)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if !reflect.DeepEqual(got, original) {
		t.Fatalf("decoded %+v, want %+v", got, original)
	}
}

type kernelProbe struct {
	A uint16 `deku:"endian=big"`
	B uint8  `deku:"bits=4"`
	C uint8  `deku:"bits=4"`
}

func TestPlanCacheIsConcurrencySafeUnderMixedTypes(t *testing.T) {
	// 故意不用 cachePacket：cache_test.go 的命中/未命中计数用例依赖“该类型此前没有被解析过”。
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				var err error
				var n int
				switch g % 3 {
				case 0:
					_, err = Marshal(kernelProbe{})
				case 1:
					n, err = Unmarshal(streamFrame, new(streamPacket))
				default:
					err = Validate(smallPacket)
				}
				if err != nil || n != 0 && n != len(streamFrame) {
					t.Errorf("g=%d: n=%d err=%v", g, n, err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	// 单条目缓存与 sync.Map 对同一类型给出同一个计划。
	p1, _ := lookupTypeInfo(reflect.TypeOf(kernelProbe{}))
	p2, _ := lookupTypeInfo(reflect.TypeOf(kernelProbe{}))
	if p1 != p2 || p1.typ != reflect.TypeOf(kernelProbe{}) {
		t.Errorf("lookupTypeInfo returned different plans: %p != %p", p1, p2)
	}
}

func TestUnmarshalBitsReportsBitExactConsumption(t *testing.T) {
	type P struct {
		Half uint8 `deku:"bits=4"`
		Bit  bool  `deku:"bits=1"`
	}
	var p P
	bits, err := UnmarshalBits([]byte{0xF0}, &p)
	if err != nil {
		t.Fatal(err)
	}
	if bits != 5 || p.Half != 0xF || p.Bit {
		t.Errorf("bits=%d p=%+v", bits, p)
	}
}

func TestBitsOnCompositeFieldsIsConfigError(t *testing.T) {
	// 位域只属于整数/布尔字段：数组、切片、字符串上写 bits= 是配置错误（① 的规则）。
	for _, typ := range []reflect.Type{reflect.TypeOf([2]uint8{}), reflect.TypeOf([]uint8{}), reflect.TypeOf("")} {
		sf := reflect.StructField{Name: "V", Type: typ, Tag: reflect.StructTag(`deku:"bits=4"`)}
		err := Validate(reflect.New(reflect.StructOf([]reflect.StructField{sf})).Elem().Interface())
		var ce *ConfigError
		if !errors.As(err, &ce) || !strings.Contains(ce.Msg, "only supported for integer and boolean") {
			t.Errorf("%s with bits=4: error = %v, want a ConfigError", typ, err)
		}
	}
}

func TestLastSliceWithoutLengthReadsTheRestOfTheStream(t *testing.T) {
	type tail struct {
		Kind uint8
		Rest []byte
	}
	// 无界流上没有长度声明的 []byte 不能靠 EOF 界定帧边界，必须报错（R1）。
	d := NewDecoder(bytes.NewReader([]byte{1, 2, 3, 4}))
	var got tail
	if err := d.Decode(&got); err == nil || !strings.Contains(err.Error(), "unbounded stream") {
		t.Fatalf("Decode on unbounded stream = %v, want unbounded stream error", err)
	}

	// 帧模式下“剩余全部”就是帧体的剩余，两帧粘连能正确切分。
	stream := []byte{3, 9, 0xAA, 0xBB, 2, 7, 0xCC}
	d = NewDecoder(bytes.NewReader(stream))
	if err := d.DecodeFrame(&got, FramePrefix{Size: 1}); err != nil {
		t.Fatal(err)
	}
	if got.Kind != 9 || !bytes.Equal(got.Rest, []byte{0xAA, 0xBB}) {
		t.Fatalf("frame 1 decode = %+v", got)
	}
	if err := d.DecodeFrame(&got, FramePrefix{Size: 1}); err != nil {
		t.Fatal(err)
	}
	if got.Kind != 7 || !bytes.Equal(got.Rest, []byte{0xCC}) {
		t.Fatalf("frame 2 decode = %+v", got)
	}
	if err := d.DecodeFrame(new(tail), FramePrefix{Size: 1}); err != io.EOF {
		t.Errorf("DecodeFrame at stream end = %v, want io.EOF", err)
	}

	// 无界流上没有长度声明的非字节切片同样报错。
	type words struct {
		Kind  uint8
		Words []uint16
	}
	d = NewDecoder(bytes.NewReader([]byte{1, 2, 3, 4}))
	var w words
	err := d.Decode(&w)
	if err == nil || !strings.Contains(err.Error(), "unbounded stream") {
		t.Errorf("Decode error = %v, want an error about the unbounded stream", err)
	}
}

func TestFixedBytesFieldsAreCheckedBeforeAllocation(t *testing.T) {
	type P struct {
		Name string `deku:"bytes=900000"`
		Blob []byte `deku:"bytes=900000"`
	}
	var p P
	_, err := Unmarshal([]byte{1}, &p)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("error = %v, want io.ErrUnexpectedEOF", err)
	}
	best := kernelAllocDelta(3, func() { _, _ = Unmarshal([]byte{1}, &p) })
	if best >= 1<<20 {
		t.Errorf("allocated %d bytes for a 1 byte input, want < 1MB", best)
	}
	t.Logf("allocated %d bytes before the error", best)
}

func TestTopLevelCustomTypeConsumesTheWholeFrame(t *testing.T) {
	original := CustomField{Value: 0x1234}
	data, err := Marshal(&original)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte{0x12, 0x34}) {
		t.Fatalf("Marshal = %x", data)
	}
	var got CustomField
	if n, err := Unmarshal(data, &got); err != nil || n != 2 || got.Value != 0x1234 {
		t.Fatalf("Unmarshal: n=%d err=%v got=%+v", n, err, got)
	}

	var buf bytes.Buffer
	if err := NewEncoder(&buf).Encode(&original); err != nil {
		t.Fatal(err)
	}
	// 无界流上顶层自定义类型没有帧边界，必须报错（R1）。
	var decoded CustomField
	if err := NewDecoder(&buf).Decode(&decoded); err == nil || !strings.Contains(err.Error(), "unbounded stream") {
		t.Fatalf("Decode on unbounded stream = %v, want unbounded stream error", err)
	}

	// 顶层自定义类型 + 长度前缀帧：帧体就是交给 UnmarshalBinary 的全部字节。
	stream := []byte{2, 0xAB, 0xCD, 0xFF}
	d := NewDecoder(bytes.NewReader(stream))
	if err := d.DecodeFrame(&decoded, FramePrefix{Size: 1}); err != nil || decoded.Value != 0xABCD {
		t.Fatalf("DecodeFrame: %+v, %v", decoded, err)
	}
	if off := d.Offset(); off != 3 {
		t.Errorf("Offset() = %d, want 3", off)
	}
}

func TestPlanMinSizeHintIsExactForFixedLayouts(t *testing.T) {
	typ := reflect.TypeOf(LargePacket{})
	info, err := lookupTypeInfo(typ)
	if err != nil {
		t.Fatal(err)
	}
	if !info.fixed || info.minBytes != 2+1+1+4+4+2+2+2+1+128 {
		t.Errorf("LargePacket plan: fixed=%v minBytes=%d", info.fixed, info.minBytes)
	}
	allocs := testing.AllocsPerRun(100, func() { _, _ = Marshal(&largePacket) })
	if allocs != 1 {
		t.Errorf("Marshal(&largePacket) allocated %.0f times, want 1 (the output buffer)", allocs)
	}
}

func TestErrorPathsCarryOpAndPath(t *testing.T) {
	// 一个把编码侧的错误路径都走一遍的用例：路径、Op 与底层哨兵都要能取到。
	type inner struct {
		V uint8 `deku:"bits=4"`
	}
	type P struct {
		Count uint8
		List  []inner `deku:"count=Count"`
	}
	_, err := Marshal(P{Count: 1, List: []inner{{V: 16}}})
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Op != OpEncode || fe.Path != "List[0].V" || !errors.Is(err, ErrValueOutOfRange) {
		t.Fatalf("encode error = %v, want FieldError{encode, List[0].V, ErrValueOutOfRange}", err)
	}
	_, err = Marshal(P{Count: 1, List: nil})
	if !errors.Is(err, ErrSliceNil) || !errors.As(err, &fe) || fe.Path != "List" {
		t.Fatalf("nil slice error = %v", err)
	}
	_, err = Marshal(P{Count: 2, List: []inner{{V: 1}}})
	if !errors.Is(err, ErrCountMismatch) || !errors.As(err, &fe) || fe.Path != "List" || fe.Op != OpEncode {
		t.Fatalf("count mismatch error = %v", err)
	}
	// 解码侧：定长字节数组截断，Op 是 decode，期望/实际长度分别是声明长度与可用字节。
	type arr struct {
		Data [2]uint8
	}
	var a arr
	_, err = Unmarshal([]byte{7}, &a)
	if !errors.As(err, &fe) || fe.Op != OpDecode || fe.Path != "Data" || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("decode error = %v, want FieldError{decode, Data, io.ErrUnexpectedEOF}", err)
	}
	if fe.Expect != 2 || fe.Got != 1 {
		t.Errorf("FieldError expect/got = %d/%d, want 2/1", fe.Expect, fe.Got)
	}
	// 元素不是字节的切片：count 与数据不符时在分配之前报错，路径指向字段。
	type ws struct {
		Count uint8
		Words []int8 `deku:"count=Count,endian=little"`
	}
	var w ws
	_, err = Unmarshal([]byte{2, 1}, &w)
	if !errors.As(err, &fe) || fe.Op != OpDecode || fe.Path != "Words" || !errors.Is(err, io.ErrUnexpectedEOF) || !errors.Is(err, ErrCountMismatch) {
		t.Fatalf("decode error = %v, want FieldError{decode, Words, ErrCountMismatch + io.ErrUnexpectedEOF}", err)
	}
}

func TestR3_LastExcludesSkippedTrailingFields(t *testing.T) {
	// R3.1: 末尾只有 skip 字段时，其前面的 []byte 就是最后一个非 skip 字段，不应误报 C1。
	type withSkippedTailSlice struct {
		Data    []byte
		Skipped uint8 `deku:"skip=true"`
	}
	if err := Validate(&withSkippedTailSlice{}); err != nil {
		t.Fatalf("Validate with skipped trailing field = %v, want nil", err)
	}
	orig := withSkippedTailSlice{Data: []byte{1, 2, 3}, Skipped: 99}
	raw, err := Marshal(&orig)
	if err != nil {
		t.Fatalf("Marshal = %v", err)
	}
	var got withSkippedTailSlice
	if _, err := Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal = %v", err)
	}
	if !bytes.Equal(got.Data, []byte{1, 2, 3}) || got.Skipped != 0 {
		t.Fatalf("got = %+v, want Data=[1 2 3] Skipped=0", got)
	}

	// R3.2: 末尾只有 skip 字段时，其前面的自定义类型字段不应误报 D17。
	type withSkippedTailCustom struct {
		Body    CustomField
		Skipped uint8 `deku:"skip=true"`
	}
	if err := Validate(&withSkippedTailCustom{}); err != nil {
		t.Fatalf("Validate custom with skipped trailing field = %v, want nil", err)
	}
	origC := withSkippedTailCustom{Body: CustomField{Value: 0x1234}, Skipped: 7}
	rawC, err := Marshal(&origC)
	if err != nil {
		t.Fatalf("Marshal custom = %v", err)
	}
	var gotC withSkippedTailCustom
	if _, err := Unmarshal(rawC, &gotC); err != nil {
		t.Fatalf("Unmarshal custom = %v", err)
	}
	if gotC.Body.Value != 0x1234 || gotC.Skipped != 0 {
		t.Fatalf("gotC = %+v, want Body=0x1234 Skipped=0", gotC)
	}
}

func TestR4_FrameAndTrailingErrorsAreFieldErrors(t *testing.T) {
	type oneByte struct{ V uint8 }
	var fe *FieldError

	// 1. DecodeFrame: ErrFrameTooLarge
	d := NewDecoder(bytes.NewReader([]byte{10, 1, 2, 3}))
	err := d.DecodeFrame(&oneByte{}, FramePrefix{Size: 1, MaxBody: 4})
	if !errors.Is(err, ErrFrameTooLarge) || !errors.As(err, &fe) || fe.Op != OpDecode {
		t.Fatalf("ErrFrameTooLarge = %v, want *FieldError wrapping ErrFrameTooLarge", err)
	}

	// 2. DecodeFrame: 前缀截断
	d = NewDecoder(bytes.NewReader([]byte{0x00}))
	err = d.DecodeFrame(&oneByte{}, FramePrefix{Size: 2})
	if !errors.Is(err, io.ErrUnexpectedEOF) || !errors.As(err, &fe) || fe.Op != OpDecode {
		t.Fatalf("prefix truncated = %v, want *FieldError wrapping io.ErrUnexpectedEOF", err)
	}

	// 3. DecodeFrame: 帧体截断（skip 剩余字节时）
	d = NewDecoder(bytes.NewReader([]byte{4, 0xAA, 0xBB}))
	err = d.DecodeFrame(&oneByte{}, FramePrefix{Size: 1})
	if !errors.Is(err, io.ErrUnexpectedEOF) || !errors.As(err, &fe) || fe.Op != OpDecode {
		t.Fatalf("frame body truncated = %v, want *FieldError wrapping io.ErrUnexpectedEOF", err)
	}

	// 4. DecodeFrame: WithDisallowTrailing
	d = NewDecoder(bytes.NewReader([]byte{2, 0xAA, 0xBB}), WithDisallowTrailing())
	err = d.DecodeFrame(&oneByte{}, FramePrefix{Size: 1})
	if !errors.Is(err, ErrTrailingBytes) || !errors.As(err, &fe) || fe.Op != OpDecode {
		t.Fatalf("frame trailing = %v, want *FieldError wrapping ErrTrailingBytes", err)
	}

	// 5. Unmarshal: WithDisallowTrailing
	_, err = Unmarshal([]byte{0xAA, 0xBB}, &oneByte{}, WithDisallowTrailing())
	if !errors.Is(err, ErrTrailingBytes) || !errors.As(err, &fe) || fe.Op != OpDecode {
		t.Fatalf("unmarshal trailing = %v, want *FieldError wrapping ErrTrailingBytes", err)
	}
}

func TestR6_EncodeLengthMismatchSentinel(t *testing.T) {
	type fixedBytes struct {
		B []byte `deku:"bytes=4"`
	}
	_, err := Marshal(&fixedBytes{B: []byte{1, 2}})
	if !errors.Is(err, ErrLengthMismatch) {
		t.Fatalf("fixed []byte error = %v, want ErrLengthMismatch", err)
	}

	type fixedStr struct {
		S string `deku:"bytes=3"`
	}
	_, err = Marshal(&fixedStr{S: "abcd"})
	if !errors.Is(err, ErrLengthMismatch) {
		t.Fatalf("fixed string error = %v, want ErrLengthMismatch", err)
	}
}

func TestR1_ValidateForStreamRejectsUnboundedTailFields(t *testing.T) {
	// 1. 末尾无长度声明的 []byte：ValidateDefault 通过，ValidateStream 报 ConfigError。
	type tailBytes struct {
		Kind uint8
		Rest []byte
	}
	if err := ValidateFor(&tailBytes{}, ValidateDefault); err != nil {
		t.Fatalf("ValidateDefault(tailBytes) = %v, want nil", err)
	}
	var ce *ConfigError
	if err := ValidateFor(&tailBytes{}, ValidateStream); !errors.As(err, &ce) || ce.Field != "Rest" {
		t.Fatalf("ValidateStream(tailBytes) = %v, want *ConfigError on Rest", err)
	}

	// 2. 末尾无 bytes= 的自定义类型：ValidateDefault 通过，ValidateStream 报 ConfigError。
	type tailCustom struct {
		Kind uint8
		Body CustomField
	}
	if err := ValidateFor(&tailCustom{}, ValidateDefault); err != nil {
		t.Fatalf("ValidateDefault(tailCustom) = %v, want nil", err)
	}
	if err := ValidateFor(&tailCustom{}, ValidateStream); !errors.As(err, &ce) || ce.Field != "Body" {
		t.Fatalf("ValidateStream(tailCustom) = %v, want *ConfigError on Body", err)
	}

	// 3. 顶层自定义类型：ValidateStream 报 ConfigError。
	if err := ValidateFor(&CustomField{}, ValidateStream); !errors.As(err, &ce) {
		t.Fatalf("ValidateStream(CustomField) = %v, want *ConfigError", err)
	}

	// 4. 带 count= / bytes= 的结构体：ValidateStream 通过。
	type bounded struct {
		Len  uint8
		Data []byte      `deku:"count=Len"`
		Body CustomField `deku:"bytes=2"`
	}
	if err := ValidateFor(&bounded{}, ValidateStream); err != nil {
		t.Fatalf("ValidateStream(bounded) = %v, want nil", err)
	}
}
