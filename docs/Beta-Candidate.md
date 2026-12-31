# Gofa Beta 候选冻结清单

[路线图](Roadmap.md) · [M21 工程记录](Engineering-M21.md) · [语言参考](Language-Reference.md) · [标准库索引](Standard-Library.md)

本清单记录 M21 完成后进入 Beta 试用时的候选范围：语法、标准库公开 API、CLI、生成 Go 边界和已知限制。候选期内只修复缺陷、文档与已确认的兼容性问题；任何破坏此清单的变化都先记录迁移说明并重新执行受影响的验收。当前版本为 `0.0.14-beta`，公开 Beta 预览期统一采用 `0.0.x-beta`；项目采用 MIT 许可证。

仓库开发版在首批 Beta 命令基础上增加了 `run <路径> -- 参数...` 和 `build --replace -o 输出`，均为显式选用。后续开发版还增加了 `typeAs<T>` 精确类型断言及 `json.at`、`json.size`，不做隐式转换。第三轮开发版加入 `std/dynamic`、`std/row` 和结构体 JSON 字段映射。下方清单保留已发布 Beta 的范围。见[试用记录](Beta-Trials.md)。

## 1. 候选语法

- **源文件与模块**：`.gofa` UTF-8 源码，`*_test.gofa` 测试；目录即包，`package name`、`go.mod` 模块根、`go.work` 工作区与 `vendor`。
- **导入**：`import "Go 包"`（含 `as`、`_`）、`import gofa "相对包或模块路径"`（含 `as`、`_`）、`import std "包名"`（含 `as`）。
- **声明**：`fn`（`-> R`、`throws`、`=> expr`、泛型 `<T: Constraint>`、默认参数）、`pub`、`const`（可 `pub`）、`struct`（字段与方法，`pub` 字段/方法，`mut fn`、`operator+` 等运算符方法）与 `impl Name { ... }` 方法块、`enum`（带载荷变体）、`interface`、`test "名称" { ... }` 与 `assert`。
- **类型**：`int`、`i64`、`bool`、`string`、`byte`、`rune`，定宽整数/浮点及短别名（`int8`…`uint64`、`i8`/`u8`/`i16`/`u16`/`i32`/`u32`/`i64`/`u64`、`float32`/`float64`、`f32`/`f64`）；`List<T>`、`Map<K, V>`、`T?`、`*T`、函数类型 `fn(...) -> R`、通道 `Send<T>`/`Recv<T>`/`channel<T>()`、泛型实例。
- **字面量与表达式**：整数/浮点/rune `'a'`/字符串与插值 `"${expr}"`/原始字符串反引号、列表与 Map 字面量、记录字面量、Lambda（`x => expr`、`(a, b) => expr`、`() => expr`，仅表达式体；集合回调中可为 `throws`）、范围 `a..<b`/`a..=b`、开放切片 `xs[i..<j]`/`xs[i..]`/`xs[..<j]`/`xs[..]`、可选访问 `?.`/`??`、`if/else` 表达式、`match`（枚举/字面量/`|`/守卫/`_`/`nil`/`Some`，支持可空、枚举载荷与结构体字段的嵌套模式，穷尽检查 `gofa.non-exhaustive-match`）。
- **语句与控制流**：`let`/`var`、元组解构与 `_`、结构体按字段名解构、`if`/`if let`（含语句级 `else if`）、`for` 区间/集合/`.enumerated()`/通道与条件循环、`loop`、`match`（可独立使用，支持块分支和直接 `throw`）、`return`、`defer`/`defer discard`、`go`、`select` 与 `default`；`break`/`continue` 可用于各类循环。
- **错误与可选值**：`throws`、`catch err { ... }`、`throw`、`wrap`、`raw`、`error(...)`、`discard`、`T?`/`nil`/`if let`/`?.`/`??`；支持带 `throws` 的元组返回（`let (a, b) = f()`）；Go 单 `error` 上下文规则与 Go nil 语义（见[语言参考](Language-Reference.md)）。
- **字符串与集合内建方法**：`string.len`/`byteLen`/`bytes`/`runes`；`List.len`/`push`/`get`/`filter`/`map`/`sortedBy`/`take`/`clone`；`Map` 下标、`let (value, ok) = map.getEntry(key)`（仅两变量解构，`value` 为普通 `V`）、`len`、`remove`、`clone`；Map 字面量为 `{ key: value }` 并由类型上下文推断类型。
- **Go 互操作**：Go 函数/方法/字段/常量/变量/泛型调用，`as` 别名，`*T` 指针，单方法接口函数/Lambda 适配，显式结构体方法实现多方法 Go 接口，Go 函数值与回调，`mut` 引用修改，公开 Gofa API 生成 Go 导出形式与可选值边界 `GofaOption[T]`/`GofaUnwrap`/`GofaMakeOption`/`GofaSome`/`GofaNone`。
- **明确不在候选内**：泛型函数/方法默认参数、带块 Lambda、泛型结构体运算符重载、`&&`/`||`/`??`/赋值/下标重载、`any` 到具体类型动态转换、结构体 JSON 反射/标签、列表/Map 结构相等比较。

## 2. 候选标准库清单

标准库随编译器发布，通过 `import std "<name>"` 使用；公开 API 与失败/复制语义以[标准库预览](Standard-Library.md)为准。

| 包 | 公开 API（类型/函数） |
|---|---|
| `text` | `CutResult { before, after, found }`；`trimSpace`、`hasPrefix`、`hasSuffix`、`contains`、`cut`、`split`、`splitLines`、`replaceAll`、`toLower`、`toUpper`、`join`、`index`、`trimPrefix`、`trimSuffix`、`runeCount`、`parseInt`、`formatInt` |
| `bytes` | `fromString`、`toString`、`isValidUtf8`、`isValidUtf8Text`、`indexByte` |
| `collections` | `groupBy<T, K: comparable>(items, key)`（其余集合操作由语言内建方法提供） |
| `io` | `copyFile`、`readStdin`、`writeStdout`、`writeStderr`、`copyFileContext`、`readStdinContext`、`writeStdoutContext`、`writeStderrContext` |
| `fs` | `readText`、`writeText`、`readBytes`、`writeBytes`、`makeDirAll`、`tempDir`、`remove`、`removeAll`、`notExist`、`permission`、`readBytesContext`、`readTextContext`、`writeBytesContext`、`writeTextContext` |
| `path` | `join`、`clean`、`base`、`dir`、`ext` |
| `errors` | `is`、`message` |
| `time` | `Time`；`now`、`fromUnixSeconds`、`fromUnixMillis`、`parseRFC3339`、`formatRFC3339`、`format`、`unixSeconds`、`unixMillis`、`year`、`month`、`day`、`hour`、`minute`、`second`、`weekday`、`addSeconds`、`addDays`、`sleepMillis` |
| `env` | `En{ name, value }`；`get`、`getOr`、`has`、`set`、`unset`、`all` |
| `os` | `args`、`executable`、`workingDir` |
| `json` | `Value`（`Null/Bool/Number/String/Array/Object`）；`parse`、`encode`、`get`、`field`、`typeName`、`stringValue`、`boolValue`、`numberValue`、`intValue`、`arrayValue`、`objectValue` |
| `context` | `Context`、`Cancel { context }`；`background`、`withCancel`、`withTimeout`、`isDone`、`check`、`isCanceled`、`canceled`、`deadlineExceeded`、`contextOf`、`stop` |
| `money` | `Money`；`parse`、`format`、`add`、`subtract`、`multiply`、`fromCents`、`fromYuan`；运算符 `+`、`-`、`*` 与比较 |
| `decimal` | `Decimal`、`Rounding`；`parse`、`fromInt`、`zero`、`one`；`toString`、`toFixed`、`toInt`、`scale`、`compare`、`abs`、`negate`、`round`、`divRound`；运算符 `+`、`-`、`*`、`/`、一元 `-` 与比较 |

## 3. CLI 与生成 Go 边界

- **命令**：`check [--tests]`、`fmt [--check]`、`emit [--lines]`、`run`、`build [-o out] [-no-cache]`、`test [-race] [-cover] [-no-cache]`、`lsp`、`cache clean`、`init [--module path]`、`tidy [--dry-run]`、`vendor [--dry-run]`、`version [--json]`；`./...` 递归用于 `check`/`fmt`/`test`；`test -cover` 在 Go 语句覆盖率之外输出 Gofa 源码行覆盖率，过滤测试文件与编译器生成的辅助函数。错误统一写标准错误并以非零退出；`run`/`test` 透传被运行程序的失败退出码。诊断 CLI 格式为 `文件:行:列: error: 信息`（不显示数字编号）；LSP 诊断附带符号 `code`（如 `gofa.unhandled-error`）。
- **模块布局**：`go.mod` 最低 `go 1.23`；SQLite Issueboard 示例要求 Go 1.26+；内嵌标准库生成到 `__gofa_std/<name>`，跨模块 Gofa 源码生成到 `__gofa_deps/<导入路径>`，vendor 源码清单为 `vendor/gofa-modules.json`，用户不得直接导入保留目录。
- **生成 Go**：干净输出不包含本地路径与 `//line`；`emit --lines`/运行时映射使用 `.gofa` 源码位置。公开 Gofa 函数/结构体/枚举/方法生成可调用的 Go 导出 API；可选值跨 Gofa 包边界使用导出的 `GofaOption[T]` 与 `GofaUnwrap`/`GofaMakeOption`/`GofaSome`/`GofaNone`。内部 IR、临时变量名、生成文件具体排版与私有辅助函数不作为稳定契约，允许在 Beta 修复中调整。
- **工具链事实来源**：当前统一 Beta 预览版本 `0.0.14-beta`（`0.0.x-beta` 版本线），组件版本来自 `internal/version`；不承诺按包标准库版本或独立升级。

## 4. 已知限制

- 调试通过 `gofa dap`（Delve 后端）提供断点、单步、调用栈与变量查看，需要本机 `dlv`；支持生产入口包与测试进程，临时变量可能可见。
- 增量分析为包级缓存加跨进程函数级生成缓存（回调适配器和自动导入场景保守跳过）；`gofa test` 只缓存成功结果，`--no-cache` 可绕过，外部环境变量、网络、时间或随机输入不纳入缓存键；源码覆盖率按生成代码的 `//line` 映射到 Gofa 行，同一行包含多个表达式时按行合并，不提供分支级覆盖。固定项目实测见 [M21 工程记录](Engineering-M21.md) 21.2 与后续生成优化：单文件改动约 188ms，运行时分配为 `81,432 ns/op / 141,328 B/op / 2,304 allocs/op`（等价手写 Go 为 `176,227 ns/op / 100,600 B/op / 2,305 allocs/op`；关键路径以 `gofa emit` 与基准为准）。
- 不支持带块 Lambda、泛型函数/方法默认参数、泛型结构体运算符重载、`&&`/`||`/`??`/赋值/下标重载、`any` 到具体类型的动态转换。
- `std/json` 为递归 `Value` 树，无结构体反射/标签与流式增量编码；`std/time` 无时区数据库/本地化格式；`std/context` 不暴露 `Value` 或自定义 Deadline 构造，阻塞系统调用只能协作式取消。
- `std/io`/`std/fs` 的单文件覆盖写不是原子替换；`examples/inventory` 等需要原子替换的调用方自行使用同目录临时文件 + 重命名。批量工具不依赖结构体 JSON 反射。
- 跨包可选值未覆盖公开接口方法签名与枚举载荷；多方法 Go 接口需显式结构体实现；复杂 Go 联合/交叉约束与部分泛型由 `go/types` 校验，约束失败诊断指向出错实参/类型实参并附类型集，其余复杂泛型问题仍可能指向生成阶段。
- 单文件 `gofa check`/`run`/`emit` 只处理标准库/Go 导入；含 `import gofa` 的项目使用目录包命令。`gofa vendor` 的工作区级支持需使用 `go.work`/`go work vendor`；任意 CGO 交叉编译环境未全面验证。
- Windows 完整回归仍由跨平台短测试 + 专项覆盖，发布前需在目标 Windows 机器验证本地安装包一次。
- 许可证已确定为 MIT；公开 Beta 通过 GitHub Releases 分发预构建工具链，VS Code Marketplace 发布暂缓，压缩包内附本地 VSIX。
