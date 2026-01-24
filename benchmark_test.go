package bytes

import (
	"testing"
)

// 小型数据包测试
type SmallPacket struct {
	Magic   uint16 `deku:"endian=big"`
	Version uint8  `deku:"bits=4"`
	Type    uint8  `deku:"bits=4"`
	Length  uint16 `deku:"endian=big"`
}

var smallPacket = SmallPacket{
	Magic:   0x1234,
	Version: 1,
	Type:    2,
	Length:  16,
}

var smallPacketData = []byte{0x12, 0x34, 0x12, 0x00, 0x10}

// 中型数据包测试
type MediumPacket struct {
	Magic        uint16 `deku:"endian=big"`
	Version      uint8  `deku:"bits=4"`
	Type         uint8  `deku:"bits=4"`
	Flags        uint8
	HasOption    bool   `deku:"bits=1"`
	Reserved     uint8  `deku:"bits=7"`
	Option       uint8  `deku:"cond=HasOption"`
	Length       uint16 `deku:"endian=big"`
	Checksum     uint16 `deku:"endian=big"`
}

var mediumPacket = MediumPacket{
	Magic:     0x1234,
	Version:   1,
	Type:      2,
	Flags:     0x80,
	HasOption: true,
	Reserved:  0,
	Option:    42,
	Length:    100,
	Checksum:  0x5678,
}

// 大型数据包测试
type LargePacket struct {
	Magic     uint16 `deku:"endian=big"`
	Version   uint8  `deku:"bits=4"`
	Type      uint8  `deku:"bits=4"`
	Flags     uint8
	SeqNumber uint32 `deku:"endian=big"`
	AckNumber uint32 `deku:"endian=big"`
	Window    uint16 `deku:"endian=big"`
	Checksum  uint16 `deku:"endian=big"`
	Urgent    uint16 `deku:"endian=big"`
	Count     uint8
	Data      [128]byte
}

var largePacket = LargePacket{
	Magic:     0x1234,
	Version:   1,
	Type:      2,
	Flags:     0x80,
	SeqNumber: 0x12345678,
	AckNumber: 0x87654321,
	Window:    0x1000,
	Checksum:  0x5678,
	Urgent:    0,
	Count:     128,
	Data:      [128]byte{},
}

// 位字段测试
type BitFieldPacket struct {
	Flag1    uint8 `deku:"bits=1"`
	Flag2    uint8 `deku:"bits=1"`
	Flag3    uint8 `deku:"bits=1"`
	Reserved uint8 `deku:"bits=5"`
	Value    uint8
	Extended uint16 `deku:"bits=12"`
	Tag      uint8  `deku:"bits=4"`
}

var bitFieldPacket = BitFieldPacket{
	Flag1:    1,
	Flag2:    0,
	Flag3:    1,
	Reserved: 0,
	Value:    42,
	Extended: 0xABC,
	Tag:      3,
}

// 动态数组测试
type DynamicArrayPacket struct {
	Type   uint8
	Count  uint8
	Values []uint16 `deku:"count=Count,endian=big"`
}

var dynamicArrayPacket = DynamicArrayPacket{
	Type:   1,
	Count:  10,
	Values: []uint16{1, 2, 3, 4, 5, 6, 7, 8, 9, 10},
}

// 嵌套结构体测试
type InnerStruct struct {
	Value1 uint16 `deku:"endian=big"`
	Value2 uint16 `deku:"endian=big"`
}

type NestedPacket struct {
	Magic   uint16     `deku:"endian=big"`
	Header  InnerStruct
	Length  uint16     `deku:"endian=big"`
}

var nestedPacket = NestedPacket{
	Magic: 0x1234,
	Header: InnerStruct{
		Value1: 0x1234,
		Value2: 0x5678,
	},
	Length: 100,
}

// 条件字段测试
type ConditionalPacket struct {
	HasOption bool  `deku:"bits=1"`
	Reserved  uint8 `deku:"bits=7"`
	Option    uint8 `deku:"cond=HasOption"`
	Payload   uint16 `deku:"endian=big"`
}

var conditionalPacket = ConditionalPacket{
	HasOption: true,
	Reserved:  0,
	Option:    42,
	Payload:   100,
}

// 基准测试：序列化
func BenchmarkMarshalSmall(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, _ = Marshal(smallPacket)
	}
}

func BenchmarkMarshalMedium(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, _ = Marshal(mediumPacket)
	}
}

func BenchmarkMarshalLarge(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, _ = Marshal(largePacket)
	}
}

func BenchmarkMarshalBitField(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, _ = Marshal(bitFieldPacket)
	}
}

func BenchmarkMarshalDynamicArray(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, _ = Marshal(dynamicArrayPacket)
	}
}

func BenchmarkMarshalNested(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, _ = Marshal(nestedPacket)
	}
}

func BenchmarkMarshalConditional(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, _ = Marshal(conditionalPacket)
	}
}

// 基准测试：反序列化
func BenchmarkUnmarshalSmall(b *testing.B) {
	for i := 0; i < b.N; i++ {
		var pkt SmallPacket
		_, _ = Unmarshal(smallPacketData, &pkt)
	}
}

func BenchmarkUnmarshalMedium(b *testing.B) {
	data, _ := Marshal(mediumPacket)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var pkt MediumPacket
		_, _ = Unmarshal(data, &pkt)
	}
}

func BenchmarkUnmarshalLarge(b *testing.B) {
	data, _ := Marshal(largePacket)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var pkt LargePacket
		_, _ = Unmarshal(data, &pkt)
	}
}

func BenchmarkUnmarshalBitField(b *testing.B) {
	data, _ := Marshal(bitFieldPacket)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var pkt BitFieldPacket
		_, _ = Unmarshal(data, &pkt)
	}
}

func BenchmarkUnmarshalDynamicArray(b *testing.B) {
	data, _ := Marshal(dynamicArrayPacket)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var pkt DynamicArrayPacket
		_, _ = Unmarshal(data, &pkt)
	}
}

func BenchmarkUnmarshalNested(b *testing.B) {
	data, _ := Marshal(nestedPacket)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var pkt NestedPacket
		_, _ = Unmarshal(data, &pkt)
	}
}

func BenchmarkUnmarshalConditional(b *testing.B) {
	data, _ := Marshal(conditionalPacket)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var pkt ConditionalPacket
		_, _ = Unmarshal(data, &pkt)
	}
}

// 组合基准测试：序列化+反序列化
func BenchmarkRoundtripSmall(b *testing.B) {
	for i := 0; i < b.N; i++ {
		data, _ := Marshal(smallPacket)
		var pkt SmallPacket
		_, _ = Unmarshal(data, &pkt)
	}
}

func BenchmarkRoundtripMedium(b *testing.B) {
	for i := 0; i < b.N; i++ {
		data, _ := Marshal(mediumPacket)
		var pkt MediumPacket
		_, _ = Unmarshal(data, &pkt)
	}
}

func BenchmarkRoundtripLarge(b *testing.B) {
	for i := 0; i < b.N; i++ {
		data, _ := Marshal(largePacket)
		var pkt LargePacket
		_, _ = Unmarshal(data, &pkt)
	}
}

// 位操作基准测试
func BenchmarkBitWrite(b *testing.B) {
	bw := NewBitStreamWriter()
	for i := 0; i < b.N; i++ {
		bw.WriteBits(4, 0xA)
		bw.WriteBits(4, 0xB)
		bw.WriteBits(8, 0x12)
		bw.WriteBits(16, 0x1234)
		bw.WriteBits(32, 0x12345678)
		bw.Reset()
	}
}

func BenchmarkBitRead(b *testing.B) {
	data := []byte{0xAB, 0x12, 0x34, 0x56, 0x78, 0x9A}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		br := NewBitStreamReader(data)
		br.ReadBits(4)
		br.ReadBits(4)
		br.ReadBits(8)
		br.ReadBits(16)
		br.ReadBits(32)
	}
}

// 内存分配基准测试
func BenchmarkMarshalSmallAllocs(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = Marshal(smallPacket)
	}
}

func BenchmarkUnmarshalSmallAllocs(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		var pkt SmallPacket
		_, _ = Unmarshal(smallPacketData, &pkt)
	}
}

func BenchmarkMarshalLargeAllocs(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = Marshal(largePacket)
	}
}

func BenchmarkUnmarshalLargeAllocs(b *testing.B) {
	data, _ := Marshal(largePacket)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		var pkt LargePacket
		_, _ = Unmarshal(data, &pkt)
	}
}
