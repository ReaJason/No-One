package app

import (
	"context"
	"testing"

	"noone/internal/privilege"
)

func TestSitePrivilegePreferencesPersistAcrossWorkspaceRestart(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: ws, SkipLock: true})
	if err != nil {
		t.Fatal(err)
	}
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "Windows Target", Runtime: "dotnet"})
	if err != nil {
		_ = svc.Close()
		t.Fatal(err)
	}
	chains := []string{"priv.chain.efs"}
	allowFileDrop := true
	if _, err := svc.UpdateSitePrivilegePreferences(ctx, AdminActor(), site.ID, privilege.PrivilegePreferencesUpdate{
		SelectedChains: &chains,
		AllowFileDrop:  &allowFileDrop,
	}); err != nil {
		_ = svc.Close()
		t.Fatal(err)
	}
	if err := svc.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(Options{WorkspaceDir: ws, SkipLock: true})
	if err != nil {
		t.Fatal(err)
	}
	view, err := reopened.GetSitePrivilege(ctx, AdminActor(), site.ID)
	if err != nil {
		_ = reopened.Close()
		t.Fatal(err)
	}
	if len(view.Preferences.SelectedChains) != 1 ||
		view.Preferences.SelectedChains[0] != "priv.chain.efs" ||
		!view.Preferences.AllowFileDrop {
		_ = reopened.Close()
		t.Fatalf("reopened privilege view preferences = %+v", view.Preferences)
	}
	identity := privilege.IdentityElevated
	if _, err := reopened.UpdateSitePrivilegePreferences(ctx, AdminActor(), site.ID, privilege.PrivilegePreferencesUpdate{
		CommandIdentity: &identity,
	}); err != nil {
		_ = reopened.Close()
		t.Fatal(err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}

	reopenedAgain, err := Open(Options{WorkspaceDir: ws, SkipLock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer reopenedAgain.Close()
	stored, err := reopenedAgain.store.GetSitePrivilegePreferences(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.CommandIdentity != privilege.IdentityElevated {
		t.Fatalf("stored command identity = %q, want elevated", stored.CommandIdentity)
	}
	if len(stored.SelectedChains) != 1 || stored.SelectedChains[0] != "priv.chain.efs" || !stored.AllowFileDrop {
		t.Fatalf("stored preferences lost chain selection: %+v", stored)
	}
}
