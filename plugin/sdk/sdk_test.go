package sdk

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"db-g/plugin/protocol"
)

type testHandler struct{}

func (testHandler) Plugin() Info { return Info{ID: "test", Version: "1.0.0", Kinds: []string{"test"}} }
func (testHandler) Open(context.Context, protocol.Profile) (Session, error) {
	return &testSession{}, nil
}
func (testHandler) RunTool(_ context.Context, p protocol.ToolRunParams) (*protocol.ToolRunResult, error) {
	return &protocol.ToolRunResult{Values: map[string]any{
		"output": StringValue(p.Values, "input") + ":" + p.ActionID,
		"on":     BoolValue(p.Values, "on"),
	}}, nil
}

type testSession struct{}

func (s *testSession) Close() error { return nil }
func (s *testSession) Run(context.Context, protocol.RunParams) (*protocol.QueryResult, error) {
	return &protocol.QueryResult{IsQuery: true, Columns: []string{"n"}, Rows: [][]protocol.Value{protocol.EncodeRow([]any{int64(1)})}}, nil
}
func (s *testSession) ServerInfo(context.Context) (*protocol.ServerInfoResult, error) {
	return &protocol.ServerInfoResult{Database: "test", Version: "9"}, nil
}
func (s *testSession) Roots(context.Context) ([]protocol.Resource, error) {
	return []protocol.Resource{{ID: "root", Kind: "index", Name: "idx"}}, nil
}
func (s *testSession) Children(context.Context, string, string, string, int) (*protocol.ResourcePage, error) {
	return &protocol.ResourcePage{Done: true}, nil
}
func (s *testSession) ResourceDetail(context.Context, string) (*protocol.ResourceDetail, error) {
	return &protocol.ResourceDetail{Properties: []protocol.Property{{Key: "k", Label: "K", Value: "v"}}}, nil
}
func (s *testSession) RecordPage(context.Context, string, string, int) (*protocol.RecordPage, error) {
	return &protocol.RecordPage{Columns: []string{"id"}, Rows: [][]protocol.Value{protocol.EncodeRow([]any{"r1"})}, IDs: []string{"r1"}, Done: true}, nil
}
func (s *testSession) RecordDetail(ctx context.Context, resourceID, recordID string) (*protocol.RecordDetail, error) {
	return &protocol.RecordDetail{Columns: []string{"id"}, Row: protocol.EncodeRow([]any{recordID}), Body: []byte(`{"a":1}`)}, nil
}
func (s *testSession) Health(context.Context) (*protocol.Health, error) {
	return &protocol.Health{Status: "ok", Version: "9"}, nil
}
func (s *testSession) BeginTx(ctx context.Context) (Tx, error) {
	return &testTx{beginCtx: ctx}, nil
}

type testTx struct{ beginCtx context.Context }

func (t *testTx) Exec(context.Context, string, []any) (int64, error) {
	if err := t.beginCtx.Err(); err != nil {
		return 0, err
	}
	return 1, nil
}
func (t *testTx) Commit() error {
	return t.beginCtx.Err()
}
func (t *testTx) Rollback() error { return nil }

func TestServeDispatch(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- serve(inR, outW, testHandler{}) }()
	enc := json.NewEncoder(inW)
	dec := json.NewDecoder(outR)
	call := func(id int64, method string, params any) (json.RawMessage, *protocol.RPCError) {
		t.Helper()
		raw, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		if err := enc.Encode(protocol.Request{Version: protocol.Version, ID: id, Method: method, Params: raw}); err != nil {
			t.Fatal(err)
		}
		var msg protocol.Message
		if err := dec.Decode(&msg); err != nil {
			t.Fatal(err)
		}
		if msg.ID == nil || *msg.ID != id {
			t.Fatalf("response id = %v, want %d", msg.ID, id)
		}
		return msg.Result, msg.Error
	}

	if _, rpcErr := call(1, protocol.MethodHello, protocol.HelloParams{Protocol: protocol.ProtocolVersion}); rpcErr != nil {
		t.Fatalf("hello: %+v", rpcErr)
	}
	if _, rpcErr := call(2, protocol.MethodSessionOpen, protocol.OpenParams{SessionID: "s1", Profile: protocol.Profile{Kind: "test"}}); rpcErr != nil {
		t.Fatalf("open: %+v", rpcErr)
	}
	if _, rpcErr := call(20, protocol.MethodSessionOpen, protocol.OpenParams{SessionID: "s1", Profile: protocol.Profile{Kind: "test"}}); rpcErr == nil {
		t.Fatal("duplicate session id must fail")
	}
	if _, rpcErr := call(3, protocol.MethodServerInfo, protocol.SessionParams{SessionID: "s1"}); rpcErr != nil {
		t.Fatalf("server info: %+v", rpcErr)
	}
	raw, rpcErr := call(4, protocol.MethodResourcesRoots, protocol.ResourcesRootsParams{SessionID: "s1"})
	if rpcErr != nil {
		t.Fatalf("roots: %+v", rpcErr)
	}
	var roots protocol.ResourcesRootsResult
	if err := json.Unmarshal(raw, &roots); err != nil || len(roots.Resources) != 1 {
		t.Fatalf("roots = %+v, %v", roots, err)
	}
	raw, rpcErr = call(5, protocol.MethodRecordsPage, protocol.RecordsPageParams{SessionID: "s1", ResourceID: "root"})
	if rpcErr != nil {
		t.Fatalf("records: %+v", rpcErr)
	}
	var page protocol.RecordPage
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Rows) != 1 || page.IDs[0] != "r1" {
		t.Fatalf("page = %+v, %v", page, err)
	}
	if _, rpcErr := call(6, protocol.MethodHealthGet, protocol.HealthParams{SessionID: "s1"}); rpcErr != nil {
		t.Fatalf("health: %+v", rpcErr)
	}
	raw, rpcErr = call(12, protocol.MethodToolRun, protocol.ToolRunParams{
		ToolID: "string", ActionID: "convert",
		Values: map[string]any{"input": "hi", "on": true},
	})
	if rpcErr != nil {
		t.Fatalf("tool run: %+v", rpcErr)
	}
	var tool protocol.ToolRunResult
	if err := json.Unmarshal(raw, &tool); err != nil {
		t.Fatalf("tool run result: %v", err)
	}
	if tool.Values["output"] != "hi:convert" || tool.Values["on"] != true {
		t.Fatalf("tool values = %#v", tool.Values)
	}
	raw, rpcErr = call(8, protocol.MethodTxBegin, protocol.SessionParams{SessionID: "s1"})
	if rpcErr != nil {
		t.Fatalf("tx begin: %+v", rpcErr)
	}
	var txBegin protocol.TxBeginResult
	if err := json.Unmarshal(raw, &txBegin); err != nil || txBegin.TxID == "" {
		t.Fatalf("tx begin = %+v, %v", txBegin, err)
	}
	if _, rpcErr := call(9, protocol.MethodTxExec, protocol.TxExecParams{SessionID: "s1", TxID: txBegin.TxID, SQL: "UPDATE t SET x = 1"}); rpcErr != nil {
		t.Fatalf("tx exec: %+v", rpcErr)
	}
	if _, rpcErr := call(10, protocol.MethodTxCommit, protocol.TxParams{SessionID: "s1", TxID: txBegin.TxID}); rpcErr != nil {
		t.Fatalf("tx commit: %+v", rpcErr)
	}
	if _, rpcErr := call(7, protocol.MethodSessionClose, protocol.SessionParams{SessionID: "s1"}); rpcErr != nil {
		t.Fatalf("close: %+v", rpcErr)
	}
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
