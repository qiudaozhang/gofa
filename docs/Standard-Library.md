# Gofa 标准库预览

[根 README](../README.md) · [语言设计草案](Gofa-Design-v0.1.md) · [路线图](Roadmap.md) · [M17 工程记录](Engineering-M17.md)

标准库预览使用编译器保留的 `std` 导入前缀，随编译器一起发布：

```gofa
import std "text"
import std "fs"
import std "text" as strings
```

`std` 是 `import` 后的保留词，不是 Go 模块路径的一部分。包由编译器内嵌的 Gofa 源码提供，并与用户包走同一套解析、类型检查、lowering 和 Go 校验；生成的 Go 把标准包放在模块内部保留目录 `__gofa_std/<name>`。用户代码不能通过 `import gofa "__gofa_std/..."` 导入该目录，普通本地包（包括名为 `std/text` 的包）与标准库命名空间互不冲突。当前不提供按包版本号导入：标准库 API 版本与编译器版本一致。

当前首批包与边界见下表。所有示例和失败路径由 [m17_test.go](../internal/compiler/m17_test.go) 和既有 M2/M15 集合测试覆盖。

## `std/text`

文本函数按 Go 字符串语义处理任意字节；字符串本身不可变。`trimSpace`、`splitLines` 和数字解析接受有效或无效 UTF-8 字节，不主动拒绝无效序列。

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `CutResult { before, after, found }` | `cut` 的结果记录；字段可按名读取或解构 | 记录按值复制，字符串不可变 | 组合 `strings.Cut` 的结果 |
| `trimSpace(value) -> string` | 去掉两端 Unicode 空白（按 rune 解码）；空串返回空串 | 返回字符串值 | `strings.TrimSpace` |
| `hasPrefix(value, prefix) -> bool` | 空前缀恒为 `true` | 无共享修改 | `strings.HasPrefix` |
| `hasSuffix(value, suffix) -> bool` | 空后缀恒为 `true` | 无共享修改 | `strings.HasSuffix` |
| `contains(value, part) -> bool` | 空片段恒为 `true`；按字节/UTF-8 子串查找 | 无共享修改 | `strings.Contains` |
| `cut(value, separator) -> CutResult` | 找不到时 `found=false` 且 `before=value`、`after=""`；空分隔符返回 `before=""`、`after=value`、`found=true` | 结果是记录值 | `strings.Cut` |
| `split(value, separator) -> List<string>` | Go 语义；空分隔符按 UTF-8 序列切分并保留非法字节 | 返回新切片，元素字符串不可变 | `strings.Split` |
| `splitLines(value) -> List<string>` | 空串返回空列表；统一 `\r\n` 为 `\n`；末尾单个换行不额外产生空行；单独 `\n` 产生一个空行 | 新的切片；每行字符串来自 `strings.Split`/`ReplaceAll` | `strings.ReplaceAll` + `strings.Split` |
| `replaceAll(value, old, replacement) -> string` | 空 `old` 在 UTF-8 序列边界插入替换串；无效 UTF-8 原样保留 | 返回新字符串 | `strings.ReplaceAll` |
| `parseInt(value) -> int throws` | 调用 `strconv.Atoi`；空串/空白/非法字符返回可识别 `ErrSyntax`，溢出返回可识别 `ErrRange`；成功返回 `int` | 无共享 | `strconv.Atoi` |
| `formatInt(value) -> string` | 十进制格式化，无失败 | 返回新字符串 | `strconv.Itoa` |

边界用例：空串、空白、多字节 Unicode、NBSP 等空白、CRLF、末尾换行、无效 UTF-8、负数和整数溢出均覆盖；解析成功/失败不改变调用方变量。

## `std/bytes`

`List<byte>` 的底层表示就是 Go `[]byte`。与 Go 转换一致，字符串转字节切片、字节切片转字符串都会创建独立副本；修改列表元素不会改变已有字符串。

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `fromString(value) -> List<byte>` | 无失败；保留任意字节（包括无效 UTF-8） | 返回新分配的字节切片，不共享字符串存储 | `[]byte(value)` |
| `toString(data) -> string` | 不校验 UTF-8，任意字节都可转成字符串 | 返回字符串副本；之后修改 `data` 不影响结果 | `string(data)` |
| `isValidUtf8(data) -> bool` | 空切片和 ASCII 有效；截断/非法序列返回 `false` | 只读，不复制 | `utf8.Valid` |
| `isValidUtf8Text(value) -> bool` | 对字符串版本判断有效 UTF-8 | 只读 | `utf8.ValidString` |
| `indexByte(data, target) -> int` | 返回目标字节首次出现的字节下标，不存在或空输入返回 `-1` | 只读 | `bytes.IndexByte` |

## `std/collections`

现有 `filter`、`map`、`sortedBy`、`take`、`clone` 继续作为语言集合方法使用；M17 新增通用分组包：

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `groupBy<T, K: comparable>(items, key) -> Map<K, List<T>>` | 按输入顺序调用 `key` 恰好一次并分组；空输入返回空 Map；键相等沿用 Go `comparable` 规则；Map 迭代顺序不保证；`K` 仅出现在回调结果时可能需要显式类型实参（如 `groupBy<string, int>`） | 返回新 Map 和新桶列表；元素按值复制，嵌套集合仍为浅共享 | Go `map[K][]T` 与 `append` |

集合边界：`filter`/`map`/`sortedBy`/`groupBy` 对空集合不调用回调；非空集合各项回调一次；`sortedBy` 稳定排序；`clone`/`take` 只复制外层切片，内层集合仍共享底层存储；`Map` 不存在时下标读取返回可选值，`getEntry` 区分“键存在但值为空”。

## `std/io`

流式文件复制与进程标准流。`copyFile` 使用 `io.Copy` 分块循环，不把整个文件读入内存；部分读取与 EOF 同时返回、短写由 Go `io.Copy` 处理并把错误返回给调用方。

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `copyFile(srcPath, dstPath) -> i64 throws` | 打开源文件、创建/截断目标文件后复制全部字节，返回字节数；打开或复制失败沿 `throws` 返回原错误（`errors.Is`/`fs.notExist` 仍可识别）；`dstPath` 在失败时可能留下部分内容，非原子替换；关闭错误在清理时忽略 | 不保留输入字节切片；逐块复制，无共享缓冲 | `os.Open` + `os.Create` + `io.Copy` |
| `readStdin() -> List<byte> throws` | 读取标准输入直到 EOF；返回新字节切片；管道分块读取不改变结果 | 独立列表 | `io.ReadAll(os.Stdin)` |
| `writeStdout(text) -> () throws` | 写到标准输出；写入/短写错误返回 `throws`，不静默丢弃 | 不修改字符串 | `io.WriteString(os.Stdout, text)` |
| `writeStderr(text) -> () throws` | 写到标准错误；错误语义同 `writeStdout` | 不修改字符串 | `io.WriteString(os.Stderr, text)` |

管道和重定向测试覆盖标准输入含 CRLF 的逐字读取、标准输出与标准错误分离，以及超过单次缓冲区大小的文件复制。

## `std/fs`

文件系统操作复用 Go `os` 和 `io/fs` 错误哨兵，返回的错误保留错误链。

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `readText(path) -> string throws` | 读取整个文件为字符串，不校验 UTF-8；缺失/权限/目录等错误保留 `os.PathError` 链 | 返回新字符串 | `string(os.ReadFile(...))` |
| `writeText(path, text) -> () throws` | 创建/截断并写入字符串；新文件权限 `0o600`，已有文件保留原权限；失败返回底层错误 | 不保留字符串引用 | `os.WriteFile(..., []byte(text), 0o600)` |
| `readBytes(path) -> List<byte> throws` | 读取整个文件到新字节切片；错误同 `readText` | 返回新切片 | `os.ReadFile` |
| `writeBytes(path, data) -> () throws` | 创建/截断并写入字节；权限/错误同上 | 调用后不保留 `data` 共享 | `os.WriteFile` |
| `makeDirAll(path) -> () throws` | 递归创建目录；空路径/权限/文件冲突返回错误 | 无共享 | `os.MkdirAll(..., 0o755)` |
| `tempDir(prefix) -> string throws` | 在系统临时目录创建唯一目录并返回路径；失败由 `os.MkdirTemp` 返回 | 返回字符串路径 | `os.MkdirTemp("", prefix)` |
| `remove(path) -> () throws` | 删除文件或空目录；缺失或非空目录返回错误 | 无共享 | `os.Remove` |
| `removeAll(path) -> () throws` | 递归删除；不存在视为成功 | 无共享 | `os.RemoveAll` |
| `notExist(err) -> bool` | 沿包装错误链匹配 `fs.ErrNotExist` | 只读错误值 | `errors.Is(err, fs.ErrNotExist)` |
| `permission(err) -> bool` | 沿包装错误链匹配 `fs.ErrPermission` | 只读错误值 | `errors.Is(err, fs.ErrPermission)` |

边界测试覆盖缺失文件、权限拒绝（非 root 环境）、临时目录清理，以及 `wrap` 后的错误仍被 `notExist` 识别。`tempDir` 由调用方负责删除，推荐 `defer try fs.removeAll(dir) catch err { ... }`；断言失败测试确认清理仍在失败路径执行。

## `std/path`

路径操作使用 Go `path/filepath`，分隔符和清理规则随目标操作系统变化，不访问文件系统，也不提供跨平台统一分隔符承诺。

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `join(first, second) -> string` | 拼接并清理路径；空参数按 `filepath.Join` 语义处理 | 返回新字符串 | `filepath.Join` |
| `clean(value) -> string` | 规范化 `.`、`..`、重复分隔符 | 返回新字符串 | `filepath.Clean` |
| `base(value) -> string` | 取最后路径元素 | 返回字符串值 | `filepath.Base` |
| `dir(value) -> string` | 取父目录 | 返回字符串值 | `filepath.Dir` |
| `ext(value) -> string` | 取最后元素的扩展名（含点） | 返回字符串值 | `filepath.Ext` |

## `std/errors`

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `is(err, target) -> bool` | 沿 `wrap`/Go 错误链判断目标；`nil` 按 Go `errors.Is` 语义处理 | 只读错误值 | `errors.Is` |
| `message(err) -> string` | 返回错误的打印文本；不修改错误链 | 新字符串 | `fmt.Sprint(err)` |

错误包装直接使用语言内建 `wrap(err, message)`（保留 `%w` 原因链）；测试验证多层包装后 `errors.is` 仍能识别原始错误，且 `fs.notExist` 对缺失文件包装链返回 `true`。

## 测试与断言

测试继续使用语言内建 `test "名称" { ... }` 与 `assert`。断言失败返回错误信息，包含原始 `.gofa` 文件和行列；`gofa test` 的失败输出可直接定位断言。临时资源用 `std/fs` 的 `tempDir` 配合 `defer` 清理；M17 用例确认失败断言执行了清理路径并移除了临时目录。

## 当前边界

- 仅支持单段标准包名；尚无嵌套标准包、按包版本号导入或独立升级渠道。
- `std/collections.groupBy` 的键类型参数如果无法从实参推导，需要显式类型实参。
- 标准库声明只支持补全与签名 hover；定义跳转仍可返回空结果，重命名会被拒绝，因为标准库源码不位于用户工作区。
- `std/io.copyFile` 是流式覆盖写而非原子替换；写入中断可能留下部分目标文件。
- 时间、环境变量、进程参数、JSON、可取消 I/O 等留待 M18。
