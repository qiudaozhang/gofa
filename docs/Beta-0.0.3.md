# Gofa 0.0.3-beta

[下载与安装](Install.md) · [语言参考](Language-Reference.md) · [Go 迁移对照](Go-Migration.md)

本版包含源码不兼容变更。升级时请同时更新编译器和随包 VSIX，在项目根目录运行 `gofa check` 和 `gofa test`。

## 从 0.0.2-beta 迁移

- 删除调用前的 `try`。用 `throws` 声明错误契约，默认传播错误，用 `catch` 恢复、`throw` 抛出。需要同时处理部分结果和错误时使用 `raw`。
- Go 可空返回值、包变量和字段读取自动得到 `T?`。需要调用方法时，先用 `if let` 或 `?? throw` 解包。向兼容的 Go 参数传递可选值时，编译器自动还原 nil 或原值。
- Go 具名回调的可空参数改为 `T?`，匿名回调自动推断。单独返回的 Go `error` 在值上下文中为 `error?`。
- 条件循环使用 `for 条件 { ... }`，无限循环使用 `loop { ... }`。开发快照中的 `while` 已移除。`match` 语句与表达式共用模式检查和分支处理。

下面的示例只解析 URL，未发起网络请求。第一个调用自动传播错误，第二个调用直接转发两个成功结果。

```gofa runnable
import "net"
import "net/url"

fn address(text: string) -> (string, string) throws {
    let u = url.Parse(text)
    if u == nil {
        throw error("missing URL")
    }
    return net.SplitHostPort(u.Host)
}

fn main() throws {
    let (host, port) = address("https://example.org:8080/")
    println(host, port)
}
```

```text runnable-output
example.org 8080
```

## 其他变化

- 支持 `impl`、多返回值错误传播和 Go 命名基础类型转换。编译器优化独立于 lowering。
- 增加动态值提取、SQL 列读取与 JSON 字段映射。详见[标准库](Standard-Library.md)。
- 修复工具链回退后再次升级的问题，补充单个下载包的校验步骤。
