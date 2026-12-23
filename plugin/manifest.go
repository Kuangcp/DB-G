// Package plugin 是 sidecar 插件的宿主：清单、安装目录扫描、进程生命周期、
// JSONL RPC 与 engine.Session 适配。它只依赖 engine、toolui 与标准库，不 import app/ui/mygo。
package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"db-g/engine"
	"db-g/toolui"

	"db-g/plugin/protocol"
)

// ManifestVersion 是当前插件清单版本。v2 只声明 kinds；v3 增加 tools[]，
// 允许“只有工具、没有数据源”的插件。宿主同时接受 v2 与 v3。
const (
	MinManifestVersion = 2
	ManifestVersion    = 3
)

// Manifest 是插件包内的 manifest.json。一个包只服务一个平台。
type Manifest struct {
	ManifestVersion int           `json:"manifestVersion"`
	ID              string        `json:"id"`
	Name            string        `json:"name"`
	Description     string        `json:"description,omitempty"`
	Version         string        `json:"version"`
	Protocol        int           `json:"protocol"`
	Engines         Engines       `json:"engines"`
	Source          string        `json:"source,omitempty"`
	Homepage        string        `json:"homepage,omitempty"`
	License         string        `json:"license,omitempty"`
	Icon            string        `json:"icon,omitempty"`
	Entrypoint      string        `json:"entrypoint"`
	Kinds           []KindSpec    `json:"kinds,omitempty"`
	Tools           []toolui.Tool `json:"tools,omitempty"`
	Permissions     []string      `json:"permissions,omitempty"`
	Target          Target        `json:"target,omitempty"`

	// Dir 是清单所在版本目录，不来自 JSON。
	Dir string `json:"-"`
}

// Engines 是插件要求的宿主版本范围。
type Engines struct {
	DBG string `json:"db-g,omitempty"`
}

// Target 是插件包目标平台；空表示未声明。
type Target struct {
	OS   string `json:"os,omitempty"`
	Arch string `json:"arch,omitempty"`
}

// KindSpec 是一个插件数据源的展示/能力声明。
type KindSpec struct {
	Kind                    string             `json:"kind"`
	Label                   string             `json:"label,omitempty"`
	Order                   int                `json:"order,omitempty"`
	Family                  string             `json:"family,omitempty"`
	Dialect                 string             `json:"dialect,omitempty"`
	Quote                   string             `json:"quote,omitempty"` // double（默认）/ backtick
	DefaultPort             int                `json:"defaultPort,omitempty"`
	DefaultProtocol         string             `json:"defaultProtocol,omitempty"`
	Protocols               []string           `json:"protocols,omitempty"`
	ProtocolPorts           map[string]int     `json:"protocolPorts,omitempty"`
	NoDatabase              bool               `json:"noDatabase,omitempty"`
	LocalFile               bool               `json:"localFile,omitempty"`
	AllowMissingFile        bool               `json:"allowMissingFile,omitempty"`
	DSNOptions              bool               `json:"dsnOptions,omitempty"`
	NoSchema                bool               `json:"noSchema,omitempty"`
	CountExpr               string             `json:"countExpr,omitempty"`
	ObjectTypes             []string           `json:"objectTypes,omitempty"`
	Caps                    []string           `json:"caps,omitempty"`
	Monitor                 bool               `json:"monitor,omitempty"`
	Dump                    bool               `json:"dump,omitempty"`
	ResourceExport          bool               `json:"resourceExport,omitempty"`
	TableDDLIncludesIndexes bool               `json:"tableDDLIncludesIndexes,omitempty"`
	Console                 string             `json:"console,omitempty"` // sql（默认）/ commands / document / requests / none
	QueryLabel              string             `json:"queryLabel,omitempty"`
	QuerySyntax             string             `json:"querySyntax,omitempty"` // sql/json/text
	Fields                  []engine.ConnField `json:"fields,omitempty"`
	ExtraFields             []engine.ConnField `json:"extraFields,omitempty"`
	Icon                    *engine.IconSpec   `json:"icon,omitempty"`
	BrandColor              string             `json:"brandColor,omitempty"` // #RRGGBB
}

// Validate 检查清单的基本合法性；dir 非空时同时检查 entrypoint 是目录内的普通文件。
func (m *Manifest) Validate(dir string) error {
	if m.ManifestVersion < MinManifestVersion || m.ManifestVersion > ManifestVersion {
		return fmt.Errorf("manifestVersion = %d, want %d..%d", m.ManifestVersion, MinManifestVersion, ManifestVersion)
	}
	if strings.TrimSpace(m.ID) == "" {
		return errors.New("manifest id is empty")
	}
	if strings.TrimSpace(m.Name) == "" {
		return errors.New("manifest name is empty")
	}
	if strings.TrimSpace(m.Version) == "" {
		return errors.New("manifest version is empty")
	}
	if m.Protocol != protocol.ProtocolVersion {
		return fmt.Errorf("protocol = %d, want %d", m.Protocol, protocol.ProtocolVersion)
	}
	if m.Target.OS != "" && m.Target.OS != runtime.GOOS {
		return fmt.Errorf("target os = %q, host is %q", m.Target.OS, runtime.GOOS)
	}
	if m.Target.Arch != "" && m.Target.Arch != runtime.GOARCH && !(runtime.GOOS == "darwin" && m.Target.Arch == "universal") {
		return fmt.Errorf("target arch = %q, host is %q", m.Target.Arch, runtime.GOARCH)
	}
	if m.Entrypoint == "" {
		return errors.New("entrypoint is empty")
	}
	if !filepath.IsLocal(m.Entrypoint) {
		return fmt.Errorf("entrypoint %q escapes plugin directory", m.Entrypoint)
	}
	if m.ManifestVersion == MinManifestVersion && len(m.Tools) > 0 {
		return errors.New("tools require manifestVersion 3")
	}
	if len(m.Kinds) == 0 && len(m.Tools) == 0 {
		return errors.New("manifest declares no kinds or tools")
	}
	seen := map[string]bool{}
	for i := range m.Kinds {
		if err := m.Kinds[i].validate(); err != nil {
			return fmt.Errorf("kind %q: %w", m.Kinds[i].Kind, err)
		}
		if seen[m.Kinds[i].Kind] {
			return fmt.Errorf("duplicate kind %q", m.Kinds[i].Kind)
		}
		seen[m.Kinds[i].Kind] = true
	}
	seenTool := make(map[string]bool, len(m.Tools))
	for i := range m.Tools {
		if err := m.Tools[i].Validate(); err != nil {
			return err
		}
		if err := validateIcon(m.Tools[i].Icon, ""); err != nil {
			return fmt.Errorf("tool %q: %w", m.Tools[i].ID, err)
		}
		if seenTool[m.Tools[i].ID] {
			return fmt.Errorf("duplicate tool %q", m.Tools[i].ID)
		}
		seenTool[m.Tools[i].ID] = true
	}
	if dir != "" {
		if err := checkEntrypoint(dir, m.Entrypoint); err != nil {
			return err
		}
	}
	return nil
}

func (k *KindSpec) validate() error {
	if strings.TrimSpace(k.Kind) == "" {
		return errors.New("kind is empty")
	}
	switch k.Quote {
	case "", "double", "backtick":
	default:
		return fmt.Errorf("unknown quote style %q", k.Quote)
	}
	switch k.Console {
	case "", "sql", "commands", "document", "requests", "none":
	default:
		return fmt.Errorf("unknown console syntax %q", k.Console)
	}
	switch k.QuerySyntax {
	case "", "sql", "json", "text":
	default:
		return fmt.Errorf("unknown query syntax %q", k.QuerySyntax)
	}
	var caps engine.Capabilities
	stream := false
	for _, name := range k.Caps {
		switch name {
		case "server-info":
			continue
		case "stream":
			stream = true
			continue
		}
		bit, ok := engine.CapabilityByName(name)
		if !ok {
			return fmt.Errorf("unknown capability %q", name)
		}
		caps |= bit
		switch bit {
		case engine.CapFetchMore, engine.CapSQLCompletion, engine.CapEditableResult,
			engine.CapExplain, engine.CapExplainAnalyze, engine.CapObjects,
			engine.CapColumns, engine.CapObjectDDL, engine.CapObjectStats,
			engine.CapForeignKeys, engine.CapIndexes,
			engine.CapResources, engine.CapRecords, engine.CapHealth:
		case engine.CapKeys, engine.CapKeyEdit:
			return fmt.Errorf("capability %q is not supported by this host yet", name)
		default:
			return fmt.Errorf("capability %q is not supported by this host", name)
		}
	}
	if caps.Has(engine.CapRecords) && !caps.Has(engine.CapResources) {
		return errors.New("capability records requires resources")
	}
	if k.ResourceExport && !caps.Has(engine.CapResources) {
		return errors.New("resourceExport requires resources capability")
	}
	if caps.Has(engine.CapEditableResult) && !stream {
		return errors.New("capability editable-result requires stream")
	}
	catalog := caps&(engine.CapObjects|engine.CapColumns|engine.CapObjectDDL|engine.CapObjectStats|
		engine.CapForeignKeys|engine.CapIndexes|engine.CapExplain|engine.CapExplainAnalyze|
		engine.CapEditableResult) != 0
	if catalog && (caps.Has(engine.CapResources) || caps.Has(engine.CapRecords) || caps.Has(engine.CapHealth)) {
		return errors.New("relational and resource capabilities cannot be mixed yet")
	}
	if stream && !catalog {
		return errors.New("capability stream requires a relational session")
	}
	if err := validateFields(k.Fields); err != nil {
		return err
	}
	if err := validateFields(k.ExtraFields); err != nil {
		return err
	}
	seenField := make(map[string]bool, len(k.Fields)+len(k.ExtraFields))
	for _, f := range append(append([]engine.ConnField(nil), k.Fields...), k.ExtraFields...) {
		if seenField[f.Key] {
			return fmt.Errorf("duplicate field key %q across fields and extraFields", f.Key)
		}
		seenField[f.Key] = true
	}
	if err := validateIcon(k.Icon, k.BrandColor); err != nil {
		return err
	}
	for _, name := range k.ObjectTypes {
		if _, ok := parseObjectKind(name); !ok {
			return fmt.Errorf("unknown object type %q", name)
		}
	}
	return nil
}

var (
	connFieldKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	iconPathPattern     = regexp.MustCompile(`^[MmLlHhVvCcSsQqTtAaZz0-9eE+\-.,\s]*$`)
	brandColorPattern   = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
)

func validateFields(fields []engine.ConnField) error {
	seen := make(map[string]bool, len(fields))
	for i := range fields {
		f := &fields[i]
		if !connFieldKeyPattern.MatchString(f.Key) {
			return fmt.Errorf("field key %q must match [a-z][a-z0-9_]*", f.Key)
		}
		if seen[f.Key] {
			return fmt.Errorf("duplicate field key %q", f.Key)
		}
		seen[f.Key] = true
		if strings.TrimSpace(f.Label) == "" {
			return fmt.Errorf("field %q has empty label", f.Key)
		}
		switch f.Type {
		case engine.FieldText, engine.FieldSecret, engine.FieldNumber, engine.FieldBool,
			engine.FieldSelect, engine.FieldFile, engine.FieldTextarea:
		default:
			return fmt.Errorf("field %q has unknown type %q", f.Key, f.Type)
		}
		if f.Type == engine.FieldSelect && len(f.Options) == 0 {
			return fmt.Errorf("select field %q needs options", f.Key)
		}
		switch f.Width {
		case "", "full", "half":
		default:
			return fmt.Errorf("field %q has unknown width %q", f.Key, f.Width)
		}
	}
	for i := range fields {
		cond := fields[i].VisibleWhen
		if cond == nil {
			continue
		}
		if !seen[cond.Key] {
			return fmt.Errorf("field %q visibleWhen references unknown field %q", fields[i].Key, cond.Key)
		}
	}
	return nil
}

func validateIcon(icon *engine.IconSpec, color string) error {
	if icon != nil {
		parts := strings.Fields(icon.ViewBox)
		if len(parts) != 4 {
			return fmt.Errorf("icon viewBox %q must have four numbers", icon.ViewBox)
		}
		for _, part := range parts {
			if _, err := strconv.ParseFloat(part, 32); err != nil {
				return fmt.Errorf("icon viewBox %q is not numeric", icon.ViewBox)
			}
		}
		if strings.TrimSpace(icon.Path) == "" {
			return errors.New("icon path is empty")
		}
		if !iconPathPattern.MatchString(icon.Path) {
			return errors.New("icon path contains unsupported characters")
		}
		if icon.Stroke < 0 {
			return errors.New("icon stroke must be >= 0")
		}
	}
	if color != "" && !brandColorPattern.MatchString(color) {
		return fmt.Errorf("brandColor %q must be #RRGGBB", color)
	}
	return nil
}

func checkEntrypoint(dir, entry string) error {
	path := filepath.Join(dir, entry)
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("entrypoint: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("entrypoint must not be a symlink")
	}
	if !info.Mode().IsRegular() {
		return errors.New("entrypoint is not a regular file")
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil || !filepath.IsLocal(rel) {
		return errors.New("entrypoint escapes plugin directory")
	}
	return nil
}

// Meta 把清单中的 kind 转成 engine.DriverMeta。quote 在这里落成函数，
// 因为 manifest 不能传函数。
func (k KindSpec) Meta() (engine.DriverMeta, error) {
	meta := engine.DriverMeta{
		Kind:                    k.Kind,
		Order:                   k.Order,
		Label:                   k.Label,
		DefaultPort:             k.DefaultPort,
		DefaultProtocol:         k.DefaultProtocol,
		Protocols:               append([]string(nil), k.Protocols...),
		ProtocolPorts:           cloneIntMap(k.ProtocolPorts),
		NoDatabase:              k.NoDatabase,
		LocalFile:               k.LocalFile,
		AllowMissingFile:        k.AllowMissingFile,
		DSNOptions:              k.DSNOptions,
		NoSchema:                k.NoSchema,
		CountExpr:               k.CountExpr,
		Monitor:                 k.Monitor,
		Dump:                    k.Dump,
		ResourceExport:          k.ResourceExport,
		TableDDLIncludesIndexes: k.TableDDLIncludesIndexes,
		QueryLabel:              k.QueryLabel,
		QuerySyntax:             k.QuerySyntax,
		Fields:                  append([]engine.ConnField(nil), k.Fields...),
		ExtraFields:             append([]engine.ConnField(nil), k.ExtraFields...),
		Icon:                    k.Icon,
		BrandColor:              k.BrandColor,
	}
	switch k.Console {
	case "commands":
		meta.Console = engine.SyntaxCommands
	case "document":
		meta.Console = engine.SyntaxDocument
	case "requests":
		meta.Console = engine.SyntaxRequests
	case "none":
		meta.Console = engine.SyntaxNone
	}
	caps, _, _, err := k.Capabilities()
	if err != nil {
		return engine.DriverMeta{}, err
	}
	meta.Caps = caps
	switch k.Quote {
	case "backtick":
		meta.QuoteIdent = func(s string) string {
			return "`" + strings.ReplaceAll(s, "`", "``") + "`"
		}
	default:
		meta.QuoteIdent = engine.QuoteIdentFunc(k.Kind)
	}
	if len(k.ObjectTypes) > 0 {
		for _, name := range k.ObjectTypes {
			kind, ok := parseObjectKind(name)
			if !ok {
				return engine.DriverMeta{}, fmt.Errorf("unknown object type %q", name)
			}
			meta.ObjectTypes = append(meta.ObjectTypes, engine.ObjectType{Kind: kind, DDL: true})
		}
	}
	return meta, nil
}

func cloneIntMap(in map[string]int) map[string]int {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]int, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func parseObjectKind(name string) (engine.ObjectKind, bool) {
	switch name {
	case "table":
		return engine.ObjectTable, true
	case "view":
		return engine.ObjectView, true
	case "index":
		return engine.ObjectIndex, true
	case "trigger":
		return engine.ObjectTrigger, true
	case "function":
		return engine.ObjectFunction, true
	case "procedure":
		return engine.ObjectProcedure, true
	case "sequence":
		return engine.ObjectSequence, true
	case "event":
		return engine.ObjectEvent, true
	case "materialized-view":
		return engine.ObjectMaterializedView, true
	case "dictionary":
		return engine.ObjectDictionary, true
	}
	return 0, false
}

// Capabilities 返回 manifest 声明的能力位；server-info/stream 是接口特性，
// 不是 engine 能力位，单独返回。
func (k KindSpec) Capabilities() (caps engine.Capabilities, serverInfo, stream bool, err error) {
	for _, name := range k.Caps {
		switch name {
		case "server-info":
			serverInfo = true
		case "stream":
			stream = true
		default:
			bit, ok := engine.CapabilityByName(name)
			if !ok {
				return 0, false, false, fmt.Errorf("unknown capability %q", name)
			}
			caps |= bit
		}
	}
	return caps, serverInfo, stream, nil
}

// CheckCoreVersion 检查清单的 engines.db-g；当前只支持 ">=x.y.z" 与空。
func (m Manifest) CheckCoreVersion(core string) error {
	rangeText := strings.TrimSpace(m.Engines.DBG)
	if rangeText == "" {
		return nil
	}
	if !strings.HasPrefix(rangeText, ">=") {
		return fmt.Errorf("unsupported engine range %q", rangeText)
	}
	want := strings.TrimSpace(strings.TrimPrefix(rangeText, ">="))
	// 开发构建的版本是 dev / dev-<rev>，不是可比较的 semver；不要在 go run 时
	// 把插件挡在门外。发布构建注入 1.2.3 形式后仍会正常比较。
	if core == "" || !semverValid(core) {
		return nil
	}
	if !semverValid(want) {
		return fmt.Errorf("unsupported engine version %q", want)
	}
	if compareVersion(core, want) < 0 {
		return fmt.Errorf("plugin requires db-g %s, current %s", rangeText, core)
	}
	return nil
}

// semverValid 只接受 x / x.y / x.y.z（可带 -prerelease / +build）。dev、commit
// hash 等开发版本返回 false，CheckCoreVersion 会跳过比较。
func semverValid(v string) bool {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	if v == "" {
		return false
	}
	for _, part := range strings.Split(v, ".") {
		if part == "" {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

func compareVersion(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return 0
}

func versionParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	fields := strings.Split(v, ".")
	out := make([]int, 0, len(fields))
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil {
			n = 0
		}
		out = append(out, n)
	}
	return out
}

// sortManifests 按 ID、版本排序，便于稳定测试与注册顺序。
func sortManifests(list []Manifest) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].ID != list[j].ID {
			return list[i].ID < list[j].ID
		}
		return compareVersion(list[i].Version, list[j].Version) < 0
	})
}
