package bytes

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// 黄金字节向量（跨语言互操作基线 / 防回归）
//
// 事实源是 testdata/golden_vectors.json：里面登记了每个样例的结构体字段描述、
// 输入值、期望输出 hex、期望字节长度，并逐字段说明期望 hex 是怎么算出来的。
//
// 本文件的断言是**字节级相等**（不是只做 round-trip 自洽）：
//
//	Marshal(样例值) 必须与 expected_hex 逐字节相等；
//	expected_hex 必须能原样解回同一个结构体；
//	解回来的结构体重新编码后仍然得到同一串字节；
//	JSON 里登记的字段名 / tag / 值必须与 Go 结构体一致（防止文档漂移）；
//	另有一条独立实现的手工编码路径，用来证明期望 hex 不是「照着库的实现抄出来的」。
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// 样例对应的结构体定义
// ---------------------------------------------------------------------------

// goldenBitfield4x4 位域：4 位 + 4 位拼成一个字节，随后是大端 uint16。
type goldenBitfield4x4 struct {
	Version uint8  `deku:"bits=4"`
	Kind    uint8  `deku:"bits=4"`
	Count   uint16 `deku:"endian=big"`
}

// goldenBitfieldCross 位域跨字节：4 位 + 12 位 = 16 位。
type goldenBitfieldCross struct {
	Flag    uint8  `deku:"bits=4"`
	Payload uint16 `deku:"bits=12"`
}

// goldenConditional 条件字段：HasExtra 为真时 Extra 才出现在报文里。
type goldenConditional struct {
	HasExtra bool   `deku:"bits=1"`
	Reserved uint8  `deku:"bits=7"`
	Extra    uint16 `deku:"cond=HasExtra,endian=big"`
	Payload  uint32 `deku:"endian=big"`
}

// goldenCountArray 变长数组：元素个数由 Count 字段驱动。
type goldenCountArray struct {
	Kind  uint8
	Count uint8
	Items []uint16 `deku:"count=Count,endian=big"`
}

// goldenInner 嵌套结构体。
type goldenInner struct {
	A uint16 `deku:"endian=big"`
	B uint8
}

// goldenNested 嵌套结构体 + count 驱动的数组。
type goldenNested struct {
	Header goldenInner
	Count  uint8
	Body   []uint16 `deku:"count=Count,endian=big"`
}

// goldenMixedEndian 混合端序。
type goldenMixedEndian struct {
	BigA    uint16 `deku:"endian=big"`
	LittleB uint16 `deku:"endian=little"`
	BigC    uint32 `deku:"endian=big"`
	LittleD uint32 `deku:"endian=little"`
}

// goldenFixedBytes 定长字节数组（严格等长）。
type goldenFixedBytes struct {
	Tag   uint8
	Blob  []byte `deku:"bytes=4"`
	After uint8
}

// ---------------------------------------------------------------------------
// 向量登记表：JSON 里的 name 指向这里的键
// ---------------------------------------------------------------------------

// goldenVectorCase 描述一个黄金向量的 Go 侧数据。
type goldenVectorCase struct {
	// structName 是 JSON 里 "struct" 字段登记的结构体名。
	structName string
	// value 是待编码的实例。
	value any
	// newValue 造一个用于解码的空实例（指针）。
	newValue func() any
}

// goldenVectorCases 是黄金向量的 Go 侧登记表，键与 JSON 里的 "name" 一一对应。
//
// value 必须与 JSON 里登记的字段值一致（由 TestGoldenVectors 的字段校验强制）。
var goldenVectorCases = map[string]goldenVectorCase{
	"bitfield_4_4": {
		structName: "goldenBitfield4x4",
		value: goldenBitfield4x4{
			Version: 0x0A,
			Kind:    0x05,
			Count:   0x1234,
		},
		newValue: func() any { return &goldenBitfield4x4{} },
	},
	"bitfield_cross_byte": {
		structName: "goldenBitfieldCross",
		value: goldenBitfieldCross{
			Flag:    0x0F,
			Payload: 0xABC,
		},
		newValue: func() any { return &goldenBitfieldCross{} },
	},
	"conditional_true": {
		structName: "goldenConditional",
		value: goldenConditional{
			HasExtra: true,
			Reserved: 0x00,
			Extra:    0xBEEF,
			Payload:  0xDEADBEEF,
		},
		newValue: func() any { return &goldenConditional{} },
	},
	"conditional_false": {
		structName: "goldenConditional",
		value: goldenConditional{
			HasExtra: false,
			Reserved: 0x7F,
			Extra:    0x0000,
			Payload:  0x01020304,
		},
		newValue: func() any { return &goldenConditional{} },
	},
	"count_driven_array": {
		structName: "goldenCountArray",
		value: goldenCountArray{
			Kind:  0x01,
			Count: 3,
			Items: []uint16{0x0102, 0x0304, 0x0506},
		},
		newValue: func() any { return &goldenCountArray{} },
	},
	"nested_struct": {
		structName: "goldenNested",
		value: goldenNested{
			Header: goldenInner{A: 0x1234, B: 0x56},
			Count:  2,
			Body:   []uint16{0x0001, 0x0002},
		},
		newValue: func() any { return &goldenNested{} },
	},
	"mixed_endian": {
		structName: "goldenMixedEndian",
		value: goldenMixedEndian{
			BigA:    0x0102,
			LittleB: 0x0304,
			BigC:    0x05060708,
			LittleD: 0x090A0B0C,
		},
		newValue: func() any { return &goldenMixedEndian{} },
	},
	"fixed_length_bytes": {
		structName: "goldenFixedBytes",
		value: goldenFixedBytes{
			Tag:   0x7F,
			Blob:  []byte{0xDE, 0xAD, 0xBE, 0xEF},
			After: 0x11,
		},
		newValue: func() any { return &goldenFixedBytes{} },
	},
}

// ---------------------------------------------------------------------------
// JSON 的结构
// ---------------------------------------------------------------------------

// goldenVectorFile 是 testdata/golden_vectors.json 的顶层结构。
type goldenVectorFile struct {
	Version     int                `json:"version"`
	Library     string             `json:"library"`
	Description string             `json:"description"`
	Conventions map[string]string  `json:"conventions"`
	Vectors     []goldenVectorJSON `json:"vectors"`
}

// goldenVectorJSON 是一条黄金向量。
type goldenVectorJSON struct {
	Name           string            `json:"name"`
	DescriptionZh  string            `json:"description_zh"`
	Struct         string            `json:"struct"`
	ExpectedHex    string            `json:"expected_hex"`
	ExpectedLength int               `json:"expected_length"`
	Derivation     string            `json:"derivation"`
	Fields         []goldenFieldJSON `json:"fields"`
}

// goldenFieldJSON 是一条向量里某个字段的描述。
//
// Fields 非空表示这是一个嵌套结构体字段，内层字段的描述放在里面。
type goldenFieldJSON struct {
	Name      string            `json:"name"`
	Type      string            `json:"type"`
	Tag       string            `json:"tag"`
	Value     string            `json:"value"`
	EncodedAs string            `json:"encoded_as"`
	Fields    []goldenFieldJSON `json:"fields"`
}

// ---------------------------------------------------------------------------
// 测试
// ---------------------------------------------------------------------------

// goldenLoad 读取并解析黄金向量文件。
func goldenLoad(t *testing.T) goldenVectorFile {
	t.Helper()
	path := filepath.Join("testdata", "golden_vectors.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("cannot read %s: %v", path, err)
	}
	var file goldenVectorFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("cannot parse %s: %v", path, err)
	}
	if file.Version != 1 {
		t.Fatalf("%s: version = %d, want 1", path, file.Version)
	}
	if len(file.Vectors) == 0 {
		t.Fatalf("%s: no vectors found", path)
	}
	return file
}

// TestGoldenVectors 断言每个黄金向量的期望 hex 与 Marshal 的输出字节级相等。
func TestGoldenVectors(t *testing.T) {
	file := goldenLoad(t)

	seen := make(map[string]bool, len(file.Vectors))
	for _, v := range file.Vectors {
		v := v
		t.Run(v.Name, func(t *testing.T) {
			if v.Name == "" {
				t.Fatal("vector has an empty name")
			}
			if seen[v.Name] {
				t.Fatalf("duplicate vector name %q", v.Name)
			}
			seen[v.Name] = true

			if v.DescriptionZh == "" {
				t.Error("vector has no 中文说明 (description_zh)")
			}
			if v.Derivation == "" {
				t.Error("vector has no derivation (期望 hex 是怎么算出来的)")
			}

			c, ok := goldenVectorCases[v.Name]
			if !ok {
				t.Fatalf("vector %q is not registered in the Go side", v.Name)
			}
			if c.structName != v.Struct {
				t.Fatalf("vector %q: JSON says struct %q, Go says %q", v.Name, v.Struct, c.structName)
			}

			want, err := hex.DecodeString(v.ExpectedHex)
			if err != nil {
				t.Fatalf("expected_hex %q is not valid hex: %v", v.ExpectedHex, err)
			}
			if len(want) != v.ExpectedLength {
				t.Errorf("expected_length = %d, but expected_hex decodes to %d bytes",
					v.ExpectedLength, len(want))
			}

			// ① 编码输出必须与期望 hex 字节级相等。
			got, err := Marshal(c.value)
			if err != nil {
				t.Fatalf("Marshal failed: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("Marshal output mismatch:\n got  %s\n want %s", hex.EncodeToString(got), v.ExpectedHex)
			}
			if len(got) != v.ExpectedLength {
				t.Errorf("Marshal produced %d bytes, want %d", len(got), v.ExpectedLength)
			}

			// ② 期望 hex 必须能原样解回同一个结构体。
			ptr := c.newValue()
			n, err := Unmarshal(want, ptr)
			if err != nil {
				t.Fatalf("Unmarshal of the expected hex failed: %v", err)
			}
			if n != len(want) {
				t.Errorf("Unmarshal consumed %d bytes, want %d", n, len(want))
			}
			decoded := reflect.ValueOf(ptr).Elem().Interface()
			if !reflect.DeepEqual(decoded, c.value) {
				t.Fatalf("decoded value mismatch:\n got  %+v\n want %+v", decoded, c.value)
			}

			// ③ 解回来的结构体重新编码后仍然得到同一串字节。
			again, err := Marshal(decoded)
			if err != nil {
				t.Fatalf("Marshal of the decoded value failed: %v", err)
			}
			if !bytes.Equal(again, want) {
				t.Fatalf("re-encoded value mismatch:\n got  %s\n want %s", hex.EncodeToString(again), v.ExpectedHex)
			}

			// ④ JSON 里登记的字段描述必须与 Go 结构体一致（防止文档漂移）。
			goldenCheckFields(t, c.value, v.Fields, v.Name)
		})
	}

	// ⑤ 反向检查：Go 侧登记的每个向量都必须在 JSON 里出现。
	for name := range goldenVectorCases {
		if !seen[name] {
			t.Errorf("vector %q is registered in Go but missing from the JSON file", name)
		}
	}
}

// goldenCheckFields 校验 JSON 里登记的字段描述与 Go 结构体一致。
func goldenCheckFields(t *testing.T, value any, fields []goldenFieldJSON, path string) {
	t.Helper()
	if len(fields) == 0 {
		t.Fatalf("%s: the vector has no field descriptions", path)
	}
	rv := reflect.ValueOf(value)
	rt := rv.Type()
	for _, f := range fields {
		sf, ok := rt.FieldByName(f.Name)
		if !ok {
			t.Errorf("%s: field %q does not exist in %s", path, f.Name, rt)
			continue
		}
		if got := string(sf.Tag); got != f.Tag {
			t.Errorf("%s: field %s: tag mismatch: JSON says %q, Go says %q", path, f.Name, f.Tag, got)
		}
		if got := goldenTypeName(sf.Type); got != f.Type {
			t.Errorf("%s: field %s: type mismatch: JSON says %q, Go says %q", path, f.Name, f.Type, got)
		}
		if f.EncodedAs == "" {
			t.Errorf("%s: field %s: missing encoded_as description", path, f.Name)
		}
		fv := rv.FieldByIndex(sf.Index)
		if got := goldenCanonicalValue(fv); got != f.Value {
			t.Errorf("%s: field %s: value mismatch: JSON says %q, Go says %q", path, f.Name, f.Value, got)
		}
		if len(f.Fields) > 0 {
			if fv.Kind() != reflect.Struct {
				t.Errorf("%s: field %s: nested field descriptions given but the field is not a struct", path, f.Name)
				continue
			}
			goldenCheckFields(t, fv.Interface(), f.Fields, path+"."+f.Name)
		}
	}
}

// goldenTypeName 返回与 JSON 里登记方式一致的类型名。
func goldenTypeName(t reflect.Type) string {
	if t.Kind() == reflect.Slice {
		if t.Elem().Kind() == reflect.Uint8 {
			return "[]byte"
		}
		return "[]" + goldenTypeName(t.Elem())
	}
	return t.Name()
}

// goldenCanonicalValue 把 Go 的字段值渲染成 JSON 里登记的规范写法。
//
// 约定：整数写成 0x 开头的大写十六进制；bool 写成 true/false；
// []byte 写成小写十六进制；整型切片写成逗号分隔的 0x 列表；
// 结构体写成 {字段1,字段2}。
func goldenCanonicalValue(v reflect.Value) string {
	switch v.Kind() {
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return fmt.Sprintf("0x%X", v.Uint())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.String:
		return v.String()
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return hex.EncodeToString(v.Bytes())
		}
		parts := make([]string, 0, v.Len())
		for i := 0; i < v.Len(); i++ {
			parts = append(parts, goldenCanonicalValue(v.Index(i)))
		}
		return strings.Join(parts, ",")
	case reflect.Struct:
		parts := make([]string, 0, v.NumField())
		for i := 0; i < v.NumField(); i++ {
			parts = append(parts, goldenCanonicalValue(v.Field(i)))
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	return fmt.Sprintf("%v", v.Interface())
}

// TestGoldenVectorsAreIndependent 断言：期望 hex 不是「照着库的实现抄出来的」，
// 而是可以按协议规则手工推算出来——这里用一套独立实现重新拼一遍并与 JSON 比对。
func TestGoldenVectorsAreIndependent(t *testing.T) {
	file := goldenLoad(t)

	for _, v := range file.Vectors {
		v := v
		t.Run(v.Name, func(t *testing.T) {
			want, err := hex.DecodeString(v.ExpectedHex)
			if err != nil {
				t.Fatalf("expected_hex %q is not valid hex: %v", v.ExpectedHex, err)
			}
			got, err := goldenManualEncode(v.Fields)
			if err != nil {
				t.Fatalf("manual encoding failed: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("manual encoding mismatch:\n got  %s\n want %s", hex.EncodeToString(got), v.ExpectedHex)
			}
		})
	}
}

// goldenManualEncode 依据 JSON 里的字段描述，独立拼出期望字节。
//
// 这条路径完全不看库的实现，只按协议规则拼装：
//   - 位域：MSB 优先，从当前字节的最高位开始填，写满一个字节后再写下一个；
//   - 非位域的整数/字节：写之前先对齐到字节边界；
//   - 条件字段：条件不成立时一个字节都不占；
//   - count 驱动的数组：按 tag 里的端序逐个写出元素。
func goldenManualEncode(fields []goldenFieldJSON) ([]byte, error) {
	var out []byte
	var bitBuf byte
	var bitCount uint

	flushBits := func() {
		if bitCount > 0 {
			out = append(out, bitBuf)
			bitBuf = 0
			bitCount = 0
		}
	}
	writeBits := func(value uint64, n uint) {
		for i := int(n) - 1; i >= 0; i-- {
			bit := byte((value >> uint(i)) & 1)
			bitBuf = (bitBuf << 1) | bit
			bitCount++
			if bitCount == 8 {
				out = append(out, bitBuf)
				bitBuf = 0
				bitCount = 0
			}
		}
	}
	writeUint := func(value uint64, size int, little bool) {
		flushBits()
		if little {
			for i := 0; i < size; i++ {
				out = append(out, byte(value>>(8*uint(i))))
			}
			return
		}
		for i := size - 1; i >= 0; i-- {
			out = append(out, byte(value>>(8*uint(i))))
		}
	}

	// 条件字段引用的是同一个结构体里的另一个字段，先把它们的值收集起来。
	values := make(map[string]string, len(fields))
	for _, f := range fields {
		values[f.Name] = f.Value
	}

	for _, f := range fields {
		// 条件不成立的字段不占任何字节。
		if cond, ok := goldenTagOption(f.Tag, "cond"); ok {
			if values[cond] == "false" {
				continue
			}
		}

		bits, hasBits := goldenTagOptionInt(f.Tag, "bits")
		if hasBits {
			var value uint64
			if f.Type == "bool" {
				if f.Value == "true" {
					value = 1
				}
			} else {
				v, err := goldenParseUint(f.Value)
				if err != nil {
					return nil, err
				}
				value = v
			}
			if bits > 0 && value >= uint64(1)<<uint(bits) {
				return nil, fmt.Errorf("field %s: value %s does not fit in %d bits", f.Name, f.Value, bits)
			}
			writeBits(value, uint(bits))
			continue
		}

		endian, _ := goldenTagOption(f.Tag, "endian")
		little := endian == "little"

		switch f.Type {
		case "[]byte":
			raw, err := hex.DecodeString(f.Value)
			if err != nil {
				return nil, err
			}
			flushBits()
			out = append(out, raw...)
		case "[]uint16":
			flushBits()
			for _, part := range strings.Split(f.Value, ",") {
				value, err := goldenParseUint(part)
				if err != nil {
					return nil, err
				}
				writeUint(value, 2, little)
			}
		case "uint8":
			value, err := goldenParseUint(f.Value)
			if err != nil {
				return nil, err
			}
			writeUint(value, 1, little)
		case "uint16":
			value, err := goldenParseUint(f.Value)
			if err != nil {
				return nil, err
			}
			writeUint(value, 2, little)
		case "uint32":
			value, err := goldenParseUint(f.Value)
			if err != nil {
				return nil, err
			}
			writeUint(value, 4, little)
		default:
			if len(f.Fields) == 0 {
				return nil, fmt.Errorf("field %q: unhandled type %q", f.Name, f.Type)
			}
			// 嵌套结构体：按内层字段的描述递归拼装。
			sub, err := goldenManualEncode(f.Fields)
			if err != nil {
				return nil, err
			}
			flushBits()
			out = append(out, sub...)
		}
	}
	flushBits()
	return out, nil
}

// goldenTagOption 从 deku tag 里取出某个选项的值。
//
// tag 的完整写法是 `deku:"bits=4,endian=big"`，这里先剥掉外层的 deku:"..."。
func goldenTagOption(tag string, key string) (string, bool) {
	inner := tag
	if strings.HasPrefix(inner, "deku:") {
		inner = strings.TrimPrefix(inner, "deku:")
		inner = strings.Trim(inner, `"`)
	}
	for _, part := range strings.Split(inner, ",") {
		part = strings.TrimSpace(part)
		if !strings.HasPrefix(part, key+"=") {
			continue
		}
		return strings.TrimPrefix(part, key+"="), true
	}
	return "", false
}

// goldenTagOptionInt 从 deku tag 里取出某个整型选项的值。
func goldenTagOptionInt(tag string, key string) (int, bool) {
	value, ok := goldenTagOption(tag, key)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, false
	}
	return n, true
}

// goldenParseUint 解析 0x 前缀或十进制的无符号整数。
func goldenParseUint(s string) (uint64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty integer")
	}
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		return strconv.ParseUint(s[2:], 16, 64)
	}
	return strconv.ParseUint(s, 10, 64)
}
