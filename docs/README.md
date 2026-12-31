# Gofa 文档中心

本目录集中维护 Gofa 的架构说明、语言设计草案和工程里程碑记录。项目入口与当前能力总览见根 [README](../README.md)。

[0.0.14-beta 编译性能、函数缓存与 LSP 基准](Beta-0.0.14.md)

## 阅读顺序

1. [Beta 下载与安装](Install.md)：下载 GitHub Release 预构建工具链、校验、运行要求与反馈入口。
2. [Gofa 写作指南](Tutorial.md)：**第一次写 Gofa 从这里开始**——从第一个程序到完整项目，覆盖变量、函数、控制流、集合、结构体/枚举、错误/可选值、测试和完整小程序。
3. [根 README](../README.md)：语言目的、适用/不适用场景、快速开始、当前能力与边界。
4. [语言参考](Language-Reference.md)：当前实现语法、类型、控制流、Go 互操作与工具速查。
5. [Go 迁移对照](Go-Migration.md)：Go 写法与 Gofa 对照、互操作与迁移步骤。
6. [标准库预览](Standard-Library.md)：`import std` 命名空间、公开 API、失败语义、复制/共享规则与 Go 对应关系。
7. [诊断与故障排查手册](Diagnostics.md)：诊断格式与符号标识、快速修复、取消恢复与运行时堆栈定位。
8. [架构说明](Architecture.md)：编译器分层、包加载、模块工作区/vendor 环境、类型系统、IR、后端验证、缓存与 LSP 结构。
9. [语言设计草案](Gofa-Design-v0.1.md)：目标语言规范、完整示例、语法与设计取舍；其中包含尚未实现的提案语法。
10. [定位准则](Positioning.md)：Go 生态兼容与语法独立的边界、设计审查问题和当前约束。
10. [工程里程碑记录](#工程里程碑记录)：各阶段验收内容、设计决定和测试覆盖。
11. [发展路线图](Roadmap.md) · M21 后的 Beta 迭代、外部试用、兼容性冻结与 1.0 验收条件。
12. [版本对应与本地安装包](Versioning.md)：组件版本唯一来源（当前 `0.0.14-beta`，`0.0.x-beta` 预览线）、Go/平台要求与本地打包安装流程。
13. [VS Code 扩展说明](../editors/vscode/README.md)：安装、功能与限制。

## 文档事实来源约定

- [发展路线图](Roadmap.md) 记录未来计划。设计选项经负责人确认并通过验收后，才能列入当前能力。

- **当前实现能力与使用边界**：以根 [README](../README.md) 和代码/测试为准。
- **架构与模块职责**：以 [Architecture.md](Architecture.md) 为准；细到模块的变更应同步更新。
- **目标语言设计**：以 [Gofa-Design-v0.1.md](Gofa-Design-v0.1.md) 为准，但该文档是设计草案，不代表所有语法都已实现。
- **工程里程碑记录**：各阶段工程记录是历史验收记录；其中“当前边界”只代表该阶段当时的状态，后续能力变化以根 README 与最新工程记录为准。
- **可运行文档示例**：教程、语言参考与迁移对照中使用 ` ```gofa runnable ` 标记的完整示例及其 ` ```text runnable-output ` 期望输出由 `internal/compiler/docs_test.go` 在 CI 的 `go test` 中执行；示例必须确定性、不依赖外部服务。

若文档、代码和测试出现冲突，应优先修复文档并运行全量回归。

## 架构与设计

| 文档 | 内容 |
|---|---|
| [Architecture.md](Architecture.md) | 编译器管线、源码/Go 包模型、工作区与 vendor 环境、类型检查与合成 `go/types`、lowering/IR、Go 后端、诊断、增量缓存、构建缓存、LSP 与后续扩展点 |
| [Gofa-Design-v0.1.md](Gofa-Design-v0.1.md) | 语言设计草案与目标规范：语法、错误/缺值、结构体/接口/泛型、枚举、集合、Go 互操作、并发、模块、工具和交付顺序 |
| [Positioning.md](Positioning.md) | 定位准则：Go 生态兼容与语法独立的边界、设计审查问题、当前约束 |
| [Standard-Library.md](Standard-Library.md) | 标准库预览：`import std` 命名空间、M17/M18 包的公开 API、边界用例、失败语义、复制/共享说明与 Go 对应 |

## 工程里程碑记录

| 记录 | 主题 | 当前状态与主要内容 |
|---|---|---|
| [M5](Engineering-M5.md) | 工程化验收 | Go 模块/本地 `replace`、跨包泛型、SQLite 工单服务、性能对照、源码诊断与 LSP 初始集成 |
| [M6](Engineering-M6.md) | 独立 IR 与 Go 泛型互操作 | lowering/IR 分层、本地 Gofa 类型与泛型实例作为 Go 泛型实参、方法满足 Go 接口与 `comparable` 约束、golden 快照保持 |
| [M7](Engineering-M7.md) | 增量分析、hover 与构建缓存 | LSP 包级缓存与失效、失败/成功结果复用、hover 推导类型、`gofa build/run` 磁盘二进制缓存 |
| [M8](Engineering-M8.md) | 可选泛型实参、回调推导与失败缓存 | 可选类型作为 Go 泛型实参、Go 泛型回调结果类型参数推导、解析/编译失败诊断缓存 |
| [M9](Engineering-M9.md) | 单方法 Go 接口回调适配 | 顶层函数/函数值/Lambda 适配任意单方法 Go 接口、`throws` 与 `(T, error)` 映射、HTTP `Handler` 适配与诊断 |
| [M10](Engineering-M10.md) | Go 工作区、vendor 与模块环境 | `go.work` 自动发现与模块校验、工作区 `replace`、模块/工作区 `vendor`、临时模块布局、LSP 清单失效与构建缓存键覆盖 |
| [M11](Engineering-M11.md) | 编译正确性与文件安全 | 求值顺序、临时目录隔离、依赖缓存、生产代码检查、CLI 诊断、原子格式化 |
| [M12](Engineering-M12.md) | 可靠编辑与语言行为基线 | 重命名保护、依赖监听、行为对照、Fuzz、缓存与取消、编辑性能测量 |
| [M13](Engineering-M13.md) | 共享语义信息 | 声明身份、引用范围、安全重命名、调用目标与泛型实例、字段/记录/枚举/匹配计划 |
| [M14](Engineering-M14.md) | 业务程序决定错误模型 | 订单流程、业务结果枚举、Go 错误边界、限购分支与决策记录 |
| [M15](Engineering-M15.md) | 基础类型、值语义与推导 | 定宽数值显式转换与别名、浮点字面量、数值边界、值共享与推导规则 |
| [M16](Engineering-M16.md) | 表达式、解构与模式匹配 | 有值 `if/else` 表达式、按字段名结构体解构、可选 `nil`/`Some` 模式与订单样例延期决议 |
| [M17](Engineering-M17.md) | 标准库最小闭环 | 内嵌 `import std` 命名空间与版本决议、首批文本/字节/集合/文件/路径/流/错误 API、离线与冲突演示、tasks 标准库对照与基线 |
| [M18](Engineering-M18.md) | 日常应用与 Go 互操作 | 时间/环境/进程参数/JSON/协作取消 API、可取消 I/O、订单统计报告验收、标准库传递导入、可选值跨包转换、Go 函数值与接口约束修复、双向互操作测试 |
| [M19](Engineering-M19.md) | 项目、依赖与可安装工具链 | `init`/`version`/`tidy`/`vendor`、跨模块 `import gofa` 与离线 vendor、开发占位版本对应与 CI 矩阵、本地校验安装包与生命周期测试 |
| [M20](Engineering-M20.md) | 诊断、编辑器、调试与学习路径 | token 诊断范围与 `gofa.unhandled-error` 快速修复、增量符号索引、取消恢复与过期诊断保护、五步协议测试、运行时堆栈到 Gofa 源与 `emit --lines`、教程/语言参考/迁移/诊断手册及可运行文档示例；后续已补齐经 Delve 的 `gofa dap` 调试适配器 |
| [M21](Engineering-M21.md) | 真实工作负载与 Beta | inventory 批量数据 CLI、订单分支遗漏检测、Issueboard 生命周期/幂等提交/超时取消、Pipeline 超时/并发取消/关闭传播、M11/候选/手写 Go 性能对照、独立文档试用与问题修正 |
| [Beta-Candidate.md](Beta-Candidate.md) | Beta 候选冻结清单 | 候选语法、标准库公开 API、CLI/生成 Go 边界与已知限制 |
| [Versioning.md](Versioning.md) | 版本对应与本地安装包 | 编译器/标准库/LSP/VSIX 版本对应（当前开发占位）、Go 最低版本与 SQLite/平台矩阵、本地打包安装与回退 |

## 编辑器文档

| 文档 | 内容 |
|---|---|
| [VS Code 扩展](../editors/vscode/README.md) | 安装 VSIX、配置 `gofa.compilerPath`、语法高亮/片段、保存诊断、格式化与 LSP 能力限制 |

## 相关入口

- 可运行示例：[examples](../examples)
- 编译器与测试：[internal/compiler](../internal/compiler)
- LSP：[internal/lsp](../internal/lsp)
- CLI：[cmd/gofa](../cmd/gofa)
- 编辑器扩展：[editors/vscode](../editors/vscode)
