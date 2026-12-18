// Command db-g-plugin-duckdb 是 db-g 的 DuckDB sidecar 插件。
//
// 协议收发、请求分发、取消与错误码映射交给 plugin/sdk；这里只提供 DuckDB
// 会话实现。共享库由插件包内的 lib/ 或 DUCKDB_LIBRARY_PATH 提供，本体不链接/不加载 DuckDB。
package main

import (
	"context"
	"fmt"
	"os"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk"
)

// pluginVersion 必须与 manifest.json 的 version 保持一致。
const (
	pluginID      = "io.db-g.duckdb"
	pluginVersion = "1.1.0"
)

type handler struct{}

func (handler) Plugin() sdk.Info {
	return sdk.Info{ID: pluginID, Version: pluginVersion, Kinds: []string{"duckdb"}}
}

func (handler) Open(ctx context.Context, p protocol.Profile) (sdk.Session, error) {
	s, err := openDuckSession(p)
	if err != nil {
		return nil, rpcError(err)
	}
	return s, nil
}

func main() {
	if len(os.Args) > 1 && os.Args[1] != "--stdio" {
		fmt.Fprintln(os.Stderr, "duckdb plugin expects --stdio")
		os.Exit(2)
	}
	if err := sdk.Serve(handler{}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
