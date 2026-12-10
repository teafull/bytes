package bytes

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

const tagKey = "deku"

// ParseFieldTags 解析字段标签。
//
// Deprecated: 该函数会忽略解析错误，仅为兼容旧代码保留。
// 库内部使用严格解析（parseFieldTags），非法标签会在解析阶段返回错误。
func ParseFieldTags(field reflect.StructField) FieldOptions {
	options, _ := parseFieldTags(field)
	return options
}

// parseFieldTags 严格解析字段标签，任何非法取值都会返回错误（D4）。
func parseFieldTags(field reflect.StructField) (FieldOptions, error) {
	options := FieldOptions{Endian: BigEndian}

	tag, ok := field.Tag.Lookup(tagKey)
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

	isCustom := isCustomType(field.Type)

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
			if isCustom {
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

// bitsLimitForType 返回该类型允许的最大位宽，-1 表示该类型不支持位域。
func bitsLimitForType(t reflect.Type) int {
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
