package bytes

import (
	"reflect"

	"github.com/teafull/bytes/internal/tag"
)

// tagKey 是 deku 标签在 reflect.StructTag 里的键。
const tagKey = tag.Key

// ParseFieldTags 解析字段标签。
//
// Deprecated: 该函数会忽略解析错误，仅为兼容旧代码保留。
// 库内部使用严格解析（internal/tag），非法标签会在解析阶段返回错误。
func ParseFieldTags(field reflect.StructField) FieldOptions {
	options, _ := tag.Parse(field, false)
	return fieldOptions(options)
}
