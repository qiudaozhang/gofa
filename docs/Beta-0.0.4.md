# Gofa 0.0.4-beta 发行说明

- 发布日期：2026-12-30
- 版本线：`0.0.x-beta`（公开 Beta 预览）
- 上一版本：[0.0.3-beta](https://github.com/qiudaozhang/gofa/blob/main/docs/Beta-0.0.3.md)
- 许可证：MIT

## 摘要

本版是 `0.0.3-beta` 之后的修复版本，重点修复订单示例测试对新版 Go 互操作规则的不适配问题，并规范公开 Beta 发行说明与 GitHub Release 发布流程。相对 `0.0.3-beta` 没有源码不兼容变更。

## 新特性

本版没有新增语言特性或标准库 API。

如果你从 `0.0.2-beta` 直接升级，请先阅读下方“从 0.0.2-beta 升级”一节，并同步更新编译器和随包 VSIX。

## 改进

- GitHub Release 正文改为直接内嵌该版本的 `docs/Beta-*.md` 发行说明，统一包含摘要、新特性、改进、修复、不兼容变更与迁移、升级步骤、运行环境与反馈入口。
- 发布工作流在缺少对应版本发行说明文件时会直接失败，避免发布内容与版本号脱节。
- 补充 `0.0.4-beta` 版本对应、安装步骤与反馈模板中的版本示例。

## 修复

- 修复 `examples/orders/handler_test.gofa` 在 Go 可空值规则下的编译错误：
  - `fake.NewInventory`、`fake.NewRepository` 返回的 Go 指针先通过 `?? throw error(...)` 解包后再传入 `handle`。
  - `repo.Saved` 为可空 Go 切片字段，索引前先解包。
- 更新本地工具链升级/回退测试的合成版本号，使测试版本与当前预览版本保持分离。

## 不兼容变更与迁移

- 相对 `0.0.3-beta`：无源码不兼容变更，可直接替换工具链与 VSIX 后重新运行 `gofa check` 和 `gofa test`。
- 相对 `0.0.2-beta`：包含 `0.0.3-beta` 的源码不兼容变更，升级时请遵循 [0.0.3-beta 迁移说明](https://github.com/qiudaozhang/gofa/blob/main/docs/Beta-0.0.3.md)：
  - 删除调用前的 `try`，改用 `throws` 声明错误契约，用 `catch` 恢复、`throw` 抛出，需要同时处理部分结果和错误时使用 `raw`。
  - Go 可空返回值、包变量和字段读取自动得到 `T?`；调用方法或访问字段前先用 `if let`、`?? throw` 或 `?.` 解包。
  - Go 具名回调的可空参数改为 `T?`，匿名回调自动推断；单独返回的 Go `error` 在值上下文中为 `error?`。
  - 条件循环使用 `for 条件 { ... }`，无限循环使用 `loop { ... }`；`match` 语句与表达式共用模式检查和分支处理。

### 从 0.0.2-beta 升级可获得的主要特性

以下变化随 `0.0.3-beta` 引入，并包含在本版中：

- 自动错误传播与 `throws` / `catch` / `throw` 错误契约，支持多返回值错误传播与 `raw`。
- Go 可空值自动映射为 `T?`，支持 `if let`、`?.`、`??` 与可选模式匹配。
- `impl` 块、Go 命名基础类型转换、`for 条件` / `loop` 循环，以及 `match` 语句与表达式统一分支处理。
- `typeAs<T>`、`std/dynamic`、`std/row`、`@json` 结构体映射，以及 SQL 扫描取消与事务不确定结果提示。
- 编译器优化与 lowering 分离，生成集合辅助函数与字符串插值性能改进。
- 本地安装器支持回退后再次升级，并补充单个下载包的校验步骤。

## 升级步骤

1. 从本 Release 下载对应平台的工具链压缩包和 `SHA256SUMS`，校验通过后再解压。
2. 用新包替换现有 `gofa` 二进制和内嵌标准库（两者随同一个二进制发布），并安装随包 VSIX。
3. 验证版本：

   ```sh
   gofa version --json
   ```

4. 在项目根目录运行：

   ```sh
   gofa check --tests ./...
   gofa test ./...
   ```

## 运行环境

- 运行 `gofa` 及编译生成的 Go 需要 **Go 1.23+**。
- SQLite 工单示例需要 **Go 1.26+**。
- 支持平台：Linux amd64/arm64、macOS amd64/arm64、Windows amd64。
- VS Code Marketplace 发布暂缓；压缩包内附 `extension/gofa-language-0.0.4-beta.vsix` 供手动安装。

## 下载与校验

- 下载地址：[GitHub Releases](https://github.com/qiudaozhang/gofa/releases/tag/v0.0.4-beta)
- 完整步骤：[下载与安装 Gofa Beta 预览](https://github.com/qiudaozhang/gofa/blob/main/docs/Install.md)
- 安装包命名：`gofa-toolchain-0.0.4-beta-<os>-<arch>.zip`
- 每个平台压缩包附逐文件 `SHA256SUMS`，Release 另附所有压缩包合并的 `SHA256SUMS`。

## 反馈

请使用仓库的 [Beta feedback 模板](https://github.com/qiudaozhang/gofa/issues/new?template=beta-feedback.yml)，并附上：

- `gofa version --json` 输出（至少 `compiler` 与目标平台）；
- 操作系统、架构与 `go version`；
- 最小 `.gofa` 复现或相关文档章节；
- 期望行为与实际输出。
