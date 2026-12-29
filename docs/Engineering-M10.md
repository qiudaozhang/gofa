# Gofa M10 Go 工作区、vendor 与模块环境

> 文档索引：[文档中心](README.md) · [架构说明](Architecture.md) · [当前能力](../README.md)

## 能力范围

M9 之前编译器只按最近的 `go.mod` 解释依赖，并在所有 Go 工具链调用中强制 `GOWORK=off`、`-mod=readonly`。M10 补齐真实 Go 项目的模块环境，使检查、LSP、构建、测试和二进制缓存使用与 Go 工具链一致的依赖视图：

- 自动发现当前模块所属的 `go.work` 工作区；支持显式的 `GOWORK=<path>` 与 `GOWORK=off`；
- 加载工作区 `use` 的其他 Go 模块，以及 `go.work` 中的 `replace`；模块必须列在工作区中，否则返回带修复建议的 `gofa.import-unresolved` 诊断；
- 支持工作区级 vendor（`go work vendor` 生成的 `<workspace>/vendor`）与普通模块级 vendor（`<module>/vendor`），优先使用 `-mod=vendor`；
- 为生成 Go 代码创建的临时模块保留工作区布局、工作区 `replace` 与 vendor 目录；
- 把 `go.work`、vendor 清单和工作区模块内容纳入 LSP 清单失效与磁盘二进制缓存键；
- 在 workspace 模式显式传递 `-mod=readonly` 或 `-mod=vendor`，避免外部 `GOFLAGS=-mod=mod` 与 Go 工作区规则冲突。

## 工作区发现与临时模块

环境探测位于 `internal/compiler/environment.go`：

1. 从目标目录向上查找最近的 `go.mod` 作为模块根；没有 `go.mod` 的独立脚本忽略工作区；
2. 按 Go 规则确定活动工作区：`GOWORK=off` 禁用，显式 `GOWORK` 使用指定文件，否则向上查找 `go.work`；
3. 通过 `go work edit -json` 解析 `use`、`replace` 与 Go 版本，并按 `go.work` 内容缓存解析结果；
4. 校验当前模块位于工作区 `use` 列表中；工作区模式下只在工作区根检测 `vendor/modules.txt`，否则在模块根检测；
5. `resolver` 对 `go list` 设置对应的 `GOWORK`、`-mod=readonly` 或 `-mod=vendor`，并复用统一的 Go 导出加载器。

`Project.Write` 写入临时模块时：

- 非 vendor 模式继续把模块 `go.mod` 的相对 `replace` 改写为绝对路径；
- 工作区模式额外生成临时 `go.work`：当前模块用 `"."` 表示，其他 `use` 模块使用绝对路径，`go.work` 的 `replace` 保留；
- vendor 模式保持模块 `go.mod` 的相对 `replace` 原文，使 `go.mod` 与 `vendor/modules.txt` 的一致性检查保持有效；
- 临时模块通过符号链接引用原始 vendor 目录；不支持符号链接的平台回退为目录复制；
- 工作区 vendor 若包含可安全镜像的相对 `replace` 路径，会在临时目录中保留相同相对路径的链接，避免 `modules.txt` 路径不一致。

## 缓存与 LSP

- `Checker` 的清单键现在覆盖 `go.mod`、`go.sum`、活动 `go.work` 内容与路径，以及 `vendor/modules.txt` 的内容与路径；这些文件变化时重建 resolver，未变化时继续复用 Go 导出和 Gofa 包缓存；
- Go 列表/构建命令使用与探测结果一致的 `GOWORK`；临时工作区路径经过规范化，避免 macOS 等系统下 `/var` 与 `/private/var` 逻辑路径差异导致 `use "."` 匹配失败；
- `gofa build`/`run` 的二进制缓存键新增工作区使用模块树、工作区本地 `replace` 目标和 vendor 树内容；修改工作区伴随模块或 vendored 源码会触发重新构建；
- 缓存键与临时工作区生成均保持普通模块（无 `go.work`、无 vendor）的既有行为不变。

## 诊断与边界

常见环境诊断使用 `gofa.import-unresolved`：

- `module <dir> is not listed in workspace <go.work>; run 'go work use <dir>'`：当前模块不在活动工作区 `use` 列表中；
- `GOWORK <path>: ...`：显式指定但无法读取的工作区文件；
- `go work edit -json: ...`、`go list: ...`：沿用 Go 工具链的原始失败原因，并附带源码位置。

当前边界：

- `import gofa "..."` 仍相对于当前模块根解析，不跨独立 Go 模块查找 Gofa 包；工作区主要用于解析 Go 模块依赖；
- 工作区级 vendor 中若 `replace` 使用 `../` 越出临时模块目录等非常规相对路径，Go 的 vendoring 一致性检查仍可能拒绝该布局；
- 仍未完整覆盖任意 CGO 交叉编译、复杂工具链选择或 `go.work` 之外的专有模块代理配置；
- 与 M5 一致，Go 工具链不识别 `.gofa` 导入，纯 Gofa 项目运行 `go mod tidy` 或 `go mod vendor` 前需要确保 Go 侧能看到对应依赖（例如通过 `replace`/`require` 或临时 Go 源文件）。

## 验证

新增测试：

- `TestGoWorkspaceRuntime`：工作区伴随模块的 Go 泛型导入与本地 Gofa 包混用，经编译与生成模块测试运行；
- `TestGoWorkspaceReplaceAndDisabled`：工作区 `replace` 运行时、`GOWORK=off` 下的依赖错误、未列入工作区模块的诊断；
- `TestGoVendorRuntime`：模块 vendor 检测、vendored 副本优先于修改后的替换模块，以及修改 vendored 源码后的重新编译；
- `TestGoWorkspaceVendorRuntime`：`go work vendor` 工作区 vendor 与相对工作区 `replace`；
- `TestCheckerInvalidatesWorkspaceAndVendorManifests`：`go.work` 与 `vendor/modules.txt` 变化触发 resolver 重建；
- `TestBuildBinaryCacheWorkspace`、`TestBuildBinaryCacheVendor`：二进制缓存键包含工作区模块与 vendor 内容，并验证命中、失效与输出更新。

完整回归仍执行：

```sh
go build -o bin/gofa ./cmd/gofa
go vet ./...
go test -race -count=1 ./...
./bin/gofa check --tests ./...
./bin/gofa fmt --check ./...
cd examples/api && ../../bin/gofa test -race ./...
cd examples/issueboard && ../../bin/gofa test -race ./...
node editors/vscode/bridge.test.js "$PWD/bin/gofa"
```

## 相关文档

- [文档中心](README.md) · [架构说明](Architecture.md) · [根 README](../README.md)
- 里程碑：[M5](Engineering-M5.md) · [M6](Engineering-M6.md) · [M7](Engineering-M7.md) · [M8](Engineering-M8.md) · [M9](Engineering-M9.md)

后续阶段见 [M11 编译正确性与文件安全](Engineering-M11.md)，其中更新了临时工作区写入顺序和构建缓存算法。
