# Gofa

Gofa 是一门以 Go 为编译目标的实验性语言。M5 加入第三方 Go 依赖、跨包泛型、源码诊断、语言服务器和 SQLite 工单服务；M6 引入独立 lowering/IR 层与本地 Gofa 类型作为 Go 泛型实参；M7 加入包级增量缓存、hover 类型信息和构建二进制缓存；M8 支持可选类型作为 Go 泛型实参、Go 泛型回调结果推导和失败诊断缓存；M9 支持 Gofa 函数与 Lambda 适配任意单方法 Go 接口。详见 [M9 记录](docs/Engineering-M9.md)、[M8 记录](docs/Engineering-M8.md)、[M7 记录](docs/Engineering-M7.md)、[M6 记录](docs/Engineering-M6.md) 与 [M5 工程化验收记录](docs/Engineering-M5.md)。完整设计和后续计划见 [语言设计](docs/Gofa-Design-v0.1.md)。

## 快速开始

编译器需要 Go 1.23 或更新版本，SQLite 示例与全仓测试需要 Go 1.26 或更新版本。已在 macOS arm64、Go 1.27.1 验证。

```sh
go build -o bin/gofa ./cmd/gofa
./bin/gofa check examples/hello.gofa
./bin/gofa run examples/hello.gofa
./bin/gofa run examples/port.gofa
./bin/gofa emit examples/hello.gofa
./bin/gofa build examples/hello.gofa
./hello
go test ./...
```

check 解析并检查类型，不执行程序。emit 输出格式化 Go 代码。build 在当前目录生成同名可执行文件，遇到已有文件会停止。只运行可信源码。

## 第一个程序

```gofa
import "fmt"
import "strconv"

fn twice(text: string) throws {
    let n = try strconv.Atoi(text)
    return n + n
}

fn main() throws {
    let answer = try twice("21")
    discard try fmt.Println("你好，Gofa！", answer)
}
```

输出为 `你好，Gofa！ 42`。把 21 替换成 bad，错误会传到入口，写入标准错误并以状态码 1 退出。

## M1 语法

- 公开函数必须标注结果，如 `pub fn double(n: int) -> int => n * 2`。公开无值函数用 `-> ()`。私有函数允许推导，递归依赖需要显式结果。
- 用 `throws` 声明可失败函数。用 `try` 传播失败，或用 `try call() catch err { 8080 }` 恢复。主动失败写作 `throw error("原因")`。用 `throw wrap(err, "上下文")` 保留原因。
- 用 `discard call()` 明确忽略全部返回值。若只丢弃成功值并传播错误，用 `discard try call()`。内建 println 忽略输出错误。
- 支持 let、if / else、整数、字符串、布尔、算术与比较。&& 和 || 短路执行。旧版函数后缀 ! 和调用后缀 ? 已停用。

[端口示例](examples/port.gofa) 展示公开签名、私有推导、范围检查和错误恢复。

## M2 任务清单

[任务清单程序](examples/tasks.gofa) 与设计文档第 2 节逐字一致。它读取当前工作目录的 tasks.txt，每行格式为“优先级|标题”，跳过空行和注释，按优先级降序稳定排序。优先级必须在 1 到 5 之间。

从仓库根目录运行以下命令。子 shell 让程序在 examples 目录读取随附的输入文件。

```sh
go build -o bin/gofa ./cmd/gofa
./bin/gofa check examples/tasks.gofa
(cd examples && ../bin/gofa run tasks.gofa)
go test -count=1 -v ./internal/compiler -run TestTaskList
```

```text
[5] 修复登录
[2] 更新文档
[2] 补测试
```

测试直接提取文档中的源码、输入和预期输出，校验它们与 examples 下的三个文件一致。每个场景使用独立的临时目录。失败时检查进程退出 1、标准输出为空、标准错误保留行号或文件名。

### 已支持的语法

- struct 具名字段、默认值、同名字段简写、self 方法、mut fn、var 和 mut 参数。
- T?、nil、if let、?. 字段访问和惰性 ??。可选值保留独立的存在标记，零值仍是有效值。
- List 与 Map 字面量、读写下标、for / for mut、enumerated()、键值遍历、Go 包级函数的无错误多返回值解构。
- push、get、len、clone、take、filter、map、sortedBy、getEntry 和 remove。sortedBy 每项计算一次键，保留同键顺序，返回新列表。
- 双引号字符串中的 `${表达式}` 插值，以及集合操作中的单参数箭头 Lambda。

## M3 多包任务 API

[examples/api](examples/api) 是独立的 Gofa 模块。main.gofa 注册路由，handler.gofa 直接采用设计文档第 11 节的处理函数，load.gofa 读取当前目录的 tasks.txt，并通过 `import gofa "model"` 调用子包。接口按文件原顺序返回所有标题，M2 命令行示例则按优先级排序。

在仓库根目录构建并运行服务。用 Ctrl+C 停止。

```sh
go build -o bin/gofa ./cmd/gofa
cd examples/api
../../bin/gofa check ./...
../../bin/gofa fmt --check ./...
../../bin/gofa test -race ./...
../../bin/gofa run .
```

在另一个终端发出请求。

```sh
curl -i http://127.0.0.1:8080/tasks
```

成功时返回 HTTP 200 和 JSON。文件缺失或内容非法时返回 HTTP 500。

```json
["更新文档","修复登录","补测试"]
```

### 项目与命令

- 同一目录内的 .gofa 文件共享包和导入。库可显式写 package，未声明时使用目录名。带入口的命令包使用 main。项目内路径从最近的 go.mod 所在目录解析，检测循环依赖。Go 包可用 `import "fmt" as f` 起别名。
- 在 examples/api 下执行 `../../bin/gofa build -o tasks-api .` 生成程序。build 遇到已有输出会停止。run 保留调用者的工作目录。
- `gofa emit ./model` 输出该包的 Go 源码。Go 调用方使用导出的 ValidPriority。emit 每次输出一个包，依赖包需按模块目录分别导出。
- `gofa test ./...` 发现子包，编译 _test.gofa 中的 test 和 assert。每个测试包在原始源码目录运行，可读取随附文件。仅在可信项目中执行。断言失败报告文件、行列及表达式。
- `gofa fmt ./...` 直接调整缩进、行尾空白和末尾换行。使用 `--check` 只检查。当前保留行内间距和原换行。
- check 和 test 的递归模式会处理嵌套 Gofa 模块。目录内每个文件都有独立入口、没有包声明或测试时，按多个独立命令检查。

### 语言和互操作

支持结构化接口、带类型上下文的表达式 Lambda、函数值与闭包。defer 在注册时保存调用参数，清理按逆序执行。失败清理使用 defer try ... catch。用 raw 保留末位 error 和同时返回的有效数据。

```gofa
package bridge

import "io"
import "errors"

pub fn readChunk(reader: io.Reader) -> string throws {
    let buf: List<byte> = [0, 0, 0, 0]
    let (n, err) = raw reader.Read(buf)
    let text = string(buf[0..<n])
    if let cause = err {
        if !errors.Is(cause, io.EOF) { throw cause }
    }
    return text
}
```

[集成测试](internal/compiler/m3_test.go) 从 Go 外部测试包调用生成的 ReadChunk，覆盖同次返回数据和 EOF、非 EOF 错误、HTTP 注册、闭包捕获、defer、断言定位和循环依赖。

## M4 泛型、枚举与并发

在仓库根目录运行以下命令。

```sh
go build -o bin/gofa ./cmd/gofa
./bin/gofa run examples/expressions
./bin/gofa run examples/pipeline
./bin/gofa check --tests ./...
./bin/gofa test -race ./...
```

[表达式示例](examples/expressions/main.gofa) 演示函数类型实参推导、显式类型参数、接口约束、泛型结构体、变体载荷与守卫。程序依次输出“新增 写测试，优先级 3”、Ada、42 和“服务异常”。

```gofa
enum Command {
    Add(title: string, priority: int)
    Done(id: int)
    ListAll
}

fn describe(cmd: Command) -> string {
    return match cmd {
        Command.Add(title, p) => "新增 ${title}，优先级 ${p}",
        Command.Done(id) => "完成 #${id}",
        Command.ListAll => "列出全部",
    }
}
```

增加 Archive 变体但不更新上面的 match，编译器会报告 `non-exhaustive match: missing Command.Archive`。带守卫的分支只处理部分输入。开放类型用 _ 或无条件变量绑定兜底。表达式仅计算一次，按顺序匹配。

[并发示例](examples/pipeline/main.gofa) 完整包含设计文档第 12 节的两个代码块。生产者发送 1、2、3 后关闭通道，主函数遍历到关闭并打印 6。转发器在等待输入和等待输出时都支持关闭 stop 通道取消。[测试](examples/pipeline/pipeline_test.gofa) 通过 done 通道确认任务退出，无需固定延时。

- channel<T>() 无缓冲，channel<T>(n) 带缓冲。Channel<T> 可传给 Send<T> 或 Recv<T>。单次接收写作 `let (value, ok) = <-ch`。
- go 接受无返回值且不可失败的调用。select 支持发送、接收、忽略接收值和 default。调用者负责取消与等待，不提供自动任务组。
- 整数区间用 `0..<n` 和 `1..=n`。上下界各求值一次。

### VS Code

[扩展说明](editors/vscode/README.md) 包含安装方法。可用 `python3 editors/vscode/package.py` 在当前目录生成 VSIX。用户设置中的 gofa.compilerPath 指向仓库 bin/gofa 的绝对路径。高亮与片段无需编译器，保存诊断和格式化仅在受信任工作区执行。命令行也可使用 `gofa fmt -` 从标准输入读取，或通过 `gofa check --tests ./...` 仅检查测试源码。

## M5 工程化

[工单服务](examples/issueboard) 使用 SQLite 和 UUID，通过三个包组织 HTTP、输入校验和通用集合逻辑。

```sh
go build -o bin/gofa ./cmd/gofa
cd examples/issueboard
../../bin/gofa test -race ./...
../../bin/gofa run .
```

新终端执行 `curl -i -X POST 'http://127.0.0.1:8091/issues?title=Review&priority=4'`。默认数据保存在当前目录 issues.db，Ctrl+C 停止服务。

[验收记录](docs/Engineering-M5.md) 包含接口说明、热缓存构建对照和可复现测试。VS Code 扩展 0.5.0 通过 gofa lsp 连接编译器，安装后重新加载窗口。

## M6 独立 IR 与本地泛型互操作

表达式展开、可选值处理、错误传播、短路求值、循环和 match lowering 由独立 lowering 阶段生成结构化 IR，Go 后端只渲染 IR；golden 快照保持等价。类型检查器为当前包的结构体、枚举、接口和泛型结构体建立合成 go/types 视图，本地 Gofa 类型（含 `Box<User>` 这样的泛型实例化）可作为 Go 泛型函数与泛型类型的类型实参，并支持方法满足 `fmt.Stringer` 等接口约束及 `comparable` 约束。详见 [M6 记录](docs/Engineering-M6.md)。

## M7 增量语义、Hover 与构建缓存

LSP 检查器按包内容与依赖指纹缓存本地编译结果和类型元数据，编辑单个包时未变化的依赖包直接复用；hover 返回表达式与声明的推导类型（例如 `List<string>`、`Map<string, int>`、`string?`）。`gofa build` 与 `gofa run` 使用磁盘二进制缓存，命中时跳过重复 Go 构建，缓存键覆盖生成模块、模块清单、本地 `replace` 目录、Go 工具链版本与目标环境；缓存目录可用 `GOFA_CACHE_DIR` 指定。详见 [M7 记录](docs/Engineering-M7.md)。

## M8 Go 泛型可选实参、回调推导与失败诊断缓存

可选类型现在可作为显式或推导的 Go 泛型类型实参，并支持 `nil` 实参、`comparable` 约束、泛型结果字段与方法，以及返回值继续使用 `??`、`?.` 和 `if let`。Go 泛型函数可从 Lambda 回调体推导仅出现在返回位置的结果类型参数；参数类型仍需由其他实参确定。包级检查缓存也保存语法与编译失败诊断，修改出错源文件后自动失效。详见 [M8 记录](docs/Engineering-M8.md)。

## M9 单方法 Go 接口回调适配

Gofa 顶层函数、函数值和 Lambda 现在可以直接作为任意单方法 Go 接口的实现，例如 `http.Handle("/x", handle)`、`http.Handle("/x", (w, r) => handle(w, r))` 或自定义 `Handler`/`Writer` 接口。支持普通返回值、无返回值以及具名 `throws` 函数映射到 `error` 或 `(T, error)` 方法；多方法接口、可变参数方法和 Lambda 直接实现 `throws` 方法会给出明确诊断。详见 [M9 记录](docs/Engineering-M9.md)。

## 当前边界

多包泛型已验证公开函数、结构体、方法以及公开枚举的跨包构造与匹配。调用 Go 泛型函数支持从实参与回调上下文推导类型实参，也支持显式类型实参、raw 与多值解构；导入的泛型 Go 类型及其实例化方法可用于注解和返回值，本地结构体、枚举、接口、泛型实例与可选类型可作为 Go 泛型实参。可选类型在 Go 边界使用 `__gofaOption[T]` 具名包装，第三方库只能将其作为不透明泛型值；单方法 Go 接口可由函数或 Lambda 适配，但多方法接口、可变参数接口方法、Lambda 直接声明 `throws` 与复杂泛型约束组合仍有待完善。名称解析、作用域、声明类型、独立类型与控制流检查可报告多个错误（E0102/E0103/E0104/E0201/E0401），语法和生成阶段仍报告首个错误；检查覆盖声明类型引用与泛型实参数量、泛型实参约束满足（含结构体字段、方法签名、局部注解、枚举载荷、接口签名和通道类型实参）、泛型实例化的嵌套可选拒绝、重复字段与包级名称、Map 键可比较性、表达式、调用、记录、可选值、Lambda、模式、通道、Go 导入签名与 Go 泛型实例化，以及返回路径、不可达语句、match 穷尽性、try/catch/throw、defer/go 和可变迭代限制，生成 Go 后的 go/types 仍作为兜底。编辑器补全对局部值和表达式提供类型驱动的字段、方法、接口约束成员、集合操作及 Go 类型成员建议；hover 提供局部值、字段、方法和声明推导类型；包别名与符号导航仍主要使用源码索引和 Go 包级成员。编译器使用最近的 go.mod，不解析 go.work。增量缓存为包粒度，构建缓存不覆盖 `gofa test` 的执行结果。
