import { expect, test, type Page } from '@playwright/test';
import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import Module from 'node:module';
import os from 'node:os';
import path from 'node:path';

import { REPO_ROOT, startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import { openGenerator, selectWizardRuntime } from './helpers/siteWizard';

function loadNodeMiddleware(code: string) {
  const mod = new (Module as any)('noone-http-download-middleware.js');
  mod.paths = (Module as any)._nodeModulePaths(REPO_ROOT);
  mod._compile(code, 'noone-http-download-middleware.js');
  const exported = mod.exports;
  if (typeof exported === 'function') return exported;
  if (typeof exported?.nooneMiddleware === 'function') return exported.nooneMiddleware;
  if (typeof exported?.createNoOneMiddleware === 'function') return exported.createNoOneMiddleware();
  throw new Error('Could not resolve middleware export from generated script');
}

function patternBuffer(size: number, seed: number): Buffer {
  const data = Buffer.alloc(size);
  for (let i = 0; i < size; i += 1) data[i] = (i * 31 + seed) & 0xff;
  return data;
}

function sha256(data: Buffer): string {
  return crypto.createHash('sha256').update(data).digest('hex');
}

function etagFor(data: Buffer): string {
  return `"${sha256(data).slice(0, 16)}"`;
}

function rangeStart(raw: string | string[] | undefined): number | null {
  const value = Array.isArray(raw) ? raw[0] : raw;
  const match = /^bytes=(\d+)-\d*$/.exec(value || '');
  return match ? Number(match[1]) : null;
}

async function closeServer(server: http.Server): Promise<void> {
  const closable = server as http.Server & { closeAllConnections?: () => void };
  closable.closeAllConnections?.();
  await new Promise<void>((resolve) => server.close(() => resolve()));
}

async function startDownload(page: Page, siteId: string): Promise<{ id: string }> {
  await expect(page.getByTestId('plugin-execute-btn')).toBeEnabled();
  const responsePromise = page.waitForResponse(
    (response) =>
      response.url().endsWith(`/api/sites/${siteId}/http-downloads`) &&
      response.request().method() === 'POST'
  );
  await page.getByTestId('plugin-execute-btn').click();
  const response = await responsePromise;
  expect(response.status()).toBe(202);
  const body = (await response.json()) as { task: { id: string } };
  return body.task;
}

interface ArtifactState {
  normal: Buffer;
  flaky: Buffer;
  slow: Buffer;
  slowEnabled: boolean;
  slowRequests: number;
  slowResponse: http.ServerResponse | null;
  flakyRangeStarts: number[];
}

const LAST_MODIFIED = 'Wed, 01 Oct 2026 00:00:00 GMT';
const SLOW_FIRST_CHUNK = 4096;

function artifactHeaders(
  req: http.IncomingMessage,
  data: Buffer,
  etag: string,
  contentType = 'application/octet-stream'
): Record<string, string> {
  const headers: Record<string, string> = {
    'Accept-Ranges': 'bytes',
    'Content-Length': String(data.length),
    'Content-Type': contentType,
    ETag: etag,
    'Last-Modified': LAST_MODIFIED,
    'X-Trace': 'artifact-plain-trace',
  };
  const token = req.headers['x-download-token'];
  if (typeof token === 'string' && token.length > 0) headers['X-Received-Token'] = token;
  return headers;
}

function serveArtifact(
  req: http.IncomingMessage,
  res: http.ServerResponse,
  data: Buffer,
  etag: string
): void {
  const headers = artifactHeaders(req, data, etag);
  const ifRange = req.headers['if-range'];
  const start = rangeStart(req.headers.range);
  if (start !== null && (!ifRange || ifRange === etag)) {
    if (start >= data.length) {
      res.writeHead(416, { 'Accept-Ranges': 'bytes', 'Content-Range': `bytes */${data.length}` });
      res.end();
      return;
    }
    const slice = data.subarray(start);
    headers['Content-Length'] = String(slice.length);
    headers['Content-Range'] = `bytes ${start}-${data.length - 1}/${data.length}`;
    res.writeHead(206, headers);
    res.end(req.method === 'HEAD' ? undefined : slice);
    return;
  }
  res.writeHead(200, headers);
  res.end(req.method === 'HEAD' ? undefined : data);
}

test.describe('net.http_download workbench E2E', () => {
  let server: HeadlessServerHandle;
  let targetServer: http.Server;
  let artifactServer: http.Server;
  let activeMiddleware:
    | ((req: http.IncomingMessage, res: http.ServerResponse, next: () => void) => void)
    | null = null;
  let artifactState!: ArtifactState;
  let artifactBase = '';
  let rootDir = '';

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-http-download-');
    artifactState = {
      normal: patternBuffer(128 * 1024, 17),
      flaky: patternBuffer(96 * 1024, 53),
      slow: patternBuffer(112 * 1024, 97),
      slowEnabled: true,
      slowRequests: 0,
      slowResponse: null,
      flakyRangeStarts: [],
    };
    targetServer = http.createServer((req, res) => {
      if (activeMiddleware) {
        activeMiddleware(req, res, () => {
          res.writeHead(404);
          res.end('not handled');
        });
        return;
      }
      res.writeHead(503);
      res.end('no middleware');
    });
    artifactServer = http.createServer((req, res) => {
      const pathname = new URL(req.url || '/', 'http://127.0.0.1').pathname;
      if (pathname === '/redirect.bin') {
        res.writeHead(302, { Location: '/payload.bin', 'Cache-Control': 'no-store' });
        res.end();
        return;
      }
      if (pathname === '/payload.bin') {
        serveArtifact(req, res, artifactState.normal, etagFor(artifactState.normal));
        return;
      }
      if (pathname === '/flaky.bin') {
        const start = rangeStart(req.headers.range);
        if (start !== null) {
          artifactState.flakyRangeStarts.push(start);
          serveArtifact(req, res, artifactState.flaky, etagFor(artifactState.flaky));
          return;
        }
        const headers = artifactHeaders(req, artifactState.flaky, etagFor(artifactState.flaky));
        res.writeHead(200, headers);
        res.end(artifactState.flaky.subarray(0, 16 * 1024));
        return;
      }
      if (pathname === '/slow.bin') {
        if (req.method === 'GET') artifactState.slowRequests += 1;
        if (req.method === 'GET' && artifactState.slowEnabled) {
          const headers = artifactHeaders(req, artifactState.slow, etagFor(artifactState.slow));
          res.writeHead(200, headers);
          artifactState.slowResponse = res;
          res.on('close', () => {
            if (artifactState.slowResponse === res) artifactState.slowResponse = null;
          });
          res.write(artifactState.slow.subarray(0, SLOW_FIRST_CHUNK));
          return;
        }
        serveArtifact(req, res, artifactState.slow, etagFor(artifactState.slow));
        return;
      }
      res.writeHead(404);
      res.end('missing artifact');
    });
    await new Promise<void>((resolve) => targetServer.listen(0, '127.0.0.1', () => resolve()));
    await new Promise<void>((resolve) => artifactServer.listen(0, '127.0.0.1', () => resolve()));
    const artifactPort = (artifactServer.address() as { port: number }).port;
    artifactBase = `http://127.0.0.1:${artifactPort}`;
    rootDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-http-download-e2e-'));
  });

  test.afterEach(async () => {
    activeMiddleware = null;
    artifactState.slowResponse?.destroy();
    await closeServer(targetServer);
    await closeServer(artifactServer);
    if (rootDir) fs.rmSync(rootDir, { recursive: true, force: true });
    if (server) await server.stop();
  });

  test('probes, downloads, resumes, cancels, restarts, filters and clears download tasks', async ({
    page,
  }) => {
    const pageErrors: string[] = [];
    page.on('pageerror', (err) => pageErrors.push(err.message));
    const targetPort = (targetServer.address() as { port: number }).port;
    const endpoint = `http://127.0.0.1:${targetPort}/nnep`;
    const normalDest = path.join(rootDir, 'normal.bin');
    const flakyDest = path.join(rootDir, 'flaky.bin');
    const slowDest = path.join(rootDir, 'slow.bin');
    const normalSha = sha256(artifactState.normal);
    const flakySha = sha256(artifactState.flaky);
    const slowSha = sha256(artifactState.slow);

    await page.goto(server.baseURL);
    await openGenerator(page);
    await selectWizardRuntime(page, 'nodejs');
    const previewPromise = page.waitForResponse(
      (response) =>
        response.url().endsWith('/api/scripts/preview') && response.request().method() === 'POST'
    );
    await page.getByTestId('builtin-generate-btn').click();
    const preview = await previewPromise;
    expect(preview.ok()).toBeTruthy();
    activeMiddleware = loadNodeMiddleware((await preview.json()).script.content);

    await page.getByTestId('generator-pair-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('HTTP Download Node Target');
    await page.getByTestId('create-site-endpoint').fill(endpoint);
    const createPromise = page.waitForResponse(
      (response) =>
        response.url().endsWith('/api/sites') && response.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const siteId: string = (await (await createPromise).json()).site.id;

    await page.goto(`${server.baseURL}/sites/${siteId}?tab=plugins`);
    await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 20_000 });
    await page.getByTestId('extension-plugin-net.http_download').click();
    await expect(page.getByTestId('httpdl-panel')).toBeVisible();
    await expect(page.getByTestId('plugin-schema-input-url')).toBeVisible();

    await page.getByTestId('plugin-schema-input-url').fill(`${artifactBase}/redirect.bin`);
    await page.getByTestId('plugin-schema-input-headers').fill('X-Download-Token: probe-plain-token');
    const probePromise = page.waitForResponse(
      (response) =>
        response.url().endsWith(`/api/sites/${siteId}/http-downloads/probe`) &&
        response.request().method() === 'POST'
    );
    await page.getByTestId('httpdl-probe-btn').click();
    const probeResponse = await probePromise;
    expect(probeResponse.status()).toBe(200);
    await expect(page.getByTestId('httpdl-probe-result')).toBeVisible();
    await expect(page.getByTestId('httpdl-probe-result')).toContainText(
      `${artifactBase}/payload.bin`
    );
    await expect(page.getByTestId('httpdl-probe-redirects')).toContainText('302');
    await expect(page.getByTestId('httpdl-probe-headers')).toContainText(
      'X-Trace: artifact-plain-trace'
    );
    await expect(page.getByTestId('httpdl-probe-headers')).toContainText(
      'X-Received-Token: probe-plain-token'
    );

    await page.getByTestId('plugin-schema-input-url').fill(`${artifactBase}/redirect.bin`);
    await page.getByTestId('plugin-schema-input-dest_path').fill(normalDest);
    await page.getByTestId('plugin-schema-input-headers').fill(
      'X-Download-Token: download-plain-token'
    );
    await page.getByTestId('plugin-schema-input-expected_sha256').fill(normalSha);
    const normalTask = await startDownload(page, siteId);
    await expect(page.getByTestId(`httpdl-status-${normalTask.id}`)).toHaveText('Completed', {
      timeout: 20_000,
    });
    expect(fs.readFileSync(normalDest).equals(artifactState.normal)).toBe(true);
    await page.getByTestId(`httpdl-select-${normalTask.id}`).click();
    await expect(page.getByTestId('httpdl-detail')).toBeVisible();
    await expect(page.getByTestId('httpdl-detail-status')).toHaveText('Completed');
    await expect(page.getByTestId('httpdl-detail')).toContainText(normalSha);
    await expect(page.getByTestId('httpdl-request-headers')).toContainText(
      'X-Download-Token: download-plain-token'
    );
    await expect(page.getByTestId('httpdl-response-headers')).toContainText(
      'X-Received-Token: download-plain-token'
    );
    await expect(page.getByTestId('httpdl-response-headers')).toContainText(
      'X-Trace: artifact-plain-trace'
    );
    await expect(page.getByTestId('httpdl-redirects')).toContainText('/payload.bin');
    await expect(page.getByTestId('httpdl-events')).toContainText('Download completed');

    await page.getByTestId('plugin-schema-input-url').fill(`${artifactBase}/flaky.bin`);
    await page.getByTestId('plugin-schema-input-dest_path').fill(flakyDest);
    await page.getByTestId('plugin-schema-input-headers').fill('');
    await page.getByTestId('plugin-schema-input-expected_sha256').fill(flakySha);
    const flakyTask = await startDownload(page, siteId);
    await expect(page.getByTestId(`httpdl-status-${flakyTask.id}`)).toHaveText('Failed', {
      timeout: 20_000,
    });
    await expect(page.getByTestId(`httpdl-error-${flakyTask.id}`)).toContainText('network_error');
    const flakyPart = path.join(rootDir, `.httpdl-${flakyTask.id}.part`);
    await expect
      .poll(() => (fs.existsSync(flakyPart) ? fs.statSync(flakyPart).size : 0))
      .toBeGreaterThan(0);

    await page.getByTestId('httpdl-status-filter').selectOption('failed');
    await expect(page.getByTestId(`httpdl-task-${flakyTask.id}`)).toBeVisible();
    await expect(page.getByTestId(`httpdl-task-${normalTask.id}`)).toHaveCount(0);
    await page.getByTestId('httpdl-status-filter').selectOption('');
    await expect(page.getByTestId(`httpdl-task-${normalTask.id}`)).toBeVisible();

    const resumePromise = page.waitForResponse(
      (response) =>
        response.url().endsWith(`/http-downloads/${flakyTask.id}/retry`) &&
        response.request().method() === 'POST'
    );
    await page.getByTestId(`httpdl-resume-${flakyTask.id}`).click();
    expect((await resumePromise).status()).toBe(202);
    await expect(page.getByTestId(`httpdl-status-${flakyTask.id}`)).toHaveText('Completed', {
      timeout: 20_000,
    });
    expect(artifactState.flakyRangeStarts.some((start) => start > 0)).toBe(true);
    expect(fs.readFileSync(flakyDest).equals(artifactState.flaky)).toBe(true);

    await page.getByTestId('plugin-schema-input-url').fill(`${artifactBase}/slow.bin`);
    await page.getByTestId('plugin-schema-input-dest_path').fill(slowDest);
    await page.getByTestId('plugin-schema-input-expected_sha256').fill(slowSha);
    const slowTask = await startDownload(page, siteId);
    await expect.poll(() => artifactState.slowRequests, { timeout: 15_000 }).toBeGreaterThan(0);
    const cancelPromise = page.waitForResponse(
      (response) =>
        response.url().endsWith(`/http-downloads/${slowTask.id}/cancel`) &&
        response.request().method() === 'POST'
    );
    await page.getByTestId(`httpdl-cancel-${slowTask.id}`).click();
    expect((await cancelPromise).status()).toBe(200);
    await expect(page.getByTestId(`httpdl-status-${slowTask.id}`)).toHaveText('Canceled', {
      timeout: 20_000,
    });
    const slowPart = path.join(rootDir, `.httpdl-${slowTask.id}.part`);
    await expect.poll(() => fs.existsSync(slowPart)).toBe(false);

    await page.getByTestId('httpdl-status-filter').selectOption('canceled');
    await expect(page.getByTestId(`httpdl-task-${slowTask.id}`)).toBeVisible();
    await expect(page.getByTestId(`httpdl-task-${normalTask.id}`)).toHaveCount(0);
    await page.getByTestId('httpdl-status-filter').selectOption('');
    await expect(page.getByTestId(`httpdl-restart-${slowTask.id}`)).toBeVisible();
    artifactState.slowEnabled = false;
    const restartPromise = page.waitForResponse(
      (response) =>
        response.url().endsWith(`/http-downloads/${slowTask.id}/retry`) &&
        response.request().method() === 'POST'
    );
    await page.getByTestId(`httpdl-restart-${slowTask.id}`).click();
    expect((await restartPromise).status()).toBe(202);
    await expect(page.getByTestId(`httpdl-status-${slowTask.id}`)).toHaveText('Completed', {
      timeout: 20_000,
    });
    expect(fs.readFileSync(slowDest).equals(artifactState.slow)).toBe(true);

    await page.getByTestId('httpdl-status-filter').selectOption('completed');
    await expect(page.locator('[data-testid^="httpdl-task-httpdl_"]')).toHaveCount(3);
    const deletePromise = page.waitForResponse(
      (response) =>
        response.url().endsWith(`/http-downloads/${normalTask.id}`) &&
        response.request().method() === 'DELETE'
    );
    await page.getByTestId(`httpdl-delete-${normalTask.id}`).click();
    expect((await deletePromise).status()).toBe(200);
    await expect(page.getByTestId(`httpdl-task-${normalTask.id}`)).toHaveCount(0);
    expect(fs.existsSync(normalDest)).toBe(true);

    const clearPromise = page.waitForResponse(
      (response) =>
        response.url().endsWith(`/http-downloads/clear`) &&
        response.request().method() === 'POST'
    );
    await page.getByTestId('httpdl-clear-btn').click();
    expect((await clearPromise).status()).toBe(200);
    await expect(page.getByTestId('httpdl-empty')).toBeVisible();
    await expect(page.locator('[data-testid^="httpdl-task-httpdl_"]')).toHaveCount(0);
    expect(fs.existsSync(flakyDest)).toBe(true);
    expect(fs.existsSync(slowDest)).toBe(true);
    expect(pageErrors).toEqual([]);
  });
});
