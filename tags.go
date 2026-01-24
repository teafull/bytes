package bytes

import (
	"reflect"
	"strconv"
	"strings"
)

const tagKey = "deku"

// ParseFieldTags 解析字段标签
func ParseFieldTags(field reflect.StructField) FieldOptions {
	options := FieldOptions{
		Endian: BigEndian,
	}

	tag, ok := field.Tag.Lookup(tagKey)
	if !ok {
		return options
	}

	pairs := strings.Split(tag, ",")
	for _, pair := range pairs {
		kv := strings.SplitN(pair, "=", 2)
		if len(kv) != 2 {
			continue
		}
		key := strings.TrimSpace(kv[0])
		value := strings.TrimSpace(kv[1])

		switch key {
		case "endian":
			switch strings.ToLower(value) {
			case "big":
				options.Endian = BigEndian
			case "little":
				options.Endian = LittleEndian
			case "native":
				options.Endian = NativeEndian
			}
		case "bits":
			if bits, err := strconv.Atoi(value); err == nil {
				options.Bits = bits
			}
		case "bytes":
			if bytes, err := strconv.Atoi(value); err == nil {
				options.Bytes = bytes
			}
		case "cond":
			options.Condition = value
		case "count":
			options.Count = value
		case "skip":
			options.Skip = strings.ToLower(value) == "true" || value == "1"
		case "default":
			options.Default = value
		case "pad":
			if pad, err := strconv.Atoi(value); err == nil {
				options.Pad = pad
			}
		}
	}

	return options
}
