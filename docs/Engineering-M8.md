# Gofa M8 Go 泛型可选实参、回调推导与失败诊断缓存

> 文档索引：[文档中心](README.md) · [架构说明](Architecture.md) · [当前能力](../README.md)

## 可选类型作为 Go 泛型类型实参

Gofa 的可选类型在生成 Go 中使用具名泛型包装 `__gofaOption[T]`。M8 为类型检查器补充了同一布局的合成 `go/types` 视图（字段 `item T`、`ok bool`），并在 Gofa 表面类型与合成 Go 类型之间建立双向映射，因此可选类型现在可以像其他本地 Gofa 类型一样跨越 Go 泛型边界：

- 显式类型实参：`helper.Identity<int?>(value)`、`helper.Wrap<User?>(maybeUser)`；
- 从实参推导：`helper.Same(a, b)`、`helper.Identity(maybeValue)`、可变参数 `helper.SliceOf(a, b, nil)`；
- 泛型返回值、结构体字段与实例化方法结果会映射回 Gofa 可选类型，可直接继续使用 `??`、`?.`、`if let` 和解构；
- 可选结构体本身可满足 Go `comparable` 约束（当其元素类型可比较时）；
- `nil` 实参在 Go 泛型可选参数位置转换为零值 `__gofaOption[T]{}`，而不会生成非法的 Go `nil` 实参；
- 嵌套可选仍被拒绝，不会被静默压平。

生成代码仍使用运行时真实的 `__gofaOption[T]` 声明；合成类型只服务于 Gofa 的 `go/types` 检查，Go 库函数只能将可选包装当作不透明泛型值使用。

## Go 泛型回调结果推导

Go 泛型调用此前主要从非 Lambda 实参推导类型参数。对于结果类型参数只出现在回调返回位置的情形（例如 `func Transform[T, U any]([]T, func(T) U) []U`），现在会增加一轮回调推导：

1. 先从其他实参推导回调参数类型，例如从 `List<int>` 推出 `T = int`；
2. 当回调参数类型已全部确定而回调结果仍含未绑定类型参数时，按该参数类型对 Lambda 体求值一次，得到实际结果类型；
3. 用回调模式匹配结果类型（包括 `U`、`[]U` 等结构）绑定剩余类型参数，并缓存 Lambda 检查结果，后续实参检查不会重复报告或重复记录同一表达式；
4. 推理与实参顺序无关：`Flip((v) => v + 1, [4, 5])` 与先列表后 Lambda 的调用都能推导。

若回调参数类型本身没有来源（例如唯一实参是无注解 Lambda），仍会报告无法推断 Go 类型实参并提示显式提供类型参数。

## 失败诊断缓存

包级缓存现在同时保存失败结果：

- 语法解析失败按当前已读取文件内容、清单、测试模式和包路径组成的前缀指纹缓存；修改出错文件会生成新键，后续文件变化不会让已有的同一语法错误反复解析；
- 声明、类型、控制流、代码生成与最终 Go 校验失败按完整包指纹缓存（含本地依赖指纹、`go.mod`/`go.sum` 内容、测试模式与模块名）；
- 缓存命中直接返回之前的结构化诊断，不再重复执行 `go/types`、lowering 与生成检查；依赖包失败缓存与成功缓存共享同一失效语义，源码或公开签名变化会触发重新编译。

## 验证

新增测试覆盖：

- `TestGoGenericOptionalTypeArgsRuntime`：可选结构体与标量作为显式/推导泛型实参、可变参数、`nil` 实参、`comparable` 约束、泛型结果字段与方法、`??`/`?.`/`if let` 后续使用，以及 `Transform`/`Flip`/`Project` 的回调结果类型参数推导；
- `TestCheckerCachesFailures`：类型错误与语法错误重复检查命中缓存、修复后可重新编译、缓存条目不随重复失败增长。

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

当前边界：复杂 Go 泛型联合约束与交叉约束组合仍主要交由 `go/types` 校验，错误提示直接沿用 Go 的约束描述；可选类型跨 Go 边界以 `__gofaOption[T]` 具名包装传递，不承诺第三方库理解其业务含义；单方法 Go 接口回调适配见 [M9 记录](Engineering-M9.md)；多方法接口、函数级增量分析以及调试适配器仍有待后续里程碑。

## 相关文档

- [文档中心](README.md) · [架构说明](Architecture.md) · [根 README](../README.md)
- 里程碑：[M5](Engineering-M5.md) · [M6](Engineering-M6.md) · [M7](Engineering-M7.md) · [M9](Engineering-M9.md) · [M10](Engineering-M10.md)
