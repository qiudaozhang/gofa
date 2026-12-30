# 版本对应与本地安装包

[根 README](../README.md) · [路线图](Roadmap.md) · [M19 工程记录](Engineering-M19.md)

## 组件版本对应

组件版本标识的唯一来源是 [`internal/version/version.go`](../internal/version/version.go) 与 [`internal/version/stdlib.go`](../internal/version/stdlib.go)，CLI `gofa version --json`、LSP `initialize` 结果、本地安装包元数据和 VSIX 打包脚本使用同一组值。`gofa version --json` 的 `standardLibraryPackages` 给出每个内嵌标准包的独立版本；`standardLibrary` 继续表示标准库默认/汇总版本。测试 [`internal/version/version_test.go`](../internal/version/version_test.go) 检查编译器/LSP/扩展版本与 `editors/vscode/package.json` 一致，[`internal/compiler/stdlib_version_test.go`](../internal/compiler/stdlib_version_test.go) 检查内嵌标准包目录与版本表一一对应。

当前 Beta 预览统一使用 **`0.0.10-beta`**，预览期版本呈现采用 **`0.0.x-beta`**（后续预览修复/构建递增 patch，如 `0.0.11-beta`）。它不是兼容性承诺：路线图约定 M 编号只用于追踪工程进度，发布版本单独决定；只有经过足够的真实项目与外部试用验证、负责人明确有把握后，才提升第二位（次版本号，如 `0.1.0`）；阶段编号、时间或提交数量本身都不触发提升。候选/1.0 发布号由项目负责人在 M22 兼容性冻结与 M23 发布时选定。

| 组件 | 当前标识 | 关系 |
|---|---|---|
| `gofa` 编译器 | `0.0.10-beta` | Beta 预览版本；发布时作为主版本来源 |
| 内嵌标准库 | `0.0.10-beta` | 通过 `go:embed` 随编译器发布；每个标准包在 `internal/version/stdlib.go` 中维护独立版本，可按包发布变更，`standardLibrary` 保留为默认/汇总标识 |
| LSP | `0.0.10-beta` | 与编译器是同一个二进制（`gofa lsp`），协议随该版本交付 |
| VS Code 扩展 | `0.0.10-beta` | 通过 `editors/vscode/package.json` 打包，需与相同标识的 `gofa lsp` 配套使用 |
| 本地安装包 | `0.0.10-beta` | 打包上述编译器/LSP、版本元数据和配套 VSIX，并带 `SHA256SUMS` |
| 生成 Go 代码 | `0.0.10-beta` | 由对应编译器生成，只承诺同版本内部一致；公开 Go 边界在兼容性说明中另行约定 |

版本标识通过 `-ldflags -X` 可注入不同值，供本地升级/回退测试构造合成构建；这不会改变仓库默认预览版本。项目采用 MIT 许可证；公开 Beta 通过 GitHub Releases 分发预构建工具链，VS Code Marketplace 发布暂缓，扩展仅随压缩包提供本地 VSIX。

## Go 与平台要求

| 项目 | 要求 | 验证方式 |
|---|---|---|
| 编译器构建与一般项目 | Go 1.23+ | CI 的 `minimum-go` 任务使用 Go 1.23 执行 `-short` 测试、示例检查与格式检查 |
| SQLite 工单示例 | Go 1.26+ | CI 的 `sqlite-example` 任务使用 Go 1.26 执行 `TestIssueboardExample` 与工单示例测试 |
| 完整回归/编辑器桥接 | 当前稳定版 Go + Node | CI 的 `e2e` 任务及本地全量回归 |
| 本机已实测 | macOS arm64、Go 1.27.1 | M19 本地全量回归 |
| 跨平台路径/链接/replace | Linux、Windows（默认），macOS（手动勾选 `include_macos`） | `cross-platform` 矩阵执行 `-short` 测试；Windows 额外运行路径、符号链接与 replace 专项；符号链接不可用的环境会明确跳过该用例 |

2026-12-29，提交 `40fe6ce` 的 [GitHub Actions 验证](https://github.com/qiudaozhang/gofa/actions/runs/52422760571)全部通过。Linux、macOS 和 Windows 均通过短测试，Linux 另跑了稳定版 Go 完整回归。最低 Go 版本、SQLite 示例和 Windows 专项的结果见[两轮审核与验证记录](Engineering-M19.md#两轮健壮性审核与跨平台验证)。

Windows 上 `gofa run` 使用 `.exe` 临时产物；`gofa build -o <路径>` 在缺少扩展名时也会补 `.exe`，与 Windows 可执行文件约定一致。Windows 支持以 CI 证据为准，发布前仍建议在目标 Windows 机器用本地安装包做一次验收。

## 本地生成与安装

本地安装包不下载任何东西，也不需要公开发布渠道。先在干净输出目录生成带校验值的包：

```sh
go build -o bin/gofa ./cmd/gofa
python3 scripts/local_toolchain.py package --compiler bin/gofa --output dist/gofa-toolchain-0.0.10-beta.zip
```

包内包含 `gofa-toolchain-0.0.10-beta/bin/gofa`（Windows 为 `gofa.exe`）、`share/gofa/version.json`、`extension/gofa-language-0.0.10-beta.vsix`、`README.txt` 与逐文件 `SHA256SUMS`；同时生成 `.zip.sha256` 侧车校验文件。安装包布局是单个顶层目录，安装器会拒绝路径逃逸、缺失/多余文件和哈希不匹配。

首次安装时，安装器会拒绝覆盖目标前缀下已有的 Gofa 二进制或安装元数据。安装后可查询当前版本。

```sh
python3 scripts/local_toolchain.py install dist/gofa-toolchain-0.0.10-beta.zip --prefix "$HOME/.local/share/gofa"
"$HOME/.local/share/gofa/bin/gofa" version --json
```

要本地演练升级，可用 `-ldflags -X` 构造一个同属 `0.0.x-beta` 的合成构建（例如 `0.0.11-beta`，仅用于验证升级/回退）：

```sh
go build -ldflags '-X gofa/internal/version.Compiler=0.0.11-beta -X gofa/internal/version.StandardLibrary=0.0.11-beta -X gofa/internal/version.LSP=0.0.11-beta -X gofa/internal/version.VSCodeExtension=0.0.11-beta' -o bin/gofa-next ./cmd/gofa
python3 scripts/local_toolchain.py package --compiler bin/gofa-next --output dist/gofa-toolchain-0.0.11-beta.zip
python3 scripts/local_toolchain.py upgrade dist/gofa-toolchain-0.0.11-beta.zip --prefix "$HOME/.local/share/gofa"
python3 scripts/local_toolchain.py rollback --prefix "$HOME/.local/share/gofa"
```

升级保留 `versions/<旧版本>`，首次安装后还没有可回退版本。切换版本时，安装器先准备二进制与元数据，最后写入 `state.json`。仓库最新版安装器在回退前检查旧版本的文件清单和摘要。文件缺失或损坏时，当前版本和回退记录不变，恢复原文件后可重试。

回退后可用原来的压缩包再次执行同一条 `upgrade` 命令。安装器仅复用已登记、校验通过且清单与压缩包一致的版本，不覆盖同名目录。若目标仍在回退历史中，使用 `rollback` 逐级切换。此改进需要使用更新后的仓库脚本，已发布的 `v0.0.3-beta` 标签内脚本不支持回退后再次升级到保留版本。

结束演练后，可用以下命令卸载。

```sh
python3 scripts/local_toolchain.py uninstall --prefix "$HOME/.local/share/gofa"
```

卸载会删除安装记录中的版本目录、活动二进制和状态文件，保留 `versions/` 下未登记的目录。该工具用于本地验收与版本演练；公开 Beta 工具链由 GitHub Releases 工作流按平台打包发布，VS Code Marketplace 暂不发布。

## GitHub Beta 发布

公开 Beta 预览通过 Git tag 触发 `.github/workflows/release.yml` 发布到 GitHub Releases：

- tag 格式与版本标识一致，例如 `v0.0.10-beta`；工作流校验 `internal/version` 的 `compiler` 与 tag（去掉前缀 `v`）一致。
- `scripts/release.py` 交叉构建 Linux amd64/arm64、macOS amd64/arm64、Windows amd64 的 `gofa` 二进制，并用 `scripts/local_toolchain.py package --version-json` 为每个目标写入正确的 `share/gofa/version.json` 平台/架构元数据。压缩包命名为 `gofa-toolchain-<version>-<goos>-<goarch>.zip`，每个包内部仍保留 `gofa-toolchain-<version>/` 目录布局与逐文件 `SHA256SUMS`。
- 发布任务上传所有压缩包与合并的 `SHA256SUMS`，并标记为 prerelease；用户安装步骤见 [Beta 下载与安装](Install.md)。
- 发布新预览版时先更新 `internal/version/version.go` 与 `editors/vscode/package.json` 的版本（例如 `0.0.10-beta`），并按实际变更更新 `internal/version/stdlib.go` 中发生变化的标准包版本；只提升有变化的包，保持独立版本语义，并通过全量回归。同时新增 `docs/Beta-<主版本>.md` 发行说明，工作流要求该文件存在并将其内容直接写入 GitHub Release 正文，不在工作流里临时改版本号或生成脱节的说明。
- GitHub Release 正文需要包含摘要、新特性、改进、修复、不兼容变更与迁移、升级步骤、运行环境与反馈入口；`docs/Beta-*.md` 是该版本发行说明的唯一来源。
- 扩展在本地 VSIX 中继续随工具链包提供；VS Code Marketplace 发布暂缓，不包含在 GitHub Release 工作流中。
