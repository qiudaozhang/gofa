# M15 基础类型、值语义与推导

[路线图](Roadmap.md) · [架构](Architecture.md) · [上一阶段](Engineering-M14.md)

## 15.1 显式数值类型转换

编译器原有的 `int8`/`int16`/`int32`/`int64`、`uint*`、`uintptr`、`float32`/`float64`、`complex*`、`byte`/`rune` 类型已进入类型表与 Go 代码生成，但调用语法此前只识别 `int`/`bool`/`string`/`bytes`。本阶段让类型表中的数值类型都可作为显式转换调用：

```gofa
let wide = int64(x)
let truncated = uint8(n)       // 变量运行时按 Go 语义截取低位
let port: uint16 = 65535
let bad = uint8(300)           // 编译期拒绝常量越界
```

- [语义检查](../internal/compiler/semantic.go) 与 [调用类型检查](../internal/compiler/typecheck.go) 识别数值转换名字，要求单参数且实参为数值类型；诊断沿用 `cannot convert <实际类型> to <目标类型>`。
- lowering 复用调用计划与 `g.resolve` 的转换目标标识，生成与 Go 一致的显式转换表达式，不引入隐式变量提升或额外的运行时包装。
- 常量越界由最终 Go 校验映射回 Gofa 源码位置并拒绝；变量缩窄按 Go 语义截断低位。该选择记录在路线图决策记录中，若后续需要运行时范围检查将作为独立提案。
- [运行与诊断测试](../internal/compiler/m15_test.go) 覆盖有符号/无符号/字节/rune/浮点转换、变量截断、常量越界和非法实参诊断。

## 15.2 浮点字面量

解析器在 [数字扫描](../internal/compiler/parser.go) 中对明确的小数/指数形式启用 `ScanFloats`，同时保留 `0..<10` 等区间运算符的整数词法：仅当数字后跟 `.digit` 或指数时按浮点扫描，其余仍按整数处理。浮点字面量默认类型为 `float64`，可在上下文中定到 `float32`/`float64`/复数类型；赋给整数类型会得到 `cannot use float64 as int`。

类型检查支持浮点字面量与整数常量混合运算（整数常量按上下文宽化到浮点目标）、一元负号和浮点 `match` 字面量模式；同类型才可进行二元运算。lowering 按字面量的上下文类型生成浮点字面量，不改变 Go 语义。

[浮点与区间测试](../internal/compiler/m15_test.go) 覆盖默认/显式浮点类型、混合常量运算、负浮点、浮点模式匹配、整数区间保持原行为，以及整数目标与非法转换诊断。

## 15.3 定宽类型别名与常量错误码

在保留已有 Go 拼写（`int8`/`uint16`/`float64` 等）的同时，[类型解析](../internal/compiler/type.go) 接受草案中的短别名：`i8`/`i16`/`i32`/`i64`、`u8`/`u16`/`u32`/`u64`、`f32`/`f64`，统一归一化为 Go 目标类型，转换调用同样接受别名（如 `u8(x)`、`f64(x)`）。

常量越界在编译期拒绝，来源为 Go 常量检查的 `overflows` 诊断归类为 `E0103`，保留映射到 Gofa 源码行号列号的位置。测试覆盖别名声明与转换以及越界错误码。
