package main

import (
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
	Running        bool   `json:"running"`
	Address        string `json:"address"`
	URL            string `json:"url"`
	ConfiguredAddr string `json:"configured_addr"`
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

	startInstance := func(t *testing.T, extraArgs ...string) (string, func()) {
		t.Helper()
		httpAddr := reserveFreeAddr(t)
		wsDir := t.TempDir()
		args := []string{
			"-headless",
			"-workspace", wsDir,
			"-http-addr", httpAddr,
		}
		args = append(args, extraArgs...)

		ctx, cancel := context.WithCancel(context.Background()) //nolint:usetesting // subprocess lifecycle is managed by t.Cleanup; t.Context() cancels before t.Cleanup
		cmd := exec.CommandContext(ctx, binPath, args...)
		if err := cmd.Start(); err != nil {
			cancel()
			t.Fatalf("start noone-desktop: %v", err)
		}
		cleanup := func() {
			cancel()
			_ = cmd.Wait()
		}
		t.Cleanup(cleanup)
		return "http://" + httpAddr, cleanup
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
}
