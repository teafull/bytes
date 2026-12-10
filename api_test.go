package bytes

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// 位流读写器的公开 API
// ---------------------------------------------------------------------------

func TestBitStreamWriterPublicAPI(t *testing.T) {
	bw := NewBitStreamWriter()
	if err := bw.WriteBits(4, 0xA); err != nil {
		t.Fatalf("WriteBits failed: %v", err)
	}
	if err := bw.WriteBits(4, 0xB); err != nil {
		t.Fatalf("WriteBits failed: %v", err)
	}
	if err := bw.WriteByte(0x12); err != nil {
		t.Fatalf("WriteByte failed: %v", err)
	}
	if _, err := bw.WriteBytes([]byte{0x34, 0x56}); err != nil {
		t.Fatalf("WriteBytes failed: %v", err)
	}
	if err := bw.Align(); err != nil {
		t.Fatalf("Align failed: %v", err)
	}
	want := []byte{0xAB, 0x12, 0x34, 0x56}
	if !bytes.Equal(bw.Bytes(), want) {
		t.Fatalf("Bytes() = %x, want %x", bw.Bytes(), want)
	}

	bw.Reset()
	if len(bw.Bytes()) != 0 {
		t.Errorf("after Reset the buffer is %x, want empty", bw.Bytes())
	}
}

func TestBitStreamWriterRejectsOverflow(t *testing.T) {
	bw := NewBitStreamWriter()
	if err := bw.WriteBits(4, 0x1F); err == nil {
		t.Fatalf("WriteBits accepted 0x1F in 4 bits, want error")
	}
	if err := bw.WriteBits(65, 1); err == nil {
		t.Fatalf("WriteBits accepted 65 bits, want error")
	}
}

func TestBitStreamReaderPublicAPI(t *testing.T) {
	br := NewBitStreamReader([]byte{0xAB, 0x12, 0x34})
	v, err := br.ReadBits(4)
	if err != nil {
		t.Fatalf("ReadBits failed: %v", err)
	}
	if v != 0xA {
		t.Errorf("ReadBits = %#x, want 0xa", v)
	}
	// ReadByte 会先对齐到字节边界，当前字节剩余的位被丢弃
	b, err := br.ReadByte()
	if err != nil {
		t.Fatalf("ReadByte failed: %v", err)
	}
	if b != 0x12 {
		t.Errorf("ReadByte = %#x, want 0x12", b)
	}
	buf := make([]byte, 1)
	n, err := br.ReadBytes(buf)
	if err != nil {
		t.Fatalf("ReadBytes failed: %v", err)
	}
	if n != 1 || !bytes.Equal(buf, []byte{0x34}) {
		t.Errorf("ReadBytes = %d/%x, want 1/34", n, buf)
	}
	if br.Position() != 3 {
		t.Errorf("Position = %d, want 3", br.Position())
	}
	if err := br.SetPosition(1); err != nil {
		t.Fatalf("SetPosition failed: %v", err)
	}
	if br.Position() != 1 {
		t.Errorf("Position = %d, want 1", br.Position())
	}
	if err := br.SetPosition(-1); err == nil {
		t.Errorf("SetPosition(-1) succeeded, want error")
	}
	if err := br.SetPosition(99); err == nil {
		t.Errorf("SetPosition(99) succeeded, want error")
	}
}

func TestBinaryReaderWriterPublicAPI(t *testing.T) {
	bw := NewBitStreamWriter()
	writer := NewBinaryWriter(bw, LittleEndian)
	if err := writer.WriteUint16(0x1234); err != nil {
		t.Fatalf("WriteUint16 failed: %v", err)
	}
	if err := writer.WriteUint32(0x5678ABCD); err != nil {
		t.Fatalf("WriteUint32 failed: %v", err)
	}
	if err := writer.WriteUint64(0x1122334455667788); err != nil {
		t.Fatalf("WriteUint64 failed: %v", err)
	}
	if err := writer.WriteInt16(-2); err != nil {
		t.Fatalf("WriteInt16 failed: %v", err)
	}
	if err := writer.WriteInt32(-3); err != nil {
		t.Fatalf("WriteInt32 failed: %v", err)
	}
	if err := writer.WriteInt64(-4); err != nil {
		t.Fatalf("WriteInt64 failed: %v", err)
	}
	if err := writer.WriteByte(0x77); err != nil {
		t.Fatalf("WriteByte failed: %v", err)
	}
	if _, err := writer.WriteBytes([]byte{0x88}); err != nil {
		t.Fatalf("WriteBytes failed: %v", err)
	}
	data := writer.Bytes()
	if len(data) != 30 {
		t.Fatalf("encoded length = %d, want 30", len(data))
	}
	if !bytes.Equal(data[:2], []byte{0x34, 0x12}) {
		t.Errorf("little endian uint16 = %x, want 3412", data[:2])
	}
	writer.Reset()
	if len(writer.Bytes()) != 0 {
		t.Errorf("after Reset the buffer is %x, want empty", writer.Bytes())
	}

	br := NewBitStreamReader(data)
	reader := NewBinaryReader(br, LittleEndian)
	u16, err := reader.ReadUint16()
	if err != nil {
		t.Fatalf("ReadUint16 failed: %v", err)
	}
	if u16 != 0x1234 {
		t.Errorf("ReadUint16 = %#x, want 0x1234", u16)
	}
	u32, err := reader.ReadUint32()
	if err != nil {
		t.Fatalf("ReadUint32 failed: %v", err)
	}
	if u32 != 0x5678ABCD {
		t.Errorf("ReadUint32 = %#x, want 0x5678abcd", u32)
	}
	u64, err := reader.ReadUint64()
	if err != nil {
		t.Fatalf("ReadUint64 failed: %v", err)
	}
	if u64 != 0x1122334455667788 {
		t.Errorf("ReadUint64 = %#x, want 0x1122334455667788", u64)
	}
	i16, err := reader.ReadInt16()
	if err != nil {
		t.Fatalf("ReadInt16 failed: %v", err)
	}
	if i16 != -2 {
		t.Errorf("ReadInt16 = %d, want -2", i16)
	}
	i32, err := reader.ReadInt32()
	if err != nil {
		t.Fatalf("ReadInt32 failed: %v", err)
	}
	if i32 != -3 {
		t.Errorf("ReadInt32 = %d, want -3", i32)
	}
	i64, err := reader.ReadInt64()
	if err != nil {
		t.Fatalf("ReadInt64 failed: %v", err)
	}
	if i64 != -4 {
		t.Errorf("ReadInt64 = %d, want -4", i64)
	}
	rb, err := reader.ReadByte()
	if err != nil {
		t.Fatalf("ReadByte failed: %v", err)
	}
	if rb != 0x77 {
		t.Errorf("ReadByte = %#x, want 0x77", rb)
	}
	buf := make([]byte, 1)
	if _, err := reader.ReadBytes(buf); err != nil {
		t.Fatalf("ReadBytes failed: %v", err)
	}
	if buf[0] != 0x88 {
		t.Errorf("ReadBytes = %x, want 88", buf)
	}

	// SetBuffer 优先于底层缓冲
	reader.SetBuffer([]byte{0x99})
	rb, err = reader.ReadByte()
	if err != nil {
		t.Fatalf("ReadByte failed: %v", err)
	}
	if rb != 0x99 {
		t.Errorf("ReadByte = %#x, want 0x99", rb)
	}
	if reader.Position() != 1 {
		t.Errorf("Position = %d, want 1", reader.Position())
	}
}

// ---------------------------------------------------------------------------
// 条件表达式：比较运算
// ---------------------------------------------------------------------------

func TestCondComparisonOperators(t *testing.T) {
	type P struct {
		Kind  uint8
		Value uint8  `deku:"cond=Kind == 1"`
		Other uint8  `deku:"cond=Kind != 1"`
		Big   uint16 `deku:"cond=Kind > 0"`
		Small uint16 `deku:"cond=Kind <= 2"`
		Text  string `deku:"cond=Kind >= 1"`
	}
	original := P{Kind: 1, Value: 10, Other: 20, Big: 30, Small: 40, Text: "x"}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.Value != 10 || got.Other != 0 || got.Big != 30 || got.Small != 40 {
		t.Errorf("decoded %+v, want the conditional fields applied", got)
	}

	// Kind = 2 时 Value 不出现
	p2 := P{Kind: 2, Other: 20, Big: 30, Small: 40}
	data2, err := Marshal(p2)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got2 P
	if _, err := Unmarshal(data2, &got2); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got2.Value != 0 {
		t.Errorf("Value = %d, want 0 (the condition is false)", got2.Value)
	}
	if got2.Other != 20 {
		t.Errorf("Other = %d, want 20", got2.Other)
	}
}

func TestCondBoolField(t *testing.T) {
	type P struct {
		Flag   bool  `deku:"bits=1"`
		Rest   uint8 `deku:"bits=7"`
		Option uint8 `deku:"cond=Flag"`
	}
	original := P{Flag: true, Option: 42}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.Option != 42 {
		t.Errorf("Option = %d, want 42", got.Option)
	}
}

func TestCondInvalidLiteralIsConfigError(t *testing.T) {
	type P struct {
		Kind  uint8
		Value uint8 `deku:"cond=Kind == abc"`
	}
	_, err := Marshal(P{})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
}

// ---------------------------------------------------------------------------
// 计数表达式：四则运算
// ---------------------------------------------------------------------------

func TestCountExpressions(t *testing.T) {
	type P struct {
		Count uint8
		Plus  []uint8 `deku:"count=Count+1"`
		Times []uint8 `deku:"count=Count*2"`
		Minus []uint8 `deku:"count=Count-1"`
		Div   []uint8 `deku:"count=Count/2"`
	}
	original := P{
		Count: 2,
		Plus:  []uint8{1, 2, 3},
		Times: []uint8{1, 2, 3, 4},
		Minus: []uint8{1},
		Div:   []uint8{1},
	}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if len(got.Plus) != 3 || len(got.Times) != 4 || len(got.Minus) != 1 || len(got.Div) != 1 {
		t.Errorf("decoded %+v, want the expected slice lengths", got)
	}
}

func TestCountLiteralExpression(t *testing.T) {
	type P struct {
		Data []uint8 `deku:"count=3"`
		Flag uint8
	}
	original := P{Data: []uint8{1, 2, 3}, Flag: 9}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if len(got.Data) != 3 || got.Flag != 9 {
		t.Errorf("decoded %+v, want {Data:[1 2 3] Flag:9}", got)
	}
}

func TestCountDivisionByZeroIsRejected(t *testing.T) {
	type P struct {
		Count uint8
		Data  []uint8 `deku:"count=Count/0"`
	}
	var p P
	_, err := Unmarshal([]byte{0x02}, &p)
	if err == nil {
		t.Fatalf("Unmarshal accepted a division by zero, want error")
	}
}

// ---------------------------------------------------------------------------
// 数组、有符号整数、结构体切片、C 字符串
// ---------------------------------------------------------------------------

func TestArrayAndSignedIntegers(t *testing.T) {
	type P struct {
		Fixed  [4]uint16 `deku:"endian=big"`
		Signed int16
		Small  int8
	}
	original := P{Fixed: [4]uint16{1, 2, 3, 4}, Signed: -300, Small: -5}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got != original {
		t.Errorf("round trip mismatch:\n got: %+v\nwant: %+v", got, original)
	}
}

func TestSliceOfStructs(t *testing.T) {
	type Item struct {
		ID   uint16 `deku:"endian=big"`
		Name string `deku:"bytes=4"`
	}
	type P struct {
		Count uint8
		Items []Item `deku:"count=Count"`
	}
	original := P{
		Count: 2,
		Items: []Item{{ID: 1, Name: "abcd"}, {ID: 2, Name: "efgh"}},
	}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if len(got.Items) != 2 || got.Items[1].ID != 2 || got.Items[1].Name != "efgh" {
		t.Errorf("decoded %+v, want %+v", got, original)
	}

	// 元素出错时路径里应带上下标
	var bad P
	_, err = Unmarshal([]byte{0x02, 0x00}, &bad)
	if err == nil {
		t.Fatalf("Unmarshal accepted truncated items, want error")
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if !strings.Contains(fe.Path, "Items[") {
		t.Errorf("FieldError.Path = %q, want it to contain the element index", fe.Path)
	}
}

func TestCStringRoundTrip(t *testing.T) {
	// C 字符串必须位于结构体末尾（C1/D17）。
	type P struct {
		Flag uint8
		Name string
	}
	original := P{Flag: 3, Name: "hello"}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if !bytes.Equal(data, []byte{3, 'h', 'e', 'l', 'l', 'o', 0}) {
		t.Fatalf("Marshal = %x, want 0368656c6c6f00", data)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got != original {
		t.Errorf("round trip mismatch:\n got: %+v\nwant: %+v", got, original)
	}
}

// ---------------------------------------------------------------------------
// 错误信息
// ---------------------------------------------------------------------------

func TestFieldErrorMessage(t *testing.T) {
	fe := &FieldError{
		Op:         OpDecode,
		Path:       "Inner.Option",
		BitOffset:  32,
		ByteOffset: 4,
		Expect:     8,
		Got:        2,
		Err:        errors.New("unexpected EOF"),
	}
	msg := fe.Error()
	for _, want := range []string{"decode", "Inner.Option", "unexpected EOF", "want 8", "got 2", "byte offset 4", "bit 32"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error message %q does not contain %q", msg, want)
		}
	}
	if fe.Unwrap() == nil {
		t.Errorf("Unwrap returned nil")
	}
}

func TestConfigErrorMessage(t *testing.T) {
	ce := &ConfigError{
		Type:  reflect.TypeOf(cachePacket{}),
		Field: "Value",
		Msg:   "bits=0 is not allowed",
	}
	msg := ce.Error()
	for _, want := range []string{"invalid deku tag", "Value", "bits=0"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error message %q does not contain %q", msg, want)
		}
	}
}

func TestUnsupportedKindsAreRejected(t *testing.T) {
	type P struct {
		Ptr *uint8
	}
	_, err := Marshal(P{})
	if err == nil {
		t.Fatalf("Marshal accepted a pointer field, want error")
	}
	if !strings.Contains(err.Error(), "指针字段") {
		t.Errorf("error %v does not mention that pointer fields are unsupported", err)
	}
	if !strings.Contains(err.Error(), "v1.1") {
		t.Errorf("error %v does not mention the v1.1 plan", err)
	}
}

func TestMarshalRejectsNonStruct(t *testing.T) {
	if _, err := Marshal(42); err == nil {
		t.Fatalf("Marshal accepted a non struct, want error")
	}
	var nilPtr *cachePacket
	if _, err := Marshal(nilPtr); err == nil {
		t.Fatalf("Marshal accepted a nil pointer, want error")
	}
	var p uint8
	if _, err := Unmarshal([]byte{1}, &p); err == nil {
		t.Fatalf("Unmarshal accepted a non struct pointer, want error")
	}
	if _, err := Unmarshal([]byte{1}, nil); err == nil {
		t.Fatalf("Unmarshal accepted nil, want error")
	}
}

func TestNilSliceIsRejected(t *testing.T) {
	type P struct {
		Data []uint8
	}
	_, err := Marshal(P{Data: nil})
	if !errors.Is(err, ErrSliceNil) {
		t.Errorf("error %v does not match ErrSliceNil", err)
	}
}

func TestFieldErrorIsExtractableFromWrappedError(t *testing.T) {
	inner := &FieldError{Op: OpEncode, Path: "A", Expect: -1, Got: -1, Err: ErrCountMismatch}
	wrapped := fmt.Errorf("outer: %w", inner)
	var fe *FieldError
	if !errors.As(wrapped, &fe) {
		t.Fatalf("errors.As failed for %v", wrapped)
	}
	if fe.Path != "A" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "A")
	}
	if !errors.Is(wrapped, ErrCountMismatch) {
		t.Errorf("errors.Is failed for %v", wrapped)
	}
}

func TestCondOnIntAndBoolFields(t *testing.T) {
	type P struct {
		Count int
		Flag  bool
		A     uint8 `deku:"cond=Count > 0"`
		B     uint8 `deku:"cond=Flag == true"`
		C     uint8 `deku:"cond=Count != 0"`
		D     uint8 `deku:"cond=Flag != true"`
	}
	original := P{Count: 3, Flag: true, A: 1, B: 2, C: 3}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.A != 1 || got.B != 2 || got.C != 3 || got.D != 0 {
		t.Errorf("decoded %+v, want the conditional fields applied", got)
	}
}

func TestCondOnEmbeddedField(t *testing.T) {
	type Base struct {
		Kind uint8
	}
	type P struct {
		Base
		Option uint8 `deku:"cond=Kind == 1"`
	}
	original := P{Base: Base{Kind: 1}, Option: 9}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.Option != 9 || got.Kind != 1 {
		t.Errorf("decoded %+v, want {Kind:1 Option:9}", got)
	}
}

func TestArrayWithCountMismatch(t *testing.T) {
	type P struct {
		Count uint8
		Fixed [4]uint8 `deku:"count=Count"`
	}
	_, err := Marshal(P{Count: 2})
	if err == nil {
		t.Fatalf("Marshal accepted count=2 for a 4 element array, want error")
	}
	if !errors.Is(err, ErrCountMismatch) {
		t.Errorf("error %v does not match ErrCountMismatch", err)
	}

	var p P
	_, err = Unmarshal([]byte{0x02, 1, 2, 3, 4}, &p)
	if err == nil {
		t.Fatalf("Unmarshal accepted count=2 for a 4 element array, want error")
	}
}

func TestEmbeddedStructRoundTrip(t *testing.T) {
	type Base struct {
		Magic uint16 `deku:"endian=big"`
	}
	type P struct {
		Base
		Length uint16 `deku:"endian=big"`
	}
	original := P{Base: Base{Magic: 0x1234}, Length: 7}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.Magic != 0x1234 || got.Length != 7 {
		t.Errorf("decoded %+v, want {Magic:0x1234 Length:7}", got)
	}
}
