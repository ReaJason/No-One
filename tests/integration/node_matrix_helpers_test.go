package integration_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	tclog "github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"

	"noone/internal/app"
	"noone/internal/comm/handshake"
	"noone/internal/comm/traffic"
	"noone/internal/diag"
	"noone/internal/scriptgen"
)

const (
	nodeMatrixPort               = "8080/tcp"
	nodeMatrixControlPort        = 18080
	nodeMatrixBusinessPath       = "/business"
	nodeMatrixConcurrencyEnv     = "NOONE_NODE_MATRIX_CONCURRENCY"
	nodeMatrixFilterEnv          = "NOONE_NODE_MATRIX_FILTER"
	nodeMatrixStartWait          = 180 * time.Second
	nodeMatrixTargetBaseTimeout  = 6 * time.Minute
	nodeMatrixPerComponentBuffer = 2 * time.Minute
	nodeMatrixSupervisorPath     = "/opt/noone/supervisor.cjs"
	nodeMatrixWorkerPath         = "/opt/noone/worker.cjs"
	nodeMatrixSwitchPath         = "/opt/noone/switch.cjs"
	nodeMatrixTLSCertPath        = "/tmp/noone-matrix-server.crt"
	nodeMatrixTLSKeyPath         = "/tmp/noone-matrix-server.key"
)

const nodeMatrixSupervisorScript = `'use strict';
const http = require('http');
const { spawn } = require('child_process');

const WORKER_SCRIPT = '/opt/noone/worker.cjs';
const CONTROL_PORT = 18080;
let currentChild = null;
let lastStderr = '';

function stopWorker() {
  return new Promise((resolve) => {
    if (!currentChild || currentChild.exitCode !== null || currentChild.signalCode !== null) {
      currentChild = null;
      resolve();
      return;
    }
    const child = currentChild;
    currentChild = null;
    const timer = setTimeout(() => {
      try { child.kill('SIGKILL'); } catch (_) {}
      resolve();
    }, 3000);
    child.once('exit', () => {
      clearTimeout(timer);
      resolve();
    });
    try { child.kill('SIGKILL'); } catch (_) {
      clearTimeout(timer);
      resolve();
    }
  });
}

function startWorker(cfg) {
  return new Promise((resolve, reject) => {
    const args = [WORKER_SCRIPT, cfg.mode || 'none', cfg.format || 'cjs', cfg.script || '', cfg.tlsKey || '', cfg.tlsCert || ''];
    const child = spawn(process.execPath, args, { stdio: ['ignore', 'pipe', 'pipe'] });
    currentChild = child;
    lastStderr = '';
    let settled = false;
    let outBuf = '';
    const timer = setTimeout(() => {
      if (settled) return;
      settled = true;
      try { child.kill('SIGKILL'); } catch (_) {}
      reject(new Error('worker startup timeout; stderr=' + lastStderr));
    }, 15000);

    child.stdout.on('data', (chunk) => {
      const text = chunk.toString('utf8');
      process.stdout.write(text);
      outBuf += text;
      if (!settled && outBuf.includes('READY:8080')) {
        settled = true;
        clearTimeout(timer);
        resolve({ ok: true, pid: child.pid, node_version: process.version });
      }
    });
    child.stderr.on('data', (chunk) => {
      const text = chunk.toString('utf8');
      process.stderr.write(text);
      lastStderr += text;
      if (lastStderr.length > 8192) lastStderr = lastStderr.slice(-8192);
    });
    child.once('exit', (code, signal) => {
      if (currentChild === child) currentChild = null;
      if (!settled) {
        settled = true;
        clearTimeout(timer);
        reject(new Error('worker exited early code=' + code + ' signal=' + signal + ' stderr=' + lastStderr));
      }
    });
  });
}

let pendingSwitch = Promise.resolve();

const controlServer = http.createServer((req, res) => {
  if (req.method !== 'POST' || req.url !== '/switch') {
    res.writeHead(404);
    res.end();
    return;
  }
  const chunks = [];
  req.on('data', (c) => chunks.push(c));
  req.on('end', () => {
    let cfg = {};
    try {
      cfg = JSON.parse(Buffer.concat(chunks).toString('utf8') || '{}');
    } catch (err) {
      res.writeHead(400, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: false, error: err.message }));
      return;
    }
    pendingSwitch = pendingSwitch.then(async () => {
      await stopWorker();
      return startWorker(cfg);
    }).then((info) => {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(info));
    }).catch((err) => {
      res.writeHead(500, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: false, error: err.message, stderr: lastStderr }));
    });
  });
});

process.on('SIGTERM', () => { stopWorker().finally(() => process.exit(0)); });
process.on('SIGINT', () => { stopWorker().finally(() => process.exit(0)); });

controlServer.listen(CONTROL_PORT, '127.0.0.1', () => {
  startWorker({ mode: 'none' }).catch((err) => {
    console.error('initial worker failed:', err);
    process.exit(1);
  });
});
`

const nodeMatrixWorkerScript = `'use strict';
const crypto = require('crypto');
const fs = require('fs');
const http = require('http');
const http2 = require('http2');
const { pathToFileURL } = require('url');

const mode = process.argv[2] || 'none';
const format = process.argv[3] || 'cjs';
const scriptPath = process.argv[4] || '';
const tlsKeyPath = process.argv[5] || '';
const tlsCertPath = process.argv[6] || '';

function sendJSON(res, status, obj) {
  const payload = JSON.stringify(obj);
  res.writeHead(status, {
    'Content-Type': 'application/json; charset=utf-8',
    'Content-Length': Buffer.byteLength(payload),
  });
  res.end(payload);
}

function handleBusiness(req, res) {
  const parsedPath = (req.url || '/').split('?')[0];
  if (req.method === 'POST' && parsedPath === '/business') {
    const chunks = [];
    req.on('data', (c) => chunks.push(c));
    req.on('end', () => {
      const body = Buffer.concat(chunks);
      sendJSON(res, 200, {
        business_ok: true,
        method: req.method,
        path: req.url,
        http_version: req.httpVersion,
        node_version: process.version,
        body_len: body.length,
        body_sha256: crypto.createHash('sha256').update(body).digest('hex'),
      });
    });
    return;
  }
  sendJSON(res, 200, {
    business_ok: true,
    method: req.method,
    path: req.url,
    http_version: req.httpVersion,
    node_version: process.version,
  });
}

function handleBusinessUpgrade(req, socket) {
  if ((req.url || '').startsWith('/business-ws')) {
    socket.end('HTTP/1.1 418 Business Upgrade\r\nConnection: close\r\n\r\n');
    return;
  }
  socket.destroy();
}

async function loadMiddleware() {
  if (!scriptPath || mode === 'none') return null;
  if (format === 'esm') {
    const mod = await import(pathToFileURL(scriptPath).href);
    return mod.default || mod.nooneMiddleware || mod;
  }
  return require(scriptPath);
}

function listenWithRetry(server, attempts) {
  return new Promise((resolve, reject) => {
    const onError = (err) => {
      if (err && err.code === 'EADDRINUSE' && attempts > 0) {
        setTimeout(() => {
          server.removeListener('error', onError);
          listenWithRetry(server, attempts - 1).then(resolve, reject);
        }, 100);
        return;
      }
      reject(err);
    };
    server.once('error', onError);
    server.listen(8080, '0.0.0.0', () => {
      server.removeListener('error', onError);
      resolve();
    });
  });
}

async function main() {
  const mw = await loadMiddleware();
  let server;
  if (mode === 'http2_install') {
    const key = fs.readFileSync(tlsKeyPath);
    const cert = fs.readFileSync(tlsCertPath);
    server = http2.createSecureServer({ key, cert, allowHTTP1: true }, handleBusiness);
    mw.install(server);
  } else if (mode === 'install') {
    server = http.createServer(handleBusiness);
    server.on('upgrade', handleBusinessUpgrade);
    mw.install(server);
  } else if (mode === 'middleware') {
    server = http.createServer((req, res) => {
      Promise.resolve(mw(req, res, () => handleBusiness(req, res))).catch(() => {
        if (!res.headersSent) handleBusiness(req, res);
      });
    });
  } else {
    server = http.createServer(handleBusiness);
  }
  await listenWithRetry(server, 20);
  process.stdout.write('READY:8080\n');
}

main().catch((err) => {
  console.error(err && err.stack ? err.stack : String(err));
  process.exit(1);
});
`

const nodeMatrixSwitchScript = `'use strict';
const http = require('http');

const body = JSON.stringify({
  mode: process.argv[2] || 'none',
  format: process.argv[3] || 'cjs',
  script: process.argv[4] || '',
  tlsKey: process.argv[5] || '',
  tlsCert: process.argv[6] || '',
});

const req = http.request({
  host: '127.0.0.1',
  port: 18080,
  path: '/switch',
  method: 'POST',
  headers: {
    'Content-Type': 'application/json',
    'Content-Length': Buffer.byteLength(body),
  },
}, (res) => {
  const chunks = [];
  res.on('data', (c) => chunks.push(c));
  res.on('end', () => {
    const text = Buffer.concat(chunks).toString('utf8');
    if (res.statusCode !== 200) {
      console.error(text);
      process.exit(1);
    }
    process.stdout.write(text + '\n');
  });
});

req.on('error', (err) => {
  console.error(err.message);
  process.exit(1);
});

req.end(body);
`

type nodeMatrixTarget struct {
	version                string
	image                  string
	nodePrefix             string
	major                  int
	hasBash                bool
	fullPlugins            bool
	expectedPluginVariants map[string]string
}

type nodeMatrixComponent struct {
	name             string
	scriptProfile    string // "cjs" | "esm"
	mountMode        string // "middleware" | "install" | "http2_install"
	trafficProfileID string // empty means default nnep-http-raw-v1
	nonBodyRequest   bool   // non-body request carrier (4 KiB cap): exercises multi-chunk bootstrap + ping without plugin upload
	upgradeTransport string // "" | "websocket" | "http_duplex" | "grpc_stream"
	checkUpgradePass bool
	checkPostReplay  bool
}

type nodeMatrixTargetRun struct {
	target     nodeMatrixTarget
	components []nodeMatrixComponent
}

type nodeMatrixContainer struct {
	ctr     *testcontainers.DockerContainer
	host    string
	port    string
	baseURL string
}

type nodeMatrixTLSBundle struct {
	caCertPEM     string
	serverCertPEM []byte
	serverKeyPEM  []byte
}

func buildNodeMatrixTargetRuns(targets []nodeMatrixTarget, components []nodeMatrixComponent, filter string) []nodeMatrixTargetRun {
	runs := make([]nodeMatrixTargetRun, 0, len(targets))
	for _, target := range targets {
		matched := make([]nodeMatrixComponent, 0, len(components))
		for _, comp := range components {
			legacyName := target.version + "-" + comp.name
			nestedName := target.version + "/" + comp.name
			if filter != "" && !strings.Contains(legacyName, filter) && !strings.Contains(nestedName, filter) && !strings.Contains(target.version, filter) {
				continue
			}
			matched = append(matched, comp)
		}
		runPlugins := target.fullPlugins && (filter == "" || strings.Contains(target.version, filter) || strings.Contains(target.version+"/plugins", filter) || strings.Contains(target.version+"-plugins", filter))
		if len(matched) == 0 && !runPlugins {
			continue
		}
		targetCopy := target
		targetCopy.fullPlugins = runPlugins
		runs = append(runs, nodeMatrixTargetRun{
			target:     targetCopy,
			components: matched,
		})
	}
	return runs
}

func nodeMatrixTargetTimeout(componentCount int) time.Duration {
	if componentCount <= 1 {
		return nodeMatrixTargetBaseTimeout
	}
	return nodeMatrixTargetBaseTimeout + time.Duration(componentCount-1)*nodeMatrixPerComponentBuffer
}

func nodeMatrixScriptFilename(componentName, scriptProfile string) string {
	var b strings.Builder
	b.WriteString("noone-node-")
	for _, r := range strings.ToLower(strings.TrimSpace(componentName)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	if scriptProfile == "esm" {
		b.WriteString(".mjs")
	} else {
		b.WriteString(".js")
	}
	return b.String()
}

func appendLoopbackPortBinding(ctx context.Context, opts []testcontainers.ContainerCustomizer, port string) []testcontainers.ContainerCustomizer {
	if daemonHost, err := resolveDockerDaemonHost(ctx); err == nil && isLoopbackDockerHost(daemonHost) {
		opts = append(opts, testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			if hc.PortBindings == nil {
				hc.PortBindings = network.PortMap{}
			}
			hc.PortBindings[network.MustParsePort(port)] = []network.PortBinding{
				{HostIP: netip.MustParseAddr("127.0.0.1")},
			}
		}))
	}
	return opts
}

func startNodeMatrixContainer(t *testing.T, ctx context.Context, target nodeMatrixTarget) *nodeMatrixContainer {
	t.Helper()
	opts := []testcontainers.ContainerCustomizer{
		testcontainers.WithExposedPorts(nodeMatrixPort),
		testcontainers.WithCmd("node", nodeMatrixSupervisorPath),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(nodeMatrixSupervisorScript),
				ContainerFilePath: nodeMatrixSupervisorPath,
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(nodeMatrixWorkerScript),
				ContainerFilePath: nodeMatrixWorkerPath,
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(nodeMatrixSwitchScript),
				ContainerFilePath: nodeMatrixSwitchPath,
				FileMode:          0o644,
			},
		),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP(nodeMatrixBusinessPath).
				WithPort(nodeMatrixPort).
				WithForcedIPv4LocalHost().
				WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
				WithResponseMatcher(javaMatrixBusinessResponseOK).
				WithPollInterval(time.Second).
				WithStartupTimeout(nodeMatrixStartWait),
		),
		testcontainers.WithLogger(tclog.TestLogger(t)),
	}
	opts = appendLoopbackPortBinding(ctx, opts, nodeMatrixPort)

	ctr, err := testcontainers.Run(ctx, target.image, opts...)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start %s: %v\n%s", target.image, err, readContainerLogs(ctr))
	}

	host, err := ctr.Host(ctx)
	if err != nil {
		t.Fatalf("resolve container host for %s: %v", target.image, err)
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	mappedPort, err := ctr.MappedPort(ctx, nodeMatrixPort)
	if err != nil {
		t.Fatalf("resolve mapped port for %s: %v", target.image, err)
	}
	mc := &nodeMatrixContainer{
		ctr:     ctr,
		host:    host,
		port:    mappedPort.Port(),
		baseURL: fmt.Sprintf("http://%s", net.JoinHostPort(host, mappedPort.Port())),
	}
	mc.assertNodeRuntimeVersion(t, ctx, target)
	return mc
}

func (c *nodeMatrixContainer) assertNodeRuntimeVersion(t *testing.T, ctx context.Context, target nodeMatrixTarget) {
	t.Helper()
	code, out, err := c.ctr.Exec(ctx, []string{"node", "-v"}, tcexec.Multiplexed())
	if err != nil {
		t.Fatalf("exec node -v: %v", err)
	}
	raw, err := io.ReadAll(out)
	if err != nil {
		t.Fatalf("read node -v output: %v", err)
	}
	ver := strings.TrimSpace(string(raw))
	if code != 0 || !strings.HasPrefix(ver, target.nodePrefix) {
		t.Fatalf("actual node -v = %q (exit=%d), want prefix %q", ver, code, target.nodePrefix)
	}
	t.Logf("actual container runtime: image=%s node=%s", target.image, ver)
}

func (c *nodeMatrixContainer) switchWorker(t *testing.T, ctx context.Context, mode, format, scriptPath, tlsKeyPath, tlsCertPath string) {
	t.Helper()
	cmd := []string{"node", nodeMatrixSwitchPath, mode, format, scriptPath, tlsKeyPath, tlsCertPath}
	code, out, err := c.ctr.Exec(ctx, cmd, tcexec.Multiplexed())
	if err != nil {
		t.Fatalf("switch worker (%s/%s): %v\n%s", mode, format, err, readContainerLogs(c.ctr))
	}
	raw, _ := io.ReadAll(out)
	if code != 0 {
		t.Fatalf("switch worker (%s/%s) exited %d: %s\n%s", mode, format, code, strings.TrimSpace(string(raw)), readContainerLogs(c.ctr))
	}
}

func (c *nodeMatrixContainer) deployMiddleware(t *testing.T, ctx context.Context, filename, content, mode, format string, tlsBundle *nodeMatrixTLSBundle) {
	t.Helper()
	remoteScript := "/tmp/" + filename
	if err := c.ctr.CopyToContainer(ctx, []byte(content), remoteScript, 0o600); err != nil {
		t.Fatalf("copy middleware %s to container: %v", filename, err)
	}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _, _ = c.ctr.Exec(cleanCtx, []string{"rm", "-f", remoteScript})
	})

	tlsKey, tlsCert := "", ""
	if tlsBundle != nil {
		if err := c.ctr.CopyToContainer(ctx, tlsBundle.serverKeyPEM, nodeMatrixTLSKeyPath, 0o600); err != nil {
			t.Fatalf("copy TLS key to container: %v", err)
		}
		if err := c.ctr.CopyToContainer(ctx, tlsBundle.serverCertPEM, nodeMatrixTLSCertPath, 0o644); err != nil {
			t.Fatalf("copy TLS cert to container: %v", err)
		}
		tlsKey = nodeMatrixTLSKeyPath
		tlsCert = nodeMatrixTLSCertPath
	}

	c.switchWorker(t, ctx, mode, format, remoteScript, tlsKey, tlsCert)
}

func (c *nodeMatrixContainer) httpsBaseURL() string {
	return fmt.Sprintf("https://%s", net.JoinHostPort(c.host, c.port))
}

func generateNodeMatrixTLSBundle(t *testing.T, host string) *nodeMatrixTLSBundle {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	now := time.Now().UTC()
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "NoOne Node Matrix Test CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}

	srvKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate server key: %v", err)
	}
	srvTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	if ip := net.ParseIP(host); ip != nil {
		srvTmpl.IPAddresses = append(srvTmpl.IPAddresses, ip)
	} else if host != "" && host != "localhost" {
		srvTmpl.DNSNames = append(srvTmpl.DNSNames, host)
	}
	srvDER, err := x509.CreateCertificate(rand.Reader, srvTmpl, caCert, &srvKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create server cert: %v", err)
	}
	srvKeyDER, err := x509.MarshalECPrivateKey(srvKey)
	if err != nil {
		t.Fatalf("marshal server key: %v", err)
	}

	return &nodeMatrixTLSBundle{
		caCertPEM:     string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})),
		serverCertPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srvDER}),
		serverKeyPEM:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: srvKeyDER}),
	}
}

func assertNodeMatrixBusinessGET(t *testing.T, client *http.Client, baseURL, wantPrefix string) {
	t.Helper()
	resp, err := client.Get(baseURL + nodeMatrixBusinessPath)
	if err != nil {
		t.Fatalf("GET %s%s failed: %v", baseURL, nodeMatrixBusinessPath, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read business GET body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("business GET status=%d body=%s", resp.StatusCode, string(body))
	}
	var parsed struct {
		BusinessOK  bool   `json:"business_ok"`
		NodeVersion string `json:"node_version"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || !parsed.BusinessOK || !strings.HasPrefix(parsed.NodeVersion, wantPrefix) {
		t.Fatalf("unexpected business GET response: %s", string(body))
	}
}

func assertNodeMatrixBusinessPOSTReplay(t *testing.T, client *http.Client, baseURL string) {
	t.Helper()
	cases := []struct {
		contentType string
		payload     []byte
	}{
		{contentType: "application/octet-stream", payload: bytes.Repeat([]byte("noone-business-replay-"), 512)},
		{contentType: "application/json", payload: []byte(`{"order_id":"ord-1001","items":[1,2,3]}`)},
	}
	for _, tc := range cases {
		req, err := http.NewRequest(http.MethodPost, baseURL+nodeMatrixBusinessPath, bytes.NewReader(tc.payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", tc.contentType)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST %s (%s) failed: %v", baseURL+nodeMatrixBusinessPath, tc.contentType, err)
		}
		body, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			t.Fatalf("read business POST body: %v", readErr)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("business POST (%s) status=%d body=%s", tc.contentType, resp.StatusCode, string(body))
		}
		var parsed struct {
			BusinessOK bool   `json:"business_ok"`
			BodyLen    int    `json:"body_len"`
			BodySHA256 string `json:"body_sha256"`
		}
		wantSum := sha256.Sum256(tc.payload)
		wantHash := hex.EncodeToString(wantSum[:])
		if err := json.Unmarshal(body, &parsed); err != nil || !parsed.BusinessOK || parsed.BodyLen != len(tc.payload) || parsed.BodySHA256 != wantHash {
			t.Fatalf("business POST (%s) replay mismatch: got %s, want len=%d sha256=%s", tc.contentType, string(body), len(tc.payload), wantHash)
		}
	}
}

func assertNodeMatrixBusinessUpgradePassthrough(t *testing.T, host, port string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 5*time.Second)
	if err != nil {
		t.Fatalf("dial business upgrade %s:%s: %v", host, port, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	rawReq := "GET /business-ws HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n"
	if _, err := io.WriteString(conn, rawReq); err != nil {
		t.Fatalf("write business upgrade request: %v", err)
	}
	resp, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("read business upgrade response: %v", err)
	}
	if !strings.HasPrefix(string(resp), "HTTP/1.1 418") {
		t.Fatalf("business upgrade not passed through: got %q, want HTTP/1.1 418", string(resp))
	}
}

func assertNodeMatrixDiagnostics(t *testing.T, snapshot *diag.SysInfoSnapshot, target nodeMatrixTarget) {
	t.Helper()
	if snapshot.Runtime.Language != "nodejs" {
		t.Fatalf("runtime.language = %q, want nodejs", snapshot.Runtime.Language)
	}
	if !strings.HasPrefix(snapshot.Runtime.LanguageVersion, target.nodePrefix) {
		t.Fatalf("runtime.language_version = %q, want prefix %q", snapshot.Runtime.LanguageVersion, target.nodePrefix)
	}
	if snapshot.Runtime.Major != target.major {
		t.Fatalf("runtime.major = %d, want %d", snapshot.Runtime.Major, target.major)
	}
	if snapshot.Runtime.SAPIOrHost != "node-eventloop" {
		t.Fatalf("runtime.sapi_or_host = %q, want node-eventloop", snapshot.Runtime.SAPIOrHost)
	}
	if !snapshot.Runtime.Reactive {
		t.Fatalf("runtime.reactive = false, want true")
	}
	if snapshot.Runtime.Details == nil || snapshot.Runtime.Details.Node == nil {
		t.Fatalf("runtime.details.node missing in diagnostic snapshot")
	}
	nd := snapshot.Runtime.Details.Node
	if nd.V8Version == nil || *nd.V8Version == "" {
		t.Fatalf("runtime.details.node.v8_version missing: %+v", nd)
	}
	if nd.UVVersion == nil || *nd.UVVersion == "" {
		t.Fatalf("runtime.details.node.uv_version missing: %+v", nd)
	}
	if nd.OpenSSLVersion == nil || *nd.OpenSSLVersion == "" {
		t.Fatalf("runtime.details.node.openssl_version missing: %+v", nd)
	}
	if nd.ModulesABI == nil || *nd.ModulesABI == "" {
		t.Fatalf("runtime.details.node.modules_abi missing: %+v", nd)
	}
	if !nd.VMAvailable || !nd.WorkerThreadsAvail {
		t.Fatalf("runtime.details.node expected vm_available & worker_threads_available: %+v", nd)
	}
	if !strings.EqualFold(snapshot.Host.OSFamily, "linux") {
		t.Fatalf("host.os_family = %q, want linux", snapshot.Host.OSFamily)
	}
	if snapshot.Process == nil || snapshot.Process.PID == nil || *snapshot.Process.PID <= 0 {
		t.Fatalf("process.pid missing or invalid: %+v", snapshot.Process)
	}
	if snapshot.Container == nil || !snapshot.Container.IsContainer {
		t.Fatalf("container.is_container = false, expected Docker container detection: %+v", snapshot.Container)
	}
	if snapshot.Memory == nil || snapshot.Memory.Model != diag.MemoryModelProcessHeap {
		t.Fatalf("memory = %+v, want model=%s", snapshot.Memory, diag.MemoryModelProcessHeap)
	}
	if snapshot.Filesystem == nil || snapshot.Filesystem.TempDir == nil || strings.TrimSpace(*snapshot.Filesystem.TempDir) == "" {
		t.Fatalf("filesystem.temp_dir missing: %+v", snapshot.Filesystem)
	}
}

func assertNodeMatrixStreamTransport(
	t *testing.T,
	ctx context.Context,
	svc *app.Service,
	siteID string,
	preferred string,
	wantRuntimePrefix string,
	snapshotLabel string,
	ctr *nodeMatrixContainer,
	checkUpgradePass bool,
) {
	t.Helper()
	actor := app.AdminActor()
	stored, err := svc.GetSite(ctx, siteID)
	if err != nil {
		t.Fatalf("GetSite: %v", err)
	}
	if stored.Capabilities == nil || stored.Capabilities.Capabilities.HostTrack != "nodejs_http" {
		t.Fatalf("unexpected initial capabilities: %+v", stored.Capabilities)
	}
	if stored.Capabilities.Capabilities.StreamStaged {
		t.Fatalf("stream extension should not be staged before manual upgrade: %+v", stored.Capabilities.Capabilities)
	}
	if preferred == string(handshake.TransportGRPC) && !stored.Capabilities.Capabilities.HTTP2Trailers {
		t.Fatalf("HTTP/2 host did not advertise http2_trailers: %+v", stored.Capabilities.Capabilities)
	}

	upgraded, err := svc.UpgradeSiteTransport(ctx, actor, siteID, preferred)
	if err != nil {
		t.Fatalf("UpgradeSiteTransport(%s): %v\n%s", preferred, err, readContainerLogs(ctr.ctr))
	}
	if upgraded.ActiveTransport != preferred {
		t.Fatalf("active transport after upgrade = %q, want %q", upgraded.ActiveTransport, preferred)
	}

	rtLabel, err := svc.CheckConnection(ctx, actor, siteID)
	if err != nil || !strings.HasPrefix(rtLabel, wantRuntimePrefix) {
		t.Fatalf("CheckConnection over %s failed: runtime=%q err=%v\n%s", preferred, rtLabel, err, readContainerLogs(ctr.ctr))
	}
	snap, _, err := svc.CollectSnapshot(ctx, actor, siteID, snapshotLabel)
	if err != nil || snap == nil || snap.SummaryText == "" {
		t.Fatalf("CollectSnapshot over %s failed: snap=%+v err=%v\n%s", preferred, snap, err, readContainerLogs(ctr.ctr))
	}
	if checkUpgradePass {
		assertNodeMatrixBusinessUpgradePassthrough(t, ctr.host, ctr.port)
	}

	downRes, err := svc.DowngradeSiteTransport(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("DowngradeSiteTransport(%s): %v", preferred, err)
	}
	if downRes.ActiveTransport != string(handshake.TransportUnaryHTTP) {
		t.Fatalf("active transport after downgrade = %q, want %q", downRes.ActiveTransport, handshake.TransportUnaryHTTP)
	}
	rtLabel, err = svc.CheckConnection(ctx, actor, siteID)
	if err != nil || !strings.HasPrefix(rtLabel, wantRuntimePrefix) {
		t.Fatalf("CheckConnection after downgrade failed: runtime=%q err=%v\n%s", rtLabel, err, readContainerLogs(ctr.ctr))
	}
	if checkUpgradePass {
		assertNodeMatrixBusinessUpgradePassthrough(t, ctr.host, ctr.port)
	}
}

func runNodeMatrix(t *testing.T, targets []nodeMatrixTarget, components []nodeMatrixComponent) {
	t.Helper()
	javaMatrixRequireDocker(t)
	concurrency := javaMatrixConcurrency(t, nodeMatrixConcurrencyEnv)
	filter := strings.TrimSpace(os.Getenv(nodeMatrixFilterEnv))
	runs := buildNodeMatrixTargetRuns(targets, components, filter)
	if len(runs) == 0 {
		t.Fatalf("no Node.js matrix cases match %s=%q", nodeMatrixFilterEnv, filter)
	}
	var maxTargetTimeout time.Duration
	for _, run := range runs {
		budgetCount := len(run.components)
		if run.target.fullPlugins {
			budgetCount++
		}
		maxTargetTimeout = max(maxTargetTimeout, nodeMatrixTargetTimeout(budgetCount))
	}
	requireContainerMatrixTimeoutBudget(t, maxTargetTimeout)

	sem := make(chan struct{}, concurrency)
	for _, run := range runs {
		t.Run(run.target.version, func(t *testing.T) {
			if concurrency > 1 {
				t.Parallel()
			}
			sem <- struct{}{}
			// Register before starting the container so LIFO cleanup releases the slot after termination.
			t.Cleanup(func() { <-sem })

			budgetCount := len(run.components)
			if run.target.fullPlugins {
				budgetCount++
			}
			ctx, cancel := context.WithTimeout(context.Background(), nodeMatrixTargetTimeout(budgetCount))
			defer cancel()

			ctr := startNodeMatrixContainer(t, ctx, run.target)
			for _, comp := range run.components {
				t.Run(comp.name, func(t *testing.T) {
					runNodeMatrixComponentCase(t, ctx, ctr, run.target, comp)
				})
			}
			if run.target.fullPlugins {
				t.Run("plugins", func(t *testing.T) {
					runNodeMatrixFullPluginsSuite(t, ctx, ctr, run.target)
				})
			}
		})
	}
}

func runNodeMatrixComponentCase(
	t *testing.T,
	ctx context.Context,
	ctr *nodeMatrixContainer,
	target nodeMatrixTarget,
	comp nodeMatrixComponent,
) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	var tp *traffic.TrafficProfile
	if comp.trafficProfileID != "" {
		var err error
		tp, err = env.svc.GetTrafficProfile(ctx, comp.trafficProfileID)
		if err != nil {
			t.Fatalf("GetTrafficProfile(%s): %v", comp.trafficProfileID, err)
		}
	}

	createIn := app.CreateSiteInput{
		Name:    fmt.Sprintf("Node %s %s", target.version, comp.name),
		Runtime: "nodejs",
	}
	if tp != nil {
		createIn.TrafficProfileID = tp.ID
	}
	site, err := env.svc.CreateSite(ctx, createIn)
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	gen, err := env.svc.GenerateScriptWithTrafficProfile(ctx, actor, site.ID, comp.scriptProfile, nil, tp)
	if err != nil {
		t.Fatalf("GenerateScriptWithTrafficProfile(%s/%s): %v", comp.scriptProfile, comp.name, err)
	}
	assertGeneratedNodeScript(t, gen, comp.scriptProfile)

	var tlsBundle *nodeMatrixTLSBundle
	httpClient := &http.Client{Timeout: 10 * time.Second}
	baseURL := ctr.baseURL
	if comp.mountMode == "http2_install" {
		tlsBundle = generateNodeMatrixTLSBundle(t, ctr.host)
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(tlsBundle.caCertPEM)) {
			t.Fatal("append generated CA cert to pool failed")
		}
		httpClient = &http.Client{
			Timeout:   10 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, ForceAttemptHTTP2: true},
		}
		baseURL = ctr.httpsBaseURL()
	}

	filename := nodeMatrixScriptFilename(comp.name, comp.scriptProfile)
	ctr.deployMiddleware(t, ctx, filename, gen.Content, comp.mountMode, comp.scriptProfile, tlsBundle)

	assertNodeMatrixBusinessGET(t, httpClient, baseURL, target.nodePrefix)
	if comp.checkPostReplay {
		assertNodeMatrixBusinessPOSTReplay(t, httpClient, baseURL)
	}
	if comp.checkUpgradePass {
		assertNodeMatrixBusinessUpgradePassthrough(t, ctr.host, ctr.port)
	}

	endpoint := baseURL + nodeMatrixBusinessPath
	upd := app.UpdateSiteInput{Endpoint: &endpoint}
	if tlsBundle != nil {
		tlsVerify := true
		upd.TLSVerify = &tlsVerify
		upd.CACertPEM = &tlsBundle.caCertPEM
	}
	if _, err := env.svc.UpdateSite(ctx, site.ID, upd); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}

	result, err := env.svc.ConnectSite(ctx, actor, site.ID)
	if err != nil {
		t.Fatalf("ConnectSite %s: %v\n%s", endpoint, err, readContainerLogs(ctr.ctr))
	}
	wantPrefix := "nodejs " + target.nodePrefix
	if !strings.HasPrefix(result.RuntimeReported, wantPrefix) {
		t.Fatalf("ping runtime = %q, want prefix %q", result.RuntimeReported, wantPrefix)
	}
	if comp.nonBodyRequest {
		if result.AutoCollected {
			t.Fatalf("non-body request carrier unexpectedly auto-collected full diag plugin")
		}
		if !strings.Contains(result.AutoCollectErr, "payload_exceeds_carrier_limit") {
			t.Fatalf("non-body auto-collect err = %q, want payload_exceeds_carrier_limit", result.AutoCollectErr)
		}
		rtLabel, err := env.svc.CheckConnection(ctx, actor, site.ID)
		if err != nil || !strings.HasPrefix(rtLabel, wantPrefix) {
			t.Fatalf("CheckConnection over non-body carrier failed: runtime=%q err=%v", rtLabel, err)
		}
		return
	}
	if !result.AutoCollected || result.InitialSnapshot == nil {
		t.Fatalf("first connection did not auto-collect diagnostics: auto_collected=%v error=%q %s\n%s",
			result.AutoCollected, result.AutoCollectErr, diagnosticRunDetail(t, ctx, env, site.ID), readContainerLogs(ctr.ctr))
	}
	var snapshot diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(result.InitialSnapshot.BodyJSON), &snapshot); err != nil {
		t.Fatalf("decode snapshot body: %v", err)
	}
	assertNodeMatrixDiagnostics(t, &snapshot, target)

	stored, err := env.svc.GetSnapshot(ctx, site.ID, result.InitialSnapshot.RunID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if stored.Runtime != "nodejs" || stored.SummaryText == "" {
		t.Fatalf("persisted snapshot runtime=%q summary=%q", stored.Runtime, stored.SummaryText)
	}

	if comp.upgradeTransport != "" {
		assertNodeMatrixStreamTransport(
			t, ctx, env.svc, site.ID, comp.upgradeTransport, wantPrefix,
			fmt.Sprintf("node-%s-%s-%s", target.version, comp.name, comp.upgradeTransport),
			ctr, comp.checkUpgradePass,
		)
	}
}

func assertGeneratedNodeScript(t *testing.T, gen *scriptgen.GeneratedScript, scriptProfile string) {
	t.Helper()
	if gen.Runtime != "nodejs" || gen.Profile != scriptProfile || strings.TrimSpace(gen.Content) == "" {
		t.Fatalf("unexpected generated script: runtime=%q profile=%q filename=%q", gen.Runtime, gen.Profile, gen.Filename)
	}
	wantSuffix := ".js"
	if scriptProfile == "esm" {
		wantSuffix = ".mjs"
	}
	if !strings.HasSuffix(gen.Filename, wantSuffix) {
		t.Fatalf("generated filename %q does not end with %q", gen.Filename, wantSuffix)
	}
	if gen.SHA256 == "" || gen.DeployGuide == "" || gen.RollbackGuide == "" {
		t.Fatalf("generated script missing metadata: sha256=%q", gen.SHA256)
	}
}

func TestNodeMatrixTargetGroupingAndIsolation(t *testing.T) {
	runs := buildNodeMatrixTargetRuns(nodeTargets, nodeMatrixComponents, "")
	if len(runs) != len(nodeTargets) {
		t.Fatalf("len(runs) = %d, want %d", len(runs), len(nodeTargets))
	}
	for _, run := range runs {
		if len(run.components) != len(nodeMatrixComponents) {
			t.Fatalf("target %s has %d components, want %d", run.target.version, len(run.components), len(nodeMatrixComponents))
		}
	}

	filtered := buildNodeMatrixTargetRuns(nodeTargets, nodeMatrixComponents, "22-alpine/cjs_install")
	if len(filtered) != 1 || filtered[0].target.version != "22-alpine" || len(filtered[0].components) != 1 || filtered[0].components[0].name != "cjs_install" {
		t.Fatalf("nested filter mismatch: %+v", filtered)
	}

	pluginFiltered := buildNodeMatrixTargetRuns(nodeTargets, nodeMatrixComponents, "20/plugins")
	if len(pluginFiltered) != 1 || pluginFiltered[0].target.version != "20" || !pluginFiltered[0].target.fullPlugins || len(pluginFiltered[0].components) != 0 {
		t.Fatalf("plugins filter mismatch: %+v", pluginFiltered)
	}

	seenFiles := make(map[string]struct{})
	for _, comp := range nodeMatrixComponents {
		file := nodeMatrixScriptFilename(comp.name, comp.scriptProfile)
		if _, dup := seenFiles[file]; dup {
			t.Fatalf("duplicate script filename %q for component %q", file, comp.name)
		}
		seenFiles[file] = struct{}{}
	}

	fullPluginTargets := make(map[string]map[string]string)
	for _, target := range nodeTargets {
		if target.fullPlugins {
			fullPluginTargets[target.version] = target.expectedPluginVariants
		}
	}
	if len(fullPluginTargets) != 3 {
		t.Fatalf("expected 3 Node.js fullPlugins targets (Node 16 baseline, Node 20 Debian, Node 22 Alpine), got %d: %v", len(fullPluginTargets), fullPluginTargets)
	}
	for _, wantVer := range []string{"16", "20", "22-alpine"} {
		variants, ok := fullPluginTargets[wantVer]
		if !ok {
			t.Fatalf("Node %s missing from fullPlugins targets: %v", wantVer, fullPluginTargets)
		}
		assertFullPluginVariantsCoverRuntime(t, "nodejs", "Node", wantVer, variants)
	}
	if !slices.Contains([]string{"16", "18", "20", "22", "22-alpine", "24"}, nodeTargets[0].version) {
		t.Fatalf("unexpected first Node target: %+v", nodeTargets[0])
	}
	if got := nodeMatrixTargetTimeout(4); got != nodeMatrixTargetBaseTimeout+3*nodeMatrixPerComponentBuffer {
		t.Fatalf("nodeMatrixTargetTimeout(4) = %v, want %v", got, nodeMatrixTargetBaseTimeout+3*nodeMatrixPerComponentBuffer)
	}
}
