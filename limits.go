package deku

import "sync/atomic"

// 默认的解码资源上限（D3）。
const (
	// DefaultMaxCollectionLen 单个集合（切片/数组）允许的最大元素个数。
	DefaultMaxCollectionLen = 1 << 20
	// DefaultMaxDepth 允许的最大嵌套深度。
	DefaultMaxDepth = 32
)

// Limits 描述解码不可信输入时的资源上限。
//
// 上限在分配内存之前生效：一旦超过上限直接返回错误，绝不会先分配再报错，
// 因此恶意输入（例如 count=0xFFFFFFFF）不会造成 OOM。
type Limits struct {
	// MaxCollectionLen 单个集合允许的最大元素个数（count= 路径按元素个数计算，
	// bytes= 路径按字节长度计算）。
	MaxCollectionLen int
	// MaxDepth 允许的最大嵌套深度。
	MaxDepth int
}

// DefaultLimits 返回默认上限：最大集合长度 1<<20 元素、最大嵌套深度 32。
func DefaultLimits() Limits {
	return Limits{
		MaxCollectionLen: DefaultMaxCollectionLen,
		MaxDepth:         DefaultMaxDepth,
	}
}

var globalLimits atomic.Value // 存放 Limits

func init() {
	globalLimits.Store(DefaultLimits())
}

// SetLimits 设置全局解码上限。非正数的字段会被忽略（保留当前值），
// 这样调用方不必为了"不限制"而传入特殊值。
//
// Deprecated: v1.1 起废弃，请改用 WithMaxElements / WithMaxDepth 等 Option；
// 当前保留作为未传 Option 时的默认回退，行为不变。
func SetLimits(l Limits) {
	cur := GetLimits()
	if l.MaxCollectionLen > 0 {
		cur.MaxCollectionLen = l.MaxCollectionLen
	}
	if l.MaxDepth > 0 {
		cur.MaxDepth = l.MaxDepth
	}
	globalLimits.Store(cur)
}

// GetLimits 返回当前生效的全局上限。
//
// Deprecated: v1.1 起废弃，请改用 WithMaxElements / WithMaxDepth 等 Option；
// 当前保留作为未传 Option 时的默认回退，行为不变。
func GetLimits() Limits {
	return globalLimits.Load().(Limits)
}
