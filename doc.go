// Package deku 提供声明式的 Go 二进制协议编解码能力。
//
// 通过结构体字段上的 `deku:"..."` 标签描述位域（bits）、字节序（endian）、
// 条件字段（cond）、长度/计数驱动（bytes / count）与填充（pad），即可使用
// [Marshal] / [MarshalAppend] / [Unmarshal] / [UnmarshalBits] 进行内存编解码，
// 或使用 [NewEncoder] / [NewDecoder] 进行流式编解码，并在计划期通过
// [Validate] / [ValidateFor] 提前发现配置错误。
//
// 并发与限制：[Marshal]、[MarshalAppend]、[Unmarshal]、[UnmarshalBits]、[Validate]
// 与 [ValidateFor] 并发安全；[Decoder] 与 [Encoder] 为单 goroutine 使用，内部不加锁。
// 顶层只接受 struct 或 *struct；非末尾的切片/字符串必须声明 count= 或 bytes=。
//
// 安装：
//
//	go get github.com/teafull/deku
//
// 可运行示例见 [ExampleMarshal]、[ExampleUnmarshal] 与 [ExampleDecoder]。
package deku
