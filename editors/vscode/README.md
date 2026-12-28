# Gofa for VS Code

在 VS Code 扩展面板的“…”菜单中选择“从 VSIX 安装”，选择 gofa-language-0.5.0.vsix。也可以用命令行安装。

```sh
code --install-extension gofa-language-0.5.0.vsix
```

语法高亮、括号匹配和 fn、test、match、select 代码片段无需编译器。保存诊断和“格式化文档”需要信任工作区并安装 M5 编译器。在用户设置中将 gofa.compilerPath 设置为 bin/gofa 的绝对路径，或者把 gofa 加入 PATH。

扩展通过标准输入输出启动 gofa lsp。编辑缓冲区变更后约 250 毫秒触发检查，保存时刷新 Go 依赖信息。支持 Gofa 顶层符号补全、悬停、定义跳转、引用、文档和工作区符号、顶层函数重命名及格式化。未信任工作区仅启用静态功能。

请从项目根目录打开工作区。跨文件导航优先支持同一模块的 Gofa 函数，已导入 Go 包提供导出名称补全和签名悬停，暂不提供完整的 Go 源码导航。重命名前检查预览，特别注意局部同名变量和字符串插值。更换编译器路径或升级后重新加载窗口。
