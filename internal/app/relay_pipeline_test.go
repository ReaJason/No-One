package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"noone/internal/comm/relay"
	"noone/internal/store"
)

func openTestServiceForRelay(t *testing.T) *Service {
	t.Helper()
	svc, err := Open(Options{
		WorkspaceDir: t.TempDir(),
		SkipLock:     true,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func TestRelayPipelineServiceLifecycleAndHotReload(t *testing.T) {
	ctx := context.Background()
	svc := openTestServiceForRelay(t)

	// Built-ins seeded on Open.
	initial, err := svc.ListRelayPipelines(ctx)
	if err != nil {
		t.Fatalf("ListRelayPipelines: %v", err)
	}
	builtins := relay.BuiltinPipelines()
	if len(initial) < len(builtins) {
		t.Fatalf("expected >= %d builtin pipelines, got %d", len(builtins), len(initial))
	}

	// Built-ins cannot be edited or deleted.
	if _, err := svc.UpdateRelayPipeline(ctx, builtins[0].ID, relay.PipelineSpec{
		Name:        "Edit Builtin",
		Concurrency: relay.ConcurrencySerial,
	}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("UpdateRelayPipeline(builtin) err = %v, want ErrAccessDenied", err)
	}
	if err := svc.DeleteRelayPipeline(ctx, builtins[0].ID); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("DeleteRelayPipeline(builtin) err = %v, want ErrAccessDenied", err)
	}

	// Create custom pipeline with required input.
	created, err := svc.CreateRelayPipeline(ctx, relay.PipelineSpec{
		Name:        "Token Relay",
		Description: "Custom token pipeline",
		Concurrency: relay.ConcurrencySerial,
		Inputs: []relay.InputFieldSpec{
			{Key: "token_url", Label: "Token URL", Required: true},
			{Key: "header_name", Label: "Header", DefaultValue: "X-CSRF-Token"},
		},
	})
	if err != nil {
		t.Fatalf("CreateRelayPipeline: %v", err)
	}
	if created.ID == "" || created.IsBuiltin || created.SpecHash == "" {
		t.Fatalf("unexpected created pipeline: %+v", created)
	}

	// Creating site missing required relay input fails with ErrCodeInvalidPipeline.
	if _, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:            "Missing Vars Site",
		Runtime:         "php",
		Endpoint:        "http://127.0.0.1:8080/a.php",
		RelayPipelineID: created.ID,
	}); err == nil {
		t.Fatalf("expected CreateSite without required relay_vars to fail")
	} else {
		var re *relay.RelayError
		if !errors.As(err, &re) || re.Code != relay.ErrCodeInvalidPipeline {
			t.Fatalf("expected RelayError(%s), got %v", relay.ErrCodeInvalidPipeline, err)
		}
	}

	// Create site with valid relay_vars succeeds and populates default input.
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:            "Bound Site",
		Runtime:         "php",
		Endpoint:        "http://127.0.0.1:8080/a.php",
		RelayPipelineID: created.ID,
		RelayVars:       map[string]string{"token_url": "/csrf"},
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if site.RelayPipelineID != created.ID || site.RelayVars["header_name"] != "X-CSRF-Token" {
		t.Fatalf("unexpected site relay binding: id=%q vars=%+v", site.RelayPipelineID, site.RelayVars)
	}

	// Deleting in-use pipeline fails with store.ErrRelayPipelineInUse.
	if err := svc.DeleteRelayPipeline(ctx, created.ID); !errors.Is(err, store.ErrRelayPipelineInUse) {
		t.Fatalf("DeleteRelayPipeline(in-use) err = %v, want ErrRelayPipelineInUse", err)
	}

	// Acquire an active session and record route key before in-place update.
	resolvedBefore, err := svc.resolveActiveSiteAndKeys(ctx, site.ID)
	if err != nil {
		t.Fatalf("resolveActiveSiteAndKeys: %v", err)
	}
	if resolvedBefore.RelayPipeline == nil || resolvedBefore.RelayPipeline.ID != created.ID {
		t.Fatalf("resolvedSiteContext missing RelayPipeline: %+v", resolvedBefore)
	}
	if _, err := svc.acquireSiteSession(resolvedBefore, svc.pingTimeout); err != nil {
		t.Fatalf("acquireSiteSession: %v", err)
	}
	if _, ok := svc.sessions.GetSession(site.ID); !ok {
		t.Fatalf("expected active session for %s before update", site.ID)
	}
	routeKeyBefore := svc.SiteProxyTopologyMeta(site.ID).RouteKey

	// Update custom pipeline in-place: RouteKey changes and active session is invalidated for hot reload.
	updated, err := svc.UpdateRelayPipeline(ctx, created.ID, relay.PipelineSpec{
		Name:        "Token Relay Updated",
		Description: "Updated concurrency",
		Concurrency: relay.ConcurrencyIndependent,
		Inputs: []relay.InputFieldSpec{
			{Key: "token_url", Label: "Token URL", Required: true},
			{Key: "header_name", Label: "Header", DefaultValue: "X-CSRF-Token"},
		},
	})
	if err != nil {
		t.Fatalf("UpdateRelayPipeline: %v", err)
	}
	if updated.SpecHash == created.SpecHash {
		t.Fatalf("expected SpecHash to change on concurrency change")
	}
	routeKeyAfter := svc.SiteProxyTopologyMeta(site.ID).RouteKey
	if routeKeyAfter == routeKeyBefore {
		t.Fatalf("expected RouteKey to change after bound relay pipeline update (%s == %s)", routeKeyAfter, routeKeyBefore)
	}
	if !svc.sessions.IsRevoked(site.ID) {
		t.Fatalf("expected active session for %s to be revoked after relay pipeline update", site.ID)
	}
	resolvedAfter, err := svc.resolveActiveSiteAndKeys(ctx, site.ID)
	if err != nil {
		t.Fatalf("resolveActiveSiteAndKeys after update: %v", err)
	}
	if resolvedAfter.RelayPipeline == nil || resolvedAfter.RelayPipeline.SpecHash != updated.SpecHash {
		t.Fatalf("expected reloaded site context to have updated RelayPipeline hash %s, got %+v", updated.SpecHash, resolvedAfter.RelayPipeline)
	}

	// Import with colliding ID generates a fresh non-builtin ID.
	imported, err := svc.ImportRelayPipeline(ctx, relay.PipelineSpec{
		ID:          created.ID,
		Name:        "Imported Copy",
		IsBuiltin:   true,
		Concurrency: relay.ConcurrencySerial,
	})
	if err != nil {
		t.Fatalf("ImportRelayPipeline: %v", err)
	}
	if imported.ID == created.ID || imported.IsBuiltin {
		t.Fatalf("expected fresh non-builtin ID on colliding import, got %+v", imported)
	}

	// UpdateSite with empty RelayPipelineID clears binding, allowing deletion.
	empty := ""
	unbound, err := svc.UpdateSite(ctx, site.ID, UpdateSiteInput{
		RelayPipelineID: &empty,
	})
	if err != nil {
		t.Fatalf("UpdateSite unbind: %v", err)
	}
	if unbound.RelayPipelineID != "" || unbound.RelayPipeline != nil || len(unbound.RelayVars) != 0 {
		t.Fatalf("expected cleared relay binding, got id=%q rp=%v vars=%+v", unbound.RelayPipelineID, unbound.RelayPipeline, unbound.RelayVars)
	}
	if err := svc.DeleteRelayPipeline(ctx, created.ID); err != nil {
		t.Fatalf("DeleteRelayPipeline after unbind: %v", err)
	}
}

func TestSiteShareRelayPipelineExportImportDedup(t *testing.T) {
	ctx := context.Background()
	srcSvc := openTestServiceForRelay(t)

	customPipe, err := srcSvc.CreateRelayPipeline(ctx, relay.PipelineSpec{
		Name:        "Shareable Relay",
		Description: "Exported with site share link",
		Concurrency: relay.ConcurrencySerial,
		Inputs: []relay.InputFieldSpec{
			{Key: "api_key", Label: "API Key", Required: true},
		},
	})
	if err != nil {
		t.Fatalf("CreateRelayPipeline: %v", err)
	}

	site, err := srcSvc.CreateSite(ctx, CreateSiteInput{
		Name:            "Shared Relay Site",
		Runtime:         "php",
		Endpoint:        "http://127.0.0.1:8080/shared.php",
		RelayPipelineID: customPipe.ID,
		RelayVars:       map[string]string{"api_key": "raw-api-key-123"},
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	links, err := srcSvc.BuildSiteShareLinks(ctx, CreateSiteShareLinksInput{
		SiteIDs:      []string{site.ID},
		IncludeProxy: false,
	})
	if err != nil || len(links) != 1 {
		t.Fatalf("BuildSiteShareLinks: %+v err=%v", links, err)
	}

	// Import into a brand-new workspace: auto-creates the custom pipeline and binds the site.
	dstSvc := openTestServiceForRelay(t)
	res1, err := dstSvc.ImportSiteShareLinks(ctx, ImportSiteShareInput{
		Links:          []string{links[0].ShareLink},
		ConflictPolicy: ShareConflictCreate,
		ProxyMode:      ShareProxyClear,
	})
	if err != nil || len(res1.Created) != 1 {
		t.Fatalf("ImportSiteShareLinks(dst #1): %+v err=%v", res1, err)
	}
	importedSite1 := res1.Created[0]
	if importedSite1.RelayPipelineID == "" || importedSite1.RelayPipeline == nil {
		t.Fatalf("imported site missing relay pipeline: %+v", importedSite1)
	}
	if importedSite1.RelayVars["api_key"] != "raw-api-key-123" {
		t.Fatalf("imported site relay_vars mismatch: %+v", importedSite1.RelayVars)
	}
	pipesAfterFirst, err := dstSvc.ListRelayPipelines(ctx)
	if err != nil {
		t.Fatalf("ListRelayPipelines: %v", err)
	}

	// Import a second copy of the same share link: deduplicates by spec_hash without creating another pipeline.
	res2, err := dstSvc.ImportSiteShareLinks(ctx, ImportSiteShareInput{
		Links:          []string{links[0].ShareLink},
		ConflictPolicy: ShareConflictCreate,
		ProxyMode:      ShareProxyClear,
	})
	if err != nil || len(res2.Created) != 1 {
		t.Fatalf("ImportSiteShareLinks(dst #2): %+v err=%v", res2, err)
	}
	importedSite2 := res2.Created[0]
	if importedSite2.RelayPipelineID != importedSite1.RelayPipelineID {
		t.Fatalf("expected spec_hash dedup to reuse pipeline %s, got %s", importedSite1.RelayPipelineID, importedSite2.RelayPipelineID)
	}
	pipesAfterSecond, err := dstSvc.ListRelayPipelines(ctx)
	if err != nil {
		t.Fatalf("ListRelayPipelines #2: %v", err)
	}
	if len(pipesAfterSecond) != len(pipesAfterFirst) {
		t.Fatalf("pipeline count grew on duplicate import: %d -> %d", len(pipesAfterFirst), len(pipesAfterSecond))
	}
}

func TestRelayPipelineTestRunAndDraftFingerprint(t *testing.T) {
	ctx := context.Background()
	svc := openTestServiceForRelay(t)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<form><input type="hidden" name="csrf_token" value="live-csrf-xyz"></form>`))
	}))
	defer ts.Close()

	builtins := relay.BuiltinPipelines()
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:            "TestRun Site",
		Runtime:         "php",
		Endpoint:        ts.URL + "/endpoint.php",
		RelayPipelineID: builtins[0].ID,
		RelayVars:       map[string]string{"token_path": "/login", "input_name": "csrf_token"},
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// TestRelayPipeline inheriting endpoint & pipeline from SiteID.
	res, err := svc.TestRelayPipeline(ctx, TestRelayPipelineInput{
		SiteID:       site.ID,
		SampleMethod: http.MethodPost,
		SampleBody:   "sample",
	})
	if err != nil {
		t.Fatalf("TestRelayPipeline(site): %v", err)
	}
	if !res.OK {
		t.Fatalf("expected TestRelayPipeline OK, got error=%q", res.Error)
	}
	if res.Mutation.Headers["X-CSRF-Token"] != "live-csrf-xyz" {
		t.Fatalf("expected extracted X-CSRF-Token header, got mutation=%+v", res.Mutation)
	}

	// TestRelayPipeline with inline unsaved draft pipeline (empty ID).
	resDraft, err := svc.TestRelayPipeline(ctx, TestRelayPipelineInput{
		Pipeline: &relay.PipelineSpec{
			Name:        "Unsaved Draft",
			Concurrency: relay.ConcurrencyIndependent,
		},
		Endpoint: ts.URL + "/endpoint.php",
	})
	if err != nil || !resDraft.OK {
		t.Fatalf("TestRelayPipeline(draft) = %+v err=%v", resDraft, err)
	}

	// Draft probe fingerprint changes when relay_pipeline_id or relay_vars changes.
	fp1 := computeDraftProbeFingerprint("php", ts.URL, strings.Repeat("aa", 32), "h1", "", "", false, "", "", "", nil, nil, "rp-1", "hash-1", map[string]string{"k": "v1"})
	fp2 := computeDraftProbeFingerprint("php", ts.URL, strings.Repeat("aa", 32), "h1", "", "", false, "", "", "", nil, nil, "rp-1", "hash-1", map[string]string{"k": "v2"})
	fp3 := computeDraftProbeFingerprint("php", ts.URL, strings.Repeat("aa", 32), "h1", "", "", false, "", "", "", nil, nil, "rp-2", "hash-2", map[string]string{"k": "v1"})
	if fp1 == fp2 || fp1 == fp3 {
		t.Fatalf("expected distinct draft probe fingerprints when relay config changes: %s, %s, %s", fp1, fp2, fp3)
	}
}
