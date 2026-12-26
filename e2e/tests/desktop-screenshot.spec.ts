import { expect, test, type BrowserContext, type Page } from '@playwright/test';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import {
  startDesktopScreenshotHost,
  type DesktopScreenshotHost,
  type DesktopScreenshotRuntime,
} from './helpers/desktopScreenshotHosts';
import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';

const graphicalCondition =
  process.platform !== 'linux' ||
  !process.env.DISPLAY ||
  process.env.DESKTOP_SCREENSHOT_E2E_GRAPHICAL !== '1';

interface JsonResponse<T = Record<string, unknown>> {
  status: number;
  ok: boolean;
  data: T;
}

interface SessionClient {
  token: string;
  raw: (method: string, route: string, body?: unknown) => Promise<Response>;
  json: <T = Record<string, unknown>>(method: string, route: string, body?: unknown) => Promise<JsonResponse<T>>;
}

interface SiteRecord {
  id: string;
  name: string;
  runtime: string;
}

interface PluginDescriptor {
  plugin_id: string;
  supported: boolean;
  unsupported_reason?: string;
  variant?: string;
  size_bytes: number;
  loaded: boolean;
}

interface PluginExecEnvelope {
  plugin_id: string;
  result: Record<string, string>;
  logs?: unknown[];
}

interface PluginHistoryEntry {
  id: string;
  plugin_id: string;
  error_message?: string;
  has_response: boolean;
  response?: PluginExecEnvelope;
}

interface TrafficCarrierProfile {
  protocol: string;
  psk_hex: string;
  builtin: boolean;
  request: {
    method: string;
    content_type: string;
    carrier: { type: string };
    encoding: string;
  };
  response: {
    status_code: number;
    content_type: string;
    carrier: { type: string; field_name?: string };
    encoding: string;
  };
}

let mcpRequestID = 1;

async function createSessionClient(server: HeadlessServerHandle): Promise<SessionClient> {
  const html = await (await fetch(server.baseURL)).text();
  const token = html.match(/name="noone-token" content="([^"]+)"/)?.[1];
  if (!token) throw new Error('headless server did not expose a session token');

  async function raw(method: string, route: string, body?: unknown): Promise<Response> {
    const headers: Record<string, string> = {
      'X-NoOne-Token': token,
    };
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    return fetch(`${server.baseURL}${route}`, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  }

  async function json<T = Record<string, unknown>>(
    method: string,
    route: string,
    body?: unknown
  ): Promise<JsonResponse<T>> {
    const res = await raw(method, route, body);
    const text = await res.text();
    const data = (text ? JSON.parse(text) : {}) as T;
    return { status: res.status, ok: res.ok, data };
  }

  return { token, raw, json };
}

async function createConnectedSite(
  client: SessionClient,
  host: DesktopScreenshotHost,
  name: string,
  trafficProfile?: TrafficCarrierProfile
): Promise<SiteRecord> {
  const created = await client.json<{ site: SiteRecord }>('POST', '/api/sites', {
    name,
    runtime: host.runtime,
    endpoint: host.endpoint,
    psk_hex: host.pskHex,
    ...(trafficProfile ? { traffic_profile: trafficProfile } : {}),
  });
  expect(created.status, JSON.stringify(created.data)).toBe(201);
  const checked = await client.json('POST', `/api/sites/${created.data.site.id}/check`, {});
  expect(checked.status, JSON.stringify(checked.data)).toBe(200);
  return created.data.site;
}

async function getDesktopDescriptor(
  client: SessionClient,
  siteId: string
): Promise<PluginDescriptor> {
  const response = await client.json<{ builtins: PluginDescriptor[] }>(
    'GET',
    `/api/sites/${siteId}/plugins`
  );
  expect(response.status, JSON.stringify(response.data)).toBe(200);
  const descriptor = response.data.builtins.find(
    (item) => item.plugin_id === 'desktop.screenshot'
  );
  if (!descriptor) throw new Error('desktop.screenshot descriptor is missing');
  return descriptor;
}

async function execDesktop(
  client: SessionClient,
  siteId: string,
  args: Record<string, string>
): Promise<JsonResponse<Record<string, unknown>>> {
  return client.json('POST', `/api/sites/${siteId}/plugins/exec`, {
    builtin_id: 'desktop.screenshot',
    plugin_id: 'desktop.screenshot',
    cache: true,
    args,
  });
}

async function getHistory(
  client: SessionClient,
  siteId: string,
  query = ''
): Promise<{ history: PluginHistoryEntry[] }> {
  const response = await client.json<{ history: PluginHistoryEntry[] }>(
    'GET',
    `/api/sites/${siteId}/plugins/cache${query}`
  );
  expect(response.status, JSON.stringify(response.data)).toBe(200);
  return response.data;
}

function carrierTrafficProfile(
  carrier: 'header' | 'cookie',
  fieldName: string,
  contentType: string,
  pskHex: string
): TrafficCarrierProfile {
  return {
    protocol: 'http',
    psk_hex: pskHex,
    builtin: false,
    request: {
      method: 'POST',
      content_type: 'application/octet-stream',
      carrier: { type: 'raw_body' },
      encoding: 'raw',
    },
    response: {
      status_code: 200,
      content_type: contentType,
      carrier: { type: carrier, field_name: fieldName },
      encoding: 'base64url',
    },
  };
}

function sha256Hex(bytes: Buffer): string {
  return createHash('sha256').update(bytes).digest('hex');
}

function assertPng(bytes: Buffer): { width: number; height: number } {
  expect(Array.from(bytes.subarray(0, 8))).toEqual([137, 80, 78, 71, 13, 10, 26, 10]);
  expect(bytes.subarray(12, 16).toString('ascii')).toBe('IHDR');
  return {
    width: bytes.readUInt32BE(16),
    height: bytes.readUInt32BE(20),
  };
}

async function openDesktopPlugins(page: Page, server: HeadlessServerHandle, siteId: string) {
  await page.goto(`${server.baseURL}/sites/${siteId}?tab=plugins`);
  await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('extension-plugin-desktop.screenshot').click();
  await expect(page.getByTestId('plugin-form-desktop.screenshot')).toBeVisible();
}

async function installClipboardSpy(context: BrowserContext): Promise<void> {
  await context.addInitScript(() => {
    const state = { lastCopied: '' };
    (window as unknown as { __copiedSpy: typeof state }).__copiedSpy = state;
    const originalClipboard = navigator.clipboard;
    const writeText = async (text: string) => {
      state.lastCopied = text;
      if (originalClipboard?.writeText) {
        try {
          await originalClipboard.writeText(text);
        } catch {
          void 0;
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
      if (originalClipboard) {
        originalClipboard.writeText = writeText;
        originalClipboard.readText = readText;
      }
    }
  });
}

async function readCopiedText(page: Page): Promise<string> {
  return page.evaluate(
    () =>
      (window as unknown as { __copiedSpy?: { lastCopied: string } }).__copiedSpy?.lastCopied ||
      ''
  );
}

async function rotateMCPKey(client: SessionClient): Promise<string> {
  const rotated = await client.json<{ token: string }>('POST', '/api/mcp/key/rotate');
  expect(rotated.status, JSON.stringify(rotated.data)).toBe(200);
  return rotated.data.token;
}

async function setMCPPermission(
  client: SessionClient,
  siteId: string,
  scopes: string[],
  allowedRoots: string[]
): Promise<void> {
  const response = await client.json('PUT', `/api/mcp/permissions/${siteId}`, {
    scopes,
    allowed_roots: allowedRoots,
  });
  expect(response.status, JSON.stringify(response.data)).toBe(200);
}

async function mcpRpc(
  server: HeadlessServerHandle,
  token: string,
  method: string,
  params: Record<string, unknown>,
  siteId?: string
): Promise<Record<string, any>> {
  const suffix = siteId ? `?site_id=${encodeURIComponent(siteId)}` : '';
  const response = await fetch(`http://${server.mcpAddr}/mcp${suffix}`, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${token}`,
      'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
    },
    body: JSON.stringify({
      jsonrpc: '2.0',
      id: mcpRequestID++,
      method,
      params,
    }),
  });
  expect(response.status, await response.clone().text()).toBe(200);
  return (await response.json()) as Record<string, any>;
}

async function mcpTools(
  server: HeadlessServerHandle,
  token: string,
  siteId?: string
): Promise<string[]> {
  const rpc = await mcpRpc(server, token, 'tools/list', {}, siteId);
  return ((rpc.result?.tools ?? []) as Array<{ name: string }>).map((tool) => tool.name);
}

async function mcpCall(
  server: HeadlessServerHandle,
  token: string,
  name: string,
  args: Record<string, unknown>,
  siteId?: string
): Promise<Record<string, any>> {
  const rpc = await mcpRpc(server, token, 'tools/call', { name, arguments: args }, siteId);
  return rpc.result as Record<string, any>;
}

function mcpText(result: Record<string, any>): string {
  return ((result.content ?? []) as Array<{ type: string; text?: string }>)
    .filter((item) => item.type === 'text' && item.text)
    .map((item) => item.text)
    .join('\n');
}

function mcpStructured(result: Record<string, any>): Record<string, any> {
  if (result.structuredContent && typeof result.structuredContent === 'object') {
    return result.structuredContent as Record<string, any>;
  }
  const text = mcpText(result);
  if (!text) throw new Error('MCP tool result has no structured content');
  return JSON.parse(text) as Record<string, any>;
}

function resetMcpRequestID(): void {
  mcpRequestID = 1;
}

async function readDownloadBuffer(download: {
  path: () => Promise<string | null>;
}): Promise<Buffer> {
  const downloadedPath = await download.path();
  if (!downloadedPath) throw new Error('browser download path is unavailable');
  return fs.readFileSync(downloadedPath);
}

async function runDesktopCaptureInUI(
  page: Page,
  siteId: string,
  outputPath: string,
  options: { inline: boolean; maxInlineBytes?: number }
): Promise<PluginExecEnvelope> {
  await page.getByTestId('plugin-schema-input-action').selectOption('capture');
  await page.getByTestId('plugin-schema-input-target').selectOption('primary');
  await page.getByTestId('plugin-schema-input-output_path').fill(outputPath);
  const inline = page.getByTestId('plugin-schema-input-inline');
  if (options.inline) {
    await inline.check();
  } else {
    await inline.uncheck();
  }
  if (options.maxInlineBytes !== undefined) {
    await page
      .getByTestId('plugin-schema-input-max_inline_bytes')
      .fill(String(options.maxInlineBytes));
  }
  const responsePromise = page.waitForResponse(
    (response) =>
      response.url().endsWith(`/api/sites/${siteId}/plugins/exec`) &&
      response.request().method() === 'POST'
  );
  await page.getByTestId('plugin-execute-btn').click();
  const response = await responsePromise;
  expect(response.status()).toBe(200);
  return (await response.json()) as PluginExecEnvelope;
}

test.describe('desktop.screenshot headless, API and MCP integration', () => {
  test('五运行时支持矩阵与不支持运行时零派发', async () => {
    test.setTimeout(180_000);
    resetMcpRequestID();
    const server = await startHeadlessServer('noone-desktop-matrix-');
    const client = await createSessionClient(server);
    try {
      const runtimes: DesktopScreenshotRuntime[] = ['java', 'dotnet', 'nodejs', 'php', 'asp'];
      for (const runtime of runtimes) {
        const host = await startDesktopScreenshotHost(runtime, { headless: true });
        try {
          const site = await createConnectedSite(client, host, `Desktop ${runtime}`, undefined);
          const descriptor = await getDesktopDescriptor(client, site.id);
          const framesBefore = await host.frames();
          const execution = await execDesktop(client, site.id, { action: 'probe' });

          if (runtime === 'java') {
            expect(descriptor.supported).toBe(true);
            expect(descriptor.variant).toBe('java5-universal');
            expect(descriptor.size_bytes).toBeGreaterThan(0);
            expect(execution.status, JSON.stringify(execution.data)).toBe(200);
            const result = (execution.data.result ?? {}) as Record<string, string>;
            expect(result.ok).toBe('1');
            expect(result.action).toBe('probe');
            expect(result.available).toBe('0');
            expect(result.reason_code).toBe('headless_jvm');
            expect(await host.frames()).toBeGreaterThan(framesBefore);
            continue;
          }

          const expectedReason =
            runtime === 'dotnet' ? 'unsupported_platform' : 'unsupported_runtime';
          expect(descriptor.supported).toBe(false);
          expect(descriptor.unsupported_reason).toBe(expectedReason);
          expect(descriptor.size_bytes).toBe(0);
          expect(descriptor.variant || '').toBe('');
          expect(execution.status, JSON.stringify(execution.data)).toBe(403);
          expect(execution.data.error_code).toBe(expectedReason);
          expect(await host.frames()).toBe(framesBefore);
          const history = await getHistory(client, site.id, '?include_response=none');
          expect(history.history[0]?.plugin_id).toBe('desktop.screenshot');
          expect(history.history[0]?.error_message).toContain(expectedReason);
          expect(history.history[0]?.has_response).toBe(false);
        } finally {
          await host.stop();
        }
      }
    } finally {
      await server.stop();
    }
  });

  test('Java headless 表单、本地校验、探测结果与历史懒加载', async ({ page }) => {
    resetMcpRequestID();
    const server = await startHeadlessServer('noone-desktop-java-form-');
    const host = await startDesktopScreenshotHost('java', { headless: true });
    const client = await createSessionClient(server);
    try {
      const site = await createConnectedSite(client, host, 'Desktop Java Headless', undefined);
      const execRequests: string[] = [];
      page.on('request', (request) => {
        if (
          request.method() === 'POST' &&
          request.url().endsWith(`/api/sites/${site.id}/plugins/exec`)
        ) {
          execRequests.push(request.url());
        }
      });

      await openDesktopPlugins(page, server, site.id);
      await expect(page.getByTestId('plugin-schema-input-action')).toHaveValue('probe');
      await expect(page.getByTestId('plugin-schema-field-target')).toHaveCount(0);
      await expect(page.getByTestId('plugin-schema-field-output_path')).toHaveCount(0);
      await expect(page.getByTestId('plugin-schema-field-max_inline_bytes')).toHaveCount(0);

      await page.getByTestId('plugin-schema-input-action').selectOption('capture');
      await expect(page.getByTestId('plugin-schema-input-target')).toHaveValue('primary');
      await expect(page.getByTestId('plugin-schema-field-display_index')).toHaveCount(0);
      await expect(page.getByTestId('plugin-schema-input-overwrite')).not.toBeChecked();
      await expect(page.getByTestId('plugin-schema-input-inline')).toBeChecked();
      await expect(page.getByTestId('plugin-schema-input-max_inline_bytes')).toHaveValue(
        '262144'
      );
      await page.getByTestId('plugin-schema-input-target').selectOption('display');
      await expect(page.getByTestId('plugin-schema-input-display_index')).toHaveValue('0');
      await page.getByTestId('plugin-schema-input-target').selectOption('primary');

      const requestsBeforeValidation = execRequests.length;
      await page.getByTestId('plugin-schema-input-max_inline_bytes').fill('0');
      await page.getByTestId('plugin-execute-btn').click();
      await expect(page.getByTestId('plugin-schema-errors')).toBeVisible();
      expect(execRequests.length).toBe(requestsBeforeValidation);

      await page.getByTestId('plugin-schema-input-max_inline_bytes').fill('262144');
      await page.getByTestId('plugin-schema-input-action').selectOption('probe');
      const probeWait = page.waitForResponse(
        (response) =>
          response.url().endsWith(`/api/sites/${site.id}/plugins/exec`) &&
          response.request().method() === 'POST'
      );
      await page.getByTestId('plugin-execute-btn').click();
      expect((await probeWait).status()).toBe(200);
      await expect(page.getByTestId('desktop-probe-unavailable')).toBeVisible();
      await expect(page.getByTestId('desktop-screenshot-result')).toContainText('headless_jvm');

      await page.getByTestId('plugin-schema-input-action').selectOption('capture');
      await page.getByTestId('plugin-schema-input-target').selectOption('primary');
      const captureWait = page.waitForResponse(
        (response) =>
          response.url().endsWith(`/api/sites/${site.id}/plugins/exec`) &&
          response.request().method() === 'POST'
      );
      await page.getByTestId('plugin-execute-btn').click();
      expect((await captureWait).status()).toBe(200);
      await expect(page.getByTestId('desktop-screenshot-error')).toContainText(
        'capability_unavailable'
      );

      const allHistory = await getHistory(client, site.id, '?include_response=none');
      expect(allHistory.history.length).toBe(2);
      for (const entry of allHistory.history) {
        expect(entry.has_response).toBe(true);
        expect(entry.response).toBeUndefined();
      }
      const newest = allHistory.history[0];
      const oneHistory = await getHistory(client, site.id, `?entry_id=${newest.id}`);
      expect(oneHistory.history).toHaveLength(1);
      expect(oneHistory.history[0]?.response?.result.error_code).toBe('capability_unavailable');
      expect(oneHistory.history[0]?.response?.result.reason_code).toBe('headless_jvm');

      await page.reload();
      await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 20_000 });
      await page.getByTestId('extension-plugin-desktop.screenshot').click();
      const historyEntry = page.getByTestId('plugins-history-entry').first();
      await expect(historyEntry).toBeVisible();
      const lazyResponsePromise = page.waitForResponse(
        (response) =>
          response.url().includes(`/api/sites/${site.id}/plugins/cache`) &&
          response.url().includes(`entry_id=${newest.id}`)
      );
      await historyEntry.getByTestId('plugins-history-toggle').click();
      expect((await lazyResponsePromise).status()).toBe(200);
      await expect(page.getByTestId('plugins-history-details')).toBeVisible();
      await expect(page.getByTestId('plugins-history-details')).toContainText(
        'capability_unavailable'
      );
    } finally {
      await host.stop();
      await server.stop();
    }
  });

  test('各运行时仅展示当前环境支持的扩展插件，不展示跨语言不支持卡片', async ({ page }) => {
    const server = await startHeadlessServer('noone-plugins-runtime-filter-ui-');
    const dotnetHost = await startDesktopScreenshotHost('dotnet');
    const phpHost = await startDesktopScreenshotHost('php');
    const aspHost = await startDesktopScreenshotHost('asp');
    const client = await createSessionClient(server);
    try {
      // 1. .NET target: backend still reports java.shiro_key as unsupported_runtime,
      // while PluginsView only shows .NET-supported extensions and never renders Unsupported cards.
      const dotnetSite = await createConnectedSite(
        client,
        dotnetHost,
        'Plugins Filter DotNet Target',
        undefined
      );
      const dotnetPluginsRes = await client.json<{ builtins: PluginDescriptor[] }>(
        'GET',
        `/api/sites/${dotnetSite.id}/plugins`
      );
      expect(dotnetPluginsRes.status, JSON.stringify(dotnetPluginsRes.data)).toBe(200);
      const dotnetShiro = dotnetPluginsRes.data.builtins.find(
        (item) => item.plugin_id === 'java.shiro_key'
      );
      expect(dotnetShiro?.supported).toBe(false);
      expect(dotnetShiro?.unsupported_reason).toBe('unsupported_runtime');

      await page.goto(`${server.baseURL}/sites/${dotnetSite.id}?tab=plugins`);
      await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId('extension-plugin-java.shiro_key')).toHaveCount(0);
      await expect(page.getByTestId('extension-plugin-unsupported')).toHaveCount(0);
      await expect(page.getByTestId('extension-plugin-dotnet.config_audit')).toBeVisible();
      await expect(page.getByTestId('extension-plugin-net.http_download')).toBeVisible();
      if (process.platform !== 'win32') {
        await expect(page.getByTestId('extension-plugin-desktop.screenshot')).toHaveCount(0);
        await expect(page.getByTestId('plugin-form-dotnet.config_audit')).toBeVisible();
      }

      // 2. PHP target: backend reports desktop.screenshot as unsupported_runtime,
      // while PluginsView hides java/dotnet/desktop extensions and auto-selects net.http_download.
      const phpSite = await createConnectedSite(
        client,
        phpHost,
        'Plugins Filter PHP Target',
        undefined
      );
      const phpDesktopDesc = await getDesktopDescriptor(client, phpSite.id);
      expect(phpDesktopDesc.supported).toBe(false);
      expect(phpDesktopDesc.unsupported_reason).toBe('unsupported_runtime');

      await page.goto(`${server.baseURL}/sites/${phpSite.id}?tab=plugins`);
      await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId('extension-plugin-desktop.screenshot')).toHaveCount(0);
      await expect(page.getByTestId('extension-plugin-java.shiro_key')).toHaveCount(0);
      await expect(page.getByTestId('extension-plugin-dotnet.config_audit')).toHaveCount(0);
      await expect(page.getByTestId('extension-plugin-unsupported')).toHaveCount(0);
      await expect(page.getByTestId('extension-plugin-net.http_download')).toBeVisible();
      await expect(page.getByTestId('httpdl-panel')).toBeVisible();

      // 3. Classic ASP target: zero official extension plugins supported; renders localized empty hint.
      const aspSite = await createConnectedSite(
        client,
        aspHost,
        'Plugins Filter ASP Target',
        undefined
      );
      await page.goto(`${server.baseURL}/sites/${aspSite.id}?tab=plugins`);
      await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.locator('[data-testid^="extension-plugin-"]')).toHaveCount(0);
      await expect(page.getByTestId('plugins-ext-list')).toContainText(
        'No official extension plugins for this runtime.'
      );

      await page.goto(`${server.baseURL}/?tab=settings`);
      await page.getByTestId('locale-option-zh').click();
      await page.goto(`${server.baseURL}/sites/${aspSite.id}?tab=plugins`);
      await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.locator('[data-testid^="extension-plugin-"]')).toHaveCount(0);
      await expect(page.getByTestId('plugins-ext-list')).toContainText(
        '当前运行时暂无官方扩展插件。'
      );

      await page.goto(`${server.baseURL}/?tab=settings`);
      await page.getByTestId('locale-option-en').click();
      await page.goto(`${server.baseURL}/sites/${aspSite.id}?tab=plugins`);
      await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId('plugins-ext-list')).toContainText(
        'No official extension plugins for this runtime.'
      );
    } finally {
      await aspHost.stop();
      await phpHost.stop();
      await dotnetHost.stop();
      await server.stop();
    }
  });

  test('裁剪 JRE 可完成类加载并返回 desktop_module_missing', async () => {
    test.setTimeout(180_000);
    const server = await startHeadlessServer('noone-desktop-cropped-jre-');
    const host = await startDesktopScreenshotHost('java', {
      headless: false,
      croppedJre: true,
    });
    const client = await createSessionClient(server);
    try {
      expect(host.javaReady?.desktop_module_present).toBe(false);
      const site = await createConnectedSite(client, host, 'Desktop Cropped JRE', undefined);
      const probe = await execDesktop(client, site.id, { action: 'probe' });
      expect(probe.status, JSON.stringify(probe.data)).toBe(200);
      const probeResult = (probe.data.result ?? {}) as Record<string, string>;
      expect(probeResult.ok).toBe('1');
      expect(probeResult.available).toBe('0');
      expect(probeResult.desktop_module_present).toBe('0');
      expect(probeResult.reason_code).toBe('desktop_module_missing');

      const capture = await execDesktop(client, site.id, {
        action: 'capture',
        target: 'primary',
        inline: '0',
      });
      expect(capture.status, JSON.stringify(capture.data)).toBe(200);
      const captureResult = (capture.data.result ?? {}) as Record<string, string>;
      expect(captureResult.ok).toBe('0');
      expect(captureResult.error_code).toBe('capability_unavailable');
      expect(captureResult.reason_code).toBe('desktop_module_missing');
    } finally {
      await host.stop();
      await server.stop();
    }
  });

  test('Web API allowed_roots 越界在分发前拒绝并写入历史与审计', async () => {
    const server = await startHeadlessServer('noone-desktop-allowed-roots-');
    const host = await startDesktopScreenshotHost('java', { headless: true });
    const client = await createSessionClient(server);
    const allowedRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-desktop-root-'));
    const outsideRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-desktop-out-'));
    try {
      const site = await createConnectedSite(client, host, 'Desktop Allowed Roots', undefined);
      const framesBefore = await host.frames();
      const cases = [
        {
          args: {
            action: 'capture',
            output_path: path.join(outsideRoot, 'outside.png'),
            allowed_roots: allowedRoot,
          },
          reason: 'path_outside_allowed_roots',
        },
        {
          args: {
            action: 'capture',
            allowed_roots: allowedRoot,
          },
          reason: 'path_required_for_allowed_roots',
        },
      ];
      for (const item of cases) {
        const denied = await execDesktop(client, site.id, item.args);
        expect(denied.status, JSON.stringify(denied.data)).toBe(403);
        expect(denied.data.error_code).toBe('permission_denied');
        expect(denied.data.reason_code).toBe(item.reason);
      }
      expect(await host.frames()).toBe(framesBefore);

      const history = await getHistory(client, site.id, '?include_response=none');
      expect(history.history.length).toBe(2);
      expect(history.history.every((entry) => entry.plugin_id === 'desktop.screenshot')).toBe(true);
      expect(history.history.every((entry) => entry.error_message?.includes('permission_denied'))).toBe(
        true
      );
      expect(history.history.every((entry) => !entry.has_response)).toBe(true);

      const activity = await client.json<{ items: Array<Record<string, any>> }>(
        'GET',
        `/api/activity?site_id=${site.id}&action=plugin.exec&decision=deny`
      );
      expect(activity.status, JSON.stringify(activity.data)).toBe(200);
      expect(activity.data.items.length).toBeGreaterThanOrEqual(2);
      const reasons = activity.data.items.map((item) => item.details?.result?.reason_code);
      expect(reasons).toContain('path_outside_allowed_roots');
      expect(reasons).toContain('path_required_for_allowed_roots');
    } finally {
      fs.rmSync(allowedRoot, { recursive: true, force: true });
      fs.rmSync(outsideRoot, { recursive: true, force: true });
      await host.stop();
      await server.stop();
    }
  });

  test('MCP 工具投影、授权与路径越界在分发前拒绝', async () => {
    test.setTimeout(180_000);
    resetMcpRequestID();
    const server = await startHeadlessServer('noone-desktop-mcp-');
    const javaHost = await startDesktopScreenshotHost('java', { headless: true });
    const phpHost = await startDesktopScreenshotHost('php');
    const client = await createSessionClient(server);
    const allowedRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-mcp-desktop-'));
    const outsidePath = path.join(os.tmpdir(), 'noone-mcp-outside.png');
    try {
      const javaSite = await createConnectedSite(client, javaHost, 'MCP Desktop Java', undefined);
      const phpSite = await createConnectedSite(client, phpHost, 'MCP Desktop PHP', undefined);
      const token = await rotateMCPKey(client);
      const javaTools = await mcpTools(server, token, javaSite.id);
      const phpTools = await mcpTools(server, token, phpSite.id);
      expect(javaTools).toContain('capture_desktop');
      expect(phpTools).not.toContain('capture_desktop');

      const framesBefore = await javaHost.frames();
      const unauthorized = await mcpCall(server, token, 'capture_desktop', {
        site_id: javaSite.id,
        action: 'capture',
        target: 'primary',
        output_path: path.join(allowedRoot, 'unauthorized.png'),
      });
      expect(unauthorized.isError).toBe(true);
      expect(mcpText(unauthorized)).toContain('authorization_required');
      expect(await javaHost.frames()).toBe(framesBefore);
      expect((await getHistory(client, javaSite.id)).history).toHaveLength(0);

      await setMCPPermission(client, javaSite.id, ['plugin:manage'], [allowedRoot]);
      const captureDenied = await mcpCall(server, token, 'capture_desktop', {
        site_id: javaSite.id,
        action: 'capture',
        target: 'primary',
        output_path: outsidePath,
      });
      expect(captureDenied.isError).toBe(true);
      expect(mcpText(captureDenied)).toContain('permission_denied');
      expect(mcpText(captureDenied)).toContain('path_outside_allowed_roots');

      const execDenied = await mcpCall(server, token, 'exec_plugin', {
        site_id: javaSite.id,
        plugin_id: 'desktop.screenshot',
        args: {
          action: 'capture',
          output_path: outsidePath,
        },
      });
      expect(execDenied.isError).toBe(true);
      expect(mcpText(execDenied)).toContain('permission_denied');
      expect(mcpText(execDenied)).toContain('path_outside_allowed_roots');
      expect(await javaHost.frames()).toBe(framesBefore);
      expect((await getHistory(client, javaSite.id)).history).toHaveLength(0);

      for (const action of ['mcp.capture_desktop', 'mcp.exec_plugin']) {
        const audit = await client.json<{ items: Array<Record<string, any>> }>(
          'GET',
          `/api/activity?site_id=${javaSite.id}&action=${action}&decision=deny`
        );
        expect(audit.status, JSON.stringify(audit.data)).toBe(200);
        expect(
          audit.data.items.some(
            (item) =>
              item.result_code === 'permission_denied' &&
              item.details?.result?.reason_code === 'path_outside_allowed_roots'
          )
        ).toBe(true);
      }

      const probeCall = await mcpCall(server, token, 'capture_desktop', {
        site_id: javaSite.id,
        action: 'probe',
      });
      expect(probeCall.isError).not.toBe(true);
      const probePayload = mcpStructured(probeCall);
      expect(probePayload.result?.ok).toBe('1');
      expect(probePayload.result?.available).toBe('0');
      expect(probePayload.result?.reason_code).toBe('headless_jvm');
      expect(await javaHost.frames()).toBeGreaterThan(framesBefore);
    } finally {
      fs.rmSync(allowedRoot, { recursive: true, force: true });
      fs.rmSync(outsidePath, { force: true });
      await javaHost.stop();
      await phpHost.stop();
      await server.stop();
    }
  });

  test('Non-Body 响应载体在 Plugins 视图显示降级警告', async ({ page }) => {
    const server = await startHeadlessServer('noone-desktop-carrier-warning-');
    const host = await startDesktopScreenshotHost('java', {
      headless: true,
      responseCarrier: 'header',
      responseEncoding: 'base64url',
      responseField: 'X-Desktop-Frame',
      responseContentType: 'text/plain; charset=utf-8',
    });
    const client = await createSessionClient(server);
    try {
      const profile = carrierTrafficProfile(
        'header',
        'X-Desktop-Frame',
        'text/plain; charset=utf-8',
        host.pskHex
      );
      const site = await createConnectedSite(client, host, 'Desktop Header Carrier', profile);
      await page.goto(`${server.baseURL}/sites/${site.id}?tab=plugins`);
      await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId('plugins-desktop-non-body-response-warning')).toContainText(
        'header'
      );
      await expect(page.getByTestId('plugins-non-body-carrier-warning')).toHaveCount(0);
    } finally {
      await host.stop();
      await server.stop();
    }
  });
});

test.describe('desktop.screenshot graphical capture @graphical', () => {
  test.skip(graphicalCondition, 'Requires Linux X11 graphical desktop');

  test('显示器拓扑、目标选择、路径、覆盖、内联阈值与文件交付 @graphical', async () => {
    test.setTimeout(180_000);
    const server = await startHeadlessServer('noone-desktop-graphical-api-');
    const host = await startDesktopScreenshotHost('java', { headless: false });
    const client = await createSessionClient(server);
    const tempRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-desktop-files-'));
    try {
      const site = await createConnectedSite(client, host, 'Desktop Graphical Java', undefined);
      const probe = await execDesktop(client, site.id, { action: 'probe' });
      expect(probe.status, JSON.stringify(probe.data)).toBe(200);
      const probeResult = (probe.data.result ?? {}) as Record<string, string>;
      expect(probeResult.ok).toBe('1');
      expect(probeResult.available).toBe('1');
      const displays = JSON.parse(probeResult.displays_json || '[]') as Array<Record<string, any>>;
      expect(displays.length).toBeGreaterThan(0);

      const expectDual = process.env.DESKTOP_SCREENSHOT_EXPECT_DUAL_DISPLAY === '1';
      if (expectDual) {
        expect(displays).toHaveLength(2);
        expect(Number(probeResult.display_count)).toBe(2);
        const primary = displays.find((item) => item.primary === 1 || item.primary === true);
        const secondary = displays.find((item) => item !== primary);
        expect(primary).toMatchObject({ x: 0, y: 0, width: 1280, height: 1080 });
        expect(secondary).toMatchObject({ x: -1280, y: 0, width: 1280, height: 1080 });
      }

      const primaryDisplay = displays.find((item) => item.primary === 1 || item.primary === true) ??
        displays[0];
      const primaryCapture = await execDesktop(client, site.id, {
        action: 'capture',
        target: 'primary',
        inline: '1',
        max_inline_bytes: '524288',
      });
      expect(primaryCapture.status, JSON.stringify(primaryCapture.data)).toBe(200);
      const primaryResult = (primaryCapture.data.result ?? {}) as Record<string, string>;
      expect(primaryResult.ok).toBe('1');
      expect(primaryResult.temporary).toBe('1');
      expect(primaryResult.mime_type).toBe('image/png');
      expect(primaryResult.inline_included).toBe('1');
      expect(primaryResult.inline_skipped_reason || '').toBe('');
      expect(primaryResult.width).toBe(String(primaryDisplay.width));
      expect(primaryResult.height).toBe(String(primaryDisplay.height));

      const inlineBytes = Buffer.from(primaryResult.image_base64, 'base64');
      const inlineInfo = assertPng(inlineBytes);
      expect(inlineInfo).toEqual({
        width: Number(primaryResult.width),
        height: Number(primaryResult.height),
      });
      expect(primaryResult.file_size).toBe(String(inlineBytes.length));
      expect(primaryResult.sha256).toBe(sha256Hex(inlineBytes));
      const tempTargetPath = primaryResult.path;
      expect(fs.existsSync(tempTargetPath)).toBe(true);
      expect(sha256Hex(fs.readFileSync(tempTargetPath))).toBe(primaryResult.sha256);

      const allPath = path.join(tempRoot, 'all.png');
      const allCapture = await execDesktop(client, site.id, {
        action: 'capture',
        target: 'all',
        output_path: allPath,
        inline: '0',
      });
      expect(allCapture.status, JSON.stringify(allCapture.data)).toBe(200);
      const allResult = (allCapture.data.result ?? {}) as Record<string, string>;
      expect(allResult.ok).toBe('1');
      expect(allResult.temporary).toBe('0');
      expect(allResult.inline_included).toBe('0');
      expect(allResult.image_base64 || '').toBe('');
      const allBytes = fs.readFileSync(allPath);
      const allInfo = assertPng(allBytes);
      expect(allInfo.width).toBe(Number(allResult.width));
      expect(allInfo.height).toBe(Number(allResult.height));
      expect(allResult.sha256).toBe(sha256Hex(allBytes));
      if (expectDual) {
        expect(allInfo).toEqual({ width: 2560, height: 1080 });
      } else {
        expect(allInfo.width).toBeGreaterThanOrEqual(Number(primaryDisplay.width));
      }

      const selectedDisplay = expectDual
        ? displays.find((item) => item !== primaryDisplay)!
        : primaryDisplay;
      const displayPath = path.join(tempRoot, 'display.png');
      const displayCapture = await execDesktop(client, site.id, {
        action: 'capture',
        target: 'display',
        display_index: String(selectedDisplay.index),
        output_path: displayPath,
        inline: '0',
      });
      const displayResult = (displayCapture.data.result ?? {}) as Record<string, string>;
      expect(displayResult.ok).toBe('1');
      expect(displayResult.display_index).toBe(String(selectedDisplay.index));
      expect(displayResult.width).toBe(String(selectedDisplay.width));
      expect(displayResult.height).toBe(String(selectedDisplay.height));
      expect(assertPng(fs.readFileSync(displayPath))).toEqual({
        width: selectedDisplay.width,
        height: selectedDisplay.height,
      });

      const invalidDisplay = await execDesktop(client, site.id, {
        action: 'capture',
        target: 'display',
        display_index: '32',
        inline: '0',
      });
      const invalidResult = (invalidDisplay.data.result ?? {}) as Record<string, string>;
      expect(invalidResult.ok).toBe('0');
      expect(invalidResult.error_code).toBe('display_not_found');

      const allBytesBefore = fs.readFileSync(allPath);
      const noOverwrite = await execDesktop(client, site.id, {
        action: 'capture',
        target: 'all',
        output_path: allPath,
        overwrite: '0',
        inline: '0',
      });
      const noOverwriteResult = (noOverwrite.data.result ?? {}) as Record<string, string>;
      expect(noOverwriteResult.ok).toBe('0');
      expect(noOverwriteResult.error_code).toBe('already_exists');
      expect(sha256Hex(fs.readFileSync(allPath))).toBe(sha256Hex(allBytesBefore));

      const overwrite = await execDesktop(client, site.id, {
        action: 'capture',
        target: 'all',
        output_path: allPath,
        overwrite: '1',
        inline: '0',
      });
      const overwriteResult = (overwrite.data.result ?? {}) as Record<string, string>;
      expect(overwriteResult.ok).toBe('1');
      const overwrittenInfo = assertPng(fs.readFileSync(allPath));
      expect(overwrittenInfo.width).toBe(allInfo.width);
      expect(overwrittenInfo.height).toBe(allInfo.height);

      const smallPath = path.join(tempRoot, 'small-inline.png');
      const smallInline = await execDesktop(client, site.id, {
        action: 'capture',
        target: 'primary',
        output_path: smallPath,
        inline: '1',
        max_inline_bytes: '1024',
      });
      const smallResult = (smallInline.data.result ?? {}) as Record<string, string>;
      expect(smallResult.ok).toBe('1');
      expect(smallResult.inline_included).toBe('0');
      expect(smallResult.inline_skipped_reason).toBe('image_exceeds_max_inline_bytes');
      expect(smallResult.image_base64 || '').toBe('');
      const smallBytes = fs.readFileSync(smallPath);
      assertPng(smallBytes);
      expect(smallResult.sha256).toBe(sha256Hex(smallBytes));

      const download = await client.raw(
        'GET',
        `/api/sites/${site.id}/files/download?path=${encodeURIComponent(smallPath)}`
      );
      expect(download.status).toBe(200);
      expect(download.headers.get('content-type')).toBe('application/octet-stream');
      expect(download.headers.get('content-disposition')).toContain('small-inline.png');
      expect(download.headers.get('x-NoOne-sha256')).toBe(sha256Hex(smallBytes));
      expect(download.headers.get('x-NoOne-checksum')).toBeTruthy();
      expect(Buffer.from(await download.arrayBuffer()).equals(smallBytes)).toBe(true);

      const saveWorkspace = await client.json<Record<string, any>>(
        'POST',
        `/api/sites/${site.id}/files/download-to-workspace`,
        { path: smallPath, save_as: 'workspace-desktop.png' }
      );
      expect(saveWorkspace.status, JSON.stringify(saveWorkspace.data)).toBe(200);
      const localPath = String(saveWorkspace.data.local_path || '');
      expect(localPath).not.toBe('');
      expect(fs.existsSync(localPath)).toBe(true);
      expect(fs.readFileSync(localPath).equals(smallBytes)).toBe(true);

      const deleted = await client.json<Record<string, any>>(
        'POST',
        `/api/sites/${site.id}/files/delete`,
        { path: smallPath, recursive: false }
      );
      expect(deleted.status, JSON.stringify(deleted.data)).toBe(200);
      expect(fs.existsSync(smallPath)).toBe(false);

      fs.rmSync(tempTargetPath, { force: true });
    } finally {
      fs.rmSync(tempRoot, { recursive: true, force: true });
      await host.stop();
      await server.stop();
    }
  });

  test('内联结果预览、复制、本地保存、浏览器下载、工作区传输、打开目录与删除 @graphical', async ({
    page,
    context,
  }) => {
    test.setTimeout(240_000);
    const server = await startHeadlessServer('noone-desktop-graphical-ui-');
    const host = await startDesktopScreenshotHost('java', { headless: false });
    const client = await createSessionClient(server);
    const tempRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-desktop-ui-'));
    try {
      const site = await createConnectedSite(client, host, 'Desktop Graphical UI', undefined);
      await installClipboardSpy(context);
      await openDesktopPlugins(page, server, site.id);

      const outputPath = path.join(tempRoot, 'ui-inline.png');
      const executed = await runDesktopCaptureInUI(page, site.id, outputPath, {
        inline: true,
        maxInlineBytes: 524288,
      });
      const result = executed.result as Record<string, string>;
      expect(result.ok).toBe('1');
      expect(result.inline_included).toBe('1');
      const bytes = fs.readFileSync(outputPath);
      expect(assertPng(bytes)).toEqual({
        width: Number(result.width),
        height: Number(result.height),
      });
      expect(result.sha256).toBe(sha256Hex(bytes));

      await expect(page.getByTestId('desktop-screenshot-result')).toBeVisible();
      const preview = page.getByTestId('desktop-screenshot-preview');
      await expect(preview).toBeVisible();
      await expect(preview).toHaveAttribute('src', /^blob:/);
      await expect
        .poll(() =>
          preview.evaluate((image) => (image as HTMLImageElement).naturalWidth)
        )
        .toBeGreaterThan(0);

      await page.getByTestId('desktop-screenshot-copy-path').click();
      await expect.poll(() => readCopiedText(page)).toBe(outputPath);

      await page.getByTestId('desktop-screenshot-copy-base64').click();
      await expect.poll(() => readCopiedText(page)).toBe(result.image_base64);

      await page.getByTestId('desktop-screenshot-copy-json').click();
      await expect
        .poll(async () => {
          const copied = await readCopiedText(page);
          return copied ? JSON.parse(copied) : null;
        })
        .toEqual(result);

      await page.getByTestId('desktop-screenshot-copy-logs').click();
      await expect
        .poll(() => readCopiedText(page))
        .toBe(JSON.stringify(executed.logs ?? [], null, 2));

      const [localDownload] = await Promise.all([
        page.waitForEvent('download'),
        page.getByTestId('desktop-screenshot-save-local').click(),
      ]);
      expect(localDownload.suggestedFilename()).toBe('ui-inline.png');
      expect(await readDownloadBuffer(localDownload)).toEqual(bytes);

      const workspaceResponsePromise = page.waitForResponse(
        (response) =>
          response.url().endsWith(`/api/sites/${site.id}/files/download-to-workspace`) &&
          response.request().method() === 'POST'
      );
      await page.getByTestId('desktop-screenshot-save-workspace').click();
      const workspaceResponse = await workspaceResponsePromise;
      expect(workspaceResponse.status()).toBe(200);
      const workspaceData = (await workspaceResponse.json()) as { local_path?: string };
      const workspacePath = String(workspaceData.local_path || '');
      expect(workspacePath).not.toBe('');
      expect(fs.existsSync(workspacePath)).toBe(true);
      expect(fs.readFileSync(workspacePath)).toEqual(bytes);

      const [browserDownload] = await Promise.all([
        page.waitForEvent('download'),
        page.getByTestId('desktop-screenshot-browser-download').click(),
      ]);
      expect(browserDownload.suggestedFilename()).toBe('ui-inline.png');
      expect(await readDownloadBuffer(browserDownload)).toEqual(bytes);

      await page.getByTestId('desktop-screenshot-open-dir').click();
      await expect(page.getByTestId('file-manager-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId('fs-resolved-path')).toHaveText(fs.realpathSync(tempRoot));

      await page.getByTestId('site-nav-plugins').click();
      await expect(page.getByTestId('desktop-screenshot-result')).toBeVisible();
      await page.getByTestId('desktop-screenshot-delete').click();
      await expect(page.getByTestId('desktop-screenshot-delete-dialog')).toBeVisible();
      const deleteResponsePromise = page.waitForResponse(
        (response) =>
          response.url().endsWith(`/api/sites/${site.id}/files/delete`) &&
          response.request().method() === 'POST'
      );
      await page.getByTestId('desktop-screenshot-delete-confirm').click();
      expect((await deleteResponsePromise).status()).toBe(200);
      await expect(page.getByTestId('desktop-screenshot-delete')).toHaveCount(0);
      await expect(page.getByTestId('desktop-screenshot-result')).toContainText(
        'The remote screenshot was deleted.'
      );
      expect(fs.existsSync(outputPath)).toBe(false);
    } finally {
      fs.rmSync(tempRoot, { recursive: true, force: true });
      await host.stop();
      await server.stop();
    }
  });

  test('非内联结果加载远程预览并通过传输产物保存到本地 @graphical', async ({ page }) => {
    test.setTimeout(180_000);
    const server = await startHeadlessServer('noone-desktop-graphical-preview-');
    const host = await startDesktopScreenshotHost('java', { headless: false });
    const client = await createSessionClient(server);
    const tempRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-desktop-preview-'));
    try {
      const site = await createConnectedSite(client, host, 'Desktop Graphical Preview', undefined);
      await openDesktopPlugins(page, server, site.id);

      const outputPath = path.join(tempRoot, 'non-inline.png');
      const executed = await runDesktopCaptureInUI(page, site.id, outputPath, { inline: false });
      const result = executed.result as Record<string, string>;
      expect(result.ok).toBe('1');
      expect(result.inline_included).toBe('0');
      expect(result.image_base64 || '').toBe('');
      const bytes = fs.readFileSync(outputPath);
      assertPng(bytes);
      expect(result.sha256).toBe(sha256Hex(bytes));
      await expect(page.getByTestId('desktop-screenshot-preview')).toHaveCount(0);

      const previewResponsePromise = page.waitForResponse(
        (response) =>
          response.url().includes(`/api/sites/${site.id}/files/download?`) &&
          response.request().method() === 'GET'
      );
      await page.getByTestId('desktop-screenshot-load-preview').click();
      expect((await previewResponsePromise).status()).toBe(200);
      await expect(page.getByTestId('desktop-screenshot-preview')).toBeVisible();
      await expect(page.getByTestId('desktop-screenshot-preview')).toHaveAttribute('src', /^blob:/);

      const transferResponsePromise = page.waitForResponse(
        (response) =>
          response.url().endsWith(`/api/sites/${site.id}/files/transfers/download`) &&
          response.request().method() === 'POST'
      );
      const artifactResponsePromise = page.waitForResponse(
        (response) =>
          /\/api\/sites\/[^/]+\/files\/transfers\/[^/]+\/artifact$/.test(
            new URL(response.url()).pathname
          ) && response.request().method() === 'GET'
      );
      const downloadPromise = page.waitForEvent('download');
      await page.getByTestId('desktop-screenshot-save-local').click();
      const transferResponse = await transferResponsePromise;
      expect(transferResponse.status()).toBe(202);
      const transferData = (await transferResponse.json()) as {
        transfer?: { id?: string };
      };
      const transferID = String(transferData.transfer?.id || '');
      expect(transferID).not.toBe('');
      const artifactResponse = await artifactResponsePromise;
      expect(artifactResponse.status()).toBe(200);
      expect(artifactResponse.url()).toContain(`/files/transfers/${transferID}/artifact`);
      expect(
        artifactResponse.headers()['x-NoOne-sha256'] ||
          artifactResponse.headers()['x-NoOne-sha256'.toLowerCase()]
      ).toBe(result.sha256);
      const download = await downloadPromise;
      expect(download.suggestedFilename()).toBe('non-inline.png');
      expect(await readDownloadBuffer(download)).toEqual(bytes);
    } finally {
      fs.rmSync(tempRoot, { recursive: true, force: true });
      await host.stop();
      await server.stop();
    }
  });

  test('历史响应懒加载后回放结果卡并加载文件预览 @graphical', async ({ page }) => {
    test.setTimeout(180_000);
    const server = await startHeadlessServer('noone-desktop-graphical-history-');
    const host = await startDesktopScreenshotHost('java', { headless: false });
    const client = await createSessionClient(server);
    const tempRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-desktop-history-'));
    try {
      const site = await createConnectedSite(client, host, 'Desktop Graphical History', undefined);
      const outputPath = path.join(tempRoot, 'history.png');
      const capture = await execDesktop(client, site.id, {
        action: 'capture',
        target: 'primary',
        output_path: outputPath,
        inline: '0',
      });
      expect(capture.status, JSON.stringify(capture.data)).toBe(200);
      expect((capture.data.result as Record<string, string>).ok).toBe('1');

      const history = await getHistory(client, site.id, '?include_response=none');
      const newest = history.history[0];
      expect(newest?.plugin_id).toBe('desktop.screenshot');
      expect(newest?.has_response).toBe(true);
      expect(newest?.response).toBeUndefined();

      await openDesktopPlugins(page, server, site.id);
      await page.reload();
      await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 20_000 });
      await page.getByTestId('extension-plugin-desktop.screenshot').click();
      const entry = page.getByTestId('plugins-history-entry').first();
      await expect(entry).toBeVisible();
      const lazyResponsePromise = page.waitForResponse(
        (response) =>
          response.url().includes(`/api/sites/${site.id}/plugins/cache`) &&
          response.url().includes(`entry_id=${newest!.id}`)
      );
      await entry.getByTestId('plugins-history-toggle').click();
      expect((await lazyResponsePromise).status()).toBe(200);
      const details = page.getByTestId('plugins-history-details');
      await expect(details).toBeVisible();
      const resultCard = details.getByTestId('desktop-screenshot-result');
      await expect(resultCard).toBeVisible();
      await expect(resultCard).toContainText(outputPath);
      await expect(details.getByTestId('desktop-screenshot-preview')).toHaveCount(0);

      const previewResponsePromise = page.waitForResponse(
        (response) =>
          response.url().includes(`/api/sites/${site.id}/files/download?`) &&
          response.request().method() === 'GET'
      );
      await details.getByTestId('desktop-screenshot-load-preview').click();
      expect((await previewResponsePromise).status()).toBe(200);
      const preview = details.getByTestId('desktop-screenshot-preview');
      await expect(preview).toBeVisible();
      await expect(preview).toHaveAttribute('src', /^blob:/);
    } finally {
      fs.rmSync(tempRoot, { recursive: true, force: true });
      await host.stop();
      await server.stop();
    }
  });

  for (const carrierCase of [
    {
      carrier: 'header' as const,
      field: 'X-Desktop-Frame',
      contentType: 'text/plain; charset=utf-8',
    },
    {
      carrier: 'cookie' as const,
      field: 'nnep_desktop_frame',
      contentType: 'application/json',
    },
  ]) {
    test(`${carrierCase.carrier} 响应载体捕获强制关闭内联 @graphical`, async () => {
      test.setTimeout(180_000);
      const server = await startHeadlessServer(
        `noone-desktop-graphical-${carrierCase.carrier}-`
      );
      const host = await startDesktopScreenshotHost('java', {
        headless: false,
        responseCarrier: carrierCase.carrier,
        responseEncoding: 'base64url',
        responseField: carrierCase.field,
        responseContentType: carrierCase.contentType,
      });
      const client = await createSessionClient(server);
      const tempRoot = fs.mkdtempSync(
        path.join(os.tmpdir(), `noone-desktop-${carrierCase.carrier}-`)
      );
      try {
        const profile = carrierTrafficProfile(
          carrierCase.carrier,
          carrierCase.field,
          carrierCase.contentType,
          host.pskHex
        );
        const site = await createConnectedSite(
          client,
          host,
          `Desktop ${carrierCase.carrier} Carrier`,
          profile
        );
        const outputPath = path.join(tempRoot, `${carrierCase.carrier}.png`);
        const framesBefore = await host.frames();
        const capture = await execDesktop(client, site.id, {
          action: 'capture',
          target: 'primary',
          output_path: outputPath,
          inline: '1',
          max_inline_bytes: '524288',
        });
        expect(capture.status, JSON.stringify(capture.data)).toBe(200);
        const result = capture.data.result as Record<string, string>;
        expect(result.ok).toBe('1');
        expect(result.inline_included).toBe('0');
        expect(result.inline_skipped_reason).toBe('non_body_response_carrier');
        expect(result.image_base64 || '').toBe('');
        const bytes = fs.readFileSync(outputPath);
        expect(assertPng(bytes)).toEqual({
          width: Number(result.width),
          height: Number(result.height),
        });
        expect(result.sha256).toBe(sha256Hex(bytes));
        expect(await host.frames()).toBeGreaterThan(framesBefore);
      } finally {
        fs.rmSync(tempRoot, { recursive: true, force: true });
        await host.stop();
        await server.stop();
      }
    });
  }

  test('MCP capture_desktop 默认不内联并返回显式 image/png 内容块 @graphical', async () => {
    test.setTimeout(180_000);
    resetMcpRequestID();
    const server = await startHeadlessServer('noone-desktop-graphical-mcp-');
    const host = await startDesktopScreenshotHost('java', { headless: false });
    const client = await createSessionClient(server);
    const tempRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-desktop-mcp-'));
    try {
      const site = await createConnectedSite(client, host, 'Desktop Graphical MCP', undefined);
      const token = await rotateMCPKey(client);
      await setMCPPermission(client, site.id, ['plugin:manage'], [tempRoot]);

      const defaultPath = path.join(tempRoot, 'mcp-default.png');
      const defaultCall = await mcpCall(server, token, 'capture_desktop', {
        site_id: site.id,
        action: 'capture',
        target: 'primary',
        output_path: defaultPath,
      });
      expect(defaultCall.isError).not.toBe(true);
      const defaultPayload = mcpStructured(defaultCall);
      const defaultResult = defaultPayload.result as Record<string, string>;
      expect(defaultResult.ok).toBe('1');
      expect(defaultResult.inline_included).toBe('0');
      expect(defaultResult.image_base64).toBeUndefined();
      expect(
        ((defaultCall.content ?? []) as Array<{ type?: string }>).some(
          (item) => item.type === 'image'
        )
      ).toBe(false);
      const defaultBytes = fs.readFileSync(defaultPath);
      assertPng(defaultBytes);
      expect(defaultResult.sha256).toBe(sha256Hex(defaultBytes));

      const inlinePath = path.join(tempRoot, 'mcp-inline.png');
      const inlineCall = await mcpCall(server, token, 'capture_desktop', {
        site_id: site.id,
        action: 'capture',
        target: 'primary',
        output_path: inlinePath,
        inline: true,
        max_inline_bytes: 524288,
      });
      expect(inlineCall.isError).not.toBe(true);
      const inlinePayload = mcpStructured(inlineCall);
      const inlineResult = inlinePayload.result as Record<string, string>;
      expect(inlineResult.ok).toBe('1');
      expect(inlineResult.inline_included).toBe('1');
      const imageContent = ((inlineCall.content ?? []) as Array<Record<string, any>>).find(
        (item) => item.type === 'image'
      );
      expect(imageContent?.mimeType).toBe('image/png');
      const imageBytes = Buffer.from(String(imageContent?.data || ''), 'base64');
      const fileBytes = fs.readFileSync(inlinePath);
      assertPng(imageBytes);
      expect(imageBytes.equals(fileBytes)).toBe(true);
      expect(inlineResult.sha256).toBe(sha256Hex(imageBytes));
    } finally {
      fs.rmSync(tempRoot, { recursive: true, force: true });
      await host.stop();
      await server.stop();
    }
  });
});
