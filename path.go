package bytes

import "strconv"

// pathTracker 记录当前解码/编码位置的字段路径，用于生成错误信息（D13）。
//
// path 是当前容器的路径（例如 "Inner" 或 "Values"），
// index 是当前元素在容器中的下标（-1 表示不在元素上下文中）。
type pathTracker struct {
	path  string
	index int
}

// containerPath 返回当前容器的路径。
func (p *pathTracker) containerPath() string {
	if p.index >= 0 {
		return p.path + "[" + strconv.Itoa(p.index) + "]"
	}
	return p.path
}

// childPath 返回当前容器下某个字段的路径。
func (p *pathTracker) childPath(name string) string {
	base := p.containerPath()
	if name == "" {
		return base
	}
	if base == "" {
		return name
	}
	return base + "." + name
}
