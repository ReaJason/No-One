package opsec

import "testing"

func TestCatalogAndRouteToolMappings(t *testing.T) {
	ops := Catalog()
	if len(ops) == 0 {
		t.Fatal("catalog must not be empty")
	}
	seenWarnings := make(map[string]string, len(ops))
	for _, op := range ops {
		if op.ID == "" || op.Title == "" || op.Warning == "" {
			t.Fatalf("incomplete OPSE operation: %+v", op)
		}
		if prevID, exists := seenWarnings[op.Warning]; exists {
			t.Fatalf("duplicate OPSEC warning text between %q and %q: %q", prevID, op.ID, op.Warning)
		}
		seenWarnings[op.Warning] = op.ID
		if !op.NoOpsec {
			t.Fatalf("catalog operation %q is listed but not flagged NO OPSEC", op.ID)
		}
		got, ok := Lookup(op.ID)
		if !ok || got.ID != op.ID {
			t.Fatalf("Lookup(%q) failed: %+v %v", op.ID, got, ok)
		}
	}
	// commands are explicitly NO OPSEC
	op, ok := RoutePatternOperation("POST /api/sites/{id}/cmd/exec")
	if !ok || op.ID != OperationCommandExec || !op.NoOpsec {
		t.Fatalf("cmd.exec route mapping = %+v, %v", op, ok)
	}
	if _, ok := RoutePatternOperation("GET /api/sites/{id}/files/read"); ok {
		t.Fatal("read-only file route must not be classified NO OPSEC")
	}
	if op, ok := ToolOperation("exec_command"); !ok || op.ID != OperationCommandExec {
		t.Fatalf("exec_command tool mapping = %+v, %v", op, ok)
	}
	if _, ok := ToolOperation("file_list"); ok {
		t.Fatal("file_list tools must not be classified NO OPSEC")
	}
}
