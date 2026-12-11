package bytes

import (
	"errors"
	"fmt"
	"reflect"
)

// minOutCapacity 是输出缓冲的最小初始容量：变长报文（切片/字符串/条件字段）的长度
// 只能估算，给一个小小的余量，绝大多数小报文一次分配就够。
const minOutCapacity = 64

// ErrSliceNil 表示切片为 nil，无法序列化。
var ErrSliceNil = errors.New("slice is nil")

// Marshal 将结构体序列化为字节数组。
//
// 语义约定：
//   - 字段默认使用大端序，字段自身的 deku:"endian=..." 优先，其次是结构体级 endian=，
//     都没有声明时用 WithEndian（默认大端）；
//   - 未标注 bits 的 bool 按 1 字节编码，位域必须显式写 bits=1；
//   - count= 表达式必须引用同一结构体内的字段，且其值必须与实际元素个数一致；
//   - bytes=N 的 []byte 长度必须恰好为 N；
//   - 非末尾的切片/字符串字段必须显式声明 count= 或 bytes=（C1）；
//   - 自定义序列化类型必须用 deku:"bytes=N" 限定长度，或位于结构体的最后一个字段（D17）。
//
// 顶层只接受结构体或指向结构体的指针（C9）。opts 是本次调用的策略，见 Option。
func Marshal(v any, opts ...Option) ([]byte, error) {
	return MarshalAppend(nil, v, opts...)
}

// MarshalAppend 把 v 的编码追加到 dst 末尾，返回追加后的切片。
//
// 与 Marshal 相比少一次输出缓冲的分配（dst 余量足够时）。出错时返回的切片与 dst 相同。
func MarshalAppend(dst []byte, v any, opts ...Option) ([]byte, error) {
	p, rv, err := planFor(v)
	if err != nil {
		return dst, err
	}
	rv = addressableForCustom(rv, p)

	st := getEncState(defaultConfig())
	if len(opts) > 0 {
		if err := applyOptions(&st.cfg, opts); err != nil {
			putEncState(st)
			return dst, err
		}
		st.little = st.cfg.isLittle()
	}
	out, err := st.encodeTop(p, rv, dst)
	putEncState(st)
	return out, err
}

// ValidateMode 指定 ValidateFor 的校验目标入口。
type ValidateMode int

const (
	// ValidateDefault 校验结构体是否可用于有界入口（Marshal / Unmarshal / DecodeFrame）。
	ValidateDefault ValidateMode = iota
	// ValidateStream 校验结构体是否可用于无界流入口（Decoder.Decode）：
	// 除常规计划校验外，还拒绝末尾无 count=/bytes= 的切片以及无 bytes= 的自定义类型。
	ValidateStream
)

// Validate 只构建 v 的计划、不做编码：tag 写错、cond=/count= 引用了别的结构体的字段、
// 违反 C1/C8/D17 契约等问题在这里提前暴露，返回 *ConfigError。
//
// 接受的值与 Marshal 相同：结构体，或指向结构体的指针。
// v1 支持的字段类型：bool、定宽有/无符号整数（int8..64/uint8..64/int/uint）、
// float32/float64、string、切片、数组、嵌套结构体以及实现了 CustomMarshaler/CustomUnmarshaler 的类型；
// 不受支持的字段类型（如指针 *T、map、chan、func、interface）目前在编解码期报错。
//
// 三种解码入口对“末尾无 count=/bytes= 字段”的语义对照（R1）：
//
//	入口              输入边界        末尾无长度声明的 []byte / 自定义类型
//	Unmarshal         有界输入切片    允许（读输入剩余全部字节）
//	DecodeFrame       有界帧体        允许（读帧体剩余全部字节）
//	Decoder.Decode    无界流          报错（流结束不是帧边界，请声明 count=/bytes= 或改用 DecodeFrame）
//
// 若结构体将用于无界流 Decoder.Decode，请在 init/测试中调用 ValidateFor(v, ValidateStream) 提前暴露问题。
func Validate(v any) error {
	return ValidateFor(v, ValidateDefault)
}

// ValidateFor 按指定的 mode 校验 v 的计划，返回 *ConfigError。
func ValidateFor(v any, mode ValidateMode) error {
	p, _, err := planFor(v)
	if err != nil {
		return err
	}
	if mode == ValidateStream {
		return validateStreamPlan(p, make(map[reflect.Type]bool))
	}
	return nil
}

func validateStreamPlan(p *typeInfo, seen map[reflect.Type]bool) error {
	if seen[p.typ] {
		return nil
	}
	seen[p.typ] = true

	if p.customUnmarshaler {
		return &ConfigError{
			Type: p.typ,
			Msg:  "cannot decode a custom type without a frame boundary on an unbounded stream; use Decoder.DecodeFrame",
		}
	}
	for _, f := range p.fields {
		if f.flags&fSkip != 0 {
			continue
		}
		if f.typ.Kind() == reflect.Slice && f.opts.Bytes == 0 && f.count == nil {
			return &ConfigError{
				Type:  p.typ,
				Field: f.name,
				Msg:   "cannot decode a slice without count=/bytes= on an unbounded stream; use Decoder.DecodeFrame or declare count=/bytes=",
			}
		}
		if f.hasCustomUnmarshaler {
			if f.opts.Bytes == 0 {
				return &ConfigError{
					Type:  p.typ,
					Field: f.name,
					Msg:   "cannot decode a custom field without bytes= on an unbounded stream; use Decoder.DecodeFrame or declare bytes=N",
				}
			}
			continue
		}
		if f.sub != nil {
			if err := validateStreamPlan(f.sub, seen); err != nil {
				return err
			}
		}
		if f.elem != nil {
			if err := validateStreamPlan(f.elem, seen); err != nil {
				return err
			}
		}
	}
	return nil
}

// planFor 解析顶层实参并取出它的计划。
func planFor(v any) (*typeInfo, reflect.Value, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Ptr {
		if rv.IsNil() {
			return nil, rv, fmt.Errorf("bytes: cannot marshal a nil pointer")
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil, rv, fmt.Errorf("bytes: expected struct, got %s", rv.Kind())
	}

	p, err := lookupTypeInfo(rv.Type())
	if err != nil {
		return nil, rv, err
	}
	return p, rv, nil
}

// addressableForCustom 在类型（含嵌套）使用了自定义序列化、而传入的值不可寻址时，
// 取一份可寻址副本（D7：Marshal(v) 与 Marshal(&v) 的输出必须完全一致）。
func addressableForCustom(rv reflect.Value, p *typeInfo) reflect.Value {
	if rv.CanAddr() || !p.hasCustomMarshaler {
		return rv
	}
	cp := reflect.New(rv.Type()).Elem()
	cp.Set(rv)
	return cp
}

// decodeTarget 解析 Unmarshal / Decode 的目标实参并取出它的计划。
func decodeTarget(v any) (*typeInfo, reflect.Value, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return nil, rv, errors.New("bytes: must pass a non-nil pointer")
	}
	rv = rv.Elem()
	if rv.Kind() != reflect.Struct {
		return nil, rv, fmt.Errorf("bytes: expected struct, got %s", rv.Kind())
	}

	p, err := lookupTypeInfo(rv.Type())
	if err != nil {
		return nil, rv, err
	}
	return p, rv, nil
}

// encodeTop 编码一个顶层值到 st.out；base 是 st.out 的原有内容（可以为空）。
//
// 出错时返回 base，调用方拿到的缓冲与编码前完全一样——绝不会有半帧输出。
func (st *encState) encodeTop(p *typeInfo, v reflect.Value, base []byte) ([]byte, error) {
	st.out = prepareOut(base, p.minBytes)

	// 顶层结构体自身实现了 CustomMarshaler 时，直接使用它的输出。
	if p.customMarshaler {
		if custom, ok := customMarshalerOf(v); ok {
			data, err := custom.MarshalBinary()
			if err != nil {
				return base, err
			}
			st.out = append(st.out, data...)
			return st.out, nil
		}
	}

	if err := st.encodeStruct(p, v); err != nil {
		return base, err
	}
	return st.out, nil
}

// prepareOut 为一次编码准备输出缓冲：保留 base 的内容，并至少再留出 minBytes 的余量。
func prepareOut(base []byte, minBytes int) []byte {
	if cap(base)-len(base) >= minBytes {
		return base
	}
	n := len(base) + minBytes
	if n < minOutCapacity {
		n = minOutCapacity
	}
	buf := make([]byte, len(base), n)
	copy(buf, base)
	return buf
}
