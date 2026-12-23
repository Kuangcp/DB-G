package app

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"db-g/engine"
	"db-g/plugin"
	"db-g/plugin/protocol"
	"db-g/toolui"
)

// PluginVersion 是一个已安装的插件版本。
type PluginVersion struct {
	Version string
	Dir     string
	Active  bool
}

// PluginInfo 是插件中心展示的已安装插件。
type PluginInfo struct {
	ID       string
	Name     string
	Version  string
	Dir      string
	Kinds    []string
	Tools    []string
	Versions []PluginVersion
}

// PluginTool 是一个已安装工具，供 UI 打开标签与调用。
type PluginTool struct {
	PluginID   string
	PluginName string
	Version    string
	Tool       toolui.Tool
}

// PluginOffer 是目录中当前平台可安装的一个版本。
type PluginOffer struct {
	ID          string
	Name        string
	Description string
	Version     string
	Target      string
	Size        int64
	Installed   bool
	Update      bool
}

// PluginService 把插件管理器、安装器、目录客户端与插件设置串起来。
type PluginService struct {
	Root        string
	Manager     *plugin.Manager
	Installer   *plugin.Installer
	CatalogURL  string
	CoreVersion string

	prefsPath   string
	TrustedKeys []ed25519.PublicKey
	HTTPClient  *http.Client
	AllowHTTP   bool // 测试/开发目录；默认只接受 HTTPS
}

// NewPluginService 创建插件服务；plugins.json 与 plugins/ 都在 configDir 下。
func NewPluginService(configDir, coreVersion string) *PluginService {
	root := filepath.Join(configDir, "plugins")
	prefsPath := filepath.Join(configDir, "plugins.json")
	prefs, _ := LoadPluginPrefs(prefsPath)
	if strings.TrimSpace(prefs.CatalogURL) == "" {
		prefs.CatalogURL = strings.TrimSpace(os.Getenv("DBG_PLUGIN_CATALOG"))
	}
	if strings.TrimSpace(prefs.CatalogURL) == "" {
		prefs.CatalogURL = plugin.OfficialCatalogURL
	}
	keys := plugin.OfficialTrustedKeys()
	if raw := strings.TrimSpace(os.Getenv("DBG_PLUGIN_TRUSTED_KEYS")); raw != "" {
		extra, err := plugin.ParseTrustedKeys(raw)
		if err != nil {
			LogWarn("plugin", "invalid trusted keys", "err", err.Error())
		} else {
			keys = append(keys, extra...)
		}
	}
	s := &PluginService{
		Root:        root,
		Installer:   plugin.NewInstaller(root),
		CatalogURL:  prefs.CatalogURL,
		CoreVersion: coreVersion,
		prefsPath:   prefsPath,
		TrustedKeys: keys,
		HTTPClient:  &http.Client{Timeout: 60 * time.Second},
	}
	s.Manager = plugin.NewManager(plugin.Options{
		CoreVersion: coreVersion,
		Logf: func(level, msg string, kv ...any) {
			switch level {
			case "debug":
				LogDebug("plugin", msg, kv...)
			case "warn":
				LogWarn("plugin", msg, kv...)
			case "error":
				LogError("plugin", msg, kv...)
			default:
				LogInfo("plugin", msg, kv...)
			}
		},
	})
	return s
}

// Start 加载已安装插件并注册到 engine。
func (s *PluginService) Start() error {
	if err := s.Manager.Load(s.Root); err != nil {
		return err
	}
	return s.Manager.RegisterAll()
}

// Close 停止所有插件进程。
func (s *PluginService) Close() {
	if s.Manager != nil {
		s.Manager.Close()
	}
}

// Installed 返回已安装插件。
func (s *PluginService) Installed() []PluginInfo {
	manifests := s.Manager.Manifests()
	out := make([]PluginInfo, 0, len(manifests))
	store := plugin.NewStore(s.Root)
	for _, m := range manifests {
		info := PluginInfo{ID: m.ID, Name: m.Name, Version: m.Version, Dir: m.Dir}
		for _, k := range m.Kinds {
			info.Kinds = append(info.Kinds, k.Kind)
		}
		for _, t := range m.Tools {
			info.Tools = append(info.Tools, t.ID)
		}
		versions, active := store.Versions(m.ID)
		for _, v := range versions {
			info.Versions = append(info.Versions, PluginVersion{
				Version: v.Version, Dir: v.Dir, Active: v.Version == active,
			})
		}
		out = append(out, info)
	}
	return out
}

// Tools 返回已安装插件声明的全部工具。
func (s *PluginService) Tools() []PluginTool {
	if s.Manager == nil {
		return nil
	}
	refs := s.Manager.Tools()
	out := make([]PluginTool, 0, len(refs))
	for _, ref := range refs {
		out = append(out, PluginTool{
			PluginID: ref.PluginID, PluginName: ref.PluginName,
			Version: ref.Version, Tool: ref.Tool,
		})
	}
	return out
}

// RunTool 执行一次工具动作，返回要回写 UI 的值。
func (s *PluginService) RunTool(ctx context.Context, pluginID, toolID, actionID string, values map[string]any) (map[string]any, error) {
	if s.Manager == nil {
		return nil, engine.NewUserError(engine.ErrPluginNotInstalled, pluginID)
	}
	out, err := s.Manager.RunTool(ctx, pluginID, toolID, protocol.ToolRunParams{
		ActionID: actionID, Values: values,
	})
	if err != nil {
		return nil, err
	}
	return out.Values, nil
}

// SetCatalogURL 保存目录 URL。
func (s *PluginService) SetCatalogURL(raw string) error {
	raw = strings.TrimSpace(raw)
	prefs, _ := LoadPluginPrefs(s.prefsPath)
	prefs.CatalogURL = raw
	if err := SavePluginPrefs(s.prefsPath, prefs); err != nil {
		return err
	}
	s.CatalogURL = raw
	return nil
}

// Refresh 拉取目录并返回当前平台可安装的版本。
func (s *PluginService) Refresh(ctx context.Context) ([]PluginOffer, error) {
	cat, err := s.catalog(ctx)
	if err != nil {
		return nil, err
	}
	installed := map[string]string{}
	for _, info := range s.Installed() {
		installed[info.ID] = info.Version
	}
	var out []PluginOffer
	for _, p := range cat.Plugins {
		_, v, art, ok := cat.Pick(p.ID, runtime.GOOS, runtime.GOARCH)
		if !ok {
			continue
		}
		if err := (plugin.Manifest{Engines: v.Engines}).CheckCoreVersion(s.CoreVersion); err != nil {
			continue
		}
		current, has := installed[p.ID]
		out = append(out, PluginOffer{
			ID: p.ID, Name: p.Name, Description: p.Description,
			Version: v.Version, Target: art.OS + "/" + art.Arch, Size: art.Size,
			Installed: has && current == v.Version,
			Update:    has && compareVersion(v.Version, current) > 0,
		})
	}
	return out, nil
}

// InstallOffer 下载目录中的指定版本并安装。
func (s *PluginService) InstallOffer(ctx context.Context, id, version string) (PluginInfo, error) {
	return s.InstallOfferProgress(ctx, id, version, nil)
}

// InstallOfferProgress 与 InstallOffer 相同，另外上报下载进度。
func (s *PluginService) InstallOfferProgress(ctx context.Context, id, version string, progress func(downloaded, total int64)) (PluginInfo, error) {
	cat, err := s.catalog(ctx)
	if err != nil {
		return PluginInfo{}, err
	}
	_, v, art, ok := cat.PickVersion(id, version, runtime.GOOS, runtime.GOARCH)
	if !ok {
		return PluginInfo{}, fmt.Errorf("plugin: %s %s has no artifact for %s/%s", id, version, runtime.GOOS, runtime.GOARCH)
	}
	if err := (plugin.Manifest{Engines: v.Engines}).CheckCoreVersion(s.CoreVersion); err != nil {
		return PluginInfo{}, fmt.Errorf("plugin: %s %s: %w", id, version, err)
	}
	// 回滚后目录里的最新版本可能已经安装在磁盘上；此时“更新”只是切回该版本。
	if s.hasVersion(id, version) {
		return s.Activate(id, version)
	}
	previous := s.info(id).Version
	file, err := s.catalogClient().DownloadWithProgress(ctx, art, s.Root, progress)
	if err != nil {
		return PluginInfo{}, err
	}
	defer os.Remove(file)
	m, err := s.Installer.InstallFile(file, plugin.InstallOptions{})
	if err != nil {
		return PluginInfo{}, err
	}
	if m.ID != id || m.Version != version {
		_ = os.RemoveAll(m.Dir)
		return PluginInfo{}, fmt.Errorf("plugin: downloaded package is %s@%s, expected %s@%s", m.ID, m.Version, id, version)
	}
	s.Manager.StopPlugin(id)
	if err := s.reload(); err != nil {
		s.restoreActive(id, previous)
		return PluginInfo{}, err
	}
	LogInfo("plugin", "installed", "id", id, "version", version, "size", art.Size)
	return s.info(id), nil
}

// InstallFile 安装本地 .dbgp（开发/离线包，允许无 checksums）。
func (s *PluginService) InstallFile(path string) (PluginInfo, error) {
	previousVersions := map[string]string{}
	for _, info := range s.Installed() {
		previousVersions[info.ID] = info.Version
	}
	m, err := s.Installer.InstallFile(path, plugin.InstallOptions{AllowUnsigned: true})
	if err != nil {
		return PluginInfo{}, err
	}
	if err := m.CheckCoreVersion(s.CoreVersion); err != nil {
		_ = os.RemoveAll(m.Dir)
		return PluginInfo{}, err
	}
	previous := previousVersions[m.ID]
	s.Manager.StopPlugin(m.ID)
	if err := s.reload(); err != nil {
		s.restoreActive(m.ID, previous)
		return PluginInfo{}, err
	}
	LogInfo("plugin", "installed from file", "id", m.ID, "version", m.Version, "path", path)
	return s.info(m.ID), nil
}

// Activate 切换插件的 active 版本（版本回滚/切回）。
func (s *PluginService) Activate(id, version string) (PluginInfo, error) {
	previous := s.info(id).Version
	if _, err := s.Installer.SetActive(id, version); err != nil {
		return PluginInfo{}, err
	}
	s.Manager.StopPlugin(id)
	if err := s.reload(); err != nil {
		s.restoreActive(id, previous)
		return PluginInfo{}, err
	}
	LogInfo("plugin", "activated", "id", id, "version", version)
	return s.info(id), nil
}

// Uninstall 删除插件的全部版本并重新注册。
func (s *PluginService) Uninstall(id string) error {
	s.Manager.StopPlugin(id)
	removed, err := s.Installer.Uninstall(id)
	if err != nil {
		return err
	}
	if !removed {
		return fmt.Errorf("plugin: %s is not installed", id)
	}
	if err := s.reload(); err != nil {
		return err
	}
	LogInfo("plugin", "uninstalled", "id", id)
	return nil
}

func (s *PluginService) restoreActive(id, version string) {
	if version == "" {
		return
	}
	if _, err := s.Installer.SetActive(id, version); err != nil {
		LogWarn("plugin", "restore active failed", "id", id, "version", version, "err", err.Error())
		return
	}
	if err := s.reload(); err != nil {
		LogWarn("plugin", "reload restored active failed", "id", id, "version", version, "err", err.Error())
	}
}

func (s *PluginService) reload() error {
	if err := s.Manager.Load(s.Root); err != nil {
		return err
	}
	return s.Manager.RegisterAll()
}

func (s *PluginService) hasVersion(id, version string) bool {
	for _, info := range s.Installed() {
		if info.ID != id {
			continue
		}
		for _, v := range info.Versions {
			if v.Version == version {
				return true
			}
		}
	}
	return false
}

func (s *PluginService) info(id string) PluginInfo {
	for _, info := range s.Installed() {
		if info.ID == id {
			return info
		}
	}
	return PluginInfo{}
}

func (s *PluginService) catalog(ctx context.Context) (*plugin.Catalog, error) {
	return s.catalogClient().Fetch(ctx)
}

func (s *PluginService) catalogClient() *plugin.CatalogClient {
	return &plugin.CatalogClient{
		URL:         s.CatalogURL,
		HTTPClient:  s.HTTPClient,
		TrustedKeys: s.TrustedKeys,
		AllowHTTP:   s.AllowHTTP,
	}
}

func compareVersion(a, b string) int {
	parse := func(v string) []int {
		v = strings.TrimPrefix(strings.TrimSpace(v), "v")
		if i := strings.IndexAny(v, "-+"); i >= 0 {
			v = v[:i]
		}
		var out []int
		for _, f := range strings.Split(v, ".") {
			n := 0
			for _, r := range f {
				if r < '0' || r > '9' {
					break
				}
				n = n*10 + int(r-'0')
			}
			out = append(out, n)
		}
		return out
	}
	pa, pb := parse(a), parse(b)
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
