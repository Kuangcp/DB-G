package rqlite

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// rqlDriver 只是 sql.OpenDB 需要的占位；真正的连接由 connector 建立。
type rqlDriver struct{}

func (rqlDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("rqlite: use the connector")
}

type conn struct{ r *remote }

func (*conn) Prepare(string) (driver.Stmt, error) {
	return nil, driver.ErrSkip
}

func (*conn) Close() error { return nil }

func (*conn) Begin() (driver.Tx, error) {
	return nil, errors.New("rqlite: transactions are not supported")
}

func (c *conn) Ping(ctx context.Context) error {
	_, err := c.r.request(ctx, "SELECT 1")
	return err
}

func (c *conn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	res, err := c.run(ctx, query, args)
	if err != nil {
		return nil, err
	}
	return &rows{columns: res.Columns, types: res.Types, values: res.Values}, nil
}

func (c *conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	res, err := c.run(ctx, query, args)
	if err != nil {
		return nil, err
	}
	var affected int64
	if res.RowsAffected != nil {
		affected = *res.RowsAffected
	}
	return driver.RowsAffected(affected), nil
}

func (c *conn) run(ctx context.Context, query string, args []driver.NamedValue) (*rqlResult, error) {
	values := make([]any, 0, len(args))
	for _, a := range args {
		if a.Name != "" {
			return nil, errors.New("rqlite: named parameters are not supported")
		}
		values = append(values, a.Value)
	}
	res, err := c.r.request(ctx, query, values...)
	if err != nil {
		return nil, err
	}
	return &rqlResult{
		Columns:      res.Columns,
		Types:        res.Types,
		Values:       res.Values,
		RowsAffected: res.RowsAffected,
	}, nil
}

// rqlResult 是 /db/request 单条语句的结果；字段名与 rqlite-go-http 对齐，
// 这里复制一份是为了让 sql.go 不直接依赖上游的 RequestResult（适配层收口）。
type rqlResult struct {
	Columns      []string
	Types        []string
	Values       [][]any
	RowsAffected *int64
}

type rows struct {
	columns []string
	types   []string
	values  [][]any
	next    int
}

func (r *rows) Columns() []string { return r.columns }

// ColumnTypeDatabaseTypeName 让上层能按列类型格式化时间等值；rqlite 在响应里带 types。
func (r *rows) ColumnTypeDatabaseTypeName(index int) string {
	if index < 0 || index >= len(r.types) {
		return ""
	}
	return r.types[index]
}

func (r *rows) Close() error { return nil }

func (r *rows) Next(dest []driver.Value) error {
	if r.next >= len(r.values) {
		return io.EOF
	}
	row := r.values[r.next]
	r.next++
	for i := range dest {
		if i >= len(row) {
			dest[i] = nil
			continue
		}
		typ := ""
		if i < len(r.types) {
			typ = r.types[i]
		}
		v, err := convertValue(row[i], typ)
		if err != nil {
			return err
		}
		dest[i] = v
	}
	return nil
}

// convertValue 把 rqlite 的 JSON 值翻成 database/sql 的值：数字按列类型
// （integer/real）或字面量形态转 int64/float64，BLOB 数组转 []byte。
// UseNumber 保证大整数不会先经过 float64 丢精度。
func convertValue(v any, typ string) (driver.Value, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case json.Number:
		typ = strings.ToLower(typ)
		if typ == "real" || typ == "float" {
			return x.Float64()
		}
		if typ == "integer" || typ == "int" || typ == "boolean" {
			if n, err := x.Int64(); err == nil {
				return n, nil
			}
		}
		s := string(x)
		if strings.ContainsAny(s, ".eE") {
			return x.Float64()
		}
		if n, err := x.Int64(); err == nil {
			return n, nil
		}
		return x.Float64()
	case string:
		return x, nil
	case bool:
		return x, nil
	case float64:
		return x, nil
	case []any:
		b := make([]byte, len(x))
		for i, e := range x {
			n, err := asInt64(e)
			if err != nil || n < 0 || n > 255 {
				return nil, fmt.Errorf("rqlite: invalid blob byte at %d: %v", i, e)
			}
			b[i] = byte(n)
		}
		return b, nil
	default:
		return nil, fmt.Errorf("rqlite: unsupported value type %T", v)
	}
}

func asInt64(v any) (int64, error) {
	switch x := v.(type) {
	case json.Number:
		return x.Int64()
	case float64:
		return int64(x), nil
	case int64:
		return x, nil
	}
	return 0, fmt.Errorf("not a number: %T", v)
}
