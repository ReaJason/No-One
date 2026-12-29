import { expect, test } from '@playwright/test';
import http from 'node:http';
import type { AddressInfo } from 'node:net';

import { installClipboardSpy, readCopiedText, seedClipboardText } from './helpers/clipboard';
import { startSpawnedNodeTarget, type SpawnedNodeTarget } from './helpers/nodeMiddleware';
import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import {
  ensureAdvancedOptionsExpanded,
  openGenerator,
  selectWizardRuntime,
} from './helpers/siteWizard';

let wsA: HeadlessServerHandle | null = null;
let wsB: HeadlessServerHandle | null = null;
let nodeTarget: SpawnedNodeTarget | null = null;

test.beforeAll(async () => {
  [wsA, wsB] = await Promise.all([
    startHeadlessServer('noone-share-wsA-', { env: { NOONE_LOG_STDERR: '0' } }),
    startHeadlessServer('noone-share-wsB-', { env: { NOONE_LOG_STDERR: '0' } }),
  ]);
});

test.afterAll(async () => {
  await nodeTarget?.stop();
  nodeTarget = null;
  await Promise.all([wsA?.stop(), wsB?.stop()]);
  wsA = null;
  wsB = null;
});

test('Team member shares live site link from Workspace A and teammate imports & connects in Workspace B', async ({
  browser,
  browserName,
}) => {
  if (!wsA || !wsB) throw new Error('workspaces not initialized');

  const ctxA = await browser.newContext();
  const ctxB = await browser.newContext();
  if (browserName === 'chromium') {
    await ctxA.grantPermissions(['clipboard-read', 'clipboard-write']);
    await ctxB.grantPermissions(['clipboard-read', 'clipboard-write']);
  }

  await installClipboardSpy(ctxA);
  await installClipboardSpy(ctxB);
  const pageA = await ctxA.newPage();
  const pageB = await ctxB.newPage();

  const errorsA: string[] = [];
  const errorsB: string[] = [];
  pageA.on('pageerror', (e) => errorsA.push(e.message));
  pageB.on('pageerror', (e) => errorsB.push(e.message));

  try {
    await pageA.goto(wsA.baseURL);
    await expect(pageA.getByTestId('empty-sites-hint')).toBeVisible();
    await expect(pageA.getByTestId('open-import-site-btn')).toBeVisible();

    await openGenerator(pageA);
    await selectWizardRuntime(pageA, 'nodejs');

    const previewResPromise = pageA.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await pageA.getByTestId('builtin-generate-btn').click();
    const previewRes = await previewResPromise;
    expect(previewRes.ok()).toBeTruthy();
    const previewBody = (await previewRes.json()) as { script: { content: string } };

    nodeTarget = await startSpawnedNodeTarget(previewBody.script.content, {
      prefix: 'noone-share-node-',
    });

    await pageA.getByTestId('generator-pair-site-btn').click();
    await expect(pageA.getByTestId('create-site-modal')).toBeVisible();

    await pageA.getByTestId('create-site-endpoint').fill(nodeTarget.url);
    await pageA.getByTestId('create-site-name').fill('Shared-Node-Prod');
    await ensureAdvancedOptionsExpanded(pageA);
    await pageA.getByTestId('create-site-proxy').fill('http://127.0.0.1:19999');

    const createResPromise = pageA.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await pageA.getByTestId('create-site-submit').click();
    const createRes = await createResPromise;
    expect(createRes.ok()).toBeTruthy();
    const createdSite = ((await createRes.json()) as { site: { id: string } }).site;

    await pageA.goto(wsA.baseURL);
    await expect(pageA.getByTestId(`site-row-${createdSite.id}`)).toBeVisible();
    await pageA.getByTestId(`site-actions-menu-${createdSite.id}`).click();
    await pageA.getByTestId(`share-site-${createdSite.id}`).click();

    await expect.poll(() => readCopiedText(pageA)).toMatch(/^noone:\/\/site\/v1\/[A-Za-z0-9_-]+$/);
    const linkWithLoopbackProxy = await readCopiedText(pageA);

    await expect(pageA.getByTestId('toast-copy-share-without-proxy-btn')).toBeVisible();
    await pageA.getByTestId('toast-copy-share-without-proxy-btn').click();
    await expect
      .poll(async () => {
        const current = await readCopiedText(pageA);
        return current !== linkWithLoopbackProxy && current.startsWith('noone://site/v1/');
      })
      .toBe(true);
    const linkWithoutProxy = await readCopiedText(pageA);

    await pageB.goto(wsB.baseURL);
    await expect(pageB.getByTestId('empty-sites-hint')).toBeVisible();
    await expect(pageB.getByTestId('open-import-site-btn')).toBeVisible();
    await pageB.getByTestId('open-create-site-btn').click();
    await expect(pageB.getByTestId('create-site-modal')).toBeVisible();
    await pageB.getByTestId('create-site-switch-import-btn').click();
    await expect(pageB.getByTestId('import-site-modal')).toBeVisible();

    await pageB
      .getByTestId('import-site-textarea')
      .fill(`Hey teammate, hop onto this node:\n${linkWithLoopbackProxy}\nLet me know when done!`);

    await expect(pageB.getByTestId('import-preview-item-0')).toBeVisible();
    await expect(pageB.getByTestId('import-preview-item-0')).toContainText('Shared-Node-Prod');
    await expect(pageB.getByTestId('import-site-proxy-mode')).toBeVisible();

    await pageB.getByTestId('import-site-proxy-mode').selectOption('clear');
    await pageB.getByTestId('import-site-name-input').fill('Imported-Node-Prod');

    const popupPromise = pageB.waitForEvent('popup');
    await pageB.getByTestId('import-site-submit-enter-btn').click();
    const workspacePageB = await popupPromise;
    workspacePageB.on('pageerror', (e) => errorsB.push(e.message));

    await expect(workspacePageB).toHaveURL(/\/sites\/site_/);
    await expect(workspacePageB.getByTestId('site-connection-trigger')).toBeVisible();
    await expect(workspacePageB.getByTestId('collect-snapshot-btn')).toBeVisible({
      timeout: 15_000,
    });
    await expect(workspacePageB.getByTestId('snapshot-detail-panel')).toBeVisible({
      timeout: 15_000,
    });

    await workspacePageB.getByTestId('site-connection-trigger').click();
    await expect(workspacePageB.getByTestId('site-connection-popover')).toBeVisible();
    await workspacePageB.getByTestId('workspace-share-site-btn').click();
    await expect
      .poll(() => readCopiedText(workspacePageB))
      .toMatch(/^noone:\/\/site\/v1\/[A-Za-z0-9_-]+$/);
    await workspacePageB.close();

    await pageB.goto(wsB.baseURL);
    await expect(pageB.getByTestId('sites-table')).toContainText('Imported-Node-Prod');
    await pageB.getByTestId('open-import-site-btn').first().click();
    await expect(pageB.getByTestId('import-site-modal')).toBeVisible();

    await seedClipboardText(pageB, linkWithoutProxy);
    await pageB.getByTestId('import-site-paste-btn').click();
    await expect(pageB.getByTestId('import-site-textarea')).toHaveValue(linkWithoutProxy);
    await expect(pageB.getByTestId('import-conflict-badge-0')).toBeVisible();
    await expect(pageB.getByTestId('import-site-conflict-policy')).toHaveValue('update_existing');

    await pageB.getByTestId('import-site-submit-btn').click();
    await expect(pageB.getByTestId('import-site-modal')).toBeHidden();

    await expect(pageB.locator('[data-testid^="site-row-"]')).toHaveCount(1);
    await expect(pageB.getByTestId('sites-table')).toContainText('Shared-Node-Prod');

    expect(errorsA).toEqual([]);
    expect(errorsB).toEqual([]);
  } finally {
    await ctxA.close();
    await ctxB.close();
  }
});

test('Desktop runtime bridges handle clipboard read/write, native save exports, notifications, and dirty editor close guard', async ({
  browser,
}) => {
  const wsDesktop = await startHeadlessServer('noone-share-desktop-clip-', {
    env: { NOONE_LOG_STDERR: '0' },
  });

  const sampleTrafficProfile = JSON.stringify({
    name: 'Desktop Clipboard Profile',
    request: {
      method: 'POST',
      carrier: { type: 'raw_body' },
      encoding: 'base64',
      encryption: 'aes_gcm',
    },
    response: {
      carrier: { type: 'raw_body' },
      encoding: 'base64',
      encryption: 'aes_gcm',
    },
  });

  let proxyServer: http.Server | null = null;
  let ctx: Awaited<ReturnType<typeof browser.newContext>> | null = null;
  let desktopNodeTarget: SpawnedNodeTarget | null = null;

  try {
    const wsURL = new URL(wsDesktop.baseURL);
    const wsHTML = await (await fetch(wsDesktop.baseURL)).text();
    const tokenMatch = wsHTML.match(/<meta name="noone-token" content="([^"]+)"/);
    if (!tokenMatch?.[1]) throw new Error('failed to extract desktop test session token');
    const sessionToken = tokenMatch[1];

    const previewRes = await fetch(`${wsDesktop.baseURL}/api/scripts/preview`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-NoOne-Token': sessionToken,
      },
      body: JSON.stringify({ runtime: 'nodejs' }),
    });
    expect(previewRes.ok).toBeTruthy();
    const previewBody = (await previewRes.json()) as {
      draft_id: string;
      script: { content: string };
    };
    desktopNodeTarget = await startSpawnedNodeTarget(previewBody.script.content, {
      prefix: 'noone-desktop-bridge-node-',
    });

    const createRes = await fetch(`${wsDesktop.baseURL}/api/sites`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-NoOne-Token': sessionToken,
      },
      body: JSON.stringify({
        name: 'Desktop-Bridge-Node',
        runtime: 'nodejs',
        endpoint: desktopNodeTarget.url,
        draft_id: previewBody.draft_id,
      }),
    });
    expect(createRes.ok).toBeTruthy();
    const created = (await createRes.json()) as { site: { id: string } };
    const siteId = created.site.id;

    let desktopClipboardText = '';
    let desktopClipboardReadHits = 0;
    let desktopClipboardWriteHits = 0;
    const savedFiles: Array<{ filename: string; content: string; encoding: string }> = [];
    const closeGuardUpdates: Array<{
      siteId: string;
      dirty: boolean;
      title?: string;
      detail?: string;
    }> = [];

    proxyServer = http.createServer((req, res) => {
      if (req.url === '/api/desktop/clipboard' && req.method === 'GET') {
        if (req.headers['x-noone-token'] !== sessionToken) {
          res.writeHead(401, { 'Content-Type': 'application/json' });
          res.end(JSON.stringify({ error_code: 'unauthorized', error_message: 'unauthorized' }));
          return;
        }
        desktopClipboardReadHits += 1;
        res.writeHead(200, {
          'Content-Type': 'application/json',
          'Cache-Control': 'no-store',
        });
        res.end(JSON.stringify({ text: desktopClipboardText }));
        return;
      }

      if (req.url === '/api/desktop/clipboard' && req.method === 'POST') {
        const chunks: Buffer[] = [];
        req.on('data', (chunk: Buffer) => chunks.push(chunk));
        req.on('end', () => {
          if (req.headers['x-noone-token'] !== sessionToken) {
            res.writeHead(401, { 'Content-Type': 'application/json' });
            res.end(JSON.stringify({ error_code: 'unauthorized', error_message: 'unauthorized' }));
            return;
          }
          const body = JSON.parse(Buffer.concat(chunks).toString('utf8')) as { text?: string };
          desktopClipboardText = body.text ?? '';
          desktopClipboardWriteHits += 1;
          res.writeHead(200, {
            'Content-Type': 'application/json',
            'Cache-Control': 'no-store',
          });
          res.end(JSON.stringify({ ok: true }));
        });
        return;
      }

      if (req.url === '/api/desktop/save-file' && req.method === 'POST') {
        const chunks: Buffer[] = [];
        req.on('data', (chunk: Buffer) => chunks.push(chunk));
        req.on('end', () => {
          const body = JSON.parse(Buffer.concat(chunks).toString('utf8')) as {
            filename: string;
            content: string;
            encoding: string;
          };
          savedFiles.push(body);
          res.writeHead(200, {
            'Content-Type': 'application/json',
            'Cache-Control': 'no-store',
          });
          res.end(JSON.stringify({ saved: true, canceled: false, path: `/tmp/${body.filename}` }));
        });
        return;
      }

      const closeGuardMatch = req.url?.match(/^\/api\/windows\/site\/([^/]+)\/close-guard$/);
      if (closeGuardMatch && req.method === 'PUT') {
        const chunks: Buffer[] = [];
        req.on('data', (chunk: Buffer) => chunks.push(chunk));
        req.on('end', () => {
          const body = JSON.parse(Buffer.concat(chunks).toString('utf8')) as {
            dirty: boolean;
            title?: string;
            detail?: string;
          };
          closeGuardUpdates.push({
            siteId: decodeURIComponent(closeGuardMatch[1]),
            ...body,
          });
          res.writeHead(200, { 'Content-Type': 'application/json' });
          res.end(JSON.stringify({ ok: true, mode: 'desktop', dirty: body.dirty }));
        });
        return;
      }

      if (req.url === '/api/workspace' && req.method === 'GET') {
        const upstream = http.request(
          {
            hostname: wsURL.hostname,
            port: wsURL.port,
            path: req.url,
            method: req.method,
            headers: {
              ...req.headers,
              host: wsURL.host,
            },
          },
          (upRes) => {
            const chunks: Buffer[] = [];
            upRes.on('data', (chunk: Buffer) => chunks.push(chunk));
            upRes.on('end', () => {
              const wsBody = JSON.parse(Buffer.concat(chunks).toString('utf8')) as Record<
                string,
                unknown
              >;
              wsBody.desktop_mode = true;
              wsBody.native_save_dialog = true;
              wsBody.native_clipboard = true;
              wsBody.native_notifications = true;
              const encoded = JSON.stringify(wsBody);
              res.writeHead(200, { 'Content-Type': 'application/json' });
              res.end(encoded);
            });
          }
        );
        upstream.end();
        return;
      }

      const upstream = http.request(
        {
          hostname: wsURL.hostname,
          port: wsURL.port,
          path: req.url,
          method: req.method,
          headers: {
            ...req.headers,
            host: wsURL.host,
          },
        },
        (upRes) => {
          res.writeHead(upRes.statusCode || 502, upRes.headers);
          upRes.pipe(res);
        }
      );
      upstream.on('error', (err) => {
        res.writeHead(502, { 'Content-Type': 'text/plain' });
        res.end(err.message);
      });
      req.pipe(upstream);
    });

    const activeProxy = proxyServer;
    await new Promise<void>((resolve) => activeProxy.listen(0, '127.0.0.1', () => resolve()));
    const proxyPort = (activeProxy.address() as AddressInfo).port;
    const proxyBaseURL = `http://127.0.0.1:${proxyPort}`;

    ctx = await browser.newContext();
    await ctx.addInitScript((tok: string) => {
      Object.defineProperty(window, '__NOONE__', {
        value: Object.freeze({ apiBaseURL: '', token: tok }),
        writable: false,
      });
      const probe = { browserReadCalls: 0, browserWriteCalls: 0 };
      (
        window as unknown as {
          __clipboardProbe: { browserReadCalls: number; browserWriteCalls: number };
        }
      ).__clipboardProbe = probe;
      const readText = async () => {
        probe.browserReadCalls += 1;
        throw new DOMException(
          'WKWebView secondary paste prompt should not run',
          'NotAllowedError'
        );
      };
      const writeText = async () => {
        probe.browserWriteCalls += 1;
        throw new DOMException('Browser clipboard write should not run', 'NotAllowedError');
      };
      try {
        Object.defineProperty(navigator, 'clipboard', {
          configurable: true,
          value: { readText, writeText },
        });
      } catch {
        if (navigator.clipboard) {
          navigator.clipboard.readText = readText;
          navigator.clipboard.writeText = writeText;
        }
      }
    }, sessionToken);

    const page = await ctx.newPage();
    const pageErrors: string[] = [];
    page.on('pageerror', (e) => pageErrors.push(e.message));

    await page.goto(proxyBaseURL);
    await expect(page.getByTestId(`site-row-${siteId}`)).toBeVisible();

    await page.getByTestId('notification-bell-btn').click();
    await expect(page.getByTestId('notification-desktop-status')).toBeVisible();
    await page.keyboard.press('Escape');

    await page.getByTestId(`site-actions-menu-${siteId}`).click();
    await page.getByTestId(`share-site-${siteId}`).click();
    await expect.poll(() => desktopClipboardWriteHits).toBe(1);
    expect(desktopClipboardText).toMatch(/^noone:\/\/site\/v1\/[A-Za-z0-9_-]+$/);
    const copiedShareLink = desktopClipboardText;

    await page.getByTestId('open-import-site-btn').first().click();
    await expect(page.getByTestId('import-site-modal')).toBeVisible();
    await page.getByTestId('import-site-paste-btn').click();
    await expect(page.getByTestId('import-site-textarea')).toHaveValue(copiedShareLink);
    await expect(page.getByTestId('import-preview-item-0')).toBeVisible();
    expect(desktopClipboardReadHits).toBe(1);

    await page.keyboard.press('Escape');
    await expect(page.getByTestId('import-site-unsaved-modal')).toBeVisible();
    await page.getByTestId('import-site-unsaved-discard-btn').click();
    await expect(page.getByTestId('import-site-modal')).toHaveCount(0);

    await page.getByTestId(`site-select-${siteId}`).click();
    await page.getByTestId('sites-bulk-export-btn').click();
    await expect.poll(() => savedFiles.length).toBe(1);
    expect(savedFiles[0].filename).toMatch(/^noone-sites-\d{4}-\d{2}-\d{2}\.json$/);
    expect(JSON.parse(savedFiles[0].content).sites[0].id).toBe(siteId);

    desktopClipboardText = sampleTrafficProfile;
    await page.getByTestId('nav-traffic-profiles').click();
    await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
    await page.getByTestId('tp-library-import-btn').click();
    await expect(page.getByTestId('tp-import-modal')).toBeVisible();
    await page.getByTestId('tp-import-paste-btn').click();
    await expect(page.getByTestId('tp-import-textarea')).toHaveValue(sampleTrafficProfile);
    await expect(page.getByTestId('tp-import-preview-section')).toBeVisible();
    expect(desktopClipboardReadHits).toBe(2);

    await page.goto(`${proxyBaseURL}/sites/${encodeURIComponent(siteId)}`);
    await expect(page.getByTestId('snapshot-detail-panel')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('diag-export-json-btn').click();
    await expect.poll(() => savedFiles.length).toBe(2);
    expect(savedFiles[1].filename).toMatch(/^Desktop-Bridge-Node-.*\.json$/);

    await page.getByTestId('site-nav-files').click();
    await expect(page.getByTestId('fs-new-file-btn')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('fs-new-file-btn').click();
    await page.getByTestId('fs-new-file-path').fill('desktop_guard_test.txt');
    await page.getByTestId('fs-new-file-content').fill('initial-content');
    await page.getByTestId('fs-new-file-submit').click();
    await expect(page.getByTestId('fs-name-btn-desktop_guard_test.txt')).toBeVisible({
      timeout: 15_000,
    });
    await page.getByTestId('fs-name-btn-desktop_guard_test.txt').click();
    await page.getByTestId('fs-edit-btn').click();
    await page.getByTestId('fs-editor-textarea').fill('unsaved-edit-for-close-guard');
    await expect(page.getByTestId('fs-editor-dirty-badge')).toBeVisible();
    await expect
      .poll(() => closeGuardUpdates.some((u) => u.siteId === siteId && u.dirty))
      .toBe(true);
    const activeGuard = closeGuardUpdates.find((u) => u.siteId === siteId && u.dirty);
    expect(activeGuard?.detail || '').toContain('desktop_guard_test.txt');

    await page.getByTestId('fs-save-edit-btn').click();
    await expect(page.getByTestId('fs-editor-dirty-badge')).toHaveCount(0);
    await expect
      .poll(() => {
        const last = closeGuardUpdates[closeGuardUpdates.length - 1];
        return last?.siteId === siteId && !last.dirty;
      })
      .toBe(true);

    const clipboardProbe = await page.evaluate(
      () =>
        (
          window as unknown as {
            __clipboardProbe?: { browserReadCalls: number; browserWriteCalls: number };
          }
        ).__clipboardProbe
    );
    expect(clipboardProbe).toEqual({ browserReadCalls: 0, browserWriteCalls: 0 });
    expect(pageErrors).toEqual([]);
  } finally {
    await ctx?.close();
    if (proxyServer) {
      const closingProxy = proxyServer;
      closingProxy.closeAllConnections();
      await new Promise<void>((resolve) => closingProxy.close(() => resolve()));
    }
    await desktopNodeTarget?.stop();
    await wsDesktop.stop();
  }
});
