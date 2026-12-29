package mcpserver_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/dbmanager"
	"noone/internal/javacontainer"
	"noone/internal/mcpserver"
	"noone/internal/store"
)

func installMCPCodeExecPhase2Override(t *testing.T) {
	t.Helper()
	hostBytes, err := assets.ResolveCodeExecLayer(assets.PluginIDJavaCodeExecHost)
	if err != nil {
		t.Fatalf("resolve %s: %v", assets.PluginIDJavaCodeExecHost, err)
	}
	restore := app.SetCodeExecLayerOverrideForTest(func(layerID string) ([]byte, error) {
		raw, rerr := assets.ResolveCodeExecLayer(layerID)
		if rerr == nil && len(raw) > 0 {
			return raw, nil
		}
		if errors.Is(rerr, fs.ErrNotExist) {
			return append([]byte(nil), hostBytes...), nil
		}
		return nil, rerr
	})
	t.Cleanup(restore)
}

func TestPhase2MCPProjectionAndNonJavaIsolation(t *testing.T) {
	ctx := t.Context()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	var outboundHits atomic.Int32
	deadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		outboundHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer deadSrv.Close()

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	t.Cleanup(func() { _ = mcpSrv.Stop(context.Background()) }) //nolint:usetesting // t.Context() is already canceled during t.Cleanup

	phase2JavaTools := []string{
		"inspect_java_instrumentation",
		"manage_java_instrumentation",
		"harvest_java_secrets",
		"inspect_java_redis",
		"exec_java_redis",
	}

	javaSite, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "MCP-P2-Java", Runtime: "java", Endpoint: deadSrv.URL})
	if err != nil {
		t.Fatalf("CreateSite java: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(ctx, javaSite.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission java: %v", err)
	}

	sess := connectMCP(t, st.URL, issued.Token)
	javaRes := callToolOK(t, ctx, sess, "get_site", map[string]any{"site_id": javaSite.ID})
	var javaPayload struct {
		Site struct {
			SupportedTools []string `json:"supported_tools"`
		} `json:"site"`
	}
	_ = json.Unmarshal([]byte(javaRes), &javaPayload)
	for _, toolName := range phase2JavaTools {
		if !slices.Contains(javaPayload.Site.SupportedTools, toolName) {
			t.Fatalf("java site supported_tools missing %q", toolName)
		}
	}

	for _, rt := range []string{"php", "nodejs", "dotnet", "asp"} {
		site, cErr := svc.CreateSite(ctx, app.CreateSiteInput{Name: "MCP-P2-" + rt, Runtime: rt, Endpoint: deadSrv.URL})
		if cErr != nil {
			t.Fatalf("CreateSite %s: %v", rt, cErr)
		}
		if _, pErr := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
			Scopes: []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage},
		}); pErr != nil {
			t.Fatalf("SetMCPSitePermission %s: %v", rt, pErr)
		}
		raw := callToolOK(t, ctx, sess, "get_site", map[string]any{"site_id": site.ID})
		var payload struct {
			Site struct {
				SupportedTools []string `json:"supported_tools"`
			} `json:"site"`
		}
		_ = json.Unmarshal([]byte(raw), &payload)
		for _, toolName := range phase2JavaTools {
			if slices.Contains(payload.Site.SupportedTools, toolName) {
				t.Fatalf("non-Java runtime %q leaked Java tool %q in supported_tools", rt, toolName)
			}
		}
		// Calling each Phase 2 Java tool on a non-Java site must fail with unsupported_runtime and zero outbound requests.
		assertToolErrorContains(t, ctx, sess, "inspect_java_instrumentation", map[string]any{"site_id": site.ID}, "unsupported_runtime")
		assertToolErrorContains(t, ctx, sess, "manage_java_instrumentation", map[string]any{"site_id": site.ID, "action": "jpms_open"}, "unsupported_runtime")
		assertToolErrorContains(t, ctx, sess, "harvest_java_secrets", map[string]any{"site_id": site.ID}, "unsupported_runtime")
		assertToolErrorContains(t, ctx, sess, "inspect_java_redis", map[string]any{"site_id": site.ID, "command": "PING"}, "unsupported_runtime")
		assertToolErrorContains(t, ctx, sess, "exec_java_redis", map[string]any{"site_id": site.ID, "command": "SET", "args": []string{"k", "v"}}, "unsupported_runtime")
	}

	if hits := outboundHits.Load(); hits != 0 {
		t.Fatalf("non-Java runtime rejections sent %d outbound HTTP requests, want 0", hits)
	}
}

func TestPhase2MCPScopeBoundariesAndAllowedRoots(t *testing.T) {
	ctx := t.Context()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	var outboundHits atomic.Int32
	deadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		outboundHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer deadSrv.Close()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "MCP-P2-Auth", Runtime: "java", Endpoint: deadSrv.URL})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	t.Cleanup(func() { _ = mcpSrv.Stop(context.Background()) }) //nolint:usetesting // t.Context() is already canceled during t.Cleanup
	sess := connectMCP(t, st.URL, issued.Token)

	// 1. codeexec:read only -> manage_java_instrumentation and exec_java_redis denied with authorization_required.
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead},
		AllowedRoots: []string{"/sandbox"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(read): %v", err)
	}
	assertToolErrorContains(t, ctx, sess, "manage_java_instrumentation", map[string]any{
		"site_id": site.ID,
		"action":  "jpms_open",
	}, "authorization_required")
	assertToolErrorContains(t, ctx, sess, "exec_java_redis", map[string]any{
		"site_id": site.ID,
		"command": "SET",
		"args":    []string{"k", "v"},
	}, "authorization_required")

	// inspect_java_redis still blocks mutating Redis commands locally with read_only_violation.
	assertToolErrorContains(t, ctx, sess, "inspect_java_redis", map[string]any{
		"site_id": site.ID,
		"command": "FLUSHALL",
	}, "read_only_violation")

	// 2. codeexec:read + codeexec:manage + allowed_roots -> outside staging_path denied locally.
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage},
		AllowedRoots: []string{"/sandbox"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(read+manage): %v", err)
	}
	assertToolErrorContains(t, ctx, sess, "inspect_java_instrumentation", map[string]any{
		"site_id":      site.ID,
		"staging_path": "/etc/outside",
	}, "path outside allowed_roots")
	assertToolErrorContains(t, ctx, sess, "manage_java_instrumentation", map[string]any{
		"site_id":      site.ID,
		"action":       "bootstrap",
		"staging_path": "/etc/outside",
	}, "path outside allowed_roots")

	denyCount, cErr := svc.CountActivityFiltered(ctx, store.ActivityFilter{
		Action:   "mcp.manage_java_instrumentation",
		SiteID:   site.ID,
		Decision: "deny",
	})
	if cErr != nil || denyCount == 0 {
		t.Fatalf("expected denied audit record for manage_java_instrumentation, got count=%d err=%v", denyCount, cErr)
	}

	if hits := outboundHits.Load(); hits != 0 {
		t.Fatalf("scope/root denials sent %d outbound HTTP requests, want 0", hits)
	}
}

func TestPhase2MCPLiveExecutionFullVisibilityAndOPSEC(t *testing.T) {
	installMCPCodeExecPhase2Override(t)
	ctx := t.Context()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "MCP-P2-Live", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk := mustDecodePSK(t, site.PSKHex)

	memClassBytes := []byte{0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x34, 0x00, 0x01, 0x00, 0x00}
	diskClassBytes := []byte{0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x34, 0x00, 0x02, 0x00, 0x00}
	memSum := sha256.Sum256(memClassBytes)
	diskSum := sha256.Sum256(diskClassBytes)
	memSHA := hex.EncodeToString(memSum[:])
	diskSHA := hex.EncodeToString(diskSum[:])

	var mu sync.Mutex
	var transformerRemoved bool
	var borrowedQueries []map[string]any

	nnepSrv, _ := sessiontest.NewServer(t, psk, func(_ context.Context, req map[string]any) map[string]any {
		pid := ntlv.ScalarString(req["plugin_id"])
		args, _ := req["args"].(map[string]any)
		switch pid {
		case javacontainer.InternalProbePluginID:
			raw, _ := json.Marshal(map[string]any{
				"container_type": "tomcat",
				"layers":         []string{"tomcat"},
			})
			return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "z": "0", "d": raw}}
		case javacontainer.PluginID:
			raw, _ := json.Marshal(map[string]any{
				"container_type": "tomcat",
				"server_info":    "Apache Tomcat/9.0",
				"contexts":       []map[string]any{{"path": "/"}},
				"components":     []any{},
			})
			return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "z": "0", "d": raw}}

		case dbmanager.PluginID:
			act := ntlv.ScalarString(args["a"])
			cMap, _ := args["c"].(map[string]any)
			mu.Lock()
			if cMap != nil {
				borrowedQueries = append(borrowedQueries, cMap)
			}
			mu.Unlock()
			switch act {
			case "open":
				raw, _ := json.Marshal(map[string]any{
					"kind": "hello",
					"mode": "stateful",
					"sid":  "pool-sid-1",
					"session": map[string]any{
						"mode":               "stateful",
						"borrowed_from_pool": true,
						"database":           "appdb",
					},
					"capabilities": map[string]any{"read_only_session": true, "transactions_interactive": true},
				})
				return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "z": "0", "rj": string(raw)}}
			case "catalog":
				raw, _ := json.Marshal(map[string]any{
					"kind":      "meta",
					"databases": []string{"appdb"},
					"source":    "sql",
				})
				return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "z": "0", "rj": string(raw)}}
			case "query":
				raw, _ := json.Marshal(map[string]any{
					"kind":          "rows",
					"row_count":     1,
					"affected_rows": 0,
					"columns":       []map[string]any{{"name": "ok", "label": "ok", "kind": "int"}},
					"rows":          [][]any{{1}},
				})
				return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "z": "0", "rj": string(raw)}}
			case "exec", "execute":
				raw, _ := json.Marshal(map[string]any{
					"kind":          "update",
					"affected_rows": 1,
				})
				return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "z": "0", "rj": string(raw)}}
			case "close":
				return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "z": "0", "rj": `{"kind":"ok"}`}}
			}

		case assets.PluginIDJavaCodeExecHost:
			if ntlv.ScalarString(args["action"]) != "layer_exec" {
				return map[string]any{
					"status": "ok", "runtime": "java", "cache_mode": "cached",
					"data": map[string]any{"ok": "1", "host_id": "host-mcp-p2"},
				}
			}
			layerID := ntlv.ScalarString(args["layer_id"])
			layerArgs, _ := args["layer_args"].(map[string]any)
			lAct := ntlv.ScalarString(layerArgs["action"])
			switch layerID {
			case assets.PluginIDJavaCodeExecInstrument:
				switch lAct {
				case "status":
					return map[string]any{
						"status": "ok", "runtime": "java", "cache_mode": "cached",
						"data": map[string]any{"ok": "1", "host_id": "host-mcp-p2", "control_kind": "instrumentation", "channel": "attach"},
					}
				case "jpms_open", "hotswap":
					return map[string]any{
						"status": "ok", "runtime": "java", "cache_mode": "cached",
						"data": map[string]any{"ok": "1", "host_id": "host-mcp-p2", "control_kind": "instrumentation", "channel": "attach"},
					}
				case "transformers_list":
					mu.Lock()
					removed := transformerRemoved
					mu.Unlock()
					comps := []map[string]any{}
					if !removed {
						comps = append(comps, map[string]any{
							"id":           "tr-1",
							"type":         "transformer",
							"context_path": "/",
							"scope":        "jvm",
							"name":         "MockRaspTransformer",
							"class_name":   "com.rasp.MockRaspTransformer",
							"init_params":  map[string]any{"transformer_hash": "deadbeef", "hook_target": "java.lang.ProcessBuilder"},
						})
					}
					raw, _ := json.Marshal(map[string]any{
						"container_type": "agent",
						"contexts":       []map[string]any{{"path": "/"}},
						"components":     comps,
					})
					return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "z": "0", "d": raw}}
				case "transformers_remove":
					mu.Lock()
					transformerRemoved = true
					mu.Unlock()
					raw, _ := json.Marshal(map[string]any{
						"container_type": "agent",
						"removed":        true,
						"contexts":       []map[string]any{{"path": "/"}},
						"components":     []any{},
					})
					return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "z": "0", "d": raw, "removed": "1"}}
				}
			case assets.PluginIDJavaCodeExecSecrets:
				switch lAct {
				case "scan":
					return map[string]any{
						"status": "ok", "runtime": "java", "cache_mode": "cached",
						"data": map[string]any{
							"ok":          "1",
							"host_id":     "host-mcp-p2",
							"total_items": "1",
							"max_items":   "500",
							"counts":      map[string]any{"jwt": int32(1)},
							"items": []any{
								map[string]any{
									"category": "jwt",
									"source":   "sa-token",
									"key":      "jwt-secret-key",
									"value":    "JwtPlaintextSigningSecret!42",
								},
							},
						},
					}
				case "redis_read", "redis_exec":
					return map[string]any{
						"status": "ok", "runtime": "java", "cache_mode": "cached",
						"data": map[string]any{
							"ok":             "1",
							"host_id":        "host-mcp-p2",
							"execution_mode": "handle_reuse",
							"command":        ntlv.ScalarString(layerArgs["command"]),
							"reply_type":     "simple_string",
							"reply_text":     "PONG-PlainSecret99",
						},
					}
				}
			case assets.PluginIDJavaInspector + ".classes":
				switch lAct {
				case "bytecode":
					bs := ntlv.ScalarString(layerArgs["bytecode_source"])
					payload := diskClassBytes
					sha := diskSHA
					if bs == "memory" {
						payload = memClassBytes
						sha = memSHA
					}
					return map[string]any{
						"status": "ok", "runtime": "java", "cache_mode": "cached",
						"data": map[string]any{
							"ok": "1", "class_name": "com.example.Target", "loader_id": "app@1",
							"bytecode_source": bs, "effective_source": bs,
							"bytes": payload, "size": "12", "total_size": "12", "offset": "0", "chunk_len": "12", "has_more": "0", "sha256": sha,
						},
					}
				case "tamper_check":
					metaJSON, _ := json.Marshal(map[string]any{
						"class_name": "com.example.Target", "loader_id": "app@1",
						"memory_available": true, "disk_available": true,
						"memory_sha256": memSHA, "disk_sha256": diskSHA,
						"tampered": true,
					})
					return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "z": "0", "d": metaJSON}}
				case "stub_metadata":
					stubJSON, _ := json.Marshal(map[string]any{
						"classes": []map[string]any{{"name": "com.example.Target", "modifiers": 1, "super_name": "java.lang.Object"}},
					})
					return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "z": "0", "d": stubJSON}}
				case "search":
					searchJSON, _ := json.Marshal(map[string]any{"classes": []any{}})
					return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "z": "0", "d": searchJSON}}
				}
			}
		}
		return map[string]any{"status": "error", "error_code": "unexpected_call"}
	})

	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &nnepSrv.URL}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes: []string{
			app.ScopeCodeExecRead, app.ScopeCodeExecManage,
			app.ScopeJavaInspectorRead,
			app.ScopeContainerRead, app.ScopeContainerManage,
			app.ScopeDBRead, app.ScopeDBWrite,
		},
		AllowedRoots: []string{"/sandbox"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}

	// Create one allowed pool connection and one out-of-root SQLite pool connection.
	allowedPoolConn, err := svc.CreateDatabaseConnection(ctx, app.AdminActor(), site.ID, dbmanager.ConnectionConfig{
		Name:   "pool-h2-sandbox",
		Engine: dbmanager.EngineGeneric,
		Java: &dbmanager.JavaConnectionOptions{
			BorrowFromPool: true,
			PoolLocator: &dbmanager.PoolLocator{
				SourceType:   "spring_bean",
				BeanName:     "dataSource",
				PoolClass:    "com.zaxxer.hikari.HikariDataSource",
				JDBCURL:      "jdbc:h2:file:/sandbox/app",
				IdentityHash: "abcd1234",
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(allowed pool): %v", err)
	}
	outsidePoolConn, err := svc.CreateDatabaseConnection(ctx, app.AdminActor(), site.ID, dbmanager.ConnectionConfig{
		Name:   "pool-sqlite-outside",
		Engine: dbmanager.EngineSQLite,
		Java: &dbmanager.JavaConnectionOptions{
			BorrowFromPool: true,
			PoolLocator: &dbmanager.PoolLocator{
				SourceType: "spring_bean",
				BeanName:   "sqliteDS",
				JDBCURL:    "jdbc:sqlite:/etc/outside.sqlite",
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(outside pool): %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	t.Cleanup(func() { _ = mcpSrv.Stop(context.Background()) }) //nolint:usetesting // t.Context() is already canceled during t.Cleanup
	sess := connectMCP(t, st.URL, issued.Token)

	// 1. Instrumentation read + manage
	instStatus := callToolOK(t, ctx, sess, "inspect_java_instrumentation", map[string]any{"site_id": site.ID})
	if !strings.Contains(instStatus, `"opsec_operation":"java.code_exec.read"`) {
		t.Fatalf("inspect_java_instrumentation missing OPSEC op: %s", instStatus)
	}
	instManage := callToolOK(t, ctx, sess, "manage_java_instrumentation", map[string]any{
		"site_id": site.ID, "action": "jpms_open", "module": "java.base", "package": "java.lang",
	})
	if !strings.Contains(instManage, `"opsec_operation":"java.code_exec.instrument"`) {
		t.Fatalf("manage_java_instrumentation missing OPSEC op: %s", instManage)
	}

	// 2. Secrets harvest (full plaintext + OPSEC)
	secretsOut := callToolOK(t, ctx, sess, "harvest_java_secrets", map[string]any{"site_id": site.ID})
	if !strings.Contains(secretsOut, "JwtPlaintextSigningSecret!42") {
		t.Fatalf("harvest_java_secrets omitted plaintext secret: %s", secretsOut)
	}
	if !strings.Contains(secretsOut, `"opsec_operation":"java.code_exec.secrets_read"`) {
		t.Fatalf("harvest_java_secrets missing OPSEC op: %s", secretsOut)
	}

	// 3. Redis read + exec
	redisReadOut := callToolOK(t, ctx, sess, "inspect_java_redis", map[string]any{"site_id": site.ID, "command": "INFO"})
	if !strings.Contains(redisReadOut, "PONG-PlainSecret99") || !strings.Contains(redisReadOut, `"opsec_operation":"java.code_exec.redis_read"`) {
		t.Fatalf("inspect_java_redis unexpected output: %s", redisReadOut)
	}
	assertToolErrorContains(t, ctx, sess, "inspect_java_redis", map[string]any{
		"site_id": site.ID, "command": "SET", "args": []string{"k", "v"},
	}, "read_only_violation")
	redisExecOut := callToolOK(t, ctx, sess, "exec_java_redis", map[string]any{
		"site_id": site.ID, "command": "SET", "args": []string{"k", "v"},
	})
	if !strings.Contains(redisExecOut, `"opsec_operation":"java.code_exec.redis_exec"`) {
		t.Fatalf("exec_java_redis missing OPSEC op: %s", redisExecOut)
	}

	// 4. search_java_classes Phase 2 params & actions
	bcOut := callToolOK(t, ctx, sess, "search_java_classes", map[string]any{
		"site_id": site.ID, "action": "bytecode", "class_name": "com.example.Target", "bytecode_source": "memory", "tamper_check": true,
	})
	if !strings.Contains(bcOut, `"effective_source":"memory"`) || !strings.Contains(bcOut, `"tamper_check"`) {
		t.Fatalf("search_java_classes bytecode+tamper_check unexpected output: %s", bcOut)
	}
	stubOut := callToolOK(t, ctx, sess, "search_java_classes", map[string]any{
		"site_id": site.ID, "action": "stub_metadata", "class_name": "com.example.Target",
	})
	if !strings.Contains(stubOut, "com.example.Target") {
		t.Fatalf("search_java_classes stub_metadata unexpected output: %s", stubOut)
	}

	// 5. list_java_components + remove_java_component transformer cooperation with active java.code_exec.host
	compList := callToolOK(t, ctx, sess, "list_java_components", map[string]any{
		"site_id": site.ID, "types": []string{"transformer"},
	})
	if !strings.Contains(compList, "MockRaspTransformer") {
		t.Fatalf("list_java_components missing transformer from active java.code_exec.host: %s", compList)
	}
	compRemove := callToolOK(t, ctx, sess, "remove_java_component", map[string]any{
		"site_id": site.ID, "type": "transformer", "context_path": "/", "class_name": "com.rasp.MockRaspTransformer",
		"retransform_classes": []string{"java.lang.ProcessBuilder"},
	})
	if !strings.Contains(compRemove, `"removed":true`) {
		t.Fatalf("remove_java_component transformer failed: %s", compRemove)
	}

	// 6. db_inspect / db_query / db_execute transparent borrow_from_pool & pool_locator + allowed_roots
	assertToolErrorContains(t, ctx, sess, "db_query", map[string]any{
		"site_id": site.ID, "connection_id": outsidePoolConn.ID, "sql": "SELECT 1",
	}, "path_outside_allowed_roots")

	_ = callToolOK(t, ctx, sess, "db_inspect", map[string]any{
		"site_id": site.ID, "connection_id": allowedPoolConn.ID, "action": "databases",
	})
	_ = callToolOK(t, ctx, sess, "db_query", map[string]any{
		"site_id": site.ID, "connection_id": allowedPoolConn.ID, "sql": "SELECT 1",
	})
	_ = callToolOK(t, ctx, sess, "db_execute", map[string]any{
		"site_id": site.ID, "connection_id": allowedPoolConn.ID, "sql": "UPDATE t SET x = 1",
	})

	mu.Lock()
	defer mu.Unlock()
	if len(borrowedQueries) == 0 {
		t.Fatal("expected dbmanager plugin calls to carry borrow_from_pool=true and pool_locator")
	}
	lastConn := borrowedQueries[len(borrowedQueries)-1]
	if lastConn["borrow_from_pool"] != true {
		t.Fatalf("expected borrow_from_pool=true in plugin args, got %+v", lastConn)
	}
}
