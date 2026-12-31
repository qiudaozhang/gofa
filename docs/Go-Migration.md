# 从 Go 迁移到 Gofa

[根 README](../README.md) · [语言参考](Language-Reference.md) · [标准库索引](Standard-Library.md) · [诊断手册](Diagnostics.md) · [M18 Go 互操作](Engineering-M18.md)

Gofa 以 Go 为编译目标，不需要重写运行时或放弃 Go 工具链、模块和第三方库。迁移时可以把现有 Go 包当作外部依赖继续调用，只把业务代码逐步写成 `.gofa`。本文对照常见 Go 写法与 Gofa 对应写法。

## 语法与语义对照

| 主题 | Go | Gofa |
|---|---|---|
| 变量 | `var x int = 1`、`y := 2` | `var x: int = 1`、`let y = 2`（不可变）、`var y = 2` 或 `y := 2`（可变） |
| 函数 | `func add(a, b int) int` | `fn add(a: int, b: int) -> int => a + b`；公开函数写 `pub fn` |
| 参数修改 | 指针或切片引用 | `mut x: int` 在签名和调用点写出修改；`mut value` |
| 错误 | `func f() (int, error)` + `if err != nil` | `fn f() -> int throws` + `f()` / `catch` / `throw` / `wrap` |
| 多返回值与错误 | `v, err := g()` | 用 `v, err := g()` 保留 Go 错误，或用 `v := g()` 按 Gofa 规则处理错误；Gofa 函数可用 `-> (A, B)` 与 `let (a, b) = f()` |
| “没有值” | `(T, bool)`、指针、哨兵错误 | Go 可空值保持 Go nil 语义；Gofa 业务缺值用显式 `T?` + `if let` / `?.` / `??` / `match ... nil, Some(x)` |
| 结构体 | `type T struct { ... }` + 方法接收者 | `struct T { field: T }` + 结构体内 `fn method() -> R`（`self`） |
| 枚举/状态 | `const` + `switch` | `enum` + `match`，穷尽检查缺失分支（`gofa.non-exhaustive-match`）；常量可写顶层 `const MAX = ...` |
| 接口 | 隐式实现 | 显式方法集满足接口；多方法约束用 `struct` 方法实现 |
| 泛型 | `func F[T any](v T) T` | `fn F<T>(v: T) -> T`；可作为 Go 泛型实参 |
| 集合 | `[]T`、`map[K]V` | `List<T>`、`Map<K, V>`（浅共享，下标读取返回 `V?`） |
| 循环 | `for i := range 3` / `for _, v := range xs` | `for i in 0..<3` / `for v in xs` / `for (i, v) in xs.enumerated()` |
| 并发 | `go f(); ch <- v; <-ch; select {}` | `go f()`、`channel<T>()`、`<-ch`、`select { case ... => ... }` |
| 延迟清理 | `defer f()` | `defer f()`（不能在其中 `return`/`break`/`continue`） |
| 测试 | `func TestX(t *testing.T)` | `_test.gofa` 中 `test "名称" { assert ... }` |
| 日志/输出 | `fmt.Println` | `println(...)`；需要格式化时调用 Go `fmt` 或标准库 |

## 短声明与关键词的用途

```gofa runnable
import "strconv"

fn main() {
    n := 1
    n, previous := 2, n
    value, err := strconv.Atoi("42")
    if err == nil { println(previous, n, value) }
}
```

```text runnable-output
1 2 42
```

同一块中的 `n` 复用已有变量，`previous` 取得更新前的值。仅更新已有变量时用 `=`。同一块的 `let` 绑定不能被短声明覆盖。`_` 忽略结果，不算新变量。通道接收支持 `v := <-ch`、`v, ok := <-ch` 和 `select` 内的 `case v := <-ch => { ... }`。条件和循环沿用 Gofa 的 `if let` 和 `for ... in` 语法。

| 写法 | 解决的问题 |
|---|---|
| `let`、`mut` | 区分局部绑定能否重新赋值和函数能否修改调用方变量。调用点的 `mut` 让修改可见 |
| `fn`、`pub`、`impl`、`self` | 标出函数、公开范围和方法所属类型。公开性由声明决定，方法通过 `self` 访问接收者 |
| `throws`、`throw`、`catch` | 在签名中标明失败可能，在产生错误处抛出，在能恢复的地方处理。允许失败的函数可自动向上传播错误 |
| `raw`、`discard` | 前者保留 Go 的原始多返回值，适合同时检查部分结果和错误。后者显式放弃成功值，普通调用仍须处理错误 |
| `enum`、`match`、`if let` | 用带数据的变体表示业务状态，检查分支是否齐全，或仅在可选值存在时解包 |
| `gofa`、`std`、`as` | 区分 Gofa 源码、内嵌标准库和普通 Go 导入，并允许重命名以避免冲突 |
| `for ... in`、`for {}` | 用 `in` 标出迭代对象。无限循环写 `for { ... }`，兼容原来的 `loop { ... }` |
| `operator` | 让金额等结构体显式定义加减、比较等运算，调用处可以使用算术符号 |
| `test`、`assert`、`assert throws` | 让工具链直接识别测试、报告失败表达式的值，并检查预期的失败路径 |

运行 `gofa check --tests --lint ./...` 查看[可选诊断](Diagnostics.md#可选静态检查)。编辑器可逐处将 `loop` 改为 `for`、`import "fmt" as f` 改为 `import f "fmt"`、`expectThrow f()` 改为 `assert throws f()`，也可去掉普通调用前的 `discard`。这些旧写法至少保留两个完整 Beta 发布周期，详见[迁移窗口](Roadmap.md)。`raw` 长期保留。

清理失败需要记录时写 `defer file.Close() catch err { println(err) }`。只有明确接受清理失败时才用 `defer discard file.Close()`，快速修复不会删除其中的 `discard`。

## 接收 Go 返回值

**先看实例化后的 Go 签名，再看当前调用的左值数量。** 只有末位类型与 Go 内置 `error` 相同（包括类型别名）时，才使用错误处理规则。末位为 `bool`、具体错误类型或另行定义的接口，即使实现了 `Error() string`，也按普通返回值处理。变量名是否叫 `err` 不影响判断。

推荐在需要传播错误时只接收成功值，在调用点恢复时使用 `catch`。如果失败时也要读取部分结果，推荐写 `raw` 并检查错误。完整解构且省略 `raw` 是兼容 Go 的简写。审查时要留意，给 `n := f()` 增加第二个接收位置会停止自动传播 `(T, error)` 中的错误。

以返回 `(string, string, error)` 的 `net.SplitHostPort` 为例。

| 写法 | 失败时的行为 |
|---|---|
| `host, port := net.SplitHostPort(addr)` | 自动向外传播，所在函数需要声明 `throws` |
| `host, port := net.SplitHostPort(addr) catch err { ("localhost", "80") }` | 使用恢复值，`catch` 只提供成功结果 |
| `host, port, err := net.SplitHostPort(addr)` | 保留所有结果，`err` 为 `error`，由调用方检查 `err != nil` |
| `let (host, port, err) = raw net.SplitHostPort(addr)` | 与接收全部结果相同，显式要求末位为 Go 错误 |

> **警告**：`n, _ := strconv.Atoi(s)` 在业务和测试代码中都合法。这里的 `_` 占用了错误槽，编译器不会再传播错误，也不会报告 `gofa.unhandled-error`。这可能把解析失败当成合法的零值。只有确认可安全忽略时才这样写。普通 `discard f()` 只忽略成功值，仍要求处理错误。

### 不同调用位置的行为

| 位置 | 规则 |
|---|---|
| Go 函数、方法、函数值、绑定方法值 | 按解析出的同一套 Go 签名规则处理。泛型调用先推断或代入类型实参 |
| 普通 `(A, B)` | 在声明中必须接收两个值。写 `a, _ := f()` 只忽略普通数据 |
| 单个 `error` | 值上下文得到 `error`，可用 `!= nil` 检查。单独调用、`discard` 或带 `catch` 时按可失败调用处理 |
| `outer(inner())` | 外层左值数量不会传给内层。内层可失败调用仍需传播或就地恢复 |
| `catch` | 错误由处理块接收，左侧只能绑定成功值。不能再用 `raw` 同时接收错误 |
| `defer` | 清理失败不能向外传播。推荐 `defer file.Close() catch err { println(err) }`，处理块无需补成功值。仅在明确接受丢失错误时用 `defer discard file.Close()` |
| `go` | 只接受无返回值且不会抛错的调用。需要异步执行可失败操作时，在无返回值的包装函数内处理错误 |
| Gofa `throws` | 不能靠多写一个左值来接收错误。使用传播或 `catch` |

## 示例：错误处理与可选值

Go 写法：

```go
func parse(text string) (int, error) {
    n, err := strconv.Atoi(text)
    if err != nil {
        return 0, fmt.Errorf("parse %q: %w", text, err)
    }
    return n, nil
}
```

Gofa 写法（可运行）：

```gofa runnable
import "strconv"

fn parse(text: string) -> int throws {
    let n = strconv.Atoi(text)
    return n
}

fn lookup(found: bool) -> string? {
    if found { return "value" }
    return nil
}

fn main() {
    let number = parse("42") catch err {
        println("retry")
        0
    }
    println(number)
    let label = lookup(true) ?? "missing"
    let empty = lookup(false)
    println(label, empty ?? "none")
}
```

```text runnable-output
42
value none
```

要点：

- `throws` 函数默认传播错误，错误不会静默丢弃；未处理得到 `gofa.unhandled-error`。`expr catch err { ... }` 的 catch 分支需产生与成功结果兼容的值，或 `return`/`throw` 退出。
- 字符串支持 `.bytes()`/`.runes()`/`.byteLen()` 与开放切片 `s[i..]`/`s[..]`；rune 字面量写作 `'a'`；插值内可直接嵌套字符串字面量。
- 清理调用可写 `defer discard f()` 显式丢弃结果与错误，或 `defer f() catch err {}` 处理错误。
- `wrap(err, "parse")` 使用 `%w` 语义，保留 Go 错误链。
- 可选值不是指针：整数/字符串零值仍是有效值，`nil` 与零值可区分。

## 示例：结构体、方法、枚举与匹配

Go 常用 `struct + 方法 + switch` 表达状态；Gofa 把状态写成枚举并让 `match` 检查穷尽：

```gofa runnable
enum JobState {
    Queued
    Running(worker: string)
    Failed(reason: string)
}

struct Job {
    id: int
    state: JobState
    fn summary() -> string {
        return match self.state {
            JobState.Queued => "job ${self.id}: queued",
            JobState.Running(worker) => "job ${self.id}: ${worker}",
            JobState.Failed(reason) => "job ${self.id}: failed (${reason})",
        }
    }
}

fn main() {
    let job = Job { id: 7, state: JobState.Running("w1") }
    println(job.summary())
    let next: JobState = JobState.Queued
    println(match next { JobState.Queued => "next queued", _ => "other" })
}
```

```text runnable-output
job 7: w1
next queued
```

## 与现有 Go 代码互操作

- 继续使用 `go.mod`：`import "example.org/mod/pkg"` 调用 Go 包，前置别名写成 `import p "example.org/mod/pkg"`。同样支持 `import gofa d "domain"` 和 `import std t "text"`。后置 `as p` 仍有效。
- Go 多返回值的末位为内置 `error` 或其类型别名时，按左侧接收数量选择处理方式。具体规则见[接收 Go 返回值](#接收-go-返回值)。
- Go 单 `error` 返回在 `let e = helper.Err()` 中为 `error`，用 `if e != nil { throw e }` 检查；`helper.Close()`、`discard` 与直接语句继续按 `throws` 检查，未处理报 `gofa.unhandled-error`。
- Go 返回的可空值保持 Go 类型，例如 `http.NewServeMux()` 返回 `*http.ServeMux`，用 `if mux != nil` 检查；`T?` 只在显式声明时使用，此时 nil 转为 `None`、非空转为 `Some`。
- 从 Go 调用推断出的类型（如 `context.Context`）会在生成代码使用它的成员时自动导入对应包；`gofa test` 的失败位置映射回 `_test.gofa` 源行。
- Go 函数声明可以直接调用。Go 函数变量和函数字段保留原类型，可先判断 `!= nil`。向 Go 传递具名函数或方法值时，参数可直接使用 Go 可空类型，例如 `fn handle(w: http.ResponseWriter, r: *http.Request)`；也支持显式 `T?` 适配。Lambda 按 Go 签名推断。单方法接口（如 `http.Handler`）也支持这种适配。
- Go 的泛型类型/函数可用于 Gofa 本地类型、枚举、可选类型作为类型实参；`go/types` 在生成后兜底检查。
- 生成 Go 保留公开 API：Go 调用方可以 `import` 生成的 Go 包；公开可选值使用导出的 `GofaOption[T]` 与 `GofaUnwrap`/`GofaMakeOption`/`GofaSome`/`GofaNone`。第三方 Go 库不理解其业务含义，面向 Go 的 API 建议优先返回 `(T, bool)` 或 `(T, error)`。
- 详细互操作测试与已知边界见 [M18 记录](Engineering-M18.md) 和 [根 README](../README.md)。

下面的例子只解析地址。`url.Parse` 的错误自动传播，成功返回的指针保持 Go 类型并用 `== nil` 检查，`Host` 直接读取。`split` 将两个成功结果直接转发给调用方。

```gofa runnable
import "net"
import "net/url"

fn split(addr: string) -> (string, string) throws {
    return net.SplitHostPort(addr)
}

fn main() throws {
    let u = url.Parse("https://example.org:8080/path")
    if u == nil {
        throw error("missing URL")
    }
    var addr = u.Host
    if addr == "" {
        addr = "localhost:80"
    }
    let (host, port) = split(addr)
    println(host, port)
}
```

```text runnable-output
example.org 8080
```

### Go 调用方使用 `GofaOption[T]`

公开 Gofa API 中的 `T?` 会生成导出的 `GofaOption[T]`。Go 调用方可以直接命名、构造和解包；面向 Go 的 API 仍建议优先使用 `(T, bool)` 或 `(T, error)`，因为第三方 Go 库不理解 `GofaOption` 的业务含义。

```gofa
pub fn maybeTotal(ok: bool) -> int? {
    if ok {
        return 42
    }
    return nil
}
```

生成后的 Go 包可以这样使用：

```go
var total library.GofaOption[int] = library.MaybeTotal(true)
if value, ok := total.GofaUnwrap(); ok {
    fmt.Println(value)
}
empty := library.GofaNone[int]()
_ = empty.IsNone()
built := library.GofaSome(7)
_ = built.OrZero()
```

`GofaOption[T]` 还提供 `GofaMakeOption(value, ok)`、`IsSome`、`IsNone`、`OrZero`，以及 `MarshalJSON`/`UnmarshalJSON`（用于公开可选字段的 JSON 映射）。

## 迁移步骤建议

1. 用 `gofa check` 检查现有包能否直接作为 Go 依赖被引入；不要先重写第三方库。
2. 从纯数据模型与业务函数开始，把 `(T, error)` 改成 `throws`、把哨兵/布尔结果改成枚举或 `T?`。
3. 为迁移后的函数补 `test` 用例；`gofa test -race` 与 Go 端测试可并行。
4. 多包时用 `gofa tidy`/`gofa vendor` 维护仅被 Gofa 引入的 Go 依赖；确认离线构建。
5. 对比行为与生成 Go（`gofa emit`），记录差异；如有破坏性语义变化，提供旧/新示例与回退版本。

## 常见差异与边界

- `throws` 函数自动传播错误，`discard` 仅忽略成功值。
- 不支持带块 Lambda 及动态值的隐式类型转换；集合回调中的可失败 Lambda、嵌套模式、默认参数、命名实参、结构体通用运算符重载和 `std/decimal` 任意精度小数已支持。
- 方法声明必须写在结构体或接口块内；转发、指针/值接收者等细节由编译器生成并交给 Go 校验。
- 可通过 `gofa dap` 使用 Delve 后端调试 `.gofa`（断点、单步、调用栈、变量），运行时 panic 堆栈也会定位到 `.gofa` 源文件与行号；要求本机安装 `dlv`，见[诊断手册](Diagnostics.md#dap-调试)。
- 构建缓存、工作区/vendor 布局和跨模块 Gofa 导入规则见 [M19 记录](Engineering-M19.md)；标准库 API 与失败语义见[标准库索引](Standard-Library.md)。

## 开发版 · 从 Go 的 any 提取值

当 Go 已将请求体解成 `map[string]any` 时，直接读取动态值即可。下面的程序模拟默认 JSON 解码得到的 `[]any`、`map[string]any` 和 `float64`。

```gofa runnable
fn quantity(raw: any) -> f64 throws {
    let items = typeAs<List<any>>(raw) ?? throw error("items must be an array")
    let first = items.get(0) ?? throw error("items is empty")
    let row = typeAs<Map<string, any>>(first) ?? throw error("expected object")
    let value = row["quantity"] ?? throw error("missing quantity")
    return typeAs<f64>(value) ?? throw error("expected number")
}

fn main() throws {
    let row: Map<string, any> = {"quantity": 2.5}
    let items: List<any> = [row]
    println(quantity(items))
}
```

```text runnable-output
2.5
```

`typeAs<T>(raw)` 返回 `T?`，与 Go 的 `value, ok := raw.(T)` 对应。类型不匹配和空接口返回缺值。接口中持有的带类型 nil 指针在提取为指针时得到缺值。它不会把字符串解析为数字，也不会把 `float64` 截成 `int`。使用 `UseNumber` 的 Go 解码器应先按实际类型提取 `json.Number`。对未解码的文本，优先使用 [std/json](Standard-Library.md#stdjson)。

### 迁移旧版错误语法

`try` 可用作普通标识符，例如 `try := 1` 或 `fn try() -> int => 1`。把 `try f()` 改为 `f()`，把 `try f() catch err { ... }` 改为 `f() catch err { ... }`。原来的 `discard try f()` 应改成直接调用 `f()`，这样仍会传播错误。

**从 0.0.11-beta 迁移**：逐处检查普通 `discard f()`。现在失败会提前退出 `throws` 函数，在非 `throws` 函数中会产生未处理错误诊断。需要继续执行时写 `f() catch err { println(err) }`，确认可以忽略错误时可显式写 `f() catch err {}`。延迟清理 `defer discard f()` 仍丢弃结果和错误。
