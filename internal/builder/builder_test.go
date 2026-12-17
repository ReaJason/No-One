package builder

import (
	"bytes"
	"context"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/traffic"
)

func TestBuildInjectsIdentityAndNNEP2Frame(t *testing.T) {
	psk := strings.Repeat("01", 32)
	engine := NewGenerator()
	for _, runtime := range []string{"php", "dotnet", "nodejs", "asp", "java"} {
		result, err := engine.Build(BuildRequest{Runtime: runtime, PSKHex: psk})
		if err != nil {
			t.Fatalf("Build(%s): %v", runtime, err)
		}
		if !strings.Contains(result.Content, result.SiteBaseIDHex) {
			t.Errorf("%s omitted SiteBaseID", runtime)
		}
		if !strings.Contains(strings.ToLower(result.Content), psk) {
			t.Errorf("%s omitted raw PSK", runtime)
		}
		if runtime != "java" && !strings.Contains(result.Content, "72") {
			t.Errorf("%s did not update minimum frame size", runtime)
		}
	}
}

func TestBuildUsesExplicitSiteBaseID(t *testing.T) {
	pskHex := strings.Repeat("ab", 32)
	psk, err := hex.DecodeString(pskHex)
	if err != nil {
		t.Fatal(err)
	}
	defaultID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	var id [envelope.SiteBaseIDSize]byte
	for i := range id {
		id[i] = byte(i + 1)
	}
	explicitHex := hex.EncodeToString(id[:])
	defaultHex := hex.EncodeToString(defaultID[:])

	result, err := NewGenerator().Build(BuildRequest{Runtime: "php", PSKHex: pskHex, SiteBaseID: id})
	if err != nil {
		t.Fatal(err)
	}
	if result.SiteBaseIDHex != explicitHex {
		t.Fatalf("SiteBaseID = %q, want %q", result.SiteBaseIDHex, explicitHex)
	}
	if !strings.Contains(strings.ToLower(result.Content), explicitHex) {
		t.Fatalf("generated PHP script does not embed explicit SiteBaseID %q", explicitHex)
	}
	if strings.Contains(strings.ToLower(result.Content), defaultHex) {
		t.Fatalf("generated PHP script unexpectedly embeds default PSK-derived SiteBaseID %q", defaultHex)
	}

	phpBin, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php binary not installed; skipping live explicit SiteBaseID handshake verification")
	}

	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "noone.php")
	if err := os.WriteFile(scriptPath, []byte(result.Content), 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	srvCtx, stopSrv := context.WithCancel(context.Background())
	cmd := exec.CommandContext(srvCtx, phpBin, "-S", addr, "-t", dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		stopSrv()
		t.Fatalf("start php built-in server: %v", err)
	}
	t.Cleanup(func() {
		stopSrv()
		_ = cmd.Wait()
	})

	endpoint := "http://" + addr + "/noone.php"
	readyTransport := &http.Transport{DisableKeepAlives: true}
	defer readyTransport.CloseIdleConnections()
	readyClient := &http.Client{Timeout: 2 * time.Second, Transport: readyTransport}
	readyDeadline := time.Now().Add(30 * time.Second)
	ready := false
	var lastReadyErr error
	for time.Now().Before(readyDeadline) {
		resp, reqErr := readyClient.Get(endpoint)
		if reqErr == nil {
			_ = resp.Body.Close()
			ready = true
			break
		}
		lastReadyErr = reqErr
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("php server did not start on %s (lastErr=%v, stderr=%s)", addr, lastReadyErr, stderr.String())
	}

	// Keys derived from the explicit SiteBaseID must complete a real NNEP/2.0 handshake.
	explicitKeys, err := envelope.DeriveKeys(psk, id)
	if err != nil {
		t.Fatal(err)
	}
	explicitCarrier, err := carrier.NewUnaryHTTPCarrier(carrier.EndpointConfig{
		Endpoint:       endpoint,
		Keys:           explicitKeys,
		TrafficProfile: result.TrafficProfile,
		Timeout:        5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	hsReq, err := handshake.EncodeRequest()
	if err != nil {
		t.Fatal(err)
	}
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	traceID, _ := envelope.NewTraceID()
	epID := envelope.MakeEndpointID(id, [envelope.WorkerSubIDSize]byte{})
	wire, err := envelope.PackFrame(explicitKeys, envelope.Header{
		Mode: envelope.ModeHandshake, EndpointID: epID, Nonce: nonce, TraceID: traceID,
	}, hsReq)
	if err != nil {
		t.Fatal(err)
	}
	respWire, err := explicitCarrier.Exchange(context.Background(), wire)
	if err != nil {
		t.Fatalf("handshake with explicit SiteBaseID failed: %v", err)
	}
	_, respPlain, err := envelope.UnpackFrame(explicitKeys, respWire, envelope.UnpackOptions{
		ExpectResponse: true, NowUnix: uint32(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("unpack explicit SiteBaseID handshake response: %v", err)
	}
	caps, err := handshake.DecodeResponse(respPlain)
	if err != nil || caps.Status != "ok" {
		t.Fatalf("unexpected handshake response: caps=%+v err=%v", caps, err)
	}

	// Keys derived from the default SiteBaseID must be rejected.
	defaultKeys, err := envelope.DeriveKeys(psk, defaultID)
	if err != nil {
		t.Fatal(err)
	}
	defaultCarrier, err := carrier.NewUnaryHTTPCarrier(carrier.EndpointConfig{
		Endpoint:       endpoint,
		Keys:           defaultKeys,
		TrafficProfile: result.TrafficProfile,
		Timeout:        3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defWire, err := envelope.PackFrame(defaultKeys, envelope.Header{
		Mode: envelope.ModeHandshake, EndpointID: envelope.MakeEndpointID(defaultID, [envelope.WorkerSubIDSize]byte{}), Nonce: nonce, TraceID: traceID,
	}, hsReq)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := defaultCarrier.Exchange(context.Background(), defWire); err == nil {
		t.Fatal("expected handshake using default SiteBaseID-derived keys to fail")
	}
}

func TestBuildRejectsInvalidIdentityAndProfile(t *testing.T) {
	engine := NewGenerator()
	for _, req := range []BuildRequest{
		{Runtime: "php", PSKHex: "01"},
		{Runtime: "ruby", PSKHex: strings.Repeat("01", 32)},
		{Runtime: "java", Profile: "filter", PSKHex: strings.Repeat("01", 32)},
	} {
		if _, err := engine.Build(req); err == nil {
			t.Fatalf("Build(%+v) succeeded", req)
		}
	}
}

func TestBuildTrafficProfileAndPruning(t *testing.T) {
	tp := traffic.DefaultTrafficProfile()
	result, err := NewGenerator().Build(BuildRequest{Runtime: "php", Profile: "prepend", PSKHex: strings.Repeat("01", 32), TrafficProfile: &tp})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result.Content, "@mux:") {
		t.Fatal("stateless artifact retains mux sections")
	}
	tp.Request.Match = []traffic.MatchRule{
		{Location: "header", Name: "X-Channel", Op: "exact", Value: "sync"},
		{Location: "query", Name: "version", Op: "exact", Value: "2"},
		{Location: "cookie", Name: "route", Op: "exact", Value: "edge"},
	}
	result, err = NewGenerator().Build(BuildRequest{Runtime: "nodejs", PSKHex: strings.Repeat("01", 32), TrafficProfile: &tp})
	if err != nil {
		t.Fatal(err)
	}
	patch := result.ConnectionPatch
	if patch == nil || patch.SuggestedHeaders["X-Channel"] != "sync" || patch.SuggestedHeaders["Cookie"] != "route=edge" || patch.SuggestedQueryParams["version"] != "2" {
		t.Fatalf("connection patch = %+v", patch)
	}
}
