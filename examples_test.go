package deku_test

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"

	"github.com/teafull/deku"
)

func ExampleMarshal() {
	type Header struct {
		Magic   uint16 `deku:"endian=big"`
		Version uint8  `deku:"bits=4"`
		Type    uint8  `deku:"bits=4"`
		Length  uint16 `deku:"endian=big"`
	}

	data, err := deku.Marshal(Header{
		Magic:   0x1234,
		Version: 1,
		Type:    2,
		Length:  16,
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(hex.EncodeToString(data))
	// Output:
	// 1234120010
}

func ExampleUnmarshal() {
	type Header struct {
		Magic   uint16 `deku:"endian=big"`
		Version uint8  `deku:"bits=4"`
		Type    uint8  `deku:"bits=4"`
		Length  uint16 `deku:"endian=big"`
	}

	raw, _ := hex.DecodeString("1234120010")
	var h Header
	if _, err := deku.Unmarshal(raw, &h); err != nil {
		panic(err)
	}
	fmt.Printf("magic=%#x version=%d type=%d len=%d\n", h.Magic, h.Version, h.Type, h.Length)
	// Output:
	// magic=0x1234 version=1 type=2 len=16
}

func ExampleDecoder() {
	type Frame struct {
		Kind uint8
		Len  uint8
		Body []byte `deku:"count=Len"`
	}

	var buf bytes.Buffer
	enc := deku.NewEncoder(&buf)
	_ = enc.Encode(Frame{Kind: 1, Len: 2, Body: []byte{0xaa, 0xbb}})
	_ = enc.Encode(Frame{Kind: 2, Len: 1, Body: []byte{0xcc}})

	dec := deku.NewDecoder(&buf)
	for {
		var f Frame
		err := dec.Decode(&f)
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		fmt.Printf("kind=%d body=%x\n", f.Kind, f.Body)
	}
	// Output:
	// kind=1 body=aabb
	// kind=2 body=cc
}
