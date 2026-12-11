// Package plan 把一个结构体类型编译成只读的布局描述（“计划”）。
//
// 计划只由类型决定（字段顺序 + deku 标签 + 字段类型），不含任何 per-call 策略
// （字节序默认值、长度上限等走 Option）。构建即校验：标签写错、引用了别的结构体
// 的字段、违反 C1/C8/R12 等，都以 *Error 返回，调用方（根包）转成公开的
// *deku.ConfigError。
//
// 本包不 import 根包：自定义序列化接口通过 Custom 注入，字节序枚举有自己的
// 副本（tag.ByteOrder），由根包在绑定计划时转换。
//
// v1 的条件/计数表达式（cond=/count=）也在这里解析并绑定；更丰富的表达式
// （字段间比较与算术）属于 v1.1 的 internal/expr。
package plan

import (
	"fmt"
	"reflect"

	"github.com/teafull/deku/internal/tag"
)

// Custom 描述库的自定义序列化接口。
type Custom struct {
	// Marshaler 是编码接口的类型，例如 reflect.TypeOf((*bytes.CustomMarshaler)(nil)).Elem()。
	Marshaler reflect.Type
	// Unmarshaler 是解码接口的类型。
	Unmarshaler reflect.Type
}

// EndianMode 表示一个整字节字段的字节序从哪里来。
type EndianMode uint8

const (
	// InheritEndian 表示字段与结构体都没有声明 endian=，使用 per-call Option 的默认值。
	InheritEndian EndianMode = iota
	// BigEndian 表示显式（字段级或结构体级）大端。
	BigEndian
	// LittleEndian 表示显式（字段级或结构体级）小端。
	LittleEndian
)

// Field 描述结构体中一个参与编解码的字段。
type Field struct {
	// Index 是字段在 reflect.Struct 里的下标。
	Index int
	// Name 是字段名，用于错误路径。
	Name string
	// Type 是字段类型。
	Type reflect.Type
	// Opts 是解析后的标签选项。
	Opts tag.Options

	// Endian 是整字节字段的字节序来源：字段级显式值优先，其次是结构体级 endian=，
	// 都没有则继承 per-call 的 Option。位域字段忽略它（C8：位域一律 MSB-first）。
	Endian EndianMode

	// Cond / Count 是解析并绑定好的条件 / 计数表达式，未声明时为 nil。
	Cond  *Cond
	Count *Count

	// Last 表示该字段是所属结构体的最后一个非 skip 导出字段（C1 / D17 共用的判定）。
	Last bool

	// CustomMarshaler / CustomUnmarshaler 表示字段类型自身实现了自定义序列化接口。
	CustomMarshaler   bool
	CustomUnmarshaler bool
	// HasCustomMarshaler 表示字段类型（含嵌套类型）实现了自定义编码接口，
	// 调用方据此决定是否要让值可寻址（D7）。
	HasCustomMarshaler bool
}

// Struct 描述一个结构体类型的布局。
type Struct struct {
	// Type 是结构体类型。
	Type reflect.Type
	// Fields 是参与编解码的导出字段（含 skip 的字段，按声明顺序）。
	Fields []Field
	// Endian 是结构体级 endian=（由空白字段 `_` 携带）；InheritEndian 表示没有声明。
	Endian EndianMode

	// HasCustomMarshaler 表示该类型（含嵌套类型）实现了自定义编码接口。
	HasCustomMarshaler bool
	// CustomMarshaler / CustomUnmarshaler 表示类型自身实现了自定义序列化接口。
	CustomMarshaler   bool
	CustomUnmarshaler bool
}

// Error 是计划构建阶段的配置错误。
//
// 根包把它转换成公开的 *deku.ConfigError；这里不带 "deku: " 前缀。
type Error struct {
	Type  reflect.Type
	Field string
	Msg   string
}

func (e *Error) Error() string {
	var b []byte
	b = append(b, "invalid deku tag"...)
	if e.Type != nil {
		b = append(b, " in "...)
		b = append(b, e.Type.String()...)
		if e.Field != "" {
			b = append(b, '.')
			b = append(b, e.Field...)
		}
	}
	b = append(b, ": "...)
	b = append(b, e.Msg...)
	return string(b)
}

// Describe 解析结构体类型 t 的布局：逐字段解析标签、绑定 cond=/count=、
// 做所有不依赖运行时数据的校验。t 必须是 struct。
func Describe(t reflect.Type, custom Custom) (*Struct, error) {
	s := &Struct{Type: t}

	seen := make(map[reflect.Type]bool)
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)

		// 结构体级标签：由空白字段 `_` 携带，不参与编解码。
		if tag.IsStructLevel(sf) {
			if s.Endian != InheritEndian {
				return nil, &Error{Type: t, Field: sf.Name,
					Msg: "the struct-level endian is declared more than once"}
			}
			bo, err := tag.ParseStructLevel(sf)
			if err != nil {
				return nil, &Error{Type: t, Field: sf.Name, Msg: err.Error()}
			}
			s.Endian = endianModeOf(bo)
			continue
		}

		if !sf.IsExported() {
			// 非导出字段不参与序列化。
			continue
		}

		isCustom := implements(sf.Type, custom.Marshaler) || implements(sf.Type, custom.Unmarshaler)
		opts, err := tag.Parse(sf, isCustom)
		if err != nil {
			return nil, &Error{Type: t, Field: sf.Name, Msg: err.Error()}
		}

		f := Field{
			Index:              i,
			Name:               sf.Name,
			Type:               sf.Type,
			Opts:               opts,
			Endian:             s.Endian,
			CustomMarshaler:    implements(sf.Type, custom.Marshaler),
			CustomUnmarshaler:  implements(sf.Type, custom.Unmarshaler),
			HasCustomMarshaler: typeHasCustomMarshaler(sf.Type, custom.Marshaler, seen),
		}
		if opts.HasEndian {
			// 字段级显式值优先于结构体级继承。
			f.Endian = endianModeOf(opts.Endian)
		}

		if opts.Condition != "" {
			spec, err := ParseCond(t, opts.Condition)
			if err != nil {
				return nil, &Error{Type: t, Field: sf.Name, Msg: err.Error()}
			}
			f.Cond = spec
		}

		if opts.Count != "" {
			spec, err := ParseCount(t, opts.Count)
			if err != nil {
				return nil, &Error{Type: t, Field: sf.Name, Msg: err.Error()}
			}
			f.Count = spec
		}

		if opts.Bits > 0 {
			limit := bitsLimit(sf.Type)
			if limit < 0 {
				return nil, &Error{Type: t, Field: sf.Name,
					Msg: fmt.Sprintf("bits= is only supported for integer and boolean fields, got %s", sf.Type)}
			}
			if opts.Bits > limit {
				return nil, &Error{Type: t, Field: sf.Name,
					Msg: fmt.Sprintf("bits=%d exceeds the %d bit width of %s", opts.Bits, limit, sf.Type)}
			}
		}

		if opts.Bytes > 0 && sf.Type.Kind() == reflect.Array && sf.Type.Len() != opts.Bytes {
			return nil, &Error{Type: t, Field: sf.Name,
				Msg: fmt.Sprintf("bytes=%d does not match the array length %d", opts.Bytes, sf.Type.Len())}
		}

		s.Fields = append(s.Fields, f)
	}

	for i := len(s.Fields) - 1; i >= 0; i-- {
		if !s.Fields[i].Opts.Skip {
			s.Fields[i].Last = true
			break
		}
	}

	// C1: 非末尾的切片/字符串字段必须显式声明长度，否则会吞掉后续字段。
	for _, f := range s.Fields {
		if f.Opts.Skip || f.Last {
			continue
		}
		switch f.Type.Kind() {
		case reflect.Slice, reflect.String:
		default:
			continue
		}
		if f.Opts.Bytes == 0 && f.Opts.Count == "" {
			return nil, &Error{Type: t, Field: f.Name,
				Msg: "a slice or string field that is not the last field of the struct must declare " +
					"deku:\"count=...\" or deku:\"bytes=N\" to fix its length"}
		}
	}

	// 不支持的字段类型在计划期直接报 ConfigError，避免延迟到运行期。
	// 对 slice/array 递归校验元素类型，直到叶子类型。
	for _, f := range s.Fields {
		if f.Opts.Skip || f.CustomMarshaler || f.CustomUnmarshaler {
			continue
		}
		if msg := checkSupportedFieldType(f.Type, custom); msg != "" {
			return nil, &Error{
				Type:  t,
				Field: f.Name,
				Msg:   msg,
			}
		}
	}

	s.HasCustomMarshaler = typeHasCustomMarshaler(t, custom.Marshaler, make(map[reflect.Type]bool))
	s.CustomMarshaler = implements(t, custom.Marshaler)
	s.CustomUnmarshaler = implements(t, custom.Unmarshaler)
	return s, nil
}

// checkSupportedFieldType 递归校验字段类型及其切片/数组元素类型是否在 v1 支持集合内。
// 返回空字符串表示合法，否则返回错误消息。
func checkSupportedFieldType(ft reflect.Type, custom Custom) string {
	for ft.Kind() == reflect.Slice || ft.Kind() == reflect.Array {
		ft = ft.Elem()
		if implements(ft, custom.Marshaler) || implements(ft, custom.Unmarshaler) {
			return ""
		}
	}
	if !isSupportedFieldKind(ft.Kind()) {
		if ft.Kind() == reflect.Ptr {
			return "pointer field is not supported in v1 (指针字段 v1 不支持); optional pointer fields *T are planned for v1.1"
		}
		return fmt.Sprintf("unsupported kind: %s", ft.Kind())
	}
	return ""
}

// isSupportedFieldKind 报告字段的 reflect.Kind 是否在 v1 支持的内置类型集合内。
func isSupportedFieldKind(k reflect.Kind) bool {
	switch k {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64,
		reflect.String,
		reflect.Slice, reflect.Array,
		reflect.Struct:
		return true
	default:
		return false
	}
}

// endianModeOf 把标签里的字节序换算成 EndianMode（native 按运行时解析）。
func endianModeOf(bo tag.ByteOrder) EndianMode {
	switch bo {
	case tag.BigEndian:
		return BigEndian
	case tag.LittleEndian:
		return LittleEndian
	default: // tag.NativeEndian
		if tag.NativeIsLittle {
			return LittleEndian
		}
		return BigEndian
	}
}

// bitsLimit 返回该类型允许的最大位宽，-1 表示该类型不支持位域。
func bitsLimit(t reflect.Type) int {
	switch t.Kind() {
	case reflect.Bool:
		// bool 默认按 1 字节编码，位域最多 8 位。
		return 8
	case reflect.Int8, reflect.Uint8:
		return 8
	case reflect.Int16, reflect.Uint16:
		return 16
	case reflect.Int32, reflect.Uint32:
		return 32
	case reflect.Int64, reflect.Uint64:
		return 64
	case reflect.Int, reflect.Uint:
		return int(t.Size()) * 8
	default:
		return -1
	}
}

// implements 判断结构体类型是否实现了给定的自定义序列化接口（值或指针接收者均可）。
func implements(t reflect.Type, iface reflect.Type) bool {
	if iface == nil || t.Kind() != reflect.Struct {
		return false
	}
	return t.Implements(iface) || reflect.PointerTo(t).Implements(iface)
}

// typeHasCustomMarshaler 判断类型（含嵌套类型）是否实现了自定义编码接口。
func typeHasCustomMarshaler(t reflect.Type, iface reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true

	if implements(t, iface) {
		return true
	}

	switch t.Kind() {
	case reflect.Ptr, reflect.Slice, reflect.Array:
		return typeHasCustomMarshaler(t.Elem(), iface, seen)
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if typeHasCustomMarshaler(t.Field(i).Type, iface, seen) {
				return true
			}
		}
	}
	return false
}
