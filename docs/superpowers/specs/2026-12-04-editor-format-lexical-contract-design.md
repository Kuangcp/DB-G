# 编辑器格式化 P6：词法契约层设计（M7 第一阶段）

日期：2026-12-04
状态：设计稿 + 第一阶段已实现（本文 §8 记录落地核对项）
关联：`Roadmap.md` P6「编辑器格式化质量」、`Guide.md` §3 编辑器、`Guide.md` §16 已知限制

## 1. 背景与定位

P6 的现状是**词法级保守格式化**（`app/sqlformat.go`）：关键字大写、顶层子句前换行、
`CREATE TABLE` 列定义拆行、字符串/注释原样、括号不平衡返回原文。
UI 入口是 `Ctrl+Shift+F`（`ui/root.go` `formatActive`）与 DDL 查看弹窗（`ui/objecttree.go` `setDDL`）。

P6 承诺的是「能放心格式化复杂 CTE/子查询」。分四层推进，本文件只定义并落地**第一层**：

1. **词法契约层（本文）**：词法器能正确识别各方言的字面量/注释；格式化只重排空白与大小写，
   保证 token 流等价、字面量逐字节不变、看不懂就原样返回。
2. 结构层（后续设计）：括号组分类（子查询 / `IN` 列表 / 函数实参 / 列定义 / `ON CONFLICT` 清单）
   + 子句上下文（`ON` 只在 JOIN / `ON CONFLICT` 断行）。
3. 排版层（后续设计）：嵌套缩进、JOIN 链、`CASE`/窗口函数、`AND/OR` 换行。
4. UI 与性能收尾：光标位置映射、选区边界、性能预算与文档。

### 1.1 已确认的排版决策（给后续两层，本阶段不改布局）

- `SELECT` 列表默认保持单行，只在子句处断行。
- 运算符统一补空格（`a = 1`），复合运算符（`::`、`->`、`->>`、`||`、`@>`、`#>` 等）原样不动；
  不能确定的运算符一律不动。
- 缩进固定 2 空格，不新增设置项。

## 2. 实测出的词法缺口

同一函数喂真实 SQL 得到的问题，按「词法 vs 结构」归类：

| 输入 | 当前输出 | 根因 | 归属 |
|---|---|---|---|
| PG `AS $$ select 1 from t $$` | `$$` 内正文被大写并插入换行 | 不认 dollar-quoted 字符串 | 词法 |
| MySQL `# comment` 行 | 注释里的词参与排版，`;` 不跳过的风险 | 不认 `#` 注释 | 词法 |
| ClickHouse `#!` / `//` / 嵌套 `/* /* */ */` | 同上 / 提前结束注释 | 方言注释未实现 | 词法 |
| MySQL `'it\'s'` | 靠「结构可疑」整体兜底 | 不认反斜杠转义 | 词法 |
| `1e3` / `0x1f` / `0b1010` / `1_000` | 拆成数字+标识符 | 数字字面量规则过窄 | 词法 |
| `over (partition by a …)` | `partition BY` 大小写不一致 | 关键字表缺 `PARTITION` 等 | 词法（大小写） |
| CTE/子查询整段不换行 | 无可读缩进 | 只有顶层子句断行 | 结构/排版 |
| `ON CONFLICT … DO UPDATE SET` | `ON` 按 JOIN 断行、`DO`/`UPDATE` 拆开 | 无子句上下文 | 结构 |
| 未闭合字符串/注释 | 有时整篇被改写 | 没有「结构完整」信号 | 词法 |

## 3. 契约（写成测试，不是口号）

对一个输入 `x`、方言 `k`，令 `y = FormatSQL(k, x)`：

1. **token 流等价**：`LexComplete(k, x)` 与 `LexComplete(k, y)` 去掉 `LexSpace` 后，
   长度相同、`Kind` 相同，且
   - `LexWord`：`y` 的词与 `x` 的词大小写不敏感相等，且只可能是原词或全大写；
   - `LexString` / `LexComment` / `LexNumber` / `LexPunct`：`Text` **逐字节相等**。
2. **幂等**：`FormatSQL(k, y) == y`。
3. **兜底**：引号/参数引号/dollar 引号/块注释未闭合、括号不平衡、`Scan` 报告结构不完整
   或出现未分类括号 → 返回原文（不做部分格式化）。
4. **不跨方言下结论**：格式化结果依赖连接类型（词法），但不依赖连接的数据库/账号。

## 4. 词法层设计

### 4.1 Token 模型（不新增 Kind）

`sql.LexToken{Kind, Text, Start, End}` 保持不变，新增的只是**方言识别**：
heredoc、反斜杠转义、`#`/`//` 注释、嵌套块注释都归入现有的 `LexString` / `LexComment`。
理由：格式化层对它们的处理完全相同（原文照抄），新增 Kind 只会让 `LexCode`/`HasCode`/
`Tokenize` 的既有分支变多；哪类字面量由 `Text` 首字节与方言上下文即可判断。

### 4.2 方言矩阵

| 能力 | postgres | mysql | clickhouse | sqlite / rqlite | 通用（kind=\"\"） |
|---|---|---|---|---|---|
| `$tag$…$tag$` heredoc | ✅ | — | ✅ | — | — |
| 字符串反斜杠转义（`''`/`""`） | —（E'' 见 §4.6） | ✅ | ✅ | — | — |
| 反引号：仅双写转义 | ✅ | ✅ | ✅ | ✅ | ✅ |
| `#` 行注释 | — | ✅ 任意 `#` | ✅ `# ` / `#!` | — | — |
| `//` 行注释 | — | — | ✅ | — | — |
| `/* */` 可嵌套 | — | — | ✅ | — | — |
| `--` 行注释 | ✅ | ✅（近似，见 §4.6） | ✅ | ✅ | ✅ |
| 数字字面量（十六进制/二进制/指数/下划线分隔） | ✅ | ✅ | ✅ | ✅ | ✅ |

`rqlite` 经 `NormalizeKind` 归一到 `sqlite`。

### 4.3 API

```go
// sql/lex.go
type lexFlags struct { heredoc, backslash, hash, hashDelim, slashSlash, nestedComment bool }

// Scan 按方言逐 token 回调 fn；fn 返回 false 可提前结束。
// 返回 false 表示存在未闭合的字符串/引用/注释（调用方应保守放弃处理）。
func Scan(kind, s string, fn func(LexToken) bool) bool

// LexComplete 与 Scan 同源，收集切片并报告是否完整。
func LexComplete(kind, s string) ([]LexToken, bool)

// Lex 保持旧语义 = 通用 SQL。
func Lex(s string) []LexToken
```

- 格式化走 `Scan`（不分配 token 切片，11 MB 文档仍是单次线性扫描）。
- `SkipQuoted` 不再对外；内部 `scanQuoted(s, i, quote, backslash)` 同时供 `scope.go` 复用。
- `Lex`/`LexCode`/`HasCode`/`Tokenize` 的调用方（`SplitStatements`、`guard`、`scope`）行为不变。

### 4.4 完整性与兜底

- `scanQuoted` 到 EOF 未闭合 → `closed=false`；块注释未闭合、heredoc 未闭合同理。
- 调用方拿到 `false` 一律返回原文，不做「尽力格式化」。
- 括号不平衡仍由格式化状态机判定（`depth<0` 或结束时 `depth!=0` → 原文）。

### 4.5 数字字面量

`0x…` / `0b…` / `digits[_] [. digits[_]] [eE[+-]digits[_]]`。
不处理 ClickHouse 的 `1x` / `2nd_col`（数字开头的标识符）——它们会被切成数字+词，
但格式化只大写关键字，不影响输出，见 §4.6。

### 4.6 明确不处理（本阶段）

- PG `E'…'` 反斜杠转义字符串：`scanQuoted` 不认，通常会因「引号未闭合」走原文兜底，安全但不变美。
- MySQL `--` 后必须空白的严格规则：统一按 `--` 注释处理（文本原样保留，不改变 SQL 语义）。
- MSSQL `[ident]`、MySQL `/*! … */` 特殊语义：前者按普通标点/词，后者按普通块注释。
- 数字开头的标识符（CK `1x`）。
- `SplitStatements` 仍是通用词法（执行切分不感知方言）；MySQL `#` 注释里的 `;` 仍会参与切分，
  属于既有已知限制，不在本阶段扩大范围。

## 5. 格式化层改造

### 5.1 签名

```go
// kind 决定词法方言（heredoc / 反斜杠 / # 注释）；空串按通用 SQL。
// 返回原文表示「结构看不懂」，不返回部分结果。
func FormatSQL(kind, text string) string
```

去掉永不非 nil 的 `error`；调用点：

| 调用点 | kind |
|---|---|
| `ui/root.go` `formatActive` | `a.connKind()` |
| `ui/objecttree.go` `setDDL` | 该对象的连接 `p.Kind`（`setDDL` 增加 kind 参数） |
| `ui/perf_sql_test.go` | `""`（通用基准） |
| `app` 测试 | 按用例方言 |

### 5.2 状态机移植

把 `formatOne` 的字符循环换成 token 回调，**输出布局逐字节保持现状**（现有 golden 不变）：

- `LexSpace`：含 `\n` 时按原来的 `ourBreak` 规则断行；其它空白置 `pendingSpace`
  （`\v`/`\f` 从此也按空白处理，属修正）。
- `LexString` / `LexComment` / `LexNumber`：先补 `pendingSpace` 再原文照抄，永不大小写/换行。
- `LexWord`：深度 0 且是子句起点 → 先断行；关键字全大写，其余原文。
- `LexPunct`：`(`/`)`/`,`/`;` 走现有 `colDepth`/`stmtWords` 分支，其它单字符原文。

### 5.3 关键字大小写：单一超集，不按方言

原提案是「大小写改用 `sql.DialectTerms`」。改为**一份与连接无关的关键字表**，原因：

- 同一段 SQL 在不同数据源里格式化结果应一致，否则复制粘贴会反复变脸。
- `DialectTermMap` 含类型/函数（ClickHouse 的 `LowCardinality`/`String` 大小写敏感），
  拿去大写会破坏 DDL。
- 方言关键字里有大量普通标识符（CK `format`/`final`/`sample`/`settings`/`ttl`，MySQL `status`/`comment`），
  大写它们有把列名变成关键字的真实风险。

做法：在现有通用表上补标准 SQL 词（`PARTITION OVER ROWS RANGE PRECEDING FOLLOWING UNBOUNDED
CURRENT ROW NULLS FILTER LATERAL WINDOW MATERIALIZED FETCH NEXT ONLY ILIKE`），
从而修掉 `partition BY`。`Lex` 的方言差异只影响「哪里是字面量/注释」，不影响大小写。

### 5.4 输出缓冲

`strings.Builder` + 每次换行 `String()/Reset()` 的尾部去空格改为 `[]byte` 截断，
避免重复拷贝；最终 `strings.TrimSpace` 保持。

## 6. 测试与验收

- `sql`：方言 token 用例（heredoc、`#`、`//`、嵌套注释、反斜杠、数字字面量、未闭合信号）；
  `Lex` 通用行为不回归。
- `app`：契约性质测试（§3 三条 + 幂等 + 兜底）覆盖五类方言语料；
  现有 golden（基础/CTAS/列定义/字符串注释）保持；新增 `partition by`、heredoc、`#` 注释用例。
- `ui`：`formatActive` 整篇/选区/可撤销、DDL 弹窗格式化与非活动连接的 kind 传递。
- 性能：11 MB 文档（`sql.BuildSQL(100000)`）单次 < 2× 基线（基线约 149 ms），
  由既有 `TestSQLFormatPerf` 记录 p50/p99；本阶段手工测量记入 §8。
- `make ci` / `make test` 通过。

## 7. 本阶段明确不做

- 任何缩进/换行布局变化（CTE、子查询、JOIN、CASE、`AND/OR`）。
- `ON CONFLICT` / `ON DUPLICATE KEY UPDATE` 的子句上下文。
- 运算符空格。
- 光标位置映射与选区边界修正（`formatActive` 仍整段 Replace）。
- `SplitStatements` 的方言化。

## 8. 落地核对

- 已实现：
  - `sql/lex.go`：`Scan` / `LexComplete` / `quotedEnd` / `heredocEnd` / `blockCommentEnd` /
    `scanNumber`；`Lex`/`LexCode`/`HasCode` 行为保持不变（通用 SQL）。
  - `app/sqlformat.go`：`FormatSQL(kind, text string) string`，token 驱动状态机；
    `[]byte` 缓冲替换 Builder + 尾部去空格；关键字表补窗口/CTE 标准词。
  - `ui/root.go` `formatActive` 传 `a.connKind()`；`ui/objecttree.go` `setDDL` 增加 kind
    参数，由 `loadObjectDDL` 的 `p.Kind` 传入。
- 性能（开发机，`sql.BuildSQL(100000)` ≈ 11.3 MB）：格式化单次 172–197 ms，
  基线 149 ms；约 1.3× 基线，在 2× 预算内。通用/MySQL/PG/CK 差异 < 15%。
- 契约测试：`app/sqlformat_test.go` `TestFormatSQLTokenContract`（五类方言语料、
  token 流等价、幂等）、`TestFormatSQLDialectLiterals`、`TestFormatSQLDialectUnclosedReturnsOriginal`；
  `sql/lex_test.go` `TestScanDialectComments` / `TestScanDialectStrings` / `TestScanNumbers`。
- 文档：`Guide.md` §3 与 §16、`Roadmap.md` P6 已同步。
