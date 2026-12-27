package assets

import (
	"errors"
	"testing"
)

func TestParseRuntimeVersion(t *testing.T) {
	cases := []struct {
		runtime  string
		raw      string
		wantMaj  int
		wantMin  int
		wantCore bool
	}{
		{"java", "1.5.0_22", 5, 0, false},
		{"java", "1.8.0_381", 8, 0, false},
		{"java", "11.0.24", 11, 0, false},
		{"java", "17.0.17", 17, 0, false},
		{"java", "21.0.5+11-LTS", 21, 0, false},
		{"java", "27-ea", 27, 0, false},
		{"java", "25.0.0-rc.1", 25, 0, false},
		{"dotnet", "2.0.50727.8974", 2, 0, false},
		{"dotnet", ".NET 9.0.0-preview.7", 9, 0, true},
		{"dotnet", "4.0.30319.42000", 4, 0, false},
		{"dotnet", ".NET Framework 4.8.9181.0", 4, 8, false},
		{"dotnet", "Mono 6.12.0.200", 6, 12, false},
		{"dotnet", ".NET Core 3.1.32", 3, 1, true},
		{"dotnet", "6.0.32", 6, 0, true},
		{"dotnet", ".NET 8.0.10", 8, 0, true},
		{"dotnet", "8.0.10", 8, 0, true},
		{"php", "5.3.29", 5, 3, false},
		{"php", "7.4.33", 7, 4, false},
		{"php", "8.3.12-alpine", 8, 3, false},
		{"php", "8.4.0RC1", 8, 4, false},
		{"nodejs", "v16.20.2", 16, 20, false},
		{"nodejs", "v20.17.0", 20, 17, false},
		{"nodejs", "v22.23.5", 22, 23, false},
		{"nodejs", "v22.0.0-rc.1", 22, 0, false},
		{"asp", "JScript 5.6", 5, 6, false},
		{"asp", "JScript 5.8.16384", 5, 8, false},
		{"nodejs", "test", 0, 0, false},
	}

	for _, tc := range cases {
		maj, minorVer, isCore := ParseRuntimeVersion(tc.runtime, tc.raw)
		if maj != tc.wantMaj || minorVer != tc.wantMin || isCore != tc.wantCore {
			t.Errorf("ParseRuntimeVersion(%q, %q) = (%d, %d, %v), want (%d, %d, %v)",
				tc.runtime, tc.raw, maj, minorVer, isCore, tc.wantMaj, tc.wantMin, tc.wantCore)
		}
	}
}

func TestNormalizeOSFamily(t *testing.T) {
	cases := []struct {
		osName  string
		pathSep string
		want    string
	}{
		{"Linux", "/", OSLinux},
		{"Linux 6.6.12-linuxkit #1 SMP", "/", OSLinux},
		{"Windows 11", `\`, OSWindows},
		{"Windows_NT", `\`, OSWindows},
		{"WINNT", `\`, OSWindows},
		{"win32", `\`, OSWindows},
		{"Mac OS X", "/", OSDarwin},
		{"darwin", "/", OSDarwin},
		{"Unix 6.6.12.0", "/", OSUnix},
		{"FreeBSD", "/", OSUnix},
		{"", `\`, OSWindows},
		{"", "/", OSUnix},
		{"", "", ""},
	}
	for _, tc := range cases {
		if got := NormalizeOSFamily(tc.osName, tc.pathSep); got != tc.want {
			t.Errorf("NormalizeOSFamily(%q, %q) = %q, want %q", tc.osName, tc.pathSep, got, tc.want)
		}
	}
}

func TestResolvePluginArtifactSelectionMatrix(t *testing.T) {
	cases := []struct {
		name        string
		pluginID    string
		target      TargetProfile
		wantVariant string
	}{
		{
			name:        "java unknown target falls back to java5-universal",
			pluginID:    PluginIDFsManager,
			target:      BuildTargetProfile("java", "", "", "", ""),
			wantVariant: "java5-universal",
		},
		{
			name:        "java 1.6 on linux falls back to java5-universal",
			pluginID:    PluginIDFsManager,
			target:      BuildTargetProfile("java", "Linux", "/", "1.6.0_45", ""),
			wantVariant: "java5-universal",
		},
		{
			name:        "java 1.8 on linux selects java8-unix for fs.manager",
			pluginID:    PluginIDFsManager,
			target:      BuildTargetProfile("java", "Linux", "/", "1.8.0_381", ""),
			wantVariant: "java8-unix",
		},
		{
			name:        "java 17 on linux selects java8-unix for fs.manager",
			pluginID:    PluginIDFsManager,
			target:      BuildTargetProfile("java", "Linux", "/", "17.0.17", ""),
			wantVariant: "java8-unix",
		},
		{
			name:        "java 21 on windows selects java11-windows for cmd.exec",
			pluginID:    PluginIDCmdExec,
			target:      BuildTargetProfile("java", "Windows Server 2022", `\`, "21.0.4", ""),
			wantVariant: "java11-windows",
		},
		{
			name:        "java 8 on linux selects java8-linux for sys.proc_net",
			pluginID:    PluginIDProcNet,
			target:      BuildTargetProfile("java", "Linux", "/", "1.8.0_381", ""),
			wantVariant: "java8-linux",
		},
		{
			name:        "java 17 on linux selects java11-linux for sys.proc_net",
			pluginID:    PluginIDProcNet,
			target:      BuildTargetProfile("java", "Linux", "/", "17.0.17", ""),
			wantVariant: "java11-linux",
		},
		{
			name:        "java 17 on darwin selects java11-unix for sys.proc_net",
			pluginID:    PluginIDProcNet,
			target:      BuildTargetProfile("java", "Mac OS X", "/", "17.0.17", ""),
			wantVariant: "java11-unix",
		},
		{
			name:        "java 11 on windows selects java11-windows for sys.proc_net",
			pluginID:    PluginIDProcNet,
			target:      BuildTargetProfile("java", "Windows 10", `\`, "11.0.22", ""),
			wantVariant: "java11-windows",
		},
		{
			name:        "dotnet framework 4.8 on windows keeps net35-universal",
			pluginID:    PluginIDFsManager,
			target:      BuildTargetProfile("dotnet", "Microsoft Windows NT 10.0", `\`, "4.0.30319.42000", "appdomain_mem"),
			wantVariant: "net35-universal",
		},
		{
			name:        "mono 6.12 on linux keeps net35-universal",
			pluginID:    PluginIDCmdExec,
			target:      BuildTargetProfile("dotnet", "Linux", "/", "Mono 6.12.0", "appdomain_mem"),
			wantVariant: "net35-universal",
		},
		{
			name:        "dotnet 8 on unix handshake selects net8-unix",
			pluginID:    PluginIDFsManager,
			target:      BuildTargetProfile("dotnet", "Unix 6.6.12", "/", "8.0.10", "collectible_alc"),
			wantVariant: "net8-unix",
		},
		{
			name:        "dotnet 8 on linux selects net8-linux for sys.proc_net",
			pluginID:    PluginIDProcNet,
			target:      BuildTargetProfile("dotnet", "Linux 6.6.12", "/", ".NET 8.0.10", "collectible_alc"),
			wantVariant: "net8-linux",
		},
		{
			name:        "dotnet 8 on windows selects net8-windows",
			pluginID:    PluginIDCmdExec,
			target:      BuildTargetProfile("dotnet", "Microsoft Windows NT 10.0.20348.0", `\`, "8.0.10", "collectible_alc"),
			wantVariant: "net8-windows",
		},
		{
			name:        "php 5.6 on linux keeps php53-universal",
			pluginID:    PluginIDFsManager,
			target:      BuildTargetProfile("php", "Linux", "/", "5.6.40", ""),
			wantVariant: "php53-universal",
		},
		{
			name:        "php 8.3 on linux selects php80-linux for sys.proc_net",
			pluginID:    PluginIDProcNet,
			target:      BuildTargetProfile("php", "Linux", "/", "8.3.6", ""),
			wantVariant: "php80-linux",
		},
		{
			name:        "php 8.2 on windows selects php80-windows for cmd.exec",
			pluginID:    PluginIDCmdExec,
			target:      BuildTargetProfile("php", "WINNT", `\`, "8.2.10", ""),
			wantVariant: "php80-windows",
		},
		{
			name:        "nodejs 16 on linux keeps node16-universal",
			pluginID:    PluginIDFsManager,
			target:      BuildTargetProfile("nodejs", "linux", "/", "v16.20.2", "vm_context"),
			wantVariant: "node16-universal",
		},
		{
			name:        "nodejs 22 on linux selects node20-linux for sys.proc_net",
			pluginID:    PluginIDProcNet,
			target:      BuildTargetProfile("nodejs", "linux", "/", "v22.23.5", "vm_context"),
			wantVariant: "node20-linux",
		},
		{
			name:        "nodejs 20 on win32 selects node20-windows for cmd.exec",
			pluginID:    PluginIDCmdExec,
			target:      BuildTargetProfile("nodejs", "win32", `\`, "v20.11.0", "vm_context"),
			wantVariant: "node20-windows",
		},
		{
			name:        "asp JScript 5.6 keeps asp-universal",
			pluginID:    PluginIDPortScan,
			target:      BuildTargetProfile("asp", "Windows_NT", `\`, "JScript 5.6", ""),
			wantVariant: "asp-universal",
		},
		{
			name:        "asp JScript 5.8 on Windows selects jscript58-windows",
			pluginID:    PluginIDPortScan,
			target:      BuildTargetProfile("asp", "Windows_NT", `\`, "JScript 5.8", ""),
			wantVariant: "jscript58-windows",
		},
		{
			name:        "java 17 selects java8-universal for net.http_repeater",
			pluginID:    PluginIDHttpRepeater,
			target:      BuildTargetProfile("java", "Linux", "/", "17.0.17", ""),
			wantVariant: "java8-universal",
		},
		{
			name:        "dotnet 8 selects net8-universal for net.http_repeater",
			pluginID:    PluginIDHttpRepeater,
			target:      BuildTargetProfile("dotnet", "Linux", "/", "8.0.10", "collectible_alc"),
			wantVariant: "net8-universal",
		},
		{
			name:        "php 8.3 selects php53-universal for net.http_repeater",
			pluginID:    PluginIDHttpRepeater,
			target:      BuildTargetProfile("php", "Linux", "/", "8.3.6", ""),
			wantVariant: "php53-universal",
		},
		{
			name:        "nodejs 22 selects node16-universal for net.http_repeater",
			pluginID:    PluginIDHttpRepeater,
			target:      BuildTargetProfile("nodejs", "linux", "/", "v22.23.5", "vm_context"),
			wantVariant: "node16-universal",
		},
		{
			name:        "asp JScript 5.8 selects asp-universal for net.http_repeater",
			pluginID:    PluginIDHttpRepeater,
			target:      BuildTargetProfile("asp", "Windows_NT", `\`, "JScript 5.8", ""),
			wantVariant: "asp-universal",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := ResolvePluginArtifact(tc.pluginID, tc.target)
			if err != nil {
				t.Fatalf("ResolvePluginArtifact(%q, %+v) failed: %v", tc.pluginID, tc.target, err)
			}
			if res.Spec.VariantID != tc.wantVariant {
				t.Errorf("got variant %q (dist=%s), want %q", res.Spec.VariantID, res.Spec.DistPath, tc.wantVariant)
			}
			if len(res.Payload) == 0 {
				t.Errorf("resolved payload for %q is empty", res.Spec.VariantID)
			}
		})
	}
}

func TestDiagSysInfoAlwaysUsesMinimumVersionUniversalBaseline(t *testing.T) {
	cases := []struct {
		runtime     string
		target      TargetProfile
		wantVariant string
	}{
		{"java", BuildTargetProfile("java", "Linux", "/", "21.0.5", "collectible_loader"), "java5-universal"},
		{"dotnet", BuildTargetProfile("dotnet", "Microsoft Windows NT 10.0.20348.0", `\`, "8.0.10", "collectible_alc"), "net35-universal"},
		{"php", BuildTargetProfile("php", "Linux", "/", "8.3.12", "process_mem"), "php53-universal"},
		{"nodejs", BuildTargetProfile("nodejs", "linux", "/", "v22.23.5", "vm_context"), "node16-universal"},
		{"asp", BuildTargetProfile("asp", "Windows_NT", `\`, "5.8.16384", "process_mem"), "asp-universal"},
	}
	for _, tc := range cases {
		variants := ListPluginVariants(PluginIDDiagSysInfo, tc.runtime)
		if len(variants) != 1 || !variants[0].Baseline || variants[0].MinMajor != 0 || len(variants[0].OSFamilies) != 0 {
			t.Fatalf("diag.sys_info/%s must only register a single minimum-version universal baseline, got %+v", tc.runtime, variants)
		}
		res, err := ResolvePluginArtifact(PluginIDDiagSysInfo, tc.target)
		if err != nil {
			t.Fatalf("ResolvePluginArtifact(diag.sys_info, %s): %v", tc.runtime, err)
		}
		if res.Spec.VariantID != tc.wantVariant {
			t.Fatalf("diag.sys_info/%s resolved %q, want minimum-version universal %q", tc.runtime, res.Spec.VariantID, tc.wantVariant)
		}
	}
}

func TestSpecializedVariantsAreSmallerOrTargetedAgainstBaseline(t *testing.T) {
	for _, pluginID := range []string{
		PluginIDFsManager,
		PluginIDCmdExec,
		PluginIDProcNet,
	} {
		for _, rt := range []string{"java", "dotnet", "php", "nodejs"} {
			base, err := ResolveBaselinePluginArtifact(pluginID, rt)
			if err != nil {
				t.Fatalf("baseline %s/%s: %v", pluginID, rt, err)
			}
			variants := ListPluginVariants(pluginID, rt)
			if len(variants) < 2 {
				t.Fatalf("%s/%s expected multiple variants, got %d", pluginID, rt, len(variants))
			}
			for _, v := range variants {
				if v.Baseline {
					continue
				}
				payload, err := readCached(v.DistPath)
				if err != nil {
					t.Fatalf("read %s: %v", v.DistPath, err)
				}
				if pluginID == PluginIDCmdExec && v.Runtime == "java" && v.BytecodeMajor >= 52 {
					// JDK 8+/11+ classfiles include StackMapTable alongside the full Unix multi-backend + non-blocking pipe drain stack.
					if len(payload) >= len(base.Payload)+8192 {
						t.Errorf("%s/%s variant %s (%d bytes) exceeds baseline+StackMapTable allowance (%d bytes)",
							pluginID, rt, v.VariantID, len(payload), len(base.Payload)+8192)
					}
					continue
				}
				if len(payload) >= len(base.Payload) {
					t.Errorf("%s/%s variant %s (%d bytes) should be smaller than universal baseline (%d bytes)",
						pluginID, rt, v.VariantID, len(payload), len(base.Payload))
				}
			}
		}
	}
}

func TestResolvePluginArtifactReturnsErrUnsupportedRuntime(t *testing.T) {
	_, err := ResolvePluginArtifact(PluginIDCmdExec, BuildTargetProfile("asp", "Windows", `\`, "5.8", ""))
	if !errors.Is(err, ErrUnsupportedRuntime) {
		t.Fatalf("expected ErrUnsupportedRuntime for asp cmd.exec, got %v", err)
	}
	_, err = ResolveBaselinePluginArtifact(PluginIDFsManager, "asp")
	if !errors.Is(err, ErrUnsupportedRuntime) {
		t.Fatalf("expected ErrUnsupportedRuntime for asp baseline fs.manager, got %v", err)
	}
}

func TestJavaContainerSplitVariantSelectionAndSizes(t *testing.T) {
	unknownTarget := BuildTargetProfile("java", "Linux", "/", "17.0.17", "collectible_loader")
	baseRes, err := ResolvePluginArtifact(PluginIDJavaContainer, unknownTarget)
	if err != nil {
		t.Fatalf("ResolvePluginArtifact(java.container, unknown): %v", err)
	}
	if baseRes.Spec.VariantID != "java5-universal" {
		t.Fatalf("unknown Java container selected %q, want java5-universal", baseRes.Spec.VariantID)
	}

	matrix := []struct {
		container   string
		wantVariant string
	}{
		{"Apache Tomcat", "java5-tomcat"},
		{"tomcat", "java5-tomcat"},
		{"jboss", "java5-tomcat"},
		{"geronimo", "java5-tomcat"},
		{"GlassFish", "java5-glassfish"},
		{"InforSuite", "java5-inforsuite"},
		{"TongWeb", "java5-tongweb"},
		{"BES", "java5-bes"},
		{"Eclipse Jetty", "java5-jetty"},
		{"jetty5", "java5-jetty5"},
		{"Undertow", "java5-undertow"},
		{"WebLogic", "java5-weblogic"},
		{"WebSphere", "java5-websphere"},
		{"Open Liberty", "java5-websphere"},
		{"Resin", "java5-resin"},
		{"resin2", "java5-resin2"},
		{"Apusic", "java5-apusic"},
		{"spring_mvc", "java5-spring-mvc"},
		{"Spring WebFlux", "java5-spring-webflux"},
		{"Reactor Netty", "java5-netty"},
		{"tomcat_ext", "java5-tomcat-ext"},
		{"jetty_ext", "java5-jetty-ext"},
		{"rpc", "java5-rpc"},
		{"dubbo", "java5-rpc"},
		{"grpc", "java5-rpc"},
		{"scheduler", "java5-scheduler"},
		{"xxljob", "java5-scheduler"},
		{"quartz", "java5-scheduler"},
		{"spring_cloud_gateway", "java5-spring-webflux"},
		{"agent", "java5-agent"},
	}

	for _, tc := range matrix {
		target := BuildTargetProfile("java", "Linux", "/", "1.8.0_381", "collectible_loader")
		target.JavaContainer = tc.container
		res, err := ResolvePluginArtifact(PluginIDJavaContainer, target)
		if err != nil {
			t.Fatalf("ResolvePluginArtifact(java.container, %q): %v", tc.container, err)
		}
		if res.Spec.VariantID != tc.wantVariant {
			t.Errorf("container %q selected %q, want %q", tc.container, res.Spec.VariantID, tc.wantVariant)
		}
		if len(res.Payload) == 0 || len(res.Payload) > 28672 {
			t.Errorf("variant %s payload size = %d bytes, want (0, 28672]", res.Spec.VariantID, len(res.Payload))
		}
		byID, err := ResolvePluginVariantByID(PluginIDJavaContainer, "java", tc.wantVariant)
		if err != nil || byID.Spec.VariantID != tc.wantVariant {
			t.Errorf("ResolvePluginVariantByID(%q) = %+v, err=%v", tc.wantVariant, byID.Spec, err)
		}
	}
}

func TestDotNetConfigAuditVariantSelection(t *testing.T) {
	variants := ListPluginVariants(PluginIDDotNetConfigAudit, "dotnet")
	if len(variants) != 2 {
		t.Fatalf("expected 2 dotnet variants for %s, got %d", PluginIDDotNetConfigAudit, len(variants))
	}
	if !variants[0].Baseline || variants[0].VariantID != "net35-universal" {
		t.Fatalf("expected baseline net35-universal variant, got %+v", variants[0])
	}
	if variants[1].VariantID != "net8-universal" || variants[1].MinMajor != 8 || !variants[1].RequireCore {
		t.Fatalf("expected net8-universal variant, got %+v", variants[1])
	}

	cases := []struct {
		name        string
		target      TargetProfile
		wantVariant string
	}{
		{
			name:        "net framework 4.8 selects net35-universal",
			target:      BuildTargetProfile("dotnet", "Microsoft Windows NT 10.0", `\`, "4.0.30319.42000", "appdomain_mem"),
			wantVariant: "net35-universal",
		},
		{
			name:        "mono 6.12 selects net35-universal",
			target:      BuildTargetProfile("dotnet", "Linux", "/", "Mono 6.12.0", "appdomain_mem"),
			wantVariant: "net35-universal",
		},
		{
			name:        "dotnet 8 selects net8-universal",
			target:      BuildTargetProfile("dotnet", "Linux 6.6.12", "/", ".NET 8.0.10", "collectible_alc"),
			wantVariant: "net8-universal",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var best *PluginVariantSpec
			bestScore := -1
			for i := range variants {
				score, ok := matchVariantScore(variants[i], tc.target)
				if ok && score > bestScore {
					bestScore = score
					best = &variants[i]
				}
			}
			if best == nil || best.VariantID != tc.wantVariant {
				t.Fatalf("selected %+v, want %q", best, tc.wantVariant)
			}
			if _, err := readCached(best.DistPath); err == nil {
				res, err := ResolvePluginArtifact(PluginIDDotNetConfigAudit, tc.target)
				if err != nil {
					t.Fatalf("ResolvePluginArtifact: %v", err)
				}
				if res.Spec.VariantID != tc.wantVariant || len(res.Payload) == 0 {
					t.Fatalf("ResolvePluginArtifact got %+v (len=%d), want %q", res.Spec, len(res.Payload), tc.wantVariant)
				}
			}
		})
	}

	if _, err := ResolvePluginArtifact(PluginIDDotNetConfigAudit, BuildTargetProfile("java", "Linux", "/", "17.0.17", "")); !errors.Is(err, ErrUnsupportedRuntime) {
		t.Fatalf("expected ErrUnsupportedRuntime for java, got %v", err)
	}
}

func TestDotNetCodeExecPluginVariantsSelection(t *testing.T) {
	pluginIDs := []string{
		PluginIDDotNetAssembly,
		PluginIDDotNetSnippet,
		PluginIDDotNetInterop,
		PluginIDDotNetBundle,
	}
	net35Targets := []TargetProfile{
		BuildTargetProfile("dotnet", "Microsoft Windows NT 10.0", `\`, "4.0.30319.42000", "appdomain_mem"),
		BuildTargetProfile("dotnet", "Linux", "/", "Mono 6.12.0", "appdomain_mem"),
	}
	net8Targets := []TargetProfile{
		BuildTargetProfile("dotnet", "Linux 6.6.12", "/", ".NET 8.0.10", "collectible_alc"),
		BuildTargetProfile("dotnet", "Microsoft Windows NT 10.0", `\`, "8.0.10", "collectible_alc"),
	}

	for _, pluginID := range pluginIDs {
		variants := ListPluginVariants(pluginID, "dotnet")
		if len(variants) != 2 {
			t.Fatalf("expected 2 dotnet variants for %s, got %d", pluginID, len(variants))
		}
		for _, target := range net35Targets {
			res, err := ResolvePluginArtifact(pluginID, target)
			if err != nil {
				t.Fatalf("ResolvePluginArtifact(%s, net35): %v", pluginID, err)
			}
			if res.Spec.VariantID != "net35-universal" || len(res.Payload) == 0 || len(res.Payload) > 262144 {
				t.Fatalf("ResolvePluginArtifact(%s, net35) = %+v (len=%d)", pluginID, res.Spec, len(res.Payload))
			}
		}
		for _, target := range net8Targets {
			res, err := ResolvePluginArtifact(pluginID, target)
			if err != nil {
				t.Fatalf("ResolvePluginArtifact(%s, net8): %v", pluginID, err)
			}
			if res.Spec.VariantID != "net8-universal" || len(res.Payload) == 0 || len(res.Payload) > 262144 {
				t.Fatalf("ResolvePluginArtifact(%s, net8) = %+v (len=%d)", pluginID, res.Spec, len(res.Payload))
			}
		}
		if _, err := ResolvePluginArtifact(pluginID, BuildTargetProfile("java", "Linux", "/", "17.0.17", "")); !errors.Is(err, ErrUnsupportedRuntime) {
			t.Fatalf("expected ErrUnsupportedRuntime for java on %s, got %v", pluginID, err)
		}
	}
}
