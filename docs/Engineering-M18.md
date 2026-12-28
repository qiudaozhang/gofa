# M18 日常应用与 Go 互操作

[路线图](Roadmap.md) · [架构](Architecture.md) · [上一阶段](Engineering-M17.md) · [标准库预览](Standard-Library.md)

## 18.1 标准库扩展与验收样例

本阶段在 M17 内嵌标准库之上增加了日常应用需要的五个包，并扩展现有的文件和流接口：

- **`std/time`**：以不透明 `Time` 记录封装 Go `time.Time`，提供 `now`、`fromUnixSeconds`/`fromUnixMillis`、`parseRFC3339`（失败沿 `throws` 返回 Go 解析错误）、`formatRFC3339`（`RFC3339Nano`）、自定义 Go 布局 `format`、Unix 秒/毫秒、日期时间分量、`addSeconds`/`addDays` 和可失败的 `sleepMillis`。`fromUnix*` 返回 UTC；`parseRFC3339` 保留输入偏移；`addSeconds` 秒级算术通过 Unix 毫秒并保留原时区。新增语法外的 Go 函数值/字段调用用于包装 Go API，但不暴露 Go 类型。
- **`std/env`**：`get` 返回 `string?`（`os.LookupEnv`），`getOr` 提供默认值，`has` 区分空串与缺失，`set`/`unset` 沿 `throws` 返回环境错误，`all` 返回按名称排序的 `Entry { name, value }` 列表。
- **`std/os`**：`args` 返回包含程序名在内的进程参数列表（与 Go `os.Args` 一致），`executable` 与 `workingDir` 可失败。
- **`std/json`**：使用递归枚举 `Value`（`Null`、`Bool`、`Number`、`String`、`Array`、`Object`）作为统一树模型，`parse` 严格校验语法、UTF-8、转义/代理对、尾随数据和 128 层嵌套上限；`encode` 校验非有限浮点数与无效 UTF-8，按字典序排列对象键以保证确定性输出。配套 `get`/`field`/`typeName`、`stringValue`/`boolValue`/`numberValue`/`intValue`、`arrayValue`/`objectValue` 提供显式取值和失败语义。`Number` 使用 `float64`，`intValue` 仅接受可精确表示范围内的整数值。
- **`std/context`**：以 `Context`（Go `context.Context` 的只读包装）和 `Cancel`（上下文与 Go `CancelFunc`）提供 `background`、`withCancel`、`withTimeout`、`isDone`、可失败的 `check`、`isCanceled`、`canceled`/`deadlineExceeded` 哨兵和 `stop`。`withCancel`/`withTimeout` 可失败于父上下文或超时参数；重复/延迟取消沿用 Go `CancelFunc`。
- **可取消 I/O**：`std/fs` 增加 `readBytesContext`、`readTextContext`、`writeBytesContext`、`writeTextContext`；`std/io` 增加 `copyFileContext`、`readStdinContext`、`writeStdoutContext`、`writeStderrContext`。读写按块循环，每块前后检查上下文；取消会返回 `context.Canceled`/`context.DeadlineExceeded`，可被 `context.isCanceled` 与 `std/errors.is` 识别。打开/创建前先检查上下文，所以已取消的写入不会创建或截断目标；进行中的写入或复制仍是非原子覆盖，失败/取消可能留下部分目标内容（与 `copyFile` 现有边界一致）。阻塞在标准输入上的系统调用只在下一次读取返回后观察到取消，不承诺强制中断阻塞的系统调用。
- **验收样例** [examples/orderreport.gofa](../examples/orderreport.gofa)：读取 JSON 配置（缺省 `timeoutMs` 5000、`currency` 可由 `REPORT_CURRENCY` 覆盖），用 `std/context` 建立超时上下文，读取 JSON Lines 订单文件（跳过空行/`#` 注释，坏行通过 `wrap` 报告原始行号和原因），按 SKU 汇总订单数、付费订单、数量、收入，生成按字段排序的确定性 JSON 报告；输出路径可由第三参数或 `REPORT_OUT` 指定。示例输入见 [orderreport-config.json](../examples/orderreport-config.json) 与 [orderreport-orders.jsonl](../examples/orderreport-orders.jsonl)。

```sh
./bin/gofa build -o /tmp/orderreport examples/orderreport.gofa
/tmp/orderreport examples/orderreport-config.json examples/orderreport-orders.jsonl /tmp/report.json
```

`TestOrderReportAcceptance` 覆盖配置/订单读取、环境变量覆盖、显式输出参数、排序汇总、坏行诊断和失败时不写报告；`TestStandardLibraryTimeEnvOSAndContextRuntime`、`TestStandardLibraryJSONRuntime`、`TestStandardLibraryCancellableIORuntime`、`TestStandardLibraryContextStreamsRuntime` 和 `TestStandardLibraryOfflineTransitiveImports` 覆盖各包的边界、错误、取消、标准流和离线传递导入。

## 18.2 编译器与 Go 互操作修复

- **标准库传递导入**：此前标准包只能独立存在；本阶段让 resolver 在项目模块命名空间内解析 `import std`，并为标准包之间的导入（例如 `std/fs`、`std/io` 使用 `std/context`）生成一致的模块路径，`Project.addStdlibFiles` 递归收集所有已编译标准包，离线构建也能写出完整目录。生成路径仍为 `__gofa_std/<name>`；用户导入该目录继续被拒绝。
- **可选值跨包**：每个 Gofa 包的 `__gofaOption[T]` 是包内私有结构，跨包传参会遇到私有类型不兼容。本阶段在公开接口包含可选性的包上生成 `GofaUnwrap` 与 `GofaMakeOption`，并在调用参数、返回值、结构体字段读写和容器（`List`/`Map`）边界递归转换；`GofaUnwrap` 保留 Go 调用方的拆包路径，`GofaMakeOption` 允许 Go 调用方构造可选实参。实现了 `lib.maybe`/`show`/结构体可选字段/`List<string?>`/`List<List<int?>>` 的跨包往返测试。嵌套可选仍按既有规则禁止。
- **Go 通用值调用**：支持调用 Go 函数类型变量、Go 结构体字段中的函数值（`hooks.Transform(x)`）以及 Gofa 记录中的函数值字段。新增调用计划 `callGoValue`，沿用 Go 参数逐项转换、错误结果和可选结果映射，并保留从左到右求值顺序；`std/context` 的 `CancelFunc`、回调字段和 `func` 返回值均由该路径工作。
- **Go 泛型约束修复**：修复以 Go 接口为约束的 Gofa 类型参数不能传给 Go 接口参数的问题（例如 `fn describe<T: helper.Processor>(item: T) -> string => helper.Describe(item)`），按约束的 Go 方法集判断可赋值性；`gofaImplementsGoInterface` 从只检查方法数量细化为参数/结果类型、`throws` 错误尾项与方法名匹配，使多方法接口显式结构体实现获得 Gofa 层诊断，而不是依赖最终 Go 错误。
- **多方法接口边界**：保持“函数/Lambda 只适配单方法 Go 接口”的现有语法与诊断；多方法接口（`Processor` 的 `Name`/`Run` 等）通过显式 `pub struct` 方法实现，并由 Gofa 约束、普通 Go 参数和泛型 Go 函数共同验证。没有引入多方法适配器语法，待后续真实样例证明必要后再评估。
- **双向测试**：`TestGoInteropM18Runtime` 从 Gofa 调用 Go 多方法接口、泛型约束接口、Go 回调字段/函数返回值、`raw` 部分结果 `(7, error)`、错误链与 nil 指针；`TestGoCallerM18TypesErrorsCallbacksOptionals` 从 Go 调用生成库，验证公开结构体字段、`GofaUnwrap`/`GofaMakeOption`、回调函数、`wrap` 后的 `errors.Is` 链以及生成库的公开签名。

## 18.3 决策记录

- **2026-12-28 · M18 JSON 模型：使用 `std/json` 递归 `Value` 树，不实现结构体反射/标签映射。** 理由：Gofa 公开类型通过生成的 Go 结构体表示，字段名与 JSON 标签不是现有语言模型的一部分；树模型显式、可模式匹配、无隐藏反射，生成代码可读，且适合配置与订单文件的可控解析。放弃：为 Gofa 结构体自动反射/标签编码，需要新语法、与字段可见性和可选值边界耦合，并会把 Go `encoding/json` 的反射行为暴露为语言契约。迁移影响：无旧 API；新增 `json.Value` 与显式取值函数。复审条件：若真实配置/订单样例中手写树转换超过可接受比例，先收集字段映射样板数据，再评估受约束的结构体编解码器而非直接引入反射。
- **2026-12-28 · M18 取消 I/O：使用协作式 `std/context` 并在块边界检查，不引入语言级 async/取消语法。** 理由：复用 Go `context` 语义与错误哨兵，Gofa 现有 goroutine/通道保持原样；块循环可控地产生部分写语义并与 Go 错误链兼容。放弃：语言级取消表达式或强制中断阻塞系统调用（需要运行时/线程级干预与跨平台保证）。迁移影响：无旧 API 变更；已有 `fs`/`io` 函数保留，新增 `*Context` 变体。复审条件：若网络或大文件场景需要强制中断阻塞读取，再评估专用可关闭流接口或 Go `context` 透传规则。
- **2026-12-28 · M18 多方法接口：只验证显式结构体实现，不增加函数/Lambda 多方法适配语法。** 理由：订单/工具样例中的多方法接口均可用结构体方法清晰表达，显式方法集也便于 Go 接口签名和错误尾项检查；单方法适配器继续覆盖 `http.Handler` 等常见回调。放弃：为函数值生成带多个转发方法的结构体适配器，需要处理方法命名冲突、状态共享与 Go 接口方法集规则。迁移影响：无旧代码变化；多方法接口仍报告明确诊断。复审条件：出现无法用结构体自然表达的高频多方法回调样例时，先给出生成代码和调用点对照再重新评估。

## 验证

执行过：

- `go build -o bin/gofa ./cmd/gofa`
- `go vet ./...`
- `go test -race -count=1 ./...`
- `./bin/gofa check ./...`
- `./bin/gofa check --tests ./...`
- `./bin/gofa fmt --check ./...`
- `examples/api`、`examples/issueboard`、`examples/orders` 的 `../../bin/gofa test -race ./...`
- `node editors/vscode/bridge.test.js "$PWD/bin/gofa"`

M18 测试位于 [internal/compiler/m18_test.go](../internal/compiler/m18_test.go)，LSP 标准库补全/hover 测试位于 [internal/lsp/server_test.go](../internal/lsp/server_test.go)。既有 M1–M17 测试与 golden 快照保持通过。
