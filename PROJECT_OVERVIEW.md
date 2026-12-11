# deku 架构说明

本文档面向维护者与贡献者，说明 `deku` 的内部架构分层与后续路线图。对外 API、tag 语法、错误模型与迁移说明请直接查阅 [`README.md`](README.md)。

## 内部结构

```text
.
├── internal/
│   ├── tag/tag.go        # deku struct tag 解析与静态合法性校验
│   └── plan/
│       ├── plan.go       # 类型计划（Plan）构建与结构体/字段元数据
│       └── expr.go       # cond= / count= 表达式解析与求值
├── plan.go               # 类型计划缓存（sync.Map）与闭包内核编排
├── encode.go             # 编码闭包内核（位写入、字节序、定长/动态切片、自定义类型）
├── decode.go             # 解码闭包内核（位读取、源抽象、边界与上限校验）
├── marshal.go            # Marshal / MarshalAppend 与 Validate / ValidateFor 入口
├── unmarshal.go          # Unmarshal / UnmarshalBits 入口
├── decoder.go            # 流式 Decoder（Decode / DecodeFrame / Buffered / Offset）
├── encoder.go            # 流式 Encoder（整帧缓冲写出 / Reset）
├── codec.go              # 底层位/字节缓冲与 source 分层实现
├── options.go            # per-call Option（不进计划缓存）
├── errors.go             # FieldError / ConfigError 与哨兵错误
├── limits.go             # 进程级默认上限（v1.1 起 Deprecated）
├── types.go              # ByteOrder / CustomMarshaler / CustomUnmarshaler / ValidateMode
└── doc.go                # 包文档
```

### 1. `internal/tag`：标签解析
- 解析结构体字段（含空白字段 `_ struct{}` 的结构体级 `endian`）上的 `deku:"..."` 标签。
- 在解析阶段拒绝未知 key、非法取值以及字段级 `bits=` 与 `endian=` 同现等静态冲突，统一产出可转为 `*ConfigError` 的错误信息。

### 2. `internal/plan` 与 `plan.go`：类型计划与缓存
- **类型计划**：为每个 `reflect.Type` 一次性编译字段顺序、位宽、字节序继承（字段级 > 结构体级 > 运行时 `WithEndian`）、`cond=`/`count=` 表达式 AST、自定义接口检查以及元素类型递归校验。
- **`sync.Map` 永久缓存**：计划按 `reflect.Type` 缓存在全局 `sync.Map` 中，读路径无锁、零分配；结构体定义错误（`*ConfigError`）在首次建计划或显式调用 `Validate` / `ValidateFor` 时暴露。
- **策略不进计划**：`WithEndian`、`WithMaxElements`、`WithMaxDepth`、`WithMaxFrameBytes`、`WithDisallowTrailing` 等 per-call `Option` 仅在调用期传入执行上下文，不作为缓存 key，避免缓存膨胀。

### 3. 闭包内核与三入口共用
- `encode.go` / `decode.go` 为每个字段生成闭包编解码步骤，热路径避免重复解析 tag 与反射元数据查询。
- 三个解码入口（`Unmarshal`、`Decoder.Decode`、`Decoder.DecodeFrame`）共用同一套解码闭包内核，仅在输入源（`source`）边界语义与末尾无长度声明字段的策略上区分：
  - `Unmarshal` / `UnmarshalBits`：基于内存切片的有界 `source`。
  - `Decoder.Decode`：基于 `*bufio.Reader` 的无界流 `source`，禁止末尾无长度声明的切片或自定义类型，区分新帧起点 EOF 与帧中 EOF。
  - `Decoder.DecodeFrame`：先读外部长度前缀（`FramePrefix`），再构造有界帧体 `source` 交由同一内核解码。
- `Marshal`、`MarshalAppend` 与 `Encoder.Encode` 共用编码闭包内核；`Encoder` 将整帧编码进内部缓冲后一次 `Write`，保证绝不写半帧。

## 路线图

### v1.1
- **推模式流式解码**：`Feed([]byte)` / `ErrNeedMore`，适配事件驱动与非阻塞 I/O。
- **流式 `BitCodec`**：支持跨自定义边界的流式位级编解码扩展。
- **可选指针字段 `*T`**：配合 `cond=` 或显式存在标记支持可选字段。
- **更丰富的表达式**：字段间比较与算术表达式（突破当前仅与字面量比较的限制）。
- **LSB 位序**：在现有 MSB-first 位域之外提供可选 LSB-first 位序。
- 正式标记 `SetLimits` / `GetLimits` / `Limits` / `DefaultLimits` 为 Deprecated（已在文档与注释中提示迁移至 `WithMaxElements` / `WithMaxDepth`）。

### v2
- **`bytes-gen` 代码生成**：在反射+闭包内核成为瓶颈的场景下提供静态代码生成（触发门槛：吞吐或分配敏感的协议热路径，且 tag 语义已在 v1 稳定）。
- **零拷贝 opt-in**：显式开启的切片视图模式（明确生命周期约束，默认仍保持安全拷贝）。
- **跨结构体 `..` 引用**：允许嵌套结构体中的 `cond=`/`count=` 引用父结构体字段。
- **switch / union 变体**：基于判别字段选择不同结构体变体。
