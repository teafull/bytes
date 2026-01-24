package bytes

// 示例文件，展示了各种使用场景

// ExampleIPPacket 展示 IP 数据包的序列化和反序列化
/*
func ExampleIPPacket() {
	type IPHeader struct {
		Version        uint8 `deku:"bits=4"`
		IHL            uint8 `deku:"bits=4"`
		TypeOfService  uint8
		TotalLength    uint16 `deku:"endian=big"`
		Identification uint16 `deku:"endian=big"`
		Flags          uint8  `deku:"bits=3"`
		FragmentOffset uint16 `deku:"bits=13,endian=big"`
		TTL            uint8
		Protocol       uint8
		HeaderChecksum uint16 `deku:"endian=big"`
		SourceIP       [4]byte
		DestIP         [4]byte
	}

	header := IPHeader{
		Version:        4,
		IHL:            5,
		TypeOfService:  0,
		TotalLength:    20,
		Identification: 0x1234,
		Flags:          2,
		FragmentOffset: 0,
		TTL:            64,
		Protocol:       6, // TCP
		HeaderChecksum: 0,
		SourceIP:       [4]byte{192, 168, 1, 1},
		DestIP:         [4]byte{192, 168, 1, 2},
	}

	data, err := Marshal(header)
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}
	fmt.Printf("Serialized: %x\n", data)

	var decoded IPHeader
	_, err = Unmarshal(data, &decoded)
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}
	fmt.Printf("Decoded: %+v\n", decoded)
}
*/

// ExampleConditionalFields 展示条件字段的使用
/*
func ExampleConditionalFields() {
	type Packet struct {
		HasOption bool  `deku:"bits=1"`
		Reserved  uint8 `deku:"bits=7"`
		Option    uint8 `deku:"cond=HasOption"`
		Payload   uint16 `deku:"endian=big"`
	}

	// 带选项的包
	pkt1 := Packet{
		HasOption: true,
		Reserved:  0,
		Option:    42,
		Payload:   100,
	}

	data1, _ := Marshal(pkt1)
	fmt.Printf("With option: %x\n", data1)

	// 不带选项的包
	pkt2 := Packet{
		HasOption: false,
		Reserved:  0,
		Payload:   100,
	}

	data2, _ := Marshal(pkt2)
	fmt.Printf("Without option: %x\n", data2)
}
*/

// ExampleDynamicArray 展示动态数组的使用
/*
func ExampleDynamicArray() {
	type Packet struct {
		Type   uint8
		Count  uint8
		Values []uint16 `deku:"count=Count,endian=big"`
	}

	pkt := Packet{
		Type:   1,
		Count:  3,
		Values: []uint16{0x1234, 0x5678, 0x9abc},
	}

	data, err := Marshal(pkt)
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}
	fmt.Printf("Serialized: %x\n", data)

	var decoded Packet
	_, err = Unmarshal(data, &decoded)
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}
	fmt.Printf("Decoded: %+v\n", decoded)
}
*/
