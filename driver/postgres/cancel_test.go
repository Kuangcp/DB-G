package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type cancelDriver struct{}

func (cancelDriver) Open(string) (driver.Conn, error) { return nil, driver.ErrSkip }

type cancelConnector struct {
	conn *cancelConn
}

func (c cancelConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (c cancelConnector) Driver() driver.Driver                        { return cancelDriver{} }

// cancelConn 模拟被取消的查询：QueryContext 阻塞到 ctx 结束，ExecContext 记录重跑次数。
type cancelConn struct {
	started chan struct{}
	once    sync.Once
	execs   atomic.Int32
}

func (c *cancelConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *cancelConn) Close() error                        { return nil }
func (c *cancelConn) Begin() (driver.Tx, error)           { return nil, driver.ErrSkip }

func (c *cancelConn) QueryContext(ctx context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	c.once.Do(func() { close(c.started) })
	<-ctx.Done()
	return nil, ctx.Err()
}

func (c *cancelConn) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	c.execs.Add(1)
	return driver.RowsAffected(0), nil
}

func TestIsQueryLikeSkipsLeadingComments(t *testing.T) {
	cases := []struct {
		sql  string
		want bool
	}{
		{"SELECT 1", true},
		{"  -- note\n SELECT 1", true},
		{"/* note */ SELECT 1", true},
		{"INSERT INTO t VALUES (1) RETURNING id", true},
		{"INSERT INTO t VALUES (1)", false},
		{"-- note\nCREATE TABLE t (id int)", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isQueryLike(tc.sql); got != tc.want {
			t.Errorf("isQueryLike(%q) = %v, want %v", tc.sql, got, tc.want)
		}
	}
}

func TestRunStatementDoesNotRetryCanceledQuery(t *testing.T) {
	conn := &cancelConn{started: make(chan struct{})}
	db := sql.OpenDB(cancelConnector{conn: conn})
	defer db.Close()
	s := &session{db: db}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.RunStatement(ctx, "SELECT pg_sleep(30)")
		done <- err
	}()

	select {
	case <-conn.started:
	case <-time.After(2 * time.Second):
		t.Fatal("query did not start")
	}
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled query must return an error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunStatement did not return after cancellation")
	}
	if n := conn.execs.Load(); n != 0 {
		t.Fatalf("canceled query was retried via ExecContext %d times", n)
	}
}
