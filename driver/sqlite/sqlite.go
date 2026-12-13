// Package sqlite 提供本地 SQLite 文件数据源；SQLite 方言的实现（对象树/列/索引/
// DDL/统计/外键/分页裁剪）在 driver/internal/sqliteq，与 rqlite 共用。
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	"db-g/driver/internal/sqliteq"
	"db-g/engine"

	_ "modernc.org/sqlite"
)

func init() {
	engine.Register("sqlite", engine.DriverMeta{
		Order: 10, Label: "SQLite",
		LocalFile:  true,
		NoSchema:   true,
		QuoteIdent: engine.QuoteIdentFunc("sqlite"),
		Monitor:    true,
		Dump:       true,
		ObjectTypes: []engine.ObjectType{
			{Kind: engine.ObjectTable, DDL: true},
			{Kind: engine.ObjectView, DDL: true},
			{Kind: engine.ObjectIndex, DDL: true},
			{Kind: engine.ObjectTrigger, DDL: true},
		},
	}, openSession)
}

// session 只负责打开本地文件与事务；方言能力全部来自 sqliteq.Session。
type session struct {
	*sqliteq.Session
	path     string
	readOnly bool
}

func openSession(p engine.Profile) (engine.Session, error) {
	return &session{Session: &sqliteq.Session{}, path: p.DSN, readOnly: p.ReadOnly}, nil
}

func (s *session) Open(ctx context.Context) error {
	if s.path != ":memory:" {
		if _, err := os.Stat(s.path); err != nil {
			return fmt.Errorf("sqlite: %w", err)
		}
	}
	db, err := sql.Open("sqlite", s.path)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return err
	}
	if s.readOnly {
		// query_only 是连接级开关；MaxOpenConns(1) 保证后续语句都用这条连接。
		if _, err := db.ExecContext(ctx, "PRAGMA query_only = ON"); err != nil {
			_ = db.Close()
			return fmt.Errorf("sqlite: enable read-only: %w", err)
		}
	}
	name := s.path
	if s.path != ":memory:" {
		name = filepath.Base(s.path)
	}
	s.Session = &sqliteq.Session{
		DB:   db,
		Name: name,
		Capabilities: engine.CapObjects | engine.CapColumns | engine.CapIndexes |
			engine.CapFetchMore | engine.CapObjectDDL | engine.CapObjectStats |
			engine.CapEditableResult | engine.CapExplain | engine.CapForeignKeys,
	}
	return nil
}

// Close 容忍 Open 失败（Session 未建立）时被调用。
func (s *session) Close() error {
	if s.Session == nil || s.Session.DB == nil {
		return nil
	}
	return s.Session.DB.Close()
}

// txWrap 把 database/sql 事务包成 engine.Tx。
type txWrap struct{ tx *sql.Tx }

func (t *txWrap) Exec(ctx context.Context, query string, args ...any) (int64, error) {
	res, err := t.tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (t *txWrap) Commit() error   { return t.tx.Commit() }
func (t *txWrap) Rollback() error { return t.tx.Rollback() }

// Begin 开一个显式事务（写操作提交用）。
func (s *session) Begin(ctx context.Context) (engine.Tx, error) {
	if s.Session == nil || s.Session.DB == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	tx, err := s.Session.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &txWrap{tx: tx}, nil
}
