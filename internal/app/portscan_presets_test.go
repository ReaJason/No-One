package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"noone/internal/portscan"
	"noone/internal/secrets"
	"noone/internal/store"
)

func openPresetTestApp(t *testing.T) *Service {
	t.Helper()
	ws := t.TempDir()
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	svc, err := Open(Options{WorkspaceDir: ws, SecretStore: sec})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func TestPortScanPresetsCRUDAndEffectiveCatalog(t *testing.T) {
	ctx := context.Background()
	svc := openPresetTestApp(t)
	actor := AdminActor()

	initialCatalog, initialPresets, err := svc.EffectiveRiskPortCatalog(ctx)
	if err != nil {
		t.Fatalf("EffectiveRiskPortCatalog: %v", err)
	}
	if len(initialPresets) != len(portscan.DefaultRiskPortPresets()) {
		t.Fatalf("initial preset count = %d, want %d", len(initialPresets), len(portscan.DefaultRiskPortPresets()))
	}
	if len(initialCatalog) != len(portscan.CommonRiskPorts()) {
		t.Fatalf("initial catalog count = %d, want %d", len(initialCatalog), len(portscan.CommonRiskPorts()))
	}

	created, err := svc.CreatePortScanPreset(ctx, actor, PortScanPresetInput{
		Name:        "Internal Admin",
		Description: "Internal ops ports",
		RiskLevel:   "high",
		PortsExpr:   "8443, 9090-9091",
	})
	if err != nil {
		t.Fatalf("CreatePortScanPreset: %v", err)
	}
	if created.Builtin || len(created.Ports) != 3 || created.Ports[0] != 8443 || created.Ports[2] != 9091 {
		t.Fatalf("unexpected created preset: %+v", created)
	}

	// Duplicate name (case-insensitive) must fail with ErrConflict.
	if _, err := svc.CreatePortScanPreset(ctx, actor, PortScanPresetInput{
		Name:      "internal admin",
		RiskLevel: "medium",
		Ports:     []int{9999},
	}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate name err = %v, want ErrConflict", err)
	}

	// Custom preset ports are included in the effective catalog and classified cleanly.
	updatedCatalog, _, err := svc.EffectiveRiskPortCatalog(ctx)
	if err != nil {
		t.Fatalf("EffectiveRiskPortCatalog after create: %v", err)
	}
	foundCustom := false
	for _, spec := range updatedCatalog {
		if spec.Port == 9090 {
			foundCustom = true
			if spec.Service != "Internal Admin" || spec.RiskLevel != "high" {
				t.Fatalf("unexpected custom port spec: %+v", spec)
			}
		}
	}
	if !foundCustom {
		t.Fatal("expected custom port 9090 in effective catalog")
	}

	// Built-in preset can be edited and restored via ResetPortScanPresets while preserving custom presets.
	edited, err := svc.UpdatePortScanPreset(ctx, actor, "database", PortScanPresetInput{
		Name:      "Core Databases",
		RiskLevel: "critical",
		PortsExpr: "3306, 6379, 6380",
	})
	if err != nil {
		t.Fatalf("UpdatePortScanPreset(database): %v", err)
	}
	if edited.Name != "Core Databases" || !edited.Builtin || len(edited.Ports) != 3 {
		t.Fatalf("unexpected edited preset: %+v", edited)
	}

	resetList, err := svc.ResetPortScanPresets(ctx, actor)
	if err != nil {
		t.Fatalf("ResetPortScanPresets: %v", err)
	}
	var dbRestored, customKept bool
	for _, p := range resetList {
		if p.ID == "database" && p.Name == "Database & Cache" && len(p.Ports) == 9 {
			dbRestored = true
		}
		if p.ID == created.ID {
			customKept = true
		}
	}
	if !dbRestored || !customKept {
		t.Fatalf("reset mismatch: dbRestored=%v customKept=%v list=%+v", dbRestored, customKept, resetList)
	}

	if err := svc.DeletePortScanPreset(ctx, actor, created.ID); err != nil {
		t.Fatalf("DeletePortScanPreset: %v", err)
	}
	if err := svc.DeletePortScanPreset(ctx, actor, created.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second delete err = %v, want ErrNotFound", err)
	}
}
