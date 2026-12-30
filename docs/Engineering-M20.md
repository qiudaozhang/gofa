# M20 诊断、编辑器、调试与学习路径

[路线图](Roadmap.md) · [架构](Architecture.md) · [上一阶段](Engineering-M19.md) · [诊断手册](Diagnostics.md) · [入门教程](Tutorial.md)

## 20.1 诊断位置与修复建议

- **完整 token 范围**　[`internal/compiler/diagnostics.go`](../internal/compiler/diagnostics.go) 新增 `Extent`：从诊断起始列扫描标识符、数字、带引号字符串或单个运算符，CLI 下划线覆盖整个 token，LSP 诊断范围使用 UTF-16 长度并覆盖完整 token（多字节字符和插值文本保持正确）。`Explain` 对 `gofa.unhandled-error` 追加 `try`/`discard` 提示。
- **LSP 快速修复**　[`internal/lsp/server.go`](../internal/lsp/server.go) 声明 `codeActionProvider` 并实现 `textDocument/codeAction`：对 `gofa.unhandled-error` 返回 `quickfix`，在诊断起点插入 `try ` 或 `discard `，附带原诊断信息与精确 `WorkspaceEdit`；未知或不安全推导的修复不返回。VS Code 扩展注册 `CodeActionProvider` 并转换为 `WorkspaceEdit`；桥接测试验证应用快速修复。
- **诊断文档**　新增[诊断与故障排查手册](Diagnostics.md)，列出常见诊断类型、LSP 符号标识、修复示例，以及运行时堆栈和生成 Go 的定位流程。
- **增量符号索引**　[`internal/lsp/symbols.go`](../internal/lsp/symbols.go) 的 `scanCached` 以路径、模块根和内容 SHA-256 缓存词法扫描结果；未修改文件（含未保存 overlay）在后续请求中复用，只重新扫描被修改的文档或磁盘文件。`workspace/didChangeWatchedFiles` 清空缓存。测试 `TestIndexRescansOnlyChangedFile` 断言首次扫描 3 个文件、未改动请求 0 次重扫、修改 overlay 与磁盘文件各只重扫 1 个文件。

## 20.2 取消、恢复与五步协议测试

- **取消与过期诊断保护**　`diagnose` 在检查循环和发布前检查上下文取消；发布前确认文档版本未变化，过期 `didChange`（版本号不大于当前版本）被忽略，避免取消后的旧结果覆盖新诊断。
- **协议测试工具**　新增 [`internal/lsp/session_test.go`](../internal/lsp/session_test.go)，通过真实 `Serve` 管道驱动 JSON-RPC 帧、通知、请求与 `$/cancelRequest`，并按顺序记录 `publishDiagnostics`。
- **中断与恢复**　`TestInterruptedRequestKeepsOverlayAndNewerDiagnostics` 用假 `go` 命令阻塞一次未缓存的 Go 元数据查询（悬浮第二个未打开文件上的 `strings.TrimSpace`），在请求进行中发送 `$/cancelRequest` 并立即通过 `didChange` 修改未保存的 `main.gofa`：
  1. 进行中的请求返回 `-32800`；
  2. 新版本得到 `missingValue` 诊断，取消不影响后续编辑处理；
  3. 修复后版本得到空诊断；悬浮仅存在于未保存 overlay 中的局部变量返回 `int`，证明 overlay 保留；
  4. 较早版本的 `didChange` 不再发布诊断，且版本 4 之后没有更旧版本诊断被发布。
- **五步录制协议测试**　`TestFiveStepProjectProtocol` 在真实协议上串起：新建两包与外部 Go 模块项目 → 跨包重命名（应用 `WorkspaceEdit` 到两个未保存文档）→ 修改外部依赖并发送 watched-files 通知得到 `gofa.semantic-error` → 在 overlay 引入第二个类型错误并收到 `gofa.semantic-error` → 修复依赖与 overlay、保存后 `go run` 得到期望输出 `9`。

## 20.3 运行时堆栈与生成 Go 定位

- **映射生成 Go**　[`internal/compiler/emit.go`](../internal/compiler/emit.go) 在保留既有干净可移植 `source` 的同时生成 `mapped`：保留类型检查阶段使用的 `//line` 指令，并把相对用户源路径规范为绝对路径（嵌入式标准库保持虚拟 `std/...` 路径）。指令必须位于第 1 列，因此 mapped 源码不经过会缩进注释的 `gofmt`；默认 `gofa emit` 和 golden 快照仍输出原本的干净 Go。
- **构建/运行/测试使用映射**　`Project.WriteMapped` 写入 mapped Go 供 `gofa run`/`build`/`test` 编译；`Project.Write` 保持原行为。`gofa emit --lines` 输出带 `//line` 的同一版本源码；默认 `emit` 仍不含本地路径。
- **验证**　`TestRuntimePanicMapsToGofaSource` 在生成 Go 中制造索引越界 panic，断言堆栈包含 `<temp>/main.gofa:3` 与 `:6`、不出现 `gofa.go`；`TestRuntimeStackLocatesGofaSourceAndEmitLines` 通过真实 CLI 验证 `gofa run`、`gofa build` 后从另一目录运行、二进制缓存复用以及 `emit --lines` 的源映射。`TestMappedSourceLineDirectives` 检查 clean 输出不泄露路径、mapped 输出包含 `//line`。
- **边界**　`//line` 映射属于调试信息；二进制缓存键包含 mapped 模块内容，因此源码路径变化会使缓存失效。目前没有完整 DAP；panic/运行时错误可定位源码，普通 Go 调试器断点体验仍作用于生成 Go。

## 20.4 学习文档与可运行文档示例

新增：

- [入门教程](Tutorial.md)：安装、第一个程序、变量/函数/类型、错误处理、可选值、结构体/枚举/模式匹配、集合与标准库、项目测试、编辑器与后续阅读。
- [语言参考](Language-Reference.md)：当前实现的导入、声明、类型、表达式、控制流、错误/可选值、泛型/接口、集合方法、Go 互操作、命令工具及未实现清单。
- [Go 迁移对照](Go-Migration.md)：Go/Gofa 语法与语义映射表、错误处理与可选值对照、结构体/枚举/匹配示例、Go 互操作与迁移步骤。
- [诊断与故障排查手册](Diagnostics.md)：诊断格式、符号标识表、常见错误修复、LSP 快速修复、取消/恢复行为、运行时堆栈与 `emit --lines` 使用、数据安全说明。
- 标准库索引继续由[标准库预览](Standard-Library.md)承担，已从教程、语言参考和诊断文档交叉链接。

`internal/compiler/docs_test.go` 的 `TestDocumentedRunnableExamples` 扫描 `docs/*.md` 中所有 ` ```gofa runnable ` 代码块，使用真实编译器与 Go 工具链编译运行，并与紧随的 ` ```text runnable-output ` 块逐字节比较；当前覆盖教程、语言参考和 Go 迁移对照共 10 个完整示例。文档维护约定已写入 [docs/README.md](README.md)。CI 的常规 `go test ./...`（含最低 Go 1.23 短测试、跨平台短测试与稳定版全量回归）都会执行该测试。

## 20.5 完整 DAP 调试的投入选择（已决定：A）

> 2026-12-30 注：项目负责人已要求启动完整 DAP 等延期工具链项；方案 B 初版已通过 `gofa dap`（Delve 后端）实现，见[诊断手册](Diagnostics.md#dap-调试)与[架构说明](Architecture.md)。以下保留当年方案 A 的决定与复审材料。

M20 已交付最低调试路径：运行时 panic 堆栈定位 `.gofa` 源码，`gofa emit --lines` 找到对应生成 Go 并可复现问题。2026-12-29 项目负责人确认：**1.0 前采用方案 A，不投入完整 DAP 适配器**。理由：当前真实项目反馈集中在 Go 互操作、诊断定位与语言细节；方案 A 已能定位运行时错误，生成 Go 可直接用 Go 工具链调试，避免引入 `dlv`/DAP 协议依赖、变量映射和跨平台维护成本。方案 B 保留为后续选项，复审条件见下表；以下保留选择材料。

| 方案 | 最小体验与当前结果 | 成本与风险 | 建议 |
|---|---|---|---|
| **A · 维持最低调试路径**（当前已实现） | `gofa run`/`test` 的 panic 堆栈直接显示 `.gofa:行号`；`emit --lines` 对照生成 Go；M20 测试与文档已验证。无断点/单步/变量查看，用户可在生成 Go 上使用 Go 调试器。 | 已支付：mapped 源与源映射、文档、测试。后续维护成本低；Go 生成变化只需保持 `//line`。 | **推荐 1.0 前先维持 A**，用 M21 真实工作负载收集是否因缺少断点/变量查看而无法定位问题的证据，再决定是否投入 B。 |
| **B · 完整 DAP 适配器** | 目标：在 `.gofa` 源码设置断点、单步、变量查看、调用栈；需要把 Gofa 源位置映射到生成 Go 行（已有 `//line` 基础），并通过 `go build -gcflags=-N -l` 或 `dlv` 一类后端驱动。当前无实现、无实测延迟/兼容性数据。 | 需要新增 DAP 协议服务器、调试构建开关、源码-生成行双向映射、变量/表达式显示规则、VS Code 调试配置、跨平台后端依赖（可能引入 `dlv` 或 `go` 调试符号约束）以及大量集成测试；生成 lowering 的临时变量会暴露给用户。 | 若 M21 真实项目必须依赖断点调试才能完成任务，再以隔离原型测量启动延迟、断点命中与变量映射后再决定投入。 |

**决定与复审条件**：本阶段不引入 DAP 依赖或改变 VS Code 扩展的调试承诺。**复审条件**：M21 工作负载中出现仅靠堆栈与生成 Go 无法定位的缺陷（例如需要观察循环中值变化或并发交错），或外部试用明确把断点调试列为阻塞项，再以隔离原型评估方案 B。

## 20.6 真实项目反馈与 Go 互操作语义（2026-12-29）

真实项目试用在 Go 互操作、诊断定位和语言细节上暴露了 9 类问题。本轮修复并固定以下语义：

- **Go 边界保留 Go nil 语义**：Go 返回的指针、接口、通道和函数值不再自动包装成 Gofa `T?`；`T?` 只表达 Gofa 自身显式可选值。Go 指针/接口可与 `nil` 比较或赋值，`?? throw` 不再用于 Go 指针返回值。理由：桥接包装会让真实项目大量 `?? throw` 与 Go nil 检查失效，且 `*sql.DB` 等跨包类型身份与 nil 行为应直接沿用 Go。迁移：删除 Go 指针/接口返回值上的 `?? throw`，需要空指针保护时写显式 `== nil` 检查。
- **Go 单 `error` 返回按上下文区分**：`let e = helper.Err()`、`throw fmt.Errorf(...)` 等值/`throw` 上下文把单 `error` 结果作为 `error` 值；`try helper.Close()`、`discard` 及直接语句继续按 `throws` 规则检查，未处理仍报 `gofa.unhandled-error`。理由：单 `error` API 经常用于构造错误对象，同时保留语句调用的显式失败检查。
- **类型与语法**：支持 `*T` 指针类型；Go 外部类型递归登记并跨包共享身份（修复 `*sql.DB` 参数类型不匹配）。
- **自动导入**：调用返回的 Go 类型只在实际生成文本引用其限定名时自动导入（避免为中间表达式导入未使用的 `net/url`）。
- **诊断与测试定位**：生成 Go 的未使用导入错误映射回 `.gofa` 导入位置；`gofa test` wrapper 的 `//line` 映射让测试 `throw`/panic 直接显示 `_test.gofa` 行号。
- **方法值回调**：Gofa 记录方法值（如 `app.hello`）可传给 `http.HandleFunc` 等 Go 回调；指针接收者参数 `*http.ServeMux` 可正常传递。
- **标准库便利函数**：`std/text` 新增 `toLower`、`toUpper`、`join`、`index`、`trimPrefix`、`trimSuffix`、`runeCount`，API 见[标准库索引](Standard-Library.md)。
- 已同步迁移内嵌标准库 `fs`/`io`/`time`、示例和既有测试；新增回归测试位于 [`internal/compiler/m20_feedback_test.go`](../internal/compiler/m20_feedback_test.go)。

## 20.7 语言便利项补齐（2026-12-29）

反馈中核实并补齐的语言便利项：

- **顶层 `const`**：`const name = expr`、`const name: T = expr`、`pub const`；常量表达式类型检查、递归/重名诊断、跨 Gofa 包公开常量可引用；生成 Go `const`，私有名称保持不导出。
- **rune 字面量**：支持 `'a'`、转义与 Unicode rune，默认类型 `rune`，可上下文定到数值类型，可用于 `match` 字面量模式。
- **字符串方法**：`string` 支持 `.bytes() -> List<byte>`、`.runes() -> List<rune>`、`.byteLen() -> int`（`len()` 继续返回字节长度）；与 `std/text` 的字符串函数配合使用。
- **开放切片**：支持 `xs[i..<j]`、`xs[i..]`、`xs[..<j]`、`xs[..]`，同时适用于 `string` 和 `List<T>`；空边界保留 Go 切片语义。
- **元组返回与解构**：支持 `-> (A, B)` 返回类型、`return (a, b)`、推断返回元组、结构体方法元组返回，以及 `let (a, _) = f()` 解构；元组首版仅用于函数返回与解构，不支持 `throws` 元组结果或作为一等值。
- **插值内嵌字符串字面量**：`"${text.trimSpace("  hi  ")}"` 可直接书写未转义字符串；同时兼容旧的 `\"` 转义写法、嵌套 `{}`、原始字符串与注释，插入表达式位置继续映射到 `.gofa` 源。
- **`defer discard f()`**：延迟调用丢弃返回值并显式忽略错误，补全清理路径；原有 `defer try f() catch err {}` 保留。
- 原始字符串字面量同时加入表达式与 `match` 支持。

仍未实现的语言便利项：`any` 到具体类型的动态转换。该操作需要明确运行时失败/默认值语义，暂留待真实用例决定。回归测试位于 [`internal/compiler/m21_language_test.go`](../internal/compiler/m21_language_test.go)。

## 验证

在最终代码上执行：

- `go build -o bin/gofa ./cmd/gofa`
- `go vet ./...`
- `go test -race -count=1 ./...`
- `./bin/gofa check ./...`
- `./bin/gofa check --tests ./...`
- `./bin/gofa fmt --check ./...`
- `examples/api`、`examples/issueboard`、`examples/orders` 的 `../../bin/gofa test -race ./...`
- `node editors/vscode/bridge.test.js "$PWD/bin/gofa"`
- `GOOS=windows GOARCH=amd64 go test -c`（`internal/compiler`、`internal/lsp`、`cmd/gofa`）与 `GOOS=windows GOARCH=amd64 go build -o /tmp/gofa.exe ./cmd/gofa`

新增测试位于 [`internal/compiler/m20_test.go`](../internal/compiler/m20_test.go)、[`internal/compiler/m20_feedback_test.go`](../internal/compiler/m20_feedback_test.go)、[`internal/compiler/m21_language_test.go`](../internal/compiler/m21_language_test.go)、[`internal/compiler/docs_test.go`](../internal/compiler/docs_test.go)、[`internal/lsp/m20_test.go`](../internal/lsp/m20_test.go)、[`internal/lsp/session_test.go`](../internal/lsp/session_test.go) 与 [`cmd/gofa/m20_test.go`](../cmd/gofa/m20_test.go)。

### 验证结果

2026-12-29 在 macOS arm64、Go 1.27.1 上执行：

| 命令 | 结果 |
|---|---|
| `go build -o bin/gofa ./cmd/gofa` | 通过 |
| `go vet ./...` | 通过 |
| `go test -count=1 ./...` | 通过（`cmd/gofa`、`internal/compiler`、`internal/lsp`、`internal/version`） |
| `go test -race -count=1 ./...` | 通过（含取消/恢复协议测试、五步协议测试与 CLI 堆栈测试的竞态检测） |
| `./bin/gofa check ./...`、`./bin/gofa check --tests ./...`、`./bin/gofa fmt --check ./...` | 通过 |
| `examples/api`、`examples/orders`、`examples/issueboard` 的 `../../bin/gofa test -race ./...` | 全部通过 |
| `node editors/vscode/bridge.test.js "$PWD/bin/gofa"` | 通过（新增快速修复应用断言） |
| `GOOS=windows GOARCH=amd64 go test -c`（compiler/lsp/cmd）与 `go build ./cmd/gofa` | 交叉编译通过 |
| 2026-12-29 反馈修复后全量回归（`go vet`、`go test`、`-race`、CLI 检查/格式化、三个示例、bridge、Windows/Linux 交叉编译） | 全部通过；`m20_feedback_test.go` 的 7 个回归测试通过 |

文档示例测试 `TestDocumentedRunnableExamples` 在本次 `go test` 中逐个编译并运行了 10 个 `gofa runnable` 示例，全部输出与 `text runnable-output` 一致。
