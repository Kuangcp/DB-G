# String 工具插件

一个标签里四页，用页内标签切换：

- **字符串**：多行文本按行处理——去重、排序、加单/双引号、用逗号 JOIN 成 SQL `IN` 列表。
  能力对齐常见的在线字符串处理工具。
- **文本对比**：两个编辑器分别放变更前/变更后，字符级 diff（`sergi/go-diff`，即
  diff-match-patch 的 Go 实现），相同片段默认折叠，新增/删除按主题色高亮。
  能力对齐常见的在线文本 diff 工具。
- **转义**：上输入、中间两排按钮（上排转义、下排还原）、下输出。`a\nb\nc` ↔ 三行；
  JSON 字符串字面量 `"{\"name\":12}"` ↔ `{"name":12}`；转换结果可复制。
- **JSON**：左侧输入 JSON 文本，右侧渲染与查询结果预览相同的可折叠、带高亮的 JSON 树；
  非法 JSON 在右侧显示第几行第几列、解析器原文和出错行。

- 无数据库连接、无会话、无落盘；关闭标签即丢。
- 只实现 `tool.run` 的 `convert` / `diff` / 转义 / `json` 动作；界面在 `manifest.json` 的 `tools[].ui`，
  四页用 `tabs` + `page` 声明，页级 `autoRun` 决定编辑后重跑哪个动作；
  内容块之间用 `split` 分隔，分隔线可拖动（双击恢复默认比例）。

## 构建

```bash
make string-plugin          # dist/plugins/string/0.4.0
make string-plugin-package  # .dbgp
make string-plugin-install  # 装到 db-g.dev 配置目录并激活
```

## 语义

### 字符串

输入按 `\n` 拆行，先去掉行尾 `\r`：

1. 丢弃空行；
2. `dedupe` 按首次出现去重；
3. `sort` 字典序排序；
4. `quote` 为 `single` / `double` 时逐行加引号；
5. `join` 输出 `in (...)`，元素用 `,` 连接；否则用 `\n` 连接，末尾不补换行。

### 文本对比

1. `diff` 动作对 `before` / `after` 做字符级 diff，回写 `diff_out`：
   `[]DiffSegment`（`op` = `equal` / `insert` / `delete` / `skip`）；
2. `collapse` 打开时，超过 200 字符的相同片段折成首尾各 100 字符加
   `skip` 标记（标记里是折叠掉的字符数，由宿主按界面语言渲染）；
3. 输入总量超过 256 KiB 直接报错，避免自动运行把进程拖死；
4. 只有一侧有内容（或只有空白）时不输出全量新增/删除，差异区显示「没有差异」；
5. 复制按钮写回“比较后的新文本”（相同 + 新增），折叠片段不进入剪贴板。

### 转义

1. `unescape_lines` 把字面量 `\n`（反斜杠 + n）换成真实换行；`escape_lines` 反过来，
   把每个换行写成字面量 `\n`。
2. `unquote_json` 把 JSON 字符串字面量解码成正文（`"{\"name\":12}"` → `{"name":12}`）；
   `quote_json` 反向编码，保留 `<`、`>`、`&` 原字符，不做 HTML 转义。
3. 四个动作都只用 `esc_input` / `esc_output`；非法 JSON 字符串字面量返回 `invalid_input`，
   由工具页状态行显示错误。
4. 转义页没有 `autoRun`：编辑输入后不会自动转换，点按钮才执行并回写只读输出。

### JSON

1. `json` 动作只回写输入原文到 `json_tree`；解析、树构建与错误定位都由宿主完成，
   右侧直接复用查询结果预览的 JSON 树组件（同款配色、缩进与展开/折叠）。
2. 树默认展开根节点；点节点展开/折叠，复制按钮写回输入的原始 JSON 文本。
3. 非法 JSON 时右侧不画树：显示 1-based 行/列、`encoding/json` 的原始错误和出错行 + 插入符。
4. JSON 页 `autoRun` 为 `json`：输入后 250ms 防抖重跑，也可点「渲染」或 `Ctrl+Enter`。
