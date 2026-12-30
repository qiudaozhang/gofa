# Gofa 0.0.11-beta 发行说明

- 发布日期：2026-12-30
- 版本线：`0.0.x-beta`（公开 Beta 预览）
- 上一版本：[0.0.10-beta](https://github.com/qiudaozhang/gofa/blob/v0.0.10-beta/docs/Beta-0.0.10.md)
- 许可证：MIT

## 摘要

本版补齐多项延期工具链能力：基于 Delve 的 DAP 调试适配器与 VS Code 调试集成、进程内函数级增量生成缓存、内嵌标准库独立版本元数据、复杂 Go 约束运算与本地化诊断；同时修复默认参数数值字面量、复合断言失败诊断、源码覆盖率跨 Go 版本映射与 VS Code 快速修复注册问题。相对 `0.0.10-beta` 无源码不兼容变更。

## 新特性

### `gofa dap` 调试适配器与 VS Code 调试

- 新增 `gofa dap`，通过标准输入输出提供 Debug Adapter Protocol，并使用 Delve（`dlv dap`）作为后端。
- 为 `.gofa` 文件或包目录生成带 `//line` 的映射 Go，使用 `go build -gcflags=all=-N -l` 构建调试二进制；断点、单步、调用栈与变量查看定位到 `.gofa` 源文件与行号。
- VS Code 扩展新增 `gofa` 调试类型与 `Debug Gofa` 启动配置，支持 `program`、`args`、`cwd`、`stopOnEntry`、`env`。
- Delve 可位于 `PATH`，或通过 `GOFA_DLV` / `gofa dap --dlv` 指定。
- 当前调试生产入口包，不包含 `_test.gofa` 测试进程；生成 Go 的临时变量 `__gofaN` 可能在变量面板可见。

### 函数级增量生成缓存

- LSP 编译器 resolver 在包级缓存之上按函数复用已生成的 Go 片段。
- 缓存键包含函数源码与位置、包声明摘要、依赖指纹和包内推断结果类型；声明或推断结果变化会正确使相关缓存失效。
- 使用回调适配器或自动导入的函数保守跳过函数级缓存。
- 当前缓存为进程内复用，尚未跨进程持久化。

### 内嵌标准库独立版本元数据

- `internal/version` 新增按标准包维护的独立版本表，`gofa version --json` 输出 `standardLibraryPackages` 字段。
- `standardLibrary` 继续作为默认/汇总版本；本版编译器、LSP 与 VS Code 扩展升级到 `0.0.11-beta`，由于标准库公开 API 与行为未变，各标准包版本保持 `0.0.10-beta`。
- 尚未提供公开的按包版本选择、独立下载或升级命令。

### 复杂 Go 约束支持与诊断

- Gofa 泛型参数使用 Go 接口约束时，可依据类型集推导可比较、有序与数值运算能力。
- 联合/交叉约束与 `~` 近似项通过 `types.Satisfies` 检查，约束不满足时诊断定位到具体实参或显式类型实参，并附上所需类型集。
- LSP 增加显式类型实参错误范围测试。

## 改进

- 复合布尔断言（`&&`、`||`、`!`）在保持短路求值的前提下报告实际失败的分支子句和操作数两侧值。
- Go coverprofile 的两种坐标约定（调整后的 Gofa 行号与生成 Go 行号）统一映射回 Gofa 源码，并过滤声明/纯括号行，修复不同 Go 版本下源码覆盖率输出不一致的问题。
- VS Code 扩展增强 bridge 测试，拒绝未实现的 `vscode.languages` API 名称。

## 修复

- 修复默认参数调用传入数值字面量时无法拓宽到更宽数值形参的问题。
- 修复 VS Code 扩展将 `registerCodeActionsProvider` 误写为单数 `registerCodeActionProvider` 导致激活失败、快速修复不可用的问题。
- 修复 Go 1.23 与较新 Go 版本下 `TestSourceLevelCoverage` 坐标格式差异导致的 CI 失败。

## 不兼容变更与迁移

- 相对 `0.0.10-beta` 无源码不兼容变更，可直接替换工具链与 VSIX。
- 使用 `gofa dap` 或 VS Code F5 调试需要本机提供 `dlv`（Delve）；不调试的程序仍不依赖 Delve。
- 标准库各包版本在本版仍为 `0.0.10-beta`，这是独立版本语义的预期结果；工具链与扩展版本为 `0.0.11-beta`。
- DAP 当前仅调试生产入口包，生成临时变量可能可见；函数级增量缓存仅进程内生效。

## 升级步骤

1. 从本 Release 下载对应平台的工具链压缩包和 `SHA256SUMS`，校验通过后解压。
2. 替换现有 `gofa` 二进制，并安装随包 VSIX（`gofa-language-0.0.11-beta.vsix`）。
3. 运行 `gofa version --json` 确认为 `0.0.11-beta`，并确认 `standardLibraryPackages` 字段存在。
4. 在项目根目录运行：

   ```sh
   gofa check --tests ./...
   gofa test ./...
   gofa test -cover ./...
   ```

5. 如需调试，安装 Delve（`dlv`）并在 VS Code 中使用 `Debug Gofa` 启动配置。

## 运行环境

- 运行 `gofa` 及编译生成的 Go 需要 **Go 1.23+**。
- SQLite 工单示例需要 **Go 1.26+**。
- `gofa dap` 需要本机安装与所用 Go 版本兼容的 Delve（`dlv`）。
- 支持平台：Linux amd64/arm64、macOS amd64/arm64、Windows amd64。
- VS Code Marketplace 发布暂缓；压缩包内附 `extension/gofa-language-0.0.11-beta.vsix` 供手动安装。

## 下载与校验

- 下载地址：[GitHub Releases](https://github.com/qiudaozhang/gofa/releases/tag/v0.0.11-beta)
- 完整步骤：[下载与安装 Gofa Beta 预览](https://github.com/qiudaozhang/gofa/blob/main/docs/Install.md)
- 安装包命名：`gofa-toolchain-0.0.11-beta-<os>-<arch>.zip`
- 每个平台压缩包附逐文件 `SHA256SUMS`，Release 另附所有压缩包合并的 `SHA256SUMS`。

## 反馈

请使用仓库的 [Beta feedback 模板](https://github.com/qiudaozhang/gofa/issues/new?template=beta-feedback.yml)，并附上：

- `gofa version --json` 输出（至少 `compiler` 与目标平台）；
- 操作系统、架构与 `go version`；
- 最小 `.gofa` 复现或相关文档章节；
- 期望行为与实际输出。
