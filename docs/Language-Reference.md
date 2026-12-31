# Gofa 语言参考（当前实现）

[根 README](../README.md) · [Gofa 写作指南（先读入门）](Tutorial.md) · [语言设计草案](Gofa-Design-v0.1.md) · [标准库索引](Standard-Library.md) · [诊断手册](Diagnostics.md)

本文速查当前编译器实际支持的语法和语义。设计草案中的提案（完整调试器等）在实现前不属于语言承诺；冲突时以代码、测试和根 README 为准。

## 源文件与导入

- 源文件扩展名 `.gofa`，UTF-8 文本；测试文件命名为 `*_test.gofa`。
- 注释支持 `// 单行` 与 `/* 多行 */`；语句按换行/语法边界分隔，不写分号；`println(...)` 为内置输出函数。
- 同一目录下的 `.gofa` 文件属于同一包，跨文件共享顶层声明。库包用 `package name` 声明包名；可执行入口为 `fn main()` 或 `fn main() throws`。
- `pub` 暴露顶层函数、类型、字段和方法；公开函数和方法必须显式声明返回类型。私有函数在非递归且可推导时可省略返回类型。
- 导入形式：
  - `import "fmt"`、`import "github.com/x/y"`：导入 Go 包，支持 `as` 别名与 `_` 空白导入。
  - `import gofa "lib"`：项目内相对 Gofa 包；`import gofa "example.org/lib/util"`：Go 模块图中的 Gofa 源码包，支持 `as` 与 `_`。
  - `import std "text"`：内嵌标准库（保留前缀 `std`，支持 `as`）。
  - 默认命名空间为导入路径最后一段（`std "text"` → `text`，`"net/http"` → `http`，`gofa "lib"` → `lib`）；别名可写在路径前，如 `import f "fmt"`、`import gofa d "domain"`、`import std t "text"`。也可沿用路径后的 `as 别名`，同一条导入只能指定一次别名。`_` 表示只加载。
- 模块根由最近的 `go.mod` 决定，工作区使用 `go.work`。`gofa tidy`/`gofa vendor` 维护仅被 `.gofa` 使用的 Go 依赖。

## 声明

| 形式 | 说明 |
|---|---|
| `fn name(a: T, mut b: U, c: W = expr) -> R throws { ... }` | 函数；`throws` 表示可能失败；`-> ()` 或省略表示无返回值；表达式体可写 `=> expr`；默认参数必须位于必填参数之后 |
| `fn name<T: Constraint>(x: T) -> T` | 泛型函数或方法；约束可以是接口，也可以是 Go 接口约束 |
| `fn name() -> (A, B)` | 元组结果，支持函数/方法返回与 `let (a, b) = call()` 解构；可同时声明 `throws`，此时 `call()` 按元组解构并传播错误 |
| `let x = expr` | 声明不可变绑定 |
| `var x = expr` / `x := expr` | 声明可变局部变量。需要标注类型时用 `var x: T = expr` |
| `a, b := pair()` / `a, b := 1, 2` | 至少引入一个非 `_` 的新名字。当前块已有的可变变量保留原类型，外层同名变量被遮蔽。除 `_` 外左侧名字不能重复 |
| `const name = expr` / `const name: T = expr` | 顶层常量；支持 `pub const` 与常量间引用 |
| `struct Name { field: T ... }` | 记录；字段默认私有，`pub field: T` 公开；方法可写在 struct 体内，也可写在 `impl Name { ... }` 块中（允许拆分多个块） |
| `enum Name { A B(x: T) C(x: T, y: U) }` | 枚举；变体可带载荷；可与 `match` 穷尽检查配合 |
| `interface Name { fn method(a: T) -> R }` | 接口；结构体以显式方法实现 |
| `struct Box<T> { value: T }` | 泛型记录；`Box<T>` 可作类型 |

结构体方法通过 `self` 访问接收者；`mut fn` 允许修改值接收者的字段。接口方法可以在任意结构中显式实现，匹配按签名检查；错误尾项与 `throws` 相互映射。

## 类型

- 基本类型：`int`、`i64`、定宽整数与浮点（`int8`…`uint64`、`float32`、`float64`，及短别名 `i8`/`u8`/`f32`/`f64` 等）、`bool`、`string`、`byte`、`rune`。rune 字面量写作 `'a'`，默认类型 `rune`，可定到数值类型。
- 显式数值转换：`int(x)`、`i8(x)`、`u16(x)`、`f64(x)` 等；变量缩窄遵循 Go 截断/转换语义，常量越界在编译期拒绝。
- 复合类型：`List<T>`、`Map<K, V>`、`T?`（Gofa 可选）、`*T`（Go 指针类型）、函数类型 `fn(T, U) -> R`、通道 `Send<T>`/`Recv<T>`/`channel<T>()`。
- 函数值、顶层函数与 Lambda 可传给单方法 Go 接口；Go 接口约束可作为类型参数约束。
- 值语义：结构体按值复制；列表和 Map 复制描述符（浅共享）；`let` 不可重新赋值，`var` 和 `:=` 声明的变量可修改，`mut` 形参显式标明引用修改意图。

开发版内置函数 `typeAs<T>(value) -> T?` 要求一个静态类型为 `any` 的参数和一个非可选目标类型。遵循 Go 类型断言语义，具体类型须相同，接口目标检查实现关系。失败返回 `nil`，成功时列表和映射仍浅共享。详见[迁移示例](Go-Migration.md)。

开发版结构体公开字段可以在类型后写 `@json("product_id")`，在默认值之前。名称由字母、数字、下划线、连字符或点组成，单个 `-` 表示忽略。重复映射名和在私有字段上标注会报错。公开的 `T?` 字段支持显式映射，nil 编码为 null。见[结构体编解码](Standard-Library.md)。

## 表达式与运算符

- 算术/比较/逻辑：`+ - * / % == != < <= > >= && || !`；`&&`/`||` 短路；字符串 `+` 与 `${expr}` 插值。
- 运算符重载：在结构体或 `impl` 中声明 `fn operator+(other: T) -> T`、`fn operator-() -> T`、`fn operator<(other: T) -> bool` 等方法（`pub` 可供跨包使用）。支持二元 `+ - * / % == != < <= > >=` 和一元 `-`、`!`；一元与二元 `-` 可同时存在。比较运算必须返回 `bool`。至少一侧为声明该运算符的结构体；先查找左操作数的运算符，没有时再查找右操作数（可写 `3 * amount`，其中 `amount` 定义 `operator*(scale: i64)`）。运算符方法须显式返回类型，不能是 `mut`、泛型、泛型结构体方法、带默认参数或 `mut` 参数。`throws` 运算符按普通可失败调用传播错误；捕获带括号的运算写 `(a / b) catch err { ... }`。不能重载 `&&`、`||`、`??`、赋值和下标。
- 基本类型：布尔运算强制求值顺序；函数实参、二元运算、记录字面量、集合字面量按源码从左到右求值一次。
- 区间：`a..<b`（不含上界）与 `a..=b`（含上界）；切片支持 `xs[i..<j]`、`xs[i..]`、`xs[..<j]`、`xs[..]`（适用于 `string` 与 `List<T>`）。
- Gofa 函数和方法可写 `f(b: 2, a: 1)`。位置实参只能在命名实参之前，不能漏传必填参数、重复或使用未知参数名。按源码顺序求值，缺省的默认实参在所有已提供实参之后按参数顺序求值。可变参数写作 `f(target: mut value)`。Go 调用和函数变量仅支持位置实参。
- 默认参数写作 `fn f(a: int, b: int = a + 1)`；默认表达式按调用点求值，可引用接收者 `self` 和前面的参数，不能调用可失败函数或使用 `throw`。`mut` 参数不能带默认值；默认参数不支持泛型函数/方法及接口方法，函数值类型仍按完整参数列表检查。
- `Cfg { host: "new", ..old }` 按书写顺序计算字段，再读取同型基值一次并复制，最后用显式字段覆盖。更新不重新应用默认值，集合底层存储仍可共享。
- 三引号 `"""` 支持多行文本与 `${表达式}` 插值。起始分隔符后立即换行时移除首个换行、结束分隔符独占一行时的末尾换行和公共缩进。支持 CRLF。写 `\"""` 可以嵌入三引号。插值不会自动执行 JSON 转义或 SQL 参数绑定。
- `opt!` 在允许抛错的位置解包，缺值时沿 `throws` 传播带行号的错误。后缀与操作数之间不能留空格。可继续访问字段，例如 `r.URL!.Path`。
- 可选访问：`value?.field`、`value?.method()`、`index ?? fallback`（右侧惰性求值；`??` 优先级最低且右结合，比较时写 `(value ?? 0) == 1`）、`match opt { nil => ... Some(x) => ... }`、`if let x = opt { ... }`。
- 字符串插值 `"文本 ${expr}"` 内可直接写嵌套字符串字面量、原始字符串、花括号与注释；反引号 `\`...\`` 为原始字符串。
- 字符串方法：`len()` / `byteLen()` 返回字节长度，`bytes() -> List<byte>`、`runes() -> List<rune>` 返回拷贝。
- `if cond { ... } else { ... }` 可作有值表达式，两个分支须产生兼容类型；有值和语句级 `if` 都支持连续 `else if`。
- `match subject { pattern => expr, ... }`：支持枚举变体、字面量、`|` 备选、守卫 `if`、`_` 通配、`nil`/`Some(x)`、`Some(x) if cond`；要求穷尽（否则 `gofa.non-exhaustive-match`）。按源代码顺序检查模式和守卫，执行首个匹配的分支。带守卫的分支不计入穷尽性。
- 嵌套模式：`Some(WxErr { errcode: 40001, msg })` 可组合可选值、枚举载荷和结构体字段；`WxErr { errcode: 40001, msg: _ }` 可直接匹配结构体，`errcode` 简写绑定同名字段。字段模式可继续嵌套 `nil`、`Some(...)`、枚举、字面量或绑定；`Enum.Variant(pattern, ...)` 支持载荷内嵌套。记录模式字段须存在且可见，重复字段报错。
- 分支可以是单个表达式、语句或代码块。块分支后可省略逗号。需要结果时，每条正常完成的路径必须产生兼容的值，块的值取自末尾表达式。`return`、`throw` 和循环内的 `break`、`continue` 会转移控制流，无需提供结果。独立使用 `match` 时，分支可以只执行赋值、调用等操作。
- Lambda：`x => x * 2`、`(a, b) => a + b`、`() => expr`（表达式体，参数类型由上下文提供；不支持带块 Lambda）。集合回调内可调用 `throws` 函数或写 `throw`：此时该集合调用本身变为 `throws`，需要位于 `throws` 函数中或使用 `catch`；回调内自己 `catch` 则集合调用不抛错。失败时不产生部分结果。适配到返回 `error` 或 `(T, error)` 的 Go 单方法接口时，Lambda 可调用可失败函数或 `throw`，错误由生成的适配器返回给 Go。
- 列表/Map 字面量：`[1, 2, 3]`、`{ 1: "a" }`；Map 字面量不写 `Map<K, V>` 前缀，由类型标注或上下文确定键值类型；空字面量需要类型上下文。

## 语句与控制流

- `let name = expr`、`let name: T = expr`、`var name = expr`、`name := expr`；支持元组解构（`let (a, b) = pair()`，`_` 忽略）与结构体按字段名解构：
  `let { x, y: py, ignored: _ } = point`。
- `if` / `if let`（支持 `if let x = opt { ... } else if ... else { ... }`）；`for` 区间与集合迭代、`for (index, value) in values.enumerated()`、`for` 通道迭代；`for cond { ... }` 条件循环；`for { ... }` 表示无限循环，兼容 `loop { ... }`。
- `break`、`continue`、`return`；`break`/`continue` 可用于 `loop`、条件 `for` 和集合/区间 `for` 循环；`defer call()` 在函数返回时执行（不可在 defer 中 `return`/`break`/`continue`）；`defer discard call()` 明确丢弃结果与错误。
- `go call()` 启动不返回结果的非 `throws` 调用；`select` 支持通道发送/接收与 `default`。
- `if let x = a && let y = x.next && y.ready { ... }` 从左到右短路。后续条件可引用已绑定的变量，else 分支不可见。可选方法调用在缺失时跳过实参和调用，有值时沿用原有错误传播。普通结果自动包装，可选结果保持一层。无返回值调用可作语句。可变 Gofa 方法、多值结果、raw、defer 和 go 不适用。
- 测试声明：`test "名称" { ... }`，`assert condition` 和 `assert throws call()` 仅在测试中可用。后者兼容旧写法 `expectThrow call()`，要求调用可抛错，只求值一次，在调用成功时失败，可接 `catch err { assert ... }` 检查错误。`assert` 保持短路求值且每个子表达式只执行一次；比较失败显示 `got`/`want`（有序比较显示 `left`/`right`），`&&`、`||`、`!` 组成的复合条件会指出实际失败的分支子句及对应值。

## 错误与可选值

```gofa runnable
fn parse(text: string) -> int throws {
    if text == "bad" {
        throw error("bad input")
    }
    return 42
}

fn main() {
    let first = parse("ok") catch err {
        println("fallback")
        0
    }
    let second = parse("bad") catch err {
        println("caught: ${err}")
        0
    }
    println("${first},${second}")
}
```

```text runnable-output
caught: bad input
42,0
```

- 函数在签名末尾显式声明 `throws`，编译器不会推断这个契约。调用失败时，当前 `throws` 函数立即返回错误，后续表达式不再求值。`throw err` 主动返回错误。
- `expr catch err { ... }` 是表达式：`catch` 分支必须产生与调用成功结果 `T` 兼容的值，或在分支内 `return`/`throw` 退出；外层 `let x: T?` 标注不会让 `catch` 接受 `nil`（需要缺值时在辅助函数内 `return nil`，或让辅助函数返回 `bool` 表示是否成功）。作为独立语句的调用可用空 `catch` 块或直接写处理语句忽略/处理错误。错误值可直接 `${err}` 插值或传给 `std/errors`。
- `discard call()` 与单独写 `call()` 都只忽略成功值。调用失败时，`throws` 函数自动传播错误，普通函数必须用 `catch` 处理，否则报 `gofa.unhandled-error`。该规则也适用于无成功值的调用和多返回值调用。`defer` 的清理调用不能向外传播，需写 `defer call() catch err { ... }` 或 `defer discard call()`。
- `wrap(err, "message")` 保留 Go `%w` 原因链；`raw call()` 保留 Go 多返回值中的有效数据与末位 `error`，配合 `if let`/解构使用。
- `T?` 表示可能缺失的值，禁止嵌套可选。`nil` 表示缺失，零、空串和非 nil 的空集合都表示存在。取出值可用 `if let`、`match` 或 `??`。

`try` 可以作为函数、字段、参数和局部变量名。旧式 `try f()` 不再是错误传播语法，可直接调用 `f()`。

## 泛型与接口

```gofa runnable
pub interface Named {
    fn display() -> string
}

struct User {
    name: string
    pub fn display() -> string => self.name
}

fn labels<T: Named>(items: List<T>) -> List<string> {
    return items.map(item => item.display())
}

fn first<T>(items: List<T>) -> T? {
    if items.len() == 0 { return nil }
    return items[0]
}

fn main() {
    println(labels([User { name: "Ada" }]))
    println(first([7, 8]) ?? 0)
}
```

```text runnable-output
[Ada]
7
```

- 类型实参可显式写 `first<int>([])`，多数情况下从实参推导。
- 本地结构体、枚举、接口、泛型实例与可选类型可作为 Go 泛型实参；Go 接口约束可由本地类型传递，多方法接口通过显式结构体方法实现。

## 集合方法

- `List<T>`：`len()`、`push(x)`、`get(i) -> T?`、`filter(fn)`、`map(fn)`、`sortedBy(fn)`、`take(n)`、`clone()`、`sum()`、`sum(fn)`、`find(fn)`、`any(fn)`、`all(fn)`、`flatMap(fn)`；下标越界 panic，`get` 返回可选值；列表/Map 没有 `==` 结构比较，需逐项比较。
- `string` 上也可调用 `bytes()`/`runes()`/`byteLen()`，与 `std/text` 的文本函数配合。
- `Map<K, V>`：键必须可比较（如 `string`、整数、枚举）；下标读取返回 `V?`；`let (value, ok) = map.getEntry(key)` 区分缺失与有效空值，`value` 的类型是普通 `V`（不是 `V?`；缺失时为零值且 `ok == false`）；`getEntry` 仅支持两变量解构，不能作一等值或单独赋值；`len()`、`remove(key)`、`clone()`；键必须可比较。
- `for` 迭代 Map 的顺序不保证；需要稳定顺序请先排序；集合回调对空集合不调用。
- `map`、`filter`、`sortedBy`、`sum(fn)`、`find`、`any`、`all`、`flatMap` 的回调可以是可失败 Lambda；此时集合调用带 `throws`，失败时直接返回错误，不返回部分结果。
- 详细标准库 API（`text`、`bytes`、`collections`、`io`、`fs`、`path`、`errors`、`time`、`env`、`os`、`json`、`context`、`money`、`decimal`、`sql`、`dynamic`、`row`）见[标准库索引](Standard-Library.md)。

## Go 互操作

开发版调用 Go 可变参数函数或方法时，可将匹配参数切片类型的列表放在最后展开，如 `fmt.Sprintf("%d %s", ...values)`，其中 `values` 为 `List<any>`。展开前只能传固定参数，不能混用单独的可变参数。


- 直接调用 Go 包函数、方法、字段、常量、变量和泛型；可用前置别名或 `as` 避免冲突。Go 命名基础类型（如 `time.Duration`）可通过类型调用显式转换，例如 `time.Duration(seconds) * time.Second`。向 Go `any` 或接口参数传递表达式时，`nil` 可作为分支值，例如 `if ready { value } else { nil }`。
- `mut` 参数对应 Go 指针/引用修改；Go 返回的指针和回调签名确定的引用参数保留底层引用，指针参数可写 `*T`。
- Go 指针、接口、切片、映射、通道和函数值保持 Go 类型和 nil 语义，不自动包装为 `T?`；可用 `== nil`/`!= nil` 检查，`nil` 可赋给 Go 可空类型。空切片、空映射和 nil 仍按 Go 语义区分。Gofa `T?` 只由 Gofa 显式声明。
- 处理 Go 可空值用 `if x != nil`、`== nil` 和 Go 原生的 nil 判断；`if let`、`match`、`??`、`?.field` 只用于 Gofa `T?`。向显式 `T?` 目标转换 Go 可空值时按 nil 决定 `None`/`Some`；把 `T?` 传回兼容 Go 参数时，缺失值还原为 nil，存在的值传递原值。带类型空指针装入 Go 接口时，接口本身有值。
- Go 命名基础类型与底层类型相同的非命名基础类型可以在调用边界自动转换，例如 `time.Duration` 与 `i64`。`int` 可在普通赋值、传参、返回及与 `i64` 的混合算术和比较中提升为 `i64`。两个 `int` 组成的子表达式仍按 `int` 计算。反向转换、其他位宽转换或不同命名类型之间仍需显式转换，`mut` 不做提升。
- Go 调用先解析签名并完成泛型实例化。只有末位类型与内置 `error` 相同（含别名）时才按错误处理。左值数量只作用于直接解构的调用。**注意**，`n, _ := strconv.Atoi(s)` 显式丢弃错误，不触发未处理错误诊断。详见[调用位置与返回值规则](Go-Migration.md#接收-go-返回值)。
- Go 函数、方法或函数值返回 `(A, B, error)` 时，可用 `let (a, b) = call()` 自动传播错误，或加 `catch err { (fallbackA, fallbackB) }` 恢复。用 `a, b, err := call()` 或 `let (a, b, err) = call()` 接收全部结果时，保留最后的 `error` 和失败时的部分数据。显式 `raw` 写法继续有效。`?? throw error(...)` 用于把 Gofa 可选值转换为显式错误。Go 单 `error` 返回在值上下文为 `error`，可用 `if err != nil` 后 `throw err`；在 `discard`/直接语句上下文按 `throws` 检查（`gofa.unhandled-error`）。
- 推断得到的 Go 类型若在生成代码中使用，会自动导入对应 Go 包；Gofa 回调参数可直接声明为 Go 可空类型（也可显式声明 `T?` 由适配层转换），Lambda 按 Go 签名推断。回调的可选返回值在返回 Go 时还原。
- 公开的 Gofa 结构体、枚举、方法和函数生成对应 Go 导出 API；公开可选值表示为 `GofaOption[T]`，提供 `GofaUnwrap`/`GofaMakeOption`/`GofaSome`/`GofaNone` 等辅助。它不是 Go 惯用 API，面向 Go 调用方的接口应优先使用 `(T, bool)` 或 `(T, error)`。
- 多方法 Go 接口需要显式结构体方法；单方法接口可由函数/Lambda 适配；复杂 Go 联合/交叉约束使用类型集满足性检查，Gofa 泛型参数可按类型集共同支持的比较/数值运算使用，约束错误定位到具体实参/类型实参并附所需类型集。

## 项目、测试与工具

| 命令 | 作用 |
|---|---|
| `gofa init [--module path] [目录]` | 创建 `go.mod`、`main.gofa`、`main_test.gofa` |
| `gofa check [--lint] [--tests] [--no-cache] <路径>` | 检查单文件、目录包与 `./...`。`--lint` 启用[可选静态检查](Diagnostics.md#可选静态检查) |
| `gofa fmt [--check] <路径>` | 格式化或只检查差异 |
| `gofa emit [--lines] [--no-cache] <路径>` | 输出目标包生成 Go；`--lines` 附带 `//line` 源映射；多包项目对每个子包目录/文件分别执行 |
| `gofa run [--no-cache] <路径> [-- 参数...]` / `gofa build [--no-cache] [--replace] [-o out] <路径>` | 路径后的 `--` 分隔程序参数。构建默认拒绝覆盖，`--replace` 需显式指定 `-o`，只替换已有 Go 二进制 |
| `gofa test [-run 正则] [-failfast] [-race] [-cover] [--no-cache] <路径...>` | 编译运行 `_test.gofa`。`-run` 匹配原始用例名，`-failfast` 在包内失败后停止启动新用例，两者都绕过结果缓存。直接比较失败显示两侧值。覆盖率按生成的 Go 包统计语句。默认缓存成功结果，`--no-cache` 绕过测试结果缓存；`-cover` 额外输出按 Gofa 源码行汇总的覆盖率，排除测试文件与无源码映射的生成辅助代码 |
| `gofa tidy [--dry-run]` / `gofa vendor [--dry-run]` | 维护 Go 依赖与 vendor（含 Gofa 源码模块） |
| `gofa version [--json]` / `gofa cache clean` | 显示版本或清理函数、二进制和测试结果缓存 |
| `gofa lsp` | 标准输入输出语言服务器 |

诊断位置、快速修复、取消恢复与运行时堆栈映射见[诊断手册](Diagnostics.md)；编辑器集成见 [VS Code 说明](../editors/vscode/README.md)。

## 已实现与尚未实现

已实现范围以根 README 和 M1–M21 工程记录为准。跨进程函数级生成缓存默认按包内函数数量启用，`--no-cache` 可绕过本次命令的持久化缓存，详见[缓存说明](Beta-0.0.14.md)。动态值的隐式转换仍未支持；调试通过 `gofa dap` 与 Delve 后端提供，依赖本机 `dlv`。
