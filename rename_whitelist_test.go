package deku

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/teafull/deku/internal/tag"
)

// TestTypeAliasByteOrderAndFieldOptions 验证白名单第 2 项：
// ByteOrder 与 FieldOptions 是 internal/tag 对应类型的别名。
func TestTypeAliasByteOrderAndFieldOptions(t *testing.T) {
	if reflect.TypeOf(BigEndian) != reflect.TypeOf(tag.BigEndian) {
		t.Fatalf("ByteOrder is not an alias of tag.ByteOrder: %v vs %v",
			reflect.TypeOf(BigEndian), reflect.TypeOf(tag.BigEndian))
	}
	if reflect.TypeOf(FieldOptions{}) != reflect.TypeOf(tag.Options{}) {
		t.Fatalf("FieldOptions is not an alias of tag.Options: %v vs %v",
			reflect.TypeOf(FieldOptions{}), reflect.TypeOf(tag.Options{}))
	}
	// 验证 String() 方法通过别名正常可用
	cases := []struct {
		bo   ByteOrder
		want string
	}{
		{BigEndian, "big"},
		{LittleEndian, "little"},
		{NativeEndian, "native"},
		{ByteOrder(99), "unknown"},
	}
	for _, tc := range cases {
		if got := tc.bo.String(); got != tc.want {
			t.Errorf("ByteOrder(%d).String() = %q, want %q", tc.bo, got, tc.want)
		}
	}
}

// TestUnsupportedKindsReturnConfigErrorAtPlanTime 验证白名单第 3 项：
// 不支持的字段类型在计划期返回 *ConfigError（Validate / ValidateFor / Marshal / Unmarshal 一致）。
func TestUnsupportedKindsReturnConfigErrorAtPlanTime(t *testing.T) {
	type withPtr struct {
		A   uint8
		Ptr *uint8
	}
	type withMap struct {
		M map[string]int
	}
	type withSkippedPtr struct {
		A   uint8
		Ptr *uint8 `deku:"-"`
	}

	// Validate / ValidateFor 在计划期直接返回 *ConfigError
	for _, tc := range []struct {
		name      string
		val       any
		wantField string
		wantSub   string
	}{
		{"ptr", withPtr{}, "Ptr", "指针字段"},
		{"map", withMap{}, "M", "unsupported kind: map"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ce *ConfigError
			if err := Validate(tc.val); !errors.As(err, &ce) {
				t.Fatalf("Validate(%s) error = %v, want *ConfigError", tc.name, err)
			}
			if ce.Field != tc.wantField || !strings.Contains(ce.Msg, tc.wantSub) {
				t.Errorf("Validate(%s) ConfigError = %+v, want Field=%q containing %q", tc.name, ce, tc.wantField, tc.wantSub)
			}

			ce = nil
			if _, err := Marshal(tc.val); !errors.As(err, &ce) {
				t.Fatalf("Marshal(%s) error = %v, want *ConfigError", tc.name, err)
			}
			if ce.Field != tc.wantField {
				t.Errorf("Marshal(%s) ConfigError.Field = %q, want %q", tc.name, ce.Field, tc.wantField)
			}
		})
	}

	if err := ValidateFor(withPtr{}, ValidateStream); err == nil {
		t.Fatalf("ValidateFor(withPtr, ValidateStream) = nil, want *ConfigError")
	} else {
		var ce *ConfigError
		if !errors.As(err, &ce) || ce.Field != "Ptr" {
			t.Errorf("ValidateFor(withPtr, ValidateStream) = %v, want *ConfigError on Ptr", err)
		}
	}

	var p withPtr
	if _, err := Unmarshal([]byte{0x01}, &p); err == nil {
		t.Fatalf("Unmarshal(withPtr) = nil, want *ConfigError")
	} else {
		var ce *ConfigError
		if !errors.As(err, &ce) || ce.Field != "Ptr" {
			t.Errorf("Unmarshal(withPtr) = %v, want *ConfigError on Ptr", err)
		}
	}

	// 跳过的不支持字段（deku:"-"）不应报错
	if err := Validate(withSkippedPtr{}); err != nil {
		t.Errorf("Validate(withSkippedPtr) = %v, want nil", err)
	}
}
