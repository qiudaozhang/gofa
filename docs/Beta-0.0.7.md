# Gofa 0.0.7-beta 发行说明

本版增加命名实参、结构体更新、类型化金额、集合操作、可选值链式处理和测试诊断。上一版为 [0.0.6-beta](https://github.com/qiudaozhang/gofa/blob/v0.0.6-beta/docs/Beta-0.0.6.md)。

## 命名实参与结构体更新

```gofa
svc.changeVehicle(uid: user.uid, orderId: orderId, rawNewFrameNo: frameNo,
    maxTroubleMinutes: 30, now: nowSeconds())
let next = Cfg { host: "new", ..old }
```

有声明的 Gofa 函数和方法支持命名实参。位置实参放在命名实参之前。实参按书写顺序求值，每个形参必须恰好赋值一次。Go API 和函数变量继续使用位置实参。

`..old` 必须在最后，且与目标结构体同型。先按顺序计算显式字段，再复制基值并覆盖这些字段。保留未指定的原字段，列表和 Map 沿用浅复制语义。跨包构造仍受私有字段限制。

## 类型化金额

```gofa
let price = money.fromYuan("19.90")
let fee = money.fromCents(30)
let total = price * 3 + fee
println(total.formatYuan())
```

导入 `std/money` 后可使用 `money.Money`。上例输出 `60.00`。加减要求两端均为金额，乘法右端为非负 int 或 i64。算术溢出和负数量会抛错，运算符只能用于可传播错误的位置。局部恢复可用 `price.times(3) catch err { ... }`。同型金额支持比较。原有按分计算的 API 保持可用。

## 集合与可选值

```gofa
let received = pays.filter(p => p.moneyType == 1).sum(p => p.amountCents)
if let user = lookupUser(uid) && let order = user.activeOrder && order.paid {
    println(order.orderNo)
}
let name = userOpt?.displayName()
```

列表增加 `sum()`、`sum(selector)`、`find`、`any`、`all` 和 `flatMap`。普通数值求和遵循元素类型的算术规则。需要金额溢出保护时请用 Money 加法。

`if let` 链按顺序短路，绑定仅在后续条件和成功分支有效。`?.` 在接收者缺失时跳过方法和参数求值。已有可选结果不会再次包装。支持无返回值的方法语句。暂不支持可变 Gofa 方法、多值结果及配合 raw、defer、go 使用。

## 测试

直接比较的断言失败时显示两侧的值。相等断言将左侧标为 got，右侧标为 want。保留原表达式、文件和行列。复合布尔条件仍显示整个表达式。

```sh
gofa test -cover ./...
gofa test -race -cover ./...
```

覆盖率来自 Go 工具链，按生成的 Go 包统计语句覆盖率，包含编译器生成的辅助逻辑。它不能直接换算为 Gofa 源码行覆盖率。

## 迁移

已有位置调用和 i64 金额接口可继续使用。采用命名调用后，修改参数名会影响调用方。建议在金额边界显式使用 `fromCents` 和 `toCents`，按模块逐步迁移。完整的模式嵌套、通用运算符重载和任意精度 Decimal 仍未提供。

## 租赁项目验证

macOS arm64 本地验证覆盖原项目和迁移副本。两套代码均通过 `gofa check --tests ./...`，普通、竞态及覆盖率模式各通过 19 个测试。迁移副本用 Money 计算按月、周、天收取的费用，并将 9 处已有业务码的断言改为按码匹配。未分配业务码的错误保留原断言。
