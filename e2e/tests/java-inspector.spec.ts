import { expect, test } from '@playwright/test';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import {
  REPO_ROOT,
  startHeadlessServer,
  stopChildProcess,
  type HeadlessServerHandle,
} from './helpers/server';

function resolveJdkHome(): string {
  const candidates = [
    process.env.NOONE_TEST_JAVA_HOME || '',
    process.env.JAVA_HOME || '',
    process.env.JDK8_HOME || '',
    '/Library/Java/JavaVirtualMachines/zulu-17.jdk/Contents/Home',
  ];
  try {
    const javacCmd = process.platform === 'win32' ? 'where' : 'which';
    const out = execFileSync(javacCmd, ['javac'], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    })
      .trim()
      .split(/\r?\n/)[0];
    if (out) {
      const real = fs.realpathSync(out);
      candidates.push(path.dirname(path.dirname(real)));
    }
  } catch {
    // fallback to explicit candidates
  }
  const javacExe = process.platform === 'win32' ? 'javac.exe' : 'javac';
  const javaExe = process.platform === 'win32' ? 'java.exe' : 'java';
  for (const dir of candidates) {
    if (!dir) continue;
    if (
      fs.existsSync(path.join(dir, 'bin', javacExe)) &&
      fs.existsSync(path.join(dir, 'bin', javaExe))
    ) {
      return dir;
    }
  }
  return '';
}

const JDK_HOME = resolveJdkHome();
const JAVAC_BIN = JDK_HOME
  ? path.join(JDK_HOME, 'bin', process.platform === 'win32' ? 'javac.exe' : 'javac')
  : '';
const JAVA_BIN = JDK_HOME
  ? path.join(JDK_HOME, 'bin', process.platform === 'win32' ? 'java.exe' : 'java')
  : '';
const CONNECTOR_CLASS = path.join(REPO_ROOT, 'internal', 'assets', 'dist', 'NoOneConnector.class');

const REAL_NNEP_SERVER_JAVA = `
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

public class E2EInspectorServer extends ClassLoader {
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
        Class cls = new E2EInspectorServer().loadConn(connBytes);
        Constructor ctor = cls.getConstructor(new Class[]{byte[].class});
        final Object connector = ctor.newInstance(new Object[]{psk});

        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/nnep", new HttpHandler() {
            public void handle(HttpExchange ex) throws IOException {
                byte[] req = readAll(ex.getRequestBody());
                byte[][] holder = new byte[1][];
                int now = (int) (System.currentTimeMillis() / 1000L);
                boolean ok = connector.equals(new Object[]{"frame", req, holder, Integer.valueOf(now)});
                byte[] resp = holder[0];
                if (!ok || resp == null) {
                    ex.sendResponseHeaders(400, -1);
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

async function startJavaTarget(pskHex: string): Promise<{
  endpoint: string;
  proc: ChildProcess;
  tmpDir: string;
}> {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-java-insp-'));
  const srcFile = path.join(tmpDir, 'E2EInspectorServer.java');
  fs.writeFileSync(srcFile, REAL_NNEP_SERVER_JAVA, 'utf8');
  execFileSync(JAVAC_BIN, ['-d', tmpDir, srcFile], { stdio: 'pipe' });

  const proc = spawn(JAVA_BIN, ['-cp', tmpDir, 'E2EInspectorServer', CONNECTOR_CLASS, pskHex], {
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  let stderr = '';
  proc.stderr?.on('data', (chunk) => {
    stderr += String(chunk);
  });

  const port = await new Promise<string>((resolve, reject) => {
    const timer = setTimeout(
      () => reject(new Error(`Java target timed out. stderr:\n${stderr}`)),
      15_000
    );
    proc.stdout?.on('data', (chunk) => {
      const m = String(chunk).match(/READY:(\d+)/);
      if (m) {
        clearTimeout(timer);
        resolve(m[1]);
      }
    });
    proc.once('exit', (code) => {
      clearTimeout(timer);
      reject(new Error(`Java target exited early (${code}). stderr:\n${stderr}`));
    });
  });

  return { endpoint: `http://127.0.0.1:${port}/nnep`, proc, tmpDir };
}

async function fetchSessionToken(baseURL: string): Promise<string> {
  const html = await (await fetch(baseURL)).text();
  const token = html.match(/name="noone-token" content="([^"]+)"/)?.[1];
  if (!token) throw new Error('headless server did not expose a session token');
  return token;
}

test('Java Inspector workbench: probe, threads, classloader handoff, heap confirm, offline replay & non-Java guard', async ({
  page,
}) => {
  test.setTimeout(120_000);
  if (!fs.existsSync(JAVAC_BIN) || !fs.existsSync(CONNECTOR_CLASS)) {
    test.skip(true, 'JDK or NoOneConnector.class unavailable');
  }

  let server: HeadlessServerHandle | null = null;
  let target: { endpoint: string; proc: ChildProcess; tmpDir: string } | null = null;

  try {
    server = await startHeadlessServer('noone-java-inspector-e2e-');
    const token = await fetchSessionToken(server.baseURL);
    const apiHeaders = {
      'Content-Type': 'application/json',
      'X-NoOne-Token': token,
    };

    // Create a PHP site to verify sidebar hidden + direct URL unsupported-runtime empty state.
    const phpRes = await fetch(`${server.baseURL}/api/sites`, {
      method: 'POST',
      headers: apiHeaders,
      body: JSON.stringify({ name: 'PHP-Guard', runtime: 'php' }),
    });
    expect(phpRes.ok).toBe(true);
    const { site: phpSite } = (await phpRes.json()) as { site: { id: string } };

    // Create a live Java site paired to the real JVM target.
    const pskHex = '57'.repeat(32);
    target = await startJavaTarget(pskHex);
    const createRes = await fetch(`${server.baseURL}/api/sites`, {
      method: 'POST',
      headers: apiHeaders,
      body: JSON.stringify({
        name: 'Java-Inspector-E2E',
        runtime: 'java',
        endpoint: target.endpoint,
        psk_hex: pskHex,
        traffic_profile_id: 'nnep-http-raw-v1',
      }),
    });
    expect(createRes.ok).toBe(true);
    const { site } = (await createRes.json()) as { site: { id: string } };

    const connRes = await fetch(`${server.baseURL}/api/sites/${site.id}/connect`, {
      method: 'POST',
      headers: apiHeaders,
    });
    expect(connRes.ok).toBe(true);

    // 1. Non-Java site hides nav item & shows unsupported-runtime empty state on direct URL.
    await page.goto(`${server.baseURL}/sites/${phpSite.id}?tab=java_inspector&mode=cached`);
    await expect(page.getByTestId('site-nav-java-inspector')).toHaveCount(0);
    await expect(page.getByTestId('java-inspector-unsupported-runtime')).toBeVisible();

    // 2. Java site: open Inspector, verify probe summary card.
    await page.goto(`${server.baseURL}/sites/${site.id}?tab=java_inspector`);
    await expect(page.getByTestId('site-nav-java-inspector')).toBeVisible();
    await expect(page.getByTestId('java-inspector-view')).toBeVisible();
    await expect(page.getByTestId('ji-runtime-summary')).toContainText(/\d+\.\d+/);

    // 3. Shortcut verification: mod+8 opens container, mod+9 opens plugins, mod+j returns to inspector.
    const mod = process.platform === 'darwin' ? 'Meta' : 'Control';
    await page.keyboard.press(`${mod}+8`);
    await expect(page.getByTestId('site-nav-container')).toHaveAttribute('aria-current', 'page');
    await page.keyboard.press(`${mod}+9`);
    await expect(page.getByTestId('site-nav-plugins')).toHaveAttribute('aria-current', 'page');
    await page.keyboard.press(`${mod}+j`);
    await expect(page.getByTestId('site-nav-java-inspector')).toHaveAttribute('aria-current', 'page');

    // 4. Threads list & row stack inspection.
    await page.getByTestId('ji-threads-run-btn').click();
    const firstThread = page.getByTestId('ji-thread-row').first();
    await expect(firstThread).toBeVisible();
    await firstThread.click();
    await expect(page.getByTestId('ji-thread-detail')).toBeVisible();

    // 5. Objects panel: discover roots and run bounded search.
    await page.getByTestId('ji-nav-objects').click();
    await page.getByTestId('ji-objects-roots-btn').click();
    await expect(page.getByTestId('ji-panel-objects')).toBeVisible();
    await page.getByTestId('ji-objects-search-btn').click();
    await expect(page.getByTestId('ji-object-inspect-pane')).toBeVisible();

    // 6. ClassLoaders tree & handoff to Classes with loader_id prefilled + class search.
    await page.getByTestId('ji-nav-classloaders').click();
    await page.getByTestId('ji-classloaders-run-btn').click();
    const firstLoader = page.getByTestId('ji-cl-row').first();
    await expect(firstLoader).toBeVisible();
    await firstLoader.click();
    await page.getByTestId('ji-cl-handoff-classes').click();
    await expect(page.getByTestId('ji-classes-loader-input')).not.toHaveValue('');
    await page.getByTestId('ji-classes-loader-input').fill('');
    await page.getByTestId('ji-panel-classes').locator('input').first().fill('E2EInspectorServer');
    await page.getByTestId('ji-classes-search-btn').click();
    await expect(page.getByTestId('ji-panel-classes')).toContainText('E2EInspectorServer');

    // 7. Heap info, histogram confirmation, and HPROF dump confirmation + Files handoff.
    await page.getByTestId('ji-nav-heap').click();
    await page.getByTestId('ji-heap-info-btn').click();
    await expect(page.getByTestId('ji-panel-heap')).toContainText(/MB|KB|B/);
    await page.getByTestId('ji-heap-hist-btn').click();
    await expect(page.getByTestId('ji-heap-confirm-dialog')).toBeVisible();
    await page.getByTestId('ji-heap-confirm-btn').click();
    await expect(page.getByTestId('ji-panel-heap')).toContainText(/java\.lang\./);
    await page.getByTestId('ji-heap-dump-btn').click();
    await expect(page.getByTestId('ji-heap-confirm-dialog')).toBeVisible();
    await page.getByTestId('ji-heap-confirm-btn').click();
    await expect(page.getByTestId('ji-heap-open-files-btn')).toBeVisible();
    await expect(page.getByTestId('ji-history-item').first()).toBeVisible();

    // 8. Plugins tab declarative schema form for java.memory_dump.
    await page.getByTestId('site-nav-plugins').click();
    await expect(page.getByTestId('plugins-view')).toBeVisible();
    await page.getByTestId('extension-plugin-java.memory_dump').click();
    await expect(page.getByTestId('plugin-form-java.memory_dump')).toBeVisible();

    // 9. Stop target JVM and verify offline cached mode replay & cache count badge.
    await stopChildProcess(target.proc);
    fs.rmSync(target.tmpDir, { recursive: true, force: true });
    target = null;
    await page.goto(`${server.baseURL}/sites/${site.id}?tab=java_inspector&mode=cached`);
    await expect(page.getByTestId('site-nav-java-inspector-cache-count')).toBeVisible();
    await expect(page.getByTestId('ji-offline-banner')).toBeVisible();
    await page.getByTestId('ji-history-item').first().click();
    await expect(page.getByTestId('ji-history-item').first()).toBeVisible();
  } finally {
    if (target) {
      await stopChildProcess(target.proc);
      fs.rmSync(target.tmpDir, { recursive: true, force: true });
    }
    if (server) {
      await server.stop();
    }
  }
});
