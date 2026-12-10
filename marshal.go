package bytes

import (
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
	"strconv"
)

// ErrSliceNil 表示切片为 nil，无法序列化。
var ErrSliceNil = errors.New("slice is nil")

// Marshal 将结构体序列化为字节数组。
//
// 语义约定：
//   - 字段默认使用大端序，字段自身的 deku:"endian=..." 优先；
//   - 未标注 bits 的 bool 按 1 字节编码，位域必须显式写 bits=1；
//   - count= 表达式必须引用同一结构体内的字段，且其值必须与实际元素个数一致；
//   - bytes=N 的 []byte 长度必须恰好为 N；
//   - 非末尾的切片/字符串字段必须显式声明 count= 或 bytes=（C1）；
//   - 自定义序列化类型必须用 deku:"bytes=N" 限定长度，或位于结构体的最后一个字段（D17）。
func Marshal(v interface{}) ([]byte, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Ptr {
		if rv.IsNil() {
			return nil, fmt.Errorf("bytes: cannot marshal a nil pointer")
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil, fmt.Errorf("bytes: expected struct, got %s", rv.Kind())
	}

	info, err := lookupTypeInfo(rv.Type())
	if err != nil {
		return nil, err
	}

	// D7: 非指针实参取一份可寻址副本，保证 Marshal(v) 与 Marshal(&v) 的输出完全一致。
	if !rv.CanAddr() && info.hasCustomMarshaler {
		cp := reflect.New(rv.Type()).Elem()
		cp.Set(rv)
		rv = cp
	}

	// 顶层结构体自身实现了 CustomMarshaler 时，直接使用它的输出。
	if custom, ok := customMarshalerOf(rv); ok {
		data, err := custom.MarshalBinary()
		if err != nil {
			return nil, err
		}
		return data, nil
	}

	ctx := &marshalCtx{
		info:   info,
		limits: GetLimits(),
	}
	ctx.path.index = -1
	ctx.bw.init()

	if err := marshalStruct(rv, ctx); err != nil {
		return nil, err
	}
	return ctx.bw.Bytes(), nil
}

// marshalCtx 保存一次序列化过程中的上下文。
type marshalCtx struct {
	bw     BitStreamWriter
	info   *typeInfo
	parent reflect.Value // 当前结构体，条件/计数表达式的取值来源
	path   pathTracker
	limits Limits
	depth  int
}

// marshalStruct 按字段顺序序列化一个结构体。
func marshalStruct(rv reflect.Value, ctx *marshalCtx) error {
	prevParent := ctx.parent
	ctx.parent = rv

	for _, f := range ctx.info.fields {
		if f.opts.Skip {
			// skip: 不参与序列化，也不占字节。
			continue
		}

		if f.opts.Pad > 0 {
			ctx.bw.align()
			ctx.bw.writeZeros(f.opts.Pad)
			continue
		}

		if f.cond != nil {
			ok, err := f.cond.eval(rv)
			if err != nil {
				return attachFieldPath(OpEncode, f.name, ctx.byteOffset(), ctx.bitOffset(), err)
			}
			if !ok {
				continue
			}
		}

		if err := marshalValue(rv.Field(f.index), f, ctx); err != nil {
			return attachFieldPath(OpEncode, f.name, ctx.byteOffset(), ctx.bitOffset(), err)
		}
	}

	ctx.parent = prevParent
	return nil
}

// byteOffset 返回当前已经写出的字节数，用于错误定位。
func (c *marshalCtx) byteOffset() int {
	return len(c.bw.data)
}

// bitOffset 返回当前已经写出的位数，用于错误定位。
func (c *marshalCtx) bitOffset() int64 {
	return int64(len(c.bw.data))*8 + int64(c.bw.bitPos)
}

// marshalValue 序列化一个字段的值。
func marshalValue(v reflect.Value, f *fieldInfo, ctx *marshalCtx) error {
	switch v.Kind() {
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		return marshalUint(v, f, ctx)
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int:
		return marshalInt(v, f, ctx)
	case reflect.Bool:
		return marshalBool(v, f, ctx)
	case reflect.Array:
		return marshalArray(v, f, ctx)
	case reflect.Slice:
		return marshalSlice(v, f, ctx)
	case reflect.Struct:
		return marshalStructValue(v, f, ctx)
	case reflect.String:
		return marshalString(v, f, ctx)
	default:
		return unsupportedKindError(v.Kind())
	}
}

// marshalUint 序列化无符号整数。
func marshalUint(v reflect.Value, f *fieldInfo, ctx *marshalCtx) error {
	value := v.Uint()

	if f.opts.Bits > 0 {
		// 位域：值必须放得下（D4）。
		if err := ctx.bw.WriteBits(uint(f.opts.Bits), value); err != nil {
			return fmt.Errorf("%w: %v", ErrValueOutOfRange, err)
		}
		return nil
	}

	ctx.bw.align()
	ctx.bw.writeUint(value, intSize(v.Type()), resolveEndian(f))
	return nil
}

// marshalInt 序列化有符号整数。
func marshalInt(v reflect.Value, f *fieldInfo, ctx *marshalCtx) error {
	value := v.Int()

	if f.opts.Bits > 0 {
		bits := uint(f.opts.Bits)
		min := -(int64(1) << (bits - 1))
		max := (int64(1) << (bits - 1)) - 1
		if value < min || value > max {
			return fmt.Errorf("%w: value %d does not fit in %d bits", ErrValueOutOfRange, value, bits)
		}
		return ctx.bw.WriteBits(bits, uint64(value)&((uint64(1)<<bits)-1))
	}

	ctx.bw.align()
	var unsigned uint64
	switch v.Type().Kind() {
	case reflect.Int8:
		unsigned = uint64(uint8(int8(value)))
	case reflect.Int16:
		unsigned = uint64(uint16(int16(value)))
	case reflect.Int32:
		unsigned = uint64(uint32(int32(value)))
	default:
		unsigned = uint64(value)
	}
	ctx.bw.writeUint(unsigned, intSize(v.Type()), resolveEndian(f))
	return nil
}

// marshalBool 序列化布尔值。
//
// 未标注 bits 时按 1 字节编码；位域必须显式写 bits=1。
func marshalBool(v reflect.Value, f *fieldInfo, ctx *marshalCtx) error {
	if f.opts.Bits > 0 {
		var value uint64
		if v.Bool() {
			value = 1
		}
		return ctx.bw.WriteBits(uint(f.opts.Bits), value)
	}

	ctx.bw.align()
	if v.Bool() {
		ctx.bw.data = append(ctx.bw.data, 1)
	} else {
		ctx.bw.data = append(ctx.bw.data, 0)
	}
	return nil
}

// marshalArray 序列化数组。
func marshalArray(v reflect.Value, f *fieldInfo, ctx *marshalCtx) error {
	length := v.Len()

	if f.count != nil {
		if err := checkCount(f.count, ctx.parent, length); err != nil {
			return err
		}
	}

	return marshalElements(v, f, ctx, length)
}

// marshalSlice 序列化切片。
func marshalSlice(v reflect.Value, f *fieldInfo, ctx *marshalCtx) error {
	if v.IsNil() {
		return ErrSliceNil
	}
	length := v.Len()

	// D2: count 字段的值必须与实际元素个数一致。
	if f.count != nil {
		if err := checkCount(f.count, ctx.parent, length); err != nil {
			return err
		}
	}

	if v.Type().Elem().Kind() == reflect.Uint8 {
		data := v.Bytes()
		if f.opts.Bytes > 0 && len(data) != f.opts.Bytes {
			// D5: 定长字段必须精确匹配，既不截断也不补零。
			return fmt.Errorf("length mismatch: the field declares bytes=%d but the value holds %d bytes", f.opts.Bytes, len(data))
		}
		ctx.bw.align()
		ctx.bw.data = append(ctx.bw.data, data...)
		return nil
	}

	return marshalElements(v, f, ctx, length)
}

// checkCount 校验 count= 表达式的取值与实际元素个数是否一致（D2）。
func checkCount(spec *countSpec, parent reflect.Value, length int) error {
	want, err := spec.eval(parent)
	if err != nil {
		return err
	}
	if want != length {
		return fmt.Errorf("%w: count expression %q yields %d but the field holds %d elements",
			ErrCountMismatch, spec.raw, want, length)
	}
	return nil
}

// marshalElements 逐个序列化数组/切片的元素。
func marshalElements(v reflect.Value, f *fieldInfo, ctx *marshalCtx, length int) error {
	elemType := v.Type().Elem()
	isStruct := elemType.Kind() == reflect.Struct

	prevPath, prevIndex := ctx.path.path, ctx.path.index
	ctx.path.path = ctx.path.childPath(f.name)
	ctx.path.index = -1

	for i := 0; i < length; i++ {
		if isStruct {
			elemPath := ctx.path.path + "[" + strconv.Itoa(i) + "]"
			if f.hasCustomMarshaler {
				custom, ok := customMarshalerOf(v.Index(i))
				if !ok || f.opts.Bytes == 0 {
					ctx.path.path, ctx.path.index = prevPath, prevIndex
					return fmt.Errorf("custom type in a slice requires deku:\"bytes=N\" to fix its length")
				}
				err := marshalCustom(v.Index(i), f, ctx, custom, true)
				if err != nil {
					ctx.path.path, ctx.path.index = prevPath, prevIndex
					return attachFieldPath(OpEncode, "["+strconv.Itoa(i)+"]", ctx.byteOffset(), ctx.bitOffset(), err)
				}
				continue
			}
			err := marshalStructElement(v.Index(i), f, ctx, elemPath)
			if err != nil {
				ctx.path.path, ctx.path.index = prevPath, prevIndex
				return attachFieldPath(OpEncode, "["+strconv.Itoa(i)+"]", ctx.byteOffset(), ctx.bitOffset(), err)
			}
			continue
		}

		ctx.path.index = i
		err := marshalValue(v.Index(i), f, ctx)
		ctx.path.index = -1
		if err != nil {
			ctx.path.path, ctx.path.index = prevPath, prevIndex
			return err
		}
	}

	ctx.path.path, ctx.path.index = prevPath, prevIndex
	return nil
}

// marshalStructValue 序列化一个结构体类型的字段。
func marshalStructValue(v reflect.Value, f *fieldInfo, ctx *marshalCtx) error {
	if f.hasCustomMarshaler {
		if custom, ok := customMarshalerOf(v); ok {
			return marshalCustom(v, f, ctx, custom, f.last)
		}
	}

	sub, err := f.structInfo()
	if err != nil {
		return err
	}
	if ctx.depth+1 > ctx.limits.MaxDepth {
		return fmt.Errorf("%w: maximum nesting depth %d exceeded", ErrTooDeep, ctx.limits.MaxDepth)
	}

	prevInfo, prevPath, prevIndex, prevDepth := ctx.info, ctx.path.path, ctx.path.index, ctx.depth

	ctx.info = sub
	ctx.path.path = ctx.path.childPath(f.name)
	ctx.path.index = -1
	ctx.depth++

	err = marshalStruct(v, ctx)

	ctx.info = prevInfo
	ctx.path.path, ctx.path.index, ctx.depth = prevPath, prevIndex, prevDepth
	return err
}

// marshalStructElement 序列化切片/数组中的结构体元素。
func marshalStructElement(v reflect.Value, f *fieldInfo, ctx *marshalCtx, elemPath string) error {
	sub, err := f.elemStructInfo()
	if err != nil {
		return err
	}
	if ctx.depth+1 > ctx.limits.MaxDepth {
		return fmt.Errorf("%w: maximum nesting depth %d exceeded", ErrTooDeep, ctx.limits.MaxDepth)
	}

	prevInfo, prevPath, prevIndex, prevDepth := ctx.info, ctx.path.path, ctx.path.index, ctx.depth

	ctx.info = sub
	ctx.path.path = elemPath
	ctx.path.index = -1
	ctx.depth++

	err = marshalStruct(v, ctx)

	ctx.info = prevInfo
	ctx.path.path, ctx.path.index, ctx.depth = prevPath, prevIndex, prevDepth
	return err
}

// marshalCustom 序列化自定义序列化类型（D17）。
//
// 标了 bytes=N 时输出长度必须恰好为 N；
// 没有标注长度时该字段必须是结构体的最后一个字段。
func marshalCustom(v reflect.Value, f *fieldInfo, ctx *marshalCtx, custom CustomMarshaler, last bool) error {
	data, err := custom.MarshalBinary()
	if err != nil {
		return err
	}

	if f.opts.Bytes > 0 {
		if len(data) != f.opts.Bytes {
			return fmt.Errorf("custom marshaller produced %d bytes, but the field declares bytes=%d", len(data), f.opts.Bytes)
		}
	} else if !last {
		return fmt.Errorf("custom type must be the last field of the struct: " +
			"please put it at the end of the struct or use deku:\"bytes=N\" to limit its length " +
			"(请放到结构体末尾或用 deku:\"bytes=N\" 限定长度)")
	}

	ctx.bw.align()
	ctx.bw.data = append(ctx.bw.data, data...)
	return nil
}

// marshalString 序列化字符串。
//
// 声明了 bytes=N 的字符串采用 C 风格的定长语义：
//   - 超出 N 字节报错（不截断）；
//   - 不足 N 字节零填充到 N 字节（定长文本的常见协议语义）。
//
// 注意：[]byte / [N]byte 仍然是严格等长（既不补零也不截断），
// 因为字节侧的精确长度本身有含义（校验和、UUID、魔数）。
func marshalString(v reflect.Value, f *fieldInfo, ctx *marshalCtx) error {
	str := v.String()
	ctx.bw.align()
	if f.opts.Bytes > 0 {
		if len(str) > f.opts.Bytes {
			return fmt.Errorf("length mismatch: the field declares bytes=%d but the value holds %d bytes", f.opts.Bytes, len(str))
		}
		// 不足时零填充到声明长度。
		ctx.bw.data = append(ctx.bw.data, str...)
		for i := len(str); i < f.opts.Bytes; i++ {
			ctx.bw.data = append(ctx.bw.data, 0)
		}
		return nil
	}
	ctx.bw.writeCString(str)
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

// resolveEndian 计算字段实际使用的字节序。
//
// 字段自身的 endian= 优先；没有声明时使用默认的大端序。
// endian=native 按运行时判断（D9）。
// 位域没有字节序（C8）。
func resolveEndian(f *fieldInfo) ByteOrder {
	if f.opts.HasEndian {
		if f.opts.Endian == NativeEndian {
			return nativeByteOrder()
		}
		return f.opts.Endian
	}
	return BigEndian
}

// nativeIsLittle 报告本机的原生字节序是否是小端。
var nativeIsLittle = func() bool {
	var b [2]byte
	binary.NativeEndian.PutUint16(b[:], 0x0102)
	// 小端先写低位字节：0x0102 -> [0x02 0x01]
	return b[0] == 0x02
}()

// nativeByteOrder 返回本机的原生字节序。
func nativeByteOrder() ByteOrder {
	if nativeIsLittle {
		return LittleEndian
	}
	return BigEndian
}

// unsupportedKindError 返回不支持的类型的错误信息。
//
// 指针字段单独提示：v1 不支持，计划 v1.1 支持可选指针字段 *T。
func unsupportedKindError(kind reflect.Kind) error {
	if kind == reflect.Ptr {
		return errors.New("pointer field is not supported in v1 (指针字段 v1 不支持); optional pointer fields *T are planned for v1.1")
	}
	return fmt.Errorf("unsupported kind: %s", kind)
}

// intSize 返回整数类型占用的字节数。
func intSize(t reflect.Type) int {
	switch t.Kind() {
	case reflect.Int8, reflect.Uint8, reflect.Bool:
		return 1
	case reflect.Int16, reflect.Uint16:
		return 2
	case reflect.Int32, reflect.Uint32:
		return 4
	default:
		return 8
	}
}

// staticElemSize 返回元素类型的固定字节数，0 表示大小不固定。
func staticElemSize(t reflect.Type) int {
	switch t.Kind() {
	case reflect.Bool, reflect.Int8, reflect.Uint8:
		return 1
	case reflect.Int16, reflect.Uint16:
		return 2
	case reflect.Int32, reflect.Uint32:
		return 4
	case reflect.Int64, reflect.Uint64, reflect.Int, reflect.Uint:
		return 8
	default:
		return 0
	}
}
