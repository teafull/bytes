package deku

import (
	"encoding/binary"
)

// ByteOrder 表示字节序
type ByteOrder int

const (
	BigEndian    ByteOrder = iota // 大端序
	LittleEndian                  // 小端序
	NativeEndian                  // 本机字节序
)

// binaryOrder 返回 ByteOrder 对应的 encoding/binary 字节序。
//
// NativeEndian 按运行时判断（D9），不再固定为小端。
func binaryOrder(bo ByteOrder) binary.ByteOrder {
	switch bo {
	case BigEndian:
		return binary.BigEndian
	case LittleEndian:
		return binary.LittleEndian
	case NativeEndian:
		return binary.NativeEndian
	default:
		return binary.BigEndian
	}
}

// String 返回字节序的名称。
func (bo ByteOrder) String() string {
	switch bo {
	case BigEndian:
		return "big"
	case LittleEndian:
		return "little"
	case NativeEndian:
		return "native"
	default:
		return "unknown"
	}
}

// FieldOptions 表示字段的选项
//
// Deprecated: 内部已不用，待公开面终稿清单处置，计划 v1.1/④ 移除。
type FieldOptions struct {
	Endian    ByteOrder // 字节序
	Bits      int       // 位宽
	Bytes     int       // 字节宽度
	Condition string    // 条件表达式
	Count     string    // 计数表达式
	Skip      bool      // 是否跳过
	Default   string    // 默认值
	Pad       int       // 填充字节数

	// HasEndian 标记 tag 中是否显式声明了 endian=。
	HasEndian bool
}

// BitReader 位读取器接口
//
// Deprecated: 内部已不用，待公开面终稿清单处置，计划 v1.1/④ 移除。
type BitReader interface {
	ReadBits(n uint) (uint64, error)
	ReadByte() (byte, error)
	ReadBytes(p []byte) (int, error)
	Align() error
	Position() int
}

// BitWriter 位写入器接口
//
// Deprecated: 内部已不用，待公开面终稿清单处置，计划 v1.1/④ 移除。
type BitWriter interface {
	WriteBits(n uint, value uint64) error
	WriteByte(b byte) error
	WriteBytes(p []byte) (int, error)
	Align() error
}

// BinaryReader 二进制读取器
//
// Deprecated: 内部已不用，待公开面终稿清单处置，计划 v1.1/④ 移除。
type BinaryReader struct {
	br  *BitStreamReader
	pos int
	bo  binary.ByteOrder
	buf []byte
}

// NewBinaryReader 创建二进制读取器。
//
// Deprecated: 内部已不用，待公开面终稿清单处置，计划 v1.1/④ 移除。
func NewBinaryReader(br *BitStreamReader, bo ByteOrder) *BinaryReader {
	return &BinaryReader{
		br: br,
		bo: binaryOrder(bo),
	}
}

func (br *BinaryReader) ReadByte() (byte, error) {
	if len(br.buf) > 0 {
		b := br.buf[0]
		br.buf = br.buf[1:]
		br.pos++
		return b, nil
	}
	return br.br.ReadByte()
}

func (br *BinaryReader) ReadBytes(p []byte) (int, error) {
	if len(br.buf) >= len(p) {
		copy(p, br.buf[:len(p)])
		br.buf = br.buf[len(p):]
		br.pos += len(p)
		return len(p), nil
	}
	return br.br.ReadBytes(p)
}

func (br *BinaryReader) ReadUint16() (uint16, error) {
	var b [2]byte
	_, err := br.ReadBytes(b[:])
	if err != nil {
		return 0, err
	}
	return br.bo.Uint16(b[:]), nil
}

func (br *BinaryReader) ReadUint32() (uint32, error) {
	var b [4]byte
	_, err := br.ReadBytes(b[:])
	if err != nil {
		return 0, err
	}
	return br.bo.Uint32(b[:]), nil
}

func (br *BinaryReader) ReadUint64() (uint64, error) {
	var b [8]byte
	_, err := br.ReadBytes(b[:])
	if err != nil {
		return 0, err
	}
	return br.bo.Uint64(b[:]), nil
}

func (br *BinaryReader) ReadInt16() (int16, error) {
	u, err := br.ReadUint16()
	return int16(u), err
}

func (br *BinaryReader) ReadInt32() (int32, error) {
	u, err := br.ReadUint32()
	return int32(u), err
}

func (br *BinaryReader) ReadInt64() (int64, error) {
	u, err := br.ReadUint64()
	return int64(u), err
}

func (br *BinaryReader) SetBuffer(buf []byte) {
	br.buf = buf
}

func (br *BinaryReader) Position() int {
	return br.pos
}

// BinaryWriter 二进制写入器
//
// Deprecated: 内部已不用，待公开面终稿清单处置，计划 v1.1/④ 移除。
type BinaryWriter struct {
	bw  *BitStreamWriter
	bo  binary.ByteOrder
	buf []byte
}

// NewBinaryWriter 创建二进制写入器。
//
// Deprecated: 内部已不用，待公开面终稿清单处置，计划 v1.1/④ 移除。
func NewBinaryWriter(bw *BitStreamWriter, bo ByteOrder) *BinaryWriter {
	return &BinaryWriter{
		bw: bw,
		bo: binaryOrder(bo),
	}
}

func (bw *BinaryWriter) WriteByte(b byte) error {
	return bw.bw.WriteByte(b)
}

func (bw *BinaryWriter) WriteBytes(p []byte) (int, error) {
	return bw.bw.WriteBytes(p)
}

func (bw *BinaryWriter) WriteUint16(v uint16) error {
	b := make([]byte, 2)
	bw.bo.PutUint16(b, v)
	_, err := bw.bw.WriteBytes(b)
	return err
}

func (bw *BinaryWriter) WriteUint32(v uint32) error {
	b := make([]byte, 4)
	bw.bo.PutUint32(b, v)
	_, err := bw.bw.WriteBytes(b)
	return err
}

func (bw *BinaryWriter) WriteUint64(v uint64) error {
	b := make([]byte, 8)
	bw.bo.PutUint64(b, v)
	_, err := bw.bw.WriteBytes(b)
	return err
}

func (bw *BinaryWriter) WriteInt16(v int16) error {
	b := make([]byte, 2)
	bw.bo.PutUint16(b, uint16(v))
	_, err := bw.bw.WriteBytes(b)
	return err
}

func (bw *BinaryWriter) WriteInt32(v int32) error {
	b := make([]byte, 4)
	bw.bo.PutUint32(b, uint32(v))
	_, err := bw.bw.WriteBytes(b)
	return err
}

func (bw *BinaryWriter) WriteInt64(v int64) error {
	b := make([]byte, 8)
	bw.bo.PutUint64(b, uint64(v))
	_, err := bw.bw.WriteBytes(b)
	return err
}

func (bw *BinaryWriter) Bytes() []byte {
	return bw.bw.Bytes()
}

func (bw *BinaryWriter) Reset() {
	bw.bw.Reset()
}

// CustomUnmarshaler 自定义反序列化接口
type CustomUnmarshaler interface {
	UnmarshalBinary(data []byte) error
}

// CustomMarshaler 自定义序列化接口
type CustomMarshaler interface {
	MarshalBinary() ([]byte, error)
}
