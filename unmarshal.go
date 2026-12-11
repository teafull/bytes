package bytes

import (
	"fmt"
)

// Unmarshal 从字节数组反序列化到结构体，返回消耗的字节数。
//
// n 是消耗的位数整除 8 的结果；位字段不满一字节的部分不计入（需要位精确值用 UnmarshalBits）。
// 输入在值之后还有剩余字节不报错（用 WithDisallowTrailing 拒绝），输入不够则报错，
// 错误一定包着 io.ErrUnexpectedEOF 而不是裸 io.EOF，且不会是 io.EOF。
//
// 与 Marshal 对称的行为约定见 Marshal 的注释。顶层只接受指向结构体的非空指针（C9）。
// 失败时目标结构体可能已经被部分填充（与 encoding/json 一致），复用前请自行重置。
func Unmarshal(data []byte, v any, opts ...Option) (int, error) {
	bits, err := UnmarshalBits(data, v, opts...)
	return bits / 8, err
}

// UnmarshalBits 与 Unmarshal 相同，但返回消耗的位数（D8）。
//
// 错误信息里的偏移同样可以给出 bit 级定位。
func UnmarshalBits(data []byte, v any, opts ...Option) (int, error) {
	p, rv, err := decodeTarget(v)
	if err != nil {
		return 0, err
	}

	st := getDecState(defaultConfig(), data)
	if len(opts) > 0 {
		if err := applyOptions(&st.cfg, opts); err != nil {
			putDecState(st)
			return 0, err
		}
		st.little = st.cfg.isLittle()
	}
	err = st.decodeTop(p, rv)
	n := st.bits()
	if err == nil && st.cfg.DisallowTrailing && st.pos != st.end {
		err = newFieldError(OpDecode, "", st.pos, int64(st.pos)*8,
			fmt.Sprintf("%d bytes left after the value", st.end-st.pos), 0, st.end-st.pos, ErrTrailingBytes)
	}
	putDecState(st)
	return int(n), err
}
