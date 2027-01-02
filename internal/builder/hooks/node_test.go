package hooks

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/net/http2"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/traffic"
)

const nodeTestPSKHex = "4242424242424242424242424242424242424242424242424242424242424242"

func hookBuiltinTrafficProfileForTest(t *testing.T, id string) traffic.TrafficProfile {
	t.Helper()
	for _, profile := range traffic.BuiltinTrafficProfiles() {
		if profile.ID == id {
			return profile
		}
	}
	t.Fatalf("builtin traffic profile %q not found", id)
	return traffic.TrafficProfile{}
}

func nodeESMImportURL(filename string) string {
	slashPath := filepath.ToSlash(filename)
	if !strings.HasPrefix(slashPath, "/") {
		slashPath = "/" + slashPath
	}
	return (&url.URL{Scheme: "file", Path: slashPath}).String()
}

func generateNodeHostWithProfile(t *testing.T, profile string, tp traffic.TrafficProfile) (string, nnep3TestKeys) {
	t.Helper()
	psk, err := hex.DecodeString(nodeTestPSKHex)
	if err != nil {
		t.Fatal(err)
	}
	baseID := nnep3DefaultSiteBaseID(psk)
	generated := GenerateNodeWithTrafficProfile(nodeTestPSKHex, hex.EncodeToString(baseID[:]), profile == "esm", tp)
	t.Logf("generated Node %s middleware bytes=%d", profile, len(generated.Content))
	if len(generated.Content) > 14336 {
		t.Fatalf("generated Node middleware size=%d exceeds 14336", len(generated.Content))
	}
	for _, token := range []string{"X-NNEP-Upgrade", "X-NNEP-Duplex", "application/grpc+nnep", "'chacha20'"} {
		if strings.Contains(generated.Content, token) {
			t.Fatalf("generated Node middleware contains forbidden token %q", token)
		}
	}
	dir := t.TempDir()
	filename := filepath.Join(dir, generated.Filename)
	if err := os.WriteFile(filename, []byte(generated.Content), 0o600); err != nil {
		t.Fatal(err)
	}
	if node, err := exec.LookPath("node"); err == nil {
		if output, err := exec.Command(node, "--check", filename).CombinedOutput(); err != nil {
			t.Fatalf("generated Node middleware syntax: %v\n%s", err, output)
		}
	}
	return filename, nnep3DeriveKeys(psk, baseID)
}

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

func startNodeServer(t *testing.T, source string) (string, *lockedBuffer) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "server.mjs")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	cmd := exec.CommandContext(ctx, node, path)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		cancel()
	})
	reader := bufio.NewReader(stdout)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("Node host startup: line=%q err=%v stderr=%s", line, err, stderr)
		}
		if after, ok := strings.CutPrefix(line, "READY:"); ok {
			return strings.TrimSpace(after), stderr
		}
	}
}

func nodeHTTPExchange(t *testing.T, client *http.Client, endpoint string, wire []byte) (int, []byte) {
	t.Helper()
	return nodeHTTPExchangeHeaders(t, client, endpoint, wire, nil)
}

func nodeHTTPExchangeHeaders(t *testing.T, client *http.Client, endpoint string, wire []byte, headers map[string]string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body
}

func stageNodeCore(t *testing.T, client *http.Client, endpoint string, keys nnep3TestKeys) {
	t.Helper()
	coreBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "runtimes", "connectors", "node", "NoOneConnector.js"))
	if err != nil {
		t.Fatal(err)
	}
	if len(coreBytes) > 32768 {
		t.Fatalf("NoOneConnector.js size = %d exceeds 32768", len(coreBytes))
	}
	stageNodeConnectorBytes(t, client, endpoint, keys, coreBytes, nil)
}

func stageNodeConnectorBytes(t *testing.T, client *http.Client, endpoint string, keys nnep3TestKeys, coreBytes []byte, headers map[string]string) {
	t.Helper()
	digest := sha256.Sum256(coreBytes)
	var transferID [8]byte
	_, _ = rand.Read(transferID[:])
	stage := make([]byte, 56)
	copy(stage[0:5], "NNBS\x05")
	stage[5] = 1
	copy(stage[8:16], transferID[:])
	binary.BigEndian.PutUint16(stage[18:20], 1)
	binary.BigEndian.PutUint32(stage[20:24], uint32(len(coreBytes)))
	copy(stage[24:56], digest[:])
	stage = append(stage, coreBytes...)

	wire, err := nnep3PackStateless(keys, nnep3ModeUnary, nnep3FlagBootstrap, nnep3SuiteAESGCM, stage)
	if err != nil {
		t.Fatal(err)
	}
	status, body := nodeHTTPExchangeHeaders(t, client, endpoint, wire, headers)
	if status != http.StatusOK {
		t.Fatalf("stage core HTTP status=%d", status)
	}
	_, _, _, ackPlain, err := nnep3UnpackStatelessResp(keys, body)
	if err != nil || string(ackPlain) != "NNBS\x05\x01\x00\x00" {
		t.Fatalf("stage core ack=%x err=%v", ackPlain, err)
	}
}

func stageNodeMux(t *testing.T, client *http.Client, endpoint string, keys nnep3TestKeys) {
	t.Helper()
	muxBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "runtimes", "connectors", "node", "mux", "node_mux_ext.js"))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(muxBytes)
	plain, err := ntlv.EncodeMap(map[string]any{
		"op":          "transport_stage",
		"mux_payload": muxBytes,
		"mux_sha256":  digest[:],
	})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := nnep3PackStateless(keys, nnep3ModeUnary, 0, nnep3SuiteAESGCM, plain)
	if err != nil {
		t.Fatal(err)
	}
	status, body := nodeHTTPExchange(t, client, endpoint, wire)
	if status != http.StatusOK {
		t.Fatalf("stage mux HTTP status=%d", status)
	}
	_, _, _, respPlain, err := nnep3UnpackStatelessResp(keys, body)
	if err != nil {
		t.Fatalf("stage mux unpack: %v", err)
	}
	m, err := ntlv.DecodeMap(respPlain)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := ntlv.GetString(m, "status"); s != "ok" {
		t.Fatalf("stage mux status=%q map=%v", s, m)
	}
}

func TestNodeGeneratedHostBuiltinProfileBudget(t *testing.T) {
	for _, profile := range traffic.BuiltinTrafficProfiles() {
		for _, moduleType := range []string{"cjs", "esm"} {
			generateNodeHostWithProfile(t, moduleType, profile)
		}
	}
}

func TestNodeMiddlewareAddsNoCustomServerProperties(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	scriptPath := filepath.Join(t.TempDir(), "check_server_properties.js")
	script := `const http = require('node:http');
const middleware = require(process.argv[2]);
const server = http.createServer(() => {});
server.on('upgrade', () => {});
const before = new Set(Object.getOwnPropertyNames(server));
middleware.install(server);
const added = Object.getOwnPropertyNames(server).filter((key) => !before.has(key));
if (added.length) throw new Error('custom server properties: ' + added.join(','));
if (Object.prototype.hasOwnProperty.call(server, '__nnGuard')) throw new Error('__nnGuard property was installed');
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, profile := range []traffic.TrafficProfile{traffic.DefaultTrafficProfile(), hookBuiltinTrafficProfileForTest(t, "nnep-ws-channel-v1")} {
		filename, _ := generateNodeHostWithProfile(t, "cjs", profile)
		output, commandErr := exec.Command(node, scriptPath, filename).CombinedOutput()
		if commandErr != nil {
			t.Fatalf("%s server property check failed: %v\n%s", profile.ID, commandErr, output)
		}
	}
}

func TestNodeMiddlewaresWithDistinctProfilesCoexist(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	wsProfile := hookBuiltinTrafficProfileForTest(t, "nnep-ws-channel-v1")
	defaultProfile := traffic.DefaultTrafficProfile()
	wsFile, keys := generateNodeHostWithProfile(t, "cjs", wsProfile)
	defaultFile, _ := generateNodeHostWithProfile(t, "cjs", defaultProfile)
	endpoint, stderr := startNodeServer(t, fmt.Sprintf(`
import http from 'node:http';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const wsMiddleware = require(%q);
const defaultMiddleware = require(%q);
const server = http.createServer((req, res) => { res.writeHead(404); res.end('miss'); });
server.on('upgrade', (req, socket) => {
  socket.end('HTTP/1.1 204 No Content\r\nConnection: close\r\nContent-Length: 0\r\n\r\n');
});
defaultMiddleware.install(server);
wsMiddleware.install(server);
server.listen(0, '127.0.0.1', () => console.log('READY:http://127.0.0.1:' + server.address().port + '/'));
`, wsFile, defaultFile))

	if status := nodeUpgradeStatus(t, endpoint, map[string]string{"X-WS-Channel": "live", "X-NNEP-Upgrade": "pending"}); status != http.StatusForbidden {
		t.Fatalf("matching pre-stage upgrade status=%d want 403 stderr=%s", status, stderr)
	}
	if status := nodeUpgradeStatus(t, endpoint, map[string]string{"X-WS-Channel": "other", "X-NNEP-Upgrade": "pending"}); status != http.StatusNoContent {
		t.Fatalf("non-matching profile upgrade status=%d want 204 stderr=%s", status, stderr)
	}
	if status := nodeUpgradeStatus(t, endpoint, map[string]string{"X-WS-Channel": "live"}); status != http.StatusNoContent {
		t.Fatalf("ordinary upgrade status=%d want 204 stderr=%s", status, stderr)
	}

	connectorBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "runtimes", "connectors", "node", "NoOneConnector.js"))
	if err != nil {
		t.Fatal(err)
	}
	connectorFor := func(tag string) []byte {
		replaced := bytes.Replace(connectorBytes, []byte("pong: '1'"), []byte("pong: '"+tag+"'"), 1)
		if bytes.Equal(replaced, connectorBytes) {
			t.Fatalf("connector pong marker not found for %s", tag)
		}
		return replaced
	}
	client := &http.Client{Timeout: 8 * time.Second}
	stageNodeConnectorBytes(t, client, endpoint, keys, connectorFor("B"), nil)
	stageNodeConnectorBytes(t, client, endpoint, keys, connectorFor("A"), map[string]string{"X-WS-Channel": "live"})

	ping := func(headers map[string]string) string {
		t.Helper()
		plain, encodeErr := ntlv.EncodeMap(map[string]any{"op": "ping"})
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}
		wire, packErr := nnep3PackStateless(keys, nnep3ModeUnary, 0, nnep3SuiteAESGCM, plain)
		if packErr != nil {
			t.Fatal(packErr)
		}
		status, body := nodeHTTPExchangeHeaders(t, client, endpoint, wire, headers)
		if status != http.StatusOK {
			t.Fatalf("ping status=%d headers=%v stderr=%s", status, headers, stderr)
		}
		_, _, _, responsePlain, unpackErr := nnep3UnpackStatelessResp(keys, body)
		if unpackErr != nil {
			t.Fatal(unpackErr)
		}
		values, decodeErr := ntlv.DecodeMap(responsePlain)
		if decodeErr != nil {
			t.Fatal(decodeErr)
		}
		pong, _ := ntlv.GetString(values, "pong")
		return pong
	}
	if pong := ping(nil); pong != "B" {
		t.Fatalf("default middleware pong=%q want B", pong)
	}
	if pong := ping(map[string]string{"X-WS-Channel": "live"}); pong != "A" {
		t.Fatalf("websocket middleware pong=%q want A", pong)
	}
	if pong := ping(nil); pong != "B" {
		t.Fatalf("default middleware pong after websocket call=%q want B", pong)
	}
}

func TestNodeDigestAwareHotReplacementTearsDownPreviousConnector(t *testing.T) {
	filename, keys := generateNodeHostWithProfile(t, "cjs", traffic.DefaultTrafficProfile())
	generatedBytes, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	instrumented := append(generatedBytes, []byte("\nglobalThis.__nnBootID=()=>bootID.toString('hex');\n")...)
	if err := os.WriteFile(filename, instrumented, 0o600); err != nil {
		t.Fatal(err)
	}
	endpoint, stderr := startNodeServer(t, fmt.Sprintf(`
import http from 'node:http';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const middleware = require(%q);
const server = http.createServer((req, res) => {
  if (req.url === '/state') {
    res.writeHead(200, {'Content-Type': 'application/json'});
    res.end(JSON.stringify({boot: globalThis.__nnBootID(), events: globalThis.__events || []}));
    return;
  }
  res.writeHead(404); res.end('miss');
});
middleware.install(server);
server.listen(0, '127.0.0.1', () => console.log('READY:http://127.0.0.1:' + server.address().port + '/'));
`, filename))
	client := &http.Client{Timeout: 8 * time.Second}
	type middlewareState struct {
		Boot   string   `json:"boot"`
		Events []string `json:"events"`
	}
	readState := func() middlewareState {
		t.Helper()
		resp, getErr := client.Get(endpoint + "state")
		if getErr != nil {
			t.Fatalf("state request: %v stderr=%s", getErr, stderr)
		}
		defer resp.Body.Close()
		var state middlewareState
		if decodeErr := json.NewDecoder(resp.Body).Decode(&state); decodeErr != nil {
			t.Fatal(decodeErr)
		}
		return state
	}
	connectorSource := func(tag string) []byte {
		return []byte(fmt.Sprintf(`const tag=%q;
globalThis.__events=globalThis.__events||[];
class NoOneConnector {
constructor(){this.pluginCache={clear(){globalThis.__events.push(tag+':clear');}};}
attachServer(){}
setUpgradeGate(){}
transportUnstage(){globalThis.__events.push(tag+':unstage');}
handleInboundFrameAsync(){return null;}
}
module.exports={ NoOneConnector };
`, tag))
	}
	initial := readState()
	if len(initial.Events) != 0 {
		t.Fatalf("initial teardown events=%v", initial.Events)
	}
	sourceA := connectorSource("A")
	stageNodeConnectorBytes(t, client, endpoint, keys, sourceA, nil)
	afterA := readState()
	if afterA.Boot != initial.Boot || len(afterA.Events) != 0 {
		t.Fatalf("first stage boot=%s/%s events=%v", afterA.Boot, initial.Boot, afterA.Events)
	}
	stageNodeConnectorBytes(t, client, endpoint, keys, sourceA, nil)
	afterSameDigest := readState()
	if afterSameDigest.Boot != initial.Boot || len(afterSameDigest.Events) != 0 {
		t.Fatalf("same-digest stage boot=%s/%s events=%v", afterSameDigest.Boot, initial.Boot, afterSameDigest.Events)
	}
	stageNodeConnectorBytes(t, client, endpoint, keys, connectorSource("B"), nil)
	afterB := readState()
	if afterB.Boot == initial.Boot {
		t.Fatal("connector hot replacement did not rotate bootID")
	}
	if !strings.EqualFold(strings.Join(afterB.Events, ","), "A:unstage,A:clear") {
		t.Fatalf("hot replacement did not tear down previous connector: %v", afterB.Events)
	}
}

func nodeUpgradeStatus(t *testing.T, endpoint string, headers map[string]string) int {
	t.Helper()
	parsed, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", parsed.Host, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	var request strings.Builder
	fmt.Fprintf(&request, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n", parsed.Host)
	for name, value := range headers {
		fmt.Fprintf(&request, "%s: %s\r\n", name, value)
	}
	request.WriteString("\r\n")
	if _, err := conn.Write([]byte(request.String())); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("upgrade response: %v", err)
	}
	fields := strings.Fields(line)
	if len(fields) < 2 {
		t.Fatalf("invalid status line %q", line)
	}
	status, err := strconv.Atoi(fields[1])
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func TestNodeGeneratedHostNoEagerUpgradeAPI(t *testing.T) {
	filename, _ := generateNodeHostWithProfile(t, "cjs", traffic.DefaultTrafficProfile())
	endpoint, stderr := startNodeServer(t, fmt.Sprintf(`
import http from 'node:http';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const noone = require(%q);
const server = http.createServer((req, res) => { res.writeHead(200); res.end('ok:' + server.listenerCount('upgrade')); });
noone.install(server);
server.listen(0, '127.0.0.1', () => console.log('READY:http://127.0.0.1:' + server.address().port + '/'));
`, filename))
	resp, err := http.Get(endpoint)
	if err != nil {
		t.Fatalf("GET: %v stderr=%s", err, stderr)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ok:0" {
		t.Fatalf("body=%q want ok:0 (upgrade listener must not be attached before transport_stage)", body)
	}
}

func TestNodeGeneratedWSProfileFallsBackToHTTPAndAutoUpgrades(t *testing.T) {
	for _, moduleType := range []string{"cjs", "esm"} {
		t.Run(moduleType, func(t *testing.T) {
			profile := hookBuiltinTrafficProfileForTest(t, "nnep-ws-channel-v1")
			filename, _ := generateNodeHostWithProfile(t, moduleType, profile)
			loader := fmt.Sprintf(`const { createRequire } = await import('node:module'); const middleware = createRequire(import.meta.url)(%q);`, filename)
			if moduleType == "esm" {
				loader = fmt.Sprintf(`const middleware = (await import(%q)).default;`, nodeESMImportURL(filename))
			}
			endpoint, stderr := startNodeServer(t, fmt.Sprintf(`
import http from 'node:http';
%s
const server = http.createServer((req, res) => { res.writeHead(200); res.end('ok'); });
middleware.install(server);
server.listen(0, '127.0.0.1', () => console.log('READY:http://127.0.0.1:' + server.address().port + '/'));
`, loader))
			wsEndpoint := "ws" + strings.TrimPrefix(endpoint, "http")

			psk, err := hex.DecodeString(nodeTestPSKHex)
			if err != nil {
				t.Fatal(err)
			}
			baseID := nnep3DefaultSiteBaseID(psk)
			mgr := session.NewManager()
			defer mgr.Close()
			sess, err := mgr.RegisterSite(session.SiteSpec{
				SiteID:         "node-ws-profile",
				SiteBaseID:     baseID,
				PSK:            psk,
				Endpoint:       wsEndpoint,
				TrafficProfile: &profile,
				Timeout:        8 * time.Second,
			})
			if err != nil {
				t.Fatalf("RegisterSite: %v", err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			conn, resp, err := websocket.Dial(ctx, wsEndpoint, &websocket.DialOptions{
				HTTPHeader: http.Header{"X-Nnep-Upgrade": []string{"pending"}, "X-Ws-Channel": []string{"live"}},
			})
			if err == nil {
				_ = conn.Close(websocket.StatusNormalClosure, "")
				t.Fatalf("pre-stage websocket upgrade unexpectedly succeeded; stderr=%s", stderr)
			}
			if resp == nil || resp.StatusCode != http.StatusForbidden {
				t.Fatalf("pre-stage websocket upgrade status=%v err=%v stderr=%s", resp, err, stderr)
			}

			if _, err := sess.Handshake(ctx); err != nil {
				t.Fatalf("Handshake over HTTP fallback: %v stderr=%s", err, stderr)
			}
			mode, err := sess.UpgradeTransport(ctx, handshake.TransportWebSocket)
			if err != nil {
				t.Fatalf("UpgradeTransport(websocket): %v stderr=%s", err, stderr)
			}
			if mode != handshake.TransportWebSocket || sess.ActiveTransport() != handshake.TransportWebSocket {
				t.Fatalf("active transport = %s (mode=%s), want websocket", sess.ActiveTransport(), mode)
			}
			result, err := sess.CallAPI(ctx, "sys.env_probe", nil)
			if err != nil {
				t.Fatalf("CallAPI over websocket: %v stderr=%s", err, stderr)
			}
			if result["runtime"] == nil {
				t.Fatalf("sys.env_probe response missing runtime: %v", result)
			}
			mgr.Close()

			nextMgr := session.NewManager()
			defer nextMgr.Close()
			nextSess, err := nextMgr.RegisterSite(session.SiteSpec{
				SiteID:         "node-ws-profile-staged",
				SiteBaseID:     baseID,
				PSK:            psk,
				Endpoint:       wsEndpoint,
				TrafficProfile: &profile,
				Timeout:        8 * time.Second,
			})
			if err != nil {
				t.Fatalf("RegisterSite after staging: %v", err)
			}
			if _, err := nextSess.Handshake(ctx); err != nil {
				t.Fatalf("Handshake over staged WebSocket: %v stderr=%s", err, stderr)
			}
			if _, err := nextSess.UpgradeTransport(ctx, handshake.TransportWebSocket); err != nil {
				t.Fatalf("UpgradeTransport after staged Handshake: %v stderr=%s", err, stderr)
			}
			result, err = nextSess.CallAPI(ctx, "sys.env_probe", nil)
			if err != nil {
				t.Fatalf("CallAPI over second websocket session: %v stderr=%s", err, stderr)
			}
			if result["runtime"] == nil {
				t.Fatalf("second sys.env_probe response missing runtime: %v", result)
			}
		})
	}
}

func TestNodeGeneratedHostBootstrapAndUnaryAllSuites(t *testing.T) {
	for _, moduleType := range []string{"cjs", "esm"} {
		t.Run(moduleType, func(t *testing.T) {
			filename, keys := generateNodeHostWithProfile(t, moduleType, traffic.DefaultTrafficProfile())
			loader := fmt.Sprintf(`const { createRequire } = await import('node:module'); const noone = createRequire(import.meta.url)(%q);`, filename)
			if moduleType == "esm" {
				loader = fmt.Sprintf(`const noone = (await import(%q)).default;`, nodeESMImportURL(filename))
			}
			endpoint, stderr := startNodeServer(t, fmt.Sprintf(`
import http from 'node:http';
%s
const server = http.createServer((req, res) => {
  const chunks = [];
  req.on('data', (c) => chunks.push(c));
  req.on('end', () => { res.writeHead(200, {'Content-Type':'text/plain'}); res.end('HOST:' + Buffer.concat(chunks).toString('utf8')); });
});
noone.install(server);
server.listen(0, '127.0.0.1', () => console.log('READY:http://127.0.0.1:' + server.address().port + '/'));
`, loader))
			client := &http.Client{Timeout: 8 * time.Second}

			// 1. Ordinary POST replays body verbatim to host app
			status, body := nodeHTTPExchange(t, client, endpoint, []byte("ordinary-post-payload"))
			if status != http.StatusOK || string(body) != "HOST:ordinary-post-payload" {
				t.Fatalf("passthrough status=%d body=%q stderr=%s", status, body, stderr)
			}

			// 2. Unstaged NNEP/3.0 frame returns NNBS\x03 challenge
			pingPlain, _ := ntlv.EncodeMap(map[string]any{"op": "ping"})
			pingWire, _ := nnep3PackStateless(keys, nnep3ModeUnary, 0, nnep3SuiteAESGCM, pingPlain)
			status, chBody := nodeHTTPExchange(t, client, endpoint, pingWire)
			if status != http.StatusOK {
				t.Fatalf("challenge status=%d stderr=%s", status, stderr)
			}
			_, chFlags, _, chPlain, err := nnep3UnpackStatelessResp(keys, chBody)
			if err != nil {
				t.Fatalf("challenge unpack: %v", err)
			}
			if chFlags != (nnep3FlagResponse|nnep3FlagBootstrap|nnep3FlagError) || !bytes.HasPrefix(chPlain, []byte("NNBS\x05\x03\x05\x00")) || len(chPlain) != 24 {
				t.Fatalf("unexpected challenge flags=%#x plain=%x", chFlags, chPlain)
			}

			// 3. Stage real NoOneConnector.js over NNBS\x03
			stageNodeCore(t, client, endpoint, keys)

			// 4. Verify handshake ver=3 + unary echo across all 3 Node suites (0x01, 0x02, 0x03)
			for _, suite := range []byte{nnep3SuiteAESGCM, nnep3SuiteAESCTRHMAC, nnep3SuiteChaChaPoly} {
				hsPlain, _ := ntlv.EncodeMap(map[string]any{"ver": int32(5)})
				hsWire, err := nnep3PackStateless(keys, nnep3ModeHandshake, 0, suite, hsPlain)
				if err != nil {
					t.Fatal(err)
				}
				status, respBody := nodeHTTPExchange(t, client, endpoint, hsWire)
				if status != http.StatusOK {
					t.Fatalf("suite %#x handshake status=%d", suite, status)
				}
				_, _, gotSuite, respPlain, err := nnep3UnpackStatelessResp(keys, respBody)
				if err != nil || gotSuite != suite {
					t.Fatalf("suite %#x handshake unpack err=%v gotSuite=%#x", suite, err, gotSuite)
				}
				m, err := ntlv.DecodeMap(respPlain)
				if err != nil {
					t.Fatal(err)
				}
				if s, _ := ntlv.GetString(m, "status"); s != "ok" {
					t.Fatalf("suite %#x handshake status=%q", suite, s)
				}
				// Replaying identical frame must be rejected (pass-through to host)
				_, replayBody := nodeHTTPExchange(t, client, endpoint, hsWire)
				if _, _, _, _, err := nnep3UnpackStatelessResp(keys, replayBody); err == nil {
					t.Fatalf("suite %#x accepted replayed stateless frame", suite)
				}
			}
		})
	}
}

func TestNodeGeneratedHostInlineBootstrap(t *testing.T) {
	filename, keys := generateNodeHostWithProfile(t, "cjs", traffic.DefaultTrafficProfile())
	endpoint, stderr := startNodeServer(t, fmt.Sprintf(`
import http from 'node:http';
import { createRequire } from 'node:module';
const noone = createRequire(import.meta.url)(%q);
const server = http.createServer((req, res) => { res.writeHead(404); res.end('miss'); });
noone.install(server);
server.listen(0, '127.0.0.1', () => console.log('READY:http://127.0.0.1:' + server.address().port + '/'));
`, filename))
	coreBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "runtimes", "connectors", "node", "NoOneConnector.js"))
	if err != nil {
		t.Fatal(err)
	}
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write(coreBytes)
	_ = gzw.Close()
	compressed := gzBuf.Bytes()
	digest := sha256.Sum256(coreBytes)

	pingPlain, _ := ntlv.EncodeMap(map[string]any{"op": "ping"})
	innerWire, err := nnep3PackStateless(keys, nnep3ModeUnary, 0, nnep3SuiteAESGCM, pingPlain)
	if err != nil {
		t.Fatal(err)
	}

	inline := make([]byte, 60)
	copy(inline[0:5], "NNBS\x05")
	inline[5] = 2 // OpStageInline
	inline[6] = 1 // gzip
	binary.BigEndian.PutUint16(inline[18:20], 1)
	binary.BigEndian.PutUint32(inline[20:24], uint32(len(compressed)))
	copy(inline[24:56], digest[:])
	binary.BigEndian.PutUint32(inline[56:60], uint32(len(compressed)))
	inline = append(inline, compressed...)
	inline = append(inline, innerWire...)

	outerWire, err := nnep3PackStateless(keys, nnep3ModeUnary, nnep3FlagBootstrap, nnep3SuiteAESGCM, inline)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 8 * time.Second}
	status, body := nodeHTTPExchange(t, client, endpoint, outerWire)
	if status != http.StatusOK {
		t.Fatalf("inline bootstrap status=%d stderr=%s", status, stderr)
	}
	_, _, _, respPlain, err := nnep3UnpackStatelessResp(keys, body)
	if err != nil {
		t.Fatalf("inline bootstrap unpack: %v", err)
	}
	m, err := ntlv.DecodeMap(respPlain)
	if err != nil {
		t.Fatal(err)
	}
	if pong, _ := ntlv.GetString(m, "pong"); pong != "1" {
		t.Fatalf("inline ping pong=%q", pong)
	}
}

func TestNodeGeneratedHostWebSocketGRPCAndBinaryHTTPDuplex(t *testing.T) {
	filename, keys := generateNodeHostWithProfile(t, "cjs", traffic.DefaultTrafficProfile())
	// Start both HTTP/1.1 (for WS + Binary HTTPDuplex) and H2C (for gRPC H2)
	h1Endpoint, h1Stderr := startNodeServer(t, fmt.Sprintf(`
import http from 'node:http';
import { createRequire } from 'node:module';
const noone = createRequire(import.meta.url)(%q);
const server = http.createServer((req, res) => { res.writeHead(404); res.end('miss'); });
noone.install(server);
server.listen(0, '127.0.0.1', () => console.log('READY:http://127.0.0.1:' + server.address().port + '/'));
`, filename))
	client := &http.Client{Timeout: 8 * time.Second}
	stageNodeCore(t, client, h1Endpoint, keys)
	stageNodeMux(t, client, h1Endpoint, keys)

	// Start a real Go loopback TCP echo server for native tunnel verification
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	echoPort := uint16(ln.Addr().(*net.TCPAddr).Port)

	// ---- 1. WebSocket + session_open + 25B frames + MUX_HELLO + POLICY_SYNC + Tunnel TCP + Stream0 RPC ----
	t.Run("WebSocketTunnelAndMux", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		hsPlain, _ := ntlv.EncodeMap(map[string]any{"ver": int32(5)})
		authWire, err := nnep3PackStateless(keys, nnep3ModeHandshake, 0, nnep3SuiteAESGCM, hsPlain)
		if err != nil {
			t.Fatal(err)
		}
		wsURL := "ws" + strings.TrimPrefix(h1Endpoint, "http")
		conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
			HTTPHeader: http.Header{"X-NNEP-Upgrade": []string{base64.RawURLEncoding.EncodeToString(authWire)}},
		})
		if err != nil {
			t.Fatalf("ws dial: %v stderr=%s", err, h1Stderr)
		}
		defer conn.Close(websocket.StatusNormalClosure, "")

		// session_open
		clientSalt := make([]byte, 16)
		_, _ = rand.Read(clientSalt)
		openPlain, _ := ntlv.EncodeMap(map[string]any{"op": "session_open", "suites": []byte{nnep3SuiteAESGCM, nnep3SuiteChaChaPoly}, "client_salt": clientSalt})
		openWire, _ := nnep3PackStateless(keys, nnep3ModeHandshake, 0, nnep3SuiteAESGCM, openPlain)
		if err := conn.Write(ctx, websocket.MessageBinary, openWire); err != nil {
			t.Fatal(err)
		}
		_, respWire, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, _, _, respPlain, err := nnep3UnpackStatelessResp(keys, respWire)
		if err != nil {
			t.Fatalf("session_open resp unpack: %v", err)
		}
		respMap, _ := ntlv.DecodeMap(respPlain)
		serverSalt, ok := ntlv.GetBytes(respMap, "server_salt")
		if !ok || len(serverSalt) != 16 {
			t.Fatalf("invalid server_salt in %v", respMap)
		}
		sk := nnep3DeriveSessionKeys(keys.PRK, clientSalt, serverSalt, nnep3SuiteAESGCM)
		var sendSeq, recvSeq uint64

		sendFrame := func(mode, flags byte, streamID uint32, plain []byte) {
			t.Helper()
			w, err := nnep3PackStateful(sk, sendSeq, mode, flags, streamID, plain)
			if err != nil {
				t.Fatal(err)
			}
			sendSeq++
			if err := conn.Write(ctx, websocket.MessageBinary, w); err != nil {
				t.Fatal(err)
			}
		}
		recvFrame := func() (byte, byte, uint32, []byte) {
			t.Helper()
			_, w, err := conn.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			m, f, sid, p, err := nnep3UnpackStateful(sk, recvSeq, w)
			if err != nil {
				t.Fatalf("unpack stateful seq=%d: %v", recvSeq, err)
			}
			recvSeq++
			return m, f, sid, p
		}

		// MUX_HELLO (29B)
		hello := make([]byte, 29)
		binary.BigEndian.PutUint16(hello[0:2], 5)
		hello[2] = 0
		binary.BigEndian.PutUint16(hello[3:5], 0x0003)
		binary.BigEndian.PutUint16(hello[5:7], 128)
		binary.BigEndian.PutUint16(hello[7:9], 8)
		binary.BigEndian.PutUint16(hello[9:11], 64)
		binary.BigEndian.PutUint32(hello[11:15], 262144)
		binary.BigEndian.PutUint32(hello[15:19], 2097152)
		binary.BigEndian.PutUint32(hello[19:23], 67108864)
		binary.BigEndian.PutUint16(hello[23:25], 16)
		binary.BigEndian.PutUint32(hello[25:29], 65536)
		sendFrame(nnep3ModeHandshake, 0, 0, hello)
		m, _, sid, p := recvFrame()
		if m != nnep3ModeHandshake || sid != 0 || len(p) != 29 || p[2] != 7 {
			t.Fatalf("MUX_HELLO resp mode=%d sid=%d len=%d tier=%d", m, sid, len(p), p[2])
		}

		// POLICY_SYNC epoch=1 allowing 127.0.0.1/32 + echoPort
		pol := make([]byte, 0, 32)
		pol = binary.BigEndian.AppendUint16(pol, 1) // epoch
		pol = binary.BigEndian.AppendUint16(pol, 1) // allowV4 count
		pol = append(pol, 127, 0, 0, 1, 32)         // 127.0.0.1/32
		pol = binary.BigEndian.AppendUint16(pol, 0) // denyV4
		pol = binary.BigEndian.AppendUint16(pol, 0) // allowV6
		pol = binary.BigEndian.AppendUint16(pol, 0) // denyV6
		pol = binary.BigEndian.AppendUint16(pol, 1) // allowPort count
		pol = binary.BigEndian.AppendUint16(pol, echoPort)
		pol = binary.BigEndian.AppendUint16(pol, echoPort)
		pol = binary.BigEndian.AppendUint16(pol, 0) // denyPort
		pol = append(pol, 3)                        // strict IP & port allowlist
		sendFrame(nnep3ModePolicySync, 0, 0, pol)
		m, _, sid, p = recvFrame()
		if m != nnep3ModePolicySync || sid != 0 || len(p) != 2 || binary.BigEndian.Uint16(p) != 1 {
			t.Fatalf("POLICY_SYNC ack mode=%d sid=%d payload=%x", m, sid, p)
		}

		// Tunnel OPEN with wrong PolicyEpoch -> RESET(0x0016), session stays alive
		buildTunnelOpen := func(host string, port, epoch uint16) []byte {
			hb := []byte(host)
			b := make([]byte, 16+len(hb))
			b[0] = 0x01
			b[1] = 1
			b[2] = 4
			binary.BigEndian.PutUint16(b[3:5], port)
			binary.BigEndian.PutUint16(b[5:7], epoch)
			binary.BigEndian.PutUint32(b[7:11], 5000)
			binary.BigEndian.PutUint32(b[11:15], 0)
			b[15] = byte(len(hb))
			copy(b[16:], hb)
			return b
		}
		sendFrame(nnep3ModeStreamOpen, 0, 1, buildTunnelOpen("127.0.0.1", echoPort, 77))
		m, _, sid, p = recvFrame()
		if m != nnep3ModeStreamReset || sid != 1 || binary.BigEndian.Uint16(p[:2]) != 0x0016 {
			t.Fatalf("expected RESET 0x0016, got mode=%d sid=%d payload=%x", m, sid, p)
		}

		// Valid Tunnel OPEN -> ModeStreamOpen|SessFlagResponse ACK + echo 32KiB + half-close
		sendFrame(nnep3ModeStreamOpen, 0, 3, buildTunnelOpen("127.0.0.1", echoPort, 1))
		payload := bytes.Repeat([]byte("NNEP4-TUNNEL-"), 2048)
		sendFrame(nnep3ModeStreamData, nnep3FlagFIN, 3, payload)
		var got bytes.Buffer
		sawOpenAck := false
		for {
			var f byte
			m, f, sid, p = recvFrame()
			if sid != 3 {
				continue
			}
			if m == nnep3ModeStreamOpen && (f&1) != 0 && len(p) == 0 {
				sawOpenAck = true
			} else if m == nnep3ModeStreamData {
				got.Write(p)
			} else if m == nnep3ModeStreamClose {
				break
			} else if m == nnep3ModeStreamReset {
				t.Fatalf("unexpected tunnel reset: code=%#x msg=%q", binary.BigEndian.Uint16(p[:2]), string(p[2:]))
			}
		}
		if !sawOpenAck {
			t.Fatalf("missing tunnel open ACK frame")
		}
		res := got.Bytes()
		if !bytes.Equal(res, payload) {
			t.Fatalf("tunnel echo mismatch len=%d want=%d", len(res), len(payload))
		}

		// StreamID=0 UnaryRPC with 4B ReqID
		pingMap, _ := ntlv.EncodeMap(map[string]any{"op": "ping"})
		rpcPayload := make([]byte, 4+len(pingMap))
		binary.BigEndian.PutUint32(rpcPayload[:4], 0xdeadbeef)
		copy(rpcPayload[4:], pingMap)
		sendFrame(nnep3ModeUnary, 0, 0, rpcPayload)
		m, _, sid, p = recvFrame()
		if m != nnep3ModeUnary || sid != 0 || binary.BigEndian.Uint32(p[:4]) != 0xdeadbeef {
			t.Fatalf("stream0 RPC resp mismatch mode=%d sid=%d", m, sid)
		}
		rpcOut, _ := ntlv.DecodeMap(p[4:])
		if pong, _ := ntlv.GetString(rpcOut, "pong"); pong != "1" {
			t.Fatalf("stream0 ping pong=%q", pong)
		}
	})

	// ---- 2. Binary HTTPDuplex (raw_binary=true + out-of-order batch reorder + invalid 403 + close) ----
	t.Run("BinaryHTTPDuplex", func(t *testing.T) {
		var channelToken [16]byte
		_, _ = rand.Read(channelToken[:])
		var clientSalt [16]byte
		_, _ = rand.Read(clientSalt[:])
		openPlain, _ := ntlv.EncodeMap(map[string]any{
			"op":          "duplex_open",
			"channel":     hex.EncodeToString(channelToken[:]),
			"suites":      []byte{nnep3SuiteAESGCM},
			"client_salt": clientSalt[:],
			"raw_binary":  true,
		})
		openWire, _ := nnep3PackStateless(keys, nnep3ModeUnary, nnep3FlagDuplex, nnep3SuiteAESGCM, openPlain)
		downClient := &http.Client{}
		downReq, _ := http.NewRequest(http.MethodPost, h1Endpoint, bytes.NewReader(openWire))
		downReq.Header.Set("Content-Type", "application/octet-stream")
		downResp, err := downClient.Do(downReq)
		if err != nil {
			t.Fatal(err)
		}
		defer downResp.Body.Close()
		if downResp.StatusCode != http.StatusOK || downResp.Header.Get("Content-Type") != "application/octet-stream" {
			t.Fatalf("duplex_open status=%d ct=%q", downResp.StatusCode, downResp.Header.Get("Content-Type"))
		}

		// Read 4B masked init length + initial stateless ModeHandshake response
		lenPrefix := make([]byte, 4)
		if _, err := io.ReadFull(downResp.Body, lenPrefix); err != nil {
			t.Fatal(err)
		}
		lenMask := envelope.DeriveDuplexInitLenMask(keys.PRK, clientSalt)
		for i := range 4 {
			lenPrefix[i] ^= lenMask[i]
		}
		hsWire := make([]byte, binary.BigEndian.Uint32(lenPrefix))
		if _, err := io.ReadFull(downResp.Body, hsWire); err != nil {
			t.Fatal(err)
		}
		_, _, _, hsPlain, err := nnep3UnpackStatelessResp(keys, hsWire)
		if err != nil {
			t.Fatalf("duplex_open resp unpack: %v", err)
		}
		hsMap, _ := ntlv.DecodeMap(hsPlain)
		serverSalt, _ := ntlv.GetBytes(hsMap, "server_salt")
		sk := nnep3DeriveSessionKeys(keys.PRK, clientSalt[:], serverSalt, nnep3SuiteAESGCM)

		// Prepare two batches: send batch 1 BEFORE batch 0 to verify reorder window
		echoOpen := append([]byte{0x00, 4}, []byte("echo")...)
		f0, _ := nnep3PackStateful(sk, 0, nnep3ModeStreamOpen, 0, 1, echoOpen)
		f1, _ := nnep3PackStateful(sk, 1, nnep3ModeStreamData, nnep3FlagFIN, 1, []byte("binary-duplex-ok"))

		postBatch := func(seq uint64, frames ...[]byte) int {
			framesLen := 0
			for _, f := range frames {
				framesLen += len(f)
			}
			hdr52, hdrErr := envelope.PackDuplexUplinkHeader(keys.Env, envelope.SuiteAES128GCM, channelToken, seq, framesLen)
			if hdrErr != nil {
				t.Fatal(hdrErr)
			}
			var buf bytes.Buffer
			buf.Write(hdr52[:])
			for _, f := range frames {
				buf.Write(f)
			}
			status, _ := nodeHTTPExchange(t, client, h1Endpoint, buf.Bytes())
			return status
		}
		if s := postBatch(1, f1); s != http.StatusNoContent {
			t.Fatalf("out-of-order batch 1 status=%d", s)
		}
		if s := postBatch(0, f0); s != http.StatusNoContent {
			t.Fatalf("batch 0 status=%d", s)
		}

		// Read stateful frames from raw_binary stream
		var recvSeq uint64
		var echoData bytes.Buffer
		for {
			h9 := make([]byte, 9)
			if _, err := io.ReadFull(downResp.Body, h9); err != nil {
				t.Fatal(err)
			}
			plen, err := nnep3PeekServerHeaderLen(sk, recvSeq, h9)
			if err != nil {
				t.Fatal(err)
			}
			body := make([]byte, plen+16)
			if _, err := io.ReadFull(downResp.Body, body); err != nil {
				t.Fatal(err)
			}
			m, _, sid, p, err := nnep3UnpackStateful(sk, recvSeq, append(h9, body...))
			if err != nil {
				t.Fatalf("duplex stateful unpack: %v", err)
			}
			recvSeq++
			if sid == 1 && m == nnep3ModeStreamData {
				echoData.Write(p)
			}
			if sid == 1 && m == nnep3ModeStreamClose {
				break
			}
		}
		if echoData.String() != "binary-duplex-ok" {
			t.Fatalf("duplex echo=%q", echoData.String())
		}

		// Close via BatchSeq = 0xFFFFFFFFFFFFFFFF
		if s := postBatch(0xffffffffffffffff); s != http.StatusNoContent {
			t.Fatalf("duplex close status=%d", s)
		}
		// Uplink to closed channel must return 403
		if s := postBatch(2, f0); s != http.StatusForbidden {
			t.Fatalf("closed channel uplink status=%d want 403", s)
		}
	})

	// ---- 3. Native H2C gRPC Stream ----
	t.Run("NativeH2CGRPC", func(t *testing.T) {
		h2Endpoint, h2Stderr := startNodeServer(t, fmt.Sprintf(`
import http2 from 'node:http2';
import { createRequire } from 'node:module';
const noone = createRequire(import.meta.url)(%q);
const server = http2.createServer((req, res) => { res.writeHead(404); res.end('miss'); });
noone.install(server);
server.listen(0, '127.0.0.1', () => console.log('READY:http://127.0.0.1:' + server.address().port + '/'));
`, filename))
		h2Client := &http.Client{
			Transport: &http2.Transport{
				AllowHTTP: true,
				DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, network, addr)
				},
			},
			Timeout: 10 * time.Second,
		}
		stageNodeCore(t, h2Client, h2Endpoint, keys)
		stageNodeMux(t, h2Client, h2Endpoint, keys)

		hsPlain, _ := ntlv.EncodeMap(map[string]any{"ver": int32(5)})
		authWire, _ := nnep3PackStateless(keys, nnep3ModeHandshake, 0, nnep3SuiteAESGCM, hsPlain)
		pr, pw := io.Pipe()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, h2Endpoint, pr)
		req.Header.Set("Content-Type", "application/grpc+nnep")
		req.Header.Set("TE", "trailers")
		req.Header.Set("X-NNEP-Upgrade", base64.RawURLEncoding.EncodeToString(authWire))

		respCh := make(chan *http.Response, 1)
		errCh := make(chan error, 1)
		go func() {
			r, err := h2Client.Do(req)
			if err != nil {
				errCh <- err
				return
			}
			respCh <- r
		}()
		var resp *http.Response
		select {
		case resp = <-respCh:
		case err := <-errCh:
			t.Fatalf("h2c grpc dial: %v stderr=%s", err, h2Stderr)
		}
		defer resp.Body.Close()
		defer pw.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("h2c grpc status=%d", resp.StatusCode)
		}
		writeLPM := func(payload []byte) {
			t.Helper()
			hdr := make([]byte, 5)
			binary.BigEndian.PutUint32(hdr[1:5], uint32(len(payload)))
			if _, err := pw.Write(append(hdr, payload...)); err != nil {
				t.Fatal(err)
			}
		}
		readLPM := func() []byte {
			t.Helper()
			hdr := make([]byte, 5)
			if _, err := io.ReadFull(resp.Body, hdr); err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, binary.BigEndian.Uint32(hdr[1:5]))
			if _, err := io.ReadFull(resp.Body, buf); err != nil {
				t.Fatal(err)
			}
			return buf
		}

		clientSalt := make([]byte, 16)
		_, _ = rand.Read(clientSalt)
		openPlain, _ := ntlv.EncodeMap(map[string]any{"op": "session_open", "suites": []byte{nnep3SuiteAESGCM}, "client_salt": clientSalt})
		openWire, _ := nnep3PackStateless(keys, nnep3ModeHandshake, 0, nnep3SuiteAESGCM, openPlain)
		writeLPM(openWire)
		_, _, _, hsRespPlain, err := nnep3UnpackStatelessResp(keys, readLPM())
		if err != nil {
			t.Fatal(err)
		}
		hsMap, _ := ntlv.DecodeMap(hsRespPlain)
		serverSalt, _ := ntlv.GetBytes(hsMap, "server_salt")
		sk := nnep3DeriveSessionKeys(keys.PRK, clientSalt, serverSalt, nnep3SuiteAESGCM)

		kaWire, _ := nnep3PackStateful(sk, 0, nnep3ModeKeepalive, 0, 0, nil)
		writeLPM(kaWire)
		m, _, sid, p, err := nnep3UnpackStateful(sk, 0, readLPM())
		if err != nil || m != nnep3ModeKeepalive || sid != 0 || len(p) != 0 {
			t.Fatalf("grpc keepalive mismatch m=%d sid=%d len=%d err=%v", m, sid, len(p), err)
		}
	})
}
