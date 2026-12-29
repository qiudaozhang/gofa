# Beta 项目试用记录

[路线图](Roadmap.md) · [迁移对照](Go-Migration.md) · [诊断手册](Diagnostics.md)

环境为 macOS arm64、Go 1.27.1。开发版基于 `faf8840`，本页新增参数尚未包含在已发布的 `v0.0.2-beta` 中。两个试用都由维护侧执行，仍需外部用户独立复测。

## 仓库外多包服务

在 `gofa-mysql-api` 的 `62294ba` 临时副本中验证。项目有 114 条 HTTP 路由、独立 Go 桥接模块和 MySQL 驱动。首次运行 `gofa check --tests ./...` 时，路由初始化被 `?? requires optional value` 阻塞。仅改动副本中的一处旧写法。

```gofa
// 旧写法
let mux = http.NewServeMux() ?? throw error("cannot create http mux")
```

```gofa
// 保留原有错误处理
let mux = http.NewServeMux()
if mux == nil {
    throw error("cannot create http mux")
}
```

开发版对相同旧代码提示实际类型 `*http.ServeMux` 和 `== nil` 检查方式。Gofa 的 `T?` 仍可使用 `??`。

- 使用本地依赖缓存，关闭 Go 模块代理和校验数据库。迁移后全项目含测试检查通过，`tidy --dry-run` 没有清单变化。生成 vendor 后，服务无缓存构建通过。领域和配置共 6 个单元测试通过。
- 使用更新后的安装脚本，先装由首版标签源码构建的包，再升级到线上第二版、回退、再次升级。四次都在同一份迁移后的服务源码上完成含测试检查和离线构建。
- 集成测试会重建数据库，因此未执行。路由数量不代表已验证的接口数量。仍需在独立数据库上验证请求取消、事务和接口响应。

### 连续构建

项目原脚本先删除旧程序，再调用构建。编译失败会失去可运行的旧程序。开发版可改用以下命令。

```sh
gofa build --replace -o bin/server ./cmd/server
```

输出不存在时正常创建。已有输出必须是可读取 Go 构建信息的普通文件，拒绝符号链接。工具链在同一父目录暂存结果，成功后再替换。默认行为仍拒绝覆盖。此检查不能确认二进制属于哪个项目，请明确指定本项目的输出路径。回退到旧工具链时可构建到另一个空闲路径。

## 测试事件汇总 CLI

[程序源码](../examples/testsummary.gofa) 用真实的 Go 测试 JSON Lines 验证文件读取、参数传递、解析和错误定位。它是仓库内工具，尚未计作第二个外部项目。

```sh
go build -o bin/gofa ./cmd/gofa
go test -json -count=1 ./cmd/gofa -run '^(TestRunProgramArguments|TestBuildReplace|TestVersionCommandJSON)$' > /tmp/gofa-events.jsonl
./bin/gofa run examples/testsummary.gofa -- /tmp/gofa-events.jsonl
```

实测输出 `pass=3 fail=0 skip=0`。只统计带测试名称的结束事件，包含子测试，不重复统计包级事件。工具整文件读取，适合小型测试日志。汇总成功时即使日志含失败测试也退出 0，不代替原测试命令的退出状态。

- 旧版 `run` 拒绝额外参数，需要先构建再调用。开发版将路径后 `--` 之后的参数原样传入程序，含空串、空格及以连字符开头的参数。
- 无效 JSON 会报告文件名和行号，文件不存在会显示路径，两者均非零退出。回归见 [CLI 测试](../cmd/gofa/main_test.go)。
- 编写时在 `for` 中跳过空行只得到 `expected loop`。开发版明确提示 `continue` 的限制和条件守卫写法。示例使用 `if line != ""`，未改变循环语义。

## 第二轮 · 减少 Go 桥接与动态 JSON 处理

以同一服务 `62294ba` 的两个独立副本对照。基线工具链为 `2fa09fe`，两边都先迁移路由初始化。开发版新增 [typeAs](Go-Migration.md) 和 [json.at、json.size](Standard-Library.md#stdjson)。这些能力尚未随 `0.0.2-beta` 发布。

| 原有代码 | 迁移方式 | 验证边界 |
|---|---|---|
| 14 处 `bridge.Get` 和 9 处 `bridge.IsNull` | 必填数组用 `body["items"] ?? throw ...`，普通字段用 `body[key] ?? nil` 后比较 nil | 前者区分缺键和显式 null，后者按服务原有规则合并处理 |
| 5 处 `AsList` 和 3 处 `AsMap` | `typeAs<List<any>>(raw)`、`typeAs<Map<string, any>>(item)` | 错误类型与空数组共用校验消息时可用 `?? []`，对象错误仍保留行号 |
| Go 测试辅助文件中的路径遍历及五种读取函数 | `try json.at(doc, "data.items.0.id")` 后按需读取类型或容器大小 | 标准库严格区分数字、布尔和字符串。旧测试辅助函数曾接受部分跨类型输入，迁移后的断言更严格 |

迁移补丁涉及 9 个文件，新增 53 行、删除 195 行，其中删除 112 行 Go。保留对 SQL 数值、数字字符串和 0/1 布尔的业务转换，避免改变生产请求规则。

通过服务自己的 HTTP 路由、中间件和请求解码器，使用禁止执行 SQL 的连接器对比以下请求。14 次均返回 HTTP 422，迁移前后响应正文逐字相同。

| POST 路径 | 用例数 | 输入问题 |
|---|---:|---|
| `/api/orders` | 9 | items 缺失、null、对象、空数组、非对象元素、数量为零、重复商品、用户为 null、字符串用户 ID 配合小数数量 |
| `/api/products/batch/price` | 2 | null 元素、负价格 |
| `/api/products/batch/status` | 1 | active 为 null |
| `/api/users/batch/status` | 1 | 用户 ID 为零 |
| `/api/inventory-logs/batch` | 1 | items 是字符串 |

另用固定响应验证嵌套整数、字符串、布尔和数组长度。对全新副本应用补丁后，包含原有 8 个集成测试的静态检查、6 个非数据库单测、离线 vendor 和无缓存构建通过。未运行会重建数据库的集成测试，成功写入路径和真实 MySQL 返回值仍需在独立数据库复测。
