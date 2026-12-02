// Package redis 提供 Redis 数据源：命令控制台、键空间读取与类型化写入。
// 第一版支持单机、Cluster 与 Sentinel（Sentinel 未单独验收）。
package redis

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"db-g/driver/internal/tlsconf"
	"db-g/engine"
)

const (
	defaultPort     = 6379
	defaultSentinel = 26379
	defaultDBs      = 16
	maxDBs          = 16384
)

func init() {
	engine.Register("redis", engine.DriverMeta{
		Order: 50, Label: "Redis",
		DefaultPort:     defaultPort,
		DefaultProtocol: "standalone",
		Protocols:       []string{"standalone", "cluster", "sentinel"},
		ProtocolPorts: map[string]int{
			"standalone": defaultPort,
			"cluster":    defaultPort,
			"sentinel":   defaultSentinel,
		},
		Console:       engine.SyntaxCommands,
		DatabaseIndex: true,
		Monitor:       true,
		QuoteIdent:    engine.QuoteIdentFunc("redis"),
	}, openSession)
}

type session struct {
	protocol string
	base     redis.UniversalOptions
	active   int
	version  string

	mu      sync.Mutex
	clients map[int]redis.UniversalClient
	inTx    bool
	tx      [][]string
}

func openSession(p engine.Profile) (engine.Session, error) {
	if strings.TrimSpace(p.Host) == "" {
		return nil, engine.NewUserError(engine.ErrHostRequired, "")
	}
	protocol := strings.ToLower(strings.TrimSpace(p.Protocol))
	if protocol == "" {
		protocol = "standalone"
	}
	switch protocol {
	case "standalone", "cluster", "sentinel":
	default:
		return nil, fmt.Errorf("redis: unknown protocol %q", p.Protocol)
	}
	opts, db, err := buildOptions(p, protocol)
	if err != nil {
		return nil, err
	}
	return &session{
		protocol: protocol,
		base:     opts,
		active:   db,
		clients:  map[int]redis.UniversalClient{},
	}, nil
}

// buildOptions 把连接档案翻成 go-redis 的通用选项，并返回初始 DB。
func buildOptions(p engine.Profile, protocol string) (redis.UniversalOptions, int, error) {
	port := p.Port
	if port <= 0 {
		port = defaultPort
	}
	params, err := engine.Params(p.Params)
	if err != nil {
		return redis.UniversalOptions{}, 0, fmt.Errorf("redis: %w", err)
	}
	opts := redis.UniversalOptions{
		Username:              p.User,
		Password:              p.Password,
		DialTimeout:           5 * time.Second,
		ReadTimeout:           30 * time.Second,
		WriteTimeout:          30 * time.Second,
		MaxIdleConns:          2,
		ContextTimeoutEnabled: true,
		DisableIdentity:       true, // 老版本/代理未必认识 CLIENT SETINFO
		Protocol:              2,
	}
	dbText := strings.TrimSpace(p.Database)
	for k, v := range params {
		switch strings.ToLower(k) {
		case "db":
			if dbText == "" {
				dbText = strings.TrimSpace(v)
			}
		case "clientname":
			opts.ClientName = v
		case "maxretries":
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return opts, 0, fmt.Errorf("redis: invalid maxRetries %q", v)
			}
			opts.MaxRetries = n
		case "poolsize":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return opts, 0, fmt.Errorf("redis: invalid poolSize %q", v)
			}
			opts.PoolSize = n
		case "routebylatency":
			opts.RouteByLatency = v == "" || v == "1" || strings.EqualFold(v, "true")
		case "maxredirects":
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return opts, 0, fmt.Errorf("redis: invalid maxRedirects %q", v)
			}
			opts.MaxRedirects = n
		case "master", "mastername":
			opts.MasterName = v
		case "dialtimeout":
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return opts, 0, fmt.Errorf("redis: invalid dialTimeout %q", v)
			}
			opts.DialTimeout = d
		case "readtimeout":
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return opts, 0, fmt.Errorf("redis: invalid readTimeout %q", v)
			}
			opts.ReadTimeout = d
		case "writetimeout":
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return opts, 0, fmt.Errorf("redis: invalid writeTimeout %q", v)
			}
			opts.WriteTimeout = d
		default:
			return opts, 0, fmt.Errorf("redis: unknown param %q", k)
		}
	}
	db := 0
	if dbText != "" {
		db, err = strconv.Atoi(dbText)
		if err != nil || db < 0 || db >= maxDBs {
			return opts, 0, engine.NewUserError(engine.ErrDatabaseRange, dbText)
		}
	}
	if protocol == "cluster" {
		if db != 0 {
			return opts, 0, engine.NewUserError(engine.ErrClusterDatabase, dbText)
		}
		if opts.MasterName != "" {
			return opts, 0, errors.New("redis: masterName is only for sentinel")
		}
	}
	if protocol == "sentinel" && opts.MasterName == "" {
		return opts, 0, errors.New("redis: sentinel requires params master=<name>")
	}
	addrs, err := redisAddrs(p.Host, port, protocol)
	if err != nil {
		return opts, 0, err
	}
	opts.Addrs = addrs
	if p.TLS {
		cfg, err := tlsconf.Config(p.TLSCA, p.TLSInsecure)
		if err != nil {
			return opts, 0, fmt.Errorf("redis: %w", err)
		}
		opts.TLSConfig = cfg
	}
	return opts, db, nil
}

// redisAddrs 解析 Host 里的单个地址或种子列表。没有端口的地址用端口输入补。
func redisAddrs(host string, port int, protocol string) ([]string, error) {
	parts := strings.FieldsFunc(host, func(r rune) bool { return r == ',' || r == ';' || r == '\n' })
	addrs := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if h, p, err := net.SplitHostPort(part); err == nil {
			if n, err := strconv.Atoi(p); err == nil && n > 0 && n <= 65535 {
				addrs = append(addrs, net.JoinHostPort(h, p))
				continue
			}
			return nil, fmt.Errorf("redis: invalid address %q", part)
		}
		if strings.Contains(part, ":") {
			// 可能是 IPv6 或非法端口：先按带端口解析，失败再当裸 IPv6 补端口。
			if h, p, err := net.SplitHostPort(part); err == nil {
				if _, err := strconv.Atoi(p); err == nil {
					addrs = append(addrs, net.JoinHostPort(h, p))
					continue
				}
			}
			if ip := net.ParseIP(strings.Trim(part, "[]")); ip == nil {
				return nil, fmt.Errorf("redis: invalid address %q", part)
			}
		}
		addrs = append(addrs, net.JoinHostPort(strings.Trim(part, "[]"), strconv.Itoa(port)))
	}
	if len(addrs) == 0 {
		return nil, engine.NewUserError(engine.ErrHostRequired, "")
	}
	if protocol == "standalone" && len(addrs) > 1 {
		return nil, errors.New("redis: standalone accepts one host; use cluster protocol for a seed list")
	}
	return addrs, nil
}

func (s *session) Open(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	client := s.clientLocked(s.active)
	if err := client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("redis: %w", err)
	}
	s.version = readVersion(ctx, client)
	return nil
}

func readVersion(ctx context.Context, client redis.UniversalClient) string {
	info, err := client.Info(ctx, "server").Result()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "redis_version:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (s *session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var first error
	for db, c := range s.clients {
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
		delete(s.clients, db)
	}
	return first
}

func (s *session) clientLocked(db int) redis.UniversalClient {
	if s.protocol == "cluster" {
		db = 0
	}
	if c := s.clients[db]; c != nil {
		return c
	}
	opts := s.base
	opts.DB = db
	var c redis.UniversalClient
	if s.protocol == "cluster" {
		// 单个种子也必须用 ClusterClient：普通 Client 不处理 MOVED/ASK。
		c = redis.NewClusterClient(opts.Cluster())
	} else {
		c = redis.NewUniversalClient(&opts)
	}
	s.clients[db] = c
	return c
}

func (s *session) client() redis.UniversalClient {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clientLocked(s.active)
}

func (s *session) Caps() engine.Capabilities {
	return engine.CapKeys | engine.CapKeyEdit
}

func (s *session) ServerInfo(ctx context.Context) (engine.ServerInfo, error) {
	s.mu.Lock()
	version := s.version
	active := s.active
	client := s.clientLocked(active)
	s.mu.Unlock()
	if version == "" {
		version = readVersion(ctx, client)
	}
	if s.protocol == "cluster" {
		return engine.ServerInfo{Database: "cluster", Version: version}, nil
	}
	return engine.ServerInfo{Database: fmt.Sprintf("db%d", active), Version: version}, nil
}

// Schemas 返回可切换的 DB。Cluster 只有 db0。
func (s *session) Schemas(ctx context.Context) ([]string, error) {
	if s.protocol == "cluster" {
		return []string{"db0"}, nil
	}
	n := defaultDBs
	if v, err := s.client().ConfigGet(ctx, "databases").Result(); err == nil {
		if parsed, err := strconv.Atoi(v["databases"]); err == nil && parsed > 0 && parsed <= maxDBs {
			n = parsed
		}
	}
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("db%d", i)
	}
	return out, nil
}

func (s *session) UseSchema(ctx context.Context, schema string) error {
	db, err := parseDB(schema)
	if err != nil {
		return err
	}
	if s.protocol == "cluster" && db != 0 {
		return engine.NewUserError(engine.ErrClusterDatabase, schema)
	}
	s.mu.Lock()
	s.active = db
	s.mu.Unlock()
	return nil
}

func (s *session) ActiveSchema(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fmt.Sprintf("db%d", s.active), nil
}

func parseDB(schema string) (int, error) {
	name := strings.ToLower(strings.TrimSpace(schema))
	name = strings.TrimPrefix(name, "db")
	db, err := strconv.Atoi(name)
	if err != nil || db < 0 || db >= maxDBs {
		return 0, engine.NewUserError(engine.ErrDatabaseRange, schema)
	}
	return db, nil
}
