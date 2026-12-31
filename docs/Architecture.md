# Gofa 架构说明

本文说明 Gofa 编译器的分层、模块职责、数据流、缓存和扩展点。当前语言能力与使用边界见根 [README](../README.md)，目标语言设计见 [语言设计草案](Gofa-Design-v0.1.md)。

## 1. 设计目标

Gofa 以 Go 为唯一编译目标，架构遵循以下约束：

1. **Go 是最终运行时与构建工具链**：不引入独立虚拟机或运行时；生成标准 Go 包，由 Go 工具链执行构建、测试和竞态检测。
2. **语义分层**：解析、名称/声明/类型/控制流检查、降低（lowering）到 IR、IR 优化、Go 渲染、最终校验各自独立。
3. **源码诊断优先**：错误尽量定位回 `.gofa` 源位置；生成后的 `go/types` 错误通过 `//line` 映射回 Gofa 诊断。
4. **互操作显式化**：Gofa 类型与 Go 类型之间的转换、可选值包装、错误映射和回调适配由编译器显式处理，不依赖运行时反射。
5. **可增量编辑**：LSP 复用 Go 导出信息、本地包编译结果与未变函数的生成 Go；CLI 构建缓存避免重复链接。
6. **输出可检查**：`gofa emit` 输出格式化 Go 源码，主要示例保持 golden 快照。

## 2. 总体数据流

```text
源文件 / overlay
    │
    ├── parse (parser.go, syntax.go) ───────────────────────┐
    │                                                       │
    ├── project.Load (project.go) ── go.mod / go.sum ──┐    │
    │        │        └─ environment.go：go.work / vendor │   │
    │        ├── import gofa "x" → 递归加载本地 .gofa 包  │    │
    │        └── import "go/pkg" → modules.go / go list │    │
    │                                                     │    │
    ├── validateProgram (declarations.go, semantic.go) ──┤    │
    ├── checkTypes (typecheck.go + typecheck_*.go)        │    │
    │        ├── localtypes.go：本地声明合成 go/types 视图 │    │
    │        ├── gogeneric.go：Go 泛型实例化与推导         │    │
    │        ├── interop.go / go_boundary.go：Go 类型映射  │    │
    │        └── callbacks.go：单方法 Go 接口回调适配      │    │
    │                                                     │    │
    ├── generate (emit.go) ── lowerer (lower.go, ir.go, ...) │
    │        ├── optimizeIR (optimize.go, ir_walk.go)        │
    │        └── IR 渲染为 Go 源码 + 适配器声明 + //line     │
    │                                                     │    │
    └── go/parser + go/types 最终校验 → gofmt → gofa.go  ◄─┘
                 │
                 └── go build / go test / go run（临时模块）
```

## 3. 分层与模块职责

### CLI 层

| 路径 | 职责 |
|---|---|
| `cmd/gofa/main.go` | 命令入口、参数解析、单文件/项目编译、临时 Go 模块构建、`check`/`fmt`/`emit`/`build`/`run`/`test`/`lsp`/`dap`/`init`/`version`/`tidy`/`vendor` 调度 |
| `cmd/gofa/cache.go` | `build`/`run` 二进制与 `test` 成功结果缓存：缓存目录、键计算、本地 `replace`/工作区模块/vendor 树及源码树哈希、原子存取 |
| `cmd/gofa/coverage.go` | `test -cover` 源码级覆盖率：解析 Go coverprofile、按生成 Go 的 `//line` 映射回 Gofa 文件/行、排除测试与无映射辅助函数并输出汇总 |
| `cmd/gofa/project.go` | `init` 脚手架、`version` 输出、`tidy`/`vendor` 的 `.gofa` 导入投影、临时 Go 包、统一差异输出、清单/vendor 快照回滚与 dry-run、Gofa 源模块 vendoring |
| `internal/version/version.go` | 编译器、内嵌标准库、LSP、VS Code 扩展版本及 Go 版本基线的唯一来源（当前统一 `0.0.14-beta`，Beta 预览期采用 `0.0.x-beta`） |
| `scripts/local_toolchain.py` | 本地可校验安装包构建与安装/升级/回退/卸载，验证逐文件 SHA256SUMS 与侧车校验 |

### 源模型与解析

| 路径 | 职责 |
|---|---|
| `internal/compiler/parser.go` | 递归下降解析器，生成带 `scanner.Position` 的 `program`/`function`/`statement`/`expr` AST，解析类型、表达式、模式、测试与声明 |
| `internal/compiler/syntax.go` | 词法与语法辅助、源位置/字符处理、语法结构 |
| `internal/compiler/type.go` | Gofa 类型模型 `Type`：named/optional/list/map/chan/func/pointer/tuple/void，提供 `String`（Go 语法）、替换、比较与结构查询 |
| `internal/compiler/format.go` | `gofa fmt` 格式化器（缩进、行尾空白、末尾换行） |

### 项目与依赖

| 路径 | 职责 |
|---|---|
| `internal/compiler/project.go` | 查找最近 `go.mod`、目录/文件扫描、`.gofa` 解析、本地包递归加载与循环检测、测试源生成、包级缓存与失败缓存 |
| `internal/compiler/stdlib.go`、`stdlibsrc/` | 内嵌标准库源码（`go:embed`）、`std` 导入加载/缓存、标准包之间传递导入的模块内路径解析、`addStdlibFiles` 收集全部标准包、`__gofa_std/<name>` 生成路径改写与单文件 `CompileStandalone` 项目组装 |
| `internal/compiler/environment.go` | 活动 `go.work` 发现与解析缓存、模块成员校验、workspace/模块 vendor 检测、临时 `go.work`/相对 replace 镜像与 vendor 链接 |
| `internal/compiler/modules.go` | `resolver`、`go list -mod=readonly`/`-mod=vendor -deps -export` 批量加载 Go 导出、统一 `GOWORK`/模块模式、`go/importer` 包身份、临时 `go.mod`/`go.sum` 与相对 `replace` 写入 |
| `internal/compiler/gofamodules.go` | 跨模块 Gofa 源码导入：模块图/工作区/vendor 清单解析、`__gofa_deps/<导入路径>` 生成与缓存、循环检测、vendor Gofa 源加载与 LSP 源目录解析 |
| `internal/compiler/projectimports.go` | 项目工具共享的 `.gofa` 导入扫描（跳过 vendor/隐藏目录/生成目录/嵌套模块） |

模块环境：

- 编译器按 Go 规则确定活动工作区：`GOWORK=off` 禁用，显式 `GOWORK` 使用指定文件，否则从目标目录向上查找 `go.work`；
- 当前模块必须出现在工作区 `use` 列表中，否则报 `gofa.import-unresolved` 并提示 `go work use`；独立脚本（无 `go.mod`）不进入工作区模式；
- 工作区模式只在工作区根检测 `vendor/modules.txt`；普通模块模式在模块根检测；
- `go list`、临时模块构建与测试显式使用 `-mod=readonly`（或 `-mod=vendor`）和对应的 `GOWORK`，不受外部 `GOFLAGS=-mod=mod` 干扰；
- 临时模块在工作区模式生成 `go.work`（当前模块为 `.`，其他 `use` 模块使用绝对路径，保留 `replace`），在 vendor 模式链接或复制原始 vendor，并保持 `go.mod` 与 `vendor/modules.txt` 的 replace 路径一致；
- `Project.Write` 要求空的私有目录，先写生成源码再建立依赖链接。路径冲突直接失败。测试模式先用独立的本地包表检查生产依赖图，再加入测试文件。详见 [M11](Engineering-M11.md)。
- `import gofa "相对包"` 仍以当前模块根解析；完整路径 `import gofa "模块路径/子包"` 按 Go 模块图（MVS 选中的版本、`replace`、工作区 `use`/`replace`、vendor 清单）定位外部 Gofa 源模块。外部 Gofa 包递归编译到调用方生成模块的 `__gofa_deps/<原始导入路径>`，与本地 Gofa 包共享 `compiledPackage` 缓存、类型身份、错误与可选值转换；生成路径和源码指纹都进入包缓存，循环检测覆盖本地与外部包。vendor 模式下从 `vendor/gofa-modules.json` 与 `vendor/__gofa_src` 读取 Gofa 源，缺失时给出 vendor 诊断；
- `import std "<name>"` 在 resolver 中编译内嵌标准包并注册为本地 Gofa 包，生成模块写入保留目录 `__gofa_std/<name>`；用户本地导入禁止占用 `__gofa_std` 与 `__gofa_deps`，标准包与普通 Go 导入、本地 `std/...` 包互不冲突。标准包之间可以再次 `import std`（如 `std/fs`、`std/io` 导入 `std/context`）；resolver 统一以项目模块路径解析标准包，`Project.addStdlibFiles` 把解析期间编译的全部标准包写入生成模块。单文件命令通过 `CompileStandalone` 把标准包源码与其根 `main.go` 一并写入生成模块。

包模型：

- 一个目录一个包，未声明 `package` 的命令目录默认生成 `main`；
- `import gofa "model"` 表示项目内相对模块根的 Gofa 包，`import gofa "example.org/lib/util"` 表示模块图中的外部 Gofa 包；普通 `import "fmt"` / `import "github.com/..."` 表示 Go 包；
- 本地路径相对于最近的 `go.mod` 根解析，根外、保留目录或循环导入被拒绝；外部导入按 Go 模块环境解析并保持类型身份，外部包内相对 Gofa 导入相对于其所属模块根；
- 每个本地或外部生成包写入 `gofa.go`（外部位于 `__gofa_deps/<导入路径>`）；含 `_test.gofa` 的本地包另生成 `gofa_test.go`；
- `cmd/gofa` 的 `tidy`/`vendor` 通过 `projectimports.go` 扫描 `.gofa` 导入，并借助临时 Go 空白导入包让 Go 工具看见仅由 Gofa 使用的依赖；vendor 额外写入 `__gofa_src` 与 `gofa-modules.json`，清单修改有差异输出、dry-run 与失败回滚；
- 同一目录内多个独立入口脚本由 `IndependentCommands` 识别并按独立单文件检查。

### 门面与诊断

| 路径 | 职责 |
|---|---|
| `internal/dap/dap.go` | DAP stdio 适配器：生成映射 Go、构建调试二进制、改写 `launch` 为 Delve `exec` 并代理后端消息；临时模块与二进制会话结束清理 |
| `internal/compiler/check.go` | 对外 `Checker` 门面：`Check`、`Hover`、`CompleteAt`、`GoMembers`，为 LSP 复用 resolver 和包缓存 |
| `internal/compiler/emit.go` | `Compile`/`compileUnit`/`compileUnitProbe` 编译管线入口、`compiler` 状态、Go 源码装配、最终 `go/types` 校验、格式化、`compiledPackage` 构建 |
| `internal/compiler/diagnostics.go` | `Diagnostic`、`DiagnosticList`、符号标识分类、`Diagnostics`/`Explain` 源码片段格式化、panic 诊断恢复 |
| `internal/compiler/symbols.go` | 包内函数、方法、结构体、枚举、接口符号表与冲突检查、跨包公开符号绑定、`compiledPackage` 元数据 |
| `internal/compiler/declarations.go` | 声明校验：公开命名、类型引用、泛型参数数量/约束、重复字段和包级名称、Map 键可比较性 |
| `internal/compiler/semantic.go` | 名称解析、作用域、赋值/控制流/断言/`defer`/`go`/迭代修改等语义检查（独立于类型推导） |
| `internal/compiler/typecheck.go` | 类型检查入口、作用域、声明与函数结果推导 |
| `internal/compiler/calls.go` | 调用解析结果：调用类别、结果与错误传播、Go 签名和逐实参转换计划，供 lowering 直接消费 |

面向编辑器的门面：`check.go`/`completion.go`/`hover.go` 与 LSP 共用编译语义，避免为编辑器维护第二套规则。

### 类型检查与 Go 互操作

| 路径 | 职责 |
|---|---|
| `internal/compiler/typecheck.go` | 类型检查入口、作用域、声明与函数结果推导 |
| `internal/compiler/typecheck_control.go` | 语句、块、循环、`if`/`select`、赋值、解构与返回路径 |
| `internal/compiler/typecheck_expr.go` | 表达式分派、字面量、列表/Map/记录、切片/下标与 `if` 表达式 |
| `internal/compiler/typecheck_operator.go` | 运算符、数值/字面量辅助与可比较操作数 |
| `internal/compiler/typecheck_call.go` | 普通/泛型调用、内建与通道调用、错误恢复与结果传播 |
| `internal/compiler/typecheck_select.go` | 选择器、字段、方法解析与包表达式 |
| `internal/compiler/typecheck_collection.go` | 集合方法与集合回调参数计划 |
| `internal/compiler/typecheck_lambda.go` | Lambda 上下文与回调 Lambda 类型检查 |
| `internal/compiler/typecheck_pattern.go` | `match`、模式绑定与穷尽性检查 |
| `internal/compiler/typecheck_constraint.go` | 可赋值性、接口实现、泛型约束、可比较性与基础类型查询 |
| `internal/compiler/typecheck_go.go` | Go 类型映射、Go 接口参数/约束与 Go 实现检查 |
| `internal/compiler/typecheck_diag.go` | 值兼容性与源码诊断辅助 |
| `internal/compiler/interop.go` | Go ↔ Gofa 类型映射与泛型实例化结果渲染 |
| `internal/compiler/go_boundary.go` | 统一检查 Go 函数、方法和函数值调用，规划参数转换、可空值、尾部错误和多返回值（含 `raw`） |
| `internal/compiler/optionalconv.go` | 跨 Gofa 包的可选值转换：在函数参数/返回值、公开结构体字段和 `List`/`Map` 边界调用生成的 `GofaUnwrap`/`GofaMakeOption` 辅助；不改变包内 `GofaOption[T]` 布局与 golden 输出 |
| `internal/compiler/localtypes.go` | 将本地 Gofa 结构体、枚举、接口与 `GofaOption[T]` 合成为布局一致的 `go/types` 视图，仅用于检查 |
| `internal/compiler/gogeneric.go` | Go 泛型函数类型实参推导/显式实例化、约束/联合模式匹配、Lambda 回调结果类型参数推导 |
| `internal/compiler/callbacks.go` | 单方法 Go 接口适配元数据、签名匹配与诊断、可变参数与 `throws` 适配、适配器声明生成、IR 包装 |
| `internal/compiler/generic.go` | Gofa 自身泛型函数/结构体绑定、推断、约束替换与泛型结果检查 |

合成 `go/types` 视图：

- 本地类型不会生成第二份运行时定义；视图只服务于 Go 泛型约束、接口实现和 `comparable` 检查；
- `GofaOption[T]` 在生成 Go 与合成视图中都表示 `struct { item T; ok bool }`；
- 最终生成的 Go 源码仍通过 `go/types` 检查，保证合成视图与真实声明一致。

### Lowering、IR 与 Go 后端

| 路径 | 职责 |
|---|---|
| `internal/compiler/lower.go` | lowering 入口：语句/表达式求值、作用域、`??`/`?.`、`throws/catch/throw`、循环/条件控制流、Go 函数值/字段调用计划（`callGoValue`）与跨包可选转换接入、代码生成上下文 |
| `internal/compiler/order.go` | 在后续操作数产生语句前保存尚未读取的值，保留无类型常量和短路边界 |
| `internal/compiler/ir_walk.go` | 自底向上遍历 IR，覆盖嵌套控制流、闭包、延迟清理与 Map 键 |
| `internal/compiler/optimize.go` | 在函数 lowering 完成后、Go 渲染前执行列表预分配和标量插值优化 |
| `internal/compiler/ir.go` | 结构化 IR 节点（表达式、语句、`//line` 标记）与 Go 后端渲染器 |
| `internal/compiler/emit.go` | 生成函数骨架、声明、`//line`、最终校验与格式化 |
| `internal/compiler/data.go` | 字面量、记录构造、可选值构造/解构、预期类型转换、import 与辅助函数注入 |
| `internal/compiler/collections.go` | 列表/Map 方法、索引、切片、循环、内置集合辅助函数（`__gofaGet` 等） |
| `internal/compiler/enums.go` | 枚举声明、变体构造/访问、`match` 展开与穷尽分派 |
| `internal/compiler/concurrency.go` | 通道、`go`、`select`、`defer` 展开 |
| `internal/compiler/interop.go` | Go 类型映射和方法辅助 |

每个函数生成完整 IR 后，`optimizeIR` 在一次遍历中执行两个可独立开关的优化。列表预分配要求空列表紧接半开区间循环，循环体直接追加一次且没有其他引用。区间长度溢出、非正或超过 1,048,576 个元素时按需扩容。标量插值保留字符串原值，对整数和布尔值调用 `strconv`，其他类型沿用 `fmt.Sprint`。内部测试可用 `irOptimizations{}` 关闭两项优化。

lowering 负责的语义展开：

- 可选值统一使用导出的 `GofaOption[T]{item, ok}`；`??` 右侧惰性求值；`?.` 只在有效时拆包；
- 标准库源码本身也是 Gofa 包，随用户项目一起经过检查、lowering、IR 与 Go 最终校验；没有独立的运行时或第二套标准库类型规则；
- 跨包可选值在调用/字段/容器边界按 `GofaUnwrap`/`GofaMakeOption` 转换，公开可选值统一表示为导出的 `GofaOption[T]`，并提供 `GofaUnwrap`/`GofaMakeOption`/`GofaSome`/`GofaNone` 等辅助；Go 调用方也可直接使用；
- Go 函数类型变量与 Go 结构体函数字段通过 `callGoValue` 调用，保持 Go 参数转换、错误尾项和可选结果映射；
- 可能失败的调用展开为显式错误检查、零值构造和返回/传播；`catch` 使用显式恢复块而不依赖异常；
- `&&`/`||` 保留短路，条件中的错误检查留在条件内；
- 列表/Map 的 `for`、`for mut`、`enumerated`、区间循环与 `match` 展开为显式 IR 控制流；
- 枚举构造与 `match` 分支直接消费类型检查记录的枚举/变体计划，记录字面量与字段选择直接消费字段、默认值和替换类型计划，不再重查符号表或重做相应诊断；
- 回调适配器（M9）在 lowering 需求时生成 `__gofaAdapterN` 结构体和转发方法；
- 临时变量名 `__gofaN` 编号保持稳定，以维持 golden 快照等价。

### 编辑器与增量缓存

| 路径 | 职责 |
|---|---|
| `internal/compiler/project.go` | 包级缓存键、成功/失败 `cacheEntry`、依赖指纹传播、测试源生成 |
| `internal/compiler/check.go` | `Checker` 跨请求复用 resolver、overlay 检查、hover 查询、Go 成员查询 |
| `internal/compiler/completion.go` | 成员补全：接收者类型推导、探测成员 `_gofaProbe`、类型驱动候选（Gofa 记录/接口/集合/Go 类型） |
| `internal/compiler/hover.go` | `typedSpan` 类型记录、`DisplayType` 格式化、位置 hover 查询 |
| `internal/lsp/server.go` | JSON-RPC stdio 服务、全文同步、诊断发布、补全/格式化/符号等请求分发 |
| `internal/lsp/symbols.go` | 模块索引、消费绑定的文档/工作区符号与作用域补全（残缺源回退词法索引）、hover 集成和类型导航 |
| `internal/compiler/bindings.go`、`internal/lsp/bindings.go` | 编译器记录函数、方法、字段、类型和局部声明与引用，LSP 按声明定位、收集引用并复查重命名后的绑定 |

缓存层次：

1. **Go 导出缓存**：`resolver.exports` 缓存 `go list` 结果与导出文件路径，一次加载供整个编译和请求复用；保存文件/变更通知时清空 Checker。
2. **本地/外部包结果缓存**：键包含包路径、文件内容/overlay、`go.mod`/`go.sum`、活动 `go.work`、`vendor/modules.txt` 指纹、实际纳入的测试文件与依赖递归指纹；外部 Gofa 包键还包含原始导入路径、模块路径/相对目录与递归依赖指纹；命中时直接复用 `compiledPackage`（源码、`typesPkg`、公开符号、枚举/接口/结构体元数据、hover `typeInfo`、测试源码）。
3. **失败诊断缓存**：解析失败在尚未引入依赖时按整组源文件指纹缓存；声明/类型/控制流/生成/最终 Go 校验失败按完整包指纹缓存，内容变化后自然失效。
4. **构建二进制缓存**：`cmd/gofa/cache.go` 以生成模块全部文件、模块清单、构建目标、`go list -deps` 选中的非标准库源码及嵌入文件、模块版本、工具链和目标环境计算 SHA-256，原子写缓存；`GOFA_CACHE_DIR` 可隔离/覆盖缓存目录。
5. **测试结果缓存**：`gofa test` 在二进制缓存键的生成模块、依赖与 Go 环境之外加入 `-cover`/`-race`、测试目标及源码模块树（排除 `.git`、`vendor` 与缓存目录）SHA-256，仅缓存退出码为 0 且输出不超过 16 MiB 的结果，命中时重放输出；源码、fixture 或依赖变化自然失效，`--no-cache` 跳过读写，失败不缓存，`cache clean` 一并清理 `.test` 条目。

6. **函数级快照**：`function_disk.go` 按绝对路径、包名与测试变体定位 `.fn` 文件。编译器标识、声明、依赖和 Go 导出路径共同约束快照的适用范围。每个函数再核对源码摘要、名称、位置等信息。默认仅为 128 至 4096 个函数的包启用。`function_codec.go` 使用原始摘要、变长整数和长度前缀字符串编码，按键排序以稳定输出。只在该包通过检查后才原子替换。校验失败或缓存不可用时重新生成。详见[缓存与性能](Beta-0.0.14.md)。

### 语言服务器与 VS Code

同一次诊断按目录合并普通包的检查，所有打开文件的内存文本一起参与，仍逐文档发布版本化结果。多个独立命令逐个检查。未引入依赖的包可以在解析前命中内容缓存。编辑器使用按文件组织的悬停信息与符号绑定，CLI 不收集这两项。检查模式在生成 Go 通过解析与类型校验后省略格式化与源码映射输出。

M12 将帧读取与串行请求处理分开。读取端按请求 ID 取消工作，处理端独占 Checker 和输出。编译器的 Go 导出与工作区查询继承请求上下文，取消和超时不写失败缓存。成功与失败包结果共用 128 项 LRU。扩展通过 `gofa/watchRoots` 获取目录，合并变更后触发重新诊断。详见 [M12](Engineering-M12.md)。

- 协议：`gofa lsp` 通过 stdin/stdout 传输 LSP JSON-RPC，全文同步，UTF-16 位置换算；
- 诊断：`Checker.Check` 返回结构化 `Diagnostic`/`DiagnosticList`，LSP 逐条发布并映射回打开文档；
- 补全：对不完整成员表达式注入 `_gofaProbe`，复用同一语义检查得到字段/方法候选；
- hover：优先保留顶层声明源码签名，对值、字段、方法与表达式返回 `type: <Gofa 类型>`；
- 符号导航：[M13](Engineering-M13.md) 用编译器绑定处理函数、局部名称、方法、字段和类型的定义、引用与重命名，文档/工作区符号与可检查源码的补全在检查通过时消费同一份绑定、残缺源回退词法索引，Go 包成员提供导出名称补全和签名悬停；M19 起索引通过 `ResolveGofaSourceDir` 递归纳入跨模块 Gofa 源目录，伴随模块修改通过 watched-files 触发诊断刷新，扩展监听模式包含 `*.gofa`；
- 扩展：VS Code 扩展通过 `gofa.compilerPath` 或 `PATH` 启动 `gofa lsp`，静态高亮/片段无需编译器，诊断/格式化在受信任工作区启用。

## 4. 错误模型

- `fail`/`failCode` 通过 panic 携带 `Diagnostic`，由编译器边界 `recoverDiagnostic` 捕获为返回错误；
- 可恢复的多处错误由 `collector` 收集为 `DiagnosticList`，CLI 与 LSP 逐条展示；
- CLI 输出使用 `文件:行:列: error: 信息`，不显示数字编号；LSP 诊断附带稳定的符号 `code`（`gofa.unknown-name`、`gofa.semantic-error`、`gofa.duplicate-declaration`、`gofa.unhandled-error`、`gofa.import-unresolved`、`gofa.non-exhaustive-match`）。无法归类时 `code` 留空，不设兜底编号；
- 生成 Go 后 `go/parser`/`go/types` 错误用 `//line` 映射回 `.gofa` 位置；无法映射的保留 Go 信息；
- `emit` 输出会移除 `//line` 指令，`check`/`build` 临时生成文件保留位置映射供最终校验。

## 5. 构建、测试与运行流程

1. `Project.Load` 递归加载本地与跨模块 Gofa 包并解析 Go 导入；外部包从模块图/工作区/vendor 定位后输出到 `__gofa_deps/<导入路径>`；
2. 每个包独立执行语义检查、lowering、Go 渲染和最终校验；导入符号绑定会按导入方别名重定位外部公开类型限定符；
3. `Project.Write` 生成临时 Go 模块，保留 `go.mod`/`go.sum` 并改写相对 `replace` 为原根绝对路径；工作区项目生成对应 `go.work`，vendor 项目链接/复制原始 vendor 并保持 go.mod 与 `modules.txt` 的路径拼写一致；生成文件路径统一用斜杠校验，兼容 Windows 路径；
4. `gofa test` 生成 `gofa_test.go` 调用 `_test.gofa` 中的 `test`/`assert`，在源码目录执行，使相对文件访问符合开发预期；
5. `gofa build`/`run` 在构建前后计算/命中二进制缓存；`gofa test` 计算/命中成功结果缓存，未命中时仍由 Go 自身构建/测试缓存加速。测试带 `-cover` 时额外输出 Go coverprofile 到临时目录，按生成文件的 `//line` 指令还原生成的 Gofa 行列；无源码映射的编译器辅助函数、标准库虚拟文件和 `_test.gofa` 不计入，按文件汇总可执行 Gofa 行覆盖并随输出一起缓存。

## 6. 当前架构边界与扩展点

- **增量粒度**：包级编译缓存 + 包内函数级生成缓存。函数缓存以包声明摘要（源文件去掉函数体后的内容）、函数自身源码与位置/标志、依赖指纹及包内推断结果类型为键，复用未变函数的生成 Go、导入、helper 与 `wrap` 标记，类型由本次语义检查提供；使用回调适配器或自动导入别名的函数保守跳过缓存；LSP 首次读取可用磁盘快照，后续使用有上限的内存缓存。失败缓存不缓存跨包父级依赖失败汇总，只缓存出错包本身；
- **编辑器 Go 导航**：Go 成员补全/悬停使用导出信息，尚未建立完整 Go 源码索引；
- **回调适配**：单方法 Go 接口由函数/Lambda 适配，支持可变参数方法、错误返回/`(T, error)` 方法及 Lambda 自动传播错误；多方法接口依赖显式结构体方法实现，并在 Gofa 类型检查阶段核对参数、结果和 `throws` 错误尾项；Go 函数值变量/结构体函数字段可直接调用；
- **泛型约束**：Go 接口约束的类型集（联合/交叉、`~` 近似项）由 `go/types` 满足性校验，并映射到出错的实参/显式类型实参位置；Gofa 泛型参数可根据 Go 约束的类型集推导可比较、有序和数值运算能力，诊断附所需类型集；
- **调试**：`gofa dap` 通过 Delve 后端提供断点、单步、调用栈与变量查看，`//line` 映射到 `.gofa`；可调试生产入口包及测试包，依赖本机 `dlv`（`GOFA_DLV`/`--dlv` 可覆盖），变量列表过滤数字编号的编译器临时变量；
- **模块环境**：支持当前模块所属活动 `go.work`、工作区 `replace`、模块/工作区 `vendor`、本地 `replace` 与跨模块 Gofa 源码导入；`gofa vendor` 当前只生成独立模块 vendor（工作区继续使用 `go.work` 或 `go work vendor`）；workspace vendor 中使用 `../` 等越出临时模块目录的相对 `replace` 路径仍受 Go vendor 一致性规则限制；未全面覆盖任意 CGO 交叉编译环境；
- **单文件边界**：`CompileStandalone` 只预处理标准库导入，含本地/跨模块 `import gofa` 的项目需通过目录/包命令编译；
- **后续扩展建议**：按真实需求扩展泛型接口约束上的回调推导（多方法 Go 接口保持显式结构体实现）；继续细化函数级缓存与工作区 vendor；补齐 CGO 环境指纹与 Go 源调试能力。

## 7. 相关文档

- [文档中心](README.md) · [根 README](../README.md) · [语言设计草案](Gofa-Design-v0.1.md) · [定位准则](Positioning.md)
- [版本对应](Versioning.md) · [M19 工程记录](Engineering-M19.md)
