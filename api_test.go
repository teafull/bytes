package deku

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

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
