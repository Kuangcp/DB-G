package app

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestClassifyError(t *testing.T) {
	cases := []struct {
		err  error
		want ErrorClass
	}{
		{context.DeadlineExceeded, ErrorClassTimeout},
		{errors.New("dial tcp 1.2.3.4:5432: i/o timeout"), ErrorClassTimeout},
		{errors.New("ERROR: password authentication failed for user"), ErrorClassAuth},
		{errors.New("dial tcp: connection refused"), ErrorClassNetwork},
		{errors.New("no such host"), ErrorClassNetwork},
		{errors.New("SQLSTATE 42601: syntax error"), ErrorClassSyntax},
		{errors.New("permission denied for table users"), ErrorClassPermission},
		{errors.New("boom"), ErrorClassUnknown},
	}
	for _, c := range cases {
		if got := ClassifyError(c.err); got != c.want {
			t.Fatalf("%v: class = %v want %v", c.err, got, c.want)
		}
	}
}

func TestDiagnosticLineRedactsSecrets(t *testing.T) {
	p := ConnProfile{Kind: "postgres", Host: "db.example", Port: 5432, Database: "app", Path: "postgres://user:secret@db.example/app"}
	line := DiagnosticLine(p, errors.New("password=topsecret connection refused"))
	if strings.Contains(line, "secret") || strings.Contains(line, "topsecret") {
		t.Fatalf("diagnostic line leaks secrets: %q", line)
	}
	for _, want := range []string{"class=network", "kind=postgres", "target=db.example:5432", "db=app"} {
		if !strings.Contains(line, want) {
			t.Fatalf("diagnostic line missing %q: %q", want, line)
		}
	}
}
