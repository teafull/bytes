package bytes

import (
	"reflect"
	"testing"
)

// BenchmarkTypeInfoCacheHit 测量缓存命中时的类型元数据查询开销。
func BenchmarkTypeInfoCacheHit(b *testing.B) {
	typ := reflect.TypeOf(cachePacket{})
	if _, err := lookupTypeInfo(typ); err != nil {
		b.Fatalf("lookupTypeInfo failed: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := lookupTypeInfo(typ); err != nil {
			b.Fatalf("lookupTypeInfo failed: %v", err)
		}
	}
}

// BenchmarkTypeInfoCacheMiss 测量缓存未命中（首次解析）时的开销。
//
// 每次都构造一个新的结构体类型，因此必然触发一次解析。
func BenchmarkTypeInfoCacheMiss(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		typ := reflect.StructOf([]reflect.StructField{
			{Name: "Magic", Type: reflect.TypeOf(uint16(0)), Tag: reflect.StructTag(`deku:"endian=big"`)},
			{Name: "Version", Type: reflect.TypeOf(uint8(0)), Tag: reflect.StructTag(`deku:"bits=4"`)},
			{Name: "Type", Type: reflect.TypeOf(uint8(0)), Tag: reflect.StructTag(`deku:"bits=4"`)},
			{Name: "Length", Type: reflect.TypeOf(uint16(0)), Tag: reflect.StructTag(`deku:"endian=big"`)},
		})
		if _, err := lookupTypeInfo(typ); err != nil {
			b.Fatalf("lookupTypeInfo failed: %v", err)
		}
	}
}

// BenchmarkMarshalCached 测量走缓存路径的序列化开销。
func BenchmarkMarshalCached(b *testing.B) {
	pkt := cachePacket{Magic: 0x1234, Version: 1, Type: 2, Length: 16}
	if _, err := Marshal(pkt); err != nil {
		b.Fatalf("Marshal failed: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Marshal(pkt); err != nil {
			b.Fatalf("Marshal failed: %v", err)
		}
	}
}

// BenchmarkUnmarshalCached 测量走缓存路径的反序列化开销。
func BenchmarkUnmarshalCached(b *testing.B) {
	data, err := Marshal(cachePacket{Magic: 0x1234, Version: 1, Type: 2, Length: 16})
	if err != nil {
		b.Fatalf("Marshal failed: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var pkt cachePacket
		if _, err := Unmarshal(data, &pkt); err != nil {
			b.Fatalf("Unmarshal failed: %v", err)
		}
	}
}
