# Gofa 0.0.9-beta 发行说明

- 发布日期：2026-12-30
- 版本线：`0.0.x-beta`（公开 Beta 预览）
- 上一版本：[0.0.8-beta](https://github.com/qiudaozhang/gofa/blob/v0.0.8-beta/docs/Beta-0.0.8.md)
- 许可证：MIT

## 摘要

本版加入结构体通用运算符重载和 `std/decimal` 任意精度小数，并把 `std/money` 迁移到同一套运算符机制。相对 `0.0.8-beta` 无源码不兼容变更。

## 新特性

### 通用运算符重载

结构体和 `impl` 方法块可以声明 `operator+` 等运算符方法：

```gofa
struct Vec {
    x: int
    y: int

    pub fn operator+(other: Vec) -> Vec => Vec { x: self.x + other.x, y: self.y + other.y }
    pub fn operator*(scale: int) -> Vec => Vec { x: self.x * scale, y: self.y * scale }
    pub fn operator-() -> Vec => Vec { x: -self.x, y: -self.y }
}
```

- 支持二元 `+ - * / % == != < <= > >=` 和一元 `-`、`!`；一元与二元 `operator-` 可同时存在。
- 先查找左操作数的运算符，没有时再查找右操作数，因此可写 `3 * vec`。
- 支持跨包 `pub` 运算符、`throws` 运算符和 `(a / b) catch err { ... }` 错误恢复；二元运算保持从左到右求值。
- 比较运算和一元 `!` 必须返回 `bool`。
- 运算符方法须显式返回类型，不能是 `mut`、泛型、泛型结构体方法、带默认参数或 `mut` 参数；暂不支持 `&&`、`||`、`??`、赋值和下标重载。
- 新增运算符声明、返回类型、参数和跨包可见性诊断。

### 任意精度 Decimal

新增 `std/decimal`，以任意精度整数系数和十进制小数位表示有限小数，不经过二进制浮点，也不受 i64/f64 范围限制。

```gofa
import std "decimal"

fn main() throws {
    let price = decimal.parse("19.90")
    let total = price * decimal.parse("3")
    println(total.toString())                                      // 59.7
    println((decimal.parse("1") / decimal.parse("3")).toString())  // 0.3333333333333333333333333333
    println(decimal.parse("1.005").toFixed(2, decimal.Rounding.HalfUp))
}
```

- 支持 `+`、`-`、`*` 精确计算，`/` 默认保留 28 位小数并按 `HalfEven` 舍入；`divRound` 可指定小数位和舍入模式。
- 支持 `HalfEven`、`HalfUp`、`Down`、`Up`、`Floor`、`Ceiling` 六种舍入模式。
- 提供 `parse`、`fromInt`、`zero`、`one`、`toString`、`toFixed`、`toInt`、`scale`、`compare`、`abs`、`negate`、`round` 和 `divRound`。
- `parse` 接受正负号、小数和指数形式，规范化省略小数尾零；拒绝空串、非法数字、NaN/Infinity、除零和超限精度（最多 1,000,000 位数字或小数位）。
- 新增 `internal/compiler/decimal_test.go` 与 `internal/compiler/operator_overload_test.go`，覆盖运行时、跨包、项目导入、舍入、除零和诊断。

## 改进

- `std/money` 改为通过通用 `operator+`、`operator-`、`operator*` 和比较运算实现，保留原有 `plus`/`minus`/`times` 方法及金额行为。
- `int` 与 `i64` 的混合算术和比较规则保持不变；运算符参数也支持整数提升。
- 文档同步更新 `docs/Language-Reference.md`、`docs/Standard-Library.md`、`docs/Tutorial.md`、`docs/Go-Migration.md`、`docs/Beta-Candidate.md` 和 `README.md`。

## 修复

- 无独立修复项。

## 不兼容变更与迁移

- 相对 `0.0.8-beta` 无源码不兼容变更，可直接替换工具链与 VSIX 后运行 `gofa check --tests ./...` 和 `gofa test ./...`。
- 运算符重载与 `std/decimal` 均为新增能力；已有数值、字符串和 `std/money` 写法保持可用。
- 依赖 `std/money` 运算符报错文本的脚本可能需要更新：非金额操作数现在通过通用运算符诊断报告，例如 `cannot use int as money.Money in +`；未在 `throws` 函数中处理金额乘法时报告 `gofa.unhandled-error`。

## 升级步骤

1. 从本 Release 下载对应平台的工具链压缩包和 `SHA256SUMS`，校验通过后解压。
2. 替换现有 `gofa` 二进制，并安装随包 VSIX。
3. 运行 `gofa version --json` 确认为 `0.0.9-beta`。
4. 在项目根目录运行：

   ```sh
   gofa check --tests ./...
   gofa test ./...
   ```

## 运行环境

- 运行 `gofa` 及编译生成的 Go 需要 **Go 1.23+**。
- SQLite 工单示例需要 **Go 1.26+**。
- 支持平台：Linux amd64/arm64、macOS amd64/arm64、Windows amd64。
- VS Code Marketplace 发布暂缓；压缩包内附 `extension/gofa-language-0.0.9-beta.vsix` 供手动安装。

## 下载与校验

- 下载地址：[GitHub Releases](https://github.com/qiudaozhang/gofa/releases/tag/v0.0.9-beta)
- 完整步骤：[下载与安装 Gofa Beta 预览](https://github.com/qiudaozhang/gofa/blob/main/docs/Install.md)
- 安装包命名：`gofa-toolchain-0.0.9-beta-<os>-<arch>.zip`
- 每个平台压缩包附逐文件 `SHA256SUMS`，Release 另附所有压缩包合并的 `SHA256SUMS`。

## 反馈

请使用仓库的 [Beta feedback 模板](https://github.com/qiudaozhang/gofa/issues/new?template=beta-feedback.yml)，并附上：

- `gofa version --json` 输出（至少 `compiler` 与目标平台）；
- 操作系统、架构与 `go version`；
- 最小 `.gofa` 复现或相关文档章节；
- 期望行为与实际输出。
