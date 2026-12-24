# String 工具插件

一个标签里两页，用页内标签切换：

- **字符串**：多行文本按行处理——去重、排序、加单/双引号、用逗号 JOIN 成 SQL `IN` 列表。
  能力对齐 `/home/zk/Documents/site/fetch/string/index.html`。
- **文本对比**：两个编辑器分别放变更前/变更后，字符级 diff（`sergi/go-diff`，即
  diff-match-patch 的 Go 实现），相同片段默认折叠，新增/删除按主题色高亮。
  能力对齐 `/home/zk/Documents/site/fetch/diff/index.html`。

- 无数据库连接、无会话、无落盘；关闭标签即丢。
- 只实现 `tool.run` 的 `convert` / `diff` 动作；界面在 `manifest.json` 的 `tools[].ui`，
  两页用 `tabs` + `page` 声明，页级 `autoRun` 决定编辑后重跑哪个动作；
  内容块之间用 `split` 分隔，分隔线可拖动（双击恢复默认比例）。

## 构建

```bash
make string-plugin          # dist/plugins/string/0.2.2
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
