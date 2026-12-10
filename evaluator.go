package bytes

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// condSpec 描述一条已经解析好的条件表达式（D6/D11：只解析一次并缓存）。
//
// 条件表达式只能引用同一个结构体内的字段，不做向外查找。
type condSpec struct {
	raw  string // 原始表达式，用于错误信息
	name string // 引用的字段名
	path []int  // 字段在结构体中的索引路径
	op   string // "" 表示这是一个布尔字段；否则为比较运算符
	lit  string // 比较右侧的字面量
}

// countSpec 描述一条已经解析好的计数表达式。
type countSpec struct {
	raw   string
	name  string
	path  []int
	kind  int
	op    string
	value int
}

const (
	countKindLiteral = iota
	countKindField
	countKindExpr
)

// parseCondSpec 解析条件表达式，并把字段引用绑定到当前结构体上。
func parseCondSpec(t reflect.Type, expr string) (*condSpec, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, errors.New("empty condition expression")
	}

	// 纯字段名：必须是同一结构体内的 bool 字段。
	if isIdentifier(expr) {
		path, sf, ok := resolveField(t, expr)
		if !ok {
			return nil, fmt.Errorf("condition %q references unknown field %q: conditions may only reference fields of the same struct", expr, expr)
		}
		if sf.Type.Kind() != reflect.Bool {
			return nil, fmt.Errorf("condition %q references field %q of type %s, want a bool field", expr, expr, sf.Type)
		}
		return &condSpec{raw: expr, name: expr, path: path}, nil
	}

	for _, op := range []string{"==", "!=", ">=", "<=", ">", "<"} {
		idx := strings.Index(expr, op)
		if idx < 0 {
			continue
		}
		left := strings.TrimSpace(expr[:idx])
		right := strings.TrimSpace(expr[idx+len(op):])
		if !isIdentifier(left) {
			return nil, fmt.Errorf("invalid condition %q: %q is not a field name", expr, left)
		}
		path, sf, ok := resolveField(t, left)
		if !ok {
			return nil, fmt.Errorf("condition %q references unknown field %q: conditions may only reference fields of the same struct", expr, left)
		}
		if err := validateCondLiteral(sf.Type, right); err != nil {
			return nil, fmt.Errorf("condition %q: %w", expr, err)
		}
		return &condSpec{raw: expr, name: left, path: path, op: op, lit: right}, nil
	}

	return nil, fmt.Errorf("invalid condition %q", expr)
}

// validateCondLiteral 校验条件表达式右侧的字面量。
func validateCondLiteral(t reflect.Type, lit string) error {
	switch t.Kind() {
	case reflect.Bool:
		if _, err := parseBoolLiteral(lit); err != nil {
			return err
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if _, err := strconv.ParseInt(lit, 10, 64); err != nil {
			return fmt.Errorf("invalid integer literal %q", lit)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if _, err := strconv.ParseUint(lit, 10, 64); err != nil {
			return fmt.Errorf("invalid unsigned integer literal %q", lit)
		}
	}
	return nil
}

// parseCountSpec 解析计数表达式，并把字段引用绑定到当前结构体上。
func parseCountSpec(t reflect.Type, expr string) (*countSpec, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, errors.New("empty count expression")
	}

	if n, err := strconv.Atoi(expr); err == nil {
		if n < 0 {
			return nil, fmt.Errorf("count expression %q must not be negative", expr)
		}
		return &countSpec{raw: expr, kind: countKindLiteral, value: n}, nil
	}

	if isIdentifier(expr) {
		// 纯字段名：count=Field
		path, _, found := resolveField(t, expr)
		if !found {
			return nil, fmt.Errorf("count expression %q references unknown field %q: count expressions may only reference fields of the same struct", expr, expr)
		}
		return &countSpec{raw: expr, name: expr, path: path, kind: countKindField}, nil
	}

	name, op, value, ok := splitCountExpr(expr)
	if !ok {
		return nil, fmt.Errorf("invalid count expression %q", expr)
	}
	path, _, found := resolveField(t, name)
	if !found {
		return nil, fmt.Errorf("count expression %q references unknown field %q: count expressions may only reference fields of the same struct", expr, name)
	}
	if op == "" {
		return &countSpec{raw: expr, name: name, path: path, kind: countKindField}, nil
	}
	return &countSpec{raw: expr, name: name, path: path, kind: countKindExpr, op: op, value: value}, nil
}

// splitCountExpr 拆解 "Field + 1" 形式的表达式。
func splitCountExpr(expr string) (name string, op string, value int, ok bool) {
	for i := 0; i < len(expr); i++ {
		switch expr[i] {
		case '+', '-', '*', '/':
			name = strings.TrimSpace(expr[:i])
			op = string(expr[i])
			rest := strings.TrimSpace(expr[i+1:])
			if !isIdentifier(name) {
				return "", "", 0, false
			}
			n, err := strconv.Atoi(rest)
			if err != nil || n < 0 {
				return "", "", 0, false
			}
			return name, op, n, true
		}
	}
	return "", "", 0, false
}

// isIdentifier 判断字符串是否是合法的字段名。
func isIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// resolveField 在结构体类型中查找字段，返回索引路径。
//
// 只在当前结构体（含嵌入结构体提升上来的字段）内查找，绝不向外层结构体查找（D6）。
func resolveField(t reflect.Type, name string) ([]int, reflect.StructField, bool) {
	sf, ok := t.FieldByName(name)
	if !ok {
		return nil, reflect.StructField{}, false
	}
	// 提升字段经过指针嵌入结构体时无法安全求值，直接拒绝。
	cur := t
	for i, idx := range sf.Index {
		f := cur.Field(idx)
		if i < len(sf.Index)-1 {
			if f.Type.Kind() == reflect.Ptr {
				return nil, sf, false
			}
			cur = f.Type
		}
	}
	return sf.Index, sf, true
}

// fieldByIndex 按索引路径取出字段值。
func fieldByIndex(v reflect.Value, path []int) (reflect.Value, error) {
	for i, idx := range path {
		if i > 0 && v.Kind() == reflect.Ptr {
			if v.IsNil() {
				return reflect.Value{}, fmt.Errorf("cannot read field through nil pointer")
			}
			v = v.Elem()
		}
		v = v.Field(idx)
	}
	return v, nil
}

// eval 计算条件表达式。
func (c *condSpec) eval(v reflect.Value) (bool, error) {
	fv, err := fieldByIndex(v, c.path)
	if err != nil {
		return false, fmt.Errorf("condition %q: %w", c.raw, err)
	}

	if c.op == "" {
		return fv.Bool(), nil
	}

	switch fv.Kind() {
	case reflect.Bool:
		want, err := parseBoolLiteral(c.lit)
		if err != nil {
			return false, fmt.Errorf("condition %q: %w", c.raw, err)
		}
		switch c.op {
		case "==":
			return fv.Bool() == want, nil
		case "!=":
			return fv.Bool() != want, nil
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		want, err := strconv.ParseInt(c.lit, 10, 64)
		if err != nil {
			return false, fmt.Errorf("condition %q: invalid integer literal %q", c.raw, c.lit)
		}
		return compareInts(int(fv.Int()), c.op, int(want)), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		want, err := strconv.ParseUint(c.lit, 10, 64)
		if err != nil {
			return false, fmt.Errorf("condition %q: invalid unsigned literal %q", c.raw, c.lit)
		}
		return compareUints(uint(fv.Uint()), c.op, uint(want)), nil
	case reflect.String:
		want := strings.Trim(c.lit, `"`)
		switch c.op {
		case "==":
			return fv.String() == want, nil
		case "!=":
			return fv.String() != want, nil
		}
	default:
		return false, fmt.Errorf("condition %q: unsupported field kind %s", c.raw, fv.Kind())
	}

	return false, fmt.Errorf("condition %q: operator %q is not valid for %s", c.raw, c.op, fv.Kind())
}

// eval 计算计数表达式。
func (c *countSpec) eval(v reflect.Value) (int, error) {
	switch c.kind {
	case countKindLiteral:
		return c.value, nil
	case countKindField, countKindExpr:
		fv, err := fieldByIndex(v, c.path)
		if err != nil {
			return 0, fmt.Errorf("count expression %q: %w", c.raw, err)
		}
		base, err := intValue(fv)
		if err != nil {
			return 0, fmt.Errorf("count expression %q: %w", c.raw, err)
		}
		if c.kind == countKindField {
			return base, nil
		}
		switch c.op {
		case "+":
			return base + c.value, nil
		case "-":
			return base - c.value, nil
		case "*":
			return base * c.value, nil
		case "/":
			if c.value == 0 {
				return 0, fmt.Errorf("count expression %q: division by zero", c.raw)
			}
			return base / c.value, nil
		}
	}
	return 0, fmt.Errorf("invalid count expression %q", c.raw)
}

// intValue 取出整数字段的值。
func intValue(fv reflect.Value) (int, error) {
	switch fv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return int(fv.Int()), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u := fv.Uint()
		maxInt := uint64(^uint(0) >> 1)
		if u > maxInt {
			return 0, fmt.Errorf("value %d overflows int", u)
		}
		return int(u), nil
	default:
		return 0, fmt.Errorf("field is not an integer (%s)", fv.Kind())
	}
}

// parseBoolLiteral 解析布尔字面量。
func parseBoolLiteral(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no":
		return false, nil
	}
	return false, fmt.Errorf("invalid boolean literal %q", s)
}

// compareInts 比较两个整数。
func compareInts(a int, op string, b int) bool {
	switch op {
	case "==":
		return a == b
	case "!=":
		return a != b
	case ">":
		return a > b
	case "<":
		return a < b
	case ">=":
		return a >= b
	case "<=":
		return a <= b
	default:
		return false
	}
}

// compareUints 比较两个无符号整数。
func compareUints(a uint, op string, b uint) bool {
	switch op {
	case "==":
		return a == b
	case "!=":
		return a != b
	case ">":
		return a > b
	case "<":
		return a < b
	case ">=":
		return a >= b
	case "<=":
		return a <= b
	default:
		return false
	}
}
