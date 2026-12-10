package bytes

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
)

// Unmarshal 从字节数组反序列化到结构体，返回消耗的字节数。
//
// 与 Marshal 对称的行为约定见 Marshal 的注释。
func Unmarshal(data []byte, v interface{}) (int, error) {
	bits, err := unmarshalData(data, v)
	return bits / 8, err
}

// UnmarshalBits 与 Unmarshal 相同，但返回消耗的位数（D8）。
//
// 错误信息里的偏移同样可以给出 bit 级定位。
func UnmarshalBits(data []byte, v interface{}) (int, error) {
	return unmarshalData(data, v)
}

// unmarshalData 执行反序列化，返回消耗的位数。
func unmarshalData(data []byte, v interface{}) (int, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return 0, errors.New("bytes: must pass a non-nil pointer")
	}

	rv = rv.Elem()
	if rv.Kind() != reflect.Struct {
		return 0, fmt.Errorf("bytes: expected struct, got %s", rv.Kind())
	}

	info, err := lookupTypeInfo(rv.Type())
	if err != nil {
		return 0, err
	}

	ctx := &unmarshalCtx{
		info:   info,
		limits: GetLimits(),
	}
	ctx.path.index = -1
	ctx.br.init(data)

	if err := unmarshalStruct(rv, ctx); err != nil {
		return ctx.br.BitPosition(), err
	}
	return ctx.br.BitPosition(), nil
}

// unmarshalCtx 保存一次反序列化过程中的上下文。
type unmarshalCtx struct {
	br     BitStreamReader
	info   *typeInfo
	parent reflect.Value // 当前结构体，条件/计数表达式的取值来源
	path   pathTracker
	limits Limits
	depth  int
}

// byteOffset 返回当前的字节偏移。
func (c *unmarshalCtx) byteOffset() int {
	return c.br.Position()
}

// bitOffset 返回当前的位偏移（相对输入起点）。
func (c *unmarshalCtx) bitOffset() int64 {
	return int64(c.br.BitPosition())
}

// mark 记录当前的位置，用于错误定位（出错时指向字段的起始位置）。
func (c *unmarshalCtx) mark() (int, int64) {
	return c.br.Position(), int64(c.br.BitPosition())
}

// unmarshalStruct 按字段顺序反序列化一个结构体。
func unmarshalStruct(rv reflect.Value, ctx *unmarshalCtx) error {
	// 顶层结构体实现了 CustomUnmarshaler 时，把剩余缓冲交给它。
	if ctx.info.customUnmarshaler && rv.CanAddr() {
		if custom, ok := customUnmarshalerOf(rv); ok {
			data, err := readAllBytes(&ctx.br)
			if err != nil {
				return err
			}
			return custom.UnmarshalBinary(data)
		}
	}

	prevParent := ctx.parent
	ctx.parent = rv

	for _, f := range ctx.info.fields {
		if f.opts.Skip {
			// skip: 不参与反序列化，也不占字节。
			continue
		}

		if f.opts.Pad > 0 {
			ctx.br.Align()
			startByte, startBit := ctx.mark()
			avail := ctx.br.Remaining()
			if err := ctx.br.skip(f.opts.Pad); err != nil {
				return attachFieldPath(OpDecode, f.name, startByte, startBit,
					newFieldError(OpDecode, "", startByte, startBit,
						"unexpected EOF", f.opts.Pad, avail, io.ErrUnexpectedEOF))
			}
			continue
		}

		if f.cond != nil {
			ok, err := f.cond.eval(rv)
			if err != nil {
				return attachFieldPath(OpDecode, f.name, ctx.byteOffset(), ctx.bitOffset(), err)
			}
			if !ok {
				// 条件不成立：该字段没有出现在数据里，直接跳过。
				continue
			}
		}

		if err := unmarshalValue(rv.Field(f.index), f, ctx); err != nil {
			return attachFieldPath(OpDecode, f.name, ctx.byteOffset(), ctx.bitOffset(), err)
		}
	}

	ctx.parent = prevParent
	return nil
}

// unmarshalValue 反序列化一个字段的值。
func unmarshalValue(v reflect.Value, f *fieldInfo, ctx *unmarshalCtx) error {
	switch v.Kind() {
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		return unmarshalUint(v, f, ctx)
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int:
		return unmarshalInt(v, f, ctx)
	case reflect.Bool:
		return unmarshalBool(v, f, ctx)
	case reflect.Array:
		return unmarshalArray(v, f, ctx)
	case reflect.Slice:
		return unmarshalSlice(v, f, ctx)
	case reflect.Struct:
		return unmarshalStructValue(v, f, ctx)
	case reflect.String:
		return unmarshalString(v, f, ctx)
	default:
		return fmt.Errorf("unsupported kind: %s", v.Kind())
	}
}

// unmarshalUint 反序列化无符号整数。
func unmarshalUint(v reflect.Value, f *fieldInfo, ctx *unmarshalCtx) error {
	if f.opts.Bits > 0 {
		startByte, startBit := ctx.mark()
		avail := ctx.br.RemainingBits()
		value, err := ctx.br.ReadBits(uint(f.opts.Bits))
		if err != nil {
			return newFieldError(OpDecode, "", startByte, startBit,
				fmt.Sprintf("unexpected EOF: need %d bits, have %d bits", f.opts.Bits, avail),
				-1, -1, io.ErrUnexpectedEOF)
		}
		v.SetUint(value)
		return nil
	}

	size := intSize(v.Type())
	startByte, startBit := ctx.mark()
	avail := ctx.br.Remaining()
	value, err := ctx.br.readUint(size, resolveEndian(f))
	if err != nil {
		return newFieldError(OpDecode, "", startByte, startBit,
			"unexpected EOF", size, avail, io.ErrUnexpectedEOF)
	}
	v.SetUint(value)
	return nil
}

// unmarshalInt 反序列化有符号整数。
func unmarshalInt(v reflect.Value, f *fieldInfo, ctx *unmarshalCtx) error {
	if f.opts.Bits > 0 {
		startByte, startBit := ctx.mark()
		avail := ctx.br.RemainingBits()
		uv, err := ctx.br.ReadBits(uint(f.opts.Bits))
		if err != nil {
			return newFieldError(OpDecode, "", startByte, startBit,
				fmt.Sprintf("unexpected EOF: need %d bits, have %d bits", f.opts.Bits, avail),
				-1, -1, io.ErrUnexpectedEOF)
		}
		bits := uint(f.opts.Bits)
		signBit := uint64(1) << (bits - 1)
		value := int64(uv)
		if uv&signBit != 0 {
			value -= int64(1) << bits
		}
		v.SetInt(value)
		return nil
	}

	size := intSize(v.Type())
	startByte, startBit := ctx.mark()
	avail := ctx.br.Remaining()
	u, err := ctx.br.readUint(size, resolveEndian(f))
	if err != nil {
		return newFieldError(OpDecode, "", startByte, startBit,
			"unexpected EOF", size, avail, io.ErrUnexpectedEOF)
	}
	switch v.Type().Kind() {
	case reflect.Int8:
		v.SetInt(int64(int8(u)))
	case reflect.Int16:
		v.SetInt(int64(int16(u)))
	case reflect.Int32:
		v.SetInt(int64(int32(u)))
	default:
		v.SetInt(int64(u))
	}
	return nil
}

// unmarshalBool 反序列化布尔值。
//
// 未标注 bits 时按 1 字节解码；位域必须显式写 bits=1。
func unmarshalBool(v reflect.Value, f *fieldInfo, ctx *unmarshalCtx) error {
	if f.opts.Bits > 0 {
		startByte, startBit := ctx.mark()
		avail := ctx.br.RemainingBits()
		value, err := ctx.br.ReadBits(uint(f.opts.Bits))
		if err != nil {
			return newFieldError(OpDecode, "", startByte, startBit,
				fmt.Sprintf("unexpected EOF: need %d bits, have %d bits", f.opts.Bits, avail),
				-1, -1, io.ErrUnexpectedEOF)
		}
		v.SetBool(value != 0)
		return nil
	}

	ctx.br.Align()
	startByte, startBit := ctx.mark()
	avail := ctx.br.Remaining()
	b, err := ctx.br.ReadByte()
	if err != nil {
		return newFieldError(OpDecode, "", startByte, startBit,
			"unexpected EOF", 1, avail, io.ErrUnexpectedEOF)
	}
	v.SetBool(b != 0)
	return nil
}

// unmarshalArray 反序列化数组。
func unmarshalArray(v reflect.Value, f *fieldInfo, ctx *unmarshalCtx) error {
	length := v.Len()

	if f.count != nil {
		if err := checkCount(f.count, ctx.parent, length); err != nil {
			return err
		}
	}

	return unmarshalElements(v, f, ctx, length)
}

// unmarshalSlice 反序列化切片。
func unmarshalSlice(v reflect.Value, f *fieldInfo, ctx *unmarshalCtx) error {
	length, err := f.sliceLength(ctx)
	if err != nil {
		return err
	}
	if length < 0 {
		return fmt.Errorf("%w: invalid slice length: %d", ErrCountMismatch, length)
	}

	// D3: 先校验上限，再分配内存，超限时不会产生任何分配。
	if length > ctx.limits.MaxCollectionLen {
		return fmt.Errorf("%w: collection length %d exceeds the configured limit %d",
			ErrTooManyElements, length, ctx.limits.MaxCollectionLen)
	}

	elemType := v.Type().Elem()
	if elemType.Kind() == reflect.Uint8 {
		buf := make([]byte, length)
		startByte, startBit := ctx.mark()
		avail := ctx.br.Remaining()
		if _, err := ctx.br.readFull(buf); err != nil {
			return newFieldError(OpDecode, "", startByte, startBit,
				"unexpected EOF", length, avail, io.ErrUnexpectedEOF)
		}
		v.SetBytes(buf)
		return nil
	}

	// 预检查剩余数据是否足够，避免为恶意 count 分配大块内存（D2/D3）。
	//
	// “按 count 需要 X 字节但只剩 Y 字节”本质上也是截断，
	// 因此同时匹配 ErrCountMismatch 与 io.ErrUnexpectedEOF，
	// 调用方（包括 ② 的流式 Decoder）可以统一判定。
	if size := staticElemSize(elemType); size > 0 {
		avail := ctx.br.Remaining()
		if need := length * size; need > avail {
			return errors.Join(
				fmt.Errorf("%w: %d elements of %d bytes need %d bytes, but only %d bytes are left",
					ErrCountMismatch, length, size, need, avail),
				io.ErrUnexpectedEOF,
			)
		}
	}

	slice := reflect.MakeSlice(v.Type(), length, length)
	if err := unmarshalElements(slice, f, ctx, length); err != nil {
		return err
	}
	v.Set(slice)
	return nil
}

// sliceLength 计算切片的长度。
func (f *fieldInfo) sliceLength(ctx *unmarshalCtx) (int, error) {
	if f.opts.Bytes > 0 {
		if f.opts.Bytes > ctx.limits.MaxCollectionLen {
			return 0, fmt.Errorf("%w: field length %d exceeds the configured limit %d",
				ErrTooManyElements, f.opts.Bytes, ctx.limits.MaxCollectionLen)
		}
		return f.opts.Bytes, nil
	}
	if f.count != nil {
		return f.count.eval(ctx.parent)
	}
	// 没有长度信息：读取到缓冲末尾。
	ctx.br.Align()
	return ctx.br.Remaining(), nil
}

// unmarshalElements 逐个反序列化数组/切片的元素。
func unmarshalElements(v reflect.Value, f *fieldInfo, ctx *unmarshalCtx, length int) error {
	elemType := v.Type().Elem()
	isStruct := elemType.Kind() == reflect.Struct

	prevPath, prevIndex := ctx.path.path, ctx.path.index
	ctx.path.path = ctx.path.childPath(f.name)
	ctx.path.index = -1

	for i := 0; i < length; i++ {
		if isStruct {
			elemPath := ctx.path.path + "[" + strconv.Itoa(i) + "]"
			if f.hasCustomUnmarshaler {
				custom, ok := customUnmarshalerOf(v.Index(i))
				if !ok || f.opts.Bytes == 0 {
					ctx.path.path, ctx.path.index = prevPath, prevIndex
					return fmt.Errorf("custom type in a slice requires deku:\"bytes=N\" to fix its length")
				}
				err := unmarshalCustom(v.Index(i), f, ctx, custom, true)
				if err != nil {
					ctx.path.path, ctx.path.index = prevPath, prevIndex
					return attachFieldPath(OpDecode, "["+strconv.Itoa(i)+"]", ctx.byteOffset(), ctx.bitOffset(), err)
				}
				continue
			}
			err := unmarshalStructElement(v.Index(i), f, ctx, elemPath)
			if err != nil {
				ctx.path.path, ctx.path.index = prevPath, prevIndex
				return attachFieldPath(OpDecode, "["+strconv.Itoa(i)+"]", ctx.byteOffset(), ctx.bitOffset(), err)
			}
			continue
		}

		ctx.path.index = i
		err := unmarshalValue(v.Index(i), f, ctx)
		ctx.path.index = -1
		if err != nil {
			ctx.path.path, ctx.path.index = prevPath, prevIndex
			return attachFieldPath(OpDecode, "["+strconv.Itoa(i)+"]", ctx.byteOffset(), ctx.bitOffset(), err)
		}
	}

	ctx.path.path, ctx.path.index = prevPath, prevIndex
	return nil
}

// unmarshalStructValue 反序列化一个结构体类型的字段。
func unmarshalStructValue(v reflect.Value, f *fieldInfo, ctx *unmarshalCtx) error {
	if f.hasCustomUnmarshaler {
		if custom, ok := customUnmarshalerOf(v); ok {
			return unmarshalCustom(v, f, ctx, custom, f.last)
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

	err = unmarshalStruct(v, ctx)

	ctx.info = prevInfo
	ctx.path.path, ctx.path.index, ctx.depth = prevPath, prevIndex, prevDepth
	return err
}

// unmarshalStructElement 反序列化切片/数组中的结构体元素。
func unmarshalStructElement(v reflect.Value, f *fieldInfo, ctx *unmarshalCtx, elemPath string) error {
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

	err = unmarshalStruct(v, ctx)

	ctx.info = prevInfo
	ctx.path.path, ctx.path.index, ctx.depth = prevPath, prevIndex, prevDepth
	return err
}

// unmarshalCustom 反序列化自定义序列化类型（D17）。
//
// 标了 bytes=N 时读取恰好 N 字节；缓冲不足时必须报错。
// 没有标注长度时该字段必须是结构体的最后一个字段，此时消费剩余全部字节。
func unmarshalCustom(v reflect.Value, f *fieldInfo, ctx *unmarshalCtx, custom CustomUnmarshaler, last bool) error {
	if f.opts.Bytes > 0 {
		if f.opts.Bytes > ctx.limits.MaxCollectionLen {
			return fmt.Errorf("%w: field length %d exceeds the configured limit %d",
				ErrTooManyElements, f.opts.Bytes, ctx.limits.MaxCollectionLen)
		}
		buf := make([]byte, f.opts.Bytes)
		startByte, startBit := ctx.mark()
		avail := ctx.br.Remaining()
		if _, err := ctx.br.readFull(buf); err != nil {
			return newFieldError(OpDecode, "", startByte, startBit,
				"unexpected EOF", f.opts.Bytes, avail, io.ErrUnexpectedEOF)
		}
		return custom.UnmarshalBinary(buf)
	}

	if !last {
		return fmt.Errorf("custom type must be the last field of the struct: " +
			"please put it at the end of the struct or use deku:\"bytes=N\" to limit its length " +
			"(请放到结构体末尾或用 deku:\"bytes=N\" 限定长度)")
	}

	data, err := readAllBytes(&ctx.br)
	if err != nil {
		return err
	}
	return custom.UnmarshalBinary(data)
}

// unmarshalString 反序列化字符串。
func unmarshalString(v reflect.Value, f *fieldInfo, ctx *unmarshalCtx) error {
	if f.opts.Bytes > 0 {
		if f.opts.Bytes > ctx.limits.MaxCollectionLen {
			return fmt.Errorf("%w: field length %d exceeds the configured limit %d",
				ErrTooManyElements, f.opts.Bytes, ctx.limits.MaxCollectionLen)
		}
		buf := make([]byte, f.opts.Bytes)
		startByte, startBit := ctx.mark()
		avail := ctx.br.Remaining()
		if _, err := ctx.br.readFull(buf); err != nil {
			return newFieldError(OpDecode, "", startByte, startBit,
				"unexpected EOF", f.opts.Bytes, avail, io.ErrUnexpectedEOF)
		}
		// 去掉尾部补齐的 0。
		end := len(buf)
		for end > 0 && buf[end-1] == 0 {
			end--
		}
		v.SetString(string(buf[:end]))
		return nil
	}

	// C 字符串：必须以 \0 结束，否则报错（D1）。
	ctx.br.Align()
	start := ctx.br.Position()
	startByte, startBit := ctx.mark()
	for {
		avail := ctx.br.Remaining()
		b, err := ctx.br.ReadByte()
		if err != nil {
			return newFieldError(OpDecode, "", startByte, startBit,
				"unterminated C string: missing NUL terminator", 1, avail, io.ErrUnexpectedEOF)
		}
		if b == 0 {
			break
		}
	}
	v.SetString(string(ctx.br.data[start : ctx.br.Position()-1]))
	return nil
}

// customUnmarshalerOf 取出结构体值上的 CustomUnmarshaler 实现。
func customUnmarshalerOf(v reflect.Value) (CustomUnmarshaler, bool) {
	if !v.CanAddr() {
		return nil, false
	}
	custom, ok := v.Addr().Interface().(CustomUnmarshaler)
	return custom, ok
}

// readAllBytes 读取剩余的全部字节。
func readAllBytes(br *BitStreamReader) ([]byte, error) {
	_ = br.Align()
	remaining := br.Remaining()
	if remaining <= 0 {
		return []byte{}, nil
	}
	data := make([]byte, remaining)
	n, err := br.ReadBytes(data)
	return data[:n], err
}
