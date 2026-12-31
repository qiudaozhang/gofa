# Gofa 文档中心

项目入口与当前能力总览见根 [README](../README.md)。

## 阅读顺序

1. [Beta 下载与安装](Install.md)：预构建工具链、校验、环境要求与反馈入口。
2. [Gofa 写作指南](Tutorial.md)：第一次写 Gofa 从这里开始，从第一个程序到完整项目。
3. [根 README](../README.md)：语言目的、适用场景、快速开始、能力与边界。
4. [语言参考](Language-Reference.md)：当前实现的语法、类型、控制流、Go 互操作与工具速查。
5. [Go 迁移对照](Go-Migration.md)：Go 写法与 Gofa 对照、互操作与迁移步骤。
6. [标准库索引](Standard-Library.md)：`import std` 包、公开 API、失败语义与 Go 对应关系。
7. [诊断与故障排查](Diagnostics.md)：诊断格式、快速修复、取消恢复与运行时堆栈。
8. [架构说明](Architecture.md)：编译器分层、包模型、类型检查、IR、后端、缓存与 LSP。
9. [定位准则](Positioning.md)：Go 生态兼容与语法独立的边界、设计审查问题和当前约束。
10. [语言设计草案](Gofa-Design-v0.1.md)：目标规范和设计取舍；包含尚未实现的提案语法。
11. [发展路线图](Roadmap.md) · [Beta 候选冻结清单](Beta-Candidate.md) · [版本对应](Versioning.md)。
12. [VS Code 扩展说明](../editors/vscode/README.md)：安装、功能与限制。

## 文档事实来源

- **当前能力与使用边界**：以根 [README](../README.md) 和代码/测试为准。
- **当前语法与语义**：以 [Language-Reference.md](Language-Reference.md) 为准；[Gofa-Design-v0.1.md](Gofa-Design-v0.1.md) 是设计草案，不代表所有提案已实现。
- **架构与模块职责**：以 [Architecture.md](Architecture.md) 为准。
- **未来计划**：以 [Roadmap.md](Roadmap.md) 为准。
- **历史记录**：工程里程碑和 Beta 发布说明只代表当时状态；当前边界以根 README、语言参考和最新工程记录为准。
- **可运行文档示例**：` ```gofa runnable ` 示例及其 ` ```text runnable-output ` 输出由 `internal/compiler/docs_test.go` 在 `go test` 中执行；示例必须确定性且不依赖外部服务。

文档、代码和测试冲突时，优先修复文档并运行全量回归。

## 主题索引

| 文档 | 内容 |
|---|---|
| [Architecture.md](Architecture.md) | 编译器管线、模块职责、包模型、类型检查、lowering、缓存与 LSP |
| [Positioning.md](Positioning.md) | Go 生态兼容与语法独立的边界、设计审查问题、当前约束 |
| [Standard-Library.md](Standard-Library.md) | 标准库公开 API、失败/复制语义与 Go 对应 |
| [Diagnostics.md](Diagnostics.md) | 诊断、快速修复、调试与性能排查 |
| [Beta-Candidate.md](Beta-Candidate.md) | Beta 候选语法、标准库 API、CLI/生成 Go 边界与已知限制 |
| [Versioning.md](Versioning.md) | 组件版本对应、Go 最低版本、安装与回退 |

## 工程里程碑

- 早期： [M5](Engineering-M5.md) · [M6](Engineering-M6.md) · [M7](Engineering-M7.md) · [M8](Engineering-M8.md) · [M9](Engineering-M9.md) · [M10](Engineering-M10.md) · [M11](Engineering-M11.md)
- 语言与工具： [M12](Engineering-M12.md) · [M13](Engineering-M13.md) · [M14](Engineering-M14.md) · [M15](Engineering-M15.md) · [M16](Engineering-M16.md) · [M17](Engineering-M17.md)
- 应用、交付与 Beta： [M18](Engineering-M18.md) · [M19](Engineering-M19.md) · [M20](Engineering-M20.md) · [M21](Engineering-M21.md) · [Beta 候选](Beta-Candidate.md)
- Beta 发布说明： [0.0.14](Beta-0.0.14.md) · [0.0.13](Beta-0.0.13.md) · [0.0.12](Beta-0.0.12.md) · [0.0.11](Beta-0.0.11.md) · [0.0.10](Beta-0.0.10.md) · [0.0.9](Beta-0.0.9.md) · [0.0.8](Beta-0.0.8.md) · [0.0.7](Beta-0.0.7.md) · [0.0.6](Beta-0.0.6.md) · [0.0.5](Beta-0.0.5.md) · [0.0.4](Beta-0.0.4.md) · [0.0.3](Beta-0.0.3.md) · [0.0.2](Beta-0.0.2.md)

## 相关入口

- 示例：[examples](../examples)
- 编译器与测试：[internal/compiler](../internal/compiler)
- LSP：[internal/lsp](../internal/lsp)
- CLI：[cmd/gofa](../cmd/gofa)
- 编辑器扩展：[editors/vscode](../editors/vscode)
