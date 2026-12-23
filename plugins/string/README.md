# String 工具插件

把多行文本按行处理：去重、排序、加单/双引号、用逗号 JOIN 成 SQL `IN` 列表。能力对齐
`/home/zk/Documents/site/fetch/string/index.html`，交互由 manifest 的 native UI 树声明。

- 无数据库连接、无会话、无落盘；关闭标签即丢。
- 只实现 `tool.run` 的 `convert` 动作；界面在 `manifest.json` 的 `tools[].ui`。

## 构建

```bash
make string-plugin          # dist/plugins/string/0.1.0
make string-plugin-package  # .dbgp
make string-plugin-install  # 装到 db-g.dev 配置目录并激活
```

## 语义

输入按 `\n` 拆行，先去掉行尾 `\r`：

1. 丢弃空行；
2. `dedupe` 按首次出现去重；
3. `sort` 字典序排序；
4. `quote` 为 `single` / `double` 时逐行加引号；
5. `join` 输出 `in (...)`，元素用 `,` 连接；否则用 `\n` 连接，末尾不补换行。
