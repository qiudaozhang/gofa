# Gofa M9 单方法 Go 接口回调适配

> 文档索引：[文档中心](README.md) · [架构说明](Architecture.md) · [当前能力](../README.md)

## 能力范围

此前 Gofa 函数只有在 Go 调用点直接接受函数类型（如 `http.HandleFunc` 的 `http.HandlerFunc`）时才能作为回调传递。M9 支持把 Gofa 顶层函数、函数值或 Lambda 适配为**任意单方法 Go 接口**的实现：

```gofa
import "net/http"

fn handle(w: http.ResponseWriter, r: http.Request) {
    let data = bytes("ok:" + r.URL.Path)
    discard try w.Write(data) catch err {
        println(err)
        0
    }
}

fn register() {
    http.Handle("/direct", handle)
    http.Handle("/lambda", (w, r) => handle(w, r))
}
```

适配既可用于 Go 函数参数，也可用于带 Go 接口类型注解的局部变量、赋值、结构体字段和返回值。只有当调用上下文提供期望的 Go 接口类型时才会触发，不影响原有 Gofa 接口与结构体方法实现路径。

## 签名匹配规则

接口必须来自 Go 类型，且方法集恰好包含一个可导出的方法。适配支持以下输出形态：

- 无返回值的接口方法：匹配无返回值且不 `throws` 的 Gofa 函数或 Lambda；
- 单一返回值 `T`：匹配返回 `T` 且不 `throws` 的 Gofa 函数或 Lambda，结果需可赋给 Go 方法的 `T`；
- 仅返回 `error`：匹配 `fn(...) throws` 的具名 Gofa 函数；
- 返回 `(T, error)`：匹配 `fn(...) -> T throws` 且 `T` 可赋给接口方法首个结果的具名 Gofa 函数。

参数按位置检查：Go 接口方法传入的参数类型必须可赋给 Gofa 回调对应参数类型。生成后的 Go 工具链仍会复核最终方法签名。Gofa 的 Lambda 目前不能声明 `throws`，因此返回 `error` 或 `(T, error)` 的接口方法需要具名 `throws` 函数。

`http.Handler` 直接适配时会复用已有 `http.HandlerFunc` 适配器的空值保护；`HandlerFunc` 原有路径保持不变。

## 代码生成

类型检查阶段在表达式上记录适配元数据；lowering 阶段在需要时生成唯一的适配器类型并传入函数值：

```go
type __gofaAdapter1 struct {
    fn func(http.ResponseWriter, *http.Request)
}

func (a __gofaAdapter1) ServeHTTP(__gofaArg0 http.ResponseWriter, __gofaArg1 *http.Request) {
    a.fn(__gofaArg0, __gofaArg1)
}
```

适配器声明在包内结构体和辅助类型之后、函数之前输出，随后由生成后的 `go/types` 校验确保方法确实满足目标接口。无返回值 Lambda 的调用体现在可直接作为函数体语句生成，用于 `(w, r) => handle(w, r)` 这类回调。

## 诊断

以下情况会返回带源码位置的 `gofa.semantic-error` 诊断，而不会静默生成无效 Go 代码：

- 目标 Go 接口有多个方法或包含类型约束；
- 接口方法未导出或为可变参数；
- Lambda 用于要求 `(T, error)` 或仅 `error` 的 `throws` 形态方法；
- 非 `throws` 函数用于返回错误的方法，或参数数量、参数方向、结果类型不匹配；
- 泛型 Gofa 函数未经实例化直接作为回调传递。

## 验证

新增测试覆盖：

- `TestGoInterfaceCallbackAdaptersRuntime`：第三方模块的 `Handler`、`Writer`、`Notifier`、`Guard`、`Pairer` 接口；顶层函数、Lambda、捕获变量的 Lambda、局部接口变量、`throws` 回调与错误映射；
- `TestHTTPHandlerInterfaceCallbackRuntime`：`http.Handle` 直接接收具名函数和 Lambda，并通过 `httptest` 验证路由响应；
- `TestGoInterfaceCallbackDiagnostics`：多方法接口、Lambda 用于错误返回方法、非 `throws` 回调、结果类型与参数数量不匹配；
- `TestGoInterfaceCallbackCompileAndRun`：标准库 `fmt.Stringer` 适配与后续方法调用。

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

当前边界：单方法接口可由单个函数或 Lambda 适配；需要多个协作方法或状态的 Go 接口仍应由带方法的 Gofa 结构体实现。可变参数接口方法、由 Lambda 直接实现 `throws` 方法、泛型接口约束上的回调推导以及复杂 Go 泛型联合/交叉约束诊断仍待后续完善。

## 相关文档

- [文档中心](README.md) · [架构说明](Architecture.md) · [根 README](../README.md)
- 里程碑：[M5](Engineering-M5.md) · [M6](Engineering-M6.md) · [M7](Engineering-M7.md) · [M8](Engineering-M8.md) · [M10](Engineering-M10.md)
