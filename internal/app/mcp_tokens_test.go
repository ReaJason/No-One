package app

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"noone/internal/store"
)

func TestConjoinAllowedRootsAndTokenLifecycleHooks(t *testing.T) {
	// 1. Unrestricted when one or both empty
	r, err := ConjoinAllowedRoots(nil, []string{"/var/www"})
	if err != nil || !reflect.DeepEqual(r, []string{"/var/www"}) {
		t.Fatalf("empty token roots = %v, %v", r, err)
	}
	r, err = ConjoinAllowedRoots([]string{"/var/www"}, nil)
	if err != nil || !reflect.DeepEqual(r, []string{"/var/www"}) {
		t.Fatalf("empty site roots = %v, %v", r, err)
	}
	r, err = ConjoinAllowedRoots(nil, nil)
	if err != nil || len(r) != 0 {
		t.Fatalf("both empty roots = %v, %v", r, err)
	}

	// 2. Overlapping narrows to most specific
	r, err = ConjoinAllowedRoots([]string{"/var/www", "/opt/shared"}, []string{"/var/www/app1", "/opt"})
	if err != nil || !reflect.DeepEqual(r, []string{"/var/www/app1", "/opt/shared"}) {
		t.Fatalf("overlapping roots = %v, %v", r, err)
	}

	// 3. Disjoint non-empty roots MUST fail closed with ErrAccessDenied (NEVER empty unrestricted [])
	r, err = ConjoinAllowedRoots([]string{"/app1"}, []string{"/app2"})
	if !errors.Is(err, ErrAccessDenied) || len(r) != 0 {
		t.Fatalf("disjoint roots = %v, %v; want ErrAccessDenied", r, err)
	}

	// 4. Token cleanup hooks invoke on parent and child sub-tokens when disabled or revoked
	ctx := context.Background()
	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	var cleaned []string
	svc.RegisterTokenCleanupHook(func(_ context.Context, tokenID string) {
		cleaned = append(cleaned, tokenID)
	})

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:    "HookSite",
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	parent, err := svc.CreateMCPToken(ctx, CreateMCPTokenInput{
		Name:           "Orch Hook Parent",
		GrantMode:      store.MCPGrantModeTokenDirect,
		SiteScope:      store.MCPSiteScopeSites,
		AllowedSiteIDs: []string{site.ID},
		ControlScopes:  []string{ScopeSiteConnect, ScopeMCPTokenIssue},
		PluginScopes:   []string{ScopeCmdExec},
	})
	if err != nil {
		t.Fatalf("CreateMCPToken: %v", err)
	}

	parentPrincipal, err := svc.AuthenticateMCPPrincipal(ctx, parent.Token)
	if err != nil {
		t.Fatalf("AuthenticateMCPPrincipal(parent): %v", err)
	}
	parentCtx := WithMCPPrincipal(ctx, parentPrincipal)
	sub, err := svc.IssueMCPSubToken(parentCtx, Actor{Type: "mcp", ClientID: parent.ID, RequestID: "req_1"}, IssueMCPSubTokenInput{
		Name:           "Worker Child",
		AllowedSiteIDs: []string{site.ID},
		ControlScopes:  []string{ScopeSiteConnect},
		PluginScopes:   []string{ScopeCmdExec},
		TTLSeconds:     600,
	})
	if err != nil {
		t.Fatalf("IssueMCPSubToken: %v", err)
	}

	// Disabling parent triggers cleanup for child and parent, and rejects child authentication
	disabled := store.MCPTokenStatusDisabled
	if _, err := svc.UpdateMCPToken(ctx, parent.ID, UpdateMCPTokenInput{Status: &disabled}); err != nil {
		t.Fatalf("UpdateMCPToken(disable): %v", err)
	}
	if !slices.Contains(cleaned, sub.ID) || !slices.Contains(cleaned, parent.ID) {
		t.Fatalf("cleanup hook after disable = %v, want both %s and %s", cleaned, sub.ID, parent.ID)
	}
	if _, err := svc.AuthenticateMCPPrincipal(ctx, sub.Token); err == nil {
		t.Fatalf("expected child sub-token auth failure when parent disabled")
	}

	// Re-enable parent -> child works again until revoked
	active := store.MCPTokenStatusActive
	if _, err := svc.UpdateMCPToken(ctx, parent.ID, UpdateMCPTokenInput{Status: &active}); err != nil {
		t.Fatalf("UpdateMCPToken(enable): %v", err)
	}
	if _, err := svc.AuthenticateMCPPrincipal(ctx, sub.Token); err != nil {
		t.Fatalf("AuthenticateMCPPrincipal(sub after parent re-enable): %v", err)
	}

	cleaned = nil
	if err := svc.RevokeMCPToken(ctx, parent.ID); err != nil {
		t.Fatalf("RevokeMCPToken(parent): %v", err)
	}
	if !slices.Contains(cleaned, sub.ID) || !slices.Contains(cleaned, parent.ID) {
		t.Fatalf("cleanup hook after revoke = %v, want both %s and %s", cleaned, sub.ID, parent.ID)
	}

	// Verify HasActiveMCPToken accounts for non-primary active non-expired tokens
	hasActive, err := svc.HasActiveMCPToken(ctx)
	if err != nil || hasActive {
		t.Fatalf("HasActiveMCPToken(empty) = %v, %v; want false", hasActive, err)
	}
	futureExp := time.Now().UTC().Add(1 * time.Hour).Format(time.RFC3339)
	namedTok, err := svc.CreateMCPToken(ctx, CreateMCPTokenInput{
		Name:      "Active Named Token",
		ExpiresAt: &futureExp,
	})
	if err != nil {
		t.Fatalf("CreateMCPToken(named): %v", err)
	}
	hasActive, err = svc.HasActiveMCPToken(ctx)
	if err != nil || !hasActive {
		t.Fatalf("HasActiveMCPToken(named active) = %v, %v; want true", hasActive, err)
	}
	pastExp := time.Now().UTC().Add(-1 * time.Hour).Format(time.RFC3339)
	if _, err := svc.UpdateMCPToken(ctx, namedTok.ID, UpdateMCPTokenInput{ExpiresAt: &pastExp}); err != nil {
		t.Fatalf("UpdateMCPToken(expired): %v", err)
	}
	hasActive, err = svc.HasActiveMCPToken(ctx)
	if err != nil || hasActive {
		t.Fatalf("HasActiveMCPToken(named expired) = %v, %v; want false", hasActive, err)
	}
}
