# etcd 插件

官方只读资源类 sidecar 插件，通过 etcd v3 HTTP/JSON 网关（`/v3/kv/range`、
`/v3/maintenance/status`、`/v3/auth/authenticate`）访问 etcd，不引入 gRPC 依赖。

## 功能

- 侧栏入口：左侧 etcd 数据源展开后显示「控制台」分组与「资源浏览」入口。控制台分组可新建/打开多个控制台；
  资源浏览入口打开前缀/KV 资源标签。新建连接默认创建一个控制台并激活。
- 只读命令控制台：`console=commands`，一行一条命令，光标所在行或选中行由宿主逐条发送；支持：
  - `GET <key>`：读取单个 key，返回 `key / value / version / lease / mod_revision` 列；不存在返回空结果。
  - `RANGE <prefix> [limit=N] [rev=N] [keys-only]`：按前缀读取 KV；默认行数取结果页大小，上限 1000，
    `keys-only` 只返回 `key` 列，`rev` 指定历史 revision。
  - `STATUS`：返回 `property / value` 两列（版本、revision、leader、db size、raft index/term，64 位无符号字段按 uint64 解析）。
  - `PING`：调用状态接口并返回 `response = PONG`，供「测试连接」通用探针与连通性检查使用。
  - 参数支持引号与反斜杠转义；所有 `GET`/`RANGE` 读取都限制在配置的 `prefix` 根内，
    `PUT` / `DELETE` 等写命令直接拒绝，不发网络请求。
  - 结果遵守宿主结果预算与单格 8 KiB 预览，超出预算时标记截断/还有更多。
- 资源树：根节点为配置的 `prefix`（自动补尾 `/`）；子节点按下一级路径段聚合为前缀文件夹，
  当前层精确存在的 key 作为叶子节点；支持 `limit` 分页与子串过滤（`filter` 由插件过滤）。
- 记录页：前缀下每个 KV 一条记录，列 `key / value`；二进制值以 `base64:...` 展示，
  单页单元格预览最多 8 KiB；使用 etcd range + 固定 revision + 最后 key 游标分页。
- 记录详情：读取完整 value（文本原样；二进制 `base64:`），超过 1 MiB 截断并标记；
  同时返回 `key / value / version / lease / mod_revision` 行属性（资源面板显示非 value 列）。
- 读取边界：资源树、资源详情、记录页、记录详情与控制台命令都只能访问 `prefix` 根下的 key；
  根外资源 ID / record ID / 命令参数返回不存在或错误。
- 健康：`/v3/maintenance/status`，显示版本、revision、leader、db size、raft term。
- 认证：匿名或 `userPass`（先 `/v3/auth/authenticate` 获取 token，后续请求带 `Authorization` 头）；
  收到 401/无效 token 时用同一账号自动重新认证并重试一次。
- 故障切换：多个 `endpoints` 按顺序尝试；网络/读取错误与 HTTP 5xx/429 会切换到下一个节点，4xx 直接返回。
- TLS：通用 TLS 区块启用，自定义 CA / 跳过校验由宿主传入；`endpoints` 也可直接写 `https://`。
- 配置导出：左侧数据源右键「导出配置…」把当前 `prefix` 下全部 key 按固定 revision
  流式导出为一个可读 JSON 文件（`db-g.etcd.config` v1）。合法 JSON 的 value 直接嵌入为 JSON，
  普通文本用 `text`，二进制用 `base64`；二进制 key 标记 `keyEncoding: "base64"`。
  写文件由宿主使用同目录临时文件 + 原子重命名，权限 0600；取消、失败或 revision 被 compact
  时不会留下半截文件。暂只做导出，导入需要后续开放写能力。
- 只读：不提供 put/delete（控制台与资源浏览器均只读）。

## 连接字段

| 字段 | 说明 |
|---|---|
| `endpoints` | 必填，逗号分隔的节点地址，例如 `127.0.0.1:2379` 或 `https://etcd:2379` |
| `auth` | `none` / `userPass` |
| `username` / `password` | userPass 认证 |
| `prefix` | 根前缀，默认 `/` |

## 构建与安装

```bash
# 构建到 dist/plugins/etcd/1.2.0/
make etcd-plugin

# 打成 .dbgp
make etcd-plugin-package

# 直接装到开发配置目录
make etcd-plugin-install

# 单元测试 + 宿主真实进程测试
CGO_ENABLED=0 go -C plugins/etcd test ./... -count=1
```

## 真实服务集成测试

```bash
DBG_ETCD_ENDPOINT=http://127.0.0.1:2379 \
  CGO_ENABLED=0 go -C plugins/etcd test \
  -run '^TestEtcdIntegration$' -count=1 -v

# 需要认证时：
DBG_ETCD_ENDPOINT=http://127.0.0.1:2379 \
DBG_ETCD_USER=root DBG_ETCD_PASSWORD=secret \
  make integration-etcd
```

集成测试只读写并清理 `dbg-it-<timestamp>/` 前缀下的 key。

## 限制

- 需要服务端开启 v3 HTTP/JSON 网关（etcd 默认监听客户端端口即支持）。
- 资源树单次展开最多扫 20 个 range 批次（每批最多 500 key）；未扫完时返回游标，
  UI 可点「加载更多」继续。
- 游标使用固定 revision；若期间发生 compaction，返回 `stale_cursor`。
- 记录页每页最多 200 行，控制台 `RANGE` 最多 1000 行，详情正文最多 1 MiB。
- 前缀是读取范围边界（`prefix` 自动补尾 `/`）；根之外的 key 不会通过资源浏览或控制台暴露。
- 控制台是只读命令集（`GET` / `RANGE` / `STATUS` / `PING`），不是任意 HTTP 网关请求。
- 导出固定一次 range revision，分 200 条/页读取；单页最多约 512 KiB，由宿主顺序写入文件。
- 导出不包含连接密码、认证 token、端点地址或 revision/lease 等每键元数据。
