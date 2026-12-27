package diag

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestDiagSchemaInvariantsAndLLMSummaryBudget(t *testing.T) {
	heap := int64(999999)
	reqAlloc := int64(2097152)

	// 1. Valid PHP-FPM request_scoped snapshot passes Normalize + Validate, strips control chars, caps LLM summary <= 2048B.
	validPHP := &SysInfoSnapshot{
		SchemaVersion: "1.0",
		Runtime: RuntimeInfo{
			Language:        "php",
			LanguageVersion: "8.4.5",
			SAPIOrHost:      "fpm-fcgi",
		},
		Host: HostInfo{
			OSFamily: "linux",
			Arch:     "amd64",
		},
		Memory: &MemoryInfo{
			Model:                 MemoryModelRequestScoped,
			RequestAllocatedBytes: &reqAlloc,
		},
		Extensions: &ExtensionsInfo{},
		Env: map[string]string{
			"APP_ENV":     "prod\x00\x07",
			"CUSTOM_FLAG": "keep-value",
		},
	}
	for i := range 200 {
		validPHP.Extensions.Modules = append(validPHP.Extensions.Modules, fmt.Sprintf("module_%03d_%s", i, strings.Repeat("x", 40)))
		validPHP.Meta.ProbeWarnings = append(validPHP.Meta.ProbeWarnings, fmt.Sprintf("warning_%03d_%s", i, strings.Repeat("w", 50)))
	}
	NormalizeSnapshot(validPHP, ParseDiagOptions{})
	if err := ValidateSysInfo(validPHP); err != nil {
		t.Fatalf("ValidateSysInfo(validPHP) failed: %v", err)
	}
	if validPHP.Env["APP_ENV"] != "prod" {
		t.Fatalf("expected control chars stripped from env, got %q", validPHP.Env["APP_ENV"])
	}
	if validPHP.Env["CUSTOM_FLAG"] != "keep-value" {
		t.Fatalf("expected normal env value preserved, got %q", validPHP.Env["CUSTOM_FLAG"])
	}
	compact, err := BuildLLMCompactView(validPHP, 2048)
	if err != nil {
		t.Fatalf("BuildLLMCompactView: %v", err)
	}
	if len(compact) > 2048 {
		t.Fatalf("LLMCompactView length = %d bytes, exceeds 2048-byte hard cap", len(compact))
	}

	// 2. PHP-FPM reporting process_heap must be rejected.
	badPHPFPM := *validPHP
	badPHPFPM.Memory = &MemoryInfo{Model: MemoryModelProcessHeap, HeapUsedBytes: &heap}
	if err := ValidateSysInfo(&badPHPFPM); err == nil {
		t.Fatalf("expected ValidateSysInfo to reject php-fpm with process_heap memory model")
	}

	// 3. request_scoped with heap_used_bytes must be rejected.
	badMixed := *validPHP
	badMixed.Memory = &MemoryInfo{Model: MemoryModelRequestScoped, HeapUsedBytes: &heap}
	if err := ValidateSysInfo(&badMixed); err == nil {
		t.Fatalf("expected ValidateSysInfo to reject request_scoped with heap_used_bytes")
	}
}

func TestDiagCanonicalizesIPv6AndDeduplicatesLinuxMounts(t *testing.T) {
	totalA := int64(100_000_000)
	freeA := int64(40_000_000)
	totalB := int64(64_000_000)
	freeB := int64(50_000_000)
	snap := &SysInfoSnapshot{
		SchemaVersion: "1.0",
		Runtime:       RuntimeInfo{Language: "dotnet", LanguageVersion: ".NET 8.0.34", SAPIOrHost: "aspnet-core"},
		Host:          HostInfo{OSFamily: "linux", Arch: "arm64"},
		Filesystem: &FilesystemInfo{
			Mounts: []MountInfo{
				{Path: "/app", TotalBytes: &totalA, FreeBytes: &freeA},
				{Path: "/sandbox", TotalBytes: &totalA, FreeBytes: &freeA},
				{Path: "/dev", TotalBytes: &totalB, FreeBytes: &freeB},
				{Path: "/proc", TotalBytes: &totalB, FreeBytes: &freeB},
				{Path: "/", TotalBytes: &totalB, FreeBytes: &freeB},
			},
		},
		Network: &NetworkInfo{
			LocalIPs: []string{"0:0:0:0:0:0:0:1", "172.18.0.5"},
			Interfaces: []InterfaceInfo{
				{Name: "lo", IPs: []string{"0:0:0:0:0:0:0:1", "127.0.0.1"}, IsLoopback: true, IsUp: true},
			},
		},
	}
	NormalizeSnapshot(snap, ParseDiagOptions{})

	if len(snap.Network.Interfaces[0].IPs) != 2 || snap.Network.Interfaces[0].IPs[1] != "::1" {
		t.Fatalf("expected compressed ::1, got %v", snap.Network.Interfaces[0].IPs)
	}
	if len(snap.Filesystem.Mounts) != 2 {
		t.Fatalf("expected 2 deduplicated non-pseudo mounts (/app and /), got %+v", snap.Filesystem.Mounts)
	}
	if snap.Filesystem.Mounts[0].Path != "/app" || snap.Filesystem.Mounts[1].Path != "/" {
		t.Fatalf("unexpected mounts: %+v", snap.Filesystem.Mounts)
	}
	if !slices.Equal(snap.Filesystem.FileRoots, []string{"/"}) {
		t.Fatalf("expected linux file_roots=[/], got %v", snap.Filesystem.FileRoots)
	}
}

func TestDiagNormalizesAndDerivesWindowsFileRoots(t *testing.T) {
	rawExplicit := []byte(`{
		"runtime":{"language":"dotnet","language_version":"4.0.30319","sapi_or_host":"aspnet-iis"},
		"host":{"hostname":"win-01","os_name":"Microsoft Windows NT 10.0.17763.0","arch":"amd64"},
		"capabilities":{"memory_resident":true},
		"filesystem":{
			"path_separator":"\\",
			"working_dir":"C:\\Windows\\System32\\inetsrv",
			"app_root":"D:\\Flowportal",
			"file_roots":["e:/", "c:\\", "D:\\", "d:/"],
			"mounts":[{"path":"C:\\","total_bytes":100,"free_bytes":50},{"path":"D:\\","total_bytes":200,"free_bytes":100}]
		}
	}`)
	res, err := ParseAndValidateSysInfo(map[string][]byte{"data": rawExplicit}, ParseDiagOptions{Scope: ProbeScopeFull})
	if err != nil {
		t.Fatalf("ParseAndValidateSysInfo(explicit): %v", err)
	}
	want := []string{`C:\`, `D:\`, `E:\`}
	if !slices.Equal(res.Snapshot.Filesystem.FileRoots, want) {
		t.Fatalf("file_roots = %v, want %v", res.Snapshot.Filesystem.FileRoots, want)
	}

	rawLegacy := []byte(`{
		"runtime":{"language":"dotnet","language_version":"4.0.30319","sapi_or_host":"aspnet-iis"},
		"host":{"hostname":"win-02","os_name":"Microsoft Windows NT 10.0.17763.0","arch":"amd64"},
		"capabilities":{"memory_resident":true},
		"filesystem":{
			"path_separator":"\\",
			"working_dir":"C:\\Windows\\System32\\inetsrv",
			"app_root":"D:\\Flowportal",
			"mounts":[{"path":"C:\\","total_bytes":100,"free_bytes":50},{"path":"E:\\","total_bytes":200,"free_bytes":100}]
		}
	}`)
	legacyRes, err := ParseAndValidateSysInfo(map[string][]byte{"data": rawLegacy}, ParseDiagOptions{Scope: ProbeScopeFull})
	if err != nil {
		t.Fatalf("ParseAndValidateSysInfo(legacy): %v", err)
	}
	if !slices.Equal(legacyRes.Snapshot.Filesystem.FileRoots, want) {
		t.Fatalf("legacy derived file_roots = %v, want %v", legacyRes.Snapshot.Filesystem.FileRoots, want)
	}
}

func TestDiagPreservesAndSanitizesJavaSystemProperties(t *testing.T) {
	raw := []byte(`{
		"runtime":{"language":"java","language_version":"1.8.0_342","framework":"servlet","sapi_or_host":"servlet-javax"},
		"host":{"hostname":"app-01","os_name":"Linux","arch":"amd64"},
		"capabilities":{"memory_resident":true,"collectible_plugin_loader":true},
		"properties":{
			"java.version":"1.8.0_342",
			"line.separator":"\r\n",
			"custom.flag":"ok\u0000\u0007",
			"empty.flag":""
		}
	}`)
	res, err := ParseAndValidateSysInfo(map[string][]byte{"data": raw}, ParseDiagOptions{Scope: ProbeScopeFull})
	if err != nil {
		t.Fatalf("ParseAndValidateSysInfo: %v", err)
	}
	snap := res.Snapshot
	if snap.Properties["java.version"] != "1.8.0_342" {
		t.Fatalf("java.version = %q, want 1.8.0_342", snap.Properties["java.version"])
	}
	if snap.Properties["line.separator"] != "\r\n" {
		t.Fatalf("line.separator = %q, want \\r\\n", snap.Properties["line.separator"])
	}
	if snap.Properties["custom.flag"] != "ok" {
		t.Fatalf("custom.flag = %q, want ok", snap.Properties["custom.flag"])
	}
	if v, ok := snap.Properties["empty.flag"]; !ok || v != "" {
		t.Fatalf("empty.flag = (%q, %v), want (\"\", true)", v, ok)
	}
	hasPropsSection := slices.Contains(snap.Meta.SectionsIncluded, "properties")
	if !hasPropsSection {
		t.Fatalf("sections_included = %v, want properties included", snap.Meta.SectionsIncluded)
	}
	compact, err := BuildLLMCompactView(snap, 2048)
	if err != nil || len(compact) > 2048 {
		t.Fatalf("BuildLLMCompactView len=%d err=%v", len(compact), err)
	}
}

func TestDiagPreservesDotNetExtendedFields(t *testing.T) {
	if DiagPluginVersion != "1.0.0" {
		t.Fatalf("DiagPluginVersion = %q, want 1.0.0", DiagPluginVersion)
	}
	raw := []byte(`{
		"runtime":{
			"language":"dotnet",
			"language_version":".NET 8.0.10",
			"framework":"aspnet-core",
			"sapi_or_host":"aspnet-core",
			"details":{
				"dotnet":{
					"clr_version":"8.0.10",
					"is_core":true,
					"is_iis_hosted":false,
					"is_aspnet_core":true,
					"assembly_load_context_collectible":true,
					"dynamic_code_supported":true,
					"dynamic_code_compiled":true,
					"codedom_available":false,
					"shadow_copy_enabled":false
				}
			}
		},
		"host":{"hostname":"lnx-01","os_name":"Linux 6.1","arch":"amd64","libc_family":"musl\u0000"},
		"capabilities":{"memory_resident":true,"collectible_plugin_loader":true},
		"filesystem":{"path_separator":"/","mounts":[{"path":"/","total_bytes":1000,"free_bytes":500,"noexec":false},{"path":"/tmp","total_bytes":200,"free_bytes":100,"noexec":true}]},
		"security_context":{"token_privileges":[],"token_privileges_known":false,"fully_trusted":true}
	}`)
	res, err := ParseAndValidateSysInfo(map[string][]byte{"data": raw}, ParseDiagOptions{Scope: ProbeScopeFull})
	if err != nil {
		t.Fatalf("ParseAndValidateSysInfo: %v", err)
	}
	snap := res.Snapshot
	if snap.Host.LibcFamily == nil || *snap.Host.LibcFamily != "musl" {
		t.Fatalf("host.libc_family = %v, want musl", snap.Host.LibcFamily)
	}
	dn := snap.Runtime.Details.DotNet
	if dn.DynamicCodeSupported == nil || !*dn.DynamicCodeSupported {
		t.Fatalf("dynamic_code_supported = %v, want true", dn.DynamicCodeSupported)
	}
	if dn.DynamicCodeCompiled == nil || !*dn.DynamicCodeCompiled {
		t.Fatalf("dynamic_code_compiled = %v, want true", dn.DynamicCodeCompiled)
	}
	if dn.CodeDomAvailable == nil || *dn.CodeDomAvailable {
		t.Fatalf("codedom_available = %v, want false", dn.CodeDomAvailable)
	}
	if dn.ShadowCopyEnabled == nil || *dn.ShadowCopyEnabled {
		t.Fatalf("shadow_copy_enabled = %v, want false", dn.ShadowCopyEnabled)
	}
	if snap.SecurityContext == nil || snap.SecurityContext.FullyTrusted == nil || !*snap.SecurityContext.FullyTrusted {
		t.Fatalf("security_context.fully_trusted = %v, want true", snap.SecurityContext)
	}
	if len(snap.Filesystem.Mounts) != 2 || snap.Filesystem.Mounts[0].NoExec == nil || *snap.Filesystem.Mounts[0].NoExec || snap.Filesystem.Mounts[1].NoExec == nil || !*snap.Filesystem.Mounts[1].NoExec {
		t.Fatalf("mounts noexec mismatch: %+v", snap.Filesystem.Mounts)
	}
}
