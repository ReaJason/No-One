import { expect, test, type Page } from '@playwright/test';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { installClipboardSpy, readCopiedText } from './helpers/clipboard';
import {
  startDesktopScreenshotHost,
  type DesktopScreenshotHost,
} from './helpers/desktopScreenshotHosts';
import { readDownloadBuffer } from './helpers/downloads';
import {
  createSessionClient,
  startHeadlessServer,
  type HeadlessServerHandle,
  type JsonResponse,
  type SessionClient,
} from './helpers/server';

const graphicalCondition =
  process.platform !== 'linux' ||
  !process.env.DISPLAY ||
  process.env.DESKTOP_SCREENSHOT_E2E_GRAPHICAL !== '1';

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
  const descriptor = response.data.builtins.find((item) => item.plugin_id === 'desktop.screenshot');
  if (!descriptor) throw new Error('desktop.screenshot descriptor is missing');
  return descriptor;
}

async function execDesktop(
  client: SessionClient,
  siteId: string,
  args: Record<string, string>
): Promise<JsonResponse> {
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

test.describe('desktop.screenshot headless UI integration', () => {
  test('Java headless 表单、本地校验、探测结果与历史懒加载', async ({ page }) => {
    const server = await startHeadlessServer('noone-desktop-java-form-');
    const host = await startDesktopScreenshotHost('java', { headless: true });
    const client = await createSessionClient(server.baseURL);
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
      await expect(page.getByTestId('plugin-schema-input-max_inline_bytes')).toHaveValue('262144');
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
    const client = await createSessionClient(server.baseURL);
    try {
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

  test('Non-Body 响应载体在 Plugins 视图显示降级警告', async ({ page }) => {
    const server = await startHeadlessServer('noone-desktop-carrier-warning-');
    const host = await startDesktopScreenshotHost('java', {
      headless: true,
      responseCarrier: 'header',
      responseEncoding: 'base64url',
      responseField: 'X-Desktop-Frame',
      responseContentType: 'text/plain; charset=utf-8',
    });
    const client = await createSessionClient(server.baseURL);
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

  test('内联结果预览、复制、本地保存、浏览器下载、工作区传输、打开目录与删除 @graphical', async ({
    page,
    context,
  }) => {
    test.setTimeout(240_000);
    const server = await startHeadlessServer('noone-desktop-graphical-ui-');
    const host = await startDesktopScreenshotHost('java', { headless: false });
    const client = await createSessionClient(server.baseURL);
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
      const result = executed.result;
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
        .poll(() => preview.evaluate((image) => (image as HTMLImageElement).naturalWidth))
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
      const workspacePath = workspaceData.local_path || '';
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
    const client = await createSessionClient(server.baseURL);
    const tempRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-desktop-preview-'));
    try {
      const site = await createConnectedSite(client, host, 'Desktop Graphical Preview', undefined);
      await openDesktopPlugins(page, server, site.id);

      const outputPath = path.join(tempRoot, 'non-inline.png');
      const executed = await runDesktopCaptureInUI(page, site.id, outputPath, { inline: false });
      const result = executed.result;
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
      const transferID = transferData.transfer?.id || '';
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
    const client = await createSessionClient(server.baseURL);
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
          response.url().includes(`entry_id=${newest.id}`)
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
});
