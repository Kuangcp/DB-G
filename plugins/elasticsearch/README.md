# Elasticsearch / OpenSearch 插件

官方只读资源类 sidecar 插件，一个进程注册 `elasticsearch` 与 `opensearch` 两个 kind。
插件使用标准库 HTTP/JSON 访问 Elasticsearch REST API，不引入第三方依赖。

## 功能

- 侧栏入口：左侧 Elasticsearch / OpenSearch 数据源展开后显示「控制台」分组与「资源浏览」入口。
  控制台分组可新建/打开多个控制台（每个控制台独立保存正文与光标）；资源浏览入口打开索引/别名资源标签。
  新建连接默认创建一个控制台并激活，不自动打开资源标签。
- 资源树：根节点只返回一个 `Indices` 容器，展开后才按轻量字段（`index,health,status`）拉取索引与别名；
  每页 50 条（「加载更多」翻页），搜索框按索引名子串/多词匹配并在服务端重新取页（带搜索无结果时强制刷新一次缓存）；
  列表有 10s 会话缓存，首屏/清空筛选/刷新时重新拉取，降低服务器负载。
- 索引/别名右键菜单：查看索引元信息（设置/别名/字段数/分片与创建时间，完整 JSON）、查看索引定义
  （`_mapping` 字段树与完整 JSON）、查看索引统计、刷新索引、关闭/打开索引（可逆），以及复制名称/刷新节点；
  操作结果显示在右侧详情区。
- 记录页：对索引或别名的 `_search` 分页，使用 `search_after` 游标，列 `_index / _id / _score / _source`；
  单条详情读取完整 `_source`，超过 1 MiB 截断并标记。
- REST 请求控制台：`console=requests`，首行写 `[METHOD] /path?query`（方法可省略，默认 `GET`），
  换行后跟可选 JSON body。例如：

  ```http
  GET /logs-*/_search?size=20
  {
    "query": { "match_all": {} }
  }
  ```

  多条请求之间用空行分隔：`Ctrl+Enter` 执行光标所在的当前请求；选中文本时按空行拆分并顺序执行选区内的全部请求
  （每条请求各占一个结果标签页）。选区为空且光标不在请求内时按最近请求处理。
  响应投影到结果表格：`_search` 的 `hits.hits` 沿用 `_index / _id / _score / _source` 列；
  对象数组（如 `_cat/*?format=json`）按全部键的并集建列；普通对象投影成一行属性列，嵌套值保留为可双击展开的 JSON；
  非法 JSON 响应（如 `_cat` 纯文本）显示为 `response` 列。`PageSize` / 预算上限 / 截断标记照常生效。
- 只读边界：允许 `GET`/`HEAD`；`POST` 仅允许只读端点后缀（`_search`、`_count`、`_mget`、`_msearch`、
  `_search/template`、`_search_shards`、`_validate/query`、`_field_caps`、`_explain`、`_analyze` 等），
  `PUT`/`DELETE`/`PATCH` 与写类 `POST` 直接拒绝，不会发网络请求。
- 兼容旧写法：整段以 `{` 开头时仍按纯 JSON 查询文档执行，默认查询 `index_pattern` 配置的索引，
  可在顶层写 `"index": "logs-*"`（或字符串数组）覆盖目标索引；其余字段原样作为 `_search` 请求体，
  例如 `{"index":"logs-*","query":{"match_all":{}},"size":20}`。
- 健康：`GET /` + `GET /_cluster/health`，显示版本与 cluster health（green=ok、yellow=degraded、red=error）。
- 认证：`none` / `basic` / `apiKey`；`apiKey` 填原始编码值或 `id:key`（插件自动 base64）。
- TLS：连接弹窗通用 TLS 区块启用，自定义 CA 与跳过校验由宿主传入插件。
- 只读：第一阶段不提供写入/删除文档。

## 连接字段

| 字段 | 说明 |
|---|---|
| `endpoints` | 必填，逗号分隔的节点地址，例如 `http://localhost:9200` 或 `https://es:9200` |
| `auth` | `none` / `basic` / `apiKey` |
| `username` / `password` | basic 认证 |
| `api_key` | API Key（`type=secret`，加密保存） |
| `index_pattern` | 默认索引/模式，默认 `*` |

## 构建与安装

```bash
# 构建到 dist/plugins/elasticsearch/1.2.0/
make elasticsearch-plugin

# 打成 .dbgp（插件中心「从文件安装」或官方目录）
make elasticsearch-plugin-package

# 直接装到开发配置目录
make elasticsearch-plugin-install

# 单元测试 + 宿主真实进程测试
CGO_ENABLED=0 go -C plugins/elasticsearch test ./... -count=1
```

## 真实服务集成测试

```bash
DBG_ELASTICSEARCH_URL=http://127.0.0.1:9200 \
  CGO_ENABLED=0 go -C plugins/elasticsearch test \
  -run '^TestElasticsearchIntegration$' -count=1 -v

# 需要认证时：
DBG_ELASTICSEARCH_URL=https://es:9200 \
DBG_ELASTICSEARCH_USER=elastic DBG_ELASTICSEARCH_PASSWORD=secret \
  make integration-elasticsearch
```

集成测试会创建并删除 `dbg-it-<timestamp>` 索引。

## 限制

- 索引列表缓存 10 秒；首屏/清空筛选/刷新会强制重新拉取。
- 控制台保持只读：暂未提供写请求（`PUT`/`DELETE`/写类 `POST`）、创建/删除索引与 bulk 写入。
- 别名分页按 `_index`, `_id` 排序；索引分页按 `_id` 排序，要求服务端支持该排序。
- 记录页每页最多 200 行，单元格 `_source` 预览最多 64 KiB，详情正文最多 1 MiB。
