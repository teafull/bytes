package bytes

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
)

// FramePrefix 描述 DecodeFrame 的外部长度前缀帧。
type FramePrefix struct {
	// Size 是长度前缀的宽度：1、2、4 或 8 字节；0 等价于 Decode（没有前缀）。
	Size int
	// Endian 是前缀值的字节序；零值是大端。
	Endian ByteOrder
	// IncludesSelf 表示前缀值是否包含前缀自身的字节数（帧体长度 = 前缀值 - Size）。
	IncludesSelf bool
	// MaxBody 是允许的最大帧体长度；0 表示取 WithMaxFrameBytes（默认 16 MiB）。
	MaxBody int
}

// Decoder 是阻塞拉模式的流式解码器：一个连接一个 Decoder，单 goroutine 使用，内部不加锁。
//
// Decode 恰好读一个值需要的字节：半包时阻塞等待后续数据；帧中遇到 EOF 报
// io.ErrUnexpectedEOF；新帧起点遇到 EOF 返回裸 io.EOF。
// 出错之后流的位置没有定义（可能停在帧中间），调用方应视为连接失步。
type Decoder struct {
	st       decState
	cfg      config
	lastPlan *typeInfo // 单 goroutine 复用的最近一次计划，避免重复查 sync.Map
	err      error     // 构造时的 Option 错误，延迟到 Decode 时报告
}

// NewDecoder 用 r 创建一个解码器。
//
// r 已经是 *bufio.Reader 时直接沿用；否则按 WithBufioSize（默认 4096）包一层。
// Option 不合法时不在这里报错（构造函数没有 error 返回值），由 Decode / DecodeFrame 返回。
func NewDecoder(r io.Reader, opts ...Option) *Decoder {
	cfg := defaultConfig()
	d := &Decoder{cfg: cfg}
	if err := applyOptions(&d.cfg, opts); err != nil {
		d.err = err
	}
	cfg = d.cfg
	if r == nil {
		if d.err == nil {
			d.err = errors.New("bytes: NewDecoder: nil reader")
		}
		return d
	}
	if br, ok := r.(*bufio.Reader); ok {
		d.st.rd = br
	} else {
		d.st.rd = bufio.NewReaderSize(r, cfg.BufioSize)
	}
	d.st.cfg = cfg
	d.st.little = cfg.isLittle()
	d.st.limit = -1
	return d
}

// Decode 从流里读出恰好一个 v 需要的字节并解码。
//
// v 必须是指向结构体的非空指针。字段的边界必须由计划决定（count=/bytes=/条件字段）；
// 无界流上不允许末尾没有长度声明的切片或自定义类型（请改用 DecodeFrame 或显式声明长度）。
// 流在新帧起点结束时返回裸 io.EOF；帧中途结束返回包着 io.ErrUnexpectedEOF 的 *FieldError。
func (d *Decoder) Decode(v any) error {
	if d.err != nil {
		return d.err
	}
	p, rv, err := d.decodeTarget(v)
	if err != nil {
		return err
	}
	st := &d.st
	st.beginFrame()
	return d.finish(st.decodeTop(p, rv))
}

func (d *Decoder) decodeTarget(v any) (*typeInfo, reflect.Value, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return nil, rv, fmt.Errorf("bytes: unmarshal requires a non-nil pointer")
	}
	rv = rv.Elem()
	if rv.Kind() != reflect.Struct {
		return nil, rv, fmt.Errorf("bytes: unmarshal requires a pointer to struct, got pointer to %s", rv.Kind())
	}
	t := rv.Type()
	if d.lastPlan != nil && d.lastPlan.typ == t {
		return d.lastPlan, rv, nil
	}
	p, err := lookupTypeInfo(t)
	if err != nil {
		return nil, rv, err
	}
	d.lastPlan = p
	return p, rv, nil
}

// DecodeFrame 解码一个带外部长度前缀的帧：先读 Size 字节的前缀得到帧体长度，
// 校验后只允许 v 从这一帧的字节里读取；v 没有消费完的帧体剩余字节被跳过，
// 下一个帧从帧边界开始（WithDisallowTrailing 时改为报 ErrTrailingBytes）。
//
//	p.Size 不是 0/1/2/4/8        → 错误（不读流）
//	前缀值小于前缀自身宽度         → 错误（非法帧长）
//	帧体长度超过 MaxBody          → ErrFrameTooLarge
//	帧体在流上被截断              → io.ErrUnexpectedEOF
//	流在前缀起点就结束            → 裸 io.EOF
//
// 帧体长度为 0 时同样按截断处理（v 需要的任何字节都不存在）。
// 出错（除裸 io.EOF 与 Size 非法）之后流的位置没有定义：帧体没有被消费。
func (d *Decoder) DecodeFrame(v any, p FramePrefix) error {
	if d.err != nil {
		return d.err
	}
	if p.Size == 0 {
		return d.Decode(v)
	}
	var width int
	switch p.Size {
	case 1, 2, 4, 8:
		width = p.Size
	default:
		return fmt.Errorf("bytes: invalid frame prefix size %d (want 1, 2, 4 or 8)", p.Size)
	}
	switch p.Endian {
	case BigEndian, LittleEndian, NativeEndian:
	default:
		return fmt.Errorf("bytes: invalid frame prefix endian %d (want BigEndian, LittleEndian or NativeEndian)", p.Endian)
	}

	target, rv, err := d.decodeTarget(v)
	if err != nil {
		return err
	}

	st := &d.st
	st.beginFrame()

	// 1. 读前缀。
	hdr, got, err := st.take(width)
	if err != nil {
		err = d.finish(err)
		if err == io.EOF {
			return io.EOF
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return newFieldError(OpDecode, "", 0, 0,
				fmt.Sprintf("frame prefix truncated: need %d bytes, got %d", width, got), width, got, err)
		}
		return fmt.Errorf("bytes: read frame prefix: %w", err)
	}
	value := prefixValue(hdr, p.Endian)

	// 2. 校验帧体长度。
	body := value
	if p.IncludesSelf {
		if value < uint64(width) {
			return d.finish(fmt.Errorf("bytes: invalid frame length %d: smaller than the %d byte prefix itself", value, width))
		}
		body = value - uint64(width)
	}
	if body > uint64(math.MaxInt) {
		return d.finish(fmt.Errorf("bytes: invalid frame length %d: does not fit in int", value))
	}
	maxBody := p.MaxBody
	if maxBody <= 0 {
		maxBody = d.cfg.MaxFrameBytes
	}
	if int(body) > maxBody {
		return d.finish(newFieldError(OpDecode, "", 0, 0,
			fmt.Sprintf("frame body length %d exceeds the maximum %d", int(body), maxBody), maxBody, int(body), ErrFrameTooLarge))
	}

	// 3. 帧体内解码：读取范围被限制在帧体里。
	st.limit = st.off + int64(int(body))
	if err := st.decodeTop(target, rv); err != nil {
		st.limit = -1
		return d.finish(err)
	}

	// 4. 帧收尾：跳过（或拒绝）值没有消费的帧体剩余字节。
	st.nbits = 0
	left := int(st.limit - st.off)
	st.limit = -1
	if left > 0 {
		if d.cfg.DisallowTrailing {
			return d.finish(newFieldError(OpDecode, "", st.frameRead, int64(st.frameRead)*8,
				fmt.Sprintf("%d bytes left in the frame after decoding %s", left, target.typ), 0, left, ErrTrailingBytes))
		}
		if got, err := st.skip(left); err != nil {
			err = d.finish(err)
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return newFieldError(OpDecode, "", st.frameRead, int64(st.frameRead)*8,
					fmt.Sprintf("frame body truncated: %d bytes missing", left-got), left, got, err)
			}
			return fmt.Errorf("bytes: skip frame body: %w", err)
		}
	}
	return d.finish(nil)
}

// prefixValue 按字节序解析长度前缀。
func prefixValue(hdr []byte, bo ByteOrder) uint64 {
	var order binary.ByteOrder = binary.BigEndian
	switch bo {
	case LittleEndian:
		order = binary.LittleEndian
	case NativeEndian:
		order = binary.NativeEndian
	}
	switch len(hdr) {
	case 1:
		return uint64(hdr[0])
	case 2:
		return uint64(order.Uint16(hdr))
	case 4:
		return uint64(order.Uint32(hdr))
	default:
		return order.Uint64(hdr)
	}
}

// finish 收尾：丢弃帧末尾不满一字节的位（Offset 向上取整到字节），释放对目标值的引用。
func (d *Decoder) finish(err error) error {
	d.st.nbits = 0
	d.st.parent = reflect.Value{}
	return err
}

// Buffered 返回解码器内部尚未消费的缓冲。帧内的位域不满一字节时，最后一个字节的剩余位
// 是填充、已经被消费；请在帧边界上（Decode / DecodeFrame 返回之后）读取。
//
// 典型用法：用 DecodeFrame / Decode 读完握手阶段的消息后，把剩下的字节交给别的协议实现。
// 返回的 reader 只能在 Decoder 不再使用时读取。
func (d *Decoder) Buffered() io.Reader {
	if d.st.rd == nil {
		return emptyReader{}
	}
	return d.st.rd
}

// Offset 返回已经从流里消费的字节数（相对创建解码器时的位置）。
// 位域使帧在字节中间结束时向上取整到字节，与下一个帧的起点一致。
func (d *Decoder) Offset() int64 {
	return d.st.off
}

// emptyReader 在解码器没有底层 reader（构造参数为 nil）时作为 Buffered 的返回值。
type emptyReader struct{}

func (emptyReader) Read([]byte) (int, error) { return 0, io.EOF }
