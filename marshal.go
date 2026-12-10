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

// Validate 只构建 v 的计划、不做编码：tag 写错、cond=/count= 引用了别的结构体的字段、
// 违反 C1/C8/D17 契约等问题在这里提前暴露，返回 *ConfigError。
//
// 接受的值与 Marshal 相同：结构体，或指向结构体的指针。
func Validate(v any) error {
	_, _, err := planFor(v)
	return err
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
