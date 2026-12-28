# Gofa M7 增量分析、hover 类型与构建缓存

> 文档索引：[文档中心](README.md) · [架构说明](Architecture.md) · [当前能力](../README.md)

## 包级编译缓存与增量分析

LSP 的 `Checker` 在编辑期间跨请求复用 `resolver`，并为每个本地 Gofa 包缓存已完成的 `compiledPackage`（生成源码、`go/types` 包、公开声明元数据和 hover 类型信息）。缓存键由以下内容组成：

- 包内所有参与编译的 `.gofa` 文件（包含未保存 overlay）的路径与字节内容；
- 本地依赖包的递归指纹；
- 测试模式（是否包含 `_test.gofa`）；
- 当前项目的 `go.mod`、`go.sum` 内容与模块名。

修改单个文件时，只有该文件所在包及其依赖它的包会重新编译；未变化的依赖包直接复用。依赖的公开签名变化会通过依赖指纹传播，导入方随之失效。`gofa lsp` 的诊断、补全和 hover 共用同一套包缓存，同时继续复用 `go list` 收集的 Go 导出信息。保存文件或收到工作区文件变更通知时仍会清空缓存以刷新 Go 依赖身份。

```go
// internal/compiler/project.go 中的缓存键摘要
h.Write(rel, fileContents, dependencyFingerprints, cacheSeed, module, tests)
key := sha256(h)
```

## Hover 类型信息

类型检查阶段现在为表达式和声明记录精确的字节范围与推导类型，记录范围包括：

- 局部变量引用、`let` 声明名、函数参数、结构体字段、枚举载荷字段和 `if let` 绑定；
- 字段与安全访问选择表达式（如 `task.title`、`maybe?.title`），显示替换后的泛型字段类型；
- 方法链与集合操作结果，显示 Gofa 表面类型，例如 `List<string>`、`Map<string, int>`、`string?` 和 `fn(int) -> string`。

LSP `textDocument/hover` 优先保留顶层函数、结构体、接口和枚举声明原有的源码签名悬停；对局部值、字段、方法和表达式返回 `type: <Gofa 类型>`。Go 标准库及第三方包成员仍复用 Go 导出签名悬停。hover 与诊断共享增量包缓存，不额外启动编译进程。

## 构建二进制缓存

`gofa build` 与 `gofa run` 使用磁盘二进制缓存，避免在源码、模块清单、Go 工具链与目标环境未变化时重复链接：

- 缓存目录默认为用户缓存目录下的 `gofa/build`，可用 `GOFA_CACHE_DIR` 覆盖；
- 缓存键覆盖生成模块内所有文件内容、`go.mod`/`go.sum`、本地 `replace` 模块目录内容、`GOVERSION`/`GOOS`/`GOARCH`/`CGO_ENABLED`/`GOFLAGS`；
- 命中时原子复制缓存二进制到输出路径（`build`）或临时执行路径（`run`）；未命中时构建成功后原子写入缓存；
- `build` 仍先检查目标文件是否已存在，不覆盖已有输出；修改任意 Gofa 源文件或本地替换模块都会产生新的缓存键。

## 验证

新增测试覆盖：

- `TestHoverTypeInfo`：成员选择、集合方法结果、可选类型、声明与表达式 hover；
- `TestCheckerReusesPackageCacheAndInvalidatesDependencies`：未修改依赖包指针复用、依赖公开类型变化导致导入方失效；
- `TestHoverInferredTypeInfo`：LSP 协议层局部字段 hover；
- `TestHoverIndependentCommand`：独立脚本目录的 hover；
- `TestBuildBinaryCache`：首次构建未命中、相同输入命中、修改源码后失效并产出正确可执行文件。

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

当前边界：增量缓存是包粒度而非函数粒度；失败诊断缓存、Go 泛型可选类型实参与回调结果推导见 [M8 记录](Engineering-M8.md)；hover 对复杂 Lambda 参数推断和 Go 方法签名仍主要显示结果类型或源码签名；二进制缓存不缓存 `gofa test` 的测试执行结果，测试本身仍由 Go 构建/测试缓存加速。

## 相关文档

- [文档中心](README.md) · [架构说明](Architecture.md) · [根 README](../README.md)
- 里程碑：[M5](Engineering-M5.md) · [M6](Engineering-M6.md) · [M8](Engineering-M8.md) · [M9](Engineering-M9.md) · [M10](Engineering-M10.md)
