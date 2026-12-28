# M11 编译正确性与文件安全

[文档索引](README.md) · [架构说明](Architecture.md) · [上一阶段 M10](Engineering-M10.md)

## 1. 生成文件与外部依赖

`Project.Write` 要求传入新建的空目录。它先检查生成文件的相对路径并写入 Go 源码，随后写入模块清单，最后建立工作区替换路径和 vendor 链接。单文件命令也通过 `Project.Files` 写入源码。`run` 使用独立目录保存可执行文件。

例如工作区将依赖替换为 `./ext`，当前模块也有一个名叫 `ext` 的 Gofa 包。在 vendor 模式下，如果镜像替换路径会占用生成目录，命令会报告冲突并退出。嵌套替换也不能穿过已经建立的链接创建目录。编译器不会沿这些链接覆盖依赖中的 `gofa.go`。

这些检查用于保护生成过程。执行项目、测试和外部工具仍需可信的源码环境。

## 2. 从左到右求值

```gofa
fn bump(mut x: int) -> int {
    x += 1
    return x
}

fn main() {
    var x = 1
    println(x, bump(mut x))
    println(x + bump(mut x))
}
```

第一行输出 `1 2`，第二行输出 `5`。在调用 `bump` 前必须读取左边的 `x`。

[order.go](../internal/compiler/order.go) 记录每个操作数生成语句的位置。如果后续操作数产生语句，lowering 会先把尚未读取的值保存到临时变量，再执行后续语句。方法值、泛型实参、插值、列表、Map、结构体和枚举构造使用同一机制。短路表达式仍在选中的分支中求值。

赋值要保存写入位置。下标表达式分别保留容器和下标，字段赋值保留目标地址。例如 `xs[i].n = bump(mut i)` 写入原下标对应的字段。

## 3. 构建缓存

`build` 和 `run` 使用 v2 缓存键。旧条目不会命中。编译器在临时模块内使用与构建一致的工作区和模块选项运行 `go list -deps`，收集实际选中的非标准库包、模块版本、源码和嵌入文件。这样可以覆盖伴随模块的本地替换以及 vendor 中实际使用的副本。生成源码、清单、目标包、Go 版本、目标架构和相关构建环境也参与计算。

如果查询工具链或读取依赖失败，本次命令跳过 Gofa 缓存，并由实际构建报告错误。缓存命中仍需解析依赖和读取文件。系统头文件、外部链接器和自定义工具链的所有输入无法完整追踪，排查这些环境的差异时建议显式跳过缓存。

```sh
gofa run --no-cache examples/hello.gofa
gofa build --no-cache -o hello-m11 examples/hello.gofa
gofa cache clean
```

`--no-cache` 跳过 Gofa 二进制缓存的读写。`cache clean` 仅清理当前缓存根目录下符合分片路径和 SHA-256 文件名的普通二进制文件。设置 `GOFA_CACHE_DIR` 可指定缓存根目录。两种操作均保留 Go 自身的构建缓存。

## 4. 测试与生产包

目录模式的 `check --tests` 和 `test` 先用独立的本地包表加载生产代码及其依赖，再加入测试文件。生产代码引用仅在 `_test.gofa` 中声明的函数时，即使测试文件本身合法，检查仍会失败。只有测试文件的包可以独立运行。普通单文件源码中的 `test` 声明也会被拒绝。

两次加载按实际文件和依赖的内容指纹复用相同的编译结果。CI 分别运行 `check ./...` 和 `check --tests ./...`。

## 5. 退出状态与格式化

- `gofa run` 保留用户程序的正常非零退出码。编译器内部的子进程失败会显示诊断，包括 `go list` 捕获的错误信息。
- `gofa fmt` 先在源文件同目录写临时文件，保留普通权限位，检查同步和关闭结果，再核对原文件身份、模式和内容。检测到编辑冲突时会报错并保留外部修改。
- 替换按单个文件进行。整个目录没有统一回滚，最终核对与重命名之间也没有跨进程锁。替换会改变文件身份，不保证保留硬链接关系、ACL 或扩展属性。`fmt --check` 不写文件。

## 回归入口

[编译器测试](../internal/compiler/m11_test.go) 覆盖路径碰撞、嵌套链接、求值顺序、生产依赖隔离和格式化冲突。[CLI 测试](../cmd/gofa/m11_test.go) 覆盖间接替换、缓存旁路、清理范围、依赖查询失败、诊断和用户程序退出码。

```sh
go vet ./...
go test -race -count=1 ./...
go build -o bin/gofa ./cmd/gofa
./bin/gofa check ./...
./bin/gofa check --tests ./...
./bin/gofa fmt --check ./...
node editors/vscode/bridge.test.js "$PWD/bin/gofa"
```
