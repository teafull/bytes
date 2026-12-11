package bytes

import (
	"bytes"
	"io"
	"testing"
)

// kernelFuzzCustom 是 fuzz 用的自定义序列化类型：只认恰好 2 字节。
type kernelFuzzCustom struct{ V uint16 }

func (c kernelFuzzCustom) MarshalBinary() ([]byte, error) {
	return []byte{byte(c.V >> 8), byte(c.V)}, nil
}

func (c *kernelFuzzCustom) UnmarshalBinary(b []byte) error {
	if len(b) != 2 {
		return io.ErrUnexpectedEOF
	}
	c.V = uint16(b[0])<<8 | uint16(b[1])
	return nil
}

// kernelFuzzItem 是 count= 驱动的结构体元素（定长 4 字节）。
type kernelFuzzItem struct {
	ID   uint16 `deku:"endian=big"`
	Flag bool   `deku:"bits=1"`
	Pad  uint8  `deku:"bits=7"`
}

// kernelFuzzPacket 把 ② 涉及的字段形态尽量都放进来：
// 结构体级 endian、条件字段、位域、skip、count= 驱动的定长/结构体/字符串元素、
// 定长字节/字符串/数组、自定义类型（bytes=N）、嵌套结构体、C 字符串。
// （pad= 不在这里：填充字节在流上可以是任意值，编码端总是写 0，逐字节往返对它不成立；
// 浮点也不在这里：NaN 的 payload 在 float32→float64 往返里不保证逐位相等。）
type kernelFuzzPacket struct {
	_        struct{} `deku:"endian=little"`
	Version  uint8    `deku:"bits=4"`
	Kind     uint8    `deku:"bits=4"`
	HasExtra bool     `deku:"bits=1"`
	Reserved uint8    `deku:"bits=7"`
	Extra    uint32   `deku:"cond=HasExtra,endian=big"`
	Ignored  uint8    `deku:"skip"`
	Count    uint8
	Words    []uint16         `deku:"count=Count,endian=big"`
	Items    []kernelFuzzItem `deku:"count=Count"`
	Tags     []string         `deku:"count=Count"`
	Raw      []byte           `deku:"bytes=3"`
	Fixed    string           `deku:"bytes=4"`
	Blob     [3]byte
	Custom   kernelFuzzCustom `deku:"bytes=2"`
	Inner    struct {
		S int8  `deku:"bits=4"`
		T uint8 `deku:"bits=4"` // 与 S 填满同一个字节：位域填充位在流上可以是任意值
		R int16
	}
	Name string // C 字符串
}

func kernelFuzzCheckInvariants(t *testing.T, data []byte, n int, err error, p kernelFuzzPacket) {
	if err != nil {
		// 失败时：不匹配裸 io.EOF，且不会返回成功。
		if err == io.EOF {
			t.Fatalf("Unmarshal returned a bare io.EOF for %x", data)
		}
		return
	}
	// 成功时：元素个数与 Count 一致，重新编码逐字节还原被消费的部分。
	if len(p.Words) != int(p.Count) || len(p.Items) != int(p.Count) || len(p.Tags) != int(p.Count) {
		t.Fatalf("count mismatch after decode for %x: %+v", data, p)
	}
	out, err := Marshal(p)
	if err != nil {
		t.Fatalf("Marshal of a decoded value failed: %v (input %x, %+v)", err, data, p)
	}
	if !bytes.Equal(out, data[:n]) {
		t.Fatalf("round-trip mismatch:\n got  %x\n want %x\n value %+v", out, data[:n], p)
	}
}

// kernelFuzzSeeds 用真实编码值生成种子（手写字节串很容易与值的布局对不上）。
func kernelFuzzSeeds(f *testing.F) {
	full := kernelFuzzPacket{
		Version: 1, Kind: 2, HasExtra: true, Extra: 0x01020304, Count: 2,
		Words:  []uint16{0x0102, 0x0304},
		Items:  []kernelFuzzItem{{ID: 1, Flag: true, Pad: 3}, {ID: 2}},
		Tags:   []string{"ab", ""},
		Raw:    []byte{9, 8, 7},
		Fixed:  "xyz",
		Blob:   [3]byte{1, 2, 3},
		Custom: kernelFuzzCustom{0xBEEF},
		Inner: struct {
			S int8  `deku:"bits=4"`
			T uint8 `deku:"bits=4"`
			R int16
		}{S: -3, T: 9, R: 300},
		Name: "tail",
	}
	enc, err := Marshal(full)
	if err != nil {
		f.Fatal(err)
	}
	enc[0] = 0x10 // HasExtra = false
	f.Add(enc)
	f.Add(enc[:len(enc)/2])
	f.Add([]byte{})
	f.Add(bytes.Repeat([]byte{0xFF}, 64))
	f.Add(bytes.Repeat([]byte{0}, 64))
}

// FuzzUnmarshalKernel 一次性入口：随机输入要么正确解析且可逐字节还原，要么明确报错。
func FuzzUnmarshalKernel(f *testing.F) {
	kernelFuzzSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		var p kernelFuzzPacket
		n, err := Unmarshal(data, &p)
		kernelFuzzCheckInvariants(t, data, n, err, p)
	})
}

// FuzzDecoderKernel 流式入口：同样的不变量，外加裸 io.EOF 只出现在新帧起点。
func FuzzDecoderKernel(f *testing.F) {
	kernelFuzzSeeds(f)
	f.Add([]byte{0x05, 0x12})
	f.Fuzz(func(t *testing.T, data []byte) {
		var p kernelFuzzPacket
		err := NewDecoder(bytes.NewReader(data)).Decode(&p)
		if len(data) == 0 {
			if err != io.EOF {
				t.Fatalf("Decode on an empty stream = %v, want bare io.EOF", err)
			}
			return
		}
		if err == io.EOF {
			t.Fatalf("Decode returned a bare io.EOF on a non-empty stream %x", data)
		}
		if err != nil {
			return
		}
		out, merr := Marshal(p)
		if merr != nil {
			t.Fatalf("Marshal of a decoded value failed: %v", merr)
		}
		if !bytes.HasPrefix(data, out) {
			t.Fatalf("stream decode mismatch:\n got  %x\n want prefix of %x", out, data)
		}

		var q kernelFuzzPacket
		if ferr := NewDecoder(bytes.NewReader(data)).DecodeFrame(&q, FramePrefix{Size: 2}); ferr == io.EOF {
			t.Fatalf("DecodeFrame returned a bare io.EOF on a non-empty stream %x", data)
		}
	})
}
