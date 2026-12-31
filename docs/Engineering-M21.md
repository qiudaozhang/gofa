# M21 真实工作负载与 Beta

[路线图](Roadmap.md) · [上一阶段](Engineering-M20.md) · [Beta 候选冻结清单](Beta-Candidate.md) · [标准库预览](Standard-Library.md)

## 21.1 三类固定工作负载

### 清单与批量数据工具：`examples/inventory`

新增 `examples/inventory` 作为文本/集合/文件/CLI 工作负载，格式为 `sku|name|quantity|unitPrice`，`#` 注释和空行跳过，输出按 `sku` 排序的固定文本报告：

- **空输入**：输出 `sku|name|quantity|total` 与 `TOTAL||0|0`，退出码 0。
- **坏行与重复键**：缺少字段、空 sku/name、负数、非法整数和重复 sku 都报告原始行号（`line N`），CLI 以非零退出且不写入目标。
- **大文件**：测试生成 5,000 行输入并校验汇总、排序和行数。
- **输出中断/失败不覆盖原文件**：写文件使用同目录临时文件 + `Rename` 原子替换，失败或上下文取消时清理临时文件并保留既有目标；`writeOutput` 通过 `std/context` 协作取消，`run` 在读取、写入前检查上下文。
- 测试位于 [`examples/inventory/inventory_test.gofa`](../examples/inventory/inventory_test.gofa)，CLI 进程级验收（空 stdin、坏输入保留既有输出）位于 [`internal/compiler/m21_workload_test.go`](../internal/compiler/m21_workload_test.go)。

### 订单库与服务：`examples/orders`

沿用 M14 方案 A 的业务结果枚举与 Go 故障注入：`examples/orders/handler_test.gofa` 覆盖接受、库存不足、过期、限购、数据库故障重试幂等五类路径；新增 `TestOrderExampleDetectsNewOutcomeBranch` 在订单领域枚举注入 `Suspended` 变体，编译器在 `handler.gofa` 的 `match` 报告 `gofa.non-exhaustive-match` 缺失分支 `SubmitOutcome.Suspended`，验证新增业务分支能发现遗漏。

### Issueboard 与 Pipeline

- **Issueboard 生命周期**：拆分为进程级 `Store`（打开一次数据库、设置单连接、初始化 schema、`close`）与请求级 timeout/语句；`App` 共享 `Store` 并映射错误为 503（取消）/504（超时）/500（其他数据库错误）。
- **幂等重复提交**：POST 支持可选 `id`，`INSERT ... ON CONFLICT(id) DO NOTHING`；相同内容重复提交返回 200 与既有记录，不同内容返回 409，首次创建返回 201。
- **新增测试**：[`examples/issueboard/handler_test.gofa`](../examples/issueboard/handler_test.gofa) 覆盖持久化与重复关闭、初始化和关闭、已过期上下文 504、已取消上下文 503、关闭数据库后 500，以及 8 路并发重复提交（恰好 1 个 201、7 个 200）和 8 路并发读取；在 `gofa test -race` 下通过。
- **Pipeline**：[`examples/pipeline/pipeline_test.gofa`](../examples/pipeline/pipeline_test.gofa) 新增超时取消阻塞转发（`std/time.sleepMillis` 后关闭 stop）、4 个 worker 共享 stop 的并发取消，以及 source→stage→stage 多阶段关闭传播与有序结果校验；既有空输入/阻塞输出/非阻塞 `select` 测试保留。

## 21.2 固定项目性能对照

固定项目位于 [`benchmarks/fixture`](../benchmarks/fixture)：

- Gofa 项目（`benchmarks/fixture/gofa`）：根包 + `model` 本地 Gofa 包，生成 2,000 条记录、筛选、稳定排序、字符串拼接；等价手写 Go 位于 `benchmarks/fixture/go`。单文件改动在临时副本上向 `main.gofa`/`main.go` 追加一个新函数后重新构建。
- 运行时分配使用单文件 `benchmarks/fixture/runtime.gofa` 与等价 `benchmarks/fixture/runtime.go`（1,200 条记录），通过 `gofa emit`/手写 Go 后运行 `go test -bench -benchmem -count=5 -benchtime=500ms`。
- 对照脚本：[`benchmarks/workloads.py`](../benchmarks/workloads.py)；诊断延迟复用 [`benchmarks/editor.py`](../benchmarks/editor.py) 的 2,000 次 LSP `didChange` 协议回放。

**测量环境**：macOS arm64，`go version go1.27.1 darwin/arm64`；M11 为提交 `6aafe33` 在独立 worktree 构建的编译器，候选为当前 `bin/gofa`，手写 Go 为等价实现。构建样本数 7，记录中位数与 P95（最近秩法），峰值内存取样本最大值（包含构建子进程 `/usr/bin/time` 报告的最大 RSS）；运行时基准样本数 5；诊断延迟 2,000 次编辑。

**场景定义**：

- **冷构建**：每个样本使用全新的 `GOCACHE` 与 `GOFA_CACHE_DIR`（M11/候选），Go 同样全新 `GOCACHE`。
- **热构建**：同一项目、同一源码，缓存预热后删除产物重新构建（Gofa 可命中二进制缓存；Go 复用 `GOCACHE`）。
- **单文件改动**：预热后在临时副本的 `main` 源文件追加一个新函数并重新构建。
- **无缓存构建**：Gofa 使用 `gofa build -no-cache`（绕过二进制缓存但复用 Go 构建缓存），手写 Go 使用热身 `GOCACHE` 的 `go build`（Go 没有外层二进制缓存）。

### 构建、峰值内存与产物

| 场景 | M11 中位/P95 (ms) | 候选 中位/P95 (ms) | 等价 Go 中位/P95 (ms) | M11/候选/Go 峰值 RSS (MiB) |
|---|---:|---:|---:|---:|
| 冷构建 | 2603.65 / 3809.80 | 2188.87 / 2848.49 | 2092.68 / 2535.72 | 298.77 / 294.23 / 295.06 |
| 热构建 | 83.01 / 88.45 | 104.30 / 161.17 | 109.79 / 114.43 | 27.45 / 27.97 / 67.91 |
| 单文件改动 | 183.53 / 195.20 | 195.61 / 203.23 | 107.75 / 114.93 | 68.83 / 69.02 / 68.67 |
| 无缓存构建 | 171.12 / 248.46 | 162.70 / 184.08 | 105.78 / 130.33 | 68.61 / 68.77 / 68.58 |

产物大小：M11 `2,465,346` 字节，候选 `2,465,346` 字节，手写 Go `2,448,322` 字节（当前生成 Go 与 M11 相同，仅示例/文档/测试变更）。

### 运行时分配与诊断延迟

| 实现 | ns/op 中位数 | B/op 中位数 | allocs/op 中位数 |
|---|---:|---:|---:|
| M11 生成的 Go | 267,855.0 | 284,065.0 | 3,636 |
| 候选生成的 Go | 273,494.0 | 284,065.0 | 3,636 |
| 等价手写 Go | 174,321.0 | 100,600.0 | 2,305 |

| 诊断 | 编辑样本 | p50 (ms) | P95 (ms) | 峰值 RSS (MiB) |
|---|---:|---:|---:|---:|
| M11 | 2,000 | 0.092 | 0.134 | 18.08 |
| 候选 | 2,000 | 0.108 | 0.125 | 15.09 |

**数据结论与投入决定**：

- 候选冷构建比 M11 快约 16%，无缓存构建略快；热构建与单文件改动略慢于 M11（样本数 7，机器噪声范围内；单文件改动仍比手写 Go 慢约 88ms），产物大小与手写 Go 相差约 0.7%。
- 运行时分配 M11 与候选完全一致，说明当前性能差异来自生成 Go 中的集合回调/临时变量，而非后续语义检查；候选 ns/op 为手写 Go 的 1.57 倍、B/op 与 allocs/op 约 2.8/1.58 倍，属于明确可观测但可接受的预览期开销，关键路径应先看 `gofa emit`。
- 诊断延迟候选 P95 略优、p50 略高，峰值内存更低，满足当前交互编辑使用。
- 依据实测，**暂不投入函数级增量编译、`gofa test` 结果缓存或集合 lowering 重写**：单文件改动已低于 250ms，真正的大头是首次 Go 工具链冷构建（约 2.2s），增量函数级/测试缓存收益不足以覆盖复杂度；若后续真实大项目单文件改动或分配数据显著恶化，再按相同脚本复测并重开评估。
- **2026-12-29 决定**：项目负责人确认接受上述实测结果作为 Beta 预览性能基线（单文件改动约 196ms、运行时分配约为等价手写 Go 的 1.6–2.8 倍在预览期可接受），当前不投入函数级增量、测试结果缓存或集合 lowering 重写；该基线作为 Beta 已知限制记录，复审条件为真实项目性能反馈或数据显著恶化。
- **2026-12-29 后续生成优化**：按上述复审条件先处理了热点生成形状，不等待重开评估——字符串插值对 `string` 直接拼接、对 `int`/`bool` 使用 `strconv`（其余类型保留 `fmt.Sprint`），`filter` 按输入长度预分配，`sortedBy` 改用 `slices.SortStableFunc` + `cmp.Compare` 替代反射驱动的 `sort.SliceStable`。同一脚本 5 样本复测（m11 参数为优化前二进制 `/tmp/gofa-now`，candidate 为优化后）：构建指标无回退（冷构建 1897.55→1842.74ms，热构建 88.32→90.56ms，单文件改动 186.80→187.51ms，无缓存 144.99→145.91ms），产物由 2,465,346 降至 2,431,346 字节；运行时分配经三轮生成优化由 `252,363 ns/op, 284,064 B/op, 3,636 allocs/op` 降至 `81,432 ns/op, 141,328 B/op, 2,304 allocs/op`（第一轮后为 `117,284 / 238,928 / 2,314`，第二轮将 `sortedBy` 的 pair 改为 key+原始索引条目，第三轮对“紧邻计数区间循环前声明为空、循环体顶层仅 push 一次”的本地列表按循环边界插入 `make([]T, 0, end-start)` 预分配），分配次数已与等价手写 Go 持平（`176,227 ns/op, 100,600 B/op, 2,305 allocs/op`）。剩余字节差主要来自 `sortedBy` 必须保留输入并返回新列表所需的索引/结果切片和 `filter` 为单遍调用谓词预留的输入长度容量；本轮不改语言语义与兼容边界。

复现命令（需先构建 M11 与候选二进制）：

```sh
git worktree add --detach /tmp/gofa-m11 6aafe33
(cd /tmp/gofa-m11 && go build -o /tmp/gofa-m11-bin ./cmd/gofa)
go build -o bin/gofa ./cmd/gofa
python3 benchmarks/workloads.py --m11 /tmp/gofa-m11-bin --candidate bin/gofa --samples 7
```

## 21.3 Beta 候选冻结与限制

候选语法、标准库公开 API、CLI、模块布局、生成 Go 边界和已知限制记录在 [Beta 候选冻结清单](Beta-Candidate.md)。冻结前根据独立试用修正了文档与实现不一致的描述（Map 字面量与非解构 `getEntry`、`for` 中的 `break`/`continue`、`catch` 结果类型、`??` 优先级、`match`/`emit` 行为、`else if` 与带块 Lambda 等），并为误用 `getEntry` 增加明确诊断。候选期不新增未经真实用例证明的语言语法；版本保持 `0.0.0-dev`，是否进入 Beta/发布由负责人确认。

## 21.4 独立文档试用

2026-12-29 由一名未参与 Gofa 实现的独立试用者（全新上下文，只阅读用户文档，不查看编译器源码或测试）按[入门教程](Tutorial.md)、[语言参考](Language-Reference.md)、[标准库预览](Standard-Library.md)、[Go 迁移对照](Go-Migration.md)、[诊断手册](Diagnostics.md) 与 [Beta 候选清单](Beta-Candidate.md) 从零完成试用。

- **环境与路径**：macOS arm64、Go 1.27.1、编译器 `bin/gofa`（`gofa version --json` 显示组件均为 `0.0.0-dev`、最低 Go 1.23）；试用项目位于仓库外临时目录（`/tmp/gofa-beta-trial/demo` 等），未修改仓库文件。
- **完成情况**：`gofa init` 生成项目并运行/检查/格式化/测试；扩展为 `main` + `lib` 两包并 `import gofa`；使用结构体、枚举 + `match`、`throws`/`try`/`catch`/`wrap`、`T?`/`if let`/`?.`/`??`、列表与 Map、插值、`for`/`if`/`loop`；使用 `std/text`、`std/fs`（临时目录与清理）、`std/json`、`std/time`/`std/context`；调用 Go `strings.TrimSpace` 并用 `gofa emit` 检查；运行 `gofa test -race`、`gofa build` 并执行产物。最终项目测试 5 项全部通过，`gofa build` 二次覆盖保护按文档拒绝覆盖并返回状态码 1。
- **试用发现与处理**（初始试用均有可绕开的路径，无阻塞完成）：

| # | 发现 | 处理 |
|---|---|---|
| 1 | 文档写 `Map<int, string> { 1: "a" }`，实际解析失败，需省略类型前缀写 `{ 1: "a" }` | 修正语言参考、标准库与 Beta 清单的 Map 字面量说明 |
| 2 | 文档列 `getEntry` 像普通方法，实际只支持 `let (value, ok) = map.getEntry(key)` 两变量解构 | 文档明确解构限定；编译器对非解构调用报告 `getEntry requires destructuring: let (value, ok) = map.getEntry(key)` 并补回归测试 |
| 3 | 语言参考/清单把 `break`/`continue` 列在通用控制流中，但 `for` 内被拒，只能在 `loop` 使用 | 文档明确仅 `loop` 内可用（`for` 使用条件守卫）；记录为候选限制 |
| 4 | 教程两包注释 `app/main.gofa` + `import gofa "lib"` 未说明导入路径相对模块根，按 `app` 为子目录时失败 | 教程明确模块根与 `import gofa "app/lib"` 写法 |
| 5 | 未说明 `try ... catch` 的 catch 分支必须产生成功类型兼容值 | 在教程、语言参考与迁移对照补充结果类型/退出规则 |
| 6 | 列表/Map 不支持 `==` 结构比较未说明 | 语言参考与 Beta 清单记录限制与逐项比较方式 |
| 7 | `??` 相对 `==` 的优先级未说明（`x ?? 0 == 1` 被解析为 `x ?? (0 == 1)`） | 语言参考明确 `??` 优先级最低且右结合，比较需加括号 |
| 8 | `match` 不能作独立语句，分支不能直接写 `throw` | 语言参考明确 `match` 仅在表达式位置、错误分支使用语句级 `if`/`throw` 或辅助函数；Beta 清单记录限制 |
| 9 | 多包项目 `gofa emit .` 只输出根包，文档未说明 | 语言参考明确 `emit` 输出目标包，子包需分别执行 |

试用者认为 `Standard-Library.md` 的签名/失败语义/清理指引、`Diagnostics.md` 的诊断格式与 `gofa.unhandled-error` 快速修复、以及 `Go-Migration.md` 的枚举/可选/错误对照最有帮助。上述文档修正与诊断补充已纳入本阶段提交后，常规文档可运行示例测试继续保持通过。

### 第二轮独立试用（冻结后复验）

2026-12-29 在文档修正后，由另一名未参与实现且全新上下文的独立试用者再次只读用户文档从零完成试用（工作区 `/tmp/gofa-beta-trial-2`，未修改仓库）：

- **完成情况**：`gofa init`、根目录与嵌套目录两包 `import gofa`、结构体/枚举 + `match`/`throws`/`try ... catch` 产出成功类型/`wrap`/可选值/列表与 Map（包括 `{ key: value }` 字面量与 `let (value, ok) = getEntry(key)`）/`loop` 与 `break`/`continue`/嵌套字符串插值/开放切片/元组返回解构、`std/text`/`fs`/`json`/`time`/`context`/`errors`、Go `strings`/`strconv` 互操作、`gofa emit`（根包/子包/`--lines`）、`check --tests`、`fmt --check`、`test -race`、`build` 与覆盖保护全部按文档通过；未出现阻塞。
- **新增低优先级问题与处理**：
  1. 缺失本地 `import gofa` 目录时只返回未定位的 `open ...` 错误：已在加载阶段返回带导入位置的 `cannot resolve local Gofa package` 诊断（LSP 标识 `gofa.import-unresolved`）（`internal/compiler/project.go`），新增 `TestMissingLocalGofaImportReportsCode` 回归测试。
  2. `getEntry` 解构第一项类型是普通 `V` 而非 `V?`（缺失时为零值且 `ok == false`）未写明：语言参考、标准库索引与 Beta 清单已补充。
  3. 旧版试用记录称 `?.` 仅支持字段访问；当前实现同时支持 `value?.field` 与 `value?.method()`，以语言参考为准。
  4. `for` 内 `break`/`continue` 被拒与第一轮后的文档一致，确认文档准确、限制可接受。
- 第二份报告确认第一轮文档修正生效：Map 字面量、`getEntry` 解构、`catch` 成功类型、`??` 括号优先级、`match` 表达式位置、`emit` 包粒度和两包导入路径均按修正后的文档工作。

## 21.5 Windows 运行时堆栈测试修正

Windows CI 的跨平台短测试发现：Windows 上 Go 堆栈会把 `//line` 记录的绝对路径规范化为正斜杠，而测试用 `filepath.Join` 生成反斜杠路径做 `strings.Contains`，导致 `TestRuntimePanicMapsToGofaSource` 与 `TestRuntimeStackLocatesGofaSourceAndEmitLines` 误报。新增测试辅助 `containsSourceLocation`（双方统一 `filepath.ToSlash`，Windows 下忽略大小写）替换精确路径比较；编译器生成的 `//line` 与 `emit --lines` 输出不变。相关测试：[`internal/compiler/platform_test.go`](../internal/compiler/platform_test.go)、[`internal/compiler/m20_test.go`](../internal/compiler/m20_test.go)、[`cmd/gofa/m20_test.go`](../cmd/gofa/m20_test.go)。

## 21.6 验证

在最终代码上执行：

- `go build -o bin/gofa ./cmd/gofa`
- `go vet ./...`
- `go test -count=1 ./...`
- `go test -race -count=1 ./...`
- `./bin/gofa check ./...`、`./bin/gofa check --tests ./...`、`./bin/gofa fmt --check ./...`
- `examples/api`、`examples/orders`、`examples/issueboard`、`examples/pipeline`、`examples/inventory` 的 `../../bin/gofa test -race ./...`
- `node editors/vscode/bridge.test.js "$PWD/bin/gofa"`
- `GOOS=windows GOARCH=amd64 go build ./...`、`GOOS=linux GOARCH=arm64 go build ./...`（及 Windows 测试二进制交叉编译）
- 性能对照脚本 `benchmarks/workloads.py`（结果见 21.2）

新增/修改测试位于 [`examples/inventory`](../examples/inventory)、[`examples/issueboard/handler_test.gofa`](../examples/issueboard/handler_test.gofa)、[`examples/pipeline/pipeline_test.gofa`](../examples/pipeline/pipeline_test.gofa)、[`internal/compiler/m21_workload_test.go`](../internal/compiler/m21_workload_test.go) 以及 Windows 路径辅助测试。

### 验证结果

2026-12-29 在 macOS arm64、Go 1.27.1 上执行：

| 命令 | 结果 |
|---|---|
| `go build -o bin/gofa ./cmd/gofa`、`go vet ./...` | 通过 |
| `go test -count=1 ./...` | 通过（`cmd/gofa`、`internal/compiler`、`internal/lsp`、`internal/version`；含文档可运行示例） |
| `go test -race -count=1 ./...` | 通过 |
| `./bin/gofa check ./...`、`./bin/gofa check --tests ./...`、`./bin/gofa fmt --check ./...` | 通过 |
| `examples/api`、`examples/orders`、`examples/issueboard`、`examples/pipeline`、`examples/inventory` 的 `gofa test -race ./...` | 全部通过 |
| `node editors/vscode/bridge.test.js "$PWD/bin/gofa"` | 通过 |
| `GOOS=windows GOARCH=amd64 go build ./...`、`GOOS=linux GOARCH=arm64 go build ./...` | 通过 |
| `benchmarks/workloads.py --samples 7` | 通过，数据见 21.2 |
| GitHub Actions（提交 `d1702a1`） | 全部任务通过，包括最低 Go 1.23、Linux/macOS/Windows 跨平台短测试、SQLite 示例与稳定版全量回归 |


## 21.7 Beta 宣布前检查清单

| 条件 | 状态 |
|---|---|
| 三类固定工作负载与竞态测试通过 | 已完成（21.1） |
| 固定项目 M11/候选/手写 Go 性能对照与数据结论 | 已完成（21.2） |
| 候选语法、标准库、CLI、生成 Go 边界与已知限制冻结 | 已完成（[Beta-Candidate.md](Beta-Candidate.md)） |
| 独立文档试用至少一次且无阻塞 | 已完成两轮；问题均已关闭或明确限制（21.4） |
| 性能预算接受 | 已确认 Beta 预览性能基线；不投入函数级增量/测试结果缓存/集合重写（21.2） |
| CI 最低 Go、Linux/macOS/Windows 跨平台、SQLite 示例与全量回归 | 提交 `da058ae` 已确认全部通过（含诊断标识调整与文档更新） |
| 公开分发决定 | 已确认：MIT 许可证；版本采用 `0.0.x-beta`（当前 `0.0.1-beta`）；公开 Beta 通过 GitHub Releases 分发跨平台工具链，VS Code Marketplace 发布暂缓 |


## 21.8 Beta 前诊断标识调整

2026-12-29 项目负责人反馈 `E0100` 这类数字诊断码更像业务错误码而不是语言诊断，决定在 Beta 前调整：

- **CLI 输出**：改为 `文件:行:列: error: 信息`，保留源码片段、插入符与修复提示，不再显示数字编号。
- **LSP/机器可读 `code`**：保留稳定符号标识 `gofa.unknown-name`、`gofa.semantic-error`、`gofa.duplicate-declaration`、`gofa.unhandled-error`、`gofa.import-unresolved`、`gofa.non-exhaustive-match`；无法归类时不返回 `code`，取消 `E0100` 万能兜底。快速修复按 `gofa.unhandled-error` 匹配。
- **修正错分**：递归常量不再误报非穷尽标识，改为 `gofa.semantic-error`；缺失 Go 导入在生成准备阶段映射到源导入位置并显示 `error: go list: ...`，不再把符号标识混入消息；缺失本地 `import gofa` 同样带源码位置。
- 更新编译器/LSP/CLI 测试与诊断、架构、教程、Beta 清单等文档；`Diagnostics.md` 的表改为 LSP 符号标识表并说明 CLI 不显示标识。回归测试覆盖 CLI 不泄露符号标识、`gofa.unhandled-error` 提示与快速修复、缺失导入定位和编译器诊断分类。


## 21.9 公开 Beta 发布决定

2026-12-29 项目负责人确认：

- **许可证**：采用 MIT，新增根 [`LICENSE`](../LICENSE)，VS Code 扩展清单标记 `"license": "MIT"`。
- **版本呈现**：公开 Beta 预览采用 `0.0.x-beta`，当前首个预览版本为 `0.0.1-beta`；`internal/version`、LSP、扩展清单、本地安装包命名和测试同步更新；本地升级/回退测试改用合成版本 `0.0.2-beta`。
- **公开渠道/VS Code 发布者**：扩展通过 VS Code Marketplace 发布。发布者不是独立“Gofa 账号”，需要负责人用 Microsoft/Azure DevOps 账号在 Marketplace 管理页创建 Publisher ID，再生成具有 Marketplace 管理权限的个人访问令牌（PAT）用于 `vsce publish`。待负责人提供发布者 ID 后更新 `editors/vscode/package.json`；PAT 仅用于本机或 CI secret，不写入仓库。


## 21.10 新手写作指南补齐

2026-12-29 项目负责人反馈：看完现有文档仍不知道 Gofa 具体该怎么写。复查后确认此前 README 偏重目标/能力/架构，语言参考偏速查，入门教程假设读者已熟悉较多语法，缺少一条从零开始、能照着写出程序的明确路径。

- 将 [`docs/Tutorial.md`](Tutorial.md) 重写为 **《Gofa 写作指南：从第一个程序到完整项目》**，按“先跑起来 → 变量/函数/控制流 → 集合/结构体/枚举 → 错误/可选值 → 接口/泛型 → 项目/测试 → 完整小程序 → 易错规则”的顺序组织。
- 补充注释写法、无分号语句、`println`、`let`/`var`/`const`、`mut`、区间/`for`/`loop`、Map 字面量与 `getEntry`、`match` 位置限制、语句级 `else if`、`break`/`continue` 仅限 `loop`、Gofa 可选值与 Go nil 区别等初学者最常卡住的规则。
- 所有 `gofa runnable` 示例均由 `internal/compiler/docs_test.go` 在 CI 中编译运行并比对输出；代码块内的“完整小程序”覆盖结构体、枚举、`match`、`List`、`throws`/`try`/`catch` 与 `std/text`。
- 根 README 与 `docs/README.md` 阅读顺序把写作指南放到最前，语言参考增加“先读指南”链接；语言参考补充注释与 `println` 事实。


## 21.11 新读者写作指南试用

在重写[写作指南](Tutorial.md)后，使用全新上下文、只读用户文档、不读取编译器源码/测试的试用者按指南从零写了一个 85 行费用记录器（`enum Category`、`struct Expense`、`std/text` 解析、`throws`/`throw`、`try ... catch`、`Map<string, int>` 汇总、`mut` 参数、`match` 与格式化），`gofa check`/`run`/`fmt` 均成功。发现并修正的文档缺口：

- **`catch` 分支类型**：`let x: int? = try parse() catch err { nil }` 不成立，因为 `catch` 必须产出 `try` 成功类型 `T`，外层 `T?` 标注不影响分支检查；补充辅助函数内 `return nil` 的惯用写法与可运行示例，并说明 `void` 调用/报错 `cannot use () as T in catch expression`。
- **循环中跳过失败项**：补充“`for` 不能用 `continue`”与辅助函数返回 `bool`/可选值的建议，避免只能靠试错绕开。
- **其他小规则**：补充 `if let ... else`、导入默认命名空间取路径最后一段与 `as`/`_`、Map 键必须可比较（含枚举键示例）、错误值 `${err}` 插值与 `std/errors`。
- 根 README、文档中心与语言参考同步更新；新增可运行示例继续由 `TestDocumentedRunnableExamples` 执行。

## 21.12 GitHub Beta 发布通道

- 新增 `scripts/release.py`：交叉构建 Linux amd64/arm64、macOS amd64/arm64、Windows amd64 的编译器二进制；通过 `scripts/local_toolchain.py package --version-json` 为每个目标写入正确平台/架构的版本元数据，输出 `gofa-toolchain-<version>-<goos>-<goarch>.zip` 与合并 `SHA256SUMS`；每个压缩包在生成后重新解包校验文件树、元数据与二进制。
- 新增 `.github/workflows/release.yml`：推送 `v*-beta*` tag 时校验 tag 与 `internal/version` 版本一致，运行发布构建并通过 GitHub CLI 创建 prerelease。
- 新增 [Beta 下载与安装](Install.md)：平台包清单、SHA-256 校验、macOS/Linux/Windows 解压使用、Go 1.23+ 运行要求、第一个程序与反馈入口；新增 `.github/ISSUE_TEMPLATE/beta-feedback.yml`。
- 回归测试 `TestReleaseBuildsCrossPlatformPackagesAndChecksums` 覆盖 Linux/Windows 交叉打包、zip 内二进制与元数据、合并校验值且不残留单包 `.sha256`。
- VS Code Marketplace 发布按负责人决定暂缓；工具链包仍附本地 VSIX，供手动安装体验。
