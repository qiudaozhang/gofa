# M16 表达式、解构与模式匹配

[路线图](Roadmap.md) · [架构](Architecture.md) · [上一阶段](Engineering-M15.md)

## 16.1 有值的 if/else

`if` 现在可以作为表达式出现在 `let`、`return`、参数、插值和分支结果中，必须带 `else`（支持 `else if` 链）：

```gofa
let label = if score >= 60 { "通过" } else { "重试" }
let value = if flag { return 10 } else { 20 }
```

- [解析器](../internal/compiler/parser.go) 在表达式位置解析 `if`，两个分支复用块解析；分支最后一条表达式作为结果表达式。缺少 `else` 报 `expected "else"`，分支以普通语句结束但没有结果时报 `if expression branch must yield a value`。
- [类型检查](../internal/compiler/typecheck.go) 为两个分支建立独立作用域，按期望类型上下文检查字面量；两个正常分支结果必须一致，只有一侧正常结束时取另一侧类型，两侧都终止时结果为 `()`；条件必须是 `bool`。`return`/`throw` 路径参与控制流而不要求产生分支值。
- [lowering](../internal/compiler/data.go) 使用普通 `if` 和临时结果变量生成，不创建闭包；未选分支不会执行，分支内副作用和声明不会泄漏到外层，分支末尾表达式把值写入结果变量。
- 格式化、诊断、补全与 hover 共用既有解析/AST 路径；[测试](../internal/compiler/m16_test.go) 覆盖嵌套 `else if`、类型合并、可选结果上下文、分支局部作用域、`return`/`throw` 分支、未选分支副作用和格式稳定性。

## 16.2 结构体按字段名解构

本阶段选择**按字段名解构**，不按字段位置解构；同一结构体字段重排不会改变旧解构代码的绑定结果。语法为 `let { field, alias: name, ignored: _ } = expr`（`var` 同样可用），可在模式后写类型标注（`: Point`），并从泛型结构体实例替换字段类型：

```gofa
let { x, y: vertical } = point
let { x: _ } = point
let { value } = Box<int> { value: 41 }
```

- [解析器](../internal/compiler/parser.go) 将字段名、绑定名与位置保存在 `statement`，支持 `field: alias` 重命名和 `_` 忽略；语义校验把解构绑定注册为普通局部声明，并按 `let` 初始化表达式结束后才可见的规则处理补全/重命名。
- [类型检查](../internal/compiler/typecheck.go) 要求右侧为结构体类型，检查未知/重复字段、跨包私有字段、类型标注兼容性并记录 `recordDestructurePlan`；泛型字段类型通过绑定替换。
- [lowering](../internal/compiler/data.go) 只求值右侧一次到临时变量，再读取记录的计划字段并声明绑定；全忽略模式保留对右侧的求值。`var` 解构绑定可修改，修改的是副本字段而非原结构体。

[测试](../internal/compiler/m16_test.go) 覆盖字段重排、别名/忽略绑定、泛型字段替换、可变绑定、右侧只求值一次、类型标注及未知字段/重复字段/非结构体/类型不匹配/不可变绑定诊断。
