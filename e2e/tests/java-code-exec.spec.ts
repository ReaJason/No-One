import { expect, test, type Page } from '@playwright/test';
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
const REAL_JAVAGEN_DIR = process.env.NOONE_JAVAGEN_DIR || path.join(REPO_ROOT, 'build', 'javagen');

const JVM_TIMEOUT = 30_000;
const DIALOG_TIMEOUT = 30_000;

const MULTI_CLASS_SNIPPET = [
  'package demo;',
  'class Helper { public static String greet() { return "jar-e2e-ok"; } }',
  'public class Multi { public String toString() { return Helper.greet(); } }',
].join('\n');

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

public class E2ENNEPServer extends ClassLoader {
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
        Class cls = new E2ENNEPServer().loadConn(connBytes);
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
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-java-exec-'));
  const srcFile = path.join(tmpDir, 'E2ENNEPServer.java');
  fs.writeFileSync(srcFile, REAL_NNEP_SERVER_JAVA, 'utf8');
  execFileSync(JAVAC_BIN, ['-d', tmpDir, srcFile], { stdio: 'pipe' });

  const proc = spawn(
    JAVA_BIN,
    [
      '-Dnon.secret.e2e.prop=e2e-sysprop-noise',
      '-cp',
      tmpDir,
      'E2ENNEPServer',
      CONNECTOR_CLASS,
      pskHex,
    ],
    {
      stdio: ['ignore', 'pipe', 'pipe'],
      env: {
        ...process.env,
        AWS_ACCESS_KEY_ID: 'AKIAE2EPLAIN999',
        NON_SECRET_E2E_ENV: 'e2e-procenv-noise',
      },
    }
  );
  let stderr = '';
  proc.stderr?.on('data', (chunk) => {
    stderr += String(chunk);
  });

  const port = await new Promise<string>((resolve, reject) => {
    const timer = setTimeout(
      () => reject(new Error(`Java target timed out waiting for READY. stderr:\n${stderr}`)),
      15_000
    );
    let buf = '';
    proc.stdout?.on('data', (chunk) => {
      buf += String(chunk);
      const match = buf.match(/READY:(\d+)/);
      if (match) {
        clearTimeout(timer);
        resolve(match[1]);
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

async function confirmAndProceed(page: Page, timeout = DIALOG_TIMEOUT): Promise<void> {
  const dialog = page.getByTestId('java-exec-confirm-dialog');
  await expect(dialog).toBeVisible({ timeout });
  await page.getByTestId('java-exec-confirm-proceed').click();
  await expect(dialog).toBeHidden({ timeout });
}

test.describe('Java Code Execution Workbench Phase 1-4 E2E', () => {
  let server: HeadlessServerHandle;
  let javaProc: ChildProcess | null = null;
  let javaTmpDir = '';

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-java-exec-e2e-', {
      env: {
        NOONE_JAVAGEN_DIR: REAL_JAVAGEN_DIR,
      },
    });
  });

  test.afterEach(async () => {
    await stopChildProcess(javaProc);
    javaProc = null;
    if (javaTmpDir) {
      fs.rmSync(javaTmpDir, { recursive: true, force: true });
      javaTmpDir = '';
    }
    if (server) {
      await server.stop();
    }
  });

  test('exercises phases 1-4 end-to-end: bytecode/snippet, JAR, JNA, native helper, and offline history replay', async ({
    page,
  }) => {
    test.skip(
      !fs.existsSync(JAVAC_BIN) ||
        !fs.existsSync(CONNECTOR_CLASS) ||
        !fs.existsSync(path.join(REAL_JAVAGEN_DIR, 'javagen-cli.jar')),
      'requires local JDK, NoOneConnector.class, and build/javagen'
    );

    const pskHex = '42'.repeat(32);
    const target = await startJavaTarget(pskHex);
    javaProc = target.proc;
    javaTmpDir = target.tmpDir;

    const token = await fetchSessionToken(server.baseURL);
    const headers = {
      'Content-Type': 'application/json',
      'X-NoOne-Token': token,
    };

    // Create a Java site paired to the real JVM target
    const createJavaRes = await fetch(`${server.baseURL}/api/sites`, {
      method: 'POST',
      headers,
      body: JSON.stringify({
        name: 'E2E Java Exec',
        runtime: 'java',
        endpoint: target.endpoint,
        psk_hex: pskHex,
        traffic_profile_id: 'nnep-http-raw-v1',
      }),
    });
    expect(createJavaRes.status).toBe(201);
    const javaSite = ((await createJavaRes.json()) as { site: { id: string } }).site;

    // Connect the Java site so live workspace tools (site-nav-java-exec) are enabled
    const connectJavaRes = await fetch(`${server.baseURL}/api/sites/${javaSite.id}/connect`, {
      method: 'POST',
      headers,
      body: JSON.stringify({}),
    });
    expect(connectJavaRes.status).toBe(200);

    // Create a non-Java site to confirm tab is hidden on non-Java runtimes
    const createNodeRes = await fetch(`${server.baseURL}/api/sites`, {
      method: 'POST',
      headers,
      body: JSON.stringify({
        name: 'E2E Non-Java',
        runtime: 'nodejs',
      }),
    });
    expect(createNodeRes.status).toBe(201);
    const nodeSite = ((await createNodeRes.json()) as { site: { id: string } }).site;

    // 1. Non-Java site hides Runtime group and keeps Extensions (Plugins) at bottom with ⌘9;
    // Java site renders 4 sidebar groups in order (Core -> Network & Recon -> Runtime -> Extensions) with Plugins at bottom.
    await page.goto(`${server.baseURL}/sites/${nodeSite.id}`);
    await expect(page.getByTestId('site-nav-diagnostics')).toBeVisible();
    await expect(page.getByTestId('site-nav-group-runtime')).toHaveCount(0);
    await expect(page.getByTestId('site-nav-java-exec')).toHaveCount(0);
    await expect(
      page.getByTestId('site-nav-group-extensions').getByTestId('site-nav-plugins')
    ).toHaveAttribute('aria-keyshortcuts', /^(Meta|Control)\+9$/);
    const nodeGroupIds = await page
      .locator('[data-testid^="site-nav-group-"]')
      .evaluateAll((els) => els.map((el) => el.getAttribute('data-testid')));
    expect(nodeGroupIds).toEqual([
      'site-nav-group-core',
      'site-nav-group-network',
      'site-nav-group-extensions',
    ]);

    await page.goto(`${server.baseURL}/sites/${javaSite.id}`);
    const navBtn = page.getByTestId('site-nav-group-runtime').getByTestId('site-nav-java-exec');
    await expect(navBtn).toBeVisible();
    const javaGroupIds = await page
      .locator('[data-testid^="site-nav-group-"]')
      .evaluateAll((els) => els.map((el) => el.getAttribute('data-testid')));
    expect(javaGroupIds).toEqual([
      'site-nav-group-core',
      'site-nav-group-network',
      'site-nav-group-runtime',
      'site-nav-group-extensions',
    ]);
    await expect(
      page.getByTestId('site-nav-group-network').getByTestId('site-nav-recon')
    ).toHaveAttribute('aria-keyshortcuts', /^(Meta|Control)\+8$/);
    await expect(
      page.getByTestId('site-nav-group-runtime').getByTestId('site-nav-container')
    ).toHaveAttribute('aria-keyshortcuts', /^(Meta|Control)\+9$/);
    await expect(navBtn).not.toHaveAttribute('aria-keyshortcuts');
    await expect(page.getByTestId('site-nav-java-inspector')).not.toHaveAttribute(
      'aria-keyshortcuts'
    );
    await expect(
      page.getByTestId('site-nav-group-extensions').getByTestId('site-nav-plugins')
    ).not.toHaveAttribute('aria-keyshortcuts');
    await navBtn.click();
    await expect(navBtn).toHaveAttribute('aria-current', 'page');
    const view = page.getByTestId('java-exec-view');
    await expect(view).toBeVisible();
    const pageErrors: string[] = [];
    page.on('pageerror', (err) => pageErrors.push(err.message));

    // Consolidated 3 primary tabs: Java Exec (code), JAR Dependencies (jar), Native & FFI (native),
    // with environment probing consolidated exclusively into System Diagnostics (zero duplicate probe buttons here).
    for (const tabId of ['java-exec-tab-code', 'java-exec-tab-jar', 'java-exec-tab-native']) {
      await expect(page.getByTestId(tabId)).toBeVisible();
    }
    await expect(page.getByTestId('java-exec-probe-btn')).toHaveCount(0);
    await expect(page.getByTestId('java-exec-details-btn')).toHaveCount(0);

    // 2. Deep-link ?tab=java_exec&panel=snippet&action=probe maps legacy panel=snippet -> code and cleans &action=
    await page.goto(
      `${server.baseURL}/sites/${javaSite.id}?tab=java_exec&panel=snippet&action=probe`
    );
    await expect(page.getByTestId('java-exec-code-panel')).toBeVisible();
    await expect.poll(() => new URL(page.url()).searchParams.get('action')).toBeNull();
    await expect(page.getByTestId('java-exec-probe-btn')).toHaveCount(0);
    await expect(page.getByTestId('java-exec-details-btn')).toHaveCount(0);

    // 3a. Smart auto-mode snippet with stdout/stderr capture & bytecode inspect handoff
    await page
      .getByTestId('java-exec-code-editor')
      .fill('System.out.println("e2e-stdout-line");\nreturn "e2e-snippet-ok-99";');
    await page.getByTestId('java-exec-code-run-btn').click();
    await expect(page.getByTestId('java-exec-code-result')).toContainText('e2e-snippet-ok-99', {
      timeout: JVM_TIMEOUT,
    });
    await expect(page.getByTestId('java-exec-result-stdout')).toContainText('e2e-stdout-line');
    await expect(page.getByTestId('java-exec-status-strip')).toHaveCount(0);
    if (process.env.NOONE_E2E_SCREENSHOT_DIR) {
      await page.screenshot({
        path: path.join(process.env.NOONE_E2E_SCREENSHOT_DIR, 'java-exec-workbench.png'),
        fullPage: false,
      });
    }

    // Switch compiled artifact into inline Bytecode mode and run
    await page.getByTestId('java-exec-inspect-bytecode-btn').click();
    await expect(page.getByTestId('java-exec-bytecode-payload')).toBeVisible();
    await page.getByTestId('java-exec-code-run-btn').click();
    await expect(page.getByTestId('java-exec-code-result')).toContainText('e2e-snippet-ok-99', {
      timeout: JVM_TIMEOUT,
    });

    // 3b. Multi-class snippet runs directly in auto mode AND can be mounted as an in-memory JAR without modal friction
    await page.getByTestId('java-exec-code-mode-source').click();
    await page.getByTestId('java-exec-code-editor').fill(MULTI_CLASS_SNIPPET);
    await page.getByTestId('java-exec-code-run-btn').click();
    await expect(page.getByTestId('java-exec-code-result')).toContainText('jar-e2e-ok', {
      timeout: JVM_TIMEOUT,
    });

    await page.getByTestId('java-exec-code-compile-btn').click();
    await expect(page.getByTestId('java-exec-mount-jar-btn')).toBeVisible({
      timeout: JVM_TIMEOUT,
    });
    await page.getByTestId('java-exec-mount-jar-btn').click();
    await expect(page.getByTestId('java-exec-tab-jar')).toContainText('1', {
      timeout: JVM_TIMEOUT,
    });
    await page.getByTestId('java-exec-tab-jar').click();
    const jarPanel = page.getByTestId('java-exec-jar-panel');
    await expect(jarPanel).toBeVisible();
    const jarHandles = page.locator('[data-testid^="jar-handle-"]');
    await expect(jarHandles).toHaveCount(1, { timeout: JVM_TIMEOUT });

    await page.getByTestId('jar-list-classes-btn').click();
    await expect(
      jarPanel.getByTestId('jar-class-item').filter({ hasText: 'demo.Multi' })
    ).toBeVisible({
      timeout: JVM_TIMEOUT,
    });
    await page.getByTestId('jar-invoke-class').fill('demo.Multi');
    await page.getByTestId('jar-invoke-method').fill('toString');
    await page.getByTestId('jar-invoke-btn').click();
    await expect(page.getByTestId('jar-invoke-result')).toContainText('jar-e2e-ok', {
      timeout: JVM_TIMEOUT,
    });
    await expect(page.getByTestId('java-exec-status-strip')).toHaveCount(0);

    await page.locator('[data-testid^="jar-unload-"]').first().click();
    await expect(page.locator('[data-testid^="jar-handle-"]')).toHaveCount(0, {
      timeout: JVM_TIMEOUT,
    });

    // 3c. Save as Scripted Plugin -> execute via PluginSchemaForm in PluginsView
    await page.getByTestId('java-exec-tab-code').click();
    await page.getByTestId('java-exec-code-editor').fill('return "scripted:" + params.get("tag");');
    await page.getByTestId('java-exec-save-script-plugin-btn').click();
    await expect(page.getByTestId('java-exec-save-script-dialog')).toBeVisible();
    await page.getByTestId('java-exec-script-name-input').fill('E2E Scripted Echo');
    await page.getByTestId('java-exec-script-add-param-btn').click();
    const paramRow = page.getByTestId('java-exec-script-param-row-0');
    await paramRow.locator('input').nth(0).fill('tag');
    await paramRow.locator('input').nth(1).fill('Tag');
    await page.getByTestId('java-exec-script-save-submit').click();
    await expect(page.getByTestId('java-exec-save-script-dialog')).toBeHidden();

    await page.getByTestId('site-nav-plugins').click();
    await expect(page.getByTestId('plugins-scripted-list')).toBeVisible();
    await page.locator('[data-testid^="scripted-plugin-"]').first().click();
    await page.getByTestId('plugin-schema-input-tag').fill('alpha');
    await page.getByTestId('plugin-execute-btn').click();
    await expect(page.getByTestId('plugin-scripted-result-value')).toContainText('scripted:alpha', {
      timeout: JVM_TIMEOUT,
    });
    // Verify SQLite persistence across reload without relying on localStorage
    await page.evaluate(() => window.localStorage.removeItem('noone:java_scripted_plugins:v1'));
    await page.goto(`${server.baseURL}/sites/${javaSite.id}?tab=plugins`);
    await expect(page.getByTestId('plugins-scripted-list')).toBeVisible({ timeout: JVM_TIMEOUT });
    await expect(page.locator('[data-testid^="scripted-plugin-"]').first()).toContainText(
      'E2E Scripted Echo',
      { timeout: JVM_TIMEOUT }
    );
    await page.getByTestId('site-nav-java-exec').click();

    // 4. Native & FFI -> C-ABI (JNA) one-shot call_once (auto-install + strlen("hello") == 5, zero confirmation friction)
    await page.getByTestId('java-exec-tab-native').click();
    await expect(page.getByTestId('java-exec-native-workbench')).toBeVisible();
    await expect(page.getByTestId('java-exec-jna-panel')).toBeVisible();
    const jnaLibrary = process.platform === 'win32' ? 'msvcrt' : 'c';
    await page.getByTestId('jna-call-once-library').fill(jnaLibrary);
    await page.getByTestId('jna-call-once-symbol').fill('strlen');
    await page.getByTestId('jna-call-once-return-type').selectOption('int32');
    await page.getByTestId('jna-call-once-add-arg-btn').click();
    await page.getByTestId('jna-call-once-arg-type-0').selectOption('string');
    await page.getByTestId('jna-call-once-arg-val-0').fill('hello');
    await page.getByTestId('jna-call-once-btn').click();
    await expect(page.getByTestId('jna-call-once-return-value')).toContainText('5', {
      timeout: JVM_TIMEOUT,
    });

    // 5. Native & FFI -> Shellcode helper verification (no duplicate native-probe-btn), isolated shellcode, and in_process checkbox-gated confirmation
    await page.getByTestId('native-tab-shellcode').click();
    const nativePanel = page.getByTestId('java-exec-native-panel');
    await expect(nativePanel).toBeVisible();
    await expect(page.getByTestId('native-probe-btn')).toHaveCount(0);
    await page.getByTestId('native-verify-helper-btn').click();
    await expect(nativePanel).toContainText('HELPER_OK', { timeout: JVM_TIMEOUT });

    const shellcode = process.arch === 'arm64' ? '40058052c0035fd6' : 'b82a000000c3';
    await page.getByTestId('native-payload-input').fill(shellcode);
    await page.getByTestId('native-run-shellcode-btn').click();
    await confirmAndProceed(page);
    const nativeOut = page.getByTestId('native-helper-output');
    await expect(nativeOut).toContainText(/"exit_code":\s*"42"/, { timeout: JVM_TIMEOUT });
    await expect(page.getByTestId('native-crash-badge')).toHaveCount(0);

    await page.getByTestId('native-mode-inproc').click();
    await page.getByTestId('native-run-shellcode-btn').click();
    const inprocDialog = page.getByTestId('java-exec-confirm-dialog');
    await expect(inprocDialog).toBeVisible();
    const inprocProceed = page.getByTestId('java-exec-confirm-proceed');
    await expect(inprocProceed).toBeDisabled();
    const inprocCheckbox = page.getByTestId('java-exec-confirm-checkbox');
    await expect(inprocCheckbox).toBeVisible();
    await inprocCheckbox.click();
    await expect(inprocProceed).toBeEnabled();
    await inprocDialog.getByRole('button', { name: /cancel|取消/i }).click();
    await expect(inprocDialog).toBeHidden();
    await expect(page.getByTestId('java-exec-error-banner')).toHaveCount(0);

    // 5b. Secrets & Redis -> JVM Memory Secrets Harvester filters out systemProperties/systemEnvironment noise,
    // preserves targeted cloud AK/SK extraction, keeps Value column wide, and honors empty category selection.
    await page.getByTestId('java-exec-tab-secrets').click();
    const secretsPanel = page.getByTestId('java-exec-secrets-panel');
    await expect(secretsPanel).toBeVisible();
    await page.getByTestId('java-exec-secrets-scan-btn').click();
    const firstSecretRow = page.getByTestId('java-exec-secret-row-0');
    await expect(firstSecretRow).toBeVisible({ timeout: JVM_TIMEOUT });
    await expect(secretsPanel).toContainText('AKIAE2EPLAIN999');
    await expect(secretsPanel).toContainText('cloud_aksk');
    await expect(secretsPanel).not.toContainText('e2e-sysprop-noise');
    await expect(secretsPanel).not.toContainText('e2e-procenv-noise');
    await expect(secretsPanel).not.toContainText('systemProperties');
    await expect(secretsPanel).not.toContainText('systemEnvironment');
    await expect(secretsPanel).not.toContainText('java.vendor.url.bug');
    const valueCellBox = await firstSecretRow.locator('td').nth(2).boundingBox();
    expect(valueCellBox?.width ?? 0).toBeGreaterThanOrEqual(180);

    for (const cat of ['env', 'config_center', 'jwt', 'session', 'cloud_aksk', 'redis']) {
      await page.getByTestId(`java-exec-secrets-cat-${cat}`).click();
    }
    await expect(page.getByTestId('java-exec-secret-row-0')).toHaveCount(0);
    await expect(page.getByTestId('java-exec-secrets-scan-btn')).toBeDisabled();
    await page.getByTestId('java-exec-secrets-cat-cloud_aksk').click();
    await expect(page.getByTestId('java-exec-secret-row-0')).toContainText('AKIAE2EPLAIN999');
    await expect(page.getByTestId('java-exec-secrets-scan-btn')).toBeEnabled();

    // 6. Collapsible append-only History & Run Log drawer + zero delete/clear controls + offline cached replay
    await page.getByTestId('java-exec-history-toggle-btn').click();
    const historyPanel = page.getByTestId('java-exec-history-panel');
    await expect(historyPanel).toBeVisible();
    const historyList = page.getByTestId('java-exec-history-list');
    const historyCount = await historyList.locator('li').count();
    expect(historyCount).toBeGreaterThanOrEqual(8);
    await expect(historyPanel.getByRole('button', { name: /delete|clear|删除|清空/i })).toHaveCount(
      0
    );

    await stopChildProcess(javaProc);
    javaProc = null;
    const offlineJavaExecPosts: string[] = [];
    const onOfflineRequest = (req: { method: () => string; url: () => string }) => {
      if (req.method() === 'POST' && req.url().includes(`/api/sites/${javaSite.id}/java-exec/`)) {
        offlineJavaExecPosts.push(`${req.method()} ${req.url()}`);
      }
    };
    page.on('request', onOfflineRequest);
    try {
      await page.goto(
        `${server.baseURL}/sites/${javaSite.id}?tab=java_exec&panel=history&mode=cached`
      );
      await expect(page.getByTestId('java-exec-offline-banner')).toBeVisible();
      await expect(page.getByTestId('site-nav-java-exec-cache-count')).toBeVisible();
      await expect(page.getByTestId('java-exec-probe-btn')).toHaveCount(0);
      if (
        !(await page
          .getByTestId('java-exec-history-panel')
          .isVisible()
          .catch(() => false))
      ) {
        await page.getByTestId('java-exec-history-toggle-btn').click();
      }
      await expect(page.getByTestId('java-exec-history-list').locator('li').first()).toBeVisible();

      // Controls across Code, JAR, and Native tabs are disabled in offline cached mode
      await page.getByTestId('java-exec-tab-code').click();
      await expect(page.getByTestId('java-exec-code-editor')).toBeDisabled();
      await expect(page.getByTestId('java-exec-code-compile-btn')).toBeDisabled();
      await expect(page.getByTestId('java-exec-code-run-btn')).toBeDisabled();

      await page.getByTestId('java-exec-tab-native').click();
      await expect(page.getByTestId('jna-call-once-library')).toBeDisabled();
      await expect(page.getByTestId('jna-call-once-btn')).toBeDisabled();

      await page.getByTestId('java-exec-tab-secrets').click();
      await expect(page.getByTestId('java-exec-secrets-scan-btn')).toBeDisabled();

      await page.goto(
        `${server.baseURL}/sites/${javaSite.id}?tab=java_exec&action=jar_list&mode=cached`
      );
      await expect(page.getByTestId('java-exec-jar-panel')).toBeVisible();
      await expect.poll(() => new URL(page.url()).searchParams.get('action')).toBeNull();
      expect(new URL(page.url()).searchParams.get('panel')).toBe('jar');
      expect(new URL(page.url()).searchParams.get('mode')).toBe('cached');
      await expect(page.getByTestId('jar-mode-memory')).toBeDisabled();
      await expect(page.getByTestId('jar-load-btn')).toBeDisabled();
      await expect(page.getByTestId('jar-invoke-btn')).toBeDisabled();
      expect(offlineJavaExecPosts).toEqual([]);
      expect(pageErrors).toEqual([]);
    } finally {
      page.off('request', onOfflineRequest);
    }
  });
});
