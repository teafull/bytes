package bytes

import (
	"fmt"
)

// BitStreamWriter 位流写入器
type BitStreamWriter struct {
	data   []byte
	bitPos uint
}

func NewBitStreamWriter() *BitStreamWriter {
	return &BitStreamWriter{
		data: make([]byte, 0, 128),
	}
}

func (bw *BitStreamWriter) WriteBits(n uint, value uint64) error {
	if n > 64 {
		return fmt.Errorf("cannot write more than 64 bits")
	}

	remaining := n
	for remaining > 0 {
		if bw.bitPos == 0 {
			bw.data = append(bw.data, 0)
		}

		bitsAvailable := 8 - bw.bitPos
		bitsToWrite := bitsAvailable
		if bitsToWrite > remaining {
			bitsToWrite = remaining
		}

		shift := remaining - bitsToWrite
		bitsValue := (value >> shift) & ((1 << bitsToWrite) - 1)

		lastByteIdx := len(bw.data) - 1
		bw.data[lastByteIdx] |= byte(bitsValue << (bitsAvailable - bitsToWrite))

		remaining -= bitsToWrite
		bw.bitPos += bitsToWrite

		if bw.bitPos >= 8 {
			bw.bitPos = 0
		}
	}

	return nil
}

func (bw *BitStreamWriter) WriteByte(b byte) error {
	if bw.bitPos != 0 {
		if err := bw.Align(); err != nil {
			return err
		}
	}
	bw.data = append(bw.data, b)
	return nil
}

func (bw *BitStreamWriter) WriteBytes(p []byte) (int, error) {
	if bw.bitPos != 0 {
		if err := bw.Align(); err != nil {
			return 0, err
		}
	}
	bw.data = append(bw.data, p...)
	return len(p), nil
}

func (bw *BitStreamWriter) Align() error {
	if bw.bitPos != 0 {
		bw.bitPos = 0
	}
	return nil
}

func (bw *BitStreamWriter) Bytes() []byte {
	return bw.data
}

func (bw *BitStreamWriter) Reset() {
	bw.data = bw.data[:0]
	bw.bitPos = 0
}
