# Gofa 0.0.10-beta 发行说明

- 发布日期：2026-12-30
- 版本线：`0.0.x-beta`（公开 Beta 预览）
- 上一版本：[0.0.9-beta](https://github.com/qiudaozhang/gofa/blob/v0.0.9-beta/docs/Beta-0.0.9.md)
- 许可证：MIT

## 摘要

本版聚焦测试工具链：`gofa test` 默认缓存成功结果，`gofa test -cover` 增加按 Gofa 源码行汇总的覆盖率，并补充对应的缓存绕过与清理行为。相对 `0.0.9-beta` 无源码不兼容变更。

## 新特性

### `gofa test` 结果缓存

内容未变时，`gofa test` 默认复用上一次成功测试的结果与输出，失败结果不缓存。

```sh
gofa test ./...
gofa test --no-cache ./...   # 跳过测试结果缓存
gofa test -cover ./...       # 成功结果与覆盖率输出一起缓存
gofa cache clean             # 同时清理二进制与测试结果缓存
```

- 缓存键包含生成模块内容、Go 依赖与工具链环境、测试目标、`-cover`/`-race` 模式，以及源码模块树。
- 源码、fixture、数据文件、模块清单或依赖变化会使缓存自然失效。
- 测试读取的外部环境变量、网络、时间或随机输入不纳入缓存键；相关测试请使用 `--no-cache`。
- 缓存输出上限为 16 MiB，超过上限的结果不写入缓存。
- 缓存命中时重放上次成功输出；测试失败时正常返回非零退出状态且不写入缓存。
- 测试缓存版本已升级，旧格式缓存不会被复用。

### Gofa 源码级覆盖率

`gofa test -cover` 在 Go 语句覆盖率之外追加按 Gofa 源码行汇总的报告：

```text
Gofa source coverage:
  lib/lib.gofa: 66.7% (4/6 lines)
  main.gofa: 0.0% (0/1 lines)
  total: 57.1% (4/7 lines)
```

- 解析 Go coverprofile，并通过生成 Go 的 `//line` 指令映射回 Gofa 文件与行号。
- 排除 `_test.gofa` 测试文件、无源码映射的编译器辅助函数、标准库虚拟文件、vendor 和生成依赖目录。
- 生成展开、闭包和集合回调统一归属到最后一条 Gofa 源码标记，避免产生实际源码中不存在的幽灵行。
- 按行汇总：同一 Gofa 行包含多个执行块时只计一次，覆盖一次即视为该行已覆盖。
- 覆盖率报告随成功结果缓存；重跑未变项目时保留相同的 Gofa 源码覆盖率输出。

## 改进

- `gofa test` 新增 `--no-cache`；`gofa cache clean` 同时清理 `.bin` 与 `.test` 缓存条目。
- `docs/Architecture.md` 记录测试结果缓存与源码覆盖率映射流程。
- `docs/Language-Reference.md`、`docs/Beta-Candidate.md` 和 `README.md` 同步命令参数、缓存边界与覆盖率说明。
- 新增 CLI 测试覆盖缓存命中、fixture 失效、失败不缓存、`--no-cache`、输出重放、清理范围、源码覆盖率聚合和缓存覆盖率重放。

## 修复

- 无独立修复项。

## 不兼容变更与迁移

- 相对 `0.0.9-beta` 无源码不兼容变更，可直接替换工具链与 VSIX。
- `gofa test` 默认会更积极地复用成功输出；依赖外部环境、网络、时间或随机数的测试请显式使用 `gofa test --no-cache`。
- `gofa test -cover` 原有 Go 覆盖率输出保留，并在其后追加 Gofa 源码覆盖率报告；解析旧输出的脚本可能需要忽略新增段落。

## 升级步骤

1. 从本 Release 下载对应平台的工具链压缩包和 `SHA256SUMS`，校验通过后解压。
2. 替换现有 `gofa` 二进制，并安装随包 VSIX。
3. 运行 `gofa version --json` 确认为 `0.0.10-beta`。
4. 在项目根目录运行：

   ```sh
   gofa check --tests ./...
   gofa test ./...
   gofa test -cover ./...
   ```

## 运行环境

- 运行 `gofa` 及编译生成的 Go 需要 **Go 1.23+**。
- SQLite 工单示例需要 **Go 1.26+**。
- 支持平台：Linux amd64/arm64、macOS amd64/arm64、Windows amd64。
- VS Code Marketplace 发布暂缓；压缩包内附 `extension/gofa-language-0.0.10-beta.vsix` 供手动安装。

## 下载与校验

- 下载地址：[GitHub Releases](https://github.com/qiudaozhang/gofa/releases/tag/v0.0.10-beta)
- 完整步骤：[下载与安装 Gofa Beta 预览](https://github.com/qiudaozhang/gofa/blob/main/docs/Install.md)
- 安装包命名：`gofa-toolchain-0.0.10-beta-<os>-<arch>.zip`
- 每个平台压缩包附逐文件 `SHA256SUMS`，Release 另附所有压缩包合并的 `SHA256SUMS`。

## 反馈

请使用仓库的 [Beta feedback 模板](https://github.com/qiudaozhang/gofa/issues/new?template=beta-feedback.yml)，并附上：

- `gofa version --json` 输出（至少 `compiler` 与目标平台）；
- 操作系统、架构与 `go version`；
- 最小 `.gofa` 复现或相关文档章节；
- 期望行为与实际输出。
