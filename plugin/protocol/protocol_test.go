package protocol

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestValueRoundTrip(t *testing.T) {
	when := time.Date(2026, 12, 11, 12, 30, 45, 123456789, time.UTC)
	row := []any{
		nil,
		"hello",
		[]byte{0x00, 0xff, 0x7f},
		when,
		true,
		int64(math.MaxInt64),
		uint64(math.MaxUint64),
		float64(1.25),
		math.Inf(1),
		math.NaN(),
		[]any{int64(1), "two", nil},
		map[string]any{"k": int64(3), "nested": []any{"x"}},
	}
	encoded := EncodeRow(row)
	raw, err := json.Marshal(encoded)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []Value
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	got, err := DecodeRow(decoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(row) {
		t.Fatalf("len = %d, want %d", len(got), len(row))
	}
	if got[0] != nil {
		t.Fatalf("null = %#v", got[0])
	}
	if got[1] != "hello" {
		t.Fatalf("string = %#v", got[1])
	}
	if !reflect.DeepEqual(got[2], []byte{0x00, 0xff, 0x7f}) {
		t.Fatalf("bytes = %#v", got[2])
	}
	if !got[3].(time.Time).Equal(when) {
		t.Fatalf("time = %#v", got[3])
	}
	if got[4] != true {
		t.Fatalf("bool = %#v", got[4])
	}
	if got[5] != int64(math.MaxInt64) {
		t.Fatalf("max int = %#v", got[5])
	}
	if got[6] != uint64(math.MaxUint64) {
		t.Fatalf("max uint = %#v", got[6])
	}
	if got[7] != 1.25 {
		t.Fatalf("float = %#v", got[7])
	}
	if !math.IsInf(got[8].(float64), 1) {
		t.Fatalf("inf = %#v", got[8])
	}
	if !math.IsNaN(got[9].(float64)) {
		t.Fatalf("nan = %#v", got[9])
	}
	if !reflect.DeepEqual(got[10], []any{int64(1), "two", nil}) {
		t.Fatalf("array = %#v", got[10])
	}
	wantMap := map[string]any{"k": int64(3), "nested": []any{"x"}}
	if !reflect.DeepEqual(got[11], wantMap) {
		t.Fatalf("map = %#v", got[11])
	}
}

func TestDecodeValueRejectsUnknown(t *testing.T) {
	if _, err := DecodeValue(Value{T: "bogus"}); err == nil {
		t.Fatal("unknown type must fail")
	}
	if _, err := DecodeValue(Value{T: TypeInt, V: "not-a-number"}); err == nil {
		t.Fatal("invalid int must fail")
	}
}

func TestRequestRoundTrip(t *testing.T) {
	req, err := NewRequest(7, MethodSessionRun, RunParams{SessionID: "s1", SQL: "select 1", PageSize: 10, BudgetBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var msg Message
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.ID == nil || *msg.ID != 7 || msg.Method != MethodSessionRun {
		t.Fatalf("message = %+v", msg)
	}
	var params RunParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		t.Fatal(err)
	}
	if params.SQL != "select 1" || params.PageSize != 10 || params.BudgetBytes != 1024 {
		t.Fatalf("params = %+v", params)
	}
}

func TestToolRunRoundTrip(t *testing.T) {
	req, err := NewRequest(9, MethodToolRun, ToolRunParams{
		ToolID: "string", ActionID: "convert",
		Values:    map[string]any{"input": "a\nb", "dedupe": true, "quote": "single"},
		TimeoutMS: 5000,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var msg Message
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Method != MethodToolRun {
		t.Fatalf("method = %q", msg.Method)
	}
	var params ToolRunParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		t.Fatal(err)
	}
	if params.ToolID != "string" || params.ActionID != "convert" || params.TimeoutMS != 5000 {
		t.Fatalf("params = %+v", params)
	}
	if params.Values["input"] != "a\nb" || params.Values["dedupe"] != true || params.Values["quote"] != "single" {
		t.Fatalf("values = %#v", params.Values)
	}

	res := ToolRunResult{Values: map[string]any{"output": "'a'\n'b'"}}
	body, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var back ToolRunResult
	if err := json.Unmarshal(body, &back); err != nil {
		t.Fatal(err)
	}
	if back.Values["output"] != "'a'\n'b'" {
		t.Fatalf("output = %#v", back.Values)
	}
}

func TestNotificationWithoutParams(t *testing.T) {
	note, err := NewNotification(MethodShutdown, nil)
	if err != nil {
		t.Fatal(err)
	}
	if note.Params != nil {
		t.Fatalf("params = %s, want nil", note.Params)
	}
}

func TestResourceAndRecordWireRoundTrip(t *testing.T) {
	page := ResourcePage{
		Resources: []Resource{{ID: "a", Parent: "root", Kind: "index", Name: "one", HasChildren: true}},
		Cursor:    "next", Done: false,
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	var got ResourcePage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Resources) != 1 || got.Resources[0].ID != "a" || !got.Resources[0].HasChildren || got.Cursor != "next" {
		t.Fatalf("page = %+v", got)
	}

	records := RecordPage{
		Columns: []string{"id", "body"},
		Rows:    [][]Value{EncodeRow([]any{int64(1), []byte{1, 2}})},
		IDs:     []string{"r1"},
		Total:   1,
	}
	raw, err = json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	var gotRecords RecordPage
	if err := json.Unmarshal(raw, &gotRecords); err != nil {
		t.Fatal(err)
	}
	row, err := DecodeRow(gotRecords.Rows[0])
	if err != nil || row[0] != int64(1) {
		t.Fatalf("row = %#v, %v", row, err)
	}

	detail := RecordDetail{Body: []byte(`{"a":1}`), Row: EncodeRow([]any{"x"})}
	raw, err = json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	var gotDetail RecordDetail
	if err := json.Unmarshal(raw, &gotDetail); err != nil {
		t.Fatal(err)
	}
	if string(gotDetail.Body) != `{"a":1}` {
		t.Fatalf("body = %q", gotDetail.Body)
	}
}
