package opsec

import "testing"

func TestCatalogAndRouteToolMappings(t *testing.T) {
	ops := Catalog()
	if len(ops) == 0 {
		t.Fatal("catalog must not be empty")
	}
	seenWarnings := make(map[string]string, len(ops))
	for _, op := range ops {
		if op.ID == "" || op.Title == "" || op.Warning == "" {
			t.Fatalf("incomplete OPSE operation: %+v", op)
		}
		if prevID, exists := seenWarnings[op.Warning]; exists {
			t.Fatalf("duplicate OPSEC warning text between %q and %q: %q", prevID, op.ID, op.Warning)
		}
		seenWarnings[op.Warning] = op.ID
		if !op.NoOpsec {
			t.Fatalf("catalog operation %q is listed but not flagged NO OPSEC", op.ID)
		}
		got, ok := Lookup(op.ID)
		if !ok || got.ID != op.ID {
			t.Fatalf("Lookup(%q) failed: %+v %v", op.ID, got, ok)
		}
	}
	// commands are explicitly NO OPSEC
	op, ok := RoutePatternOperation("POST /api/sites/{id}/cmd/exec")
	if !ok || op.ID != OperationCommandExec || !op.NoOpsec {
		t.Fatalf("cmd.exec route mapping = %+v, %v", op, ok)
	}
	if _, ok := RoutePatternOperation("GET /api/sites/{id}/files/read"); ok {
		t.Fatal("read-only file route must not be classified NO OPSEC")
	}
	if op, ok := ToolOperation("exec_command"); !ok || op.ID != OperationCommandExec {
		t.Fatalf("exec_command tool mapping = %+v, %v", op, ok)
	}
	if op, ok := ToolOperation("inspect_process_ports"); !ok || op.ID != OperationProcNet || !op.NoOpsec {
		t.Fatalf("inspect_process_ports tool mapping = %+v, %v", op, ok)
	}
	if _, ok := ToolOperation("collect_proc_net"); ok {
		t.Fatal("obsolete collect_proc_net alias must not remain in toolOperations")
	}
	if _, ok := ToolOperation("file_list"); ok {
		t.Fatal("file_list tools must not be classified NO OPSEC")
	}
	if op, ok := ToolOperation("start_http_download"); !ok || op.ID != OperationHTTPDownload || !op.NoOpsec {
		t.Fatalf("start_http_download tool mapping = %+v, %v", op, ok)
	}
	if op, ok := ToolOperation("probe_http_download"); !ok || op.ID != OperationHTTPDownload || !op.NoOpsec {
		t.Fatalf("probe_http_download tool mapping = %+v, %v", op, ok)
	}
	if _, ok := ToolOperation("manage_http_download"); ok {
		t.Fatal("manage_http_download must use dynamic per-action OPSEC classification")
	}
	for _, pat := range []string{
		"POST /api/sites/{id}/http-downloads",
		"POST /api/sites/{id}/http-downloads/probe",
		"POST /api/sites/{id}/http-downloads/{taskId}/cancel",
		"POST /api/sites/{id}/http-downloads/{taskId}/retry",
	} {
		if op, ok := RoutePatternOperation(pat); !ok || op.ID != OperationHTTPDownload || !op.NoOpsec {
			t.Fatalf("route %q mapping = %+v, %v, want %q", pat, op, ok, OperationHTTPDownload)
		}
	}
	for _, pat := range []string{
		"GET /api/sites/{id}/http-downloads",
		"GET /api/sites/{id}/http-downloads/{taskId}",
		"DELETE /api/sites/{id}/http-downloads/{taskId}",
		"POST /api/sites/{id}/http-downloads/clear",
	} {
		if op, ok := RoutePatternOperation(pat); ok {
			t.Fatalf("read/cleanup route %q must not be classified NO OPSEC, got %+v", pat, op)
		}
	}
	if op, ok := ToolOperation("db_query"); !ok || op.ID != OperationDatabaseQuery || !op.NoOpsec {
		t.Fatalf("db_query tool mapping = %+v, %v", op, ok)
	}
	if op, ok := ToolOperation("db_inspect"); !ok || op.ID != OperationDatabaseQuery || !op.NoOpsec {
		t.Fatalf("db_inspect tool mapping = %+v, %v", op, ok)
	}
	if op, ok := ToolOperation("db_execute"); !ok || op.ID != OperationDatabaseExec || !op.NoOpsec {
		t.Fatalf("db_execute tool mapping = %+v, %v", op, ok)
	}
	if _, ok := ToolOperation("db_list_connections"); ok {
		t.Fatal("db_list_connections must not be classified NO OPSEC")
	}
	if op, ok := RoutePatternOperation("POST /api/sites/{id}/database/connections/{connId}/query"); !ok || op.ID != OperationDatabaseQuery {
		t.Fatalf("database query route mapping = %+v, %v", op, ok)
	}
	if op, ok := RoutePatternOperation("POST /api/sites/{id}/database/connections/{connId}/mutate"); !ok || op.ID != OperationDatabaseExec {
		t.Fatalf("database mutate route mapping = %+v, %v", op, ok)
	}
	if op, ok := Lookup(OperationTunnelPolicyManage); !ok || !op.NoOpsec || op.ID != "tunnel.policy" ||
		op.Warning != "Changes outbound tunnel policy or global tunnel settings for site-proxy routing." {
		t.Fatalf("tunnel.policy lookup = %+v, %v", op, ok)
	}
	if op, ok := Lookup(OperationTunnelProxyManage); !ok || !op.NoOpsec || op.ID != "tunnel.proxy" ||
		op.Warning != "Starts, stops, or modifies a local loopback tunnel proxy listener." {
		t.Fatalf("tunnel.proxy lookup = %+v, %v", op, ok)
	}
	for _, pat := range []string{
		"PUT /api/tunnel/settings",
		"PUT /api/sites/{id}/tunnel-policy",
		"DELETE /api/sites/{id}/tunnel-policy",
	} {
		if op, ok := RoutePatternOperation(pat); !ok || op.ID != OperationTunnelPolicyManage || !op.NoOpsec {
			t.Fatalf("route %q mapping = %+v, %v, want %q", pat, op, ok, OperationTunnelPolicyManage)
		}
	}
	for _, pat := range []string{
		"POST /api/tunnel-proxies",
		"PUT /api/tunnel-proxies/{id}",
		"DELETE /api/tunnel-proxies/{id}",
		"POST /api/tunnel-proxies/{id}/start",
		"POST /api/tunnel-proxies/{id}/stop",
	} {
		if op, ok := RoutePatternOperation(pat); !ok || op.ID != OperationTunnelProxyManage || !op.NoOpsec {
			t.Fatalf("route %q mapping = %+v, %v, want %q", pat, op, ok, OperationTunnelProxyManage)
		}
	}
	for _, roPat := range []string{
		"GET /api/tunnel/settings",
		"GET /api/sites/{id}/tunnel-policy",
		"GET /api/tunnel-proxies",
		"GET /api/tunnel/metrics",
	} {
		if op, ok := RoutePatternOperation(roPat); ok {
			t.Fatalf("read-only route %q must not be classified NO OPSEC, got %+v", roPat, op)
		}
	}
	routesCopy := RouteMappings()
	routesCopy["GET /api/mutated"] = OperationCommandExec
	if _, ok := RoutePatternOperation("GET /api/mutated"); ok {
		t.Fatal("RouteMappings must return a defensive copy")
	}
	toolsCopy := ToolMappings()
	toolsCopy["mutated_tool"] = OperationCommandExec
	if _, ok := ToolOperation("mutated_tool"); ok {
		t.Fatal("ToolMappings must return a defensive copy")
	}
}

func TestJavaCodeExecOpsecCatalogRoutesAndTools(t *testing.T) {
	opIDs := []string{
		OperationJavaCodeExecRead,
		OperationJavaCodeExecBytecode,
		OperationJavaCodeExecSnippet,
		OperationJavaCodeExecJNA,
		OperationJavaCodeExecNativeLib,
		OperationJavaCodeExecJARLoad,
		OperationJavaCodeExecJARInvoke,
		OperationJavaCodeExecJARUnload,
		OperationJavaCodeExecNativePay,
	}
	for _, id := range opIDs {
		op, ok := Lookup(id)
		if !ok || !op.NoOpsec {
			t.Fatalf("Lookup(%q) = %+v, %v; want registered NO OPSEC operation", id, op, ok)
		}
	}

	routes := map[string]string{
		"POST /api/sites/{id}/java-exec/probe":            OperationJavaCodeExecRead,
		"POST /api/sites/{id}/java-exec/jar/inspect":      OperationJavaCodeExecRead,
		"POST /api/sites/{id}/java-exec/native/probe":     OperationJavaCodeExecRead,
		"POST /api/sites/{id}/java-exec/bytecode":         OperationJavaCodeExecBytecode,
		"POST /api/sites/{id}/java-exec/snippet/compile":  OperationJavaCodeExecSnippet,
		"POST /api/sites/{id}/java-exec/snippet/run":      OperationJavaCodeExecSnippet,
		"POST /api/sites/{id}/java-exec/jna/runtime":      OperationJavaCodeExecJNA,
		"POST /api/sites/{id}/java-exec/jna/native":       OperationJavaCodeExecNativeLib,
		"POST /api/sites/{id}/java-exec/jar/load":         OperationJavaCodeExecJARLoad,
		"POST /api/sites/{id}/java-exec/jar/invoke":       OperationJavaCodeExecJARInvoke,
		"POST /api/sites/{id}/java-exec/jar/unload":       OperationJavaCodeExecJARUnload,
		"POST /api/sites/{id}/java-exec/native/shellcode": OperationJavaCodeExecNativePay,
		"POST /api/sites/{id}/java-exec/native/pe":        OperationJavaCodeExecNativePay,
	}
	for pat, wantID := range routes {
		op, ok := RoutePatternOperation(pat)
		if !ok || op.ID != wantID || !op.NoOpsec {
			t.Fatalf("RoutePatternOperation(%q) = %+v, %v; want %q (no_opsec=true)", pat, op, ok, wantID)
		}
	}
	for _, roPat := range []string{
		"GET /api/sites/{id}/java-exec/history",
		"GET /api/sites/{id}/java-exec/artifacts/{artifactId}",
	} {
		if op, ok := RoutePatternOperation(roPat); ok {
			t.Fatalf("read-only route %q must not be classified NO OPSEC, got %+v", roPat, op)
		}
	}

	tools := map[string]string{
		"inspect_java_code_exec":   OperationJavaCodeExecRead,
		"run_java_bytecode":        OperationJavaCodeExecBytecode,
		"run_java_snippet":         OperationJavaCodeExecSnippet,
		"manage_java_jna_tool":     OperationJavaCodeExecJNA,
		"invoke_java_native":       OperationJavaCodeExecNativeLib,
		"load_java_jar":            OperationJavaCodeExecJARLoad,
		"invoke_java_jar":          OperationJavaCodeExecJARInvoke,
		"unload_java_jar":          OperationJavaCodeExecJARUnload,
		"execute_native_shellcode": OperationJavaCodeExecNativePay,
		"execute_native_pe":        OperationJavaCodeExecNativePay,
	}
	for tool, wantID := range tools {
		op, ok := ToolOperation(tool)
		if !ok || op.ID != wantID || !op.NoOpsec {
			t.Fatalf("ToolOperation(%q) = %+v, %v; want %q (no_opsec=true)", tool, op, ok, wantID)
		}
	}
}

func TestDotNetNativeAndConfigAuditOpsecCatalogRoutesAndTools(t *testing.T) {
	for _, id := range []string{OperationDotNetNativeRead, OperationDotNetNativePay} {
		op, ok := Lookup(id)
		if !ok || !op.NoOpsec {
			t.Fatalf("Lookup(%q) = %+v, %v; want registered NO OPSEC operation", id, op, ok)
		}
	}

	routes := map[string]string{
		"POST /api/sites/{id}/dotnet-native/probe":     OperationDotNetNativeRead,
		"POST /api/sites/{id}/dotnet-native/shellcode": OperationDotNetNativePay,
		"POST /api/sites/{id}/dotnet-native/pe":        OperationDotNetNativePay,
	}
	for pat, wantID := range routes {
		op, ok := RoutePatternOperation(pat)
		if !ok || op.ID != wantID || !op.NoOpsec {
			t.Fatalf("RoutePatternOperation(%q) = %+v, %v; want %q (no_opsec=true)", pat, op, ok, wantID)
		}
	}

	tools := map[string]string{
		"audit_dotnet_config":             OperationPluginExec,
		"inspect_dotnet_native":           OperationDotNetNativeRead,
		"execute_dotnet_native_shellcode": OperationDotNetNativePay,
		"execute_dotnet_native_pe":        OperationDotNetNativePay,
	}
	for tool, wantID := range tools {
		op, ok := ToolOperation(tool)
		if !ok || op.ID != wantID || !op.NoOpsec {
			t.Fatalf("ToolOperation(%q) = %+v, %v; want %q (no_opsec=true)", tool, op, ok, wantID)
		}
	}
}

func TestDotNetCodeExecOpsecCatalogRoutesAndTools(t *testing.T) {
	ops := []string{
		OperationDotNetCodeExecInspect,
		OperationDotNetCodeExecAssembly,
		OperationDotNetCodeExecSnippet,
		OperationDotNetCodeExecCompilerInstall,
		OperationDotNetCodeExecInteropRuntime,
		OperationDotNetCodeExecNativeLibrary,
		OperationDotNetCodeExecBundleLoad,
		OperationDotNetCodeExecBundleInvoke,
		OperationDotNetCodeExecBundleUnload,
	}
	for _, id := range ops {
		op, ok := Lookup(id)
		if !ok || !op.NoOpsec || op.Title == "" || op.Warning == "" {
			t.Fatalf("Lookup(%q) = %+v, %v; want registered NO OPSEC operation with non-empty title/warning", id, op, ok)
		}
	}

	routes := map[string]string{
		"POST /api/sites/{id}/dotnet-exec/assembly/inspect": OperationDotNetCodeExecInspect,
		"POST /api/sites/{id}/dotnet-exec/assembly/invoke":  OperationDotNetCodeExecAssembly,
		"POST /api/sites/{id}/dotnet-exec/snippet/compile":  OperationDotNetCodeExecSnippet,
		"POST /api/sites/{id}/dotnet-exec/snippet/run":      OperationDotNetCodeExecSnippet,
		"POST /api/sites/{id}/dotnet-exec/compiler/status":  OperationDotNetCodeExecInspect,
		"POST /api/sites/{id}/dotnet-exec/compiler/install": OperationDotNetCodeExecCompilerInstall,
		"POST /api/sites/{id}/dotnet-exec/interop/inspect":  OperationDotNetCodeExecInspect,
		"POST /api/sites/{id}/dotnet-exec/interop/runtime":  OperationDotNetCodeExecInteropRuntime,
		"POST /api/sites/{id}/dotnet-exec/interop/native":   OperationDotNetCodeExecNativeLibrary,
		"POST /api/sites/{id}/dotnet-exec/bundle/load":      OperationDotNetCodeExecBundleLoad,
		"POST /api/sites/{id}/dotnet-exec/bundle/inspect":   OperationDotNetCodeExecInspect,
		"POST /api/sites/{id}/dotnet-exec/bundle/invoke":    OperationDotNetCodeExecBundleInvoke,
		"POST /api/sites/{id}/dotnet-exec/bundle/unload":    OperationDotNetCodeExecBundleUnload,
	}
	for pat, wantID := range routes {
		op, ok := RoutePatternOperation(pat)
		if !ok || op.ID != wantID || !op.NoOpsec {
			t.Fatalf("RoutePatternOperation(%q) = %+v, %v; want %q (no_opsec=true)", pat, op, ok, wantID)
		}
	}
	for _, roPat := range []string{
		"GET /api/sites/{id}/dotnet-exec/status",
		"GET /api/sites/{id}/dotnet-exec/history",
		"GET /api/sites/{id}/dotnet-exec/artifacts/{artifactId}",
	} {
		if op, ok := RoutePatternOperation(roPat); ok {
			t.Fatalf("read-only route %q must not be classified NO OPSEC, got %+v", roPat, op)
		}
	}

	tools := map[string]string{
		"inspect_dotnet_code_exec":   OperationDotNetCodeExecInspect,
		"inspect_dotnet_assembly":    OperationDotNetCodeExecInspect,
		"run_dotnet_assembly":        OperationDotNetCodeExecAssembly,
		"run_dotnet_snippet":         OperationDotNetCodeExecSnippet,
		"manage_dotnet_compiler":     OperationDotNetCodeExecCompilerInstall,
		"manage_dotnet_interop_tool": OperationDotNetCodeExecInteropRuntime,
		"invoke_dotnet_native":       OperationDotNetCodeExecNativeLibrary,
		"load_dotnet_bundle":         OperationDotNetCodeExecBundleLoad,
		"inspect_dotnet_bundle":      OperationDotNetCodeExecInspect,
		"invoke_dotnet_bundle":       OperationDotNetCodeExecBundleInvoke,
		"unload_dotnet_bundle":       OperationDotNetCodeExecBundleUnload,
	}
	for tool, wantID := range tools {
		op, ok := ToolOperation(tool)
		if !ok || op.ID != wantID || !op.NoOpsec {
			t.Fatalf("ToolOperation(%q) = %+v, %v; want %q (no_opsec=true)", tool, op, ok, wantID)
		}
	}
}
