// Command db-g-plugin-etcd 是 etcd 的 sidecar 只读浏览插件，使用 v3 HTTP/JSON 网关。
package main

import (
	"context"
	"fmt"
	"os"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk"
)

const (
	pluginID      = "io.db-g.etcd"
	pluginVersion = "1.2.0"
)

type handler struct{}

func (handler) Plugin() sdk.Info {
	return sdk.Info{ID: pluginID, Version: pluginVersion, Kinds: []string{"etcd"}}
}

func (handler) Open(ctx context.Context, p protocol.Profile) (sdk.Session, error) {
	return openSession(ctx, p)
}

func main() {
	if len(os.Args) > 1 && os.Args[1] != "--stdio" {
		fmt.Fprintln(os.Stderr, "etcd plugin expects --stdio")
		os.Exit(2)
	}
	if err := sdk.Serve(handler{}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
