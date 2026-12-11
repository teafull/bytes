package deku

import "github.com/teafull/deku/internal/tag"

// ByteOrder 表示字节序（internal/tag.ByteOrder 的类型别名）。
type ByteOrder = tag.ByteOrder

const (
	BigEndian    ByteOrder = tag.BigEndian    // 大端序
	LittleEndian ByteOrder = tag.LittleEndian // 小端序
	NativeEndian ByteOrder = tag.NativeEndian // 本机字节序
)

// CustomUnmarshaler 自定义反序列化接口
type CustomUnmarshaler interface {
	UnmarshalBinary(data []byte) error
}

// CustomMarshaler 自定义序列化接口
type CustomMarshaler interface {
	MarshalBinary() ([]byte, error)
}
