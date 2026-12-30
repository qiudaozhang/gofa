# Gofa 标准库预览

[根 README](../README.md) · [语言设计草案](Gofa-Design-v0.1.md) · [路线图](Roadmap.md) · [M18 工程记录](Engineering-M18.md)

标准库预览使用编译器保留的 `std` 导入前缀，随编译器一起发布：

```gofa
import std "text"
import std "fs"
import std "text" as strings
```

`std` 是 `import` 后的保留词，不是 Go 模块路径的一部分。包由编译器内嵌的 Gofa 源码提供，并与用户包走同一套解析、类型检查、lowering 和 Go 校验；生成的 Go 把标准包放在模块内部保留目录 `__gofa_std/<name>`。用户代码不能通过 `import gofa "__gofa_std/..."` 导入该目录，普通本地包（包括名为 `std/text` 的包）与标准库命名空间互不冲突。当前不提供按包版本号导入：标准库 API 版本与编译器版本一致。

M17 首批包与 M18 日常应用包如下。所有示例和失败路径由 [m17_test.go](../internal/compiler/m17_test.go)、[m18_test.go](../internal/compiler/m18_test.go) 和既有 M2/M15 集合测试覆盖；标准库包之间可以直接 `import std`（例如 `std/fs` 使用 `std/context`），生成模块会包含全部传递标准包。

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
| `toLower(value) -> string` / `toUpper(value) -> string` | Unicode 大小写转换（Go `strings.ToLower`/`ToUpper` 语义） | 返回新字符串 | `strings.ToLower` / `strings.ToUpper` |
| `join(items, separator) -> string` | 用分隔符连接字符串列表；空列表返回空串 | 返回新字符串 | `strings.Join` |
| `index(value, part) -> int` | 返回 `part` 首次出现的字节下标；不存在返回 `-1`；空 `part` 返回 `0` | 无共享修改 | `strings.Index` |
| `trimPrefix(value, prefix) -> string` / `trimSuffix(value, suffix) -> string` | 仅在匹配时去掉前缀/后缀 | 返回新字符串 | `strings.TrimPrefix` / `strings.TrimSuffix` |
| `runeCount(value) -> int` | Unicode 码点数量（无效 UTF-8 按单字节计） | 无共享修改 | `utf8.RuneCountInString` |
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

以下方法直接用于 `List<T>`，无需导入集合包。回调使用单参数表达式 Lambda。

| 方法 | 语义 |
| --- | --- |
| `find(predicate)` | 按序返回第一个匹配的 `T?`，无匹配返回 nil。元素本身为可选值时不支持 |
| `any(predicate)` / `all(predicate)` | 短路求值。空列表分别返回 false 和 true |
| `flatMap(transform)` | 回调返回列表，按输入顺序拼接，空列表得到空列表 |
| `sum()` / `sum(selector)` | 按元素或投影的数值类型累加，空列表返回相应零值。沿用普通数值溢出语义 |


现有 `filter`、`map`、`sortedBy`、`take`、`clone` 继续作为语言集合方法使用；M17 新增通用分组包：

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `groupBy<T, K: comparable>(items, key) -> Map<K, List<T>>` | 按输入顺序调用 `key` 恰好一次并分组；空输入返回空 Map；键相等沿用 Go `comparable` 规则；Map 迭代顺序不保证；`K` 仅出现在回调结果时可能需要显式类型实参（如 `groupBy<string, int>`） | 返回新 Map 和新桶列表；元素按值复制，嵌套集合仍为浅共享 | Go `map[K][]T` 与 `append` |

集合边界：`filter`/`map`/`sortedBy`/`groupBy` 对空集合不调用回调；非空集合各项回调一次；`sortedBy` 稳定排序；`clone`/`take` 只复制外层切片，内层集合仍共享底层存储；`Map` 不存在时下标读取返回可选值，`let (value, ok) = map.getEntry(key)` 区分“键存在但值为空”（仅支持两变量解构；`value` 是普通 `V`，缺失时为零值且 `ok == false`）；Map 字面量写作 `{ key: value }` 并由类型上下文推断键值类型。

## `std/io`

流式文件复制与进程标准流。`copyFile` 使用 `io.Copy` 分块循环，不把整个文件读入内存；部分读取与 EOF 同时返回、短写由 Go `io.Copy` 处理并把错误返回给调用方。

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `copyFile(srcPath, dstPath) -> i64 throws` | 拒绝目录源和指向同一文件的源、目标（包括硬链接）。确认文件身份后才截断普通目标文件，复制全部字节并返回字节数；打开或复制失败沿 `throws` 返回原错误（`errors.Is`/`fs.notExist` 仍可识别）；`dstPath` 在失败时可能留下部分内容，非原子替换；关闭错误在清理时忽略 | 不保留输入字节切片；逐块复制，无共享缓冲 | `os.Open` + `os.OpenFile` + `os.SameFile` + `Truncate` + `io.Copy` |
| `readStdin() -> List<byte> throws` | 读取标准输入直到 EOF；返回新字节切片；管道分块读取不改变结果 | 独立列表 | `io.ReadAll(os.Stdin)` |
| `writeStdout(text) -> () throws` | 写到标准输出；写入/短写错误返回 `throws`，不静默丢弃 | 不修改字符串 | `io.WriteString(os.Stdout, text)` |
| `writeStderr(text) -> () throws` | 写到标准错误；错误语义同 `writeStdout` | 不修改字符串 | `io.WriteString(os.Stderr, text)` |
| `copyFileContext(ctx, srcPath, dstPath) -> i64 throws` | 同 `copyFile` 的分块复制，并在打开前与每块读写前后检查 `std/context`；取消/超时返回上下文错误（`context.isCanceled`/`errors.is` 可识别）；失败或取消仍可能留下部分目标文件 | 逐块缓冲，无输入共享 | `os.Open` + `os.OpenFile` + `os.SameFile` + `Truncate` + 分块 `Read`/`Write` + `context.Context` |
| `readStdinContext(ctx) -> List<byte> throws` | 读取标准输入直到 EOF，分块检查上下文；阻塞在底层读取时取消只在本次读取返回后生效 | 独立字节列表 | `os.Stdin.Read` + `context.Context` |
| `writeStdoutContext(ctx, text) -> () throws` | 写入前检查上下文，错误/短写沿 `throws` 返回 | 不修改字符串 | `io.WriteString(os.Stdout, text)` |
| `writeStderrContext(ctx, text) -> () throws` | 写入前检查上下文，错误/短写沿 `throws` 返回 | 不修改字符串 | `io.WriteString(os.Stderr, text)` |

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
| `readBytesContext(ctx, path) -> List<byte> throws` | 分块读取文件并在打开前、每块前后检查 `std/context`；取消/超时返回上下文错误；文件缺失/权限错误保留原始错误链 | 返回新字节列表 | `os.Open` + 分块 `Read` + `context.Context` |
| `readTextContext(ctx, path) -> string throws` | 同 `readBytesContext`，返回字符串（不校验 UTF-8） | 返回新字符串 | 同上 + `string(...)` |
| `writeBytesContext(ctx, path, data) -> () throws` | 创建/截断文件后分块写入；开始前检查上下文，所以已取消的调用不会创建/截断目标；写入循环支持短写，取消/失败可能留下部分目标文件（非原子覆盖） | 不保留 `data` 共享 | `os.Create` + 分块 `Write` + `context.Context` |
| `writeTextContext(ctx, path, text) -> () throws` | 同 `writeBytesContext`，写入字符串字节 | 不修改字符串 | 同上 + `bytes(text)` |

边界测试覆盖缺失文件、权限拒绝（非 root 环境）、临时目录清理，以及 `wrap` 后的错误仍被 `notExist` 识别。`tempDir` 由调用方负责删除，推荐 `defer fs.removeAll(dir) catch err { ... }`；断言失败测试确认清理仍在失败路径执行。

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

`BusinessError` 公开 `code: int` 和 `message: string`。用 `coded(code, message)` 创建错误，`wrapCode(code, message, cause)` 同时保留原因。两者均返回 `error`。用 `asBusiness(err) -> BusinessError?` 或 `code(err) -> int?` 提取错误链上第一个业务错误或其代码。未找到时返回 nil。`hasCode(err, expected) -> bool` 比较该代码。对外响应可使用业务消息，避免直接回传可能含有内部细节的完整原因链。

错误包装直接使用语言内建 `wrap(err, message)`（保留 `%w` 原因链）；测试验证多层包装后 `errors.is` 仍能识别原始错误，且 `fs.notExist` 对缺失文件包装链返回 `true`。

## `std/time`

以不透明 `Time` 结构封装 Go `time.Time`；时间点按值复制，不暴露 Go 类型。`fromUnixSeconds`/`fromUnixMillis` 返回 UTC；`parseRFC3339` 保留输入时区偏移；`addSeconds` 通过 Unix 毫秒移位并保持原时区（毫秒精度），`addDays` 使用 `AddDate`；`now` 使用本机本地时区。需要稳定报告时推荐使用配置时间或 `formatRFC3339`。

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `Time` | 不透明时间点 | 按值复制 | `time.Time` |
| `now() -> Time` | 当前本地时间点，无失败 | 新值 | `time.Now` |
| `fromUnixSeconds(seconds: i64) -> Time` | 从 Unix 秒构造 UTC 时间点 | 新值 | `time.Unix(seconds, 0).UTC()` |
| `fromUnixMillis(milliseconds: i64) -> Time` | 从 Unix 毫秒构造 UTC 时间点 | 新值 | `time.UnixMilli(...).UTC()` |
| `parseRFC3339(value) -> Time throws` | 解析 `time.RFC3339`（接受小数秒）；非法输入返回 Go 解析错误 | 新值 | `time.Parse(time.RFC3339, value)` |
| `formatRFC3339(value) -> string` | 使用 `time.RFC3339Nano` 格式化，保留时区偏移 | 新字符串 | `Time.Format(time.RFC3339Nano)` |
| `format(value, layout) -> string` | 按 Go 布局字符串格式化；布局语法沿用 Go | 新字符串 | `Time.Format` |
| `unixSeconds(value) -> i64` / `unixMillis(value) -> i64` | 返回 Unix 秒/毫秒 | 标量 | `Time.Unix` / `UnixMilli` |
| `year`/`month`/`day`/`hour`/`minute`/`second(value) -> int` | 返回对应日期时间分量；`weekday` 按 Go 约定（周日为 0） | 标量 | `Time` 字段方法 |
| `addSeconds(value, seconds: i64) -> Time` | 通过 Unix 毫秒移位并保留时区，结果精度为毫秒 | 新值 | `time.UnixMilli` + `In` |
| `addDays(value, days: int) -> Time` | 日历日加减，保留时区/时刻 | 新值 | `Time.AddDate(0, 0, days)` |
| `sleepMillis(milliseconds: i64) -> () throws` | 休眠指定毫秒；负数被拒绝，过大/不可解析时长返回错误 | 无 | `time.ParseDuration` + `time.Sleep` |

## `std/env`

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `Entry { name, value }` | 环境变量记录，字段公开 | 按值复制 | 组合 `os.Environ` 条目 |
| `get(name) -> string?` | 区分未设置与空字符串；未设置返回 `nil` | 新字符串/可选包装 | `os.LookupEnv` |
| `getOr(name, fallback) -> string` | 未设置时返回 `fallback` | 新字符串 | `os.LookupEnv` |
| `has(name) -> bool` | 变量存在（即使值为空）返回 `true` | 无共享 | `os.LookupEnv` |
| `set(name, value) -> () throws` | 设置变量；非法名称返回 Go 错误 | 复制字符串值 | `os.Setenv` |
| `unset(name) -> () throws` | 删除变量；失败返回错误 | 无共享 | `os.Unsetenv` |
| `all() -> List<Entry>` | 返回当前环境变量副本，并按 `name` 排序，便于确定性输出 | 新列表与记录值 | `os.Environ` + 分割 `=` |

## `std/os`

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `args() -> List<string>` | 包含程序名（下标 0）的启动参数列表 | 列表/字符串值 | `os.Args` |
| `executable() -> string throws` | 当前可执行文件路径；失败返回 `os.Executable` 错误 | 新字符串 | `os.Executable` |
| `workingDir() -> string throws` | 当前工作目录；失败返回 `os.Getwd` 错误 | 新字符串 | `os.Getwd` |

## `std/json`

开发版可解析一次后读取多处嵌套字段。

```gofa runnable
import std "json"

fn main() throws {
    let doc = json.parse(`{"data":{"items":[{"id":8},null]}}`)
    println(json.size(json.at(doc, "data.items")))
    println(json.intValue(json.at(doc, "data.items.0.id")))
    println(json.typeName(json.at(doc, "data.items.1")))
}
```

```text runnable-output
2
8
null
```

递归枚举 `Value` 是 JSON 的统一树模型，不使用结构体反射或标签。`parse` 严格按 RFC 8259 语法解析：校验输入有效 UTF-8、转义/代理对、数字语法、尾随数据和 128 层嵌套上限；无效输入返回带字节位置的错误。重复对象键按 Go 语义后者覆盖前者。`encode` 仅在对象键上按字典序输出以保证确定性，拒绝 `NaN`/`±Inf` 和无效 UTF-8 字符串；`Number` 使用 `float64`，`intValue` 仅接受 `[-2^53, 2^53]` 内的精确整数值。

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `Value` | `Null \| Bool(boolean) \| Number(number) \| String(text) \| Array(items) \| Object(members)` | 枚举按值复制；`Array`/`Object` 持有浅共享集合 | 自定义 JSON 树 |
| `parse(text) -> Value throws` | 解析完整 JSON 文本；错误包含字节位置；空输入/尾随数据/非法转义/超深嵌套失败 | 返回新树（对象/数组为新集合） | 手写解析器（不依赖反射） |
| `encode(value) -> string throws` | 输出紧凑确定性 JSON；对象键按字典序；非有限数字、无效 UTF-8 或数组和对象嵌套超过 128 层时失败 | 返回新字符串 | 手写编码器 |
| `get(value, key) -> Value?` | 对象中按键读取，键缺失或非对象返回 `nil` | 返回树中值的浅拷贝 | 组合 `map` 查找 |
| `field(value, key) -> Value throws` | 对象中按键读取，缺失或非对象返回错误 | 返回树中值的浅拷贝 | 组合 `map` 查找 |
| `at(value, path) -> Value throws`（开发版） | 点分路径逐段访问对象或数组。空路径返回根，数组索引从 0 开始，仅接受无符号十进制数字。缺键、越界或中途遇到标量时报错，末端 JSON null 原样返回。含点或空键用 `field` 直接读取 | 浅拷贝 | 对象查找与数组下标 |
| `size(value) -> int throws`（开发版） | 返回对象键数或数组元素数，其他类型报错 | 标量 | `len` |
| `typeName(value) -> string` | 返回 `null`/`bool`/`number`/`string`/`array`/`object` | 新字符串 | 类型名称 |
| `stringValue`/`boolValue`/`numberValue(value) -> T throws` | 仅接受对应变体，否则返回错误 | 标量或字符串值 | 类型断言辅助 |
| `intValue(value) -> int throws` | `numberValue` 后要求有限、整数且处于精确整数范围 | 标量 | `math.Trunc` + 范围检查 |
| `arrayValue(value) -> List<Value> throws` | 仅接受 `Array`，否则错误 | 返回底层列表的浅共享 | 类型断言辅助 |
| `objectValue(value) -> Map<string, Value> throws` | 仅接受 `Object`，否则错误 | 返回底层映射的浅共享 | 类型断言辅助 |

## `std/context`

以不透明 `Context` 封装 Go `context.Context`，以 `Cancel` 同时持有子上下文和 Go `CancelFunc`；`withCancel`/`withTimeout` 失败时沿 `throws` 返回错误。取消/超时错误沿用 Go 哨兵，可由 `isCanceled` 或 `std/errors.is(err, context.canceled())` / `context.deadlineExceeded()` 识别。

| API | 行为与失败语义 | 复制/共享 | Go 对应 |
|---|---|---|---|
| `Context` | 不透明上下文值 | 按值复制/共享底层上下文 | `context.Context` |
| `Cancel { context }` | 可取消子上下文句柄（私有字段，经 `contextOf` 读取） | 共享底层取消状态 | `(context.Context, context.CancelFunc)` |
| `background() -> Context` | 根上下文，永不取消 | 共享单例语义 | `context.Background` |
| `withCancel(parent) -> Cancel throws` | 创建可取消子上下文；`contextOf` 取上下文，`stop` 取消 | 取消状态共享 | `context.WithCancel` |
| `withTimeout(parent, milliseconds: i64) -> Cancel throws` | 指定毫秒后到期；负数或无效父上下文失败 | 取消状态共享 | `context.WithTimeout` + `time.ParseDuration` |
| `isDone(ctx) -> bool` | 上下文已取消或超时返回 `true`；不消费错误 | 只读 | `ctx.Err() != nil` |
| `check(ctx) -> () throws` | 已取消/超时返回底层错误，否则正常返回；用于 I/O 前后传播 | 只读 | `ctx.Err()` |
| `isCanceled(err) -> bool` | 沿错误链判断 `context.Canceled`/`DeadlineExceeded` | 只读错误 | `errors.Is` |
| `canceled() -> error` / `deadlineExceeded() -> error` | 返回标准哨兵错误值 | 错误值 | `context.Canceled` / `DeadlineExceeded` |
| `contextOf(cancel) -> Context` | 读取 `Cancel` 的子上下文 | 值复制 | 取消结果的上下文部分 |
| `stop(cancel) -> ()` | 调用底层 `CancelFunc`；重复调用安全 | 影响共享取消状态 | `CancelFunc()` |

## 测试与断言

测试继续使用语言内建 `test "名称" { ... }` 与 `assert`。断言失败返回错误信息，包含原始 `.gofa` 文件和行列；`gofa test` 的失败输出可直接定位断言。复合布尔断言（`&&`/`||`/`!`）在保持短路求值的前提下报告实际失败的分支子句和操作数两侧值。临时资源用 `std/fs` 的 `tempDir` 配合 `defer` 清理；M17 用例确认失败断言执行了清理路径并移除了临时目录。

## 当前边界

- 仅支持单段标准包名；尚无嵌套标准包、按包版本号导入或独立升级渠道。
- `std/collections.groupBy` 的键类型参数如果无法从实参推导，需要显式类型实参。
- 标准库声明只支持补全与签名 hover；定义跳转仍可返回空结果，重命名会被拒绝，因为标准库源码不位于用户工作区。
- `std/io.copyFile` 与 `std/io.copyFileContext`、`std/fs.write*Context` 是流式/分块覆盖写而非原子替换；写入中断、失败或取消可能留下部分目标文件，已取消的写入在开始前检查上下文的路径不会创建/截断目标。
- `std/io.readStdinContext` 与可取消文件读取在每一块前后检查上下文；阻塞在底层系统调用时不会强制中断，取消在本次读取返回后生效。
- `std/json` 使用 `float64` 表示数字，`intValue` 仅接受精确整数范围；开发版另提供结构体编解码，尚无流式增量编码；`parse` 对重复对象键保留最后一个值。
- `std/time` 的时间算术 `addSeconds` 以毫秒精度经 Unix 毫秒移位，`addDays` 使用日历日；没有时区数据库/本地化格式 API。
- `std/context` 的 `Context` 不暴露 Go `context.Context` 的 `Value`/自定义 deadline 构造；需要直接使用 Go context 时继续通过 Go 互操作 API 透传。
- 跨包可选值支持普通函数/方法调用、公开结构体可选字段和 `List`/`Map` 容器转换，但尚未覆盖以可选值作为公开接口方法签名或枚举载荷的跨包转换。

## 开发版 · 动态数字与 SQL 列

以下 API 从 `0.0.3-beta` 起提供。精确类型断言请用 `typeAs<T>`。从数据库驱动、JSON 解码器读取多种表示时，显式选择转换函数。

| `std/dynamic` | 输入与边界 |
|---|---|
| `text(raw: any) -> string?` | 字符串、字节切片或 Go `json.Number`。保留数字原文，包括小数末尾的零。 |
| `toInt64(raw) -> i64?` | 支持标准整数、无小数部分的有限浮点数、十进制文本、字节切片和 `json.Number`。文本去首尾空白。拒绝溢出，浮点整数绝对值上限为 f32 的 2²⁴−1 或 f64 的 2⁵³−1。 |
| `toInt(raw) -> int?` | 先按上述规则读取，再检查本机 int 宽度。 |
| `toFloat64(raw) -> f64?` | 接受有限浮点、绝对值不超过 2⁵³−1 的整数和 Go ParseFloat 可解析的文本。文本转浮点会舍入，拒绝非有限结果。 |
| `toBool(raw) -> bool?` | 接受布尔值、整数值 0/1 及相应数据库字节文本。普通字符串不作为布尔值。 |

转换失败或空接口均返回缺值。自定义 Go 命名类型需要先显式处理。金额与长标识符需要保持精度时，保留十进制文本或直接读取 i64，避免经过浮点数。

`std/row` 面向驱动或桥接层已扫描的 `Map<string, any>`。所有读取都可能抛错。缺列说明查询列名与程序不匹配，`column(record, key) -> any?` 仅在 SQL NULL 时返回缺值。必填列使用 `intValue`、`int64Value`、`floatValue`、`stringValue` 或 `boolValue`。这些函数遇到 NULL 或转换失败会报告列名，不把异常当成 0、空串或 false。开发版可配合下文的 std/sql 使用。

```gofa runnable
import std "row"
import std "dynamic"

fn main() throws {
    let record: Map<string, any> = {"id": i64(42), "amount": bytes("123.40")}
    println(row.int64Value(record, "id"), row.stringValue(record, "amount"))
    println(dynamic.toInt("3.5") ?? -1)
}
```

```text runnable-output
42 123.40
-1
```

## 开发版 · 结构体 JSON 映射

`json.marshal(value: any) -> string throws` 和 `json.unmarshal<T>(text: string, mut target: T) -> () throws` 复用 Go 的 encoding/json。字段使用 `pub`，可用 `@json("字段名")` 指定外部名称或 `@json("-")` 跳过。无标注时沿用生成的 Go 字段名。反序列化会忽略未知字段，缺失字段保留旧值，类型错误可能部分修改目标。需要失败时保留原值时先解码到新对象，再提交结果。

```gofa runnable
import std "json"

struct Item {
    pub id: i64 @json("product_id")
    pub note: string @json("-")
}

fn main() throws {
    var item = Item { id: 0, note: "local" }
    json.unmarshal(`{"product_id":9007199254740993}`, mut item)
    println(json.marshal(item))
}
```

```text runnable-output
{"product_id":9007199254740993}
```

`json.unmarshalStrict<T>(text: string, mut target: T) -> () throws` 先解码到全新值，全部成功后替换目标。适用于带公开字段的 Gofa 数据结构、列表和字符串键 Map。按 `@json` 或 Go 导出名精确匹配，跳过私有字段和 `@json("-")`。非可选字段必填且不能为 null。结构体拒绝未知字段，结构体和字符串键 Map 均拒绝重复键。解码失败时原值保持不变。成功后未参与解码的字段为零值。

公开可选字段可以使用 `@json`，序列化时输出值或 null。严格解码将缺键和 null 均映射为 nil。需要区分两者时使用 `json.parseObject` 和 `json.lookup`。业务约束仍由调用方检查。

## 类型化金额和 JSON 字段

`money.Money` 将金额存储为 i64 分。用 `money.fromYuan("19.90")` 解析十进制文本，或用 `money.fromCents(1990)` 从分构造。使用 `amount.toCents()` 与 `amount.formatYuan()` 转回分和两位小数文本。

`a + b`、`a - b` 和 `a * units` 通过 `operator+`、`operator-` 和 `operator*` 对应 `plus`、`minus` 和 `times`，会检查溢出。两种金额可加减和比较，不能与裸整数相加减。乘数必须为非负整数，`int` 会提升为 `i64`，字面量按 `i64` 解释。运算符要求允许传播错误；需要局部恢复时用 `a.plus(b) catch err { ... }` 或 `a.times(units) catch err { ... }`。该类型使用固定两位小数，不包含币种和汇率。

`json.parseObject` 只接受单个对象，数字保留为 Go 的 `json.Number`。用 `dynamic.text` 取原始数字文本。`json.lookup` 将缺键、显式 null 和有值字段分开，0 和 false 都属于有值。普通 `json.parse` 的浮点行为保持不变。

```gofa runnable
import std "money"
import std "json"
import std "dynamic"

fn main() throws {
    let fields = json.parseObject(`{"amount":0.10,"memo":null}`)
    for key in ["amount", "memo", "absent"] {
        let text = match json.lookup(fields, key) {
            json.Member.Present(v) => dynamic.text(v) ?? "other",
            json.Member.Null => "null",
            json.Member.Missing => "missing",
        }
        println(text)
    }
    println(money.format(money.add(money.parse("0.10"), 20)))
}
```

```text runnable-output
0.10
null
missing
0.30
```

`money.parse` 将可带正负号的十进制文本转成 i64 分，允许首尾空白，拒绝指数、超过两位的小数或越界金额。`format` 固定输出两位小数。`add`、`subtract` 和按非负整数数量计算的 `multiply` 都会检查溢出。写入 DECIMAL 前还要检查目标列的精度范围。需要超过 i64 分范围或任意小数位数时改用 `std/decimal`。

## `std/decimal`

`decimal.Decimal` 用任意精度整数系数和十进制小数位数表示有限小数，不经过二进制浮点，也不受 i64/f64 范围限制。导入 `std "decimal"` 后使用；金额仍可优先用 `std/money`，高精度或变长小数用本包。

| API | 行为与失败语义 |
|---|---|
| `parse(text) -> Decimal throws` | 解析可选正负号、十进制小数和 `e`/`E` 指数，允许首尾空白；拒绝空串、多个小数点、缺失数字、NaN/Infinity 和超限输入（最多 1,000,000 位数字或小数位，指数在解析后换算时同样受限）。规范化为最短小数表示，如 `"1.2300"` 为 `1.23`，零为 `0`。 |
| `fromInt(value: i64) -> Decimal` | 从整数构造；`int` 变量需显式 `i64(value)`。`zero()`、`one()` 返回常量。 |
| `toString() -> string` | 输出普通十进制文本（不使用科学计数法），省略小数尾零；`scale()` 返回规范表示的小数位数。 |
| `abs()` / `negate()` | 返回绝对值或相反数；零仍为 `0`。 |
| `compare(other) -> int` | 返回 `-1`、`0` 或 `1`。 |
| `round(scale, mode = Rounding.HalfEven) -> Decimal throws` | 四舍五入到 `scale` 位小数（`0 <= scale <= 1,000,000`）；`Rounding` 支持 `HalfEven`、`HalfUp`、`Down`（向零）、`Up`（远离零）、`Floor`、`Ceiling`。 |
| `toFixed(fractionDigits, mode = Rounding.HalfEven) -> string throws` | 按指定舍入模式处理后输出固定小数位文本，不足补零。 |
| `divRound(other, scale, mode = Rounding.HalfEven) -> Decimal throws` | 指定小数位与舍入模式的除法；除数为零抛错。 |
| `toInt() -> i64 throws` | 仅当值为整数且能放入 i64 时成功，否则抛错。 |

运算符：`+`、`-`、`*` 精确计算且不抛错；`/` 使用 28 位小数、`HalfEven` 舍入，除数为零抛错，需要其他精度时用 `divRound`；一元 `-`、`==`、`!=`、`<`、`<=`、`>`、`>=` 均已支持。`+`、`-`、`*` 不溢出但会随有效数字增长占用内存。`throws` 的 `/` 和 `divRound` 须在 `throws` 函数中使用，或用 `(a / b) catch err { ... }` 捕获。参见[语言参考](Language-Reference.md#表达式与运算符)。

```gofa runnable
import std "decimal"

fn main() throws {
    let price = decimal.parse("19.90")
    let quantity = decimal.parse("3")
    println((price * quantity).toString())
    println((decimal.parse("1") / decimal.parse("3")).toString())
    println(decimal.parse("2.5").round(0).toString())
    println(decimal.parse("1.005").toFixed(2, decimal.Rounding.HalfUp))
}
```

```text runnable-output
59.7
0.3333333333333333333333333333
2
1.01
```

## SQL 结构体与 Map 查询

`sql.queryAs<T>(ctx, db, statement, args) -> List<T> throws` 使用调用方连接池和参数列表。`sql.scanAs<T>(rows)` 接收现有结果集。两者返回完整的结构体列表。`sql.scanInto<T>(rows, mut target)` 仅在成功后替换目标列表。扫描函数接管并关闭 Rows，空结果返回空列表。

按列名与公开字段名进行不区分大小写的匹配。使用 `@db("user_id")` 覆盖默认列名，`@db("-")` 忽略字段。可同时使用 `@json`。每个参与映射的字段都需要对应列，可选字段允许 SQL NULL。重复列、未知列、缺列、非可选字段收到 NULL 以及驱动转换失败均返回错误。列和类型在运行时检查。金额建议先将 DECIMAL 扫描为字符串再用 `std/money` 解析。见[完整示例](Beta-0.0.6.md)。

`import std "sql"` 使用已注册的 Go 驱动和调用方提供的连接池。`sql.query(ctx, db, statement, args)` 接受 `List<any>` 参数，返回完整的行列表。大结果集应分页。列名重复会报错，使用 AS 区分别名。`sql.scan(rows)` 和 `sql.scanWith(rows, normalize)` 接管并关闭 Rows，后者对每个单元调用转换函数。默认保留驱动类型，DECIMAL 字节可用 `row.stringValue` 读取。

```gofa
import std "sql"
import "context"
import "database/sql" as dbsql

fn save(ctx: context.Context, db: *dbsql.DB, id: int, cents: i64) throws {
    let tx = sql.begin(ctx, db)
    defer discard tx.Rollback()
    sql.txExec(ctx, tx, "UPDATE invoices SET cents = ? WHERE id = ?", [cents, id])
    tx.Commit()
}
```

事务内用 `txQuery` 和 `txExec`，事务外用 `query` 和 `exec`。提交失败继续向上传递错误。成功提交后的 Rollback 返回值可忽略。

### 取消查询与处理提交错误

`sql.query` 和 `sql.txQuery` 把调用方的 Go context 传给驱动，并在扫描前、逐行读取时和返回结果前检查取消。自定义转换可使用 `sql.scanContextWith(ctx, rows, normalize)`。创建 Rows 时也应向 `QueryContext` 传入同一 context。取消后丢弃部分结果，关闭 Rows。阻塞中的驱动调用依赖驱动支持取消，转换函数也不会被强制中止。

需要区分提交成功和结果不明时，可以用 `sql.commit(tx)` 替换上例的 `tx.Commit()`。每个事务只选一种提交方式。

```gofa
let outcome = sql.commit(tx)
let confirmed = match outcome {
    sql.CommitOutcome.Committed => true,
    sql.CommitOutcome.Unknown(cause) => false,
}
```

任何提交错误都保守地归入 Unknown，保留原始错误供诊断。这不代表数据库一定收到了提交。延迟回滚无法撤销已经成功的提交。遇到连接中断时不要自动重放写入。可将业务结果和幂等键随写入原子提交，再让相同请求用原键查证或重试。没有幂等保证时应先对账。

客户端取消后，服务端可能仍持有锁。对可能长时间运行的语句，还应按数据库能力设置执行时限和锁等待上限。具体驱动的验证记录见[第五轮试用](Beta-Trials.md)。
