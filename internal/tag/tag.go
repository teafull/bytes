// Package tag 负责解析 deku struct tag。
//
// 本包只关心单个标签的语法，以及不依赖结构体上下文就能判定的字段内语义冲突
// （例如 bits= 与 endian= 不能同现，C8）。依赖字段类型或结构体布局的校验
// （bits= 是否超过宿主类型位宽、cond=/count= 能否引用到字段、C1 等）属于 plan 层。
//
// 标签的拼写、取值范围与错误文案是 ① 契约的一部分（tags_test.go 逐条钉死），
// 修改前先对照回归用例。
package tag

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// Key 是 deku 标签在 reflect.StructTag 里的键。
const Key = "deku"

// ByteOrder 表示字节序。
//
// 根包的 deku.ByteOrder 是本类型的别名。
type ByteOrder int

const (
	BigEndian    ByteOrder = iota // 大端序
	LittleEndian                  // 小端序
	NativeEndian                  // 本机字节序
)

// String 返回字节序的名称。
func (bo ByteOrder) String() string {
	switch bo {
	case BigEndian:
		return "big"
	case LittleEndian:
		return "little"
	case NativeEndian:
		return "native"
	default:
		return "unknown"
	}
}

// NativeIsLittle 报告本机的原生字节序是否是小端（D9：NativeEndian 按运行时判断）。
var NativeIsLittle = func() bool {
	var b [2]byte
	binary.NativeEndian.PutUint16(b[:], 0x0102)
	// 小端先写低位字节：0x0102 -> [0x02 0x01]
	return b[0] == 0x02
}()

// Options 表示一个字段的标签选项。
//
// 根包的 deku.FieldOptions 是本类型的别名。
type Options struct {
	Endian    ByteOrder // 字节序
	Bits      int       // 位宽
	Bytes     int       // 字节宽度
	Condition string    // 条件表达式
	Count     string    // 计数表达式
	Skip      bool      // 是否跳过
	Default   string    // 默认值
	Pad       int       // 填充字节数

	// HasEndian 标记 tag 中是否显式声明了 endian=。
	HasEndian bool
}

// Parse 严格解析字段标签，任何非法取值都会返回错误（D4）。
//
// customType 表示字段类型是否使用了自定义序列化：count= 对自定义类型没有定义
// （与 bytes= 的“字节长度”语义冲突，D17/R12），在解析阶段直接报错。
// 出错时返回已经解析出来的部分选项（与 ① 的行为一致）。
func Parse(field reflect.StructField, customType bool) (Options, error) {
	options := Options{Endian: BigEndian}

	tag, ok := field.Tag.Lookup(Key)
	if !ok {
		return options, nil
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return options, nil
	}
	if tag == "-" {
		options.Skip = true
		return options, nil
	}

	for _, pair := range strings.Split(tag, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}

		key := pair
		value := ""
		hasValue := false
		if idx := strings.IndexByte(pair, '='); idx >= 0 {
			key = strings.TrimSpace(pair[:idx])
			value = strings.TrimSpace(pair[idx+1:])
			hasValue = true
		}

		switch key {
		case "endian":
			if !hasValue {
				return options, fmt.Errorf("deku tag %q: endian requires a value (big, little or native)", tag)
			}
			switch strings.ToLower(value) {
			case "big":
				options.Endian = BigEndian
			case "little":
				options.Endian = LittleEndian
			case "native":
				options.Endian = NativeEndian
			default:
				return options, fmt.Errorf("deku tag %q: invalid endian %q (want big, little or native)", tag, value)
			}
			options.HasEndian = true
		case "bits":
			if !hasValue {
				return options, fmt.Errorf("deku tag %q: bits requires a value", tag)
			}
			bits, err := strconv.Atoi(value)
			if err != nil {
				return options, fmt.Errorf("deku tag %q: bits must be an integer, got %q", tag, value)
			}
			if bits <= 0 {
				return options, fmt.Errorf("deku tag %q: bits must be greater than zero, got %d", tag, bits)
			}
			if bits > 64 {
				return options, fmt.Errorf("deku tag %q: bits must not exceed 64, got %d", tag, bits)
			}
			options.Bits = bits
		case "bytes":
			if !hasValue {
				return options, fmt.Errorf("deku tag %q: bytes requires a value", tag)
			}
			n, err := strconv.Atoi(value)
			if err != nil {
				return options, fmt.Errorf("deku tag %q: bytes must be an integer, got %q", tag, value)
			}
			if n < 0 {
				return options, fmt.Errorf("deku tag %q: bytes must not be negative, got %d", tag, n)
			}
			options.Bytes = n
		case "cond":
			if !hasValue {
				return options, fmt.Errorf("deku tag %q: cond requires an expression", tag)
			}
			options.Condition = value
		case "count":
			if !hasValue {
				return options, fmt.Errorf("deku tag %q: count requires an expression", tag)
			}
			if customType {
				// D17: 自定义类型的 count= 语义（元素个数）与 bytes=（字节长度）冲突，
				// 直接在 tag 解析阶段报错，不做实现。
				return options, fmt.Errorf("deku tag %q: count= is not supported for custom types, use bytes= to fix the length", tag)
			}
			options.Count = value
		case "skip":
			options.Skip = true
			if hasValue {
				switch strings.ToLower(value) {
				case "true", "1", "yes":
					options.Skip = true
				case "false", "0", "no":
					options.Skip = false
				default:
					return options, fmt.Errorf("deku tag %q: invalid skip value %q (want true or false)", tag, value)
				}
			}
		case "default":
			if !hasValue {
				return options, fmt.Errorf("deku tag %q: default requires a value", tag)
			}
			// default= 语义本轮不实现（裁定书 C2），显式报错而不是留一个半成品。
			return options, fmt.Errorf("deku tag %q: default= is not supported yet", tag)
		case "pad":
			if !hasValue {
				return options, fmt.Errorf("deku tag %q: pad requires a value", tag)
			}
			n, err := strconv.Atoi(value)
			if err != nil {
				return options, fmt.Errorf("deku tag %q: pad must be an integer, got %q", tag, value)
			}
			if n < 0 {
				return options, fmt.Errorf("deku tag %q: pad must not be negative, got %d", tag, n)
			}
			options.Pad = n
		default:
			return options, fmt.Errorf("deku tag %q: unknown option %q", tag, key)
		}
	}

	if options.Bits > 0 && options.HasEndian {
		return options, fmt.Errorf("deku tag %q: bits= and endian= cannot be combined (bit fields have no byte order)", tag)
	}
	if options.Bits > 0 && options.Bytes > 0 {
		return options, fmt.Errorf("deku tag %q: bits= and bytes= cannot be combined", tag)
	}
	if options.Bits > 0 && options.Count != "" {
		return options, fmt.Errorf("deku tag %q: bits= and count= cannot be combined", tag)
	}
	if options.Bytes > 0 && options.Count != "" {
		return options, fmt.Errorf("deku tag %q: bytes= and count= cannot be combined", tag)
	}
	if options.Bytes > 0 && options.Pad > 0 {
		return options, fmt.Errorf("deku tag %q: bytes= and pad= cannot be combined", tag)
	}

	return options, nil
}

// IsStructLevel 报告字段是否是结构体级标签的载体。
//
// Go 没有结构体级别的标签，沿用 msgpack 的先例：用一个不占空间的空白字段携带，
// 例如
//
//	type Packet struct {
//		_     struct{} `deku:"endian=little"`
//		Magic uint16
//	}
//
// 空白字段 `_` 永远不参与编解码，它的标签作用于整个结构体。
func IsStructLevel(field reflect.StructField) bool {
	return field.Name == "_" && strings.TrimSpace(field.Tag.Get(Key)) != ""
}

// ParseStructLevel 解析结构体级标签。目前只支持 endian=big|little|native。
func ParseStructLevel(field reflect.StructField) (ByteOrder, error) {
	tag := strings.TrimSpace(field.Tag.Get(Key))

	var (
		endian  ByteOrder
		found   bool
		unknown string
	)
	for _, pair := range strings.Split(tag, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		key := pair
		value := ""
		hasValue := false
		if idx := strings.IndexByte(pair, '='); idx >= 0 {
			key = strings.TrimSpace(pair[:idx])
			value = strings.TrimSpace(pair[idx+1:])
			hasValue = true
		}
		if key != "endian" {
			unknown = key
			continue
		}
		if !hasValue {
			return 0, fmt.Errorf("struct-level deku tag %q: endian requires a value (big, little or native)", tag)
		}
		switch strings.ToLower(value) {
		case "big":
			endian, found = BigEndian, true
		case "little":
			endian, found = LittleEndian, true
		case "native":
			endian, found = NativeEndian, true
		default:
			return 0, fmt.Errorf("struct-level deku tag %q: invalid endian %q (want big, little or native)", tag, value)
		}
	}
	if unknown != "" {
		return 0, fmt.Errorf("struct-level deku tag %q: unknown struct-level option %q (the _ field only carries endian=)", tag, unknown)
	}
	if !found {
		return 0, fmt.Errorf("struct-level deku tag %q: endian= is required", tag)
	}
	return endian, nil
}
