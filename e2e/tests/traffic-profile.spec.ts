import { test, expect, type BrowserContext, type Page } from '@playwright/test';
import { execFileSync, spawn, ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';

import {
  ensureAdvancedOptionsExpanded,
  openGenerator,
  selectWizardRuntime,
  switchEditSiteTab,
} from './helpers/siteWizard';

const REPO_ROOT = path.resolve(__dirname, '../..');

let serverProc: ChildProcess | null = null;
let connectorProc: ChildProcess | null = null;
let workspaceDir = '';
let tmpConnectorDir = '';
let baseURL = '';
let mcpPort = 0;

async function installClipboardSpy(ctx: BrowserContext) {
  await ctx.addInitScript(() => {
    const state = { lastCopied: '' };
    (window as unknown as { __copiedSpy: typeof state }).__copiedSpy = state;
    const origClipboard = navigator.clipboard;
    const writeText = async (text: string) => {
      state.lastCopied = text;
      if (origClipboard?.writeText) {
        try {
          await origClipboard.writeText(text);
        } catch {
          // Headless WebKit rejects OS clipboard writes without native window focus
        }
      }
    };
    const readText = async () => state.lastCopied;
    try {
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: { writeText, readText },
      });
    } catch {
      if (origClipboard) {
        origClipboard.writeText = writeText;
        origClipboard.readText = readText;
      }
    }
  });
}

async function readCopiedText(page: Page): Promise<string> {
  return page.evaluate(
    () =>
      (window as unknown as { __copiedSpy?: { lastCopied: string } }).__copiedSpy?.lastCopied || ''
  );
}

function getFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      if (!addr || typeof addr === 'string') {
        srv.close();
        reject(new Error('failed to allocate free port'));
        return;
      }
      const { port } = addr;
      srv.close(() => resolve(port));
    });
  });
}

async function waitForServer(url: string, timeoutMs = 15_000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const r = await fetch(`${url}/api/workspace`);
      if (r.ok) return;
    } catch {
      // Server not ready yet; retry until deadline.
    }
    await new Promise((res) => setTimeout(res, 150));
  }
  throw new Error(`Timed out waiting for NoOne server at ${url}`);
}

async function waitForTCP(port: number, timeoutMs = 10_000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const ok = await new Promise<boolean>((resolve) => {
      const sock = net.createConnection({ host: '127.0.0.1', port });
      sock.once('connect', () => {
        sock.destroy();
        resolve(true);
      });
      sock.once('error', () => resolve(false));
    });
    if (ok) return;
    await new Promise((res) => setTimeout(res, 100));
  }
  throw new Error(`Timed out waiting for TCP port ${port}`);
}

async function killProcess(proc: ChildProcess | null) {
  if (!proc) return;
  await new Promise<void>((resolve) => {
    const timer = setTimeout(() => {
      try {
        proc.kill('SIGKILL');
      } catch {
        // Process already exited before SIGKILL fallback.
      }
      resolve();
    }, 2000);
    proc.once('exit', () => {
      clearTimeout(timer);
      resolve();
    });
    try {
      proc.kill('SIGTERM');
    } catch {
      // Process already exited before SIGTERM.
      clearTimeout(timer);
      resolve();
    }
  });
}

test.beforeAll(async () => {
  const binPath = path.join(REPO_ROOT, 'bin', 'noone-desktop');
  if (!fs.existsSync(binPath)) {
    execFileSync('go', ['build', '-o', binPath, './cmd/noone-desktop'], {
      cwd: REPO_ROOT,
      env: { ...process.env, CGO_ENABLED: '0' },
      stdio: 'inherit',
    });
  }

  const httpPort = await getFreePort();
  mcpPort = await getFreePort();
  baseURL = `http://127.0.0.1:${httpPort}`;

  workspaceDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-tp-'));
  tmpConnectorDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-conn-'));
  serverProc = spawn(
    binPath,
    [
      '-headless',
      '-static-dir',
      path.join(REPO_ROOT, 'frontend', 'dist'),
      '-workspace',
      workspaceDir,
      '-http-addr',
      `127.0.0.1:${httpPort}`,
      '-mcp-addr',
      `127.0.0.1:${mcpPort}`,
    ],
    { cwd: REPO_ROOT, stdio: 'pipe' }
  );
  await waitForServer(baseURL);
});

test.afterAll(async () => {
  await killProcess(connectorProc);
  connectorProc = null;
  await killProcess(serverProc);
  serverProc = null;
  if (workspaceDir && fs.existsSync(workspaceDir)) {
    fs.rmSync(workspaceDir, { recursive: true, force: true });
  }
  if (tmpConnectorDir && fs.existsSync(tmpConnectorDir)) {
    fs.rmSync(tmpConnectorDir, { recursive: true, force: true });
  }
});

test('Traffic Profile full workflow: library CRUD, live Node.js connector handshake, drift two-step flow, MCP metadata & audit logs', async ({
  page,
}) => {
  const consoleErrors: string[] = [];
  const pageErrors: string[] = [];
  page.on('console', (msg) => {
    if (msg.type() === 'error') consoleErrors.push(msg.text());
  });
  page.on('pageerror', (err) => pageErrors.push(err.message));

  await installClipboardSpy(page.context());
  await page.goto(baseURL);
  await expect(page.getByTestId('nav-traffic-profiles')).toBeVisible();

  // 1. Traffic Profiles Library CRUD & dual-pane independent scrolling
  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();

  // Verify keyword search filter + clear button and independent left/right pane scrolling
  await page.getByTestId('tp-library-search-input').fill('soap');
  await expect(page.locator('[data-testid^="traffic-profile-card-"]')).toHaveCount(1);
  await expect(page.getByTestId('traffic-profile-card-nnep-soap-v1')).toBeVisible();
  await page.getByTestId('tp-library-search-clear').click();
  await expect(page.getByTestId('traffic-profile-card-nnep-json-api-v1')).toBeVisible();

  const scrollIsolation = await page.evaluate(async () => {
    const docEl = document.scrollingElement || document.documentElement;
    const listEl = document.querySelector<HTMLElement>('[data-testid="tp-library-scroll"]')!;
    const detailEl = document.querySelector<HTMLElement>('[data-testid="tp-detail-scroll"]')!;
    const detailHeader = document.querySelector<HTMLElement>('[data-testid="tp-detail-header"]')!;
    const headerTopBefore = detailHeader.getBoundingClientRect().top;

    detailEl.scrollTop = 320;
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
    const afterDetailScroll = {
      docScrollTop: docEl.scrollTop,
      listScrollTop: listEl.scrollTop,
      detailScrollTop: detailEl.scrollTop,
      headerTopAfter: detailHeader.getBoundingClientRect().top,
    };
    detailEl.scrollTop = 0;
    return { headerTopBefore, ...afterDetailScroll };
  });
  expect(scrollIsolation.docScrollTop).toBe(0);
  expect(scrollIsolation.listScrollTop).toBe(0);
  expect(scrollIsolation.detailScrollTop).toBeGreaterThan(0);
  expect(Math.abs(scrollIsolation.headerTopAfter - scrollIsolation.headerTopBefore)).toBeLessThan(
    1
  );

  // Select built-in JSON REST API Envelope (wire spec read-only, connection password editable)
  const jsonBuiltinCard = page.getByTestId('traffic-profile-card-nnep-json-api-v1');
  await expect(jsonBuiltinCard).toBeVisible();
  await jsonBuiltinCard.click();
  await expect(page.getByTestId('tp-library-save-btn')).toHaveCount(0);
  await expect(page.getByTestId('tp-library-delete-btn')).toHaveCount(0);
  await expect(page.getByTestId('tp-password-card')).toBeVisible();
  const initialProfilePw = await page.getByTestId('tp-password-input').inputValue();
  expect(initialProfilePw.length).toBeGreaterThanOrEqual(8);
  await page.getByTestId('tp-password-input').fill('e2e-json-profile-pass');
  const pwUpdateResp = page.waitForResponse(
    (r) =>
      r.url().endsWith('/api/traffic-profiles/nnep-json-api-v1/password') &&
      r.request().method() === 'PATCH'
  );
  await page.getByTestId('tp-save-password-btn').click();
  expect((await pwUpdateResp).ok()).toBeTruthy();
  await expect(page.getByTestId('tp-password-input')).toHaveValue('e2e-json-profile-pass');

  // Verify Burp-style split Request/Response HTTP workbench is visible side-by-side
  await expect(page.getByTestId('tp-burp-workbench')).toBeVisible();
  await expect(page.getByTestId('tp-http-request-pane')).toBeVisible();
  await expect(page.getByTestId('tp-http-response-pane')).toBeVisible();

  // Preview built-in JSON profile -> switches to Wire Packet Preview with JSON valid badge
  await page.getByTestId('tp-library-preview-btn').click();
  await expect(page.getByTestId('traffic-profile-preview-box')).toBeVisible();
  await expect(page.getByTestId('traffic-preview-request')).toBeVisible();
  await expect(page.getByTestId('traffic-preview-response')).toBeVisible();
  await expect(page.getByTestId('traffic-preview-json-badge')).toBeVisible();

  // Preview non-JSON profile (GET Header/Cookie Probe) -> 4 KiB human-readable & NO misleading JSON invalid badge
  await page.getByTestId('traffic-profile-card-nnep-get-header-v1').click();
  await page.getByTestId('tp-library-preview-btn').click();
  await expect(page.getByTestId('traffic-profile-preview-box')).toContainText('4 KiB');
  await expect(page.getByTestId('traffic-preview-json-badge')).toHaveCount(0);

  // Clone JSON profile via Burp workbench shortcut & edit Request/Response raw HTTP directly
  await jsonBuiltinCard.click();
  await page.getByTestId('tp-burp-clone-btn').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toBeVisible();
  await page.getByTestId('tp-library-dialog-name').fill('Blue Team Custom JSON');
  await page.getByTestId('tp-library-dialog-desc').fill('Custom profile created in E2E');
  await page.getByTestId('tp-library-dialog-submit').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toHaveCount(0);

  await expect(page.getByTestId('tp-http-request-editor')).toBeVisible();
  await page
    .getByTestId('tp-http-request-editor')
    .fill(
      [
        'POST /api/v2/sync HTTP/1.1',
        'Host: target.example',
        'Content-Type: application/json',
        'X-Api-Channel: burp-custom-v1',
        '',
        '{"burp_req":"{{payload}}"}',
      ].join('\n')
    );
  await page
    .getByTestId('tp-http-response-editor')
    .fill(
      [
        'HTTP/1.1 201 Created',
        'Content-Type: application/json',
        '',
        '{"burp_resp":"{{payload}}"}',
      ].join('\n')
    );
  await expect(page.getByTestId('tp-http-request-error')).toHaveCount(0);
  await expect(page.getByTestId('tp-http-response-error')).toHaveCount(0);
  await page.getByTestId('tp-library-preview-btn').click();
  await expect(page.getByTestId('traffic-preview-request')).toContainText('burp-custom-v1');
  await expect(page.getByTestId('traffic-preview-request')).toContainText('burp_req');
  await expect(page.getByTestId('traffic-preview-response')).toContainText('201');
  await expect(page.getByTestId('traffic-preview-response')).toContainText('burp_resp');
  await page.getByTestId('tp-http-tab-edit').click();

  // Verify uTLS / custom JA3 validation gating inside Traffic Profile editor
  await page.getByTestId('tp-tls-fingerprint').selectOption('custom');
  await expect(page.getByTestId('tp-tls-ja3')).toBeVisible();
  await expect(page.getByTestId('tp-tls-ja3-error')).toBeVisible();
  await expect(page.getByTestId('tp-library-save-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-library-preview-btn')).toBeDisabled();
  await page.getByTestId('tp-tls-ja3-tpl-chrome_133').click();
  await expect(page.getByTestId('tp-tls-ja3-error')).toHaveCount(0);
  await expect(page.getByTestId('tp-library-save-btn')).toBeEnabled();
  await expect(page.getByTestId('tp-library-preview-btn')).toBeEnabled();

  // Update custom profile name (PATCH)
  await expect(page.getByTestId('tp-library-edit-name')).toHaveValue('Blue Team Custom JSON');
  await page.getByTestId('tp-library-edit-name').fill('Blue Team JSON v2');
  await page.getByTestId('tp-library-save-btn').click();
  await expect(page.getByTestId('traffic-profiles-view')).toContainText('Blue Team JSON v2');

  // Verify encoding matrix constraints & invalid JSON guard inside library editor
  await page.getByTestId('tp-req-carrier').selectOption('form_field');
  await expect(page.getByTestId('tp-req-encoding-base64')).toBeDisabled();
  await page.getByTestId('tp-resp-carrier-header').click();
  await expect(page.getByTestId('tp-resp-encoding-raw')).toBeDisabled();
  await expect(page.getByTestId('tp-resp-encoding-base64')).toBeDisabled();

  await page.getByTestId('traffic-profile-mode-json').click();
  await page.getByTestId('traffic-profile-editor').fill('{ broken json');
  await expect(page.getByTestId('traffic-profile-mode-structured')).toBeDisabled();
  await expect(page.getByTestId('traffic-profile-json-error')).toBeVisible();
  await page.getByTestId('traffic-profile-json-reset-btn').click();
  await expect(page.getByTestId('traffic-profile-json-error')).toHaveCount(0);
  await expect(page.getByTestId('traffic-profile-mode-structured')).toBeEnabled();

  // Delete custom profile (DELETE)
  await page.getByTestId('tp-library-delete-btn').click();
  await expect(page.getByTestId('tp-library-delete-dialog')).toBeVisible();
  await page.getByTestId('tp-library-delete-confirm').click();
  await expect(page.getByTestId('traffic-profiles-view')).not.toContainText('Blue Team JSON v2');

  // Verify clipboard JSON export & interactive clipboard JSON import (builtin collision rename + custom update)
  await jsonBuiltinCard.click();
  await page.getByTestId('tp-library-export-btn').click();
  const copiedProfileRaw = await readCopiedText(page);
  const copiedProfileObj = JSON.parse(copiedProfileRaw) as {
    name: string;
    password?: string;
    request: { method: string };
  };
  expect(copiedProfileObj.name).toBe('JSON REST API Envelope');
  expect(copiedProfileObj.password).toBe('e2e-json-profile-pass');

  await page.getByTestId('tp-library-import-btn').click();
  await expect(page.getByTestId('tp-import-modal')).toBeVisible();
  await page.getByTestId('tp-import-paste-btn').click();
  await expect(page.getByTestId('tp-import-preview-section')).toBeVisible();
  await expect(page.getByTestId('tp-import-conflict-badge-0')).toBeVisible();
  await expect(page.getByTestId('tp-import-password-mode')).toHaveValue('keep');
  await expect(page.getByTestId('tp-import-submit-btn')).toBeEnabled();
  await page.getByTestId('tp-import-submit-btn').click();
  await expect(page.getByTestId('tp-import-modal')).toHaveCount(0);

  const importedCustomName = await page.getByTestId('tp-library-edit-name').inputValue();
  expect(importedCustomName).toContain('JSON REST API Envelope');
  await expect(page.getByTestId('tp-password-input')).toHaveValue('e2e-json-profile-pass');

  // Re-import modified JSON matching the custom profile name -> update_existing updates description in-place
  await page.getByTestId('tp-library-import-btn').click();
  await expect(page.getByTestId('tp-import-modal')).toBeVisible();
  await page.getByTestId('tp-import-textarea').fill(
    JSON.stringify({
      ...JSON.parse(copiedProfileRaw),
      name: importedCustomName,
      description: 'Updated via clipboard JSON import',
    })
  );
  await expect(page.getByTestId('tp-import-conflict-policy')).toHaveValue('update_existing');
  await expect(page.getByTestId('tp-import-submit-btn')).toBeEnabled();
  await page.getByTestId('tp-import-submit-btn').click();
  await expect(page.getByTestId('tp-import-modal')).toHaveCount(0);
  await expect(page.getByTestId('tp-library-edit-desc')).toHaveValue(
    'Updated via clipboard JSON import'
  );

  // Clean up imported custom profile
  await page.getByTestId('tp-library-delete-btn').click();
  await expect(page.getByTestId('tp-library-delete-dialog')).toBeVisible();
  await page.getByTestId('tp-library-delete-confirm').click();
  await expect(page.getByTestId('traffic-profiles-view')).not.toContainText(importedCustomName);

  // 2. Open Generator directly from Traffic Profile Library -> compile Node.js connector -> pair TWO sites with same profile
  await jsonBuiltinCard.click();
  await page.getByTestId('tp-open-generator-btn').click();
  await expect(page.getByTestId('generator-view')).toBeVisible();
  await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-json-api-v1');
  await expect(page.getByTestId('generator-profile-password')).toHaveText('e2e-json-profile-pass');
  await selectWizardRuntime(page, 'nodejs');

  const jsonPreviewPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const jsonPreviewResp = await jsonPreviewPromise;
  expect(jsonPreviewResp.ok()).toBeTruthy();
  const jsonPreviewBody = (await jsonPreviewResp.json()) as { script: { content: string } };
  expect(jsonPreviewBody.script.content).toContain('X-Api-Channel');
  await expect(page.getByTestId('script-contract-hash')).toBeVisible();

  // Download generated Node.js connector script and launch it live
  const [download] = await Promise.all([
    page.waitForEvent('download'),
    page.getByTestId('create-site-download-script').click(),
  ]);
  const downloadedScriptPath = path.join(tmpConnectorDir, 'noone-connector.cjs');
  await download.saveAs(downloadedScriptPath);

  const connPort = await getFreePort();
  const runnerPath = path.join(tmpConnectorDir, 'server.cjs');
  fs.writeFileSync(
    runnerPath,
    `const http = require('node:http');
const handler = require(${JSON.stringify(downloadedScriptPath)});
const srv = http.createServer((req, res) => {
  Promise.resolve(handler(req, res)).then((handled) => {
    if (!handled && !res.writableEnded) {
      res.writeHead(404, { 'Content-Type': 'text/plain' });
      res.end('normal app 404');
    }
  }).catch((err) => {
    if (!res.writableEnded) {
      res.writeHead(500, { 'Content-Type': 'text/plain' });
      res.end(String(err));
    }
  });
});
srv.listen(${connPort}, '127.0.0.1');
`,
    'utf8'
  );
  connectorProc = spawn(process.execPath, [runnerPath], { stdio: 'pipe' });
  await waitForTCP(connPort);

  await page.getByTestId('generator-pair-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await expect(page.getByTestId('create-site-profile-select')).toHaveCount(0);
  await expect(page.getByTestId('create-site-profile-summary')).toHaveCount(0);
  await expect(page.getByTestId('create-site-modal')).toContainText('JSON REST API Envelope');
  await page.getByTestId('create-site-name').fill('Node JSON Traffic Site');
  await page
    .getByTestId('create-site-endpoint')
    .fill(`http://127.0.0.1:${connPort}/api/v1/telemetry`);
  await expect(page.getByTestId('advanced-options-content')).toBeVisible();
  await ensureAdvancedOptionsExpanded(page);
  await page.getByTestId('toggle-tls-options-btn').click();
  await page.getByTestId('create-site-tls-fingerprint').selectOption('custom');
  await expect(page.getByTestId('create-site-tls-ja3-error')).toBeVisible();
  await expect(page.getByTestId('create-site-submit')).toBeDisabled();
  await expect(page.getByTestId('create-site-test-btn')).toBeDisabled();
  await page.getByTestId('create-site-tls-fingerprint').selectOption('chrome');
  await expect(page.getByTestId('create-site-tls-ja3-error')).toHaveCount(0);
  await expect(page.getByTestId('create-site-submit')).toBeEnabled();
  await expect(page.getByTestId('create-site-test-btn')).toBeEnabled();
  await page.getByTestId('create-site-test-btn').click();
  await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('create-site-submit').click();
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  // Pair a second site against the exact same Profile & endpoint
  await page.getByTestId('nav-home').click();
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await selectWizardRuntime(page, 'nodejs');
  await page.getByTestId('create-site-profile-select').selectOption('nnep-json-api-v1');
  await page.getByTestId('create-site-name').fill('Node JSON Traffic Site 2');
  await page
    .getByTestId('create-site-endpoint')
    .fill(`http://127.0.0.1:${connPort}/api/v1/telemetry`);
  await page.getByTestId('create-site-test-btn').click();
  await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('create-site-submit').click();
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  // Verify both sites appear in list with Traffic Profile name
  await expect(page.getByTestId('sites-table')).toContainText('Node JSON Traffic Site');
  await expect(page.getByTestId('sites-table')).toContainText('Node JSON Traffic Site 2');
  await expect(page.getByTestId('sites-table')).toContainText('JSON REST API Envelope');

  // Verify GET /api/sites returns traffic_profile (regression for siteView shadowing)
  const sitesRes = await page.evaluate(async () => {
    const token = (window as unknown as { __NOONE__?: { token?: string } }).__NOONE__?.token || '';
    const r = await fetch('/api/sites', { headers: { 'X-NoOne-Token': token } });
    return r.json();
  });
  const primarySite = sitesRes.sites.find(
    (s: { name: string }) => s.name === 'Node JSON Traffic Site'
  );
  expect(primarySite?.traffic_profile?.id).toBe('nnep-json-api-v1');
  expect(sitesRes.sites.length).toBe(2);

  // 3. Referenced Traffic Profile lock (builtin & custom) + clone workflow + Edit Site Modal two-step guide
  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await jsonBuiltinCard.click();
  await expect(page.getByTestId('tp-in-use-badge')).toBeVisible();
  await expect(page.getByTestId('tp-in-use-alert')).toBeVisible();
  await expect(page.getByTestId('tp-password-input')).toBeDisabled();
  await expect(page.getByTestId('tp-save-password-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-rotate-password-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-copy-password-btn')).toBeEnabled();
  await expect(page.getByTestId('tp-copy-psk-btn')).toBeEnabled();

  // Clone from the locked alert shortcut to create an editable custom profile
  await page.getByTestId('tp-in-use-clone-btn').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toBeVisible();
  await page.getByTestId('tp-library-dialog-name').fill('Locked Custom Profile E2E');
  await page.getByTestId('tp-library-dialog-submit').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toHaveCount(0);
  await expect(page.getByTestId('tp-library-save-btn')).toBeEnabled();
  await expect(page.getByTestId('tp-library-delete-btn')).toBeEnabled();
  await page.getByTestId('tp-library-export-btn').click();
  const lockedCustomExportedJSON = await readCopiedText(page);
  const createdProfilesRes = await page.evaluate(async () => {
    const token = (window as unknown as { __NOONE__?: { token?: string } }).__NOONE__?.token || '';
    const r = await fetch('/api/traffic-profiles', { headers: { 'X-NoOne-Token': token } });
    return r.json();
  });
  const lockedCustomProfileId = (
    createdProfilesRes.traffic_profiles as Array<{ id: string; name: string }>
  ).find((p) => p.name === 'Locked Custom Profile E2E')!.id;

  // Bind primarySite to the custom profile through Edit Site Modal, then verify full read-only lock & safe rename on import
  await page.getByTestId('nav-home').click();
  const siteId = primarySite.id as string;
  await page.getByTestId(`site-actions-menu-${siteId}`).click();
  await page.getByTestId(`edit-site-${siteId}`).click();
  await expect(page.getByTestId('edit-site-modal')).toBeVisible();
  await switchEditSiteTab(page, 'transport');
  if (!(await page.getByTestId('traffic-profile-select').isVisible())) {
    await page.getByTestId('toggle-traffic-profile-btn').click();
  }
  await page.getByTestId('traffic-profile-select').selectOption(lockedCustomProfileId);
  const bindCustomResp = page.waitForResponse(
    (r) => r.url().endsWith(`/api/sites/${siteId}`) && r.request().method() === 'PATCH'
  );
  await page.getByTestId('tp-apply-to-site-btn').click();
  expect((await bindCustomResp).ok()).toBeTruthy();
  await expect(page.getByTestId('tp-save-custom-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-delete-custom-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-save-copy-btn')).toBeEnabled();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('edit-site-modal')).toHaveCount(0);

  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await page.getByTestId(`traffic-profile-card-${lockedCustomProfileId}`).click();
  await expect(page.getByTestId('tp-in-use-badge')).toBeVisible();
  await expect(page.getByTestId('tp-library-edit-name')).toBeDisabled();
  await expect(page.getByTestId('tp-library-edit-desc')).toBeDisabled();
  await expect(page.getByTestId('tp-library-save-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-library-delete-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-password-input')).toBeDisabled();
  await expect(page.getByTestId('tp-rotate-password-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-burp-clone-btn')).toBeVisible();

  await page.getByTestId('tp-library-import-btn').click();
  await expect(page.getByTestId('tp-import-modal')).toBeVisible();
  await page.getByTestId('tp-import-textarea').fill(lockedCustomExportedJSON);
  await expect(page.getByTestId('tp-import-conflict-badge-0')).toBeVisible();
  await expect(page.getByTestId('tp-import-conflict-policy')).toHaveValue('rename_copy');
  await expect(
    page.getByTestId('tp-import-conflict-policy').locator('option[value="update_existing"]')
  ).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('tp-import-unsaved-modal')).toBeVisible();
  await page.getByTestId('tp-import-unsaved-discard-btn').click();
  await expect(page.getByTestId('tp-import-unsaved-modal')).toHaveCount(0);
  await expect(page.getByTestId('tp-import-modal')).toHaveCount(0);

  // Switch primarySite to nnep-form-submit-v1 via Edit Site Modal two-step guide
  await page.getByTestId('nav-home').click();
  await page.getByTestId(`site-actions-menu-${siteId}`).click();
  await page.getByTestId(`edit-site-${siteId}`).click();
  await expect(page.getByTestId('edit-site-modal')).toBeVisible();
  await switchEditSiteTab(page, 'transport');
  if (!(await page.getByTestId('traffic-profile-select').isVisible())) {
    await page.getByTestId('toggle-traffic-profile-btn').click();
  }
  await expect(page.getByTestId('traffic-profile-select')).toBeVisible();
  await page.getByTestId('traffic-profile-select').selectOption('nnep-form-submit-v1');

  await switchEditSiteTab(page, 'script');
  await page.getByTestId('regen-script-for-profile-btn').click();
  await expect(page.getByTestId('edit-script-two-step-guide')).toBeVisible();

  await page.getByTestId('two-step-apply-profile-btn').click();
  await expect(page.getByTestId('edit-script-two-step-guide')).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('edit-site-modal')).toHaveCount(0);

  // 4. MCP View: auto-started on -mcp-addr, dynamic tools >= 18 incl. traffic profile tools, stop/start preserves tools
  await page.getByTestId('nav-mcp').click();
  await expect(page.getByTestId('mcp-view')).toBeVisible();
  await expect(page.getByTestId('mcp-listen-addr')).toHaveValue(`127.0.0.1:${mcpPort}`);
  await expect(page.getByTestId('footer-mcp-status')).toHaveCount(0);
  await expect(page.getByTestId('nav-mcp')).toHaveAttribute('data-mcp-status', 'running');
  await expect(page.getByTestId('nav-mcp')).toHaveAttribute(
    'data-mcp-host',
    `127.0.0.1:${mcpPort}`
  );
  await expect(page.getByTestId('mcp-tools-count')).toContainText('104');
  await page.getByTestId('mcp-tools-catalog-toggle').click();
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('list_traffic_profiles');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('preview_traffic_profile');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('send_http_request');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('exec_command');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('get_site_privilege_status');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('elevate_site');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('unelevate_site');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('list_plugins');
  await expect(page.getByTestId('mcp-tools-group-cmd:exec')).toContainText('exec_command');
  await expect(page.getByTestId('mcp-tools-group-priv:read')).toContainText(
    'get_site_privilege_status'
  );
  await expect(page.getByTestId('mcp-tools-group-priv:manage')).toContainText('elevate_site');
  await expect(page.getByTestId('mcp-tools-group-plugin:manage')).toContainText('exec_plugin');
  await expect(page.getByTestId('mcp-tools-group-db:read')).toContainText('db_query');
  await expect(page.getByTestId('mcp-tools-group-db:write')).toContainText('db_execute');

  const mcpToggleBtn = page.getByTestId('mcp-toggle-btn');
  const mcpToggleSpinner = mcpToggleBtn.locator('[data-slot="spinner"]');
  await page.route('**/api/mcp/stop', async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 250));
    await route.continue();
  });
  await page.route('**/api/mcp/start', async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 250));
    await route.continue();
  });

  await mcpToggleBtn.click();
  await expect(mcpToggleSpinner).toBeVisible();
  await expect(page.getByTestId('nav-mcp')).toHaveAttribute('data-mcp-status', 'stopped');
  await expect(mcpToggleSpinner).toHaveCount(0);
  await expect(page.getByTestId('mcp-tools-count')).toContainText('104');
  await mcpToggleBtn.click();
  await expect(mcpToggleSpinner).toBeVisible();
  await expect(page.getByTestId('nav-mcp')).toHaveAttribute('data-mcp-status', 'running');
  await expect(page.getByTestId('nav-mcp')).toHaveAttribute(
    'data-mcp-host',
    `127.0.0.1:${mcpPort}`
  );
  await expect(mcpToggleSpinner).toHaveCount(0);
  await expect(page.getByTestId('mcp-tools-count')).toContainText('104');

  // 5. Audit Log View: verify new audit events logged
  await page.getByTestId('nav-local').click();
  await expect(page.getByTestId('activity-table')).toContainText('traffic_profile.create');
  await expect(page.getByTestId('activity-table')).toContainText('traffic_profile.update');
  await expect(page.getByTestId('activity-table')).toContainText('traffic_profile.delete');
  await expect(page.getByTestId('activity-table')).toContainText('mcp.start');
  await expect(page.getByTestId('activity-table')).toContainText('mcp.stop');

  expect(consoleErrors).toEqual([]);
  expect(pageErrors).toEqual([]);
});

test('WebSocket Traffic Profile preset, protocol-aware editor options, and RawWebSocket wizard linkage', async ({
  page,
}) => {
  const consoleErrors: string[] = [];
  const pageErrors: string[] = [];
  page.on('console', (msg) => {
    if (msg.type() === 'error') consoleErrors.push(msg.text());
  });
  page.on('pageerror', (err) => pageErrors.push(err.message));

  await installClipboardSpy(page.context());
  await page.goto(baseURL);
  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();

  // 1. Built-in WebSocket Realtime Channel profile exists and renders WS handshake preview.
  const wsBuiltinCard = page.getByTestId('traffic-profile-card-nnep-ws-channel-v1');
  await expect(wsBuiltinCard).toBeVisible();
  await wsBuiltinCard.click();
  await expect(page.getByTestId('tp-ws-mode-notice')).toBeVisible();
  await expect(page.getByTestId('tp-req-method')).toHaveCount(0);

  await page.getByTestId('tp-library-preview-btn').click();
  await expect(page.getByTestId('traffic-profile-preview-box')).toContainText('Upgrade: websocket');
  await expect(page.getByTestId('traffic-profile-preview-box')).toContainText(
    '101 Switching Protocols'
  );

  // 2. Create a custom WebSocket profile and verify WS-only editor options vs HTTP profile options.
  await page.getByTestId('tp-library-new-btn').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toBeVisible();
  await page.getByTestId('tp-library-dialog-name').fill('Custom WS Channel');
  await page.getByTestId('tp-library-dialog-protocol-ws').click();
  await page.getByTestId('tp-library-dialog-submit').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toHaveCount(0);

  await expect(page.getByTestId('tp-ws-mode-notice')).toBeVisible();
  await expect(page.getByTestId('tp-req-method')).toHaveCount(0);
  const wsReqCarriers = await page
    .getByTestId('tp-req-carrier')
    .locator('option')
    .evaluateAll((opts) => opts.map((o) => (o as HTMLOptionElement).value));
  expect(wsReqCarriers).toEqual(['raw_body', 'template']);
  await expect(page.getByTestId('tp-resp-carrier-header')).toHaveCount(0);
  await expect(page.getByTestId('tp-resp-carrier-cookie')).toHaveCount(0);
  const wsMatchLocations = await page
    .getByTestId('tp-match-rules-list')
    .locator('select')
    .first()
    .locator('option')
    .evaluateAll((opts) => opts.map((o) => (o as HTMLOptionElement).value));
  expect(wsMatchLocations).toEqual(['header', 'query', 'cookie', 'path']);

  // Switch to built-in HTTP JSON profile and confirm full HTTP options appear.
  await page.getByTestId('traffic-profile-card-nnep-json-api-v1').click();
  await expect(page.getByTestId('tp-ws-mode-notice')).toHaveCount(0);
  await expect(page.getByTestId('tp-req-method')).toBeVisible();
  const httpReqCarriers = await page
    .getByTestId('tp-req-carrier')
    .locator('option')
    .evaluateAll((opts) => opts.map((o) => (o as HTMLOptionElement).value));
  expect(httpReqCarriers).toContain('form_field');
  expect(httpReqCarriers).toContain('multipart_field');
  await expect(page.getByTestId('tp-resp-carrier-header')).toBeVisible();

  // 3. Generator: Java Advanced Connector -> RawWebSocket filters profile list to WS-compatible profiles.
  await openGenerator(page);
  await selectWizardRuntime(page, 'java');

  const advBtn = page.getByTestId('javagen-mode-advanced');
  if (await advBtn.isEnabled()) {
    await advBtn.click();
    await expect(page.getByTestId('javagen-component')).toBeVisible();
    await page.getByTestId('javagen-component').selectOption('raw_websocket');

    await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-ws-channel-v1');
    const wsOptions = await page
      .getByTestId('generator-profile-select')
      .locator('option')
      .evaluateAll((opts) => opts.map((o) => (o as HTMLOptionElement).value));
    expect(wsOptions).toContain('nnep-ws-channel-v1');
    expect(wsOptions).not.toContain('nnep-get-header-v1');
    expect(wsOptions).not.toContain('nnep-form-submit-v1');

    // Switching back to HTTP Filter restores HTTP profile.
    await page.getByTestId('javagen-component').selectOption('filter');
    await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-http-raw-v1');
  }

  expect(consoleErrors).toEqual([]);
  expect(pageErrors).toEqual([]);
});
