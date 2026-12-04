package app

import (
	"encoding/xml"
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

// DataGrip 项目导入：读取 .idea/dataSources.xml（+ dataSources.local.xml），
// 以及 IDE 配置目录 consoles/db/<uuid>/*.sql（查询控制台与数据源按 uuid 关联）。

const (
	maxDataGripFile      = 16 << 20 // dataSources*.xml
	maxDataGripConsole   = 2 << 20  // 单个 console.sql
	maxConsolesPerSource = 200
)

type dgSourceXML struct {
	Name      string `xml:"name,attr"`
	Group     string `xml:"group,attr"`
	UUID      string `xml:"uuid,attr"`
	DriverRef string `xml:"driver-ref"`
	JDBCURL   string `xml:"jdbc-url"`
	UserName  string `xml:"user-name"`
	Password  string `xml:"password"`
	SSHProxy  *struct {
		XMLName xml.Name
	} `xml:"ssh-proxy"`
}

type dgComponentXML struct {
	Name    string        `xml:"name,attr"`
	Sources []dgSourceXML `xml:"data-source"`
}

type dgProjectXML struct {
	Components []dgComponentXML `xml:"component"`
}

// DataGripSource 是解析出来的一个数据源；Profile.ID 留空，Apply 时生成。
type DataGripSource struct {
	UUID            string
	Group           string // DataGrip 的 group 属性，斜杠分隔层级；空 = 根级
	Profile         ConnProfile
	MissingPassword bool
}

// DataGripConsole 是关联到某个数据源 uuid 的 SQL 控制台正文。
type DataGripConsole struct {
	SourceUUID string
	Name       string
	Text       string
}

// DataGripPlan 是解析结果，可在后台线程构建，Apply 在 UI 线程执行。
type DataGripPlan struct {
	Sources     []DataGripSource
	Consoles    []DataGripConsole
	Unsupported []string // 名称：原因
	Warnings    []string
}

// DataGripReport 是 Apply 的结果。
type DataGripReport struct {
	Added              int
	Duplicates         int
	Consoles           int
	ConsolesSkipped    int
	Unsupported        int
	UnsupportedDetails []string // "名称：驱动"；告知用户哪些数据源没有导入
	MissingPassword    int
	Warnings           []string
}

// resolveDataGripIdea 接受 .idea 目录或项目根目录。
func resolveDataGripIdea(path string) (string, error) {
	if isFile(filepath.Join(path, "dataSources.xml")) {
		return path, nil
	}
	idea := filepath.Join(path, ".idea")
	if isFile(filepath.Join(idea, "dataSources.xml")) {
		return idea, nil
	}
	return "", errors.New(locales.DataGripIdeaDirMissing())
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// ParseDataGripProject 读取 DataGrip 项目的连接与控制台；不修改连接库。
func ParseDataGripProject(path string) (DataGripPlan, error) {
	var plan DataGripPlan
	idea, err := resolveDataGripIdea(path)
	if err != nil {
		return plan, err
	}
	data, err := readLimited(filepath.Join(idea, "dataSources.xml"), maxDataGripFile)
	if err != nil {
		return plan, errors.New(locales.DataGripReadFailed(err.Error()))
	}
	var root dgProjectXML
	if err := xml.Unmarshal(data, &root); err != nil {
		return plan, errors.New(locales.DataGripReadFailed(err.Error()))
	}
	var component *dgComponentXML
	for i := range root.Components {
		if root.Components[i].Name == "DataSourceManagerImpl" {
			component = &root.Components[i]
			break
		}
	}
	if component == nil || len(component.Sources) == 0 {
		return plan, errors.New(locales.DataGripNoSources())
	}
	localByUUID, localByName := readDataGripLocal(filepath.Join(idea, "dataSources.local.xml"))
	home, _ := os.UserHomeDir()
	projectDir := filepath.Dir(idea)
	for _, src := range component.Sources {
		if strings.TrimSpace(src.UUID) == "" {
			continue
		}
		local := localByUUID[src.UUID]
		if local.Name == "" {
			local = localByName[src.Name]
		}
		name := strings.TrimSpace(src.Name)
		if name == "" {
			name = "DataGrip"
		}
		if dataGripKind(src.DriverRef, rawJDBCURL(src, local)) == "" {
			driver := strings.TrimSpace(src.DriverRef)
			if driver == "" {
				driver = "unknown"
			}
			plan.Unsupported = append(plan.Unsupported, locales.DataGripUnsupportedSource(name, driver))
			continue
		}
		prof, ok, reason := dataGripProfile(src, local, name, home, projectDir)
		if !ok {
			plan.Warnings = append(plan.Warnings, locales.DataGripSourceSkipped(name, reason))
			continue
		}
		missing := prof.Kind != "sqlite" && prof.Password == ""
		plan.Sources = append(plan.Sources, DataGripSource{UUID: src.UUID, Group: src.Group, Profile: prof, MissingPassword: missing})
		if src.SSHProxy != nil || local.SSHProxy != nil {
			plan.Warnings = append(plan.Warnings, locales.DataGripSSHDropped(name))
		}
	}
	plan.Consoles = readDataGripConsoles(plan.Sources, &plan.Warnings)
	return plan, nil
}

func readLimited(path string, limit int64) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Size() > limit {
		return nil, fmt.Errorf("file too large: %d bytes", fi.Size())
	}
	return os.ReadFile(path)
}

func readDataGripLocal(path string) (map[string]dgSourceXML, map[string]dgSourceXML) {
	byUUID := map[string]dgSourceXML{}
	byName := map[string]dgSourceXML{}
	data, err := readLimited(path, maxDataGripFile)
	if err != nil {
		return byUUID, byName
	}
	var root dgProjectXML
	if err := xml.Unmarshal(data, &root); err != nil {
		return byUUID, byName
	}
	for _, comp := range root.Components {
		for _, src := range comp.Sources {
			if src.UUID != "" {
				byUUID[src.UUID] = src
			}
			if src.Name != "" {
				byName[src.Name] = src
			}
		}
	}
	return byUUID, byName
}

// dataGripProfile 把一条 XML 连接映射成 ConnProfile；ok=false 时 reason 是驱动名。
func dataGripProfile(src, local dgSourceXML, name, home, projectDir string) (ConnProfile, bool, string) {
	raw := strings.TrimSpace(src.JDBCURL)
	if raw == "" {
		raw = local.JDBCURL
	}
	kind := dataGripKind(src.DriverRef, raw)
	if kind == "" {
		return ConnProfile{}, false, src.DriverRef
	}
	raw = expandDataGripMacros(raw, home, projectDir)
	prof := ConnProfile{Name: name, Kind: kind}
	prof.User = firstNonEmpty(local.UserName, src.UserName)
	if pw := firstNonEmpty(local.Password, src.Password); pw != "" && !strings.HasPrefix(pw, "$") {
		prof.Password = pw
	}
	switch kind {
	case "sqlite":
		path, ok := jdbcSQLitePath(raw)
		if !ok {
			return ConnProfile{}, false, raw
		}
		prof.Path = path
	case "clickhouse":
		host, port, db, protocol, params, err := parseClickHouseJDBC(raw)
		if err != nil {
			return ConnProfile{}, false, raw
		}
		prof.Host, prof.Port, prof.Database, prof.Protocol, prof.Params = host, port, db, protocol, params
	default:
		host, port, db, params, err := parseJDBCURL(raw, kind)
		if err != nil {
			return ConnProfile{}, false, raw
		}
		prof.Host, prof.Port, prof.Database, prof.Params = host, port, db, params
	}
	if err := validateProfile(prof); err != nil {
		return ConnProfile{}, false, err.Error()
	}
	return prof, true, ""
}

func rawJDBCURL(src, local dgSourceXML) string {
	if u := strings.TrimSpace(src.JDBCURL); u != "" {
		return u
	}
	return strings.TrimSpace(local.JDBCURL)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func dataGripKind(driverRef, raw string) string {
	d := strings.ToLower(strings.TrimSpace(driverRef))
	switch {
	case strings.Contains(d, "timescale"):
		return "timescaledb"
	case strings.Contains(d, "supabase"):
		return "supabase"
	case strings.Contains(d, "neon"):
		return "neon"
	case strings.Contains(d, "postgres"):
		return "postgres"
	case strings.Contains(d, "mariadb"):
		return "mariadb"
	case strings.Contains(d, "tidb"):
		return "tidb"
	case strings.Contains(d, "mysql"):
		return "mysql"
	case strings.Contains(d, "clickhouse"):
		return "clickhouse"
	case strings.Contains(d, "sqlite"):
		return "sqlite"
	}
	low := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(low, "jdbc:postgresql:"):
		return "postgres"
	case strings.HasPrefix(low, "jdbc:mariadb:"):
		return "mariadb"
	case strings.HasPrefix(low, "jdbc:mysql:"):
		return "mysql"
	case strings.HasPrefix(low, "jdbc:tidb:"):
		return "tidb"
	case strings.HasPrefix(low, "jdbc:timescaledb:"), strings.HasPrefix(low, "jdbc:timescale:"):
		return "timescaledb"
	case strings.HasPrefix(low, "jdbc:neon:"):
		return "neon"
	case strings.HasPrefix(low, "jdbc:supabase:"):
		return "supabase"
	case strings.HasPrefix(low, "jdbc:clickhouse:"):
		return "clickhouse"
	case strings.HasPrefix(low, "jdbc:sqlite:"):
		return "sqlite"
	}
	return ""
}

func expandDataGripMacros(raw, home, projectDir string) string {
	r := strings.ReplaceAll(raw, "$USER_HOME$", home)
	r = strings.ReplaceAll(r, "$PROJECT_DIR$", projectDir)
	return r
}

// jdbcSQLitePath 解析 jdbc:sqlite:/path 或 file: 前缀；不导入内存库。
func jdbcSQLitePath(raw string) (string, bool) {
	rest := strings.TrimPrefix(raw, "jdbc:sqlite:")
	rest = strings.TrimPrefix(rest, "file:")
	if rest == "" || rest == ":memory:" {
		return "", false
	}
	if !filepath.IsAbs(rest) {
		if abs, err := filepath.Abs(rest); err == nil {
			rest = abs
		}
	}
	return rest, true
}

// parseJDBCURL 解析除 ClickHouse 外的 jdbc:<scheme>://host:port/db?...
func parseJDBCURL(raw, kind string) (host string, port int, db, params string, err error) {
	rest := strings.TrimPrefix(raw, "jdbc:")
	u, err := url.Parse(rest)
	if err != nil || u.Hostname() == "" {
		return "", 0, "", "", errors.New("bad jdbc url")
	}
	host = u.Hostname()
	port = jdbcDefaultPort(kind, "")
	if p := u.Port(); p != "" {
		port, err = strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return "", 0, "", "", errors.New("bad port")
		}
	}
	db = strings.TrimPrefix(u.Path, "/")
	if unescaped, uerr := url.PathUnescape(db); uerr == nil {
		db = unescaped
	}
	params = jdbcParams(kind, u.Query())
	return host, port, db, params, nil
}

// jdbcFamily 把产品别名归一到 JDBC 参数/端口的基类型：
// MariaDB/TiDB 用 MySQL 的参数集，托管 PG 用 PostgreSQL 的参数集。
func jdbcFamily(kind string) string {
	switch kind {
	case "mariadb", "tidb":
		return "mysql"
	case "timescaledb", "neon", "supabase":
		return "postgres"
	}
	return kind
}

func jdbcDefaultPort(kind, protocol string) int {
	switch kind {
	case "tidb":
		return 4000
	case "mariadb":
		return 3306
	}
	switch jdbcFamily(kind) {
	case "postgres":
		return 5432
	case "mysql":
		return 3306
	}
	switch kind {
	case "clickhouse":
		switch protocol {
		case "native":
			return 9000
		case "https":
			return 8443
		default:
			return 8123 // DataGrip 的 ClickHouse 驱动走 HTTP
		}
	case "rqlite":
		return 4001
	case "sqlite":
		return 0
	}
	return 0
}

// parseClickHouseJDBC 处理 jdbc:clickhouse://（默认 http）与 http/https/native 变体（DataGrip 与 DBeaver 共用）。
func parseClickHouseJDBC(raw string) (host string, port int, db, protocol, params string, err error) {
	rest := strings.TrimPrefix(raw, "jdbc:")
	protocol = "http"
	switch {
	case strings.HasPrefix(rest, "clickhouse:https://"):
		protocol = "https"
		rest = "//" + strings.TrimPrefix(rest, "clickhouse:https://")
	case strings.HasPrefix(rest, "clickhouse:http://"):
		protocol = "http"
		rest = "//" + strings.TrimPrefix(rest, "clickhouse:http://")
	case strings.HasPrefix(rest, "clickhouse:native://"):
		protocol = "native"
		rest = "//" + strings.TrimPrefix(rest, "clickhouse:native://")
	case strings.HasPrefix(rest, "clickhouse://"):
		rest = "//" + strings.TrimPrefix(rest, "clickhouse://")
	default:
		return "", 0, "", "", "", errors.New("bad clickhouse url")
	}
	u, err := url.Parse("http:" + rest)
	if err != nil || u.Hostname() == "" {
		return "", 0, "", "", "", errors.New("bad clickhouse url")
	}
	host = u.Hostname()
	port = jdbcDefaultPort("clickhouse", protocol)
	if p := u.Port(); p != "" {
		port, err = strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return "", 0, "", "", "", errors.New("bad port")
		}
	}
	db = strings.TrimPrefix(u.Path, "/")
	if unescaped, uerr := url.PathUnescape(db); uerr == nil {
		db = unescaped
	}
	params = jdbcParams("clickhouse", u.Query())
	return host, port, db, protocol, params, nil
}

var jdbcParamWhitelist = map[string]map[string]bool{
	"postgres":   {"sslmode": true, "connect_timeout": true, "application_name": true},
	"mysql":      {"tls": true, "parseTime": true, "charset": true, "collation": true, "timeout": true, "readTimeout": true, "writeTimeout": true, "loc": true},
	"clickhouse": {"compress": true, "secure": true},
	"rqlite":     {"level": true, "timeout": true},
}

// jdbcParams 只保留驱动认识的参数，用 db-g 的 key=value 格式串起来。
func jdbcParams(kind string, q url.Values) string {
	allowed := jdbcParamWhitelist[jdbcFamily(kind)]
	if len(allowed) == 0 || len(q) == 0 {
		return ""
	}
	var parts []string
	for _, k := range sortedKeys(q) {
		if allowed[k] {
			parts = append(parts, k+"="+q.Get(k))
		}
	}
	return strings.Join(parts, "&")
}

func sortedKeys(q url.Values) []string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// readDataGripConsoles 从 IDE 配置目录里按数据源 uuid 找 SQL 控制台。
// 同一版本内优先；多版本时取最新的 DataGrip*。
func readDataGripConsoles(sources []DataGripSource, warnings *[]string) []DataGripConsole {
	roots := dataGripConfigRoots()
	var out []DataGripConsole
	for _, src := range sources {
		groups := dgConsoleGroups(roots, src.UUID)
		if len(groups) == 0 {
			continue
		}
		// groups 已按 DataGrip 版本从新到旧排序，取第一个有文件的版本。
		files := groups[0]
		for i, path := range files {
			if i >= maxConsolesPerSource {
				break
			}
			text, err := readLimited(path, maxDataGripConsole)
			if err != nil {
				*warnings = append(*warnings, locales.DataGripConsoleFailed(filepath.Base(path), err.Error()))
				continue
			}
			if len(strings.TrimSpace(string(text))) == 0 {
				continue
			}
			name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			out = append(out, DataGripConsole{SourceUUID: src.UUID, Name: name, Text: string(text)})
		}
	}
	return out
}

// dgConsoleGroups 在每个配置根目录下找该 uuid 的控制台；同根目录多版本时取最新的
// DataGrip*（迁移后的版本），不同根目录之间也按版本名取最新。
func dgConsoleGroups(roots []string, uuid string) [][]string {
	var best []string
	bestVersion := ""
	for _, root := range roots {
		dirs, _ := filepath.Glob(filepath.Join(root, "DataGrip*", "consoles", "db", uuid))
		sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
		for _, dir := range dirs {
			files, _ := filepath.Glob(filepath.Join(dir, "*.sql"))
			if len(files) == 0 {
				continue
			}
			version := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(dir))))
			if version > bestVersion {
				sort.Strings(files)
				best, bestVersion = files, version
			}
			break
		}
	}
	if len(best) == 0 {
		return nil
	}
	return [][]string{best}
}

func dataGripConfigRoots() []string {
	var roots []string
	add := func(p string) {
		if p == "" {
			return
		}
		for _, r := range roots {
			if r == p {
				return
			}
		}
		roots = append(roots, p)
	}
	if dir, err := os.UserConfigDir(); err == nil {
		add(filepath.Join(dir, "JetBrains"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(filepath.Join(home, ".config", "JetBrains"))
		add(filepath.Join(home, "Library", "Application Support", "JetBrains"))
	}
	if appdata := os.Getenv("APPDATA"); appdata != "" {
		add(filepath.Join(appdata, "JetBrains"))
	}
	return roots
}

// dataGripGroupParts 把 group="Tg/Prod" 拆成层级；忽略空白与空段。
func dataGripGroupParts(group string) []string {
	var out []string
	for _, part := range strings.Split(group, "/") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// profileTargetKey 是外部导入的去重键：不含名称，避免 DataGrip 改名后重复导入。
func profileTargetKey(p ConnProfile) string {
	return fmt.Sprintf("%s|%s|%d|%s|%s|%s", p.Kind, p.Host, p.Port, p.User, p.Database, p.Path)
}

// Apply 把解析结果写进连接库与控制台（必须在 UI 线程调用）。
func (p DataGripPlan) Apply(store *ConnStore, mgr *ConsoleManager) DataGripReport {
	rep := DataGripReport{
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
	connByUUID := map[string]string{}
	folders := newFolderPathBuilder(store)
	for _, src := range p.Sources {
		if src.MissingPassword {
			rep.MissingPassword++
		}
		key := profileTargetKey(src.Profile)
		if id, ok := byTarget[key]; ok {
			rep.Duplicates++
			connByUUID[src.UUID] = id
			continue
		}
		id, err := genID()
		if err != nil {
			rep.Warnings = append(rep.Warnings, locales.DataGripAddFailed(src.Profile.Name, err.Error()))
			continue
		}
		prof := src.Profile
		prof.ID = id
		folderID, part, err := folders.ensure(strings.Join(dataGripGroupParts(src.Group), "/"))
		if err != nil {
			rep.Warnings = append(rep.Warnings, locales.DataGripFolderFailed(part, err.Error()))
		}
		prof.FolderID = folderID
		if err := store.Add(prof); err != nil {
			rep.Warnings = append(rep.Warnings, locales.DataGripAddFailed(src.Profile.Name, err.Error()))
			continue
		}
		byTarget[key] = id
		connByUUID[src.UUID] = id
		rep.Added++
	}
	if mgr == nil {
		return rep
	}
	for _, c := range p.Consoles {
		connID := connByUUID[c.SourceUUID]
		if connID == "" {
			continue
		}
		if dataGripConsoleExists(mgr, connID, c.Name) {
			rep.ConsolesSkipped++
			continue
		}
		rec, err := mgr.Create(connID, c.Name)
		if err != nil {
			rep.Warnings = append(rep.Warnings, locales.DataGripConsoleFailed(c.Name, err.Error()))
			continue
		}
		mgr.SetText(rec.ID, c.Text)
		if err := mgr.Flush(rec.ID); err != nil {
			_ = mgr.DeleteConsole(rec.ID)
			rep.Warnings = append(rep.Warnings, locales.DataGripConsoleFailed(c.Name, err.Error()))
			continue
		}
		rep.Consoles++
	}
	return rep
}

func dataGripConsoleExists(mgr *ConsoleManager, connID, name string) bool {
	for _, rec := range mgr.ConsolesOf(connID) {
		if rec.Name == name {
			return true
		}
	}
	return false
}
