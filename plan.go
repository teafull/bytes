package bytes

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"

	"github.com/teafull/bytes/internal/plan"
	"github.com/teafull/bytes/internal/tag"
)

// typeInfo 描述一个结构体类型的编解码计划（D11，裁定书 §2 的 plan 层）。
//
// 计划只由 reflect.Type 决定，一经构建便不可变，可以被任意多个 goroutine 并发使用。
// 策略不进计划：字节序默认值、长度上限等都是 per-call 的 Option（见 options.go），
// 计划里只记录“这个字段的字节序从哪里来”这类与策略无关的事实。
//
// 每个字段带一对由计划生成的编解码闭包（f.enc / f.dec），Marshal / Unmarshal /
// Decoder 三个入口都通过同一组闭包工作。
type typeInfo struct {
	typ    reflect.Type
	fields []*fieldInfo

	// minBytes 是该类型编码长度的下界；fixed 为真时它就是精确长度。
	// 用来给输出缓冲定容，也用作 D18 预检里“结构体元素的最小字节数”。
	minBytes int
	fixed    bool

	// hasCustomMarshaler 该类型（含嵌套类型）是否实现了 CustomMarshaler。
	hasCustomMarshaler bool
	// customUnmarshaler 该类型自身是否实现了 CustomUnmarshaler。
	customUnmarshaler bool
	// customMarshaler 该类型自身是否实现了 CustomMarshaler。
	customMarshaler bool
}

// 字段标志：把 walker 每个字段都要做的判断压缩成一次比较。
const (
	fSkip uint8 = 1 << iota // deku:"skip" / "-"
	fPad                    // pad=N
	fCond                   // cond=
)

// fieldInfo 描述结构体中的一个字段，以及它的编解码闭包。
//
// 字段按冷热排列：walker 每个字段都要碰的放前面，只在出错或变长路径上才用的放后面。
type fieldInfo struct {
	enc   encFunc // 字段的编码闭包
	dec   decFunc // 字段的解码闭包
	index int
	flags uint8

	cond  *plan.Cond
	count *plan.Count

	name string
	typ  reflect.Type

	// endian 是整字节字段的字节序来源：显式大端 / 显式小端 / 继承 per-call 的 Option。
	// 字段级显式值优先于结构体级 endian=；位域字段忽略它（C8）。
	endian plan.EndianMode

	// hasCustomMarshaler / hasCustomUnmarshaler 字段类型是否实现了自定义序列化接口。
	hasCustomMarshaler   bool
	hasCustomUnmarshaler bool
	// last 该字段是否是所属结构体的最后一个导出字段（C1/D17 共用的判定）。
	last bool

	// sub 嵌套结构体字段的计划；elem 切片/数组元素（结构体）的计划。
	// 计划构建时一次性解析并固定，读路径上不再有惰性查找，也没有原子指针。
	sub  *typeInfo
	elem *typeInfo

	// elemEnc / elemDec 是切片/数组里非结构体元素的闭包。
	elemEnc encFunc
	elemDec decFunc

	// elemMinBits 是切片/数组里每个元素至少消耗的位数，elemFixed 表示它是精确值
	// 还是下界（D18 预检用）；elemStatic 表示元素是定长标量（整数/布尔/浮点），
	// 对应 ① 里“有预检”的那一类元素。
	elemMinBits int
	elemFixed   bool
	elemStatic  bool

	opts FieldOptions
}

// cacheEntry 是缓存中的条目，解析失败时 err 也会被缓存，避免重复解析。
type cacheEntry struct {
	info *typeInfo
	err  error
}

// typeCache 是计划缓存（D11）：sync.Map[reflect.Type]*cacheEntry，永久、只增不改。
//
// 读路径无锁、无分配；每个 reflect.Type 只构建一次。
var typeCache sync.Map // reflect.Type -> *cacheEntry

// 缓存命中/未命中计数，仅用于测试与诊断。
var (
	cacheHits   atomic.Int64
	cacheMisses atomic.Int64
)

// lastPlan 是单条目的“最近一次用过的计划”：同一个 goroutine 反复编解码同一种报文时
// （流式场景的常态）省掉一次 sync.Map 查找。无锁；类型不匹配就退回 typeCache。
var lastPlan atomic.Pointer[typeInfo]

// lookupTypeInfo 返回结构体类型的计划，必要时构建一次。
func lookupTypeInfo(t reflect.Type) (*typeInfo, error) {
	if p := lastPlan.Load(); p != nil && p.typ == t {
		cacheHits.Add(1)
		return p, nil
	}
	if v, ok := typeCache.Load(t); ok {
		cacheHits.Add(1)
		e := v.(*cacheEntry)
		return e.info, e.err
	}

	cacheMisses.Add(1)
	info, err := buildTypeInfo(t)
	entry := &cacheEntry{info: info, err: err}
	actual, _ := typeCache.LoadOrStore(t, entry)
	e := actual.(*cacheEntry)
	if e.info != nil {
		// 只缓存构建成功的计划；并发构建同一类型时大家拿到的是同一个条目。
		lastPlan.Store(e.info)
	}
	return e.info, e.err
}

// customInterfaces 是注入给 plan 层的自定义序列化接口。
var customInterfaces = plan.Custom{
	Marshaler:   customMarshalerType,
	Unmarshaler: customUnmarshalerType,
}

// buildTypeInfo 解析结构体类型的计划：先由 plan.Describe 得到校验过的布局，
// 再把布局绑定成编解码闭包（含嵌套结构体与结构体元素的计划）。
func buildTypeInfo(t reflect.Type) (*typeInfo, error) {
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("bytes: expected struct, got %s", t.Kind())
	}

	layout, err := plan.Describe(t, customInterfaces)
	if err != nil {
		var pe *plan.Error
		if errors.As(err, &pe) {
			return nil, &ConfigError{Type: pe.Type, Field: pe.Field, Msg: pe.Msg}
		}
		return nil, err
	}

	info := &typeInfo{
		typ:                t,
		fixed:              true,
		hasCustomMarshaler: layout.HasCustomMarshaler,
		customMarshaler:    layout.CustomMarshaler,
		customUnmarshaler:  layout.CustomUnmarshaler,
	}

	minBits := 0
	for i := range layout.Fields {
		d := &layout.Fields[i]
		f := newFieldInfo(d)
		if err := f.bind(); err != nil {
			return nil, err
		}
		info.fields = append(info.fields, f)

		if f.opts.Skip {
			// skip 的字段不参与序列化，也不占字节。
			continue
		}
		if f.cond == nil {
			if bits, ok := f.minBits(); ok {
				minBits += bits
				continue
			}
		}
		// 条件字段、变长字段：长度不固定。
		info.fixed = false
	}
	info.minBytes = (minBits + 7) / 8
	return info, nil
}

// newFieldInfo 把 plan 层的字段描述转成根包的字段节点。
func newFieldInfo(d *plan.Field) *fieldInfo {
	opts := fieldOptions(d.Opts)
	var flags uint8
	if opts.Skip {
		flags |= fSkip
	}
	if opts.Pad > 0 {
		flags |= fPad
	}
	if d.Cond != nil {
		flags |= fCond
	}
	return &fieldInfo{
		index:                d.Index,
		flags:                flags,
		cond:                 d.Cond,
		count:                d.Count,
		name:                 d.Name,
		typ:                  d.Type,
		endian:               d.Endian,
		hasCustomMarshaler:   d.CustomMarshaler,
		hasCustomUnmarshaler: d.CustomUnmarshaler,
		last:                 d.Last,
		opts:                 opts,
	}
}

// fieldOptions 把 tag 包的选项换算成公开的 FieldOptions。
//
// 两个结构体的字段必须逐一对应；给 FieldOptions 加字段时这里要跟着改。
func fieldOptions(o tag.Options) FieldOptions {
	return FieldOptions{
		Endian:    ByteOrder(o.Endian),
		Bits:      o.Bits,
		Bytes:     o.Bytes,
		Condition: o.Condition,
		Count:     o.Count,
		Skip:      o.Skip,
		Default:   o.Default,
		Pad:       o.Pad,
		HasEndian: o.HasEndian,
	}
}

// bind 为字段生成编解码闭包，并一次性解析嵌套结构体 / 结构体元素的计划。
//
// skip 的字段永远不会被编解码：不生成闭包，也不为它解析子计划
// （与 ① 一致：被跳过的字段类型即使标签有问题也不影响所属结构体）。
func (f *fieldInfo) bind() error {
	if f.opts.Skip {
		return nil
	}
	switch f.typ.Kind() {
	case reflect.Struct:
		sub, err := lookupTypeInfo(f.typ)
		if err != nil {
			return err
		}
		f.sub = sub
		f.enc, f.dec = structFieldCodec(f)
	case reflect.Slice, reflect.Array:
		if elem := f.typ.Elem(); elem.Kind() == reflect.Struct {
			es, err := lookupTypeInfo(elem)
			if err != nil {
				return err
			}
			f.elem = es
		}
		f.enc, f.dec = buildCodec(f.typ, f)
	default:
		f.enc, f.dec = buildCodec(f.typ, f)
	}
	if f.typ.Kind() == reflect.Slice || f.typ.Kind() == reflect.Array {
		f.elemMinBits, f.elemFixed = typeMinBits(f.typ.Elem(), f)
		f.elemStatic = staticElem(f.typ.Elem())
	}
	return nil
}

// minBits 返回该字段至少写入的位数；变长字段返回 ok=false。
func (f *fieldInfo) minBits() (int, bool) {
	if f.opts.Pad > 0 {
		return f.opts.Pad * 8, true
	}
	if f.hasCustomMarshaler {
		if f.opts.Bytes > 0 {
			return f.opts.Bytes * 8, true
		}
		return 0, false
	}
	return typeMinBits(f.typ, f)
}

// typeMinBits 返回“类型 typ 在选项 f 下至少消耗的位数”。
//
// 它只用于两件事：给输出缓冲定容，以及 D18 的“按最小字节数预检”。
// 变长的部分按 0 计，但整体至少算 1 个字节——任何元素都要消耗输入
// （结构体全是变长字段、C 字符串至少一个 NUL、[]byte 元素至少 1 字节）。
// 不支持的类型也按 1 字节计，真正的错误在编解码时报告。
func typeMinBits(typ reflect.Type, f *fieldInfo) (int, bool) {
	bits, fixed := typeMinBits0(typ, f)
	if bits < 8 && !fixed {
		bits = 8
	}
	return bits, fixed
}

// typeMinBits0 是 typeMinBits 的内核：返回 (位数下界, 是否定长)。
func typeMinBits0(typ reflect.Type, f *fieldInfo) (int, bool) {
	switch typ.Kind() {
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint,
		reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int, reflect.Bool:
		if f.opts.Bits > 0 {
			return f.opts.Bits, true
		}
		return intSize(typ) * 8, true
	case reflect.Float32, reflect.Float64:
		return intSize(typ) * 8, true
	case reflect.String:
		if f.opts.Bytes > 0 {
			return f.opts.Bytes * 8, true
		}
		// C 字符串：至少一个 NUL。
		return 8, false
	case reflect.Slice:
		if typ.Elem().Kind() == reflect.Uint8 {
			if f.opts.Bytes > 0 {
				return f.opts.Bytes * 8, true
			}
			return 0, false
		}
		if f.count != nil {
			if n, ok := f.count.Literal(); ok {
				b, fixed := typeMinBits0(typ.Elem(), f)
				return n * b, fixed
			}
		}
		return 0, false
	case reflect.Array:
		b, fixed := typeMinBits0(typ.Elem(), f)
		return typ.Len() * b, fixed
	case reflect.Struct:
		sub := f.sub
		if typ != f.typ {
			sub = f.elem
		}
		if sub == nil {
			return 0, false
		}
		return sub.minBytes * 8, sub.fixed
	default:
		return 0, false
	}
}

// staticElem 报告元素是否是定长标量：编码长度只由类型与 bits= 决定。
func staticElem(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool,
		reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int,
		reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

// intSize 返回整数类型占用的字节数。
func intSize(t reflect.Type) int {
	switch t.Kind() {
	case reflect.Int8, reflect.Uint8, reflect.Bool:
		return 1
	case reflect.Int16, reflect.Uint16:
		return 2
	case reflect.Int32, reflect.Uint32, reflect.Float32:
		return 4
	default:
		return 8
	}
}

var (
	customMarshalerType   = reflect.TypeOf((*CustomMarshaler)(nil)).Elem()
	customUnmarshalerType = reflect.TypeOf((*CustomUnmarshaler)(nil)).Elem()
)
