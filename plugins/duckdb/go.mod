module db-g/plugins/duckdb

go 1.27.5

require (
	db-g v0.0.0
	github.com/fpt/go-pduckdb v0.4.0
)

require (
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/pkg/errors v0.9.1 // indirect
)

// 官方插件源码放在宿主仓库里，但依赖与宿主隔离：宿主 go.mod 不携带
// go-pduckdb/purego，只有构建本插件二进制时才需要它们。
replace db-g => ../..
