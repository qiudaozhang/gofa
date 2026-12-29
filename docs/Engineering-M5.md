# Gofa M5 工程化验收记录

> 文档索引：[文档中心](README.md) · [架构说明](Architecture.md) · [当前能力](../README.md)

> 本文是 M5 阶段的历史验收记录。文中“当前边界/尚无”等描述代表 M5 当时状态；M6 至 M10 的能力变化见各里程碑记录和根 [README](../README.md)。

## 从源码到可执行程序

Gofa 模块以最近的 go.mod 为根，项目内代码由 import gofa 引入，外部 Go 模块由普通 import 引入。编译器使用 go list -mod=readonly -deps -export 批量收集 Go 导出文件，由同一个 go/types 导入器处理包身份。没有显式导入的程序直接加载编译器需要的标准包。构建在临时目录进行，保留 go.mod、go.sum 和相对路径 replace 的语义。检查阶段不修改依赖清单。

```gofa
import "github.com/google/uuid"
import "modernc.org/sqlite" as _
import gofa "collections"

fn main() {
    let values = [uuid.NewString()]
    println(collections.first<string>(values) ?? "empty")
}
```

依赖需要预先写入 go.mod 和 go.sum。示例已固定版本。普通 Go 工具链不识别 .gofa 导入，在纯 Gofa 项目里直接运行 go mod tidy 可能删掉这些依赖。当前不解析 go.work，未覆盖 vendor、多模块工作区和任意 CGO 环境。工作区（`go.work`）与模块/工作区 vendor 已在 [M10](Engineering-M10.md) 补齐；任意 CGO 交叉编译环境仍未全面覆盖。

跨包支持公开泛型函数、别名、显式或推导类型实参、可选结果、公开泛型结构体及其方法，以及公开枚举的构造、载荷访问和模式匹配。调用 Go 泛型函数时，类型检查器可从普通实参、复合字面量、函数值与 Lambda 回调推导类型实参，或使用 `pkg.Fn<Type>` 显式指定；实例化结果附加到表达式并供 Go 代码生成复用，覆盖普通调用、`raw` Go 多结果调用、解构和导出的泛型 Go 类型方法。包间的可选结果通过生成的 GofaUnwrap 方法转换。

M5 当时的限制是：深层嵌套可选类型、本地 Gofa 类型作为 Go 泛型实参、复杂约束组合和任意第三方回调仍未全面验证。后续进展：本地类型/可选类型作为 Go 泛型实参见 [M6](Engineering-M6.md)、[M8](Engineering-M8.md)；单方法 Go 接口回调适配见 [M9](Engineering-M9.md)。

## 工单服务

从仓库根目录执行，编译器需要 Go 1.23+，SQLite 模块需要 Go 1.26+。首次构建可能需要联网下载依赖和编译 SQLite。

```sh
go build -o bin/gofa ./cmd/gofa
cd examples/issueboard
../../bin/gofa check --tests ./...
../../bin/gofa test -race ./...
../../bin/gofa run .
```

在另一个终端用下面的请求创建工单，然后把响应中的 Id 保存到变量 ID。标题不能为空，去除首尾空白后最多 200 字节。优先级为 1 到 5 的整数，缺省为 3。

```sh
curl -i -X POST 'http://127.0.0.1:8091/issues?title=Review&priority=4'
ID='替换为响应中的 Id'
curl -i "http://127.0.0.1:8091/issues?id=$ID"
curl -i -X PATCH "http://127.0.0.1:8091/issues?id=$ID"
```

| 操作 | HTTP 状态 |
|---|---|
| 创建、查询、关闭 | 201、200、200 |
| 无效输入、未找到、重复关闭 | 400、404、409 |
| 不支持的方法、内部错误 | 405、500 |

服务使用参数化 SQL，关闭工单时通过带状态条件的 UPDATE 判断是否重复。默认数据库为当前目录的 issues.db，可用 GOFA_DB 指定路径。停止服务后从同一目录重启，原 Id 仍可查询。验收使用独立临时数据库，实测跨进程重启、中文标题和状态切换。这个示例只监听本机，未实现鉴权、请求限流或生产部署配置。每次请求单独打开数据库，适合演示与功能测试。

## 性能对照

macOS arm64，Go 1.27.1，M4 与 M5 使用同一份示例源码和 Go 缓存。每组先预热，交替运行各五次，统计包含 CLI 进程启动的墙钟时间中位数，单位毫秒。build 每次生成新的可执行文件。结果仅反映本机热缓存体验，不能推断冷构建或运行时吞吐量。

| 示例 | M4 check | M5 check | M4 build | M5 build |
|---|---:|---:|---:|---:|
| hello.gofa | 140 | 53 | 239 | 162 |
| api | 320 | 83 | 522 | 313 |
| expressions | 42 | 40 | 157 | 161 |

HTTP 项目受益于批量导入。无显式导入的表达式示例构建增加 4 毫秒，样本量不足以判断这是否是稳定差异。复现时执行 `python3 benchmarks/compare.py /path/to/m4 /path/to/m5`。

## 诊断与编辑器

CLI 报错显示文件、行列、源码和插入符。LSP 机器可读标识包括 `gofa.unknown-name` 未知名称、`gofa.semantic-error` 类型或语义错误、`gofa.duplicate-declaration` 重复声明、`gofa.unhandled-error` 遗漏错误处理、`gofa.import-unresolved` Go 依赖加载失败、`gofa.non-exhaustive-match` match 未穷尽；CLI 输出统一为 `error:` 消息。部分生成代码的错误仍会带有 Go 标识符。

`gofa lsp` 通过标准输入输出提供语言服务器，使用 UTF-16 坐标和全文同步。VS Code 0.5.0 扩展在受信任工作区启动该服务。支持打开和修改时的诊断、保存刷新、格式化、补全、悬停、定义跳转、引用、文件和工作区符号、顶层函数重命名。值表达式后的成员补全由类型检查器推导接收者类型，覆盖结构体字段与方法、泛型替换后的字段类型、接口约束方法、列表与 Map 操作、跨包公开成员以及 Go 类型（含泛型实例）的字段和方法；输入未完成时通过临时探测成员复用同一语义管线。对已导入 Go 包提供导出成员补全和签名悬停。编辑期间重用 Go 导出信息，保存时刷新。

名称解析、作用域、声明类型检查和独立类型/控制流检查阶段会收集同一包内的多个错误，CLI 和 LSP 会逐条展示；语法错误及剩余生成阶段的单个错误仍只报告第一处。声明检查覆盖类型引用、泛型参数数量、约束类型、重复字段与包级名称、Map 键可比较性以及公开枚举的跨包元数据。类型检查覆盖表达式与运算符、函数和方法调用、记录字段、可选值、Lambda、模式匹配、通道、泛型实参约束满足（含注解、字段、方法签名、枚举载荷、接口签名、通道类型参数和跨包泛型结构体）、泛型实例化的嵌套可选拒绝、Go 导入签名以及 Go 泛型函数/类型的类型实参与约束校验，并推导私有函数和方法的返回类型。接口约束的类型参数不会自动获得 comparable，需显式声明限制，与 Go 泛型规则一致。控制流检查覆盖缺失返回、不可达语句、循环控制、穷尽性 match、try/catch/throw 与 gofa.unhandled-error、defer/go 约束、断言位置和可变列表迭代限制。生成 Go 后的 go/types 仍作为最后兜底。导航和重命名使用源码词法索引，未完整处理局部遮蔽、字符串插值、方法和嵌套模块；包别名补全仍主要使用符号索引。重命名前检查编辑预览。

M5 时尚未实现增量语义分析、包级常驻类型缓存和失败诊断缓存，也没有调试适配器：增量缓存、hover 类型和构建缓存见 [M7](Engineering-M7.md)，失败诊断缓存见 [M8](Engineering-M8.md)；调试适配器仍未实现。

## 回归验证

```sh
go vet ./...
go test -race -count=1 ./...
./bin/gofa check --tests ./...
./bin/gofa fmt --check ./...
./bin/gofa test -race ./...
node editors/vscode/bridge.test.js "$PWD/bin/gofa"
```

最后一条使用模拟 VS Code API 和实际编译器子进程。Go 协议测试另行检查未保存缓冲区、含表情的坐标、跨包引用和重命名、输入不完整时的补全。

## 相关文档

- [文档中心](README.md) · [架构说明](Architecture.md) · [根 README](../README.md)
- 后续里程碑：[M6](Engineering-M6.md) · [M7](Engineering-M7.md) · [M8](Engineering-M8.md) · [M9](Engineering-M9.md) · [M10](Engineering-M10.md)
