package bytes

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// tagCase 描述一个非法/合法的 tag 组合。
type tagCase struct {
	name    string
	tag     string
	typ     reflect.Type
	wantErr string // 期望出现在错误信息里的关键词
}

func TestTagValidation(t *testing.T) {
	cases := []tagCase{
		{"endian without value", `deku:"endian"`, reflect.TypeOf(uint8(0)), "endian requires a value"},
		{"invalid endian", `deku:"endian=middle"`, reflect.TypeOf(uint8(0)), "invalid endian"},
		{"bits without value", `deku:"bits"`, reflect.TypeOf(uint8(0)), "bits requires a value"},
		{"bytes without value", `deku:"bytes"`, reflect.TypeOf(uint8(0)), "bytes requires a value"},
		{"negative bytes", `deku:"bytes=-1"`, reflect.TypeOf(uint8(0)), "must not be negative"},
		{"cond without value", `deku:"cond"`, reflect.TypeOf(uint8(0)), "cond requires an expression"},
		{"count without value", `deku:"count"`, reflect.TypeOf(uint8(0)), "count requires an expression"},
		{"invalid skip", `deku:"skip=maybe"`, reflect.TypeOf(uint8(0)), "invalid skip value"},
		{"default without value", `deku:"default"`, reflect.TypeOf(uint8(0)), "default requires a value"},
		{"pad without value", `deku:"pad"`, reflect.TypeOf(uint8(0)), "pad requires a value"},
		{"negative pad", `deku:"pad=-2"`, reflect.TypeOf(uint8(0)), "must not be negative"},
		{"unknown option", `deku:"nope=1"`, reflect.TypeOf(uint8(0)), "unknown option"},
		{"bits and endian", `deku:"bits=4,endian=big"`, reflect.TypeOf(uint8(0)), "byte order"},
		{"bits and bytes", `deku:"bits=4,bytes=2"`, reflect.TypeOf(uint8(0)), "cannot be combined"},
		{"bits and count", `deku:"bits=4,count=2"`, reflect.TypeOf(uint8(0)), "cannot be combined"},
		{"bytes and count", `deku:"bytes=2,count=2"`, reflect.TypeOf(uint8(0)), "cannot be combined"},
		{"bytes and pad", `deku:"bytes=2,pad=2"`, reflect.TypeOf(uint8(0)), "cannot be combined"},
		{"count on custom type", `deku:"count=2"`, reflect.TypeOf(d17Custom{}), "count= is not supported"},
		{"bits on a string", `deku:"bits=4"`, reflect.TypeOf(""), "only supported for integer"},
		{"bits wider than the type", `deku:"bits=9"`, reflect.TypeOf(uint8(0)), "bit width"},
		{"bytes does not match the array length", `deku:"bytes=3"`, reflect.TypeOf([4]uint8{}), "does not match the array length"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			typ := reflect.StructOf([]reflect.StructField{
				{Name: "V", Type: tc.typ, Tag: reflect.StructTag(tc.tag)},
			})
			_, err := Marshal(reflect.New(typ).Elem().Interface())
			if err == nil {
				t.Fatalf("Marshal accepted %s, want an error", tc.tag)
			}
			var ce *ConfigError
			if !errors.As(err, &ce) {
				t.Fatalf("error %v is not a *ConfigError", err)
			}
			if !strings.Contains(ce.Msg, tc.wantErr) {
				t.Errorf("ConfigError.Msg = %q, want it to contain %q", ce.Msg, tc.wantErr)
			}
			if ce.Field != "V" {
				t.Errorf("ConfigError.Field = %q, want %q", ce.Field, "V")
			}
			if ce.Type == nil {
				t.Errorf("ConfigError.Type is nil, want the struct type")
			}
		})
	}
}

func TestTagDashSkipsTheField(t *testing.T) {
	type P struct {
		A uint8 `deku:"-"`
		B uint8
	}
	data, err := Marshal(P{A: 1, B: 2})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if len(data) != 1 || data[0] != 2 {
		t.Errorf("Marshal = %x, want 02 (the skipped field must not occupy bytes)", data)
	}
}

func TestTagEmptyIsIgnored(t *testing.T) {
	type P struct {
		A uint8 `deku:""`
	}
	data, err := Marshal(P{A: 7})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if len(data) != 1 || data[0] != 7 {
		t.Errorf("Marshal = %x, want 07", data)
	}
}

func TestTagEndianNativeIsAccepted(t *testing.T) {
	type P struct {
		A uint16 `deku:"endian=native"`
	}
	if _, err := Marshal(P{A: 1}); err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
}

func TestCountExpressionOverflowIsRejected(t *testing.T) {
	// uint64 的 count 超过 int 上限时必须报错，而不是溢出成负数
	type P struct {
		Count uint64
		Data  []uint8 `deku:"count=Count"`
	}
	var p P
	_, err := Unmarshal([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, &p)
	if err == nil {
		t.Fatalf("Unmarshal accepted an overflowing count, want error")
	}
	if !strings.Contains(err.Error(), "overflow") {
		t.Errorf("error %v does not mention the overflow", err)
	}
}

func TestCountExpressionOnNonIntegerFieldIsRejected(t *testing.T) {
	type P struct {
		Count string
		Data  []uint8 `deku:"count=Count"`
	}
	var p P
	_, err := Unmarshal([]byte{0x00}, &p)
	if err == nil {
		t.Fatalf("Unmarshal accepted a string count field, want error")
	}
}

func TestConditionOnNonBoolFieldIsRejected(t *testing.T) {
	type P struct {
		Count uint8
		Data  uint8 `deku:"cond=Count"`
	}
	_, err := Marshal(P{})
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if !strings.Contains(ce.Msg, "bool") {
		t.Errorf("ConfigError.Msg = %q, want it to mention bool", ce.Msg)
	}
}
