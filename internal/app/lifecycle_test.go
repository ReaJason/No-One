package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"noone/internal/nnep"
	"noone/internal/secrets"
	"noone/internal/store"
)

func TestWorkspaceSingleInstanceLockAndRelease(t *testing.T) {
	ws := t.TempDir()
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}

	svc1, err := Open(Options{WorkspaceDir: ws, SecretStore: sec})
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}

	// Second concurrent open on the same workspace without SkipLock must fail
	if svc2, err := Open(Options{WorkspaceDir: ws, SecretStore: sec}); err == nil {
		_ = svc2.Close()
		_ = svc1.Close()
		t.Fatal("expected second concurrent Open on locked workspace to fail")
	}

	if err := svc1.Close(); err != nil {
		t.Fatalf("svc1.Close: %v", err)
	}

	// Reopening after Close must succeed
	svc3, err := Open(Options{WorkspaceDir: ws, SecretStore: sec})
	if err != nil {
		t.Fatalf("reopen after Close failed: %v", err)
	}
	_ = svc3.Close()
}

func TestDraftPSKExpirationAndEviction(t *testing.T) {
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
	for i := 0; i < maxActiveDraftPSKs+3; i++ {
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
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	svc, err := Open(Options{WorkspaceDir: ws, SecretStore: sec})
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
	reopened, err := Open(Options{WorkspaceDir: ws, SecretStore: sec})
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
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	svc, err := Open(Options{WorkspaceDir: ws, SecretStore: sec})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	var keys nnep.DerivedKeys
	bothInFlight := make(chan struct{})
	release := make(chan struct{})
	var arrivedMu sync.Mutex
	arrived := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, reqKV, err := nnep.UnpackFrame(keys, false, raw, uint32(time.Now().Unix()))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		pid := string(reqKV["plugin_id"])
		if pid == "plugin.a" || pid == "plugin.b" {
			arrivedMu.Lock()
			arrived++
			if arrived == 2 {
				close(bothInFlight)
			}
			arrivedMu.Unlock()
			<-release
		}
		resKV, _ := nnep.EncodeKV(map[string][]byte{"ok": []byte("1"), "pid": []byte(pid)})
		respWire, err := nnep.PackFrame(keys, true, map[string][]byte{
			"status":      []byte("ok"),
			"runtime":     []byte("node"),
			"cache_mode":  []byte(nnep.CacheModeVMContext),
			"duration_ms": []byte("2"),
			"result":      resKV,
		}, uint32(time.Now().Unix()), nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:     "Concurrent-Plugin-Site",
		Runtime:  "nodejs",
		Endpoint: srv.URL,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := sec.Get(site.CredentialRef)
	if err != nil {
		t.Fatalf("sec.Get: %v", err)
	}
	keys, err = nnep.DeriveKeys(psk)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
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
		t.Fatal("timed out waiting for concurrent plugin executions")
	}
	close(release)
	wg.Wait()
	close(errs)
	for execErr := range errs {
		if execErr != nil {
			t.Fatalf("ExecSitePlugin failed: %v", execErr)
		}
	}

	svc.mu.Lock()
	cached := svc.pluginClients[site.ID]
	var gotA, gotB string
	if cached != nil {
		gotA = cached.staged["plugin.a"]
		gotB = cached.staged["plugin.b"]
	}
	svc.mu.Unlock()
	if gotA != "1.0.0" || gotB != "1.0.0" {
		t.Fatalf("merged staged cache = %+v, want both plugin.a=1.0.0 and plugin.b=1.0.0", cached)
	}
}
