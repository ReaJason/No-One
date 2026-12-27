import { expect, test } from '@playwright/test';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { CONNECTOR_CLASS, JAVA_BIN, JAVAC_BIN } from './helpers/javaTarget';
import {
  allocateFreePort,
  DESKTOP_BIN,
  ensureDesktopBinary,
  REPO_ROOT,
  stopChildProcess,
  waitForHTTPReady,
} from './helpers/server';

const FRONTEND_DIR = path.join(REPO_ROOT, 'frontend');
const VITE_BIN = path.join(FRONTEND_DIR, 'node_modules', 'vite', 'bin', 'vite.js');

const acceptAnyStatus = (status: number) => status > 0;

async function waitForMatch(
  getBuffer: () => string,
  pattern: RegExp,
  timeoutMs = 15_000
): Promise<RegExpMatchArray> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const match = getBuffer().match(pattern);
    if (match) return match;
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`Timed out waiting for pattern ${pattern} in output:\n${getBuffer()}`);
}

async function startViteDevServer(
  vitePort: number,
  apiUrl: string
): Promise<{ proc: ChildProcess; url: string }> {
  const url = `http://127.0.0.1:${vitePort}`;
  let stderr = '';
  const proc = spawn(
    process.execPath,
    [VITE_BIN, '--host', '127.0.0.1', '--port', String(vitePort), '--bypass-lock'],
    {
      cwd: FRONTEND_DIR,
      env: { ...process.env, NOONE_API_URL: apiUrl },
      stdio: 'pipe',
    }
  );
  proc.stderr?.on('data', (chunk) => {
    stderr += chunk.toString('utf8');
  });
  try {
    await waitForHTTPReady(`${url}/`, 20_000, () => proc.exitCode !== null, acceptAnyStatus);
  } catch (err) {
    await stopChildProcess(proc);
    throw new Error(`${String(err)}\nvite stderr:\n${stderr}`, { cause: err });
  }
  return { proc, url };
}

function buildJavaDuplexPTYServerSource(): string {
  return `
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpHandler;
import com.sun.net.httpserver.HttpServer;
import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.lang.reflect.Constructor;
import java.net.InetSocketAddress;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.Executors;

public class E2EJavaDuplexPTYServer extends ClassLoader {
    private static byte[] readFile(String path) throws Exception {
        FileInputStream in = new FileInputStream(path);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        in.close();
        return out.toByteArray();
    }
    private static byte[] readAll(InputStream in) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        return out.toByteArray();
    }
    private static byte[] hexDecode(String hex) {
        byte[] out = new byte[hex.length() / 2];
        for (int i = 0; i < out.length; i++) {
            out[i] = (byte) Integer.parseInt(hex.substring(i * 2, i * 2 + 2), 16);
        }
        return out;
    }
    private Class loadConn(byte[] bytes) {
        return defineClass("NoOneConnector", bytes, 0, bytes.length);
    }
    public static void main(String[] args) throws Exception {
        byte[] connBytes = readFile(args[0]);
        byte[] psk = hexDecode(args[1]);
        Class cls = new E2EJavaDuplexPTYServer().loadConn(connBytes);
        Object hook = new Object() {
            public boolean equals(Object obj) {
                if (!(obj instanceof Object[])) return false;
                Object[] a = (Object[]) obj;
                return a.length > 0 && ("install_bridge".equals(a[0]) || "uninstall_bridge".equals(a[0]));
            }
        };
        Constructor ctor = cls.getConstructor(new Class[]{byte[].class, byte[].class, int.class, Object.class});
        final Object connector = ctor.newInstance(new Object[]{psk, null, Integer.valueOf(2), hook});

        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.setExecutor(Executors.newCachedThreadPool());
        server.createContext("/nnep", new HttpHandler() {
            public void handle(HttpExchange ex) throws IOException {
                byte[] req = readAll(ex.getRequestBody());
                int now = (int) (System.currentTimeMillis() / 1000L);

                Object[] peekOut = new Object[1];
                boolean isDuplexOpen = false;
                if (connector.equals(new Object[]{"_unpack", req, Boolean.FALSE, Integer.valueOf(now), "peek", peekOut})
                        && peekOut[0] instanceof Object[]) {
                    Object[] frame = (Object[]) peekOut[0];
                    int mode = ((Integer) frame[0]).intValue();
                    int flags = ((Integer) frame[1]).intValue();
                    if (mode == 0 && (flags & 0x40) != 0) {
                        isDuplexOpen = true;
                    }
                }

                if (isDuplexOpen) {
                    ex.getResponseHeaders().set("Content-Type", "application/octet-stream");
                    ex.sendResponseHeaders(200, 0);
                    final OutputStream os = ex.getResponseBody();
                    final CountDownLatch done = new CountDownLatch(1);
                    final Object writeLock = new Object();
                    Object sink = new Object() {
                        public boolean equals(Object obj) {
                            if (!(obj instanceof Object[])) return false;
                            Object[] a = (Object[]) obj;
                            if (a.length == 0 || !(a[0] instanceof String)) return false;
                            String op = (String) a[0];
                            if ("mux_write".equals(op) && a.length >= 2 && a[1] instanceof byte[]) {
                                boolean flushNow = a.length < 4 || !(a[3] instanceof Boolean) || ((Boolean) a[3]).booleanValue();
                                synchronized (writeLock) {
                                    try {
                                        os.write((byte[]) a[1]);
                                        if (flushNow) os.flush();
                                        return true;
                                    } catch (IOException ioe) {
                                        done.countDown();
                                        return false;
                                    }
                                }
                            }
                            if ("mux_flush".equals(op)) {
                                synchronized (writeLock) {
                                    try {
                                        os.flush();
                                        return true;
                                    } catch (IOException ioe) {
                                        done.countDown();
                                        return false;
                                    }
                                }
                            }
                            if ("mux_eof".equals(op)) {
                                done.countDown();
                                return true;
                            }
                            return false;
                        }
                    };
                    Object[] sidOut = new Object[1];
                    Object[] rawOut = new Object[2];
                    boolean ok = connector.equals(new Object[]{"mux_open_duplex", req, Integer.valueOf(now), sidOut, sink, rawOut});
                    if (!ok) {
                        try { os.close(); } catch (IOException ignored) {}
                        ex.close();
                        return;
                    }
                    try {
                        done.await();
                    } catch (InterruptedException ignored) {
                    } finally {
                        try { os.close(); } catch (IOException ignored) {}
                        ex.close();
                    }
                    return;
                }

                byte[][] holder = new byte[1][];
                boolean ok = connector.equals(new Object[]{"frame", req, holder, Integer.valueOf(now)});
                byte[] resp = holder[0];
                if (!ok || resp == null) {
                    ex.sendResponseHeaders(400, -1);
                    ex.close();
                    return;
                }
                if (resp.length == 0) {
                    ex.sendResponseHeaders(204, -1);
                    ex.close();
                    return;
                }
                ex.getResponseHeaders().set("Content-Type", "application/octet-stream");
                ex.sendResponseHeaders(200, resp.length);
                OutputStream os = ex.getResponseBody();
                os.write(resp);
                os.close();
                ex.close();
            }
        });
        server.start();
        System.out.println("READY:" + server.getAddress().getPort());
        System.out.flush();
        try {
            Thread.sleep(10 * 60 * 1000L);
        } catch (InterruptedException ignored) {
        } finally {
            server.stop(0);
        }
    }
}
`;
}

async function startJavaDuplexPTYTarget(
  workDir: string,
  pskHex: string
): Promise<{ endpoint: string; stop: () => Promise<void> }> {
  const classesDir = path.join(workDir, 'java-duplex-pty-cls');
  fs.mkdirSync(classesDir, { recursive: true });
  const srcPath = path.join(classesDir, 'E2EJavaDuplexPTYServer.java');
  fs.writeFileSync(srcPath, buildJavaDuplexPTYServerSource(), 'utf8');
  execFileSync(JAVAC_BIN, ['-d', classesDir, srcPath], { stdio: 'pipe' });

  const proc = spawn(
    JAVA_BIN,
    ['-cp', classesDir, 'E2EJavaDuplexPTYServer', CONNECTOR_CLASS, pskHex],
    { stdio: ['ignore', 'pipe', 'pipe'] }
  );
  let stdout = '';
  let stderr = '';
  proc.stdout?.on('data', (chunk) => {
    stdout += String(chunk);
  });
  proc.stderr?.on('data', (chunk) => {
    stderr += String(chunk);
  });

  const match = await waitForMatch(() => stdout, /READY:(\d+)/, 15_000).catch(async (err) => {
    await stopChildProcess(proc);
    throw new Error(`${String(err)}\njava stderr:\n${stderr}`, { cause: err });
  });
  return {
    endpoint: `http://127.0.0.1:${match[1]}/nnep`,
    stop: () => stopChildProcess(proc),
  };
}

test.describe('Dev Browser Entry Workflow', () => {
  let tmpDir: string;
  let wsDir: string;
  let apiUrl: string;
  let viteUrl: string;
  let debugUrl: string;
  let debugToken: string;
  let desktopProc: ChildProcess | null = null;
  let viteProc: ChildProcess | null = null;

  test.beforeAll(async () => {
    ensureDesktopBinary(DESKTOP_BIN);
    tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-dev-entry-e2e-'));
    wsDir = path.join(tmpDir, 'ws');
    fs.mkdirSync(wsDir, { recursive: true });

    const apiPort = await allocateFreePort();
    const vitePort = await allocateFreePort();
    apiUrl = `http://127.0.0.1:${apiPort}`;
    viteUrl = `http://127.0.0.1:${vitePort}`;

    let stdoutBuf = '';
    desktopProc = spawn(
      DESKTOP_BIN,
      [
        '-headless',
        '-workspace',
        wsDir,
        '-http-addr',
        `127.0.0.1:${apiPort}`,
        '-mcp-auto-start=false',
        '-dev-url',
        viteUrl,
      ],
      { stdio: 'pipe' }
    );
    desktopProc.stdout?.on('data', (chunk) => {
      stdoutBuf += chunk.toString('utf8');
    });

    await waitForHTTPReady(
      `${apiUrl}/api/workspace`,
      20_000,
      () => desktopProc?.exitCode !== null,
      acceptAnyStatus
    );
    const urlMatch = await waitForMatch(
      () => stdoutBuf,
      /NoOne Dev Browser URL:\s+(http:\/\/127\.0\.0\.1:\d+\/#noone-dev-token=([0-9a-f]+))/
    );
    debugUrl = urlMatch[1];
    debugToken = urlMatch[2];
    expect(stdoutBuf).toContain(`NoOne Dev Workspace: ${wsDir}`);

    const appLogPath = path.join(wsDir, 'logs', 'app.log');
    if (fs.existsSync(appLogPath)) {
      expect(fs.readFileSync(appLogPath, 'utf8')).not.toContain(debugToken);
    }

    const vite = await startViteDevServer(vitePort, apiUrl);
    viteProc = vite.proc;
  });

  test.afterAll(async () => {
    await stopChildProcess(viteProc);
    await stopChildProcess(desktopProc);
    fs.rmSync(tmpDir, { recursive: true, force: true });
  });

  test('direct Vite visit displays API, workspace, and session status and enters dev browser session', async ({
    page,
  }) => {
    const consoleErrors: string[] = [];
    page.on('console', (msg) => {
      if (msg.type() === 'error') consoleErrors.push(msg.text());
    });

    await page.goto(viteUrl);

    await expect(page.getByTestId('session-token-guide')).toBeVisible();
    await expect(page.getByTestId('session-status-api-url')).toHaveText(apiUrl);
    await expect(page.getByTestId('session-status-workspace')).toHaveText(wsDir);
    await expect(page.getByTestId('session-status-state')).toContainText(
      /Dev mode ready|开发模式就绪/
    );
    await expect(page.getByTestId('enter-dev-session-btn')).toBeVisible();

    await page.getByTestId('enter-dev-session-btn').click();
    await expect(page.getByTestId('home-view')).toBeVisible();

    const footerSession = page.getByTestId('footer-session-status');
    await expect(footerSession).toBeVisible();
    await expect(footerSession).toHaveText(`DEV ${new URL(apiUrl).host}`);
    await footerSession.click();

    await expect(page.getByTestId('dev-session-popover')).toBeVisible();
    await expect(page.getByTestId('dev-popover-api-url')).toHaveText(apiUrl);
    await expect(page.getByTestId('dev-popover-workspace')).toHaveText(wsDir);
    await expect(page.getByTestId('dev-popover-session-state')).toContainText(
      /Dev browser session|开发浏览器临时会话/
    );

    await page.getByTestId('leave-dev-session-btn').click();
    await expect(page.getByTestId('session-token-guide')).toBeVisible();
    expect(consoleErrors).toEqual([]);
  });

  test('printed dev debug URL authenticates directly, strips hash token, and survives reload', async ({
    page,
  }) => {
    await page.goto(debugUrl);

    await expect(page.getByTestId('home-view')).toBeVisible();
    expect(page.url()).not.toContain('noone-dev-token');
    expect(page.url()).not.toContain(debugToken);

    await page.reload();
    await expect(page.getByTestId('home-view')).toBeVisible();
  });

  test('non-dev backend hides dev browser session entry and rejects POST /api/dev/session', async ({
    page,
  }) => {
    const nonDevDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-nondev-e2e-'));
    const nonDevWs = path.join(nonDevDir, 'ws');
    fs.mkdirSync(nonDevWs, { recursive: true });
    const nonDevApiPort = await allocateFreePort();
    const nonDevVitePort = await allocateFreePort();
    const nonDevApiUrl = `http://127.0.0.1:${nonDevApiPort}`;

    let nonDevDesktop: ChildProcess | null = null;
    let nonDevVite: ChildProcess | null = null;
    try {
      nonDevDesktop = spawn(
        DESKTOP_BIN,
        [
          '-headless',
          '-workspace',
          nonDevWs,
          '-http-addr',
          `127.0.0.1:${nonDevApiPort}`,
          '-mcp-auto-start=false',
        ],
        { stdio: 'pipe' }
      );
      await waitForHTTPReady(
        `${nonDevApiUrl}/api/workspace`,
        20_000,
        () => nonDevDesktop?.exitCode !== null,
        acceptAnyStatus
      );

      const vite = await startViteDevServer(nonDevVitePort, nonDevApiUrl);
      nonDevVite = vite.proc;

      await page.goto(vite.url);
      await expect(page.getByTestId('session-token-guide')).toBeVisible();
      await expect(page.getByTestId('session-status-api-url')).toHaveText(nonDevApiUrl);
      await expect(page.getByTestId('session-status-workspace')).toHaveText(nonDevWs);
      await expect(page.getByTestId('enter-dev-session-btn')).toHaveCount(0);

      const status = await page.evaluate(async () => {
        const res = await fetch('/api/dev/session', {
          method: 'POST',
          headers: { 'X-NoOne-Dev-Entry': '1' },
        });
        return res.status;
      });
      expect(status).toBe(401);
    } finally {
      await stopChildProcess(nonDevVite);
      await stopChildProcess(nonDevDesktop);
      fs.rmSync(nonDevDir, { recursive: true, force: true });
    }
  });

  test('interactive PTY WebSocket streams cleanly through Vite dev server proxy', async ({
    page,
  }) => {
    test.skip(
      !JAVA_BIN ||
        !JAVAC_BIN ||
        !fs.existsSync(JAVA_BIN) ||
        !fs.existsSync(JAVAC_BIN) ||
        !fs.existsSync(CONNECTOR_CLASS),
      'JDK and NoOneConnector.class are required for real Java duplex PTY target'
    );

    const pskHex = crypto.randomBytes(32).toString('hex');
    const target = await startJavaDuplexPTYTarget(tmpDir, pskHex);
    const devApiJSON = async (
      method: string,
      apiPath: string,
      body?: unknown
    ): Promise<{ ok: boolean; status: number; data: unknown }> => {
      const headers: Record<string, string> = {
        'X-NoOne-Token': debugToken,
      };
      if (body !== undefined) {
        headers['Content-Type'] = 'application/json';
      }
      const res = await fetch(`${apiUrl}${apiPath}`, {
        method,
        headers,
        body: body !== undefined ? JSON.stringify(body) : undefined,
      });
      const text = await res.text();
      let data: unknown = undefined;
      try {
        data = JSON.parse(text);
      } catch {
        data = text;
      }
      return { ok: res.ok, status: res.status, data };
    };
    let siteId = '';

    try {
      const opsecRes = await devApiJSON('PUT', '/api/opsec', { enabled: false });
      expect(opsecRes.ok).toBeTruthy();

      const createRes = await devApiJSON('POST', '/api/sites', {
        name: 'ViteProxyPTYJavaSite',
        runtime: 'java',
        endpoint: target.endpoint,
        psk_hex: pskHex,
        traffic_profile_id: 'nnep-http-raw-v1',
      });
      expect(createRes.ok).toBeTruthy();
      siteId = (createRes.data as { site: { id: string } }).site.id;

      const connRes = await devApiJSON('POST', `/api/sites/${siteId}/connect`);
      expect(connRes.ok).toBeTruthy();

      const wsUrls: string[] = [];
      page.on('websocket', (ws) => {
        wsUrls.push(ws.url());
      });

      await page.goto(debugUrl);
      await expect(page.getByTestId('home-view')).toBeVisible();

      await page.goto(`${viteUrl}/sites/${encodeURIComponent(siteId)}?tab=terminal`);
      await expect(page.getByTestId('terminal-mode-pty')).toBeVisible({ timeout: 15_000 });
      await page.getByTestId('terminal-mode-pty').click();

      await expect(page.getByTestId('terminal-pty-pane')).toBeVisible();
      await page.getByTestId('pty-connect-btn').click();

      await expect(page.getByTestId('pty-conn-badge')).toContainText(/Connected|已连接/, {
        timeout: 20_000,
      });
      await expect(page.getByTestId('pty-mode-badge')).toBeVisible();

      const expectedHost = new URL(viteUrl).host;
      expect(
        wsUrls.some(
          (u) => u.includes(expectedHost) && u.includes(`/api/sites/${siteId}/terminal/pty`)
        )
      ).toBeTruthy();

      await page.getByTestId('pty-line-input').fill('echo VITE_PROXY_PTY_OK');
      await page.getByTestId('pty-line-send-btn').click();
      await expect(page.getByTestId('pty-output-buffer')).toContainText('VITE_PROXY_PTY_OK', {
        timeout: 15_000,
      });

      await page.getByTestId('pty-disconnect-btn').click();
      await expect(page.getByTestId('pty-conn-badge')).toContainText(/Disconnected|未连接/, {
        timeout: 10_000,
      });
    } finally {
      if (siteId) {
        await devApiJSON('DELETE', `/api/sites/${siteId}`).catch(() => {});
      }
      await devApiJSON('PUT', '/api/opsec', { enabled: true }).catch(() => {});
      await target.stop();
    }
  });
});
