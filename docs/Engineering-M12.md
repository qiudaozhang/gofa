# M12 可靠编辑与语言行为基线

[路线图](Roadmap.md) · [架构](Architecture.md) · [上一阶段](Engineering-M11.md)

## 12.1 重命名保护

词法索引仅在能确认顶层函数声明与直接调用时提供整组编辑。遇到同名形参、局部绑定、可能引用目标的插值、无法区分的接收者或不完整的索引时，操作会报告原因。部分函数值、泛型引用和同名的无关方法也可能触发保守拒绝。M13 再用声明身份和引用范围扩大支持。

[协议回归](../internal/lsp/rename_test.go) 检查准备重命名、重命名与引用查询。成功用例把跨文件编辑应用到临时副本，重新编译运行并检查含 emoji 的输出。

## 12.2 Go 依赖变更

扩展通过内部请求 `gofa/watchRoots` 获取当前文档所属模块、工作区、伴随模块及工作区本地替换目录。对重复或嵌套根只注册一次监听。创建、修改、删除事件合并 120 ms 后，先同步未保存的 Gofa 内容，再发送 `workspace/didChangeWatchedFiles`。服务器重置 Checker，重新发布诊断。关闭文档时更新监听范围，停用扩展时释放监听和计时器。

监听覆盖根目录下的 Go 源码、模块和工作区清单、校验文件及 vendor 的 modules.txt。解析清单时还比较伴随模块的 go.mod、go.sum 和工作区校验文件。独立模块在监听范围外的 go.mod 本地替换、被编辑器排除的文件和未发送变更通知的其他 LSP 客户端仍可能需要手动保存刷新。

[桥接测试](../editors/vscode/bridge.test.js) 使用真实的 stdio 服务器和模拟的 VS Code 事件。[vendor 测试](../internal/lsp/watch_test.go) 验证源码变化、清单失效与恢复，检查未保存文本未丢失。

## 12.3 语言行为对照

[样例表](../internal/compiler/testdata/behavior/cases.json) 中每个名称关联同目录的 `<name>.gofa.txt`。双扩展名避免全仓递归检查把故意失败的输入当作项目源码。新增样例时记录适用版本和输出，或诊断码、行、列。[测试入口](../internal/compiler/behavior_test.go) 编译并执行成功用例，负例精确核对源码位置。

与 M11（`6aafe33`）重新构建的编译器逐个对照。求值顺序、短路、可选零值、部分读取与错误、共享修改、泛型、模式穷尽和取消共 8 例一致。其中不穷尽匹配应在第 4 行第 13 列返回 gofa.non-exhaustive-match。

## 12.4 输入预算与 12.5 资源控制

| 对象 | 内部默认值 | 达到边界的行为 |
|---|---|---|
| 解析递归深度、单条表达式链 | 各 256 | 报告带源码位置的错误。原先能编译的极深表达式需拆为局部变量 |
| LSP 消息头与正文 | 16 KiB、32 MiB | 拒绝超长、重复长度或截断的帧。帧边界不可信时结束该连接 |
| 包编译与诊断缓存 | 每个 resolver 共 128 项 | 优先淘汰最久未访问的结果，生产包和测试包共享限额 |
| 工作区解析缓存 | 64 项 | 容量用尽时清空后重建，不缓存解析失败 |
| 导出查询和工作区解析 | 每次 60 秒 | 父上下文可提前取消，等待子进程管道收尾最多再用 1 秒。取消和超时不缓存为编译失败 |

上限按条目计，无法保证实际堆内存固定。超时针对编译器查询 `go list -export` 和 `go work edit -json`，不限制用户程序或测试运行时间。未新增环境变量。

LSP 在读取请求时处理 `$/cancelRequest`，由单个工作协程串行访问文档、Checker 和输出。取消的请求返回 -32800。VS Code 补全、悬停和引用查询传递取消信号。已在执行的纯 Go 计算只能在检查取消状态时退出。队列满时读取端会等待，取消请求可能延迟。

## 本地对照测量

macOS arm64，Go 1.27.1。每次启动新服务器，单个无导入文件交替提交 1,000 次有效编辑和 1,000 次无效编辑。计时从发送变更到收到对应版本的诊断，包含 stdio，不包含扩展防抖。每版运行三轮，表中统计各轮指标的中位数。

| 版本 | P50 | P95 | 峰值 RSS |
|---|---:|---:|---:|
| M11 | 0.115 ms | 0.329 ms | 17.86 MiB |
| M12 开发版 | 0.121 ms | 0.292 ms | 15.05 MiB |

M12 单轮 P95 为 0.275–0.576 ms，波动较大。该样例支持检查缓存增长，不能据此推断大型工作区延迟改善。峰值 RSS 由系统记录，采样对象是该脚本启动的唯一子进程。

## 复现

```sh
go build -o bin/gofa ./cmd/gofa
python3 benchmarks/editor.py ./bin/gofa
go test -race -count=1 ./...
go test ./internal/compiler -run '^$' -fuzz '^FuzzParseAndFormat$' -fuzztime=10s -parallel=2
go test ./internal/lsp -run '^$' -fuzz '^FuzzReadFrame$' -fuzztime=10s -parallel=2
node editors/vscode/bridge.test.js "$PWD/bin/gofa"
```

常规测试执行 Fuzz 种子、深层语法、超长帧头、缓存压力、慢查询超时与重试、协议取消后继续诊断。主动变异需要单独运行上面的 Fuzz 命令。慢查询测试依赖 POSIX shell，Windows 上跳过。
