package bytes

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// Op 表示一次编码/解码操作。
type Op string

const (
	// OpEncode 表示序列化（Marshal）。
	OpEncode Op = "encode"
	// OpDecode 表示反序列化（Unmarshal）。
	OpDecode Op = "decode"
)

// 哨兵错误，可以用 errors.Is 判定。
var (
	// ErrCountMismatch 表示 count= 表达式的取值与实际元素个数不一致（D2）。
	ErrCountMismatch = errors.New("count mismatch")
	// ErrTrailingBytes 表示输入缓冲区尾部还有未消费的字节。
	ErrTrailingBytes = errors.New("trailing bytes")
	// ErrTooManyElements 表示集合长度超过了配置的上限（D3）。
	ErrTooManyElements = errors.New("too many elements")
	// ErrTooDeep 表示嵌套深度超过了配置的上限（D3）。
	ErrTooDeep = errors.New("too deep")
	// ErrFrameTooLarge 表示单帧数据超过了配置的上限。
	ErrFrameTooLarge = errors.New("frame too large")
	// ErrValueOutOfRange 表示写入的值放不进指定的位宽（D4）。
	ErrValueOutOfRange = errors.New("value out of range")
	// ErrLengthMismatch 表示编码时定长字段（bytes=N）的实际长度与声明不符（D5）。
	ErrLengthMismatch = errors.New("length mismatch")
)

// FieldError 描述一次字段级别的错误（D13）。
//
// 所有字段级别的失败都会带上字段路径、字节偏移与位偏移，便于调用方定位问题：
//
//	var fe *bytes.FieldError
//	if errors.As(err, &fe) {
//	    fmt.Println(fe.Op, fe.Path, fe.ByteOffset, fe.BitOffset, fe.Err)
//	}
type FieldError struct {
	// Op 出错时的操作：encode 或 decode。
	Op Op
	// Path 字段路径，例如 "Inner.Option" 或 "Values[3].Name"。
	Path string
	// BitOffset 出错位置对应的位偏移（从 0 开始）。
	BitOffset int64
	// ByteOffset 出错位置对应的字节偏移（从 0 开始）。
	ByteOffset int
	// Expect 期望的字节长度，-1 表示不适用。
	Expect int
	// Got 实际可用的字节长度，-1 表示不适用。
	Got int
	// Err 底层错误。
	Err error
}

// Error 实现 error 接口。
func (e *FieldError) Error() string {
	var b strings.Builder
	b.WriteString("bytes: ")
	if e.Op != "" {
		b.WriteString(string(e.Op))
		b.WriteString(": ")
	}
	b.WriteString("field ")
	if e.Path == "" {
		b.WriteString("<root>")
	} else {
		b.WriteString(e.Path)
	}
	b.WriteString(": ")
	if e.Err != nil {
		b.WriteString(e.Err.Error())
	} else {
		b.WriteString("error")
	}
	if e.Expect >= 0 {
		fmt.Fprintf(&b, ": want %d", e.Expect)
		if e.Got >= 0 {
			fmt.Fprintf(&b, ", got %d", e.Got)
		}
	}
	fmt.Fprintf(&b, " (at byte offset %d, bit %d)", e.ByteOffset, e.BitOffset)
	return b.String()
}

// Unwrap 返回底层错误，支持 errors.Is / errors.As 继续向下匹配。
func (e *FieldError) Unwrap() error { return e.Err }

// ConfigError 描述一个结构体标签的配置错误（C1/C8 等）。
type ConfigError struct {
	// Type 出错字段所属的结构体类型。
	Type reflect.Type
	// Field 出错的字段名。
	Field string
	// Msg 错误描述。
	Msg string
}

// Error 实现 error 接口。
func (e *ConfigError) Error() string {
	var b strings.Builder
	b.WriteString("bytes: invalid deku tag")
	if e.Type != nil {
		b.WriteString(" in ")
		b.WriteString(e.Type.String())
		if e.Field != "" {
			b.WriteString(".")
			b.WriteString(e.Field)
		}
	}
	b.WriteString(": ")
	b.WriteString(e.Msg)
	return b.String()
}

// newFieldError 创建一个字段错误。
func newFieldError(op Op, path string, byteOffset int, bitOffset int64, msg string, expect, got int, cause error) *FieldError {
	return &FieldError{
		Op:         op,
		Path:       path,
		BitOffset:  bitOffset,
		ByteOffset: byteOffset,
		Expect:     expect,
		Got:        got,
		Err:        cause,
	}
}

// attachFieldPath 把字段名/元素下标追加到错误路径前面。
//
// 路径始终相对于当前结构体：内层错误返回 "Option"，外层结构体再补上 "Inner"，
// 最终得到 "Inner.Option"。
func attachFieldPath(op Op, name string, byteOffset int, bitOffset int64, err error) error {
	if err == nil {
		return nil
	}
	var fe *FieldError
	if errors.As(err, &fe) {
		switch {
		case fe.Path == "":
			fe.Path = name
		case name == "":
			// 保持原路径
		case strings.HasPrefix(fe.Path, "["):
			// 元素下标：Items[0].Len
			fe.Path = name + fe.Path
		default:
			fe.Path = name + "." + fe.Path
		}
		if fe.Op == "" {
			fe.Op = op
		}
		if fe.ByteOffset < 0 {
			fe.ByteOffset = byteOffset
		}
		if fe.BitOffset < 0 {
			fe.BitOffset = bitOffset
		}
		return fe
	}
	return &FieldError{
		Op:         op,
		Path:       name,
		BitOffset:  bitOffset,
		ByteOffset: byteOffset,
		Expect:     -1,
		Got:        -1,
		Err:        err,
	}
}
