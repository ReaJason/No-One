package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tclog "github.com/testcontainers/testcontainers-go/log"
	tcnetwork "github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/carrier"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/session"
	"noone/internal/comm/traffic"
	"noone/internal/diag"
	"noone/internal/fsmanager"
	"noone/internal/scriptgen"
)

const (
	nginxProxyImage       = "nginx:stable-alpine"
	nginxProxyNodeImage   = "node:22-alpine"
	nginxProxyPHPImage    = "php:8.4-fpm-alpine"
	nginxProxyBannerValue = "nginx-proxy-banner"
	nginxProxyPHPFileRoot = "/var/www/html"
	nginxProxyTimeout     = 18 * time.Minute

	nginxPortOnlyGETNodeWS                = 19081
	nginxPortOnlyGETNodeDuplex            = 19082
	nginxPortOnlyGETPHP                   = 19083
	nginxPortLBNodeRoundRobin             = 19091
	nginxPortLBNodeLeastConn              = 19092
	nginxPortLBNodeIPHash                 = 19093
	nginxPortLBNodeHash                   = 19094
	nginxPortLBphpRoundRobin              = 19095
	nginxPortLBphpLeastConn               = 19096
	nginxPortLBphpIPHash                  = 19097
	nginxPortLBphpHash                    = 19098
	nginxPortCloseHTTP11Node              = 19101
	nginxPortCloseHTTP10Node              = 19102
	nginxPortCloseHTTP11PHP               = 19103
	nginxPortCloseHTTP10PHP               = 19104
	nginxPortStripStandardNode            = 19111
	nginxPortStripStrictNode              = 19112
	nginxPortStripGETNode                 = 19113
	nginxPortStripStrictPHP               = 19114
	nginxPortCascadeDefaultNode           = 19121
	nginxPortCascadeOuterWSInnerKeepalive = 19122
	nginxPortCascadeOuterDefaultInnerWS   = 19123
	nginxPortCascadeDefaultPHP            = 19124
)

var nginxProxyPorts = []int{
	nginxPortOnlyGETNodeWS,
	nginxPortOnlyGETNodeDuplex,
	nginxPortOnlyGETPHP,
	nginxPortLBNodeRoundRobin,
	nginxPortLBNodeLeastConn,
	nginxPortLBNodeIPHash,
	nginxPortLBNodeHash,
	nginxPortLBphpRoundRobin,
	nginxPortLBphpLeastConn,
	nginxPortLBphpIPHash,
	nginxPortLBphpHash,
	nginxPortCloseHTTP11Node,
	nginxPortCloseHTTP10Node,
	nginxPortCloseHTTP11PHP,
	nginxPortCloseHTTP10PHP,
	nginxPortStripStandardNode,
	nginxPortStripStrictNode,
	nginxPortStripGETNode,
	nginxPortStripStrictPHP,
	nginxPortCascadeDefaultNode,
	nginxPortCascadeOuterWSInnerKeepalive,
	nginxPortCascadeOuterDefaultInnerWS,
	nginxPortCascadeDefaultPHP,
}

var (
	nginxNodeRuntimeTarget = nodeMatrixTarget{
		version:    "22-alpine",
		image:      nginxProxyNodeImage,
		nodePrefix: "v22.",
		major:      22,
	}
	nginxPHPRuntimeTarget = phpMatrixTarget{
		version:              "8.4-fpm",
		image:                nginxProxyPHPImage,
		phpPrefix:            "8.4.",
		expectedSAPI:         "fpm-fcgi",
		expectedServerPrefix: "nginx",
	}
)

const nginxProxyNodeWorkerScript = `'use strict';
const http = require('http');
const { pathToFileURL } = require('url');

const mode = process.argv[2] || 'none';
const format = process.argv[3] || 'cjs';
const scriptPath = process.argv[4] || '';
const nodeName = process.env.UPSTREAM_NODE || require('os').hostname();

function responseBody(req) {
  return JSON.stringify({
    business_ok: true,
    node: nodeName,
    method: req.method,
    path: req.url || '/',
  });
}

function sendFallback(req, res) {
  const payload = Buffer.from(responseBody(req), 'utf8');
  res.writeHead(200, {
    'Content-Type': 'application/json; charset=utf-8',
    'Content-Length': payload.length,
    'X-Upstream-Node': nodeName,
    'X-Custom-Banner': 'nginx-proxy-banner',
  });
  res.end(payload);
}

function handleBusiness(req, res) {
  req.on('data', () => {});
  req.on('end', () => sendFallback(req, res));
}

function fallbackUpgrade(req, socket) {
  const payload = Buffer.from(responseBody(req), 'utf8');
  const header = [
    'HTTP/1.1 200 OK',
    'Content-Type: application/json; charset=utf-8',
    'Content-Length: ' + payload.length,
    'Connection: close',
    'X-Upstream-Node: ' + nodeName,
    'X-Custom-Banner: nginx-proxy-banner',
    '',
    '',
  ].join('\r\n');
  socket.end(Buffer.concat([Buffer.from(header, 'utf8'), payload]));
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
  const middleware = await loadMiddleware();
  const server = http.createServer(handleBusiness);
  server.on('upgrade', fallbackUpgrade);
  if (middleware && typeof middleware.install === 'function') {
    middleware.install(server);
  }
  await listenWithRetry(server, 20);
  process.stdout.write('READY:8080\n');
}

main().catch((err) => {
  console.error(err && err.stack ? err.stack : String(err));
  process.exit(1);
});
`

func nginxProxyPHPRouter(nodeName string) string {
	return fmt.Sprintf(`<?php
define('UPSTREAM_NODE', %q);
$path = parse_url($_SERVER['REQUEST_URI'], PHP_URL_PATH);
$name = basename($path);
if (preg_match('/^nginx-[a-z0-9-]+\.php$/', $name)) {
    $target = __DIR__ . '/' . $name;
    if (is_file($target)) {
        $_SERVER['SCRIPT_FILENAME'] = $target;
        $_SERVER['SCRIPT_NAME'] = '/' . $name;
        $_SERVER['PHP_SELF'] = '/' . $name;
        require $target;
        exit;
    }
}
http_response_code(200);
header('Content-Type: application/json; charset=UTF-8');
header('X-Upstream-Node: ' . UPSTREAM_NODE);
header('X-Custom-Banner: nginx-proxy-banner');
echo json_encode(array(
    'business_ok' => true,
    'node' => UPSTREAM_NODE,
    'path' => $path,
    'php_version' => PHP_VERSION,
));
`, nodeName)
}

const nginxProxyMainConf = `
load_module modules/ngx_http_js_module.so;
worker_processes 2;
error_log /var/log/nginx/error.log info;
pid /run/nginx.pid;

events {
    worker_connections 4096;
}

http {
    include /etc/nginx/mime.types;
    default_type application/octet-stream;
    access_log /var/log/nginx/access.log;
    sendfile on;
    tcp_nopush on;
    tcp_nodelay on;

    map $http_upgrade $connection_upgrade {
        default upgrade;
        '' close;
    }

    set_real_ip_from 0.0.0.0/0;
    real_ip_header X-Forwarded-For;
    real_ip_recursive on;

    js_path /etc/nginx/njs;
    js_import standard_filter from /etc/nginx/njs/standard_filter.js;
    js_import strict_filter from /etc/nginx/njs/strict_filter.js;

    include /etc/nginx/conf.d/*.conf;
}
`

const nginxProxyStandardFilterJS = `
var ALLOWED = {
  "content-type": 1,
  "content-length": 1,
  "transfer-encoding": 1,
  "cache-control": 1,
  "connection": 1,
  "upgrade": 1,
  "sec-websocket-accept": 1,
  "set-cookie": 1,
  "date": 1,
  "server": 1,
};

function filter(r) {
  var keys = Object.keys(r.headersOut);
  for (var i = 0; i < keys.length; i++) {
    var key = keys[i];
    if (!ALLOWED[key.toLowerCase()]) {
      delete r.headersOut[key];
    }
  }
}

export default { filter };
`

const nginxProxyStrictFilterJS = `
var ALLOWED = {
  "content-type": 1,
  "content-length": 1,
  "transfer-encoding": 1,
  "cache-control": 1,
  "connection": 1,
  "set-cookie": 1,
  "date": 1,
  "server": 1,
};

function filter(r) {
  var keys = Object.keys(r.headersOut);
  for (var i = 0; i < keys.length; i++) {
    var key = keys[i];
    if (!ALLOWED[key.toLowerCase()]) {
      delete r.headersOut[key];
    }
  }
}

export default { filter };
`

const nginxCascadeInnerMainConf = `
worker_processes 1;
error_log /var/log/nginx/error.log info;
pid /run/nginx.pid;

events {
    worker_connections 1024;
}

http {
    include /etc/nginx/mime.types;
    default_type application/octet-stream;
    access_log /var/log/nginx/access.log;
    sendfile on;
    tcp_nopush on;
    tcp_nodelay on;

    map $http_upgrade $connection_upgrade {
        default upgrade;
        '' close;
    }

    include /etc/nginx/conf.d/*.conf;
}
`

type nginxProxySuite struct {
	nginx        *testcontainers.DockerContainer
	innerNginxes map[string]*testcontainers.DockerContainer
	host         string
	ports        map[int]string
	nodes        map[string]*testcontainers.DockerContainer
	phps         map[string]*testcontainers.DockerContainer
	envCtx       context.Context
}

type nginxSiteFixture struct {
	env      *testEnv
	siteID   string
	profile  *traffic.TrafficProfile
	script   *scriptgen.GeneratedScript
	port     int
	runtimes map[string]bool
}

type nginxProxyMode struct {
	version    string
	upgrade    string
	connection string
	onlyGET    bool
	jsFilter   string
}

type nginxLoadPolicy struct {
	name     string
	nodePort int
	phpPort  int
	pinKind  string
	nodeKeyA string
	nodeKeyB string
	phpKeyA  string
	phpKeyB  string
}

type nginxSiteSpec struct {
	name      string
	runtime   string
	profileID string
	profile   *traffic.TrafficProfile
	port      int
	headers   map[string]string
	query     map[string]string
	deploy    []string
}

func TestNginxReverseProxyAndLoadBalancerScenarios(t *testing.T) {
	javaMatrixRequireDocker(t)
	requireContainerMatrixTimeoutBudget(t, 12*time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), nginxProxyTimeout)
	defer cancel()
	suite := startNginxProxySuite(t, ctx)
	defer func() {
		if t.Failed() {
			t.Logf("nginx proxy diagnostics:\n%s", suite.diagnostics())
		}
	}()
	t.Run("OnlyGET", func(t *testing.T) {
		runNginxOnlyGETScenarios(t, ctx, suite)
	})
	t.Run("LoadBalancer", func(t *testing.T) {
		runNginxLoadBalancerScenarios(t, ctx, suite)
	})
	t.Run("ConnectionClose", func(t *testing.T) {
		runNginxConnectionCloseScenarios(t, ctx, suite)
	})
	t.Run("StripUnknownResponseHeaders", func(t *testing.T) {
		runNginxHeaderStripScenarios(t, ctx, suite)
	})
	t.Run("CascadedLoadBalancers", func(t *testing.T) {
		runNginxCascadedLoadBalancerScenarios(t, ctx, suite)
	})
}

func startNginxProxySuite(t *testing.T, ctx context.Context) *nginxProxySuite {
	t.Helper()
	network, err := tcnetwork.New(ctx)
	if err != nil {
		t.Fatalf("create nginx docker network: %v", err)
	}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), javaMatrixExecTimeout)
		defer cancel()
		_ = network.Remove(cleanCtx)
	})

	nodes := make(map[string]*testcontainers.DockerContainer, 2)
	for _, name := range []string{"node-a", "node-b"} {
		opts := []testcontainers.ContainerCustomizer{
			tcnetwork.WithNetwork([]string{name}, network),
			testcontainers.WithEnv(map[string]string{"UPSTREAM_NODE": name}),
			testcontainers.WithCmd("node", nodeMatrixSupervisorPath),
			testcontainers.WithFiles(
				testcontainers.ContainerFile{
					Reader:            strings.NewReader(nodeMatrixSupervisorScript),
					ContainerFilePath: nodeMatrixSupervisorPath,
					FileMode:          0o644,
				},
				testcontainers.ContainerFile{
					Reader:            strings.NewReader(nginxProxyNodeWorkerScript),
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
				wait.ForLog("READY:8080").
					WithPollInterval(200 * time.Millisecond).
					WithStartupTimeout(nodeMatrixStartWait),
			),
			testcontainers.WithLogger(tclog.TestLogger(t)),
		}
		ctr, runErr := testcontainers.Run(ctx, nginxProxyNodeImage, opts...)
		testcontainers.CleanupContainer(t, ctr)
		if runErr != nil {
			t.Fatalf("start %s: %v\n%s", name, runErr, readContainerLogs(ctr))
		}
		nodes[name] = ctr
	}

	phps := make(map[string]*testcontainers.DockerContainer, 2)
	for _, name := range []string{"php-a", "php-b"} {
		opts := []testcontainers.ContainerCustomizer{
			tcnetwork.WithNetwork([]string{name}, network),
			testcontainers.WithFiles(testcontainers.ContainerFile{
				Reader:            strings.NewReader(nginxProxyPHPRouter(name)),
				ContainerFilePath: nginxProxyPHPFileRoot + "/router.php",
				FileMode:          0o644,
			}),
			testcontainers.WithWaitStrategy(
				wait.ForListeningPort("9000/tcp").WithStartupTimeout(nodeMatrixStartWait),
			),
			testcontainers.WithLogger(tclog.TestLogger(t)),
		}
		ctr, runErr := testcontainers.Run(ctx, nginxProxyPHPImage, opts...)
		testcontainers.CleanupContainer(t, ctr)
		if runErr != nil {
			t.Fatalf("start %s: %v\n%s", name, runErr, readContainerLogs(ctr))
		}
		phps[name] = ctr
	}

	innerNginxes := make(map[string]*testcontainers.DockerContainer, 2)
	for _, name := range []string{"nginx-l2-a", "nginx-l2-b"} {
		innerOpts := []testcontainers.ContainerCustomizer{
			tcnetwork.WithNetwork([]string{name}, network),
			testcontainers.WithFiles(
				testcontainers.ContainerFile{
					Reader:            strings.NewReader(nginxCascadeInnerMainConf),
					ContainerFilePath: "/etc/nginx/nginx.conf",
					FileMode:          0o644,
				},
				testcontainers.ContainerFile{
					Reader:            strings.NewReader(buildNginxCascadeInnerConf(name)),
					ContainerFilePath: "/etc/nginx/conf.d/default.conf",
					FileMode:          0o644,
				},
			),
			testcontainers.WithWaitStrategy(
				wait.ForLog("start worker process").
					WithPollInterval(200 * time.Millisecond).
					WithStartupTimeout(nodeMatrixStartWait),
			),
			testcontainers.WithLogger(tclog.TestLogger(t)),
		}
		ctr, runErr := testcontainers.Run(ctx, nginxProxyImage, innerOpts...)
		testcontainers.CleanupContainer(t, ctr)
		if runErr != nil {
			t.Fatalf("start %s: %v\n%s", name, runErr, readContainerLogs(ctr))
		}
		innerNginxes[name] = ctr
	}

	exposed := make([]string, 0, len(nginxProxyPorts))
	for _, port := range nginxProxyPorts {
		exposed = append(exposed, strconv.Itoa(port)+"/tcp")
	}
	nginxOpts := []testcontainers.ContainerCustomizer{
		tcnetwork.WithNetwork([]string{"nginx"}, network),
		testcontainers.WithExposedPorts(exposed...),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(nginxProxyMainConf),
				ContainerFilePath: "/etc/nginx/nginx.conf",
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(buildNginxProxyScenariosConf()),
				ContainerFilePath: "/etc/nginx/conf.d/default.conf",
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(nginxProxyStandardFilterJS),
				ContainerFilePath: "/etc/nginx/njs/standard_filter.js",
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(nginxProxyStrictFilterJS),
				ContainerFilePath: "/etc/nginx/njs/strict_filter.js",
				FileMode:          0o644,
			},
		),
		testcontainers.WithWaitStrategy(
			wait.ForListeningPort(strconv.Itoa(nginxPortOnlyGETNodeWS) + "/tcp").
				WithStartupTimeout(nodeMatrixStartWait),
		),
		testcontainers.WithLogger(tclog.TestLogger(t)),
	}
	for _, port := range nginxProxyPorts {
		nginxOpts = appendLoopbackPortBinding(ctx, nginxOpts, strconv.Itoa(port)+"/tcp")
	}
	nginx, err := testcontainers.Run(ctx, nginxProxyImage, nginxOpts...)
	testcontainers.CleanupContainer(t, nginx)
	if err != nil {
		t.Fatalf("start nginx: %v\nnginx:\n%s\nnginx-l2-a:\n%s\nnginx-l2-b:\n%s\nnode-a:\n%s\nnode-b:\n%s\nphp-a:\n%s\nphp-b:\n%s",
			err,
			readContainerLogs(nginx),
			readContainerLogs(innerNginxes["nginx-l2-a"]),
			readContainerLogs(innerNginxes["nginx-l2-b"]),
			readContainerLogs(nodes["node-a"]),
			readContainerLogs(nodes["node-b"]),
			readContainerLogs(phps["php-a"]),
			readContainerLogs(phps["php-b"]),
		)
	}
	host, err := nginx.Host(ctx)
	if err != nil {
		t.Fatalf("resolve nginx host: %v", err)
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	ports := make(map[int]string, len(nginxProxyPorts))
	for _, port := range nginxProxyPorts {
		mapped, mapErr := nginx.MappedPort(ctx, strconv.Itoa(port)+"/tcp")
		if mapErr != nil {
			t.Fatalf("resolve nginx mapped port %d: %v", port, mapErr)
		}
		ports[port] = mapped.Port()
	}
	return &nginxProxySuite{
		nginx:        nginx,
		innerNginxes: innerNginxes,
		host:         host,
		ports:        ports,
		nodes:        nodes,
		phps:         phps,
		envCtx:       ctx,
	}
}

func (s *nginxProxySuite) url(port int) string {
	return "http://" + net.JoinHostPort(s.host, s.ports[port])
}

func (s *nginxProxySuite) diagnostics() string {
	var b strings.Builder
	b.WriteString("nginx:\n")
	b.WriteString(readContainerLogs(s.nginx))
	for _, name := range []string{"nginx-l2-a", "nginx-l2-b"} {
		b.WriteString("\n")
		b.WriteString(name)
		b.WriteString(":\n")
		b.WriteString(readContainerLogs(s.innerNginxes[name]))
	}
	for _, name := range []string{"node-a", "node-b"} {
		b.WriteString("\n")
		b.WriteString(name)
		b.WriteString(":\n")
		b.WriteString(readContainerLogs(s.nodes[name]))
	}
	for _, name := range []string{"php-a", "php-b"} {
		b.WriteString("\n")
		b.WriteString(name)
		b.WriteString(":\n")
		b.WriteString(readContainerLogs(s.phps[name]))
	}
	return b.String()
}

func buildNginxProxyScenariosConf() string {
	var b strings.Builder
	b.WriteString(`
upstream node_a_only { server node-a:8080 max_fails=0; }
upstream php_a_only { server php-a:9000 max_fails=0; }
upstream node_round_robin { server node-a:8080 max_fails=0; server node-b:8080 max_fails=0; }
upstream node_least_conn { least_conn; server node-a:8080 max_fails=0; server node-b:8080 max_fails=0; }
upstream node_ip_hash { ip_hash; server node-a:8080 max_fails=0; server node-b:8080 max_fails=0; }
upstream node_hash { hash $arg_shard consistent; server node-a:8080 max_fails=0; server node-b:8080 max_fails=0; }
upstream php_round_robin { server php-a:9000 max_fails=0; server php-b:9000 max_fails=0; }
upstream php_least_conn { least_conn; server php-a:9000 max_fails=0; server php-b:9000 max_fails=0; }
upstream php_ip_hash { ip_hash; server php-a:9000 max_fails=0; server php-b:9000 max_fails=0; }
upstream php_hash { hash $arg_shard consistent; server php-a:9000 max_fails=0; server php-b:9000 max_fails=0; }
upstream cascade_l2_default_node { zone cascade_l2_default_node 64k; server nginx-l2-a:8080 max_fails=0; server nginx-l2-b:8080 max_fails=0; }
upstream cascade_l2_keepalive_node { zone cascade_l2_keepalive_node 64k; least_conn; server nginx-l2-a:8081 max_fails=0; server nginx-l2-b:8081 max_fails=0; }
upstream cascade_l2_inner_ws_node { zone cascade_l2_inner_ws_node 64k; server nginx-l2-a:8082 max_fails=0; server nginx-l2-b:8082 max_fails=0; }
upstream cascade_l2_default_php { zone cascade_l2_default_php 64k; server nginx-l2-a:8083 max_fails=0; server nginx-l2-b:8083 max_fails=0; }
`)
	b.WriteString(nginxProxyServer(nginxPortOnlyGETNodeWS, "node_a_only", nginxProxyMode{
		version: "1.1", upgrade: "$http_upgrade", connection: "$connection_upgrade", onlyGET: true,
	}))
	b.WriteString(nginxProxyServer(nginxPortOnlyGETNodeDuplex, "node_a_only", nginxProxyMode{
		version: "1.1", upgrade: "", connection: "", onlyGET: true,
	}))
	b.WriteString(nginxProxyPHPServer(nginxPortOnlyGETPHP, "php_a_only", nginxProxyMode{onlyGET: true}))
	b.WriteString(nginxProxyServer(nginxPortLBNodeRoundRobin, "node_round_robin", nginxProxyMode{
		version: "1.1", upgrade: "$http_upgrade", connection: "$connection_upgrade",
	}))
	b.WriteString(nginxProxyServer(nginxPortLBNodeLeastConn, "node_least_conn", nginxProxyMode{
		version: "1.1", upgrade: "$http_upgrade", connection: "$connection_upgrade",
	}))
	b.WriteString(nginxProxyServer(nginxPortLBNodeIPHash, "node_ip_hash", nginxProxyMode{
		version: "1.1", upgrade: "$http_upgrade", connection: "$connection_upgrade",
	}))
	b.WriteString(nginxProxyServer(nginxPortLBNodeHash, "node_hash", nginxProxyMode{
		version: "1.1", upgrade: "$http_upgrade", connection: "$connection_upgrade",
	}))
	b.WriteString(nginxProxyPHPServer(nginxPortLBphpRoundRobin, "php_round_robin", nginxProxyMode{}))
	b.WriteString(nginxProxyPHPServer(nginxPortLBphpLeastConn, "php_least_conn", nginxProxyMode{}))
	b.WriteString(nginxProxyPHPServer(nginxPortLBphpIPHash, "php_ip_hash", nginxProxyMode{}))
	b.WriteString(nginxProxyPHPServer(nginxPortLBphpHash, "php_hash", nginxProxyMode{}))
	b.WriteString(nginxProxyServer(nginxPortCloseHTTP11Node, "node_a_only", nginxProxyMode{
		version: "1.1", upgrade: "", connection: `"close"`,
	}))
	b.WriteString(nginxProxyServer(nginxPortCloseHTTP10Node, "node_a_only", nginxProxyMode{
		version: "1.0", upgrade: "", connection: `"close"`,
	}))
	b.WriteString(nginxProxyPHPServer(nginxPortCloseHTTP11PHP, "php_a_only", nginxProxyMode{
		version: "1.1", connection: `"close"`,
	}))
	b.WriteString(nginxProxyPHPServer(nginxPortCloseHTTP10PHP, "php_a_only", nginxProxyMode{
		version: "1.0", connection: `"close"`,
	}))
	b.WriteString(nginxProxyServer(nginxPortStripStandardNode, "node_a_only", nginxProxyMode{
		version: "1.1", upgrade: "$http_upgrade", connection: "$connection_upgrade", jsFilter: "standard_filter",
	}))
	b.WriteString(nginxProxyServer(nginxPortStripStrictNode, "node_a_only", nginxProxyMode{
		version: "1.1", upgrade: "$http_upgrade", connection: "$connection_upgrade", jsFilter: "strict_filter",
	}))
	b.WriteString(nginxProxyServer(nginxPortStripGETNode, "node_a_only", nginxProxyMode{
		version: "1.1", upgrade: "$http_upgrade", connection: "$connection_upgrade", onlyGET: true, jsFilter: "standard_filter",
	}))
	b.WriteString(nginxProxyPHPServer(nginxPortStripStrictPHP, "php_a_only", nginxProxyMode{jsFilter: "strict_filter"}))
	b.WriteString(nginxDefaultCommonProxyServer(nginxPortCascadeDefaultNode, "cascade_l2_default_node"))
	b.WriteString(nginxProxyServer(nginxPortCascadeOuterWSInnerKeepalive, "cascade_l2_keepalive_node", nginxProxyMode{
		version: "1.1", upgrade: "$http_upgrade", connection: "$connection_upgrade",
	}))
	b.WriteString(nginxDefaultCommonProxyServer(nginxPortCascadeOuterDefaultInnerWS, "cascade_l2_inner_ws_node"))
	b.WriteString(nginxDefaultCommonProxyServer(nginxPortCascadeDefaultPHP, "cascade_l2_default_php"))
	return b.String()
}

func nginxDefaultCommonProxyServer(port int, upstream string) string {
	return fmt.Sprintf(`
server {
    listen %d;
    server_name _;
    location / {
        proxy_pass http://%s;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    }
}
`, port, upstream)
}

func buildNginxCascadeInnerConf(l2Name string) string {
	return fmt.Sprintf(`
upstream l2_node_default { zone l2_node_default 64k; server node-a:8080 max_fails=0; server node-b:8080 max_fails=0; }
upstream l2_node_keepalive { zone l2_node_keepalive 64k; least_conn; server node-a:8080 max_fails=0; server node-b:8080 max_fails=0; keepalive 16; }
upstream l2_php_default { zone l2_php_default 64k; server php-a:9000 max_fails=0; server php-b:9000 max_fails=0; }

server {
    listen 8080;
    server_name _;
    location = /__probe {
        add_header X-Cascade-L2 %q always;
        proxy_pass http://l2_node_default;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    }
    location / {
        proxy_pass http://l2_node_default;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    }
}

server {
    listen 8081;
    server_name _;
    location = /__probe {
        add_header X-Cascade-L2 %q always;
        proxy_pass http://l2_node_keepalive;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    }
    location / {
        proxy_pass http://l2_node_keepalive;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    }
}

server {
    listen 8082;
    server_name _;
    location = /__probe {
        add_header X-Cascade-L2 %q always;
        proxy_pass http://l2_node_default;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    }
    location / {
        proxy_pass http://l2_node_default;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
    }
}

server {
    listen 8083;
    server_name _;
    location = /__probe {
        add_header X-Cascade-L2 %q always;
        fastcgi_pass l2_php_default;
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME /var/www/html/router.php;
        fastcgi_param SCRIPT_NAME /router.php;
    }
    location / {
        fastcgi_pass l2_php_default;
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME /var/www/html/router.php;
        fastcgi_param SCRIPT_NAME /router.php;
    }
}
`, l2Name, l2Name, l2Name, l2Name)
}

func nginxProxyServer(port int, upstream string, mode nginxProxyMode) string {
	var b strings.Builder
	fmt.Fprintf(&b, `
server {
    listen %d;
    server_name _;
    client_max_body_size 32m;
    large_client_header_buffers 8 64k;
    keepalive_timeout %s;
    proxy_http_version %s;
    proxy_buffer_size 64k;
    proxy_buffers 16 64k;
    proxy_busy_buffers_size 128k;
    proxy_connect_timeout 15s;
    proxy_read_timeout 180s;
    proxy_send_timeout 180s;
`, port, nginxKeepaliveTimeout(mode), mode.version)
	b.WriteString("    location / {\n")
	if mode.jsFilter != "" {
		fmt.Fprintf(&b, "        js_header_filter %s.filter;\n", mode.jsFilter)
	}
	fmt.Fprintf(&b, "        proxy_pass http://%s;\n", upstream)
	b.WriteString("        proxy_set_header Host $host;\n")
	b.WriteString("        proxy_set_header X-Real-IP $remote_addr;\n")
	b.WriteString("        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;\n")
	fmt.Fprintf(&b, "        proxy_set_header Upgrade %s;\n", nginxHeaderValue(mode.upgrade))
	fmt.Fprintf(&b, "        proxy_set_header Connection %s;\n", nginxHeaderValue(mode.connection))
	b.WriteString("        proxy_buffering off;\n")
	b.WriteString("        proxy_request_buffering off;\n")
	if mode.onlyGET {
		b.WriteString("        limit_except GET { deny all; }\n")
	}
	b.WriteString("    }\n}\n")
	return b.String()
}

func nginxProxyPHPServer(port int, upstream string, mode nginxProxyMode) string {
	var b strings.Builder
	fmt.Fprintf(&b, `
server {
    listen %d;
    server_name _;
    client_max_body_size 32m;
    large_client_header_buffers 8 64k;
    keepalive_timeout %s;
    fastcgi_buffer_size 64k;
    fastcgi_buffers 16 64k;
    fastcgi_busy_buffers_size 128k;
    fastcgi_connect_timeout 15s;
    fastcgi_read_timeout 180s;
    fastcgi_send_timeout 180s;
`, port, nginxKeepaliveTimeout(mode))
	b.WriteString("    location / {\n")
	if mode.jsFilter != "" {
		fmt.Fprintf(&b, "        js_header_filter %s.filter;\n", mode.jsFilter)
	}
	fmt.Fprintf(&b, "        fastcgi_pass %s;\n", upstream)
	b.WriteString("        include fastcgi_params;\n")
	b.WriteString("        fastcgi_param SCRIPT_FILENAME /var/www/html/router.php;\n")
	b.WriteString("        fastcgi_param SCRIPT_NAME /router.php;\n")
	b.WriteString("        fastcgi_buffering off;\n")
	b.WriteString("        fastcgi_request_buffering off;\n")
	if mode.onlyGET {
		b.WriteString("        limit_except GET { deny all; }\n")
	}
	b.WriteString("    }\n}\n")
	return b.String()
}

func nginxHeaderValue(value string) string {
	if strings.HasPrefix(value, `"`) {
		return value
	}
	if value == "" {
		return `""`
	}
	return value
}

func nginxKeepaliveTimeout(mode nginxProxyMode) string {
	if strings.Contains(mode.connection, "close") {
		return "0"
	}
	return "65s"
}

func (s *nginxProxySuite) deployNodeScript(
	t *testing.T,
	ctx context.Context,
	siteID string,
	content string,
	deployed map[string]bool,
) {
	t.Helper()
	for _, name := range []string{"node-a", "node-b"} {
		target := &nodeMatrixContainer{ctr: s.nodes[name]}
		if deployed[name] {
			filename := fmt.Sprintf("nginx-%s.cjs", sanitizeNginxID(siteID))
			target.deployMiddleware(t, ctx, filename, content, "install", "cjs", nil)
			continue
		}
		target.switchWorker(t, ctx, "none", "cjs", "", "", "")
	}
}

func (s *nginxProxySuite) deployPHPScript(
	t *testing.T,
	ctx context.Context,
	filename string,
	content string,
	deployed map[string]bool,
) {
	t.Helper()
	for _, name := range []string{"php-a", "php-b"} {
		if !deployed[name] {
			continue
		}
		remote := nginxProxyPHPFileRoot + "/" + filename
		if err := s.phps[name].CopyToContainer(ctx, []byte(content), remote, 0o644); err != nil {
			t.Fatalf("copy PHP script to %s: %v", name, err)
		}
	}
}

func (s *nginxProxySuite) createSite(
	t *testing.T,
	ctx context.Context,
	spec nginxSiteSpec,
) *nginxSiteFixture {
	t.Helper()
	env := newTestEnv(t)
	createIn := app.CreateSiteInput{
		Name:              spec.name,
		Runtime:           spec.runtime,
		CustomHeaders:     spec.headers,
		CustomQueryParams: spec.query,
	}
	if spec.profile != nil {
		createIn.TrafficProfile = spec.profile
	} else {
		createIn.TrafficProfileID = spec.profileID
	}
	site, err := env.svc.CreateSite(ctx, createIn)
	if err != nil {
		t.Fatalf("CreateSite(%s): %v", spec.name, err)
	}
	scriptProfile := "cjs"
	if spec.runtime == "php" {
		scriptProfile = "standalone"
	}
	var targetProfile *traffic.TrafficProfile
	if spec.profile != nil {
		targetProfile = spec.profile
	}
	gen, err := env.svc.GenerateScriptWithRequest(
		ctx, app.AdminActor(), site.ID, app.GenerateScriptRequest{
			Profile:        scriptProfile,
			TrafficProfile: targetProfile,
		},
	)
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(%s): %v", spec.name, err)
	}
	deployed := make(map[string]bool)
	for _, name := range spec.deploy {
		deployed[name] = true
	}
	var endpoint string
	if spec.runtime == "nodejs" {
		s.deployNodeScript(t, ctx, site.ID, gen.Content, deployed)
		endpoint = s.url(spec.port) + "/business"
	} else {
		filename := "nginx-" + sanitizeNginxID(site.ID) + ".php"
		s.deployPHPScript(t, ctx, filename, gen.Content, deployed)
		endpoint = s.url(spec.port) + "/" + filename
	}
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite(%s): %v", spec.name, err)
	}
	return &nginxSiteFixture{
		env:      env,
		siteID:   site.ID,
		profile:  targetProfile,
		script:   gen,
		port:     spec.port,
		runtimes: deployed,
	}
}

func sanitizeNginxID(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('-')
	}
	return strings.Trim(b.String(), "-")
}

func decodeNginxSnapshot(t *testing.T, body string) diag.SysInfoSnapshot {
	t.Helper()
	var snapshot diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(body), &snapshot); err != nil {
		t.Fatalf("decode diagnostic snapshot: %v\n%s", err, body)
	}
	return snapshot
}

func assertNginxConnected(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	runtime string,
) *app.ConnectResult {
	t.Helper()
	result, err := fixture.env.svc.ConnectSite(ctx, app.AdminActor(), fixture.siteID)
	if err != nil {
		t.Fatalf("ConnectSite(%s): %v", runtime, err)
	}
	wantPrefix := "nodejs v22."
	if runtime == "php" {
		wantPrefix = "php 8.4."
	}
	if !strings.HasPrefix(result.RuntimeReported, wantPrefix) {
		t.Fatalf("runtime reported = %q, want prefix %q", result.RuntimeReported, wantPrefix)
	}
	if !result.AutoCollected || result.InitialSnapshot == nil {
		t.Fatalf("initial connection did not auto-collect diagnostics: auto=%v err=%q",
			result.AutoCollected, result.AutoCollectErr)
	}
	snapshot := decodeNginxSnapshot(t, result.InitialSnapshot.BodyJSON)
	if runtime == "php" {
		assertPHPMatrixDiagnostics(t, &snapshot, nginxPHPRuntimeTarget)
	} else {
		assertNodeMatrixDiagnostics(t, &snapshot, nginxNodeRuntimeTarget)
	}
	stored, err := fixture.env.svc.GetSnapshot(ctx, fixture.siteID, result.InitialSnapshot.RunID)
	if err != nil {
		t.Fatalf("GetSnapshot after connect: %v", err)
	}
	if stored.Runtime != runtime || strings.TrimSpace(stored.SummaryText) == "" {
		t.Fatalf("persisted snapshot runtime=%q summary=%q", stored.Runtime, stored.SummaryText)
	}
	heartbeat, err := fixture.env.svc.CheckConnection(ctx, app.AdminActor(), fixture.siteID)
	if err != nil || !strings.HasPrefix(heartbeat, wantPrefix) {
		t.Fatalf("CheckConnection(%s) runtime=%q err=%v", runtime, heartbeat, err)
	}
	return result
}

func assertNginxCollectDiagnostics(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	runtime string,
) {
	t.Helper()
	snapshot, _, err := fixture.env.svc.CollectSnapshot(
		ctx, app.AdminActor(), fixture.siteID, "nginx-proxy-"+runtime+"-"+time.Now().Format("150405.000000000"),
	)
	if err != nil {
		t.Fatalf("CollectSnapshot(%s): %v", runtime, err)
	}
	stored, err := fixture.env.svc.GetSnapshot(ctx, fixture.siteID, snapshot.RunID)
	if err != nil {
		t.Fatalf("GetSnapshot(%s): %v", runtime, err)
	}
	parsed := decodeNginxSnapshot(t, stored.BodyJSON)
	if runtime == "php" {
		assertPHPMatrixDiagnostics(t, &parsed, nginxPHPRuntimeTarget)
	} else {
		assertNodeMatrixDiagnostics(t, &parsed, nginxNodeRuntimeTarget)
	}
}

func assertNginxPluginSuite(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	runtime string,
) {
	t.Helper()
	assertNginxCollectDiagnostics(t, ctx, fixture, runtime)
	listResp, err := fixture.env.svc.ExecBuiltinPlugin(
		ctx,
		app.AdminActor(),
		fixture.siteID,
		assets.PluginIDFsManager,
		map[string]string{
			"action":        "list",
			"path":          "/tmp",
			"page_size":     "16",
			"allowed_roots": "/tmp",
		},
		15000,
	)
	if err != nil || listResp.Result["ok"] != "1" {
		t.Fatalf("fs.manager list via %s: resp=%+v err=%v", runtime, listResp, err)
	}
	cmdResp, err := fixture.env.svc.ExecCommand(ctx, app.AdminActor(), fixture.siteID, cmdexec.ExecRequest{
		Cmd:   "printf noone-nginx-plugin-ok",
		Cwd:   "/tmp",
		Shell: "sh",
	})
	if err != nil || cmdResp.ExitCode != 0 || !strings.Contains(cmdResp.Stdout, "noone-nginx-plugin-ok") {
		t.Fatalf("cmd.exec via %s: resp=%+v err=%v", runtime, cmdResp, err)
	}

	payload := nginxDeterministicPayload(96 * 1024)
	path := fmt.Sprintf("/tmp/nginx-proxy-%s-%d.bin", sanitizeNginxID(fixture.siteID), time.Now().UnixNano())
	writeResp, err := fixture.env.svc.FileWrite(ctx, app.AdminActor(), fixture.siteID, fsmanager.WriteRequest{
		Path:         path,
		Content:      payload,
		Overwrite:    true,
		AllowedRoots: []string{"/tmp"},
	})
	if err != nil || writeResp.BytesWritten != int64(len(payload)) {
		t.Fatalf("fs.manager write via %s: resp=%+v err=%v", runtime, writeResp, err)
	}
	if len(fixture.runtimes) > 1 {
		return
	}
	readResp, err := fixture.env.svc.FileRead(ctx, app.AdminActor(), fixture.siteID, fsmanager.ReadRequest{
		Path:         path,
		Mode:         "bytes",
		Limit:        len(payload),
		AllowedRoots: []string{"/tmp"},
	})
	if err != nil {
		t.Fatalf("fs.manager read via %s: %v", runtime, err)
	}
	if !bytes.Equal(readResp.Content, payload) {
		t.Fatalf("fs.manager read via %s returned %d bytes, want %d", runtime, len(readResp.Content), len(payload))
	}
}

func nginxDeterministicPayload(size int) []byte {
	payload := make([]byte, size)
	for i := range payload {
		payload[i] = byte((i*31 + i/251) % 251)
	}
	return payload
}

func assertNginxPHPStreamlessFallback(t *testing.T, ctx context.Context, fixture *nginxSiteFixture) {
	t.Helper()
	_, err := fixture.env.svc.UpgradeSiteTransport(ctx, app.AdminActor(), fixture.siteID, "auto")
	var sessionErr *session.SessionError
	if !errors.As(err, &sessionErr) || sessionErr.Code != session.ErrCodeStreamUnsupported {
		t.Fatalf("UpgradeSiteTransport(PHP) error = %v, want stream_unsupported", err)
	}
	runtime, checkErr := fixture.env.svc.CheckConnection(ctx, app.AdminActor(), fixture.siteID)
	if checkErr != nil || !strings.HasPrefix(runtime, "php 8.4.") {
		t.Fatalf("CheckConnection(PHP after streamless probe) runtime=%q err=%v", runtime, checkErr)
	}
}

func assertNginxTransportUpgrade(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	preferred string,
	want handshake.TransportMode,
) {
	t.Helper()
	result, err := fixture.env.svc.UpgradeSiteTransport(ctx, app.AdminActor(), fixture.siteID, preferred)
	if err != nil {
		t.Fatalf("UpgradeSiteTransport(%s): %v", preferred, err)
	}
	if result.ActiveTransport != string(want) {
		t.Fatalf("active transport = %q, want %q (preferred=%s)", result.ActiveTransport, want, preferred)
	}
}

func openNginxEchoStream(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
) *mux.Stream {
	t.Helper()
	hop, ok := fixture.env.svc.ResolveHop(fixture.siteID)
	if !ok || hop == nil {
		t.Fatalf("ResolveHop(%s) failed", fixture.siteID)
	}
	endpoint, err := fixture.env.svc.AcquireHopSession(ctx, hop)
	if err != nil {
		t.Fatalf("AcquireHopSession: %v", err)
	}
	stream, err := endpoint.OpenStream(ctx, "echo", nil)
	if err != nil {
		t.Fatalf("OpenStream(echo): %v", err)
	}
	return stream
}

func nginxStreamRoundTrip(t *testing.T, stream *mux.Stream, payload []byte) {
	t.Helper()
	if err := stream.SetDeadline(time.Now().Add(60 * time.Second)); err != nil {
		t.Fatalf("SetDeadline(echo): %v", err)
	}
	writeErr := make(chan error, 1)
	go func() {
		_, err := stream.Write(payload)
		writeErr <- err
	}()
	received := make([]byte, len(payload))
	if _, err := io.ReadFull(stream, received); err != nil {
		t.Fatalf("read echo payload (%d bytes): %v", len(payload), err)
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("write echo payload (%d bytes): %v", len(payload), err)
	}
	if !bytes.Equal(received, payload) {
		t.Fatalf("echo payload mismatch: got %d bytes, want %d", len(received), len(payload))
	}
}

func assertNginxStreamWithPlugins(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	expected handshake.TransportMode,
	payloadSize int,
	repeatedUnaryChecks int,
) {
	t.Helper()
	stream := openNginxEchoStream(t, ctx, fixture)
	defer stream.Close()
	firstPayload := nginxDeterministicPayload(payloadSize)
	nginxStreamRoundTrip(t, stream, firstPayload)
	assertNginxPluginSuite(t, ctx, fixture, "nodejs")
	for range repeatedUnaryChecks {
		heartbeat, err := fixture.env.svc.CheckConnection(ctx, app.AdminActor(), fixture.siteID)
		if err != nil || !strings.HasPrefix(heartbeat, "nodejs v22.") {
			t.Fatalf("CheckConnection during active mux: runtime=%q err=%v", heartbeat, err)
		}
		if _, pluginErr := fixture.env.svc.ExecBuiltinPlugin(
			ctx,
			app.AdminActor(),
			fixture.siteID,
			assets.PluginIDFsManager,
			map[string]string{
				"action":        "list",
				"path":          "/tmp",
				"page_size":     "8",
				"allowed_roots": "/tmp",
			},
			15000,
		); pluginErr != nil {
			t.Fatalf("repeated fs.manager execution %d: %v", repeatedUnaryChecks, pluginErr)
		}
	}
	active := fixture.env.svc.ActiveTransportForSite(fixture.siteID)
	if active != string(expected) {
		t.Fatalf("active transport during plugins = %q, want %q", active, expected)
	}
	secondPayload := nginxDeterministicPayload(payloadSize)
	nginxStreamRoundTrip(t, stream, secondPayload)
}

func assertNginxPHPFixture(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	repeatedUnaryChecks int,
) {
	t.Helper()
	assertNginxConnected(t, ctx, fixture, "php")
	assertNginxPHPStreamlessFallback(t, ctx, fixture)
	assertNginxPluginSuite(t, ctx, fixture, "php")
	for range repeatedUnaryChecks {
		runtime, err := fixture.env.svc.CheckConnection(ctx, app.AdminActor(), fixture.siteID)
		if err != nil || !strings.HasPrefix(runtime, "php 8.4.") {
			t.Fatalf("repeated PHP CheckConnection runtime=%q err=%v", runtime, err)
		}
		if _, pluginErr := fixture.env.svc.ExecBuiltinPlugin(
			ctx,
			app.AdminActor(),
			fixture.siteID,
			assets.PluginIDFsManager,
			map[string]string{
				"action":        "list",
				"path":          "/tmp",
				"page_size":     "8",
				"allowed_roots": "/tmp",
			},
			15000,
		); pluginErr != nil {
			t.Fatalf("repeated PHP plugin execution: %v", pluginErr)
		}
	}
}

func assertNginxPOSTBlocked(t *testing.T, ctx context.Context, endpoint string) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader("blocked"))
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST probe %s: %v", endpoint, err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST probe %s status=%d body=%q, want 403 or 405", endpoint, resp.StatusCode, string(body))
	}
}

func assertNginxStrippedProbe(t *testing.T, ctx context.Context, endpoint string) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("strip probe %s: %v", endpoint, err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"business_ok":true`) {
		t.Fatalf("strip probe %s status=%d body=%q", endpoint, resp.StatusCode, string(body))
	}
	if got := resp.Header.Get("X-Upstream-Node"); got != "" {
		t.Fatalf("X-Upstream-Node was not stripped: %q", got)
	}
	if got := resp.Header.Get("X-Custom-Banner"); got != "" {
		t.Fatalf("X-Custom-Banner was not stripped: %q", got)
	}
}

func assertNginxRawConnectionClose(t *testing.T, ctx context.Context, address string) {
	t.Helper()
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		t.Fatalf("dial connection-close probe %s: %v", address, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(conn, "GET /__probe HTTP/1.1\r\nHost: localhost\r\nConnection: keep-alive\r\n\r\n"); err != nil {
		t.Fatalf("write connection-close probe: %v", err)
	}
	headers, err := readNginxRawHeaders(conn)
	if err != nil {
		t.Fatalf("read connection-close probe: %v", err)
	}
	if !strings.HasPrefix(strings.ToUpper(headers), "HTTP/1.") || !strings.Contains(strings.ToLower(headers), "\r\nconnection: close\r\n") {
		t.Fatalf("probe response missing Connection: close:\n%s", headers)
	}
}

func readNginxRawHeaders(reader io.Reader) (string, error) {
	var b strings.Builder
	buf := make([]byte, 1)
	for !strings.HasSuffix(b.String(), "\r\n\r\n") {
		if _, err := io.ReadFull(reader, buf); err != nil {
			return b.String(), err
		}
		b.WriteByte(buf[0])
		if b.Len() > 64*1024 {
			return b.String(), errors.New("response headers exceed 64 KiB")
		}
	}
	return b.String(), nil
}

func nginxGETQueryProfile(id string, cookieResponse bool) traffic.TrafficProfile {
	responseCarrier := traffic.CarrierSpec{
		Type:      traffic.CarrierHeader,
		FieldName: "X-Trace-Ack",
	}
	if cookieResponse {
		responseCarrier = traffic.CarrierSpec{
			Type:      traffic.CarrierCookie,
			FieldName: "NNEP_ACK",
		}
	}
	profile := traffic.TrafficProfile{
		ID:      id,
		Name:    "Nginx GET Query",
		Builtin: false,
		Request: traffic.RequestSpec{
			Method: http.MethodGet,
			Match: []traffic.MatchRule{
				{Location: "query", Name: "nnep_probe", Op: "exists"},
			},
			Carrier: traffic.CarrierSpec{
				Type:      traffic.CarrierQuery,
				FieldName: "nnep_probe",
			},
			Encoding: traffic.EncodingBase64URL,
		},
		Response: traffic.ResponseSpec{
			StatusCode:     http.StatusOK,
			ContentType:    "text/plain; charset=utf-8",
			Carrier:        responseCarrier,
			Encoding:       traffic.EncodingBase64URL,
			FallbackStatus: http.StatusNotFound,
		},
	}
	withHash, err := profile.WithHash()
	if err != nil {
		panic(err)
	}
	return withHash
}

func nginxRouteKeyFor(policy nginxLoadPolicy, runtime, key string) (map[string]string, map[string]string) {
	if policy.pinKind == "ip" {
		return map[string]string{"X-Forwarded-For": key}, nil
	}
	if policy.pinKind == "hash" {
		return nil, map[string]string{"shard": key}
	}
	return nil, nil
}

func nginxPolicyKey(policy nginxLoadPolicy, runtime, side string) string {
	if runtime == "nodejs" {
		if side == "a" {
			return policy.nodeKeyA
		}
		return policy.nodeKeyB
	}
	if side == "a" {
		return policy.phpKeyA
	}
	return policy.phpKeyB
}

func (s *nginxProxySuite) discoverRouteKeys(
	t *testing.T,
	ctx context.Context,
	port int,
	pinKind string,
	wantPrefix string,
) (string, string) {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second}
	var keyA, keyB string
	for i := 1; i <= 254 && (keyA == "" || keyB == ""); i++ {
		key := fmt.Sprintf("198.51.%d.1", i)
		path := "/__probe"
		headers := map[string]string{}
		if pinKind == "hash" {
			key = fmt.Sprintf("shard-%d", i)
			path += "?shard=" + key
		} else {
			headers["X-Forwarded-For"] = key
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url(port)+path, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("discover route key %s: %v", key, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		node := resp.Header.Get("X-Upstream-Node")
		if node == wantPrefix+"-a" && keyA == "" {
			keyA = key
		}
		if node == wantPrefix+"-b" && keyB == "" {
			keyB = key
		}
	}
	if keyA == "" || keyB == "" {
		t.Fatalf("could not discover %s route keys for port %d: a=%q b=%q", pinKind, port, keyA, keyB)
	}
	return keyA, keyB
}

func (s *nginxProxySuite) assertRouteProbe(
	t *testing.T,
	ctx context.Context,
	port int,
	pinKind string,
	key string,
	wantNode string,
) {
	t.Helper()
	path := "/__probe"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url(port)+path, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	if pinKind == "hash" {
		req.URL.RawQuery = "shard=" + key
	} else {
		req.Header.Set("X-Forwarded-For", key)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("route probe %s: %v", key, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if got := resp.Header.Get("X-Upstream-Node"); got != wantNode || resp.StatusCode != http.StatusOK {
		t.Fatalf("route probe key=%s status=%d node=%q, want 200/%s", key, resp.StatusCode, got, wantNode)
	}
}

func assertNginxBothNodesReachable(
	t *testing.T,
	ctx context.Context,
	s *nginxProxySuite,
	port int,
	prefix string,
) {
	t.Helper()
	seen := make(map[string]bool)
	client := &http.Client{Timeout: 10 * time.Second}
	for range 32 {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.url(port)+"/__probe", http.NoBody)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("upstream balance probe: %v", err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			seen[resp.Header.Get("X-Upstream-Node")] = true
		}
		if seen[prefix+"-a"] && seen[prefix+"-b"] {
			return
		}
	}
	t.Fatalf("load balancer did not reach both %s upstreams: %+v", prefix, seen)
}

func assertNginxRouteKeyMissFailsFast(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
) {
	t.Helper()
	started := time.Now()
	callCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	_, err := fixture.env.svc.ConnectSite(callCtx, app.AdminActor(), fixture.siteID)
	if err == nil {
		t.Fatal("ConnectSite unexpectedly succeeded on undeployed route key")
	}
	if callCtx.Err() != nil || time.Since(started) > 8*time.Second {
		t.Fatalf("undeployed route key did not fail fast: elapsed=%s err=%v", time.Since(started), err)
	}
}

func nginxBuiltinProfile(t *testing.T, profileID string) *traffic.TrafficProfile {
	t.Helper()
	for _, profile := range traffic.BuiltinTrafficProfiles() {
		if profile.ID == profileID {
			copyProfile := profile
			return &copyProfile
		}
	}
	t.Fatalf("builtin traffic profile %q not found", profileID)
	return nil
}

func nginxLoadPolicies() []nginxLoadPolicy {
	return []nginxLoadPolicy{
		{
			name:     "round_robin",
			nodePort: nginxPortLBNodeRoundRobin,
			phpPort:  nginxPortLBphpRoundRobin,
		},
		{
			name:     "least_conn",
			nodePort: nginxPortLBNodeLeastConn,
			phpPort:  nginxPortLBphpLeastConn,
		},
		{
			name:     "ip_hash",
			nodePort: nginxPortLBNodeIPHash,
			phpPort:  nginxPortLBphpIPHash,
			pinKind:  "ip",
		},
		{
			name:     "hash_consistent",
			nodePort: nginxPortLBNodeHash,
			phpPort:  nginxPortLBphpHash,
			pinKind:  "hash",
		},
	}
}

func runNginxOnlyGETScenarios(t *testing.T, ctx context.Context, suite *nginxProxySuite) {
	t.Helper()
	t.Run("POSTProbe", func(t *testing.T) {
		for _, port := range []int{nginxPortOnlyGETNodeWS, nginxPortOnlyGETNodeDuplex, nginxPortOnlyGETPHP} {
			assertNginxPOSTBlocked(t, ctx, suite.url(port)+"/__probe")
		}
	})
	t.Run("Node_GET_WebSocket", func(t *testing.T) {
		t.Run("BuiltinHeader", func(t *testing.T) {
			assertNginxPOSTBlocked(t, ctx, suite.url(nginxPortOnlyGETNodeWS)+"/business")
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-only-get-ws-header",
				runtime: "nodejs",
				profile: nginxBuiltinProfile(t, "nnep-get-header-v1"),
				port:    nginxPortOnlyGETNodeWS,
				deploy:  []string{"node-a"},
			})
			assertNginxConnected(t, ctx, fixture, "nodejs")
			assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportWebSocket)
			assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportWebSocket, 128*1024, 4)
		})
		t.Run("CustomQuery", func(t *testing.T) {
			profile := nginxGETQueryProfile("nginx-get-query-header", false)
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-only-get-ws-query",
				runtime: "nodejs",
				profile: &profile,
				port:    nginxPortOnlyGETNodeWS,
				deploy:  []string{"node-a"},
			})
			assertNginxConnected(t, ctx, fixture, "nodejs")
			assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportWebSocket)
			assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportWebSocket, 128*1024, 4)
		})
	})
	t.Run("Node_GET_HTTPDuplex", func(t *testing.T) {
		assertNginxPOSTBlocked(t, ctx, suite.url(nginxPortOnlyGETNodeDuplex)+"/business")
		fixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-only-get-duplex",
			runtime: "nodejs",
			profile: nginxBuiltinProfile(t, "nnep-get-header-v1"),
			port:    nginxPortOnlyGETNodeDuplex,
			deploy:  []string{"node-a"},
		})
		assertNginxConnected(t, ctx, fixture, "nodejs")
		assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportHTTPDuplex)
		assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 128*1024, 6)
	})
	t.Run("PHPFPM_GET", func(t *testing.T) {
		assertNginxPOSTBlocked(t, ctx, suite.url(nginxPortOnlyGETPHP)+"/__probe")
		fixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-only-get-php",
			runtime: "php",
			profile: nginxBuiltinProfile(t, "nnep-get-header-v1"),
			port:    nginxPortOnlyGETPHP,
			deploy:  []string{"php-a"},
		})
		assertNginxPHPFixture(t, ctx, fixture, 4)
	})
}

func runNginxLoadBalancerScenarios(t *testing.T, ctx context.Context, suite *nginxProxySuite) {
	t.Helper()
	for _, basePolicy := range nginxLoadPolicies() {
		policy := basePolicy
		t.Run(policy.name, func(t *testing.T) {
			if policy.pinKind == "ip" || policy.pinKind == "hash" {
				policy.nodeKeyA, policy.nodeKeyB = suite.discoverRouteKeys(t, ctx, policy.nodePort, policy.pinKind, "node")
				policy.phpKeyA, policy.phpKeyB = suite.discoverRouteKeys(t, ctx, policy.phpPort, policy.pinKind, "php")
			} else {
				assertNginxBothNodesReachable(t, ctx, suite, policy.nodePort, "node")
				assertNginxBothNodesReachable(t, ctx, suite, policy.phpPort, "php")
			}
			t.Run("Node_SingleNodeDeployed", func(t *testing.T) {
				runNginxNodeLoadSingle(t, ctx, suite, policy)
			})
			t.Run("Node_MultiNodeDeployed", func(t *testing.T) {
				runNginxNodeLoadMulti(t, ctx, suite, policy)
			})
			t.Run("PHP_SingleNodeDeployed", func(t *testing.T) {
				runNginxPHPLoadSingle(t, ctx, suite, policy)
			})
			t.Run("PHP_MultiNodeDeployed", func(t *testing.T) {
				runNginxPHPLoadMulti(t, ctx, suite, policy)
			})
		})
	}
}

func runNginxNodeLoadSingle(
	t *testing.T,
	ctx context.Context,
	suite *nginxProxySuite,
	policy nginxLoadPolicy,
) {
	t.Helper()
	key := nginxPolicyKey(policy, "nodejs", "a")
	headers, query := nginxRouteKeyFor(policy, "nodejs", key)
	fixture := suite.createSite(t, ctx, nginxSiteSpec{
		name:    "nginx-lb-node-" + policy.name + "-single",
		runtime: "nodejs",
		profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
		port:    policy.nodePort,
		headers: headers,
		query:   query,
		deploy:  []string{"node-a"},
	})
	assertNginxConnected(t, ctx, fixture, "nodejs")
	assertNginxNodeFullChain(t, ctx, fixture, 128*1024, 4)
	if policy.pinKind != "" {
		missHeaders, missQuery := nginxRouteKeyFor(policy, "nodejs", nginxPolicyKey(policy, "nodejs", "b"))
		missFixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-lb-node-" + policy.name + "-miss",
			runtime: "nodejs",
			profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
			port:    policy.nodePort,
			headers: missHeaders,
			query:   missQuery,
			deploy:  []string{"node-a"},
		})
		assertNginxRouteKeyMissFailsFast(t, ctx, missFixture)
	}
}

func runNginxNodeLoadMulti(
	t *testing.T,
	ctx context.Context,
	suite *nginxProxySuite,
	policy nginxLoadPolicy,
) {
	t.Helper()
	key := nginxPolicyKey(policy, "nodejs", "a")
	headers, query := nginxRouteKeyFor(policy, "nodejs", key)
	fixture := suite.createSite(t, ctx, nginxSiteSpec{
		name:    "nginx-lb-node-" + policy.name + "-multi",
		runtime: "nodejs",
		profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
		port:    policy.nodePort,
		headers: headers,
		query:   query,
		deploy:  []string{"node-a", "node-b"},
	})
	assertNginxConnected(t, ctx, fixture, "nodejs")
	if policy.pinKind == "" {
		assertNginxSnapshotHostnameSpread(t, ctx, fixture, 8)
	} else {
		suite.assertRouteProbe(t, ctx, policy.nodePort, policy.pinKind, policy.nodeKeyA, "node-a")
		hostA := collectNginxSnapshotHostname(t, ctx, fixture)
		updateNginxRouteKey(t, ctx, fixture, policy, "nodejs", nginxPolicyKey(policy, "nodejs", "b"))
		suite.assertRouteProbe(t, ctx, policy.nodePort, policy.pinKind, policy.nodeKeyB, "node-b")
		assertNginxReachableAndCollected(t, ctx, fixture, "nodejs")
		hostB := collectNginxSnapshotHostname(t, ctx, fixture)
		if hostA == hostB {
			t.Fatalf("pinned route keys reached the same upstream host %q", hostA)
		}
	}
	assertNginxRepeatedConnectivity(t, ctx, fixture, "nodejs", 8)
	assertNginxNodeFullChain(t, ctx, fixture, 256*1024, 6)
}

func runNginxPHPLoadSingle(
	t *testing.T,
	ctx context.Context,
	suite *nginxProxySuite,
	policy nginxLoadPolicy,
) {
	t.Helper()
	key := nginxPolicyKey(policy, "php", "a")
	headers, query := nginxRouteKeyFor(policy, "php", key)
	fixture := suite.createSite(t, ctx, nginxSiteSpec{
		name:    "nginx-lb-php-" + policy.name + "-single",
		runtime: "php",
		profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
		port:    policy.phpPort,
		headers: headers,
		query:   query,
		deploy:  []string{"php-a"},
	})
	assertNginxPHPFixture(t, ctx, fixture, 4)
	if policy.pinKind != "" {
		missHeaders, missQuery := nginxRouteKeyFor(policy, "php", nginxPolicyKey(policy, "php", "b"))
		missFixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-lb-php-" + policy.name + "-miss",
			runtime: "php",
			profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
			port:    policy.phpPort,
			headers: missHeaders,
			query:   missQuery,
			deploy:  []string{"php-a"},
		})
		assertNginxRouteKeyMissFailsFast(t, ctx, missFixture)
	}
}

func runNginxPHPLoadMulti(
	t *testing.T,
	ctx context.Context,
	suite *nginxProxySuite,
	policy nginxLoadPolicy,
) {
	t.Helper()
	key := nginxPolicyKey(policy, "php", "a")
	headers, query := nginxRouteKeyFor(policy, "php", key)
	fixture := suite.createSite(t, ctx, nginxSiteSpec{
		name:    "nginx-lb-php-" + policy.name + "-multi",
		runtime: "php",
		profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
		port:    policy.phpPort,
		headers: headers,
		query:   query,
		deploy:  []string{"php-a", "php-b"},
	})
	assertNginxConnected(t, ctx, fixture, "php")
	if policy.pinKind == "" {
		assertNginxSnapshotHostnameSpread(t, ctx, fixture, 8)
		assertNginxRepeatedConnectivity(t, ctx, fixture, "php", 8)
		assertNginxPHPStreamlessFallback(t, ctx, fixture)
		assertNginxPluginSuite(t, ctx, fixture, "php")
		return
	}
	suite.assertRouteProbe(t, ctx, policy.phpPort, policy.pinKind, policy.phpKeyA, "php-a")
	hostA := collectNginxSnapshotHostname(t, ctx, fixture)
	updateNginxRouteKey(t, ctx, fixture, policy, "php", nginxPolicyKey(policy, "php", "b"))
	suite.assertRouteProbe(t, ctx, policy.phpPort, policy.pinKind, policy.phpKeyB, "php-b")
	assertNginxReachableAndCollected(t, ctx, fixture, "php")
	hostB := collectNginxSnapshotHostname(t, ctx, fixture)
	if hostA == hostB {
		t.Fatalf("pinned PHP route keys reached the same upstream host %q", hostA)
	}
	assertNginxRepeatedConnectivity(t, ctx, fixture, "php", 6)
	assertNginxPHPStreamlessFallback(t, ctx, fixture)
	assertNginxPluginSuite(t, ctx, fixture, "php")
}

func runNginxConnectionCloseScenarios(t *testing.T, ctx context.Context, suite *nginxProxySuite) {
	t.Helper()
	t.Run("HTTP11_ConnectionClose", func(t *testing.T) {
		address := net.JoinHostPort(suite.host, suite.ports[nginxPortCloseHTTP11Node])
		assertNginxRawConnectionClose(t, ctx, address)
		fixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-close-http11-node",
			runtime: "nodejs",
			profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
			port:    nginxPortCloseHTTP11Node,
			deploy:  []string{"node-a"},
		})
		assertNginxConnected(t, ctx, fixture, "nodejs")
		assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportHTTPDuplex)
		assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 256*1024, 4)

		phpFixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-close-http11-php",
			runtime: "php",
			profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
			port:    nginxPortCloseHTTP11PHP,
			deploy:  []string{"php-a"},
		})
		assertNginxPHPFixture(t, ctx, phpFixture, 4)
	})
	t.Run("HTTP10_ConnectionClose", func(t *testing.T) {
		address := net.JoinHostPort(suite.host, suite.ports[nginxPortCloseHTTP10Node])
		assertNginxRawConnectionClose(t, ctx, address)
		fixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-close-http10-node",
			runtime: "nodejs",
			profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
			port:    nginxPortCloseHTTP10Node,
			deploy:  []string{"node-a"},
		})
		assertNginxConnected(t, ctx, fixture, "nodejs")
		assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportHTTPDuplex)
		assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 256*1024, 4)

		phpFixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-close-http10-php",
			runtime: "php",
			profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
			port:    nginxPortCloseHTTP10PHP,
			deploy:  []string{"php-a"},
		})
		assertNginxPHPFixture(t, ctx, phpFixture, 4)
	})
}

func runNginxHeaderStripScenarios(t *testing.T, ctx context.Context, suite *nginxProxySuite) {
	t.Helper()
	t.Run("CustomHeaderResponseCarrierRejected", func(t *testing.T) {
		assertNginxStrippedProbe(t, ctx, suite.url(nginxPortStripStandardNode)+"/__probe")
		fixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-strip-header-reject",
			runtime: "nodejs",
			profile: nginxBuiltinProfile(t, "nnep-get-header-v1"),
			port:    nginxPortStripStandardNode,
			deploy:  []string{"node-a"},
		})
		assertNginxProtocolRejected(t, ctx, fixture, 12*time.Second)
	})
	t.Run("BodyResponseProfiles_WS_And_Duplex", func(t *testing.T) {
		for _, profileID := range []string{"nnep-http-raw-v1", "nnep-json-api-v1"} {
			t.Run(profileID, func(t *testing.T) {
				assertNginxStrippedProbe(t, ctx, suite.url(nginxPortStripStandardNode)+"/__probe")
				wsFixture := suite.createSite(t, ctx, nginxSiteSpec{
					name:    "nginx-strip-ws-" + profileID,
					runtime: "nodejs",
					profile: nginxBuiltinProfile(t, profileID),
					port:    nginxPortStripStandardNode,
					deploy:  []string{"node-a"},
				})
				assertNginxConnected(t, ctx, wsFixture, "nodejs")
				assertNginxTransportUpgrade(t, ctx, wsFixture, "auto", handshake.TransportWebSocket)
				assertNginxStreamWithPlugins(t, ctx, wsFixture, handshake.TransportWebSocket, 128*1024, 4)

				assertNginxStrippedProbe(t, ctx, suite.url(nginxPortStripStrictNode)+"/__probe")
				duplexFixture := suite.createSite(t, ctx, nginxSiteSpec{
					name:    "nginx-strip-duplex-" + profileID,
					runtime: "nodejs",
					profile: nginxBuiltinProfile(t, profileID),
					port:    nginxPortStripStrictNode,
					deploy:  []string{"node-a"},
				})
				assertNginxConnected(t, ctx, duplexFixture, "nodejs")
				assertNginxTransportUpgrade(t, ctx, duplexFixture, "auto", handshake.TransportHTTPDuplex)
				assertNginxStreamWithPlugins(t, ctx, duplexFixture, handshake.TransportHTTPDuplex, 128*1024, 4)
			})
		}
	})
	t.Run("GET_SetCookieResponseCarrier", func(t *testing.T) {
		assertNginxStrippedProbe(t, ctx, suite.url(nginxPortStripGETNode)+"/__probe")
		profile := nginxGETQueryProfile("nginx-get-cookie-response", true)
		fixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-strip-get-cookie",
			runtime: "nodejs",
			profile: &profile,
			port:    nginxPortStripGETNode,
			deploy:  []string{"node-a"},
		})
		assertNginxPOSTBlocked(t, ctx, suite.url(nginxPortStripGETNode)+"/business")
		assertNginxConnected(t, ctx, fixture, "nodejs")
		assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportWebSocket)
		assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportWebSocket, 128*1024, 4)
	})
	t.Run("PHPFPM_BodyResponse", func(t *testing.T) {
		assertNginxStrippedProbe(t, ctx, suite.url(nginxPortStripStrictPHP)+"/__probe")
		fixture := suite.createSite(t, ctx, nginxSiteSpec{
			name:    "nginx-strip-php",
			runtime: "php",
			profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
			port:    nginxPortStripStrictPHP,
			deploy:  []string{"php-a"},
		})
		assertNginxPHPFixture(t, ctx, fixture, 4)
	})
}

func assertNginxNodeFullChain(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	payloadSize int,
	repeatedUnaryChecks int,
) {
	t.Helper()
	assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportWebSocket)
	assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportWebSocket, payloadSize, repeatedUnaryChecks)
	down, err := fixture.env.svc.DowngradeSiteTransport(ctx, app.AdminActor(), fixture.siteID)
	if err != nil {
		t.Fatalf("DowngradeSiteTransport: %v", err)
	}
	if down.ActiveTransport != string(handshake.TransportUnaryHTTP) {
		t.Fatalf("transport after downgrade = %q, want %q", down.ActiveTransport, handshake.TransportUnaryHTTP)
	}
	assertNginxTransportUpgrade(t, ctx, fixture, string(handshake.TransportHTTPDuplex), handshake.TransportHTTPDuplex)
	assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, payloadSize, repeatedUnaryChecks)
}

func assertNginxRepeatedConnectivity(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	runtime string,
	count int,
) {
	t.Helper()
	wantPrefix := "nodejs v22."
	if runtime == "php" {
		wantPrefix = "php 8.4."
	}
	for index := range count {
		reported, err := fixture.env.svc.CheckConnection(ctx, app.AdminActor(), fixture.siteID)
		if err != nil || !strings.HasPrefix(reported, wantPrefix) {
			t.Fatalf("repeated CheckConnection %d runtime=%q err=%v", index, reported, err)
		}
		response, pluginErr := fixture.env.svc.ExecBuiltinPlugin(
			ctx,
			app.AdminActor(),
			fixture.siteID,
			assets.PluginIDFsManager,
			map[string]string{
				"action":        "list",
				"path":          "/tmp",
				"page_size":     "8",
				"allowed_roots": "/tmp",
			},
			15000,
		)
		if pluginErr != nil || response.Result["ok"] != "1" {
			t.Fatalf("repeated plugin execution %d resp=%+v err=%v", index, response, pluginErr)
		}
	}
}

func collectNginxSnapshotHostname(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
) string {
	t.Helper()
	runKey := fmt.Sprintf("nginx-host-%d", time.Now().UnixNano())
	snapshot, _, err := fixture.env.svc.CollectSnapshot(ctx, app.AdminActor(), fixture.siteID, runKey)
	if err != nil {
		t.Fatalf("CollectSnapshot for hostname: %v", err)
	}
	parsed := decodeNginxSnapshot(t, snapshot.BodyJSON)
	if strings.TrimSpace(parsed.Host.Hostname) == "" {
		t.Fatalf("diagnostic snapshot hostname is empty")
	}
	return parsed.Host.Hostname
}

func assertNginxSnapshotHostnameSpread(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	count int,
) {
	t.Helper()
	for range 2 {
		if _, err := fixture.env.svc.ExecBuiltinPlugin(
			ctx,
			app.AdminActor(),
			fixture.siteID,
			assets.PluginIDDiagSysInfo,
			map[string]string{"scope": "full"},
			15000,
		); err != nil {
			t.Fatalf("prime diag.sys_info for multi-node load balancing: %v", err)
		}
	}
	seen := make(map[string]bool)
	for range count {
		seen[collectNginxSnapshotHostname(t, ctx, fixture)] = true
	}
	if len(seen) < 2 {
		t.Fatalf("load balancer reached only one upstream hostname: %+v", seen)
	}
}

func updateNginxRouteKey(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	policy nginxLoadPolicy,
	runtime string,
	key string,
) {
	t.Helper()
	headers, query := nginxRouteKeyFor(policy, runtime, key)
	if headers == nil {
		headers = map[string]string{}
	}
	if query == nil {
		query = map[string]string{}
	}
	input := app.UpdateSiteInput{
		CustomHeaders:     &headers,
		CustomQueryParams: &query,
	}
	if _, err := fixture.env.svc.UpdateSite(ctx, fixture.siteID, input); err != nil {
		t.Fatalf("UpdateSite route key %q: %v", key, err)
	}
}

func assertNginxReachableAndCollected(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	runtime string,
) {
	t.Helper()
	wantPrefix := "nodejs v22."
	if runtime == "php" {
		wantPrefix = "php 8.4."
	}
	reported, err := fixture.env.svc.CheckConnection(ctx, app.AdminActor(), fixture.siteID)
	if err != nil || !strings.HasPrefix(reported, wantPrefix) {
		t.Fatalf("CheckConnection after route change runtime=%q err=%v", reported, err)
	}
	assertNginxCollectDiagnostics(t, ctx, fixture, runtime)
}

func assertNginxProtocolRejected(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	timeout time.Duration,
) {
	t.Helper()
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	started := time.Now()
	_, err := fixture.env.svc.ConnectSite(callCtx, app.AdminActor(), fixture.siteID)
	if err == nil {
		t.Fatal("ConnectSite unexpectedly succeeded when response carrier header was stripped")
	}
	if callCtx.Err() != nil {
		t.Fatalf("ConnectSite waited until timeout instead of returning protocol error: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 8*time.Second {
		t.Fatalf("ConnectSite protocol rejection took %s", elapsed)
	}
	var transportErr *carrier.TransportError
	if !errors.As(err, &transportErr) {
		t.Fatalf("ConnectSite error = %T %+v, want protocol_error", err, err)
	}
	if transportErr.Code != carrier.ErrCodeProtocolError && transportErr.Code != carrier.TransportErrUnauthenticated {
		t.Fatalf("ConnectSite code = %q, want protocol_error or unauthenticated_response", transportErr.Code)
	}
	var underlying *carrier.TransportError
	if transportErr.Err != nil && errors.As(transportErr.Err, &underlying) && underlying.Code != carrier.ErrCodeProtocolError {
		t.Fatalf("ConnectSite underlying code = %q, want protocol_error", underlying.Code)
	}
}

func runNginxCascadedLoadBalancerScenarios(t *testing.T, ctx context.Context, suite *nginxProxySuite) {
	t.Helper()
	t.Run("DefaultProxyPass_BothTiers", func(t *testing.T) {
		assertNginxCascadedTopologyReachable(t, ctx, suite, nginxPortCascadeDefaultNode, "node")
		assertNginxRawWebSocketUpgradeBlocked(t, ctx, net.JoinHostPort(suite.host, suite.ports[nginxPortCascadeDefaultNode]))

		t.Run("Node_SingleNodeDeployed_ExplicitWSRejectedThenHTTPDuplex", func(t *testing.T) {
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-cascade-default-single",
				runtime: "nodejs",
				profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
				port:    nginxPortCascadeDefaultNode,
				deploy:  []string{"node-a"},
			})
			assertNginxConnected(t, ctx, fixture, "nodejs")
			assertNginxWebSocketUpgradeRejected(t, ctx, fixture, true)
			assertNginxTransportUpgrade(t, ctx, fixture, string(handshake.TransportHTTPDuplex), handshake.TransportHTTPDuplex)
			assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 1536*1024, 4)
		})

		t.Run("Node_MultiNodeDeployed_AutoFallbackToHTTPDuplex", func(t *testing.T) {
			for _, profileID := range []string{"nnep-http-raw-v1", "nnep-json-api-v1"} {
				t.Run(profileID, func(t *testing.T) {
					fixture := suite.createSite(t, ctx, nginxSiteSpec{
						name:    "nginx-cascade-default-multi-" + profileID,
						runtime: "nodejs",
						profile: nginxBuiltinProfile(t, profileID),
						port:    nginxPortCascadeDefaultNode,
						deploy:  []string{"node-a", "node-b"},
					})
					assertNginxConnected(t, ctx, fixture, "nodejs")
					assertNginxSnapshotHostnameSpread(t, ctx, fixture, 8)
					assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportHTTPDuplex)
					assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 256*1024, 4)

					down, err := fixture.env.svc.DowngradeSiteTransport(ctx, app.AdminActor(), fixture.siteID)
					if err != nil {
						t.Fatalf("DowngradeSiteTransport: %v", err)
					}
					if down.ActiveTransport != string(handshake.TransportUnaryHTTP) {
						t.Fatalf("transport after downgrade = %q, want %q", down.ActiveTransport, handshake.TransportUnaryHTTP)
					}
					assertNginxWebSocketUpgradeRejected(t, ctx, fixture, false)
				})
			}
		})
	})

	t.Run("OuterWS_InnerKeepaliveNoWS", func(t *testing.T) {
		assertNginxCascadedTopologyReachable(t, ctx, suite, nginxPortCascadeOuterWSInnerKeepalive, "node")
		assertNginxRawWebSocketUpgradeBlocked(t, ctx, net.JoinHostPort(suite.host, suite.ports[nginxPortCascadeOuterWSInnerKeepalive]))

		t.Run("Node_MultiNodeDeployed_ExplicitWSRejectedThenHTTPDuplex", func(t *testing.T) {
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-cascade-keepalive-multi",
				runtime: "nodejs",
				profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
				port:    nginxPortCascadeOuterWSInnerKeepalive,
				deploy:  []string{"node-a", "node-b"},
			})
			assertNginxConnected(t, ctx, fixture, "nodejs")
			assertNginxSnapshotHostnameSpread(t, ctx, fixture, 8)
			assertNginxWebSocketUpgradeRejected(t, ctx, fixture, true)
			assertNginxTransportUpgrade(t, ctx, fixture, string(handshake.TransportHTTPDuplex), handshake.TransportHTTPDuplex)
			assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 256*1024, 4)
		})

		t.Run("Node_SingleNodeDeployed_AutoFallbackToHTTPDuplex", func(t *testing.T) {
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-cascade-keepalive-auto",
				runtime: "nodejs",
				profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
				port:    nginxPortCascadeOuterWSInnerKeepalive,
				deploy:  []string{"node-a"},
			})
			assertNginxConnected(t, ctx, fixture, "nodejs")
			assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportHTTPDuplex)
			assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 128*1024, 4)
		})
	})

	t.Run("OuterDefaultNoWS_InnerWS", func(t *testing.T) {
		assertNginxCascadedTopologyReachable(t, ctx, suite, nginxPortCascadeOuterDefaultInnerWS, "node")
		assertNginxRawWebSocketUpgradeBlocked(t, ctx, net.JoinHostPort(suite.host, suite.ports[nginxPortCascadeOuterDefaultInnerWS]))

		t.Run("Node_SingleNodeDeployed_ExplicitWSRejectedThenHTTPDuplex", func(t *testing.T) {
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-cascade-outer-default-ws-rejected",
				runtime: "nodejs",
				profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
				port:    nginxPortCascadeOuterDefaultInnerWS,
				deploy:  []string{"node-a"},
			})
			assertNginxConnected(t, ctx, fixture, "nodejs")
			assertNginxWebSocketUpgradeRejected(t, ctx, fixture, true)
			assertNginxTransportUpgrade(t, ctx, fixture, string(handshake.TransportHTTPDuplex), handshake.TransportHTTPDuplex)
			assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 128*1024, 4)
		})

		t.Run("Node_SingleNodeDeployed_AutoFallbackToHTTPDuplex", func(t *testing.T) {
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-cascade-outer-default-auto",
				runtime: "nodejs",
				profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
				port:    nginxPortCascadeOuterDefaultInnerWS,
				deploy:  []string{"node-a"},
			})
			assertNginxConnected(t, ctx, fixture, "nodejs")
			assertNginxTransportUpgrade(t, ctx, fixture, "auto", handshake.TransportHTTPDuplex)
			assertNginxStreamWithPlugins(t, ctx, fixture, handshake.TransportHTTPDuplex, 128*1024, 4)
		})
	})

	t.Run("PHPFPM_DefaultCascaded", func(t *testing.T) {
		assertNginxCascadedTopologyReachable(t, ctx, suite, nginxPortCascadeDefaultPHP, "php")

		t.Run("SingleNodeDeployed", func(t *testing.T) {
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-cascade-php-single",
				runtime: "php",
				profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
				port:    nginxPortCascadeDefaultPHP,
				deploy:  []string{"php-a"},
			})
			assertNginxPHPFixture(t, ctx, fixture, 4)
		})

		t.Run("MultiNodeDeployed", func(t *testing.T) {
			fixture := suite.createSite(t, ctx, nginxSiteSpec{
				name:    "nginx-cascade-php-multi",
				runtime: "php",
				profile: nginxBuiltinProfile(t, "nnep-http-raw-v1"),
				port:    nginxPortCascadeDefaultPHP,
				deploy:  []string{"php-a", "php-b"},
			})
			assertNginxConnected(t, ctx, fixture, "php")
			assertNginxSnapshotHostnameSpread(t, ctx, fixture, 8)
			assertNginxRepeatedConnectivity(t, ctx, fixture, "php", 6)
			assertNginxPHPStreamlessFallback(t, ctx, fixture)
			assertNginxPluginSuite(t, ctx, fixture, "php")
		})
	})
}

func assertNginxCascadedTopologyReachable(
	t *testing.T,
	ctx context.Context,
	s *nginxProxySuite,
	port int,
	backendPrefix string,
) {
	t.Helper()
	seenL2 := make(map[string]bool)
	seenBackend := make(map[string]bool)
	client := &http.Client{Timeout: 10 * time.Second}
	for range 48 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url(port)+"/__probe", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("cascaded topology probe on port %d: %v", port, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("cascaded topology probe on port %d status=%d, want %d", port, resp.StatusCode, http.StatusOK)
		}
		if l2 := resp.Header.Get("X-Cascade-L2"); l2 != "" {
			seenL2[l2] = true
		}
		if backend := resp.Header.Get("X-Upstream-Node"); backend != "" {
			seenBackend[backend] = true
		}
		if seenL2["nginx-l2-a"] && seenL2["nginx-l2-b"] && seenBackend[backendPrefix+"-a"] && seenBackend[backendPrefix+"-b"] {
			return
		}
	}
	t.Fatalf("cascaded topology on port %d incomplete: l2=%+v backend=%+v", port, seenL2, seenBackend)
}

func assertNginxRawWebSocketUpgradeBlocked(t *testing.T, ctx context.Context, address string) {
	t.Helper()
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		t.Fatalf("dial raw websocket probe %s: %v", address, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	rawReq := "GET /business HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n"
	if _, err := io.WriteString(conn, rawReq); err != nil {
		t.Fatalf("write raw websocket probe: %v", err)
	}
	headers, err := readNginxRawHeaders(conn)
	if err != nil {
		t.Fatalf("read raw websocket probe: %v", err)
	}
	upper := strings.ToUpper(headers)
	lower := strings.ToLower(headers)
	if !strings.HasPrefix(upper, "HTTP/1.1 200") ||
		strings.Contains(lower, "\r\nupgrade: websocket\r\n") ||
		strings.Contains(lower, "\r\nsec-websocket-accept:") {
		t.Fatalf("expected cascaded proxy to block websocket upgrade with HTTP 200, got:\n%s", headers)
	}
}

func assertNginxWebSocketUpgradeRejected(
	t *testing.T,
	ctx context.Context,
	fixture *nginxSiteFixture,
	expectFreshDial bool,
) {
	t.Helper()
	_, err := fixture.env.svc.UpgradeSiteTransport(ctx, app.AdminActor(), fixture.siteID, string(handshake.TransportWebSocket))
	if err == nil {
		t.Fatal("UpgradeSiteTransport(websocket) unexpectedly succeeded through default cascaded Nginx")
	}
	var sessionErr *session.SessionError
	if !errors.As(err, &sessionErr) || sessionErr.Code != session.ErrCodeStreamUnsupported {
		t.Fatalf("UpgradeSiteTransport(websocket) error = %v, want stream_unsupported", err)
	}
	if expectFreshDial {
		var transportErr *carrier.TransportError
		if !errors.As(err, &transportErr) || transportErr.Code != carrier.ErrCodeUpgradeRejected {
			t.Fatalf("UpgradeSiteTransport(websocket) underlying error = %v, want upgrade_rejected", err)
		}
	}
	if active := fixture.env.svc.ActiveTransportForSite(fixture.siteID); active != string(handshake.TransportUnaryHTTP) {
		t.Fatalf("active transport after rejected websocket upgrade = %q, want %q", active, handshake.TransportUnaryHTTP)
	}
	heartbeat, checkErr := fixture.env.svc.CheckConnection(ctx, app.AdminActor(), fixture.siteID)
	if checkErr != nil || !strings.HasPrefix(heartbeat, "nodejs v22.") {
		t.Fatalf("CheckConnection after rejected websocket upgrade runtime=%q err=%v", heartbeat, checkErr)
	}
}
