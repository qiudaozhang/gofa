# M17 标准库最小闭环

[路线图](Roadmap.md) · [架构](Architecture.md) · [上一阶段](Engineering-M16.md) · [标准库预览](Standard-Library.md)

## 17.1 标准库命名空间、发布方式和加载路径

本阶段已决定：**使用保留的 `std` 导入前缀，标准库随编译器发布**。

```gofa
import std "text"
import std "fs"
import std "text" as strings
```

- **命名空间**：`std` 是 `import` 后的保留词；标准包名是单段名称（当前为 `text`、`bytes`、`collections`、`io`、`fs`、`path`、`errors`）。普通 Go 导入 `import "pkg"` 与本地 Gofa 导入 `import gofa "path"` 保持原语法，不占用标准库前缀。
- **发布方式**：[stdlib.go](../internal/compiler/stdlib.go) 通过 `go:embed` 把 [stdlibsrc](../internal/compiler/stdlibsrc) 中的 Gofa 源码编译进 `gofa` 二进制。标准包与用户包使用同一解析、语义检查、lowering、IR 和 Go 最终校验，不维护第二套类型/代码生成规则。生成模块把标准包写到内部目录 `__gofa_std/<name>`；用户本地导入不能以 `__gofa_std` 开头，避免生成路径冲突。
- **编译路径**：解析器在 `importSpec` 记录 `stdlib` 与源码位置；项目加载器为每个标准导入编译/复用 `compiledPackage` 并改写为模块内生成的 Go 导入路径；单文件命令行走 [CompileStandalone](../internal/compiler/stdlib.go) 生成包含标准包文件的临时项目；LSP 的检查、hover 与补全共用同一 resolver/compiledPackage 元数据。
- **拒绝的方案**：版本化模块导入（例如 `gofa.dev/std@vX`）需要在 `go.mod` 解析、下载、校验和 vendor 中维护另一套版本关系，离线构建依赖本地缓存，且标准库包名与第三方 Go 模块路径可能冲突。当前预览 API 仍会随语言演进，独立升级会引入编译器与标准库版本错配，因此不采用。
- **迁移影响**：新增 `import std "..."` 语法和保留词 `std`；既有 `import`/`import gofa` 无需迁移，`examples/tasks.gofa` 改用标准库后，原直接调用 Go 的版本保留为 [tasks-baseline.gofa](../examples/tasks-baseline.gofa) 回归基线。
- **复审条件**：若后续标准库需要脱离编译器独立发布、出现跨模块共享 Gofa 包需求，或预览期兼容性需要按包锁定版本，再以离线、冲突和升级样例重新评估版本化模块。标准库能力清单和每个 API 的失败/复制/Go 对应关系见 [Standard-Library.md](Standard-Library.md)。

### 待选两项的验证演示

1. **离线构建**：`TestStandardLibraryNamespaceOfflineAndCompletionSupport` 在 `GOPROXY=off GOSUMDB=off GOWORK=off` 下构建只依赖标准库和本地包的项目，不触发网络或额外模块下载，程序输出 `x local true`。
2. **版本/命名冲突**：同一测试项目的根目录下放置本地包 `std/text`（`import gofa "std/text"`），并在主文件同时 `import std "text"` 与别名 `import std "text" as stdtext`。标准包仍解析为编译器内嵌版本，本地包解析为模块内 `std/text`，两者类型身份与生成路径不同；直接导入保留的 `__gofa_std` 会报 `reserved internal import`，防止用户覆盖或依赖生成内部包。
3. **编辑器补全**：`TestStdCompletionOnIncompleteBuffer` 验证不完整缓冲 `txt.` 的 LSP 补全能列出 `trimSpace`、`splitLines`、`CutResult` 以及签名详情，且在 `txt.trimSpace` 上 hover 返回 `fn trimSpace(value: string) -> string`。补全/悬停复用标准包编译元数据；标准库声明的定义跳转返回空、重命名拒绝，因为其源码不在用户工作区。

## 17.2 首批 API 与边界测试

- **文本与字节**：`std/text` 提供 `trimSpace`、`hasPrefix`/`hasSuffix`/`contains`、`cut`（`CutResult` 记录）、`split`、`splitLines`、`replaceAll`、`parseInt throws`、`formatInt`；`std/bytes` 提供 `fromString`/`toString`、`isValidUtf8`/`isValidUtf8Text`、`indexByte`。[m17_test.go](../internal/compiler/m17_test.go) 覆盖空串、Unicode 空白、CRLF/末尾换行、空分隔符、无效 UTF-8、多字节定位、负数和溢出/语法错误分类；`bytes` 转换验证修改字节列表不影响已生成字符串。
- **集合与排序**：新增 `std/collections.groupBy<T, K: comparable>`；现有 `filter`/`map`/`sortedBy`/`take`/`clone` 继续作为语言内建方法。测试用带计数器的方法回调确认非空输入每项只调用一次、空集合零调用、稳定排序保持同键顺序、重复键分组、空组 Map，以及 `clone`/`take` 只复制外层切片而共享内层集合这一浅复制规则。
- **文件、路径和标准流**：`std/fs` 提供整文件文本/字节读写、目录创建、临时目录、删除与 `fs.ErrNotExist`/`fs.ErrPermission` 判断；`std/io` 提供流式 `copyFile`、`readStdin`、`writeStdout`/`writeStderr`；`std/path` 提供 `join`/`clean`/`base`/`dir`/`ext`。测试覆盖缺失文件、非 root 权限拒绝、带 CRLF 的管道输入、标准输出/错误分离、50,000 字节文件分块复制和临时目录清理；实现说明失败时目标文件可能留下部分内容（非原子替换），底层 `io.Copy`/`io.WriteString` 负责处理部分读取与 EOF、短写错误并沿 `throws` 返回。
- **错误与测试**：`std/errors` 提供 `is` 与 `message`，配合内建 `wrap` 保留错误链；测试验证多层 `wrap` 后原始原因可识别、缺失文件错误经包装仍是 `notExist`；断言失败测试验证输出携带原 `.gofa` 行号，并用 `defer` 的 `removeAll` 清理临时目录，随后由 Go 测试确认目录已不存在。

公开 API 的完整签名、失败语义、复制/共享规则和 Go 映射见 [Standard-Library.md](Standard-Library.md)。

## 17.3 非任务清单对照

[examples/tasks.gofa](../examples/tasks.gofa) 已改用 `std/text` 与 `std/fs`，保留原来的任务解析、跳过注释、坏行诊断、缺失文件传播和稳定优先级排序行为；原版保存在 [examples/tasks-baseline.gofa](../examples/tasks-baseline.gofa)，继续由 Go 快照测试验证生成代码不变。文档第 2 节的完整程序同步为标准库版本，`TestTaskList` 覆盖 11 个输入/失败场景，全部与基线输出一致。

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

M17 测试位于 [internal/compiler/m17_test.go](../internal/compiler/m17_test.go)，LSP 补全/hover 测试位于 [internal/lsp/server_test.go](../internal/lsp/server_test.go)。
