# Gofa 入门教程

[根 README](../README.md) · [语言参考](Language-Reference.md) · [标准库索引](Standard-Library.md) · [诊断手册](Diagnostics.md) · [Go 迁移对照](Go-Migration.md)

本教程只使用已经实现并纳入测试的语法。目标语法提案与尚未实现的能力见[语言设计草案](Gofa-Design-v0.1.md)；当前边界以[根 README](../README.md)为准。

## 1. 安装与第一个程序

需要 Go 1.23 或更新版本。SQLite 示例需要 Go 1.26 或更新版本。在仓库根目录构建编译器：

```sh
go build -o bin/gofa ./cmd/gofa
./bin/gofa version --json
```

保存为 `hello.gofa`：

```gofa runnable
fn main() {
    println("你好，Gofa！")
}
```

```text runnable-output
你好，Gofa！
```

运行与检查：

```sh
./bin/gofa check hello.gofa
./bin/gofa run hello.gofa
./bin/gofa emit hello.gofa        # 查看生成的 Go
```

需要排查运行时堆栈时，使用 `gofa emit --lines` 查看带 `//line` 映射的生成 Go，详见[诊断手册](Diagnostics.md#运行时故障定位)。

## 2. 变量、函数与类型

- `let` 声明不可变绑定，`var` 声明可变绑定；`mut` 形参把调用方引用的修改写在签名里。
- 公开函数（`pub fn`）必须写返回类型；私有函数在安全时可由返回表达式推导。
- 类型包括 `int`、`i64`、`int8`/`i8` 等定宽数值、`float64`/`f64`、`bool`、`string`、`byte`、`rune`、`List<T>`、`Map<K, V>`、`T?`、结构体、接口、枚举、函数类型与通道。
- 字符串插值使用 `${表达式}`。

```gofa runnable
fn double(n: int) -> int => n * 2

fn add(mut total: int, value: int) {
    total += value
}

fn main() {
    var total = 1
    add(mut total, double(20))
    let name = "Gofa"
    println("${name}: ${total}")
}
```

```text runnable-output
Gofa: 41
```

## 3. 错误处理：`throws`、`try`、`catch`、`throw`、`wrap`

会失败的操作在签名中写 `throws`。调用 `throws` 函数时，必须用 `try` 向上传播、用 `try ... catch` 就地恢复、用 `discard` 明确忽略，或捕获到错误变量后重新 `throw`。遗漏处理会得到 `gofa.unhandled-error` 诊断。

```gofa runnable
import "strconv"

fn parsePositive(text: string) -> int throws {
    let value = try strconv.Atoi(text)
    if value <= 0 {
        throw error("value must be positive")
    }
    return value
}

fn main() throws {
    let number = try parsePositive("42")
    println("number=${number}")
    let negative = try parsePositive("-1") catch err {
        println("caught: ${err}")
        0
    }
    println("negative=${negative}")
    let invalid = try parsePositive("bad") catch err {
        println("invalid: ${err}")
        0
    }
    println("invalid=${invalid}")
}
```

```text runnable-output
number=42
caught: value must be positive
negative=0
invalid: strconv.Atoi: parsing "bad": invalid syntax
invalid=0
```

包装错误时保留原因链：`throw wrap(err, "读取配置失败")`。`wrap` 使用 Go 的 `%w` 语义，`std/errors.is` 和 `std/fs.notExist` 等判断仍能识别底层错误。`try expr catch err { ... }` 是表达式，`catch` 分支需产生与成功结果兼容的值，或在分支内 `return`/`throw`；成功表达式为 void 时可用空 `catch` 块。

## 4. 可选值：`T?`、`nil`、`if let`、`?.`、`??`

可选值用于区分“没有值”和“有效零值”。`??` 的右侧只在左侧为 `nil` 时求值。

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
}
```

```text runnable-output
Ada
7
none
```

## 5. 结构体、枚举与模式匹配

结构体用 `struct` 声明，通过 `Type { field: value }` 构造，可用按字段名解构 `let { field } = value`。枚举支持带载荷分支，`match` 要求穷尽所有分支（缺失时报告 `gofa.non-exhaustive-match`）。

```gofa runnable
enum Status {
    Pending
    Done
}

struct Task {
    title: string
    status: Status
    fn describe() -> string {
        return match self.status {
            Status.Pending => "${self.title}: pending",
            Status.Done => "${self.title}: done",
        }
    }
}

fn main() {
    let task = Task { title: "write docs", status: Status.Pending }
    let { title } = task
    println(title)
    println(task.describe())
    let finished = Task { title: "write docs", status: Status.Done }
    println(finished.describe())
}
```

```text runnable-output
write docs
write docs: pending
write docs: done
```

## 6. 集合、循环与标准库

`List<T>` 和 `Map<K, V>` 是内建集合；`filter`、`map`、`sortedBy`、`take` 等方法接收回调，`std/collections.groupBy` 负责分组。标准库使用保留前缀 `import std "<包名>"`，内嵌在编译器中，离线可用。

```gofa runnable
import std "text"

fn main() {
    let values: List<int> = [1, 2, 3, 4]
    let doubled = values.map(value => value * 2)
    var total = 0
    for value in doubled {
        total += value
    }
    println(total)

    let parts = text.split(text.trimSpace("  gofa,go  "), ",")
    println(parts[0], parts[1])

    for (index, line) in text.splitLines("a\nb\n").enumerated() {
        println("${index}:${line}")
    }
}
```

```text runnable-output
20
gofa go
0:a
1:b
```

标准库包、每个 API 的失败语义和边界见[标准库预览](Standard-Library.md)。当前提供 `text`、`bytes`、`collections`、`io`、`fs`、`path`、`errors`、`time`、`env`、`os`、`json`、`context`。

## 7. 项目、多包与测试

用 `gofa init` 创建最小项目，会生成 `go.mod`、`main.gofa` 和 `main_test.gofa`：

```sh
./bin/gofa init --module example.org/demo /tmp/gofa-demo
cd /tmp/gofa-demo
/path/to/gofa test .
```

包目录中的 `.gofa` 文件属于同一包，`pub` 声明才能被其他包导入。项目内导入路径相对于模块根（最近 `go.mod` 所在目录）；跨模块 Gofa 源码导入使用完整模块路径并复用 Go 模块图。下面假设项目根目录就是 `app/`：

```gofa
// app/main.gofa
import gofa "lib"
import std "text"

fn main() throws {
    println(lib.Greeting(), text.trimSpace(" ok "))
}
```

```gofa
// app/lib/lib.gofa
package lib

pub fn Greeting() -> string => "hello"
```

若模块根是 `app/` 的上一级目录，则应写 `import gofa "app/lib"`。

测试放在 `_test.gofa` 文件中，使用 `test "名称" { ... }` 与 `assert`：

```gofa
// main_test.gofa
test "answer" {
    assert 21 * 2 == 42
}
```

运行 `gofa test .` 或 `gofa test -race ./...`。依赖维护使用 `gofa tidy`/`gofa vendor`（工作区与本地替换见 [M19 记录](Engineering-M19.md)）。

## 8. 编辑器、诊断与下一步

- VS Code 扩展提供语法高亮、补全、诊断、悬停、定义/引用、重命名、格式化与错误快速修复；安装和限制见[编辑器说明](../editors/vscode/README.md)。
- 诊断格式、符号标识、`try`/`discard` 快速修复、运行时堆栈与生成 Go 的对应关系见[诊断手册](Diagnostics.md)。
- 从 Go 迁移时先阅读 [Go 迁移对照](Go-Migration.md)；完整语法速查见[语言参考](Language-Reference.md)。
- 可运行示例位于 [examples](../examples)：`tasks.gofa`、`orderreport.gofa`、`inventory`、`api`、`orders`、`issueboard`、`pipeline` 等。
