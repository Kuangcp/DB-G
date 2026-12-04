# 编辑器格式化 P6：光标与选区映射设计（M7 收尾）

日期：2026-12-04
状态：已实现（见 §8 落地核对）
前置：
- `2026-12-04-editor-format-lexical-contract-design.md`（词法契约层）
- `2026-12-04-editor-format-structure-layer-design.md`（结构层）
- `2026-12-04-editor-format-layout-layer-design.md`（排版层）
关联：`Roadmap.md` P6、`ui/root.go` `formatActive`、`Guide.md` §3

## 1. 问题

`formatActive` 现在的收尾是 `a.code.Replace(start, end, formatted)`。`Replace` 内部是
`Select(start,end)` + `Insert(text)`，所以格式化后**光标总落在替换区的末尾**、**选区丢失**：

| 场景 | 期望 | 现在 |
|---|---|---|
| 光标在 `WHERE` 里，按 `Ctrl+Shift+F` | 光标仍在 `WHERE` 附近 | 跳到全文末尾 |
| 选中一列格式化 | 选区仍覆盖那一列 | 选区消失，光标在末尾 |
| 格式化整篇（无选区） | 光标回到原 token 位置 | 跳到全文末尾 |

## 2. 目标与边界

做：

1. 光标位置映射：格式化后光标落到原位置所在 token 的对应字节。
2. 选区映射：保留选区（起止各自映射），无选区时保持无选区。
3. 格式化结果与原文相同（`formatted == segment`）或兜底返回原文时，**不动**光标与选区。

不做：

- 语法树级别的「语义位置」恢复（例如 `SELECT` 列表改行后按列号恢复）。
- 自动扩展到整条语句/整行（选区仍只格式化选中的字节）。
- 视口滚动跟随（格式化不改变滚动位置）。
- DDL 只读视图（`setDDL` / 表视图 DDL 页）——它们不可编辑，无光标语义。

## 3. 映射模型

格式化器本身保证「只改空白、词只改大小写」，且**每个 token 的输出长度与原文相同**
（关键字表只含 ASCII 词，`ToUpper` 不改变字节长度；字符串/注释/数字原样输出）。
因此映射可以做到字节精确：

- 光标落在某个 token 内：`out = tokenOutStart + (caret - tokenSrcStart)`。
- 光标落在 token 之间的空白里：映射到**前一个 token 的输出末尾**
  （用户刚打完的那个词之后），即当时的输出缓冲区去掉行尾空格后的长度。
- 光标在开头空白里：映射到 0。
- 光标在结尾空白里：映射到输出末尾（trim 后）。

标点不单独登记 token 区间：它们的长度恒为 1 字节，落在标点上时按「词内」规则
（标点前后邻接）与「空白」规则都会得到同一个位置。

### 3.1 零内存开销

不给每个 token 记 `(src, out)` 区间——11 MB 文档有上千万 token，会把内存打爆。
改为**流式映射**：调用方传入要映射的源偏移（最多 2 个：选区起止），格式化器在
`emit` 时比对并记录一个整数，O(1) 内存。

```go
// FormatSQLMapped 与 FormatSQL 相同，额外把 srcs 里的源字节偏移映射到结果里。
// srcs 为空时与 FormatSQL 完全等价（零额外分配）。
// 兜底返回原文时 mapped 为空切片。
func FormatSQLMapped(kind, text string, srcs ...int) (out string, mapped []int)
```

`mapped[i]` 保证落在 `[0, len(out)]`。

## 4. UI 改动

`ui/root.go` `formatActive`：

```go
selStart, selEnd, hadSel := a.code.Selection()
segStart, segEnd := 0, len(text)
if hadSel {
    segStart, segEnd = selStart, selEnd
}
segment := text[segStart:segEnd]

var formatted string
var mapped []int
if hadSel {
    formatted, mapped = app.FormatSQLMapped(kind, segment, selStart-segStart, selEnd-segStart)
} else {
    formatted, mapped = app.FormatSQLMapped(kind, segment, selStart-segStart)
}
if formatted == segment || formatted == "" {
    return
}
a.code.Replace(segStart, segEnd, formatted)
if hadSel {
    a.code.SetSelectionBytes(segStart+mapped[0], segStart+mapped[1])
} else {
    at := segStart + mapped[0]
    a.code.SetSelectionBytes(at, at) // 折叠成光标
}
```

- 新增 `codeEditor.SetSelectionBytes(start, end int)`：直接调 `state.Select`，
  避免 rune 往返（映射结果本来就是字节）。
- 映射是相对片段（`segment`）的，加回 `segStart` 得到全文偏移。
- `hadSel` 但格式化后起止重合：折叠成光标（`Select(x,x)` 天然如此）。

## 5. 与现有约定的一致性

- 格式化仍是一次 `Replace`（一次撤销）。
- 仍是整段替换，不做「只改空白」的增量 diff——撤销语义简单，性能足够。
- 选区从 token 中间开始时照常格式化（映射字节精确）；取消旧提案里的「直接返回原文」。

## 6. 测试

- `app`：`TestFormatSQLMapped` 表驱动，覆盖
  - 关键字大写（等长）、子句换行（`FROM` 前插入换行）、子查询缩进（嵌套两层）、
  - 字符串/注释/数字内部、行首空白、结尾空白、`JOIN` 修饰符内部、逗号/运算符旁，
  - 两个偏移（选区起止）、偏移越界。
  - 契约：`mapped` 指向的字节与原文该偏移前后的字符一致（`keyword` 大小写除外）；
    兜底返回原文时 `mapped` 为空。
- `ui`：`TestFormatActiveKeepsCaret`（光标在 `WHERE` 里格式化后仍在 `WHERE` 那个词内）、
  `TestFormatActiveKeepsSelection`（选中一列，格式化后选区仍覆盖该列）、
  `TestFormatActiveCaretInSubquery`（子查询缩进后光标仍在该子查询内）。
- 性能：`FormatSQL` 路径不登记映射，11 MB 仍在基线 2 倍内；
  `FormatSQLMapped` 的额外开销只有两次整数比较/token。

## 7. 文档同步

`Guide.md` §3 追加一句「格式化后光标与选区保持在原来的位置」；
`Roadmap.md` P6 标为完成（词法 / 结构 / 排版 / 光标收尾）。

## 8. 落地核对

- 实现：`app.FormatSQLMapped` 与 `FormatSQL` 共用 `formatCore`；`emit` 的签名改为
  `emit(srcStart, srcEnd, text)`，在写入前解析 `targets`；`lastEnd` 记录上一个 token 的
  输出末尾；`joinMod` 记录修饰符源区间，JOIN 组延后输出时也能正确映射。
- UI：`codeEditor.SetSelectionBytes` 直接用字节设置选区；`formatActive` 把光标（及选区
  右端）作相对片段偏移传入，结果加回 `segStart`；映射失败（兜底原文）时保持 `Replace`
  后的原行为。`LastCaret` 仍只存 rune，由下一帧 `saveActiveCaret` 重新取，避免单位混用。
- 性能：11.3 MB 文档 `FormatSQL` 191 ms，`FormatSQLMapped`（1 个偏移）192 ms，
  开销 ~0.3%（只有一个目标时每 token 两次整数比较）。
- 测试：`TestFormatSQLMapped`（6 个位置场景）、`TestFormatSQLMappedFallback`、
  `TestFormatSQLMappedNoOffsets`、`TestFormatSQLMappedStaysInsideToken`（逐字节验证映射不跨 token）、
  UI 侧 `TestFormatActiveKeepsCaret` / `TestFormatActiveKeepsSelection` /
  `TestFormatActiveCaretInSubquery` / `TestFormatActiveCaretPersistsInRunes`。
