package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/fsmanager"
	"noone/internal/mcpserver"
	"noone/internal/opsec"
	"noone/internal/portscan"
	"noone/internal/store"
	"noone/internal/testkit"
)

const (
	mcpCanaryFileOut = "FILE_PLAINTEXT_CANARY: p@ss:w'rd\"$1@2%3\t密钥-[REDACTED]-••••-file"
	mcpCanaryCmdOut  = "CMD_PLAINTEXT_CANARY: uid=0(root) secret=k:1'2\"3$4@5%6\t[REDACTED]-••••-cmd"
	mcpCanaryScanOut = "HTTP/1.1 200 OK\r\nX-Canary-Token: scan:p'1\"2$3@4%5\t[REDACTED]-••••\r\n\r\n"
)

type mcpStatefulSiteModel struct {
	id           string
	archived     bool
	scopes       []string
	allowedRoots []string
	expired      bool
}

type mcpStatefulModel struct {
	activeToken  string
	staleToken   string
	keyEnabled   bool
	opsecEnabled bool
	sites        map[string]*mcpStatefulSiteModel
}

type mcpRawCallOutcome struct {
	httpStatus int
	isError    bool
	text       string
}

func postMCPToolCallRaw(t *testing.T, client *http.Client, mcpURL, token string, rpcID int, toolName string, args map[string]any) mcpRawCallOutcome {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      rpcID,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      toolName,
			"arguments": args,
		},
	})
	if err != nil {
		t.Fatalf("marshal jsonrpc: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, mcpURL, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("HTTP POST /mcp: %v", err)
	}
	rawBody, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatalf("read /mcp body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		return mcpRawCallOutcome{
			httpStatus: resp.StatusCode,
			isError:    true,
			text:       string(rawBody),
		}
	}
	var rpcResp struct {
		Result *struct {
			IsError bool `json:"isError"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rawBody, &rpcResp); err != nil {
		t.Fatalf("decode JSON-RPC response %q: %v", string(rawBody), err)
	}
	if rpcResp.Error != nil {
		return mcpRawCallOutcome{
			httpStatus: resp.StatusCode,
			isError:    true,
			text:       rpcResp.Error.Message,
		}
	}
	var sb strings.Builder
	isErr := false
	if rpcResp.Result != nil {
		isErr = rpcResp.Result.IsError
		for _, c := range rpcResp.Result.Content {
			sb.WriteString(c.Text)
		}
	}
	return mcpRawCallOutcome{
		httpStatus: resp.StatusCode,
		isError:    isErr,
		text:       sb.String(),
	}
}

func startAtomicCountingTargetServer(t *testing.T, pskHex string, outboundFrames *atomic.Int64) string {
	t.Helper()
	psk, err := hex.DecodeString(pskHex)
	if err != nil {
		t.Fatalf("decode site PSK: %v", err)
	}
	scanResponder := testkit.DefaultPortScanResponder(mcpCanaryScanOut, "PONG")
	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:              psk,
		EnableWebSocket:  false,
		EnableHTTPDuplex: false,
		Handler: func(ctx context.Context, request map[string]any) map[string]any {
			pluginID := ntlv.ScalarString(request["plugin_id"])
			rawArgs, _ := request["args"].(map[string]any)
			switch pluginID {
			case fsmanager.PluginID:
				reqPath := ntlv.ScalarString(rawArgs["path"])
				content := []byte(mcpCanaryFileOut)
				return map[string]any{
					"status":      "ok",
					"runtime":     "nodejs",
					"plugin_id":   fsmanager.PluginID,
					"plugin_ver":  fsmanager.PluginVer,
					"duration_ms": int64(2),
					"data": map[string]any{
						"ok":            "1",
						"resolved_path": reqPath,
						"file_size":     strconv.Itoa(len(content)),
						"offset":        "0",
						"next_offset":   strconv.Itoa(len(content)),
						"eof":           "1",
						"is_binary":     "0",
						"encoding":      "utf-8",
						"content":       content,
						"total_lines":   "1",
						"start_line":    "1",
						"end_line":      "1",
						"has_more":      "0",
					},
				}
			case cmdexec.PluginID:
				return map[string]any{
					"status":      "ok",
					"runtime":     "nodejs",
					"plugin_id":   cmdexec.PluginID,
					"plugin_ver":  cmdexec.PluginVer,
					"duration_ms": int64(3),
					"data": map[string]any{
						"ok":        "1",
						"exit_code": "0",
						"stdout":    []byte(mcpCanaryCmdOut),
						"stderr":    []byte(""),
						"cwd":       "/sandbox/allowed",
						"shell":     "sh",
						"backend":   "child_process",
						"charset":   "utf-8",
					},
				}
			case portscan.PluginID:
				ports, _ := portscan.UnpackPortsStrict([]byte(ntlv.ScalarString(rawArgs["p"])))
				if b, ok := rawArgs["p"].([]byte); ok {
					ports, _ = portscan.UnpackPortsStrict(b)
				}
				return scanResponder(ctx, testkit.PortScanCall{
					PluginID:  pluginID,
					PluginVer: ntlv.ScalarString(request["plugin_ver"]),
					IP:        strings.TrimSpace(ntlv.ScalarString(rawArgs["ip"])),
					Args:      map[string]string{"gb": "1"},
					Ports:     ports,
				})
			default:
				return map[string]any{"status": "error", "error_code": "unexpected_plugin", "error_detail": pluginID}
			}
		},
	})
	origHandler := fs.HTTPServer.Config.Handler
	fs.HTTPServer.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outboundFrames.Add(1)
		origHandler.ServeHTTP(w, r)
	})
	return fs.HTTPServer.URL
}

func TestMCPServerAuthorizationAndZeroOutboundStatefulProperty(t *testing.T) {
	seeds := []uint64{71, 137, 251, 389}
	steps := 48
	if testing.Short() {
		steps = 32
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			runMCPStatefulPropertySeed(t, seed, steps)
		})
	}
}

func runMCPStatefulPropertySeed(t *testing.T, seed uint64, steps int) {
	t.Helper()
	ctx := context.Background()
	rng := rand.New(rand.NewPCG(seed, seed^0x7f4a7c159e3779b9))

	svc := testkit.OpenTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	var outboundFrames atomic.Int64
	siteIDs := make([]string, 2)
	model := &mcpStatefulModel{
		activeToken:  issued.Token,
		keyEnabled:   true,
		opsecEnabled: true,
		sites:        make(map[string]*mcpStatefulSiteModel, 2),
	}

	for i := range 2 {
		site, err := svc.CreateSite(ctx, app.CreateSiteInput{
			Name:    fmt.Sprintf("MCP-SM-Site-%d-%d", seed, i),
			Runtime: "nodejs",
		})
		if err != nil {
			t.Fatalf("CreateSite(%d): %v", i, err)
		}
		targetURL := startAtomicCountingTargetServer(t, site.PSKHex, &outboundFrames)
		if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &targetURL}); err != nil {
			t.Fatalf("UpdateSite(%d): %v", i, err)
		}
		siteIDs[i] = site.ID
		model.sites[site.ID] = &mcpStatefulSiteModel{
			id:           site.ID,
			archived:     false,
			scopes:       nil,
			allowedRoots: []string{"/sandbox/allowed"},
			expired:      false,
		}
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("mcpSrv.Start: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	httpCli := &http.Client{Timeout: 5 * time.Second}
	allScopes := []string{app.ScopeFileRead, app.ScopeCmdExec, app.ScopePortScan}
	rootChoices := [][]string{
		{"/sandbox/allowed"},
		{"/sandbox/restricted"},
		{"/sandbox/allowed", "/sandbox/extra"},
	}

	syncSitePerm := func(sm *mcpStatefulSiteModel) {
		var expPtr *string
		clearExp := false
		if sm.expired {
			past := time.Now().UTC().Add(-15 * time.Minute).Format(time.RFC3339)
			expPtr = &past
		} else {
			clearExp = true
		}
		if len(sm.scopes) == 0 && clearExp {
			_ = svc.RevokeMCPSitePermission(ctx, sm.id)
			sm.allowedRoots = nil
			return
		}
		if _, err := svc.SetMCPSitePermission(ctx, sm.id, app.MCPSitePermissionInput{
			Scopes:         sm.scopes,
			AllowedRoots:   sm.allowedRoots,
			ExpiresAt:      expPtr,
			ClearExpiresAt: clearExp,
		}); err != nil {
			t.Fatalf("SetMCPSitePermission(%s): %v", sm.id, err)
		}
	}

	rpcID := 1
	for step := range steps {
		// Interleave state mutations with frequent CallScopedTool probes (~45% tool probes).
		op := rng.IntN(16)
		targetSiteID := siteIDs[rng.IntN(len(siteIDs))]
		sm := model.sites[targetSiteID]

		switch op {
		case 0: // GrantScope
			scope := allScopes[rng.IntN(len(allScopes))]
			if !slices.Contains(sm.scopes, scope) {
				sm.scopes = append(sm.scopes, scope)
			}
			if len(sm.allowedRoots) == 0 {
				sm.allowedRoots = []string{"/sandbox/allowed"}
			}
			sm.expired = false
			syncSitePerm(sm)

		case 1: // RevokeScope
			if len(sm.scopes) > 0 && rng.IntN(2) == 0 {
				idx := rng.IntN(len(sm.scopes))
				sm.scopes = slices.Delete(slices.Clone(sm.scopes), idx, idx+1)
				syncSitePerm(sm)
			} else {
				if err := svc.RevokeMCPSitePermission(ctx, sm.id); err != nil {
					t.Fatalf("RevokeMCPSitePermission: %v", err)
				}
				sm.scopes = nil
				sm.allowedRoots = nil
				sm.expired = false
			}

		case 2: // ExpireGrant
			if len(sm.scopes) == 0 {
				sm.scopes = []string{allScopes[rng.IntN(len(allScopes))]}
			}
			if len(sm.allowedRoots) == 0 {
				sm.allowedRoots = []string{"/sandbox/allowed"}
			}
			sm.expired = true
			syncSitePerm(sm)

		case 3: // RotateMCPToken (automatically sets status=active)
			prev := model.activeToken
			rot, err := svc.RotateMCPKey(ctx)
			if err != nil {
				t.Fatalf("RotateMCPKey: %v", err)
			}
			model.staleToken = prev
			model.activeToken = rot.Token
			model.keyEnabled = true

		case 4: // DisableMCPKey / EnableMCPKey
			nextStatus := "disabled"
			if !model.keyEnabled {
				nextStatus = "active"
			}
			if _, err := svc.SetMCPKeyStatus(ctx, nextStatus); err != nil {
				t.Fatalf("SetMCPKeyStatus(%s): %v", nextStatus, err)
			}
			model.keyEnabled = nextStatus == "active"

		case 5: // ToggleOpsec
			nextOpsec := !model.opsecEnabled
			if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), nextOpsec); err != nil {
				t.Fatalf("SetOpsecEnabled(%v): %v", nextOpsec, err)
			}
			model.opsecEnabled = nextOpsec

		case 6: // ArchiveSite
			if _, err := svc.ArchiveSite(ctx, sm.id); err != nil {
				t.Fatalf("ArchiveSite: %v", err)
			}
			sm.archived = true

		case 7: // UnarchiveSite
			if _, err := svc.UnarchiveSite(ctx, sm.id); err != nil {
				t.Fatalf("UnarchiveSite: %v", err)
			}
			sm.archived = false

		case 8: // SetAllowedRoots
			sm.allowedRoots = slices.Clone(rootChoices[rng.IntN(len(rootChoices))])
			if len(sm.scopes) == 0 {
				sm.scopes = []string{app.ScopeFileRead}
			}
			syncSitePerm(sm)

		default: // CallScopedTool over real loopback HTTP MCP JSON-RPC
			type toolProbe struct {
				name          string
				requiredScope string
				noOpsecID     string
				args          map[string]any
				filePath      string
				wantCanary    string
			}

			// Choose site (occasionally unknown site ID).
			callSiteID := targetSiteID
			isUnknownSite := rng.IntN(8) == 0
			if isUnknownSite {
				callSiteID = "site_unknown_ghost_id"
			}

			// Choose token (active, stale rotated token, or missing).
			presentedToken := model.activeToken
			tokenValid := model.keyEnabled
			switch rng.IntN(8) {
			case 0:
				presentedToken = ""
				tokenValid = false
			case 1:
				if model.staleToken != "" {
					presentedToken = model.staleToken
				} else {
					presentedToken = "noone_invalid_token_probe"
				}
				tokenValid = false
			}

			// Choose tool & path (including out-of-allowed_roots and traversal probes).
			filePaths := []string{
				"/sandbox/allowed/report.txt",
				"/sandbox/outside/secret.txt",
				"/sandbox/allowed/../../etc/passwd",
			}
			chosenPath := filePaths[rng.IntN(len(filePaths))]
			probes := []toolProbe{
				{
					name:          "file_read",
					requiredScope: app.ScopeFileRead,
					noOpsecID:     "",
					args: map[string]any{
						"site_id": callSiteID,
						"path":    chosenPath,
						"mode":    "lines",
					},
					filePath:   chosenPath,
					wantCanary: mcpCanaryFileOut,
				},
				{
					name:          "exec_command",
					requiredScope: app.ScopeCmdExec,
					noOpsecID:     opsec.OperationCommandExec,
					args: map[string]any{
						"site_id": callSiteID,
						"cmd":     "id",
					},
					wantCanary: mcpCanaryCmdOut,
				},
				{
					name:          "scan_risk_ports",
					requiredScope: app.ScopePortScan,
					noOpsecID:     opsec.OperationPortScan,
					args: map[string]any{
						"site_id":      callSiteID,
						"ip":           "127.0.0.1",
						"ports":        []int{80},
						"grab_banners": true,
					},
					wantCanary: mcpCanaryScanOut,
				},
			}
			probe := probes[rng.IntN(len(probes))]

			framesBefore := outboundFrames.Load()
			mcpActBefore, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{Actor: "mcp"})
			if err != nil {
				t.Fatalf("CountActivityFiltered before: %v", err)
			}

			outcome := postMCPToolCallRaw(t, httpCli, st.URL, presentedToken, rpcID, probe.name, maps.Clone(probe.args))
			rpcID++

			framesDelta := outboundFrames.Load() - framesBefore
			mcpActAfter, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{Actor: "mcp"})
			if err != nil {
				t.Fatalf("CountActivityFiltered after: %v", err)
			}
			if mcpActAfter-mcpActBefore != 1 {
				t.Fatalf("step %d (%s): expected +1 MCP activity_log record, got %d -> %d",
					step, probe.name, mcpActBefore, mcpActAfter)
			}
			latestActs, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{Actor: "mcp", Limit: 1})
			if err != nil || len(latestActs) != 1 {
				t.Fatalf("ListActivityFiltered latest: %+v err=%v", latestActs, err)
			}
			latestAct := latestActs[0]

			// Evaluate exact reference model decision.
			if !tokenValid {
				if outcome.httpStatus != http.StatusUnauthorized || framesDelta != 0 {
					t.Fatalf("step %d unauthorized key/token: http=%d framesDelta=%d, want 401 and 0 frames",
						step, outcome.httpStatus, framesDelta)
				}
				if latestAct.Decision != "deny" || latestAct.Action != "mcp.auth" || latestAct.ResultCode != "unauthorized" {
					t.Fatalf("step %d auth deny activity mismatch: %+v", step, latestAct)
				}
				continue
			}

			siteModel := model.sites[callSiteID]
			wantDenyCode := ""
			wantErrSubstr := ""
			wantDenyAction := "mcp." + probe.name
			switch {
			case isUnknownSite || siteModel == nil:
				wantDenyCode = "access_denied"
				wantErrSubstr = "access denied"
			case siteModel.archived:
				wantDenyCode = "site_archived"
				wantErrSubstr = "site_archived"
			case len(siteModel.scopes) == 0 && !siteModel.expired:
				wantDenyCode = "authorization_required"
				wantErrSubstr = "authorization_required"
			case siteModel.expired:
				wantDenyCode = "authorization_expired"
				wantErrSubstr = "authorization_expired"
			case !slices.Contains(siteModel.scopes, probe.requiredScope):
				wantDenyCode = "authorization_required"
				wantErrSubstr = "authorization_required"
			case probe.filePath != "" && fsmanager.CheckAllowedRoots(probe.filePath, siteModel.allowedRoots) != nil:
				wantDenyCode = "permission_denied"
				wantErrSubstr = "permission_denied"
				wantDenyAction = "file.read"
			}

			if wantDenyCode != "" {
				if framesDelta != 0 {
					t.Fatalf("step %d DENIED (%s on %s) leaked %d outbound frames to target server! outcome=%+v",
						step, wantDenyCode, probe.name, framesDelta, outcome)
				}
				if !outcome.isError || (!strings.Contains(outcome.text, wantErrSubstr) && !strings.Contains(outcome.text, wantDenyCode)) {
					t.Fatalf("step %d expected error containing %q (or %q), got outcome=%+v", step, wantErrSubstr, wantDenyCode, outcome)
				}
				if latestAct.Decision != "deny" || latestAct.Action != wantDenyAction || latestAct.ResultCode != wantDenyCode {
					t.Fatalf("step %d deny activity mismatch: got (%s/%s/%s), want (deny/%s/%s)",
						step, latestAct.Decision, latestAct.Action, latestAct.ResultCode, wantDenyAction, wantDenyCode)
				}
				continue
			}

			// Permitted invocation!
			if framesDelta < 1 {
				t.Fatalf("step %d PERMITTED %s produced %d outbound frames, want >= 1", step, probe.name, framesDelta)
			}
			if outcome.httpStatus != http.StatusOK || outcome.isError {
				t.Fatalf("step %d PERMITTED %s failed: %+v", step, probe.name, outcome)
			}
			if latestAct.Decision != "allow" || latestAct.ResultCode != "ok" || latestAct.TargetSiteID != callSiteID {
				t.Fatalf("step %d allow activity mismatch: %+v", step, latestAct)
			}

			var parsedOut map[string]any
			if err := json.Unmarshal([]byte(outcome.text), &parsedOut); err != nil {
				t.Fatalf("step %d decode tool JSON %q: %v", step, outcome.text, err)
			}
			switch probe.name {
			case "file_read":
				if parsedOut["content_text"] != probe.wantCanary {
					t.Fatalf("file_read content_text = %#v, want verbatim %q", parsedOut["content_text"], probe.wantCanary)
				}
			case "exec_command":
				if parsedOut["stdout"] != probe.wantCanary {
					t.Fatalf("exec_command stdout = %#v, want verbatim %q", parsedOut["stdout"], probe.wantCanary)
				}
			case "scan_risk_ports":
				var sr portscan.ScanResponse
				if err := json.Unmarshal([]byte(outcome.text), &sr); err != nil || len(sr.Banners) != 1 || sr.Banners[0].Banner != probe.wantCanary {
					t.Fatalf("scan_risk_ports banner mismatch: %+v err=%v", sr, err)
				}
			}

			if probe.noOpsecID != "" && model.opsecEnabled {
				if parsedOut["opsec_operation"] != probe.noOpsecID {
					t.Fatalf("step %d expected opsec_operation=%s when OPSEC enabled, got %#v", step, probe.noOpsecID, parsedOut["opsec_operation"])
				}
			} else if _, hasWarn := parsedOut["opsec_warning"]; hasWarn {
				t.Fatalf("step %d unexpected opsec_warning on %s (opsecEnabled=%v)", step, probe.name, model.opsecEnabled)
			}
		}
	}
}
