package bytes

import (
	"fmt"
	"testing"
)

type CustomField struct {
	Value uint16
}

func (c *CustomField) MarshalBinary() ([]byte, error) {
	data := make([]byte, 2)
	data[0] = byte(c.Value >> 8)
	data[1] = byte(c.Value)
	return data, nil
}

func (c *CustomField) UnmarshalBinary(data []byte) error {
	if len(data) < 2 {
		return fmt.Errorf("insufficient data")
	}
	c.Value = uint16(data[0])<<8 | uint16(data[1])
	return nil
}

func TestBasicMarshalUnmarshal(t *testing.T) {
	type Packet struct {
		Magic   uint16 `deku:"endian=big"`
		Version uint8  `deku:"bits=4"`
		Type    uint8  `deku:"bits=4"`
		Length  uint16 `deku:"endian=big"`
	}

	original := Packet{
		Magic:   0x1234,
		Version: 1,
		Type:    2,
		Length:  16,
	}

	// Marshal
	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	expectedData := []byte{0x12, 0x34, 0x12, 0x00, 0x10}
	if len(data) != len(expectedData) {
		t.Fatalf("Data length mismatch: got %d, want %d", len(data), len(expectedData))
	}

	// Unmarshal
	var result Packet
	_, err = Unmarshal(data, &result)
	if err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if result != original {
		t.Errorf("Result mismatch:\n got: %+v\nwant: %+v", result, original)
	}
}

func TestConditionalField(t *testing.T) {
	type Packet struct {
		HasHeader bool   `deku:"bits=1"`
		Reserved  uint8  `deku:"bits=7"`
		HeaderLen uint8  `deku:"cond=HasHeader"`
		Length    uint16 `deku:"endian=big"`
	}

	// Test with HasHeader = true
	pkt1 := Packet{
		HasHeader: true,
		Reserved:  0,
		HeaderLen: 4,
		Length:    100,
	}

	data1, err := Marshal(pkt1)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result1 Packet
	_, err = Unmarshal(data1, &result1)
	if err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if result1.HeaderLen != 4 {
		t.Errorf("Expected HeaderLen=4, got %d", result1.HeaderLen)
	}

	// Test with HasHeader = false
	pkt2 := Packet{
		HasHeader: false,
		Reserved:  0,
		Length:    100,
	}

	data2, err := Marshal(pkt2)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result2 Packet
	_, err = Unmarshal(data2, &result2)
	if err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if result2.HeaderLen != 0 {
		t.Errorf("Expected HeaderLen=0, got %d", result2.HeaderLen)
	}
}

func TestByteArray(t *testing.T) {
	type Packet struct {
		Type   uint8
		Length uint8
		Data   [8]byte `deku:"bytes=8"`
	}

	original := Packet{
		Type:   1,
		Length: 8,
		Data:   [8]byte{0, 1, 2, 3, 4, 5, 6, 7},
	}

	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result Packet
	_, err = Unmarshal(data, &result)
	if err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if result.Data != original.Data {
		t.Errorf("Data mismatch:\n got: %v\nwant: %v", result.Data, original.Data)
	}
}

func TestByteSlice(t *testing.T) {
	type Packet struct {
		Type   uint8
		Length uint8 `deku:"count=Length"`
		Data   []byte
	}

	original := Packet{
		Type:   1,
		Length: 4,
		Data:   []byte{1, 2, 3, 4},
	}

	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result Packet
	_, err = Unmarshal(data, &result)
	if err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if len(result.Data) != len(original.Data) {
		t.Fatalf("Data length mismatch: got %d, want %d", len(result.Data), len(original.Data))
	}

	for i := range original.Data {
		if result.Data[i] != original.Data[i] {
			t.Errorf("Data[%d] mismatch: got %d, want %d", i, result.Data[i], original.Data[i])
		}
	}
}

func TestNestedStruct(t *testing.T) {
	type Header struct {
		Magic uint16 `deku:"endian=big"`
		Flags uint16 `deku:"endian=big"`
	}

	type Packet struct {
		Header Header
		Length uint16 `deku:"endian=big"`
	}

	original := Packet{
		Header: Header{
			Magic: 0x1234,
			Flags: 0x5678,
		},
		Length: 100,
	}

	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result Packet
	_, err = Unmarshal(data, &result)
	if err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if result.Header.Magic != original.Header.Magic {
		t.Errorf("Header.Magic mismatch: got %x, want %x", result.Header.Magic, original.Header.Magic)
	}
}

func TestStringField(t *testing.T) {
	type Packet struct {
		Type  uint8
		Name  string `deku:"bytes=8"`
		Value uint16 `deku:"endian=big"`
	}

	original := Packet{
		Type:  1,
		Name:  "testtest",
		Value: 100,
	}

	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result Packet
	_, err = Unmarshal(data, &result)
	if err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if result.Name != original.Name {
		t.Errorf("Name mismatch: got %q, want %q", result.Name, original.Name)
	}
}

func TestPadding(t *testing.T) {
	type Packet struct {
		Type    uint8
		Padding byte   `deku:"pad=3"`
		Length  uint16 `deku:"endian=big"`
	}

	original := Packet{
		Type:   1,
		Length: 100,
	}

	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	expectedLen := 1 + 3 + 2
	if len(data) != expectedLen {
		t.Fatalf("Data length mismatch: got %d, want %d", len(data), expectedLen)
	}

	var result Packet
	_, err = Unmarshal(data, &result)
	if err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if result.Type != original.Type || result.Length != original.Length {
		t.Errorf("Result mismatch:\n got: %+v\nwant: %+v", result, original)
	}
}

func TestCustomMarshaler(t *testing.T) {
	type Packet struct {
		Type   uint8
		Custom CustomField `deku:"bytes=2"`
		Length uint16      `deku:"endian=big"`
	}

	original := Packet{
		Type:   1,
		Custom: CustomField{Value: 0x1234},
		Length: 100,
	}

	data, err := Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result Packet
	_, err = Unmarshal(data, &result)
	if err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if result.Custom.Value != original.Custom.Value {
		t.Errorf("Custom.Value mismatch: got %x, want %x", result.Custom.Value, original.Custom.Value)
	}
}

func ExampleMarshal() {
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

	data, err := Marshal(pkt)
	if err != nil {
		panic(err)
	}
	fmt.Printf("Marshal: %x\n", data)
	// Output: Marshal: 1234120010
}

func ExampleUnmarshal() {
	type Packet struct {
		Magic   uint16 `deku:"endian=big"`
		Version uint8  `deku:"bits=4"`
		Type    uint8  `deku:"bits=4"`
		Length  uint16 `deku:"endian=big"`
	}

	data := []byte{0x12, 0x34, 0x12, 0x00, 0x10}
	var pkt Packet

	_, err := Unmarshal(data, &pkt)
	if err != nil {
		panic(err)
	}
	fmt.Printf("Unmarshal: %+v\n", pkt)
	// Output: Unmarshal: {Magic:4660 Version:1 Type:2 Length:16}
}
