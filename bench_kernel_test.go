package bytes

import (
	"bytes"
	"io"
	"testing"
)

// ② 新增入口的基准（① 的 benchmark_test.go 保持原样，作为前后对比的口径）。

// BenchmarkMarshalAppendSmall 有余量的 dst：不分配。
func BenchmarkMarshalAppendSmall(b *testing.B) {
	withoutCacheStats(b)
	pkt := smallPacket
	dst := make([]byte, 0, 64)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := MarshalAppend(dst[:0], &pkt)
		if err != nil {
			b.Fatal(err)
		}
		dst = out[:0]
	}
}

// BenchmarkEncoderSmall 流式编码：稳定状态下 0 allocs/op，每帧一次 Write。
func BenchmarkEncoderSmall(b *testing.B) {
	withoutCacheStats(b)
	w := &discardWriter{}
	enc := NewEncoder(w)
	pkt := smallPacket
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := enc.Encode(&pkt); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkDecoderSmall 流式解码：读路径 0 allocs/op（目标结构体按指针传入）。
func BenchmarkDecoderSmall(b *testing.B) {
	withoutCacheStats(b)
	frames := bytes.Repeat(smallPacketData, 1<<16)
	dec := NewDecoder(bytes.NewReader(frames))
	var pkt SmallPacket
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := dec.Decode(&pkt); err != nil {
			if err == io.EOF {
				dec = NewDecoder(bytes.NewReader(frames))
				continue
			}
			b.Fatal(err)
		}
	}
}

// BenchmarkMarshalSmallParallel 多核并发 Marshal 小包基准（A20 防回退）。
func BenchmarkMarshalSmallParallel(b *testing.B) {
	withoutCacheStats(b)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := Marshal(&smallPacket); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkUnmarshalSmallParallel 多核并发 Unmarshal 小包基准（A20 防回退）。
func BenchmarkUnmarshalSmallParallel(b *testing.B) {
	withoutCacheStats(b)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		var pkt SmallPacket
		for pb.Next() {
			if _, err := Unmarshal(smallPacketData, &pkt); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkMarshalAppendSmallParallel 多核并发 MarshalAppend 小包基准（A20 防回退）。
func BenchmarkMarshalAppendSmallParallel(b *testing.B) {
	withoutCacheStats(b)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		buf := make([]byte, 0, 16)
		var err error
		for pb.Next() {
			buf, err = MarshalAppend(buf[:0], &smallPacket)
			if err != nil {
				b.Fatal(err)
			}
		}
	})
}

type discardWriter struct{}

func (*discardWriter) Write(p []byte) (int, error) { return len(p), nil }

// BenchmarkDecoderFrameSmall 长度前缀帧解码：每帧 = 2 字节前缀 + 5 字节报文。
func BenchmarkDecoderFrameSmall(b *testing.B) {
	withoutCacheStats(b)
	frame := append([]byte{0, byte(len(smallPacketData))}, smallPacketData...)
	stream := bytes.Repeat(frame, 1<<16)
	dec := NewDecoder(bytes.NewReader(stream))
	prefix := FramePrefix{Size: 2}
	var pkt SmallPacket
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := dec.DecodeFrame(&pkt, prefix); err != nil {
			if err == io.EOF {
				dec = NewDecoder(bytes.NewReader(stream))
				continue
			}
			b.Fatal(err)
		}
	}
}
