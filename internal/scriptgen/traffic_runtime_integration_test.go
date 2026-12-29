package scriptgen

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/traffic"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func runtimeTestIdentity(t *testing.T, pskHex string) ([]byte, envelope.DerivedKeys) {
	t.Helper()
	psk, err := hex.DecodeString(pskHex)
	if err != nil {
		t.Fatal(err)
	}
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatal(err)
	}
	return psk, keys
}

func runtimeTestConnection(endpoint string, tp traffic.TrafficProfile) (string, map[string]string, map[string]string) {
	headers := make(map[string]string)
	query := make(map[string]string)
	cookies := make([]string, 0)
	for _, rule := range tp.Request.Match {
		if rule.Op != "exact" {
			continue
		}
		switch rule.Location {
		case "header":
			headers[rule.Name] = rule.Value
		case "query":
			query[rule.Name] = rule.Value
		case "cookie":
			cookies = append(cookies, rule.Name+"="+rule.Value)
		}
	}
	if len(cookies) > 0 {
		headers["Cookie"] = strings.Join(cookies, "; ")
	}
	separator := "?"
	if strings.Contains(endpoint, "?") {
		separator = "&"
	}
	if tp.Request.Carrier.Type == traffic.CarrierQuery {
		endpoint += separator + url.QueryEscape(tp.Request.Carrier.FieldName) + "="
	}
	return endpoint, headers, query
}

func pingRuntime(ctx context.Context, pskHex, endpoint string, tp traffic.TrafficProfile, timeout time.Duration) (string, error) {
	psk, err := hex.DecodeString(pskHex)
	if err != nil {
		return "", err
	}
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		return "", err
	}
	endpoint, headers, query := runtimeTestConnection(endpoint, tp)
	sess, err := session.NewManager().RegisterSite(session.SiteSpec{
		SiteID:            "runtime-test",
		SiteBaseID:        siteBaseID,
		PSK:               psk,
		Endpoint:          endpoint,
		TLSVerify:         true,
		CustomHeaders:     headers,
		CustomQueryParams: query,
		TrafficProfile:    &tp,
		Timeout:           timeout,
	})
	if err != nil {
		return "", err
	}
	caps, err := sess.Capabilities(ctx)
	if err != nil {
		return "", err
	}
	return caps.Runtime.Language + " " + caps.Runtime.Version, nil
}

func roundTripEchoFrame(ctx context.Context, keys envelope.DerivedKeys, endpoint string, tp traffic.TrafficProfile, data []byte) error {
	epID := envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{})
	endpoint, headers, query := runtimeTestConnection(endpoint, tp)
	tr, err := carrier.NewUnaryHTTPCarrier(carrier.EndpointConfig{
		Endpoint:          endpoint,
		TLSVerify:         true,
		CustomHeaders:     headers,
		CustomQueryParams: query,
		TrafficProfile:    &tp,
		Timeout:           20 * time.Second,
		Keys:              keys,
		EndpointID:        epID,
	})
	if err != nil {
		return fmt.Errorf("NewUnaryHTTPCarrier: %w", err)
	}

	now := uint32(time.Now().Unix())
	plain, err := ntlv.EncodeMap(map[string]any{"op": "echo", "data": data})
	if err != nil {
		return err
	}
	var (
		respWire []byte
		lastErr  error
	)
	for _, suite := range []envelope.CipherSuite{envelope.SuiteAES128GCM, envelope.SuiteAES128CTRHMACSHA256} {
		n, nErr := envelope.MakeStatelessNonce(now)
		if nErr != nil {
			return nErr
		}
		tid, tErr := envelope.NewTraceID()
		if tErr != nil {
			return tErr
		}
		reqWire, pErr := envelope.PackFrame(keys, envelope.Header{
			Mode:        envelope.ModeUnaryRPC,
			CipherSuite: suite,
			EndpointID:  epID,
			Nonce:       n,
			TraceID:     tid,
		}, plain)
		if pErr != nil {
			return fmt.Errorf("PackFrame: %w", pErr)
		}
		respWire, lastErr = tr.Exchange(ctx, reqWire)
		if lastErr == nil {
			break
		}
	}
	if lastErr != nil {
		return fmt.Errorf("Exchange: %w", lastErr)
	}
	respHdr, payload, err := envelope.UnpackFrame(keys, respWire, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
	})
	if err != nil {
		return fmt.Errorf("UnpackFrame: %w", err)
	}
	if (respHdr.Flags&envelope.FlagGzip) != 0 && (respHdr.Flags&envelope.FlagBootstrap) == 0 && len(payload) > 0 {
		payload, err = envelope.DecompressGzipLimited(payload, envelope.MaxFramePayloadBytes)
		if err != nil {
			return fmt.Errorf("DecompressGzipLimited: %w", err)
		}
	}
	kv, err := ntlv.DecodeMap(payload)
	if err != nil {
		return err
	}
	status, _ := ntlv.GetString(kv, "status")
	if status != "ok" {
		return fmt.Errorf("echo status = %q, want ok", status)
	}
	got, ok := ntlv.GetBytes(kv, "data")
	if !ok || !bytes.Equal(got, data) {
		return fmt.Errorf("echo payload mismatch: got %d bytes, want %d bytes", len(got), len(data))
	}
	return nil
}

func customHexEnvelopeProfile(t *testing.T) traffic.TrafficProfile {
	t.Helper()
	p := traffic.TrafficProfile{
		ID:   "custom-hex-envelope-v1",
		Name: "Custom Hex Envelope",
		Request: traffic.RequestSpec{
			Method:      http.MethodPost,
			ContentType: "text/plain",
			Headers:     map[string]string{"X-Hex-Mode": "bulk"},
			Match:       []traffic.MatchRule{{Location: "header", Name: "X-Hex-Mode", Op: "exact", Value: "bulk"}},
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: "hex={{payload}}"},
			Encoding:    traffic.EncodingHex,
		},
		Response: traffic.ResponseSpec{
			StatusCode:          http.StatusOK,
			ContentType:         "text/plain",
			Carrier:             traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: "ack={{payload}}"},
			Encoding:            traffic.EncodingHex,
			FallbackStatus:      http.StatusAccepted,
			FallbackContentType: "text/plain; charset=utf-8",
			FallbackBody:        "fallback-hex-ok",
		},
	}
	withHash, err := p.WithHash()
	if err != nil {
		t.Fatal(err)
	}
	return withHash
}

func deterministicPayload(size int) []byte {
	out := make([]byte, size)
	for i := range out {
		out[i] = byte((i*31 + 17) & 0xff)
	}
	return out
}

func TestNodeTrafficProfileRealRuntimeRoundTripAndPassthrough(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed in test environment")
	}

	pskHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	customCookieQuery := traffic.TrafficProfile{
		ID:   "custom-cookie-hex-v1",
		Name: "Custom Cookie Hex Single Anchor",
		Request: traffic.RequestSpec{
			Method:      http.MethodPost,
			ContentType: "text/plain",
			Cookies:     map[string]string{"route": "edge"},
			Match: []traffic.MatchRule{
				{Location: "cookie", Name: "route", Op: "exact", Value: "edge"},
				{Location: "query", Name: "v", Op: "exact", Value: "2"},
			},
			Carrier:  traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: "frame={{payload}}"},
			Encoding: traffic.EncodingHex,
		},
		Response: traffic.ResponseSpec{
			StatusCode:          http.StatusCreated,
			ContentType:         "text/plain; charset=utf-8",
			Headers:             map[string]string{"X-Custom-Resp": "ok"},
			Carrier:             traffic.CarrierSpec{Type: traffic.CarrierCookie, FieldName: "nn_ack"},
			Encoding:            traffic.EncodingBase64URL,
			FallbackStatus:      http.StatusTeapot,
			FallbackContentType: "text/plain",
			FallbackBody:        "custom-node-fallback",
		},
	}
	customCookieQuery, err = customCookieQuery.WithHash()
	if err != nil {
		t.Fatal(err)
	}

	profiles := append(traffic.BuiltinTrafficProfiles(), customCookieQuery)
	modes := []string{"cjs", "esm"}

	for _, mode := range modes {
		for _, tp := range profiles {
			t.Run(mode+"_"+tp.ID, func(t *testing.T) {
				gen, err := GenerateWithTrafficProfile("nodejs", mode, pskHex, &tp)
				if err != nil {
					t.Fatalf("GenerateWithTrafficProfile: %v", err)
				}
				tmpDir := t.TempDir()
				mwPath := filepath.Join(tmpDir, gen.Filename)
				if err := os.WriteFile(mwPath, []byte(gen.Content), 0o600); err != nil {
					t.Fatal(err)
				}

				serverFile := filepath.Join(tmpDir, "server.mjs")
				var importLine string
				if mode == "cjs" {
					importLine = fmt.Sprintf("import { createRequire } from 'node:module'; const require = createRequire(import.meta.url); const mw = require(%q);", mwPath)
				} else {
					importLine = fmt.Sprintf("import mw from %q;", "./"+gen.Filename)
				}
				serverCode := fmt.Sprintf(`import http from 'node:http';
%s
const server = http.createServer((req, res) => {
  if (req.url && req.url.startsWith('/standalone')) {
    mw(req, res);
    return;
  }
  mw(req, res, () => {
    const chunks = [];
    req.on('data', (c) => chunks.push(c));
    req.on('end', () => {
      const body = Buffer.concat(chunks);
      res.writeHead(200, { 'Content-Type': 'text/plain', 'X-Downstream': 'reached', 'X-Body-Len': String(body.length) });
      res.end('downstream:' + req.method + ':' + (body.length <= 256 ? body.toString('utf8') : 'len=' + body.length));
    });
  });
});
server.listen(0, '127.0.0.1', () => {
  const addr = server.address();
  process.stdout.write('READY:' + addr.port + '\n');
});
`, importLine)
				if err := os.WriteFile(serverFile, []byte(serverCode), 0o600); err != nil {
					t.Fatal(err)
				}

				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, nodeBin, serverFile)
				stdout, err := cmd.StdoutPipe()
				if err != nil {
					t.Fatal(err)
				}
				var stderr lockedBuffer
				cmd.Stderr = &stderr
				if err := cmd.Start(); err != nil {
					t.Fatalf("start node server: %v", err)
				}
				defer func() {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}()

				reader := bufio.NewReader(stdout)
				line, err := reader.ReadString('\n')
				if err != nil || !strings.HasPrefix(line, "READY:") {
					t.Fatalf("node server failed to start: line=%q err=%v stderr=%s", line, err, stderr.String())
				}
				port := strings.TrimSpace(strings.TrimPrefix(line, "READY:"))
				endpoint := "http://127.0.0.1:" + port + "/api/entry"

				// 1. Real NNEP Ping round-trip via Go HTTPTransport
				runtimeStr, err := pingRuntime(ctx, pskHex, endpoint, tp, 5*time.Second)
				if err != nil {
					t.Fatalf("Ping(%s/%s) failed: %v (stderr=%s)", mode, tp.ID, err, stderr.String())
				}
				if !strings.Contains(strings.ToLower(runtimeStr), "node") {
					t.Fatalf("unexpected runtime string %q", runtimeStr)
				}

				// 2. Normal business POST (not matching gate) passes through untouched to downstream
				bizBody := `{"biz":"payload","nested":[1,2,3]}`
				bizResp, err := http.Post(endpoint, "application/json", strings.NewReader(bizBody))
				if err != nil {
					t.Fatalf("business POST failed: %v", err)
				}
				gotBiz, _ := io.ReadAll(bizResp.Body)
				_ = bizResp.Body.Close()
				if bizResp.StatusCode != http.StatusOK || bizResp.Header.Get("X-Downstream") != "reached" || string(gotBiz) != "downstream:POST:"+bizBody {
					t.Fatalf("business request not passed through intact: status=%d hdr=%q body=%q", bizResp.StatusCode, bizResp.Header.Get("X-Downstream"), string(gotBiz))
				}

				// 3. Standalone (no next) fallback response on unauthenticated request
				if tp.ID != "nnep-http-raw-v1" {
					fbResp, err := http.Get("http://127.0.0.1:" + port + "/standalone")
					if err != nil {
						t.Fatalf("standalone fallback GET failed: %v", err)
					}
					fbBody, _ := io.ReadAll(fbResp.Body)
					_ = fbResp.Body.Close()
					if fbResp.StatusCode != tp.Response.FallbackStatus || string(fbBody) != tp.Response.FallbackBody {
						t.Fatalf("fallback mismatch: status=%d (want %d) body=%q (want %q)", fbResp.StatusCode, tp.Response.FallbackStatus, string(fbBody), tp.Response.FallbackBody)
					}
				}

				// 4. Request matching gate headers/method/content-type but NOT valid NNEP must replay full body to downstream
				if tp.ID == "nnep-json-api-v1" {
					decoyBody := `{"meta":{"ts":"1","reqId":"2"},"data":"not_valid_nnep_frame"}`
					decoyReq, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(decoyBody))
					decoyReq.Header.Set("Content-Type", "application/json")
					decoyReq.Header.Set("X-Api-Channel", "sync")
					decoyResp, err := http.DefaultClient.Do(decoyReq)
					if err != nil {
						t.Fatalf("decoy POST failed: %v", err)
					}
					gotDecoy, _ := io.ReadAll(decoyResp.Body)
					_ = decoyResp.Body.Close()
					if decoyResp.Header.Get("X-Downstream") != "reached" || string(gotDecoy) != "downstream:POST:"+decoyBody {
						t.Fatalf("gate-matched non-NNEP body was not replayed intact: status=%d hdr=%q body=%q", decoyResp.StatusCode, decoyResp.Header.Get("X-Downstream"), string(gotDecoy))
					}
				}
			})
		}
	}
}

func TestNodeLargeFrameEncodingExpansionAndOverflowStreamReplay(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}

	pskHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	_, keys := runtimeTestIdentity(t, pskHex)

	var jsonPreset traffic.TrafficProfile
	for _, p := range traffic.BuiltinTrafficProfiles() {
		if p.ID == "nnep-json-api-v1" {
			jsonPreset = p
			break
		}
	}
	hexProfile := customHexEnvelopeProfile(t)

	// 1 MiB 上限附近 payload: expands to ~6.0 MiB under base64url and ~9.0 MiB under hex (exceeding raw 5 MiB HTTP body limit).
	largeData := deterministicPayload(envelope.MaxFramePayloadBytes - 4096)

	for _, tp := range []traffic.TrafficProfile{jsonPreset, hexProfile} {
		t.Run(tp.ID, func(t *testing.T) {
			gen, err := GenerateWithTrafficProfile("nodejs", "cjs", pskHex, &tp)
			if err != nil {
				t.Fatal(err)
			}
			tmpDir := t.TempDir()
			mwPath := filepath.Join(tmpDir, gen.Filename)
			if err := os.WriteFile(mwPath, []byte(gen.Content), 0o600); err != nil {
				t.Fatal(err)
			}
			serverCode := fmt.Sprintf(`const http = require('node:http');
const mw = require(%q);
const server = http.createServer((req, res) => {
  mw(req, res, () => {
    let total = 0;
    req.on('data', (c) => { total += c.length; });
    req.on('end', () => {
      res.writeHead(200, { 'Content-Type': 'text/plain', 'X-Downstream': 'reached' });
      res.end('overflow-total=' + total);
    });
  });
});
server.listen(0, '127.0.0.1', () => {
  process.stdout.write('READY:' + server.address().port + '\n');
});
`, mwPath)
			serverPath := filepath.Join(tmpDir, "server.js")
			if err := os.WriteFile(serverPath, []byte(serverCode), 0o600); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, nodeBin, serverPath)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			var stderr lockedBuffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}()

			line, err := bufio.NewReader(stdout).ReadString('\n')
			if err != nil || !strings.HasPrefix(line, "READY:") {
				t.Fatalf("node start failed: %q err=%v stderr=%s", line, err, stderr.String())
			}
			endpoint := "http://127.0.0.1:" + strings.TrimSpace(strings.TrimPrefix(line, "READY:")) + "/"

			if err := roundTripEchoFrame(ctx, keys, endpoint, tp, largeData); err != nil {
				t.Fatalf("1 MiB 上限附近 echo failed for %s: %v (stderr=%s)", tp.ID, err, stderr.String())
			}

			// Verify chunked (no Content-Length) overflow body matching gate is replayed intact to downstream.
			if tp.ID == "nnep-json-api-v1" {
				overflowSize := tp.MaxEncodedRequestBytes() + 64*1024
				pr, pw := io.Pipe()
				go func() {
					chunk := bytes.Repeat([]byte("x"), 64*1024)
					remaining := overflowSize
					for remaining > 0 {
						n := min(remaining, len(chunk))
						if _, werr := pw.Write(chunk[:n]); werr != nil {
							_ = pw.CloseWithError(werr)
							return
						}
						remaining -= n
					}
					_ = pw.Close()
				}()
				req, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, pr)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Api-Channel", "sync")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatalf("chunked overflow POST failed: %v", err)
				}
				body, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				want := fmt.Sprintf("overflow-total=%d", overflowSize)
				if resp.Header.Get("X-Downstream") != "reached" || string(body) != want {
					t.Fatalf("chunked overflow stream not replayed intact: hdr=%q body=%q want=%q", resp.Header.Get("X-Downstream"), string(body), want)
				}
			}
		})
	}
}

func TestPHPTrafficProfileRealRuntime(t *testing.T) {
	phpBin, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php not installed in test environment")
	}

	pskHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	tmpDir := t.TempDir()
	presets := traffic.BuiltinTrafficProfiles()
	for i, tp := range presets {
		gen, err := GenerateWithTrafficProfile("php", "standalone", pskHex, &tp)
		if err != nil {
			t.Fatalf("generate php standalone %s: %v", tp.ID, err)
		}
		scriptPath := filepath.Join(tmpDir, fmt.Sprintf("p%d.php", i))
		if err := os.WriteFile(scriptPath, []byte(gen.Content), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(phpBin, "-l", scriptPath).CombinedOutput(); err != nil {
			t.Fatalf("php -l failed for %s: %v\n%s", tp.ID, err, out)
		}
	}

	// Prepend mode script for zero-intrusion passthrough check
	var jsonPreset traffic.TrafficProfile
	for _, p := range presets {
		if p.ID == "nnep-json-api-v1" {
			jsonPreset = p
			break
		}
	}
	prependGen, err := GenerateWithTrafficProfile("php", "prepend", pskHex, &jsonPreset)
	if err != nil {
		t.Fatal(err)
	}
	prependPath := filepath.Join(tmpDir, "prepend.php")
	if err := os.WriteFile(prependPath, []byte(prependGen.Content), 0o600); err != nil {
		t.Fatal(err)
	}
	appPath := filepath.Join(tmpDir, "app.php")
	if err := os.WriteFile(appPath, []byte("<?php require_once __DIR__ . '/prepend.php'; header('X-Downstream: reached'); echo 'app:' . file_get_contents('php://input');"), 0o600); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, phpBin, "-d", `sys_temp_dir="`+filepath.ToSlash(tmpDir)+`"`, "-d", "enable_post_data_reading=On", "-d", "upload_max_filesize=16M", "-d", "post_max_size=16M", "-S", addr, "-t", tmpDir)
	cmd.Env = append(os.Environ(), "TMPDIR="+tmpDir, "TMP="+tmpDir, "TEMP="+tmpDir)
	var stderr lockedBuffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start php -S: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	// Wait until TCP port accepts connections
	ready := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn, dialErr := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("php -S failed to become ready on %s within 5s (stderr=%s)", addr, stderr.String())
	}

	for i, tp := range presets {
		ep := fmt.Sprintf("http://%s/p%d.php", addr, i)
		rt, err := pingRuntime(ctx, pskHex, ep, tp, 5*time.Second)
		if err != nil {
			t.Fatalf("PHP Ping(%s) failed: %v (stderr=%s)", tp.ID, err, stderr.String())
		}
		if !strings.Contains(strings.ToLower(rt), "php") {
			t.Fatalf("unexpected PHP runtime %q", rt)
		}
	}

	// Verify prepend zero-intrusion passthrough
	bizBody := `{"normal":"business"}`
	resp, err := http.Post("http://"+addr+"/app.php", "application/json", strings.NewReader(bizBody))
	if err != nil {
		t.Fatalf("PHP prepend business POST failed: %v", err)
	}
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.Header.Get("X-Downstream") != "reached" || string(got) != "app:"+bizBody {
		t.Fatalf("PHP prepend passthrough broken: hdr=%q body=%q", resp.Header.Get("X-Downstream"), string(got))
	}
}

func TestScriptBlockEscapingAndPHP53Compatibility(t *testing.T) {
	pskHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tp := traffic.TrafficProfile{
		ID:   "script-tag-edge",
		Name: "Script Tag Edge",
		Request: traffic.RequestSpec{
			Method:      http.MethodPost,
			ContentType: "text/plain",
			Match:       []traffic.MatchRule{{Location: "header", Name: "X-Tag", Op: "exact", Value: "a%>b"}},
			Headers:     map[string]string{"X-Tag": "a%>b"},
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: "start<%={{payload}}=%>end"},
			Encoding:    traffic.EncodingBase64URL,
		},
		Response: traffic.ResponseSpec{
			StatusCode:          http.StatusOK,
			ContentType:         "text/plain",
			Carrier:             traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: "<%{{payload}}%>"},
			Encoding:            traffic.EncodingBase64URL,
			FallbackStatus:      http.StatusNotFound,
			FallbackContentType: "text/plain",
			FallbackBody:        "not found %> <% end",
		},
	}

	// 1. JSP must never emit raw %> inside scriptlet string literals
	jsp, err := GenerateWithTrafficProfile("java", "jsp", pskHex, &tp)
	if err != nil {
		t.Fatalf("generate jsp: %v", err)
	}
	if strings.Count(jsp.Content, "%>") != 3 {
		t.Fatalf("unexpected raw %%> count in generated JSP (%d), script tag may be broken", strings.Count(jsp.Content, "%>"))
	}

	// 2. IIS .ashx must only have the directive closing %>
	ashx, err := GenerateWithTrafficProfile("dotnet", "iis-ashx", pskHex, &tp)
	if err != nil {
		t.Fatalf("generate ashx: %v", err)
	}
	if strings.Count(ashx.Content, "%>") != 1 {
		t.Fatalf("unexpected raw %%> count in generated ashx (%d), directive may be broken", strings.Count(ashx.Content, "%>"))
	}

	// 3. PHP must use PHP 5.3-compatible call_user_func instead of PHP 7+ IIFE
	phpGen, err := GenerateWithTrafficProfile("php", "standalone", pskHex, &tp)
	if err != nil {
		t.Fatalf("generate php: %v", err)
	}
	if strings.Contains(phpGen.Content, "\n(function ()") || strings.Contains(phpGen.Content, "})();") {
		t.Fatal("generated PHP still contains PHP 7+ IIFE syntax")
	}
	if !strings.Contains(phpGen.Content, "call_user_func(function ()") {
		t.Fatal("generated PHP missing PHP 5.3-compatible call_user_func wrapper")
	}
	mp := traffic.TrafficProfile{
		ID:   "multipart-guard-check",
		Name: "Multipart Guard Check",
		Request: traffic.RequestSpec{
			Method:      http.MethodPost,
			ContentType: "multipart/form-data",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierMultipartField, FieldName: "file"},
			Encoding:    traffic.EncodingBase64,
		},
		Response: traffic.ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "application/octet-stream",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierRawBody},
			Encoding:    traffic.EncodingRaw,
		},
	}
	phpMP, err := GenerateWithTrafficProfile("php", "standalone", pskHex, &mp)
	if err != nil {
		t.Fatalf("generate php multipart: %v", err)
	}
	if !strings.Contains(phpMP.Content, "UPLOAD_ERR_OK") {
		t.Fatal("generated PHP multipart missing UPLOAD_ERR_OK guard")
	}
}
