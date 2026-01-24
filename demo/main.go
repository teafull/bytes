package main

import (
	"encoding/hex"
	"fmt"

	"github.com/teafull/bytes"
)

func main() {
	fmt.Println("=== Bytes 库演示 ===")
	fmt.Println()

	// 1. 基本使用
	fmt.Println("1. 基本使用")
	type Packet struct {
		Magic   uint16 `deku:"endian=big"`
		Version uint8  `deku:"bits=4"`
		Type    uint8  `deku:"bits=4"`
		Length  uint16 `deku:"endian=big"`
	}

	pkt := Packet{
		Magic:   0x1234,
		Version: 1,
		Type:    2,
		Length:  16,
	}

	data, err := bytes.Marshal(pkt)
	if err != nil {
		panic(err)
	}
	fmt.Printf("   原始: %+v\n", pkt)
	fmt.Printf("   序列化: %s\n", hex.EncodeToString(data))

	var decoded Packet
	_, err = bytes.Unmarshal(data, &decoded)
	if err != nil {
		panic(err)
	}
	fmt.Printf("   反序列化: %+v\n", decoded)
	fmt.Println()

	// 2. 位字段
	fmt.Println("2. 位字段")
	type BitFields struct {
		Flag1    uint8 `deku:"bits=1"`
		Flag2    uint8 `deku:"bits=1"`
		Reserved uint8 `deku:"bits=6"`
		Value    uint8
	}

	bf := BitFields{
		Flag1:    1,
		Flag2:    0,
		Reserved: 0,
		Value:    42,
	}

	data, err = bytes.Marshal(bf)
	if err != nil {
		panic(err)
	}
	fmt.Printf("   原始: %+v\n", bf)
	fmt.Printf("   序列化: %s\n", hex.EncodeToString(data))

	var decodedBf BitFields
	_, err = bytes.Unmarshal(data, &decodedBf)
	if err != nil {
		panic(err)
	}
	fmt.Printf("   反序列化: %+v\n", decodedBf)
	fmt.Println()

	// 3. 条件字段
	fmt.Println("3. 条件字段")
	type ConditionalPacket struct {
		HasOption bool   `deku:"bits=1"`
		Reserved  uint8  `deku:"bits=7"`
		Option    uint8  `deku:"cond=HasOption"`
		Payload   uint16 `deku:"endian=big"`
	}

	cp1 := ConditionalPacket{
		HasOption: true,
		Reserved:  0,
		Option:    42,
		Payload:   100,
	}
	data1, _ := bytes.Marshal(cp1)
	fmt.Printf("   带选项: %s\n", hex.EncodeToString(data1))

	cp2 := ConditionalPacket{
		HasOption: false,
		Reserved:  0,
		Payload:   100,
	}
	data2, _ := bytes.Marshal(cp2)
	fmt.Printf("   不带选项: %s\n", hex.EncodeToString(data2))
	fmt.Println()

	// 4. 动态数组
	fmt.Println("4. 动态数组")
	type DynamicArray struct {
		Type   uint8
		Count  uint8
		Values []uint16 `deku:"count=Count,endian=big"`
	}

	da := DynamicArray{
		Type:   1,
		Count:  3,
		Values: []uint16{0x1234, 0x5678, 0x9abc},
	}
	data, err = bytes.Marshal(da)
	if err != nil {
		panic(err)
	}
	fmt.Printf("   原始: %+v\n", da)
	fmt.Printf("   序列化: %s\n", hex.EncodeToString(data))

	var decodedDa DynamicArray
	_, err = bytes.Unmarshal(data, &decodedDa)
	if err != nil {
		panic(err)
	}
	fmt.Printf("   反序列化: %+v\n", decodedDa)
	fmt.Println()

	// 5. 嵌套结构体
	fmt.Println("5. 嵌套结构体")
	type Inner struct {
		Value1 uint16 `deku:"endian=big"`
		Value2 uint16 `deku:"endian=big"`
	}

	type Outer struct {
		Header Inner
		Length uint16 `deku:"endian=big"`
	}

	o := Outer{
		Header: Inner{
			Value1: 0x1234,
			Value2: 0x5678,
		},
		Length: 100,
	}
	data, err = bytes.Marshal(o)
	if err != nil {
		panic(err)
	}
	fmt.Printf("   原始: %+v\n", o)
	fmt.Printf("   序列化: %s\n", hex.EncodeToString(data))

	var decodedO Outer
	_, err = bytes.Unmarshal(data, &decodedO)
	if err != nil {
		panic(err)
	}
	fmt.Printf("   反序列化: %+v\n", decodedO)
	fmt.Println()

	// 6. 字段填充
	fmt.Println("6. 字段填充")
	type PaddedPacket struct {
		Type    uint8
		Padding byte   `deku:"pad=3"`
		Length  uint16 `deku:"endian=big"`
	}

	pp := PaddedPacket{
		Type:   1,
		Length: 100,
	}
	data, err = bytes.Marshal(pp)
	if err != nil {
		panic(err)
	}
	fmt.Printf("   原始: %+v\n", pp)
	fmt.Printf("   序列化: %s\n", hex.EncodeToString(data))

	var decodedPp PaddedPacket
	_, err = bytes.Unmarshal(data, &decodedPp)
	if err != nil {
		panic(err)
	}
	fmt.Printf("   反序列化: %+v\n", decodedPp)

	fmt.Println()
	fmt.Println("=== 演示完成 ===")
}
