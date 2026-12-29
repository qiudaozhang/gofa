# M19 项目、依赖与可安装工具链

[路线图](Roadmap.md) · [架构](Architecture.md) · [上一阶段](Engineering-M18.md) · [版本对应与本地安装](Versioning.md)

## 19.1 项目初始化与依赖工具

- **`gofa init [--module path] [directory]`**：在空目录创建 `go.mod`（默认 `gofa.local/<目录名>`，Go 最低版本 1.23）、已经过格式化的 `main.gofa` 和最小 `main_test.gofa`。若非空目录、已存在文件或非目录，明确拒绝且不覆盖；创建文件使用 `O_EXCL`。
- **`gofa version [--json]`**：输出版本对应表中的编译器、内嵌标准库、LSP、VS Code 扩展版本，以及最低 Go 版本和 SQLite 示例 Go 版本；机器可读 JSON 供本地打包脚本读取。
- **`gofa tidy [--dry-run] [directory]`**：
  1. 在模块根扫描全部 `.gofa`（含 `_test.gofa`，跳过 `vendor`、隐藏目录、生成目录与嵌套模块），区分 Go 导入和 Gofa 导入。
  2. 解析外部 Gofa 模块依赖，并递归扫描这些模块，收集它们使用的 Go 导入；标准库 `std` 不进入 Go 依赖投影。
  3. 在模块根创建临时 Go 包（可见但临时目录名 `gofa_tmp_imports_*`），用空白导入把仅在 `.gofa` 中被引用的 Go 包暴露给 `go mod tidy`；命令结束（成功、失败或取消）都移除临时目录。
  4. `go mod tidy` 后恢复被 tidy 忽略的 Gofa 源码模块 `require`（从整理前的 `go.mod` 读取版本）；仅本地 `replace`/工作区等已能被 Go 工具链解析的模块可直接使用。
  5. 输出 `go.mod`/`go.sum` 的统一差异；`--dry-run` 恢复原清单，失败时自动恢复到执行前快照。
- **`gofa vendor [--dry-run] [directory]`**：复用上述临时 Go 导入投影，在临时目录仍存在时执行 `go mod vendor`，使只在 `.gofa` 中使用的 Go 依赖也进入 `vendor/`。随后把扫描到的外部 Gofa 源码模块复制到 `vendor/__gofa_src/<模块路径>`，并写入 `vendor/gofa-modules.json`（版本、相对目录）。输出 `go.mod`/`go.sum`/`vendor/modules.txt`/`vendor/gofa-modules.json` 差异；执行前把旧 `vendor/` 放到模块内隐藏备份目录，失败或 `--dry-run` 时恢复清单与整个旧 vendor 树，成功时清理备份。
- **边界**：`gofa vendor` 当前只支持独立模块（检测到活动 `go.work` 时提示使用 Go 工作区工具/`GOWORK=off`）；工作区离线仍通过 `use`/`replace` 本地源或既有 `go work vendor` 工作流。内部模块的临时目录不使用隐藏前缀，避免 Go 工具忽略导入投影；该目录在任意退出路径都被清理。原始 `go mod tidy`/`go mod vendor` 仍不认识 `.gofa` 导入，项目应通过这些 `gofa` 命令维护清单。

验收测试见 [`cmd/gofa/m19_test.go`](../cmd/gofa/m19_test.go) 的 `TestProjectInitTidyVendorOffline` 与 `TestDependencyFailureRollsBackManifests`：覆盖初始化、拒绝非空目录、两包应用、仅 `.gofa` 使用的 Go 依赖保留、过期 require 删除、tidy/vendor 差异与 `--dry-run` 不改盘、vendor 后移走全部替换源并设置 `GOPROXY=off GOSUMDB=off` 仍能运行、移除 vendored Gofa 源码时给出错误，以及失败时清单与临时目录回滚。

## 19.2 跨模块共享决议与实现

**2026-12-28 决议：直接导入 Gofa 源码，复用 Go 模块图；生成 Go API 继续作为 Go 调用方接口。** 现有项目内相对 `import gofa "model"` 不变；跨模块使用完整导入路径 `import gofa "example.org/lib/util"`（模块根路径或首段含点号的路径，或者与已知模块匹配且本地目录不存在的路径会按模块解析，避免与既有本地包冲突）。模块版本、MVS 选择、`replace`、`go.work` 覆盖和离线 vendor 都由 Go 模块机制决定，Gofa 不再引入第二套版本解析或注册表。

实现位置：

- [`internal/compiler/gofamodules.go`](../internal/compiler/gofamodules.go)：惰性加载当前模块、工作区 `use` 模块、`go list -m -json all` 结果或 vendor 清单；解析 Gofa 模块路径并递归编译外部 Gofa 包。外部包生成到调用方临时模块的 `__gofa_deps/<原始导入路径>`，`p.imp.compiled` 以生成路径共享同一 `compiledPackage`，使同一模块/类型的包身份在整次编译中唯一；`__gofa_deps` 与 `__gofa_std` 一样禁止用户直接导入。
- 跨模块包指纹包含原始导入路径、模块路径、包相对目录、源码内容与递归依赖指纹，接入既有失败/成功包缓存；循环检测同时覆盖本地包与外部包键，循环报错包含 `cycle`。
- 外部包里的 `import gofa "相对路径"` 相对于该模块根解析；跨模块导入继续解析；`std` 导入仍编译到调用方的 `__gofa_std` 并收集传递标准包。可选值跨包转换沿用 M18 辅助函数，因为外部包生成的 Go 导入路径仍是普通 Gofa 包。
- [`internal/compiler/symbols.go`](../internal/compiler/symbols.go) 的导入符号绑定新增外部类型限定符重映射：编译包记录其公开签名中使用的包限定符到实际导入路径的映射，导入方用自身别名重新限定类型，使不同别名下仍保持同一类型身份。
- `gofa vendor` 写入 `vendor/__gofa_src` 与 `vendor/gofa-modules.json` 后，resolver 在 vendor 模式优先从该清单定位 Gofa 源模块，不依赖原 `replace` 目标或模块缓存；缺失时会提示运行 `gofa vendor` 或报告无 Gofa 文件。Go 包仍通过 `-mod=vendor` 的导出加载。
- 二进制缓存键已包含工作区/替换模块与 vendor 树内容，修改伴随模块的 `.gofa` 文件会触发新的生成源码和缓存未命中。
- LSP 索引通过 [`ResolveGofaSourceDir`](../internal/compiler/gofamodules.go) 把跨模块 Gofa 导入加入 `all` 源集合，支持跨模块定义跳转与补全；[VS Code 扩展](../editors/vscode/extension.js) 的监听模式增加 `*.gofa`，伴随模块源码变化会发送 watched-files 通知并刷新诊断。

测试：

- `TestCrossModuleGofaImportRuntime`：两模块、本地 `replace`、模块内部再导入与返回可选值，验证同一结构体类型身份和可选值跨界。
- `TestCrossModuleGofaImportCycle`：A/B 模块互相导入报告循环引用。
- `TestCrossModuleGofaWorkspaceOverride`：`go.work` 覆盖模块源并在修改后重新编译得到新结果。
- `TestCrossModuleGofaMVSSelectsOneModule`：模块图同时要求 `v1.0.0` 与 `v1.2.0`，Go MVS 选中一个版本供所有 Gofa 导入共享。
- `TestM19PathsSpacesUnicodeSymlinkAndReplace`：空格/中文路径、符号链接目标、工作区替换与本地 Gofa 包；符号链接不可用的平台明确跳过。
- `internal/lsp/m19_test.go`：跨模块定义跳转、伴随模块修改后的诊断刷新与恢复。
- `cmd/gofa/m19_test.go`：跨模块工作区冷构建、缓存构建、修改伴随模块后的冷/热构建结果一致；以及 CLI vendor 离线验收。

**放弃方案**：仅生成 Go API（要求库预先提交/生成 Go 包，且 Gofa 跨包类型、公开可选值与错误/枚举映射无法通过普通 Go API 直接保持同一身份）；只做本地源码复制或独立 Gofa 注册表（需重新实现版本冲突、工作区覆盖与离线校验）。**迁移影响**：无旧本地导入迁移；跨模块目录与 Go 模块声明保持不变。**复审条件**：若跨模块编译时间、源码分发或许可证要求需要在没有 `.gofa` 源的环境消费库，再以真实双模块构建数据评估生成 Go API 的发布流程。

## 19.3 版本对应、CI 与平台

- 新增 [`internal/version/version.go`](../internal/version/version.go) 作为编译器、标准库、LSP、VS Code 扩展版本和 Go 版本基线唯一来源；LSP `serverInfo.version` 直接读取 `version.LSP`，CLI `gofa version` 输出同一组值。
- 组件统一使用 **`0.0.0-dev`** 开发占位号；不预先分配 0.6.0 之类的发布号，正式/预览版本策略留待 M22 兼容性冻结与 M23 发布时由项目负责人决定。`editors/vscode/package.json`、README 和 [`docs/Versioning.md`](Versioning.md) 同步组件对应表。`package.py` 支持可选的版本覆盖参数，配合编译器的 `-ldflags -X` 供本地升级验收构造合成版本包，不改变默认占位号。
- CI 重排为 `minimum-go`（Go 1.23、`go test -short`、示例检查/格式检查，设置 `GOTOOLCHAIN=local` 防止自动升级工具链）、`cross-platform`（Linux/macOS/Windows 稳定版 `-short` 全部包测试，Windows 额外跑路径/链接/replace 专项）、`sqlite-example`（Go 1.26、SQLite 工单集成与示例测试）和 `e2e`（稳定版全量回归、三个示例测试与 VS Code bridge）。workflow 支持 `push`、`pull_request` 和 `workflow_dispatch`，对同一引用的过期运行取消，各作业设置超时上限。这样最低 Go 版本与 SQLite 示例的 Go 版本要求在流水线中显式分开。
**2026-12-28 评审修正：M19 不预设 0.6.0 发布号，组件统一使用 `0.0.0-dev` 开发占位号，长期停留在 `0.0.x`。** 初版 M19 曾把组件统一到 0.6.0；复核后明确路线图约定“M 编号用于追踪工程进度，发布版本单独决定”，且版本号策略为：长期 `0.0.x` 开发版本线，只在真实项目/外部试用验证充分、负责人有把握时提升第二位（如 `0.1.0`），阶段编号、时间或提交数量不推动升位。因此本阶段只保留统一版本来源与对应机制。放弃：把阶段编号映射成固定发布号（如 M19→0.6.0）、按时间表自动提升版本号。迁移影响：无对外发布物；内部 `version` 默认值由 0.6.0 改为 0.0.0-dev。验证：`gofa version --json`、LSP `serverInfo`、VSIX 和本地安装包使用同一占位标识；生命周期测试通过 `-ldflags -X` 合成 `0.0.1` 构建验证安装、升级、回退与卸载。复审条件：任何第二位提升（如 `0.0.x`→`0.1.0`）需负责人基于验证证据明确批准；M22 前选定预览/RC 策略，实际对外版本号在发布授权时设置。
- 本机新增 Windows 交叉编译检查（`GOOS=windows go test -c` 覆盖 `internal/compiler`、`internal/lsp`、`cmd/gofa` 以及 `go build` 编译器），确认没有仅在 Windows 目标上出现的编译错误；真实 Windows 运行测试由 CI 执行。当前本地验收环境仍为 macOS arm64/Go 1.27.1。
- **2026-12-28 Windows CI 修正**：首次 Windows 运行暴露了测试与平台差异。测试构建的二进制按平台补 `.exe`；Go 命令的 `Dir` 与 `GOWORK` 统一使用解析后的规范路径，避免 Windows 8.3 短临时路径与长路径不一致导致 workspace 模块无法匹配；LSP 的 `fileToURI`/`filePath` 正确转换 `file:///C:/...` 与盘符路径；新增 `.gitattributes` 固定仓库文本为 LF，避免文档示例块对比受 CRLF 影响；权限与文件身份断言在 Windows 跳过不可移植的 POSIX mode/路径型 `os.SameFile` 比较；本地工具链测试按平台检查 `bin/gofa.exe`；CI actions 升级到 Node 24 版本（`checkout@v6`、`setup-go@v6`）。修正后提交 `79b1ca6` 的 GitHub Actions 运行中，最低 Go 1.23、Linux/macOS/Windows 跨平台短测试（含 Windows 路径/链接/replace 专项）、Go 1.26 SQLite 示例与稳定版全量回归全部通过。

## 19.4 本地可校验安装包

[`scripts/local_toolchain.py`](../scripts/local_toolchain.py) 提供 `package`、`install`、`upgrade`、`rollback`、`uninstall`：

- `package --compiler <bin> --output <zip>` 读取 `gofa version --json`，打包编译器/LSP 单文件、内嵌标准库（在二进制内）、`version.json`、通过 `package.py` 构建的配套 VSIX、README 和逐文件 `SHA256SUMS`，并生成 `.zip.sha256` 侧车校验值；zip 使用固定时间戳与确定性排序，权限保留可执行位。
- 安装器拒绝路径逃逸、缺文件/多文件、非单一顶层目录和任意 SHA-256 不匹配；版本目录保留在 `prefix/versions/<version>`，活动二进制原子替换为 `prefix/bin/gofa`，`state.json` 记录当前版本与历史栈。
- `upgrade` 保留旧版本，`rollback` 从历史栈切回旧版本并同步活动二进制/元数据，`uninstall` 只清理安装器管理的文件与目录。测试 `TestLocalToolchainPackageInstallUpgradeRollbackUninstall` 使用两个编译器构建（默认 `0.0.0-dev` 与通过 `-ldflags -X gofa/internal/version...` 合成的测试版本 `0.0.1`，后者不代表发布号决定）走完打包、安装、升级、回退、损坏包拒绝和卸载，并核对侧车 SHA-256。

**2026-12-28 决议：许可证、公开分发渠道和扩展发布者继续由项目负责人决定；M19 只交付本地校验安装包，不进行对外发布。** 理由：这些是法律和对外承诺选择，不应由实现阶段单方面决定；本地包已能验证校验、安装、升级、卸载与回退。**放弃方案**：在本阶段自行选择许可证、发布到扩展市场或公共包索引。**迁移影响**：无对外发布物；后续选择后需要在版本对应表增加发布渠道/许可证/支持承诺，并重新执行 M22 的包内容、许可证与离线安装检查。**复审条件**：准备任何仓库外分发或邀请外部用户安装前，必须先由项目负责人选定许可证、渠道与发布者并授权发布。

## 验证

在最终代码上执行：

- `go build -o bin/gofa ./cmd/gofa`
- `go vet ./...`
- `go test -race -count=1 ./...`
- `./bin/gofa check ./...`
- `./bin/gofa check --tests ./...`
- `./bin/gofa fmt --check ./...`
- `examples/api`、`examples/issueboard`、`examples/orders` 的 `../../bin/gofa test -race ./...`
- `node editors/vscode/bridge.test.js "$PWD/bin/gofa"`
- `GOOS=windows GOARCH=amd64 go test -c`（`internal/compiler`、`internal/lsp`、`cmd/gofa`）与 `GOOS=windows GOARCH=amd64 go build -o /tmp/gofa.exe ./cmd/gofa`
- 本地安装包脚本通过 `TestLocalToolchainPackageInstallUpgradeRollbackUninstall` 调用 `scripts/local_toolchain.py` 验证打包与生命周期，并在临时前缀运行安装后的 `gofa version --json`

M19 新增测试位于 [`internal/compiler/m19_test.go`](../internal/compiler/m19_test.go)、[`internal/lsp/m19_test.go`](../internal/lsp/m19_test.go)、[`cmd/gofa/m19_test.go`](../cmd/gofa/m19_test.go) 和 [`internal/version/version_test.go`](../internal/version/version_test.go)。既有 M1–M18 测试、golden 快照、示例和编辑器 bridge 保持通过。

## 两轮健壮性审核与跨平台验证

2026-12-29，针对从 `92a05b9`（含）到 `9d333ed` 的变更完成两轮审核。修复与回归测试一并提交到 [`40fe6ce`](https://github.com/qiudaozhang/gofa/commit/40fe6ce2165bec590dda57e1c2e1d32b7b0c0e76)，组件版本维持 `0.0.0-dev`。

### 第一轮 · 失败恢复、模块解析与插值

| 场景 | 修复后的行为 | 回归测试 |
|---|---|---|
| 编译失败后重试 | 同一个 `Project` 再次加载仍会报告错误，修正源码后可以重新编译。模块查询失败会丢弃不完整的列表，取消或超时不会写入外部包错误缓存。 | [TestLoadRetriesFailedPackage、TestVendorManifestRetry](../internal/compiler/m19_test.go) |
| 嵌套模块与未保存文件 | 编译器与依赖工具按最长模块路径前缀匹配。跨模块检查读取编辑器中未保存的源码，缓存区分源码目录、生成路径和依赖清单。 | [TestNestedModuleOverlay](../internal/compiler/m19_test.go)、[TestResolveNestedGofaModule](../cmd/gofa/m19_test.go) |
| 依赖整理与回滚 | `tidy` 和 `vendor` 在失败或试运行后报告恢复错误。若旧 vendor 目录无法恢复，保留备份并在错误中给出路径。 | [TestRestoreVendorKeepsBackupOnFailure](../cmd/gofa/m19_test.go) |
| 本地安装与升级 | 拒绝重复的归档或校验条目，首次安装保护已有二进制。切换版本前先准备文件，最后更新状态。回退失败后可以重试，卸载保留未登记的版本目录。 | [TestLocalToolchainPackageInstallUpgradeRollbackUninstall](../cmd/gofa/m19_test.go) |
| 字符串插值 | 表达式解析器识别插值的结束位置，能处理嵌套分支、引号中的 `}` 和连续插值。 | [TestNestedInterpolationExpressions](../internal/compiler/m16_test.go) |

### 第二轮 · 语言语义、标准库与编辑器

- **文件复制与 JSON**　`copyFile` 和 `copyFileContext` 在截断普通目标文件前检查已打开的文件句柄，拒绝目录源以及指向同一文件的路径或硬链接。JSON 编码与解析统一限制数组和对象嵌套深度，128 层成功，129 层返回错误。见 [TestCopyRejectsSameFile、TestJSONEncodingDepth](../internal/compiler/m18_test.go)。
- **跨包可选值**　列表和映射支持双向递归转换，记录解构、枚举构造与匹配、`catch` 分支使用正确的可选值表示。泛型转换依据原始声明，调用方传入的 `Box<int?>` 和 `identity<int?>` 保留调用方类型。见 [跨包运行测试](../internal/compiler/m18_test.go)和 [TestCrossPackageGenerics](../internal/compiler/m5_test.go)。
- **分支与模式匹配**　有类型提示的分支可以返回 `nil` 或空列表。匹配时区分 `Some(x)` 与 `Some.Ready`，允许未使用的可选模式绑定。连续 `else if` 受语法嵌套深度限制。见 [M16 回归测试](../internal/compiler/m16_test.go)和 [TestParserDepthBudget](../internal/compiler/fuzz_test.go)。
- **重命名与依赖刷新**　重命名解构变量会把 `{ value }` 展开为 `{ value: renamed }`，保留原字段名。从库模块发起重命名也会检查同一 `go.work` 中未打开的调用文件。VS Code 监听 `gofa-modules.json`，并在请求期间有 Gofa 文档打开、关闭或修改时拒绝过期编辑。见 [局部绑定测试](../internal/lsp/rename_test.go)、[工作区重命名测试](../internal/lsp/m19_test.go)和 [VS Code 桥接测试](../editors/vscode/bridge.test.js)。

### 验证结果

[`40fe6ce` 的 GitHub Actions 运行 #52422760571](https://github.com/qiudaozhang/gofa/actions/runs/52422760571) 首次运行 **6/6 通过**。三个操作系统都执行了短测试，完整回归在 Linux 上执行。

| 任务 | 验证范围 | 结果 |
|---|---|---|
| 最低 Go 1.23 | 构建、静态检查、短测试与竞态检测、示例和格式检查 | [通过](https://github.com/qiudaozhang/gofa/actions/runs/52422760571/job/162162552041) |
| Ubuntu | 稳定版 Go 短测试 | [通过](https://github.com/qiudaozhang/gofa/actions/runs/52422760571/job/162162552494) |
| macOS | 稳定版 Go 短测试 | [通过](https://github.com/qiudaozhang/gofa/actions/runs/52422760571/job/162162552723) |
| Windows | 稳定版 Go 短测试及路径、链接、工作区、vendor 和 replace 专项 | [通过](https://github.com/qiudaozhang/gofa/actions/runs/52422760571/job/162162552531) |
| SQLite 示例 | Go 1.26 工单集成与示例竞态测试 | [通过](https://github.com/qiudaozhang/gofa/actions/runs/52422760571/job/162162552549) |
| 稳定版 Go 完整回归 | 全仓库检查、格式检查、全量竞态测试、API／工单／订单示例与 VS Code 桥接 | [通过](https://github.com/qiudaozhang/gofa/actions/runs/52422760571/job/162162552488) |

本地在 macOS arm64、Go 1.27.1 上通过了 `go test -count=1 ./...`、`go test -race -short -count=1 ./...`、`go vet ./...`、格式检查和 VS Code 桥接测试。`FuzzParseAndFormat` 在 15 秒的本地模糊测试中执行了 153,726 次，未发现崩溃或重复格式化结果不一致。
