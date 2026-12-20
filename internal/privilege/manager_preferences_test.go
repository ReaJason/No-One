package privilege

import (
	"context"
	"strings"
	"testing"

	"noone/internal/assets"
	"noone/internal/store"
)

func openPrivilegeStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(t.TempDir() + "/privilege.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	siteID := "priv-site"
	if err := st.CreateSite(ctx, store.Site{
		ID:            siteID,
		Name:          "Privilege Site",
		Runtime:       "dotnet",
		PSKHex:        strings.Repeat("cd", 32),
		CredentialRef: "priv-site-key",
		CreatedAt:     "2026-12-20T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	return st, siteID
}

func TestFinalizeViewRestoresElevatedIdentityOnlyForActiveCapability(t *testing.T) {
	ctx := context.Background()
	st, siteID := openPrivilegeStore(t)
	manager := NewManager(nil, st)
	identity := IdentityElevated
	chains := []string{"priv.chain.efs"}
	allowFileDrop := true
	if _, err := manager.UpdatePreferences(ctx, siteID, PrivilegePreferencesUpdate{
		CommandIdentity: &identity,
		SelectedChains:  &chains,
		AllowFileDrop:   &allowFileDrop,
	}); err != nil {
		t.Fatal(err)
	}

	active := PrivilegeView{
		SiteID:  siteID,
		Status:  StatusElevated,
		ChainID: "priv.chain.efs",
	}
	finalized, err := manager.finalizeView(ctx, siteID, &active)
	if err != nil {
		t.Fatal(err)
	}
	if finalized.Preferences.CommandIdentity != IdentityElevated {
		t.Fatalf("active command identity = %q, want elevated", finalized.Preferences.CommandIdentity)
	}
	if len(finalized.Preferences.SelectedChains) != 1 ||
		finalized.Preferences.SelectedChains[0] != "priv.chain.efs" ||
		!finalized.Preferences.AllowFileDrop {
		t.Fatalf("active preferences = %+v", finalized.Preferences)
	}
	if finalized.ChainID != "priv.chain.efs" {
		t.Fatalf("active chain_id = %q", finalized.ChainID)
	}

	inactive := PrivilegeView{SiteID: siteID, Status: StatusExpired}
	finalizedInactive, err := manager.finalizeView(ctx, siteID, &inactive)
	if err != nil {
		t.Fatal(err)
	}
	if finalizedInactive.Preferences.CommandIdentity != IdentityOriginal {
		t.Fatalf("inactive command identity = %q, want original", finalizedInactive.Preferences.CommandIdentity)
	}
	stored, err := st.GetSitePrivilegePreferences(ctx, siteID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.CommandIdentity != IdentityOriginal {
		t.Fatalf("stored inactive command identity = %q, want original", stored.CommandIdentity)
	}
	if len(stored.SelectedChains) != 1 || stored.SelectedChains[0] != "priv.chain.efs" || !stored.AllowFileDrop {
		t.Fatalf("inactive preferences dropped chain selection: %+v", stored)
	}
}

func TestFinalizeViewDefaultsActiveCapabilityToElevatedWithoutStoredPreferences(t *testing.T) {
	ctx := context.Background()
	st, siteID := openPrivilegeStore(t)
	manager := NewManager(nil, st)

	active := PrivilegeView{
		SiteID:  siteID,
		Status:  StatusElevated,
		ChainID: assets.PrivChainEfs,
	}
	finalized, err := manager.finalizeView(ctx, siteID, &active)
	if err != nil {
		t.Fatal(err)
	}
	if finalized.Preferences.CommandIdentity != IdentityElevated {
		t.Fatalf("active command identity = %q, want elevated", finalized.Preferences.CommandIdentity)
	}
	stored, err := st.GetSitePrivilegePreferences(ctx, siteID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.CommandIdentity != IdentityElevated {
		t.Fatalf("stored active command identity = %q, want elevated", stored.CommandIdentity)
	}

	original := IdentityOriginal
	if _, err := manager.UpdatePreferences(ctx, siteID, PrivilegePreferencesUpdate{
		CommandIdentity: &original,
	}); err != nil {
		t.Fatal(err)
	}
	finalized, err = manager.finalizeView(ctx, siteID, &active)
	if err != nil {
		t.Fatal(err)
	}
	if finalized.Preferences.CommandIdentity != IdentityOriginal {
		t.Fatalf("explicit active command identity = %q, want original", finalized.Preferences.CommandIdentity)
	}
}

func TestLegacySnapshotRestoresChainIDByTechnique(t *testing.T) {
	ctx := context.Background()
	st, siteID := openPrivilegeStore(t)
	if _, err := st.UpsertSitePrivilege(ctx, store.SitePrivilege{
		SiteID:         siteID,
		Status:         StatusElevated,
		Identity:       `NT AUTHORITY\SYSTEM`,
		Scope:          "host",
		Technique:      "EFSRPC",
		ExecutorKind:   ExecutorWindowsToken,
		BootInstanceID: "boot-1",
		CapabilityID:   "cap-1",
	}); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(nil, st)
	snapshot, err := manager.loadSnapshot(ctx, siteID)
	if err != nil {
		t.Fatal(err)
	}
	view := PrivilegeView{SiteID: siteID}
	view.applySnapshot(snapshot)
	if view.ChainID != assets.PrivChainEfs {
		t.Fatalf("restored chain_id = %q, want %s", view.ChainID, assets.PrivChainEfs)
	}
	if _, err := manager.persistView(ctx, view); err != nil {
		t.Fatal(err)
	}
	stored, err := st.GetSitePrivilege(ctx, siteID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ChainID != assets.PrivChainEfs {
		t.Fatalf("persisted chain_id = %q, want %s", stored.ChainID, assets.PrivChainEfs)
	}
}

func TestViewFromCoreResultPersistsActiveChainID(t *testing.T) {
	candidate := ChainCandidate{
		ChainID:   "priv.chain.efs",
		Technique: "efsrpc",
	}
	result := &coreResult{
		OK: true,
		Fields: map[string]any{
			"capability_id": []byte("cap-1"),
			"identity":      []byte(`NT AUTHORITY\SYSTEM`),
			"scope":         []byte("host"),
			"executor_kind": []byte(ExecutorWindowsToken),
		},
	}
	view, err := viewFromCoreResult("priv-site", TargetContext{}, []ChainCandidate{candidate}, candidate, result, "boot-1")
	if err != nil {
		t.Fatal(err)
	}
	if view.ChainID != "priv.chain.efs" {
		t.Fatalf("chain_id = %q, want priv.chain.efs", view.ChainID)
	}
	if view.Technique != "efsrpc" {
		t.Fatalf("technique = %q, want efsrpc", view.Technique)
	}
	if _, err := viewFromCoreResult("priv-site", TargetContext{}, []ChainCandidate{candidate}, candidate, &coreResult{
		OK:     true,
		Fields: map[string]any{"capability_id": []byte("cap-1")},
	}, "boot-1"); err == nil {
		t.Fatalf("expected error for incomplete capability metadata")
	}
}

type stubPrivilegeBackend struct {
	target TargetContext
	host   string
	bootID string
}

func (b stubPrivilegeBackend) PrivTargetContext(_ context.Context, _ string) (TargetContext, error) {
	return b.target, nil
}

func (b stubPrivilegeBackend) PrivConnectionIdentity(_ context.Context, _ string) (string, string, error) {
	return b.host, b.bootID, nil
}

func (b stubPrivilegeBackend) InvokePrivCore(_ context.Context, _ string, _ map[string]any, _ uint32) (*CoreInvocation, error) {
	return &CoreInvocation{
		BootInstanceID: b.bootID,
		Data: map[string]any{
			"ok":            "1",
			"status":        StatusElevated,
			"capability_id": []byte("cap-active"),
			"identity":      []byte(`NT AUTHORITY\SYSTEM`),
			"scope":         []byte("host"),
			"technique":     []byte("efsrpc"),
			"executor_kind": []byte(ExecutorWindowsToken),
		},
	}, nil
}

func TestElevateRejectedByBusyLockOrAlreadyElevatedPreservesPreferences(t *testing.T) {
	ctx := context.Background()
	st, siteID := openPrivilegeStore(t)
	backend := stubPrivilegeBackend{
		target: TargetContext{
			SiteRuntime:          "dotnet",
			Profile:              assets.TargetProfile{OSFamily: assets.OSWindows},
			WindowsBuild:         14393,
			TokenPrivilegesKnown: true,
			TokenPrivileges:      []string{"SeImpersonatePrivilege"},
		},
		host:   "127.0.0.1",
		bootID: "boot-shared",
	}
	manager := NewManager(backend, st)

	chains := []string{assets.PrivChainEfs}
	allowFileDrop := true
	if _, err := manager.UpdatePreferences(ctx, siteID, PrivilegePreferencesUpdate{
		SelectedChains: &chains,
		AllowFileDrop:  &allowFileDrop,
	}); err != nil {
		t.Fatal(err)
	}

	release, ok := manager.tryAcquire(lockKey(backend.host, backend.bootID), "other-site", true)
	if !ok {
		t.Fatal("failed to acquire test lock")
	}
	_, busyErr := manager.Elevate(ctx, siteID, ElevateRequest{Chains: []string{}})
	release()
	if busyErr == nil {
		t.Fatal("expected worker_busy error")
	}
	storedAfterBusy, err := st.GetSitePrivilegePreferences(ctx, siteID)
	if err != nil {
		t.Fatal(err)
	}
	if len(storedAfterBusy.SelectedChains) != 1 || storedAfterBusy.SelectedChains[0] != assets.PrivChainEfs || !storedAfterBusy.AllowFileDrop {
		t.Fatalf("worker_busy overwrote stored preferences: %+v", storedAfterBusy)
	}

	if _, err := st.UpsertSitePrivilege(ctx, store.SitePrivilege{
		SiteID:         siteID,
		Status:         StatusElevated,
		Identity:       `NT AUTHORITY\SYSTEM`,
		Scope:          "host",
		Technique:      "efsrpc",
		ChainID:        assets.PrivChainEfs,
		ExecutorKind:   ExecutorWindowsToken,
		BootInstanceID: backend.bootID,
		CapabilityID:   "cap-active",
	}); err != nil {
		t.Fatal(err)
	}
	if _, alreadyErr := manager.Elevate(ctx, siteID, ElevateRequest{Chains: []string{}}); alreadyErr == nil {
		t.Fatal("expected already_elevated error")
	}
	storedAfterElevated, err := st.GetSitePrivilegePreferences(ctx, siteID)
	if err != nil {
		t.Fatal(err)
	}
	if len(storedAfterElevated.SelectedChains) != 1 || storedAfterElevated.SelectedChains[0] != assets.PrivChainEfs || !storedAfterElevated.AllowFileDrop {
		t.Fatalf("already_elevated overwrote stored preferences: %+v", storedAfterElevated)
	}
}

func TestPreferencesDropRemovedChains(t *testing.T) {
	ctx := context.Background()
	st, siteID := openPrivilegeStore(t)
	if _, err := st.UpsertSitePrivilegePreferences(ctx, store.SitePrivilegePreferences{
		SiteID:          siteID,
		CommandIdentity: IdentityOriginal,
		SelectedChains:  []string{assets.PrivChainEfs, "priv.chain.removed"},
		UpdatedAt:       "2026-12-20T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(nil, st)
	identity := IdentityOriginal
	preferences, err := manager.UpdatePreferences(ctx, siteID, PrivilegePreferencesUpdate{
		CommandIdentity: &identity,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(preferences.SelectedChains) != 1 || preferences.SelectedChains[0] != assets.PrivChainEfs {
		t.Fatalf("filtered preferences = %+v", preferences)
	}
	stored, err := st.GetSitePrivilegePreferences(ctx, siteID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.SelectedChains) != 1 || stored.SelectedChains[0] != assets.PrivChainEfs {
		t.Fatalf("stored filtered preferences = %+v", stored)
	}
}
