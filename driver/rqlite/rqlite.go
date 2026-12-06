// Package rqlite 提供 rqlite 数据源：HTTP API 上的 SQLite。
//
// 方言能力（对象树/列/索引/DDL/统计/外键/分页裁剪）与本地 SQLite 共用
// driver/internal/sqliteq，本包只负责把 database/sql 接到 rqlite 的
// 统一端点 /db/request 上。
package rqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"db-g/driver/internal/sqliteq"
	"db-g/driver/internal/tlsconf"
	"db-g/engine"

	rqlhttp "github.com/rqlite/rqlite-go-http"
)

const defaultPort = 4001

func init() {
	engine.Register("rqlite", engine.DriverMeta{
		Order: 15, Label: "rqlite",
		DefaultPort: defaultPort,
		// rqlite 单库；连接弹窗不显示“数据库”输入。
		NoDatabase:       true,
		QuoteIdent:       engine.QuoteIdentFunc("rqlite"),
		IndexNamesUnique: true,
		Monitor:          true,
		ObjectTypes: []engine.ObjectType{
			{Kind: engine.ObjectTable, DDL: true},
			{Kind: engine.ObjectView, DDL: true},
			{Kind: engine.ObjectIndex, DDL: true},
			{Kind: engine.ObjectTrigger, DDL: true},
		},
	}, openSession)
}

type session struct {
	*sqliteq.Session

	remote *remote
	name   string
}

// remote 是一次连接上的 rqlite 客户端与固定请求选项。
type remote struct {
	client  *rqlhttp.Client
	level   rqlhttp.ReadConsistencyLevel
	timeout time.Duration
}

func (r *remote) request(ctx context.Context, query string, args ...any) (*rqlhttp.RequestResult, error) {
	stmt, err := rqlhttp.NewSQLStatement(query, args...)
	if err != nil {
		return nil, err
	}
	resp, err := r.client.Request(ctx, rqlhttp.SQLStatements{stmt}, &rqlhttp.RequestOptions{
		BlobAsArray: true,
		Level:       r.level,
		Timeout:     r.timeout,
	})
	if err != nil {
		return nil, err
	}
	if err := resp.Err(); err != nil {
		return nil, err
	}
	results := resp.GetRequestResults()
	if len(results) == 0 {
		return nil, errors.New("rqlite: empty response")
	}
	return &results[0], nil
}

func openSession(p engine.Profile) (engine.Session, error) {
	if strings.TrimSpace(p.Host) == "" {
		return nil, engine.NewUserError(engine.ErrHostRequired, "")
	}
	port := p.Port
	if port <= 0 {
		port = defaultPort
	}
	scheme := "http"
	if p.TLS {
		scheme = "https"
	}
	addr := net.JoinHostPort(p.Host, strconv.Itoa(port))
	client, err := newClient(scheme+"://"+addr, p)
	if err != nil {
		return nil, err
	}
	level, timeout, err := parseParams(p.Params)
	if err != nil {
		return nil, err
	}
	return &session{
		Session: &sqliteq.Session{},
		remote:  &remote{client: client, level: level, timeout: timeout},
		name:    addr,
	}, nil
}

func newClient(baseURL string, p engine.Profile) (*rqlhttp.Client, error) {
	var httpClient *http.Client
	if p.TLS {
		tlsCfg, err := tlsconf.Config(p.TLSCA, p.TLSInsecure)
		if err != nil {
			return nil, fmt.Errorf("rqlite: %w", err)
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = tlsCfg
		httpClient = &http.Client{Transport: transport}
	}
	client, err := rqlhttp.NewClient(baseURL, httpClient)
	if err != nil {
		return nil, fmt.Errorf("rqlite: %w", err)
	}
	client.SetBasicAuth(p.User, p.Password)
	return client, nil
}

// parseParams 解析 rqlite 专属参数：level（读一致性）与 timeout（服务端超时）。
//
// 默认 level=strong：rqlite 的默认读一致性会在 DDL 之后继续返回旧 schema
// （新建的表在对象树里看不到），对客户端来说不可接受；交互式使用量小，
// 需要压测/分析时可显式传 level=none|weak。
func parseParams(raw string) (rqlhttp.ReadConsistencyLevel, time.Duration, error) {
	params, err := engine.Params(raw)
	if err != nil {
		return 0, 0, fmt.Errorf("rqlite: %w", err)
	}
	level := rqlhttp.ReadConsistencyLevelStrong
	var timeout time.Duration
	for k, v := range params {
		switch strings.ToLower(k) {
		case "level":
			switch strings.ToLower(v) {
			case "none":
				level = rqlhttp.ReadConsistencyLevelNone
			case "weak":
				level = rqlhttp.ReadConsistencyLevelWeak
			case "strong":
				level = rqlhttp.ReadConsistencyLevelStrong
			case "linearizable":
				level = rqlhttp.ReadConsistencyLevelLinearizable
			case "auto":
				level = rqlhttp.ReadConsistencyLevelAuto
			default:
				return 0, 0, fmt.Errorf("rqlite: unknown level %q", v)
			}
		case "timeout":
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return 0, 0, fmt.Errorf("rqlite: invalid timeout %q", v)
			}
			timeout = d
		default:
			return 0, 0, fmt.Errorf("rqlite: unknown param %q", k)
		}
	}
	return level, timeout, nil
}

func (s *session) Open(ctx context.Context) error {
	db := sql.OpenDB(connector{s.remote})
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return fmt.Errorf("rqlite: %w", err)
	}
	s.Session = &sqliteq.Session{
		DB:   db,
		Name: s.name,
		Capabilities: engine.CapObjects | engine.CapColumns | engine.CapIndexes |
			engine.CapFetchMore | engine.CapObjectDDL | engine.CapObjectStats |
			engine.CapExplain | engine.CapForeignKeys,
	}
	return nil
}

// Close 容忍 Open 失败（Session 未建立）时被调用。
func (s *session) Close() error {
	if s.Session != nil && s.Session.DB != nil {
		if err := s.Session.DB.Close(); err != nil {
			return err
		}
	}
	if s.remote != nil {
		return s.remote.client.Close()
	}
	return nil
}

// ServerInfo 返回节点地址与 rqlite 版本；版本读 /status 的响应头。
func (s *session) ServerInfo(ctx context.Context) (engine.ServerInfo, error) {
	version, err := s.remote.client.Version(ctx)
	if err != nil {
		return engine.ServerInfo{}, err
	}
	return engine.ServerInfo{Database: s.name, Version: strings.TrimPrefix(version, "v")}, nil
}

// connector 把 remote 接到 database/sql；具体驱动实现在 sql.go。
type connector struct{ r *remote }

func (c connector) Connect(context.Context) (driver.Conn, error) { return &conn{r: c.r}, nil }
func (c connector) Driver() driver.Driver                        { return rqlDriver{} }
