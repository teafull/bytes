package deku

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strconv"
	"sync"
	"unsafe"

	"github.com/teafull/deku/internal/plan"
)

// lengthKind 表示切片长度的来源。
type lengthKind uint8

const (
	// lengthFixed 来自 bytes=N：写在标签里，可信。
	lengthFixed lengthKind = iota
	// lengthCount 来自 count=：写在报文里，不可信。
	lengthCount
	// lengthRest 没有长度声明：取剩余全部（切片模式是输入的剩余，帧模式下是帧体的剩余）。
	lengthRest
)

// streamBatchBytes 是流模式下分批增长的批大小（字节）：
// 一次最多多分配这么多，分配量永远不超过“输入已经证明存在的数据 + 一个批次”（D18）。
const streamBatchBytes = 8192

// decState 是解码内核的状态：一份拉模式的字节源 + 位域累加器 + per-call 策略。
//
// 字节源有两种形态，共用同一组原语：
//   - 切片模式（Unmarshal）：输入就是 data[pos:end]，剩余量精确已知；
//   - 读流模式（Decoder）：按需从阻塞的 bufio.Reader 里取字节，半包时阻塞等待。
//
// 一个 decState 同一时刻只被一个 goroutine 使用（内核不加锁）。
type decState struct {
	data []byte
	pos  int
	end  int
	rd   *bufio.Reader
	off  int64 // 读流模式：已经从流里取走的字节数

	// 帧边界（读流模式）。frameStart 是当前帧起点在流里的偏移；limit 是帧终点（不含），
	// 小于 0 表示没有帧边界；frameRead 是当前帧已经取走的字节数——为 0 时读到 EOF 是
	// 裸 io.EOF（新帧起点），否则是 io.ErrUnexpectedEOF（帧中截断）。
	frameStart int64
	limit      int64
	frameRead  int

	acc   byte // 位域累加器：当前字节尚未消费的部分
	nbits uint // acc 中剩余的位数，0 表示字节对齐

	cfg    config
	little bool          // 继承字节序的字段使用的 per-call 默认值：是否小端
	parent reflect.Value // 当前结构体，count= 表达式的取值来源
	depth  int

	scratch []byte // 读流模式下定长字符串 / C 字符串的临时缓冲
}

var decStatePool = sync.Pool{New: func() any { return new(decState) }}

// getDecState 取一份干净的解码状态，并把它接到一段完整的输入上（切片模式）。
func getDecState(cfg config, data []byte) *decState {
	st := decStatePool.Get().(*decState)
	*st = decState{
		data:   data,
		end:    len(data),
		limit:  -1,
		cfg:    cfg,
		little: cfg.isLittle(),
	}
	return st
}

// putDecState 归还解码状态；不保留任何对调用方数据的引用，过大的临时缓冲也不留在池里。
func putDecState(st *decState) {
	st.data = nil
	st.parent = reflect.Value{}
	if cap(st.scratch) > streamBatchBytes {
		st.scratch = nil
	}
	decStatePool.Put(st)
}

// beginFrame 在读流模式下开始一个新帧：清掉位域累加器、深度与帧边界。
func (st *decState) beginFrame() {
	st.frameStart = st.off
	st.limit = -1
	st.frameRead = 0
	st.acc = 0
	st.nbits = 0
	st.depth = 0
	st.parent = reflect.Value{}
}

// bits 返回已经消费的位数（相对本次输入 / 当前帧的起点）。
func (st *decState) bits() int64 {
	if st.rd == nil {
		return int64(st.pos)*8 - int64(st.nbits)
	}
	return (st.off-st.frameStart)*8 - int64(st.nbits)
}

// mark 返回当前位置的字节偏移与位偏移，用于错误定位。
func (st *decState) mark() (int, int64) {
	b := st.bits()
	return int(b / 8), b
}

// remainingBits 返回还没有读过的位数；无界流上无法预知，返回 -1。
//
// 帧模式下这是上限（帧体声明的剩余），实际可能更少（流提前结束）。
func (st *decState) remainingBits() int64 {
	if st.rd == nil {
		return int64(st.end-st.pos)*8 + int64(st.nbits)
	}
	if st.limit >= 0 {
		return (st.limit-st.off)*8 + int64(st.nbits)
	}
	return -1
}

// restLength 返回“剩余全部”的字节数；无界流上未知，返回 -1。
func (st *decState) restLength() int {
	if st.rd == nil {
		return st.end - st.pos
	}
	if st.limit >= 0 {
		return int(st.limit - st.off)
	}
	return -1
}

// eof 把字节源的 EOF 换算成帧语义：新帧起点是裸 io.EOF，帧中是 io.ErrUnexpectedEOF。
func (st *decState) eof() error {
	if st.rd != nil && st.frameRead == 0 {
		return io.EOF
	}
	return io.ErrUnexpectedEOF
}

// readByte 取一个字节。
func (st *decState) readByte() (byte, error) {
	if st.rd == nil {
		if st.pos < st.end {
			b := st.data[st.pos]
			st.pos++
			return b, nil
		}
		return 0, io.ErrUnexpectedEOF
	}
	if st.limit >= 0 && st.off >= st.limit {
		return 0, st.eof()
	}
	b, err := st.rd.ReadByte()
	if err != nil {
		if err == io.EOF {
			return 0, st.eof()
		}
		return 0, err
	}
	st.off++
	st.frameRead++
	return b, nil
}

// take 取 n 个字节。返回的切片只在下一次读取之前有效（读流模式下是 bufio 的内部缓冲）。
//
// 数据不足时先把能取到的字节消费掉，再返回 got < n 与错误。
func (st *decState) take(n int) (p []byte, got int, err error) {
	if st.rd == nil {
		if st.end-st.pos >= n {
			p := st.data[st.pos : st.pos+n]
			st.pos += n
			return p, n, nil
		}
		got = st.end - st.pos
		st.pos = st.end
		return nil, got, io.ErrUnexpectedEOF
	}
	m := n
	if st.limit >= 0 && st.off+int64(m) > st.limit {
		m = int(st.limit - st.off)
	}
	p, err = st.rd.Peek(m)
	if err != nil || len(p) < m {
		k := len(p)
		_, _ = st.rd.Discard(k)
		st.off += int64(k)
		st.frameRead += k
		if err == nil || err == io.EOF {
			err = st.eof()
		}
		return nil, k, err
	}
	_, _ = st.rd.Discard(m)
	st.off += int64(m)
	st.frameRead += m
	if m < n {
		return nil, m, st.eof()
	}
	return p, n, nil
}

// readFull 读取恰好 len(p) 个字节；数据不足时返回已读取的字节数与错误。
func (st *decState) readFull(p []byte) (int, error) {
	n := len(p)
	if st.rd == nil {
		if st.end-st.pos >= n {
			copy(p, st.data[st.pos:st.pos+n])
			st.pos += n
			return n, nil
		}
		k := copy(p, st.data[st.pos:st.end])
		st.pos = st.end
		return k, io.ErrUnexpectedEOF
	}
	m := n
	if st.limit >= 0 && st.off+int64(m) > st.limit {
		m = int(st.limit - st.off)
	}
	k, err := io.ReadFull(st.rd, p[:m])
	st.off += int64(k)
	st.frameRead += k
	if err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return k, st.eof()
		}
		return k, err
	}
	if m < n {
		return k, st.eof()
	}
	return n, nil
}

// skip 跳过 n 个字节（pad=、帧内剩余），返回实际跳过的字节数。
func (st *decState) skip(n int) (int, error) {
	if st.rd == nil {
		avail := st.end - st.pos
		if avail >= n {
			st.pos += n
			return n, nil
		}
		st.pos = st.end
		return avail, io.ErrUnexpectedEOF
	}
	m := n
	if st.limit >= 0 && st.off+int64(m) > st.limit {
		m = int(st.limit - st.off)
	}
	k, err := st.rd.Discard(m)
	st.off += int64(k)
	st.frameRead += k
	if err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return k, st.eof()
		}
		return k, err
	}
	if m < n {
		return k, st.eof()
	}
	return n, nil
}

// readBits 以 MSB-first 读取 n 位。
func (st *decState) readBits(n uint) (uint64, error) {
	if n <= st.nbits {
		st.nbits -= n
		return uint64(st.acc>>st.nbits) & (1<<n - 1), nil
	}
	if st.nbits == 0 && n <= 8 && st.rd == nil && st.pos < st.end {
		// 快路径：切片模式、字节对齐、不超过一个字节的位域。
		b := st.data[st.pos]
		st.pos++
		st.acc = b
		st.nbits = 8 - n
		return uint64(b>>(8-n)) & (1<<n - 1), nil
	}
	nbitsStart := int(st.nbits)
	fetched, taken := 0, 0
	var result uint64
	need := n
	for need > 0 {
		if st.nbits == 0 {
			b, err := st.readByte()
			if err != nil {
				start := st.bits() - int64(taken)
				return 0, st.bitsEOF(err, int(start/8), start, n, nbitsStart+8*fetched)
			}
			st.acc = b
			st.nbits = 8
			fetched++
		}
		take := need
		if take > st.nbits {
			take = st.nbits
		}
		st.nbits -= take
		result = result<<take | uint64(st.acc>>st.nbits)&(1<<take-1)
		need -= take
		taken += int(take)
	}
	return result, nil
}

// readUint 读取一个定长整数，先对齐到字节边界。
func (st *decState) readUint(size int, little bool) (uint64, error) {
	nbits := st.nbits
	st.nbits = 0
	if nbits == 0 && st.rd == nil && st.end-st.pos >= size {
		// 快路径：切片模式、字节对齐、输入足够。
		p := st.data[st.pos : st.pos+size]
		st.pos += size
		return decodeUint(p, size, little), nil
	}
	return st.readUintSlow(size, little, nbits)
}

// readUintSlow 是 readUint 的通用路径：可能对齐、可能跨缓冲、可能出错。
func (st *decState) readUintSlow(size int, little bool, nbits uint) (uint64, error) {
	// 出错位置指向字段的起点（对齐之前的位偏移）。
	bitOff := st.bits() - int64(nbits)
	p, got, err := st.take(size)
	if err != nil {
		return 0, st.eofField(err, int(bitOff/8), bitOff, size, got)
	}
	return decodeUint(p, size, little), nil
}

// decodeUint 按字节序解析一个 1/2/4/8 字节的整数。
func decodeUint(p []byte, size int, little bool) uint64 {
	switch size {
	case 1:
		return uint64(p[0])
	case 2:
		if little {
			return uint64(binary.LittleEndian.Uint16(p))
		}
		return uint64(binary.BigEndian.Uint16(p))
	case 4:
		if little {
			return uint64(binary.LittleEndian.Uint32(p))
		}
		return uint64(binary.BigEndian.Uint32(p))
	default:
		if little {
			return binary.LittleEndian.Uint64(p)
		}
		return binary.BigEndian.Uint64(p)
	}
}

// eofText 返回 EOF 类错误的字段描述文案。
func eofText(err error, eof string) string {
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return eof
	}
	return err.Error()
}

// eofField 把字节源上的 EOF 换成字段错误。
//
// 新帧起点的 EOF 原样返回（裸 io.EOF）；其余包成带位置与期望/实际长度的 FieldError。
func (st *decState) eofField(err error, byteOff int, bitOff int64, expect, got int) error {
	if err == io.EOF {
		return io.EOF
	}
	return newFieldError(OpDecode, "", byteOff, bitOff, eofText(err, "unexpected EOF"), expect, got, err)
}

// bitsEOF 与 eofField 相同，用于位域：文案里带上“需要多少位、还剩多少位”。
func (st *decState) bitsEOF(err error, byteOff int, bitOff int64, need uint, have int) error {
	if err == io.EOF {
		return io.EOF
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return newFieldError(OpDecode, "", byteOff, bitOff, err.Error(), -1, -1, err)
	}
	return newFieldError(OpDecode, "", byteOff, bitOff,
		fmt.Sprintf("unexpected EOF: need %d bits, have %d bits", need, have), -1, -1, err)
}

// attach 给错误补上字段名与出错位置。
func (st *decState) attach(op Op, name string, err error) error {
	byteOff, bitOff := st.mark()
	return attachFieldPath(op, name, byteOff, bitOff, err)
}

// attachIndex 给切片/数组元素 i 的错误补上下标。
func (st *decState) attachIndex(op Op, i int, err error) error {
	byteOff, bitOff := st.mark()
	return attachFieldPath(op, "["+strconv.Itoa(i)+"]", byteOff, bitOff, err)
}

// decodeTop 解码一个顶层值。
func (st *decState) decodeTop(p *typeInfo, v reflect.Value) error {
	// 顶层结构体实现了 CustomUnmarshaler 时，把剩余的字节交给它。
	if p.customUnmarshaler && v.CanAddr() {
		if custom, ok := customUnmarshalerOf(v); ok {
			data, err := st.readRest()
			if err != nil {
				return st.attach(OpDecode, p.typ.Name(), err)
			}
			return custom.UnmarshalBinary(data)
		}
	}
	return st.decodeStruct(p, v)
}

// decodeStruct 按字段顺序反序列化一个结构体。
func (st *decState) decodeStruct(p *typeInfo, v reflect.Value) error {
	prev := st.parent
	st.parent = v

	for _, f := range p.fields {
		if flags := f.flags; flags != 0 {
			if flags&fSkip != 0 {
				// skip: 不参与反序列化，也不占字节。
				continue
			}
			if flags&fPad != 0 {
				if err := st.skipPad(f.opts.Pad); err != nil {
					st.parent = prev
					if err == io.EOF {
						return err
					}
					return st.attach(OpDecode, f.name, err)
				}
				continue
			}
			if ok, err := f.cond.Eval(v); err != nil {
				st.parent = prev
				return st.attach(OpDecode, f.name, err)
			} else if !ok {
				// 条件不成立：该字段没有出现在数据里，直接跳过。
				continue
			}
		}
		if err := f.dec(st, v.Field(f.index)); err != nil {
			st.parent = prev
			if err == io.EOF {
				return err
			}
			return st.attach(OpDecode, f.name, err)
		}
	}

	st.parent = prev
	return nil
}

// skipPad 跳过 pad= 声明的字节。
func (st *decState) skipPad(pad int) error {
	st.nbits = 0
	byteOff, bitOff := st.mark()
	got, err := st.skip(pad)
	if err != nil {
		return st.eofField(err, byteOff, bitOff, pad, got)
	}
	return nil
}

// decodeElements 解码数组/切片里 [from, to) 区间的元素。
func (st *decState) decodeElements(f *fieldInfo, v reflect.Value, from, to int, elemDec decFunc) error {
	for i := from; i < to; i++ {
		ev := v.Index(i)
		var err error
		switch {
		case f.elem != nil:
			err = st.decodeStructElement(f, ev)
		case elemDec != nil:
			err = elemDec(st, ev)
		case ev.Kind() == reflect.Struct:
			// 嵌套两层以上的切片/数组（如 [][]Item）没有元素计划。
			err = fmt.Errorf("deku: %s is not a struct element", ev.Type())
		default:
			err = unsupportedKindError(ev.Kind())
		}
		if err != nil {
			if err == io.EOF {
				return err
			}
			return st.attachIndex(OpDecode, i, err)
		}
	}
	return nil
}

// decodeStructElement 解码切片/数组中的结构体元素。
func (st *decState) decodeStructElement(f *fieldInfo, v reflect.Value) error {
	if st.depth >= st.cfg.MaxDepth {
		return fmt.Errorf("%w: maximum nesting depth %d exceeded", ErrTooDeep, st.cfg.MaxDepth)
	}
	st.depth++
	err := st.decodeStruct(f.elem, v)
	st.depth--
	return err
}

// sliceLength 计算切片的长度。
func (st *decState) sliceLength(f *fieldInfo) (int, lengthKind, error) {
	if n := f.opts.Bytes; n > 0 {
		if n > st.cfg.MaxElements {
			return 0, 0, fmt.Errorf("%w: field length %d exceeds the configured limit %d",
				ErrTooManyElements, n, st.cfg.MaxElements)
		}
		return n, lengthFixed, nil
	}
	if f.count != nil {
		n, err := f.count.Eval(st.parent)
		if err != nil {
			return 0, 0, err
		}
		if n < 0 {
			return 0, 0, fmt.Errorf("%w: invalid slice length: %d", ErrCountMismatch, n)
		}
		return n, lengthCount, nil
	}
	// 没有长度信息：读取到末尾。
	st.nbits = 0
	return st.restLength(), lengthRest, nil
}

// precheck 是 count= 路径的“先校验后分配”（D18）：
// 元素最小字节数 × 元素数 不得超过剩余输入，否则在分配之前就报错。
//
// 只在剩余输入已知时进行（切片模式，或流模式下的帧内上限）；
// 无界流上不做预检，改用分批增长，分配量同样不会超过输入能证明的数据。
//
// 定长标量元素沿用 ① 的错误形态（路径不带下标，同时匹配 ErrCountMismatch 与
// io.ErrUnexpectedEOF）；结构体/字符串这类 ① 没有预检的元素，错误指向第一个
// 放不下的元素（路径形如 Items[1]），与逐个解码到那里才失败时的路径一致。
func (st *decState) precheck(f *fieldInfo, length int) error {
	avail := st.remainingBits()
	if avail < 0 {
		return nil
	}
	need := int64(length) * int64(f.elemMinBits)
	if need <= avail {
		return nil
	}

	if f.elemStatic {
		// 定长标量元素：① 的错误形态，路径不带下标。
		if f.elemMinBits%8 == 0 {
			return fmt.Errorf("%w: %d elements of %d bytes need %d bytes, but only %d bytes are left: %w",
				ErrCountMismatch, length, f.elemMinBits/8, need/8, avail/8, io.ErrUnexpectedEOF)
		}
		return fmt.Errorf("%w: %d elements of %d bits need %d bits, but only %d bits are left: %w",
			ErrCountMismatch, length, f.elemMinBits, need, avail, io.ErrUnexpectedEOF)
	}

	var err error
	switch {
	case f.elemMinBits > 8 && f.elemFixed:
		err = fmt.Errorf("%w: %d elements of %d bytes need %d bytes, but only %d bytes are left: %w",
			ErrCountMismatch, length, f.elemMinBits/8, need/8, avail/8, io.ErrUnexpectedEOF)
	case f.elemMinBits > 8:
		err = fmt.Errorf("%w: %d elements of at least %d bytes need %d bytes, but only %d bytes are left "+
			"(pre-check by minimum element size): %w",
			ErrCountMismatch, length, f.elemMinBits/8, need/8, avail/8, io.ErrUnexpectedEOF)
	default:
		err = fmt.Errorf("%w: count %d exceeds the %d bytes left in the input "+
			"(each element needs at least 1 byte): %w",
			ErrCountMismatch, length, avail/8, io.ErrUnexpectedEOF)
	}
	return st.attachIndex(OpDecode, int(avail/int64(f.elemMinBits)), err)
}

// readRest 读取剩余的全部字节（切片模式为输入剩余，帧模式为帧体剩余；无界流报错）。
func (st *decState) readRest() ([]byte, error) {
	st.nbits = 0
	if st.rd == nil {
		n := st.end - st.pos
		if n <= 0 {
			return []byte{}, nil
		}
		data := make([]byte, n)
		copy(data, st.data[st.pos:st.end])
		st.pos = st.end
		return data, nil
	}
	if st.limit < 0 {
		// 无界流：帧边界必须由类型或帧前缀决定，流结束不是帧边界。
		return nil, errors.New("deku: cannot decode a slice without count=/bytes= from an unbounded stream; " +
			"use Decoder.DecodeFrame or declare the length with count=/bytes=")
	}
	n := int(st.limit - st.off)
	if n <= 0 {
		return []byte{}, nil
	}
	// 帧体长度写在报文里，不可信：分批增长，不会为只有几字节的流分配整个帧体。
	buf, got, err := st.readByteSliceGrowing(n)
	if err != nil {
		if err == io.EOF {
			return nil, io.EOF
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, newFieldError(OpDecode, "", 0, 0,
				fmt.Sprintf("frame body truncated: need %d bytes, got %d", n, got), n, got, err)
		}
		return nil, err
	}
	return buf, nil
}

// readByteSlice 读取长度为 n 的字节切片。
//
// 切片模式一次性分配；流模式下 bytes=N（可信）也一次性分配，
// count= / 剩余全部（不可信）则分批增长。
func (st *decState) readByteSlice(n int, kind lengthKind) ([]byte, int, error) {
	if st.rd == nil {
		buf := make([]byte, n)
		copy(buf, st.data[st.pos:st.pos+n])
		st.pos += n
		return buf, n, nil
	}
	if kind == lengthFixed {
		buf := make([]byte, n)
		k, err := st.readFull(buf)
		return buf, k, err
	}
	return st.readByteSliceGrowing(n)
}

// readByteSliceGrowing 分批读取不可信长度的字节切片，返回 buf[:got]。
func (st *decState) readByteSliceGrowing(length int) ([]byte, int, error) {
	cap0 := length
	if cap0 > streamBatchBytes {
		cap0 = streamBatchBytes
	}
	buf := make([]byte, 0, cap0)
	for len(buf) < length {
		if len(buf) == cap(buf) {
			newCap := cap(buf) * 2
			if newCap > length {
				newCap = length
			}
			grown := make([]byte, len(buf), newCap)
			copy(grown, buf)
			buf = grown
		}
		want := cap(buf) - len(buf)
		if want > length-len(buf) {
			want = length - len(buf)
		}
		m := want
		if st.limit >= 0 && st.off+int64(m) > st.limit {
			m = int(st.limit - st.off)
		}
		if m == 0 {
			return buf, len(buf), st.eof()
		}
		n, err := st.rd.Read(buf[len(buf) : len(buf)+m])
		st.off += int64(n)
		st.frameRead += n
		buf = buf[:len(buf)+n]
		if err != nil {
			if err == io.EOF {
				err = st.eof()
			}
			return buf, len(buf), err
		}
		if m < want {
			return buf, len(buf), st.eof()
		}
	}
	return buf, length, nil
}

// decodeSliceElems 分配并解码一个切片的元素。
func (st *decState) decodeSliceElems(f *fieldInfo, v reflect.Value, length int, elemDec decFunc) error {
	typ := v.Type()
	if st.rd == nil {
		// 剩余量已由预检证明足够：一次到位。
		slice := reflect.MakeSlice(typ, length, length)
		if err := st.decodeElements(f, slice, 0, length, elemDec); err != nil {
			return err
		}
		v.Set(slice)
		return nil
	}

	// 流模式：分批增长，分配量不超过“已解码的数据 + 一个批次”（D18）。
	size := int(typ.Elem().Size())
	if size < 1 {
		size = 1
	}
	batch := streamBatchBytes / size
	if batch < 1 {
		batch = 1
	}
	first := length
	if first > batch {
		first = batch
	}
	slice := reflect.MakeSlice(typ, first, first)
	done := 0
	for done < length {
		if done == slice.Len() {
			newCap := slice.Cap() * 2
			if newCap > length {
				newCap = length
			}
			grown := reflect.MakeSlice(typ, newCap, newCap)
			reflect.Copy(grown, slice)
			slice = grown
		}
		n := slice.Len() - done
		if n > length-done {
			n = length - done
		}
		if err := st.decodeElements(f, slice, done, done+n, elemDec); err != nil {
			return err
		}
		done += n
	}
	v.Set(slice.Slice(0, length))
	return nil
}

// buildDecCodec 按类型生成解码闭包。elemDec 是切片/数组里非结构体元素的闭包。
func buildDecCodec(typ reflect.Type, f *fieldInfo, elemDec decFunc) decFunc {
	switch typ.Kind() {
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		return decUint(typ, f)
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int:
		return decInt(typ, f)
	case reflect.Bool:
		return decBool(f)
	case reflect.Float32, reflect.Float64:
		return decFloat(intSize(typ), f)
	case reflect.String:
		return decString(f)
	case reflect.Slice:
		if typ.Elem().Kind() == reflect.Uint8 {
			return decByteSlice(f)
		}
		return decSlice(f, elemDec)
	case reflect.Array:
		if typ.Elem().Kind() == reflect.Uint8 && f.opts.Bits == 0 {
			return decByteArray(f)
		}
		return decArray(f, elemDec)
	default:
		return decUnsupported(typ.Kind())
	}
}

// decUint 生成无符号整数的解码闭包。
func decUint(typ reflect.Type, f *fieldInfo) decFunc {
	if n := uint(f.opts.Bits); n > 0 {
		return func(st *decState, v reflect.Value) error {
			value, err := st.readBits(n)
			if err != nil {
				return err
			}
			v.SetUint(value)
			return nil
		}
	}
	size, mode := intSize(typ), f.endian
	return func(st *decState, v reflect.Value) error {
		little := mode == plan.LittleEndian
		if mode == plan.InheritEndian {
			little = st.little
		}
		value, err := st.readUint(size, little)
		if err != nil {
			return err
		}
		v.SetUint(value)
		return nil
	}
}

// decInt 生成有符号整数的解码闭包。
func decInt(typ reflect.Type, f *fieldInfo) decFunc {
	if bits := uint(f.opts.Bits); bits > 0 {
		signBit := uint64(1) << (bits - 1)
		return func(st *decState, v reflect.Value) error {
			uv, err := st.readBits(bits)
			if err != nil {
				return err
			}
			value := int64(uv)
			if uv&signBit != 0 {
				value -= int64(1) << bits
			}
			v.SetInt(value)
			return nil
		}
	}
	kind, size, mode := typ.Kind(), intSize(typ), f.endian
	return func(st *decState, v reflect.Value) error {
		little := mode == plan.LittleEndian
		if mode == plan.InheritEndian {
			little = st.little
		}
		u, err := st.readUint(size, little)
		if err != nil {
			return err
		}
		switch kind {
		case reflect.Int8:
			v.SetInt(int64(int8(u)))
		case reflect.Int16:
			v.SetInt(int64(int16(u)))
		case reflect.Int32:
			v.SetInt(int64(int32(u)))
		default:
			v.SetInt(int64(u))
		}
		return nil
	}
}

// decBool 生成布尔值的解码闭包。
//
// 未标注 bits 时按 1 字节解码；位域必须显式写 bits=1。
func decBool(f *fieldInfo) decFunc {
	if n := uint(f.opts.Bits); n > 0 {
		return func(st *decState, v reflect.Value) error {
			value, err := st.readBits(n)
			if err != nil {
				return err
			}
			v.SetBool(value != 0)
			return nil
		}
	}
	return func(st *decState, v reflect.Value) error {
		byteOff, bitOff := st.mark()
		st.nbits = 0
		b, err := st.readByte()
		if err != nil {
			return st.eofField(err, byteOff, bitOff, 1, 0)
		}
		v.SetBool(b != 0)
		return nil
	}
}

// decFloat 生成浮点数的解码闭包（C3）。
func decFloat(size int, f *fieldInfo) decFunc {
	mode := f.endian
	return func(st *decState, v reflect.Value) error {
		little := mode == plan.LittleEndian
		if mode == plan.InheritEndian {
			little = st.little
		}
		bits, err := st.readUint(size, little)
		if err != nil {
			return err
		}
		if size == 4 {
			v.SetFloat(float64(math.Float32frombits(uint32(bits))))
		} else {
			v.SetFloat(math.Float64frombits(bits))
		}
		return nil
	}
}

// decString 生成字符串的解码闭包。
func decString(f *fieldInfo) decFunc {
	if n := f.opts.Bytes; n > 0 {
		return func(st *decState, v reflect.Value) error {
			if n > st.cfg.MaxElements {
				return fmt.Errorf("%w: field length %d exceeds the configured limit %d",
					ErrTooManyElements, n, st.cfg.MaxElements)
			}
			byteOff, bitOff := st.mark()
			st.nbits = 0
			// 先校验后分配：输入不足时直接报错，不分配。
			if avail := st.remainingBits(); avail >= 0 && int64(n)*8 > avail {
				return newFieldError(OpDecode, "", byteOff, bitOff,
					"unexpected EOF", n, int(avail/8), io.ErrUnexpectedEOF)
			}
			if st.rd == nil {
				v.SetString(string(st.data[st.pos : st.pos+n]))
				st.pos += n
				trimStringZeros(v, n)
				return nil
			}
			st.scratch = growScratch(st.scratch, n)
			if got, err := st.readFull(st.scratch[:n]); err != nil {
				return st.eofField(err, byteOff, bitOff, n, got)
			}
			v.SetString(string(st.scratch[:n]))
			trimStringZeros(v, n)
			return nil
		}
	}
	// C 字符串：必须以 \0 结束，否则报错（D1）。
	return func(st *decState, v reflect.Value) error {
		st.nbits = 0
		byteOff, bitOff := st.mark()
		if st.rd == nil {
			if i := bytes.IndexByte(st.data[st.pos:st.end], 0); i >= 0 {
				v.SetString(string(st.data[st.pos : st.pos+i]))
				st.pos += i + 1
				return nil
			}
			st.pos = st.end
			return newFieldError(OpDecode, "", byteOff, bitOff,
				"unterminated C string: missing NUL terminator", 1, 0, io.ErrUnexpectedEOF)
		}
		// 流上的 C 字符串长度由对端控制：以 MaxElements 为上限，对端不发 NUL 时不会无限占内存。
		limit := st.cfg.MaxElements
		st.scratch = st.scratch[:0]
		for {
			b, err := st.readByte()
			if err != nil {
				if err == io.EOF {
					return io.EOF
				}
				return newFieldError(OpDecode, "", byteOff, bitOff,
					"unterminated C string: missing NUL terminator", 1, 0, err)
			}
			if b == 0 {
				break
			}
			if len(st.scratch) >= limit {
				return fmt.Errorf("%w: C string is longer than the maximum length %d",
					ErrTooManyElements, limit)
			}
			st.scratch = append(st.scratch, b)
		}
		v.SetString(string(st.scratch))
		return nil
	}
}

// trimStringZeros 去掉定长字符串尾部补齐的 0。
func trimStringZeros(v reflect.Value, n int) {
	s := v.String()
	end := n
	for end > 0 && s[end-1] == 0 {
		end--
	}
	if end != n {
		v.SetString(s[:end])
	}
}

// growScratch 确保缓冲至少有 n 字节的容量。
func growScratch(buf []byte, n int) []byte {
	if cap(buf) >= n {
		return buf[:n]
	}
	c := cap(buf) * 2
	if c < n {
		c = n
	}
	return make([]byte, n, c)
}

// decByteSlice 生成 []byte 的解码闭包。
func decByteSlice(f *fieldInfo) decFunc {
	return func(st *decState, v reflect.Value) error {
		length, kind, err := st.sliceLength(f)
		if err != nil {
			return err
		}
		if kind == lengthRest && length < 0 {
			// 无界流上不允许无长度声明的 []byte，走 readRest 统一报错。
			data, err := st.readRest()
			if err != nil {
				return err
			}
			v.SetBytes(data)
			return nil
		}
		if length > st.cfg.MaxElements {
			return fmt.Errorf("%w: collection length %d exceeds the configured limit %d",
				ErrTooManyElements, length, st.cfg.MaxElements)
		}
		byteOff, bitOff := st.mark()
		st.nbits = 0
		// 先校验后分配：输入不足时直接报错，不分配（D3 / D18）。
		if avail := st.remainingBits(); avail >= 0 && int64(length)*8 > avail {
			cause := error(io.ErrUnexpectedEOF)
			if kind == lengthCount {
				// 报文里的 count 超过了剩余字节（每个元素 1 字节）：同时匹配 ErrCountMismatch。
				cause = fmt.Errorf("%w: count %d exceeds the %d bytes left in the input "+
					"(each element needs at least 1 byte): %w",
					ErrCountMismatch, length, avail/8, io.ErrUnexpectedEOF)
			}
			return newFieldError(OpDecode, "", byteOff, bitOff,
				"unexpected EOF", length, int(avail/8), cause)
		}
		buf, got, err := st.readByteSlice(length, kind)
		if err != nil {
			return st.eofField(err, byteOff, bitOff, length, got)
		}
		v.SetBytes(buf)
		return nil
	}
}

// decSlice 生成元素不是字节的切片的解码闭包。
func decSlice(f *fieldInfo, elemDec decFunc) decFunc {
	return func(st *decState, v reflect.Value) error {
		length, kind, err := st.sliceLength(f)
		if err != nil {
			return err
		}
		if kind == lengthRest && length < 0 {
			return errors.New("deku: cannot decode a slice without count=/bytes= from an unbounded stream; " +
				"use Decoder.DecodeFrame or declare the length with count=/bytes=")
		}
		if length > st.cfg.MaxElements {
			return fmt.Errorf("%w: collection length %d exceeds the configured limit %d",
				ErrTooManyElements, length, st.cfg.MaxElements)
		}
		if err := st.precheck(f, length); err != nil {
			return err
		}
		return st.decodeSliceElems(f, v, length, elemDec)
	}
}

// decArray 生成元素不是字节的数组的解码闭包。
func decArray(f *fieldInfo, elemDec decFunc) decFunc {
	return func(st *decState, v reflect.Value) error {
		if f.count != nil {
			if err := checkCount(f.count, st.parent, v.Len()); err != nil {
				return err
			}
		}
		return st.decodeElements(f, v, 0, v.Len(), elemDec)
	}
}

// decByteArray 生成 [N]byte 的解码闭包：整块读入，不逐元素走闭包。
func decByteArray(f *fieldInfo) decFunc {
	return func(st *decState, v reflect.Value) error {
		n := v.Len()
		if f.count != nil {
			if err := checkCount(f.count, st.parent, n); err != nil {
				return err
			}
		}
		byteOff, bitOff := st.mark()
		st.nbits = 0
		if dst, ok := arrayBytes(v); ok {
			if got, err := st.readFull(dst); err != nil {
				return st.eofField(err, byteOff, bitOff, n, got)
			}
			return nil
		}
		st.scratch = growScratch(st.scratch, n)
		if got, err := st.readFull(st.scratch[:n]); err != nil {
			return st.eofField(err, byteOff, bitOff, n, got)
		}
		for i := 0; i < n; i++ {
			v.Index(i).SetUint(uint64(st.scratch[i]))
		}
		return nil
	}
}

// arrayBytes 返回可寻址的字节数组字段（[N]byte / [N]uint8）的底层字节视图，不拷贝。
//
// 这是库里唯一一处 unsafe：等价的 reflect.Value.Slice 每次调用都要在堆上分配一个
// 切片头，而这里的数组本身就连续、可寻址，直接取第一个元素的地址即可。
// 调用方保证 v 是元素类型为 uint8 的数组（见 buildEncCodec / buildDecCodec）。
func arrayBytes(v reflect.Value) ([]byte, bool) {
	n := v.Len()
	if n == 0 || !v.CanAddr() || v.Index(0).Kind() != reflect.Uint8 {
		return nil, false
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(v.Index(0).UnsafeAddr())), n), true
}
