# Gofa

[![CI](https://github.com/qiudaozhang/gofa/actions/workflows/ci.yml/badge.svg)](https://github.com/qiudaozhang/gofa/actions/workflows/ci.yml)

Gofa 是一门以 **Go 为编译目标**、强调**显式失败处理**与**清晰 Go 互操作**的实验性静态语言。Gofa 源码经过独立解析、语义检查、lowering/IR 与 Go 后端渲染后生成可读的 Go 代码，由 Go 工具链构建、测试和运行。

[0.0.14-beta 变更与迁移说明](docs/Beta-0.0.14.md) 介绍编译检查优化、跨进程函数缓存、LSP 多文件诊断与可复现基准。[上一版](docs/Beta-0.0.13.md) 的测试筛选与编辑器入口继续可用。

> 第一次写 Gofa？从 [Gofa 写作指南：从第一个程序到完整项目](docs/Tutorial.md) 开始，按顺序阅读并直接运行示例；本文其余部分介绍语言目标、架构、能力边界与工具链。

当前实现覆盖 M1 至 M21：基础语言、多包项目、泛型与枚举、并发、Go 模块与泛型互操作、增量分析、完整 CLI 与 LSP 工具链、Go 工作区（`go.work`）与 `vendor` 构建环境、业务结果枚举驱动的订单示例，以及随编译器发布的标准库。M11 加强了求值顺序、生成目录隔离、测试隔离与文件写入保护；M12 增加了重命名保护、Go 依赖监听、语言行为基线和资源上限；M13 统一编译器/编辑器的名称解析并让 lowering 复用类型检查计划；M14 记录并实现了方案 A（业务结果枚举 + Go `throws` 边界）；M15/M16 补齐数值、值语义、有值表达式、结构体解构与可选模式匹配；M17 通过保留的 `import std "..."` 前缀提供内嵌标准库 `text`、`bytes`、`collections`、`io`、`fs`、`path`、`errors`；M18 增加 `time`、`env`、`os`、`json`、`context` 与可取消 I/O，并修复标准库传递导入、可选值跨包转换、Go 函数值/字段调用和 Go 接口约束互操作；M19 增加 `init`/`version`/`tidy`/`vendor` 项目工具、跨模块 `import gofa` 导入（复用 Go 模块图与离线 vendor）、统一组件版本对应（当前 Beta 预览 `0.0.14-beta`）与 CI 矩阵和带校验值的本地安装包；M20 增加完整 token 诊断范围与 `gofa.unhandled-error` 快速修复、增量符号索引、请求取消/恢复与过期诊断保护、运行时堆栈到 `.gofa` 源码与 `gofa emit --lines` 生成 Go 的定位，以及教程/语言参考/迁移对照/诊断手册和 CI 执行的可运行文档示例；M21 通过 inventory 批量 CLI、订单库与服务、Issueboard/Pipeline 并发和固定 M11/手写 Go 性能对照验证真实工作负载，完成 Beta 候选冻结清单与独立文档试用，并补齐幂等提交、请求超时/取消、Issueboard 初始化与请求生命周期分离及 Pipeline 超时/并发取消/关闭传播测试。当前实现能力以本 README 为准，[语言设计草案](docs/Gofa-Design-v0.1.md) 同时包含尚未落地的目标语法。

开发计划见 [Gofa 发展路线图](docs/Roadmap.md)。当前重点是验证 Beta 补丁、跟踪外部项目试用和演练跨版本升级与回退。

## 目的

Gofa 的目标不是重新实现 C/Go 的运行时，而是改善 Go 之上的**表达与边界**：

- 让函数签名和调用点明确表达“是否失败、是否缺值、是否修改参数”；
- 在保留 Go 工具链、模块生态和运行时的前提下，提供更紧凑的数据处理和错误处理语法；
- 让编译器生成的 Go 代码可检查、可对照、可继续由 Go 工具链验证，而不是不可读的黑盒输出。

这也是语言设计草案中的核心出发点：读签名即可知道输入、输出、可能失败和修改行为；调用 Go 库时可以直接对照 Go 文档；排查性能问题时能找到对应的生成 Go 代码。

## 为什么使用 Gofa

### 显式错误与缺值

- 函数用 `throws` 显式声明错误契约。调用失败时自动向上传播，也可用 `catch` 恢复或 `throw` 返回错误。
- `T?`、`nil`、`if let`、`?.` 与惰性求值 `??` 区分“有效零值”和“缺失值”，禁止嵌套可选被静默压平；Go 可空类型（指针、接口、切片、映射、通道、函数值）保持 Go 类型与 nil 语义，不自动包装为 `T?`。
- `raw` 不会丢弃同时返回的有效数据与底层 `error`，适合文件和网络等 Go API；Go 单 `error` 返回在值上下文为 `error`，在语句上下文保留 `throws` 检查。
- 迁移友好的语言便利项：顶层 `const`、rune 字面量、字符串 `.bytes()`/`.runes()`、开放切片、元组返回/解构（含 `throws` 元组）、`impl` 方法块、条件 `for`/`break`/`continue`、`else if` 与支持块分支的 `match`、插值内嵌字符串字面量与 `defer discard f()`。

### 清晰的类型、可变性与控制流

- `pub` 函数必须声明返回类型，私有函数可在安全时推导结果类型。
- 无限循环可写 `for { ... }`，兼容 `loop { ... }`。`try` 可用作普通标识符。参见[从 Go 迁移](docs/Go-Migration.md)。
- `let` 声明不可变绑定，`var` 和 Go 风格的 `x := 1` 声明可变局部变量。`mut` 在函数签名和调用处标明对调用方变量的修改。
- 支持结构体、接口、泛型、枚举载荷、穷尽 `match`、Lambda、列表/Map 集合操作、通道、`go`、`select`、`defer` 和测试/断言。
- 类型检查和独立控制流检查在生成 Go 之前报告多处带源码位置的诊断。

### 真实可用的 Go 互操作

开发版支持用 `...args` 调用 Go 可变参数方法。[标准库示例](docs/Standard-Library.md) 展示了按分计算金额、区分 JSON 缺键和 null，以及直接在 Gofa 中扫描 SQL 行和管理事务。


- 直接依赖 `go.mod` 中的第三方 Go 模块，支持本地 `replace`、`go.sum`、Go 包别名和批量 `go list` 导出加载。
- 支持活动 `go.work` 工作区、工作区 `use`/`replace`、模块级或工作区级 `vendor`（`go work vendor`），并在临时构建模块与缓存键中保持相同的依赖布局。
- 跨模块 Gofa 包通过完整导入路径 `import gofa "example.org/lib/util"` 直接导入 Gofa 源码，复用 Go 模块版本、MVS、`replace`、工作区覆盖与离线 vendor；`gofa tidy`/`gofa vendor` 会保留仅在 `.gofa` 中使用的 Go 依赖并生成可校验差异，避免直接 Go 命令误删。
- 支持调用 Go 泛型函数与使用泛型 Go 类型，可从实参、函数值与 Lambda 回调推导类型实参；以 Go 接口为约束的 Gofa 类型参数可直接传给 Go 接口参数。
- 本地结构体、枚举、接口、泛型实例和可选类型可作为 Go 泛型类型实参；本地方法可满足 `fmt.Stringer`、`comparable` 以及多方法 Go 接口约束（以显式结构体方法实现）。
- Gofa 顶层函数、函数值、结构体方法值和 Lambda 可适配任意**单方法 Go 接口**，包括 `http.Handler`、`http.HandlerFunc` 及自定义 `Handler`/`Writer` 回调；Go 结构体函数字段、函数返回值等 Go 函数值也可直接调用。
- 支持 `*T` 指针类型和跨包 Go 外部类型身份；推断到的 Go 类型自动导入对应包，未使用 Go 导入与测试失败映射回 `.gofa` 源位置。
- 生成 Go 包可供 Go 调用方使用，保留公开函数、结构体、枚举和方法的 Go 导出形式；公开 Gofa 可选值表示为导出的 `GofaOption[T]`，提供 `GofaUnwrap`/`GofaMakeOption`/`GofaSome`/`GofaNone` 等边界辅助，Go 调用方可直接命名和操作。

### 可验证且有工具链支撑

- CLI 提供 `check`、`fmt`、`emit`、`build`、`run`、`test`、`lsp`、`init`、`version`、`tidy`、`vendor`、`cache`。
- 编译器、内嵌标准库、LSP 与 VS Code 扩展的统一版本对应由 `internal/version` 提供，当前 Beta 预览版本为 `0.0.14-beta`，预览期采用 `0.0.x-beta` 版本线；只有经真实使用验证且负责人有把握时才提升第二位（次版本号）；`gofa version --json` 输出对应关系，`scripts/local_toolchain.py` 生成本地安装包并验证安装、升级、回退和卸载。详见[版本对应与本地安装](docs/Versioning.md)。
- 生成后仍执行 `go/types` 最终校验，主要示例保留 golden Go 快照。
- LSP 支持增量包缓存（包含失败诊断）、按文件内容增量符号索引、类型感知补全、hover 推导类型、完整 token 范围的诊断、`gofa.unhandled-error` 快速修复、取消恢复与过期诊断保护、符号导航、重命名与格式化。
- 运行时堆栈通过生成 Go 的 `//line` 映射定位到 Gofa 源码；`gofa emit --lines` 输出带源映射的生成 Go，默认 `emit` 仍保持无本地路径的可移植输出。
- `build`/`run` 使用磁盘二进制缓存，`gofa test` 缓存成功测试结果与输出；LSP 复用包级编译结果与 Go 导出信息。
- 仓库自带 HTTP API、SQLite 工单服务、表达式/并发示例、竞态测试和 VS Code 扩展 bridge 测试。

## 不适合什么

Gofa 目前是**实验性语言和编译器项目**，以下场景不适合把 Gofa 作为唯一方案：

- **要求长期稳定语法/工具链承诺的生产核心系统**：语言仍在演进，版本间可能存在语法或边界能力调整，尚不具备成熟语言生态的稳定性承诺。
- **要求变量面板完全隐藏生成临时变量的项目**：`gofa dap` 与 VS Code 调试配置已支持生产入口包和测试进程的 `.gofa` 断点、单步、调用栈与变量查看（需要本机 `dlv`，可由 `GOFA_DLV`/`--dlv` 指定），[测试调试](docs/Diagnostics.md#dap-调试)可按用例筛选，变量列表隐藏数字临时变量、错误传播零值和回调适配器参数，仍可能看到其他生成符号；运行时 panic 堆栈继续定位到 `.gofa` 源文件与行号。
- **依赖完整 Go 泛型与回调边界的项目**：复杂 Go 联合/交叉约束已支持类型集满足性检查、Gofa 泛型运算符推导与指向实参/类型实参的本地化诊断，其余复杂泛型问题仍可能由 `go/types` 最终校验；多方法 Go 接口不能由单个函数/Lambda 适配；可变参数接口方法、Lambda 直接声明 `throws`、泛型接口约束上的回调推导仍有边界。
- **把 Gofa 当成纯 Go 模块直接交给 Go 工具链管理**：Go 工具链不识别 `.gofa` 导入，直接运行 `go mod tidy` 或 `go mod vendor` 可能看不到仅在 Gofa 源码中使用的依赖；请使用 `gofa tidy`/`gofa vendor`（后者当前仅支持独立模块，工作区沿用 `go.work`/`go work vendor`）。任意 CGO 交叉编译环境也未全面验证。
- **要求所有 Gofa 公共类型都成为通用 Go 公共 API 的库作者**：本地类型和可选类型主要用于 Gofa 与 Go 泛型互操作；公开可选值在 Go 边界表示为 `GofaOption[T]`，不承诺任意第三方 Go 库理解其业务含义，面向 Go 的 API 优先使用 `(T, bool)` 或 `(T, error)`。
- **对分配、延迟和生成代码形状极度敏感的底层库**：Gofa 的 lowering 会引入显式临时变量、辅助闭包和可选/集合包装，且没有“零开销抽象”承诺；关键路径应先检查 `gofa emit` 输出并做基准测试。
- **依赖尚未实现的工具能力**：`gofa test` 只缓存成功结果，读取外部环境变量或网络/时间等非确定性测试需加 `--no-cache`；增量分析在包级缓存之上支持跨进程复用生成的 Go 函数（回调适配器和自动导入场景保守跳过），完整调试器和更细粒度 IDE 索引仍待后续里程碑。

## 语言速览

```gofa
import "fmt"
import "strconv"

fn twice(text: string) throws {
    let n = strconv.Atoi(text)
    return n + n
}

fn main() throws {
    let answer = twice("21")
    fmt.Println("你好，Gofa！", answer)
}
```

运行输出 `你好，Gofa！ 42`；把 `21` 换成非法输入时，错误沿 `throws` 传播到入口，写入标准错误并以状态码 1 退出。

更多可运行示例：

| 示例 | 展示内容 |
|---|---|
| [hello.gofa](examples/hello.gofa) | 入口、错误传播、显式 discard |
| [port.gofa](examples/port.gofa) | 公开签名、错误恢复、`wrap` |
| [tasks.gofa](examples/tasks.gofa) | 使用 `std/text` 与 `std/fs` 的任务清单（[tasks-baseline.gofa](examples/tasks-baseline.gofa) 为直接调用 Go 的回归基线） |
| [testsummary](examples/testsummary.gofa) | 汇总 Go 测试事件，演示文件参数、JSON Lines 和错误行号，见[试用记录](docs/Beta-Trials.md) |
| [inventory](examples/inventory/main.gofa) | 清单与批量数据 CLI：解析校验、排序汇总、原子替换输出与失败不覆盖原文件 |
| [orderreport.gofa](examples/orderreport.gofa) | 读取 JSON 配置、导入订单 JSON Lines 并生成统计报告（`std/json`、`std/time`、`std/context`、`std/fs`、`std/env`、`std/os`） |
| [expressions](examples/expressions/main.gofa) | 泛型、接口约束、枚举与 `match`、方法 |
| [pipeline](examples/pipeline/main.gofa) | 通道、`go`、`select`、取消与等待 |
| [api](examples/api) | 本地多包、HTTP 服务、接口与测试 |
| [issueboard](examples/issueboard) | SQLite、UUID、第三方模块与多包服务 |
| [orders](examples/orders) | 订单业务结果枚举、库存接口、数据库故障注入、重试幂等与限购分支 |

主要语法能力：

- 类型：`string`、整数/浮点（含 `float64`/`float32` 字面量与转换）/字节/布尔、定宽整数/浮点短别名与显式数值类型转换（`i32`/`u8`/`f64`/`int8`/`uint8`/`float64` 等）、`List<T>`、`Map<K, V>`、`T?`、函数类型、通道类型、结构体、接口、泛型、枚举；
- 控制流：有值 `if/else` 表达式、`if let`、`for`/`for mut`、区间、`match`（含 `nil`/`Some` 可选模式）穷尽检查、`return`、`defer`、`go`、`select`；
- 错误与缺值：`throws`、`catch`、`throw`、`wrap`、`raw`、`nil`、`?.`、`??`；
- 结构体方法支持声明类型参数，如 `pub fn page<T>(value: T) -> T => value`。调用时可显式指定类型或从实参推断。对其他包返回的值可直接调用其公开方法，如 `store.table().limit(10).page<Order>(order)`，无需额外导入返回类型的定义包。泛型方法不支持默认参数，接口方法不能声明独立类型参数。
- 函数与闭包：泛型函数/结构体/接口约束、Lambda、闭包、`mut` 参数、顶层函数值、默认参数与命名实参；
- 运算符与小数：结构体运算符重载（`operator+`、`operator-`、`operator*`、`operator/`、比较及一元 `-`/`!`）；`std/decimal` 任意精度十进制与显式舍入；
- 模块与测试：`go.mod` 根目录、`import gofa "相对包"` / 跨模块 `import gofa "模块路径/子包"`、`import std "<包名>"`、`_test.gofa`、`test`/`assert` 和 `assert throws`。
- 标准库：`std/text`（裁剪、切分、分行、替换、解析/格式化整数）、`std/bytes`（字节转换、UTF-8 校验、字节查找）、`std/collections`（`groupBy`；集合方法与排序继续由语言内建提供）、`std/io`（文件流式复制、标准输入输出与 `*Context` 可取消版本）、`std/fs`（文件读写、目录、临时目录、错误分类与 `*Context` 可取消版本）、`std/path`（路径拼接/分解）、`std/errors`（错误链判断与文本）、`std/time`（时间点、解析/格式化、时区感知加减与休眠）、`std/env`（环境变量读取/设置/枚举）、`std/os`（进程参数、可执行文件与工作目录）、`std/json`（递归 `Value` 解析/确定性编码与显式取值）、`std/context`（协作式取消/超时）、`std/money`（固定两位小数金额）、`std/decimal`（任意精度小数与舍入）。标准库内嵌在编译器中，命名与版本决议及公开 API 契约见 [标准库预览](docs/Standard-Library.md)。

## 架构

Gofa 编译器是分层管线，I/O、语义检查、lowering 与 Go 后端相互独立：

```text
.gofa 源文件 / 未保存 overlay
        │
        ▼
┌──────────────────────────────┐
│ 解析 parser.go / syntax.go   │  带源码位置的 AST
└──────────────────────────────┘
        │
        ▼
┌──────────────────────────────┐
│ 项目加载 project.go /        │  解析 go.mod、本地 Gofa 包依赖、
│ modules.go                   │  go list 批量加载 Go 导出
└──────────────────────────────┘
        │
        ▼
┌──────────────────────────────┐
│ 语义检查                     │  名称/作用域/声明、类型、控制流、
│ declarations.go              │  Go 泛型与本地合成 go/types 视图
│ semantic.go                  │  (localtypes.go / gogeneric.go /
│ typecheck.go                 │   interop.go / callbacks.go)
│ localtypes.go                │  多处源码诊断
└──────────────────────────────┘
        │
        ▼
┌──────────────────────────────┐
│ Lowering + IR                │  可选值、??/?.、throws/catch/throw、
│ lower.go / ir.go             │  短路、循环、match、回调适配器
│ data.go / collections.go     │  展开为显式临时变量与控制流
│ enums.go / concurrency.go    │
└──────────────────────────────┘
        │
        ▼
┌──────────────────────────────┐
│ IR 优化 optimize.go          │  列表预分配、标量插值
└──────────────────────────────┘
        │
        ▼
┌──────────────────────────────┐
│ Go 后端 emit.go / ir.go      │  渲染 Go 源码、//line 映射
└──────────────────────────────┘
        │
        ▼
┌──────────────────────────────┐
│ 最终验证与格式化             │  go/parser + go/types 兜底校验、
│                              │  gofmt，生成 gofa.go / gofa_test.go
└──────────────────────────────┘
        │
        ▼
临时 Go 模块（保留 go.mod/go.sum/replace 语义）→ Go 工具链 build/test/run
```

关键设计点：

- **诊断优先于生成**：解析、名称解析、类型检查和控制流检查尽量在 Gofa 源码层报告问题；生成 Go 后仍做一次 `go/types` 校验作为最终兜底。
- **独立 IR**：lowering 负责错误传播、可选值、短路、模式匹配和循环等语义展开；Go 后端只渲染结构化 IR，不重新推导 Gofa 语义。
- **合成 Go 类型视图**：为本地结构体、枚举、接口和 `GofaOption[T]` 建立与生成 Go 布局一致的 `go/types` 视图，用于 Go 泛型与约束检查，不产生两套运行时表示。
- **包级与函数级增量缓存**：LSP 检查器按包文件内容/overlay、本地依赖递归指纹、`go.mod`/`go.sum`、模块名和实际纳入的测试文件缓存成功与失败结果；包内未修改函数可跨进程复用生成的 Go、导入与辅助代码，结果类型来自本次检查，包声明、依赖或函数推断结果变化会使相关缓存失效；hover 类型和补全复用同一缓存。
- **函数快照**：默认按包启用，128 至 4096 个函数时保存到用户缓存目录。可用 `GOFA_CACHE_DIR` 指定可信目录，`GOFA_FUNCTION_CACHE=on` 允许小包落盘，`off` 单独禁用函数持久化。LSP 不会将未保存的编辑写入快照。
- **磁盘构建与测试缓存**：`gofa build`/`run` 按生成模块内容、模块清单、Go 实际选中的依赖文件、Go 版本与目标环境生成缓存键，原子存取二进制；`gofa test` 还以测试参数和源码模块树（含测试读取的 fixture/数据文件）为键缓存成功结果与输出，失败不缓存，可用 `--no-cache` 绕过，`GOFA_CACHE_DIR` 可覆盖缓存目录。

详细架构、模块职责和扩展点见 [架构说明](docs/Architecture.md)。

## 快速开始

不想从源码构建？直接从 [GitHub Releases](../../releases) 下载已发布的预构建工具链，校验、安装与反馈步骤见 **[Beta 下载与安装](docs/Install.md)**。

环境要求：

- 使用预构建工具链或从源码构建都需要 Go 1.23 或更新版本（Gofa 生成 Go 后调用 Go 工具链构建）；
- SQLite 示例与全仓测试中的 SQLite 相关构建需要 Go 1.26 或更新版本；
- 当前组件统一使用 Beta 预览版本 **0.0.14-beta**（`0.0.x-beta` 版本线），仅在有充分把握时提升次版本号；本机已在 macOS arm64、Go 1.27.1 验证，CI 默认测试 Linux 和 Windows，macOS 可手动勾选，详见[版本对应](docs/Versioning.md)。

从源码构建：

```sh
go build -o bin/gofa ./cmd/gofa

./bin/gofa check examples/hello.gofa
./bin/gofa run examples/hello.gofa
./bin/gofa run examples/port.gofa
./bin/gofa emit examples/hello.gofa
./bin/gofa build -o hello examples/hello.gofa
./hello

./bin/gofa version --json
./bin/gofa init --module example.org/demo /tmp/gofa-demo
(cd /tmp/gofa-demo && "$OLDPWD/bin/gofa" test .)
```

命令说明：

| 命令 | 作用 |
|---|---|
| `gofa check [--lint] [--tests] [--no-cache] <路径...>` | 解析并检查源码/包，不执行程序。加 `--lint` 可查看[错误处理、局部声明和迁移提示](docs/Diagnostics.md#可选静态检查)。目录模式下 `--tests` 先检查生产代码，再加入 `_test.gofa` |
| `gofa fmt [--check] <路径...>` | 逐文件原子替换并保留权限。`--check` 只检查差异，支持 `-` 标准输入 |
| `gofa emit [--lines] [--no-cache] <路径>` | 输出单个包的格式化 Go 源码；`--lines` 附带 `//line` 源映射用于运行时排查 |
| `gofa build [--no-cache] [--replace] [-o 输出] <路径>` | 默认拒绝覆盖已有输出。显式指定 `--replace -o 路径` 时，构建成功后替换已有 Go 二进制 |
| `gofa run [--no-cache] <路径> [-- 程序参数...]` | 构建并运行，保留调用者工作目录。路径后用 `--` 分隔程序参数 |
| `gofa dap [--dlv 路径]` | 通过标准输入输出提供 Debug Adapter Protocol 适配器，使用 Delve（`dlv`，或 `GOFA_DLV`/`--dlv` 指定）调试生成带 `//line` 的 Go 程序，断点与栈帧定位到 `.gofa` 源码 |
| `gofa test [-run 正则] [-failfast] [--race] [--cover] [--no-cache] <路径...>` | 编译并运行 `_test.gofa` 中的 `test`/`assert`，在原始源码目录执行；默认复用内容未变的成功结果；`--cover` 追加按 Gofa 源码行汇总的覆盖率（排除测试文件与编译器生成的辅助函数） |
| `gofa init [--module 路径] [目录]` | 在空目录创建 `go.mod`、格式化 `main.gofa` 与 `main_test.gofa`，拒绝覆盖非空目录 |
| `gofa version [--json]` | 输出编译器/标准库/LSP/VS Code 版本及最低 Go 版本要求 |
| `gofa tidy [--dry-run] [目录]` | 让 Go 依赖整理看见 `.gofa` 导入与 Gofa 源码模块；展示清单差异，dry-run 不改盘，失败回滚 |
| `gofa vendor [--dry-run] [目录]` | 生成 vendor（含 `vendor/__gofa_src` 与 `vendor/gofa-modules.json`），展示差异并支持 dry-run/失败回滚；当前用于独立模块 |
| `gofa cache clean` | 清理 Gofa 函数快照、二进制与测试结果缓存，保留 Go 工具链缓存 |
| `gofa lsp` | 通过标准输入输出提供语言服务器 |

排查构建差异时可用 `--no-cache` 跳过 Gofa 二进制或测试结果缓存的读写。测试依赖外部环境变量、网络、时间或随机数时建议加 `--no-cache`；Go 自身的构建缓存仍然生效。具体行为及边界见 [M11 工程记录](docs/Engineering-M11.md)；跨模块导入、依赖整理和本地安装包见 [M19 工程记录](docs/Engineering-M19.md) 与[版本对应](docs/Versioning.md)。

本地工具链安装包（生成、安装、升级、回退、卸载）：

```sh
python3 scripts/local_toolchain.py package --compiler bin/gofa --output dist/gofa-toolchain-0.0.14-beta.zip
python3 scripts/local_toolchain.py install dist/gofa-toolchain-0.0.14-beta.zip --prefix "$HOME/.local/share/gofa"
"$HOME/.local/share/gofa/bin/gofa" version --json
python3 scripts/local_toolchain.py uninstall --prefix "$HOME/.local/share/gofa"
```

任务清单示例（标准库版本；原 Go 直接调用版保留为 `examples/tasks-baseline.gofa`）：

```sh
(cd examples && ../bin/gofa run tasks.gofa)
```

订单统计报告示例：

```sh
./bin/gofa build -o /tmp/orderreport examples/orderreport.gofa
/tmp/orderreport examples/orderreport-config.json examples/orderreport-orders.jsonl /tmp/report.json
```

标准库预览：

```gofa
import std "text"
import std "fs"

fn main() throws {
    let content = fs.readText("tasks.txt")
    for line in text.splitLines(content) {
        println(text.trimSpace(line))
    }
}
```

`std` 是保留导入前缀，标准包由编译器内嵌 Gofa 源码随编译器发布，不经过 `go.mod` 下载，因此离线构建结果确定。当前提供 `std/text`、`std/bytes`、`std/collections`、`std/io`、`std/fs`、`std/path`、`std/errors`、`std/time`、`std/env`、`std/os`、`std/json`、`std/context`、`std/money` 与 `std/decimal`；每个公开 API 的签名、失败语义、复制/共享规则和 Go 对应关系见 [标准库预览](docs/Standard-Library.md)，命名空间与版本决议见 [M17 记录](docs/Engineering-M17.md)，M18 日常应用包与跨包取消决议见 [M18 记录](docs/Engineering-M18.md)。

API 与工单服务示例：

```sh
cd examples/api
../../bin/gofa check --tests ./...
../../bin/gofa test -race ./...
../../bin/gofa run .
```

```sh
cd examples/issueboard
../../bin/gofa test -race ./...
../../bin/gofa run .
```

`gofa build`/`run`/`test` 只适合可信源码项目。

## Go 互操作与工具链能力

从 `0.0.3-beta` 起可用 [`typeAs<T>(value)`](docs/Go-Migration.md) 从 Go 的 `any` 提取值，或用 [`json.at` 和 `json.size`](docs/Standard-Library.md#stdjson) 读取嵌套响应。见[真实服务迁移与校验结果](docs/Beta-Trials.md)。[标准库](docs/Standard-Library.md) 还提供 `std/dynamic` 数字转换、`std/row` SQL 列读取和 `@json` 结构体映射。这些功能随 `0.0.3-beta` 发布。

- **模块与导入**：`import "github.com/..."` 引用外部 Go 包；`import gofa "相对路径"` 引用项目内 Gofa 包，`import gofa "模块路径/子包"` 直接导入同一模块图/工作区/vendor 中的 Gofa 源码；支持 Go 风格的前置别名（如 `import f "fmt"`）、原有 `as` 别名和 `_` 空白导入。自动发现当前模块所属的 `go.work`，支持 `GOWORK=off`/显式工作区路径、工作区 `replace`、模块级与工作区级 `vendor`；`gofa tidy`/`gofa vendor` 识别仅在 `.gofa` 中使用的依赖，vendor 模式额外保存 `__gofa_src` 与 `gofa-modules.json`。LSP 监测模块清单、`go.work`、`vendor/modules.txt` 及伴随 Gofa 模块源码，支持跨模块定义跳转；VS Code 扩展自动刷新监听范围内的 `.go`、`.gofa` 源码和清单变化。未接入监听的客户端可保存 Gofa 文件刷新诊断。二进制缓存跟踪实际参与构建的工作区、replace 和 vendor 源码。
- **Go 泛型**：支持 Go 泛型函数/类型的显式类型实参、实参推导和返回值使用；本地 Gofa 类型、泛型实例和可选类型可作为 Go 泛型类型实参；以 Go 接口为约束的 Gofa 类型参数可传给 Go 接口参数。
- **接口与回调**：本地结构体方法可显式实现单/多方法 Go 接口及约束，签名/错误尾项不匹配在 Gofa 层诊断；函数值/Lambda 可适配单方法 Go 接口；Go 函数值、结构体回调字段可直接调用；`http.HandlerFunc` 路径保留空值保护。
- **可选值跨包**：公开接口包含可选性的 Gofa 包生成导出类型 `GofaOption[T]` 及 `GofaUnwrap`/`GofaMakeOption`/`GofaSome`/`GofaNone`，跨包参数、返回值、结构体字段与 `List`/`Map` 容器在边界转换；Go 调用方可直接命名、拆包和构造可选实参，但第三方 Go 库不理解其业务含义。
- **Go 返回值与解构**：`n, err := strconv.Atoi(s)` 保留数据和末位错误，`n := strconv.Atoi(s)` 仍要求传播或处理错误。原有 `raw` 写法继续有效。结构体支持按字段名解构、别名和 `_` 忽略（`let { x, y: vertical } = point`）。
- **LSP**：诊断、类型补全（含标准库导入成员与签名详情）、hover、定义/引用/符号导航、顶层函数与局部绑定重命名、格式化；支持 UTF-16 坐标和未保存 overlay。
- **VS Code 扩展**：语法高亮、代码片段、保存诊断、格式化及 LSP 客户端，详见 [编辑器说明](editors/vscode/README.md)。

## 文档导航

- [文档中心](docs/README.md)：文档结构、阅读顺序与维护约定
- [架构说明](docs/Architecture.md)：编译器分层、包模型、IR、缓存、LSP 与扩展点
- [Beta 下载与安装](docs/Install.md)：下载预构建工具链、校验、环境要求、第一个程序与 Beta 反馈入口
- [Gofa 写作指南](docs/Tutorial.md)：**新手从这里开始**——从第一个程序到完整项目的顺序教程
- [语言参考](docs/Language-Reference.md)：已有教程基础后查阅精确语法、类型、控制流、互操作与工具速查
- [Go 迁移对照](docs/Go-Migration.md)：Go 与 Gofa 写法对照、互操作与迁移步骤
- [诊断与故障排查手册](docs/Diagnostics.md)：诊断格式、快速修复、取消恢复、运行时堆栈与生成 Go 定位
- [语言设计草案](docs/Gofa-Design-v0.1.md)：目标语言规范、语法示例与设计取舍
- 工程里程碑记录：
  - [M5 工程化验收](docs/Engineering-M5.md)
  - [M6 独立 IR 与本地泛型互操作](docs/Engineering-M6.md)
  - [M7 增量分析、hover 与构建缓存](docs/Engineering-M7.md)
  - [M8 可选泛型实参、回调推导与失败缓存](docs/Engineering-M8.md)
  - [M9 单方法 Go 接口回调适配](docs/Engineering-M9.md)
  - [M10 Go 工作区、vendor 与模块环境](docs/Engineering-M10.md)
  - [M11 编译正确性与文件安全](docs/Engineering-M11.md)
  - [M12 可靠编辑与语言行为基线](docs/Engineering-M12.md)
  - [M13 共享语义信息](docs/Engineering-M13.md)
  - [M14 用业务程序决定类型和错误模型](docs/Engineering-M14.md)
  - [M15 基础类型、值语义与推导](docs/Engineering-M15.md)
  - [M16 表达式、解构与模式匹配](docs/Engineering-M16.md)
  - [M17 标准库最小闭环](docs/Engineering-M17.md)
  - [M18 日常应用与 Go 互操作](docs/Engineering-M18.md)
  - [M19 项目、依赖与可安装工具链](docs/Engineering-M19.md)
  - [M20 诊断、编辑器、调试与学习路径](docs/Engineering-M20.md)
  - [M21 真实工作负载与 Beta](docs/Engineering-M21.md)
  - [Beta 候选冻结清单](docs/Beta-Candidate.md)
  - [标准库预览](docs/Standard-Library.md)
  - [版本对应与本地安装包](docs/Versioning.md)
- [VS Code 扩展](editors/vscode/README.md)

## 实现状态与当前边界

已实现：单文件与多包编译、跨包泛型与公开枚举、接口/闭包/defer/raw、通道与 `select`、HTTP/SQLite 示例、代码生成快照、CLI、LSP、hover 类型、包级与函数级增量缓存、DAP 调试适配器（Delve 后端）、按文件增量符号索引、失败诊断缓存、构建二进制缓存、测试结果缓存、Gofa 源码级覆盖率、Go 工作区（`go.work`）与模块/工作区 `vendor` 支持、跨模块 Gofa 源码导入与离线 vendor、`init`/`version`/`tidy`/`vendor` 项目工具、统一开发占位版本对应与本地校验安装包、VS Code 扩展与快速修复、诊断范围/取消恢复、运行时堆栈 Gofa 源定位与 `emit --lines`、可运行文档示例、Go 泛型/单方法接口/多方法显式接口互操作，以及随编译器发布的内嵌标准库（`std/text`、`std/bytes`、`std/collections`、`std/io`、`std/fs`、`std/path`、`std/errors`、`std/time`、`std/env`、`std/os`、`std/json`、`std/context`、`std/money`、`std/decimal`）。

仍未完成或需要谨慎使用：

- 重命名支持非入口顶层函数、形参和局部绑定，能区分同名声明并更新插值。名称冲突、引用改指或受影响包检查失败时整体拒绝。方法与字段、类型支持同包及跨包定义/引用导航，但不在自动改名范围内；文档和工作区符号以及可检查源码的补全覆盖与导入补全使用同一份编译器绑定，残缺或检查失败时回退词法索引。详见 [M13](docs/Engineering-M13.md)。解析嵌套深度和单条表达式链各限制为 256，超限时请拆分为局部表达式。详见 [M12 资源与兼容性说明](docs/Engineering-M12.md)。

- 多方法 Go 接口由单个函数/Lambda 自动适配、可变参数接口方法、Lambda 直接声明 `throws`、泛型接口约束上的回调推导；
- 跨进程函数缓存仅复用代码生成结果，仍需语义检查；调试适配器依赖外部 Delve（`dlv`），支持入口包及测试进程的断点、单步、变量和调用栈；
- `gofa vendor` 的工作区级支持（当前独立模块可用，工作区继续使用 `go.work`/`go work vendor`）；任意 CGO 交叉编译环境，以及 workspace vendor 中使用 `../` 等越出临时模块目录的相对 `replace` 布局；单文件编译命令只处理标准库/Go 导入，含 `import gofa` 的项目请使用目录包命令；
- 标准库已提供按包独立版本元数据（`standardLibraryPackages`），但尚不支持公开的按包版本选择/独立下载升级、嵌套标准包、标准库声明的源码定义跳转与重命名；`std/json` 的严格解码将缺失的可选字段和 null 都映射为 nil；`std/context` 的可取消文件/流 I/O 在块边界检查取消，不强制中断阻塞的系统调用；跨包可选值尚未覆盖公开接口方法签名或枚举载荷；标准库流接口当前以文件路径和标准流为主，尚未公开通用 Go `io.Reader`/`io.Writer` 适配；
- 语言设计草案中尚未落地的新语法提案；
- 可选类型跨 Go 边界以导出的 `GofaOption[T]` 具名包装传递，第三方 Go 库无法直接理解其语义；
- 独立类型与控制流阶段可收集多个诊断，但语法阶段和部分生成阶段仍报告首个错误；
- 公开 Beta 通过 GitHub Releases 分发预构建工具链；VS Code Marketplace 发布暂缓（压缩包内附本地 VSIX，仅验证手动安装）。Windows 短测试与路径/链接/replace 专项已由 CI 实际跑通，完整回归仍在 Linux CI 执行，发布前建议在目标 Windows 机器再用本地安装包验收一次。

## 开发与全量回归

```sh
go build -o bin/gofa ./cmd/gofa
go vet ./...
go test -race -count=1 ./...
./bin/gofa check ./...
./bin/gofa check --tests ./...
./bin/gofa fmt --check ./...
(cd examples/api && ../../bin/gofa test -race ./...)
(cd examples/issueboard && ../../bin/gofa test -race ./...)
(cd examples/orders && ../../bin/gofa test -race ./...)
(cd examples/inventory && ../../bin/gofa test -race ./...)
node editors/vscode/bridge.test.js "$PWD/bin/gofa"
GOOS=windows GOARCH=amd64 go test -c -o /tmp/gofa-compiler.test.exe ./internal/compiler
```
本地安装包生命周期由 `go test ./cmd/gofa` 中的 `TestLocalToolchainPackageInstallUpgradeRollbackUninstall` 使用真实打包脚本验证，不需要额外手工命令。

GitHub Actions（[`.github/workflows/ci.yml`](.github/workflows/ci.yml)）在 push、PR 和手动触发时运行最低 Go 1.23、Linux 和 Windows 短测试、Go 1.26+ SQLite 示例与稳定版全量回归，并取消同一引用上过期的运行。需要验证 macOS 时，在 Actions → CI → Run workflow 中勾选 **Include macOS short tests**。

项目采用 [MIT 许可证](LICENSE)。

2026-12-29 的[两轮健壮性审核](docs/Engineering-M19.md#两轮健壮性审核与跨平台验证)覆盖了失败恢复、跨包可选值、文件复制和工作区重命名等问题。修复提交 `40fe6ce` 的 [6 项 CI 任务全部通过](https://github.com/qiudaozhang/gofa/actions/runs/52422760571)。

新增语言或编译器行为时，应同时补充运行时/诊断测试、必要的 golden 快照、对应工程记录文档，并保持全量回归通过。文档中标记为 `gofa runnable` 的完整示例由 `internal/compiler/docs_test.go` 在常规 `go test ./...` 中自动编译运行，输出与紧随的 `text runnable-output` 块比对。
