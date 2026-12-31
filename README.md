# Gofa

[![CI](https://github.com/qiudaozhang/gofa/actions/workflows/ci.yml/badge.svg)](https://github.com/qiudaozhang/gofa/actions/workflows/ci.yml)

Gofa 是一门以 **Go 为编译目标**、强调**显式失败处理**与**清晰 Go 互操作**的静态语言。源码经过独立解析、语义检查、lowering/IR 和 Go 后端生成可读 Go 代码，再由 Go 工具链构建、测试和运行。

当前版本为 `0.0.14-beta`，实现范围覆盖 M1–M21。最新变更见 [Beta 0.0.14 说明](docs/Beta-0.0.14.md)。第一次写 Gofa 请从 [写作指南](docs/Tutorial.md) 开始。

## 目标

- 让函数签名和调用点明确表达“是否失败、是否缺值、是否修改参数”；
- 保留 Go 运行时、模块生态、工具链和第三方库，同时提供更紧凑的数据与错误处理语法；
- 生成可检查、可对照的 Go 代码，并继续由 `go/types` 做最终校验。

## 主要特性

- **显式失败与缺值**：`throws`/`catch`/`throw` 表达错误；`T?`、`nil`、`if let`、`?.` 和 `??` 表达缺值。Go 可空类型保持 Go 类型与 nil 语义，不自动包装为 `T?`。`raw` 保留有效数据与底层 `error`。
- **类型与控制流**：`let`/`var`/`:=`、`mut`、结构体、接口、泛型、枚举载荷、穷尽 `match`、Lambda、列表/Map、通道、`go`、`select`、`defer`、`test`/`assert`。
- **Go 互操作**：直接调用 Go 函数、方法、字段、常量和泛型；支持 Go 工作区与 vendor；单方法 Go 接口可由函数或 Lambda 适配，多方法接口通过显式结构体方法实现；`GofaOption[T]` 是公开可选值的稳定 Go 边界。
- **工具链**：`check`、`fmt`、`emit`、`build`、`run`、`test`、`lsp`、`dap`、`init`、`version`、`tidy`、`vendor`、`cache`；支持增量缓存、源码覆盖率、诊断、导航、重命名与调试。
- **内嵌标准库**：`text`、`bytes`、`collections`、`io`、`fs`、`path`、`errors`、`time`、`env`、`os`、`json`、`context`、`money`、`decimal` 等，详见 [标准库索引](docs/Standard-Library.md)。

## 不适合什么

- 需要长期稳定语法或成熟语言生态承诺的生产核心系统；Gofa 仍是 Beta 阶段语言。
- 依赖完整 Go 泛型与回调边界的项目：复杂联合/交叉约束仍可能由 `go/types` 最终校验；多方法 Go 接口需要显式结构体方法；泛型接口约束上的回调推导仍有边界。
- 要求第三方 Go 库原生理解 Gofa 可选值的场景：公开可选值在 Go 边界表示为 `GofaOption[T]`，面向 Go 的 API 优先使用 `(T, bool)` 或 `(T, error)`。
- 对分配、延迟和生成代码形状极度敏感的底层库；关键路径应先检查 `gofa emit` 并做基准测试。
- 纯用 Go 工具链管理含 `.gofa` 导入的项目；请使用 `gofa tidy`/`gofa vendor`。任意 CGO 交叉编译环境也未全面验证。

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

运行输出 `你好，Gofa！ 42`；非法输入会让错误沿 `throws` 传播并以状态码 1 退出。

更多示例：[hello.gofa](examples/hello.gofa)、[port.gofa](examples/port.gofa)、[tasks.gofa](examples/tasks.gofa)、[inventory](examples/inventory/main.gofa)、[orderreport.gofa](examples/orderreport.gofa)、[expressions](examples/expressions/main.gofa)、[pipeline](examples/pipeline/main.gofa)、[api](examples/api)、[issueboard](examples/issueboard)、[orders](examples/orders)。

## 架构

```text
.gofa / overlay
    → parse（parser.go / syntax.go）
    → load（project.go / modules.go / environment.go / gofamodules.go）
    → 语义检查（declarations.go / semantic.go / typecheck*.go）
    → lowering + IR（lower.go / data.go / collections.go / enums.go / ir.go）
    → 优化（optimize.go）
    → Go 后端（emit.go）
    → go/parser + go/types 最终校验 → gofmt → 临时 Go 模块
    → go build / test / run
```

- **诊断优先于生成**：解析、名称解析、类型检查和控制流检查尽量在 Gofa 源码层报告；生成后仍用 `go/types` 兜底。
- **独立 IR**：lowering 负责错误传播、可选值、短路、模式匹配和循环等语义展开；后端只渲染 IR。
- **合成 Go 类型视图**：为本地结构体、枚举、接口和 `GofaOption[T]` 建立与生成布局一致的 `go/types` 视图，不引入第二套运行时表示。
- **增量缓存**：LSP 按包与函数内容复用结果；`build`/`run` 和成功测试结果使用磁盘缓存。缓存键覆盖模块、工作区、vendor、工具链与源码变化。
- **公开 Go 边界**：公开函数、结构体、枚举和方法生成 Go 导出 API；可选值统一使用导出的 `GofaOption[T]` 与 `GofaUnwrap`/`GofaMakeOption`/`GofaSome`/`GofaNone` 等辅助。

详细说明见 [架构说明](docs/Architecture.md)；定位边界见 [定位准则](docs/Positioning.md)。

## 快速开始

从 [GitHub Releases](https://github.com/qiudaozhang/gofa/releases) 下载预构建工具链，或将源码构建到 `bin/gofa`：

```sh
go build -o bin/gofa ./cmd/gofa
./bin/gofa check examples/hello.gofa
./bin/gofa run examples/hello.gofa
./bin/gofa test ./examples/api
./bin/gofa version --json
```

环境要求：Go 1.23+；SQLite 示例和全仓 SQLite 测试需要 Go 1.26+。发布工具链详见 [安装指南](docs/Install.md)，版本规则见 [版本对应](docs/Versioning.md)。

常用命令：

| 命令 | 作用 |
|---|---|
| `gofa check [--lint] [--tests] [--no-cache] <路径...>` | 检查源码或包 |
| `gofa fmt [--check] <路径...>` | 格式化或只检查差异 |
| `gofa emit [--lines] [--no-cache] <路径>` | 输出生成 Go；`--lines` 加源映射 |
| `gofa build/run [--no-cache] ...` | 构建或运行，默认拒绝覆盖已有输出 |
| `gofa test [-run 正则] [-failfast] [-race] [-cover] [--no-cache] <路径...>` | 运行 `_test.gofa`，可输出源码级覆盖率 |
| `gofa lsp` / `gofa dap` | 语言服务器 / Delve 调试适配器 |
| `gofa init` / `tidy` / `vendor` / `version` / `cache clean` | 项目与缓存管理 |

## Go 互操作要点

- 支持 Go 模块、`go.work` 工作区、`replace`、vendor 和跨模块 Gofa 源码导入；`import gofa "路径"` 导入 Gofa，`import "路径"` 导入 Go，`import std "包名"` 导入内嵌标准库。
- 支持 Go 泛型函数/类型、接口约束、指针与 nil 语义、Go 函数值和结构体回调字段。Go 返回的 `(T, error)` 可用 `throws` 传播或用显式左值保留错误。
- 公开的 `GofaOption[T]` 提供 `GofaUnwrap`、`GofaMakeOption`、`GofaSome`、`GofaNone`、`IsSome`、`IsNone`、`OrZero` 和 JSON 编解码。
- 生成代码干净输出不含本地路径；`emit --lines` 和运行时堆栈可映射回 `.gofa` 源码。

## 文档

- [文档中心](docs/README.md)：阅读顺序、事实来源与全部文档索引
- [写作指南](docs/Tutorial.md) · [语言参考](docs/Language-Reference.md) · [Go 迁移对照](docs/Go-Migration.md)
- [定位准则](docs/Positioning.md) · [架构说明](docs/Architecture.md) · [标准库索引](docs/Standard-Library.md)
- [诊断手册](docs/Diagnostics.md) · [Beta 候选冻结清单](docs/Beta-Candidate.md) · [发展路线图](docs/Roadmap.md)
- [语言设计草案](docs/Gofa-Design-v0.1.md)（包含尚未实现的提案语法）

## 当前边界

- 多方法 Go 接口由显式结构体方法实现；泛型接口约束上的回调推导、复杂联合/交叉约束仍有 `go/types` 兜底边界。
- 跨包可选值尚未覆盖公开接口方法签名与枚举载荷；标准库暂不支持按包版本选择或独立升级。
- `std/context` 的可取消 I/O 在块边界检查取消，不强制中断阻塞系统调用。
- 单文件命令只处理标准库/Go 导入；含 `import gofa` 的项目使用目录包命令。`gofa vendor` 当前仅支持独立模块。
- Windows 完整回归仍由跨平台短测试和专项覆盖，发布前建议在目标 Windows 机器验收本地安装包。

## 开发与回归

```sh
go vet ./...
go test -race -count=1 ./...
./bin/gofa check ./...
./bin/gofa check --tests ./...
./bin/gofa fmt --check ./...
```

文档中标记为 `gofa runnable` 的示例由 `go test ./...` 自动编译运行并比对输出；新增语言或编译器行为应同时补充测试、必要的 golden 快照和对应文档。项目采用 [MIT 许可证](LICENSE)。
