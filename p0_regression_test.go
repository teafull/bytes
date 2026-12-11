package deku

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// D1 截断输入必报错
// ---------------------------------------------------------------------------

func TestD1_TruncatedInputErrors(t *testing.T) {
	type P1 struct {
		Type uint8
		Data []byte `deku:"bytes=8"`
	}

	var p1 P1
	n, err := Unmarshal([]byte{0x01, 0x02, 0x03}, &p1)
	if err == nil {
		t.Fatalf("Unmarshal succeeded on truncated input, want error (n=%d, data=%v)", n, p1.Data)
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("error %v does not wrap io.ErrUnexpectedEOF", err)
	}
	if errors.Is(err, io.EOF) {
		t.Errorf("error %v must not be a bare io.EOF", err)
	}

	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Data" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Data")
	}
	if fe.Expect != 8 {
		t.Errorf("FieldError.Expect = %d, want 8", fe.Expect)
	}
	if fe.Got != 2 {
		t.Errorf("FieldError.Got = %d, want 2", fe.Got)
	}
	if fe.ByteOffset != 1 {
		t.Errorf("FieldError.ByteOffset = %d, want 1", fe.ByteOffset)
	}
	if !strings.Contains(err.Error(), "Data") {
		t.Errorf("error %q does not mention the field path", err.Error())
	}
}

func TestD1_ReadBytesShortReadReturnsUnexpectedEOF(t *testing.T) {
	br := NewBitStreamReader([]byte{0x01, 0x02})
	buf := make([]byte, 4)
	n, err := br.ReadBytes(buf)
	if err == nil {
		t.Fatalf("ReadBytes returned nil error for a short read (n=%d)", n)
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("ReadBytes error = %v, want io.ErrUnexpectedEOF", err)
	}
	if n != 2 {
		t.Errorf("ReadBytes read %d bytes, want 2", n)
	}
}

func TestD1_UnterminatedCStringErrors(t *testing.T) {
	type P struct {
		Name string
	}
	var p P
	_, err := Unmarshal([]byte{'a', 'b', 'c'}, &p)
	if err == nil {
		t.Fatalf("Unmarshal succeeded on an unterminated C string")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("error %v does not wrap io.ErrUnexpectedEOF", err)
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Name" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Name")
	}
}

func TestD1_TruncatedIntegerDoesNotZeroFill(t *testing.T) {
	type P struct {
		A uint8
		B uint16
	}
	var p P
	_, err := Unmarshal([]byte{0x01, 0x02}, &p)
	if err == nil {
		t.Fatalf("Unmarshal succeeded on a truncated uint16, want error")
	}
	if p.B != 0 {
		t.Errorf("B = %d, want 0 (no zero filling)", p.B)
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Expect != 2 || fe.Got != 1 {
		t.Errorf("FieldError expect/got = %d/%d, want 2/1", fe.Expect, fe.Got)
	}
}

func TestD1_TruncatedBitsErrors(t *testing.T) {
	type P struct {
		Flag bool  `deku:"bits=1"`
		Val  uint8 `deku:"bits=7"`
	}
	var p P
	_, err := Unmarshal(nil, &p)
	if err == nil {
		t.Fatalf("Unmarshal succeeded on an empty buffer, want error")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("error %v does not wrap io.ErrUnexpectedEOF", err)
	}
}

func TestD1_TruncatedPadErrors(t *testing.T) {
	type P struct {
		Type    uint8
		Padding byte `deku:"pad=4"`
	}
	var p P
	_, err := Unmarshal([]byte{0x01, 0x02}, &p)
	if err == nil {
		t.Fatalf("Unmarshal succeeded on a truncated pad, want error")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("error %v does not wrap io.ErrUnexpectedEOF", err)
	}
	if errors.Is(err, io.EOF) {
		t.Errorf("error %v must not be a bare io.EOF", err)
	}
}

// ---------------------------------------------------------------------------
// D2 count 与实际长度双向校验
// ---------------------------------------------------------------------------

func TestD2_CountMismatchOnEncode(t *testing.T) {
	type P struct {
		Count  uint8
		Values []uint16 `deku:"count=Count,endian=big"`
	}
	_, err := Marshal(P{Count: 5, Values: []uint16{1, 2, 3}})
	if err == nil {
		t.Fatalf("Marshal succeeded with count=5 but 3 elements, want error")
	}
	if !errors.Is(err, ErrCountMismatch) {
		t.Errorf("error %v does not match ErrCountMismatch", err)
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Values" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Values")
	}
}

func TestD2_CountExceedsAvailableDataOnDecode(t *testing.T) {
	type P struct {
		Count  uint8
		Values []uint16 `deku:"count=Count,endian=big"`
	}
	// count = 5，但只有 1 个元素的数据
	var p P
	_, err := Unmarshal([]byte{0x05, 0x00, 0x01}, &p)
	if err == nil {
		t.Fatalf("Unmarshal succeeded with insufficient data, want error")
	}
	if len(p.Values) != 0 {
		t.Errorf("Values = %v, want empty (no zero filling)", p.Values)
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Values" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Values")
	}
}

func TestD2_CountExpressionMustReferenceSameStruct(t *testing.T) {
	type P struct {
		Count  uint8
		Values []uint16 `deku:"count=Other,endian=big"`
		Other  uint8
	}
	// "Other" 确实在同一个结构体里，只是顺序在后面：编码端应报 count 不匹配
	_, err := Marshal(P{Count: 1, Other: 2, Values: []uint16{7}})
	if err == nil {
		t.Fatalf("Marshal succeeded although count=Other (2) != len(Values) (1), want error")
	}
	if !errors.Is(err, ErrCountMismatch) {
		t.Errorf("error %v does not match ErrCountMismatch", err)
	}
}

func TestD2_CountUnknownFieldIsConfigError(t *testing.T) {
	type P struct {
		Count  uint8
		Values []uint16 `deku:"count=Missing,endian=big"`
	}
	_, err := Marshal(P{Count: 1})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if ce.Field != "Values" {
		t.Errorf("ConfigError.Field = %q, want %q", ce.Field, "Values")
	}
}

// ---------------------------------------------------------------------------
// D3 不可信长度上限（OOM DoS）
// ---------------------------------------------------------------------------

func TestD3_TooManyElementsRejectedBeforeAllocation(t *testing.T) {
	type P struct {
		Count  uint32
		Values []uint16 `deku:"count=Count"`
	}

	data := []byte{0xff, 0xff, 0xff, 0xff} // count = 0xFFFFFFFF

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	var p P
	_, err := Unmarshal(data, &p)

	runtime.ReadMemStats(&after)
	if err == nil {
		t.Fatalf("Unmarshal succeeded with count=0xFFFFFFFF, want error")
	}
	if !errors.Is(err, ErrTooManyElements) {
		t.Errorf("error %v does not match ErrTooManyElements", err)
	}
	if len(p.Values) != 0 {
		t.Errorf("Values has %d elements, want 0", len(p.Values))
	}

	allocated := after.TotalAlloc - before.TotalAlloc
	if allocated >= 1<<20 {
		t.Errorf("allocated %d bytes before reporting the error, want < 1MB", allocated)
	}
}

func TestD3_ByteLengthLimitAlsoApplies(t *testing.T) {
	type P struct {
		Data []byte `deku:"bytes=2000000"`
	}
	var p P
	_, err := Unmarshal(make([]byte, 10), &p)
	if err == nil {
		t.Fatalf("Unmarshal succeeded with bytes=2000000, want error")
	}
	if !errors.Is(err, ErrTooManyElements) {
		t.Errorf("error %v does not match ErrTooManyElements", err)
	}
}

func TestD3_MaxDepthLimit(t *testing.T) {
	// 动态构造 40 层嵌套结构体
	typ := reflect.TypeOf(struct{ V uint8 }{})
	for i := 0; i < 40; i++ {
		typ = reflect.StructOf([]reflect.StructField{{Name: "Sub", Type: typ}})
	}

	value := reflect.New(typ).Elem()
	cur := value
	for cur.Kind() == reflect.Struct {
		field := cur.Field(0)
		if field.Kind() != reflect.Struct {
			break
		}
		cur = field
	}
	cur.Field(0).SetUint(0x42)

	data := make([]byte, 40)
	_, err := Unmarshal(data, value.Addr().Interface())
	if err == nil {
		t.Fatalf("Unmarshal succeeded with 40 nesting levels, want error")
	}
	if !errors.Is(err, ErrTooDeep) {
		t.Errorf("error %v does not match ErrTooDeep", err)
	}
}

func TestD3_LimitsAreConfigurable(t *testing.T) {
	old := GetLimits()
	defer SetLimits(old)

	if old.MaxCollectionLen != DefaultMaxCollectionLen {
		t.Errorf("default MaxCollectionLen = %d, want %d", old.MaxCollectionLen, DefaultMaxCollectionLen)
	}
	if old.MaxDepth != DefaultMaxDepth {
		t.Errorf("default MaxDepth = %d, want %d", old.MaxDepth, DefaultMaxDepth)
	}

	SetLimits(Limits{MaxCollectionLen: 4, MaxDepth: 2})
	if got := GetLimits(); got.MaxCollectionLen != 4 || got.MaxDepth != 2 {
		t.Fatalf("GetLimits() = %+v, want {4 2}", got)
	}

	type P struct {
		Count  uint8
		Values []uint16 `deku:"count=Count"`
	}
	var p P
	_, err := Unmarshal([]byte{0x05, 0, 0, 0, 0, 0, 0, 0, 0, 0}, &p)
	if err == nil {
		t.Fatalf("Unmarshal succeeded with 5 elements and a limit of 4, want error")
	}
	if !errors.Is(err, ErrTooManyElements) {
		t.Errorf("error %v does not match ErrTooManyElements", err)
	}
}

// ---------------------------------------------------------------------------
// D4 bits 越界与非法值 / C8 bits 与 endian 冲突
// ---------------------------------------------------------------------------

func TestD4_BitsValueOutOfRange(t *testing.T) {
	type P struct {
		V uint8 `deku:"bits=4"`
	}
	_, err := Marshal(P{V: 20})
	if err == nil {
		t.Fatalf("Marshal accepted 20 in a 4 bit field, want error")
	}
	if !errors.Is(err, ErrValueOutOfRange) {
		t.Errorf("error %v does not match ErrValueOutOfRange", err)
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "V" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "V")
	}
}

func TestD4_SignedBitsValueOutOfRange(t *testing.T) {
	type P struct {
		V int8 `deku:"bits=4"`
	}
	if _, err := Marshal(P{V: 8}); err == nil {
		t.Fatalf("Marshal accepted 8 in a 4 bit signed field, want error")
	}
	if _, err := Marshal(P{V: -9}); err == nil {
		t.Fatalf("Marshal accepted -9 in a 4 bit signed field, want error")
	}
	if _, err := Marshal(P{V: -8}); err != nil {
		t.Fatalf("Marshal rejected -8 in a 4 bit signed field: %v", err)
	}
}

func TestD4_InvalidBitsTagIsConfigError(t *testing.T) {
	cases := []struct {
		name string
		tag  string
	}{
		{"zero", `deku:"bits=0"`},
		{"too large", `deku:"bits=65"`},
		{"not an integer", `deku:"bits=abc"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			typ := reflect.StructOf([]reflect.StructField{
				{Name: "V", Type: reflect.TypeOf(uint8(0)), Tag: reflect.StructTag(tc.tag)},
			})
			_, err := Marshal(reflect.New(typ).Elem().Interface())
			var ce *ConfigError
			if !errors.As(err, &ce) {
				t.Fatalf("error %v is not a *ConfigError", err)
			}
			if ce.Field != "V" {
				t.Errorf("ConfigError.Field = %q, want %q", ce.Field, "V")
			}
		})
	}
}

func TestD4_BitsMustNotExceedHostTypeWidth(t *testing.T) {
	cases := []struct {
		name string
		typ  reflect.Type
		bits int
	}{
		{"uint8", reflect.TypeOf(uint8(0)), 12},
		{"uint16", reflect.TypeOf(uint16(0)), 17},
		{"uint32", reflect.TypeOf(uint32(0)), 33},
		{"int8", reflect.TypeOf(int8(0)), 9},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			typ := reflect.StructOf([]reflect.StructField{
				{Name: "V", Type: tc.typ, Tag: reflect.StructTag(fmt.Sprintf("deku:\"bits=%d\"", tc.bits))},
			})
			_, err := Marshal(reflect.New(typ).Elem().Interface())
			var ce *ConfigError
			if !errors.As(err, &ce) {
				t.Fatalf("error %v is not a *ConfigError", err)
			}
			if !strings.Contains(ce.Msg, "bit width") && !strings.Contains(ce.Msg, "must not exceed 64") {
				t.Errorf("ConfigError.Msg = %q, want it to mention the bit width", ce.Msg)
			}
		})
	}
}

func TestD4_BitsAtHostTypeWidthIsAllowed(t *testing.T) {
	type P struct {
		A uint8  `deku:"bits=8"`
		B uint16 `deku:"bits=16"`
		C uint32 `deku:"bits=32"`
		D uint64 `deku:"bits=64"`
	}
	data, err := Marshal(P{A: 1, B: 2, C: 3, D: 4})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got != (P{A: 1, B: 2, C: 3, D: 4}) {
		t.Errorf("round trip mismatch: %+v", got)
	}
}

func TestC8_BitsAndEndianOnSameFieldIsConfigError(t *testing.T) {
	typ := reflect.StructOf([]reflect.StructField{
		{Name: "V", Type: reflect.TypeOf(uint8(0)), Tag: reflect.StructTag(`deku:"bits=4,endian=big"`)},
	})
	_, err := Marshal(reflect.New(typ).Elem().Interface())
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if !strings.Contains(ce.Msg, "byte order") {
		t.Errorf("ConfigError.Msg = %q, want it to mention that bit fields have no byte order", ce.Msg)
	}
}

func TestC8_BitsWithEndianOnDifferentFieldsIsAllowed(t *testing.T) {
	type P struct {
		V uint8  `deku:"bits=4"`
		W uint16 `deku:"endian=big"`
	}
	if _, err := Marshal(P{V: 1, W: 2}); err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
}

// ---------------------------------------------------------------------------
// D5 定长字段精确匹配
// ---------------------------------------------------------------------------

func TestD5_FixedLengthByteSliceMustMatchExactly(t *testing.T) {
	type P struct {
		Data []byte `deku:"bytes=4"`
	}

	// 编码端：6 字节 != 4，必须报错（不截断也不补零）
	_, err := Marshal(P{Data: []byte{1, 2, 3, 4, 5, 6}})
	if err == nil {
		t.Fatalf("Marshal accepted 6 bytes for a bytes=4 field, want error")
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Data" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Data")
	}

	// 编码端：2 字节 != 4，同样报错
	if _, err := Marshal(P{Data: []byte{1, 2}}); err == nil {
		t.Fatalf("Marshal accepted 2 bytes for a bytes=4 field, want error")
	}

	// 解码端：数据不足必须报错
	var p P
	if _, err := Unmarshal([]byte{1, 2, 3}, &p); err == nil {
		t.Fatalf("Unmarshal accepted 3 bytes for a bytes=4 field, want error")
	}

	// 恰好 4 字节时正常
	data, err := Marshal(P{Data: []byte{1, 2, 3, 4}})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if len(data) != 4 {
		t.Fatalf("encoded length = %d, want 4", len(data))
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if !bytes.Equal(got.Data, []byte{1, 2, 3, 4}) {
		t.Errorf("Data = %v, want [1 2 3 4]", got.Data)
	}
}

func TestD5_PadFieldIsNotAffectedByLengthRules(t *testing.T) {
	type P struct {
		Type    uint8
		Padding byte   `deku:"pad=3"`
		Length  uint16 `deku:"endian=big"`
	}
	data, err := Marshal(P{Type: 1, Length: 100})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if len(data) != 6 {
		t.Fatalf("encoded length = %d, want 6", len(data))
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.Type != 1 || got.Length != 100 {
		t.Errorf("round trip mismatch: %+v", got)
	}
}

// ---------------------------------------------------------------------------
// D6 嵌套结构体内 cond/count 可用
// ---------------------------------------------------------------------------

type d6Inner struct {
	HasExt bool  `deku:"bits=1"`
	Rest   uint8 `deku:"bits=7"`
	Ext    uint8 `deku:"cond=HasExt"`
}

type d6Outer struct {
	Inner d6Inner
	Flag  uint8
}

func TestD6_NestedStructCondWorks(t *testing.T) {
	original := d6Outer{
		Inner: d6Inner{HasExt: true, Ext: 42},
		Flag:  7,
	}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got d6Outer
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.Inner != original.Inner || got.Flag != original.Flag {
		t.Errorf("round trip mismatch:\n got: %+v\nwant: %+v", got, original)
	}
}

func TestD6_NestedStructCountWorks(t *testing.T) {
	type Inner struct {
		Count  uint8
		Values []uint16 `deku:"count=Count,endian=big"`
	}
	type Outer struct {
		Inner Inner
		Flag  uint16 `deku:"endian=big"`
	}
	original := Outer{Inner: Inner{Count: 2, Values: []uint16{1, 2}}, Flag: 9}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got Outer
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.Inner.Count != original.Inner.Count || got.Inner.Values[0] != 1 || got.Inner.Values[1] != 2 || got.Flag != 9 {
		t.Errorf("round trip mismatch:\n got: %+v\nwant: %+v", got, original)
	}
}

func TestD6_CrossStructReferenceIsRejected(t *testing.T) {
	type Inner struct {
		Ext uint8 `deku:"cond=OuterFlag"`
	}
	type Outer struct {
		OuterFlag bool
		Inner     Inner
	}
	_, err := Marshal(Outer{OuterFlag: true})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if !strings.Contains(ce.Msg, "same struct") {
		t.Errorf("ConfigError.Msg = %q, want it to mention the same struct restriction", ce.Msg)
	}
}

func TestD6_UnknownConditionFieldIsConfigError(t *testing.T) {
	type P struct {
		A uint8 `deku:"cond=Missing"`
	}
	_, err := Marshal(P{})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
}

// ---------------------------------------------------------------------------
// D7 自定义序列化传值一致
// ---------------------------------------------------------------------------

type d7Custom struct {
	Value uint16
}

func (c *d7Custom) MarshalBinary() ([]byte, error) {
	return []byte{byte(c.Value >> 8), byte(c.Value)}, nil
}

func (c *d7Custom) UnmarshalBinary(data []byte) error {
	if len(data) < 2 {
		return fmt.Errorf("insufficient data")
	}
	c.Value = uint16(data[0])<<8 | uint16(data[1])
	return nil
}

func TestD7_MarshalValueAndPointerAreIdentical(t *testing.T) {
	type P struct {
		Type   uint8
		Custom d7Custom `deku:"bytes=2"`
		Length uint16   `deku:"endian=big"`
	}
	value := P{Type: 1, Custom: d7Custom{Value: 0x1234}, Length: 100}

	fromValue, err := Marshal(value)
	if err != nil {
		t.Fatalf("Marshal(value) failed: %v", err)
	}
	fromPointer, err := Marshal(&value)
	if err != nil {
		t.Fatalf("Marshal(&value) failed: %v", err)
	}
	if !bytes.Equal(fromValue, fromPointer) {
		t.Errorf("Marshal(v) = %x, Marshal(&v) = %x, want identical output", fromValue, fromPointer)
	}
	if len(fromValue) != 5 {
		t.Errorf("encoded length = %d, want 5", len(fromValue))
	}
}

func TestD7_CustomMarshalerIsUsedForValueArgument(t *testing.T) {
	// 自定义类型的字段在中间：必须真的走 MarshalBinary（而不是默认的结构体编码）。
	type P struct {
		Type   uint8
		Custom d7Custom `deku:"bytes=2"`
		Length uint16   `deku:"endian=big"`
	}
	data, err := Marshal(P{Type: 0x01, Custom: d7Custom{Value: 0xABCD}, Length: 0x0102})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	want := []byte{0x01, 0xAB, 0xCD, 0x01, 0x02}
	if !bytes.Equal(data, want) {
		t.Errorf("Marshal = %x, want %x", data, want)
	}
}

// ---------------------------------------------------------------------------
// D8 位精确偏移
// ---------------------------------------------------------------------------

func TestD8_UnmarshalBitsReturnsBitCount(t *testing.T) {
	type P struct {
		Flag bool  `deku:"bits=1"`
		Rest uint8 `deku:"bits=7"`
	}
	var p P
	bits, err := UnmarshalBits([]byte{0x80}, &p)
	if err != nil {
		t.Fatalf("UnmarshalBits failed: %v", err)
	}
	if bits != 8 {
		t.Errorf("bits = %d, want 8", bits)
	}
	if !p.Flag || p.Rest != 0 {
		t.Errorf("decoded %+v, want {Flag:true Rest:0}", p)
	}

	// 只用掉 4 位时，字节数是 0，位数是 4
	type Q struct {
		Half uint8 `deku:"bits=4"`
	}
	var q Q
	bits, err = UnmarshalBits([]byte{0xF0}, &q)
	if err != nil {
		t.Fatalf("UnmarshalBits failed: %v", err)
	}
	if bits != 4 {
		t.Errorf("bits = %d, want 4", bits)
	}
	n, err := Unmarshal([]byte{0xF0}, &q)
	if err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if n != 0 {
		t.Errorf("bytes = %d, want 0", n)
	}
}

func TestD8_ErrorCarriesBitOffset(t *testing.T) {
	type P struct {
		Half uint8 `deku:"bits=4"`
		Rest uint16
	}
	var p P
	_, err := Unmarshal([]byte{0xF0, 0x01}, &p)
	if err == nil {
		t.Fatalf("Unmarshal succeeded on truncated input, want error")
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.BitOffset != 4 {
		t.Errorf("FieldError.BitOffset = %d, want 4", fe.BitOffset)
	}
	if fe.ByteOffset != 0 {
		t.Errorf("FieldError.ByteOffset = %d, want 0", fe.ByteOffset)
	}
}

// ---------------------------------------------------------------------------
// D9 NativeEndian
// ---------------------------------------------------------------------------

func TestD9_NativeEndianFollowsRuntime(t *testing.T) {
	type P struct {
		V uint16 `deku:"endian=native"`
	}
	data, err := Marshal(P{V: 0x0102})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	want := make([]byte, 2)
	binary.NativeEndian.PutUint16(want, 0x0102)
	if !bytes.Equal(data, want) {
		t.Errorf("Marshal = %x, want %x (native endian)", data, want)
	}

	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.V != 0x0102 {
		t.Errorf("V = %#x, want 0x102", got.V)
	}
}

func TestD9_DefaultEndianIsBigEndian(t *testing.T) {
	type P struct {
		V uint16
	}
	data, err := Marshal(P{V: 0x0102})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if !bytes.Equal(data, []byte{0x01, 0x02}) {
		t.Errorf("Marshal = %x, want 0102 (big endian)", data)
	}
}

// ---------------------------------------------------------------------------
// D10 default 与 skip 的语义
// ---------------------------------------------------------------------------

func TestD10_DefaultIsNotSupportedYet(t *testing.T) {
	type P struct {
		V uint8 `deku:"default=7"`
	}
	_, err := Marshal(P{V: 1})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if !strings.Contains(ce.Msg, "default") {
		t.Errorf("ConfigError.Msg = %q, want it to mention default", ce.Msg)
	}
}

func TestD10_SkipIsSymmetric(t *testing.T) {
	type P struct {
		Type    uint8
		Ignored uint8  `deku:"skip"`
		Length  uint16 `deku:"endian=big"`
	}
	data, err := Marshal(P{Type: 1, Ignored: 0xFF, Length: 100})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if len(data) != 3 {
		t.Fatalf("encoded length = %d, want 3 (the skipped field must not occupy bytes)", len(data))
	}
	if !bytes.Equal(data, []byte{0x01, 0x00, 0x64}) {
		t.Errorf("Marshal = %x, want 010064", data)
	}

	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.Type != 1 || got.Length != 100 {
		t.Errorf("decoded %+v, want {Type:1 Length:100}", got)
	}
	if got.Ignored != 0 {
		t.Errorf("Ignored = %d, want 0 (skipped fields are not decoded)", got.Ignored)
	}
}

func TestD10_SkipWithExplicitValue(t *testing.T) {
	type P struct {
		Type    uint8
		Ignored uint8  `deku:"skip=true"`
		Length  uint16 `deku:"endian=big"`
	}
	data, err := Marshal(P{Type: 1, Length: 2})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if len(data) != 3 {
		t.Fatalf("encoded length = %d, want 3", len(data))
	}
}

// ---------------------------------------------------------------------------
// D13 错误类型化
// ---------------------------------------------------------------------------

func TestD13_FieldErrorCarriesPathAndOffset(t *testing.T) {
	type Inner struct {
		Option uint16 `deku:"endian=big"`
	}
	type Outer struct {
		Flag  uint8
		Inner Inner
	}

	var o Outer
	_, err := Unmarshal([]byte{0x01, 0x02}, &o)
	if err == nil {
		t.Fatalf("Unmarshal succeeded on truncated input, want error")
	}

	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Inner.Option" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Inner.Option")
	}
	if fe.ByteOffset != 1 {
		t.Errorf("FieldError.ByteOffset = %d, want 1", fe.ByteOffset)
	}
	if fe.Op != OpDecode {
		t.Errorf("FieldError.Op = %q, want %q", fe.Op, OpDecode)
	}
	if fe.Expect != 2 || fe.Got != 1 {
		t.Errorf("FieldError expect/got = %d/%d, want 2/1", fe.Expect, fe.Got)
	}
}

func TestD13_SliceElementPath(t *testing.T) {
	type P struct {
		Count  uint8
		Values []uint16 `deku:"count=Count,endian=big"`
	}
	var p P
	_, err := Unmarshal([]byte{0x03, 0x00}, &p)
	if err == nil {
		t.Fatalf("Unmarshal succeeded on truncated input, want error")
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Values" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Values")
	}
}

func TestD13_EncodeErrorCarriesOp(t *testing.T) {
	type P struct {
		Count  uint8
		Values []uint16 `deku:"count=Count,endian=big"`
	}
	_, err := Marshal(P{Count: 3, Values: []uint16{1}})
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Op != OpEncode {
		t.Errorf("FieldError.Op = %q, want %q", fe.Op, OpEncode)
	}
}

// ---------------------------------------------------------------------------
// D17 自定义序列化契约（A15/A16）
// ---------------------------------------------------------------------------

type d17Custom struct {
	Value uint16
}

func (c *d17Custom) MarshalBinary() ([]byte, error) {
	return []byte{byte(c.Value >> 8), byte(c.Value)}, nil
}

func (c *d17Custom) UnmarshalBinary(data []byte) error {
	if len(data) < 2 {
		return fmt.Errorf("insufficient data")
	}
	c.Value = uint16(data[0])<<8 | uint16(data[1])
	return nil
}

// A16 ①：自定义字段在结构体中间 + bytes=N，正常解析。
func TestD17_CustomInMiddleWithBytesIsSupported(t *testing.T) {
	type P struct {
		A      uint8
		Custom d17Custom `deku:"bytes=2"`
		B      uint16    `deku:"endian=big"`
	}
	original := P{A: 0x11, Custom: d17Custom{Value: 0x1234}, B: 0x5678}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if !bytes.Equal(data, []byte{0x11, 0x12, 0x34, 0x56, 0x78}) {
		t.Fatalf("Marshal = %x, want 1112345678", data)
	}

	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got != original {
		t.Errorf("round trip mismatch:\n got: %+v\nwant: %+v", got, original)
	}
}

// A16 ②：自定义字段在结构体末尾 + 未标注 bytes，消费剩余全部字节。
func TestD17_CustomAtEndWithoutBytesConsumesRest(t *testing.T) {
	type P struct {
		A      uint8
		Custom d17Custom
	}
	original := P{A: 0x11, Custom: d17Custom{Value: 0x1234}}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if !bytes.Equal(data, []byte{0x11, 0x12, 0x34}) {
		t.Fatalf("Marshal = %x, want 111234", data)
	}

	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got != original {
		t.Errorf("round trip mismatch:\n got: %+v\nwant: %+v", got, original)
	}
}

// A16 ③：自定义字段在结构体中间 + 未标注 bytes，必须明确报错。
func TestD17_CustomInMiddleWithoutBytesIsRejected(t *testing.T) {
	type P struct {
		A      uint8
		Custom d17Custom
		B      uint16 `deku:"endian=big"`
	}

	// 编码端
	_, err := Marshal(P{A: 1, Custom: d17Custom{Value: 0x1234}, B: 0x5678})
	if err == nil {
		t.Fatalf("Marshal accepted a custom field in the middle without bytes=, want error")
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Custom" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Custom")
	}
	if !strings.Contains(err.Error(), "bytes=N") {
		t.Errorf("error %q does not hint at deku:\"bytes=N\"", err.Error())
	}

	// 解码端
	var got P
	_, err = Unmarshal([]byte{0x01, 0x12, 0x34, 0x56, 0x78}, &got)
	if err == nil {
		t.Fatalf("Unmarshal accepted a custom field in the middle without bytes=, want error")
	}
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Custom" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Custom")
	}
}

// A15：bytes=N 的长度不符必须报错。
func TestD17_CustomBytesLengthMismatchIsRejected(t *testing.T) {
	type P struct {
		Custom d17Custom `deku:"bytes=3"`
	}
	_, err := Marshal(P{Custom: d17Custom{Value: 0x1234}})
	if err == nil {
		t.Fatalf("Marshal accepted a 2 byte payload for bytes=3, want error")
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Custom" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Custom")
	}
}

func TestD17_CustomBytesTruncatedInputIsRejected(t *testing.T) {
	type P struct {
		A      uint8
		Custom d17Custom `deku:"bytes=4"`
	}
	var p P
	_, err := Unmarshal([]byte{0x01, 0x12, 0x34}, &p)
	if err == nil {
		t.Fatalf("Unmarshal accepted a truncated custom field, want error")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("error %v does not wrap io.ErrUnexpectedEOF", err)
	}
}

func TestD17_CustomCountTagIsConfigError(t *testing.T) {
	typ := reflect.StructOf([]reflect.StructField{
		{Name: "Custom", Type: reflect.TypeOf(d17Custom{}), Tag: reflect.StructTag(`deku:"count=2"`)},
	})
	_, err := Marshal(reflect.New(typ).Elem().Interface())
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if !strings.Contains(ce.Msg, "count=") {
		t.Errorf("ConfigError.Msg = %q, want it to mention count=", ce.Msg)
	}
}

// ---------------------------------------------------------------------------
// C1 非末尾的切片/字符串必须显式声明长度
// ---------------------------------------------------------------------------

func TestC1_NonLastSliceMustDeclareLength(t *testing.T) {
	type P struct {
		Data  []byte
		Count uint8
	}
	_, err := Marshal(P{Data: []byte{1, 2}, Count: 3})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if ce.Field != "Data" {
		t.Errorf("ConfigError.Field = %q, want %q", ce.Field, "Data")
	}
	if !strings.Contains(ce.Msg, "count=") || !strings.Contains(ce.Msg, "bytes=") {
		t.Errorf("ConfigError.Msg = %q, want it to mention count= and bytes=", ce.Msg)
	}
}

func TestC1_NonLastStringMustDeclareLength(t *testing.T) {
	type P struct {
		Name  string
		Count uint8
	}
	_, err := Marshal(P{Name: "x", Count: 3})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if ce.Field != "Name" {
		t.Errorf("ConfigError.Field = %q, want %q", ce.Field, "Name")
	}
}

func TestC1_LastSliceWithoutLengthIsAllowed(t *testing.T) {
	type P struct {
		Count uint8
		Data  []byte
	}
	original := P{Count: 2, Data: []byte{1, 2}}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if !bytes.Equal(got.Data, original.Data) {
		t.Errorf("Data = %v, want %v", got.Data, original.Data)
	}
}

func TestC1_NonLastSliceWithCountIsAllowed(t *testing.T) {
	type P struct {
		Count uint8
		Data  []byte `deku:"count=Count"`
		Flag  uint8
	}
	original := P{Count: 2, Data: []byte{1, 2}, Flag: 9}
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if !bytes.Equal(got.Data, original.Data) || got.Flag != 9 {
		t.Errorf("round trip mismatch: %+v", got)
	}
}

// ---------------------------------------------------------------------------
// 产品决策：bool 未标 bits 时按 1 字节编码
// ---------------------------------------------------------------------------

func TestBoolWithoutBitsUsesOneByte(t *testing.T) {
	type P struct {
		Flag   bool
		Length uint16 `deku:"endian=big"`
	}
	data, err := Marshal(P{Flag: true, Length: 100})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if !bytes.Equal(data, []byte{0x01, 0x00, 0x64}) {
		t.Fatalf("Marshal = %x, want 010064 (bool as one byte)", data)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if !got.Flag || got.Length != 100 {
		t.Errorf("decoded %+v, want {Flag:true Length:100}", got)
	}
}

func TestBoolWithBitsOneIsABitField(t *testing.T) {
	type P struct {
		Flag   bool   `deku:"bits=1"`
		Length uint16 `deku:"endian=big"`
	}
	data, err := Marshal(P{Flag: true, Length: 100})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if !bytes.Equal(data, []byte{0x80, 0x00, 0x64}) {
		t.Fatalf("Marshal = %x, want 800064 (bool as one bit)", data)
	}
}

// ---------------------------------------------------------------------------
// D5/R7 缺口：定长字符串必须精确匹配长度
// ---------------------------------------------------------------------------

func TestD5_FixedLengthStringMustMatchExactly(t *testing.T) {
	type P8 struct {
		Name string `deku:"bytes=8"`
	}
	type P4 struct {
		Name string `deku:"bytes=4"`
	}

	// 不足：零填充到声明长度（定长文本的安全行为），且往返一致
	data, err := Marshal(P8{Name: "test"})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	want := []byte{'t', 'e', 's', 't', 0, 0, 0, 0}
	if !bytes.Equal(data, want) {
		t.Fatalf("Marshal = %x, want %x (zero padded to bytes=8)", data, want)
	}
	var got8 P8
	if _, err := Unmarshal(data, &got8); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got8.Name != "test" {
		t.Errorf("Name = %q, want %q", got8.Name, "test")
	}

	// 不足：零填充（另一个长度）
	data, err = Marshal(P8{Name: "abcd"})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if !bytes.Equal(data, []byte{'a', 'b', 'c', 'd', 0, 0, 0, 0}) {
		t.Fatalf("Marshal = %x, want 6162636400000000", data)
	}

	// 超出：必须报错，不截断
	_, err = Marshal(P4{Name: "toolong"})
	if err == nil {
		t.Fatalf("Marshal truncated \"toolong\" to bytes=4, want error")
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Name" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Name")
	}

	// 长度恰好：正常且往返一致
	data, err = Marshal(P4{Name: "abcd"})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if !bytes.Equal(data, []byte("abcd")) {
		t.Fatalf("Marshal = %x, want 61626364", data)
	}
	var got P4
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if got.Name != "abcd" {
		t.Errorf("Name = %q, want %q", got.Name, "abcd")
	}
}

// TestD5_ByteSliceIsNeverZeroPadded 防止把字符串的零填充语义误用到字节侧。
//
// []byte / [N]byte 仍然严格等长：既不补零也不截断（D5）。
func TestD5_ByteSliceIsNeverZeroPadded(t *testing.T) {
	type P struct {
		Data []byte `deku:"bytes=4"`
	}

	// 过短：必须报错，不能补零
	_, err := Marshal(P{Data: []byte{1, 2}})
	if err == nil {
		t.Fatalf("Marshal zero padded 2 bytes to bytes=4, want error")
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Data" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Data")
	}

	// 过长：必须报错，不能截断
	_, err = Marshal(P{Data: []byte{1, 2, 3, 4, 5, 6}})
	if err == nil {
		t.Fatalf("Marshal truncated 6 bytes to bytes=4, want error")
	}

	// 解码端不足同样报错
	var p P
	if _, err := Unmarshal([]byte{1, 2}, &p); err == nil {
		t.Fatalf("Unmarshal accepted 2 bytes for a bytes=4 field, want error")
	}
}

func TestD5_FixedLengthStringTruncatedInputErrors(t *testing.T) {
	type P struct {
		Name string `deku:"bytes=8"`
	}
	var p P
	_, err := Unmarshal([]byte("test"), &p)
	if err == nil {
		t.Fatalf("Unmarshal succeeded on a truncated fixed length string, want error")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("error %v does not wrap io.ErrUnexpectedEOF", err)
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Name" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Name")
	}
}

// ---------------------------------------------------------------------------
// D2/R7 缺口：字节不足的错误必须同时匹配 io.ErrUnexpectedEOF
// ---------------------------------------------------------------------------

func TestD2_CountShortageAlsoReportsUnexpectedEOF(t *testing.T) {
	type P struct {
		Count  uint32
		Values []uint16 `deku:"count=Count"`
	}
	// count = 5 需要 10 字节，但只剩下 2 字节
	var p P
	_, err := Unmarshal([]byte{0x00, 0x00, 0x00, 0x05, 0x01, 0x02}, &p)
	if err == nil {
		t.Fatalf("Unmarshal succeeded with insufficient data, want error")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("error %v does not match io.ErrUnexpectedEOF", err)
	}
	if !errors.Is(err, ErrCountMismatch) {
		t.Errorf("error %v does not match ErrCountMismatch", err)
	}
	if errors.Is(err, io.EOF) {
		t.Errorf("error %v must not be a bare io.EOF", err)
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("error %v is not a *FieldError", err)
	}
	if fe.Path != "Values" {
		t.Errorf("FieldError.Path = %q, want %q", fe.Path, "Values")
	}
	if len(p.Values) != 0 {
		t.Errorf("Values has %d elements, want 0", len(p.Values))
	}
}

// ---------------------------------------------------------------------------
// 指针字段的错误信息：要说人话，并区分两类错误
// ---------------------------------------------------------------------------

func TestPointerFieldIsRejectedWithClearMessage(t *testing.T) {
	type P struct {
		Type uint8
		Ptr  *uint8
	}

	// 编码端
	_, err := Marshal(P{})
	if err == nil {
		t.Fatalf("Marshal accepted a pointer field, want error")
	}
	if !strings.Contains(err.Error(), "指针字段") {
		t.Errorf("error %v does not mention 指针字段", err)
	}
	if !strings.Contains(err.Error(), "v1.1") {
		t.Errorf("error %v does not mention the v1.1 plan", err)
	}
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if ce.Field != "Ptr" {
		t.Errorf("ConfigError.Field = %q, want %q", ce.Field, "Ptr")
	}

	// 解码端
	var p P
	_, err = Unmarshal([]byte{0x01, 0x02}, &p)
	if err == nil {
		t.Fatalf("Unmarshal accepted a pointer field, want error")
	}
	if !strings.Contains(err.Error(), "指针字段") {
		t.Errorf("error %v does not mention 指针字段", err)
	}
}

func TestCondThroughPointerEmbeddedStructIsRejected(t *testing.T) {
	type Base struct {
		Kind uint8
	}
	type P struct {
		*Base
		Option uint8 `deku:"cond=Kind == 1"`
	}
	_, err := Marshal(P{})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if !strings.Contains(ce.Msg, "pointer-embedded") {
		t.Errorf("ConfigError.Msg = %q, want it to mention the pointer embedding", ce.Msg)
	}
	if !strings.Contains(ce.Msg, "指针字段") {
		t.Errorf("ConfigError.Msg = %q, want it to mention 指针字段", ce.Msg)
	}
	if strings.Contains(ce.Msg, "unknown field") {
		t.Errorf("ConfigError.Msg = %q, must not report it as a missing field", ce.Msg)
	}
}

func TestCountThroughPointerEmbeddedStructIsRejected(t *testing.T) {
	type Base struct {
		Count uint8
	}
	type P struct {
		*Base
		Data []uint8 `deku:"count=Count"`
	}
	_, err := Marshal(P{})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if !strings.Contains(ce.Msg, "pointer-embedded") {
		t.Errorf("ConfigError.Msg = %q, want it to mention the pointer embedding", ce.Msg)
	}
	if strings.Contains(ce.Msg, "unknown field") {
		t.Errorf("ConfigError.Msg = %q, must not report it as a missing field", ce.Msg)
	}
}

func TestUnknownFieldReferenceStillReportsNotFound(t *testing.T) {
	type P struct {
		A uint8 `deku:"cond=Missing"`
	}
	_, err := Marshal(P{})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if !strings.Contains(ce.Msg, "unknown field") {
		t.Errorf("ConfigError.Msg = %q, want it to report an unknown field", ce.Msg)
	}
	if strings.Contains(ce.Msg, "指针字段") {
		t.Errorf("ConfigError.Msg = %q, must not blame the pointer fields", ce.Msg)
	}

	type Q struct {
		Data []uint8 `deku:"count=Missing"`
	}
	_, err = Marshal(Q{})
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if !strings.Contains(ce.Msg, "unknown field") {
		t.Errorf("ConfigError.Msg = %q, want it to report an unknown field", ce.Msg)
	}
}
