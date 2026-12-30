# 从 Go 迁移到 Gofa

[根 README](../README.md) · [语言参考](Language-Reference.md) · [标准库索引](Standard-Library.md) · [诊断手册](Diagnostics.md) · [M18 Go 互操作](Engineering-M18.md)

Gofa 以 Go 为编译目标，不需要重写运行时或放弃 Go 工具链、模块和第三方库。迁移时可以把现有 Go 包当作外部依赖继续调用，只把业务代码逐步写成 `.gofa`。本文对照常见 Go 写法与 Gofa 对应写法。

## 语法与语义对照

| 主题 | Go | Gofa |
|---|---|---|
| 变量 | `var x int = 1`、`y := 2` | `var x: int = 1`、`let y = 2`（不可变）、`var y = 2` |
| 函数 | `func add(a, b int) int` | `fn add(a: int, b: int) -> int => a + b`；公开函数写 `pub fn` |
| 参数修改 | 指针或切片引用 | `mut x: int` 在签名和调用点写出修改；`mut value` |
| 错误 | `func f() (int, error)` + `if err != nil` | `fn f() -> int throws` + `f()` / `catch` / `throw` / `wrap` |
| 多返回值与错误 | `v, err := g()` | Go 多用 `let (v, err) = raw g()` 或 `let v = goCall()`；Gofa 函数可用 `-> (A, B)` 与 `let (a, b) = f()` |
| “没有值” | `(T, bool)`、指针、哨兵错误 | Go 可空结果与 Gofa 业务缺值统一用 `T?` + `if let` / `?.` / `??` / `match ... nil, Some(x)` |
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

- 继续使用 `go.mod`：`import "example.org/mod/pkg"` 调用 Go 包，别名 `import "example.org/mod/pkg" as p`。
- Go 的 `(T, error)` 通过 `throws` 映射为 `T`；需要保留有效数据与底层 `error` 时用 `raw call()` 解构。
- Go 单 `error` 返回在 `let e = helper.Err()` 中为 `error?`，用 `if let err = e { throw err }` 抛出存在的错误；`helper.Close()`、`discard` 与直接语句继续按 `throws` 检查，未处理报 `gofa.unhandled-error`。
- Go 返回的可空值自动推断为 `T?`。例如 `http.NewServeMux()` 返回 `*http.ServeMux?`，调用方法前用 `if let` 或 `?? throw` 解包。传回兼容的可空 Go 参数时，编译器自动还原 nil 或原值。
- 从 Go 调用推断出的类型（如 `context.Context`）会在生成代码使用它的成员时自动导入对应包；`gofa test` 的失败位置映射回 `_test.gofa` 源行。
- Go 函数声明可以直接调用。Go 函数变量和函数字段先用 `if let` 或 `??` 解包。向 Go 传递具名函数或方法值时，可空参数声明为 `T?`，例如 `fn handle(w: http.ResponseWriter?, r: *http.Request?)`。Lambda 自动推断可选参数。单方法接口（如 `http.Handler`）也支持这种适配。
- Go 的泛型类型/函数可用于 Gofa 本地类型、枚举、可选类型作为类型实参；`go/types` 在生成后兜底检查。
- 生成 Go 保留公开 API：Go 调用方可以 `import` 生成的 Go 包；跨包可选值经 `GofaUnwrap`/`GofaMakeOption` 转换。
- 详细互操作测试与已知边界见 [M18 记录](Engineering-M18.md) 和 [根 README](../README.md)。

下面的例子只解析地址。`url.Parse` 的错误自动传播，成功返回的指针通过 `?.Host` 读取字段。`split` 将两个成功结果直接转发给调用方。

```gofa runnable
import "net"
import "net/url"

fn split(addr: string) -> (string, string) throws {
    return net.SplitHostPort(addr)
}

fn main() throws {
    let u = url.Parse("https://example.org:8080/path")
    let addr = u?.Host ?? "localhost:80"
    let (host, port) = split(addr)
    println(host, port)
}
```

```text runnable-output
example.org 8080
```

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

把 `try f()` 改为 `f()`，把 `try f() catch err { ... }` 改为 `f() catch err { ... }`。原来的 `discard try f()` 应改成直接调用 `f()`，这样仍会传播错误。

**从 0.0.11-beta 迁移**：逐处检查普通 `discard f()`。现在失败会提前退出 `throws` 函数，在非 `throws` 函数中会产生未处理错误诊断。需要继续执行时写 `f() catch err { println(err) }`，确认可以忽略错误时可显式写 `f() catch err {}`。延迟清理 `defer discard f()` 仍丢弃结果和错误。
