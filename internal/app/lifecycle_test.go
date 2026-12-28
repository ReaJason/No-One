package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/sessiontest"
	"noone/internal/store"
)

func TestWorkspaceSingleInstanceLockAndRelease(t *testing.T) {
	ws := t.TempDir()

	svc1, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}

	// Second concurrent open on the same workspace without SkipLock must fail with ErrWorkspaceLocked
	svc2, err := Open(Options{WorkspaceDir: ws})
	if err == nil {
		_ = svc2.Close()
		_ = svc1.Close()
		t.Fatal("expected second concurrent Open on locked workspace to fail")
	}
	if !errors.Is(err, ErrWorkspaceLocked) {
		_ = svc1.Close()
		t.Fatalf("second Open error = %v, want ErrWorkspaceLocked", err)
	}

	if err := svc1.Close(); err != nil {
		t.Fatalf("svc1.Close: %v", err)
	}

	// Reopening after Close must succeed
	svc3, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("reopen after Close failed: %v", err)
	}
	_ = svc3.Close()

	// Failed initialization (newer schema version) must release workspace lock so subsequent Open works once resolved.
	dbPath := filepath.Join(ws, "noone.db")
	rawDB, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)", dbPath))
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if _, err := rawDB.Exec(`PRAGMA user_version = 99`); err != nil {
		_ = rawDB.Close()
		t.Fatalf("bump user_version: %v", err)
	}
	_ = rawDB.Close()

	if svcFail, err := Open(Options{WorkspaceDir: ws}); err == nil {
		_ = svcFail.Close()
		t.Fatal("expected Open with unsupported schema version to fail")
	} else if !errors.Is(err, store.ErrUnsupportedSchemaVersion) {
		t.Fatalf("Open with newer schema error = %v, want ErrUnsupportedSchemaVersion", err)
	}

	if err := os.Remove(dbPath); err != nil {
		t.Fatalf("remove incompatible db: %v", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(dbPath + suffix)
	}
	svc4, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("reopen after failed initialization should succeed (lock released): %v", err)
	}
	_ = svc4.Close()
}

func TestConcurrentGroupMovesPreventCycles(t *testing.T) {
	ws := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	grpA, err := svc.CreateSiteGroup(ctx, CreateSiteGroupInput{Name: "Group A"})
	if err != nil {
		t.Fatalf("CreateSiteGroup A: %v", err)
	}
	grpB, err := svc.CreateSiteGroup(ctx, CreateSiteGroupInput{Name: "Group B"})
	if err != nil {
		t.Fatalf("CreateSiteGroup B: %v", err)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		p := grpB.ID
		_, moveErr := svc.UpdateSiteGroup(ctx, grpA.ID, UpdateSiteGroupInput{ParentID: &p, HasParent: true})
		errCh <- moveErr
	}()
	go func() {
		defer wg.Done()
		<-start
		p := grpA.ID
		_, moveErr := svc.UpdateSiteGroup(ctx, grpB.ID, UpdateSiteGroupInput{ParentID: &p, HasParent: true})
		errCh <- moveErr
	}()
	close(start)
	wg.Wait()
	close(errCh)

	rejectedCount := 0
	for moveErr := range errCh {
		if moveErr != nil {
			rejectedCount++
		}
	}
	if rejectedCount == 0 {
		t.Fatal("expected at least one concurrent opposing group move to be rejected")
	}

	groups, err := svc.ListSiteGroups(ctx)
	if err != nil {
		t.Fatalf("ListSiteGroups: %v", err)
	}
	byID := make(map[string]store.SiteGroup, len(groups))
	for _, g := range groups {
		byID[g.ID] = g
	}
	for _, g := range groups {
		if _, err := walkGroupAncestors(byID, g.ID, ""); err != nil {
			t.Fatalf("cyclic hierarchy detected after concurrent moves: %v", err)
		}
	}
}

func TestSiteGroupParentValidationAndDepthBoundaries(t *testing.T) {
	ws := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	mustCreate := func(name string, parentID *string) *store.SiteGroup {
		t.Helper()
		g, createErr := svc.CreateSiteGroup(ctx, CreateSiteGroupInput{Name: name, ParentID: parentID})
		if createErr != nil {
			t.Fatalf("CreateSiteGroup(%q): %v", name, createErr)
		}
		return g
	}

	missingParent := "grp-nonexistent"
	if _, err := svc.CreateSiteGroup(ctx, CreateSiteGroupInput{Name: "Orphan", ParentID: &missingParent}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("create with missing parent err = %v, want ErrInvalidInput", err)
	}

	// Build 3-level chain A -> B -> C and verify self-parent, missing-parent, and multi-hop descendant cycle rejection.
	grpA := mustCreate("A", nil)
	grpB := mustCreate("B", &grpA.ID)
	grpC := mustCreate("C", &grpB.ID)

	if _, err := svc.UpdateSiteGroup(ctx, grpA.ID, UpdateSiteGroupInput{ParentID: &grpA.ID, HasParent: true}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("self parent move err = %v, want ErrInvalidInput", err)
	}
	if _, err := svc.UpdateSiteGroup(ctx, grpA.ID, UpdateSiteGroupInput{ParentID: &missingParent, HasParent: true}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("move to missing parent err = %v, want ErrInvalidInput", err)
	}
	if _, err := svc.UpdateSiteGroup(ctx, grpA.ID, UpdateSiteGroupInput{ParentID: &grpC.ID, HasParent: true}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("multi-hop descendant cycle move err = %v, want ErrInvalidInput", err)
	}

	// Build destination chain D1 -> D2 -> D3 (depth 3) and subtree S1 -> S2 -> S3 (height 3).
	grpD1 := mustCreate("D1", nil)
	grpD2 := mustCreate("D2", &grpD1.ID)
	grpD3 := mustCreate("D3", &grpD2.ID)

	grpS1 := mustCreate("S1", nil)
	grpS2 := mustCreate("S2", &grpS1.ID)
	grpS3 := mustCreate("S3", &grpS2.ID)

	// Depth 3 + height 3 = 6 > MaxGroupDepth (5): rejected.
	if _, err := svc.UpdateSiteGroup(ctx, grpS1.ID, UpdateSiteGroupInput{ParentID: &grpD3.ID, HasParent: true}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("move exceeding MaxGroupDepth err = %v, want ErrInvalidInput", err)
	}

	// Depth 2 + height 3 = 5 == MaxGroupDepth: allowed.
	moved, err := svc.UpdateSiteGroup(ctx, grpS1.ID, UpdateSiteGroupInput{ParentID: &grpD2.ID, HasParent: true})
	if err != nil {
		t.Fatalf("move at exact MaxGroupDepth failed: %v", err)
	}
	if moved.ParentID == nil || *moved.ParentID != grpD2.ID {
		t.Fatalf("moved parent_id = %v, want %q", moved.ParentID, grpD2.ID)
	}

	// Creating a 6th-level child under S3 (now at depth 5) must be rejected.
	if _, err := svc.CreateSiteGroup(ctx, CreateSiteGroupInput{Name: "S4", ParentID: &grpS3.ID}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("create exceeding MaxGroupDepth err = %v, want ErrInvalidInput", err)
	}
}

func TestDraftPSKExpirationAndEviction(t *testing.T) {
	ws := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	// Expired draft is rejected and evicted
	expiredID, _, err := svc.createDraftPSK()
	if err != nil {
		t.Fatalf("createDraftPSK: %v", err)
	}
	svc.mu.Lock()
	d := svc.draftPSKs[expiredID]
	d.expiresAt = time.Now().Add(-1 * time.Second)
	svc.draftPSKs[expiredID] = d
	svc.mu.Unlock()
	if _, err := svc.resolveDraftPSK(expiredID); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("resolve expired draft err = %v, want ErrInvalidInput", err)
	}

	// Exceeding maxActiveDraftPSKs evicts oldest entries while keeping newest valid
	var firstID, lastID string
	for i := range maxActiveDraftPSKs + 3 {
		id, _, err := svc.createDraftPSK()
		if err != nil {
			t.Fatalf("createDraftPSK[%d]: %v", i, err)
		}
		if i == 0 {
			firstID = id
		}
		lastID = id
	}
	svc.mu.Lock()
	count := len(svc.draftPSKs)
	svc.mu.Unlock()
	if count > maxActiveDraftPSKs {
		t.Fatalf("draftPSKs count = %d, exceeds maxActiveDraftPSKs=%d", count, maxActiveDraftPSKs)
	}
	if _, err := svc.resolveDraftPSK(firstID); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("oldest evicted draft unexpectedly resolved: %v", err)
	}
	if psk, err := svc.resolveDraftPSK(lastID); err != nil || len(psk) != 32 {
		t.Fatalf("newest draft failed to resolve: len=%d err=%v", len(psk), err)
	}
}

func TestCollectionRunDeduplicationCrashRecoveryAndLiveDBExportGuard(t *testing.T) {
	ws := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:     "Lifecycle-Site",
		Runtime:  "nodejs",
		Endpoint: "http://127.0.0.1:1/never",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// Exporting database onto the active live noone.db must be refused
	liveDBPath := filepath.Join(ws, "noone.db")
	if _, err := svc.ExportDatabase(ctx, liveDBPath); err == nil {
		t.Fatal("ExportDatabase onto live noone.db unexpectedly succeeded")
	}

	// Concurrent active run on same site is deduplicated with ErrAlreadyRunning
	now := time.Now().UTC().Format(time.RFC3339Nano)
	run1 := store.CollectionRun{
		ID:        "run_active_1",
		SiteID:    site.ID,
		Status:    "running",
		StartedAt: now,
	}
	if _, _, err := svc.Store().StartCollectionRun(ctx, run1); err != nil {
		t.Fatalf("StartCollectionRun(run1): %v", err)
	}
	run2 := store.CollectionRun{
		ID:        "run_active_2",
		SiteID:    site.ID,
		Status:    "running",
		StartedAt: now,
	}
	if _, _, err := svc.Store().StartCollectionRun(ctx, run2); !errors.Is(err, store.ErrAlreadyRunning) {
		t.Fatalf("concurrent StartCollectionRun err = %v, want store.ErrAlreadyRunning", err)
	}

	// Close and reopen simulates crash recovery: running -> interrupted
	if err := svc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	runs, err := reopened.ListRuns(ctx, site.ID, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListRuns after recovery: runs=%+v err=%v", runs, err)
	}
	if runs[0].ID != "run_active_1" || runs[0].Status != "interrupted" {
		t.Fatalf("recovered run = %+v, want status=interrupted", runs[0])
	}
}

func TestConcurrentPluginCacheMergePreservesStagedEntries(t *testing.T) {
	ws := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	psk := bytes.Repeat([]byte{0x37}, 32)
	bothInFlight := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	arrived := 0
	pluginPayloads := map[string]int{}

	srv, _ := sessiontest.NewServer(t, psk, func(_ context.Context, request map[string]any) map[string]any {
		pid, _ := request["plugin_id"].(string)
		_, hasPayload := request["payload"].([]byte)
		mu.Lock()
		_, seen := pluginPayloads[pid]
		if hasPayload {
			pluginPayloads[pid]++
		}
		wait := false
		if hasPayload && !seen && (pid == "plugin.a" || pid == "plugin.b") {
			arrived++
			wait = true
			if arrived == 2 {
				close(bothInFlight)
			}
		}
		mu.Unlock()
		if wait {
			select {
			case <-ctx.Done():
				return nil
			case <-release:
			}
		}
		return map[string]any{
			"status": "ok", "runtime": "node", "cache_mode": "vm_context",
			"cache_hit": hasPayload == false, "duration_ms": int64(2),
			"data": map[string]any{"ok": true, "pid": pid},
		}
	})

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:     "Concurrent-Plugin-Site",
		Runtime:  "nodejs",
		Endpoint: srv.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	payloadB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("p"), 16))
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, pid := range []string{"plugin.a", "plugin.b"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, execErr := svc.ExecSitePlugin(ctx, AdminActor(), site.ID, ExecSitePluginInput{
				PluginID:      id,
				PluginVer:     "1.0.0",
				PayloadBase64: payloadB64,
				Cache:         true,
			})
			errs <- execErr
		}(pid)
	}

	select {
	case <-bothInFlight:
	case <-time.After(3 * time.Second):
		close(release)
		wg.Wait()
		close(errs)
		var execErrors []error
		for execErr := range errs {
			execErrors = append(execErrors, execErr)
		}
		mu.Lock()
		counts := map[string]int{}
		maps.Copy(counts, pluginPayloads)
		mu.Unlock()
		t.Fatalf("timed out waiting for concurrent plugin executions: errors=%v payload_counts=%v", execErrors, counts)
	}
	close(release)
	wg.Wait()
	close(errs)
	for execErr := range errs {
		if execErr != nil {
			t.Fatalf("ExecSitePlugin failed: %v", execErr)
		}
	}

	for _, pid := range []string{"plugin.a", "plugin.b"} {
		_, execErr := svc.ExecSitePlugin(ctx, AdminActor(), site.ID, ExecSitePluginInput{
			PluginID: pid, PluginVer: "1.0.0", PayloadBase64: payloadB64, Cache: true,
		})
		if execErr != nil {
			t.Fatalf("cached ExecSitePlugin(%s): %v", pid, execErr)
		}
	}
	mu.Lock()
	gotA := pluginPayloads["plugin.a"]
	gotB := pluginPayloads["plugin.b"]
	mu.Unlock()
	if gotA != 1 || gotB != 1 {
		t.Fatalf("payload upload counts = plugin.a:%d plugin.b:%d, want one each", gotA, gotB)
	}
}
