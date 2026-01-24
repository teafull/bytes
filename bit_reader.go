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
	return &BitStreamReader{
		data:   data,
		length: len(data),
	}
}

func (br *BitStreamReader) ReadBits(n uint) (uint64, error) {
	if n > 64 {
		return 0, fmt.Errorf("cannot read more than 64 bits")
	}

	var result uint64
	remaining := n

	for remaining > 0 {
		if br.position >= br.length {
			return 0, io.EOF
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

func (br *BitStreamReader) ReadByte() (byte, error) {
	if br.bitPos != 0 {
		// 对齐到字节边界
		if err := br.Align(); err != nil {
			return 0, err
		}
	}
	if br.position >= br.length {
		return 0, io.EOF
	}
	b := br.data[br.position]
	br.position++
	return b, nil
}

func (br *BitStreamReader) ReadBytes(p []byte) (int, error) {
	if br.bitPos != 0 {
		if err := br.Align(); err != nil {
			return 0, err
		}
	}
	available := br.length - br.position
	n := len(p)
	if available < n {
		n = available
	}
	copy(p, br.data[br.position:br.position+n])
	br.position += n
	return n, nil
}

func (br *BitStreamReader) Align() error {
	if br.bitPos != 0 {
		br.bitPos = 0
		br.position++
	}
	return nil
}

func (br *BitStreamReader) Position() int {
	return br.position
}

func (br *BitStreamReader) SetPosition(pos int) error {
	if pos < 0 || pos > br.length {
		return errors.New("invalid position")
	}
	br.position = pos
	br.bitPos = 0
	return nil
}
