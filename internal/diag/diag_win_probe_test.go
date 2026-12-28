package diag

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"
)

func TestDiagWindowsJavaProbeFieldsAndWOW64(t *testing.T) {
	// 1. Explicit Windows Java site fields (from M2 DiagSysInfoPlugin)
	rawExplicit := []byte(`{
		"runtime":{"language":"java","language_version":"17.0.12","framework":"tomcat","sapi_or_host":"servlet-javax"},
		"host":{"hostname":"win-java-01","os_name":"Windows Server 2022","os_version":"10.0.20348","kernel_version":"20348","os_build":20348,"arch":"amd64","os_arch":"x86_64","pe_arch":"x86_64"},
		"process":{"pid":4212,"user":"NT AUTHORITY\\NETWORK SERVICE"},
		"capabilities":{"memory_resident":true,"collectible_plugin_loader":true},
		"security_context":{"token_privileges":["SeImpersonatePrivilege","SeChangeNotifyPrivilege","SeImpersonatePrivilege"],"token_privileges_known":true,"integrity_level":"High"}
	}`)
	res, err := ParseAndValidateSysInfo(map[string][]byte{"data": rawExplicit}, ParseDiagOptions{Scope: ProbeScopeFull})
	if err != nil {
		t.Fatalf("ParseAndValidateSysInfo(explicit): %v", err)
	}
	snap := res.Snapshot
	if snap.WindowsBuild() != 20348 {
		t.Fatalf("WindowsBuild() = %d, want 20348", snap.WindowsBuild())
	}
	if snap.Host.OSBuild == nil || *snap.Host.OSBuild != 20348 {
		t.Fatalf("Host.OSBuild = %v, want 20348", snap.Host.OSBuild)
	}
	if snap.EffectiveOSArch() != "x86_64" || snap.EffectivePEArch() != "x86_64" {
		t.Fatalf("arch = (%q, %q), want (x86_64, x86_64)", snap.EffectiveOSArch(), snap.EffectivePEArch())
	}
	wantPrivs := []string{"SeChangeNotifyPrivilege", "SeImpersonatePrivilege"}
	if !snap.SecurityContext.TokenPrivilegesKnown || !slices.Equal(snap.SecurityContext.TokenPrivileges, wantPrivs) {
		t.Fatalf("token privileges = (%v, %v), want (%v, true)", snap.SecurityContext.TokenPrivileges, snap.SecurityContext.TokenPrivilegesKnown, wantPrivs)
	}
	epCtx := BuildEndpointContext(snap)
	if epCtx.OSBuild != 20348 || epCtx.OSArch != "x86_64" || epCtx.PEArch != "x86_64" || !epCtx.TokenPrivilegesKnown || !slices.Equal(epCtx.TokenPrivileges, wantPrivs) {
		t.Fatalf("EndpointContext mismatch: %+v", epCtx)
	}

	// 2. WOW64 32-bit JVM running on 64-bit Windows (env PROCESSOR_ARCHITEW6432=AMD64, os.arch=x86)
	rawWOW64 := []byte(`{
		"runtime":{"language":"java","language_version":"1.8.0_381","framework":"servlet","sapi_or_host":"servlet-javax","bitness":32},
		"host":{"hostname":"win-wow64","os_name":"Windows Server 2019","os_version":"10.0.17763","arch":"x86"},
		"capabilities":{"memory_resident":true},
		"env":{"PROCESSOR_ARCHITEW6432":"AMD64","PROCESSOR_ARCHITECTURE":"x86"},
		"os_build":17763,
		"token_privileges":"SeImpersonatePrivilege, SeAssignPrimaryTokenPrivilege"
	}`)
	wowRes, err := ParseAndValidateSysInfo(map[string][]byte{"data": rawWOW64}, ParseDiagOptions{Scope: ProbeScopeFull})
	if err != nil {
		t.Fatalf("ParseAndValidateSysInfo(wow64): %v", err)
	}
	ws := wowRes.Snapshot
	if ws.WindowsBuild() != 17763 {
		t.Fatalf("WOW64 WindowsBuild() = %d, want 17763", ws.WindowsBuild())
	}
	if ws.EffectiveOSArch() != "x86_64" || ws.EffectivePEArch() != "x86" {
		t.Fatalf("WOW64 arch = (os=%q, pe=%q), want (x86_64, x86)", ws.EffectiveOSArch(), ws.EffectivePEArch())
	}
	wantWowPrivs := []string{"SeAssignPrimaryTokenPrivilege", "SeImpersonatePrivilege"}
	if !ws.SecurityContext.TokenPrivilegesKnown || !slices.Equal(ws.SecurityContext.TokenPrivileges, wantWowPrivs) {
		t.Fatalf("WOW64 token privileges = (%v, %v), want (%v, true)", ws.SecurityContext.TokenPrivileges, ws.SecurityContext.TokenPrivilegesKnown, wantWowPrivs)
	}

	// Verify NormalizeSnapshot idempotence on Windows snapshots
	first, _ := json.Marshal(ws)
	NormalizeSnapshot(ws, ParseDiagOptions{Scope: ProbeScopeFull})
	second, _ := json.Marshal(ws)
	if !bytes.Equal(first, second) {
		t.Fatalf("NormalizeSnapshot not idempotent on Windows snapshot:\nfirst=%s\nsecond=%s", first, second)
	}
}

func TestDiagLinuxKernelDoesNotProduceWindowsBuild(t *testing.T) {
	rawLinux := []byte(`{
		"runtime":{"language":"java","language_version":"17.0.12","framework":"tomcat"},
		"host":{"hostname":"linux-app","os_family":"linux","os_name":"Linux","os_version":"6.12.58-linuxkit","kernel_version":"6.12.58-linuxkit","arch":"amd64"},
		"capabilities":{"memory_resident":true}
	}`)
	res, err := ParseAndValidateSysInfo(map[string][]byte{"data": rawLinux}, ParseDiagOptions{Scope: ProbeScopeFull})
	if err != nil {
		t.Fatalf("ParseAndValidateSysInfo(linux): %v", err)
	}
	snap := res.Snapshot
	if snap.Host.OSFamily != "linux" {
		t.Fatalf("OSFamily = %q, want linux", snap.Host.OSFamily)
	}
	if snap.WindowsBuild() != 0 {
		t.Fatalf("WindowsBuild() = %d, want 0 for Linux kernel 6.12.58-linuxkit", snap.WindowsBuild())
	}
	if snap.Host.OSBuild != nil {
		t.Fatalf("Host.OSBuild = %v, want nil for Linux host", *snap.Host.OSBuild)
	}
	epCtx := BuildEndpointContext(snap)
	if epCtx.OSBuild != 0 {
		t.Fatalf("EndpointContext.OSBuild = %d, want 0 for Linux host", epCtx.OSBuild)
	}
}
