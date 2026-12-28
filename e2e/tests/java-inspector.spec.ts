import { expect, test } from '@playwright/test';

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

test('Java Inspector workbench: 4 auto-loading views, CFR decompile, static fields, presets, heap, deduplicated plugins & offline replay', async ({
  page,
}) => {
  test.setTimeout(120_000);
  test.skip(!hasJavaTargetPrereqs(), 'JDK, NoOneConnector.class, or build/javagen unavailable');

  let server: HeadlessServerHandle | null = null;
  let target: JavaNnepTargetHandle | null = null;
  const pageErrors: string[] = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  try {
    server = await startHeadlessServer('noone-java-inspector-e2e-', {
      env: { NOONE_JAVAGEN_DIR: REAL_JAVAGEN_DIR },
    });
    const client = await createSessionClient(server.baseURL);

    const phpRes = await client.json<{ site: { id: string } }>('POST', '/api/sites', {
      name: 'PHP-Guard',
      runtime: 'php',
    });
    expect(phpRes.ok).toBe(true);
    const phpSite = phpRes.data.site;

    const pskHex = '57'.repeat(32);
    target = await startJavaNnepTarget(pskHex, {
      className: 'E2EInspectorServer',
      extraStaticDecl:
        'public static final String E2E_STATIC_MARKER = "inspector-static-plaintext";',
    });
    const createRes = await client.json<{ site: { id: string } }>('POST', '/api/sites', {
      name: 'Java-Inspector-E2E',
      runtime: 'java',
      endpoint: target.endpoint,
      psk_hex: pskHex,
      traffic_profile_id: 'nnep-http-raw-v1',
    });
    expect(createRes.ok).toBe(true);
    const { site } = createRes.data;

    const connRes = await client.raw('POST', `/api/sites/${site.id}/connect`);
    expect(connRes.ok).toBe(true);

    const collectRes = await client.json('POST', `/api/sites/${site.id}/collect`, {
      scope: 'full',
    });
    expect(collectRes.ok).toBe(true);

    // 1. Non-Java site hides Runtime group & shows unsupported-runtime empty state on direct URL, with Plugins at bottom.
    await page.goto(`${server.baseURL}/sites/${phpSite.id}?tab=java_inspector&mode=cached`);
    await expect(page.getByTestId('site-nav-group-runtime')).toHaveCount(0);
    await expect(page.getByTestId('site-nav-java-inspector')).toHaveCount(0);
    await expect(
      page.getByTestId('site-nav-group-extensions').getByTestId('site-nav-plugins')
    ).toBeVisible();
    await expect(page.getByTestId('java-inspector-unsupported-runtime')).toBeVisible();

    // 1b. System Diagnostics owns JVM environment & introspection probing (shown under Capabilities tab).
    await page.goto(`${server.baseURL}/sites/${site.id}?tab=diagnostics`);
    await expect(page.getByTestId('diag-tab-caps')).toBeVisible({ timeout: 20_000 });
    await page.getByTestId('diag-tab-caps').click();
    await expect(page.getByTestId('diag-cap-group-jvm-introspection')).toBeVisible({
      timeout: 20_000,
    });

    // 2. Java site: open Inspector, verify clean single-row 4-view navigation without duplicate probe buttons/popovers.
    await page.goto(`${server.baseURL}/sites/${site.id}?tab=java_inspector`);
    await expect(page.getByTestId('site-nav-java-inspector')).toBeVisible();
    await expect(page.getByTestId('java-inspector-view')).toBeVisible();
    await expect(page.getByTestId('ji-probe-btn')).toHaveCount(0);
    await expect(page.getByTestId('ji-runtime-summary')).toHaveCount(0);
    await expect(page.getByTestId('ji-capabilities-trigger')).toHaveCount(0);
    await expect(page.getByTestId('ji-history-drawer-btn')).toBeVisible();
    for (const navId of [
      'java-inspector-nav-classes',
      'java-inspector-nav-objects',
      'java-inspector-nav-threads',
      'java-inspector-nav-heap',
    ]) {
      await expect(page.getByTestId(navId)).toBeVisible();
    }

    // 3. Sidebar numeric-only shortcuts: mod+8 opens recon, mod+9 opens container, items 10+ (java_exec, java_inspector, bottom plugins) have no shortcut.
    await expect(page.getByTestId('site-nav-java-exec')).not.toHaveAttribute('aria-keyshortcuts');
    await expect(page.getByTestId('site-nav-java-inspector')).not.toHaveAttribute(
      'aria-keyshortcuts'
    );
    await expect(
      page.getByTestId('site-nav-group-extensions').getByTestId('site-nav-plugins')
    ).not.toHaveAttribute('aria-keyshortcuts');
    const mod = process.platform === 'darwin' ? 'Meta' : 'Control';
    await page.keyboard.press(`${mod}+8`);
    await expect(page.getByTestId('site-nav-recon')).toHaveAttribute('aria-current', 'page');
    await page.keyboard.press(`${mod}+9`);
    await expect(page.getByTestId('site-nav-container')).toHaveAttribute('aria-current', 'page');
    await page.getByTestId('site-nav-java-inspector').click();
    await expect(page.getByTestId('site-nav-java-inspector')).toHaveAttribute(
      'aria-current',
      'page'
    );

    // 4. Default Classes & Loaders view: ClassLoader tree auto-loads, loader filter binds directly,
    // class search + CFR inline decompile + safe static fields plaintext inspection.
    const firstLoader = page.getByTestId('ji-cl-row').first();
    await expect(firstLoader).toBeVisible({ timeout: 20_000 });
    await firstLoader.click();
    await expect(page.getByTestId('ji-classes-active-loader')).toBeVisible();
    await page.getByTestId('ji-cl-all-node').click();
    await page.getByTestId('ji-classes-pattern-input').fill('E2EInspectorServer');
    await page.getByTestId('ji-classes-search-btn').click();
    const targetClassRow = page
      .getByTestId('ji-class-row')
      .filter({ hasText: 'E2EInspectorServer' })
      .first();
    await expect(targetClassRow).toBeVisible({ timeout: 20_000 });
    await targetClassRow.click();
    await expect(page.getByTestId('ji-class-detail')).toBeVisible();

    await page.getByTestId('ji-class-tab-statics').click();
    await expect(page.getByTestId('ji-static-field-row-E2E_STATIC_MARKER')).toContainText(
      'inspector-static-plaintext',
      { timeout: 15_000 }
    );

    await page.getByTestId('ji-class-tab-decompile').click();
    await expect(page.getByTestId('ji-class-decompile-source')).toContainText(
      'E2EInspectorServer',
      { timeout: 30_000 }
    );
    await expect(page.getByText('Request is in flight.')).toHaveCount(0, { timeout: 10_000 });

    // J-08 & J-09: Tamper Compare tab is visible/mouse-clickable and unmodified class is not falsely flagged red tampered
    const tamperTab = page.getByTestId('ji-class-tab-tamper');
    await expect(tamperTab).toBeVisible();
    await tamperTab.click();
    await expect(page.getByTestId('ji-class-tamper-panel')).toBeVisible();
    await page.getByTestId('ji-class-tamper-check-btn').click();
    await expect(page.getByTestId('ji-class-tamper-panel')).not.toContainText(
      /Tampering detected|检测到篡改/i,
      { timeout: 25_000 }
    );

    // 5. Objects panel: roots auto-load into visual selector, presets visible, bounded search runs & live object handle handoff works.
    await page.getByTestId('java-inspector-nav-objects').click();
    await expect(page.getByTestId('ji-panel-objects')).toBeVisible();
    await expect(page.getByTestId('ji-objects-presets')).toBeVisible();
    await expect(page.getByTestId('ji-objects-root-select')).toBeVisible();
    await page.getByTestId('ji-objects-search-btn').click();
    await expect(page.getByTestId('ji-object-inspect-pane')).toBeVisible({ timeout: 20_000 });
    const constructBtn = page.getByTestId('ji-object-construct-call-btn');
    if (!(await constructBtn.isVisible().catch(() => false))) {
      await page.getByTestId('ji-object-hit-item').first().click();
    }
    await expect(constructBtn).toBeVisible({ timeout: 15_000 });
    await constructBtn.click();
    await expect(page.getByTestId('java-exec-object-handle-badge')).toBeVisible({
      timeout: 15_000,
    });
    await expect(page.getByTestId('java-exec-object-handle-badge')).toContainText('obj_');
    await page.getByTestId('java-exec-env-toggle').click();
    await expect(page.getByTestId('java-exec-object-handle-badge')).toHaveCount(1);
    await page
      .getByTestId('java-exec-code-editor')
      .fill('return target != null ? target.getClass().getName() + ":" + objectHandle : "null";');
    await page.getByTestId('java-exec-code-run-btn').click();
    await expect(page.getByTestId('java-exec-code-result')).toContainText(':obj_', {
      timeout: 30_000,
    });
    await page.getByTestId('site-nav-java-inspector').click();
    await expect(page.getByTestId('java-inspector-view')).toBeVisible();

    // 6. Threads panel: auto-loads threads, state filter pills visible, stack inspection works.
    await page.getByTestId('java-inspector-nav-threads').click();
    await expect(page.getByTestId('ji-panel-threads')).toBeVisible();
    await expect(page.getByTestId('ji-threads-state-pills')).toBeVisible();
    const firstThread = page.getByTestId('ji-thread-row').first();
    await expect(firstThread).toBeVisible({ timeout: 20_000 });
    await firstThread.click();
    await expect(page.getByTestId('ji-thread-detail')).toBeVisible();

    // 7. Heap panel: zero-pause heap info auto-loads, histogram confirm & HPROF dump dialog work.
    await page.getByTestId('java-inspector-nav-heap').click();
    await expect(page.getByTestId('ji-panel-heap')).toContainText(/MB|KB|B/, { timeout: 20_000 });
    await page.getByTestId('ji-heap-hist-btn').click();
    await expect(page.getByTestId('ji-heap-confirm-dialog')).toBeVisible();
    await page.getByTestId('ji-heap-confirm-btn').click();
    await expect(page.getByTestId('ji-panel-heap')).toContainText(/java\.lang\./, {
      timeout: 20_000,
    });
    await page.getByTestId('ji-heap-dump-btn').click();
    await expect(page.getByTestId('ji-heap-dump-dialog')).toBeVisible();
    await page.getByTestId('ji-heap-dump-confirm-btn').click();
    await expect(page.getByTestId('ji-heap-open-files-btn')).toBeVisible({ timeout: 25_000 });

    // Open collapsible History & Run Log drawer and verify persisted items.
    await page.getByTestId('ji-history-drawer-btn').click();
    await expect(page.getByTestId('ji-history-drawer')).toBeVisible();
    await expect(page.getByTestId('ji-history-item').first()).toBeVisible();

    // 8. Plugins tab deduplication: java.memory_dump & java.bytecode hidden, java.shiro_key schema form & 16-slot meter shown.
    await page.getByTestId('site-nav-plugins').click();
    await expect(page.getByTestId('plugins-view')).toBeVisible();
    await expect(page.getByTestId('plugins-cache-watermark')).toBeVisible();
    await expect(page.getByTestId('extension-plugin-java.memory_dump')).toHaveCount(0);
    await expect(page.getByTestId('extension-plugin-java.bytecode')).toHaveCount(0);
    await expect(page.getByTestId('extension-plugin-archive.pack')).toHaveCount(0);
    await page.getByTestId('extension-plugin-java.shiro_key').click();
    await expect(page.getByTestId('plugin-form-java.shiro_key')).toBeVisible();
    await page.getByTestId('plugin-schema-input-action').selectOption('set');
    await expect(page.getByTestId('plugin-shiro-generate-btn')).toBeVisible();

    await target.stop();
    target = null;
    await page.goto(`${server.baseURL}/sites/${site.id}?tab=java_inspector&mode=cached`);
    await expect(page.getByTestId('site-nav-java-inspector-cache-count')).toBeVisible();
    await expect(page.getByTestId('ji-offline-banner')).toBeVisible();
    if (
      !(await page
        .getByTestId('ji-history-drawer')
        .isVisible()
        .catch(() => false))
    ) {
      await page.getByTestId('ji-history-drawer-btn').click();
    }
    await expect(page.getByTestId('ji-history-item').first()).toBeVisible();
    await page.getByTestId('ji-history-item').first().click();
    expect(pageErrors).toEqual([]);
  } finally {
    if (target) {
      await target.stop();
    }
    if (server) {
      await server.stop();
    }
  }
});
