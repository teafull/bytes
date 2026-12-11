package bytes

import (
	"fmt"
	"io"
	"reflect"

	"github.com/teafull/bytes/internal/plan"
)

// 编解码闭包：由计划为每个字段生成，三个入口（Marshal / Unmarshal / Decoder）
// 都只通过它们读写值。闭包在构建计划时一次性生成，之后只读、并发安全。
//
//   - encFunc 把 v 写进 st；v 的类型与绑定时的一致。
//   - decFunc 从 st 读取并填充 v。
type (
	encFunc func(st *encState, v reflect.Value) error
	decFunc func(st *decState, v reflect.Value) error
)

// buildCodec 为类型 typ（在字段选项 f 下）生成值编解码闭包。
//
// 同一对闭包既用于字段本身，也用于切片/数组里的标量元素——与 ① 的语义一致：
// 元素沿用字段的 bits= / endian= / bytes= 选项。
// 结构体类型不在这里处理：结构体字段走 structFieldCodec（需要计划），
// 结构体元素走计划嵌套（见 bind）。
func buildCodec(typ reflect.Type, f *fieldInfo) (encFunc, decFunc) {
	switch typ.Kind() {
	case reflect.Slice, reflect.Array:
		var elemEnc encFunc
		var elemDec decFunc
		if typ.Elem().Kind() != reflect.Struct {
			elemEnc, elemDec = buildCodec(typ.Elem(), f)
		}
		f.elemEnc, f.elemDec = elemEnc, elemDec
		return buildEncCodec(typ, f, elemEnc), buildDecCodec(typ, f, elemDec)
	default:
		return buildEncCodec(typ, f, nil), buildDecCodec(typ, f, nil)
	}
}

// structFieldCodec 生成结构体类型字段的闭包。
//
// 实现了自定义序列化接口的结构体走自定义路径（D17 契约：bytes=N 限定长度，
// 或者必须是结构体的最后一个字段）；其余按嵌套计划编码，并计入嵌套深度。
func structFieldCodec(f *fieldInfo) (encFunc, decFunc) {
	enc := func(st *encState, v reflect.Value) error {
		if f.hasCustomMarshaler {
			if custom, ok := customMarshalerOf(v); ok {
				return encodeCustom(st, f, custom)
			}
		}
		if st.depth >= st.cfg.MaxDepth {
			return fmt.Errorf("%w: maximum nesting depth %d exceeded", ErrTooDeep, st.cfg.MaxDepth)
		}
		st.depth++
		err := st.encodeStruct(f.sub, v)
		st.depth--
		return err
	}
	dec := func(st *decState, v reflect.Value) error {
		if f.hasCustomUnmarshaler {
			if custom, ok := customUnmarshalerOf(v); ok {
				return decodeCustom(st, f, custom)
			}
		}
		if st.depth >= st.cfg.MaxDepth {
			return fmt.Errorf("%w: maximum nesting depth %d exceeded", ErrTooDeep, st.cfg.MaxDepth)
		}
		st.depth++
		err := st.decodeStruct(f.sub, v)
		st.depth--
		return err
	}
	return enc, dec
}

// unsupportedKindError 返回不支持的类型的错误信息。
//
// 指针字段单独提示：v1 不支持，计划 v1.1 支持可选指针字段 *T。
func unsupportedKindError(kind reflect.Kind) error {
	if kind == reflect.Ptr {
		return fmt.Errorf("pointer field is not supported in v1 (指针字段 v1 不支持); optional pointer fields *T are planned for v1.1")
	}
	return fmt.Errorf("unsupported kind: %s", kind)
}

// encUnsupported / decUnsupported 是不支持的类型对应的闭包：错误在第一次用到时报出。
func encUnsupported(kind reflect.Kind) encFunc {
	return func(st *encState, v reflect.Value) error { return unsupportedKindError(v.Kind()) }
}

func decUnsupported(kind reflect.Kind) decFunc {
	return func(st *decState, v reflect.Value) error { return unsupportedKindError(v.Kind()) }
}

// checkCount 校验 count= 表达式的取值与实际元素个数是否一致（D2）。
func checkCount(spec *plan.Count, parent reflect.Value, length int) error {
	want, err := spec.Eval(parent)
	if err != nil {
		return err
	}
	if want != length {
		return fmt.Errorf("%w: count expression %q yields %d but the field holds %d elements",
			ErrCountMismatch, spec.Raw(), want, length)
	}
	return nil
}

// customMarshalerOf 取出结构体值上的 CustomMarshaler 实现。
func customMarshalerOf(v reflect.Value) (CustomMarshaler, bool) {
	if !v.CanAddr() {
		return nil, false
	}
	custom, ok := v.Addr().Interface().(CustomMarshaler)
	return custom, ok
}

// customUnmarshalerOf 取出结构体值上的 CustomUnmarshaler 实现。
func customUnmarshalerOf(v reflect.Value) (CustomUnmarshaler, bool) {
	if !v.CanAddr() {
		return nil, false
	}
	custom, ok := v.Addr().Interface().(CustomUnmarshaler)
	return custom, ok
}

// errCustomNotLast 是“未标 bytes= 的自定义类型字段不在结构体末尾”时的错误（D17/R12）。
var errCustomNotLast = fmt.Errorf("custom type must be the last field of the struct: " +
	"please put it at the end of the struct or use deku:\"bytes=N\" to limit its length " +
	"(请放到结构体末尾或用 deku:\"bytes=N\" 限定长度)")

// encodeCustom 编码自定义序列化类型的字段（D17）。
//
// 标了 bytes=N 时输出长度必须恰好为 N；没有标注长度时该字段必须是结构体的最后一个字段。
func encodeCustom(st *encState, f *fieldInfo, custom CustomMarshaler) error {
	data, err := custom.MarshalBinary()
	if err != nil {
		return err
	}

	if n := f.opts.Bytes; n > 0 {
		if len(data) != n {
			return fmt.Errorf("custom marshaller produced %d bytes, but the field declares bytes=%d", len(data), n)
		}
	} else if !f.last {
		return errCustomNotLast
	}

	st.out = append(st.out, data...)
	st.nbits = 0
	return nil
}

// decodeCustom 反序列化自定义序列化类型的字段（D17）。
//
// 标了 bytes=N 时读取恰好 N 字节；输入不足时必须报错（不截断、不补零）。
// 没有标注长度时该字段必须是结构体的最后一个字段，此时消费剩余全部字节。
func decodeCustom(st *decState, f *fieldInfo, custom CustomUnmarshaler) error {
	n := f.opts.Bytes
	if n == 0 {
		if !f.last {
			return errCustomNotLast
		}
		data, err := st.readRest()
		if err != nil {
			return err
		}
		return custom.UnmarshalBinary(data)
	}
	if n > st.cfg.MaxElements {
		return fmt.Errorf("%w: field length %d exceeds the configured limit %d",
			ErrTooManyElements, n, st.cfg.MaxElements)
	}
	byteOff, bitOff := st.mark()
	st.nbits = 0
	// 先校验后分配：输入不足时直接报错，不分配。
	if avail := st.remainingBits(); avail >= 0 && int64(n)*8 > avail {
		return newFieldError(OpDecode, "", byteOff, bitOff,
			"unexpected EOF", n, int(avail/8), io.ErrUnexpectedEOF)
	}
	buf, got, err := st.readByteSlice(n, lengthFixed)
	if err != nil {
		return st.eofField(err, byteOff, bitOff, n, got)
	}
	return custom.UnmarshalBinary(buf)
}
