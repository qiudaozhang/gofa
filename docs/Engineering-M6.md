# Gofa M6 独立 IR 与 Go 泛型互操作

> 文档索引：[文档中心](README.md) · [架构说明](Architecture.md) · [当前能力](../README.md)

## 独立 lowering/IR 层

编译器现在把源码语义展开与 Go 代码输出分开：

1. 解析得到带位置的 AST，名称解析、声明校验、类型检查和控制流检查独立运行。
2. lowering 阶段不再拼装 Go 源码字符串，而是生成结构化 IR。`ir.go` 定义表达式（调用、选择、索引、复合字面量、函数字面量、二元/一元运算等）和语句（声明、赋值、if、for/range、switch、select、发送、接收、go、defer、return、错误传播等）节点。
3. 可选值构造与解包、`??` 延迟求值、`?.` 安全访问、`try`/`catch`/`throw` 错误传播、条件与逻辑短路、列表/Map 循环、区间循环、`match` 枚举与字面量分派都在 lowering 阶段展开为显式临时变量和 IR 控制流。
4. Go 后端只负责把 IR 渲染为 Go 源码；生成后的 `go/types` 检查仍是最后一道校验。`//line` 指令由 IR 节点携带，校验完成后在 emit 输出中移除。

lowering 仍遵循原有求值顺序和临时变量编号，现有 `tasks`、`expressions`、`pipeline` golden 快照保持不变。

## 本地 Gofa 类型作为 Go 泛型实参

类型检查器为当前包的公开/私有结构体、枚举和接口建立合成的 `go/types` 视图，字段类型、泛型参数、方法签名、接口方法和枚举载荷与生成的 Go 声明一致。因此本地 Gofa 类型（含泛型实例化，例如 `Box<User>`）可以作为 Go 泛型函数与泛型类型的类型实参：

```gofa
struct User {
    name: string
    pub fn string() -> string => self.name
}

fn main() {
    let u = User{name: "Ada"}
    println(helper.Describe<User>(u))
    let wrapped = helper.MakeWrapper(u)
    println(wrapped.Unwrap().name)
}
```

支持范围包括：

- `any` 等无约束参数和从实参推导类型实参。
- 结构体方法满足 Go 接口约束（如 `fmt.Stringer`）。
- 可比较结构体和枚举满足 `comparable` 约束。
- 本地泛型结构体实例化后作为 Go 泛型实参，以及 Go 泛型返回值在 Gofa 中的字段、方法和下标访问。
- 合成类型只服务于 Gofa 的类型检查；最终生成代码仍由 Go 工具链检查，不存在两套运行时表示。

## 验证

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

新增的 `TestGoGenericLocalTypeArgsRuntime` 覆盖本地结构体、枚举、泛型结构体作为 Go 泛型实参，以及方法满足 Go 接口约束的运行时行为。

当前仍不支持的边界：复杂联合约束中的本地类型推导、多方法 Go 接口的回调适配，以及跨包未导出声明的细粒度可见性检查。单方法 Go 接口回调适配见 [M9 记录](Engineering-M9.md)；可选类型作为 Go 泛型实参、Go 泛型回调结果推导与失败诊断缓存见 [M8 记录](Engineering-M8.md)；增量语义分析、包级类型缓存、hover 类型信息与构建缓存见 [M7 记录](Engineering-M7.md)。

## 相关文档

- [文档中心](README.md) · [架构说明](Architecture.md) · [根 README](../README.md)
- 里程碑：[M5](Engineering-M5.md) · [M7](Engineering-M7.md) · [M8](Engineering-M8.md) · [M9](Engineering-M9.md) · [M10](Engineering-M10.md)
