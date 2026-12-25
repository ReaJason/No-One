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
    const out = execFileSync(javacCmd, ['javac'], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] })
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
const JAVAC_BIN = JDK_HOME ? path.join(JDK_HOME, 'bin', process.platform === 'win32' ? 'javac.exe' : 'javac') : '';
const JAVA_BIN = JDK_HOME ? path.join(JDK_HOME, 'bin', process.platform === 'win32' ? 'java.exe' : 'java') : '';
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

  const proc = spawn(JAVA_BIN, ['-cp', tmpDir, 'E2ENNEPServer', CONNECTOR_CLASS, pskHex], {
    stdio: ['ignore', 'pipe', 'pipe'],
  });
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

    // 1. Non-Java site hides site-nav-java-exec; Java site shows it, preserves ⌘9 on plugins, and renders JavaExecView
    await page.goto(`${server.baseURL}/sites/${nodeSite.id}`);
    await expect(page.getByTestId('site-nav-diagnostics')).toBeVisible();
    await expect(page.getByTestId('site-nav-java-exec')).toHaveCount(0);

    await page.goto(`${server.baseURL}/sites/${javaSite.id}`);
    const navBtn = page.getByTestId('site-nav-java-exec');
    await expect(navBtn).toBeVisible();
    await expect(navBtn).toHaveAttribute('aria-keyshortcuts', 'Meta+Shift+E Control+Shift+E');
    await expect(page.getByTestId('site-nav-container')).toHaveAttribute(
      'aria-keyshortcuts',
      /^(Meta|Control)\+8$/
    );
    await expect(page.getByTestId('site-nav-plugins')).toHaveAttribute(
      'aria-keyshortcuts',
      /^(Meta|Control)\+9$/
    );
    await page.keyboard.press(process.platform === 'darwin' ? 'Meta+Digit9' : 'Control+Digit9');
    await expect(page.getByTestId('site-nav-plugins')).toHaveAttribute('aria-current', 'page');
    await page.keyboard.press(
      process.platform === 'darwin' ? 'Meta+Shift+KeyE' : 'Control+Shift+KeyE'
    );
    const view = page.getByTestId('java-exec-view');
    await expect(view).toBeVisible();
    const sidebarButtons = page.locator('[data-testid^="java-exec-panel-"]');
    await expect(sidebarButtons).toHaveCount(6);
    await expect(sidebarButtons.filter({ hasText: /P[234]/ })).toHaveCount(0);

    // 2. Deep-link ?tab=java_exec&panel=snippet&action=probe opens Snippet, cleans one-shot &action=, and auto-probes runtime
    await page.goto(`${server.baseURL}/sites/${javaSite.id}?tab=java_exec&panel=snippet&action=probe`);
    await expect(page.getByTestId('java-exec-snippet-panel')).toBeVisible();
    await expect(page.getByTestId('java-exec-panel-snippet')).toHaveAttribute(
      'aria-current',
      'page'
    );
    await expect
      .poll(() => new URL(page.url()).searchParams.get('action'))
      .toBeNull();
    expect(new URL(page.url()).searchParams.get('panel')).toBe('snippet');
    await expect(page.getByTestId('java-exec-status-strip')).toContainText(
      'java.code_exec.host@1.0.0',
      { timeout: JVM_TIMEOUT }
    );
    await expect(page.getByTestId('plugin-run-log-panel')).toBeVisible();
    const summaryStrip = view.locator('section').first();
    await expect(summaryStrip).toContainText(/Java\s+\d/);
    await expect(page.getByTestId('java-exec-summary-host')).toContainText(/host_[0-9a-f]+/);
    await expect(page.getByTestId('java-exec-summary-jna')).toContainText('JNA:');
    await expect(page.getByTestId('java-exec-summary-jars')).toContainText(/JARs:\s*\d+/);
    await expect(page.getByTestId('java-exec-summary-helper')).toContainText(
      /Helper:\s*(Ready|N\/A)/
    );

    // 3a. Snippet body compile & run, then hand off the single-class artifact to Bytecode
    await expect(page.getByTestId('java-exec-snippet-panel')).toBeVisible();
    await page.getByTestId('java-exec-snippet-editor').fill('return "e2e-snippet-ok-99";');
    await page.getByTestId('java-exec-snippet-run-btn').click();
    await expect(page.getByTestId('java-exec-snippet-result')).toContainText(
      'e2e-snippet-ok-99',
      { timeout: JVM_TIMEOUT }
    );
    await expect(page.getByTestId('java-exec-status-strip')).toContainText('java.snippet@1.0.0');
    await expect(page.getByTestId('java-exec-status-strip')).toContainText(
      'java.code_exec.snippet.runner'
    );

    await page.getByTestId('java-exec-send-to-bytecode-btn').click();
    await expect(page.getByTestId('java-exec-bytecode-form')).toBeVisible();
    await page.getByTestId('java-exec-bytecode-run-btn').click();
    await expect(page.getByTestId('java-exec-bytecode-result')).toContainText(
      'e2e-snippet-ok-99',
      { timeout: JVM_TIMEOUT }
    );

    // 3b. Multi-class class-mode snippet -> staged JAR -> memory mount -> list/invoke/unload
    await page.getByTestId('java-exec-panel-snippet').click();
    await page.getByTestId('java-exec-snippet-mode-class').click();
    await page.getByTestId('java-exec-snippet-editor').fill(MULTI_CLASS_SNIPPET);
    await page.getByTestId('java-exec-snippet-compile-btn').click();
    await expect(page.getByTestId('java-exec-stage-jar-btn')).toBeVisible({
      timeout: JVM_TIMEOUT,
    });

    await page.getByTestId('java-exec-stage-jar-btn').click();
    const jarPanel = page.getByTestId('java-exec-jar-panel');
    await expect(jarPanel).toBeVisible();
    await page.getByTestId('jar-load-staged-btn').click();
    await confirmAndProceed(page);
    const jarHandles = page.locator('[data-testid^="jar-handle-"]');
    await expect(jarHandles).toHaveCount(1, { timeout: JVM_TIMEOUT });

    await page.getByTestId('jar-list-classes-btn').click();
    await expect(
      jarPanel.getByRole('button', { name: 'demo.Multi', exact: true })
    ).toBeVisible({ timeout: JVM_TIMEOUT });
    await page.getByTestId('jar-invoke-class').fill('demo.Multi');
    await page.getByTestId('jar-invoke-method').fill('toString');
    await page.getByTestId('jar-invoke-btn').click();
    await expect(page.getByTestId('jar-invoke-result')).toContainText('jar-e2e-ok', {
      timeout: JVM_TIMEOUT,
    });
    await expect(page.getByTestId('java-exec-status-strip')).toContainText('java.jar@1.0.0');

    await page.locator('[data-testid^="jar-unload-"]').first().click();
    await confirmAndProceed(page);
    await expect(page.locator('[data-testid^="jar-handle-"]')).toHaveCount(0, {
      timeout: JVM_TIMEOUT,
    });

    // 4. JNA runtime install -> load C runtime -> strlen("hello") -> uninstall
    await page.getByTestId('java-exec-panel-jna').click();
    const jnaPanel = page.getByTestId('java-exec-jna-panel');
    await expect(jnaPanel).toBeVisible();
    await page.getByTestId('jna-install-btn').click();
    await expect(jnaPanel).toContainText('"status": "installed"', { timeout: JVM_TIMEOUT });

    const jnaLibrary = process.platform === 'win32' ? 'msvcrt' : 'c';
    await page.getByTestId('jna-library-input').fill(jnaLibrary);
    await page.getByTestId('jna-load-lib-btn').click();
    const jnaOut = page.getByTestId('jna-output');
    await expect(jnaOut).toContainText('"lib_id"', { timeout: JVM_TIMEOUT });

    await page.getByTestId('jna-symbol-input').fill('strlen');
    await expect(page.getByTestId('jna-get-fn-btn')).toBeEnabled();
    await page.getByTestId('jna-get-fn-btn').click();
    await expect(jnaOut).toContainText('"fn_id"', { timeout: JVM_TIMEOUT });

    await expect(page.getByTestId('jna-invoke-btn')).toBeEnabled();
    await page.getByTestId('jna-invoke-btn').click();
    await confirmAndProceed(page);
    await expect(jnaOut).toContainText(/"result":\s*"5"/, { timeout: JVM_TIMEOUT });

    await page.getByTestId('jna-uninstall-btn').click();
    await confirmAndProceed(page);
    await expect(jnaPanel).toContainText('not_installed', { timeout: JVM_TIMEOUT });

    // 5. Native helper verification, isolated shellcode, and in_process confirmation gating
    await page.getByTestId('java-exec-panel-native').click();
    const nativePanel = page.getByTestId('java-exec-native-panel');
    await expect(nativePanel).toBeVisible();
    await page.getByTestId('native-verify-helper-btn').click();
    await expect(nativePanel).toContainText('NNHP_OK', { timeout: JVM_TIMEOUT });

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

    // 6. Append-only history panel, filters, zero delete/clear controls, offline cached replay
    await page.getByTestId('java-exec-panel-history').click();
    const historyPanel = page.getByTestId('java-exec-history-panel');
    await expect(historyPanel).toBeVisible();
    for (const filterName of [
      'All Panels',
      'Bytecode',
      'Snippet',
      'JNA',
      'JAR',
      'Native',
      'Probe',
    ]) {
      await expect(
        historyPanel.getByRole('radio', { name: filterName, exact: true })
      ).toBeVisible();
    }
    const historyList = page.getByTestId('java-exec-history-list');
    // probe, snippet run, bytecode run, snippet compile, jar load/invoke/unload,
    // jna install/load_library/get_function/invoke/uninstall, native shellcode
    await expect(historyList.locator('li')).toHaveCount(13, { timeout: JVM_TIMEOUT });
    await expect(historyList).toContainText('Java Exec');
    await expect(
      historyPanel.getByRole('button', { name: /delete|clear|删除|清空/i })
    ).toHaveCount(0);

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
      await expect(page.getByTestId('site-nav-java-exec-cache-count')).toContainText('13');
      await expect(page.getByTestId('java-exec-probe-btn')).toBeDisabled();
      await expect(page.getByTestId('java-exec-history-list').locator('li')).toHaveCount(13);

      // History filters and detail selection remain interactive in offline cached mode
      await page
        .getByTestId('java-exec-history-panel')
        .getByRole('radio', { name: 'Snippet', exact: true })
        .click();
      await expect(page.getByTestId('java-exec-history-list').locator('li')).toHaveCount(2);
      await page
        .getByTestId('java-exec-history-panel')
        .getByRole('radio', { name: 'All Panels', exact: true })
        .click();
      await expect(page.getByTestId('java-exec-history-list').locator('li')).toHaveCount(13);

      // Every execution, probe, and form mutation control across all 5 execution panels is disabled
      await page.getByTestId('java-exec-panel-bytecode').click();
      await expect(page.getByTestId('java-exec-bytecode-file')).toBeDisabled();
      await expect(page.getByTestId('java-exec-bytecode-payload')).toBeDisabled();
      await expect(page.getByTestId('java-exec-bytecode-run-btn')).toBeDisabled();

      await page.getByTestId('java-exec-panel-snippet').click();
      await expect(page.getByTestId('java-exec-snippet-mode-body')).toBeDisabled();
      await expect(page.getByTestId('java-exec-snippet-mode-class')).toBeDisabled();
      await expect(page.getByTestId('java-exec-snippet-editor')).toBeDisabled();
      await expect(page.getByTestId('java-exec-snippet-target-release')).toBeDisabled();
      await expect(page.getByTestId('java-exec-snippet-compile-btn')).toBeDisabled();
      await expect(page.getByTestId('java-exec-snippet-run-btn')).toBeDisabled();

      await page.getByTestId('java-exec-panel-jna').click();
      await expect(page.getByTestId('jna-install-btn')).toBeDisabled();
      await expect(page.getByTestId('jna-status-btn')).toBeDisabled();
      await expect(page.getByTestId('jna-uninstall-btn')).toBeDisabled();
      await expect(page.getByTestId('jna-library-input')).toBeDisabled();
      await expect(page.getByTestId('jna-load-lib-btn')).toBeDisabled();
      await expect(page.getByTestId('jna-get-fn-btn')).toBeDisabled();
      await expect(page.getByTestId('jna-return-type-select')).toBeDisabled();
      await expect(page.getByTestId('jna-add-arg-btn')).toBeDisabled();
      await expect(page.getByTestId('jna-arg-type-0')).toBeDisabled();
      await expect(page.getByTestId('jna-remove-arg-0')).toBeDisabled();
      await expect(page.getByTestId('jna-invoke-btn')).toBeDisabled();

      await page.getByTestId('java-exec-panel-native').click();
      await expect(page.getByTestId('native-probe-btn')).toBeDisabled();
      await expect(page.getByTestId('native-verify-helper-btn')).toBeDisabled();
      await expect(page.getByTestId('native-tab-lib')).toBeDisabled();
      await expect(page.getByTestId('native-tab-shellcode')).toBeDisabled();
      await expect(page.getByTestId('native-tab-pe')).toBeDisabled();
      await expect(page.getByTestId('native-mode-helper')).toBeDisabled();
      await expect(page.getByTestId('native-mode-inproc')).toBeDisabled();
      await expect(page.getByTestId('native-fill-probe-btn')).toBeDisabled();
      await expect(page.getByTestId('native-payload-input')).toBeDisabled();
      await expect(page.getByTestId('native-run-shellcode-btn')).toBeDisabled();

      // Offline deep-link ?action=jar_list&mode=cached routes to JAR panel, strips one-shot action, and fires zero POSTs
      await page.goto(
        `${server.baseURL}/sites/${javaSite.id}?tab=java_exec&action=jar_list&mode=cached`
      );
      await expect(page.getByTestId('java-exec-jar-panel')).toBeVisible();
      await expect
        .poll(() => new URL(page.url()).searchParams.get('action'))
        .toBeNull();
      expect(new URL(page.url()).searchParams.get('panel')).toBe('jar');
      expect(new URL(page.url()).searchParams.get('mode')).toBe('cached');
      await expect(page.getByTestId('jar-mode-memory')).toBeDisabled();
      await expect(page.getByTestId('jar-mode-disk')).toBeDisabled();
      await expect(page.getByTestId('jar-memory-b64')).toBeDisabled();
      await expect(page.getByTestId('jar-load-btn')).toBeDisabled();
      await expect(page.getByTestId('jar-refresh-handles-btn')).toBeDisabled();
      await expect(page.getByTestId('jar-filter-input')).toBeDisabled();
      await expect(page.getByTestId('jar-list-classes-btn')).toBeDisabled();
      await expect(page.getByTestId('jar-invoke-class')).toBeDisabled();
      await expect(page.getByTestId('jar-invoke-method')).toBeDisabled();
      await expect(page.getByTestId('jar-invoke-btn')).toBeDisabled();
      await expect(page.getByTestId('jar-run-main-btn')).toBeDisabled();
      expect(offlineJavaExecPosts).toEqual([]);
    } finally {
      page.off('request', onOfflineRequest);
    }
  });
});
