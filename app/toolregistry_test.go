package app

import (
	"strings"
	"testing"
)

func TestToolRegistrySpecsAndPolicy(t *testing.T) {
	single := ToolSpecs(false, nil)
	multi := ToolSpecs(true, nil)
	if len(single) != len(readOnlyToolDefinitions) || len(multi) != len(readOnlyToolDefinitions) {
		t.Fatalf("specs single=%d multi=%d want=%d", len(single), len(multi), len(readOnlyToolDefinitions))
	}
	for _, spec := range single {
		if spec.Name == "" || spec.Description == "" || len(spec.Parameters) == 0 {
			t.Fatalf("incomplete single spec: %+v", spec)
		}
		if strings.Contains(string(spec.Parameters), `"connection"`) {
			t.Fatalf("single-connection schema must not expose connection: %s", spec.Name)
		}
	}
	for _, spec := range multi {
		if spec.Name == "" || spec.Description == "" || len(spec.Parameters) == 0 {
			t.Fatalf("incomplete multi spec: %+v", spec)
		}
		if spec.Name != "list_connections" && !strings.Contains(string(spec.Parameters), `"connection"`) {
			t.Fatalf("multi-connection schema missing connection: %s", spec.Name)
		}
	}
	if !ToolNeedsApproval("run_query") || !ToolNeedsApproval("fetch_more") ||
		!ToolNeedsApproval("explain_query") || !ToolNeedsApproval("table_stats") {
		t.Fatal("approval policy missing")
	}
	if ToolNeedsApproval("list_tables") || ToolNeedsApproval("load_skill") {
		t.Fatal("metadata/skill tools must not require approval")
	}
	if !ToolCacheable("describe_table") || !ToolCacheable("table_stats") {
		t.Fatal("metadata cache policy missing")
	}
	if ToolCacheable("run_query") || ToolCacheable("fetch_more") || ToolCacheable("load_skill") {
		t.Fatal("query/fetch/skill must not be cached")
	}
	for _, name := range []string{"run_query", "list_tables", "load_skill"} {
		if ToolDescription(name) == "" || !ToolReadOnly(name) {
			t.Fatalf("tool definition incomplete: %s", name)
		}
	}
	if _, ok := ToolDefinitionFor("unknown"); ok {
		t.Fatal("unknown tool must not resolve")
	}
}
