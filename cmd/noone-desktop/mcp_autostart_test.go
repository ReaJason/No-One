package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"noone/internal/store"
)

func reserveFreeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen free port: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close temp listener: %v", err)
	}
	return addr
}

type mcpStatusResp struct {
	Running         bool                     `json:"running"`
	Address         string                   `json:"address"`
	URL             string                   `json:"url"`
	ConfiguredAddr  string                   `json:"configured_addr"`
	NetworkSettings store.MCPNetworkSettings `json:"network_settings"`
}

type workspaceResp struct {
	MCPStatus mcpStatusResp `json:"mcp_status"`
}

func waitForMCPStatus(t *testing.T, apiBase string) mcpStatusResp {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(15 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Get(apiBase + "/api/workspace")
		if err != nil {
			lastErr = err
			time.Sleep(100 * time.Millisecond)
			continue
		}
		var ws workspaceResp
		decErr := json.NewDecoder(resp.Body).Decode(&ws)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK && decErr == nil {
			return ws.MCPStatus
		}
		lastErr = fmt.Errorf("status=%d decodeErr=%w", resp.StatusCode, decErr)
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s/api/workspace: %v", apiBase, lastErr)
	return mcpStatusResp{}
}

func acquireDevSessionToken(t *testing.T, apiBase string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, apiBase+"/api/dev/session", http.NoBody)
	if err != nil {
		t.Fatalf("NewRequest dev session: %v", err)
	}
	req.Header.Set("X-NoOne-Dev-Entry", "1")
	req.Header.Set("Origin", "http://127.0.0.1:5173")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("POST /api/dev/session: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/dev/session status = %d", resp.StatusCode)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Token == "" {
		t.Fatalf("decode dev session token: %v (%+v)", err, out)
	}
	return out.Token
}

func updateMCPSettingsHTTP(t *testing.T, apiBase, token string, cfg store.MCPNetworkSettings) {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal MCPNetworkSettings: %v", err)
	}
	req, err := http.NewRequest(http.MethodPut, apiBase+"/api/mcp/settings", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("NewRequest PUT /api/mcp/settings: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-NoOne-Token", token)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("PUT /api/mcp/settings: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/mcp/settings status = %d", resp.StatusCode)
	}
}

func TestMCPAutoStartBehavior(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping subprocess build test in -short mode")
	}
	binName := "noone-desktop-test"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(t.TempDir(), binName)
	buildCmd := exec.Command("go", "build", "-tags", "nogui", "-o", binPath, ".")
	buildCmd.Env = append(buildCmd.Environ(), "CGO_ENABLED=0")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build noone-desktop: %v\n%s", err, string(out))
	}

	startInstanceWithWorkspace := func(t *testing.T, wsDir string, extraArgs ...string) (string, func()) {
		t.Helper()
		httpAddr := reserveFreeAddr(t)
		args := []string{
			"-headless",
			"-workspace", wsDir,
			"-http-addr", httpAddr,
		}
		args = append(args, extraArgs...)

		ctx, cancel := context.WithCancel(context.Background())
		cmd := exec.CommandContext(ctx, binPath, args...)
		if err := cmd.Start(); err != nil {
			cancel()
			t.Fatalf("start noone-desktop: %v", err)
		}
		var stopped bool
		cleanup := func() {
			if stopped {
				return
			}
			stopped = true
			cancel()
			_ = cmd.Wait()
		}
		t.Cleanup(cleanup)
		return "http://" + httpAddr, cleanup
	}

	startInstance := func(t *testing.T, extraArgs ...string) (string, func()) {
		t.Helper()
		return startInstanceWithWorkspace(t, t.TempDir(), extraArgs...)
	}

	t.Run("starts MCP by default without -mcp-auto-start flag", func(t *testing.T) {
		mcpAddr := reserveFreeAddr(t)
		apiBase, _ := startInstance(t, "-mcp-addr", mcpAddr)

		st := waitForMCPStatus(t, apiBase)
		if !st.Running {
			t.Fatalf("expected MCP server running by default, got %+v", st)
		}
		if st.Address != mcpAddr {
			t.Fatalf("expected MCP address %q, got %q", mcpAddr, st.Address)
		}
		wantURL := "http://" + mcpAddr + "/mcp"
		if st.URL != wantURL {
			t.Fatalf("expected MCP URL %q, got %q", wantURL, st.URL)
		}

		resp, err := http.Post(wantURL, "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("MCP endpoint %s unreachable: %v", wantURL, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 from unauthenticated MCP endpoint, got %d", resp.StatusCode)
		}
	})

	t.Run("can opt out with -mcp-auto-start=false", func(t *testing.T) {
		mcpAddr := reserveFreeAddr(t)
		apiBase, _ := startInstance(t, "-mcp-addr", mcpAddr, "-mcp-auto-start=false")

		st := waitForMCPStatus(t, apiBase)
		if st.Running {
			t.Fatalf("expected MCP server stopped with -mcp-auto-start=false, got %+v", st)
		}
		if st.ConfiguredAddr != mcpAddr {
			t.Fatalf("expected configured_addr %q, got %q", mcpAddr, st.ConfiguredAddr)
		}
	})

	t.Run("degrades gracefully when default MCP port is occupied", func(t *testing.T) {
		occupied, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("occupy port: %v", err)
		}
		defer func() { _ = occupied.Close() }()

		occupiedAddr := occupied.Addr().String()
		apiBase, _ := startInstance(t, "-mcp-addr", occupiedAddr)

		st := waitForMCPStatus(t, apiBase)
		if st.Running {
			t.Fatalf("expected MCP server stopped when port is occupied, got %+v", st)
		}
		if st.ConfiguredAddr != occupiedAddr {
			t.Fatalf("expected configured_addr %q, got %q", occupiedAddr, st.ConfiguredAddr)
		}
	})

	t.Run("persisted MCPNetworkSettings survive restart and explicit CLI flags override them", func(t *testing.T) {
		wsDir := t.TempDir()
		persistedAddr := reserveFreeAddr(t)

		// Boot 1: persist custom listen_addr and auto_start=false via PUT /api/mcp/settings
		apiBase1, stop1 := startInstanceWithWorkspace(t, wsDir, "-mcp-auto-start=false", "-dev-url", "http://127.0.0.1:5173")
		_ = waitForMCPStatus(t, apiBase1)
		tok1 := acquireDevSessionToken(t, apiBase1)
		updateMCPSettingsHTTP(t, apiBase1, tok1, store.MCPNetworkSettings{
			ListenAddr:          persistedAddr,
			AutoStart:           false,
			AllowContainerHosts: true,
			AllowedHosts:        []string{"bridge.local"},
			AllowedOrigins:      []string{"http://bridge.local:3000"},
		})
		stop1()

		// Boot 2: omit -mcp-addr and -mcp-auto-start -> must load persisted listen_addr and remain stopped (auto_start=false)
		apiBase2, stop2 := startInstanceWithWorkspace(t, wsDir, "-dev-url", "http://127.0.0.1:5173")
		st2 := waitForMCPStatus(t, apiBase2)
		if st2.Running {
			t.Fatalf("expected MCP stopped from persisted auto_start=false, got %+v", st2)
		}
		if st2.ConfiguredAddr != persistedAddr {
			t.Fatalf("ConfiguredAddr = %q, want persisted %q", st2.ConfiguredAddr, persistedAddr)
		}
		if !st2.NetworkSettings.AllowContainerHosts || st2.NetworkSettings.AutoStart {
			t.Fatalf("unexpected persisted NetworkSettings: %+v", st2.NetworkSettings)
		}

		// Update persisted auto_start=true while keeping persistedAddr
		tok2 := acquireDevSessionToken(t, apiBase2)
		updateMCPSettingsHTTP(t, apiBase2, tok2, store.MCPNetworkSettings{
			ListenAddr:          persistedAddr,
			AutoStart:           true,
			AllowContainerHosts: true,
		})
		stop2()

		// Boot 3: omit CLI flags -> must auto-start on persistedAddr!
		apiBase3, stop3 := startInstanceWithWorkspace(t, wsDir)
		st3 := waitForMCPStatus(t, apiBase3)
		if !st3.Running || st3.Address != persistedAddr {
			t.Fatalf("expected MCP auto-started on persisted %q, got %+v", persistedAddr, st3)
		}
		stop3()

		// Boot 4: explicit CLI flags -mcp-addr and -mcp-auto-start=false override persisted auto_start=true and persistedAddr!
		overrideAddr := reserveFreeAddr(t)
		apiBase4, stop4 := startInstanceWithWorkspace(t, wsDir, "-mcp-addr", overrideAddr, "-mcp-auto-start=false")
		st4 := waitForMCPStatus(t, apiBase4)
		if st4.Running {
			t.Fatalf("expected explicit -mcp-auto-start=false to override persisted auto_start=true, got %+v", st4)
		}
		if st4.ConfiguredAddr != overrideAddr {
			t.Fatalf("expected explicit -mcp-addr %q to override persisted %q, got %q", overrideAddr, persistedAddr, st4.ConfiguredAddr)
		}
		stop4()
	})
}
