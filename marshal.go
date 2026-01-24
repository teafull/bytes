package bytes

import (
	"errors"
	"fmt"
	"reflect"
)

var ErrSliceNil = errors.New("slice is nil")

// Marshal 将结构体序列化为字节数组
func Marshal(v interface{}) ([]byte, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Ptr {
		rv = rv.Elem()
	}

	if rv.Kind() != reflect.Struct {
		return nil, fmt.Errorf("expected struct, got %s", rv.Kind())
	}

	writer := NewBitStreamWriter()
	ctx := &marshalContext{
		bitWriter: writer,
		parent:    rv,
	}

	if err := marshalStruct(rv, ctx); err != nil {
		return nil, err
	}

	return writer.Bytes(), nil
}

type marshalContext struct {
	bitWriter *BitStreamWriter
	parent    reflect.Value
}

func marshalStruct(rv reflect.Value, ctx *marshalContext) error {
	rt := rv.Type()

	// 检查是否实现了自定义序列化
	if rv.CanAddr() {
		if custom, ok := rv.Addr().Interface().(CustomMarshaler); ok {
			data, err := custom.MarshalBinary()
			if err != nil {
				return err
			}
			_, err = ctx.bitWriter.WriteBytes(data)
			return err
		}
	}

	for i := 0; i < rt.NumField(); i++ {
		field := rt.Field(i)
		fv := rv.Field(i)

		// 跳过非导出字段
		if !field.IsExported() {
			continue
		}

		options := ParseFieldTags(field)

		// 跳过字段
		if options.Skip {
			continue
		}

		// 填充字段
		if options.Pad > 0 {
			_ = ctx.bitWriter.Align()
			padBytes := make([]byte, options.Pad)
			_, _ = ctx.bitWriter.WriteBytes(padBytes)
			continue
		}

		// 条件字段
		if options.Condition != "" {
			shouldWrite, err := evaluateCondition(options.Condition, ctx.parent)
			if err != nil {
				return fmt.Errorf("condition evaluation failed: %w", err)
			}
			if !shouldWrite {
				continue
			}
		}

		if err := marshalValue(fv, options, ctx); err != nil {
			return fmt.Errorf("field %s: %w", field.Name, err)
		}
	}

	return nil
}

func marshalValue(v reflect.Value, options FieldOptions, ctx *marshalContext) error {
	if !v.IsValid() {
		return fmt.Errorf("invalid value")
	}

	switch v.Kind() {
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		return marshalUint(v, options, ctx)
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int:
		return marshalInt(v, options, ctx)
	case reflect.Bool:
		return marshalBool(v, options, ctx)
	case reflect.Array:
		return marshalArray(v, options, ctx)
	case reflect.Slice:
		return marshalSlice(v, options, ctx)
	case reflect.Struct:
		return marshalStruct(v, ctx)
	case reflect.String:
		return marshalString(v, options, ctx)
	default:
		return fmt.Errorf("unsupported kind: %s", v.Kind())
	}
}

func marshalUint(v reflect.Value, options FieldOptions, ctx *marshalContext) error {
	value := v.Uint()

	if options.Bits > 0 {
		return ctx.bitWriter.WriteBits(uint(options.Bits), value)
	}

	// 对齐到字节边界
	if err := ctx.bitWriter.Align(); err != nil {
		return err
	}

	writer := NewBinaryWriter(ctx.bitWriter, options.Endian)
	switch v.Kind() {
	case reflect.Uint8:
		return writer.WriteByte(byte(value))
	case reflect.Uint16:
		return writer.WriteUint16(uint16(value))
	case reflect.Uint32:
		return writer.WriteUint32(uint32(value))
	case reflect.Uint64, reflect.Uint:
		return writer.WriteUint64(value)
	}

	return fmt.Errorf("unsupported uint kind: %s", v.Kind())
}

func marshalInt(v reflect.Value, options FieldOptions, ctx *marshalContext) error {
	value := v.Int()

	if options.Bits > 0 {
		// 转换为无符号进行写入
		var uv uint64
		if value < 0 {
			uv = uint64(value) & ((1 << uint(options.Bits)) - 1)
		} else {
			uv = uint64(value)
		}
		return ctx.bitWriter.WriteBits(uint(options.Bits), uv)
	}

	writer := NewBinaryWriter(ctx.bitWriter, options.Endian)
	switch v.Kind() {
	case reflect.Int8:
		return writer.WriteByte(byte(value))
	case reflect.Int16:
		return writer.WriteInt16(int16(value))
	case reflect.Int32:
		return writer.WriteInt32(int32(value))
	case reflect.Int64, reflect.Int:
		return writer.WriteInt64(value)
	}

	return fmt.Errorf("unsupported int kind: %s", v.Kind())
}

func marshalBool(v reflect.Value, options FieldOptions, ctx *marshalContext) error {
	if options.Bits == 0 {
		options.Bits = 1
	}
	var value uint64
	if v.Bool() {
		value = 1
	}
	return ctx.bitWriter.WriteBits(uint(options.Bits), value)
}

func marshalArray(v reflect.Value, options FieldOptions, ctx *marshalContext) error {
	length := v.Len()
	for i := 0; i < length; i++ {
		if err := marshalValue(v.Index(i), options, ctx); err != nil {
			return err
		}
	}
	return nil
}

func marshalSlice(v reflect.Value, options FieldOptions, ctx *marshalContext) error {
	if v.IsNil() {
		return ErrSliceNil
	}

	length := v.Len()

	// 处理字节数组
	if v.Type().Elem().Kind() == reflect.Uint8 {
		data := v.Bytes()
		if options.Bytes > 0 && len(data) < options.Bytes {
			// 填充到指定长度
			padded := make([]byte, options.Bytes)
			copy(padded, data)
			data = padded
		}
		_, err := ctx.bitWriter.WriteBytes(data)
		return err
	}

	// 处理其他类型切片
	for i := 0; i < length; i++ {
		if err := marshalValue(v.Index(i), options, ctx); err != nil {
			return err
		}
	}

	return nil
}

func marshalString(v reflect.Value, options FieldOptions, ctx *marshalContext) error {
	str := v.String()

	if options.Bytes > 0 {
		data := []byte(str)
		if len(data) > options.Bytes {
			data = data[:options.Bytes]
		} else if len(data) < options.Bytes {
			// 填充零
			padded := make([]byte, options.Bytes)
			copy(padded, data)
			data = padded
		}
		_, err := ctx.bitWriter.WriteBytes(data)
		return err
	}

	// C 字符串
	data := []byte(str)
	data = append(data, 0)
	_, err := ctx.bitWriter.WriteBytes(data)
	return err
}
