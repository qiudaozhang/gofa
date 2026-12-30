# Gofa 0.0.6-beta 发行说明

本版改进 Go 可空值处理、字符串模板、业务错误、SQL 查询和整数运算。上一版为 [0.0.5-beta](https://github.com/qiudaozhang/gofa/blob/v0.0.5-beta/docs/Beta-0.0.5.md)。

## Go 非空契约与显式解包

在上一版的直接调用契约基础上，以下调用成功后默认得到非可选值。

| Go 包 | 新增调用 |
| --- | --- |
| database/sql | DB、Conn、Tx、Stmt 的 Exec、ExecContext |
| context | Background、TODO |
| net/http/httptest | NewServer、NewTLSServer、ResponseRecorder.Header |
| github.com/redis/go-redis/v9 | ParseURL、NewClient |
| fmt | 在值上下文中使用的 Errorf |

Go 字段仍按实际可空类型读取。在允许传播错误的位置，后缀 `!` 取出可选值。缺失时返回带行号的错误。需要自定义错误时继续使用 `?? throw`。普通函数用 `if let` 或提供默认值。

```gofa
let path = r.URL!.Path
let body = resp.Body!
```

## 多行插值字符串

三引号字符串允许直接书写双引号和换行，支持 `${...}`。首个字符为换行时，移除首行、独占一行的结束分隔符前的换行，以及非空行共有的缩进。保留相对缩进。普通反斜杠按原文保留。插值仅做文本转换，JSON 字符串请使用 `json.marshal`，SQL 参数请用占位符。

```gofa
let payload = """
    {"code":${json.marshal(code)}}
    """
```

## 类型化业务错误

`std/errors` 提供 `BusinessError`、`coded`、`wrapCode`、`asBusiness`、`code` 和 `hasCode`。业务码由应用定义。用 `asBusiness` 提取可公开的消息，保留原始原因供内部诊断。

```gofa
throw errors.coded(4102, "车辆已被占用")
```

```gofa
expectThrow svc.startOrder(uid, frameNo, now) catch err {
    assert errors.hasCode(err, 4102)
}
```

## SQL 结构体扫描

```gofa
struct UserRow {
    pub uid: i64 @db("id")
    pub phone: string?
}

let users = sql.queryAs<UserRow>(ctx, db, """
    SELECT id, phone FROM users
    WHERE id = ?
    """, [uid])
```

`std/sql` 按列名匹配公开字段，支持 `@db("列名")` 和 `@db("-")`。仅可选字段允许 NULL。列名、缺列和驱动类型转换在运行时检查。已有 Rows 可以传给 `scanAs<T>` 或 `scanInto<T>`。后者在读取和关闭均成功后替换目标列表。

## 整数提升

`int` 在需要 `i64` 的普通值上下文中可自动提升，二者混合算术与比较会先提升较窄操作数。反向转换仍须显式书写。两个 `int` 之间的子表达式仍按 `int` 运算。若在 32 位平台需要扩大乘法范围，请在乘法前显式转换。

## 迁移与验证

- 保留原有显式可选类型、直接解包和先绑定再解包的常见写法。依赖推断出的可选返回类型时，请考虑显式标注 `T?`。
- 旧的字符串错误、Map 查询和显式数值转换仍可使用。SQL 映射名与 JSON 映射名独立。
- 本机 macOS arm64 上，租赁订单项目原代码与迁移副本均通过检查、19 个普通测试和 19 个竞态测试，覆盖 HTTP、MySQL 和 Redis。副本的 14 处 `?? throw` 中，6 处由直接调用契约消除，8 处改用受检查的 `!`。
