package app

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"db-g/locales"
)

// DBeaver 工作区导入：读取 General/.dbeaver/data-sources*.json 的文件夹与连接，
// 并尝试解密 credentials-config.json 里的账号密码。SQL 脚本/控制台不导入。
const (
	maxDBeaverDataSources = 16 << 20
	maxDBeaverCredentials = 8 << 20
)

// dbeaverKey 是 DBeaver Community 默认安全存储的硬编码 AES-128 密钥。
// 来源：DefaultSecureStorage.LOCAL_KEY_CACHE（Apache-2.0）。
var dbeaverKey = []byte{
	0xba, 0xbb, 0x4a, 0x9f, 0x77, 0x4a, 0xb8, 0x53,
	0xc9, 0x6c, 0x2d, 0x65, 0x3d, 0xfe, 0x54, 0x4a,
}

type flexString string

// UnmarshalJSON 接受字符串或数字：DBeaver 的 port 两种写法都出现过。
func (s *flexString) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		*s = ""
		return nil
	}
	if data[0] == '"' {
		var v string
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
		*s = flexString(v)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	*s = flexString(n.String())
	return nil
}

type dbeaverConfiguration struct {
	Host              string                    `json:"host"`
	Port              flexString                `json:"port"`
	Database          string                    `json:"database"`
	Server            string                    `json:"server"`
	URL               string                    `json:"url"`
	ConfigurationType string                    `json:"configurationType"`
	User              string                    `json:"user"`
	Password          string                    `json:"password"`
	Properties        map[string]any            `json:"properties"`
	AuthProperties    map[string]any            `json:"auth-properties"`
	Handlers          map[string]dbeaverHandler `json:"handlers"`
}

type dbeaverHandler struct {
	Type       string         `json:"type"`
	Enabled    bool           `json:"enabled"`
	Properties map[string]any `json:"properties"`
}

type dbeaverConnection struct {
	Provider      string               `json:"provider"`
	Driver        string               `json:"driver"`
	Name          string               `json:"name"`
	Folder        string               `json:"folder"`
	Configuration dbeaverConfiguration `json:"configuration"`
}

type dbeaverDataSourcesFile struct {
	Folders     map[string]map[string]any    `json:"folders"`
	Connections map[string]dbeaverConnection `json:"connections"`
}

type dbeaverCredential struct {
	User         string `json:"user"`
	Password     string `json:"password"`
	UserName     string `json:"userName"`
	UserPassword string `json:"userPassword"`
}

type dbeaverCredentialEntry struct {
	Connection dbeaverCredential `json:"#connection"`
}

// DBeaverSource 是解析出来的一条连接；Profile.ID 留空，Apply 时生成。
type DBeaverSource struct {
	FolderPath      string
	Profile         ConnProfile
	MissingPassword bool
}

// DBeaverPlan 是解析结果：空文件夹与连接分开保存，建立文件夹时统一按路径落盘。
type DBeaverPlan struct {
	FolderPaths []string
	Sources     []DBeaverSource
	Unsupported []string // 名称：驱动
	Warnings    []string
}

// DBeaverReport 是 Apply 的结果。
type DBeaverReport struct {
	Added              int
	Duplicates         int
	MissingPassword    int
	Unsupported        int
	UnsupportedDetails []string
	Warnings           []string
}

// ParseDBeaverWorkspace 解析一个 DBeaver 工作区；不修改连接库。
// path 可以是 DBeaverData、workspace6、General 或 .dbeaver 目录。
func ParseDBeaverWorkspace(path string) (DBeaverPlan, error) {
	var plan DBeaverPlan
	meta, projectDir, err := resolveDBeaverWorkspace(path)
	if err != nil {
		return plan, err
	}
	files, _ := filepath.Glob(filepath.Join(meta, "data-sources*.json"))
	if len(files) == 0 {
		return plan, errors.New(locales.DbeaverWorkspaceMissing())
	}
	sort.Slice(files, func(i, j int) bool {
		bi, bj := filepath.Base(files[i]) == "data-sources.json", filepath.Base(files[j]) == "data-sources.json"
		if bi != bj {
			return bi
		}
		return files[i] < files[j]
	})

	conns := map[string]dbeaverConnection{}
	folderPaths := map[string]bool{}
	for _, path := range files {
		data, err := readLimited(path, maxDBeaverDataSources)
		if err != nil {
			if path == files[0] {
				return plan, errors.New(locales.DbeaverReadFailed(filepath.Base(path), err.Error()))
			}
			plan.Warnings = append(plan.Warnings, locales.DbeaverReadFailed(filepath.Base(path), err.Error()))
			continue
		}
		var doc dbeaverDataSourcesFile
		if err := json.Unmarshal(data, &doc); err != nil {
			if path == files[0] {
				return plan, errors.New(locales.DbeaverReadFailed(filepath.Base(path), err.Error()))
			}
			plan.Warnings = append(plan.Warnings, locales.DbeaverReadFailed(filepath.Base(path), err.Error()))
			continue
		}
		for key, value := range doc.Folders {
			if p := dbeaverFolderPath(key, value); p != "" {
				folderPaths[p] = true
			}
		}
		for id, c := range doc.Connections {
			conns[id] = c
			if p := cleanDBeaverFolderPath(c.Folder); p != "" {
				folderPaths[p] = true
			}
		}
	}
	if len(conns) == 0 && len(folderPaths) == 0 {
		return plan, errors.New(locales.DbeaverNoSources())
	}

	credentials, warn := loadDBeaverCredentials(meta)
	if warn != "" {
		plan.Warnings = append(plan.Warnings, warn)
	}
	plan.FolderPaths = orderedDBeaverFolders(folderPaths)

	ids := make([]string, 0, len(conns))
	for id := range conns {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := conns[ids[i]], conns[ids[j]]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return ids[i] < ids[j]
	})
	for _, id := range ids {
		c := conns[id]
		name := strings.TrimSpace(c.Name)
		if name == "" {
			name = "DBeaver"
		}
		kind := dbeaverKind(c.Provider, c.Driver, c.Configuration.URL)
		if kind == "" {
			driver := firstNonEmpty(c.Driver, c.Provider, "unknown")
			plan.Unsupported = append(plan.Unsupported, locales.DbeaverUnsupportedSource(name, driver))
			continue
		}
		cred := credentials[id].Connection
		prof, ok, reason := dbeaverProfile(c, cred, kind, name, projectDir, &plan.Warnings)
		if !ok {
			plan.Warnings = append(plan.Warnings, locales.DbeaverSourceSkipped(name, reason))
			continue
		}
		plan.Sources = append(plan.Sources, DBeaverSource{
			FolderPath:      cleanDBeaverFolderPath(c.Folder),
			Profile:         prof,
			MissingPassword: kind != "sqlite" && prof.Password == "",
		})
	}
	return plan, nil
}

// resolveDBeaverWorkspace 找到存 data-sources.json 的 .dbeaver 目录与项目目录。
func resolveDBeaverWorkspace(path string) (meta, projectDir string, err error) {
	candidates := []string{
		path,
		filepath.Join(path, ".dbeaver"),
		filepath.Join(path, "General", ".dbeaver"),
		filepath.Join(path, "workspace6", "General", ".dbeaver"),
	}
	for _, dir := range candidates {
		if hasDBeaverDataSources(dir) {
			return dir, filepath.Dir(dir), nil
		}
	}
	return "", "", errors.New(locales.DbeaverWorkspaceMissing())
}

func hasDBeaverDataSources(dir string) bool {
	if isFile(filepath.Join(dir, "data-sources.json")) {
		return true
	}
	files, _ := filepath.Glob(filepath.Join(dir, "data-sources*.json"))
	return len(files) > 0
}

func cleanDBeaverFolderPath(raw string) string {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	parts := make([]string, 0, 4)
	for _, part := range strings.Split(raw, "/") {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "/")
}

// dbeaverFolderPath 兼容两种写法：key 是完整路径，或 key 是名字 + value.parent。
func dbeaverFolderPath(key string, value map[string]any) string {
	parent := ""
	if value != nil {
		if v, ok := value["parent"]; ok {
			parent = strings.TrimSpace(fmt.Sprint(v))
		}
	}
	path := strings.TrimSpace(key)
	if parent != "" && !strings.Contains(path, "/") {
		path = parent + "/" + path
	}
	return cleanDBeaverFolderPath(path)
}

// orderedDBeaverFolders 按层级从浅到深排序，保证父级先被创建；同层按名字排序。
func orderedDBeaverFolders(paths map[string]bool) []string {
	out := make([]string, 0, len(paths))
	for p := range paths {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		di, dj := strings.Count(out[i], "/"), strings.Count(out[j], "/")
		if di != dj {
			return di < dj
		}
		return out[i] < out[j]
	})
	return out
}

// loadDBeaverCredentials 读取并解密 Community 默认存储的凭据；失败只降级为无密码。
func loadDBeaverCredentials(metaDir string) (map[string]dbeaverCredentialEntry, string) {
	path := filepath.Join(metaDir, "credentials-config.json")
	data, err := readLimited(path, maxDBeaverCredentials)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ""
		}
		return nil, locales.DbeaverCredentialsUnreadable()
	}
	creds, err := decryptDBeaverCredentials(data)
	if err != nil {
		return nil, locales.DbeaverCredentialsUnreadable()
	}
	return creds, ""
}

// decryptDBeaverCredentials 按 DBeaver 的格式解密：
// 文件头 16 字节是 IV，其余是 AES-128-CBC/PKCS#7 密文。
func decryptDBeaverCredentials(data []byte) (map[string]dbeaverCredentialEntry, error) {
	if len(data) < aes.BlockSize*2 || len(data)%aes.BlockSize != 0 {
		return nil, errors.New("dbeaver credentials: bad size")
	}
	block, err := aes.NewCipher(dbeaverKey)
	if err != nil {
		return nil, err
	}
	iv, body := data[:aes.BlockSize], data[aes.BlockSize:]
	out := make([]byte, len(body))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, body)
	out, err = pkcs7Unpad(out, aes.BlockSize)
	if err != nil {
		return nil, err
	}
	var creds map[string]dbeaverCredentialEntry
	if err := json.Unmarshal(out, &creds); err != nil {
		return nil, err
	}
	return creds, nil
}

func pkcs7Unpad(b []byte, size int) ([]byte, error) {
	if len(b) == 0 || len(b)%size != 0 {
		return nil, errors.New("bad padding")
	}
	n := int(b[len(b)-1])
	if n == 0 || n > size || n > len(b) {
		return nil, errors.New("bad padding")
	}
	for _, v := range b[len(b)-n:] {
		if int(v) != n {
			return nil, errors.New("bad padding")
		}
	}
	return b[:len(b)-n], nil
}

func dbeaverKind(provider, driver, raw string) string {
	meta := strings.ToLower(strings.TrimSpace(provider + " " + driver))
	switch {
	case strings.Contains(meta, "timescale"):
		return "timescaledb"
	case strings.Contains(meta, "supabase"):
		return "supabase"
	case strings.Contains(meta, "neon"):
		return "neon"
	case strings.Contains(meta, "postgres"):
		return "postgres"
	case strings.Contains(meta, "clickhouse"):
		return "clickhouse"
	case strings.Contains(meta, "rqlite"):
		return "rqlite" // 必须在 sqlite 之前
	case strings.Contains(meta, "sqlite"):
		return "sqlite"
	case strings.Contains(meta, "mariadb"):
		return "mariadb"
	case strings.Contains(meta, "tidb"):
		return "tidb"
	case strings.Contains(meta, "mysql"):
		return "mysql"
	}
	low := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(low, "jdbc:postgresql:"):
		return "postgres"
	case strings.HasPrefix(low, "jdbc:clickhouse:"):
		return "clickhouse"
	case strings.HasPrefix(low, "jdbc:rqlite:"):
		return "rqlite"
	case strings.HasPrefix(low, "jdbc:sqlite:"):
		return "sqlite"
	case strings.HasPrefix(low, "jdbc:mariadb:"):
		return "mariadb"
	case strings.HasPrefix(low, "jdbc:mysql:"):
		return "mysql"
	case strings.HasPrefix(low, "jdbc:tidb:"):
		return "tidb"
	}
	return ""
}

// dbeaverProfile 把一条 DBeaver 连接映射成 ConnProfile；ok=false 时 reason 用于提示。
func dbeaverProfile(c dbeaverConnection, cred dbeaverCredential, kind, name, projectDir string, warnings *[]string) (ConnProfile, bool, string) {
	cfg := c.Configuration
	raw := strings.TrimSpace(cfg.URL)
	if raw != "" {
		raw = expandDBeaverVars(raw, projectDir)
		if strings.Contains(raw, "${") {
			return ConnProfile{}, false, raw
		}
	}
	prof := ConnProfile{Name: name, Kind: kind}
	prof.User = firstNonEmpty(cred.UserName, cred.User, cfg.User,
		dbeaverPropString(cfg.AuthProperties, "userName"), dbeaverPropString(cfg.AuthProperties, "user"))
	prof.Password = firstNonEmpty(cred.UserPassword, cred.Password, cfg.Password,
		dbeaverPropString(cfg.AuthProperties, "userPassword"), dbeaverPropString(cfg.AuthProperties, "password"))
	if strings.Contains(cfg.Host, "${") || strings.Contains(cfg.Server, "${") ||
		strings.Contains(cfg.Database, "${") {
		return ConnProfile{}, false, "unresolved variable"
	}

	switch kind {
	case "sqlite":
		path, ok := dbeaverSQLitePath(raw, cfg.Database, projectDir)
		if !ok {
			return ConnProfile{}, false, firstNonEmpty(raw, cfg.Database, "sqlite path is empty")
		}
		prof.Path = path
	case "clickhouse":
		if raw != "" {
			host, port, db, protocol, params, err := parseClickHouseJDBC(raw)
			if err != nil {
				return ConnProfile{}, false, raw
			}
			prof.Host, prof.Port, prof.Database, prof.Protocol = host, port, db, protocol
			prof.Params = mergeJDBCParams(params, dbeaverParams(kind, cfg.Properties))
		} else {
			host, port, ok := dbeaverManual(cfg, jdbcDefaultPort("clickhouse", "http"))
			if !ok {
				return ConnProfile{}, false, "host/port is empty"
			}
			prof.Host, prof.Port, prof.Database = host, port, strings.TrimSpace(cfg.Database)
			prof.Protocol = "http"
			prof.Params = dbeaverParams(kind, cfg.Properties)
		}
		if prof.Protocol == "https" {
			prof.TLS = true
		}
	case "rqlite":
		if raw != "" {
			host, port, db, params, err := parseJDBCURL(raw, kind)
			if err != nil {
				return ConnProfile{}, false, raw
			}
			prof.Host, prof.Port, prof.Database = host, port, db
			prof.Params = mergeJDBCParams(params, dbeaverParams(kind, cfg.Properties))
			if strings.HasPrefix(strings.ToLower(raw), "jdbc:rqlite:https://") {
				prof.TLS = true
			}
		} else {
			host, port, ok := dbeaverManual(cfg, jdbcDefaultPort("rqlite", ""))
			if !ok {
				return ConnProfile{}, false, "host/port is empty"
			}
			prof.Host, prof.Port = host, port
			prof.Params = dbeaverParams(kind, cfg.Properties)
		}
	default:
		if raw != "" {
			host, port, db, params, err := parseJDBCURL(raw, kind)
			if err != nil {
				return ConnProfile{}, false, raw
			}
			prof.Host, prof.Port, prof.Database = host, port, db
			prof.Params = mergeJDBCParams(params, dbeaverParams(kind, cfg.Properties))
		} else {
			host, port, ok := dbeaverManual(cfg, jdbcDefaultPort(kind, ""))
			if !ok {
				return ConnProfile{}, false, "host/port is empty"
			}
			prof.Host, prof.Port, prof.Database = host, port, strings.TrimSpace(cfg.Database)
			prof.Params = dbeaverParams(kind, cfg.Properties)
		}
	}

	applyDBeaverHandlers(&prof, cfg.Handlers, projectDir, name, warnings)
	if err := validateProfile(prof); err != nil {
		return ConnProfile{}, false, err.Error()
	}
	return prof, true, ""
}

func dbeaverManual(cfg dbeaverConfiguration, defaultPort int) (host string, port int, ok bool) {
	host = firstNonEmpty(cfg.Host, cfg.Server)
	if host == "" {
		return "", 0, false
	}
	port, ok = dbeaverPort(string(cfg.Port), defaultPort)
	return host, port, ok
}

func dbeaverPort(raw string, def int) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def, def > 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 65535 {
		return 0, false
	}
	return n, true
}

func dbeaverSQLitePath(raw, database, projectDir string) (string, bool) {
	p := strings.TrimSpace(raw)
	if p != "" {
		p = strings.TrimPrefix(p, "jdbc:sqlite:")
		p = strings.TrimPrefix(p, "file:")
	} else {
		p = strings.TrimSpace(database)
	}
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if p == "" || p == ":memory:" || strings.Contains(p, "${") {
		return "", false
	}
	if !filepath.IsAbs(p) {
		if projectDir == "" {
			return "", false
		}
		p = filepath.Join(projectDir, p)
	}
	return p, true
}

func dbeaverParams(kind string, props map[string]any) string {
	if len(props) == 0 {
		return ""
	}
	q := make(url.Values, len(props))
	for k := range props {
		if s := dbeaverPropString(props, k); s != "" {
			q.Set(k, s)
		}
	}
	return jdbcParams(kind, q)
}

func dbeaverPropString(props map[string]any, key string) string {
	if len(props) == 0 {
		return ""
	}
	v, ok := props[key]
	if !ok {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

func mergeJDBCParams(base, extra string) string {
	switch {
	case base == "":
		return extra
	case extra == "":
		return base
	default:
		return base + "&" + extra
	}
}

func expandDBeaverVars(raw, projectDir string) string {
	if raw == "" {
		return ""
	}
	out := strings.ReplaceAll(raw, "${project.path}", projectDir)
	if home, err := os.UserHomeDir(); err == nil {
		out = strings.ReplaceAll(out, "${user.home}", home)
		out = strings.ReplaceAll(out, "${home.dir}", home)
	}
	return out
}

func applyDBeaverHandlers(prof *ConnProfile, handlers map[string]dbeaverHandler, projectDir, name string, warnings *[]string) {
	for _, h := range handlers {
		if !h.Enabled {
			continue
		}
		switch strings.ToUpper(strings.TrimSpace(h.Type)) {
		case "TUNNEL", "PROXY":
			*warnings = append(*warnings, locales.DbeaverNetworkDropped(name))
		case "CONFIG":
			mode := strings.ToLower(dbeaverPropString(h.Properties, "ssl.sslMode"))
			if mode == "disable" {
				prof.TLS = false
				continue
			}
			prof.TLS = true
			ca := expandDBeaverVars(dbeaverPropString(h.Properties, "ssl.ca.cert"), projectDir)
			if ca != "" {
				if strings.Contains(ca, "${") {
					*warnings = append(*warnings, locales.DbeaverTLSUnresolved(name))
				} else {
					prof.TLSCA = ca
				}
			}
			if dbeaverPropString(h.Properties, "ssl.client.cert") != "" ||
				dbeaverPropString(h.Properties, "ssl.client.key") != "" {
				*warnings = append(*warnings, locales.DbeaverClientCertDropped(name))
			}
			if strings.EqualFold(dbeaverPropString(h.Properties, "ssl.method"), "KEYSTORE") ||
				dbeaverPropString(h.Properties, "ssl.ca.cert.value") != "" ||
				dbeaverPropString(h.Properties, "ssl.client.cert.value") != "" ||
				dbeaverPropString(h.Properties, "ssl.client.key.value") != "" {
				*warnings = append(*warnings, locales.DbeaverTLSManual(name))
			}
		}
	}
}

// Apply 把解析结果写进连接库（必须在 UI 线程调用）。
func (p DBeaverPlan) Apply(store *ConnStore) DBeaverReport {
	rep := DBeaverReport{
		Unsupported:        len(p.Unsupported),
		UnsupportedDetails: append([]string(nil), p.Unsupported...),
		Warnings:           append([]string(nil), p.Warnings...),
	}
	if store == nil {
		return rep
	}
	byTarget := map[string]string{}
	for _, c := range store.List() {
		byTarget[profileTargetKey(c)] = c.ID
	}
	folders := newFolderPathBuilder(store)
	for _, path := range p.FolderPaths {
		if _, part, err := folders.ensure(path); err != nil {
			rep.Warnings = append(rep.Warnings, locales.DbeaverFolderFailed(part, err.Error()))
		}
	}
	for _, src := range p.Sources {
		if src.MissingPassword {
			rep.MissingPassword++
		}
		key := profileTargetKey(src.Profile)
		if _, ok := byTarget[key]; ok {
			rep.Duplicates++
			continue
		}
		id, err := genID()
		if err != nil {
			rep.Warnings = append(rep.Warnings, locales.DbeaverAddFailed(src.Profile.Name, err.Error()))
			continue
		}
		prof := src.Profile
		prof.ID = id
		folderID, part, err := folders.ensure(src.FolderPath)
		if err != nil {
			rep.Warnings = append(rep.Warnings, locales.DbeaverFolderFailed(part, err.Error()))
		}
		prof.FolderID = folderID
		if err := store.Add(prof); err != nil {
			rep.Warnings = append(rep.Warnings, locales.DbeaverAddFailed(src.Profile.Name, err.Error()))
			continue
		}
		byTarget[key] = id
		rep.Added++
	}
	return rep
}
