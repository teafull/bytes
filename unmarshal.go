package bytes

import (
	"errors"
	"fmt"
	"io"
	"reflect"
)

// Unmarshal 从字节数组反序列化到结构体
func Unmarshal(data []byte, v interface{}) (int, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return 0, errors.New("must pass a non-nil pointer")
	}

	rv = rv.Elem()
	if rv.Kind() != reflect.Struct {
		return 0, fmt.Errorf("expected struct, got %s", rv.Kind())
	}

	bitReader := NewBitStreamReader(data)
	reader := NewBinaryReader(bitReader, BigEndian)

	ctx := &unmarshalContext{
		bitReader: bitReader,
		reader:    reader,
		parent:    rv,
	}

	if err := unmarshalStruct(rv, ctx); err != nil {
		if errors.Is(err, io.EOF) {
			return bitReader.Position(), io.ErrUnexpectedEOF
		}
		return bitReader.Position(), err
	}

	return bitReader.Position(), nil
}

type unmarshalContext struct {
	bitReader *BitStreamReader
	reader    *BinaryReader
	parent    reflect.Value
}

func unmarshalStruct(rv reflect.Value, ctx *unmarshalContext) error {
	rt := rv.Type()

	// 检查是否实现了自定义反序列化
	if rv.CanAddr() {
		if custom, ok := rv.Addr().Interface().(CustomUnmarshaler); ok {
			data, err := readAllBytes(ctx.bitReader)
			if err != nil {
				return err
			}
			return custom.UnmarshalBinary(data)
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
			_ = ctx.bitReader.Align()
			if ctx.bitReader.Position()+options.Pad > ctx.bitReader.length {
				return io.EOF
			}
			ctx.bitReader.position += options.Pad
			continue
		}

		// 条件字段
		if options.Condition != "" {
			shouldRead, err := evaluateCondition(options.Condition, ctx.parent)
			if err != nil {
				return fmt.Errorf("condition evaluation failed: %w", err)
			}
			if !shouldRead {
				continue
			}
		}

		if err := unmarshalValue(fv, options, ctx); err != nil {
			return fmt.Errorf("field %s: %w", field.Name, err)
		}
	}

	return nil
}

func unmarshalValue(v reflect.Value, options FieldOptions, ctx *unmarshalContext) error {
	switch v.Kind() {
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		return unmarshalUint(v, options, ctx)
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int:
		return unmarshalInt(v, options, ctx)
	case reflect.Bool:
		return unmarshalBool(v, options, ctx)
	case reflect.Array:
		return unmarshalArray(v, options, ctx)
	case reflect.Slice:
		return unmarshalSlice(v, options, ctx)
	case reflect.Struct:
		return unmarshalStruct(v, ctx)
	case reflect.String:
		return unmarshalString(v, options, ctx)
	default:
		return fmt.Errorf("unsupported kind: %s", v.Kind())
	}
}

func unmarshalUint(v reflect.Value, options FieldOptions, ctx *unmarshalContext) error {
	var value uint64
	var err error

	if options.Bits > 0 {
		value, err = ctx.bitReader.ReadBits(uint(options.Bits))
		if err != nil {
			return err
		}
	} else {
		reader := NewBinaryReader(ctx.bitReader, options.Endian)
		switch v.Kind() {
		case reflect.Uint8:
			b, e := reader.ReadByte()
			value = uint64(b)
			err = e
		case reflect.Uint16:
			var u16 uint16
			u16, err = reader.ReadUint16()
			value = uint64(u16)
		case reflect.Uint32:
			var u32 uint32
			u32, err = reader.ReadUint32()
			value = uint64(u32)
		case reflect.Uint64, reflect.Uint:
			value, err = reader.ReadUint64()
		}
		if err != nil {
			return err
		}
	}

	v.SetUint(value)
	return nil
}

func unmarshalInt(v reflect.Value, options FieldOptions, ctx *unmarshalContext) error {
	var value int64
	var err error

	if options.Bits > 0 {
		uv, err := ctx.bitReader.ReadBits(uint(options.Bits))
		if err != nil {
			return err
		}
		// 转换为有符号整数
		signBit := uint64(1) << (uint(options.Bits) - 1)
		value = int64(uv)
		if uv&signBit != 0 {
			value -= int64(1 << uint(options.Bits))
		}
	} else {
		reader := NewBinaryReader(ctx.bitReader, options.Endian)
		switch v.Kind() {
		case reflect.Int8:
			b, e := reader.ReadByte()
			value = int64(int8(b))
			err = e
		case reflect.Int16:
			i, e := reader.ReadInt16()
			value = int64(i)
			err = e
		case reflect.Int32:
			i, e := reader.ReadInt32()
			value = int64(i)
			err = e
		case reflect.Int64, reflect.Int:
			i, e := reader.ReadInt64()
			value = int64(i)
			err = e
		}
		if err != nil {
			return err
		}
	}

	v.SetInt(value)
	return nil
}

func unmarshalBool(v reflect.Value, options FieldOptions, ctx *unmarshalContext) error {
	if options.Bits == 0 {
		options.Bits = 1
	}
	value, err := ctx.bitReader.ReadBits(uint(options.Bits))
	if err != nil {
		return err
	}
	v.SetBool(value != 0)
	return nil
}

func unmarshalArray(v reflect.Value, options FieldOptions, ctx *unmarshalContext) error {
	length := v.Len()

	for i := 0; i < length; i++ {
		elem := v.Index(i)
		if err := unmarshalValue(elem, options, ctx); err != nil {
			return err
		}
	}

	return nil
}

func unmarshalSlice(v reflect.Value, options FieldOptions, ctx *unmarshalContext) error {
	var length int

	// 确定长度
	if options.Bytes > 0 {
		length = options.Bytes
	} else if options.Count != "" {
		count, err := evaluateCount(options.Count, ctx.parent)
		if err != nil {
			return fmt.Errorf("count evaluation failed: %w", err)
		}
		length = count
	} else {
		// 如果没有指定长度，读取到字节对齐
		if ctx.bitReader.bitPos != 0 {
			if err := ctx.bitReader.Align(); err != nil {
				return err
			}
		}
		length = ctx.bitReader.length - ctx.bitReader.position
	}

	if length < 0 {
		return fmt.Errorf("invalid slice length: %d", length)
	}

	// 处理字节数组
	if v.Type().Elem().Kind() == reflect.Uint8 {
		data := make([]byte, length)
		n, err := ctx.bitReader.ReadBytes(data)
		if err != nil {
			return err
		}
		v.SetBytes(data[:n])
		return nil
	}

	// 处理其他类型切片
	slice := reflect.MakeSlice(v.Type(), length, length)
	for i := 0; i < length; i++ {
		if err := unmarshalValue(slice.Index(i), options, ctx); err != nil {
			return err
		}
	}
	v.Set(slice)

	return nil
}

func unmarshalString(v reflect.Value, options FieldOptions, ctx *unmarshalContext) error {
	if options.Bytes > 0 {
		data := make([]byte, options.Bytes)
		n, err := ctx.bitReader.ReadBytes(data)
		if err != nil {
			return err
		}
		data = data[:n]
		// 去除尾部零字节
		for len(data) > 0 && data[len(data)-1] == 0 {
			data = data[:len(data)-1]
		}
		v.SetString(string(data))
		return nil
	}

	// C 字符串
	var data []byte
	for {
		b, err := ctx.bitReader.ReadByte()
		if err != nil {
			break
		}
		if b == 0 {
			break
		}
		data = append(data, b)
	}
	v.SetString(string(data))
	return nil
}

func readAllBytes(br *BitStreamReader) ([]byte, error) {
	_ = br.Align()
	remaining := br.length - br.position
	if remaining <= 0 {
		return []byte{}, nil
	}
	data := make([]byte, remaining)
	n, err := br.ReadBytes(data)
	return data[:n], err
}
