# etcd 插件

官方只读资源类 sidecar 插件，通过 etcd v3 HTTP/JSON 网关（`/v3/kv/range`、
`/v3/maintenance/status`、`/v3/auth/authenticate`）访问 etcd，不引入 gRPC 依赖。

## 功能

- 资源树：根节点为配置的 `prefix`（自动补尾 `/`）；子节点按下一级路径段聚合为前缀文件夹，
  当前层精确存在的 key 作为叶子节点；支持 `limit` 分页与子串过滤（`filter` 由插件过滤）。
- 记录页：前缀下每个 KV 一条记录，列 `key / value`；二进制值以 `base64:...` 展示，
  单页单元格预览最多 8 KiB；使用 etcd range + 固定 revision + 最后 key 游标分页。
- 记录详情：读取完整 value（文本原样；二进制 `base64:`），超过 1 MiB 截断并标记；
  同时返回 `key / value / version / lease / mod_revision` 行属性（资源面板显示非 value 列）。
- 无控制台：`console=none`，点击数据源直接打开资源标签。
- 健康：`/v3/maintenance/status`，显示版本、revision、leader、db size、raft term。
- 认证：匿名或 `userPass`（先 `/v3/auth/authenticate` 获取 token，后续请求带 `Authorization` 头）。
- TLS：通用 TLS 区块启用，自定义 CA / 跳过校验由宿主传入；`endpoints` 也可直接写 `https://`。
- 只读：第一阶段不提供 put/delete。

## 连接字段

| 字段 | 说明 |
|---|---|
| `endpoints` | 必填，逗号分隔的节点地址，例如 `127.0.0.1:2379` 或 `https://etcd:2379` |
| `auth` | `none` / `userPass` |
| `username` / `password` | userPass 认证 |
| `prefix` | 根前缀，默认 `/` |

## 构建与安装

```bash
# 构建到 dist/plugins/etcd/1.0.0/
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
- 记录页每页最多 200 行，详情正文最多 1 MiB。
