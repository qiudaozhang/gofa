# Gofa 0.0.2-beta 发布准备

[路线图](Roadmap.md) · [安装](Install.md) · [升级与回退](Versioning.md)

候选基于 `aa3fa9e` 工作树，首版对照为 `v0.0.1-beta`（`12ab43d`）。本地验收环境为 macOS arm64、Go 1.27.1。候选包用于验证，正式预发布资产由标签工作流重新构建。

## 更新说明

本次主要修复 `18357f7` 涉及的求值顺序、多返回转发和编辑器快速修复。无新增语法或标准库 API。使用带副作用的表达式时，重新构建后输出可能改变。

| 复现用例 | 首版 | 候选版 |
|---|---|---|
| `TestTupleEvaluationOrder` | `2 2` | `1 2`，先读取第一项，再执行第二项的修改 |
| `TestSliceOperandOrder` | 依次输出 `c`、`yz`、`xyz` | 依次输出 `bc`、`bc`、`xyz`，先保存被切片的值和下界 |
| `TestImportedTupleResults` | 跨包转发时报告赋值数量不符 | 解构和转发成功，输出 `42 none 42` |
| 257 层字符串插值 | 检查通过 | 报告 `string nesting exceeds 256` |
| `TestQuickFixInValueContext` | 赋值处同时提供 `try`、`discard` | 只提供 `try`，应用后源码与预期一致，重新诊断无错误 |

迁移时检查同时读写同一变量的表达式。例如 `return (n, advance(mut n))` 现在保留修改前的第一项。若两项都需要新值，先写 `let after = advance(mut n)`，再写 `return (n, after)`。超过嵌套限制的字符串可拆成局部绑定，按原顺序逐步插值。已用安装器升级的用户可执行 `python3 scripts/local_toolchain.py rollback --prefix "$HOME/.local/share/gofa"`，手动解压的用户切回旧版 bin 目录。回退后重新构建项目，并按需重新安装对应 VSIX。

## 本地验证

- 在首版源码副本中使用候选分支的 [编译器测试](../internal/compiler/m21_language_test.go) 和 [LSP 测试](../internal/lsp/m20_test.go) 对照。两版的 Unicode 插值位置测试均通过。嵌套限制另用两个 CLI 检查相同输入。
- 全量竞态回归 `go test -race -count=1 ./...` 通过。新增快速修复断言后又单独复跑了 LSP 竞态测试和静态检查。
- 构建、`go vet ./...`、生产与测试模式检查、格式检查、API / Issueboard / Orders / Inventory 竞态测试、VS Code 桥接和 Windows amd64 编译器测试交叉编译通过。
- [发布测试](../cmd/gofa/m19_test.go) 覆盖打包失败保护旧文件、写清单失败回滚。五个目标包的文件名与外层清单一致，逐包核对 SHA-256、内部文件摘要、二进制架构、组件版本及 VSIX 清单。本地模拟发布命令，确认仅传入清单中五个包及清单本身，安装与迁移链接使用对应标签。
- 用首版标签源码和配套脚本构建旧包，安装到空目录，升级至候选 macOS arm64 包，再回退并卸载。三个阶段的 `examples/orders` 多包测试均通过。

## 发布前剩余检查

- [ ] 对最终提交执行 Linux 全量、最低 Go 版本、SQLite 和 Windows 短测试及专项 CI，手动勾选 macOS 任务，附运行链接。
- [ ] Windows amd64 真机按安装指南校验并运行候选包，验证升级、订单测试和回退。Linux 两种架构、macOS amd64 目前也只验证了包内容。
- [ ] 核对最终版本和变更清单，确认无已知误编译、源码误改或安装文件丢失问题，再决定是否推送 `v0.0.2-beta`。推送会自动发布预览版。
- [ ] 发布后从 Releases 重新下载并核对线上校验值，保留首版和回退说明。
