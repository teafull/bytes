# deku

声明式的 Go 二进制协议编解码库：通过结构体字段上的 `deku:"..."` 标签描述位域、字节序、条件字段、动态长度与填充，支持内存编解码与流式 `io.Reader` / `io.Writer` 编解码，并在计划期提前校验结构体定义。

> **版本状态**：当前为 v1 形态（尚未打 tag）。模块路径与包名已定为 `github.com/teafull/deku`（`package deku`），**打 tag 前需完成 GitHub 仓库改名**（`teafull/bytes` → `teafull/deku`）。

## 安装

```bash
go get github.com/teafull/deku
```

要求 Go 1.21+，零第三方依赖。

## 快速开始

与 [`examples_test.go`](examples_test.go) 中的 `ExampleMarshal` / `ExampleUnmarshal` 一致，可直接通过 `go test -run Example -v` 运行：

```go
package main

import (
	"encoding/hex"
	"fmt"

	"github.com/teafull/deku"
)

type Header struct {
	Magic   uint16 `deku:"endian=big"`
	Version uint8  `deku:"bits=4"`
	Type    uint8  `deku:"bits=4"`
	Length  uint16 `deku:"endian=big"`
}

func main() {
	data, err := deku.Marshal(Header{
		Magic:   0x1234,
		Version: 1,
		Type:    2,
		Length:  16,
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(hex.EncodeToString(data)) // 1234120010

	var h Header
	if _, err := deku.Unmarshal(data, &h); err != nil {
		panic(err)
	}
	fmt.Printf("magic=%#x version=%d type=%d len=%d\n", h.Magic, h.Version, h.Type, h.Length)
}
```

## API

### 入口
| API | 说明 |
|---|---|
| `Marshal(v, opts...) ([]byte, error)` | 序列化为字节切片；`v` 可传结构体或指针 |
| `MarshalAppend(dst, v, opts...) ([]byte, error)` | 追加到 `dst` 末尾，余量足够时零额外分配 |
| `Unmarshal(data, &v, opts...) (n int, err error)` | 反序列化，返回消耗字节数；输入不足必报错 |
| `UnmarshalBits(data, &v, opts...) (bits int, err error)` | 同上，返回消耗位数 |
| `Validate(v) error` | 只校验结构体定义（tag、类型、契约），不编解码 |
| `ValidateFor(v, mode) error` | 按入口校验；`ValidateStream` 用于 `Decoder.Decode` 的结构体 |

### 流式
| API | 说明 |
|---|---|
| `NewDecoder(r, opts...) *Decoder` / `Decode(&v) error` | 从 `io.Reader` 阻塞读取恰好一个值；半包自动等待 |
| `DecodeFrame(&v, FramePrefix) error` | 带外部长度前缀的帧 |
| `Buffered() io.Reader` / `Offset() int64` | 预读字节 / 已消费字节数 |
| `NewEncoder(w, opts...) *Encoder` / `Encode(v) error` / `Reset(w)` | 整帧编码后一次写出，绝不写半帧 |

### 选项
`WithEndian` · `WithMaxElements` · `WithMaxDepth` · `WithMaxFrameBytes` · `WithDisallowTrailing` · `WithBufioSize`

### 错误
`FieldError` · `ConfigError` · `ErrCountMismatch` · `ErrLengthMismatch` · `ErrTrailingBytes` · `ErrTooManyElements` · `ErrTooDeep` · `ErrFrameTooLarge` · `ErrValueOutOfRange` · `ErrSliceNil`

### 其他
`ByteOrder`（`BigEndian` / `LittleEndian` / `NativeEndian`）· `CustomMarshaler` / `CustomUnmarshaler` · `FramePrefix` · `Op`

## Tag 能力

| tag | 作用 | 规则 |
|---|---|---|
| `endian=big\|little\|native` | 整字节字段字节序 | 字段级 > 结构体级（空白字段 `_ struct{} \`deku:"endian=..."\``）> `WithEndian`（默认大端）。**位域不受影响，位域一律 MSB-first**；字段级同时写 `bits=` 与 `endian=` → `ConfigError` |
| `bits=N` | 位域宽度 | 仅整数与 bool；不得超过类型位宽；值放不下 → `ErrValueOutOfRange`。bool 未标 `bits` 按 1 字节 |
| `bytes=N` | 定长字节数 | `[]byte` / 字符串 / `[N]byte`；长度必须精确匹配 |
| `cond=表达式` | 条件字段 | 只引用同一结构体的 bool / 整数字段；`== != > >= < <=` 与字面量比较 |
| `count=表达式` | 切片长度 | 只引用同一结构体的整数字段；`+ - * /` 与字面量；编码时必须与实际元素数一致 |
| `skip=true` | 跳过字段 | 不参与编解码，不占字节 |
| `pad=N` | 填充 N 字节 | |

规则（非 tag）：顶层只接受 struct / `*struct`；非末尾的切片/字符串字段必须声明 `count=` 或 `bytes=`；C 字符串必须以 NUL 结束；不支持的字段类型（含指针、map、chan、func，以及它们的切片/数组元素）在计划期报 `ConfigError`。

> 注：不支持 `default` tag，解析器会返回 `*ConfigError`。

## 错误与诊断

编解码错误统一使用 `*FieldError`（支持 `Unwrap()`），结构体/tag 配置错误在计划期返回 `*ConfigError`：

```go
var fe *deku.FieldError
if errors.As(err, &fe) {
	if fe.Path == "" {
		// 帧级/根级错误（如顶层校验、帧超限、尾部多余字节）
	}
	fmt.Printf("op=%s path=%q byte=%d bit=%d err=%v\n", fe.Op, fe.Path, fe.ByteOffset, fe.BitOffset, fe.Err)
}

var ce *deku.ConfigError
if errors.As(err, &ce) {
	fmt.Printf("type=%s field=%s msg=%s\n", ce.Type, ce.Field, ce.Msg)
}

if errors.Is(err, io.ErrUnexpectedEOF) {
	// 输入在帧中途被截断
}
```

- **帧级/根级错误的 `FieldError.Path` 为空字符串**（`""`）：`<root>` 只出现在 `fe.Error()` 的格式化输出里，调用方应使用 `fe.Path == ""` 判断根级错误，而非与 `"<root>"` 做字符串比较。
- **计划期错误报告字段名、不含元素下标**：`Validate` / `ValidateFor` 以及首次构建类型计划时，尚未读取任何运行时元素，因此 `ConfigError.Field` 仅报告字段名（不含如 `Ptrs[0]` 之类的元素下标）——这是将类型与 tag 错误提前到计划期暴露的代价。

## 流式用法与语义

`NewDecoder` / `NewEncoder` 用于 `io.Reader` / `io.Writer` 上的阻塞拉模式流式编解码（与 `examples_test.go` 中的 `ExampleDecoder` 一致）：

```go
type Frame struct {
	Kind uint8
	Len  uint8
	Body []byte `deku:"count=Len"`
}

var buf bytes.Buffer
enc := deku.NewEncoder(&buf)
_ = enc.Encode(Frame{Kind: 1, Len: 2, Body: []byte{0xaa, 0xbb}})
_ = enc.Encode(Frame{Kind: 2, Len: 1, Body: []byte{0xcc}})

dec := deku.NewDecoder(&buf)
for {
	var f Frame
	err := dec.Decode(&f)
	if err == io.EOF {
		break // 新帧起点遇到 EOF：正常结束
	}
	if err != nil {
		panic(err)
	}
	fmt.Printf("kind=%d body=%x\n", f.Kind, f.Body)
}
```

关键流式语义：
- **半包阻塞等待**：底层 `io.Reader` 返回部分字节时自动继续读取，直到凑齐完整字段或遇到错误。
- **EOF 区分**：新帧起点遇到 EOF 返回裸 `io.EOF`；帧中途遇到 EOF 返回 `*FieldError{Err: io.ErrUnexpectedEOF}`。
- **整帧写出**：`(*Encoder).Encode` 先将整帧编码进内部缓冲，再一次 `Write` 写出，绝不写半帧；`Reset(w)` 可切换底层 writer 并复用缓冲与选项。
- **带长度前缀帧与协议切换**：`DecodeFrame(&v, FramePrefix{...})` 按外部长度前缀（1/2/4/8 字节，可配 `Endian`/`IncludesSelf`/`MaxBody`）读取有界帧体；`Buffered()` 返回预读未消费字节以便协议切换，`Offset()` 返回已消费的流字节数。

### 三入口语义对照

| 入口 | 输入边界 | 末尾无长度声明的切片/自定义类型 | 尾部多余字节 | 截断 EOF |
|---|---|---|---|---|
| `Decoder.Decode` | 无界流 | **报错**（可用 `ValidateFor(v, ValidateStream)` 提前校验） | 留给下一帧 | 新帧起点 → 裸 `io.EOF`；帧中 → `io.ErrUnexpectedEOF` |
| `Decoder.DecodeFrame` | 有界帧体（由 `FramePrefix` 界定） | 允许（读取帧体剩余字节） | 默认忽略；`WithDisallowTrailing()` 报 `ErrTrailingBytes` | 帧中 → `io.ErrUnexpectedEOF` |
| `Unmarshal` / `UnmarshalBits` | 有界字节切片 | 允许（读取输入剩余字节） | 默认忽略（返回消耗量 `n`/`bits`）；`WithDisallowTrailing()` 报 `ErrTrailingBytes` | 永不返回裸 `io.EOF`，一律包 `io.ErrUnexpectedEOF` |

## 限制与并发

- **并发约定**：`Marshal` / `MarshalAppend` / `Unmarshal` / `UnmarshalBits` / `Validate` / `ValidateFor` **并发安全**；`Decoder` / `Encoder` 为**单 goroutine** 使用，内部不加锁。
- **顶层类型**：只接受 `struct` 或 `*struct`（`Marshal(v)` 与 `Marshal(&v)` 输出一致）。
- **切片与字符串**：非末尾的切片/字符串字段必须显式声明 `count=` 或 `bytes=`；C 字符串必须以 NUL（`0x00`）结尾；编码 `nil` 切片返回 `ErrSliceNil`。
- **全局上限（Deprecated）**：`SetLimits` / `GetLimits` / `Limits` / `DefaultLimits` **自 v1.1 起 Deprecated**，仅限进程 `init` 期设置；新代码请使用 per-call 选项 `WithMaxElements` / `WithMaxDepth` / `WithMaxFrameBytes`。

## 基准与覆盖率

> 下表为当前版本在安静状态下的本机实测结果；CI 每次 push 会跑同一组基准，可在其 artifact 中取当次结果。

测量条件：
- 机器：`Apple M2 Pro (arm64)`（10 核，`-cpu` 默认 `GOMAXPROCS=10`）
- Go 版本：`Go 1.27.1`
- 参数：`-benchtime=500ms`（标注"并行"的条目使用 `b.RunParallel`，其余为单核串行基准）
- 库包语句覆盖率：**93.0%**

> 并行条目（`RunParallel`）受调度与机器负载影响，单次波动可达 ±50%，表中取多轮中位数；串行条目波动通常在 ±10% 内。

复现命令：

```bash
go test -cover .
go test -run=NONE -bench=. -benchmem -benchtime=500ms .
```

| 基准项 | 模式 | ns/op | B/op | allocs/op | 说明 |
|---|---|---:|---:|---:|---|
| `BenchmarkTypeInfoCacheHit` | 串行 | 9.296 | 0 | 0 | 类型计划缓存命中（读路径无锁无分配） |
| `BenchmarkTypeInfoCacheMiss` | 串行 | 1167 | 848 | 9 | 首次构建类型计划 |
| `BenchmarkMarshalCached` | 串行 | 70.97 | 64 | 1 | 缓存命中后的 `Marshal` |
| `BenchmarkUnmarshalCached` | 串行 | 80.09 | 8 | 1 | 缓存命中后的 `Unmarshal` |
| `BenchmarkMarshalAppendSmall` | 串行 | 56.24 | 0 | 0 | 复用目标切片（零额外分配） |
| `BenchmarkEncoderSmall` | 串行 | 39.71 | 0 | 0 | 流式 `Encoder.Encode` |
| `BenchmarkDecoderSmall` | 串行 | 55.60 | 0 | 0 | 流式 `Decoder.Decode` |
| `BenchmarkDecoderFrameSmall` | 串行 | 69.53 | 0 | 0 | 流式 `Decoder.DecodeFrame` |
| `BenchmarkMarshalSmall` | 串行 | 84.39 | 72 | 2 | 小型结构体序列化 |
| `BenchmarkMarshalMedium` | 串行 | 125.8 | 80 | 2 | 中型结构体序列化 |
| `BenchmarkMarshalLarge` | 串行 | 587.4 | 320 | 2 | 大型结构体序列化 |
| `BenchmarkMarshalBitField` | 串行 | 108.1 | 80 | 2 | 位域结构体序列化 |
| `BenchmarkMarshalDynamicArray` | 串行 | 167.9 | 96 | 2 | 动态切片序列化 |
| `BenchmarkUnmarshalSmall` | 串行 | 81.43 | 8 | 1 | 小型结构体反序列化 |
| `BenchmarkUnmarshalMedium` | 串行 | 123.2 | 16 | 1 | 中型结构体反序列化 |
| `BenchmarkUnmarshalLarge` | 串行 | 167.1 | 160 | 1 | 大型结构体反序列化 |
| `BenchmarkUnmarshalBitField` | 串行 | 102.0 | 16 | 1 | 位域结构体反序列化 |
| `BenchmarkUnmarshalDynamicArray` | 串行 | 202.0 | 80 | 3 | 动态切片反序列化 |
| `BenchmarkRoundtripSmall` | 串行 | 169.1 | 80 | 3 | 小型结构体往返（Marshal + Unmarshal） |
| `BenchmarkMarshalSmallParallel` | 并行 | 42.55 | 64 | 1 | 多核并发 `Marshal` |
| `BenchmarkUnmarshalSmallParallel` | 并行 | 20.55 | 0 | 0 | 多核并发 `Unmarshal` |
| `BenchmarkMarshalAppendSmallParallel` | 并行 | 14.00 | 0 | 0 | 多核并发 `MarshalAppend` |

## 从 teafull/bytes 迁移

- import 路径改为 `github.com/teafull/deku`，包名 `deku`，不再需要与标准库 `bytes` 区分的别名。
- `NewBitStreamReader(data)` + 手工逐字段读 → `Unmarshal(data, &v)` 或 `NewDecoder(r).Decode(&v)`，格式用 `deku` tag 描述；确实需要裸位运算的场景用标准库 `bytes.Reader` + `encoding/binary`，或给自定义类型实现 `encoding.BinaryMarshaler`/`UnmarshalBinary` 并用 `bytes=N` 限定长度。
- `NewBinaryWriter(bw, LittleEndian)` → `Marshal(v, WithEndian(LittleEndian))` 或 `NewEncoder(w, WithEndian(LittleEndian)).Encode(v)`。
- `ParseFieldTags(field)` → `Validate(v)` / `ValidateFor(v, ValidateStream)`，返回 `*ConfigError`；tag 语法以本文 tag 表为准。
- 行为变化见"破坏性变更"一节：截断必报错、count 双向校验、长度上限、bool 默认 1 字节、非末尾切片必须声明长度、嵌套 cond/count 语义等；`ErrSliceNil` 不变。

## 破坏性变更

> v1 尚未发布，升级前按以下 15 条清单评估即可。

| # | 变更项 | 说明 |
|---:|---|---|
| 1 | module 与包名 | `github.com/teafull/bytes` → `github.com/teafull/deku`，package `bytes` → `deku`（不再需要 import 别名） |
| 2 | 截断输入与 C 字符串 | 截断输入必报错（`io.ErrUnexpectedEOF`），不再补零或静默成功；C 字符串缺 NUL 必报错 |
| 3 | `count=` 与上限校验 | `count=` 与实际元素数双向校验；集合长度与嵌套深度有上限（先校验后分配） |
| 4 | `bits=` 校验 | `bits=` 超过类型位宽、或值放不进位宽 → 报错 |
| 5 | `bytes=N` 精确匹配 | `bytes=N` 定长字段长度必须精确匹配 |
| 6 | 嵌套结构体表达式 | 嵌套结构体内的 `cond=`/`count=` 可用（引用本结构体字段）；跨结构体引用报错 |
| 7 | 自定义类型与顶层传值 | 自定义类型字段必须带 `bytes=N` 或位于结构体末尾；`Marshal(v)` 与 `Marshal(&v)` 输出一致 |
| 8 | `endian=native` | 按运行时字节序判断 |
| 9 | `bool` 默认宽度 | `bool` 未标 `bits` 按 1 字节（原来按 1 位） |
| 10 | 非末尾切片/字符串 | 非末尾的切片/字符串字段必须显式声明 `count=`/`bytes=` |
| 11 | `bits` 与 `endian` 互斥 | 字段级 `bits` 与 `endian` 同现 → `ConfigError` |
| 12 | 不支持的字段类型 | 不支持的字段类型在计划期报 `ConfigError` |
| 13 | 错误类型化 | 统一为 `*FieldError` / `*ConfigError` + 哨兵错误 |
| 14 | 移除 `default` tag | `default` tag 不再支持 |
| 15 | `Unmarshal` 返回值 | `Unmarshal` 返回的 `n` 按字节向上取整（位精确值用 `UnmarshalBits`） |

**新增能力**：流式 `Decoder` / `Encoder` / `DecodeFrame`、per-call `Option`、`MarshalAppend`、`Validate` / `ValidateFor`、`UnmarshalBits`、`float32` / `float64`、结构体级 `endian`、哨兵错误。

## 架构与路线图

内部实现分层与 v1.1 / v2 路线图见 [`PROJECT_OVERVIEW.md`](PROJECT_OVERVIEW.md)。

## 许可证

MIT License
