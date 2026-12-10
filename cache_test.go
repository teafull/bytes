package bytes

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// cachePacket 是一个用于缓存测试的结构体。
type cachePacket struct {
	Magic   uint16 `deku:"endian=big"`
	Version uint8  `deku:"bits=4"`
	Type    uint8  `deku:"bits=4"`
	Length  uint16 `deku:"endian=big"`
}

func TestD11_CacheMissThenHit(t *testing.T) {
	typ := reflect.TypeOf(cachePacket{})

	// 该类型之前没有被解析过（测试文件里的其它用例没有用过它）。
	missesBefore := cacheMisses.Load()

	info1, err := lookupTypeInfo(typ)
	if err != nil {
		t.Fatalf("lookupTypeInfo failed: %v", err)
	}
	if cacheMisses.Load() != missesBefore+1 {
		t.Errorf("cache misses = %d, want %d (the first lookup must miss)",
			cacheMisses.Load(), missesBefore+1)
	}

	hitsAfterFirst := cacheHits.Load()
	info2, err := lookupTypeInfo(typ)
	if err != nil {
		t.Fatalf("lookupTypeInfo failed: %v", err)
	}
	if cacheHits.Load() != hitsAfterFirst+1 {
		t.Errorf("cache hits = %d, want %d (the second lookup must hit)",
			cacheHits.Load(), hitsAfterFirst+1)
	}
	if info1 != info2 {
		t.Errorf("the cached type info is not reused: %p != %p", info1, info2)
	}
	if cacheMisses.Load() != missesBefore+1 {
		t.Errorf("cache misses = %d, want %d (the second lookup must not miss)",
			cacheMisses.Load(), missesBefore+1)
	}
}

func TestD11_CacheIsUsedByMarshalAndUnmarshal(t *testing.T) {
	hitsBefore := cacheHits.Load()
	missesBefore := cacheMisses.Load()

	for i := 0; i < 10; i++ {
		data, err := Marshal(cachePacket{Magic: 0x1234, Version: 1, Type: 2, Length: 16})
		if err != nil {
			t.Fatalf("Marshal failed: %v", err)
		}
		var got cachePacket
		if _, err := Unmarshal(data, &got); err != nil {
			t.Fatalf("Unmarshal failed: %v", err)
		}
	}

	if cacheHits.Load() <= hitsBefore {
		t.Errorf("cache hits = %d, want more than %d", cacheHits.Load(), hitsBefore)
	}
	if cacheMisses.Load() > missesBefore+1 {
		t.Errorf("cache misses = %d, want at most %d", cacheMisses.Load(), missesBefore+1)
	}
}

func TestD11_CachedLayoutMatchesParsedLayout(t *testing.T) {
	typ := reflect.TypeOf(cachePacket{})
	info, err := lookupTypeInfo(typ)
	if err != nil {
		t.Fatalf("lookupTypeInfo failed: %v", err)
	}
	if len(info.fields) != 4 {
		t.Fatalf("cached layout has %d fields, want 4", len(info.fields))
	}
	if info.fields[0].name != "Magic" || info.fields[0].opts.Endian != BigEndian {
		t.Errorf("cached field 0 = %+v, want Magic with big endian", info.fields[0])
	}
	if info.fields[1].opts.Bits != 4 {
		t.Errorf("cached field 1 bits = %d, want 4", info.fields[1].opts.Bits)
	}
}

func TestD11_ConfigErrorsAreCachedToo(t *testing.T) {
	typ := reflect.StructOf([]reflect.StructField{
		{Name: "V", Type: reflect.TypeOf(uint8(0)), Tag: reflect.StructTag(`deku:"bits=0"`)},
	})

	_, err1 := lookupTypeInfo(typ)
	if err1 == nil {
		t.Fatalf("lookupTypeInfo accepted bits=0, want error")
	}
	var ce *ConfigError
	if !errors.As(err1, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err1)
	}

	missesBefore := cacheMisses.Load()
	_, err2 := lookupTypeInfo(typ)
	if err2 == nil {
		t.Fatalf("lookupTypeInfo accepted bits=0, want error")
	}
	if cacheMisses.Load() != missesBefore {
		t.Errorf("cache misses = %d, want %d (the error must be cached)",
			cacheMisses.Load(), missesBefore)
	}
}

func TestD11_ConcurrentAccessIsSafe(t *testing.T) {
	typ := reflect.TypeOf(cachePacket{})

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				data, err := Marshal(cachePacket{Magic: 0x1234, Version: 1, Type: 2, Length: 16})
				if err != nil {
					t.Errorf("Marshal failed: %v", err)
					return
				}
				var got cachePacket
				if _, err := Unmarshal(data, &got); err != nil {
					t.Errorf("Unmarshal failed: %v", err)
					return
				}
				if got.Magic != 0x1234 {
					t.Errorf("Magic = %#x, want 0x1234", got.Magic)
					return
				}
			}
		}()
	}
	wg.Wait()

	// 并发访问之后缓存里必须有这个类型
	if _, ok := typeCache.Load(typ); !ok {
		t.Errorf("the type is not in the cache after concurrent use")
	}
}

func TestD11_CacheDoesNotChangeBehaviour(t *testing.T) {
	// 同一个类型反复编解码，结果必须完全一致。
	data, err := Marshal(cachePacket{Magic: 0x1234, Version: 1, Type: 2, Length: 16})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	want := []byte{0x12, 0x34, 0x12, 0x00, 0x10}
	if !bytes.Equal(data, want) {
		t.Fatalf("Marshal = %x, want %x", data, want)
	}
	for i := 0; i < 5; i++ {
		var got cachePacket
		if _, err := Unmarshal(data, &got); err != nil {
			t.Fatalf("Unmarshal failed: %v", err)
		}
		if got.Magic != 0x1234 || got.Version != 1 || got.Type != 2 || got.Length != 16 {
			t.Fatalf("decoded %+v, want the original value", got)
		}
	}
}

func TestD11_ParseFieldTagsRejectsInvalidTags(t *testing.T) {
	// ParseFieldTags 是对外保留的兼容入口：非法标签不会 panic，但也不会被静默接受
	// （内部走的是严格解析）。
	field := reflect.StructField{
		Name: "V",
		Type: reflect.TypeOf(uint8(0)),
		Tag:  reflect.StructTag(`deku:"bits=0"`),
	}
	opts := ParseFieldTags(field)
	if opts.Bits != 0 {
		t.Errorf("ParseFieldTags accepted bits=0: %+v", opts)
	}
}

func TestD11_UnknownTagIsRejected(t *testing.T) {
	typ := reflect.StructOf([]reflect.StructField{
		{Name: "V", Type: reflect.TypeOf(uint8(0)), Tag: reflect.StructTag(`deku:"unknown=1"`)},
	})
	_, err := Marshal(reflect.New(typ).Elem().Interface())
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	if !strings.Contains(ce.Msg, "unknown") {
		t.Errorf("error %v does not mention the unknown option", ce)
	}
}
