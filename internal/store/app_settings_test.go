package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpsecModeDefaultsOnAndPersists(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "opsec.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	enabled, err := s.GetOpsecEnabled(ctx)
	if err != nil {
		t.Fatalf("GetOpsecEnabled(default): %v", err)
	}
	if !enabled {
		t.Fatal("OPSEC mode must default to enabled")
	}
	if err := s.SetOpsecEnabled(ctx, false); err != nil {
		t.Fatalf("SetOpsecEnabled(false): %v", err)
	}
	enabled, err = s.GetOpsecEnabled(ctx)
	if err != nil || enabled {
		t.Fatalf("GetOpsecEnabled(after disable) = %v, %v; want false", enabled, err)
	}
	if err := s.SetOpsecEnabled(ctx, true); err != nil {
		t.Fatalf("SetOpsecEnabled(true): %v", err)
	}
	enabled, err = s.GetOpsecEnabled(ctx)
	if err != nil || !enabled {
		t.Fatalf("GetOpsecEnabled(after enable) = %v, %v; want true", enabled, err)
	}
}
