package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"db-g/engine"
	"db-g/plugin/protocol"
	"db-g/toolui"
)

// Options 是插件宿主的配置。
type Options struct {
	CoreVersion  string        // 宿主版本，用于 engines.db-g 校验
	Logf         LogFunc       // 诊断日志；nil 表示丢弃
	StartTimeout time.Duration // 握手超时；默认 5s
	IdleTimeout  time.Duration // 无会话后退出；默认 5 分钟
}

func (o Options) withDefaults() Options {
	if o.StartTimeout <= 0 {
		o.StartTimeout = 5 * time.Second
	}
	if o.IdleTimeout <= 0 {
		o.IdleTimeout = 5 * time.Minute
	}
	return o
}

type kindEntry struct {
	manifest   Manifest
	spec       KindSpec
	caps       engine.Capabilities
	serverInfo bool
	stream     bool
}

type toolKey struct {
	pluginID string
	toolID   string
}

type toolEntry struct {
	manifest Manifest
	tool     toolui.Tool
}

// ToolRef 是一个已安装工具及其插件信息。
type ToolRef struct {
	PluginID   string
	PluginName string
	Version    string
	Tool       toolui.Tool
}

// Manager 管理已安装插件、进程与 engine 注册。
type Manager struct {
	opts Options

	mu         sync.Mutex
	manifests  []Manifest
	byKind     map[string]kindEntry
	byPlugin   map[string]Manifest
	byTool     map[toolKey]toolEntry
	procs      map[string]*process
	idleTimers map[string]*time.Timer
	sessions   map[string]int
	registered []string
	closed     bool

	nextSession atomic.Uint64
}

// NewManager 返回插件宿主。
func NewManager(opts Options) *Manager {
	return &Manager{
		opts:       opts.withDefaults(),
		byKind:     map[string]kindEntry{},
		byPlugin:   map[string]Manifest{},
		byTool:     map[toolKey]toolEntry{},
		procs:      map[string]*process{},
		idleTimers: map[string]*time.Timer{},
		sessions:   map[string]int{},
	}
}

// Load 扫描插件根目录。单个插件损坏只记 warning；根目录不可读才返回错误。
func (m *Manager) Load(root string) error {
	list, warnings := NewStore(root).Load()
	for _, warn := range warnings {
		m.log("warn", "skip plugin", "err", warn.Error())
	}
	filtered := make([]Manifest, 0, len(list))
	for _, mf := range list {
		if err := mf.CheckCoreVersion(m.opts.CoreVersion); err != nil {
			m.log("warn", "skip incompatible plugin", "id", mf.ID, "version", mf.Version, "err", err.Error())
			continue
		}
		filtered = append(filtered, mf)
	}
	m.SetManifests(filtered)
	return nil
}

// SetManifests 替换当前插件清单并重建 kind/tool 索引；重复项以先加载的清单为准。
func (m *Manager) SetManifests(list []Manifest) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.manifests = append([]Manifest(nil), list...)
	m.byKind = map[string]kindEntry{}
	m.byPlugin = map[string]Manifest{}
	m.byTool = map[toolKey]toolEntry{}
	for _, mf := range list {
		if old, ok := m.byPlugin[mf.ID]; ok {
			m.log("warn", "duplicate plugin id", "id", mf.ID,
				"kept", old.Version, "skipped", mf.Version)
		} else {
			m.byPlugin[mf.ID] = mf
		}
		for _, tool := range mf.Tools {
			key := toolKey{pluginID: mf.ID, toolID: tool.ID}
			if old, ok := m.byTool[key]; ok {
				m.log("warn", "duplicate plugin tool", "plugin", mf.ID, "tool", tool.ID,
					"kept", old.manifest.Version, "skipped", mf.Version)
				continue
			}
			m.byTool[key] = toolEntry{manifest: mf, tool: tool}
		}
		for _, spec := range mf.Kinds {
			if old, ok := m.byKind[spec.Kind]; ok {
				m.log("warn", "duplicate plugin kind", "kind", spec.Kind,
					"kept", old.manifest.ID, "skipped", mf.ID)
				continue
			}
			caps, serverInfo, stream, err := spec.Capabilities()
			if err != nil {
				m.log("warn", "invalid plugin capabilities", "id", mf.ID, "kind", spec.Kind, "err", err.Error())
				continue
			}
			m.byKind[spec.Kind] = kindEntry{manifest: mf, spec: spec, caps: caps, serverInfo: serverInfo, stream: stream}
		}
	}
}

// Manifests 返回当前清单副本。
func (m *Manager) Manifests() []Manifest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Manifest(nil), m.manifests...)
}

// Tools 返回当前已安装插件声明的工具，按清单顺序。
func (m *Manager) Tools() []ToolRef {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []ToolRef
	for _, mf := range m.manifests {
		kept, ok := m.byPlugin[mf.ID]
		if !ok || kept.Version != mf.Version {
			continue
		}
		for _, tool := range mf.Tools {
			entry, ok := m.byTool[toolKey{pluginID: mf.ID, toolID: tool.ID}]
			if !ok || entry.manifest.Version != mf.Version {
				continue
			}
			out = append(out, ToolRef{
				PluginID: mf.ID, PluginName: mf.Name, Version: mf.Version, Tool: tool,
			})
		}
	}
	return out
}

// RunTool 执行一次插件工具动作。工具没有会话；进程按插件复用，调用结束后
// 按空闲超时释放。输入/输出值上限 8 MiB，超时取 Tool.TimeoutMS。
func (m *Manager) RunTool(ctx context.Context, pluginID, toolID string, p protocol.ToolRunParams) (*protocol.ToolRunResult, error) {
	m.mu.Lock()
	entry, ok := m.byTool[toolKey{pluginID: pluginID, toolID: toolID}]
	m.mu.Unlock()
	if !ok {
		return nil, engine.NewUserError(engine.ErrPluginNotInstalled, pluginID+"/"+toolID)
	}
	if !entry.tool.HasAction(p.ActionID) {
		return nil, engine.NewUserError(engine.ErrUnsupportedCapability, p.ActionID)
	}
	p.ToolID = toolID
	raw, err := json.Marshal(p.Values)
	if err != nil {
		return nil, engine.NewUserError(engine.ErrToolFailed, err.Error())
	}
	if len(raw) > toolui.MaxValuesBytes {
		return nil, engine.NewUserError(engine.ErrToolFailed, "input exceeds 8 MiB")
	}
	timeout := entry.tool.Timeout()
	p.TimeoutMS = timeout.Milliseconds()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	proc, err := m.acquire(ctx, entry.manifest)
	if err != nil {
		return nil, err
	}
	defer m.release(entry.manifest)

	var out protocol.ToolRunResult
	if err := proc.call(ctx, protocol.MethodToolRun, p, &out); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, engine.NewUserError(engine.ErrToolTimeout, "")
		}
		var rpc *protocol.RPCError
		if errors.As(err, &rpc) {
			switch rpc.Code {
			case protocol.CodeUnsupported:
				return nil, engine.NewUserError(engine.ErrUnsupportedCapability, rpc.Message)
			case string(engine.ErrPluginCrashed):
				return nil, engine.NewUserError(engine.ErrPluginCrashed, rpc.Message)
			}
			return nil, engine.NewUserError(engine.ErrToolFailed, rpc.Message)
		}
		return nil, err
	}
	raw, err = json.Marshal(out.Values)
	if err != nil {
		return nil, engine.NewUserError(engine.ErrToolFailed, err.Error())
	}
	if len(raw) > toolui.MaxValuesBytes {
		return nil, engine.NewUserError(engine.ErrToolFailed, "output exceeds 8 MiB")
	}
	return &out, nil
}

// KindMeta 返回某插件 kind 的元数据。
func (m *Manager) KindMeta(kind string) (engine.DriverMeta, bool) {
	m.mu.Lock()
	entry, ok := m.byKind[kind]
	m.mu.Unlock()
	if !ok {
		return engine.DriverMeta{}, false
	}
	meta, err := entry.spec.Meta()
	if err != nil {
		return engine.DriverMeta{}, false
	}
	return meta, true
}

// RegisterAll 把当前清单注册到 engine；重复调用会先移除旧的外部注册。
// 单个 kind 失败只记录并继续，返回聚合错误供启动日志使用。
func (m *Manager) RegisterAll() error {
	m.mu.Lock()
	for _, kind := range m.registered {
		engine.RemoveExternal(kind)
	}
	m.registered = nil
	entries := make([]struct {
		kind  string
		entry kindEntry
	}, 0, len(m.byKind))
	for kind, entry := range m.byKind {
		entries = append(entries, struct {
			kind  string
			entry kindEntry
		}{kind: kind, entry: entry})
	}
	m.mu.Unlock()

	var errs []error
	for _, item := range entries {
		kind := item.kind
		entry := item.entry
		meta, err := entry.spec.Meta()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", kind, err))
			continue
		}
		if err := engine.RegisterExternal(kind, meta, func(p engine.Profile) (engine.Session, error) {
			return m.newSession(kind, p)
		}); err != nil {
			errs = append(errs, err)
			continue
		}
		m.mu.Lock()
		m.registered = append(m.registered, kind)
		m.mu.Unlock()
		m.log("info", "plugin kind registered", "kind", kind, "plugin", entry.manifest.ID, "version", entry.manifest.Version)
	}
	return errors.Join(errs...)
}

func (m *Manager) newSession(kind string, profile engine.Profile) (engine.Session, error) {
	m.mu.Lock()
	entry, ok := m.byKind[kind]
	m.mu.Unlock()
	if !ok {
		return nil, engine.NewUserError(engine.ErrPluginNotInstalled, kind)
	}
	base := &Session{
		manager:  m,
		manifest: entry.manifest,
		profile:  profile,
		caps:     entry.caps,
	}
	s := v2Base{Session: base, serverInfo: entry.serverInfo}
	var health *healthSession
	if entry.caps.Has(engine.CapHealth) {
		health = &healthSession{v2Base: s}
	}
	if entry.caps.Has(engine.CapRecords) {
		records := recordMethods{resourceMethods{v2Base: s}}
		if health != nil {
			base := recordHealthSession{recordMethods: records, HealthReporter: health}
			if entry.spec.ResourceExport {
				return &recordHealthExportSession{recordHealthSession: base}, nil
			}
			return &base, nil
		}
		base := recordSession{recordMethods: records}
		if entry.spec.ResourceExport {
			return &recordExportSession{recordSession: base}, nil
		}
		return &base, nil
	}
	if entry.caps.Has(engine.CapResources) {
		resources := resourceMethods{v2Base: s}
		if health != nil {
			base := resourceHealthSession{resourceMethods: resources, HealthReporter: health}
			if entry.spec.ResourceExport {
				return &resourceHealthExportSession{resourceHealthSession: base}, nil
			}
			return &base, nil
		}
		base := resourceSession{resourceMethods: resources}
		if entry.spec.ResourceExport {
			return &resourceExportSession{resourceSession: base}, nil
		}
		return &base, nil
	}
	catalog := entry.caps&(engine.CapObjects|engine.CapColumns|engine.CapObjectDDL|engine.CapObjectStats|
		engine.CapForeignKeys|engine.CapIndexes|engine.CapExplain|engine.CapExplainAnalyze|
		engine.CapEditableResult) != 0
	if catalog || entry.stream {
		server := &serverInfoSession{Session: base}
		rel := &relationalSession{serverInfoSession: server}
		var out engine.Session = rel
		var expl *explainSession
		if entry.caps.Has(engine.CapExplain) || entry.caps.Has(engine.CapExplainAnalyze) || entry.stream {
			expl = &explainSession{relationalSession: rel}
			out = expl
		}
		if entry.stream {
			stream := &streamSession{explainSession: expl}
			out = stream
			if entry.caps.Has(engine.CapEditableResult) {
				out = &txSession{streamSession: stream}
			}
		}
		return out, nil
	}
	if health != nil {
		return health, nil
	}
	return s, nil
}

// acquire 返回插件守护进程并增加一个会话引用；必要时启动/握手。
func (m *Manager) acquire(ctx context.Context, manifest Manifest) (*process, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, engine.NewUserError(engine.ErrPluginCrashed, "host is closed")
	}
	p := m.procs[manifest.ID]
	if p == nil {
		p = newProcess(m, manifest)
		m.procs[manifest.ID] = p
	}
	m.mu.Unlock()

	if err := p.ensure(ctx); err != nil {
		m.forgetProcess(p)
		return nil, engine.NewUserError(engine.ErrPluginStartFailed, err.Error())
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		p.stop()
		return nil, engine.NewUserError(engine.ErrPluginCrashed, "host is closed")
	}
	if t := m.idleTimers[manifest.ID]; t != nil {
		t.Stop()
		delete(m.idleTimers, manifest.ID)
	}
	m.sessions[manifest.ID]++
	m.mu.Unlock()
	return p, nil
}

func (m *Manager) release(manifest Manifest) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions[manifest.ID] > 0 {
		m.sessions[manifest.ID]--
	}
	if m.sessions[manifest.ID] > 0 || m.closed {
		return
	}
	if m.idleTimers[manifest.ID] != nil {
		return
	}
	id := manifest.ID
	m.idleTimers[id] = time.AfterFunc(m.opts.IdleTimeout, func() { m.shutdownIdle(id) })
}

func (m *Manager) shutdownIdle(id string) {
	m.mu.Lock()
	if m.closed || m.sessions[id] > 0 {
		delete(m.idleTimers, id)
		m.mu.Unlock()
		return
	}
	p := m.procs[id]
	delete(m.procs, id)
	delete(m.idleTimers, id)
	m.mu.Unlock()
	if p != nil {
		p.stop()
	}
}

func (m *Manager) forgetProcess(p *process) {
	m.mu.Lock()
	if m.procs[p.manifest.ID] == p {
		delete(m.procs, p.manifest.ID)
	}
	if t := m.idleTimers[p.manifest.ID]; t != nil {
		t.Stop()
		delete(m.idleTimers, p.manifest.ID)
	}
	m.mu.Unlock()
}

func (m *Manager) processExited(p *process) {
	m.forgetProcess(p)
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		m.log("debug", "plugin stopped", "id", p.manifest.ID)
		return
	}
	m.log("warn", "plugin exited", "id", p.manifest.ID)
}

// StopPlugin 停止某插件的守护进程，供安装/升级/卸载后重新加载使用。
// 正在使用该插件的会话随后会收到进程退出错误。
func (m *Manager) StopPlugin(id string) {
	m.mu.Lock()
	p := m.procs[id]
	delete(m.procs, id)
	if t := m.idleTimers[id]; t != nil {
		t.Stop()
		delete(m.idleTimers, id)
	}
	m.mu.Unlock()
	if p != nil {
		p.stop()
	}
}

// Close 停止所有插件进程。
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	procs := make([]*process, 0, len(m.procs))
	for _, p := range m.procs {
		procs = append(procs, p)
	}
	m.procs = map[string]*process{}
	for _, t := range m.idleTimers {
		t.Stop()
	}
	m.idleTimers = map[string]*time.Timer{}
	m.mu.Unlock()
	for _, p := range procs {
		p.stop()
	}
}

func (m *Manager) log(level, msg string, kv ...any) {
	if m.opts.Logf != nil {
		m.opts.Logf(level, msg, kv...)
	}
}
