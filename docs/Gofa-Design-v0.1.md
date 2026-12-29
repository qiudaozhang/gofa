# Gofa 语言设计草案 0.1

> **文档状态**：这是 Gofa 的语言设计草案与目标规范，包含已经实现的语法和尚未落地的提案。当前实现范围、命令、工具链能力和不适用边界以根 [README](../README.md) 为准；实现架构见 [架构说明](Architecture.md)；全部文档索引见 [文档中心](README.md)。

**讨论稿 · 已合并两轮语法决议。** 目标读者是准备写第一个 Gofa 程序的人和实现编译器的人。第 1 节记录实现路线与当前范围，第 2 节为 M2 可运行验收程序。其余章节既有已实现设计，也包含后续目标语法。第 16 节汇总已定规则与仍待讨论的问题。短例可省略所在函数、导入和业务类型，第 2 节是一份完整的目标程序。

希望写一个命令行工具时，读者只需看函数签名就能知道输入、输出、可能的失败和修改行为。希望调用 Go 库时，可以直接对照它的文档。发生性能问题时，能找到对应的 Go 代码。

**阅读路径**　先看 [完整程序](#demo)，再看 [错误与缺值](#failure)、[值与共享](#values)、[Go 边界](#interop)。最后的 [决议清单](#choices) 区分已确定的设计与待验证的细节。

## 1. 实现范围（M1 至 M19）

- **M1 基础与失败路径**：单文件编译、Go 包级函数签名检查、公开返回类型约束、私有返回类型推导、`if`/比较/短路与显式错误处理。以下代码可直接运行：`twice` 的成功结果推导为 `int`，`fmt.Println` 写入失败时传播错误。
- **M2 数据处理**：结构体、可变参数、可选值、列表与映射、遍历、Go 多值解构、插值和集合 Lambda。[任务清单示例](../examples/tasks.gofa) 与下节保持一致。
- **M3 真实项目**：多文件与本地多包、`test`/`assert`、基础格式化、接口、表达式闭包、Go 方法和引用适配、`raw` 与 `defer`。[任务 API](../examples/api) 直接使用第 11 节的 HTTP 处理函数；已验证 Go 调用生成的库、读取数据与 EOF 同时到达、路由成功响应与异常响应。
- **M4 表达能力**：泛型函数和结构体、接口约束、枚举、穷尽匹配、通道、`go` 和 `select`。可运行示例见 [表达式](../examples/expressions/main.gofa) 与 [并发](../examples/pipeline/main.gofa)。[VS Code 扩展](../editors/vscode/README.md) 支持语法高亮、片段、保存诊断和文档格式化。
- **M5 工程化**：第三方 Go 模块、本地 `replace`、跨包泛型、源码诊断和常驻语言服务器，使用 SQLite 工单服务验收。详见 [M5 工程化记录](Engineering-M5.md)。
- **M6 独立 IR 与 Go 泛型互操作**：增加独立 lowering/IR 与本地 Gofa 类型作为 Go 泛型实参，支持方法满足 Go 接口/`comparable` 约束，详见 [M6 记录](Engineering-M6.md)。
- **M7 增量分析与缓存**：LSP 包级增量缓存、hover 推导类型与 `build`/`run` 磁盘二进制缓存，详见 [M7 记录](Engineering-M7.md)。
- **M8 Go 泛型可选实参与回调推导**：可选类型作为 Go 泛型实参、Go 泛型回调结果类型参数推导、解析/编译失败诊断缓存，详见 [M8 记录](Engineering-M8.md)。
- **M9 单方法 Go 接口回调适配**：Gofa 顶层函数、函数值与 Lambda 适配任意单方法 Go 接口，支持 `throws` 与 `(T, error)` 映射，详见 [M9 记录](Engineering-M9.md)。
- **M10 Go 工作区与模块环境**：自动发现活动 `go.work`、传递工作区 `use`/`replace`、支持模块级与工作区级 `vendor`，并让 LSP 清单与构建缓存覆盖工作区/vendor 内容，详见 [M10 记录](Engineering-M10.md)。
- **M11 编译正确性与文件安全** 通过副作用回归测试验证从左到右的求值顺序，隔离生成文件和生产代码检查，详见 [M11 记录](Engineering-M11.md)。
- **M13 共享语义信息** 已接入函数和局部绑定的语义重命名，普通和泛型顶层调用复用类型检查结果。详见 [M13 记录](Engineering-M13.md)。
- **M12 可靠编辑与语言行为基线** 为语法和协议输入设置资源上限，保护有歧义的重命名，并用 8 个样例对照 M11 行为。详见 [M12 记录](Engineering-M12.md)。
- **M14 订单错误模型** 选择业务结果枚举加 Go `throws` 边界，订单样例固定四条业务路径、重试幂等和限购分支；详见 [M14 记录](Engineering-M14.md)。
- **M15 基础类型、值语义与推导** 补齐定宽数值、显式转换与短别名、浮点字面量，锁定 Go 风格浅共享与显式公开签名；详见 [M15 记录](Engineering-M15.md)。
- **M16 表达式、解构与模式匹配** 支持有值 `if/else`、按字段名结构体解构、`nil`/`Some` 可选模式与穷尽诊断；详见 [M16 记录](Engineering-M16.md)。
- **M17 标准库最小闭环** 使用保留的 `import std "..."` 前缀，标准库随编译器内嵌发布（`text`、`bytes`、`collections`、`io`、`fs`、`path`、`errors`）；公开 API 与边界见 [标准库预览](Standard-Library.md) 和 [M17 记录](Engineering-M17.md)。
- **M18 日常应用与 Go 互操作** 增加内嵌 `std/time`、`std/env`、`std/os`、`std/json`、`std/context` 与可取消的 `std/fs`/`std/io` API；修复标准库传递导入、可选值跨包转换、Go 函数值/字段调用与 Go 接口约束类型参数传递；多方法 Go 接口保持显式结构体实现并由双向测试覆盖。详见 [M18 记录](Engineering-M18.md) 与 [标准库预览](Standard-Library.md)。
- **M19 项目、依赖与可安装工具链** 新增 `gofa init`/`version`/`tidy`/`vendor`；跨模块 `import gofa "模块路径/子包"` 直接复用 Go 模块图并向 `__gofa_deps` 生成外部包，支持 MVS、循环诊断、工作区覆盖与离线 vendor；组件版本对应统一由 `internal/version` 提供（当前 Beta 预览为 `0.0.1-beta`，采用 `0.0.x-beta` 版本线），新增本地带 `SHA256SUMS` 安装包及安装/升级/回退/卸载流程。详见 [M19 记录](Engineering-M19.md) 与 [版本对应](Versioning.md)。

以下 M1 示例可直接运行：

```gofa
import "fmt"
import "strconv"

fn twice(text: string) throws {
    let n = try strconv.Atoi(text)
    return n + n
}

fn main() throws {
    let answer = try twice("21")
    discard try fmt.Println(answer)
}
```

<a id="demo"></a>
## 2. 先读一个完整的程序

**任务清单工具**　读入文本，每行格式为“优先级|标题”。跳过空行和注释，拒绝坏数据，按优先级从高到低打印。文件缺失是一次失败，注释行只是没有任务。下面的写法把两者分开。标准库版本使用 `import std`，直接调用 Go 标准库的对照基线保留在 [tasks-baseline.gofa](../examples/tasks-baseline.gofa)。

```gofa
import std "text"
import std "fs"

struct Task {
    title: string
    priority: int

    fn label() -> string {
        return "[${self.priority}] ${self.title}"
    }
}

fn parseLine(raw: string, line: int) -> Task? throws {
    let content = text.trimSpace(raw)
    if content == "" || text.hasPrefix(content, "#") {
        return nil
    }

    let parts = text.cut(content, "|")
    if !parts.found {
        throw error("第 ${line} 行缺少 |")
    }

    let priority = try text.parseInt(text.trimSpace(parts.before)) catch err {
        throw wrap(err, "第 ${line} 行优先级无效")
    }
    let title = text.trimSpace(parts.after)
    if priority < 1 || priority > 5 || title == "" {
        throw error("第 ${line} 行需要 1 到 5 的优先级和非空标题")
    }
    return Task { title, priority }
}

fn load(path: string) -> List<Task> throws {
    let data = try fs.readText(path)
    var tasks: List<Task> = []
    for (i, raw) in text.splitLines(data).enumerated() {
        if let task = try parseLine(raw, i + 1) {
            tasks.push(task)
        }
    }
    return tasks
}

fn main() throws {
    let tasks = try load("tasks.txt")
    for task in tasks.sortedBy(t => -t.priority) {
        println(task.label())
    }
}
```

输入文件 tasks.txt

```text
# 今天
2|更新文档
5|修复登录
2|补测试
```

预期标准输出

```text
[5] 修复登录
[2] 更新文档
[2] 补测试
```

相同优先级保持原顺序。将第 3 行改为 `x|修复登录`，程序在打印清单前退出，状态码为 1，标准错误包含“第 3 行优先级无效”和原始原因。空文件正常退出。自动化测试 TestTaskList 直接提取本节的程序与输入输出，覆盖 11 个场景。

## 3. 书写与名字

- UTF-8，标识符区分大小写，允许 Unicode 字母，后续字符允许数字。保留双下划线前缀供生成器使用。单行注释用 //，块注释用 /* */，文档注释用 ///。
- 花括号界定块。行末能结束语句时换行结束语句，括号和方括号内可续行。下一行以点开头时延续调用链。多行列表允许末尾逗号。分号仅用于同一行分隔语句。
- 类型用 PascalCase，函数、局部变量、字段用 lowerCamelCase，常量用 UPPER_SNAKE_CASE。Go 名字保留原拼写。格式化器统一四空格缩进。
- 同一作用域禁止重名，内层遮蔽由 lint 提示。局部声明必须初始化。条件必须是 bool。赋值没有返回值。

```gofa
const MAX_ROWS = 1_000
let name = "Gofa"
var count: int = 0
count += 1
let greeting = "你好，${name}，共 ${count} 项"
let literal = `原样保留 ${name} 和 \n`
let mask: u8 = 0b1010_0001
let port: u16 = 8_080
let hex = 0xff
```

双引号支持转义与插值，反引号原样保留。插值表达式从左到右各求值一次，使用与 println 相同的默认格式。打印为便捷操作，忽略输出设备错误，要求可靠写入时用可失败的 I/O API。

## 4. 类型、转换与运算

| Gofa | 语义与 Go 表示 |
|---|---|
| bool、string | Go bool、string。字符串允许任意字节 |
| int、uint | 与 Go 目标机字长一致，持久化格式用定宽类型 |
| i8、i16、i32、i64、u8、u16、u32、u64 | 对应 Go 有符号、无符号整数 |
| byte、rune、f32、f64 | u8、i32、float32、float64 |
| ()、never | 无结果、无法正常返回。首版仅用于控制流分析 |
| T? | 明确缺值，不能直接作为 T 使用 |
| (A, B) | 首版仅限多返回解构及迭代绑定 |
| `List<T>`、`Map<K, V>`、`[T; N]` | 切片、映射、定长数组 |
| 外部 Go 引用 | 编译器保留引用身份与 Go nil 语义，普通业务代码无需拼写指针；Gofa 显式 `T?` 用于缺值 |
| any | Go 动态值，仅在互操作或显式动态操作中使用，可携带 nil |

```gofa
let x: i32 = 12
let wide = i64(x)
let small = try u8.checked(wide)       // 越界返回错误
let low = u8.truncating(wide)       // 显式截取低位
let ratio = f64(3) / 2.0
let bytes = "秋".byteLen()          // 3
let points = "秋".runes().len()     // 1
let pair: [int; 2] = [10, 20]
```

整数常量按上下文定型，默认 int，浮点默认 f64。变量间不隐式转换。保证精确的拓宽可直接写目标类型，整数缩窄和符号不安全的转换必须明确策略。整数运算沿用 Go 溢出、向零整除及取余语义。整数除零、非法下标为 panic。浮点遵循 IEEE 754。字符串不开放整数下标，用 bytes() 或 runes() 表明单位。string(data) 接受字节切片，不校验 UTF-8。

**绑定优先级由高到低**　调用、下标、成员、?. → 前缀 try、!、-、~ → 乘除余 → 加减 → 移位 → 按位与、异或、或 → 比较 → && → || → ?? → catch。比较不可连写，?? 右结合，其余二元运算左结合。区间用于 for 和切片。泛型调用显式实参采用 `f<Type>(x)`，只有紧贴名字且类型列表后紧跟左括号才按泛型调用解析，歧义比较用括号。

<a id="values"></a>
## 5. 值、修改与共享

**推荐 let 固定绑定，var 允许修改。** 类似 Go，结构体和数组复制值，切片、映射、指针、通道复制描述符或地址。let 不提供深冻结或线程安全保证。

```gofa
struct Counter {
    value: int = 0

    fn current() -> int { return self.value }
    mut fn bump() { self.value += 1 }
}

var a = Counter {}
var b = a
b.bump()
println(a.value, b.value)     // 0 1

let fixed = Counter {}
fixed.bump()                  // 编译错误，修改值接收者需要 var
```

实例字段和方法通过 self 访问。普通方法按值接收，mut fn 允许修改当前实例，由编译器生成 Go 指针接收者。调用写作 b.bump()，接收者必须可修改。普通参数默认只读。需要改写调用者的值时，声明和调用两端都写 mut，只接受 var 变量及其可寻址的可变字段或列表元素。let、临时值和 Map 下标不能直接传给 mut 参数。

```gofa
let source = [1, 2]
var alias = source
alias[0] = 9
println(source[0])            // 9，底层存储共享
var copy = source.clone()
copy[0] = 7
println(source[0])            // 9，clone 只复制一层

fn reset(mut counter: Counter) {
    counter.value = 0
}
reset(mut b)
println(b.value)              // 0

var counters = [a, b]
for mut counter in counters {
    counter.bump()
}
```

普通 for 按值读取。for mut 逐项修改原列表，循环体不能增删该列表的元素。编译器用下标访问原元素，避免修改临时副本。列表和映射的写操作要求通过可变路径进行。

push 是否重新分配沿用 Go 切片规则，赋值不复制底层元素。调用外部 Go 函数时，传入切片仍可能被修改。若希望 let 保证观察到的值永不变化，需要选择不同的集合策略，见第 16 节。

## 6. 函数、闭包与控制流

```gofa
fn square(x: int) -> int => x * x
fn greet(name: string, prefix: string = "你好") -> string {
    return "${prefix}，${name}"
}
let a = greet("Ada")
let b = greet("Ada", prefix: "早上好")

fn apply(x: int, f: fn(int) -> int) -> int {
    return f(x)
}
let base = 10
let add: fn(int) -> int = n => n + base
let result = apply(2, add)
let (before, after, found) = strings.Cut("a=b", "=")
```

### 函数签名与推导

- 公开函数、公开方法和公开接口方法必须显式写出返回类型。无返回值统一写作 `-> ()`。参数类型始终显式声明，Lambda 可从上下文获得参数类型。
- 私有函数和私有方法可以省略结果类型。块函数从所有正常返回路径推导，单表达式函数从表达式推导。没有值返回时推导为 ()。存在不一致的返回类型、仅返回 nil 或递归依赖无法推导时，要求补写类型。
- throws 独立于结果推导。向外传播错误时必须写明 throws，即使函数是私有的。throw 路径不参与成功值推导。

```gofa
pub fn double(n: int) -> int => n * 2
pub fn logName(name: string) -> () { println(name) }
pub fn saveAll(tasks: List<Task>) -> () throws { try save(tasks) }

fn triple(n: int) => n * 3
fn larger(a: int, b: int) {
    if a > b { return a }
    return b
}
fn parseCount(text: string) throws => try strconv.Atoi(text)
```

### Lambda 与调用

```gofa
let titles = tasks.map(task => task.title)
let plus: fn(int, int) -> int = (a, b) => a + b
let ready: fn() -> bool = () => true
```

单参数可省略括号，零参数或多参数使用括号。暂不引入 apply、also 等作用域函数，也不注入隐式 it。实例方法中的 self 始终指向当前接收者。

默认参数限尾部编译期常量，命名参数排在位置参数后，按书写顺序求值。只对 Gofa 直接调用开放。函数值保留完整参数表。闭包捕获 let 的值和 var 的共享变量，每轮循环创建新绑定。

```gofa
let grade = if score >= 60 { "通过" } else { "重试" }
var total = 0
for i in 0..<10 {
    if i == 3 { continue }
    total += i
}
for n in 1..=3 { println(n) }
while total > 0 { total -= 1 }
loop {
    if ready() { break }
}
```

区间上界显式开闭，端点各求值一次，降序区间为空。if 作表达式必须有 else，取被选分支末表达式，两个正常分支结果类型一致。&&、||、??、?. 短路，失败传播不得提前执行另一分支。函数实参和操作数从左到右各求值一次。

<a id="failure"></a>
## 7. 缺值、失败与资源释放

用任务查找说明四种返回契约。

| 签名 | 调用者知道什么 | 典型场景 |
|---|---|---|
| `-> Task` | 一定得到任务 | 根据已验证参数构造 |
| `-> Task?` | 可能没有任务 | 内存查找 |
| `-> Task throws` | 得到任务或失败 | 严格解析必填行 |
| `-> Task? throws` | 成功时也可能没有任务 | 数据库查找或解析注释行 |

throws 标注函数可能返回错误，? 只参与可选类型、可选访问和缺值处理。私有无值函数可写 `fn save() throws`，公开形式为 `pub fn save() -> () throws`。try 只处理紧随其后的可失败调用，成功后保留 Gofa 可选结果的可空性；Go 指针/接口返回值仍是 Go nil 语义。没有 catch 时，错误返回给调用者，因此外层函数必须声明 throws。带 catch 时可以在普通函数内恢复。

```gofa
let task = try find(id)                     // Task?
let title = task?.title ?? "未分配"       // string
if let t = task {
    println(t.label())
}
let required = task ?? throw error("任务不存在")

// 等价的紧凑写法，先传播查询错误，再检查缺值
let foundTask = try find(id) ?? throw error("任务不存在")
```

nil 可写入 Gofa 可选类型、Go 指针/接口/通道/函数值或动态边界；Go 引用保留 Go nil 语义，不自动转成 `T?`。普通可选值内部可生成含 value 和 ok 的结构，指针可选值可直接用 nil 表示。禁止重复可选类型。泛型将产生嵌套可选值时拒绝实例化，需显式使用枚举表达两层状态。?. 对已可选结果扁平化，?? 右侧惰性求值。空串、0、false 和空列表都是有效值。

```gofa
fn save(tasks: List<Task>) throws {
    let data = try encode(tasks)
    try os.WriteFile("tasks.txt", data, 0o600)
}

fn refresh() throws {
    let tasks = try load("tasks.txt") catch err {
        throw wrap(err, "刷新清单失败")
    }
    try save(tasks)
}

let limit = try strconv.Atoi(input) catch err {
    println("采用默认条数", err)
    20
}
```

catch 只接收紧邻调用产生的 error。恢复分支的值必须与成功值一致，也允许 return、throw 等终止控制流。throw 只能出现在可失败函数中，接受非空 error。wrap 保留原始错误供 Go errors.Is / As 检查。panic 表示程序缺陷，catch 不拦截它。

```gofa
save(tasks)                     // 错误，失败未处理
try save(tasks)                    // 传播
try save(tasks) catch err { println(err) }
discard save(tasks)             // 明确放弃所有结果，包括错误
discard try fmt.Println("完成")    // 仅丢弃写入字节数，传播错误
```

**清理**　defer 在注册点求值参数，在函数返回前逆序执行，循环内也遵循函数作用域。清理出错需要明确策略。

```gofa
fn inspect(path: string) throws {
    let file = try os.Open(path)
    if file == nil { throw error("没有文件句柄") }
    defer try file.Close() catch err { println("关闭失败", err) }
    let info = try file.Stat()
    if info == nil { throw error("没有文件信息") }
    println(info.Name())
}
```

defer 的 catch 在清理时运行，首版禁止从清理块向外 return、throw 或未捕获的 try。要求 Close 成功的写入流程应在成功路径显式检查关闭结果。入口 main() throws 返回错误时，先完成函数清理，再向 stderr 打印错误并退出 1。

## 8. 结构体、接口与泛型

```gofa
pub struct User {
    pub id: i64
    pub name: string
    pub nickname: string? = nil

    pub fn display() -> string {
        return self.nickname ?? self.name
    }
}

let user = User { id: 1, name: "Ada" }
let renamed = User { ..user, name: "Grace" }
```

字段按名初始化，无默认值的字段必须提供。展开只能置于首位且最多一次，复制规则见第 5 节。可见性默认包内，pub 跨包公开。带不可见必填字段的类型由所在包提供工厂函数。组合使用显式字段和转发，避免隐式方法提升。

```gofa
pub interface Named {
    fn display() -> string
}

fn show(item: Named) {
    println(item.display())
}

fn first<T>(items: List<T>) -> T? {
    if items.len() == 0 { return nil }
    return items[0]
}

fn labels<T: Named>(items: List<T>) -> List<string> {
    return items.map(item => item.display())
}

show(user)
let names = labels([user, renamed])
let empty = first<int>([])
```

泛型结构体在构造时显式指定类型。方法沿用接收者上的类型参数。

```gofa
struct Box<T> {
    value: T

    fn get() -> T => self.value

    mut fn set(next: T) {
        self.value = next
    }
}

fn unbox<T>(box: Box<T>) -> T => box.get()
```

接口按方法集隐式满足，公开接口的方法默认公开。只读方法可由值和指针提供，mut 方法只有指针进入相应接口方法集。泛型无隐式数值提升，不能推断时显式指定。Map 键必须满足 comparable。首版不支持给方法新增独立类型参数，map 等集合操作由编译器解析成泛型自由函数。

## 9. 枚举与穷尽匹配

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
let cmd = Command.Add("写测试", 3)
```

match 自上而下匹配，只执行一个分支，无穿透。枚举必须穷尽，新增成员会使遗漏分支的调用方编译失败。带守卫的分支不计入穷尽性。开放类型必须有兜底。

```gofa
let text = match code {
    200 => "成功",
    401 | 403 => "没有权限",
    n if n >= 500 => "服务异常",
    _ => "其他",
}
```

初版按标签和载荷字段生成 Go 结构体，避免依赖反射。载荷之和可能增加内存占用。直接递归的枚举需要间接存储，具体表示由编译器处理。公开枚举提供构造和检查方法，对 Go 传入的非法标签显式报错。

## 10. 集合与计算成本

```gofa
let titles = tasks
    .filter(t => t.priority >= 3)
    .map(t => t.title)
    .take(10)

var counts: Map<string, int> = {}
for title in titles {
    counts[title] = (counts[title] ?? 0) + 1
}
for (key, count) in counts {
    println(key, count)
}
```

enumerated() 依次产生从 0 开始的索引和元素，仅用于迭代。区间切片 buf[a..<b] 与原列表共享底层存储。列表基于 0 下标，越界 panic，get(i) 返回可选值。push 修改原列表。map、filter 和 sortedBy 返回新列表。sortedBy 稳定排序，键对每个元素计算一次。take(n) 取前 n 项，负数拒绝，超过长度取全部，结果为浅拷贝。Map 无迭代顺序保证。空字面量需要上下文推断。按回调分组使用 `std/collections.groupBy`，每项调用键回调一次，返回浅共享元素的新 Map 与新桶列表。

Map 下标读取返回 V?。当 V 自身可选时，要求用 getEntry(k) 解构为 (V, bool)，避免把“存在且为空”和“键不存在”合并。写入 nil 对可选值表示存储空值，删除用 remove。

**默认立即计算。** 先完成所有 filter，再执行 map。若回调记录日志或可能失败，融合循环会改变观察顺序。编译器仅在证明等价后才能融合。需要严格提前停止时直接写循环。

```gofa
var top: List<string> = []
for task in tasks {
    if task.priority < 3 { continue }
    top.push(task.title)
    if top.len() == 10 { break }
}
```

<a id="interop"></a>
## 11. Go 互操作边界

直接 import Go 包，保持导出名和参数顺序，调用方可对照原包文档。由静态签名决定行为，避免按函数名猜测。

| Go 返回类型 | Gofa 默认视图 |
|---|---|
| int 或 string | int 或 string |
| (string, string, bool) | 三值解构，bool 不自动转可选 |
| error | 在值/`throw` 上下文为 `error` 值；`try`/`discard`/语句上下文按 `throws` 检查 |
| (T, error) | `-> T throws` |
| (A, B, error) | `-> (A, B) throws` |
| (*T, error) | `-> *T throws`，保留外部引用身份与 Go nil，不自动转 `T?` |
| []byte | `List<byte>`，保留底层 nil 与空切片表示 |
| 非 error 的接口、指针、函数、通道 | 保留 Go 类型与 nil 语义，可直接与 `nil` 比较 |

只识别末位静态类型为 Go 内建 error 或其类型别名的结果。已知成功必不为空的 API 以后可用受审查的声明文件收窄。接口内装有带类型的 nil 指针时，接口本身仍可能非 nil。Gofa 不承诺检测 Go 实现内部的空指针。

**部分成功是最容易漏掉的例外。** 例如读取时可能同时返回有效字节和错误。对这样的调用用 raw 保留原始返回值，避免 try 提前退出。

```gofa
let (n, err) = raw reader.Read(buf)
if n > 0 {
    consume(buf[0..<n])
}
if let cause = err {
    if !errors.Is(cause, io.EOF) { throw cause }
}
```

raw 仅允许直接 Go 调用，此处 err 类型为 error?。对已知有部分结果的标准库函数，lint 提醒检查 raw。Go 返回的 nil map 可读，写入前应 clone 到可写映射，直接写 nil map 沿用 Go panic。涉及 nil 差异的 API 通过 go.isNil(x) 明确检测底层表示。

**隐藏指针**　保留 Go 标准库和第三方包的原始导出名，例如 os.ReadFile、json.Unmarshal。传递地址时用 mut 标明可能写回。以下示例中，编译器为 mut config 生成 Go 的 &config，即使 json.Unmarshal 的第二个参数声明为 any。普通 config 依旧按值传递。

```gofa
import "os"
import "encoding/json"

struct Config {
    pub port: int = 8080
}

fn loadConfig(path: string) -> Config throws {
    let data = try os.ReadFile(path)
    var config = Config {}
    try json.Unmarshal(data, mut config)
    return config
}
```

对 Go 返回的指针和由回调签名确定的引用参数，编译器保留底层引用，成员访问自动解引用。若无法从签名或互操作声明确认传递方式，应报告诊断，禁止猜测并静默复制对象。

**反向导出**　pub fn loadTasks 生成 Go 的 LoadTasks，pub 字段同理，名称碰撞报错。Go 接口实现按最终 Go 方法名、完整签名和接收者匹配。可选标量需要生成具名辅助类型，不承诺第三方 Go 库自动理解其含义。首版不承诺任意 Gofa 类型都能作为 Go 公共 API。

Go 函数类型值、函数返回的函数值以及 Go 结构体中的函数字段可以直接调用；闭包/命名函数/单方法接口适配沿用既有规则。Gofa 结构体可以用显式方法集实现单方法或多方法 Go 接口，类型检查会核对参数、结果与错误尾项；单个函数/Lambda 只适配单方法接口。跨 Gofa 包的可选值在公开签名边界由生成辅助转换，调用方可继续按 `T?` 使用，Go 调用方通过导出辅助打包/拆包或访问公开结构体字段。

### 一个 HTTP 处理函数

```gofa
import "net/http"
import "encoding/json"

fn listTasks(w: http.ResponseWriter, r: http.Request) {
    let tasks = try load("tasks.txt") catch err {
        println(err)
        http.Error(w, "读取失败", 500)
        return
    }
    let titles = tasks.map(t => t.title)
    let data = try json.Marshal(titles) catch err {
        println(err)
        http.Error(w, "编码失败", 500)
        return
    }
    let headers = w.Header()
    headers.Set("Content-Type", "application/json")
    discard try w.Write(data) catch err {
        println("响应写入失败", err)
        0
    }
}
```

这个例子展示已知 http.HandlerFunc 签名下的处理逻辑。适配器保留底层 *http.Request 引用，不复制请求。注册到 Go 回调时，需要适配层对外部传入的接口和指针做非空检查。不能把收窄了入参类型的函数直接冒充任意 Go 回调。输出标题列表避免依赖私有字段的 JSON 序列化。

## 12. 并发与取消

保留 goroutine、通道和 select。首版不用 async/await。发送用 <-，接收用前缀 <-，单次接收必须解构出是否仍有值，遍历自动处理关闭。

```gofa
fn produce(out: Send<int>) {
    defer close(out)
    for n in 1..=3 {
        out <- n
    }
}

fn main() {
    let ch = channel<int>(1)
    go produce(ch)
    var sum = 0
    for n in ch {
        sum += n
    }
    println(sum)                     // 6
}
```

`Channel<T>` 可以收窄为 `Send<T>` 或 `Recv<T>`。go 只接受无结果且不可失败的调用，父线程先求值实参。子任务的失败必须显式发送或在子任务内处理。main 返回不会自动等待后台任务。发送者负责关闭，重复关闭或向已关闭通道发送会 panic。

```gofa
fn forward(input: Recv<int>, output: Send<int>, stop: Recv<bool>) {
    loop {
        select {
            case (value, ok) = <-input => {
                if !ok { return }
                select {
                    case output <- value => {}
                    case _ = <-stop => { return }
                }
            }
            case _ = <-stop => { return }
        }
    }
}
```

关闭 stop 广播取消，_ 显式忽略整次接收。多个分支同时就绪沿用 Go select 规则，取消没有绝对优先级。这个函数只转发，输出通道由调用方管理。并发访问共享 var 仍须同步，测试支持 Go 竞态检测。网络库优先透传 context.Context。日常文件与标准流 I/O 使用 `std/context` 的 `withCancel`/`withTimeout` 和 `*Context` API 在块边界协作取消；需要直接透传 Go 上下文时继续调用 Go API。结构化任务组留给标准库讨论。

## 13. 模块、依赖与测试

一个目录一个包，默认用目录名。带 main 的命令包生成 Go package main。入口省略 package，库允许显式声明。import 默认引用 Go 包，gofa 前缀引用本项目包。

```text
tasks/
    go.mod
    cmd/tasks/main.gofa
    model/task.gofa
    model/task_test.gofa
```

```gofa
package model

pub fn validPriority(n: int) -> bool {
    return n >= 1 && n <= 5
}
```

```gofa
import gofa "model"
import "fmt" as f

fn main() throws {
    discard try f.Println(model.validPriority(4))
}
```

先复用 go.mod、go.sum 和 Go 模块解析，不新增包管理器。Gofa 项目内路径相对于模块根，禁止循环依赖。跨模块 Gofa 包使用完整路径 `import gofa "example.org/lib/util"`，由 Go 模块图（版本/MVS、`replace`、`go.work`、vendor）定位并直接编译导入方的 `.gofa` 源码；同一模块/类型身份在调用方共享，外部包生成到 `__gofa_deps/<导入路径>`。面向 Go 调用方的生成 Go API 继续保留；`gofa tidy`/`gofa vendor` 识别仅在 `.gofa` 中使用的依赖并支持差异、dry-run 与失败回滚，`gofa vendor` 当前只处理独立模块。测试文件仅在测试构建中编译。

M10 让 Go 依赖环境与 Go 工具链一致：自动发现当前模块所属的活动 `go.work`（`GOWORK=off` 可禁用，显式 `GOWORK` 可指定文件），支持工作区 `use` 模块与 `replace`、普通模块级 `vendor` 以及 `go work vendor` 生成的工作区级 vendor。临时构建模块会保留对应的工作区/vendor 布局。M19 起跨模块 `import gofa` 复用同一模块/工作区/vendor 环境，vendor 布局额外保存 `vendor/__gofa_src` 与 `vendor/gofa-modules.json` 用于离线 Gofa 源重建；工作区级 vendor 仍使用 Go 工作区工具。

```gofa
package model

test "优先级边界" {
    assert !validPriority(0)
    assert validPriority(1)
    assert validPriority(5)
    assert !validPriority(6)
}
```

test 是测试入口，可用 try 将失败报告到测试框架。assert 的表达式只执行一次，失败展示源文件、行号和表达式。生产代码不引入测试依赖。

## 14. 编译、诊断与工具

以下命令均已实现。单文件示例从仓库根目录运行，项目命令可以在 examples/api 下运行。fmt 目前统一缩进与行尾，使用 --check 可仅检查。

```sh
gofa run examples/hello.gofa
gofa build examples/hello.gofa
gofa emit examples/hello.gofa
gofa check examples/hello.gofa
gofa check ./...
gofa check --tests ./...
gofa fmt ./...
gofa test -race ./...
gofa build -o tasks-api .
gofa init --module example.org/demo ./demo
gofa version --json
gofa tidy --dry-run .
gofa vendor --dry-run .
```

当前实现遵循：解析带位置的 AST → 收集包和函数签名 → 导入 Go 类型信息 → 类型和控制流检查 → lowering 到结构化 IR（展开错误传播、可选值与模式匹配，使用显式临时变量保存求值顺序）→ 渲染 Go 并记录源码位置 → 最终 `go/types` 校验与格式化 → 调用 Go 工具链。详细分层见 [架构说明](Architecture.md)。

```gofa
fn readCount(text: string) -> int throws {
    let n = try strconv.Atoi(text)
    return n + 1
}
```

对应的 Go 代码可以长这样。

```go
func readCount(text string) (int, error) {
    n, err := strconv.Atoi(text)
    if err != nil {
        return 0, err
    }
    return n + 1, nil
}
```

生成器实际使用避免名字冲突的临时变量。条件右侧的 try 必须留在条件内部。诊断优先定位到用户源码，保留生成文件用于排查。

```text
tasks.gofa:8:13: error: 调用 load 返回的错误没有处理
  8 | let tasks = load(path)
                  ^^^^^^^^^^
当前函数允许失败，可写 try load(path)。
若要在这里恢复，请使用 catch。
```

当前 LSP 使用包级内容/依赖指纹缓存与失败诊断缓存，清单覆盖 `go.mod`、`go.sum`、活动 `go.work` 与 `vendor/modules.txt`；`gofa build`/`run` 使用包含生成模块、模块清单、实际参与构建的 replace、工作区及 vendor 依赖文件、Go 版本与目标环境的二进制缓存（见 [M7](Engineering-M7.md)、[M8](Engineering-M8.md)、[M10](Engineering-M10.md)、[M11](Engineering-M11.md)）。仍需用等价手写 Go 做基准，分别记录冷构建、无改动构建、修改单个函数体后的构建、二进制大小、启动时间和运行期分配；尚无数据前不承诺零开销。

## 15. 交付顺序与验收

| 阶段 | 交付范围 | 通过条件 |
|---|---|---|
| 起点 | 单文件、简单函数、Go 调用 | hello 可运行，坏输入退出 1 |
| M1 失败路径（已实现） | Go 签名、公开返回类型检查、私有推导、throws / try / catch / throw、discard、if 与比较 | 未处理错误定位到源码，失败时调用只执行一次，短路不误执行 |
| M2 数据处理（验收通过） | struct、self、mut、可选值、列表、循环、解构、插值、箭头 Lambda 与基础集合函数 | 第 2 节原样编译，正常、空文件、坏行、文件缺失、同优先级均通过 |
| M3 真实项目（验收通过） | 多包、测试、格式化、接口、闭包、Go 引用适配、raw、回调适配、defer | HTTP 示例能注册并测试，部分读取不会丢数据，Go 调用导出的库 |
| M4 表达能力（验收通过） | 泛型、枚举、match、并发、select、编辑器支持 | 新增枚举分支能诊断漏匹配，取消测试无遗留任务，竞态测试通过 |
| M5 工程化（验收通过） | Go 模块、跨包泛型、性能测量、源码诊断、LSP | SQLite API 重启持久化、错误状态、跨包调用与编辑器协议测试 |
| M6 IR 与泛型互操作（已实现） | 独立 lowering/IR、本地类型作为 Go 泛型实参、Go 接口与 `comparable` 约束 | golden 快照保持、本地类型/泛型实例互操作运行时测试 |
| M7 增量分析（已实现） | 包级缓存、hover 类型、构建二进制缓存 | 依赖复用与失效、hover 类型、缓存命中/失效测试 |
| M8 可选泛型与失败缓存（已实现） | 可选 Go 泛型实参、回调结果类型参数推导、失败诊断缓存 | 可选类型运行时互操作、回调推导、重复失败缓存测试 |
| M9 接口回调适配（已实现） | 函数/Lambda 适配单方法 Go 接口、throws 映射 | `http.Handler`/自定义接口运行时、负例诊断测试 |
| M10 工作区与模块环境（已实现） | `go.work` 发现与校验、工作区 replace、模块/工作区 vendor、清单与缓存失效 | 工作区/vendor 运行时、`GOWORK=off` 负例、LSP 清单与二进制缓存命中/失效测试 |
| M11 编译正确性与文件安全（已实现） | 求值顺序、隔离临时目录、构建缓存、测试隔离、CLI 和格式化 | 副作用、路径冲突、间接依赖、测试声明、错误输出、并发编辑回归 |
| M12 可靠编辑与语言行为基线（已实现） | 依赖刷新、重命名保护、缓存与取消 | 语言行为对照、编辑压力、深层语法和协议边界测试 |
| M19 项目与可安装工具链（已实现） | `init`/`version`/`tidy`/`vendor`、跨模块 Gofa 导入与离线 vendor、统一组件版本对应（`0.0.x-beta` 预览线）与本地校验安装包 | 两模块类型身份/MVS/循环/工作区/离线重建、伴随模块修改后编辑器与冷热构建一致、本地包安装升级回退卸载测试 |

M13–M18 与后续计划见 [发展路线图](Roadmap.md) 及 [文档中心](README.md)。阶段按依赖拆分，没有时间承诺。默认参数、命名实参和完整数值转换可以独立延后。每阶段都保留生成 Go 快照、负例诊断和实际运行测试。

<a id="choices"></a>
## 16. 已定规则与后续验证

| 已定规则 | 应通过的检查 |
|---|---|
| fn、显式公开签名、私有返回类型可推导 | 公开函数省略结果报错，私有的块函数和单表达式函数都能推导 |
| throws、try、catch、throw | 查无记录返回 nil，读取失败走错误路径，恢复分支能给默认值 |
| struct、self、mut | 可变参数修改调用者的值，let 和临时值不能传给 mut 参数 |
| `List<T>`、`Map<K, V>`、箭头 Lambda | 从集合元素推导参数类型，显式参数名不依赖隐式 it |
| 保留 Go API 拼写，隐藏常规指针操作 | os.ReadFile 保持原名，mut config 传递地址，回调避免复制请求对象 |
| 暂不引入作用域函数 | 用普通局部变量、结构体初始化、if let 和显式 Lambda 表达相同逻辑 |

**仍需验证的实现细节与后续方向**

- 多方法 Go 接口、可变参数接口方法和 Lambda 直接声明 `throws` 需要怎样的适配规则？
- 复杂 Go 泛型联合/交叉约束如何从 `go/types` 错误映射为本地化诊断？
- 哪些 Go API 会返回部分结果，需要在工具或文档中更主动提示使用 `raw`？
- 函数级增量分析、`gofa test` 结果缓存、正式调试适配器与生成 Go 的性能/分配评估如何取舍？
- 跨模块 Gofa 包已支持直接源码导入与 Go 模块版本解析；仍需评估无源码预编译分发、工作区级 `gofa vendor`、任意 CGO 交叉编译环境与更细的构建环境指纹。

集合的浅层共享、立即计算和显式 discard 目前沿用草案建议。后续通过实际程序评估分配成本和可读性。当前实现范围与明确不适用场景以根 [README](../README.md) 为准，详细架构见 [Architecture.md](Architecture.md)。
