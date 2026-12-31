# Gofa for VS Code

Gofa 的 VS Code 扩展提供语法高亮、代码片段、格式化、保存/编辑诊断和语言服务器客户端能力。

## 可选诊断

启用 `"gofa.lint": true` 并重载窗口，可查看 Go 错误丢弃警告、隐式保留错误提示和局部声明建议。用快速修复分别迁移 `loop`、后置 `as`、普通 `discard` 和 `expectThrow`。需要支持这些功能的新版扩展与编译器。默认关闭，语言服务器也识别环境变量 `GOFA_LINT=1`。

## 安装

在 VS Code 扩展面板的“…”菜单中选择“从 VSIX 安装”，选择 `gofa-language-0.0.14-beta.vsix`。也可以用命令行安装：

```sh
code --install-extension gofa-language-0.0.14-beta.vsix
```

可以在仓库根目录运行 `python3 editors/vscode/package.py` 重新生成与 `package.json` 一致的 VSIX（当前为 `0.0.14-beta`，公开 Beta 预览期采用 `0.0.x-beta`）；版本对应关系见[版本对应与本地安装包](../../docs/Versioning.md)。安装或更新扩展后请重新加载窗口。

## 配置

编辑缓冲区诊断、补全、hover、符号导航和格式化需要 `gofa lsp`。将用户设置中的 `gofa.compilerPath` 设置为 `bin/gofa` 的绝对路径，或者把 `gofa` 加入 `PATH`：

```json
{
  "gofa.compilerPath": "/absolute/path/to/gofa/bin/gofa"
}
```

静态语法高亮、括号匹配和 `fn`、`test`、`match`、`select` 代码片段无需编译器；保存诊断和格式化仅在受信任工作区启用。

## 功能

- 语法高亮、括号匹配、代码片段；
- 编辑缓冲区变更后约 250ms 触发诊断。M12 起的编译器配合扩展自动监听模块、工作区、vendor 及工作区本地替换目录内的 Go 源码、`.gofa` 伴随模块源码与清单变化。关闭文档后释放不再需要的监听。
- 文档格式化（`gofa fmt`）；
- 语义补全：结构体字段/方法、接口约束成员、集合操作、跨包公开成员、`import std` 标准库成员签名和 Go 导出成员；
- hover 类型信息、标准库成员和 Go 成员签名；
- 定义跳转、引用、文档/工作区符号、顶层函数、形参和局部绑定重命名；
- 通过标准输入输出启动 `gofa lsp`，使用 UTF-16 坐标和全文同步；
- `gofa` 调试类型：按 F5 启动 `Debug Gofa`，在 `.gofa` 源码设置断点、单步、查看调用栈和变量（需要本机 `dlv`，由 `gofa dap` 调用；可通过环境变量 `GOFA_DLV` 指定 Delve 路径）。

## 运行与调试

在受信任工作区内打开本地 `.gofa` 文件。编辑器右上角的运行和调试按钮以当前文件所在包为目标；在 `_test.gofa` 文件中会执行该包测试。目录由多个各自包含 `main` 的独立脚本组成时，仅启动当前脚本。普通运行使用 VS Code 任务终端，不需要 Delve。点击前会保存当前文件。

- `fn main()` 上方显示 **Run / Debug**。
- `test "名称"` 上方显示 **Run Test / Debug Test**。按原名精确匹配，同包内同名用例会一起执行。
- 看不到行内入口时检查 `editor.codeLens`，并确认编译器与扩展已一起升级。源码无法解析时仍可使用工具栏查看诊断。
- 扩展提供青色 G 文件图标。文件图标主题可以覆盖语言图标。

## 调试测试用例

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

## 限制

请从项目根目录打开工作区。跨文件导航优先支持同一模块的 Gofa 函数；已导入 Go 包提供导出名称补全和签名悬停，暂不提供完整 Go 源码导航。[语义重命名](../../docs/Engineering-M13.md) 区分同名形参、局部绑定和函数，支持插值、解构、Lambda 和模式变量。入口函数、方法、字段、类型和包别名暂不支持重命名。名称冲突、受影响包无法检查或等待期间打开的文档发生修改时，请修正后重试。监听范围外的依赖可通过保存刷新，详见 [M12 工程记录](../../docs/Engineering-M12.md)。

每次调试一个包；变量面板默认隐藏编译器临时变量（如 `__gofa123`、`__gofaZero`、`__gofaZero0`、`__gofaArg0`）。未安装 Delve 时启动调试会报错。

更多文档见 [文档中心](../../docs/README.md)、[根 README](../../README.md) 和 [架构说明](../../docs/Architecture.md)。
