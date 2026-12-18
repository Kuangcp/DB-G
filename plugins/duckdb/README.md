# DuckDB 插件

这是 db-g 的第一个 sidecar 数据源插件。本体不链接 DuckDB，插件通过
`plugin/protocol` 的 stdio JSONL 协议提供服务。插件是独立 Go module
（`db-g/plugins/duckdb`，`replace db-g => ../..`），`go-pduckdb` 只出现在
`plugins/duckdb/go.mod`，不会进入宿主 `go.mod` 或宿主二进制。

通用插件开发规范和踩坑见 `docs/plugin.md`。

## 构建与安装

```bash
# 构建到 dist/plugins/duckdb/1.1.1/
make duckdb-plugin

# 如需把共享库一起打包（推荐发布时）：
make duckdb-plugin DUCKDB_LIB=/path/to/libduckdb.so

# 打成可在插件中心“从文件安装”的 .dbgp
make duckdb-plugin-package DUCKDB_LIB=/path/to/libduckdb.so

# 直接安装到开发构建的配置目录 ~/.config/db-g.dev/plugins/io.db-g.duckdb/1.1.1/
make duckdb-plugin-install
```

插件查找共享库的顺序：

1. `DUCKDB_LIBRARY_PATH`
2. 插件可执行文件旁的 `../lib/`、`lib/`
3. 系统标准路径（go-pduckdb 自带）

发布包应把 `libduckdb.so` / `duckdb.dll` / `libduckdb.dylib` 放在插件根目录的
`lib/` 下；本体不携带它。

## Linux 构建

发布包需要把官方 `libduckdb.so` 放到插件根目录的 `lib/` 下。先取与
`.github/workflows/release.yml` 一致的 DuckDB 版本（当前 `v2.0.1`）：

```bash
DUCKDB_VERSION=v2.0.1
curl -fsSL --retry 3 -o /tmp/duckdb-libs.tar.gz \
  "https://github.com/duckdb/duckdb/releases/download/${DUCKDB_VERSION}/duckdb-shared-libs-linux-amd64.tar.gz"
mkdir -p /tmp/duckdb-libs
tar -xzf /tmp/duckdb-libs.tar.gz -C /tmp/duckdb-libs
DUCKDB_LIB=$(find /tmp/duckdb-libs -name libduckdb.so -print -quit)
test -n "$DUCKDB_LIB"
```

然后在仓库根目录打包：

```bash
make duckdb-plugin-package DUCKDB_LIB="$DUCKDB_LIB"
# 产出 dist/plugins/duckdb-1.1.1-linux-amd64.dbgp
```

包内布局：

```
duckdb-1.1.1-linux-amd64.dbgp
├── manifest.json
├── bin/db-g-plugin-duckdb
└── lib/libduckdb.so
```

其他命令：

```bash
# 只构建到 dist/plugins/duckdb/1.1.1/，不打包
make duckdb-plugin DUCKDB_LIB="$DUCKDB_LIB"

# 安装到开发配置目录 ~/.config/db-g.dev/plugins/io.db-g.duckdb/1.1.1/
make duckdb-plugin-install DUCKDB_LIB="$DUCKDB_LIB"

# 检查包内容
unzip -l dist/plugins/duckdb-1.1.1-linux-amd64.dbgp
```

注意：

- 不要依赖系统 `/usr/lib/libduckdb.so` 打包：发行版仓库里的版本可能早于
  go-pduckdb v0.4.0 需要的 API，加载时会报
  `undefined symbol: duckdb_param_logical_type`。打包时始终显式传 `DUCKDB_LIB`。
- arm64 把下载资产换成 `duckdb-shared-libs-linux-arm64.tar.gz`，并在 arm64 主机
  （或 `GOARCH=arm64` 的构建环境）执行同一条 `make` 命令。
- `.dbgp` 的安装走 DB-G → 设置 → 插件 → 从文件安装；插件中心下载的包还需要目录签名。

## Windows 构建

1. 从 DuckDB 官方 release 下载 [Releases · duckdb/duckdb](https://github.com/duckdb/duckdb/releases) 
   `duckdb-shared-libs-windows-amd64.tar.gz`，解压得到 `duckdb.dll`（amd64）。
   如果系统已有 `duckdb.dll`，也可以直接设置 `DUCKDB_LIBRARY_PATH`。
2. 在仓库根目录运行：

```powershell
powershell -ExecutionPolicy Bypass -File .\plugins\duckdb\build-windows.ps1 `
  -Version 1.1.1 -DuckDBLib C:\path\to\duckdb.dll
```

3. 打开 DB-G → 设置 → 插件 → 从文件安装，选择
   `dist\plugins\duckdb-1.1.1-windows-amd64.dbgp`。

也可以在 Linux/macOS 上交叉构建 Windows 包（没有 DLL，需在 Windows 上另放或设置
`DUCKDB_LIBRARY_PATH`）：

```bash
make duckdb-plugin-windows
# 产出 dist/plugins/duckdb-1.1.1-windows-amd64.dbgp
```

脚本会生成 `bin\db-g-plugin-duckdb.exe`、`lib\duckdb.dll`，并把 manifest 的
target/entrypoint 写成 Windows 形式。DuckDB 的 Windows DLL 可能需要 VC++ 运行库；
缺失时的动态链接错误会原样显示在连接错误里。

## 插件中心

设置 → 插件默认读取 DB-G GitHub Release 的 `plugin-catalog.json`：
`https://github.com/Kuangcp/DB-G/releases/latest/download/plugin-catalog.json`。
目录和 `.dbgp` 包都用内置的发布公钥校验 Ed25519 签名；插件中心会显示签名校验状态。

开发/自建目录可以改目录 URL，并追加自己的受信公钥；官方公钥始终保留：

```bash
export DBG_PLUGIN_CATALOG=https://example.com/plugins/catalog.json
export DBG_PLUGIN_TRUSTED_KEYS="base64-public-key[,base64-public-key]"
```

目录 URL 也可以直接在插件中心保存到 `plugins.json`。自定义目录同样必须是 HTTPS，
且目录旁必须有 `<catalog>.sig`。

## 新建数据库

在新建 DuckDB 连接里直接输入一个不存在的文件路径，或点「新建…」选择路径；首次打开会
创建数据库文件。若文件已存在但大小为 0（例如资源管理器/touch 先建的空文件），插件会在
打开前把它视为占位文件并初始化为合法 DuckDB 数据库；非空且非 DuckDB 的文件仍会报错。

## 能力

- SQL 控制台、分页结果与流式导出
- schema / 表 / 视图 / 索引 / 序列对象树
- 列、主键、索引、DDL、表统计、外键
- `EXPLAIN` / `EXPLAIN ANALYZE`
- 整库导出/导入；序列当前值通过 `ALTER SEQUENCE ... RESTART WITH` 恢复
- 结果网格编辑：插件协议事务 + 参数化 DML 通过 `RETURNING *` 核对影响行数
- `:memory:` 与本地 `.duckdb` 文件

已知限制：

- 监控仪表盘未实现（DuckDB 没有可枚举的查询目录）。
- 执行中的查询无法被宿主强制中断；插件会在语句结束后处理取消。
- 触发器对象暂不枚举（DuckDB 2.0 才提供 `duckdb_triggers()`）。

## 测试

```bash
# 有共享库时跑完整集成测试
DUCKDB_LIBRARY_PATH=/path/to/libduckdb.so CGO_ENABLED=0 go -C plugins/duckdb test -v .
```
