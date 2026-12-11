package deku

import (
	"fmt"
)

// BitStreamWriter 位流写入器
//
// Deprecated: 内部已不用，待公开面终稿清单处置，计划 v1.1/④ 移除。
type BitStreamWriter struct {
	data   []byte
	bitPos uint
}

// NewBitStreamWriter 创建位流写入器。
//
// Deprecated: 内部已不用，待公开面终稿清单处置，计划 v1.1/④ 移除。
func NewBitStreamWriter() *BitStreamWriter {
	bw := &BitStreamWriter{}
	bw.init()
	return bw
}

// init 初始化写入缓冲。
func (bw *BitStreamWriter) init() {
	bw.data = make([]byte, 0, 128)
	bw.bitPos = 0
}

// WriteBits 写入 n 位。写入的值超出 n 位宽度时返回错误（D4）。
func (bw *BitStreamWriter) WriteBits(n uint, value uint64) error {
	if n > 64 {
		return fmt.Errorf("cannot write more than 64 bits")
	}
	if n == 0 {
		return nil
	}
	if n < 64 && value >= (uint64(1)<<n) {
		return fmt.Errorf("value %#x does not fit in %d bits", value, n)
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

// WriteByte 写入一个字节，必要时先对齐到字节边界。
func (bw *BitStreamWriter) WriteByte(b byte) error {
	if bw.bitPos != 0 {
		if err := bw.Align(); err != nil {
			return err
		}
	}
	bw.data = append(bw.data, b)
	return nil
}

// WriteBytes 写入字节序列，必要时先对齐到字节边界。
func (bw *BitStreamWriter) WriteBytes(p []byte) (int, error) {
	if bw.bitPos != 0 {
		if err := bw.Align(); err != nil {
			return 0, err
		}
	}
	bw.data = append(bw.data, p...)
	return len(p), nil
}

// Align 对齐到字节边界（当前字节剩余的位保持为 0）。
func (bw *BitStreamWriter) Align() error {
	bw.bitPos = 0
	return nil
}

// Bytes 返回已经写出的字节。
func (bw *BitStreamWriter) Bytes() []byte {
	return bw.data
}

// Reset 重置写入状态。
func (bw *BitStreamWriter) Reset() {
	bw.data = bw.data[:0]
	bw.bitPos = 0
}
