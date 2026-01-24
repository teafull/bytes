# 项目概览

## 项目名称
Bytes - Go 语言二进制流序列化/反序列化库

## 项目描述
这是一个类似 Rust deku 库的 Go 语言实现，用于 TCP/UDP 字节流协议的解析和序列化。通过 struct tag 描述二进制格式，支持位级操作、条件字段、动态数组等高级特性。

## 核心功能

### 1. 基本数据类型支持
- 整数：uint8, uint16, uint32, uint64, int8, int16, int32, int64
- 布尔：bool
- 数组：[N]T
- 切片：[]T
- 结构体：支持嵌套结构体
- 字符串：string（固定长度和 C 字符串）

### 2. 字节序支持
- 大端序 (BigEndian)
- 小端序 (LittleEndian)
- 本机字节序 (NativeEndian)

### 3. 位级操作
- 支持 1-64 位的位字段
- 自动位对齐和填充

### 4. 高级特性
- 条件字段：基于其他字段值决定是否解析/序列化
- 动态数组：支持表达式定义数组长度
- 字段填充：自动填充指定字节数
- 自定义序列化：实现 MarshalBinary/UnmarshalBinary 接口

## 项目结构

```
bytes/
├── bit_reader.go      # 位读取器实现
├── bit_writer.go      # 位写入器实现
├── types.go           # 核心类型定义
├── tags.go            # struct tag 解析
├── marshal.go         # 序列化实现
├── unmarshal.go       # 反序列化实现
├── evaluator.go       # 条件表达式求值
├── example_test.go    # 测试用例
├── examples.go        # 使用示例
├── demo/              # 演示程序
│   └── main.go
├── go.mod             # Go 模块定义
├── README.md          # 项目文档
└── .gitignore         # Git 忽略文件
```

## API 设计

### 核心函数
```go
// 序列化
func Marshal(v interface{}) ([]byte, error)

// 反序列化
func Unmarshal(data []byte, v interface{}) (int, error)
```

### Struct Tag 语法
```
deku:"key1=value1,key2=value2,..."
```

### 支持的 Tag
| Tag | 说明 | 示例 |
|-----|------|------|
| endian | 字节序 | `endian=big` |
| bits | 位宽 | `bits=4` |
| bytes | 字节宽度 | `bytes=8` |
| cond | 条件字段 | `cond=HasFlag` |
| count | 数组长度 | `count=Length` |
| skip | 跳过字段 | `skip=true` |
| pad | 填充字节 | `pad=3` |

## 测试覆盖

### 测试用例
1. **TestBasicMarshalUnmarshal** - 基本序列化/反序列化
2. **TestConditionalField** - 条件字段测试
3. **TestByteArray** - 字节数组测试
4. **TestByteSlice** - 字节切片测试
5. **TestNestedStruct** - 嵌套结构体测试
6. **TestStringField** - 字符串字段测试
7. **TestPadding** - 字段填充测试
8. **TestCustomMarshaler** - 自定义序列化测试

### 测试结果
- ✅ 所有测试通过（8个测试用例）
- ✅ 代码覆盖率：48.0%
- ✅ 演示程序运行正常
- ✅ 无编译错误
- ✅ 基准测试完成（21个基准测试）

### 基准测试性能

测试环境：Apple M2 Pro (arm64), Go 1.21

**序列化性能**：
- 小型数据包（5字节）：560.7 ns/op，~1.78M ops/sec
- 中型数据包（10字节）：1196 ns/op，~836K ops/sec
- 大型数据包（148字节）：2390 ns/op，~418K ops/sec

**反序列化性能**：
- 小型数据包（5字节）：591.7 ns/op，~1.69M ops/sec
- 中型数据包（10字节）：1251 ns/op，~799K ops/sec
- 大型数据包（148字节）：2612 ns/op，~383K ops/sec

**位操作性能**：
- 位写入：20.91 ns/op，~47.8M ops/sec，0分配
- 位读取：15.64 ns/op，~63.9M ops/sec，0分配

**内存分配**：
- 小型数据包：362 B/op，13 allocs/op（序列化）
- 大型数据包：976 B/op，26 allocs/op（序列化）

详细的基准测试报告请查看 [BENCHMARK_REPORT.md](BENCHMARK_REPORT.md)

## 使用示例

### 基本使用
```go
type Packet struct {
    Magic   uint16 `deku:"endian=big"`
    Version uint8  `deku:"bits=4"`
    Type    uint8  `deku:"bits=4"`
    Length  uint16 `deku:"endian=big"`
}

// 序列化
data, _ := bytes.Marshal(packet)

// 反序列化
bytes.Unmarshal(data, &packet)
```

### 条件字段
```go
type Packet struct {
    HasOption bool  `deku:"bits=1"`
    Reserved  uint8 `deku:"bits=7"`
    Option    uint8 `deku:"cond=HasOption"`  // 仅当 HasOption=true 时存在
    Payload   uint16 `deku:"endian=big"`
}
```

### 动态数组
```go
type Packet struct {
    Type   uint8
    Count  uint8
    Values []uint16 `deku:"count=Count,endian=big"`
}
```

## 技术实现

### 1. 位流处理
- 使用 BitStreamReader/BitStreamWriter 处理位级操作
- 自动处理字节边界对齐

### 2. 反射机制
- 使用 reflect 包动态处理结构体字段
- 支持自定义类型的序列化

### 3. 表达式求值
- 实现简单的条件表达式求值器
- 支持比较运算符和算术表达式

## 性能特点

- 使用位级操作，避免不必要的字节拷贝
- 零分配的字节切片操作
- 高效的反射缓存

## 应用场景

1. 网络协议解析
2. 二进制文件格式处理
3. 通信协议实现
4. 数据序列化

## 与 deku 库的对比

| 特性 | deku (Rust) | bytes (Go) |
|------|-------------|------------|
| 位级操作 | ✓ | ✓ |
| 条件字段 | ✓ | ✓ |
| 动态数组 | ✓ | ✓ |
| 自定义序列化 | ✓ | ✓ |
| 字节序支持 | ✓ | ✓ |
| 类型安全 | 编译时 | 运行时 |
| 零拷贝 | ✓ | 部分 |

## 未来改进方向

1. 提高代码覆盖率
2. 优化性能，减少反射开销
3. 支持更多数据类型（浮点数等）
4. 添加更多测试用例
5. 实现更复杂的表达式求值
6. 支持结构体标签继承
7. 添加代码生成工具

## 依赖

- Go 1.21+
- 标准库：reflect, binary, encoding, fmt, io, regexp, strconv, strings

## 许可证

MIT License
