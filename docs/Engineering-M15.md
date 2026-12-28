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
