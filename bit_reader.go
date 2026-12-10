package bytes

import (
	"errors"
	"fmt"
	"io"
)

// BitStreamReader 位流读取器
type BitStreamReader struct {
	data     []byte
	position int
	bitPos   uint
	length   int
}

func NewBitStreamReader(data []byte) *BitStreamReader {
	br := &BitStreamReader{}
	br.init(data)
	return br
}

// init 初始化读取缓冲。
func (br *BitStreamReader) init(data []byte) {
	br.data = data
	br.length = len(data)
	br.position = 0
	br.bitPos = 0
}

// readUint 读取一个定长整数，按指定字节序解析。
func (br *BitStreamReader) readUint(size int, order ByteOrder) (uint64, error) {
	var b [8]byte
	if _, err := br.readFull(b[:size]); err != nil {
		return 0, err
	}
	var v uint64
	if order == LittleEndian {
		for i := 0; i < size; i++ {
			v |= uint64(b[i]) << (8 * uint(i))
		}
		return v, nil
	}
	for i := 0; i < size; i++ {
		v = v<<8 | uint64(b[i])
	}
	return v, nil
}

// ReadBits 读取 n 位。数据不足时返回 io.ErrUnexpectedEOF（D1）。
func (br *BitStreamReader) ReadBits(n uint) (uint64, error) {
	if n > 64 {
		return 0, fmt.Errorf("cannot read more than 64 bits")
	}

	var result uint64
	remaining := n

	for remaining > 0 {
		if br.position >= br.length {
			return 0, io.ErrUnexpectedEOF
		}

		bitsAvailable := 8 - br.bitPos
		bitsToRead := bitsAvailable
		if bitsToRead > remaining {
			bitsToRead = remaining
		}

		byteValue := br.data[br.position]
		mask := uint64((1<<bitsToRead - 1) << (bitsAvailable - bitsToRead))
		bitsValue := (uint64(byteValue) & mask) >> (bitsAvailable - bitsToRead)

		result = (result << bitsToRead) | bitsValue
		remaining -= bitsToRead
		br.bitPos += bitsToRead

		if br.bitPos >= 8 {
			br.bitPos = 0
			br.position++
		}
	}

	return result, nil
}

// ReadByte 读取一个字节，必要时先对齐到字节边界。
func (br *BitStreamReader) ReadByte() (byte, error) {
	if br.bitPos != 0 {
		// 对齐到字节边界
		if err := br.Align(); err != nil {
			return 0, err
		}
	}
	if br.position >= br.length {
		return 0, io.ErrUnexpectedEOF
	}
	b := br.data[br.position]
	br.position++
	return b, nil
}

// ReadBytes 读取字节。缓冲不足时返回实际读取的字节数与 io.ErrUnexpectedEOF（D1）。
func (br *BitStreamReader) ReadBytes(p []byte) (int, error) {
	if br.bitPos != 0 {
		if err := br.Align(); err != nil {
			return 0, err
		}
	}
	available := br.length - br.position
	n := len(p)
	if available < n {
		if available > 0 {
			copy(p, br.data[br.position:br.position+available])
		}
		br.position += available
		return available, io.ErrUnexpectedEOF
	}
	copy(p, br.data[br.position:br.position+n])
	br.position += n
	return n, nil
}

// readFull 读取恰好 len(p) 个字节；数据不足时返回已读取的字节数与 io.ErrUnexpectedEOF。
func (br *BitStreamReader) readFull(p []byte) (int, error) {
	if br.bitPos != 0 {
		if err := br.Align(); err != nil {
			return 0, err
		}
	}
	available := br.length - br.position
	if available < len(p) {
		n := 0
		if available > 0 {
			n = copy(p, br.data[br.position:br.position+available])
		}
		br.position += n
		return n, io.ErrUnexpectedEOF
	}
	n := copy(p, br.data[br.position:br.position+len(p)])
	br.position += n
	return n, nil
}

// skip 跳过 n 个字节；数据不足时返回 io.ErrUnexpectedEOF。
func (br *BitStreamReader) skip(n int) error {
	if n <= 0 {
		return nil
	}
	if br.bitPos != 0 {
		if err := br.Align(); err != nil {
			return err
		}
	}
	if br.length-br.position < n {
		br.position = br.length
		return io.ErrUnexpectedEOF
	}
	br.position += n
	return nil
}

// Align 对齐到字节边界，丢弃当前字节剩余的位。
func (br *BitStreamReader) Align() error {
	if br.bitPos != 0 {
		br.bitPos = 0
		br.position++
	}
	return nil
}

// Position 返回已经完整读过的字节数。
func (br *BitStreamReader) Position() int {
	return br.position
}

// BitPosition 返回已经消耗的位数（D8）。
func (br *BitStreamReader) BitPosition() int {
	return br.position*8 + int(br.bitPos)
}

// RemainingBits 返回还没有读过的位数。
func (br *BitStreamReader) RemainingBits() int {
	return (br.length-br.position)*8 - int(br.bitPos)
}

// Remaining 返回还没有读过的字节数。
func (br *BitStreamReader) Remaining() int {
	if br.bitPos != 0 {
		return br.length - br.position - 1
	}
	return br.length - br.position
}

// SetPosition 设置读取位置。
func (br *BitStreamReader) SetPosition(pos int) error {
	if pos < 0 || pos > br.length {
		return errors.New("invalid position")
	}
	br.position = pos
	br.bitPos = 0
	return nil
}
