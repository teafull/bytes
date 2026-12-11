package deku

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/teafull/deku/internal/tag"
)

// TestTypeAliasByteOrder 验证 ByteOrder 是 internal/tag 对应类型的别名。
func TestTypeAliasByteOrder(t *testing.T) {
	if reflect.TypeOf(BigEndian) != reflect.TypeOf(tag.BigEndian) {
		t.Fatalf("ByteOrder is not an alias of tag.ByteOrder: %v vs %v",
			reflect.TypeOf(BigEndian), reflect.TypeOf(tag.BigEndian))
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

type topLevelCustomPacket struct {
	Raw []byte
}

func (p *topLevelCustomPacket) UnmarshalBinary(data []byte) error {
	p.Raw = append([]byte(nil), data...)
	return nil
}

// TestTopLevelCustomTypeUnboundedDecodeReturnsFieldError 验证白名单第 4 项：
// 顶层自定义类型在无界流上 Decode 的报错包成 *FieldError。
func TestTopLevelCustomTypeUnboundedDecodeReturnsFieldError(t *testing.T) {
	dec := NewDecoder(bytes.NewReader([]byte{0x01, 0x02}))
	var pkt topLevelCustomPacket
	err := dec.Decode(&pkt)
	if err == nil {
		t.Fatalf("Decode on unbounded stream succeeded, want *FieldError")
	}
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("Decode error = %T (%v), want *FieldError", err, err)
	}
	if fe.Op != OpDecode {
		t.Errorf("FieldError.Op = %v, want %v", fe.Op, OpDecode)
	}
	if !strings.Contains(err.Error(), "unbounded stream") {
		t.Errorf("error = %q, want it to mention unbounded stream", err.Error())
	}
}

// TestSetGetLimitsFallbackBehavior 验证白名单第 5 项：
// SetLimits/GetLimits 保留为 Option 的默认回退，行为不变，显式 Option 优先级更高。
func TestSetGetLimitsFallbackBehavior(t *testing.T) {
	orig := GetLimits()
	defer SetLimits(orig)

	SetLimits(Limits{MaxCollectionLen: 2, MaxDepth: orig.MaxDepth})
	if got := GetLimits().MaxCollectionLen; got != 2 {
		t.Fatalf("GetLimits().MaxCollectionLen = %d, want 2", got)
	}

	type pkt struct {
		N    uint8
		Data []uint8 `deku:"count=N"`
	}
	raw := []byte{3, 0xaa, 0xbb, 0xcc}

	// 不传 Option 时回退到全局 SetLimits
	var p pkt
	if _, err := Unmarshal(raw, &p); !errors.Is(err, ErrTooManyElements) {
		t.Fatalf("Unmarshal without Option error = %v, want ErrTooManyElements", err)
	}

	// 显式传入 WithMaxElements 覆盖全局回退
	if _, err := Unmarshal(raw, &p, WithMaxElements(4)); err != nil {
		t.Fatalf("Unmarshal with WithMaxElements(4) error = %v, want nil", err)
	}
	if len(p.Data) != 3 {
		t.Errorf("len(p.Data) = %d, want 3", len(p.Data))
	}
}

// TestRecursiveElementKindValidation 验证对 slice/array 元素类型的递归校验：
// 1. 嵌套容器 [][]int 允许且往返正常；
// 2. []map[string]int、[]*uint16、[]chan int 在计划期直接返回 *ConfigError。
func TestRecursiveElementKindValidation(t *testing.T) {
	t.Run("nested slice [][]int roundtrip", func(t *testing.T) {
		type nestedInt struct {
			Count uint8
			Rows  [][]int `deku:"count=Count"`
		}
		if err := Validate(nestedInt{}); err != nil {
			t.Fatalf("Validate([][]int) = %v, want nil", err)
		}
		orig := nestedInt{Count: 2, Rows: [][]int{{1, 2}, {3, 4}}}
		data, err := Marshal(orig)
		if err != nil {
			t.Fatalf("Marshal([][]int) failed: %v", err)
		}
		var got nestedInt
		if _, err := Unmarshal(data, &got); err != nil {
			t.Fatalf("Unmarshal([][]int) failed: %v", err)
		}
		if !reflect.DeepEqual(got, orig) {
			t.Fatalf("roundtrip mismatch: got %+v, want %+v", got, orig)
		}
	})

	for _, tc := range []struct {
		name      string
		val       any
		wantField string
		wantMsg   string
	}{
		{
			name: "slice of map",
			val: struct {
				Items []map[string]int
			}{},
			wantField: "Items",
			wantMsg:   "unsupported kind: map",
		},
		{
			name: "slice of pointer",
			val: struct {
				Items []*uint16
			}{},
			wantField: "Items",
			wantMsg:   "pointer field is not supported",
		},
		{
			name: "slice of chan",
			val: struct {
				Items []chan int
			}{},
			wantField: "Items",
			wantMsg:   "unsupported kind: chan",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.val)
			var ce *ConfigError
			if !errors.As(err, &ce) {
				t.Fatalf("Validate(%s) = %v, want *ConfigError", tc.name, err)
			}
			if ce.Field != tc.wantField {
				t.Errorf("ConfigError.Field = %q, want %q", ce.Field, tc.wantField)
			}
			if !strings.Contains(ce.Msg, tc.wantMsg) {
				t.Errorf("ConfigError.Msg = %q, want to contain %q", ce.Msg, tc.wantMsg)
			}
		})
	}
}
