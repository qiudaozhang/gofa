# Gofa 0.0.12-beta 发行说明

- 发布日期：2026-12-30
- 版本线：`0.0.x-beta`（公开 Beta 预览）
- 上一版本：[0.0.11-beta](https://github.com/qiudaozhang/gofa/blob/v0.0.11-beta/docs/Beta-0.0.11.md)
- 许可证：MIT

## 摘要

本版补齐 DAP 测试进程调试与 VS Code 测试调试入口，统一 `discard` 的错误传播语义并相应调整快速修复，同时修复测试结果缓存在仅测试依赖变化时可能命中的过期结果。`discard` 语义变化需要检查已有代码，详见迁移说明。

## 新特性

### DAP 测试进程调试

- `gofa dap` 新增 `mode: "test"`（以及 `auto`/`debug`）：使用 `go test -c -gcflags=all="-N -l"` 构建带 `//line` 映射的测试二进制，通过 Delve 调试 `_test.gofa` 中的测试用例。
- 指定 `_test.gofa` 文件会自动进入测试模式并加载所在包；包内没有 Gofa 测试用例时 `launch` 返回明确错误。
- 支持传递 `args`（例如 `-test.run=^TestGofa$/^addition$`）筛选测试；测试运行器会切换到源包目录执行。
- VS Code 扩展新增 `Debug Gofa Tests` 启动配置与 `mode` 属性；打开 `_test.gofa` 且没有启动配置时按 F5 会自动以测试模式调试当前包。
- 调试仍需要本机 `dlv`，可通过 `GOFA_DLV` 或 `gofa dap --dlv` 指定；生成 Go 的临时变量 `__gofaN` 可能在变量面板可见。

### 错误快速修复

- `gofa.unhandled-error` 的快速修复由插入 `discard ` 改为在调用末尾追加 ` catch err { println(err) }`，与 `discard` 只忽略成功值的新语义保持一致。

## 改进

- `discard call()` 现在只忽略成功值：调用失败时，`throws` 函数自动传播错误，普通函数产生 `gofa.unhandled-error` 诊断；该规则同时覆盖无成功值调用、多返回值调用和 `defer discard call()`。
- DAP 适配器增强健壮性：限制启动诊断缓冲与请求头大小，保持 EOF 与前序消息顺序，拒绝重复 `launch`，保留 JSON 数字精度，并改进后端进程退出等待。
- 文档更新测试调试步骤、`discard` 语义和快速修复说明。

## 修复

- 修复 `gofa test` 结果缓存在仅测试依赖（`_test.go` 引入的依赖）变化时仍复用旧结果的问题；缓存键现在通过 `go list -deps -test` 与 `-race` 纳入对应构建输入。

## 不兼容变更与迁移

- 相对 `0.0.11-beta` 存在错误处理语义变化：普通 `discard f()` 不再吞掉错误。
- 逐处检查已有 `discard f()`：
  - 在 `throws` 函数中调用失败会提前退出函数，后续语句不再执行；
  - 在非 `throws` 函数中会产生未处理错误诊断，需要改为 `f() catch err { ... }`。
- 需要继续执行时写 `f() catch err { println(err) }`；确认可以忽略错误时可显式写 `f() catch err {}`。
- `defer discard f()` 仍只丢弃结果和错误，适合清理调用。
- 标准库各包版本在本版仍为 `0.0.10-beta`，这是独立版本语义的预期结果；工具链与扩展版本为 `0.0.12-beta`。

## 升级步骤

1. 从本 Release 下载对应平台的工具链压缩包和 `SHA256SUMS`，校验通过后解压。
2. 替换现有 `gofa` 二进制，并安装随包 VSIX（`gofa-language-0.0.12-beta.vsix`）。
3. 运行 `gofa version --json` 确认为 `0.0.12-beta`。
4. 在项目根目录运行：

   ```sh
   gofa check --tests ./...
   gofa test ./...
   gofa test -cover ./...
   ```

5. 按迁移说明检查现有 `discard` 调用，必要时补充 `catch`。
6. 如需调试测试，安装 Delve（`dlv`）并在 VS Code 中使用 `Debug Gofa Tests` 配置，或直接打开 `_test.gofa` 按 F5。

## 运行环境

- 运行 `gofa` 及编译生成的 Go 需要 **Go 1.23+**。
- SQLite 工单示例需要 **Go 1.26+**。
- `gofa dap` 需要本机安装与所用 Go 版本兼容的 Delve（`dlv`）。
- 支持平台：Linux amd64/arm64、macOS amd64/arm64、Windows amd64。
- VS Code Marketplace 发布暂缓；压缩包内附 `extension/gofa-language-0.0.12-beta.vsix` 供手动安装。

## 下载与校验

- 下载地址：[GitHub Releases](https://github.com/qiudaozhang/gofa/releases/tag/v0.0.12-beta)
- 完整步骤：[下载与安装 Gofa Beta 预览](https://github.com/qiudaozhang/gofa/blob/main/docs/Install.md)
- 安装包命名：`gofa-toolchain-0.0.12-beta-<os>-<arch>.zip`
- 每个平台压缩包附逐文件 `SHA256SUMS`，Release 另附所有压缩包合并的 `SHA256SUMS`。

## 反馈

请使用仓库的 [Beta feedback 模板](https://github.com/qiudaozhang/gofa/issues/new?template=beta-feedback.yml)，并附上：

- `gofa version --json` 输出（至少 `compiler` 与目标平台）；
- 操作系统、架构与 `go version`；
- 最小 `.gofa` 复现或相关文档章节；
- 期望行为与实际输出。
