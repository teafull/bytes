package deku

import (
	"reflect"

	"github.com/teafull/deku/internal/tag"
)

// tagKey 是 deku 标签在 reflect.StructTag 里的键。
const tagKey = tag.Key

// ParseFieldTags 解析字段标签。
//
// Deprecated: 内部已不用，待公开面终稿清单处置，计划 v1.1/④ 移除。
// 该函数会忽略解析错误，仅为兼容旧代码保留。
// 库内部使用严格解析（internal/tag），非法标签会在解析阶段返回错误。
func ParseFieldTags(field reflect.StructField) FieldOptions {
	options, _ := tag.Parse(field, false)
	return fieldOptions(options)
}
