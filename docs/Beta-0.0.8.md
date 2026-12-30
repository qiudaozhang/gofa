# Gofa 0.0.8-beta 发行说明

- 发布日期：2026-12-30
- 版本线：`0.0.x-beta`（公开 Beta 预览）
- 上一版本：[0.0.7-beta](https://github.com/qiudaozhang/gofa/blob/v0.0.7-beta/docs/Beta-0.0.7.md)
- 许可证：MIT

## 摘要

本版聚焦业务编写体验的三项语言能力：默认参数、可失败集合 Lambda 和嵌套模式。相对 `0.0.7-beta` 保持源码兼容。

## 新特性

### 默认参数

函数和方法参数可声明默认值，默认参数必须位于必填参数之后。默认值在调用时求值，可引用 `self` 和前面的参数。

```gofa
fn changeVehicle(uid: i64, orderId: i64, rawNewFrameNo: string, now: i64, maxTroubleMinutes: int = 30) -> () throws {
    // ...
}

changeVehicle(uid: 1, orderId: 2, rawNewFrameNo: "A1", now: 100)
```

- 支持与命名实参混用：已提供实参按源码顺序求值，缺省默认值随后按参数顺序计算。
- 默认值可跨包传递，可引用 `self` 和前面的参数，支持普通函数、方法、`mut` 方法及可空参数默认值。
- 限制：`mut` 参数不能带默认值；泛型函数/方法、接口方法暂不支持默认参数；默认表达式不能调用可失败函数或使用 `throw`。
- 函数值类型仍按完整参数列表检查。

### 可失败集合 Lambda

`map`、`filter`、`sortedBy`、`sum(fn)`、`find`、`any`、`all`、`flatMap` 的回调现在可以调用 `throws` 函数或使用 `throw`。此时集合调用本身变为可失败调用，需要在 `throws` 函数中或使用 `catch`。

```gofa
fn parseAll(xs: List<string>) -> List<int> throws => xs.map(x => parse(x))

let safe = ["a", "bad", "ccc"].map(x => parse(x) catch err { 0 })
```

- 集合调用失败时直接返回错误，不产生部分结果。
- 回调内部自行 `catch` 则集合调用不抛错。
- 普通函数值 Lambda 仍保持不可抛错语义。

### 嵌套模式

`match` 支持将可选值、结构体字段和枚举载荷组合在同一个模式中，并支持嵌套绑定与守卫。

```gofa
match resp {
    Some(WxErr { errcode: 40001 }) => refresh = true,
    Some(WxErr { errcode }) if errcode != 0 => throw errors.coded(5001, "微信错误"),
    Some(WxErr { msg }) => println(msg),
    nil => {},
}
```

- 支持 `WxErr { errcode: 40001, msg }` 直接匹配结构体和字段简写绑定。
- 支持 `Event.Paid(Some(WxErr { errcode }))` 嵌套枚举载荷。
- 字段模式可继续嵌套 `nil`、`Some(...)`、枚举、字面量、`|` 备选或绑定。
- 新增重复字段、未知字段、私有字段、类型不匹配和穷尽性诊断。
- 当前不支持 List/Map 字面量模式与带代码块的 Lambda。

## 改进

- 文档同步更新默认参数、可失败集合 Lambda、嵌套模式的能力与限制，覆盖 `docs/Language-Reference.md`、`docs/Tutorial.md`、`docs/Beta-Candidate.md` 和 `docs/Go-Migration.md`。
- 新增 `internal/compiler/beta8_test.go` 与 `internal/compiler/nested_pattern_test.go`，覆盖运行时、跨包和诊断路径。

## 修复

- 无独立修复项。

## 不兼容变更与迁移

- 相对 `0.0.7-beta` 无源码不兼容变更，可直接替换工具链与 VSIX 后运行 `gofa check --tests ./...` 和 `gofa test ./...`。
- 默认参数与嵌套模式为新增语法；已有位置调用、命名调用、简单 `match` 模式保持兼容。

## 升级步骤

1. 从本 Release 下载对应平台的工具链压缩包和 `SHA256SUMS`，校验通过后解压。
2. 替换现有 `gofa` 二进制，并安装随包 VSIX。
3. 运行 `gofa version --json` 确认为 `0.0.8-beta`。
4. 在项目根目录运行：

   ```sh
   gofa check --tests ./...
   gofa test ./...
   ```

## 运行环境

- 运行 `gofa` 及编译生成的 Go 需要 **Go 1.23+**。
- SQLite 工单示例需要 **Go 1.26+**。
- 支持平台：Linux amd64/arm64、macOS amd64/arm64、Windows amd64。
- VS Code Marketplace 发布暂缓；压缩包内附 `extension/gofa-language-0.0.8-beta.vsix` 供手动安装。

## 下载与校验

- 下载地址：[GitHub Releases](https://github.com/qiudaozhang/gofa/releases/tag/v0.0.8-beta)
- 完整步骤：[下载与安装 Gofa Beta 预览](https://github.com/qiudaozhang/gofa/blob/main/docs/Install.md)
- 安装包命名：`gofa-toolchain-0.0.8-beta-<os>-<arch>.zip`
- 每个平台压缩包附逐文件 `SHA256SUMS`，Release 另附所有压缩包合并的 `SHA256SUMS`。

## 反馈

请使用仓库的 [Beta feedback 模板](https://github.com/qiudaozhang/gofa/issues/new?template=beta-feedback.yml)，并附上：

- `gofa version --json` 输出（至少 `compiler` 与目标平台）；
- 操作系统、架构与 `go version`；
- 最小 `.gofa` 复现或相关文档章节；
- 期望行为与实际输出。
