package privilege

import (
	"context"
	"errors"
	"slices"
	"testing"

	"noone/internal/assets"
)

func TestBuildCandidatesUsesRuntimeDiscoveryForAppX(t *testing.T) {
	manager := NewManager(nil, nil)
	tests := []struct {
		name      string
		build     int
		wantEFS   bool
		wantPrint bool
	}{
		{name: "server 2012 r2", build: 9600, wantEFS: true, wantPrint: true},
		{name: "server 2016", build: 14393, wantEFS: true, wantPrint: true},
		{name: "server 2022", build: 20348, wantPrint: true},
		{name: "server 2025", build: 26100},
		{name: "future build", build: 26200},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			target := TargetContext{
				SiteRuntime:          "dotnet",
				Profile:              assets.TargetProfile{OSFamily: assets.OSWindows},
				WindowsBuild:         tc.build,
				TokenPrivilegesKnown: true,
				TokenPrivileges:      []string{tokenPrivilegeImpersonate},
			}
			candidates := manager.buildCandidates(target, ElevateRequest{})
			if got := candidateIDs(candidates); !slices.Equal(got, []string{assets.PrivChainEfs, assets.PrivChainPrint, assets.PrivChainAppx}) {
				t.Fatalf("candidate order = %v", got)
			}
			appx := findCandidate(t, candidates, assets.PrivChainAppx)
			if !appx.Eligible || appx.Reason != "" {
				t.Fatalf("AppX candidate = eligible:%t reason:%q, want eligible", appx.Eligible, appx.Reason)
			}
			if !appx.RuntimeBuildDiscovery {
				t.Fatalf("AppX runtime build discovery is disabled")
			}
			if appx.MinBuild != 0 || appx.MaxBuild != 0 {
				t.Fatalf("AppX range = %d-%d, want 0-0", appx.MinBuild, appx.MaxBuild)
			}
			if len(appx.SupportedBuilds) != 0 {
				t.Fatalf("AppX supported builds = %v, want empty", appx.SupportedBuilds)
			}

			efs := findCandidate(t, candidates, assets.PrivChainEfs)
			if efs.Eligible != tc.wantEFS || (!tc.wantEFS && efs.Reason != "windows_build_out_of_range") {
				t.Fatalf("EFS candidate = eligible:%t reason:%q", efs.Eligible, efs.Reason)
			}
			printChain := findCandidate(t, candidates, assets.PrivChainPrint)
			if printChain.Eligible != tc.wantPrint || (!tc.wantPrint && printChain.Reason != "windows_build_out_of_range") {
				t.Fatalf("Print candidate = eligible:%t reason:%q", printChain.Eligible, printChain.Reason)
			}
		})
	}
}

func TestBuildCandidatesRuntimeDiscoveryStillRequiresKnownBuild(t *testing.T) {
	manager := NewManager(nil, nil)
	target := TargetContext{
		SiteRuntime:          "dotnet",
		Profile:              assets.TargetProfile{OSFamily: assets.OSWindows},
		TokenPrivilegesKnown: true,
		TokenPrivileges:      []string{tokenPrivilegeImpersonate},
	}
	candidates := manager.buildCandidates(target, ElevateRequest{})
	appx := findCandidate(t, candidates, assets.PrivChainAppx)
	if appx.Eligible || appx.Reason != "unknown_windows_build" {
		t.Fatalf("AppX candidate with unknown build = eligible:%t reason:%q", appx.Eligible, appx.Reason)
	}
}

func TestBuildCandidatesRuntimeDiscoveryAppliesSelectionAndPrivilege(t *testing.T) {
	manager := NewManager(nil, nil)
	base := TargetContext{
		SiteRuntime:          "dotnet",
		Profile:              assets.TargetProfile{OSFamily: assets.OSWindows},
		WindowsBuild:         26100,
		TokenPrivilegesKnown: true,
		TokenPrivileges:      []string{tokenPrivilegeImpersonate},
	}
	selected := manager.buildCandidates(base, ElevateRequest{Chains: []string{assets.PrivChainEfs}})
	appx := findCandidate(t, selected, assets.PrivChainAppx)
	if appx.Eligible || appx.Reason != "not_selected" {
		t.Fatalf("selected AppX candidate = eligible:%t reason:%q", appx.Eligible, appx.Reason)
	}

	withoutPrivilege := base
	withoutPrivilege.TokenPrivileges = nil
	candidates := manager.buildCandidates(withoutPrivilege, ElevateRequest{})
	appx = findCandidate(t, candidates, assets.PrivChainAppx)
	if appx.Eligible || appx.Reason != CodeNoImpersonationPrivilege {
		t.Fatalf("AppX candidate without privilege = eligible:%t reason:%q", appx.Eligible, appx.Reason)
	}
}

func candidateIDs(candidates []ChainCandidate) []string {
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		out = append(out, candidate.ChainID)
	}
	return out
}

func findCandidate(t *testing.T, candidates []ChainCandidate, chainID string) ChainCandidate {
	t.Helper()
	for _, candidate := range candidates {
		if candidate.ChainID == chainID {
			return candidate
		}
	}
	t.Fatalf("candidate %s not found in %v", chainID, candidateIDs(candidates))
	return ChainCandidate{}
}

type staticPrivBackend struct {
	target TargetContext
}

func (b staticPrivBackend) InvokePrivCore(context.Context, string, map[string]any, uint32) (*CoreInvocation, error) {
	return nil, nil
}

func (b staticPrivBackend) PrivTargetContext(context.Context, string) (TargetContext, error) {
	return b.target, nil
}

func (b staticPrivBackend) PrivConnectionIdentity(context.Context, string) (string, string, error) {
	return "127.0.0.1", "boot-1", nil
}

func TestUnsupportedLinuxPrivilegeViewZeroesDiagnosticBuild(t *testing.T) {
	manager := NewManager(staticPrivBackend{
		target: TargetContext{
			SiteRuntime:  "java",
			Profile:      assets.TargetProfile{OSFamily: assets.OSLinux},
			WindowsBuild: 58,
		},
	}, nil)
	view, err := manager.Status(context.Background(), "site-linux")
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if view.Status != StatusUnsupported {
		t.Fatalf("Status = %q, want %q", view.Status, StatusUnsupported)
	}
	if view.DiagnosticBuild != 0 {
		t.Fatalf("DiagnosticBuild = %d, want 0 on unsupported Linux target", view.DiagnosticBuild)
	}
}

func TestLinuxExistingRootPrivilegeView(t *testing.T) {
	manager := NewManager(staticPrivBackend{
		target: TargetContext{
			SiteRuntime:   "java",
			Profile:       assets.TargetProfile{OSFamily: assets.OSLinux},
			ExistingRoot:  true,
			IdentityLabel: "root",
			WindowsBuild:  58,
		},
	}, nil)

	view, err := manager.Status(t.Context(), "site-linux-root")
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if view.Status != StatusElevated {
		t.Fatalf("Status = %q, want %q", view.Status, StatusElevated)
	}
	if view.ExecutorKind != ExecutorExistingRoot {
		t.Fatalf("ExecutorKind = %q, want %q", view.ExecutorKind, ExecutorExistingRoot)
	}
	if view.Identity != "root" {
		t.Fatalf("Identity = %q, want %q", view.Identity, "root")
	}
	if view.DiagnosticBuild != 0 {
		t.Fatalf("DiagnosticBuild = %d, want 0 on Linux existing_root", view.DiagnosticBuild)
	}
	if len(view.Candidates) != 0 {
		t.Fatalf("Candidates = %d, want 0 on Linux existing_root", len(view.Candidates))
	}

	if _, err := manager.Elevate(t.Context(), "site-linux-root", ElevateRequest{}); err == nil {
		t.Fatalf("Elevate succeeded on existing_root, want error")
	} else if pe, ok := errors.AsType[*Error](err); !ok || pe.Code != CodeAlreadyElevated {
		t.Fatalf("Elevate err = %v, want %q", err, CodeAlreadyElevated)
	}

	if _, err := manager.Unelevate(t.Context(), "site-linux-root"); err == nil {
		t.Fatalf("Unelevate succeeded on existing_root, want error")
	} else if pe, ok := errors.AsType[*Error](err); !ok || pe.Code != CodeCannotUnelevateExistingRoot {
		t.Fatalf("Unelevate err = %v, want %q", err, CodeCannotUnelevateExistingRoot)
	}
}
