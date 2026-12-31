# Gofa 写作指南：从第一个程序到完整项目

[根 README](../README.md) · [语言参考](Language-Reference.md) · [Go 迁移对照](Go-Migration.md) · [标准库索引](Standard-Library.md) · [诊断手册](Diagnostics.md)

如果你看完 README 还是不知道 Gofa 该怎么下笔，从这一页开始。本文按“先能跑、再会写、最后做项目”的顺序组织，只使用当前编译器已经实现并纳入测试的语法。每个 `gofa runnable` 示例都会在 CI 中实际编译运行并与输出比对。

先记住五条：

1. 一个 `.gofa` 文件写一段程序；有 `fn main()` 的文件可以直接 `gofa run`。
2. 语句通常一行一条，不写分号；代码块用 `{}`，缩进只影响可读性，格式化交给 `gofa fmt`。
3. `let` 声明不可变绑定，`var` 声明可变绑定；需要修改调用方变量时在形参和调用点写 `mut`。
4. 会失败的函数在签名写 `throws`。在这样的函数中，调用失败会自动向上传播，也可以用 `catch` 就地处理。
5. 想查精确语法时看[语言参考](Language-Reference.md)，想查标准库函数时看[标准库索引](Standard-Library.md)，不要从[设计草案](Gofa-Design-v0.1.md)抄还没实现的提案语法。

## 1. 安装并运行第一个程序

需要 Go 1.23 或更新版本。在仓库根目录构建编译器：

```sh
go build -o bin/gofa ./cmd/gofa
./bin/gofa version --json
```

新建 `hello.gofa`：

```gofa runnable
// 单行注释用两个斜杠。
/* 也可以写多行块注释。 */
fn main() {
    println("你好，Gofa！")
}
```

```text runnable-output
你好，Gofa！
```

运行、检查和查看生成的 Go：

```sh
./bin/gofa check hello.gofa
./bin/gofa run hello.gofa
./bin/gofa fmt hello.gofa
./bin/gofa emit hello.gofa
```

- `gofa check` 只做解析、类型检查和生成校验，不执行程序。
- `gofa run` 编译并运行。
- `gofa fmt` 原地格式化（`--check` 只检查是否需要格式化）。
- `gofa emit` 输出生成的 Go，适合对照语法和排查问题。

`println(...)` 是内置输出函数，参数之间自动补空格并换行。需要格式化或写文件时再导入 Go 标准库或 `std/*`。

## 2. 变量、常量、类型与字符串

- `let name = expr`：不可变绑定，默认会从右侧推导类型。
- `var name = expr` 和 `name := expr` 都声明可变局部变量，编译器从右侧推断类型。
- `x, y := 2, x` 先读取原来的 `x`。如果当前块已有可变的 `x`，这行会更新它并新建 `y`。如果只有外层有 `x`，这行会在当前块新建两个变量。
- `let name: T = expr` / `var name: T = expr`：需要明确类型时写类型标注。
- `const name = expr`：顶层常量，只能在文件顶层声明。
- 基本类型：`int`、`i64`、`int8`…`uint64`、`float64`、`float32`、`bool`、`string`、`byte`、`rune`。
- 显式数值转换：`int(x)`、`i8(x)`、`u16(x)`、`f64(x)` 等；不会自动把 `int` 和 `string` 之类混用。
- 字符串插值写 `"你好，${name}"`；原始字符串用反引号 `` `C:\temp` ``，反斜杠不转义。

```gofa runnable
const maxScore = 100

fn main() {
    let name = "Ada"
    var score = 72
    score = score + 8
    let ratio: float64 = 0.75
    let ok: bool = score >= 80
    let raw = `C:\temp\notes`

    println("${name}: ${score}/${maxScore}")
    println("ok=${ok}, ratio=${ratio}")
    println(raw)
}
```

```text runnable-output
Ada: 80/100
ok=true, ratio=0.75
C:\temp\notes
```

注意：

- `let` 不能再赋值。需要改变值时用 `var` 或 `:=` 声明。
- 字符串用双引号或反引号，字符用单引号：`'a'` 是 `rune`。
- 嵌套插值可以直接在 `${...}` 中写字符串和花括号，例如 `"${text.join(["a", "b"], "-")}"`。

## 3. 函数、返回值与修改参数

函数用 `fn` 声明。没有返回值时省略 `->`；有返回值时写 `-> T`；只有单个表达式的函数可以用 `=> expr` 简写。公开给其他包使用的顶层声明加 `pub`，并且必须显式写返回类型。

`mut` 表示这个参数会被函数修改，调用点也要写 `mut`。元组目前只用于函数/方法返回和 `let (a, b) = call()` 解构，不是一等值。

```gofa runnable
fn add(a: int, b: int) -> int => a + b

fn bump(mut value: int) {
    value += 1
}

fn pair(n: int) -> (int, string) {
    return (n, "n=${n}")
}

fn main() {
    var total = 10
    bump(mut total)
    println(add(total, 5))

    let (number, label) = pair(total)
    println("${number}:${label}")
}
```

```text runnable-output
16
11:n=11
```

函数规则：

- 参数和返回值都要写类型：`fn add(a: int, b: int) -> int`。
- 默认参数写在参数类型后：`fn load(path: string, retries: int = 3) -> string`；调用时可省略尾部默认参数，也可用命名实参跳过或重排。默认参数必须位于必填参数之后，`mut` 参数不能带默认值。
- 可失败函数在返回类型后写 `throws`：`fn load(path: string) -> string throws`；无返回值时写 `fn save(path: string) throws`。
- 私有函数在编译器能安全推导时可以省略返回类型；公开函数不行。
- `return` 可以提前返回，也可以省略最后的 `return`（最后一个表达式作为结果，推荐新代码还是写清楚）。

## 4. 条件、循环与区间

- `if 条件 { ... } else { ... }` 的条件不写括号。
- `if` 也可以作为有值表达式：`let label = if score >= 60 { "pass" } else { "fail" }`；有值 `if` 可以写 `else if`。
- 语句级 `if` 同样支持 `else if` 链。
- `for value in list { ... }` 遍历集合；`for n in 1..=4 { ... }` 遍历闭区间，`1..<4` 是左闭右开。
- 需要索引时用 `.enumerated()`：`for (index, value) in values.enumerated()`。
- 条件循环可写 `for cond { ... }`；无限循环用 `for { ... }`，原有 `loop { ... }` 仍有效。
- `break`/`continue` 可用于 `loop` 和 `for` 循环。

```gofa runnable
fn main() {
    let score = 82
    if score >= 60 {
        println("pass")
    } else {
        println("fail")
    }

    let label = if score >= 90 {
        "A"
    } else if score >= 60 {
        "B"
    } else {
        "C"
    }
    println(label)

    var total = 0
    for n in 1..=4 {
        total += n
    }
    println(total)

    let colors = ["red", "green"]
    for (index, color) in colors.enumerated() {
        println("${index}:${color}")
    }

    var countdown = 3
    for {
        if countdown == 0 {
            break
        }
        println(countdown)
        countdown -= 1
    }
}
```

```text runnable-output
pass
B
10
0:red
1:green
3
2
1
```

## 5. List、Map 与集合方法

- 列表类型是 `List<T>`，字面量写 `[1, 2, 3]`。常用方法：`len()`、`push(x)`、`get(i) -> T?`、`filter(fn)`、`map(fn)`、`sortedBy(fn)`、`take(n)`、`clone()`。
- Map 类型是 `Map<K, V>`，字面量写 `{ key: value }`，**不要**在前面再加 `Map<K, V>`；空 Map 必须有类型标注：`var ages: Map<string, int> = {}`。
- 下标读取 Map 返回 `V?`：`ages["Ada"] ?? 0`。写入用 `ages["Cyan"] = 22`。
- 想区分“键不存在”和“键存在但值是零值”，用两变量解构：`let (value, ok) = map.getEntry(key)`。`getEntry` 只能这样解构使用，第一项 `value` 是普通 `V`。
- Map 的键必须是可比较类型（如 `string`、整数、枚举）；List/Map 赋值或传参时是浅共享：复制的是描述符，内部元素仍可能共享；需要独立外层容器时用 `clone()`。
- 回调 Lambda 写 `x => x * 2`、`(a, b) => a + b`，表达式体不支持写代码块。
- 集合回调内可以调用 `throws` 函数或 `throw`；此时集合调用自身变为可失败调用，需要在外层声明 `throws` 或用 `catch` 处理，回调内部自行 `catch` 则不会向外抛错。

```gofa runnable
fn main() {
    var names: List<string> = []
    names.push("Ada")
    names.push("Bob")
    names.push("Cyan")

    let short = names.filter(name => name.len() <= 3)
    println(names.len())
    println(short)
    println(names.get(1) ?? "none")
    println(names.get(9) ?? "none")

    var ages: Map<string, int> = { "Ada": 36, "Bob": 40 }
    ages["Cyan"] = 22
    println(ages["Ada"] ?? 0)

    let (bob, hasBob) = ages.getEntry("Bob")
    println("${bob}:${hasBob}")
    let (nobody, hasNobody) = ages.getEntry("Nobody")
    println("${nobody}:${hasNobody}")
}
```

```text runnable-output
3
[Ada Bob]
Bob
none
36
40:true
0:false
```

`List`/`Map` 没有结构相等比较 `==`，需要自己逐项比较。Map 遍历顺序不保证；需要稳定顺序时先按键排序再输出。

## 6. 结构体、方法与解构

结构体用 `struct` 声明，字段写成 `name: Type`；默认字段私有，其他包要访问时写 `pub name: Type`。构造时写 `Point { x: 1, y: 2 }`。方法写在结构体内，用 `self` 访问接收者；修改字段的方法写 `mut fn`。

```gofa runnable
struct Point {
    x: int
    y: int

    mut fn move(dx: int, dy: int) {
        self.x += dx
        self.y += dy
    }

    fn label() -> string => "(${self.x}, ${self.y})"
}

fn main() {
    var point = Point { x: 1, y: 2 }
    point.move(2, 3)
    println(point.label())

    let { x, y: vertical } = point
    println("${x}:${vertical}")
}
```

```text runnable-output
(3, 5)
3:5
```

结构体按值复制；如果要修改原变量，变量本身要声明为 `var`，修改方法要是 `mut fn`。解构用 `let { 字段, 另一个字段: 新名字, 忽略: _ } = value`。

## 7. 枚举与 `match`

枚举用 `enum` 声明，变体可以带载荷，例如 `Command.Add(title: string)`。`match` 必须穷尽所有枚举变体，否则编译器报告 `gofa.non-exhaustive-match`。把 `match` 用在赋值或 `return` 中时，分支可以直接给出结果，也可以在代码块中先计算，再用最后一个表达式给出结果。用 `return`、`throw`、`break` 或 `continue` 提前退出的分支无需提供值。独立使用时也可以只执行操作。

```gofa runnable
enum Command {
    Add(title: string)
    Done(id: int)
    ListAll
}

fn describe(command: Command) -> string {
    return match command {
        Command.Add(title) => "add ${title}",
        Command.Done(id) => {
            let label = "#${id}"
            "done ${label}"
        }
        Command.ListAll => "list",
    }
}

fn classify(code: int) -> string {
    return match code {
        200 => "ok",
        400 | 404 => "client error",
        n if n >= 500 => "server error",
        _ => "other",
    }
}

fn main() {
    println(describe(Command.Add("docs")))
    println(describe(Command.Done(7)))
    println(describe(Command.ListAll))
    println(classify(200))
    println(classify(404))
    println(classify(503))
    println(classify(302))
}
```

```text runnable-output
add docs
done #7
list
ok
client error
server error
other
```

`match` 还支持字面量、`|` 多个模式、守卫 `if`、`_` 通配、可选的 `nil`/`Some(x)`；新增枚举变体时编译器会提示漏掉的分支。

## 8. 错误处理：`throws`、`catch`、`throw`、`wrap`

函数签名末尾的 `throws` 允许错误向调用方传播。没有声明 `throws` 的函数必须处理错误或显式丢弃。

- `let x = call()`：失败时沿当前 `throws` 函数向上传播，成功拿到结果。
- `call() catch err { ... }`：就地处理错误；`catch` 分支要给出与成功结果兼容的值，或者在里面 `return`/`throw`。
- `discard call()`：忽略成功值，仍然传播错误。例如 `discard validateCoupon(id)` 失败时会退出当前 `throws` 函数，后面的发券逻辑不会执行。
- `call()`：丢弃结果但保留错误传播（当前函数需要 `throws` 或就地捕获）。
- `throw error("消息")`：主动返回错误；`throw wrap(err, "上下文")` 保留底层错误链。

```gofa runnable
import "strconv"

fn parsePositive(text: string) -> int throws {
    let value = strconv.Atoi(text)
    if value <= 0 {
        throw error("must be positive")
    }
    return value
}

fn main() throws {
    let ok = parsePositive("42")
    println("ok=${ok}")

    let fallback = parsePositive("-1") catch err {
        println("caught: ${err}")
        0
    }
    println("fallback=${fallback}")

    let invalid = parsePositive("bad") catch err {
        println("invalid: ${err}")
        0
    }
    println("invalid=${invalid}")
}
```

```text runnable-output
ok=42
caught: must be positive
fallback=0
invalid: strconv.Atoi: parsing "bad": invalid syntax
invalid=0
```

`catch` 是表达式，不是语句块；`catch` 分支必须产生与调用成功结果相同的类型 `T`，外层变量标注不会改变这个要求。例如 `let x: int? = parse() catch err { nil }` 不行，因为 `parse()` 的成功类型是 `int`，`nil` 不是 `int`。如果失败时要得到 `T?`，把逻辑放进辅助函数，在 `catch` 里 `return nil` 结束整个函数；如果只是想在 `for` 循环中跳过坏记录，可以让辅助函数返回 `bool` 表示是否处理成功。错误值可以直接用 `${err}` 插值成字符串，也可以用 `std/errors` 判断错误链。

`void` 调用（成功结果是 `()`）的 `catch` 可以在 `catch` 块里直接写语句；如果调用成功类型是 `T`，却在 `catch` 分支里只写了一个返回 `()` 的调用，就会看到 `cannot use () as T in catch expression`，这时要让分支给出 `T` 类型的值或在分支里 `return`/`throw`。

下面是在辅助函数中把失败变成可选值的写法：

```gofa runnable
import "strconv"

fn parsePositive(text: string) -> int throws {
    let value = strconv.Atoi(text)
    if value <= 0 {
        throw error("must be positive")
    }
    return value
}

fn parseOrNone(text: string) -> int? {
    let value = parsePositive(text) catch err {
        println("skip: ${err}")
        return nil
    }
    return value
}

fn main() {
    println(parseOrNone("42") ?? 0)
    println(parseOrNone("bad") ?? 0)
}
```

```text runnable-output
42
skip: strconv.Atoi: parsing "bad": invalid syntax
0
```

在 `main` 中也要声明 `throws` 或用 `catch` 就地处理。清理时可写 `defer f() catch err { ... }`，也可以用 `defer discard f()` 显式忽略错误。

## 9. 可选值：`T?`、`nil`、`if let`、`?.`、`??`

Gofa 用 `T?` 表示“可能有值，也可能没有值”，这是 Gofa 显式声明的可选类型；Go 的指针/接口等可空值仍保持 Go 类型和 nil 语义。构造缺失值写 `nil`，取出值可以用：

- `if let value = maybe { ... } else { ... }`（`else` 可省略）
- `maybe ?? fallback`（只有左侧是 `nil` 时才计算右侧）
- `maybe?.field` 或 `maybe?.method()`（接收者缺失时跳过访问与求值）
- `match maybe { nil => ..., Some(value) => ... }`

`??` 优先级最低且右结合；和比较运算一起用时加括号：`(value ?? 0) == 1`。

```gofa runnable
struct User {
    name: string
    nickname: string?
}

fn lookup(found: bool) -> User? {
    if found {
        return User { name: "Ada", nickname: nil }
    }
    return nil
}

fn main() {
    let present = lookup(true)
    if let user = present {
        let label = user.nickname ?? user.name
        println(label)
    }

    let missing: int? = nil
    println(missing ?? 7)

    let empty = lookup(false)
    println(empty?.name ?? "none")

    if let user = empty {
        println(user.name)
    } else {
        println("no user")
    }
}
```

```text runnable-output
Ada
7
none
no user
```

Go 返回的指针、接口、切片、映射、通道、函数值保持 Go 类型和 nil 语义，不自动转成 `T?`。`let data = os.ReadFile(path)` 在错误传播后得到 `List<byte>`；需要检查 Go 指针或接口是否为 nil 时写 `if x != nil`。

## 10. 接口与泛型

接口声明一组方法，结构体用显式方法满足接口。泛型类型参数写在函数名或类型名后的 `<T>` 中，约束写 `T: 接口名`；常见类型参数可以省略，由编译器从实参推导。

```gofa runnable
interface Named {
    fn display() -> string
}

struct User {
    name: string

    fn display() -> string => self.name
}

fn labels<T: Named>(items: List<T>) -> List<string> {
    return items.map(item => item.display())
}

fn first<T>(items: List<T>) -> T? {
    if items.len() == 0 {
        return nil
    }
    return items[0]
}

fn main() {
    println(labels([User { name: "Ada" }]))
    println(first([7, 8]) ?? 0)
    println(first<int>([]) ?? 42)
}
```

```text runnable-output
[Ada]
7
42
```

Go 的泛型函数、类型和接口约束也可以直接调用；复杂约束由 Go 工具链最终校验。多方法 Go 接口用显式结构体方法实现，单方法 Go 接口可以直接传函数或 Lambda。

## 11. 模块、导入与测试

新建项目：

```sh
./bin/gofa init --module example.org/demo /tmp/gofa-demo
cd /tmp/gofa-demo
/path/to/gofa test .
```

一个项目由最近的 `go.mod` 确定模块根。目录即包：同一目录下的 `.gofa` 文件属于同一个包，库包文件开头写 `package lib`，共享同一包的顶层声明；主程序目录不需要 `package main`。跨包访问要用 `pub` 暴露声明。

三种导入：

```gofa
import "fmt"                    // Go 标准库或第三方 Go 包
import gofa "lib"               // 项目内 Gofa 包（相对模块根）
import std "text"               // 内嵌标准库
```

默认命名空间取导入路径的最后一段：`import "net/http"` 用 `http.*`，`import std "text"` 用 `text.*`，`import gofa "lib"` 用 `lib.*`。别名可写在路径前，如 `import f "fmt"` 或 `import std t "text"`。原有 `import std "text" as t` 仍有效。`_` 表示只加载包不使用其名称。

测试写在 `*_test.gofa` 中，用 `test "名称" { ... }` 和 `assert`：

```gofa
// main_test.gofa
import "strconv"

test "answer" {
    assert 21 * 2 == 42
    assert throws strconv.Atoi("bad")
}
```

`assert throws` 只调用一次。若转换成功，测试失败。需要检查错误时可追加 `catch err { assert "${err}" != "" }`。

运行 `gofa check --tests .`、`gofa test .` 或 `gofa test -race ./...`。`import gofa "lib"` 的路径规则是相对模块根；如果模块根在上一级目录，要写完整路径如 `import gofa "app/lib"`。Go 依赖整理用 `gofa tidy`，离线打包用 `gofa vendor`，详见[版本对应与本地安装包](Versioning.md)和 [M19 记录](Engineering-M19.md)。

## 12. 完整小程序：把前面内容串起来

下面这个单文件例子使用结构体、枚举、`match`、`List`、`throws`/`catch`、`std/text`，可以直接保存为 `tasks.gofa` 后用 `gofa run tasks.gofa` 运行：

```gofa runnable
import std "text"

enum Status {
    Open
    Done
}

struct Task {
    title: string
    priority: int
    status: Status
}

fn parseTask(raw: string) -> Task throws {
    let parts = text.split(text.trimSpace(raw), "|")
    if parts.len() != 3 {
        throw error("expected title|priority|status")
    }

    let title = text.trimSpace(parts[0])
    if title == "" {
        throw error("empty title")
    }
    let priority = text.parseInt(parts[1])

    let state = text.trimSpace(parts[2])
    var status = Status.Open
    if state == "done" {
        status = Status.Done
    } else {
        if state == "open" {
            status = Status.Open
        } else {
            throw error("unknown status: ${state}")
        }
    }

    return Task { title: title, priority: priority, status: status }
}

fn describe(task: Task) -> string {
    return match task.status {
        Status.Open => "[ ] ${task.title} (${task.priority})",
        Status.Done => "[x] ${task.title} (${task.priority})",
    }
}

fn load(data: string) -> List<Task> throws {
    var tasks: List<Task> = []
    for line in text.splitLines(data) {
        let trimmed = text.trimSpace(line)
        if trimmed != "" {
            let task = parseTask(trimmed)
            tasks.push(task)
        }
    }
    return tasks
}

fn main() {
    let data = "write docs|2|open\nship beta|1|done\n"
    let tasks = load(data) catch err {
        println("load failed: ${err}")
        return
    }
    for task in tasks.sortedBy(task => -task.priority) {
        println(describe(task))
    }
}
```

```text runnable-output
[ ] write docs (2)
[x] ship beta (1)
```

## 13. 常见规则与易错点

| 你想做的事 | 正确写法 | 常见错误 |
|---|---|---|
| 声明变量 | `let x = 1` / `var x = 1` / `x := 1` | 写成 `var x int`，或用 `:=` 重复声明同一块中的单个变量 |
| 修改函数参数 | `fn f(mut x: int)`，调用 `f(mut a)` | 忘了在调用点写 `mut` |
| 函数返回 | `fn f() -> int`，返回值写 `return 1` 或 `=> 1` | 公开函数省略返回类型 |
| 可能失败 | `fn f() -> T throws`，调用 `let x = f()` | 未声明 `throws` 且未处理错误 |
| 忽略结果 | `discard f()` 或 `f()`，两者都检查错误 | 用 `_ = f()` |
| 条件 | `if x > 0 { ... }` | 给条件加括号 `if (x > 0)` |
| 多分支条件 | 有值/语句级 `if` 均可写 `else if` | — |
| 循环 | `for x in xs { ... }`、`for i in 0..<3 { ... }`、`for cond { ... }`、`for { ... }`；各类循环都支持 `break`/`continue` | — |
| Map 字面量 | `var m: Map<string, int> = { "a": 1 }` | 写 `Map<string, int> { "a": 1 }` |
| 取 Map 值 | `m["a"] ?? 0` 或 `let (v, ok) = m.getEntry("a")` | 把 `getEntry` 当普通表达式用 |
| 枚举匹配 | `match` 覆盖所有分支，块末表达式提供结果 | 把带守卫的分支当作兜底 |
| 打印 | `println("hi", x)` | 把 `print`/`println` 当字符串方法 |
| 可选值 | `T?`、`nil`、`if let`、`??`、`?.field`、`?.method()` | 对 Go 指针/接口使用 `?.` 而不是 `== nil` |
| 导入 Gofa 包 | `import gofa "lib"` | 写成本地文件路径 `import gofa "./lib"` |
| 测试 | `test "name" { assert ... }` | 写 Go 的 `func TestX(t *testing.T)` |

其他边界：

- 带代码块的 Lambda、List/Map 字面量模式暂不支持；嵌套模式支持结构体字段、可选 `Some(...)` 和枚举载荷组合。
- 自定义结构体可声明 `operator+`、`operator<` 等运算符方法；运算符方法须显式返回类型，比较运算返回 `bool`，泛型结构体暂不支持。需要高精度小数时导入 `std/decimal`，不要用 `f64` 计算金额。
- 把元组当普通值传递暂不支持；元组用于返回和解构，带 `throws` 的元组可直接解构或 `catch` 提供兜底元组。
- 字符串插值里可以直接嵌套字符串；`??` 优先级最低，比较时加括号。
- `Map` 下标不存在时读取返回 `nil`（`V?`）；如果 `V` 本身是可空值，用 `getEntry` 区分。
- 生成的 Go 是排查性能和运行时问题的依据；用 `gofa emit` 或 `gofa emit --lines` 对照。

## 14. 下一步读什么

- 想查某个语法的准确规则：[语言参考](Language-Reference.md)
- 从 Go 转过来：[Go 迁移对照](Go-Migration.md)
- 查某个标准库函数和失败语义：[标准库索引](Standard-Library.md)
- 看真实项目写法：[examples](../examples)：`tasks.gofa`、`orderreport.gofa`、`inventory`、`api`、`orders`、`issueboard`、`pipeline`
- 遇到报错、想看快速修复或运行时堆栈：[诊断手册](Diagnostics.md)
- 想看设计取舍和未实现提案：[语言设计草案](Gofa-Design-v0.1.md)
