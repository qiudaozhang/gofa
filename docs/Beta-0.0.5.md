# Gofa 0.0.5-beta 发行说明

本版聚焦 Go 互操作、业务 JSON 解码和错误测试。上一版为 [0.0.4-beta](https://github.com/qiudaozhang/gofa/blob/v0.0.4-beta/docs/Beta-0.0.4.md)。

## Go 互操作

- 跨包方法值可以直接传给 Go 回调。例如 `http.HandleFunc("/", app.serve)`。编译器在绑定时只求值一次接收者，并在调用时转换各包的可选参数和返回值。
- 以下调用在正常返回时直接推断为非可选值。编译器按 Go 包路径和接收者识别，支持导入别名。

| Go 包 | 适用调用 |
| --- | --- |
| strings | Split、SplitAfter |
| io | ReadAll |
| database/sql | Open，以及 DB、Conn、Tx、Stmt 的 QueryRow、Query 和相应 Context 方法 |
| net/http | Get、Post、PostForm，以及 Client 的同名方法和 Do |
| net/http/httptest | NewRequest、NewRecorder |
| github.com/redis/go-redis/v9 | cmdable 的 Get、Set、SetNX、Del、Keys、TTL、Ping |

`raw` 保留末次调用的全部结果。中间调用符合非空契约时可以直接串联。不可变局部变量在 `if err != nil` 的真分支或 `if err == nil` 的 else 分支中可直接用于 `throw`。可变变量仍需显式解包。

```gofa
let (value, err) = raw client.Get(ctx, key).Result()
if err != nil {
    throw err
}
```

## JSON

新增 `json.unmarshalStrict(text, mut target)`。对公开字段按名称精确匹配。必填字段缺失、非可选字段为 null、未知或重复字段、类型不匹配都会返回错误。先解码到新值，全部成功后再替换目标。可选字段支持 `@json`，缺键与 null 在严格模式下均得到 nil。需要区分两种输入时用 `json.parseObject` 和 `json.lookup`。详见[标准库](https://github.com/qiudaozhang/gofa/blob/v0.0.5-beta/docs/Standard-Library.md)。

## 异常测试

```gofa
expectThrow svc.startOrder(uid, frameNo, now) catch err {
    assert "${err}" == "车辆已被占用"
}
```

`expectThrow` 仅用于测试。调用意外成功时测试失败。只需检查是否失败时可省略整个 catch 块。普通调用语句的 catch 也可以只处理错误。赋值表达式中的 catch 仍须提供结果或退出，断言成功后会继续执行。

## 迁移

- 直接写在上述 Go 调用上的 `??`、`if let`、nil 比较、显式可选类型和 catch 仍保留可选语义。若先用 `let` 推断变量、再单独解包，请移除后续解包或显式声明 `T?`。Go 字段、未列出的 API 和通过函数变量调用的返回值仍按原规则处理。
- 原有 `json.unmarshal` 保持宽松解码。含公开可选字段的结构体现在会将字段编码为实际值或 null。未标注的公开字段依旧使用 Go 导出名。
- 旧的 catch 占位值可以保留。需要验证失败路径时建议使用 `expectThrow`，防止调用成功时跳过断言。

## 本地验证

在 macOS arm64 上，租赁订单试点的原始代码和迁移副本都通过了 `gofa check --tests ./...`、`gofa test ./...` 和 `gofa test -race ./...`。每轮运行 19 个测试，覆盖 HTTP、计费、订单生命周期以及本机 MySQL 和 Redis。

迁移副本直接注册跨包方法值，用链式 raw 调用读取 Redis，按错误内容断言下单失败，并在 API 测试中严格解码响应。按含 `?? throw` 的源码行统计，迁移前为 54 行，迁移后为 15 行。这个数字只反映该项目的迁移结果。
