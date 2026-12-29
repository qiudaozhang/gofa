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

## 16.3 可选值模式匹配

`match` 现在可直接匹配可选值，采用显式模式 `nil` 与 `Some(binding)`（绑定可写 `_` 忽略）：

```gofa
let label = match task {
    nil => "未分配",
    Some(t) if t.priority > 3 => "紧急 ${t.title}",
    Some(t) => t.title,
}
```

- [解析器](../internal/compiler/syntax.go) 记录 `nil`/`Some` 模式及位置；`Some` 仅在没有成员访问时作为可选模式，仍保留普通绑定和枚举 `Owner.Variant(...)` 模式。
- [类型检查](../internal/compiler/typecheck.go) 对可选接收者分别跟踪 `nil`/`Some` 覆盖：缺一报告 `gofa.non-exhaustive-match: non-exhaustive match: missing ...`；无守卫重复模式报告 `unreachable pattern`；带守卫不贡献覆盖；`Some` 绑定得到内部元素类型；非可选值上的模式报告类型错误；守卫继续要求 `bool`。
- [lowering](../internal/compiler/enums.go) 对可选匹配只求值一次接收者，用记录的 `ok` 分支和临时结果变量执行首个匹配分支；`Some` 绑定从 `.item` 读取，守卫和分支结果不会重复求值接收者。通配绑定仍保留原可选类型。

[测试](../internal/compiler/m16_test.go) 覆盖可选函数返回值、`Some(_)`、守卫、分支结果、通配绑定与嵌套 `if` 表达式，以及缺分支、重复分支、非可选模式、守卫类型错误。

## 16.4 订单样例评估与延期项

用 M14 的订单样例检查默认参数、命名实参和可失败 Lambda：当前四条业务路径、数据库故障重试和限购分支均可用显式函数签名、结构体默认字段、普通 `throws` 函数和显式 `match` 表达，没有出现需要这些语法才能消除的重复业务代码。因此：

- 默认参数与命名实参暂不进入语法；继续使用显式形参、结构体默认字段和局部变量。
- 可失败 Lambda（Lambda 直接声明 `throws`）暂不加入；服务层错误路径使用命名函数或现有 Go 回调适配。
- 嵌套模式（如 `Some(Box { value })` 或多层枚举载荷模式）暂缓；当前命名结构体解构、`match` 枚举载荷和可选 `nil`/`Some` 模式已覆盖订单样例。缺失分支的编辑器提示仍以 `gofa.non-exhaustive-match` 诊断提供，补全中的缺失分支列表作为后续编辑器增强。

这些延期项在 [路线图](Roadmap.md) 的决策记录中保留复审条件；若后续真实程序出现重复样板或嵌套模式需求，再以最小样例重新评估。
