package privilege

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/store"
)

type localJavaPrivBackend struct {
	target TargetContext
	bootID string
}

func (b *localJavaPrivBackend) InvokePrivCore(_ context.Context, _ string, args map[string]any, _ uint32) (*CoreInvocation, error) {
	action := strings.TrimSpace(ntlv.ScalarString(args["action"]))
	switch action {
	case "elevate":
		return &CoreInvocation{
			BootInstanceID: b.bootID,
			DurationMS:     15,
			Data: map[string]any{
				"ok":            "1",
				"capability_id": "cap-java-win-1",
				"identity":      `NT AUTHORITY\SYSTEM`,
				"scope":         "host",
				"technique":     "EfsRpc",
				"executor_kind": ExecutorWindowsToken,
			},
		}, nil
	case "status":
		return &CoreInvocation{
			BootInstanceID: b.bootID,
			DurationMS:     2,
			Data: map[string]any{
				"ok":            "1",
				"status":        StatusElevated,
				"capability_id": "cap-java-win-1",
				"identity":      `NT AUTHORITY\SYSTEM`,
				"scope":         "host",
				"technique":     "EfsRpc",
				"executor_kind": ExecutorWindowsToken,
			},
		}, nil
	case "exec":
		return &CoreInvocation{
			BootInstanceID: b.bootID,
			DurationMS:     5,
			Data: map[string]any{
				"ok":        "1",
				"exit_code": "0",
				"stdout":    []byte("nt authority\\system\r\n"),
				"backend":   "windows_token_broker",
			},
		}, nil
	case "unelevate":
		return &CoreInvocation{
			BootInstanceID: b.bootID,
			DurationMS:     3,
			Data:           map[string]any{"ok": "1"},
		}, nil
	default:
		return nil, NewError("invalid_input", "unknown action: "+action, false, nil)
	}
}

func (b *localJavaPrivBackend) PrivTargetContext(_ context.Context, _ string) (TargetContext, error) {
	return b.target, nil
}

func (b *localJavaPrivBackend) PrivConnectionIdentity(_ context.Context, _ string) (string, string, error) {
	return "127.0.0.1", b.bootID, nil
}

func TestSiteSupportsWindowsPrivilegeJavaAndArchFields(t *testing.T) {
	if !siteSupportsWindowsPrivilege(TargetContext{
		SiteRuntime: "java",
		Profile:     assets.TargetProfile{OSFamily: assets.OSWindows},
		OSArch:      "x86_64",
		PEArch:      "x86",
	}) {
		t.Fatal("expected java + windows to support windows privilege")
	}
	if !siteSupportsWindowsPrivilege(TargetContext{
		SiteRuntime: "JAVA",
		Profile:     assets.TargetProfile{},
	}) {
		t.Fatal("expected JAVA + empty OSFamily to be allowed")
	}
	if siteSupportsWindowsPrivilege(TargetContext{
		SiteRuntime: "java",
		Profile:     assets.TargetProfile{OSFamily: assets.OSLinux},
	}) {
		t.Fatal("expected java + linux to be rejected")
	}
	if siteSupportsWindowsPrivilege(TargetContext{
		SiteRuntime: "php",
		Profile:     assets.TargetProfile{OSFamily: assets.OSWindows},
	}) {
		t.Fatal("expected php + windows to be rejected")
	}
}

func TestJavaSiteElevateAndScopedSessionPreservesJavaRuntime(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir() + "/priv_java.db")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	siteID := "java-win-site"
	if err := st.CreateSite(ctx, store.Site{
		ID:            siteID,
		Name:          "Java Windows Site",
		Runtime:       "java",
		PSKHex:        strings.Repeat("ab", 32),
		CredentialRef: "java-win-key",
		CreatedAt:     "2026-12-26T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	backend := &localJavaPrivBackend{
		bootID: "boot-java-1",
		target: TargetContext{
			SiteRuntime:          "java",
			Profile:              assets.TargetProfile{Runtime: "java", OSFamily: assets.OSWindows, MajorVersion: 17},
			WindowsBuild:         20348,
			OSVersion:            "10.0.20348",
			OSArch:               "x86_64",
			PEArch:               "x86_64",
			TokenPrivileges:      []string{tokenPrivilegeImpersonate},
			TokenPrivilegesKnown: true,
		},
	}
	manager := NewManager(backend, st)

	view, err := manager.Status(ctx, siteID)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if view.Status != StatusNone || view.DiagnosticBuild != 20348 {
		t.Fatalf("unexpected initial status view: %+v", view)
	}

	elevResp, err := manager.Elevate(ctx, siteID, ElevateRequest{Chains: []string{assets.PrivChainPrint}})
	if err != nil {
		t.Fatalf("Elevate(java): %v", err)
	}
	if elevResp.Status != StatusElevated || elevResp.CapabilityID != "cap-java-win-1" {
		t.Fatalf("unexpected elevate response: %+v", elevResp)
	}

	_, baseSess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x33}, 32), func(_ context.Context, _ map[string]any) map[string]any {
		return map[string]any{"status": "ok"}
	})
	boundSess, meta, err := manager.BindCommandSession(ctx, siteID, IdentityElevated, baseSess)
	if err != nil {
		t.Fatalf("BindCommandSession: %v", err)
	}
	if !meta.Elevated || meta.EffectiveIdentity != IdentityElevated {
		t.Fatalf("unexpected CommandMeta: %+v", meta)
	}

	execResp, err := boundSess.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID: cmdexec.PluginID,
		Args:     map[string]any{"cmd": []byte("whoami")},
	})
	if err != nil {
		t.Fatalf("scopedSession.InvokePlugin: %v", err)
	}
	if execResp.Runtime != "java" {
		t.Fatalf("scopedSession.InvokePlugin Runtime = %q, want \"java\"", execResp.Runtime)
	}

	unelevView, err := manager.Unelevate(ctx, siteID)
	if err != nil {
		t.Fatalf("Unelevate: %v", err)
	}
	if unelevView.Status != StatusNone {
		t.Fatalf("unexpected status after unelevate: %+v", unelevView)
	}
}
