# Gofa 0.0.13-beta 发布说明

从 0.0.12-beta 升级时请同时更新 CLI 和 VSIX，重载编辑器窗口。本版无需修改 Gofa 源码。

## 选择测试

```sh
gofa test -run Coupon ./...
gofa test -run '^按天/周/月计费边界$' ./domain
gofa test -failfast -cover ./...
```

`-run` 用 Go 正则匹配源码中的用例名，区分大小写。空格和斜线保持原样。默认匹配子串，使用 `^` 和 `$` 限定完整名称。编译器仍检查整个包；无匹配时不会运行任何 Gofa 用例，非法正则直接报错。

`-failfast` 让 Go 测试运行器在包内出现失败后停止启动新用例。其他并行包可能继续运行。筛选和快速失败都会绕过结果缓存，递归进入嵌套模块时保留这些选项和 `--no-cache`。

## 编辑器

配套安装 [VS Code 扩展](https://github.com/qiudaozhang/gofa/blob/v0.0.13-beta/editors/vscode/README.md)，重载窗口。点击编辑器右上角运行当前包，在入口函数或测试声明上方点击运行或调试。调试仍依赖 Delve。可使用 `testRun` 直接匹配原始测试名，见[调试手册](https://github.com/qiudaozhang/gofa/blob/v0.0.13-beta/docs/Diagnostics.md#调试测试用例)。

## 编译器回归

函数快照按函数收集辅助代码，修复移除集合操作后仍残留旧辅助函数的问题。回归测试比较错误恢复后的增量与干净编译结果。以下命令分别执行常规测试和限定时长的语义检查、代码生成模糊测试。

```sh
go test ./...
go test ./internal/compiler -run '^$' -fuzz '^FuzzCompileBody$' -fuzztime=30s
```

## 租赁项目验证

在 Gofa 仓库根目录构建本地工具，传入试点项目的实际路径。

```sh
go build -o bin/gofa ./cmd/gofa
python3 scripts/business_regression.py /path/to/giant-rent-cloud-gofa --compiler ./bin/gofa
```

[脚本](https://github.com/qiudaozhang/gofa/blob/v0.0.13-beta/scripts/business_regression.py) 默认检查所有包和测试声明，单独运行分账用例，比较领域测试的首次与缓存输出，再禁用缓存检查计费和分账的源码覆盖率。运行期间请保持输入稳定。仓库自带的优惠券回归验证校验失败时不会继续发券。

只有在试点项目指向独立、可清理的 MySQL 和 Redis 测试实例时才添加 `--isolated-integration`。该模式会运行全部业务测试，可能写入或清空数据。脚本不启动 HTTP 服务。
