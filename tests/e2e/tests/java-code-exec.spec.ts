import { expect, test, type Page } from '@playwright/test';

import {
  hasJavaTargetPrereqs,
  REAL_JAVAGEN_DIR,
  startJavaNnepTarget,
  type JavaNnepTargetHandle,
} from './helpers/javaTarget';
import {
  createSessionClient,
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';

const JVM_TIMEOUT = 30_000;
const DIALOG_TIMEOUT = 30_000;

const MULTI_CLASS_SNIPPET = [
  'package demo;',
  'class Helper { public static String greet() { return "jar-e2e-ok"; } }',
  'public class Multi { public String toString() { return Helper.greet(); } }',
].join('\n');

async function confirmAndProceed(page: Page, timeout = DIALOG_TIMEOUT): Promise<void> {
  const dialog = page.getByTestId('java-exec-confirm-dialog');
  await expect(dialog).toBeVisible({ timeout });
  await page.getByTestId('java-exec-confirm-proceed').click();
  await expect(dialog).toBeHidden({ timeout });
}

test.describe('Java Code Execution Workbench Phase 1-4 E2E', () => {
  let server: HeadlessServerHandle;
  let javaTarget: JavaNnepTargetHandle | null = null;

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-java-exec-e2e-', {
      env: {
        NOONE_JAVAGEN_DIR: REAL_JAVAGEN_DIR,
      },
    });
  });

  test.afterEach(async () => {
    await javaTarget?.stop();
    javaTarget = null;
    if (server) {
      await server.stop();
    }
  });

  test('exercises phases 1-4 end-to-end: bytecode/snippet, JAR, JNA, native helper, and offline history replay', async ({
    page,
  }) => {
    test.skip(
      !hasJavaTargetPrereqs(),
      'requires local JDK, NoOneConnector.class, and build/javagen'
    );

    const pskHex = '42'.repeat(32);
    javaTarget = await startJavaNnepTarget(pskHex, {
      className: 'E2ENNEPServer',
      jvmArgs: ['-Dnon.secret.e2e.prop=e2e-sysprop-noise'],
      env: {
        AWS_ACCESS_KEY_ID: 'AKIAE2EPLAIN999',
        NON_SECRET_E2E_ENV: 'e2e-procenv-noise',
      },
    });

    const client = await createSessionClient(server.baseURL);

    const createJavaRes = await client.json<{ site: { id: string } }>('POST', '/api/sites', {
      name: 'E2E Java Exec',
      runtime: 'java',
      endpoint: javaTarget.endpoint,
      psk_hex: pskHex,
      traffic_profile_id: 'nnep-http-raw-v1',
    });
    expect(createJavaRes.status).toBe(201);
    const javaSite = createJavaRes.data.site;

    const connectJavaRes = await client.json('POST', `/api/sites/${javaSite.id}/connect`, {});
    expect(connectJavaRes.status).toBe(200);

    const createNodeRes = await client.json<{ site: { id: string } }>('POST', '/api/sites', {
      name: 'E2E Non-Java',
      runtime: 'nodejs',
    });
    expect(createNodeRes.status).toBe(201);
    const nodeSite = createNodeRes.data.site;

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

    await javaTarget.stop();
    javaTarget = null;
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
