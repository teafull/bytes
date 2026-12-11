package deku

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// 流模式下各种字段类型
// ---------------------------------------------------------------------------

type streamItem struct {
	ID   uint16 `deku:"endian=big"`
	Flag bool   `deku:"bits=1"`
	Pad  uint8  `deku:"bits=7"`
}

type streamEverything struct {
	Magic    uint32 `deku:"endian=big"`
	HasExtra bool
	Extra    uint16 `deku:"cond=HasExtra,endian=little"`
	Reserved [2]byte
	Padding  uint8 `deku:"pad=3"`
	Count    uint8
	Items    []streamItem `deku:"count=Count"`
	Label    string       `deku:"bytes=4"`
	Note     string       `deku:"bytes=6"` // 定长字符串
	Custom   d7Custom     `deku:"bytes=2"`
	Inner    struct {
		V float32
		W float64 `deku:"endian=little"`
	}
	Signed int8        `deku:"bits=4"`
	Tail   CustomField // 未标 bytes= 的自定义字段：必须是最后一个字段，消费剩余
}

func sampleEverything() streamEverything {
	return streamEverything{
		Magic:    0xDEADBEEF,
		HasExtra: true,
		Extra:    0x1234,
		Reserved: [2]byte{0xAA, 0xBB},
		Count:    3,
		Items: []streamItem{
			{ID: 1, Flag: true, Pad: 5},
			{ID: 2, Flag: false, Pad: 0},
			{ID: 3, Flag: true, Pad: 127},
		},
		Label:  "ab",
		Note:   "note",
		Custom: d7Custom{Value: 0x4321},
		Inner: struct {
			V float32
			W float64 `deku:"endian=little"`
		}{V: 2.5, W: -0.5},
		Signed: -8,
		Tail:   CustomField{Value: 0x7777},
	}
}

func TestStreamRoundTripsEveryFieldKind(t *testing.T) {
	original := sampleEverything()
	data, err := Marshal(&original)
	if err != nil {
		t.Fatal(err)
	}
	var viaUnmarshal streamEverything
	if _, err := Unmarshal(data, &viaUnmarshal); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	var buf bytes.Buffer
	if err := NewEncoder(&buf).Encode(&original); err != nil {
		t.Fatal(err)
	}
	// streamEverything 末尾有不带 bytes= 的自定义字段 Tail，无界流上 Decode 必须报错（R1）。
	d := NewDecoder(&buf)
	var got streamEverything
	if err := d.Decode(&got); err == nil || !strings.Contains(err.Error(), "unbounded stream") {
		t.Fatalf("Decode on unbounded stream = %v, want unbounded stream error", err)
	}

	// 在 DecodeFrame 帧内，末尾自定义字段读取帧体剩余字节并正确往返。
	var singleFramed bytes.Buffer
	singleFramed.WriteByte(byte(len(data)))
	singleFramed.Write(data)
	d = NewDecoder(&singleFramed)
	if err := d.DecodeFrame(&got, FramePrefix{Size: 1}); err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if !reflect.DeepEqual(got, viaUnmarshal) {
		t.Fatalf("stream DecodeFrame %+v != Unmarshal %+v", got, viaUnmarshal)
	}
	if err := d.DecodeFrame(new(streamEverything), FramePrefix{Size: 1}); err != io.EOF {
		t.Errorf("DecodeFrame at stream end = %v, want io.EOF", err)
	}

	// 条件不成立时 Extra 不占字节，流式续读同样正确。
	var buf2 bytes.Buffer
	enc := NewEncoder(&buf2)
	without := original
	without.HasExtra = false
	without.Tail = CustomField{Value: 1}
	with := original
	with.Tail = CustomField{Value: 2}
	if err := enc.Encode(&without); err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(&with); err != nil {
		t.Fatal(err)
	}
	// 末尾没有 bytes= 的自定义字段在无界流上会一直读到流结束，所以多帧要用长度前缀帧。
	var framed bytes.Buffer
	for _, m := range []*streamEverything{&without, &with} {
		raw, err := Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		framed.WriteByte(byte(len(raw)))
		framed.Write(raw)
	}
	d = NewDecoder(&framed)
	var a, b streamEverything
	if err := d.DecodeFrame(&a, FramePrefix{Size: 1}); err != nil || a.Extra != 0 || a.Tail.Value != 1 {
		t.Fatalf("first: %+v err=%v", a, err)
	}
	if err := d.DecodeFrame(&b, FramePrefix{Size: 1}); err != nil || b.Extra != 0x1234 || b.Tail.Value != 2 {
		t.Fatalf("second: %+v err=%v", b, err)
	}
	if err := d.DecodeFrame(new(streamEverything), FramePrefix{Size: 1}); err != io.EOF {
		t.Errorf("DecodeFrame at stream end = %v, want io.EOF", err)
	}
}

func TestStreamSliceGrowsInBatchesForStructAndByteElements(t *testing.T) {
	type big struct {
		Count uint32      `deku:"endian=big"`
		Items []d18Item64 `deku:"count=Count"`
		Blob  []byte      // 帧体剩余
	}
	original := big{Count: 300}
	for i := 0; i < 300; i++ {
		original.Items = append(original.Items, d18Item64{A: uint64(i), H: uint64(i) + 1})
	}
	original.Blob = make([]byte, 20000)
	for i := range original.Blob {
		original.Blob[i] = byte(i)
	}
	data, err := Marshal(&original)
	if err != nil {
		t.Fatal(err)
	}

	stream := make([]byte, 4)
	binary.BigEndian.PutUint32(stream, uint32(len(data)))
	stream = append(stream, data...)
	d := NewDecoder(bytes.NewReader(stream), WithBufioSize(64))
	var got big
	if err := d.DecodeFrame(&got, FramePrefix{Size: 4}); err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if !reflect.DeepEqual(got, original) {
		t.Fatalf("stream decode mismatch: len(items)=%d len(blob)=%d", len(got.Items), len(got.Blob))
	}
}

func TestStreamFixedLengthFieldsReportEOF(t *testing.T) {
	type P struct {
		Name string `deku:"bytes=8"`
		Blob []byte `deku:"bytes=8"`
	}
	full, _ := Marshal(P{Name: "ab", Blob: []byte{1, 2, 3, 4, 5, 6, 7, 8}})
	for _, cut := range []int{0, 1, 7, 8, 9, 15} {
		d := NewDecoder(bytes.NewReader(full[:cut]))
		var p P
		err := d.Decode(&p)
		if cut == 0 {
			if err != io.EOF {
				t.Errorf("empty stream: error = %v, want bare io.EOF", err)
			}
			continue
		}
		if !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			t.Errorf("cut=%d: error = %v, want io.ErrUnexpectedEOF", cut, err)
			continue
		}
		var fe *FieldError
		if !errors.As(err, &fe) {
			t.Errorf("cut=%d: error %v is not a *FieldError", cut, err)
		}
	}
	// 恰好够：正常。
	d := NewDecoder(bytes.NewReader(full))
	var p P
	if err := d.Decode(&p); err != nil || p.Name != "ab" || len(p.Blob) != 8 {
		t.Fatalf("Decode: %+v err=%v", p, err)
	}
}

func TestStreamPadAndCStrings(t *testing.T) {
	type P struct {
		A uint8
		P [0]byte
		_ struct{}
		Q uint8 `deku:"pad=2"`
		S string
	}
	data, _ := Marshal(P{A: 1, Q: 0, S: "hi"})
	if !bytes.Equal(data, []byte{1, 0, 0, 'h', 'i', 0}) {
		t.Fatalf("Marshal = %x", data)
	}
	// pad 在流上被截断。
	d := NewDecoder(bytes.NewReader([]byte{1, 0}))
	var p P
	err := d.Decode(&p)
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Path != "Q" || fe.Expect != 2 || fe.Got != 1 || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated pad: %v", err)
	}
	// C 字符串在流上没有 NUL。
	d = NewDecoder(bytes.NewReader([]byte{1, 0, 0, 'h'}))
	err = d.Decode(&p)
	if !errors.As(err, &fe) || fe.Path != "S" || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("unterminated C string in stream: %v", err)
	}
	d = NewDecoder(bytes.NewReader(data))
	if err := d.Decode(&p); err != nil || p.S != "hi" || p.A != 1 {
		t.Fatalf("Decode: %+v err=%v", p, err)
	}
}

func TestStreamPropagatesUnderlyingReaderErrors(t *testing.T) {
	boom := errors.New("boom")
	d := NewDecoder(io.MultiReader(bytes.NewReader(streamFrame[:3]), failingReader{boom}))
	var pkt streamPacket
	err := d.Decode(&pkt)
	if !errors.Is(err, boom) {
		t.Fatalf("Decode error = %v, want the reader's error", err)
	}
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Path != "Length" {
		t.Fatalf("error %v should be a FieldError on the field being read", err)
	}

	// DecodeFrame 读前缀时出错：原样带出。
	d = NewDecoder(failingReader{boom})
	err = d.DecodeFrame(&pkt, FramePrefix{Size: 2})
	if !errors.Is(err, boom) {
		t.Fatalf("DecodeFrame error = %v, want the reader's error", err)
	}
	// 帧体填充被截断在 I/O 错误上。
	d = NewDecoder(io.MultiReader(bytes.NewReader([]byte{0, 7, 0x12, 0x34, 0x12, 0x00, 0x10}), failingReader{boom}))
	err = d.DecodeFrame(&pkt, FramePrefix{Size: 2})
	if !errors.Is(err, boom) {
		t.Fatalf("DecodeFrame padding error = %v, want the reader's error", err)
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func TestFramePrefixVariants(t *testing.T) {
	pkt := wantStreamPacket()
	for _, tc := range []struct {
		name   string
		prefix FramePrefix
		head   []byte
	}{
		{"1 byte", FramePrefix{Size: 1}, []byte{5}},
		{"2 byte", FramePrefix{Size: 2}, []byte{0, 5}},
		{"4 byte", FramePrefix{Size: 4}, []byte{0, 0, 0, 5}},
		{"8 byte", FramePrefix{Size: 8}, []byte{0, 0, 0, 0, 0, 0, 0, 5}},
		{"2 byte little", FramePrefix{Size: 2, Endian: LittleEndian}, []byte{5, 0}},
		{"4 byte little includes self", FramePrefix{Size: 4, Endian: LittleEndian, IncludesSelf: true}, []byte{9, 0, 0, 0}},
		{"8 byte includes self", FramePrefix{Size: 8, IncludesSelf: true}, []byte{0, 0, 0, 0, 0, 0, 0, 13}},
	} {
		stream := append(append([]byte{}, tc.head...), streamFrame...)
		d := NewDecoder(bytes.NewReader(stream))
		var got streamPacket
		if err := d.DecodeFrame(&got, tc.prefix); err != nil {
			t.Errorf("%s: DecodeFrame: %v", tc.name, err)
			continue
		}
		if got != pkt {
			t.Errorf("%s: decoded %+v", tc.name, got)
		}
		if off := d.Offset(); off != int64(len(stream)) {
			t.Errorf("%s: Offset() = %d, want %d", tc.name, off, len(stream))
		}
	}

	// NativeEndian 前缀。
	head := make([]byte, 2)
	binary.NativeEndian.PutUint16(head, 5)
	d := NewDecoder(bytes.NewReader(append(head, streamFrame...)))
	var got streamPacket
	if err := d.DecodeFrame(&got, FramePrefix{Size: 2, Endian: NativeEndian}); err != nil || got != pkt {
		t.Fatalf("native endian prefix: %+v err=%v", got, err)
	}

	// 8 字节前缀的值放不进 int：按非法帧长报错，而不是溢出。
	d = NewDecoder(bytes.NewReader([]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0, 0}))
	err := d.DecodeFrame(&got, FramePrefix{Size: 8, IncludesSelf: true})
	if err == nil || !strings.Contains(err.Error(), "does not fit in int") {
		t.Fatalf("overflowing frame length: err=%v", err)
	}
}

func TestSignedBitFieldsRoundTrip(t *testing.T) {
	type P struct {
		A int8  `deku:"bits=4"`
		B int16 `deku:"bits=12"`
		C int64 `deku:"bits=64"`
		D int32 `deku:"bits=1"`
	}
	original := P{A: -8, B: -2048, C: -5, D: -1}
	data, err := Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got != original {
		t.Fatalf("decoded %+v, want %+v", got, original)
	}
	positive := P{A: 7, B: 2047, C: 5, D: 0}
	data, _ = Marshal(positive)
	if _, err := Unmarshal(data, &got); err != nil || got != positive {
		t.Fatalf("decoded %+v err=%v, want %+v", got, err, positive)
	}
}

func TestNestedCompositeElements(t *testing.T) {
	// bytes=N 用在“切片的切片”上：外层长度是 N 个元素，每个内层切片也按 bytes=N 严格等长。
	type P struct {
		Blobs [][]byte `deku:"bytes=2"`
		Grid  [2][2]uint8
	}
	original := P{Blobs: [][]byte{{1, 2}, {3, 4}}, Grid: [2][2]uint8{{1, 2}, {3, 4}}}
	data, err := Marshal(&original)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte{1, 2, 3, 4, 1, 2, 3, 4}) {
		t.Fatalf("Marshal = %x", data)
	}
	var got P
	if _, err := Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, original) {
		t.Fatalf("decoded %+v, want %+v", got, original)
	}
	// 元素长度不符：编码端报错并带下标。
	_, err = Marshal(P{Blobs: [][]byte{{1}}, Grid: [2][2]uint8{}})
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Path != "Blobs[0]" {
		t.Fatalf("error = %v, want FieldError for Blobs[0]", err)
	}
	// 解码端数据不够：按每个元素 2 字节预检。
	var short P
	_, err = Unmarshal([]byte{1, 2, 3}, &short)
	if !errors.As(err, &fe) || fe.Path != "Blobs[1]" || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("error = %v, want FieldError for Blobs[1]", err)
	}

	// 字符串元素是 C 字符串：至少 1 字节（NUL）。
	type S struct {
		Count uint8
		Names []string `deku:"count=Count"`
	}
	sdata, err := Marshal(S{Count: 2, Names: []string{"ab", ""}})
	if err != nil || !bytes.Equal(sdata, []byte{2, 'a', 'b', 0, 0}) {
		t.Fatalf("Marshal = %x, %v", sdata, err)
	}
	var s S
	if _, err := Unmarshal(sdata, &s); err != nil || !reflect.DeepEqual(s, S{2, []string{"ab", ""}}) {
		t.Fatalf("Unmarshal: %+v err=%v", s, err)
	}
	_, err = Unmarshal([]byte{2, 'a', 'b', 'c'}, &s) // 字节数够两个元素，但第一个元素没有 NUL
	if !errors.As(err, &fe) || fe.Path != "Names[0]" {
		t.Fatalf("unterminated element: error = %v, want FieldError for Names[0]", err)
	}
	_, err = Unmarshal([]byte{3, 'a'}, &s)
	if !errors.As(err, &fe) || fe.Path != "Names[1]" || !strings.Contains(err.Error(), "at least 1 byte") {
		t.Fatalf("count beyond input: error = %v, want FieldError for Names[1]", err)
	}
	// 嵌套两层以上的结构体元素没有计划：明确报错。
	type deep struct {
		Items [][]streamItem
	}
	var dd deep
	if _, err := Unmarshal([]byte{1, 2, 3, 4}, &dd); err == nil || !strings.Contains(err.Error(), "not a struct element") {
		t.Errorf("decode error = %v, want a clear error", err)
	}
	if _, err := Marshal(deep{Items: [][]streamItem{{{ID: 1}}}}); err == nil || !strings.Contains(err.Error(), "not a struct element") {
		t.Errorf("encode error = %v, want a clear error", err)
	}
}

func TestUnsupportedElementKindsAreReportedAtPlanTime(t *testing.T) {
	type ptrs struct {
		Ptrs []*uint8
	}
	var p ptrs
	_, err := Unmarshal([]byte{1}, &p)
	var ce *ConfigError
	if !errors.As(err, &ce) || ce.Field != "Ptrs" || !strings.Contains(err.Error(), "指针字段") {
		t.Fatalf("decode error = %v, want *ConfigError for Ptrs", err)
	}
	one := uint8(1)
	_, err = Marshal(ptrs{Ptrs: []*uint8{&one}})
	if !errors.As(err, &ce) || ce.Field != "Ptrs" || !strings.Contains(err.Error(), "指针字段") {
		t.Fatalf("encode error = %v, want *ConfigError for Ptrs", err)
	}
	type maps struct {
		Count uint8
		Maps  []map[string]uint8 `deku:"count=Count"`
	}
	_, err = Marshal(maps{Count: 1, Maps: []map[string]uint8{{}}})
	if !errors.As(err, &ce) || ce.Field != "Maps" || !strings.Contains(err.Error(), "unsupported kind: map") {
		t.Fatalf("encode error = %v, want *ConfigError for Maps", err)
	}
}

type valueCustom struct{ V uint16 }

func (c valueCustom) MarshalBinary() ([]byte, error) { return []byte{byte(c.V >> 8), byte(c.V)}, nil }
func (c *valueCustom) UnmarshalBinary(b []byte) error {
	c.V = uint16(b[0])<<8 | uint16(b[1])
	return nil
}

func TestValueReceiverCustomTypes(t *testing.T) {
	type P struct {
		Tag  uint8
		C    valueCustom `deku:"bytes=2"`
		N    uint16      `deku:"endian=big"`
		Deep struct {
			C valueCustom `deku:"bytes=2"`
		}
	}
	original := P{Tag: 1, C: valueCustom{0x1234}, N: 2, Deep: struct {
		C valueCustom `deku:"bytes=2"`
	}{valueCustom{0x5678}}}
	byValue, err := Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	byPointer, err := Marshal(&original)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(byValue, byPointer) || !bytes.Equal(byValue, []byte{1, 0x12, 0x34, 0, 2, 0x56, 0x78}) {
		t.Fatalf("Marshal value = %x pointer = %x", byValue, byPointer)
	}
	var got P
	if _, err := Unmarshal(byValue, &got); err != nil || !reflect.DeepEqual(got, original) {
		t.Fatalf("Unmarshal: %+v err=%v", got, err)
	}
}

func TestNativeEndianOption(t *testing.T) {
	type P struct{ V uint16 }
	data, err := Marshal(P{V: 0x0102}, WithEndian(NativeEndian))
	if err != nil {
		t.Fatal(err)
	}
	want := make([]byte, 2)
	binary.NativeEndian.PutUint16(want, 0x0102)
	if !bytes.Equal(data, want) {
		t.Fatalf("Marshal = %x, want %x", data, want)
	}
	var got P
	if _, err := Unmarshal(data, &got, WithEndian(NativeEndian)); err != nil || got.V != 0x0102 {
		t.Fatalf("Unmarshal: %+v err=%v", got, err)
	}
}

func TestEmptyStructReadsNothing(t *testing.T) {
	type empty struct{}
	data, err := Marshal(empty{})
	if err != nil || len(data) != 0 {
		t.Fatalf("Marshal = %x, %v", data, err)
	}
	var buf bytes.Buffer
	if err := NewEncoder(&buf).Encode(empty{}); err != nil || buf.Len() != 0 {
		t.Fatalf("Encode: %v, %d bytes", err, buf.Len())
	}
	d := NewDecoder(bytes.NewReader(nil))
	if err := d.Decode(&struct{}{}); err != nil {
		t.Fatalf("Decode of an empty struct read something: %v", err)
	}
	// 帧长为 0 的空结构体：合法。
	d = NewDecoder(bytes.NewReader([]byte{0}))
	if err := d.DecodeFrame(&struct{}{}, FramePrefix{Size: 1}); err != nil {
		t.Fatalf("DecodeFrame of an empty value in a 0 byte frame: %v", err)
	}
}

func TestFrameErrorLeavesStreamAfterPrefix(t *testing.T) {
	// 超限之后流停在前缀之后（帧体没有被消费）：调用方应视为失步。
	d := NewDecoder(bytes.NewReader([]byte{0, 9, 1, 2, 3, 4, 5, 6, 7, 8, 9}), WithMaxFrameBytes(4))
	err := d.DecodeFrame(new(streamPacket), FramePrefix{Size: 2})
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("error = %v", err)
	}
	if off := d.Offset(); off != 2 {
		t.Errorf("Offset() = %d, want 2", off)
	}
}

func TestDecodeFrameTrailingPolicy(t *testing.T) {
	stream := []byte{6, 0x12, 0x34, 0x12, 0x00, 0x10, 0xAA}
	d := NewDecoder(bytes.NewReader(stream))
	var pkt streamPacket
	if err := d.DecodeFrame(&pkt, FramePrefix{Size: 1}); err != nil {
		t.Fatalf("padding is skipped by default: %v", err)
	}
	if off := d.Offset(); off != 7 {
		t.Errorf("Offset() = %d, want 7", off)
	}
	d = NewDecoder(bytes.NewReader(stream), WithDisallowTrailing())
	err := d.DecodeFrame(&pkt, FramePrefix{Size: 1})
	if !errors.Is(err, ErrTrailingBytes) {
		t.Fatalf("WithDisallowTrailing: error = %v, want ErrTrailingBytes", err)
	}
}

func TestUnmarshalReturnsConsumedBitsOnError(t *testing.T) {
	// 与 ① 一致：出错时返回已经消费的位数整除 8 的结果。
	type P struct {
		A uint8
		B uint8 `deku:"bits=4"`
		C uint16
	}
	// 位域之后先对齐再读整字节：出错时那个不完整的字节已经算作消费（与 ① 一致）。
	n, err := Unmarshal([]byte{1, 0xF0}, &P{})
	if err == nil || n != 2 {
		t.Fatalf("n=%d err=%v, want 2 and an error", n, err)
	}
	bits, err := UnmarshalBits([]byte{1, 0xF0}, &P{})
	if bits != 16 {
		t.Fatalf("bits=%d err=%v, want 16", bits, err)
	}
}

func TestLastCustomFieldInStreamConsumesRestOfFrame(t *testing.T) {
	type P struct {
		A uint8
		C CustomField // 最后一个字段，没有 bytes=：消费帧体剩余
	}
	original := P{A: 1, C: CustomField{Value: 0x1234}}
	data, _ := Marshal(&original)
	if !bytes.Equal(data, []byte{1, 0x12, 0x34}) {
		t.Fatalf("Marshal = %x", data)
	}
	d := NewDecoder(bytes.NewReader(append([]byte{3}, data...)))
	var got P
	if err := d.DecodeFrame(&got, FramePrefix{Size: 1}); err != nil || got != original {
		t.Fatalf("DecodeFrame: %+v err=%v", got, err)
	}
	// 帧体比自定义类型需要的短：帧被截断。
	d = NewDecoder(bytes.NewReader([]byte{3, 1, 0x12}))
	err := d.DecodeFrame(&got, FramePrefix{Size: 1})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated: %v", err)
	}
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Path != "C" {
		t.Fatalf("error %v should be a FieldError on C", err)
	}
	// 自定义字段的 bytes=N 在流上被截断。
	type Q struct {
		C CustomField `deku:"bytes=2"`
	}
	d = NewDecoder(bytes.NewReader([]byte{0x12}))
	err = d.Decode(new(Q))
	if !errors.As(err, &fe) || fe.Path != "C" || fe.Expect != 2 || fe.Got != 1 {
		t.Fatalf("error = %v", err)
	}
}

func TestMarshalStringHelperFormatsFieldErrors(t *testing.T) {
	// FieldError 的几种文案分支（有/无期望长度、有无底层错误）。
	cases := []*FieldError{
		{Op: OpDecode, Path: "A", Err: io.ErrUnexpectedEOF, Expect: 2, Got: 1, ByteOffset: 3, BitOffset: 24},
		{Path: "", Err: nil, Expect: -1, Got: -1},
		{Op: OpEncode, Path: "B.C[2]", Err: fmt.Errorf("x: %w", ErrTooDeep)},
	}
	for _, fe := range cases {
		_ = fe.Error()
		_ = fe.Unwrap()
	}
	if got := cases[0].Error(); !strings.Contains(got, "want 2, got 1") {
		t.Errorf("Error() = %q", got)
	}
	if got := cases[1].Error(); !strings.Contains(got, "<root>: error") {
		t.Errorf("Error() = %q", got)
	}
}

func TestEncodeOffsetsPointAtFieldStart(t *testing.T) {
	type P struct {
		Half uint8 `deku:"bits=4"`
		Bad  uint8 `deku:"bits=4"`
	}
	_, err := Marshal(P{Half: 1, Bad: 16})
	var fe *FieldError
	if !errors.As(err, &fe) || fe.ByteOffset != 0 || fe.BitOffset != 4 {
		t.Fatalf("error = %v, want BitOffset 4", err)
	}
}

func TestStreamCStringIsBoundedByMaxElements(t *testing.T) {
	// 流上的 C 字符串由对端决定长度：对端一直不发 NUL 时，读到 MaxElements 就报错，
	// 不会无限占内存。切片模式的输入本来就由调用方持有，不受影响（与 ① 一致）。
	type P struct {
		Name string
	}
	long := bytes.Repeat([]byte{'x'}, 1000)
	d := NewDecoder(bytes.NewReader(long), WithMaxElements(64))
	err := d.Decode(new(P))
	if !errors.Is(err, ErrTooManyElements) {
		t.Fatalf("stream error = %v, want ErrTooManyElements", err)
	}
	if _, err := Unmarshal(long, new(P), WithMaxElements(64)); err == nil {
		t.Fatal("Unmarshal accepted an unterminated C string, want error")
	} else if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("Unmarshal error = %v, want io.ErrUnexpectedEOF", err)
	}
	d = NewDecoder(bytes.NewReader(append(append([]byte{}, long...), 0)), WithMaxElements(64))
	if err := d.Decode(new(P)); !errors.Is(err, ErrTooManyElements) {
		t.Fatalf("stream error = %v, want ErrTooManyElements (the limit fires before the NUL)", err)
	}
	d = NewDecoder(bytes.NewReader(append(append([]byte{}, long[:64]...), 0)), WithMaxElements(64))
	var p P
	if err := d.Decode(&p); err != nil || len(p.Name) != 64 {
		t.Fatalf("Decode: len=%d err=%v", len(p.Name), err)
	}
}
