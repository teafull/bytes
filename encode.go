package bytes

import (
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"sync"

	"github.com/teafull/bytes/internal/plan"
)

// encState 是编码内核的状态：输出缓冲 + 位域累加器 + per-call 策略。
//
// Marshal / MarshalAppend 从池里取一份用完即还；Encoder 长期持有同一份并复用其缓冲。
// 一个 encState 同一时刻只被一个 goroutine 使用（内核不加锁）。
type encState struct {
	out []byte // 输出缓冲；最后一个字节可能是不完整的当前字节
	// nbits 是当前不完整字节里已经写入的位数，0 表示字节对齐。
	nbits uint

	cfg    config
	little bool          // 继承字节序的字段使用的 per-call 默认值：是否小端
	parent reflect.Value // 当前结构体，count= 表达式的取值来源
	depth  int
}

var encStatePool = sync.Pool{New: func() any { return new(encState) }}

// getEncState 取一份干净的编码状态。
func getEncState(cfg config) *encState {
	st := encStatePool.Get().(*encState)
	st.out = nil
	st.nbits = 0
	st.cfg = cfg
	st.little = cfg.isLittle()
	st.parent = reflect.Value{}
	st.depth = 0
	return st
}

// putEncState 归还编码状态；不保留任何对调用方数据的引用。
func putEncState(st *encState) {
	st.out = nil
	st.parent = reflect.Value{}
	encStatePool.Put(st)
}

// bits 返回已经写出的位数。
func (st *encState) bits() int64 {
	if st.nbits != 0 {
		return int64(len(st.out)-1)*8 + int64(st.nbits)
	}
	return int64(len(st.out)) * 8
}

// attach 给错误补上字段名与出错位置。
func (st *encState) attach(op Op, name string, err error) error {
	b := st.bits()
	return attachFieldPath(op, name, int(b/8), b, err)
}

// attachIndex 给切片/数组元素i 的错误补上下标。
func (st *encState) attachIndex(op Op, i int, err error) error {
	b := st.bits()
	return attachFieldPath(op, "["+strconv.Itoa(i)+"]", int(b/8), b, err)
}

// writeZeros 写入 n 个零字节（pad=）。
func (st *encState) writeZeros(n int) {
	for i := 0; i < n; i++ {
		st.out = append(st.out, 0)
	}
}

// putUint 写入一个定长整数，先对齐到字节边界。
func (st *encState) putUint(size int, value uint64, little bool) {
	st.nbits = 0
	var b [8]byte
	if little {
		binary.LittleEndian.PutUint64(b[:], value)
		st.out = append(st.out, b[:size]...)
		return
	}
	binary.BigEndian.PutUint64(b[:], value)
	st.out = append(st.out, b[8-size:]...)
}

// writeBits 以 MSB-first 写入 n 位；调用方保证值放得下（D4 的范围检查在闭包里）。
func (st *encState) writeBits(n uint, value uint64) {
	if st.nbits == 0 {
		switch {
		case n == 8:
			st.out = append(st.out, byte(value))
			return
		case n < 8:
			st.out = append(st.out, byte(value<<(8-n)))
			st.nbits = n
			return
		}
	}
	remaining := n
	for remaining > 0 {
		if st.nbits == 0 {
			st.out = append(st.out, 0)
		}
		avail := 8 - st.nbits
		w := avail
		if w > remaining {
			w = remaining
		}
		bits := (value >> (remaining - w)) & ((1 << w) - 1)
		st.out[len(st.out)-1] |= byte(bits << (avail - w))
		remaining -= w
		st.nbits += w
		if st.nbits >= 8 {
			st.nbits = 0
		}
	}
}

// encodeStruct 按字段顺序编码一个结构体。
func (st *encState) encodeStruct(p *typeInfo, v reflect.Value) error {
	prev := st.parent
	st.parent = v

	for _, f := range p.fields {
		if flags := f.flags; flags != 0 {
			if flags&fSkip != 0 {
				// skip: 不参与序列化，也不占字节。
				continue
			}
			if flags&fPad != 0 {
				st.nbits = 0
				st.writeZeros(f.opts.Pad)
				continue
			}
			if ok, err := f.cond.Eval(v); err != nil {
				st.parent = prev
				return st.attach(OpEncode, f.name, err)
			} else if !ok {
				continue
			}
		}
		if err := f.enc(st, v.Field(f.index)); err != nil {
			st.parent = prev
			return st.attach(OpEncode, f.name, err)
		}
	}

	st.parent = prev
	return nil
}

// encodeElements 逐个编码数组/切片里的元素。
func (st *encState) encodeElements(f *fieldInfo, v reflect.Value, elemEnc encFunc) error {
	for i, n := 0, v.Len(); i < n; i++ {
		ev := v.Index(i)
		var err error
		switch {
		case f.elem != nil:
			err = st.encodeStructElement(f, ev)
		case elemEnc != nil:
			err = elemEnc(st, ev)
		case ev.Kind() == reflect.Struct:
			// 嵌套两层以上的切片/数组（如 [][]Item）没有元素计划。
			err = fmt.Errorf("bytes: %s is not a struct element", ev.Type())
		default:
			err = unsupportedKindError(ev.Kind())
		}
		if err != nil {
			return st.attachIndex(OpEncode, i, err)
		}
	}
	return nil
}

// encodeStructElement 编码切片/数组中的结构体元素。
func (st *encState) encodeStructElement(f *fieldInfo, v reflect.Value) error {
	if st.depth >= st.cfg.MaxDepth {
		return fmt.Errorf("%w: maximum nesting depth %d exceeded", ErrTooDeep, st.cfg.MaxDepth)
	}
	st.depth++
	err := st.encodeStruct(f.elem, v)
	st.depth--
	return err
}

// buildEncCodec 按类型生成编码闭包。elemEnc 是切片/数组里非结构体元素的闭包。
func buildEncCodec(typ reflect.Type, f *fieldInfo, elemEnc encFunc) encFunc {
	switch typ.Kind() {
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		return encUint(typ, f)
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int:
		return encInt(typ, f)
	case reflect.Bool:
		return encBool(f)
	case reflect.Float32, reflect.Float64:
		return encFloat(intSize(typ), f)
	case reflect.String:
		return encString(f)
	case reflect.Slice:
		if typ.Elem().Kind() == reflect.Uint8 {
			return encByteSlice(f)
		}
		return encSlice(f, elemEnc)
	case reflect.Array:
		if typ.Elem().Kind() == reflect.Uint8 && f.opts.Bits == 0 {
			return encByteArray(f)
		}
		return encArray(f, elemEnc)
	default:
		return encUnsupported(typ.Kind())
	}
}

// encUint 生成无符号整数的编码闭包。
func encUint(typ reflect.Type, f *fieldInfo) encFunc {
	if bits := f.opts.Bits; bits > 0 {
		n := uint(bits)
		max := ^uint64(0)
		if bits < 64 {
			max = uint64(1)<<n - 1
		}
		// 位域：值必须放得下（D4）。
		return func(st *encState, v reflect.Value) error {
			value := v.Uint()
			if value > max {
				return fmt.Errorf("%w: value %#x does not fit in %d bits", ErrValueOutOfRange, value, n)
			}
			st.writeBits(n, value)
			return nil
		}
	}
	size, mode := intSize(typ), f.endian
	return func(st *encState, v reflect.Value) error {
		little := mode == plan.LittleEndian
		if mode == plan.InheritEndian {
			little = st.little
		}
		st.putUint(size, v.Uint(), little)
		return nil
	}
}

// encInt 生成有符号整数的编码闭包。
func encInt(typ reflect.Type, f *fieldInfo) encFunc {
	if bits := f.opts.Bits; bits > 0 {
		n := uint(bits)
		var min, max int64
		mask := ^uint64(0)
		if bits == 64 {
			min, max = math.MinInt64, math.MaxInt64
		} else {
			max = int64(1)<<(n-1) - 1
			min = -max - 1
			mask = uint64(1)<<n - 1
		}
		return func(st *encState, v reflect.Value) error {
			value := v.Int()
			if value < min || value > max {
				return fmt.Errorf("%w: value %d does not fit in %d bits", ErrValueOutOfRange, value, n)
			}
			st.writeBits(n, uint64(value)&mask)
			return nil
		}
	}
	kind, size, mode := typ.Kind(), intSize(typ), f.endian
	return func(st *encState, v reflect.Value) error {
		var unsigned uint64
		switch kind {
		case reflect.Int8:
			unsigned = uint64(uint8(int8(v.Int())))
		case reflect.Int16:
			unsigned = uint64(uint16(int16(v.Int())))
		case reflect.Int32:
			unsigned = uint64(uint32(int32(v.Int())))
		default:
			unsigned = uint64(v.Int())
		}
		little := mode == plan.LittleEndian
		if mode == plan.InheritEndian {
			little = st.little
		}
		st.putUint(size, unsigned, little)
		return nil
	}
}

// encBool 生成布尔值的编码闭包。
//
// 未标注 bits 时按 1 字节编码；位域必须显式写 bits=1。
func encBool(f *fieldInfo) encFunc {
	if n := uint(f.opts.Bits); n > 0 {
		return func(st *encState, v reflect.Value) error {
			value := uint64(0)
			if v.Bool() {
				value = 1
			}
			st.writeBits(n, value)
			return nil
		}
	}
	return func(st *encState, v reflect.Value) error {
		st.nbits = 0
		if v.Bool() {
			st.out = append(st.out, 1)
		} else {
			st.out = append(st.out, 0)
		}
		return nil
	}
}

// encFloat 生成浮点数的编码闭包（C3）：IEEE 754，按字段字节序整字节写入，不支持 bits=。
func encFloat(size int, f *fieldInfo) encFunc {
	mode := f.endian
	return func(st *encState, v reflect.Value) error {
		var bits uint64
		if size == 4 {
			bits = uint64(math.Float32bits(float32(v.Float())))
		} else {
			bits = math.Float64bits(v.Float())
		}
		little := mode == plan.LittleEndian
		if mode == plan.InheritEndian {
			little = st.little
		}
		st.putUint(size, bits, little)
		return nil
	}
}

// encString 生成字符串的编码闭包。
//
// 声明了 bytes=N 的字符串采用 C 风格的定长语义：
//   - 超出 N 字节报错（不截断）；
//   - 不足 N 字节零填充到 N 字节（定长文本的常见协议语义）。
//
// 注意：[]byte / [N]byte 仍然是严格等长（既不补零也不截断），
// 因为字节侧的精确长度本身有含义（校验和、UUID、魔数）。
func encString(f *fieldInfo) encFunc {
	if n := f.opts.Bytes; n > 0 {
		return func(st *encState, v reflect.Value) error {
			s := v.String()
			if len(s) > n {
				return fmt.Errorf("%w: the field declares bytes=%d but the value holds %d bytes", ErrLengthMismatch, n, len(s))
			}
			st.out = append(st.out, s...)
			for i := len(s); i < n; i++ {
				st.out = append(st.out, 0)
			}
			st.nbits = 0
			return nil
		}
	}
	return func(st *encState, v reflect.Value) error {
		st.nbits = 0
		st.out = append(st.out, v.String()...)
		st.out = append(st.out, 0)
		return nil
	}
}

// encByteSlice 生成 []byte 的编码闭包。
func encByteSlice(f *fieldInfo) encFunc {
	n := f.opts.Bytes
	return func(st *encState, v reflect.Value) error {
		if v.IsNil() {
			return ErrSliceNil
		}
		data := v.Bytes()
		// D2: count 字段的值必须与实际元素个数一致。
		if f.count != nil {
			if err := checkCount(f.count, st.parent, len(data)); err != nil {
				return err
			}
		}
		if n > 0 && len(data) != n {
			// D5: 定长字段必须精确匹配，既不截断也不补零。
			return fmt.Errorf("%w: the field declares bytes=%d but the value holds %d bytes", ErrLengthMismatch, n, len(data))
		}
		st.nbits = 0
		st.out = append(st.out, data...)
		return nil
	}
}

// encSlice 生成元素不是字节的切片的编码闭包。
func encSlice(f *fieldInfo, elemEnc encFunc) encFunc {
	return func(st *encState, v reflect.Value) error {
		if v.IsNil() {
			return ErrSliceNil
		}
		if f.count != nil {
			if err := checkCount(f.count, st.parent, v.Len()); err != nil {
				return err
			}
		}
		return st.encodeElements(f, v, elemEnc)
	}
}

// encArray 生成元素不是字节的数组的编码闭包。
func encArray(f *fieldInfo, elemEnc encFunc) encFunc {
	return func(st *encState, v reflect.Value) error {
		if f.count != nil {
			if err := checkCount(f.count, st.parent, v.Len()); err != nil {
				return err
			}
		}
		return st.encodeElements(f, v, elemEnc)
	}
}

// encByteArray 生成 [N]byte 的编码闭包：整块写出，不逐元素走闭包。
func encByteArray(f *fieldInfo) encFunc {
	return func(st *encState, v reflect.Value) error {
		n := v.Len()
		if f.count != nil {
			if err := checkCount(f.count, st.parent, n); err != nil {
				return err
			}
		}
		st.nbits = 0
		if data, ok := arrayBytes(v); ok {
			// 可寻址的数组可以直接取到底层字节，一次 append 完成。
			st.out = append(st.out, data...)
			return nil
		}
		for i := 0; i < n; i++ {
			st.out = append(st.out, byte(v.Index(i).Uint()))
		}
		return nil
	}
}
