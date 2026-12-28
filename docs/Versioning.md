# 版本对应与本地安装包

[根 README](../README.md) · [路线图](Roadmap.md) · [M19 工程记录](Engineering-M19.md)

## 组件版本对应

当前预览版本的唯一来源是 [`internal/version/version.go`](../internal/version/version.go)，CLI `gofa version --json`、LSP `initialize` 结果、本地安装包元数据和 VSIX 打包脚本使用同一组版本。测试 [`internal/version/version_test.go`](../internal/version/version_test.go) 检查组件版本与 `editors/vscode/package.json` 一致。

| 组件 | 版本 | 关系 |
|---|---|---|
| `gofa` 编译器 | 0.6.0 | 发布版本的主版本号 |
| 内嵌标准库 | 0.6.0 | 通过 `go:embed` 随编译器发布，与编译器版本绑定；不支持单独升级 |
| LSP | 0.6.0 | 与编译器是同一个二进制（`gofa lsp`），协议随该版本交付 |
| VS Code 扩展 | 0.6.0 | 通过 `editors/vscode/package.json` 发布，需与相同版本的 `gofa lsp` 配套使用 |
| 本地安装包 | 0.6.0 | 打包上述编译器/LSP、版本元数据和 0.6.0 VSIX，并带 `SHA256SUMS` |
| 生成 Go 代码 | 0.6.0 | 由对应编译器生成，只承诺同版本内部一致；公开 Go 边界在兼容性说明中另行约定 |

语言兼容性承诺与上述版本号无关；在 1.0 前仍可能随阶段调整。

## Go 与平台要求

| 项目 | 要求 | 验证方式 |
|---|---|---|
| 编译器构建与一般项目 | Go 1.23+ | CI 的 `minimum-go` 任务使用 Go 1.23 执行 `-short` 测试、示例检查与格式检查 |
| SQLite 工单示例 | Go 1.26+ | CI 的 `sqlite-example` 任务使用 Go 1.26 执行 `TestIssueboardExample` 与工单示例测试 |
| 完整回归/编辑器桥接 | 当前稳定版 Go + Node | CI 的 `e2e` 任务及本地全量回归 |
| 本机已实测 | macOS arm64、Go 1.27.1 | M19 本地全量回归 |
| 跨平台路径/链接/replace | Linux、macOS、Windows 进入 CI | `cross-platform` 矩阵执行 `-short` 测试；Windows 额外运行路径、符号链接与 replace 专项；符号链接不可用的环境会明确跳过该用例 |

本阶段本地实测仍为 macOS arm64；Linux/Windows 由新增 CI 任务验证。在 Windows CI 实际通过前，不把 Windows 列为已验收支持平台；如果 CI 失败，应先修复路径、权限或链接行为再扩大支持声明。

## 本地生成与安装

本地安装包不下载任何东西，也不需要公开发布渠道。先在干净输出目录生成带校验值的包：

```sh
go build -o bin/gofa ./cmd/gofa
python3 scripts/local_toolchain.py package --compiler bin/gofa --output dist/gofa-toolchain-0.6.0.zip
```

包内包含 `gofa-toolchain-0.6.0/bin/gofa`（Windows 为 `gofa.exe`）、`share/gofa/version.json`、`extension/gofa-language-0.6.0.vsix`、`README.txt` 与逐文件 `SHA256SUMS`；同时生成 `.zip.sha256` 侧车校验文件。安装包布局是单个顶层目录，安装器会拒绝路径逃逸、缺失/多余文件和哈希不匹配。

安装、升级、回退与卸载：

```sh
python3 scripts/local_toolchain.py install dist/gofa-toolchain-0.6.0.zip --prefix "$HOME/.local/share/gofa"
"$HOME/.local/share/gofa/bin/gofa" version --json
python3 scripts/local_toolchain.py upgrade dist/gofa-toolchain-0.6.1.zip --prefix "$HOME/.local/share/gofa"
python3 scripts/local_toolchain.py rollback --prefix "$HOME/.local/share/gofa"
python3 scripts/local_toolchain.py uninstall --prefix "$HOME/.local/share/gofa"
```

升级保留 `versions/<旧版本>` 供 `rollback` 切回；卸载只删除安装器管理的 `versions/`、`bin/gofa`、清单和当前状态文件，不会清空包含其他文件的目录。该工具只用于本地验收，不替代公开发布前的许可证、渠道和发布者决定。
