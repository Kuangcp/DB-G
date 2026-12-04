# 编辑器格式化 P6：结构层设计（M7 第二阶段）

日期：2026-12-04
状态：已实现（见 §7 落地核对）
前置：`2026-12-04-editor-format-lexical-contract-design.md`（词法契约层，已实现）
关联：`Roadmap.md` P6、`Guide.md` §3 编辑器

## 1. 目标

词法层解决「什么是字面量/注释」，但排版仍只看**全局关键字表**，于是：

- `LEFT OUTER JOIN` 被拆成三行；`NATURAL JOIN` 被拆成两行。
- `ON` 一律断行：`ON CONFLICT (a) DO UPDATE SET b=2` 被拆得七零八落，
  `CREATE INDEX i ON t(a)`、`GRANT SELECT ON t` 也断错。
- DDL 与元命令被当成查询：`SHOW CREATE TABLE t` 在 `CREATE` 前换行，`GRANT` 在 `SELECT` 前换行。
- `DELETE FROM t` 断成两行；`INSERT … ON DUPLICATE KEY UPDATE` 在 `UPDATE` 处断行。

本层引入**语句头模型 + 子句集合**：同一个词在不同语句里是否断行，由「这条语句是什么」决定。

## 2. 范围

### 2.1 做

1. 语句头（statement head）：深度 0 的第一个词决定语句类型。
2. 每个头一份子句集合：决定哪些词在它前面断行。
3. JOIN 修饰符归组：`LEFT` / `RIGHT` / `FULL` / `INNER` / `OUTER` / `CROSS` / `NATURAL`
   作为前缀缓冲，只在 `JOIN`（或 `STRAIGHT_JOIN`）处断一次行，并整组输出。
4. `ON` 的上下文：只有「查询语句里紧跟在 JOIN 之后」才断行；DDL、`GRANT`、
   `INSERT … ON CONFLICT/ON DUPLICATE` 里一律行内。
5. 语句类型切换：`INSERT … SELECT`、`CREATE … AS SELECT`、`EXPLAIN <stmt>`
   在遇到目标语句首词时切换头并开始按查询规则断行。
6. `;` 重置全部语句状态。

### 2.2 不做（留给排版层）

- 括号组分类（子查询 / `IN` 列表 / 函数实参 / `ON CONFLICT` 列清单）**推迟到排版层**：
  本层没有任何逻辑消费这个分类，先写等于死代码。`CREATE TABLE` 列定义仍由既有的
  `isColumnList`（`head==CREATE` + 见过 `TABLE` + 未见过 `AS`）判定。
- 嵌套缩进：子句断行仍只发生在括号深度 0。
- `CASE`/窗口函数/`AND OR` 换行、运算符空格、`SELECT` 列表拆分。
- `MERGE` 的子句（`USING`/`WHEN MATCHED`）：按「其它语句」整体保持一行。

## 3. 规则

### 3.1 语句头

| 头 | 来源 | 断行子句 |
|---|---|---|
| `SELECT` / `WITH` | 首词，或 `INSERT … SELECT`、`CREATE … AS SELECT`、`EXPLAIN SELECT` 的目标 | `SELECT FROM WHERE GROUP ORDER HAVING LIMIT OFFSET UNION EXCEPT INTERSECT RETURNING WINDOW QUALIFY`；`ON` 仅在 JOIN 后；`JOIN` 单独处理 |
| `INSERT` | 首词 | `INSERT VALUES SELECT RETURNING ON`（`SET`/`UPDATE`/`WHERE` 行内，服务 `DO UPDATE`） |
| `UPDATE` | 首词 | `UPDATE SET FROM WHERE RETURNING`；`JOIN`/`ON` 同查询 |
| `DELETE` | 首词 | `DELETE WHERE RETURNING USING`（`FROM` 行内） |
| `CREATE` / `ALTER` / `DROP` / `TRUNCATE` / `RENAME` | 首词 | 无；见到深度 0 的 `AS` 后按查询规则处理后续 `SELECT`/`WITH` |
| 其它（`GRANT` `REVOKE` `SHOW` `USE` `SET` `PRAGMA` `CALL` `BEGIN` `COMMIT` `ROLLBACK` `ANALYZE` `VACUUM` `MERGE` …） | 首词 | 无，整条一行（长语句靠后续排版层） |

补充：
- 语句的第一个词永远另起一行（`;` 后的新语句也如此）。
- `UNION` / `EXCEPT` / `INTERSECT` 在头为空时（语句以 `(` 开头）仍然断行。
- `EXPLAIN`/`EXPLAIN ANALYZE` 后面跟 `SELECT INSERT UPDATE DELETE WITH` 时切换成目标头。

### 3.2 JOIN 组

```
FROM a LEFT OUTER JOIN b ON a.id = b.id
→
FROM a
LEFT OUTER JOIN b
ON a.id = b.id
```

- 前缀词只在**深度 0 且已进入 FROM/JOIN 上下文**时进入缓冲；否则按普通词输出
  （`SELECT LEFT(x, 1)` 不受影响）。
- 遇到 `JOIN` / `STRAIGHT_JOIN`：先断行，再整组输出（`LEFT OUTER JOIN`），
  之后 `ON` 断行，`AND`/`OR` 仍行内。
- 缓冲期间遇到任何其它 token（`(`、`)`、`,`、字符串、普通词）先原地冲刷缓冲，
  保证不会把函数名或列名吞掉。

### 3.3 `ON` 的判定

| 上下文 | 行为 |
|---|---|
| `SELECT`/`UPDATE`/`DELETE` 且 `afterJoin` | 断行 |
| `INSERT … ON CONFLICT / ON DUPLICATE` | 断行（`ON` 本身是一段的开始），其后的 `DO UPDATE SET` / `KEY UPDATE` 行内 |
| `CREATE INDEX … ON`、`GRANT … ON`、`ON CONFLICT` 之外的 DDL | 行内 |

### 3.4 状态

```
head        语句类型（大写首词；空 = 语句刚开始）
createTable CREATE 语句里已见过 TABLE（列定义判定）
ctas        CREATE 语句里已见过深度 0 的 AS
inFrom      当前在 FROM/JOIN 的上下文里（决定 LEFT 等是否按 JOIN 前缀缓冲）
afterJoin   刚输出一个 JOIN 组（决定 ON 是否断行）
prefix      待输出的 JOIN 修饰符
```

`;` 处全部重置；`(`/`)` 只改深度。

## 4. 契约

词法层的三条契约（token 流等价、幂等、看不懂就返回原文）**不在本层放宽**，
新增结构用例全部进 `TestFormatSQLTokenContract` 的语料。

## 5. 测试

- 结构 golden：JOIN 修饰符、`NATURAL JOIN`、`DELETE FROM`、`GRANT`、`SHOW`、
  `ON CONFLICT`（含 `WHERE` 谓词）、`ON DUPLICATE KEY UPDATE`、
  `CREATE INDEX … ON`、`INSERT … SELECT`、`EXPLAIN SELECT`、`UPDATE … FROM … JOIN`。
- 既有 golden 全部不变（`TestFormatSQLBasic`、CTAS、列定义、字符串/注释）。
- 幂等与 token 契约：新旧语料一起跑。
- 性能：11 MB 文档仍在词法层基线的 2 倍以内。

## 6. 文档同步

`Guide.md` §3 格式化条目补「按语句类型断行（JOIN 组、ON CONFLICT、DDL/元命令不断行）」；
`Roadmap.md` P6 结构层标记完成。

## 7. 落地核对

- 实现：`app/sqlformat.go` 新增 `head` / `createTable` / `ctas` / `inFrom` / `afterJoin` /
  `joinPrefix` / `stmtStart` 七个状态；`queryClauses` / `insertClauses` / `updateClauses` /
  `deleteClauses` 四张子句表取代全局断行表；`emitJoin` / `flushJoinPrefix` 处理修饰符组；
  `switchHead` 负责 `INSERT … SELECT`、`CREATE … AS SELECT`、`EXPLAIN <stmt>`。
- 与设计的一处偏离：语句以 `(` 开头时（`(SELECT 1) UNION …`）没有语句头，
  `clauseStart` 对空头退回查询子句表，`trackHead` 把首个顶层 `UNION/EXCEPT/INTERSECT`
  归为查询，避免括号语句整段不断行。
- 输出变化（相对词法层）：`DELETE FROM t` 一行；`LEFT OUTER JOIN` / `NATURAL JOIN` 一行；
  `ON CONFLICT … DO UPDATE SET` / `ON DUPLICATE KEY UPDATE …` 一段；
  `GRANT/SHOW/CREATE INDEX` 不再按查询子句拆行；`;` 后新语句另起一行；分号前不留空格。
- 性能：11.3 MB 文档 187–212 ms（词法层 172–197 ms），仍在 2× 基线预算内。
- 测试：`TestFormatSQLJoinGroups`、`TestFormatSQLStatementHeads`、`TestFormatSQLOnConflict`、
  `TestFormatSQLStructureContract`；27 例旧 golden 仅 3 处预期变化。
