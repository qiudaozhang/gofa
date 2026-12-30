# 下载与安装 Gofa Beta 预览

[根 README](../README.md) · [Gofa 写作指南](Tutorial.md) · [语言参考](Language-Reference.md) · [版本对应](Versioning.md) · [诊断手册](Diagnostics.md)

下文以源码对应的候选版本为例，版本号为 **`0.0.11-beta`**，属于 `0.0.x-beta` 预览版本线。请按实际下载的版本替换命令中的版本号。已发布的工具链压缩包见 [GitHub Releases](../../releases)；这是预发布版本，不承诺兼容性冻结。VS Code Marketplace 发布暂缓，压缩包内附本地 VSIX 供手动安装体验。

[0.0.11-beta 版本变更和迁移说明](Beta-0.0.11.md)

## 下载哪个包

每个平台一个压缩包：

| 平台 | 压缩包 |
|---|---|
| Linux amd64 | `gofa-toolchain-0.0.11-beta-linux-amd64.zip` |
| Linux arm64 | `gofa-toolchain-0.0.11-beta-linux-arm64.zip` |
| macOS amd64 | `gofa-toolchain-0.0.11-beta-darwin-amd64.zip` |
| macOS arm64 | `gofa-toolchain-0.0.11-beta-darwin-arm64.zip` |
| Windows amd64 | `gofa-toolchain-0.0.11-beta-windows-amd64.zip` |

压缩包内包含：

- `bin/gofa`（Windows 为 `bin/gofa.exe`）：编译器、LSP 和 CLI；
- 内嵌标准库源码（已编译进二进制）；
- `share/gofa/version.json`：版本与目标平台元数据；
- `extension/gofa-language-0.0.11-beta.vsix`：本地 VS Code 扩展包；
- `README.txt` 与逐文件 `SHA256SUMS`。

GitHub Release 另附所有压缩包的 `SHA256SUMS`。

## 校验下载

只需下载本机对应的压缩包和同一版本的 `SHA256SUMS`。在下载目录中选择对应命令，按实际架构修改文件名。看到该文件名和 `OK` 后再解压。缺少匹配记录或校验失败时停止安装。

```sh
# macOS arm64
pkg=gofa-toolchain-0.0.11-beta-darwin-arm64.zip
awk -v pkg="$pkg" '$2 == pkg' SHA256SUMS | shasum -a 256 -c -

# Linux amd64
pkg=gofa-toolchain-0.0.11-beta-linux-amd64.zip
awk -v pkg="$pkg" '$2 == pkg' SHA256SUMS | sha256sum -c -
```

Windows PowerShell 可对单个文件计算哈希后与 `SHA256SUMS` 中对应行比较：

```powershell
Get-FileHash .\gofa-toolchain-0.0.11-beta-windows-amd64.zip -Algorithm SHA256
```

## 安装与运行

Gofa 本身是 Go 编译器驱动：运行 `gofa` 和编译生成的 Go 需要本机有 **Go 1.23+**；SQLite 示例需要 **Go 1.26+**。先确认：

```sh
go version
```

### macOS / Linux

```sh
unzip gofa-toolchain-0.0.11-beta-darwin-arm64.zip
export PATH="$PWD/gofa-toolchain-0.0.11-beta/bin:$PATH"
gofa version --json
```

把压缩包名称换成你的平台包即可（例如 Linux amd64 用 `...-linux-amd64.zip`）。可以把 `bin` 目录加入 shell 配置，或复制到个人 bin 目录。

### Windows

```powershell
Expand-Archive .\gofa-toolchain-0.0.11-beta-windows-amd64.zip -DestinationPath .
.\gofa-toolchain-0.0.11-beta\bin\gofa.exe version --json
```

将 `gofa-toolchain-0.0.11-beta\bin` 加入 `PATH` 后即可直接运行 `gofa`。

### 可选：使用本地安装器管理版本

如果已克隆仓库并希望升级/回退到 `versions/<版本>` 目录，可以用 `scripts/local_toolchain.py`（需要 Python 3）：

```sh
python3 scripts/local_toolchain.py install gofa-toolchain-0.0.11-beta-darwin-arm64.zip --prefix "$HOME/.local/share/gofa"
"$HOME/.local/share/gofa/bin/gofa" version --json
python3 scripts/local_toolchain.py uninstall --prefix "$HOME/.local/share/gofa"
```

`upgrade`/`rollback` 用法见[版本对应与本地安装包](Versioning.md)。

## 跑第一个程序

保存 `hello.gofa`：

```gofa
fn main() {
    println("你好，Gofa！")
}
```

运行：

```sh
gofa check hello.gofa
gofa run hello.gofa
gofa emit hello.gofa
```

然后按 [Gofa 写作指南](Tutorial.md) 从变量、函数一路写到完整小项目。需要建立新项目时：

```sh
gofa init --module example.org/demo /tmp/gofa-demo
cd /tmp/gofa-demo
gofa test .
```

## 本地 VS Code 扩展（可选）

当前不通过 VS Code Marketplace 发布。需要编辑器体验时，可手动安装压缩包内的 VSIX：

```sh
code --install-extension extension/gofa-language-0.0.11-beta.vsix
```

扩展需要能找到 `gofa`，或在 VS Code 设置里配置 `gofa.compilerPath` 为可执行文件绝对路径。详见[扩展说明](../editors/vscode/README.md)。

## 反馈问题

公开 Beta 预览用于收集真实工作负载和文档问题。请使用 GitHub 的 **[Beta feedback 模板](../../issues/new?template=beta-feedback.yml)**，尽量附上：

- `gofa version --json` 输出（至少 `compiler` 与目标平台）；
- 操作系统、架构与 `go version`；
- 最小 `.gofa` 复现或相关文档链接/章节；
- 期望行为与实际输出；如果是文档问题，说明你当时是怎么理解和卡住的。

已知限制见 [Beta 候选冻结清单](Beta-Candidate.md)、[诊断手册](Diagnostics.md) 和[写作指南](Tutorial.md)的“常见规则与易错点”。
