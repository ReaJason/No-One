package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSitePrivilegesAndPreferencesPersistAcrossReopen(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/privilege.db"
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSite(ctx, Site{
		ID:            "priv-site",
		Name:          "Privilege Site",
		Runtime:       "dotnet",
		PSKHex:        strings.Repeat("ab", 32),
		CredentialRef: "priv-site-key",
		CreatedAt:     "2026-12-20T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.UpsertSitePrivilege(ctx, SitePrivilege{
		SiteID:         "priv-site",
		Status:         "elevated",
		Identity:       `NT AUTHORITY\SYSTEM`,
		Scope:          "host",
		Technique:      "efsrpc",
		ChainID:        "priv.chain.efs",
		ExecutorKind:   "windows_token",
		BootInstanceID: "boot-1",
		CapabilityID:   "cap-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.ChainID != "priv.chain.efs" {
		t.Fatalf("UpsertSitePrivilege chain_id = %q", snapshot.ChainID)
	}
	if _, err := s.UpsertSitePrivilegePreferences(ctx, SitePrivilegePreferences{
		SiteID:          "priv-site",
		CommandIdentity: "elevated",
		SelectedChains:  []string{"priv.chain.efs", "priv.chain.print"},
		AllowFileDrop:   true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	gotSnapshot, err := reopened.GetSitePrivilege(ctx, "priv-site")
	if err != nil {
		t.Fatal(err)
	}
	if gotSnapshot.ChainID != "priv.chain.efs" || gotSnapshot.CapabilityID != "cap-1" {
		t.Fatalf("reopened snapshot = %+v", gotSnapshot)
	}
	gotPreferences, err := reopened.GetSitePrivilegePreferences(ctx, "priv-site")
	if err != nil {
		t.Fatal(err)
	}
	if gotPreferences.CommandIdentity != "elevated" ||
		len(gotPreferences.SelectedChains) != 2 ||
		gotPreferences.SelectedChains[0] != "priv.chain.efs" ||
		gotPreferences.SelectedChains[1] != "priv.chain.print" ||
		!gotPreferences.AllowFileDrop {
		t.Fatalf("reopened preferences = %+v", gotPreferences)
	}

	if err := reopened.DeleteSite(ctx, "priv-site"); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.GetSitePrivilegePreferences(ctx, "priv-site"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted preferences err = %v, want ErrNotFound", err)
	}
	if _, err := reopened.GetSitePrivilege(ctx, "priv-site"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted snapshot err = %v, want ErrNotFound", err)
	}
}
