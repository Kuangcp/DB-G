# 编辑器格式化 P6：排版层设计（M7 第三阶段）

日期：2026-12-04
状态：已实现（见 §9 落地核对）
前置：
- `2026-12-04-editor-format-lexical-contract-design.md`（词法契约层，已实现）
- `2026-12-04-editor-format-structure-layer-design.md`（结构层，已实现）
关联：`Roadmap.md` P6、`Guide.md` §3 编辑器

## 1. 目标

结构层让断行由「语句类型」决定，但：

- 子查询/CTE 体仍然整段不换行，复杂 CTE 依旧不可读。
- `a=1`、`a>=1` 保持原样，与已定的 `a = 1` 风格不符。

本层做两件事：**括号组分类 + 嵌套缩进**、**比较运算符空格**。

## 2. 范围与已定风格

沿用已确认的三条排版决策：

1. `SELECT` 列表默认单行，只在子句处断行。
2. 比较运算符统一补空格；复合运算符原样。
3. 缩进固定 2 空格。

本层新增（属于完成格式化的必要细节）：

- 逗号统一为「前无空格、后一个空格」（列定义换行处除外）。
- 子查询关闭括号与打开它的行首对齐。

不做：

- `CASE` / `AND OR` 的换行与对齐。
- `JOIN` 条件链的 `AND` 缩进。
- 列对齐、关键字右对齐、宽度自适应。
- `MERGE` 子句、触发器 `BEGIN…END` 体内的特殊排版。

## 3. 括号组分类

扫描到 `(` 时按父帧状态决定类型；`(` 后第一个**有效词**可能升级为子查询：

| 类型 | 判定 | 排版 |
|---|---|---|
| `subquery` | 组内首词是 `SELECT` / `WITH` / `VALUES` | 组内按查询子句断行；缩进 +2；`(` 后换行、`)` 另起一行 |
| `columnList` | 根帧、`CREATE … TABLE`、未见 `AS`（既有判定） | 列定义每行一条，缩进 +2，`)` 顶格 |
| `inline` | 其余：`IN (1,2)`、函数实参、`OVER (…)`、`ON CONFLICT (…)`、`VALUES (…)`、表达式分组 | 内容保持单行，只做运算符/逗号空格 |

- `columnList` 不参与「首词升级」；`inline` 组若首词是 `SELECT`，升级为 `subquery`。
- `IN (SELECT …)` 因此升级为子查询。
- 注释不算首词：`( /* c */ SELECT …)` 仍升级。

## 4. 缩进与换行

帧栈：`root`（一条语句）→ `subquery` / `columnList` / `inline`，每层记录缩进。

- 子查询帧：`indent = 父 indent + 2`；遇到首个查询词时在 `(` 后换行，
  后续子句断行缩进到 `indent`；`)` 另起一行，回到父 `indent`。
- 列定义帧：`indent = 父 indent + 2`；`)` 回到父 `indent`。
- 内联帧：不改变缩进、不触发子句断行。
- 输入里的换行：行首缩进按当前帧缩进补齐（不再原样保留旧缩进）。

示例：

```sql
SELECT *
FROM (
  SELECT a
  FROM b
  WHERE a > 1
) d
WHERE d.a > 2
```

CTE 列表：`WITH` 根帧里，CTE 体（`AS (` 打开的 subquery）关闭后若根帧出现 `,`，
逗号后换行，形成

```sql
WITH a AS (
  SELECT 1
), b AS (
  SELECT 2
)
SELECT *
FROM a
```

## 5. 运算符空格

在扫描时把**相邻**的操作符字符合并成一个运算符串再决定空格，保留 `a->>b` 这类写法：

| 运算符 | 处理 |
|---|---|
| `=` `<>` `!=` `<=` `>=` `<` `>` `<=>` | 两侧各一个空格（行首/行首缩进处不加前导空格） |
| `::` `->` `->>` `=>` `:=` `\|\|` `@>` `#>` `?\|` `?&` `~*` `!~` … | 原样，不额外加空格 |
| `+ - * / %` 等算术/一元/乘号 | 原样，不额外加空格（`count(*)`、`SELECT *` 不受影响） |

相邻判定只看操作符字符之间有没有空白；空格 token 一到就先冲刷操作符缓冲。
未知/组合运算符一律不动，符合保守原则。

逗号：`a , b` → `a, b`；换行处（列定义、CTE 列表）逗号留在行尾。

## 6. 状态与实现

`sqlFormatter` 从「一组语句级字段」改为**帧栈**：

```go
type frameKind uint8 // root / subquery / inline / columnList

type fmtFrame struct {
    kind        frameKind
    pending     bool   // inline 帧未见首词，可能升级为 subquery
    indent      int
    head        string // root/subquery 的语句头
    createTable bool
    ctas        bool
    inFrom      bool
    afterJoin   bool
    broke       bool   // 本帧内部断过行（subquery 关闭时用）
}
```

操作符：`opBuf []byte` 缓冲相邻操作符，任意其它 token 先 `flushOps()`。

行首缩进：`lineIndent` 由 `newlineAt(indent)` 设置；子句断行用当前帧 `indent`，
关闭括号用父帧 `indent`。

`;` 重置根帧；其余结构层规则原样保留。

## 7. 契约与测试

- 词法契约与结构契约不变：只改空白，token 流逐字节等价、幂等、看不懂返回原文。
- 新增 golden：
  - 子查询/派生表/CTE/`EXISTS`/`IN (SELECT …)` 缩进；`IN (1, 2, 3)` 保持单行。
  - 运算符矩阵：`a=1`、`a>=1`、`a<>1`、`a!=1`、`a<=>b`、`x::int`、`a->'k'`、
    `a->>'k'`、`a||b`、`a @> b`、`f(a => 1)`、`a:=-1`。
  - 逗号规范化与列定义/CTE 行尾逗号。
  - 嵌套子查询缩进累积、`((SELECT …))` 不崩溃且幂等。
- 既有结构层 golden 全面更新（运算符/逗号空格），行为变化集中且可解释。
- 性能：11 MB 仍在词法层基线 2 倍内（帧栈与操作符缓冲的分配需预分配）。
- `make ci` / `make test`。

## 8. 文档同步

`Guide.md` §3 补「子查询/CTE 缩进、比较运算符空格、逗号规范」；
`Roadmap.md` P6 排版层标完成；§9 落地核对记录实测与偏离。

## 9. 落地核对

- 实现：`app/sqlformat.go` 改为帧栈（`frameRoot` / `frameSubquery` / `frameInline` /
  `frameColumnList`）；内联帧首词 `SELECT/WITH/VALUES` 升级为子查询并发起缩进；
  操作符由 `opBuf` 合并后决定空格；`compareOps` 只覆盖比较运算符；逗号统一 `, `；
  列定义与子查询关闭括号按父帧缩进收尾。
- 与设计的一处偏离：CTE 列表的逗号不换行，输出 `), b AS (`（与设计示例一致，未单独实现
  `cte` 标记——默认逗号空格已经满足要求，故删掉了设计中的 `cte` 字段）。
- 输出变化：
  - 子查询/CTE/`EXISTS`/`IN (SELECT …)` 内子句缩进 2 空格，`)` 与打开行对齐。
  - `a=1` → `a = 1`；`<>` `!=` `<=` `>=` `<` `>` `<=>` 同理。
  - `::` `->` `->>` `=>` `:=` `||` `@>` `?|` 等复合运算符原样。
  - `a,b` → `a, b`；`IN (1,2,3)` → `IN (1, 2, 3)`。
- 性能（11.3 MB）：182–204 ms（结构层 187–212 ms），仍远低于 2× 基线预算。
- 测试：`TestFormatSQLIndentation`、`TestFormatSQLOperatorSpacing`；
  结构/词法契约语料加入排版用例后仍保持 token 流等价与幂等。
