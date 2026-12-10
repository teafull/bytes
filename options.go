package bytes

import (
	"fmt"

	"github.com/teafull/bytes/internal/tag"
)

// Option 是单次调用的编解码策略，作为 Marshal / Unmarshal / Decoder / Encoder 的可选参数。
//
// 策略不进计划：计划（plan）只由类型决定并全局缓存、永久复用；
// 字节序默认值、长度上限、帧上限这些都是 per-call 的，写在这里。
type Option func(*config)

// config 是一次调用生效的全部策略。
type config struct {
	// Endian 是没有声明 endian= 的整字节字段使用的默认字节序。
	// 字段级显式值 > 结构体级 endian= > 这里的值。
	Endian ByteOrder
	// MaxElements 是单个集合允许的最大元素个数（count= 按元素个数、bytes= 按字节长度）。
	MaxElements int
	// MaxDepth 是允许的最大嵌套深度。
	MaxDepth int
	// MaxFrameBytes 是 DecodeFrame 允许的最大帧体长度（FramePrefix.MaxBody 为 0 时使用）。
	MaxFrameBytes int
	// DisallowTrailing 在 Unmarshal 里拒绝值之后的尾部字节，在 DecodeFrame 里拒绝帧体内未被值消费的剩余字节。
	DisallowTrailing bool
	// BufioSize 是 Decoder 内部缓冲的大小。
	BufioSize int
}

const (
	// DefaultMaxFrameBytes 是 WithMaxFrameBytes 的默认值：16 MiB。
	DefaultMaxFrameBytes = 16 << 20
	// DefaultBufioSize 是 WithBufioSize 的默认值：4096 字节。
	DefaultBufioSize = 4096
)

// WithEndian 覆盖“字段默认大端”：没有声明 endian= 的整字节字段按 bo 编解码。
// 字段级与结构体级的 endian= 仍然优先；位域不受影响（C8：位域一律 MSB-first）。
func WithEndian(bo ByteOrder) Option {
	return func(c *config) { c.Endian = bo }
}

// WithMaxElements 设置单个集合（切片元素个数 / bytes= 字节数）的上限，默认 1<<20。
// 超限在分配之前报错。
func WithMaxElements(n int) Option {
	return func(c *config) { c.MaxElements = n }
}

// WithMaxDepth 设置最大嵌套深度，默认 32。
func WithMaxDepth(n int) Option {
	return func(c *config) { c.MaxDepth = n }
}

// WithMaxFrameBytes 设置单帧的最大字节数，默认 16 MiB；超过即 ErrFrameTooLarge。
func WithMaxFrameBytes(n int) Option {
	return func(c *config) { c.MaxFrameBytes = n }
}

// WithDisallowTrailing 拒绝尾部字节：Unmarshal 在值之后还有字节时返回 ErrTrailingBytes，
// DecodeFrame 在帧体里有未被值消费的字节时同样报错（默认情况下这些字节被跳过）。
func WithDisallowTrailing() Option {
	return func(c *config) { c.DisallowTrailing = true }
}

// WithBufioSize 设置 Decoder 内部缓冲的大小，默认 4096。
// 传入的 io.Reader 如果已经是 *bufio.Reader，则直接沿用，不再套一层。
func WithBufioSize(n int) Option {
	return func(c *config) { c.BufioSize = n }
}

// defaultConfig 返回 per-call 策略的起点：全局默认值（见 SetLimits）加固定默认值。
// 返回值合法（SetLimits 只接受正数），不需要再校验。
func defaultConfig() config {
	lim := GetLimits()
	return config{
		MaxElements:   lim.MaxCollectionLen,
		MaxDepth:      lim.MaxDepth,
		MaxFrameBytes: DefaultMaxFrameBytes,
		BufioSize:     DefaultBufioSize,
	}
}

// applyOptions 把 opts 依次应用到 c 上并校验结果。
//
// 调用方把 c 放在已经位于堆上的状态里（encState / decState），
// 这样应用 Option 不会给一次调用增加分配。
func applyOptions(c *config, opts []Option) error {
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c.validate()
}

// validate 拒绝没有意义的取值。
func (c *config) validate() error {
	switch c.Endian {
	case BigEndian, LittleEndian, NativeEndian:
	default:
		return fmt.Errorf("bytes: invalid option: WithEndian(%d): want BigEndian, LittleEndian or NativeEndian", c.Endian)
	}
	if c.MaxElements <= 0 {
		return fmt.Errorf("bytes: invalid option: WithMaxElements(%d): must be greater than zero", c.MaxElements)
	}
	if c.MaxDepth <= 0 {
		return fmt.Errorf("bytes: invalid option: WithMaxDepth(%d): must be greater than zero", c.MaxDepth)
	}
	if c.MaxFrameBytes <= 0 {
		return fmt.Errorf("bytes: invalid option: WithMaxFrameBytes(%d): must be greater than zero", c.MaxFrameBytes)
	}
	if c.BufioSize <= 0 {
		return fmt.Errorf("bytes: invalid option: WithBufioSize(%d): must be greater than zero", c.BufioSize)
	}
	return nil
}

// isLittle 报告 config.Endian 解析到运行时之后是否是小端。
func (c *config) isLittle() bool {
	switch c.Endian {
	case LittleEndian:
		return true
	case NativeEndian:
		return nativeIsLittle
	default:
		return false
	}
}

// nativeIsLittle 报告本机的原生字节序是否是小端（D9）。
var nativeIsLittle = tag.NativeIsLittle
