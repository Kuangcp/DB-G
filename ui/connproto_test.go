package ui

import (
	"testing"

	"db-g/app"
)

func TestClickHouseProtocolSwitchesPort(t *testing.T) {
	a, tt := openConnModal(t)
	if err := tt.Click("ClickHouse"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Port.Get() != "9000" {
		t.Fatalf("native 默认端口: %q", a.connForm.Port.Get())
	}
	// 点 HTTP：端口跟着换成 8123
	if err := tt.Click("HTTP"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connProto != 1 {
		t.Fatalf("协议下标: %d", a.connProto)
	}
	if a.connForm.Port.Get() != "8123" {
		t.Fatalf("HTTP 端口: %q", a.connForm.Port.Get())
	}
	if err := tt.Click("HTTPS"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Port.Get() != "8443" {
		t.Fatalf("HTTPS 端口: %q", a.connForm.Port.Get())
	}
	// 自己填过的端口不被覆盖
	a.connForm.Port.Set("12345")
	a.connProto = 0
	a.applyConnProto()
	if a.connForm.Port.Get() != "12345" {
		t.Fatalf("自定义端口不该被改: %q", a.connForm.Port.Get())
	}
}

func TestClickHouseProfileCarriesProtocolAndParams(t *testing.T) {
	a, _ := openConnModal(t)
	a.connForm.Kind = "clickhouse"
	a.connForm.Name.Set("Langfuse")
	a.connForm.Host.Set("ck.example")
	a.connForm.Port.Set("8123")
	a.connProto = 1
	a.connForm.Params.Set("compress=0")
	p, err := a.connFormProfile()
	if err != nil {
		t.Fatal(err)
	}
	if p.Protocol != "http" || p.Params != "compress=0" {
		t.Fatalf("profile: %+v", p)
	}
	ep := engineProfile(p)
	if ep.Protocol != "http" || ep.Params != "compress=0" {
		t.Fatalf("engine profile: %+v", ep)
	}
}

func TestProtocolOnlyForClickHouse(t *testing.T) {
	a, tt := openConnModal(t)
	tt.Frame()
	if tt.HasText("协议") {
		t.Fatalf("SQLite 表单不该出现协议选项: %q", tt.Texts())
	}
	a.connForm.Kind = "mysql"
	a.bumpConnForm()
	tt.Frame()
	if tt.HasText("协议") {
		t.Fatalf("MySQL 表单不该出现协议选项: %q", tt.Texts())
	}
	a.connForm.Kind = "clickhouse"
	a.bumpConnForm()
	tt.Frame()
	if !tt.HasText("协议") {
		t.Fatalf("ClickHouse 表单要有协议选项: %q", tt.Texts())
	}
}

func TestConnProfileParamsRoundTrip(t *testing.T) {
	a, tt := openConnModal(t)
	p := app.ConnProfile{Name: "CK", Kind: "clickhouse", Host: "h", Port: 8123, Protocol: "http", Params: "compress=0"}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	if stored.Protocol != "http" || stored.Params != "compress=0" {
		t.Fatalf("存储没带上协议/参数: %+v", stored)
	}
	// 编辑回填
	a.connForm.Open = true
	a.connForm.ID = stored.ID
	a.connForm.Kind = stored.Kind
	a.connForm.Name.Set(stored.Name)
	a.connForm.Host.Set(stored.Host)
	a.connForm.Port.Set("8123")
	a.connForm.Params.Set(stored.Params)
	a.connProto = connProtoIndex(stored.Protocol)
	tt.Frame()
	if a.connProto != 1 {
		t.Fatalf("回填协议下标: %d", a.connProto)
	}
}

func TestRedisFormProtocolAndDBIndex(t *testing.T) {
	a, tt := openConnModal(t)
	if err := tt.Click("Redis"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Port.Get() != "6379" {
		t.Fatalf("redis default port = %q", a.connForm.Port.Get())
	}
	if !tt.HasText("Standalone") || !tt.HasText("Cluster") || !tt.HasText("Sentinel") {
		t.Fatalf("redis protocol options missing: %v", tt.Texts())
	}
	a.connForm.Name.Set("R")
	a.connForm.Host.Set("127.0.0.1")
	a.connForm.DB.Set("3")
	if err := tt.Click("Cluster"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	p, err := a.connFormProfile()
	if err != nil {
		t.Fatal(err)
	}
	if p.Protocol != "cluster" || p.Database != "" {
		t.Fatalf("cluster profile = %+v", p)
	}
}

func TestProtocolHelpersAreKindScoped(t *testing.T) {
	if got := connProtoIndexFor("clickhouse", "http"); got != 1 {
		t.Fatalf("http index = %d", got)
	}
	if got := connProtoPortFor("clickhouse", 2); got != 8443 {
		t.Fatalf("https port = %d", got)
	}
	labels := protocolLabels([]string{"native", "http", "https", "cluster"})
	if labels[0] != "Native" || labels[1] != "HTTP" || labels[2] != "HTTPS" || labels[3] != "Cluster" {
		t.Fatalf("labels = %v", labels)
	}
}
