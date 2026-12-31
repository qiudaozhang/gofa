# Gofa 诊断与故障排查手册

[根 README](../README.md) · [入门教程](Tutorial.md) · [语言参考](Language-Reference.md) · [架构说明](Architecture.md)

Gofa 尽量在生成 Go 之前报告源码位置，并对可恢复阶段收集多个诊断。语法错误、部分生成阶段仍可能只报告第一个错误；CLI 与 LSP 共享同一份诊断位置和消息。CLI 编译错误不显示数字编号，统一使用 `error:`；LSP 另外附带稳定的符号标识（如 `gofa.unhandled-error`）供编辑器与自动化使用。

## 可选静态检查

执行 `gofa check --lint --tests ./...`。单文件也可用 `gofa check --lint main.gofa`。通过编译检查的包会向标准错误流输出带位置和代码的警告与提示，不影响退出状态，也不改写源文件。默认关闭。VS Code 中打开 `gofa.lint` 后重载窗口，其他客户端可用 `GOFA_LINT=1 gofa lsp`。

| 代码 | 含义与处理 |
|---|---|
| `gofa.ignored-go-error` | 警告。对 `(T, error)` 写 `n, _ := strconv.Atoi(s)` 会丢掉错误。优先传播或处理。确实要丢弃时可写 `n, _ := raw strconv.Atoi(s)` 明示意图 |
| `gofa.implicit-raw` | 提示。完整解构如 `n, err := strconv.Atoi(s)` 保留错误，停止自动传播。可显式加 `raw`，仍需自己检查 `err` |
| `gofa.prefer-let` | 提示。未重新赋值的单个标量局部变量优先用 `let`。需要修改时，类型可推断用 `:=`，需要标注类型用 `var`。混合声明、后续复用、`mut` 传参和复杂类型不自动改写 |
| `gofa.migrate-loop`、`gofa.migrate-as`、`gofa.migrate-discard`、`gofa.migrate-expectThrow` | 提示。编辑器提供[逐处迁移](Go-Migration.md)的快速修复。导入别名含有需要保留的注释、跨行或前置后会与命名空间冲突时仅提示。保留 `defer discard` |

前两项只针对直接解构且未写 `raw` 的 Go 调用。按实例化后的签名核对末位内置 `error`（含别名）和完整左值数。普通多返回值、仅接收成功值、已用 `catch` 的调用不会触发。未处理错误仍按原规则报错。格式化不会迁移语法或改变可变性。

## 诊断格式与位置

CLI 输出：

```text
main.gofa:12:13: error: unhandled error from load; declare throws or use a catch block
      let tasks = load(path)
                  ^^^^
  提示：用 catch 就地处理错误。普通调用也可在声明 throws 的函数中自动传播。
```

- CLI 格式为 `文件:行:列: error: 信息`，使用用户 `.gofa` 源位置；生成 Go 后的 `go/parser`/`go/types` 错误会经 `//line` 映射回 Gofa 源。
- 下划线/诊断范围覆盖出错 token；LSP 使用 UTF-16 坐标和文档版本，并在需要时为诊断附带下表的符号 `code`。
- 可恢复阶段（声明、类型检查、控制流）可一次返回多个诊断；符号标识是粗粒度分类，不替代消息，普通编译错误的 CLI 输出不显示这些标识。

| LSP 符号标识 | 典型含义 | 示例/处理 |
|---|---|---|
| `gofa.unknown-name` | 未知名称/导入/变体 | 检查拼写、导入别名、作用域；`unknown value`、`unknown variant` |
| `gofa.semantic-error` | 类型不匹配、控制流或调用规则错误 | `cannot use string as int`、`missing return`、`unreachable statement`、`throw requires throws`、非穷尽以外的规则 |
| `gofa.duplicate-declaration` | 重复声明 | 同名函数/类型/字段/参数 |
| `gofa.unhandled-error` | 调用 `throws` 函数但未处理错误 | 使用 `catch` 或声明 `throws` |
| `gofa.import-unresolved` | 模块、Go 工作区/vendor/外部导入无法解析 | 检查 `go.mod`/`go.work`/`replace`/vendor，运行 `gofa tidy`/`gofa vendor` |
| `gofa.non-exhaustive-match` | `match` 未穷尽 | 补上缺失枚举变体/枚举模式，或显式 `_` |

## 常见诊断与修复

### 未处理错误（`gofa.unhandled-error`）

```gofa
fn risky() throws {}

fn main() {
    risky()
}
```

诊断指向 `risky` 并提示三种修复：

- 当前函数允许失败时，在签名末尾声明 `throws`，直接调用 `risky()`。
- 当前函数不允许失败时使用 `risky() catch err { ... }` 就地恢复。
- 可使用快速修复「添加 catch 并打印错误」，再按业务需求编辑处理逻辑。`discard risky()` 仍会检查错误。

### 无法解析导入/模块（`gofa.import-unresolved`）

- 本地 Gofa 包：确认目录存在且声明了 `package`，`import gofa "相对路径"` 相对当前模块根。
- 跨模块 Gofa 包：确认 `go.mod` 中有 require 或 `replace`，或 `go.work` 的 `use` 包含该模块；需要离线分发时运行 `gofa vendor` 并保留 `vendor/__gofa_src` 与 `vendor/gofa-modules.json`。
- 仅被 `.gofa` 使用的 Go 依赖可能被原生 `go mod tidy` 删除，请改用 `gofa tidy`/`gofa vendor`。

### 类型、控制流与互操作（`gofa.semantic-error`）

- `cannot use X as Y`：检查变量声明、函数/方法签名和泛型实参；显式数值转换使用 `int(x)`、`f64(x)` 等。
- `missing return`：所有控制流分支都需返回值；`throws` 函数也需显式返回或结尾不产生值。
- `throw requires throws`：主动返回错误需要在函数签名中声明 `throws`。
- `unreachable statement`：删除 `return`/`throw`/`break` 后不可达的语句。
- 多方法 Go 接口需要显式结构体方法；单方法接口可由函数/Lambda 适配。
- Go 泛型约束错误（如 `bool does not satisfy cmp.Ordered (requires ~int | ... | ~string)` 或 `cannot instantiate Go function ...`）会指向实际出错的实参与显式类型实参，并附上约束类型集；Gofa 泛型以 Go 接口为约束时，满足约束的类型参数可使用该类型集共同支持的比较/算术运算，与约束不匹配的调用同样定位到实参/类型实参。

### 非穷尽匹配（`gofa.non-exhaustive-match`）

```gofa
enum Color { Red Green Blue }

fn name(color: Color) -> string => match color {
    Color.Red => "red",
    Color.Green => "green",
}
```

诊断给出 `missing Color.Blue`；补全分支或显式 `_ => ...`。新增枚举变体会让所有未更新的 `match` 自动报出遗漏。

## 编辑器诊断与快速修复

- LSP `textDocument/publishDiagnostics` 携带文档 `version`；客户端忽略版本不匹配的过期结果。诊断范围覆盖完整 token（UTF-16），而不是单个字符。
- `textDocument/codeAction` 为 `gofa.unhandled-error` 提供 `quickfix`：在调用语句末尾插入 ` catch err { println(err) }`。快速修复只返回当前诊断可安全推导的文本编辑；无法确认的修复不会猜测性返回。
- VS Code 扩展已注册快速修复与诊断版本校验；桥接测试覆盖编辑后诊断清除与快速修复应用。
- 工作区文件变化通过 `workspace/didChangeWatchedFiles` 刷新检查并清空索引缓存；词法符号索引按文件内容缓存，只重新扫描修改过的文档或磁盘文件。

## 取消、恢复与未保存内容

LSP 在单个串行工作队列中处理请求，读取线程可对进行中的请求发送 `$/cancelRequest`。慢 Go 查询通过上下文取消，客户端收到 `-32800`（request cancelled）；取消请求后队列中的后续编辑仍会被处理：

- 编辑器 overlay（未保存文本）保留在服务端文档表中，取消/恢复后的 hover、补全、诊断继续读取 overlay，不以磁盘旧内容为准。
- 过期版本的 `didChange` 被忽略；诊断发布前检查当前文档版本与取消状态，旧结果不会覆盖新结果。
- 协议测试覆盖：取消进行中的 Go 元数据查询 → 立即修改未保存文档 → 收到新版本诊断 → 悬浮读取仅存在于 overlay 的绑定 → 过期版本编辑不发布诊断。

## 运行时故障定位

Gofa 为构建/测试生成带 `//line` 的 Go 源码，因此运行时 panic 堆栈直接指向 `.gofa` 源文件和行号，例如：

```text
panic: runtime error: index out of range [5] with length 3

goroutine 1 [running]:
main.boom(...)
	/path/to/project/main.gofa:3
main.main()
	/path/to/project/main.gofa:6 +0x20
```

对应源码：

```gofa
fn boom(index: int) -> int {
    let values: List<int> = [1, 2, 3]
    return values[index]      // 第 3 行
}
fn main() {
    println(boom(5))          // 第 6 行
}
```

定位与复现步骤：

1. `gofa run .` 或 `gofa test .` 复现失败，读取堆栈中的 `.gofa:行号`。
2. 需要查看编译器实际生成的 Go 时运行 `gofa emit --lines [包/文件]`；输出中的 `//line <路径>:<行>:<列>` 标出后续 Go 语句对应位置，可与「生成 Go」逐行对照。
3. `gofa emit` 默认仍输出不含 `//line`、无本地路径的可移植 Go 供阅读；只有 `--lines` 和实际构建使用带映射版本。
4. 带映射的二进制与 `gofa build` 磁盘缓存绑定生成内容（含源码路径），修改源码或路径后会重新构建。
5. 保存最小 Gofa 源码与完整堆栈后，可用 `gofa check`、`gofa emit --lines` 与生成 Go 的等价程序固定回归。

## DAP 调试

`gofa dap` 从标准输入输出提供 Debug Adapter Protocol，并通过 Delve（`dlv`，或 `GOFA_DLV`/`--dlv` 指定）驱动调试：

1. 适配器为 `.gofa` 文件或包目录生成带 `//line` 的映射 Go 模块，并用 `go build -gcflags=all=-N -l` 构建调试二进制（临时目录在会话结束时清理）。
2. 适配器把 `launch` 请求改写为 Delve 的 `exec` 调试；Delve 消费 `//line` 调试信息，因此断点、单步、调用栈与源码显示指向 `.gofa` 文件和行号，局部变量保持 Gofa 名称（默认隐藏 `__gofa123` 这类临时变量、错误传播用的 `__gofaZero` 和 `__gofaZero0` 等零值，以及 `__gofaArg0` 等回调适配器参数）。
3. VS Code 扩展贡献 `gofa` 调试类型；打开 Gofa 项目后创建 `type: "gofa"` 的启动配置，`program` 为 `.gofa` 文件或包目录，可选 `args`、`cwd`、`stopOnEntry`、`env`。
4. 依赖：需要在本机安装 Delve（`dlv`）并确保可执行文件能被 `gofa dap` 找到。构建失败会直接作为 `launch` 错误返回，并在调试控制台显示编译诊断。

### 首行 import 标红

先在“问题”面板查看完整诊断。依赖文件中的错误会直接标在对应文件上，即使未打开它。若提示找不到 `go`，检查 VS Code 启动环境。macOS 扩展会在原路径后附加 Homebrew、官方 Go 安装目录和 `~/go/bin`。工具装在其他位置时，可从能执行 `go version` 的终端启动 VS Code。

### 调试测试用例

点击测试声明上方的 **Debug Test** 可直接筛选用例。手动配置可用 `"testRun": "^费用 / A[+]B$"` 匹配原始用例名，包括空格和斜线。下例展示兼容的 Go 测试参数写法。

在 `_test.gofa` 的可执行语句上设置断点。没有启动配置时，打开该文件按 F5 即可调试所在包。已有配置时，选择 `Debug Gofa Tests`，或将下面的配置加入 `.vscode/launch.json` 的 `configurations` 数组。

```json
{
  "name": "Debug Gofa Tests",
  "type": "gofa",
  "request": "launch",
  "mode": "test",
  "program": "${fileDirname}",
  "args": ["-test.run=^TestGofa$/^addition$"]
}
```

示例只运行 `test "addition"`。删除 `args` 可运行整个包。筛选使用 Go 子测试正则，名称中的空格要写成下划线。指定 `_test.gofa` 文件也会加载整个包，包括同包的其他测试文件。每次启动都会实际执行选中的测试，连接外部服务的用例应使用测试环境。

测试模式使用 `go test -c -gcflags=all="-N -l"` 构建带源码映射的测试二进制，再交给 Delve 启动。无需 `main` 函数。测试运行器会切换到源包目录；包内没有 Gofa 用例时启动失败。

## 数据安全与失败恢复

- `gofa tidy`/`gofa vendor` 在修改清单前展示差异，`--dry-run` 不改盘；失败时恢复清单与旧 vendor 树，若备份恢复失败会在错误中保留备份路径。
- 修改清单/编译器不会覆盖项目外文件；生成本地构建模块使用私有临时目录并在结束后清理。
- 需要回退依赖时保留原 `go.mod`/`go.sum`/vendor 备份或版本控制记录。

## 相关记录

- [M13 共享语义信息](Engineering-M13.md)：名称解析、绑定与重命名拒绝策略。
- [M19 项目、依赖与可安装工具链](Engineering-M19.md)：模块/工作区/vendor 故障排查与本地安装包。
- [M20 诊断、编辑器、调试与学习路径](Engineering-M20.md)：诊断范围、快速修复、取消恢复、运行时映射与文档验收。
