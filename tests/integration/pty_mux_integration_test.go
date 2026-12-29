package integration_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/session"
	"noone/internal/store"
)

type localProcessHost struct {
	baseURL string
	logs    *requestDelegateHostLogs
	stop    func()
}

var (
	javaDuplexHostOnce sync.Once
	javaDuplexHostDir  string
	javaDuplexHostErr  error

	dotNetWebFormsHostOnce sync.Once
	dotNetWebFormsHostDLL  string
	dotNetWebFormsHostErr  error
)

func cachedJavaHTTPDuplexHostDir(javacBin, root string) (string, error) {
	javaDuplexHostOnce.Do(func() {
		connBytes, err := os.ReadFile(filepath.Join(root, "internal", "assets", "dist", "NoOneConnector_j8.class"))
		if err != nil {
			javaDuplexHostErr = fmt.Errorf("read NoOneConnector_j8.class: %w", err)
			return
		}
		workDir, err := os.MkdirTemp("", "noone-java-duplex-host-*")
		if err != nil {
			javaDuplexHostErr = fmt.Errorf("create temp dir for JavaHTTPDuplexHost: %w", err)
			return
		}
		if err := os.WriteFile(filepath.Join(workDir, "NoOneConnector_j8.class"), connBytes, 0o600); err != nil {
			javaDuplexHostErr = err
			return
		}
		const hostJava = `import com.sun.net.httpserver.Headers;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpHandler;
import com.sun.net.httpserver.HttpServer;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.Executors;

public final class JavaHTTPDuplexHost {
    private static final class Hook {
        @Override
        public boolean equals(Object obj) {
            if (!(obj instanceof Object[])) return super.equals(obj);
            Object[] cmd = (Object[]) obj;
            if (cmd.length == 0 || !(cmd[0] instanceof String)) return false;
            String action = (String) cmd[0];
            return "install_bridge".equals(action) || "uninstall_bridge".equals(action);
        }
    }

    private static final class DuplexWriter {
        final Object lock = new Object();
        final List<byte[]> pending = new ArrayList<byte[]>();
        OutputStream out;
        boolean ready;
        boolean closed;

        void attach(OutputStream os) throws IOException {
            synchronized (lock) {
                out = os;
                ready = true;
                for (int i = 0; i < pending.size(); i++) {
                    out.write(pending.get(i));
                }
                pending.clear();
                out.flush();
            }
        }

        void awaitClose() throws InterruptedException {
            synchronized (lock) {
                while (!closed) {
                    lock.wait(500L);
                }
            }
        }

        void close() {
            synchronized (lock) {
                closed = true;
                lock.notifyAll();
            }
        }

        @Override
        public boolean equals(Object obj) {
            if (!(obj instanceof Object[])) return super.equals(obj);
            Object[] cmd = (Object[]) obj;
            if (cmd.length == 0 || !(cmd[0] instanceof String)) return false;
            String action = (String) cmd[0];
            if ("mux_write".equals(action) && cmd.length >= 2 && cmd[1] instanceof byte[]) {
                byte[] frame = (byte[]) cmd[1];
                boolean flushNow = cmd.length < 4 || !Boolean.FALSE.equals(cmd[3]);
                synchronized (lock) {
                    if (closed) return false;
                    if (!ready) {
                        pending.add(frame);
                        return true;
                    }
                    try {
                        out.write(frame);
                        if (flushNow) out.flush();
                        return true;
                    } catch (IOException e) {
                        closed = true;
                        lock.notifyAll();
                        return false;
                    }
                }
            }
            if ("mux_flush".equals(action)) {
                synchronized (lock) {
                    if (closed) return false;
                    if (!ready) return true;
                    try {
                        out.flush();
                        return true;
                    } catch (IOException e) {
                        closed = true;
                        lock.notifyAll();
                        return false;
                    }
                }
            }
            if ("mux_eof".equals(action)) {
                close();
                return true;
            }
            return false;
        }
    }

    private static byte[] hexDecode(String s) {
        byte[] out = new byte[s.length() / 2];
        for (int i = 0; i < out.length; i++) {
            out[i] = (byte) Integer.parseInt(s.substring(i * 2, i * 2 + 2), 16);
        }
        return out;
    }

    private static byte[] readAll(InputStream in) throws IOException {
        ByteArrayOutputStream baos = new ByteArrayOutputStream();
        byte[] buf = new byte[8192];
        int n;
        while ((n = in.read(buf)) > 0) baos.write(buf, 0, n);
        return baos.toByteArray();
    }

    public static void main(String[] args) throws Exception {
        byte[] psk = hexDecode(System.getenv("NOONE_PSK_HEX"));
        byte[] baseId = hexDecode(System.getenv("NOONE_SITE_BASE_ID_HEX"));
        // runtimeFlags=2 advertises host_track="java_servlet" and chunked_streaming=true (http_duplex).
        final Object connector = Class.forName("NoOneConnector_j8")
                .getConstructor(byte[].class, byte[].class, int.class, Object.class)
                .newInstance(psk, baseId, Integer.valueOf(2), new Hook());

        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 64);
        server.setExecutor(Executors.newCachedThreadPool());
        server.createContext("/", new HttpHandler() {
            @Override
            public void handle(HttpExchange exchange) throws IOException {
                try {
                    byte[] body = readAll(exchange.getRequestBody());
                    int now = (int) (System.currentTimeMillis() / 1000L);

                    if (connector.equals(new Object[]{"_is_duplex_up", body})) {
                        boolean ok = connector.equals(new Object[]{"mux_duplex_up", body, Integer.valueOf(now)});
                        exchange.sendResponseHeaders(ok ? 204 : 403, -1);
                        return;
                    }

                    if (body.length >= 64 && (body[2] & 15) == 0 && (body[3] & 0x40) != 0) {
                        Object[] sidHolder = new Object[1];
                        Object[] rawOut = new Object[2];
                        DuplexWriter writer = new DuplexWriter();
                        if (!connector.equals(new Object[]{"mux_open_duplex", body, Integer.valueOf(now), sidHolder, writer, rawOut})
                                || !(sidHolder[0] instanceof String)) {
                            exchange.sendResponseHeaders(403, -1);
                            return;
                        }
                        String sid = (String) sidHolder[0];
                        Headers hdrs = exchange.getResponseHeaders();
                        hdrs.set("Content-Type", "application/octet-stream");
                        hdrs.set("Cache-Control", "no-store, no-transform");
                        hdrs.set("X-Accel-Buffering", "no");
                        exchange.sendResponseHeaders(200, 0);
                        try {
                            writer.attach(exchange.getResponseBody());
                            writer.awaitClose();
                        } catch (InterruptedException ignored) {
                            Thread.currentThread().interrupt();
                        } finally {
                            writer.close();
                            connector.equals(new Object[]{"mux_close", sid});
                        }
                        return;
                    }

                    byte[][] holder = new byte[1][];
                    if (connector.equals(new Object[]{"frame", body, holder, Integer.valueOf(now)}) && holder[0] != null) {
                        exchange.getResponseHeaders().set("Content-Type", "application/octet-stream");
                        exchange.sendResponseHeaders(200, holder[0].length);
                        OutputStream os = exchange.getResponseBody();
                        os.write(holder[0]);
                        os.flush();
                        return;
                    }
                    exchange.sendResponseHeaders(403, -1);
                } finally {
                    try { exchange.close(); } catch (Throwable ignored) {}
                }
            }
        });
        server.start();
        System.out.println("READY:http://127.0.0.1:" + server.getAddress().getPort());
        System.out.flush();
        Object keepAlive = new Object();
        synchronized (keepAlive) {
            keepAlive.wait();
        }
    }
}
`
		srcPath := filepath.Join(workDir, "JavaHTTPDuplexHost.java")
		if err := os.WriteFile(srcPath, []byte(hostJava), 0o600); err != nil {
			javaDuplexHostErr = err
			return
		}
		cmd := exec.Command(javacBin, "-cp", workDir, "-d", workDir, srcPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			javaDuplexHostErr = fmt.Errorf("javac JavaHTTPDuplexHost failed: %w\n%s", err, string(out))
			return
		}
		javaDuplexHostDir = workDir
	})
	return javaDuplexHostDir, javaDuplexHostErr
}

func startLocalJavaHTTPDuplexHost(t *testing.T, psk []byte) *localProcessHost {
	t.Helper()
	javaBin, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java runtime not installed")
	}
	javacBin, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac compiler not installed")
	}
	classDir, err := cachedJavaHTTPDuplexHostDir(javacBin, repoRoot(t))
	if err != nil {
		t.Fatalf("%v", err)
	}
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}

	rCtx, rCancel := context.WithCancel(context.Background()) //nolint:usetesting // subprocess lifecycle is managed by t.Cleanup; t.Context() cancels before t.Cleanup
	cmd := exec.CommandContext(rCtx, javaBin, "-cp", classDir, "JavaHTTPDuplexHost")
	cmd.Dir = canonicalTempDir(t)
	cmd.Env = append(os.Environ(),
		"NOONE_PSK_HEX="+hex.EncodeToString(psk),
		"NOONE_SITE_BASE_ID_HEX="+hex.EncodeToString(siteBaseID[:]),
	)
	return startReadyHostProcess(t, cmd, rCancel, "JavaHTTPDuplexHost")
}

func cachedDotNetWebFormsHostDLL(dotnetBin, root string) (string, error) {
	dotNetWebFormsHostOnce.Do(func() {
		connBytes, err := os.ReadFile(filepath.Join(root, "internal", "assets", "dist", "NoOneConnector.dll"))
		if err != nil {
			dotNetWebFormsHostErr = fmt.Errorf("read NoOneConnector.dll: %w", err)
			return
		}
		workDir, err := os.MkdirTemp("", "noone-dotnet-webforms-host-*")
		if err != nil {
			dotNetWebFormsHostErr = err
			return
		}
		const csproj = `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AssemblyName>DotNetWebFormsHost</AssemblyName>
    <Nullable>disable</Nullable>
    <ImplicitUsings>disable</ImplicitUsings>
  </PropertyGroup>
</Project>`
		const programCS = `using System;
using System.IO;
using System.Linq;
using System.Reflection;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;

namespace DotNetWebFormsHostApp
{
    public static class Program
    {
        public static async Task Main(string[] args)
        {
            byte[] psk = Convert.FromHexString(Environment.GetEnvironmentVariable("NOONE_PSK_HEX") ?? "");
            byte[] baseId = Convert.FromHexString(Environment.GetEnvironmentVariable("NOONE_SITE_BASE_ID_HEX") ?? "");
            Assembly connAsm = Assembly.Load(File.ReadAllBytes(Path.Combine(AppContext.BaseDirectory, "NoOneConnector.dll")));
            Type connType = connAsm.GetType("NoOneConnector", true);
            // runtimeFlags=8 (CapabilityWebForms) advertises unary-only host_track="dotnet_webforms".
            object connector = Activator.CreateInstance(connType, new object[] { psk, baseId, 8, null });

            var builder = WebApplication.CreateBuilder(args);
            builder.Logging.ClearProviders();
            builder.WebHost.UseUrls("http://127.0.0.1:0");
            var app = builder.Build();

            app.MapFallback(async context =>
            {
                using var ms = new MemoryStream();
                await context.Request.Body.CopyToAsync(ms, context.RequestAborted);
                byte[] wire = ms.ToArray();
                byte[][] holder = new byte[1][];
                int now = (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds();
                if (wire.Length >= 64 && connector.Equals(new object[] { "frame", wire, holder, now }) && holder[0] != null)
                {
                    context.Response.StatusCode = 200;
                    context.Response.ContentType = "application/octet-stream";
                    context.Response.ContentLength = holder[0].Length;
                    await context.Response.Body.WriteAsync(holder[0], 0, holder[0].Length, context.RequestAborted);
                    return;
                }
                context.Response.StatusCode = 403;
            });

            await app.StartAsync();
            var address = app.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.First();
            Console.WriteLine("READY:" + address);
            Console.Out.Flush();
            await app.WaitForShutdownAsync();
        }
    }
}`
		srcDir := filepath.Join(workDir, "src")
		outDir := filepath.Join(workDir, "out")
		if err := os.MkdirAll(srcDir, 0o700); err != nil {
			dotNetWebFormsHostErr = err
			return
		}
		for name, content := range map[string]string{
			"DotNetWebFormsHost.csproj": csproj,
			"Program.cs":                programCS,
		} {
			if err := os.WriteFile(filepath.Join(srcDir, name), []byte(content), 0o600); err != nil {
				dotNetWebFormsHostErr = err
				return
			}
		}
		bCtx, bCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer bCancel()
		cmd := exec.CommandContext(bCtx, dotnetBin, "build", filepath.Join(srcDir, "DotNetWebFormsHost.csproj"), "-c", "Release", "-o", outDir, "--nologo", "-v", "quiet")
		cmd.Env = append(os.Environ(), "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			dotNetWebFormsHostErr = fmt.Errorf("dotnet build DotNetWebFormsHost failed: %w\n%s", err, string(out))
			return
		}
		if err := os.WriteFile(filepath.Join(outDir, "NoOneConnector.dll"), connBytes, 0o600); err != nil {
			dotNetWebFormsHostErr = err
			return
		}
		dotNetWebFormsHostDLL = filepath.Join(outDir, "DotNetWebFormsHost.dll")
	})
	return dotNetWebFormsHostDLL, dotNetWebFormsHostErr
}

func startLocalDotNetWebFormsHost(t *testing.T, psk []byte) *localProcessHost {
	t.Helper()
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet SDK not installed")
	}
	hostDLL, err := cachedDotNetWebFormsHostDLL(dotnetBin, repoRoot(t))
	if err != nil {
		t.Fatalf("%v", err)
	}
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}

	rCtx, rCancel := context.WithCancel(context.Background()) //nolint:usetesting // subprocess lifecycle is managed by t.Cleanup; t.Context() cancels before t.Cleanup
	cmd := exec.CommandContext(rCtx, dotnetBin, hostDLL)
	cmd.Dir = canonicalTempDir(t)
	cmd.Env = append(os.Environ(),
		"NOONE_PSK_HEX="+hex.EncodeToString(psk),
		"NOONE_SITE_BASE_ID_HEX="+hex.EncodeToString(siteBaseID[:]),
	)
	return startReadyHostProcess(t, cmd, rCancel, "DotNetWebFormsHost")
}

func startLocalNodePTYHost(t *testing.T, psk []byte) *localProcessHost {
	t.Helper()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node runtime not installed")
	}
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	connectorPath := filepath.Join(repoRoot(t), "connectors", "node", "NoOneConnector.js")
	workDir := canonicalTempDir(t)
	scriptPath := filepath.Join(workDir, "node_pty_host.js")
	const hostJS = `'use strict';
const http = require('http');
const crypto = require('crypto');
const { NoOneConnector } = require(process.env.NOONE_CONNECTOR_JS);

const psk = Buffer.from(process.env.NOONE_PSK_HEX, 'hex');
const baseId = Buffer.from(process.env.NOONE_SITE_BASE_ID_HEX, 'hex');
const connector = new NoOneConnector(psk, baseId, crypto.randomBytes(4), {
  websocketUpgrade: true,
  chunkedStreaming: true,
});

const rawFormat = { carrier: 'raw_body', encoding: 'raw', headers: {}, status: 200 };

const server = http.createServer((req, res) => {
  const chunks = [];
  req.on('data', (c) => chunks.push(c));
  req.on('end', async () => {
    try {
      const body = Buffer.concat(chunks);
      const m0 = connector.keys.magic[0];
      const m1 = connector.keys.magic[1];
      const isDuplexUp = body.length >= 24 && body[0] === m0 && body[1] === m1 && body[2] === 0x3f && body[3] === 0x40;
      const isDuplexOpen = body.length >= 64 && body[0] === m0 && body[1] === m1 && (body[2] & 15) === 0 && (body[3] & 0x40) !== 0;
      if ((isDuplexUp || isDuplexOpen) && connector.streamEngine && typeof connector.streamEngine.handleDuplexFrame === 'function') {
        if (connector.streamEngine.handleDuplexFrame(body, req, res, rawFormat) === true) return;
      }
      const resp = await connector.handleInboundFrameAsync(body, Math.floor(Date.now() / 1000));
      if (resp) {
        res.writeHead(200, { 'Content-Type': 'application/octet-stream', 'Content-Length': resp.length });
        res.end(resp);
        return;
      }
      res.writeHead(403);
      res.end();
    } catch (err) {
      console.error(err);
      if (!res.headersSent) res.writeHead(500);
      res.end();
    }
  });
});

connector.attachServer(server);
server.listen(0, '127.0.0.1', () => {
  const addr = server.address();
  process.stdout.write('READY:http://127.0.0.1:' + addr.port + '\n');
});
`
	if err := os.WriteFile(scriptPath, []byte(hostJS), 0o600); err != nil {
		t.Fatal(err)
	}

	rCtx, rCancel := context.WithCancel(context.Background()) //nolint:usetesting // subprocess lifecycle is managed by t.Cleanup; t.Context() cancels before t.Cleanup
	cmd := exec.CommandContext(rCtx, nodeBin, scriptPath)
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(),
		"NOONE_CONNECTOR_JS="+connectorPath,
		"NOONE_PSK_HEX="+hex.EncodeToString(psk),
		"NOONE_SITE_BASE_ID_HEX="+hex.EncodeToString(siteBaseID[:]),
	)
	return startReadyHostProcess(t, cmd, rCancel, "NodePTYHost")
}

func startReadyHostProcess(t *testing.T, cmd *exec.Cmd, cancel context.CancelFunc, name string) *localProcessHost {
	t.Helper()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	logs := &requestDelegateHostLogs{}
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			cancel()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
		})
	}
	t.Cleanup(stop)

	readyCh := make(chan string, 1)
	go func() {
		r := bufio.NewReader(stdout)
		line, rerr := r.ReadString('\n')
		if rerr != nil {
			readyCh <- ""
			return
		}
		go func() { _, _ = io.Copy(io.Discard, r) }()
		readyCh <- strings.TrimSpace(line)
	}()

	var baseURL string
	select {
	case line := <-readyCh:
		addr, ok := strings.CutPrefix(line, "READY:")
		if !ok || strings.TrimSpace(addr) == "" {
			t.Fatalf("%s READY failed (got %q):\n%s", name, line, logs.String())
		}
		baseURL = strings.TrimSpace(addr)
	case <-time.After(30 * time.Second):
		t.Fatalf("%s READY timeout:\n%s", name, logs.String())
	}

	return &localProcessHost{
		baseURL: baseURL,
		logs:    logs,
		stop:    stop,
	}
}

type ptyWSClient struct {
	conn  *websocket.Conn
	ptyID string
	ready cmdexec.PTYMessage
}

func dialTerminalPTYWS(t *testing.T, ctx context.Context, env *testEnv, siteID, wantMode string) *ptyWSClient {
	t.Helper()
	wsURL := fmt.Sprintf("ws%s/api/sites/%s/terminal/pty?cols=100&rows=30&token=%s",
		strings.TrimPrefix(env.ts.URL, "http"), siteID, env.token)
	conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"mygo://localhost"}},
	})
	if err != nil {
		var body string
		if resp != nil && resp.Body != nil {
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			body = string(b)
		}
		t.Fatalf("websocket.Dial PTY failed: resp=%+v body=%q err=%v", resp, body, err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })

	var ptyID string
	var readyMsg cmdexec.PTYMessage
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		readCtx, cancel := context.WithTimeout(ctx, time.Until(deadline))
		_, raw, rErr := conn.Read(readCtx)
		cancel()
		if rErr != nil {
			t.Fatalf("read PTY ready frame failed: %v", rErr)
		}
		var msg cmdexec.PTYMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatalf("decode PTYMessage: %v (%s)", err, string(raw))
		}
		if msg.PTYID != "" && ptyID == "" {
			ptyID = msg.PTYID
		}
		switch msg.Type {
		case "error":
			t.Fatalf("PTY returned error before ready: code=%q err=%q", msg.ErrorCode, msg.Error)
		case "exit":
			t.Fatalf("PTY exited before ready: exit_code=%v err=%q", msg.ExitCode, msg.Error)
		case "ready":
			// WebAPI emits an initial control frame with pty_id only; wait for the target PtySubReady payload.
			if msg.PTYMode != "" {
				readyMsg = msg
				if ptyID == "" {
					ptyID = msg.PTYID
				}
				if readyMsg.PTYMode != wantMode {
					t.Fatalf("PTY ready pty_mode = %q, want %q (msg=%+v)", readyMsg.PTYMode, wantMode, readyMsg)
				}
				if readyMsg.PID <= 0 {
					t.Fatalf("PTY ready pid = %d, want > 0 (msg=%+v)", readyMsg.PID, readyMsg)
				}
				return &ptyWSClient{conn: conn, ptyID: ptyID, ready: readyMsg}
			}
		}
	}
	t.Fatalf("timed out waiting for target PTY ready frame (ptyID=%q)", ptyID)
	return nil
}

func (c *ptyWSClient) sendInput(t *testing.T, ctx context.Context, text string) {
	t.Helper()
	payload, err := json.Marshal(cmdexec.PTYMessage{
		Type:    "input",
		DataB64: base64.StdEncoding.EncodeToString([]byte(text)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.conn.Write(ctx, websocket.MessageText, payload); err != nil {
		t.Fatalf("ws write PTY input: %v", err)
	}
}

func (c *ptyWSClient) sendSignal(t *testing.T, ctx context.Context, signalName string) {
	t.Helper()
	payload, err := json.Marshal(cmdexec.PTYMessage{
		Type:       "signal",
		SignalName: signalName,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.conn.Write(ctx, websocket.MessageText, payload); err != nil {
		t.Fatalf("ws write PTY signal %s: %v", signalName, err)
	}
}

func (c *ptyWSClient) waitOutputContains(t *testing.T, ctx context.Context, substr string) {
	t.Helper()
	var acc strings.Builder
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		readCtx, cancel := context.WithTimeout(ctx, time.Until(deadline))
		_, raw, rErr := c.conn.Read(readCtx)
		cancel()
		if rErr != nil {
			t.Fatalf("ws read PTY output waiting for %q failed (accumulated=%q): %v", substr, acc.String(), rErr)
		}
		var msg cmdexec.PTYMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "output":
			rawOut, _ := base64.StdEncoding.DecodeString(msg.DataB64)
			acc.Write(rawOut)
			if strings.Contains(acc.String(), substr) {
				return
			}
		case "error":
			t.Fatalf("PTY error while waiting for %q (accumulated=%q): code=%q err=%q", substr, acc.String(), msg.ErrorCode, msg.Error)
		case "exit":
			if strings.Contains(acc.String(), substr) {
				return
			}
			t.Fatalf("PTY exited before output contained %q (accumulated=%q): exit=%v err=%q", substr, acc.String(), msg.ExitCode, msg.Error)
		}
	}
	t.Fatalf("timed out waiting for PTY output containing %q (accumulated=%q)", substr, acc.String())
}

func resizeTerminalPTYREST(t *testing.T, ctx context.Context, env *testEnv, siteID, ptyID string, cols, rows int) {
	t.Helper()
	status, _, body := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+siteID+"/terminal/pty/"+ptyID+"/resize", env.token, map[string]any{
		"cols": cols,
		"rows": rows,
	})
	if status != http.StatusOK {
		t.Fatalf("POST resize PTY status=%d body=%s, want 200", status, string(body))
	}
}

func closeTerminalPTYREST(t *testing.T, ctx context.Context, env *testEnv, siteID, ptyID string) {
	t.Helper()
	status, _, body := callWebAPI(t, ctx, http.MethodDelete, env.ts.URL+"/api/sites/"+siteID+"/terminal/pty/"+ptyID, env.token, nil)
	if status != http.StatusOK {
		t.Fatalf("DELETE close PTY status=%d body=%s, want 200", status, string(body))
	}
}

func allocateLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate loopback port: %v", err)
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		t.Fatalf("unexpected listener addr type %T", ln.Addr())
	}
	port := tcpAddr.Port
	_ = ln.Close()
	return port
}

func readFramedUDPDatagram(br *bufio.Reader) (mux.UDPDatagram, error) {
	atyp, err := br.ReadByte()
	if err != nil {
		return mux.UDPDatagram{}, err
	}
	var addr []byte
	switch atyp {
	case mux.UDPAddrIPv4:
		addr = make([]byte, 4)
		if _, err := io.ReadFull(br, addr); err != nil {
			return mux.UDPDatagram{}, err
		}
	case mux.UDPAddrIPv6:
		addr = make([]byte, 16)
		if _, err := io.ReadFull(br, addr); err != nil {
			return mux.UDPDatagram{}, err
		}
	case mux.UDPAddrDomain:
		dlen, err := br.ReadByte()
		if err != nil {
			return mux.UDPDatagram{}, err
		}
		addr = make([]byte, int(dlen))
		if _, err := io.ReadFull(br, addr); err != nil {
			return mux.UDPDatagram{}, err
		}
	default:
		return mux.UDPDatagram{}, fmt.Errorf("unsupported UDP atyp 0x%02x", atyp)
	}
	var tail [4]byte
	if _, err := io.ReadFull(br, tail[:]); err != nil {
		return mux.UDPDatagram{}, err
	}
	port := binary.BigEndian.Uint16(tail[0:2])
	dlen := int(binary.BigEndian.Uint16(tail[2:4]))
	payload := make([]byte, dlen)
	if dlen > 0 {
		if _, err := io.ReadFull(br, payload); err != nil {
			return mux.UDPDatagram{}, err
		}
	}
	return mux.UDPDatagram{Atyp: atyp, Addr: addr, Port: port, Payload: payload}, nil
}

func waitProcessExited(t *testing.T, ctx context.Context, pid int) {
	t.Helper()
	if runtime.GOOS == "windows" || pid <= 0 {
		return
	}
	if err := pollUntil(ctx, 50*time.Millisecond, 5*time.Second, func() (bool, error) {
		return isUnixProcessExited(pid), nil
	}); err != nil {
		t.Fatalf("child process pid=%d still alive after PTY close: %v", pid, err)
	}
}

func TestPTYAndPhase3MuxIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real multi-runtime PTY & Phase-3 Mux integration tests in short mode")
	}

	t.Run("Java_HTTPDuplex_PTY_ReverseTunnel_UDPTunnel", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()

		env := newTestEnv(t)
		actor := app.AdminActor()
		if _, err := env.svc.SetOpsecEnabled(ctx, actor, false); err != nil {
			t.Fatalf("SetOpsecEnabled(false): %v", err)
		}

		psk := bytes.Repeat([]byte{0x71}, 32)
		host := startLocalJavaHTTPDuplexHost(t, psk)

		site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
			Name:             "Int-Java-HTTPDuplex-PTY-Mux",
			Runtime:          "java",
			Endpoint:         host.baseURL + "/agent",
			PSKHex:           hex.EncodeToString(psk),
			TrafficProfileID: "nnep-http-raw-v1",
		})
		if err != nil {
			t.Fatalf("CreateSite(java): %v", err)
		}
		if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
			t.Fatalf("ConnectSite(java): %v\n%s", err, host.logs.String())
		}

		// Sync allow_all tunnel policy so loopback targets (127.0.0.1) are permitted on Mux.
		if _, err := env.svc.UpsertSiteTunnelPolicy(ctx, actor, site.ID, app.SiteTunnelPolicyInput{
			PolicyMode: store.TunnelPolicyModeAllowAll,
		}); err != nil {
			t.Fatalf("UpsertSiteTunnelPolicy: %v", err)
		}
		upRes, err := env.svc.UpgradeSiteTransport(ctx, actor, site.ID, string(handshake.TransportHTTPDuplex))
		if err != nil || upRes.ActiveTransport != string(handshake.TransportHTTPDuplex) {
			t.Fatalf("UpgradeSiteTransport(http_duplex): res=%+v err=%v\n%s", upRes, err, host.logs.String())
		}

		t.Run("native_pty", func(t *testing.T) {
			// Do NOT manually call ProbeNativeLoader first: OpenTerminalPTY must auto-stage native.loader.helper.
			client := dialTerminalPTYWS(t, ctx, env, site.ID, "pty")
			client.sendInput(t, ctx, "echo java-native-pty-ok\r")
			client.waitOutputContains(t, ctx, "java-native-pty-ok")
			resizeTerminalPTYREST(t, ctx, env, site.ID, client.ptyID, 120, 40)
			client.sendSignal(t, ctx, "SIGINT")
			closeTerminalPTYREST(t, ctx, env, site.ID, client.ptyID)
		})

		t.Run("pipe_fallback_cr", func(t *testing.T) {
			// Fresh Java host without staged native.loader.helper exercises direct Mux pipe fallback with CR-only input.
			pipePSK := bytes.Repeat([]byte{0x72}, 32)
			pipeHost := startLocalJavaHTTPDuplexHost(t, pipePSK)
			pipeSite, cerr := env.svc.CreateSite(ctx, app.CreateSiteInput{
				Name:             "Int-Java-Pipe-Fallback",
				Runtime:          "java",
				Endpoint:         pipeHost.baseURL + "/agent",
				PSKHex:           hex.EncodeToString(pipePSK),
				TrafficProfileID: "nnep-http-raw-v1",
			})
			if cerr != nil {
				t.Fatalf("CreateSite(java pipe): %v", cerr)
			}
			if _, cerr := env.svc.ConnectSite(ctx, actor, pipeSite.ID); cerr != nil {
				t.Fatalf("ConnectSite(java pipe): %v\n%s", cerr, pipeHost.logs.String())
			}
			upPipe, uerr := env.svc.UpgradeSiteTransport(ctx, actor, pipeSite.ID, string(handshake.TransportHTTPDuplex))
			if uerr != nil || upPipe.ActiveTransport != string(handshake.TransportHTTPDuplex) {
				t.Fatalf("UpgradeSiteTransport(pipe http_duplex): res=%+v err=%v", upPipe, uerr)
			}
			hop, ok := env.svc.ResolveHop(pipeSite.ID)
			if !ok || hop == nil {
				t.Fatalf("ResolveHop(%s) missing", pipeSite.ID)
			}
			epSess, serr := env.svc.AcquireHopSession(ctx, hop)
			if serr != nil {
				t.Fatalf("AcquireHopSession: %v", serr)
			}
			muxSess := epSess.MuxSession()
			if muxSess == nil {
				t.Fatal("expected active MuxSession for Java pipe fallback test")
			}

			st, oerr := muxSess.OpenPTYStream(ctx, mux.PtyOpenRequest{
				Cols:              80,
				Rows:              24,
				AllowPipeFallback: true,
			})
			if oerr != nil {
				t.Fatalf("OpenPTYStream: %v", oerr)
			}
			defer func() { _ = st.Close() }()
			if err := st.WaitConnected(ctx); err != nil {
				t.Fatalf("PTY WaitConnected: %v", err)
			}

			frameCh := make(chan cmdexec.PTYDownstreamFrame, 64)
			errCh := make(chan error, 1)
			go func() {
				buf := make([]byte, 32*1024)
				for {
					n, rErr := st.Read(buf)
					if n > 0 {
						raw := append([]byte(nil), buf[:n]...)
						if f, ferr := cmdexec.DecodePTYDownstreamFrame(raw); ferr == nil {
							frameCh <- f
						}
					}
					if rErr != nil {
						errCh <- rErr
						return
					}
				}
			}()

			// Wait for PtySubReady reporting pty_mode == "pipe".
			select {
			case f := <-frameCh:
				if f.SubType != cmdexec.PtySubReady || f.Ready == nil || f.Ready.PTYMode != "pipe" {
					t.Fatalf("expected PtySubReady with pty_mode=pipe, got %+v", f)
				}
			case rErr := <-errCh:
				t.Fatalf("PTY stream ended before ready: %v", rErr)
			case <-time.After(10 * time.Second):
				t.Fatal("timed out waiting for Java pipe PtySubReady")
			}

			if _, werr := st.Write(cmdexec.EncodePTYInputFrame([]byte("echo java-pipe-cr-ok\r"))); werr != nil {
				t.Fatalf("write pipe CR command: %v", werr)
			}

			var outBuf strings.Builder
			gotMarker := false
			gotExit := false
			sentExit := false
			deadline := time.NewTimer(15 * time.Second)
			defer deadline.Stop()
			for !gotExit {
				select {
				case f := <-frameCh:
					switch f.SubType {
					case cmdexec.PtySubOutput:
						outBuf.Write(f.Output)
						if !gotMarker && strings.Contains(outBuf.String(), "java-pipe-cr-ok") {
							gotMarker = true
							if !sentExit {
								sentExit = true
								if _, werr := st.Write(cmdexec.EncodePTYInputFrame([]byte("exit\r"))); werr != nil {
									t.Fatalf("write pipe exit CR: %v", werr)
								}
							}
						}
					case cmdexec.PtySubExit:
						gotExit = true
					}
				case rErr := <-errCh:
					if !gotExit {
						t.Fatalf("PTY stream ended before PtySubExit (gotMarker=%v out=%q): %v", gotMarker, outBuf.String(), rErr)
					}
				case <-deadline.C:
					t.Fatalf("timed out waiting for Java pipe CR output/exit (gotMarker=%v gotExit=%v out=%q)", gotMarker, gotExit, outBuf.String())
				}
			}
			if !gotMarker {
				t.Fatalf("Java pipe CR output missing java-pipe-cr-ok: %q", outBuf.String())
			}
		})

		t.Run("reverse_tunnel", func(t *testing.T) {
			echoLn, lerr := net.Listen("tcp", "127.0.0.1:0")
			if lerr != nil {
				t.Fatalf("listen local TCP echo server: %v", lerr)
			}
			t.Cleanup(func() { _ = echoLn.Close() })
			go func() {
				for {
					conn, aerr := echoLn.Accept()
					if aerr != nil {
						return
					}
					go func(c net.Conn) {
						defer func() { _ = c.Close() }()
						_, _ = io.Copy(c, c)
					}(conn)
				}
			}()

			echoTCPAddr, ok := echoLn.Addr().(*net.TCPAddr)
			if !ok {
				t.Fatalf("unexpected echo listener addr %T", echoLn.Addr())
			}
			localPort := echoTCPAddr.Port
			remotePort := allocateLoopbackPort(t)
			enabled := true
			rtStatus, rerr := env.svc.CreateReverseTunnel(ctx, actor, app.ReverseTunnelInput{
				Name:            "JavaReverseEcho",
				SiteID:          site.ID,
				RemoteBindHost:  "127.0.0.1",
				RemoteBindPort:  remotePort,
				LocalTargetHost: "127.0.0.1",
				LocalTargetPort: localPort,
				Enabled:         &enabled,
			})
			if rerr != nil {
				t.Fatalf("CreateReverseTunnel: %v", rerr)
			}
			t.Cleanup(func() {
				_, _ = env.svc.StopReverseTunnel(context.Background(), actor, rtStatus.ID) //nolint:usetesting // t.Context() is already canceled during t.Cleanup
				_ = env.svc.DeleteReverseTunnel(context.Background(), actor, rtStatus.ID)  //nolint:usetesting // t.Context() is already canceled during t.Cleanup
			})
			if !rtStatus.Running || rtStatus.LastError != "" {
				t.Fatalf("expected running reverse tunnel, got status=%+v", rtStatus)
			}
			boundPort := rtStatus.BoundPort
			if boundPort == 0 {
				boundPort = remotePort
			}

			conn, derr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", boundPort), 5*time.Second)
			if derr != nil {
				t.Fatalf("dial Java reverse-bound port 127.0.0.1:%d: %v", boundPort, derr)
			}
			defer func() { _ = conn.Close() }()
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

			const msg = "reverse-tunnel-java-ok\n"
			if _, werr := conn.Write([]byte(msg)); werr != nil {
				t.Fatalf("write through reverse tunnel: %v", werr)
			}
			got, rerr := bufio.NewReader(conn).ReadString('\n')
			if rerr != nil {
				t.Fatalf("read reverse tunnel echo: %v", rerr)
			}
			if got != msg {
				t.Fatalf("reverse tunnel echo = %q, want %q", got, msg)
			}

			stopped, serr := env.svc.StopReverseTunnel(ctx, actor, rtStatus.ID)
			if serr != nil || stopped.Running {
				t.Fatalf("StopReverseTunnel: status=%+v err=%v", stopped, serr)
			}
			if derr := env.svc.DeleteReverseTunnel(ctx, actor, rtStatus.ID); derr != nil {
				t.Fatalf("DeleteReverseTunnel: %v", derr)
			}
		})

		t.Run("udp_tunnel", func(t *testing.T) {
			udpEcho, uerr := net.ListenPacket("udp", "127.0.0.1:0")
			if uerr != nil {
				t.Fatalf("listen local UDP echo server: %v", uerr)
			}
			t.Cleanup(func() { _ = udpEcho.Close() })
			go func() {
				buf := make([]byte, 4096)
				for {
					n, addr, rerr := udpEcho.ReadFrom(buf)
					if rerr != nil {
						return
					}
					_, _ = udpEcho.WriteTo(buf[:n], addr)
				}
			}()
			echoAddr, ok := udpEcho.LocalAddr().(*net.UDPAddr)
			if !ok {
				t.Fatalf("unexpected UDP echo addr %T", udpEcho.LocalAddr())
			}

			hop, ok := env.svc.ResolveHop(site.ID)
			if !ok || hop == nil {
				t.Fatalf("ResolveHop(%s) missing", site.ID)
			}
			epSess, serr := env.svc.AcquireHopSession(ctx, hop)
			if serr != nil {
				t.Fatalf("AcquireHopSession: %v", serr)
			}
			muxSess := epSess.MuxSession()
			if muxSess == nil {
				t.Fatal("expected active MuxSession for UDP tunnel test")
			}
			if hop.CompiledPolicy != nil && len(hop.CompiledPolicy.BinaryPayload) > 0 {
				if _, perr := muxSess.SendPolicySync(ctx, hop.CompiledPolicy.BinaryPayload); perr != nil {
					t.Fatalf("SendPolicySync: %v", perr)
				}
			}

			uStream, oerr := muxSess.OpenUDPTunnelStream(ctx, mux.UDPOpenRequest{
				Version:       mux.TunnelOpenVersion,
				Family:        mux.FamilyIPv4,
				IdleTimeoutMs: 30000,
			})
			if oerr != nil {
				t.Fatalf("OpenUDPTunnelStream: %v", oerr)
			}
			defer func() { _ = uStream.Close() }()
			if err := uStream.WaitConnected(ctx); err != nil {
				t.Fatalf("UDP stream WaitConnected: %v", err)
			}

			const wantPayload = "udp-tunnel-java-ok"
			wire, eerr := mux.EncodeUDPDatagram(mux.UDPDatagram{
				Atyp:    mux.UDPAddrIPv4,
				Addr:    echoAddr.IP.To4(),
				Port:    uint16(echoAddr.Port),
				Payload: []byte(wantPayload),
			})
			if eerr != nil {
				t.Fatalf("EncodeUDPDatagram: %v", eerr)
			}
			if _, werr := uStream.Write(wire); werr != nil {
				t.Fatalf("write UDP datagram: %v", werr)
			}

			respCh := make(chan mux.UDPDatagram, 1)
			readErrCh := make(chan error, 1)
			go func() {
				dgram, rerr := readFramedUDPDatagram(bufio.NewReaderSize(uStream, 64*1024))
				if rerr != nil {
					readErrCh <- rerr
					return
				}
				respCh <- dgram
			}()

			select {
			case dgram := <-respCh:
				if string(dgram.Payload) != wantPayload {
					t.Fatalf("UDP echo payload = %q, want %q", string(dgram.Payload), wantPayload)
				}
				if dgram.Port != uint16(echoAddr.Port) {
					t.Fatalf("UDP echo source port = %d, want %d", dgram.Port, echoAddr.Port)
				}
			case rerr := <-readErrCh:
				t.Fatalf("read UDP echo datagram failed: %v", rerr)
			case <-time.After(10 * time.Second):
				t.Fatal("timed out waiting for Java UDP tunnel echo datagram")
			}
		})
	})

	t.Run("DotNet8_WebSocket_And_HTTPDuplex_PTY_And_WebForms_Boundary", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()

		env := newTestEnv(t)
		actor := app.AdminActor()
		if _, err := env.svc.SetOpsecEnabled(ctx, actor, false); err != nil {
			t.Fatalf("SetOpsecEnabled(false): %v", err)
		}

		t.Run("websocket_and_http_duplex_pty", func(t *testing.T) {
			psk := bytes.Repeat([]byte{0x73}, 32)
			host := startLocalDotNet8AuditIntegrationHost(t, psk, "")

			site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
				Name:             "Int-DotNet8-PTY",
				Runtime:          "dotnet",
				Endpoint:         host.baseURL + "/agent",
				PSKHex:           hex.EncodeToString(psk),
				TrafficProfileID: "nnep-http-raw-v1",
			})
			if err != nil {
				t.Fatalf("CreateSite(dotnet8): %v", err)
			}
			if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
				t.Fatalf("ConnectSite(dotnet8): %v\n%s", err, host.logs.String())
			}

			// 1. WebSocket transport PTY.
			upWS, err := env.svc.UpgradeSiteTransport(ctx, actor, site.ID, string(handshake.TransportWebSocket))
			if err != nil || upWS.ActiveTransport != string(handshake.TransportWebSocket) {
				t.Fatalf("UpgradeSiteTransport(websocket): res=%+v err=%v", upWS, err)
			}
			wsPTY := dialTerminalPTYWS(t, ctx, env, site.ID, "pty")
			wsPTY.sendInput(t, ctx, "echo dotnet-ws-pty-ok\r")
			wsPTY.waitOutputContains(t, ctx, "dotnet-ws-pty-ok")
			resizeTerminalPTYREST(t, ctx, env, site.ID, wsPTY.ptyID, 120, 40)
			closeTerminalPTYREST(t, ctx, env, site.ID, wsPTY.ptyID)

			// 2. HTTP Duplex transport PTY after downgrade.
			if _, err := env.svc.DowngradeSiteTransport(ctx, actor, site.ID); err != nil {
				t.Fatalf("DowngradeSiteTransport: %v", err)
			}
			upDuplex, err := env.svc.UpgradeSiteTransport(ctx, actor, site.ID, string(handshake.TransportHTTPDuplex))
			if err != nil || upDuplex.ActiveTransport != string(handshake.TransportHTTPDuplex) {
				t.Fatalf("UpgradeSiteTransport(http_duplex): res=%+v err=%v", upDuplex, err)
			}
			duplexPTY := dialTerminalPTYWS(t, ctx, env, site.ID, "pty")
			duplexPTY.sendInput(t, ctx, "echo dotnet-duplex-pty-ok\r")
			duplexPTY.waitOutputContains(t, ctx, "dotnet-duplex-pty-ok")
			closeTerminalPTYREST(t, ctx, env, site.ID, duplexPTY.ptyID)
		})

		t.Run("dotnet_webforms_unary_boundary", func(t *testing.T) {
			psk := bytes.Repeat([]byte{0x74}, 32)
			wfHost := startLocalDotNetWebFormsHost(t, psk)

			site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
				Name:             "Int-DotNet-WebForms-Unary",
				Runtime:          "dotnet",
				Endpoint:         wfHost.baseURL + "/agent",
				PSKHex:           hex.EncodeToString(psk),
				TrafficProfileID: "nnep-http-raw-v1",
			})
			if err != nil {
				t.Fatalf("CreateSite(webforms): %v", err)
			}
			if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
				t.Fatalf("ConnectSite(webforms): %v\n%s", err, wfHost.logs.String())
			}
			stored, err := env.svc.GetSite(ctx, site.ID)
			if err != nil {
				t.Fatalf("GetSite(webforms): %v", err)
			}
			if stored.Capabilities == nil || stored.Capabilities.Capabilities.HostTrack != "dotnet_webforms" {
				t.Fatalf("expected host_track=dotnet_webforms, got %+v", stored.Capabilities)
			}

			ptySess, openErr := env.svc.OpenTerminalPTY(ctx, actor, site.ID, cmdexec.PTYOpenRequest{
				Cols:              80,
				Rows:              24,
				AllowPipeFallback: true,
			})
			if ptySess != nil {
				_ = ptySess.Close()
			}
			if openErr == nil {
				t.Fatal("expected OpenTerminalPTY on unary-only dotnet_webforms to fail")
			}
			var sessErr *session.SessionError
			if !errors.As(openErr, &sessErr) || sessErr.Code != session.ErrCodeStreamUnsupported {
				t.Fatalf("expected SessionError code=%q, got %T: %v", session.ErrCodeStreamUnsupported, openErr, openErr)
			}

			entries, err := env.svc.ListActivityFiltered(ctx, store.ActivityFilter{
				SiteID: site.ID,
				Action: "cmd.pty",
				Limit:  10,
			})
			if err != nil {
				t.Fatalf("ListActivityFiltered(cmd.pty): %v", err)
			}
			found := false
			for _, entry := range entries {
				if entry.Action == "cmd.pty" && entry.ResultCode == session.ErrCodeStreamUnsupported {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected cmd.pty activity_log entry with result_code=%q, got %+v", session.ErrCodeStreamUnsupported, entries)
			}
		})
	})

	t.Run("NodeJS_WebSocket_And_HTTPDuplex_PTY", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()

		env := newTestEnv(t)
		actor := app.AdminActor()
		if _, err := env.svc.SetOpsecEnabled(ctx, actor, false); err != nil {
			t.Fatalf("SetOpsecEnabled(false): %v", err)
		}

		psk := bytes.Repeat([]byte{0x75}, 32)
		host := startLocalNodePTYHost(t, psk)

		site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
			Name:             "Int-NodeJS-PTY",
			Runtime:          "nodejs",
			Endpoint:         host.baseURL + "/agent",
			PSKHex:           hex.EncodeToString(psk),
			TrafficProfileID: "nnep-http-raw-v1",
		})
		if err != nil {
			t.Fatalf("CreateSite(nodejs): %v", err)
		}
		if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
			t.Fatalf("ConnectSite(nodejs): %v\n%s", err, host.logs.String())
		}

		t.Run("websocket_pty", func(t *testing.T) {
			upWS, err := env.svc.UpgradeSiteTransport(ctx, actor, site.ID, string(handshake.TransportWebSocket))
			if err != nil || upWS.ActiveTransport != string(handshake.TransportWebSocket) {
				t.Fatalf("UpgradeSiteTransport(nodejs websocket): res=%+v err=%v", upWS, err)
			}
			wsPTY := dialTerminalPTYWS(t, ctx, env, site.ID, "pipe")
			wsPTY.sendInput(t, ctx, "echo node-pty-cr-ok\r")
			wsPTY.waitOutputContains(t, ctx, "node-pty-cr-ok")
			closeTerminalPTYREST(t, ctx, env, site.ID, wsPTY.ptyID)
			waitProcessExited(t, ctx, wsPTY.ready.PID)
		})

		t.Run("http_duplex_pty", func(t *testing.T) {
			if _, err := env.svc.DowngradeSiteTransport(ctx, actor, site.ID); err != nil {
				t.Fatalf("DowngradeSiteTransport(nodejs): %v", err)
			}
			upDuplex, err := env.svc.UpgradeSiteTransport(ctx, actor, site.ID, string(handshake.TransportHTTPDuplex))
			if err != nil || upDuplex.ActiveTransport != string(handshake.TransportHTTPDuplex) {
				t.Fatalf("UpgradeSiteTransport(nodejs http_duplex): res=%+v err=%v", upDuplex, err)
			}
			duplexPTY := dialTerminalPTYWS(t, ctx, env, site.ID, "pipe")
			duplexPTY.sendInput(t, ctx, "echo node-duplex-pty-cr-ok\r")
			duplexPTY.waitOutputContains(t, ctx, "node-duplex-pty-cr-ok")
			closeTerminalPTYREST(t, ctx, env, site.ID, duplexPTY.ptyID)
			waitProcessExited(t, ctx, duplexPTY.ready.PID)
		})
	})
}
