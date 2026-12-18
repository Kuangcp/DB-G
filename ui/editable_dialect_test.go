package ui

import (
	"context"
	"strings"
	"testing"

	"db-g/app"
	"db-g/engine"
)

type dialectEditSession struct {
	kind          string
	columnsSchema string
	columnsTable  string
	lastSQL       string
	lastArgs      []any
}

func (s *dialectEditSession) Open(context.Context) error { return nil }
func (s *dialectEditSession) Close() error               { return nil }
func (s *dialectEditSession) Caps() engine.Capabilities {
	return engine.CapEditableResult | engine.CapColumns | engine.CapFetchMore
}
func (s *dialectEditSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{
		Columns: []string{"ID", "NAME"},
		Rows:    [][]any{{int64(1), "alice"}},
		IsQuery: true,
	}, nil
}
func (s *dialectEditSession) ColumnsIn(_ context.Context, schema, table string) ([]engine.Column, error) {
	s.columnsSchema, s.columnsTable = schema, table
	switch s.kind {
	case "oracle":
		return []engine.Column{
			{Name: "ID", Type: "number(10)", PrimaryKey: true},
			{Name: "NAME", Type: "varchar2(50)", Nullable: true},
		}, nil
	default:
		return []engine.Column{
			{Name: "ID", Type: "bigint", PrimaryKey: true},
			{Name: "NAME", Type: "nvarchar(50)", Nullable: true},
		}, nil
	}
}
func (s *dialectEditSession) Begin(context.Context) (engine.Tx, error) {
	return &dialectEditTx{session: s}, nil
}

type dialectEditTx struct{ session *dialectEditSession }

func (t *dialectEditTx) Exec(_ context.Context, query string, args ...any) (int64, error) {
	t.session.lastSQL = query
	t.session.lastArgs = append([]any(nil), args...)
	return 1, nil
}
func (t *dialectEditTx) Commit() error   { return nil }
func (t *dialectEditTx) Rollback() error { return nil }

func TestDialectResultEditingQualifiesSchema(t *testing.T) {
	cases := []struct {
		kind      string
		query     string
		schema    string
		table     string
		preview   string
		updateSQL string
		port      int
		database  string
		options   map[string]string
	}{
		{
			kind: "sqlserver", query: "SELECT ID, NAME FROM [sales].[orders]", schema: "sales", table: "orders",
			preview:   `UPDATE [sales].[orders] SET [NAME] = 'alice2' WHERE [ID] = 1`,
			updateSQL: `UPDATE [sales].[orders] SET [NAME] = @p1 WHERE [ID] = @p2`,
			port:      1433, database: "db",
		},
		{
			kind: "oracle", query: `SELECT ID, NAME FROM "SCOTT"."EMP"`, schema: "SCOTT", table: "EMP",
			preview:   `UPDATE "SCOTT"."EMP" SET "NAME" = 'alice2' WHERE "ID" = 1`,
			updateSQL: `UPDATE "SCOTT"."EMP" SET "NAME" = :1 WHERE "ID" = :2`,
			port:      1521, database: "ORCLPDB1", options: map[string]string{"connect_mode": "service"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			sess := &dialectEditSession{kind: tc.kind}
			if err := engine.RegisterExternal(tc.kind, engine.DriverMeta{
				Label: tc.kind, DefaultPort: tc.port, Console: engine.SyntaxSQL,
			}, func(engine.Profile) (engine.Session, error) { return sess, nil }); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { engine.RemoveExternal(tc.kind) })
			a := newConsoleRoot(t)
			a.history = app.OpenHistory(t.TempDir())
			p := app.ConnProfile{Name: tc.kind, Kind: tc.kind, Host: "db", Port: tc.port, Database: tc.database, Options: tc.options}
			added, err := a.store.AddProfile(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.openConn(added); err != nil {
				t.Fatal(err)
			}
			rec, err := a.consoleMgr().Create(added.ID, "")
			if err != nil {
				t.Fatal(err)
			}
			if !a.activateConsole(rec.ID) {
				t.Fatal("activate console failed")
			}
			a.setActiveText(tc.query)
			a.setSelection(0, len([]rune(tc.query)))
			tt := newRootTester(t, a, 1400, 800)
			tt.Frame()
			a.runSQL()
			waitStmts(t, a, tt, 1)
			tt.Frame()
			a.ensureEditState(a.currentRuntime().Result())
			if a.grid.plan == nil {
				t.Fatalf("query must be editable: %q", a.grid.readonly)
			}
			if a.grid.plan.Schema != tc.schema || a.grid.plan.Table != tc.table {
				t.Fatalf("plan = %+v", a.grid.plan)
			}
			if sess.columnsSchema != tc.schema || sess.columnsTable != tc.table {
				t.Fatalf("columns loaded for %q.%q", sess.columnsSchema, sess.columnsTable)
			}
			a.setCellEdit(0, 1, "alice2")
			lines, err := a.previewEdits()
			if err != nil || len(lines) != 1 || strings.TrimSuffix(lines[0], ";") != tc.preview {
				t.Fatalf("preview = %q err=%v want %q", lines, err, tc.preview)
			}
			if strings.Contains(lines[0], "@p") || strings.Contains(lines[0], ":1") {
				t.Fatalf("preview leaves placeholder: %q", lines[0])
			}
			if err := a.applyEditsSync(); err != nil {
				t.Fatal(err)
			}
			if sess.lastSQL != tc.updateSQL {
				t.Fatalf("executed SQL = %q want %q", sess.lastSQL, tc.updateSQL)
			}
			if len(sess.lastArgs) != 2 || sess.lastArgs[0] != "alice2" || sess.lastArgs[1] != int64(1) {
				t.Fatalf("args = %#v", sess.lastArgs)
			}
		})
	}
}
