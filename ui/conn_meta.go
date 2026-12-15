package ui

import (
	"sort"
	"strconv"
	"strings"

	"db-g/engine"
)

// connKindOf 返回某个连接的数据源类型（未知为空）。
func (a *root) connKindOf(connID string) string {
	if a.store == nil || connID == "" {
		return ""
	}
	if p, ok := a.store.Get(connID); ok {
		return p.Kind
	}
	return ""
}

func connKindMetas() []engine.DriverMeta {
	ms := engine.DriverMetas()
	if len(ms) == 0 {
		return connKindDefaults
	}
	seen := make(map[string]bool, len(ms))
	for i := range ms {
		ms[i] = mergeKindMeta(ms[i])
		seen[ms[i].Kind] = true
	}
	for _, d := range connKindDefaults {
		if !seen[d.Kind] {
			ms = append(ms, d)
		}
	}
	sort.SliceStable(ms, func(i, j int) bool {
		if ms[i].Order != ms[j].Order {
			return ms[i].Order < ms[j].Order
		}
		return ms[i].Label < ms[j].Label
	})
	return ms
}

func defaultKindMeta(kind string) (engine.DriverMeta, bool) {
	for _, d := range connKindDefaults {
		if d.Kind == kind {
			return d, true
		}
	}
	return engine.DriverMeta{}, false
}

// mergeKindMeta 用内置兜底补齐测试桩/旧注册缺失的字段。
func mergeKindMeta(m engine.DriverMeta) engine.DriverMeta {
	def, ok := defaultKindMeta(m.Kind)
	if !ok {
		return m
	}
	if m.Order == 0 {
		m.Order = def.Order
	}
	if m.Label == "" {
		m.Label = def.Label
	}
	if m.DefaultPort == 0 {
		m.DefaultPort = def.DefaultPort
	}
	if m.DefaultProtocol == "" {
		m.DefaultProtocol = def.DefaultProtocol
	}
	if !m.LocalFile && def.LocalFile {
		m.LocalFile = true
	}
	if !m.AllowMissingFile && def.AllowMissingFile {
		m.AllowMissingFile = true
	}
	if !m.DSNOptions && def.DSNOptions {
		m.DSNOptions = true
	}
	if !m.NoSchema && def.NoSchema {
		m.NoSchema = true
	}
	if len(m.Protocols) == 0 {
		m.Protocols = def.Protocols
	}
	if len(m.ProtocolPorts) == 0 {
		m.ProtocolPorts = def.ProtocolPorts
	}
	if m.CountExpr == "" {
		m.CountExpr = def.CountExpr
	}
	return m
}

func kindMeta(kind string) engine.DriverMeta {
	if m, ok := engine.Meta(kind); ok {
		return mergeKindMeta(m)
	}
	if d, ok := defaultKindMeta(kind); ok {
		return d
	}
	return engine.DriverMeta{Kind: kind, CountExpr: "COUNT(*)"}
}

func kindLabel(kind string) string {
	return kindMeta(kind).Label
}

// switchConnKind 切换数据源类型；端口还是旧默认值（或空）时跟随新类型的默认端口。
func (a *root) switchConnKind(kind string) {
	old := a.connForm.Kind
	a.connForm.Kind = kind
	a.connProto = 0
	port := strings.TrimSpace(a.connForm.Port.Get())
	if port == "" || port == strconv.Itoa(defaultPort(old)) {
		var p int
		if meta := kindMeta(kind); len(meta.Protocols) > 0 {
			p = connProtoPortFor(kind, 0)
		} else {
			p = defaultPort(kind)
		}
		if p > 0 {
			a.connForm.Port.Set(strconv.Itoa(p))
		} else {
			a.connForm.Port.Set("")
		}
	}
	a.initConnFields(kind, nil, nil)
	a.connForm.Err = ""
	a.connForm.URLErr = ""
	a.resetConnTest()
}
