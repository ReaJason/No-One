package hooks

import (
	"bufio"
	"bytes"
	"context"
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
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/http2"

	"noone/internal/assets"
	"noone/internal/comm/bootstrap"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/traffic"
	"noone/internal/diag"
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

func generateNodeHost(t *testing.T, profile string) (string, envelope.DerivedKeys) {
	t.Helper()
	return generateNodeHostWithProfile(t, profile, traffic.DefaultTrafficProfile())
}

func generateNodeHostWithProfile(t *testing.T, profile string, tp traffic.TrafficProfile) (string, envelope.DerivedKeys) {
	t.Helper()
	psk, err := hex.DecodeString(nodeTestPSKHex)
	if err != nil {
		t.Fatal(err)
	}
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	generated := GenerateNodeWithTrafficProfile(nodeTestPSKHex, hex.EncodeToString(baseID[:]), profile == "esm", tp)
	t.Logf("generated Node %s middleware bytes=%d", profile, len(generated.Content))
	if len(generated.Content) > 14336 {
		t.Fatalf("generated Node middleware size=%d exceeds 14336", len(generated.Content))
	}
	for _, token := range []string{"X-NNEP-Upgrade", "X-NNEP-Duplex", "application/grpc+nnep"} {
		if strings.Contains(generated.Content, token) {
			t.Fatalf("generated Node middleware contains eager stream token %q", token)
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
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatal(err)
	}
	return filename, keys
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

func (b *lockedBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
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
		if strings.HasPrefix(line, "READY:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "READY:")), stderr
		}
	}
}

func newNodeSessionWithProfile(t *testing.T, endpoint string, keys envelope.DerivedKeys, profile traffic.TrafficProfile) session.EndpointSession {
	t.Helper()
	sess, err := session.NewManager().RegisterSite(session.SiteSpec{
		SiteID:         "node-generated-host",
		SiteBaseID:     keys.SiteBaseID,
		PSK:            bytes.Repeat([]byte{0x42}, envelope.KeySize),
		Endpoint:       endpoint,
		TLSVerify:      true,
		TrafficProfile: &profile,
		Timeout:        5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sess.Revoke)
	return sess
}

func newNodeSession(t *testing.T, endpoint string, keys envelope.DerivedKeys) session.EndpointSession {
	t.Helper()
	return newNodeSessionWithProfile(t, endpoint, keys, traffic.DefaultTrafficProfile())
}

func waitMuxSession(t *testing.T, sess *mux.Session) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		sess.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("mux session did not stop after close")
	}
}

type nodeH2Transport struct {
	response *http.Response
	body     *io.PipeWriter
	cancel   context.CancelFunc
}

func (t *nodeH2Transport) ReadFrame(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	flag, payload, err := carrier.ReadLPMFrame(t.response.Body, envelope.MinFrameSize+envelope.MaxFramePayloadBytes)
	if err != nil {
		return nil, err
	}
	if flag != carrier.LPMFlagData {
		return nil, fmt.Errorf("unexpected gRPC LPM flag %d", flag)
	}
	return payload, nil
}

func (t *nodeH2Transport) WriteFrame(ctx context.Context, wire []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return carrier.WriteLPMFrame(t.body, carrier.LPMFlagData, wire)
}

func (t *nodeH2Transport) Close() error {
	_ = t.body.Close()
	if t.response != nil {
		_ = t.response.Body.Close()
	}
	t.cancel()
	return nil
}

func openNodeH2CGRPC(t *testing.T, client *http.Client, endpoint string, keys envelope.DerivedKeys, stderr fmt.Stringer) *mux.Session {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	reader, writer := io.Pipe()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, reader)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", carrier.ContentTypeGRPC)
	req.Header.Set("TE", "trailers")
	auth := nodeUpgradeAuth(t, keys)
	req.Header.Set(carrier.UpgradeAuthHeader, auth)
	responseCh := make(chan *http.Response, 1)
	errorCh := make(chan error, 1)
	go func() {
		response, err := client.Do(req)
		if err != nil {
			errorCh <- err
			return
		}
		responseCh <- response
	}()
	var response *http.Response
	select {
	case response = <-responseCh:
	case err := <-errorCh:
		cancel()
		t.Fatalf("dial native HTTP/2 gRPC: %v stderr=%v", err, stderr)
	case <-ctx.Done():
		cancel()
		t.Fatalf("dial native HTTP/2 gRPC: %v stderr=%v", ctx.Err(), stderr)
	}
	if response.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("gRPC status=%d stderr=%v", response.StatusCode, stderr)
	}
	transport := &nodeH2Transport{response: response, body: writer, cancel: cancel}
	sess, err := mux.NewSession(transport, mux.Config{
		Role: mux.RoleClient, Keys: keys,
		EndpointID:  envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{}),
		IdleTimeout: mux.DefaultIdleTimeout,
	})
	if err != nil {
		_ = transport.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sess.Close()
		waitMuxSession(t, sess)
	})
	return sess
}

func nodeUpgradeAuth(t *testing.T, keys envelope.DerivedKeys) string {
	t.Helper()
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		t.Fatal(err)
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		t.Fatal(err)
	}
	plain, err := ntlv.EncodeMap(map[string]any{"ver": int32(envelope.ProtocolVer)})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := envelope.PackFrame(keys, envelope.Header{
		Mode: envelope.ModeHandshake, EndpointID: envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{}),
		Nonce: nonce, TraceID: traceID,
	}, plain)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(wire)
}

func verifyNodeEchoStream(t *testing.T, sess session.EndpointSession, expectedMode handshake.TransportMode, payload string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	stream, err := sess.OpenStream(ctx, "echo", map[string]any{})
	if err != nil {
		t.Fatalf("open %s stream: %v", expectedMode, err)
	}
	defer stream.Close()
	if got := sess.ActiveTransport(); got != expectedMode {
		t.Fatalf("active transport=%q, want %q", got, expectedMode)
	}
	verifyMuxEcho(t, stream, payload)
}

func verifyMuxEcho(t *testing.T, stream *mux.Stream, payload string) {
	t.Helper()
	if _, err := stream.Write([]byte(payload)); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(stream)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != payload {
		t.Fatalf("stream echo=%q, want %q", got, payload)
	}
}

func unaryEcho(t *testing.T, endpoint string, keys envelope.DerivedKeys, payload []byte) {
	t.Helper()
	unaryEchoWithProfile(t, endpoint, keys, traffic.DefaultTrafficProfile(), payload)
}

func unaryEchoWithProfile(t *testing.T, endpoint string, keys envelope.DerivedKeys, profile traffic.TrafficProfile, payload []byte) {
	t.Helper()
	plain, err := ntlv.EncodeMap(map[string]any{"op": "echo", "data": payload})
	if err != nil {
		t.Fatal(err)
	}
	result := nodeUnaryExchange(t, endpoint, keys, profile, nil, plain)
	got, ok := ntlv.GetBytes(result, "data")
	if !ok || !bytes.Equal(got, payload) {
		t.Fatalf("Unary echo mismatch: got %q, want %q", got, payload)
	}
}

func nodeUnaryExchange(t *testing.T, endpoint string, keys envelope.DerivedKeys, profile traffic.TrafficProfile, client *http.Client, plain []byte) map[string]any {
	t.Helper()
	response := nodeUnaryWireExchange(t, endpoint, keys, profile, client, plain)
	_, decoded, err := envelope.UnpackFrame(keys, response, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatal(err)
	}
	result, err := ntlv.DecodeMap(decoded)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func nodeUnaryWireExchange(t *testing.T, endpoint string, keys envelope.DerivedKeys, profile traffic.TrafficProfile, client *http.Client, plain []byte) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	endpointID := envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{})
	unary, err := carrier.NewUnaryHTTPCarrier(carrier.EndpointConfig{
		Endpoint: endpoint, TLSVerify: true, TrafficProfile: &profile,
		Timeout: 8 * time.Second, Keys: keys, EndpointID: endpointID,
	})
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		t.Fatal(err)
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := envelope.PackFrame(keys, envelope.Header{Mode: envelope.ModeUnaryRPC, EndpointID: endpointID, Nonce: nonce, TraceID: traceID}, plain)
	if err != nil {
		t.Fatal(err)
	}
	response, err := unary.Exchange(ctx, wire)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func TestNodeGeneratedHostInstallAndUnary(t *testing.T) {
	for _, profile := range []string{"cjs", "esm"} {
		t.Run(profile, func(t *testing.T) {
			filename, keys := generateNodeHost(t, profile)
			importLine := fmt.Sprintf("import mw from %q;", nodeESMImportURL(filename))
			if profile == "cjs" {
				importLine = fmt.Sprintf("import { createRequire } from 'node:module'; const require = createRequire(import.meta.url); const mw = require(%q);", filename)
			}
			server := fmt.Sprintf(`import http from 'node:http';
%s
const server = http.createServer();
mw.install(server);
server.listen(0, '127.0.0.1', () => process.stdout.write('READY:' + server.address().port + '\n'));
`, importLine)
			port, stderr := startNodeServer(t, server)
			endpoint := "http://127.0.0.1:" + port + "/"
			unaryEcho(t, endpoint, keys, []byte("unary-gate-preserved"))
			diagPayload, _, err := assets.DiagPluginArtifact("nodejs")
			if err != nil {
				t.Fatal(err)
			}
			pluginSession := newNodeSession(t, endpoint, keys)
			pluginResult, err := pluginSession.InvokePlugin(context.Background(), session.PluginExecRequest{
				PluginID: diag.DiagPluginID, PluginVer: diag.DiagPluginVersion,
				Payload: diagPayload, Args: map[string]any{"scope": "basic"},
			})
			if err != nil || !pluginResult.OK {
				t.Fatalf("Node diag plugin: result=%+v err=%v stderr=%s", pluginResult, err, stderr)
			}
			if snapshot, _ := ntlv.GetString(pluginResult.Data, "data"); !strings.Contains(snapshot, `"language":"nodejs"`) {
				t.Fatalf("Node diag plugin snapshot=%q", snapshot)
			}
			response, err := http.Post(endpoint, "text/plain", strings.NewReader("ordinary-request"))
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(response.Header.Get("Content-Type"), "application/octet-stream") || string(body) != `{"status":"ok"}` {
				t.Fatalf("Unary fallback changed: headers=%v body=%q stderr=%s", response.Header, body, stderr)
			}
			sess := newNodeSession(t, endpoint, keys)
			caps, err := sess.Capabilities(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if caps.Capabilities.StreamStaged || caps.Capabilities.HostTrack != "nodejs_http" {
				t.Fatalf("initial capabilities=%+v", caps.Capabilities)
			}
			if _, err := sess.OpenStream(context.Background(), "echo", map[string]any{}); err == nil {
				t.Fatal("stream opened before manual transport stage")
			}
			mode, err := sess.UpgradeTransport(context.Background(), handshake.TransportWebSocket)
			if err != nil {
				t.Fatalf("manual stage: %v stderr=%s", err, stderr)
			}
			if mode != handshake.TransportWebSocket {
				t.Fatalf("transport=%q", mode)
			}
			verifyNodeEchoStream(t, sess, handshake.TransportWebSocket, profile+"-websocket")
		})
	}
}

func verifyExistingBusinessUpgrade(t *testing.T, port string) {
	t.Helper()
	conn, err := net.Dial("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	request := "GET / HTTP/1.1\r\nHost: localhost\r\nUpgrade: business-socket\r\nConnection: Upgrade\r\n\r\n"
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	response, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(response), "HTTP/1.1 418") {
		t.Fatalf("business upgrade was not passed through: %q", response)
	}
}

func TestNodeGeneratedHostCapabilityAndBusinessWebSocketPassthrough(t *testing.T) {
	filename, keys := generateNodeHost(t, "cjs")
	server := fmt.Sprintf(`import http from 'node:http';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const mw = require(%q);
const server = http.createServer(mw);
server.on('upgrade', (req, socket, head) => {
  socket.end('HTTP/1.1 418 Business Upgrade\r\nConnection: close\r\n\r\n');
});
mw.install(server);
server.listen(0, '127.0.0.1', () => process.stdout.write('READY:' + server.address().port + '\n'));
`, filename)
	port, stderr := startNodeServer(t, server)
	endpoint := "http://127.0.0.1:" + port + "/"
	sess := newNodeSession(t, endpoint, keys)
	caps, err := sess.Capabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if caps.Capabilities.HTTP2Trailers {
		t.Fatalf("HTTP/1 generated middleware advertised HTTP/2 trailers: %+v", caps.Capabilities)
	}
	if !caps.Capabilities.WebSocketUpgrade || !caps.Capabilities.ChunkedStreaming {
		t.Fatalf("mounted HTTP/1 stream capabilities missing: %+v", caps.Capabilities)
	}
	verifyExistingBusinessUpgrade(t, port)
	sess = newNodeSession(t, endpoint, keys)
	if _, err := sess.UpgradeTransport(context.Background(), handshake.TransportWebSocket); err != nil {
		t.Fatalf("stage with business listener: %v stderr=%s", err, stderr)
	}
	stream, err := sess.OpenStream(context.Background(), "echo", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	verifyMuxEcho(t, stream, "existing-upgrade-listener-isolation")
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	verifyExistingBusinessUpgrade(t, port)
	if err := sess.DowngradeTransport(context.Background()); err != nil {
		t.Fatal(err)
	}
	verifyExistingBusinessUpgrade(t, port)
}

func verifyLateBusinessWebSocket(t *testing.T, port string) {
	t.Helper()
	conn, err := net.Dial("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	request := "GET /business HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: keep-alive, Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + key + "\r\nX-NNEP-Upgrade: invalid\r\n\r\n"
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("late business WebSocket handshake status=%d", response.StatusCode)
	}
	payload := []byte("late-business-frame")
	mask := []byte{1, 2, 3, 4}
	frame := []byte{0x81, 0x80 | byte(len(payload))}
	frame = append(frame, mask...)
	for i, value := range payload {
		frame = append(frame, value^mask[i%len(mask)])
	}
	if _, err := conn.Write(frame); err != nil {
		t.Fatal(err)
	}
	header := make([]byte, 2)
	if _, err := io.ReadFull(reader, header); err != nil {
		t.Fatal(err)
	}
	if header[0] != 0x81 || header[1]&0x80 != 0 || int(header[1]&0x7f) != len(payload) {
		t.Fatalf("late business WebSocket frame header=%v", header)
	}
	echo := make([]byte, len(payload))
	if _, err := io.ReadFull(reader, echo); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(echo, payload) {
		t.Fatalf("late business WebSocket echo=%q, want %q", echo, payload)
	}
}

func TestNodeGeneratedHostInstallWithLateBusinessWebSocket(t *testing.T) {
	filename, keys := generateNodeHost(t, "cjs")
	server := fmt.Sprintf(`import http from 'node:http';
import crypto from 'node:crypto';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const mw = require(%q);
const server = http.createServer((req, res) => res.end('business-http:' + req.url));
mw.install(server);
server.on('upgrade', (req, socket, head) => {
  if (req.url !== '/business') {
    socket.destroy();
    return;
  }
  const accept = crypto.createHash('sha1').update(req.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
  socket.write('HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ' + accept + '\r\n\r\n');
  let buffer = Buffer.alloc(0);
  const consume = (chunk) => {
    buffer = Buffer.concat([buffer, chunk]);
    if (buffer.length < 6) return;
    const size = buffer[1] & 127;
    if (size >= 126 || (buffer[1] & 128) === 0 || buffer.length < 6 + size) {
      socket.destroy();
      return;
    }
    const mask = buffer.subarray(2, 6);
    const payload = Buffer.from(buffer.subarray(6, 6 + size));
    for (let i = 0; i < payload.length; i++) payload[i] ^= mask[i %% 4];
    buffer = buffer.subarray(6 + size);
    socket.write(Buffer.concat([Buffer.from([0x81, size]), payload]));
  };
  socket.on('data', consume);
  if (head.length) consume(head);
});
server.listen(0, '127.0.0.1', () => process.stdout.write('READY:' + server.address().port + '\n'));
`, filename)
	port, stderr := startNodeServer(t, server)
	endpoint := "http://127.0.0.1:" + port + "/"
	response, err := http.Get(endpoint + "ordinary?late=1")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "business-http:/ordinary?late=1" {
		t.Fatalf("ordinary request passthrough=%q stderr=%s", body, stderr)
	}
	verifyLateBusinessWebSocket(t, port)
	sess := newNodeSession(t, endpoint, keys)
	if _, err := sess.UpgradeTransport(context.Background(), handshake.TransportWebSocket); err != nil {
		t.Fatalf("stage after business upgrade: %v stderr=%s", err, stderr)
	}
	verifyNodeEchoStream(t, sess, handshake.TransportWebSocket, "late-business-upgrade-isolation")
	verifyLateBusinessWebSocket(t, port)
	if err := sess.DowngradeTransport(context.Background()); err != nil {
		t.Fatal(err)
	}
	sess = newNodeSession(t, endpoint, keys)
	verifyLateBusinessWebSocket(t, port)
	caps, err := sess.Capabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if caps.Capabilities.StreamStaged {
		t.Fatal("stream extension remained staged after downgrade")
	}
}

func TestNodeGeneratedHostNoEagerUpgradeAPI(t *testing.T) {
	filename, keys := generateNodeHost(t, "cjs")
	server := fmt.Sprintf(`import http from 'node:http';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const mw = require(%q);
if (typeof mw.handleUpgrade !== 'undefined') throw new Error('eager upgrade API exported');
const server = http.createServer();
mw.install(server);
if (server.listenerCount('upgrade') !== 0) throw new Error('eager upgrade listener installed');
server.listen(0, '127.0.0.1', () => process.stdout.write('READY:' + server.address().port + '\n'));
`, filename)
	port, _ := startNodeServer(t, server)
	endpoint := "http://127.0.0.1:" + port + "/"
	sess := newNodeSession(t, endpoint, keys)
	caps, err := sess.Capabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if caps.Capabilities.StreamStaged {
		t.Fatal("eager transport stage")
	}
}

func TestNodeGeneratedHostInstallWithExistingListener(t *testing.T) {
	filename, keys := generateNodeHost(t, "cjs")
	server := fmt.Sprintf(`import http from 'node:http';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const mw = require(%q);
const server = http.createServer((req, res) => {
  const chunks = [];
  req.on('data', (chunk) => chunks.push(chunk));
  req.on('end', () => res.end(req.method + ':' + Buffer.concat(chunks)));
});
mw.install(server);
mw.install(server);
process.stdout.write('LISTENERS:' + server.listenerCount('request') + '\n');
server.listen(0, '127.0.0.1', () => process.stdout.write('READY:' + server.address().port + '\n'));
`, filename)
	port, stderr := startNodeServer(t, server)
	endpoint := "http://127.0.0.1:" + port + "/"
	response, err := http.Post(endpoint, "text/plain", strings.NewReader("existing-listener"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "POST:existing-listener" {
		t.Fatalf("existing listener response: %q stderr=%s", body, stderr)
	}
	sess := newNodeSession(t, endpoint, keys)
	if _, err := sess.UpgradeTransport(context.Background(), handshake.TransportWebSocket); err != nil {
		t.Fatal(err)
	}
	verifyNodeEchoStream(t, sess, handshake.TransportWebSocket, "existing-listener-websocket")
}

func TestNodeGeneratedHostBodyReplay(t *testing.T) {
	filename, keys := generateNodeHost(t, "cjs")
	server := fmt.Sprintf(`import http from 'node:http';
import crypto from 'node:crypto';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const mw = require(%q);
const server = http.createServer((req, res) => {
  const chunks = [];
  req.on('data', (chunk) => chunks.push(chunk));
  req.on('end', () => {
    const body = Buffer.concat(chunks);
    res.end(body.length + ':' + crypto.createHash('sha256').update(body).digest('hex'));
  });
});
mw.install(server);
server.listen(0, '127.0.0.1', () => process.stdout.write('READY:' + server.address().port + '\n'));
`, filename)
	port, stderr := startNodeServer(t, server)
	endpoint := "http://127.0.0.1:" + port + "/"
	profile := traffic.DefaultTrafficProfile()
	bodies := [][]byte{
		[]byte("ordinary-body-replay"),
		bytes.Repeat([]byte("replay-"), 32768),
		bytes.Repeat([]byte{0x5a}, profile.MaxEncodedRequestBytes()+1),
	}
	for _, body := range bodies {
		req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("body replay length=%d: %v stderr=%s", len(body), err, stderr)
		}
		got, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("%d:%x", len(body), sha256.Sum256(body))
		if string(got) != want {
			t.Fatalf("body replay length=%d response=%q want=%q stderr=%s", len(body), got, want, stderr)
		}
	}
	chunkedBody := []byte("chunked-ordinary-body-replay")
	req, err := http.NewRequest(http.MethodPost, endpoint, io.NopCloser(bytes.NewReader(chunkedBody)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("chunked request: %v stderr=%s", err, stderr)
	}
	got, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%d:%x", len(chunkedBody), sha256.Sum256(chunkedBody))
	if string(got) != want {
		t.Fatalf("chunked body replay=%q want=%q stderr=%s", got, want, stderr)
	}
	sess := newNodeSession(t, endpoint, keys)
	if _, err := sess.UpgradeTransport(context.Background(), handshake.TransportWebSocket); err != nil {
		t.Fatalf("stage after body replay: %v stderr=%s", err, stderr)
	}
	verifyNodeEchoStream(t, sess, handshake.TransportWebSocket, "body-replay-stream")
}

func startNodeProfileHost(t *testing.T, profile traffic.TrafficProfile) (string, envelope.DerivedKeys, *lockedBuffer) {
	t.Helper()
	filename, keys := generateNodeHostWithProfile(t, "cjs", profile)
	server := fmt.Sprintf(`import http from 'node:http';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const mw = require(%q);
const server = http.createServer((req, res) => mw(req, res, () => { res.writeHead(404); res.end('miss'); }));
server.listen(0, '127.0.0.1', () => process.stdout.write('READY:' + server.address().port + '\n'));
`, filename)
	port, stderr := startNodeServer(t, server)
	return "http://127.0.0.1:" + port + "/api/sync", keys, stderr
}

func TestNodeGeneratedHostTrafficProfileCarriers(t *testing.T) {
	t.Run("json_template", func(t *testing.T) {
		profile := hookBuiltinTrafficProfileForTest(t, "nnep-json-api-v1")
		generateNodeHostWithProfile(t, "esm", profile)
		endpoint, keys, stderr := startNodeProfileHost(t, profile)
		defer func() {
			if t.Failed() {
				t.Logf("JSON Node stderr=%s", stderr)
			}
		}()
		unaryEchoWithProfile(t, endpoint, keys, profile, []byte("json-template-echo"))
	})
	t.Run("form_field", func(t *testing.T) {
		profile := hookBuiltinTrafficProfileForTest(t, "nnep-form-submit-v1")
		endpoint, keys, stderr := startNodeProfileHost(t, profile)
		defer func() {
			if t.Failed() {
				t.Logf("form Node stderr=%s", stderr)
			}
		}()
		unaryEchoWithProfile(t, endpoint, keys, profile, []byte("form-field-echo"))
	})
	t.Run("header_carrier", func(t *testing.T) {
		profile := hookBuiltinTrafficProfileForTest(t, "nnep-get-header-v1")
		endpoint, keys, stderr := startNodeProfileHost(t, profile)
		defer func() {
			if t.Failed() {
				t.Logf("header Node stderr=%s", stderr)
			}
		}()
		unaryEchoWithProfile(t, endpoint, keys, profile, []byte("header-carrier-echo"))
	})
	t.Run("multipart_escaped_field", func(t *testing.T) {
		profile := traffic.DefaultTrafficProfile()
		profile.Request.ContentType = "multipart/form-data"
		profile.Request.Carrier = traffic.CarrierSpec{
			Type: traffic.CarrierMultipartField, FieldName: "file.+[\"\\part", FileName: "blob.bin", PartContentType: "application/octet-stream",
		}
		profile, err := profile.WithHash()
		if err != nil {
			t.Fatal(err)
		}
		endpoint, keys, stderr := startNodeProfileHost(t, profile)
		unaryEchoWithProfile(t, endpoint, keys, profile, []byte("multipart-escaped-field"))
		if stderr.Len() != 0 {
			t.Fatalf("multipart Node stderr=%s", stderr)
		}
	})
	t.Run("duplicate_header", func(t *testing.T) {
		profile := traffic.DefaultTrafficProfile()
		profile.Request.Match = []traffic.MatchRule{{Location: "header", Name: "X-Node-Duplicate", Op: "exact", Value: "wanted"}}
		profile, err := profile.WithHash()
		if err != nil {
			t.Fatal(err)
		}
		endpoint, keys, _ := startNodeProfileHost(t, profile)
		unaryEchoWithProfile(t, endpoint, keys, profile, []byte("duplicate-header-bootstrap"))
		endpointID := envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{})
		nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		if err != nil {
			t.Fatal(err)
		}
		traceID, err := envelope.NewTraceID()
		if err != nil {
			t.Fatal(err)
		}
		plain, err := ntlv.EncodeMap(map[string]any{"op": "echo", "data": []byte("duplicate-header")})
		if err != nil {
			t.Fatal(err)
		}
		wire, err := envelope.PackFrame(keys, envelope.Header{Mode: envelope.ModeUnaryRPC, EndpointID: endpointID, Nonce: nonce, TraceID: traceID}, plain)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(wire))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Add("X-Node-Duplicate", "other")
		req.Header.Add("X-Node-Duplicate", "wanted")
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		responseWire, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		_, decoded, err := envelope.UnpackFrame(keys, responseWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			t.Fatal(err)
		}
		result, err := ntlv.DecodeMap(decoded)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := ntlv.GetBytes(result, "data")
		if !ok || string(got) != "duplicate-header" {
			t.Fatalf("duplicate header echo=%q", got)
		}
	})
}

func nodeBootstrapFrame(t *testing.T, keys envelope.DerivedKeys, plain []byte, nonce [envelope.NonceSize]byte, traceID [envelope.TraceIDSize]byte) []byte {
	t.Helper()
	wire, err := envelope.PackFrame(keys, envelope.Header{
		Mode: envelope.ModeUnaryRPC, Flags: envelope.FlagBootstrap,
		EndpointID: envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{}), Nonce: nonce, TraceID: traceID,
	}, plain)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func nodeBootstrapHTTPExchange(t *testing.T, endpoint string, profile traffic.TrafficProfile, wire []byte) []byte {
	t.Helper()
	codec := traffic.HTTPFrameCodec{Profile: profile}
	encoded, err := codec.EncodeRequest(wire, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	query := target.Query()
	for name, value := range encoded.Query {
		query.Set(name, value)
	}
	target.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(context.Background(), encoded.Method, target.String(), bytes.NewReader(encoded.Body))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range encoded.Headers {
		request.Header.Set(name, value)
	}
	request.Header.Set("Content-Type", encoded.ContentType)
	for name, value := range encoded.Cookies {
		request.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	responseWire, err := codec.DecodeResponse(traffic.FrameResponse{StatusCode: response.StatusCode, Headers: response.Header, Body: body, Cookies: response.Cookies()})
	if err != nil {
		return nil
	}
	return responseWire
}

func nodeStagePayload(bundle bootstrap.ConnectorBundle, totalLength int, digest [32]byte) []byte {
	stage := make([]byte, bootstrap.StageHeadSize)
	copy(stage, "NNBS\x01")
	stage[5] = bootstrap.OpStageChunk
	if bundle.Compressed {
		stage[6] = 1
	}
	binary.BigEndian.PutUint16(stage[18:20], 1)
	binary.BigEndian.PutUint32(stage[20:24], uint32(totalLength))
	copy(stage[24:56], digest[:])
	return append(stage, bundle.Payload...)
}

func TestNodeGeneratedHostBootstrapFailures(t *testing.T) {
	t.Run("wrong_psk_gate_passthrough", func(t *testing.T) {
		profile := traffic.DefaultTrafficProfile()
		profile.Request.Match = []traffic.MatchRule{{Location: "header", Name: "X-Node-Gate", Op: "exact", Value: "expected"}}
		profile, err := profile.WithHash()
		if err != nil {
			t.Fatal(err)
		}
		filename, keys := generateNodeHostWithProfile(t, "cjs", profile)
		server := fmt.Sprintf(`import http from 'node:http';
import {createRequire} from 'node:module';const require=createRequire(import.meta.url);const mw=require(%q);
const server=http.createServer((req,res)=>{res.writeHead(209);res.end('gate-passthrough');});
mw.install(server);server.listen(0,'127.0.0.1',()=>process.stdout.write('READY:'+server.address().port+'\n'));
`, filename)
		port, stderr := startNodeServer(t, server)
		endpoint := "http://127.0.0.1:" + port + "/"
		wrongKeys, err := envelope.DeriveKeys(bytes.Repeat([]byte{0x24}, envelope.KeySize), keys.SiteBaseID)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := ntlv.EncodeMap(map[string]any{"op": "ping"})
		if err != nil {
			t.Fatal(err)
		}
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		traceID, _ := envelope.NewTraceID()
		wire, err := envelope.PackFrame(wrongKeys, envelope.Header{Mode: envelope.ModeUnaryRPC, EndpointID: envelope.MakeEndpointID(keys.SiteBaseID, [4]byte{}), Nonce: nonce, TraceID: traceID}, plain)
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(wire))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", profile.Request.ContentType)
		request.Header.Set("X-Node-Gate", "expected")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if response.StatusCode != 209 || string(body) != "gate-passthrough" {
			t.Fatalf("wrong PSK gate status=%d body=%q stderr=%s", response.StatusCode, body, stderr)
		}
		unaryEchoWithProfile(t, endpoint, keys, profile, []byte("valid-after-wrong-psk"))
	})
	t.Run("digest_mismatch_and_replay", func(t *testing.T) {
		endpoint, keys, _ := startNodeProfileHost(t, traffic.DefaultTrafficProfile())
		bundle, err := bootstrap.PrepareConnectorBundle(bootstrap.RuntimeNodeJS, bootstrap.CapPersistMemory|bootstrap.CapGzipAccepted)
		if err != nil {
			t.Fatal(err)
		}
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		traceID, _ := envelope.NewTraceID()
		badDigest := bundle.RawSHA256
		badDigest[0] ^= 1
		badWire := nodeBootstrapFrame(t, keys, nodeStagePayload(bundle, len(bundle.Payload), badDigest), nonce, traceID)
		responseWire := nodeBootstrapHTTPExchange(t, endpoint, traffic.DefaultTrafficProfile(), badWire)
		header, plain, err := envelope.UnpackFrame(keys, responseWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			t.Fatal(err)
		}
		if header.Flags != bootstrap.FlagChallenge || !strings.Contains(string(plain), "digest_mismatch") {
			t.Fatalf("digest response flags=%#x plain=%q", header.Flags, plain)
		}
		unaryEcho(t, endpoint, keys, []byte("after-digest-mismatch"))
		replayTrace, _ := envelope.NewTraceID()
		replayWire := nodeBootstrapFrame(t, keys, nodeStagePayload(bundle, len(bundle.Payload), bundle.RawSHA256), nonce, replayTrace)
		if replayResponse := nodeBootstrapHTTPExchange(t, endpoint, traffic.DefaultTrafficProfile(), replayWire); replayResponse != nil {
			t.Fatal("replayed bootstrap frame returned an NNEP response")
		}
		unaryEcho(t, endpoint, keys, []byte("after-bootstrap-replay"))
	})
}

func nodeNonBodyProfile(t *testing.T, carrierType, encoding string) traffic.TrafficProfile {
	t.Helper()
	profile := traffic.DefaultTrafficProfile()
	profile.Request.Method = http.MethodGet
	profile.Request.ContentType = ""
	profile.Request.Encoding = encoding
	profile.Request.Carrier = traffic.CarrierSpec{Type: carrierType, FieldName: "X-Node-Bootstrap"}
	profile.Request.Match = nil
	profile.Request.Headers = nil
	profile.Request.Cookies = nil
	profile.Request.QueryParams = nil
	profile.Response.Carrier = traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-Node-Bootstrap-Ack"}
	profile.Response.Encoding = encoding
	profile.Response.Headers = nil
	profile.Response.ContentType = ""
	var err error
	profile, err = profile.WithHash()
	if err != nil {
		t.Fatal(err)
	}
	if err := profile.Validate(); err != nil {
		t.Fatal(err)
	}
	return profile
}

type restartableNodeHost struct {
	node    string
	source  string
	port    int
	command *exec.Cmd
	cancel  context.CancelFunc
	done    chan error
	stderr  *lockedBuffer
}

func startRestartableNodeHost(t *testing.T, source string) *restartableNodeHost {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "server.mjs")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(source, port)), 0o600); err != nil {
		t.Fatal(err)
	}
	host := &restartableNodeHost{node: node, source: path, port: port}
	if err := host.start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.stop() })
	return host
}

func (h *restartableNodeHost) start() error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	h.command = exec.CommandContext(ctx, h.node, h.source)
	h.cancel = cancel
	h.done = make(chan error, 1)
	h.stderr = &lockedBuffer{}
	h.command.Stderr = h.stderr
	stdout, err := h.command.StdoutPipe()
	if err != nil {
		cancel()
		return err
	}
	if err := h.command.Start(); err != nil {
		cancel()
		return err
	}
	go func() { h.done <- h.command.Wait() }()
	lines := make(chan string, 4)
	readErr := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		readErr <- scanner.Err()
	}()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case line := <-lines:
			if line == fmt.Sprintf("READY:%d", h.port) {
				return nil
			}
		case err := <-readErr:
			_ = h.stop()
			return fmt.Errorf("Node host startup: %w stderr=%s", err, h.stderr)
		case err := <-h.done:
			_ = h.stop()
			return fmt.Errorf("Node host startup: %w stderr=%s", err, h.stderr)
		case <-deadline.C:
			_ = h.stop()
			return fmt.Errorf("Node host startup timeout stderr=%s", h.stderr)
		}
	}
}

func (h *restartableNodeHost) stop() error {
	if h.command == nil || h.command.Process == nil {
		return nil
	}
	select {
	case <-h.done:
		h.cancel()
		h.command = nil
		return nil
	default:
	}
	if err := h.command.Process.Kill(); err != nil {
		return err
	}
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		return fmt.Errorf("Node host did not stop")
	}
	h.cancel()
	h.command = nil
	return nil
}

func TestNodeGeneratedHostProcessRestartBootstrap(t *testing.T) {
	filename, keys := generateNodeHost(t, "cjs")
	source := fmt.Sprintf(`import http from 'node:http';
import {createRequire} from 'node:module';const require=createRequire(import.meta.url);const mw=require(%q);
const server=http.createServer();mw.install(server);server.listen(%%d,'127.0.0.1',()=>process.stdout.write('READY:'+server.address().port+'\n'));
`, filename)
	host := startRestartableNodeHost(t, source)
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/", host.port)
	sess := newNodeSession(t, endpoint, keys)
	first, err := sess.Handshake(context.Background())
	if err != nil {
		t.Fatalf("first Node handshake: %v stderr=%s", err, host.stderr)
	}
	if err := host.stop(); err != nil {
		t.Fatal(err)
	}
	if err := host.start(); err != nil {
		t.Fatal(err)
	}
	second, err := sess.Handshake(context.Background())
	if err != nil {
		t.Fatalf("Node handshake after process restart: %v stderr=%s", err, host.stderr)
	}
	if first.BootInstanceID == second.BootInstanceID || second.BootInstanceID == "" {
		t.Fatalf("Node boot IDs before=%q after=%q", first.BootInstanceID, second.BootInstanceID)
	}
	result, err := sess.CallAPI(context.Background(), "sys.env_probe", map[string]any{})
	if err != nil {
		t.Fatalf("Node API after process restart: %v stderr=%s", err, host.stderr)
	}
	if runtime, _ := ntlv.GetString(result, "language"); runtime != "nodejs" {
		t.Fatalf("Node API after process restart result=%v", result)
	}
}

func TestNodeGeneratedHostInlineBootstrap(t *testing.T) {
	filename, keys := generateNodeHost(t, "cjs")
	server := fmt.Sprintf(`import http from 'node:http';
import {createRequire} from 'node:module';const require=createRequire(import.meta.url);const mw=require(%q);
const server=http.createServer((req,res)=>mw(req,res));server.listen(0,'127.0.0.1',()=>process.stdout.write('READY:'+server.address().port+'\n'));
`, filename)
	port, stderr := startNodeServer(t, server)
	endpoint := "http://127.0.0.1:" + port + "/"
	plain, err := ntlv.EncodeMap(map[string]any{"op": "echo", "data": []byte("inline-bootstrap")})
	if err != nil {
		t.Fatal(err)
	}
	endpointID := envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{})
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	traceID, _ := envelope.NewTraceID()
	header := envelope.Header{Mode: envelope.ModeUnaryRPC, EndpointID: endpointID, Nonce: nonce, TraceID: traceID}
	wire, err := envelope.PackFrame(keys, header, plain)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	exchange := func(ctx context.Context, requestWire []byte) ([]byte, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(requestWire))
		if err != nil {
			return nil, err
		}
		request.Header.Set("Content-Type", "application/octet-stream")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return nil, err
		}
		responseWire, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		return responseWire, err
	}
	responseWire, err := exchange(ctx, wire)
	if err != nil {
		t.Fatal(err)
	}
	_, challengePlain, err := envelope.UnpackFrame(keys, responseWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatal(err)
	}
	challenge, ok := bootstrap.ParseChallenge(challengePlain)
	if !ok {
		t.Fatal("invalid inline test challenge")
	}
	challenge.StubCaps &^= bootstrap.CapPersistMemory | bootstrap.CapPersistEncryptedTemp
	responseWire, err = bootstrap.StageOrInline(ctx, bootstrap.StageRequest{
		Exchange:       exchange,
		Keys:           keys,
		EndpointID:     endpointID,
		Profile:        traffic.DefaultTrafficProfile(),
		Challenge:      challenge,
		OriginalPlain:  plain,
		OriginalHeader: header,
		Now:            time.Now,
	})
	if err != nil {
		t.Fatalf("inline bootstrap: %v stderr=%s", err, stderr)
	}
	_, responsePlain, err := envelope.UnpackFrame(keys, responseWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatal(err)
	}
	result, err := ntlv.DecodeMap(responsePlain)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := ntlv.GetBytes(result, "data"); string(got) != "inline-bootstrap" {
		t.Fatalf("inline bootstrap echo=%q", got)
	}
}

type nodeBootstrapCounter struct {
	server *httptest.Server
	chunks int
}

func newNodeBootstrapCounter(t *testing.T, endpoint string, keys envelope.DerivedKeys, profile traffic.TrafficProfile) *nodeBootstrapCounter {
	t.Helper()
	counter := &nodeBootstrapCounter{}
	target, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	counter.server = httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		var carrierValue string
		switch profile.Request.Carrier.Type {
		case traffic.CarrierHeader:
			carrierValue = request.Header.Get(profile.Request.Carrier.FieldName)
		case traffic.CarrierCookie:
			cookie, cookieErr := request.Cookie(profile.Request.Carrier.FieldName)
			if cookieErr == nil {
				carrierValue = cookie.Value
			}
		case traffic.CarrierQuery:
			carrierValue = request.URL.Query().Get(profile.Request.Carrier.FieldName)
		}
		wire, err := hex.DecodeString(carrierValue)
		if profile.Request.Encoding == traffic.EncodingBase64URL {
			wire, err = base64.RawURLEncoding.DecodeString(carrierValue)
		}
		if err == nil {
			header, headerErr := envelope.DecodeHeader(wire)
			if headerErr == nil && header.Flags&envelope.FlagBootstrap != 0 {
				counter.chunks++
			}
		}
		proxy.ServeHTTP(response, request)
	}))
	t.Cleanup(counter.server.Close)
	return counter
}

func TestNodeGeneratedHostNonBodyBootstrapMatrix(t *testing.T) {
	for _, carrierType := range []string{traffic.CarrierHeader, traffic.CarrierCookie, traffic.CarrierQuery} {
		for _, encoding := range []string{traffic.EncodingHex, traffic.EncodingBase64URL} {
			t.Run(carrierType+"/"+encoding, func(t *testing.T) {
				profile := nodeNonBodyProfile(t, carrierType, encoding)
				endpoint, keys, stderr := startNodeProfileHost(t, profile)
				counter := newNodeBootstrapCounter(t, endpoint, keys, profile)
				unaryEchoWithProfile(t, counter.server.URL, keys, profile, []byte("non-body-multichunk"))
				if counter.chunks <= 1 {
					t.Fatalf("bootstrap chunks=%d, want multiple; stderr=%s", counter.chunks, stderr)
				}
				unaryEchoWithProfile(t, endpoint, keys, profile, []byte("non-body-after-bootstrap"))
			})
		}
	}
}

func TestNodeGeneratedHostBuiltinProfileBudget(t *testing.T) {
	for _, profile := range traffic.BuiltinTrafficProfiles() {
		for _, format := range []string{"cjs", "esm"} {
			t.Run(profile.ID+"/"+format, func(t *testing.T) {
				generateNodeHostWithProfile(t, format, profile)
			})
		}
	}
}

func stageCurrentNodeMux(t *testing.T, endpoint string, keys envelope.DerivedKeys, profile traffic.TrafficProfile) {
	t.Helper()
	muxPayload, err := os.ReadFile(filepath.Join("..", "..", "..", "connectors", "node", "mux", "node_mux_ext.js"))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(muxPayload)
	plain, err := ntlv.EncodeMap(map[string]any{"op": "transport_stage", "mux_payload": muxPayload, "mux_sha256": digest[:]})
	if err != nil {
		t.Fatal(err)
	}
	response := nodeUnaryExchange(t, endpoint, keys, profile, nil, plain)
	staged, _ := ntlv.GetBool(response, "stream_staged")
	if !staged {
		t.Fatalf("current Node stream extension stage response=%v", response)
	}
}

func TestNodeGeneratedHostInBandHTTPDuplexWireShape(t *testing.T) {
	profile := hookBuiltinTrafficProfileForTest(t, "nnep-json-api-v1")
	profile.Response.Headers = map[string]string{"X-Api-Result": "accepted"}
	var err error
	profile, err = profile.WithHash()
	if err != nil {
		t.Fatal(err)
	}
	endpoint, keys, stderr := startNodeProfileHost(t, profile)
	stageCurrentNodeMux(t, endpoint, keys, profile)
	target, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	var downlink atomic.Bool
	var badHeaders atomic.Bool
	var badBody atomic.Bool
	var badACK atomic.Bool
	var requests atomic.Int32
	observed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		for name := range req.Header {
			if strings.HasPrefix(strings.ToLower(name), "x-nnep-") {
				badHeaders.Store(true)
			}
		}
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
			return
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		if req.Header.Get("Content-Type") != profile.Request.ContentType || !json.Valid(body) {
			badBody.Store(true)
		}
		var encoded map[string]any
		if err := json.Unmarshal(body, &encoded); err != nil {
			t.Error(err)
			return
		}
		encodedWire, _ := encoded["data"].(string)
		wire, err := base64.RawURLEncoding.DecodeString(encodedWire)
		if err != nil {
			t.Error(err)
			return
		}
		header, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			t.Error(err)
			return
		}
		control, err := ntlv.DecodeMap(plain)
		if err != nil {
			t.Error(err)
			return
		}
		op, _ := ntlv.GetString(control, "op")
		if header.Flags&envelope.FlagDuplex == 0 {
			proxy.ServeHTTP(w, req)
			return
		}
		if header.Flags != envelope.FlagDuplex || (op != "duplex_down" && op != "duplex_up") {
			t.Errorf("unexpected duplex control header=%+v op=%q", header, op)
		}
		if op == "duplex_down" {
			downlink.Store(true)
		}
		if op == "duplex_up" {
			recorder := httptest.NewRecorder()
			proxy.ServeHTTP(recorder, req)
			response := recorder.Result()
			defer response.Body.Close()
			body, readErr := io.ReadAll(response.Body)
			if readErr != nil || response.Header.Get("Content-Type") != "application/json" {
				badACK.Store(true)
			}
			ackWire, decodeErr := (traffic.HTTPFrameCodec{Profile: profile}).DecodeResponse(traffic.FrameResponse{StatusCode: response.StatusCode, Headers: response.Header, Body: body})
			if decodeErr != nil {
				badACK.Store(true)
			} else if ackHeader, ackPlain, unpackErr := envelope.UnpackFrame(keys, ackWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())}); unpackErr != nil || ackHeader.Flags != envelope.FlagResponse|envelope.FlagDuplex || ackHeader.TraceID != header.TraceID {
				badACK.Store(true)
			} else if ack, mapErr := ntlv.DecodeMap(ackPlain); mapErr != nil {
				badACK.Store(true)
			} else if status, _ := ntlv.GetString(ack, "status"); status != "ok" {
				badACK.Store(true)
			}
			for key, values := range response.Header {
				for _, value := range values {
					w.Header().Add(key, value)
				}
			}
			w.WriteHeader(response.StatusCode)
			_, _ = w.Write(body)
			return
		}
		proxy.ServeHTTP(w, req)
	}))
	t.Cleanup(observed.Close)
	proxy.ModifyResponse = func(response *http.Response) error {
		if !downlink.CompareAndSwap(true, false) {
			return nil
		}
		if response.Header.Get("Content-Type") != "text/event-stream" || response.Header.Get("Cache-Control") != "no-store, no-transform" || response.Header.Get("X-Accel-Buffering") != "no" || response.Header.Get("X-Api-Result") != "accepted" || response.Header.Get("Content-Length") != "" {
			t.Errorf("unexpected SSE response headers=%v", response.Header)
		}
		for name := range response.Header {
			if strings.HasPrefix(strings.ToLower(name), "x-nnep-") {
				badHeaders.Store(true)
			}
		}
		return nil
	}
	sess := newNodeSessionWithProfile(t, observed.URL, keys, profile)
	if _, err := sess.UpgradeTransport(context.Background(), handshake.TransportHTTPDuplex); err != nil {
		t.Fatalf("dial observed HTTPDuplex: %v stderr=%s", err, stderr)
	}
	verifyNodeEchoStream(t, sess, handshake.TransportHTTPDuplex, "observed-json-http-duplex")
	if badHeaders.Load() || badBody.Load() || badACK.Load() || requests.Load() < 3 {
		t.Fatalf("wire shape bad_headers=%t bad_body=%t bad_ack=%t requests=%d", badHeaders.Load(), badBody.Load(), badACK.Load(), requests.Load())
	}
}

func TestNodeGeneratedHostInBandHTTPDuplex(t *testing.T) {
	jsonProfile := hookBuiltinTrafficProfileForTest(t, "nnep-json-api-v1")
	jsonProfile.Response.Headers = map[string]string{"X-Api-Result": "accepted"}
	var err error
	jsonProfile, err = jsonProfile.WithHash()
	if err != nil {
		t.Fatal(err)
	}
	profiles := []traffic.TrafficProfile{traffic.DefaultTrafficProfile(), jsonProfile}
	for _, encoding := range []string{traffic.EncodingBase64, traffic.EncodingBase64URL, traffic.EncodingHex} {
		profile := traffic.DefaultTrafficProfile()
		profile.Response.Encoding = encoding
		profile, err = profile.WithHash()
		if err != nil {
			t.Fatal(err)
		}
		profiles = append(profiles, profile)
	}
	for _, format := range []string{"cjs", "esm"} {
		for _, profile := range profiles {
			t.Run(format+"/"+profile.ID+"/"+profile.Response.Encoding, func(t *testing.T) {
				filename, keys := generateNodeHostWithProfile(t, format, profile)
				var importLine string
				if format == "cjs" {
					importLine = fmt.Sprintf("import {createRequire} from 'node:module';const require=createRequire(import.meta.url);const mw=require(%q);", filename)
				} else {
					importLine = fmt.Sprintf("import mw from %q;", nodeESMImportURL(filename))
				}
				server := fmt.Sprintf(`import http from 'node:http';
%s
const server=http.createServer();
mw.install(server);
server.listen(0,'127.0.0.1',()=>process.stdout.write('READY:'+server.address().port+'\n'));
`, importLine)
				port, stderr := startNodeServer(t, server)
				endpoint := "http://127.0.0.1:" + port + "/api/sync"
				sess := newNodeSessionWithProfile(t, endpoint, keys, profile)
				if _, err := sess.Handshake(context.Background()); err != nil {
					t.Fatalf("bootstrap Node host: %v stderr=%s", err, stderr)
				}
				stageCurrentNodeMux(t, endpoint, keys, profile)
				if _, err := sess.UpgradeTransport(context.Background(), handshake.TransportHTTPDuplex); err != nil {
					t.Fatalf("dial in-band HTTPDuplex: %v stderr=%s", err, stderr)
				}
				verifyNodeEchoStream(t, sess, handshake.TransportHTTPDuplex, "in-band-http-duplex-"+format+"-"+profile.ID+"-"+profile.Response.Encoding)
			})
		}
	}
}

func TestNodeGeneratedHostHTTPDuplex(t *testing.T) {
	filename, keys := generateNodeHost(t, "cjs")
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("X-Downstream", "reached")
		_, _ = fmt.Fprintf(w, "%s:%s", req.Method, body)
	}))
	defer backend.Close()
	server := fmt.Sprintf(`import http from 'node:http';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const mw = require(%q);
const next = (req, res) => {
  const chunks=[];
  req.on('data',(chunk)=>chunks.push(chunk));
  req.on('end',()=>{
    const request=http.request(%q+req.url,{method:req.method,headers:req.headers},(upstream)=>{
      res.setHeader('X-Downstream',upstream.headers['x-downstream']);
      res.end();
    });
    request.on('error',(err)=>{res.writeHead(502);res.end(err.message);});
    request.end(Buffer.concat(chunks));
  });
};
const server = http.createServer();
mw.install(server, next);
server.listen(0, '127.0.0.1', () => process.stdout.write('READY:' + server.address().port + '\n'));
`, filename, backend.URL)
	port, stderr := startNodeServer(t, server)
	endpoint := "http://127.0.0.1:" + port + "/"
	sess := newNodeSession(t, endpoint, keys)
	caps, err := sess.Capabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !caps.Capabilities.WebSocketUpgrade || caps.Capabilities.HTTP2Trailers || !caps.Capabilities.ChunkedStreaming {
		t.Fatalf("HTTP/1 stream capabilities mismatch: %+v", caps.Capabilities)
	}
	if _, err := sess.UpgradeTransport(context.Background(), handshake.TransportWebSocket); err != nil {
		t.Fatalf("stage WebSocket: %v stderr=%s", err, stderr)
	}
	verifyNodeEchoStream(t, sess, handshake.TransportWebSocket, "middleware-websocket")
	if err := sess.DowngradeTransport(context.Background()); err != nil {
		t.Fatal(err)
	}
	duplexSession := newNodeSession(t, endpoint, keys)
	if _, err := duplexSession.UpgradeTransport(context.Background(), handshake.TransportHTTPDuplex); err != nil {
		t.Fatalf("stage HTTPDuplex: %v stderr=%s", err, stderr)
	}
	verifyNodeEchoStream(t, duplexSession, handshake.TransportHTTPDuplex, "http-duplex-echo")

	response, err := http.Post(endpoint, "text/plain", strings.NewReader("ordinary-request"))
	if err != nil {
		t.Fatalf("ordinary request: %v stderr=%s", err, stderr)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.Header.Get("X-Downstream") == "reached" || !strings.HasPrefix(response.Header.Get("Content-Type"), "application/octet-stream") || string(body) != `{"status":"ok"}` {
		t.Fatalf("ordinary request fallback: headers=%v body=%q", response.Header, body)
	}
}

func TestNodeGeneratedHostNativeHTTP2RequestDispatch(t *testing.T) {
	filename, keys := generateNodeHost(t, "esm")
	server := fmt.Sprintf(`import http2 from 'node:http2';
import mw from %q;
const server = http2.createServer((req, res) => res.end('http2-downstream'));
mw.install(server);
server.listen(0, '127.0.0.1', () => process.stdout.write('READY:' + server.address().port + '\n'));
`, nodeESMImportURL(filename))
	port, stderr := startNodeServer(t, server)
	endpoint := "http://127.0.0.1:" + port + "/"
	client := &http.Client{Transport: &http2.Transport{AllowHTTP: true, DialTLSContext: func(ctx context.Context, network, address string, _ *tls.Config) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:"+port)
	}}}
	defer client.CloseIdleConnections()
	unaryEchoH2(t, client, endpoint, keys, []byte("http2-unary"))
	stageNodeH2(t, client, endpoint, keys)

	transport := openNodeH2CGRPC(t, client, endpoint, keys, stderr)
	stream, err := transport.OpenStream(context.Background(), "echo", map[string]any{})
	if err != nil {
		t.Fatalf("open native HTTP/2 gRPC stream: %v stderr=%s", err, stderr.String())
	}
	verifyMuxEcho(t, stream, "native-http2-grpc-echo")

	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "http2-downstream" {
		t.Fatalf("native HTTP/2 downstream: %q", body)
	}
}

func stageNodeH2(t *testing.T, client *http.Client, endpoint string, keys envelope.DerivedKeys) {
	t.Helper()
	muxPayload, err := os.ReadFile(filepath.Join("..", "..", "..", "connectors", "node", "mux", "node_mux_ext.js"))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(muxPayload)
	plain, err := ntlv.EncodeMap(map[string]any{"op": "transport_stage", "mux_payload": muxPayload, "mux_sha256": digest[:]})
	if err != nil {
		t.Fatal(err)
	}
	response := unaryRequestH2(t, client, endpoint, keys, plain)
	staged, ok := ntlv.GetBool(response, "stream_staged")
	if !ok || !staged {
		t.Fatalf("native HTTP/2 stage response=%v", response)
	}
	capabilities, ok := ntlv.GetMap(response, "capabilities")
	if !ok {
		t.Fatal("native HTTP/2 stage omitted capabilities")
	}
	http2Trailers, _ := ntlv.GetBool(capabilities, "http2_trailers")
	if !http2Trailers {
		t.Fatalf("native HTTP/2 capabilities=%v", capabilities)
	}
}

func unaryRequestH2(t *testing.T, client *http.Client, endpoint string, keys envelope.DerivedKeys, plain []byte) map[string]any {
	t.Helper()
	endpointID := envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{})
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		t.Fatal(err)
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		t.Fatal(err)
	}
	header := envelope.Header{Mode: envelope.ModeUnaryRPC, EndpointID: endpointID, Nonce: nonce, TraceID: traceID}
	wire, err := envelope.PackFrame(keys, header, plain)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	exchange := func(ctx context.Context, requestWire []byte) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(requestWire))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		response, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		responseWire, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil {
			return nil, err
		}
		if response.ProtoMajor != 2 {
			t.Fatalf("Unary protocol=%s, want HTTP/2", response.Proto)
		}
		return responseWire, nil
	}
	responseWire, err := exchange(ctx, wire)
	if err != nil {
		t.Fatal(err)
	}
	responseHeader, challengePlain, err := envelope.UnpackFrame(keys, responseWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatal(err)
	}
	if responseHeader.Flags == bootstrap.FlagChallenge {
		challenge, ok := bootstrap.ParseChallenge(challengePlain)
		if !ok {
			t.Fatal("invalid HTTP/2 bootstrap challenge")
		}
		responseWire, err = bootstrap.StageOrInline(ctx, bootstrap.StageRequest{
			Exchange:       exchange,
			Keys:           keys,
			EndpointID:     endpointID,
			Profile:        traffic.DefaultTrafficProfile(),
			Challenge:      challenge,
			OriginalPlain:  plain,
			OriginalHeader: header,
			Now:            time.Now,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	_, decoded, err := envelope.UnpackFrame(keys, responseWire, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil {
		t.Fatal(err)
	}
	result, err := ntlv.DecodeMap(decoded)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func unaryEchoH2(t *testing.T, client *http.Client, endpoint string, keys envelope.DerivedKeys, payload []byte) {
	t.Helper()
	plain, err := ntlv.EncodeMap(map[string]any{"op": "echo", "data": payload})
	if err != nil {
		t.Fatal(err)
	}
	result := unaryRequestH2(t, client, endpoint, keys, plain)
	got, ok := ntlv.GetBytes(result, "data")
	if !ok || !bytes.Equal(got, payload) {
		t.Fatalf("native HTTP/2 Unary echo mismatch: got %q, want %q", got, payload)
	}
}

func TestNodeGeneratedHostRejectsInvalidDuplexUplinkWith403(t *testing.T) {
	profile := hookBuiltinTrafficProfileForTest(t, "nnep-json-api-v1")
	endpoint, keys, stderr := startNodeProfileHost(t, profile)
	sess := newNodeSessionWithProfile(t, endpoint, keys, profile)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := sess.UpgradeTransport(ctx, handshake.TransportHTTPDuplex); err != nil {
		t.Fatalf("UpgradeTransport: %v stderr=%s", err, stderr)
	}
	endpointID := envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{})
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		t.Fatal(err)
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		t.Fatal(err)
	}
	plain, err := ntlv.EncodeMap(map[string]any{
		"op":      "duplex_up",
		"channel": "ffffffffffffffffffffffffffffffff",
		"frames":  []any{[]byte("invalid-inner")},
	})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := envelope.PackFrame(keys, envelope.Header{
		Mode: envelope.ModeUnaryRPC, Flags: envelope.FlagDuplex,
		EndpointID: endpointID, Nonce: nonce, TraceID: traceID,
	}, plain)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := (traffic.HTTPFrameCodec{Profile: profile}).EncodeRequest(wire, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, encoded.Method, endpoint, bytes.NewReader(encoded.Body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range encoded.Headers {
		req.Header.Set(k, v)
	}
	if encoded.ContentType != "" {
		req.Header.Set("Content-Type", encoded.ContentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unknown channel duplex_up status=%d body=%q, want 403 (must not reach business)", resp.StatusCode, body)
	}
	if strings.Contains(string(body), "business") {
		t.Fatalf("unknown channel duplex_up fell through to business handler: body=%q", body)
	}
}

func TestNodeGeneratedHostResponseGuardsAndBodyEdgeCases(t *testing.T) {
	filename, keys := generateNodeHost(t, "cjs")
	server := fmt.Sprintf(`import http from 'node:http';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const mw = require(%q);
const server = http.createServer((req, res) => {
  if (req.url === '/pre-sent') {
    res.writeHead(202, { 'Content-Type': 'text/plain' });
    res.write('early:');
    Promise.resolve(mw(req, res, () => {
      res.write('should-not-run');
    })).then(() => {
      if (!res.writableEnded) res.end('done');
    }).catch((err) => {
      process.stderr.write('PRE_SENT_ERR:' + err.message + '\n');
    });
    return;
  }
  if (req.url === '/utf8-encoding') {
    req.setEncoding('utf8');
  }
  Promise.resolve(mw(req, res, () => {
    const chunks = [];
    req.on('data', (chunk) => chunks.push(Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk)));
    req.on('end', () => {
      res.writeHead(200, { 'Content-Type': 'text/plain' });
      res.end('biz:' + Buffer.concat(chunks).toString('utf8'));
    });
  })).catch((err) => {
    process.stderr.write('MW_ERR:' + err.message + '\n');
  });
});
server.listen(0, '127.0.0.1', () => process.stdout.write('READY:' + server.address().port + '\n'));
`, filename)
	port, stderr := startNodeServer(t, server)
	endpoint := "http://127.0.0.1:" + port

	// 1. Client resets TCP connection mid-body (aborted/close path in nnBody).
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetLinger(0)
	}
	if _, err := io.WriteString(conn, "POST / HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/octet-stream\r\nContent-Length: 4096\r\n\r\npartial-body"); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()

	// 2. Response with headers already sent before middleware miss must not throw ERR_HTTP_HEADERS_SENT.
	resp, err := http.Post(endpoint+"/pre-sent", "text/plain", strings.NewReader("ordinary"))
	if err != nil {
		t.Fatalf("pre-sent request: %v stderr=%s", err, stderr)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusAccepted || string(body) != "early:" {
		t.Fatalf("pre-sent response status=%d body=%q stderr=%s", resp.StatusCode, body, stderr)
	}

	// 3. Request with req.setEncoding('utf8') producing string chunks must not throw and must replay cleanly.
	resp, err = http.Post(endpoint+"/utf8-encoding", "application/octet-stream", strings.NewReader("hello-utf8-body"))
	if err != nil {
		t.Fatalf("utf8 request: %v stderr=%s", err, stderr)
	}
	body, err = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || string(body) != "biz:hello-utf8-body" {
		t.Fatalf("utf8 replay status=%d body=%q stderr=%s", resp.StatusCode, body, stderr)
	}

	// 4. Subsequent normal NNEP Unary echo still succeeds cleanly.
	unaryEcho(t, endpoint+"/", keys, []byte("after-edge-cases"))
	if stderr.Len() > 0 {
		t.Fatalf("unexpected stderr: %s", stderr)
	}
}

func TestNodeGeneratedHostServerCloseCleansActiveSessions(t *testing.T) {
	filename, keys := generateNodeHost(t, "cjs")
	server := fmt.Sprintf(`import http from 'node:http';
import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const mw = require(%q);
const server = http.createServer((req, res) => {
  if (req.url === '/__shutdown') {
    res.writeHead(200, { 'Connection': 'close' });
    res.end('closing');
    setImmediate(() => {
      server.close(() => {
        process.stdout.write('SERVER_CLOSED\n');
        process.exit(0);
      });
    });
    return;
  }
  res.writeHead(200);
  res.end('ok');
});
mw.install(server);
server.listen(0, '127.0.0.1', () => process.stdout.write('READY:' + server.address().port + '\n'));
`, filename)

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "server.mjs")
	if err := os.WriteFile(path, []byte(server), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, path)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	reader := bufio.NewReader(stdout)
	var port string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("startup failed: %v stderr=%s", err, stderr)
		}
		if strings.HasPrefix(line, "READY:") {
			port = strings.TrimSpace(strings.TrimPrefix(line, "READY:"))
			break
		}
	}

	endpoint := "http://127.0.0.1:" + port + "/"
	sess := newNodeSession(t, endpoint, keys)
	if _, err := sess.UpgradeTransport(ctx, handshake.TransportHTTPDuplex); err != nil {
		t.Fatalf("UpgradeTransport: %v stderr=%s", err, stderr)
	}
	verifyNodeEchoStream(t, sess, handshake.TransportHTTPDuplex, "before-close")

	// Trigger graceful server.close() while SSE downlink is active.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get("http://127.0.0.1:" + port + "/__shutdown")
	if err != nil {
		t.Fatalf("shutdown request: %v stderr=%s", err, stderr)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	// Wait for SERVER_CLOSED well before the 60s mux idle timeout.
	doneCh := make(chan error, 1)
	go func() {
		for {
			line, readErr := reader.ReadString('\n')
			if strings.TrimSpace(line) == "SERVER_CLOSED" {
				doneCh <- nil
				return
			}
			if readErr != nil {
				doneCh <- readErr
				return
			}
		}
	}()
	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("server did not close cleanly: %v stderr=%s", err, stderr)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("server.close() hung with active HTTPDuplex session; stderr=%s", stderr)
	}
	if stderr.Len() > 0 {
		t.Fatalf("unexpected stderr on shutdown: %s", stderr)
	}
}

func TestNodeMuxErrorResilienceAndDrainBackpressure(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	connectorPath, err := filepath.Abs(filepath.Join("..", "..", "..", "connectors", "node", "NoOneConnector.js"))
	if err != nil {
		t.Fatal(err)
	}
	muxPath, err := filepath.Abs(filepath.Join("..", "..", "..", "connectors", "node", "mux", "node_mux_ext.js"))
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`'use strict';
const assert = require('assert');
const crypto = require('crypto');
const fs = require('fs');
const http = require('http');
const net = require('net');
const { NoOneConnector, packFrame, encodeMap } = require(%q);

const psk = Buffer.alloc(32, 0x42);
const conn = new NoOneConnector(psk);
const muxPayload = fs.readFileSync(%q);
const muxHash = crypto.createHash('sha256').update(muxPayload).digest();
const stageRes = conn.transportStage({ mux_payload: muxPayload, mux_sha256: muxHash });
assert.strictEqual(stageRes.status, 'ok');
const bridge = conn.streamBridge;

function makeAuthHeader() {
  const nonce = Buffer.alloc(12);
  nonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
  crypto.randomBytes(8).copy(nonce, 4);
  const wire = packFrame(conn.keys, conn.endpointID, 1, 0, nonce, crypto.randomBytes(16), 0, encodeMap({ ver: 2 }));
  return wire.toString('base64url');
}

async function testGRPCAndSSEErrorResilience() {
  const server = http.createServer((req, res) => {
    if (req.url === '/sse-duplex') {
      const chunks = [];
      req.on('data', (c) => chunks.push(c));
      req.on('end', () => {
        bridge.handleDuplexFrame(Buffer.concat(chunks), req, res, { carrier: 'raw_body', encoding: 'base64url', headers: {}, status: 200 });
      });
      return;
    }
    bridge.handleHTTP(req, res).catch(() => {});
  });
  conn.attachServer(server);
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const port = server.address().port;

  // 1. Open a real gRPC-Web stream and abruptly reset the socket mid-request.
  await new Promise((resolve, reject) => {
    const sock = net.createConnection(port, '127.0.0.1', () => {
      sock.write(
        'POST / HTTP/1.1\r\n' +
        'Host: 127.0.0.1\r\n' +
        'Content-Type: application/grpc-web+nnep\r\n' +
        'X-NNEP-Upgrade: ' + makeAuthHeader() + '\r\n' +
        'Transfer-Encoding: chunked\r\n\r\n'
      );
    });
    sock.once('data', () => {
      sock.resetAndDestroy ? sock.resetAndDestroy() : sock.destroy();
      resolve();
    });
    sock.once('error', reject);
  });

  await new Promise((resolve) => setTimeout(resolve, 100));
  assert.strictEqual(bridge.sessions.size, 0, 'gRPC session leaked after abrupt reset');

  // 2. Open a real HTTPDuplex SSE downlink and abruptly reset the TCP socket.
  const nonce = Buffer.alloc(12);
  nonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
  crypto.randomBytes(8).copy(nonce, 4);
  const channel = crypto.randomBytes(16).toString('hex');
  const duplexWire = packFrame(conn.keys, conn.endpointID, 0, 64, nonce, crypto.randomBytes(16), 0, encodeMap({ op: 'duplex_down', channel }));
  await new Promise((resolve, reject) => {
    const sock = net.createConnection(port, '127.0.0.1', () => {
      const head = Buffer.from(
        'POST /sse-duplex HTTP/1.1\r\n' +
        'Host: 127.0.0.1\r\n' +
        'Content-Type: application/octet-stream\r\n' +
        'Content-Length: ' + duplexWire.length + '\r\n\r\n'
      );
      sock.write(Buffer.concat([head, duplexWire]));
    });
    sock.once('data', () => {
      assert.strictEqual(bridge.sessions.size, 1, 'SSE session should be active before reset');
      sock.resetAndDestroy ? sock.resetAndDestroy() : sock.destroy();
      resolve();
    });
    sock.once('error', reject);
  });

  await new Promise((resolve) => setTimeout(resolve, 100));
  assert.strictEqual(bridge.sessions.size, 0, 'SSE session leaked after abrupt TCP reset');

  await new Promise((resolve) => server.close(resolve));
  assert.strictEqual(conn.streamEngine, null, 'server close should unstage streamEngine');
}

async function testDrainBackpressureOverRealTCP() {
  // Re-stage after previous server.close() unstaged it.
  const restage = conn.transportStage({ mux_payload: muxPayload, mux_sha256: muxHash });
  assert.strictEqual(restage.status, 'ok');
  const activeBridge = conn.streamBridge;

  // Create a real loopback TCP socket pair where client pauses reading to trigger kernel backpressure.
  let serverSocket;
  const tcpServer = net.createServer((sock) => { serverSocket = sock; });
  await new Promise((resolve) => tcpServer.listen(0, '127.0.0.1', resolve));
  const clientSocket = net.createConnection(tcpServer.address().port, '127.0.0.1');
  await new Promise((resolve) => clientSocket.once('connect', resolve));
  while (!serverSocket) await new Promise((resolve) => setTimeout(resolve, 5));

  clientSocket.pause();
  const transport = new activeBridge.WebSocketTransport(serverSocket);
  const session = activeBridge.openMux(crypto.randomBytes(16).toString('hex'), transport);
  const traceID = crypto.randomBytes(16);
  const stream = new activeBridge.MuxStream(session, 1, traceID, 'echo', {});
  stream.sendWindow = 8 * 1024 * 1024;
  session.streams.set(1, stream);

  let sawBackpressure = false;
  let drainResumed = false;
  const totalPayload = Buffer.alloc(6 * 1024 * 1024, 0x5a);
  const writePromise = stream.write(totalPayload).then(() => { drainResumed = true; });

  // Poll until backpressure engages while client is paused.
  const deadline = Date.now() + 3000;
  while (Date.now() < deadline) {
    if (transport.isBackpressured()) {
      sawBackpressure = true;
      break;
    }
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  assert.strictEqual(sawBackpressure, true, 'expected real TCP socket write backpressure');
  assert.strictEqual(drainResumed, false, 'stream.write must pause while transport is backpressured');

  // Resume client reading and verify all frames drain and stream.write completes.
  const expectedMinBytes = totalPayload.length;
  let receivedBytes = 0;
  let resolveAllReceived;
  const allReceived = new Promise((resolve) => { resolveAllReceived = resolve; });
  clientSocket.on('data', (chunk) => {
    receivedBytes += chunk.length;
    if (receivedBytes >= expectedMinBytes) resolveAllReceived();
  });
  clientSocket.resume();

  await writePromise;
  assert.strictEqual(drainResumed, true);
  assert.strictEqual(transport.isBackpressured(), false);
  let waitTimer;
  try {
    await Promise.race([
      allReceived,
      new Promise((_, reject) => {
        waitTimer = setTimeout(() => reject(new Error('timed out waiting for framed bytes: ' + receivedBytes)), 5000);
      }),
    ]);
  } finally {
    clearTimeout(waitTimer);
  }

  session.close();
  clientSocket.destroy();
  await new Promise((resolve) => tcpServer.close(resolve));
  assert.ok(receivedBytes > expectedMinBytes, 'expected all framed bytes to arrive: ' + receivedBytes);
}

(async () => {
  await testGRPCAndSSEErrorResilience();
  await testDrainBackpressureOverRealTCP();
  process.stdout.write('MUX_RESILIENCE_OK\n');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`, connectorPath, muxPath)

	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "verify_mux_resilience.js")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, scriptPath).CombinedOutput()
	if err != nil {
		t.Fatalf("verify_mux_resilience failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "MUX_RESILIENCE_OK") {
		t.Fatalf("unexpected output: %s", out)
	}
}
