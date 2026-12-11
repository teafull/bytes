package deku

import (
	"reflect"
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
