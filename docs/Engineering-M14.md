# M14 用业务程序决定类型和错误模型

[路线图](Roadmap.md) · [架构](Architecture.md) · [上一阶段](Engineering-M13.md)

## 范围与输入

以“提交订单”作为共同输入，固定字段与调用层：

- `examples/orders/domain/domain.gofa`：订单、收据、结果枚举、库存接口、仓储接口与价格/限购规则；
- `examples/orders/service/service.gofa`：服务层校验、库存预留、收据生成与持久化；
- `examples/orders/handler.gofa`：HTTP 风格的响应映射；
- `examples/orders/fake`：带故障注入和幂等预留语义的 Go 假实现；
- `examples/orders/handler_test.gofa`：成功、库存不足、过期、数据库故障、重试幂等和限购分支的测试。

订单字段固定为 `id`、`sku`、`quantity`、`expiresOn`、`customer`；库存接口为 `reserve(orderId, sku, quantity) -> bool throws` 与 `available(sku) -> int`；调用链为入口处理函数 → 服务层 → 库存接口/仓储接口。

## 已实现方案 A · 业务结果枚举

```gofa
pub enum SubmitOutcome {
    Accepted(receipt: Receipt)
    OutOfStock(sku: string, available: int)
    Expired(orderId: string)
    OverLimit(customer: string, limit: int)
}

pub fn submit(order: Order, today: int, inventory: Inventory, repo: Repository) -> SubmitOutcome throws
```

- 成功、库存不足、过期、限购是业务结果，由枚举载荷携带；调用方用 `match` 穷尽处理。
- 数据库故障保留 Go `error`，沿现有 `throws`/`try` 传播，不在业务枚举中伪装成成功值；测试通过 `errors.Is(err, fake.ErrDatabase)` 确认底层错误仍可识别。
- 库存预留按订单 ID 幂等：数据库保存失败后重试不会重复扣减库存（测试断言预留 3 件后库存从 10 变为 7，重试后仍为 7）。
- 新增限购分支需要修改四处：枚举新增 `OverLimit`、服务层新增校验与结果构造、处理函数新增映射分支、测试新增路径。临时移除处理函数的 `OverLimit` 分支时，`gofa check` 在 `handler.gofa:11:12` 报 `error: non-exhaustive match: missing domain.SubmitOutcome.OverLimit`（LSP 标识 `gofa.non-exhaustive-match`）；这验证了缺失业务分支能被现有穷尽检查发现。
- 统计：处理函数 `match` 嵌套深度为 1；服务层用两个顺序校验和两次 `try` 传播；接口、服务与处理函数共 4 处显式 `throws` 标注。生成 Go 边界保持普通公开函数与 `(结果, error)` 返回，业务枚举不引入新的运行时包装。

## 方案 B · 带类型的错误评估

方案 B（`throws SubmitError`、错误集合组合和按错误分支匹配）尚未实现语法。按设计评估：

- 成功路径可直接得到 `Receipt`，无需外层 `match`；
- 需要新增类型化错误声明、错误集合/联合匹配、错误传播与转换、跨包错误类型和 Go 边界转换规则，现有 `throws` 布尔标记无法表达；
- 泛型回调、跨包传播和 Go 边界转换增加了实现与兼容成本，且当前语言已有 `throws` + 业务枚举可以保持基础设施错误与业务结果的边界。

因此本阶段选择方案 A 作为预览错误模型；方案 B 保留为后续提案，不在预览中引入新的错误语法或固定标准库公开错误类型。若真实业务程序显示 `match` 嵌套或显式结果分支成本明显高于类型化错误的收益，再以同一订单输入重开 M14 评估。

## 验证

- `cd examples/orders && ../../bin/gofa check ./...`
- `cd examples/orders && ../../bin/gofa check --tests ./...`
- `cd examples/orders && ../../bin/gofa test -race ./...`
- `cd examples/orders && ../../bin/gofa fmt --check ./...`

以上均已通过；完整回归还覆盖根模块测试、其他示例与 VS Code bridge。
