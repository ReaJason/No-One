//go:build interop

package interop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/dbmanager"
	"noone/internal/diag"
	"noone/internal/fsmanager"
)

type PluginStepFrame struct {
	Name    string `json:"name"`
	WireHex string `json:"wire_hex"`
}

type PluginInteropFixture struct {
	RuntimeFamily string            `json:"runtime_family"`
	Keys          any               `json:"keys"`
	Frames        any               `json:"frames"`
	Steps         []PluginStepFrame `json:"steps"`
}

type PluginInteropOutput struct {
	RuntimeName string            `json:"runtime_name"`
	Responses   map[string]string `json:"responses"`
}

const (
	testSecretEnvKey = "TEST_DB_SECRET"
	testSecretEnvVal = "super-secret-password-999"
)

func writeInteropJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func pluginRequest(pluginID, version string, payload []byte, cache bool, args map[string]any) map[string]any {
	request := map[string]any{
		"op": "plugin_exec", "plugin_id": pluginID, "plugin_ver": version,
		"args": args, "cache": cache,
	}
	if len(payload) > 0 {
		request["payload"] = payload
		digest := sha256.Sum256(payload)
		request["sha256"] = digest[:]
	}
	return request
}

func buildDotNetPluginFixture(t *testing.T, kvV1, kvV2, faultThrow, faultBadAbi, diagPayload []byte) PluginInteropFixture {
	t.Helper()
	vectors, keys := goldenVectors(t)
	var sequence uint64
	pack := func(name string, request map[string]any) PluginStepFrame {
		sequence++
		plain, err := ntlv.EncodeMap(request)
		if err != nil {
			t.Fatalf("EncodeMap(%s): %v", name, err)
		}
		var nonce [envelope.NonceSize]byte
		binary.BigEndian.PutUint32(nonce[:4], vectors.Frames.TimestampUnix)
		binary.BigEndian.PutUint64(nonce[4:], sequence)
		var trace [envelope.TraceIDSize]byte
		binary.BigEndian.PutUint64(trace[8:], sequence)
		wire, err := envelope.PackFrame(keys, envelope.Header{
			Mode: envelope.ModeUnaryRPC, EndpointID: envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{}),
			Nonce: nonce, TraceID: trace,
		}, plain)
		if err != nil {
			t.Fatalf("PackFrame(%s): %v", name, err)
		}
		return PluginStepFrame{Name: name, WireHex: hex.EncodeToString(wire)}
	}
	echoArgs := map[string]any{"msg": "NNEP2 Map", "nested": map[string]any{"values": []any{int32(1), int64(9007199254740991), true}}}
	badDigest := sha256.Sum256(kvV1)
	badDigest[0] ^= 0xff
	steps := []PluginStepFrame{
		pack("stageless_echo", pluginRequest("test.kv_echo", "1.0", kvV1, false, echoArgs)),
		pack("list_after_stageless", map[string]any{"op": "plugin_list"}),
		pack("load_v1", map[string]any{"op": "plugin_load", "plugin_id": "test.kv_echo", "plugin_ver": "1.0", "payload": kvV1}),
		pack("exec_v1_first", pluginRequest("test.kv_echo", "1.0", nil, true, echoArgs)),
		pack("exec_v1_second", pluginRequest("test.kv_echo", "1.0", nil, true, echoArgs)),
		pack("hot_reload_v2", pluginRequest("test.kv_echo", "2.0", kvV2, true, echoArgs)),
		pack("exec_v2", pluginRequest("test.kv_echo", "2.0", nil, true, echoArgs)),
		pack("list_after_v2", map[string]any{"op": "plugin_list"}),
		pack("unload_v2", map[string]any{"op": "plugin_unload", "plugin_id": "test.kv_echo"}),
		pack("exec_after_unload", pluginRequest("test.kv_echo", "2.0", nil, true, echoArgs)),
		pack("fault_digest_mismatch", map[string]any{"op": "plugin_load", "plugin_id": "test.bad_sha", "plugin_ver": "1.0", "payload": kvV1, "sha256": badDigest[:]}),
		pack("fault_invalid_id", pluginRequest("../bad", "1.0", kvV1, false, nil)),
		pack("fault_throw", pluginRequest("fault.throw", "1.0", faultThrow, false, nil)),
		pack("fault_bad_abi", pluginRequest("fault.bad_abi", "1.0", faultBadAbi, false, nil)),
		pack("ping_after_fault", map[string]any{"op": "ping"}),
		pack("diag_load_exec_basic", pluginRequest(diag.DiagPluginID, diag.DiagPluginVersion, diagPayload, true, map[string]any{"scope": "basic"})),
		pack("diag_exec_handshake", pluginRequest(diag.DiagPluginID, diag.DiagPluginVersion, nil, true, map[string]any{"scope": "handshake"})),
		pack("diag_exec_full", pluginRequest(diag.DiagPluginID, diag.DiagPluginVersion, nil, true, map[string]any{"scope": "full"})),
		pack("diag_exec_custom", pluginRequest(diag.DiagPluginID, diag.DiagPluginVersion, nil, true, map[string]any{"scope": "custom", "sections": []any{"memory", "process"}})),
		pack("unload_all", map[string]any{"op": "plugin_unload", "plugin_id": "*"}),
	}
	return PluginInteropFixture{RuntimeFamily: "dotnet", Keys: vectors.Keys, Frames: vectors.Frames, Steps: steps}
}

func TestGeneratePluginFixtures(t *testing.T) {
	testPlugins := filepath.Join(interopWorkDir(), "test-plugins")
	mustRead := func(path string) []byte {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Skipf("test plugin is unavailable: %v", err)
		}
		return data
	}
	if err := os.MkdirAll(testdataDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	fixture := buildDotNetPluginFixture(t,
		mustRead(filepath.Join(testPlugins, "KvEchoV1.dll")), mustRead(filepath.Join(testPlugins, "KvEchoV2.dll")),
		mustRead(filepath.Join(testPlugins, "FaultThrow.dll")), mustRead(filepath.Join(testPlugins, "FaultBadAbi.dll")),
		mustRead(filepath.Join(repoRoot(), "internal", "assets", "dist", "plugins", "DiagSysInfoPlugin.dll")),
	)
	writeInteropJSON(t, filepath.Join(testdataDir(), "plugin_fixture_dotnet.json"), fixture)
}

func TestGenerateGoldenVectorPluginInputs(t *testing.T) {
	if err := os.MkdirAll(testdataDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, runtime := range []string{"php", "asp"} {
		source := filepath.Join(testdataDir(), "vectors.json")
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatalf("read golden vectors: %v", err)
		}
		path := filepath.Join(testdataDir(), "plugin_fixture_"+runtime+".json")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func verifyPluginOutput(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if strictInteropMode() {
			t.Fatalf("required plugin interop output file %s not generated (NOONE_STRICT_INTEROP=1)", path)
		}
		t.Skipf("plugin output file %s not generated yet", path)
	}
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var output PluginInteropOutput
	if err := json.Unmarshal(raw, &output); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	vectors, keys := goldenVectors(t)
	responses := make(map[string]map[string]any, len(output.Responses))
	for name, wireHex := range output.Responses {
		_, response := unpackResponse(t, output.RuntimeName, keys, vectors.Frames.TimestampUnix, wireHex)
		responses[name] = response
	}
	requireStep := func(name string) map[string]any {
		response, ok := responses[name]
		if !ok {
			t.Fatalf("[%s] missing response %q", output.RuntimeName, name)
		}
		return response
	}
	requireOK := func(name string) map[string]any {
		response := requireStep(name)
		if status, _ := ntlv.GetString(response, "status"); status != "ok" {
			t.Fatalf("[%s] %s failed: %v", output.RuntimeName, name, response)
		}
		return response
	}
	requireData := func(name string) map[string]any {
		data, ok := ntlv.GetMap(requireOK(name), "data")
		if !ok {
			t.Fatalf("[%s] %s response data missing: %v", output.RuntimeName, name, requireStep(name))
		}
		return data
	}
	requireError := func(name, code string) {
		response := requireStep(name)
		actual, _ := ntlv.GetString(response, "error_code")
		status, _ := ntlv.GetString(response, "status")
		if status != "error" || actual != code {
			t.Fatalf("[%s] %s: status=%q error_code=%q want=%q response=%v", output.RuntimeName, name, status, actual, code, response)
		}
	}

	stageless := requireData("stageless_echo")
	if value, _ := ntlv.GetString(stageless, "ver"); value != "1.0" {
		t.Fatalf("stageless echo mismatch: %v", stageless)
	}
	first := requireData("exec_v1_first")
	second := requireData("exec_v1_second")
	if value, _ := ntlv.GetInt64(first, "invocations"); value != 1 {
		t.Fatalf("first invocation mismatch: %v", first)
	}
	if value, _ := ntlv.GetInt64(second, "invocations"); value != 2 {
		t.Fatalf("second invocation mismatch: %v", second)
	}
	if value, _ := ntlv.GetString(requireData("hot_reload_v2"), "ver"); value != "2.0" {
		t.Fatal("hot reload did not execute v2")
	}
	requireError("exec_after_unload", "plugin_not_staged")
	requireError("fault_digest_mismatch", "load_failed")
	requireError("fault_invalid_id", "invalid_plugin_id")
	requireError("fault_throw", "exec_failed")
	requireError("fault_bad_abi", "abi_mismatch")
	if pong, _ := ntlv.GetString(requireOK("ping_after_fault"), "pong"); pong != "1" {
		t.Fatal("connector did not survive plugin faults")
	}
	for _, scope := range []string{"basic", "handshake", "full", "custom"} {
		step := "diag_exec_" + scope
		if scope == "basic" {
			step = "diag_load_exec_basic"
		}
		data := requireData(step)
		if value, _ := ntlv.GetString(data, "data"); !strings.Contains(value, `"language":"dotnet"`) {
			t.Fatalf("%s diagnostic response mismatch: %v", step, data)
		}
	}
	t.Logf("[%s] verified %d NNEP/2.0 plugin lifecycle and negative responses", output.RuntimeName, len(responses))
}

func TestVerifyPluginDotNetInterop(t *testing.T) {
	verifyPluginOutput(t, filepath.Join(testdataDir(), "plugin_out_dotnet.json"))
}

type nodeBridge struct {
	command *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.ReadCloser
	lines   chan string
	errors  chan error
	done    chan struct{}
	address string
}

func startNodeBridge(t *testing.T) *nodeBridge {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		if strictInteropMode() {
			t.Fatalf("node not available: %v", err)
		}
		t.Skip("node not available")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	const bridge = `
const http = require('http');
const { NoOneConnector } = require('./connectors/node/NoOneConnector.js');
const connector = new NoOneConnector(Buffer.from(process.env.NNEP_PSK, 'hex'), Buffer.from(process.env.NNEP_BASE, 'hex'), Buffer.alloc(4), { websocketUpgrade: true, chunkedStreaming: true });
const server = http.createServer((req, res) => {
  const chunks = [];
  req.on('data', chunk => chunks.push(chunk));
  req.on('end', async () => {
    const body = Buffer.concat(chunks);
    let response;
    try {
      response = await connector.handleInboundFrameAsync(body);
    } catch (error) {
      res.writeHead(500); res.end(); console.error(error); return;
    }
    if (!response) { res.writeHead(404); res.end(); return; }
    res.writeHead(200, {'Content-Type': 'application/octet-stream'});
    res.end(response);
  });
});
connector.attachServer(server);
server.listen(Number(process.env.NNEP_PORT), '127.0.0.1', () => console.log('ready'));
for (const signal of ['SIGTERM', 'SIGINT']) process.on(signal, () => server.close(() => process.exit(0)));
`
	vectors, _ := goldenVectors(t)
	command := exec.Command("node", "-e", bridge)
	command.Dir = repoRoot()
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		_ = listener.Close()
		t.Fatalf("unexpected listener address type %T", listener.Addr())
	}
	command.Env = append(os.Environ(),
		"NNEP_PSK="+vectors.Keys.PSKHex, "NNEP_BASE="+vectors.Keys.SiteBaseIDHex,
		"NNEP_PORT="+fmt.Sprint(tcpAddr.Port),
		"APP_ENV=lab-isolated", testSecretEnvKey+"="+testSecretEnvVal,
	)
	stdin, err := command.StdinPipe()
	if err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	bridgeState := &nodeBridge{command: command, stdin: stdin, stdout: stdout, lines: make(chan string), errors: make(chan error, 1), done: make(chan struct{}), address: listener.Addr().String()}
	go func() {
		buffer := make([]byte, 64)
		for {
			count, readErr := stdout.Read(buffer)
			if count > 0 && strings.Contains(string(buffer[:count]), "ready") {
				close(bridgeState.lines)
			}
			if readErr != nil {
				bridgeState.errors <- readErr
				return
			}
		}
	}()
	go func() {
		_ = command.Wait()
		close(bridgeState.done)
	}()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = command.Process.Kill()
		<-bridgeState.done
	})
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for {
		client := &http.Client{Timeout: 200 * time.Millisecond}
		response, err := client.Get("http://" + listener.Addr().String())
		if err == nil {
			_ = response.Body.Close()
			return bridgeState
		}
		select {
		case readErr := <-bridgeState.errors:
			t.Fatalf("Node bridge exited before readiness: %v", readErr)
		case <-deadline.C:
			t.Fatal("Node bridge readiness timeout")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestLivePluginClientDeltaHandshake(t *testing.T) {
	bridge := startNodeBridge(t)
	vectors, _ := goldenVectors(t)
	psk, err := hex.DecodeString(vectors.Keys.PSKHex)
	if err != nil {
		t.Fatal(err)
	}
	manager := session.NewManager()
	endpoint, err := manager.RegisterSite(session.SiteSpec{
		SiteID: "live-node", SiteBaseID: mustSiteBaseID(t, vectors.Keys.SiteBaseIDHex), PSK: psk,
		Endpoint: "http://" + bridge.address, Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("RegisterSite: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	capabilities, err := endpoint.Capabilities(ctx)
	if err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	if capabilities.Runtime.Language != "nodejs" || !capabilities.Capabilities.MemoryResident || capabilities.Capabilities.LocalCacheStore != handshake.CacheVMContext {
		t.Fatalf("unexpected Node capabilities: %+v", capabilities)
	}
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "sample.bin")
	content := []byte{'N', 'N', 'E', 'P', 2, 0, 0xfe, 0xff}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	stat, err := endpoint.CallAPI(ctx, "fs.stat_read", map[string]any{"path": path, "offset": int64(2), "limit": int64(3)})
	if err != nil {
		t.Fatalf("fs.stat_read: %v", err)
	}
	statContent, _ := ntlv.GetBytes(stat, "content")
	if !bytes.Equal(statContent, content[2:5]) {
		t.Fatalf("fs.stat_read content mismatch: %v", stat)
	}
	environment, err := endpoint.CallAPI(ctx, "sys.env_probe", map[string]any{"nested": map[string]any{"enabled": true}})
	if err != nil {
		t.Fatalf("sys.env_probe: %v", err)
	}
	if _, ok := ntlv.GetMap(environment, "runtime"); !ok {
		t.Fatalf("sys.env_probe runtime missing: %v", environment)
	}
	fsPayload, err := os.ReadFile(filepath.Join(repoRoot(), "internal", "assets", "dist", "plugins", "fs_manager.js"))
	if err != nil {
		t.Fatal(err)
	}
	fsRequest := session.PluginExecRequest{
		PluginID: "fs.manager", PluginVer: fsmanager.PluginVer, Payload: fsPayload,
		Args: map[string]any{"action": "read", "path": path, "offset": int64(0), "limit": int64(64)},
	}
	cold, err := endpoint.InvokePlugin(ctx, fsRequest)
	if err != nil || !cold.OK || cold.CacheHit {
		t.Fatalf("cold fs.manager invocation: %+v err=%v", cold, err)
	}
	coldContent, _ := ntlv.GetBytes(cold.Data, "content")
	if !bytes.Equal(coldContent, content) {
		t.Fatalf("cold fs.manager content mismatch: %v", cold.Data)
	}
	warm, err := endpoint.InvokePlugin(ctx, fsRequest)
	if err != nil || !warm.OK || !warm.CacheHit {
		t.Fatalf("warm fs.manager invocation: %+v err=%v", warm, err)
	}
	loaded, err := endpoint.PluginLoad(ctx, session.PluginLoadRequest{PluginID: "fs.manager", PluginVer: fsmanager.PluginVer, Payload: fsPayload})
	if err != nil || loaded.PluginVer != fsmanager.PluginVer {
		t.Fatalf("PluginLoad: %+v err=%v", loaded, err)
	}
	listed, err := endpoint.PluginList(ctx)
	if err != nil || listed.CacheCount != 1 || listed.CacheMode != handshake.CacheVMContext {
		t.Fatalf("PluginList: %+v err=%v", listed, err)
	}
	diagPayload, err := os.ReadFile(filepath.Join(repoRoot(), "internal", "assets", "dist", "plugins", "diag_sys_info.js"))
	if err != nil {
		t.Fatal(err)
	}
	diagResult, err := endpoint.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID: diag.DiagPluginID, PluginVer: diag.DiagPluginVersion, Payload: diagPayload,
		Args: map[string]any{"scope": "basic", "options": map[string]any{"include_env": true}},
	})
	if err != nil || !diagResult.OK {
		t.Fatalf("diag.sys_info invocation: %+v err=%v", diagResult, err)
	}
	if snapshot, _ := ntlv.GetString(diagResult.Data, "data"); !strings.Contains(snapshot, `"language":"nodejs"`) {
		t.Fatalf("diagnostic runtime mismatch: %v", diagResult.Data)
	}
	dbPayload, err := os.ReadFile(filepath.Join(repoRoot(), "internal", "assets", "dist", "plugins", "db_manager.js"))
	if err != nil {
		t.Fatal(err)
	}
	dbHello, err := endpoint.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID: dbmanager.PluginID, PluginVer: dbmanager.PluginVer, Payload: dbPayload,
		Args: map[string]any{"a": "hello"},
	})
	if err != nil || !dbHello.OK {
		t.Fatalf("db.manager hello invocation: %+v err=%v", dbHello, err)
	}
	decodedHello, err := dbmanager.DecodePluginResponse(dbHello.Data)
	if err != nil || decodedHello.Result == nil || decodedHello.Result.Kind != "hello" {
		t.Fatalf("db.manager hello decode failed: %+v err=%v", decodedHello, err)
	}
	dbDrivers, err := endpoint.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID: dbmanager.PluginID, PluginVer: dbmanager.PluginVer,
		Args: map[string]any{"a": "drivers"},
	})
	if err != nil || !dbDrivers.OK {
		t.Fatalf("db.manager drivers invocation: %+v err=%v", dbDrivers, err)
	}
	decodedDrivers, err := dbmanager.DecodePluginResponse(dbDrivers.Data)
	if err != nil || decodedDrivers.Inspection == nil {
		t.Fatalf("db.manager drivers decode failed: %+v err=%v", decodedDrivers, err)
	}
	unloaded, err := endpoint.PluginUnload(ctx, "*")
	if err != nil || unloaded.Unloaded != 3 {
		t.Fatalf("PluginUnload: %+v err=%v", unloaded, err)
	}
	restaged, err := endpoint.InvokePlugin(ctx, fsRequest)
	if err != nil || !restaged.OK || restaged.CacheHit {
		t.Fatalf("post-unload automatic restage after cache miss: %+v err=%v", restaged, err)
	}
	t.Logf("verified session.Manager through real Unary HTTP: handshake, APIs, cold/warm plugin calls, diagnostics and restaging")
}

func TestLiveNodeWebSocketStreams(t *testing.T) {
	bridge := startNodeBridge(t)
	vectors, _ := goldenVectors(t)
	psk, err := hex.DecodeString(vectors.Keys.PSKHex)
	if err != nil {
		t.Fatal(err)
	}
	manager := session.NewManager()
	endpoint, err := manager.RegisterSite(session.SiteSpec{
		SiteID: "live-node-streams", SiteBaseID: mustSiteBaseID(t, vectors.Keys.SiteBaseIDHex), PSK: psk,
		Endpoint: "http://" + bridge.address, Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if endpoint.ActiveTransport() != handshake.TransportUnaryHTTP {
		t.Fatalf("initial ActiveTransport=%s, want unary_http", endpoint.ActiveTransport())
	}
	if _, err := endpoint.OpenStream(ctx, "echo", nil); err == nil || !strings.Contains(err.Error(), session.ErrCodeStreamNotUpgraded) {
		t.Fatalf("OpenStream before manual upgrade: %v", err)
	}
	mode, err := endpoint.UpgradeTransport(ctx, handshake.TransportWebSocket)
	if err != nil || mode != handshake.TransportWebSocket {
		t.Fatalf("UpgradeTransport(websocket): mode=%s err=%v", mode, err)
	}
	echo, err := endpoint.OpenStream(ctx, "echo", map[string]any{"nested": map[string]any{"test": true}})
	if err != nil {
		t.Fatalf("OpenStream(echo): %v", err)
	}
	defer echo.Close()
	if endpoint.ActiveTransport() != handshake.TransportWebSocket {
		t.Fatalf("ActiveTransport=%s, want websocket", endpoint.ActiveTransport())
	}
	message := bytes.Repeat([]byte{0, 1, 2, 3, 0xfe, 0xff}, 100)
	if _, err := echo.Write(message); err != nil {
		t.Fatalf("stream Write: %v", err)
	}
	if err := echo.CloseWrite(); err != nil {
		t.Fatalf("stream CloseWrite: %v", err)
	}
	received, err := io.ReadAll(echo)
	if err != nil || !bytes.Equal(received, message) {
		t.Fatalf("stream echo mismatch: length=%d err=%v", len(received), err)
	}

	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "download.bin")
	content := make([]byte, 700*1024)
	for i := range content {
		content[i] = byte(i * 31)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	fsPayload, err := os.ReadFile(filepath.Join(repoRoot(), "internal", "assets", "dist", "plugins", "fs_manager.js"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := endpoint.PluginLoad(ctx, session.PluginLoadRequest{PluginID: "fs.manager", PluginVer: fsmanager.PluginVer, Payload: fsPayload}); err != nil {
		t.Fatalf("stage fs.manager for streams: %v", err)
	}
	download, err := endpoint.OpenStream(ctx, "fs.download", map[string]any{"path": path, "allowed_roots": tempDir})
	if err != nil {
		t.Fatalf("OpenStream(fs.download): %v", err)
	}
	defer download.Close()
	downloaded, err := io.ReadAll(download)
	if err != nil || !bytes.Equal(downloaded, content) {
		t.Fatalf("windowed download mismatch: length=%d err=%v", len(downloaded), err)
	}
	if err := download.Close(); err != nil {
		t.Fatalf("download Close: %v", err)
	}

	uploadPath := filepath.Join(tempDir, "upload.bin")
	upload, err := endpoint.OpenStream(ctx, "fs.upload", map[string]any{"path": uploadPath, "allowed_roots": tempDir, "overwrite": true})
	if err != nil {
		t.Fatalf("OpenStream(fs.upload): %v", err)
	}
	if _, err := upload.Write(content); err != nil {
		t.Fatalf("upload Write: %v", err)
	}
	if err := upload.CloseWrite(); err != nil {
		t.Fatalf("upload CloseWrite: %v", err)
	}
	if _, err := io.ReadAll(upload); err != nil {
		t.Fatalf("upload completion: %v", err)
	}
	uploaded, err := os.ReadFile(uploadPath)
	if err != nil || !bytes.Equal(uploaded, content) {
		t.Fatalf("uploaded content mismatch: length=%d err=%v", len(uploaded), err)
	}
	_ = upload.Close()
	if err := endpoint.DowngradeTransport(ctx); err != nil {
		t.Fatalf("DowngradeTransport: %v", err)
	}
	if endpoint.ActiveTransport() != handshake.TransportUnaryHTTP {
		t.Fatalf("downgraded ActiveTransport=%s, want unary_http", endpoint.ActiveTransport())
	}
	capabilities, err := endpoint.Capabilities(ctx)
	if err != nil || capabilities.Capabilities.StreamStaged {
		t.Fatalf("downgraded capabilities=%+v err=%v", capabilities, err)
	}
	if _, err := endpoint.OpenStream(ctx, "echo", nil); err == nil || !strings.Contains(err.Error(), session.ErrCodeStreamNotUpgraded) {
		t.Fatalf("OpenStream after downgrade: %v", err)
	}
	manager.RevokeSite("live-node-streams")
	if _, err := endpoint.CallAPI(ctx, "sys.env_probe", nil); err == nil {
		t.Fatal("revoked session accepted a unary call")
	}
	t.Log("verified Go WebSocket carrier and mux echo, 700 KiB download/upload windows, and revocation")
}

func mustSiteBaseID(t *testing.T, value string) [envelope.SiteBaseIDSize]byte {
	t.Helper()
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != envelope.SiteBaseIDSize {
		t.Fatalf("invalid site base ID: %v", err)
	}
	var id [envelope.SiteBaseIDSize]byte
	copy(id[:], raw)
	return id
}
