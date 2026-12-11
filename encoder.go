package bytes

import (
	"errors"
	"io"
	"reflect"
)

// Encoder 是流式编码器：一个连接一个 Encoder，单 goroutine 使用，内部不加锁。
//
// Encode 先把整帧编码进内部缓冲，全部成功后才向 io.Writer 一次 Write——
// 绝不写出半帧。缓冲跨调用复用，稳定状态下 Encode 不分配内存。
type Encoder struct {
	w        io.Writer
	st       encState
	cfg      config
	lastPlan *typeInfo // 单 goroutine 复用的最近一次计划，避免重复查 sync.Map
	err      error     // 构造时的 Option 错误，延迟到 Encode 时报告
}

// NewEncoder 用 w 创建一个编码器。Option 不合法时不在这里报错，由 Encode 返回。
func NewEncoder(w io.Writer, opts ...Option) *Encoder {
	cfg := defaultConfig()
	e := &Encoder{w: w, cfg: cfg}
	if err := applyOptions(&e.cfg, opts); err != nil {
		e.err = err
	}
	cfg = e.cfg
	e.st.cfg = cfg
	e.st.little = cfg.isLittle()
	return e
}

// Encode 编码 v 并整帧写出。v 必须是结构体或指向结构体的指针（C9）。
// 出错时不会向 io.Writer 写入任何字节，内部缓冲在下次 Encode 时重置。
func (e *Encoder) Encode(v any) error {
	if e.err != nil {
		return e.err
	}
	if e.w == nil {
		return errors.New("bytes: Encoder has no writer")
	}
	p, rv, err := e.planFor(v)
	if err != nil {
		return err
	}
	rv = addressableForCustom(rv, p)

	st := &e.st
	out, err := st.encodeTop(p, rv, st.out[:0])
	if err != nil {
		st.out = out[:0]
		st.parent = reflect.Value{}
		return err
	}
	n, werr := e.w.Write(out)
	st.out = out[:0]
	st.parent = reflect.Value{}
	if werr != nil {
		return werr
	}
	if n != len(out) {
		return io.ErrShortWrite
	}
	return nil
}

// Reset 换一个 writer，保留内部缓冲与策略。
func (e *Encoder) Reset(w io.Writer) {
	e.w = w
}

func (e *Encoder) planFor(v any) (*typeInfo, reflect.Value, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Ptr {
		if rv.IsNil() {
			return nil, rv, errors.New("bytes: cannot marshal a nil pointer")
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil, rv, errors.New("bytes: expected struct, got " + rv.Kind().String())
	}
	t := rv.Type()
	if e.lastPlan != nil && e.lastPlan.typ == t {
		return e.lastPlan, rv, nil
	}
	p, err := lookupTypeInfo(t)
	if err != nil {
		return nil, rv, err
	}
	e.lastPlan = p
	return p, rv, nil
}
