package bytes

import (
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
)

// typeInfo 描述一个结构体类型的序列化布局（D11）。
//
// 每个 reflect.Type 只解析一次，之后 Marshal / Unmarshal 直接复用。
type typeInfo struct {
	typ    reflect.Type
	fields []*fieldInfo
	// hasCustomMarshaler 该类型（含嵌套类型）是否实现了 CustomMarshaler。
	hasCustomMarshaler bool
	// customUnmarshaler 该类型自身是否实现了 CustomUnmarshaler。
	customUnmarshaler bool
	// customMarshaler 该类型自身是否实现了 CustomMarshaler。
	customMarshaler bool
}

// fieldInfo 描述结构体中的一个字段。
type fieldInfo struct {
	index int
	name  string
	typ   reflect.Type
	opts  FieldOptions

	cond  *condSpec
	count *countSpec

	// hasCustomMarshaler / hasCustomUnmarshaler 字段类型是否实现了自定义序列化接口。
	hasCustomMarshaler   bool
	hasCustomUnmarshaler bool
	// last 该字段是否是所属结构体的最后一个导出字段（C1/D17 共用的判定）。
	last bool
	// sub 嵌套结构体的缓存。
	sub atomic.Pointer[typeInfo]
	// elem 切片/数组元素类型（结构体元素）的缓存。
	elem atomic.Pointer[typeInfo]
}

// cacheEntry 是缓存中的条目，解析失败时 err 也会被缓存，避免重复解析。
type cacheEntry struct {
	info *typeInfo
	err  error
}

// typeCache 是类型元数据缓存（D11）。
//
// 使用 sync.Map，读取无锁，并发安全。
var typeCache sync.Map // reflect.Type -> *cacheEntry

// 缓存命中/未命中计数，仅用于测试与诊断。
var (
	cacheHits   atomic.Int64
	cacheMisses atomic.Int64
)

// lookupTypeInfo 返回结构体类型的缓存布局，必要时构建一次。
func lookupTypeInfo(t reflect.Type) (*typeInfo, error) {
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
	return e.info, e.err
}

// buildTypeInfo 解析结构体类型的字段布局。
func buildTypeInfo(t reflect.Type) (*typeInfo, error) {
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("bytes: expected struct, got %s", t.Kind())
	}

	info := &typeInfo{typ: t}

	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			// 非导出字段不参与序列化。
			continue
		}

		opts, err := parseFieldTags(sf)
		if err != nil {
			return nil, &ConfigError{Type: t, Field: sf.Name, Msg: err.Error()}
		}

		f := &fieldInfo{
			index:                i,
			name:                 sf.Name,
			typ:                  sf.Type,
			opts:                 opts,
			hasCustomMarshaler:   implementsCustomMarshaler(sf.Type),
			hasCustomUnmarshaler: implementsCustomUnmarshaler(sf.Type),
		}

		if opts.Condition != "" {
			spec, err := parseCondSpec(t, opts.Condition)
			if err != nil {
				return nil, &ConfigError{Type: t, Field: sf.Name, Msg: err.Error()}
			}
			f.cond = spec
		}

		if opts.Count != "" {
			spec, err := parseCountSpec(t, opts.Count)
			if err != nil {
				return nil, &ConfigError{Type: t, Field: sf.Name, Msg: err.Error()}
			}
			f.count = spec
		}

		if opts.Bits > 0 {
			limit := bitsLimitForType(sf.Type)
			if limit < 0 {
				return nil, &ConfigError{Type: t, Field: sf.Name,
					Msg: fmt.Sprintf("bits= is only supported for integer and boolean fields, got %s", sf.Type)}
			}
			if opts.Bits > limit {
				return nil, &ConfigError{Type: t, Field: sf.Name,
					Msg: fmt.Sprintf("bits=%d exceeds the %d bit width of %s", opts.Bits, limit, sf.Type)}
			}
		}

		if opts.Bytes > 0 && sf.Type.Kind() == reflect.Array && sf.Type.Len() != opts.Bytes {
			return nil, &ConfigError{Type: t, Field: sf.Name,
				Msg: fmt.Sprintf("bytes=%d does not match the array length %d", opts.Bytes, sf.Type.Len())}
		}

		info.fields = append(info.fields, f)
	}

	if n := len(info.fields); n > 0 {
		info.fields[n-1].last = true
	}

	// C1: 非末尾的切片/字符串字段必须显式声明长度，否则会吞掉后续字段。
	for _, f := range info.fields {
		if f.last {
			continue
		}
		switch f.typ.Kind() {
		case reflect.Slice, reflect.String:
		default:
			continue
		}
		if f.opts.Bytes == 0 && f.opts.Count == "" {
			return nil, &ConfigError{Type: t, Field: f.name,
				Msg: "a slice or string field that is not the last field of the struct must declare " +
					"deku:\"count=...\" or deku:\"bytes=N\" to fix its length"}
		}
	}

	info.hasCustomMarshaler = typeHasCustomMarshaler(t, map[reflect.Type]bool{})
	info.customMarshaler = implementsCustomMarshaler(t)
	info.customUnmarshaler = implementsCustomUnmarshaler(t)
	return info, nil
}

// elemStructInfo 返回切片/数组元素结构体的缓存布局。
func (f *fieldInfo) elemStructInfo() (*typeInfo, error) {
	if sub := f.elem.Load(); sub != nil {
		return sub, nil
	}
	elemType := f.typ.Elem()
	if elemType.Kind() != reflect.Struct {
		return nil, fmt.Errorf("bytes: %s is not a struct element", elemType)
	}
	sub, err := lookupTypeInfo(elemType)
	if err != nil {
		return nil, err
	}
	f.elem.Store(sub)
	return sub, nil
}

// structInfo 返回嵌套结构体的缓存布局。
func (f *fieldInfo) structInfo() (*typeInfo, error) {
	if sub := f.sub.Load(); sub != nil {
		return sub, nil
	}
	sub, err := lookupTypeInfo(f.typ)
	if err != nil {
		return nil, err
	}
	f.sub.Store(sub)
	return sub, nil
}

var (
	customMarshalerType   = reflect.TypeOf((*CustomMarshaler)(nil)).Elem()
	customUnmarshalerType = reflect.TypeOf((*CustomUnmarshaler)(nil)).Elem()
)

// implementsCustomMarshaler 判断类型是否实现了 CustomMarshaler。
func implementsCustomMarshaler(t reflect.Type) bool {
	if t.Kind() != reflect.Struct {
		return false
	}
	return t.Implements(customMarshalerType) || reflect.PointerTo(t).Implements(customMarshalerType)
}

// implementsCustomUnmarshaler 判断类型是否实现了 CustomUnmarshaler。
func implementsCustomUnmarshaler(t reflect.Type) bool {
	if t.Kind() != reflect.Struct {
		return false
	}
	return t.Implements(customUnmarshalerType) || reflect.PointerTo(t).Implements(customUnmarshalerType)
}

// isCustomType 判断字段类型是否使用了自定义序列化。
func isCustomType(t reflect.Type) bool {
	return implementsCustomMarshaler(t) || implementsCustomUnmarshaler(t)
}

// typeHasCustomMarshaler 判断类型（含嵌套类型）是否实现了 CustomMarshaler。
func typeHasCustomMarshaler(t reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true

	if implementsCustomMarshaler(t) {
		return true
	}

	switch t.Kind() {
	case reflect.Ptr, reflect.Slice, reflect.Array:
		return typeHasCustomMarshaler(t.Elem(), seen)
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if typeHasCustomMarshaler(t.Field(i).Type, seen) {
				return true
			}
		}
	}
	return false
}
