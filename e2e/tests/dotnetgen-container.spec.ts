import { expect, test, type Download, type Page } from '@playwright/test';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import {
  flushBrowserTasks,
  REPO_ROOT,
  startHeadlessServer,
  stopChildProcess,
  type HeadlessServerHandle,
} from './helpers/server';
import { openGenerator, selectWizardRuntime } from './helpers/siteWizard';

const HOST_FIXTURE_DIR = path.join(
  REPO_ROOT,
  'e2e',
  'tests',
  'fixtures',
  'dotnetgen-container-host'
);
const MODERN_CONNECTOR_PATH = path.join(
  REPO_ROOT,
  'internal',
  'assets',
  'dist',
  'NoOneConnector_net8.dll'
);
const HOST_NAMESPACE = 'DotNetContainerHostApp.Generated';
const HOST_CLASS_NAME = 'DotNetGeneratedMiddleware';
const HOST_ENDPOINT_PATH = '/api/e2egen';

interface GeneratedArtifact {
  filename: string;
  content_type: string;
  encoding: string;
  content: string;
  sha256: string;
}

interface ScriptPreviewPayload {
  draft_id: string;
  script: {
    artifacts: GeneratedArtifact[];
  };
}

interface BuiltHost {
  workDir: string;
  dllPath: string;
}

interface RunningHost {
  baseURL: string;
  proc: ChildProcess;
  stop: () => Promise<void>;
}

let server: HeadlessServerHandle | null = null;

function readDownload(download: Download): Promise<Buffer> {
  return (async () => {
    const downloadPath = await download.path();
    if (downloadPath) return fs.readFileSync(downloadPath);
    const stream = await download.createReadStream();
    if (!stream) throw new Error('download stream unavailable');
    const chunks: Buffer[] = [];
    for await (const chunk of stream) {
      chunks.push(Buffer.from(chunk));
    }
    return Buffer.concat(chunks);
  })();
}

function runDotNetBuild(projectPath: string, outputDir: string, workDir: string): void {
  try {
    execFileSync(
      'dotnet',
      ['build', projectPath, '-c', 'Release', '-o', outputDir, '--nologo', '-v', 'quiet'],
      {
        cwd: workDir,
        encoding: 'utf8',
        stdio: ['ignore', 'pipe', 'pipe'],
        timeout: 180_000,
      }
    );
  } catch (error) {
    const execErr = error as { stdout?: string | Buffer; stderr?: string | Buffer };
    const formatStream = (value: string | Buffer | undefined): string =>
      typeof value === 'string' ? value : Buffer.isBuffer(value) ? value.toString('utf8') : '';
    const details =
      error instanceof Error
        ? [error.message, formatStream(execErr.stdout), formatStream(execErr.stderr)]
        : [String(error)];
    throw new Error(`dotnet build failed\n${details.join('\n')}`, { cause: error });
  }
}

function extractHexConstant(source: string, name: string): string {
  const match = source.match(new RegExp(`const\\s+string\\s+${name}\\s*=\\s*"([0-9a-fA-F]+)"`));
  if (!match) throw new Error(`generated single-file .cs artifact did not contain ${name}`);
  return match[1].toLowerCase();
}

function buildRealHost(artifacts: GeneratedArtifact[]): BuiltHost {
  if (artifacts.length !== 1 || !artifacts[0].filename.endsWith('.cs')) {
    throw new Error(
      `expected single self-contained .cs artifact, got: ${artifacts.map((a) => a.filename).join(', ')}`
    );
  }
  const singleSource = artifacts[0];
  const workDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-dotnetgen-host-'));
  try {
    fs.copyFileSync(
      path.join(HOST_FIXTURE_DIR, 'DotNetContainerHost.csproj'),
      path.join(workDir, 'DotNetContainerHost.csproj')
    );
    fs.copyFileSync(path.join(HOST_FIXTURE_DIR, 'Program.cs'), path.join(workDir, 'Program.cs'));
    fs.writeFileSync(path.join(workDir, singleSource.filename), singleSource.content, 'utf8');
    const outputDir = path.join(workDir, 'out');
    runDotNetBuild(path.join(workDir, 'DotNetContainerHost.csproj'), outputDir, workDir);
    fs.copyFileSync(
      MODERN_CONNECTOR_PATH,
      path.join(outputDir, path.basename(MODERN_CONNECTOR_PATH))
    );
    return {
      workDir,
      dllPath: path.join(outputDir, 'DotNetContainerHost.dll'),
    };
  } catch (error) {
    fs.rmSync(workDir, { recursive: true, force: true });
    throw error;
  }
}

async function startRealHost(
  dllPath: string,
  pskHex: string,
  siteBaseIDHex: string
): Promise<RunningHost> {
  const proc = spawn('dotnet', [dllPath], {
    env: {
      ...process.env,
      NOONE_PSK_HEX: pskHex,
      NOONE_SITE_BASE_ID_HEX: siteBaseIDHex,
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  let logs = '';
  const baseURL = await new Promise<string>((resolve, reject) => {
    let settled = false;
    let buffered = '';
    const finish = (error: Error | null, value?: string) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (error) {
        reject(error);
        return;
      }
      resolve(value || '');
    };
    const timer = setTimeout(() => {
      finish(new Error(`ASP.NET Core host did not become ready\n${logs}`));
    }, 45_000);
    const consume = (chunk: Buffer, inspect: boolean) => {
      const text = chunk.toString('utf8');
      logs += text;
      if (!inspect) return;
      buffered += text;
      let newline = buffered.indexOf('\n');
      while (newline >= 0) {
        const line = buffered.slice(0, newline).replace(/\r$/, '');
        buffered = buffered.slice(newline + 1);
        if (line.startsWith('READY:')) {
          finish(null, line.slice('READY:'.length).trim());
          return;
        }
        newline = buffered.indexOf('\n');
      }
    };
    proc.stdout?.on('data', (chunk: Buffer) => consume(chunk, true));
    proc.stderr?.on('data', (chunk: Buffer) => consume(chunk, false));
    proc.once('error', (error) =>
      finish(new Error(`failed to start ASP.NET Core host: ${error.message}`))
    );
    proc.once('exit', (code, signal) =>
      finish(
        new Error(`ASP.NET Core host exited before READY (code=${code}, signal=${signal})\n${logs}`)
      )
    );
  }).catch(async (error) => {
    await stopChildProcess(proc);
    throw error;
  });

  return {
    baseURL,
    proc,
    stop: () => stopChildProcess(proc),
  };
}

function dotnetRow(page: Page, name: string) {
  return page.getByTestId('dotnet-container-row').filter({ hasText: name });
}

test.beforeAll(async () => {
  server = await startHeadlessServer('noone-e2e-dotnetgen-container-');
});

test.afterAll(async () => {
  await server?.stop();
  server = null;
});

test('advanced .NET generator and live container management end to end', async ({
  page,
  context,
}) => {
  test.setTimeout(240_000);

  let host: RunningHost | null = null;
  let hostWorkDir = '';
  try {
    await page.goto(server!.baseURL);
    await openGenerator(page);

    const catalogPromise = page.waitForResponse(
      (response) =>
        response.url().endsWith('/api/dotnetgen/catalog') && response.request().method() === 'GET'
    );
    await selectWizardRuntime(page, 'dotnet');
    const catalogResponse = await catalogPromise;
    expect(catalogResponse.ok()).toBeTruthy();
    const catalog = await catalogResponse.json();
    expect(catalog.schema_version).toMatch(/\.dotnetgen\.v1$/);
    expect(catalog.containers.map((item: { id: string }) => item.id)).toEqual([
      'iis_aspnet',
      'aspnet_core',
    ]);
    expect(catalog.templates).toHaveLength(11);
    expect(catalog.templates.map((item: { id: string }) => item.id)).toEqual(
      expect.arrayContaining([
        'iis_aspnet/http_module',
        'iis_aspnet/http_handler',
        'iis_aspnet/mvc_route',
        'iis_aspnet/mvc_controller',
        'iis_aspnet/mvc_filter',
        'iis_aspnet/virtual_path_provider',
        'aspnet_core/middleware',
        'aspnet_core/endpoint',
        'aspnet_core/mvc_controller',
        'aspnet_core/mvc_filter',
        'aspnet_core/startup_filter',
      ])
    );

    await expect(page.getByTestId('script-profile-option-iis-aspx')).toBeVisible();
    await expect(page.getByTestId('script-profile-option-iis-asmx')).toBeVisible();
    await page.getByTestId('dotnetgen-mode-advanced').click();
    await expect(page.getByTestId('dotnetgen-form')).toBeVisible();
    await expect(page.getByTestId('dotnetgen-template-metadata')).toHaveCount(0);
    await expect(page.getByTestId('dotnetgen-container-select')).toHaveValue('iis_aspnet');
    await expect(page.getByTestId('dotnetgen-component-select')).toHaveValue('http_module');
    await expect(page.getByTestId('dotnetgen-target-version-select')).toHaveValue('net35');
    await expect(page.getByTestId('dotnetgen-tier-badge')).toHaveText('.NET 3.5 Baseline');
    await expect(page.getByTestId('dotnetgen-packer-aspx')).toHaveAttribute('aria-checked', 'true');
    await expect(page.getByTestId('dotnetgen-packer-ashx')).toBeVisible();
    await expect(page.getByTestId('dotnetgen-packer-cs')).toBeVisible();
    await expect(page.getByTestId('dotnetgen-build-options-badge')).toHaveText('Default');

    const iisPreviewPromise = page.waitForResponse(
      (response) =>
        response.url().endsWith('/api/scripts/preview') && response.request().method() === 'POST'
    );
    await page.getByTestId('dotnetgen-generate-btn').click();
    const iisPreviewResponse = await iisPreviewPromise;
    expect(iisPreviewResponse.ok()).toBeTruthy();
    const iisPreview = (await iisPreviewResponse.json()) as ScriptPreviewPayload;
    expect(iisPreview.script.artifacts).toHaveLength(1);
    expect(iisPreview.script.artifacts[0].filename).toMatch(/Module\.aspx$/);
    await expect(page.getByTestId('generator-multi-artifacts')).toHaveCount(0);

    await page.getByTestId('dotnetgen-container-select').selectOption('aspnet_core');
    await expect(page.getByTestId('dotnetgen-component-select')).toHaveValue('middleware');
    await expect(page.getByTestId('dotnetgen-target-version-select')).toHaveValue('net8');
    await expect(page.getByTestId('dotnetgen-packer-cs')).toHaveAttribute('aria-checked', 'true');
    await expect(page.getByTestId('dotnetgen-tier-badge')).toHaveText('.NET 8 Modern');

    await page.getByTestId('dotnetgen-target-version-select').selectOption('net35');
    await expect(page.getByTestId('dotnetgen-fallback-badge')).toHaveText(
      'Connector Fallback Tier'
    );
    await expect(page.getByTestId('dotnetgen-fallback-hint')).toHaveText(
      'ASP.NET Core 8+ templates still target Core host APIs. This tier only falls back the connector asset and cipher suite.'
    );
    await page.getByTestId('dotnetgen-target-version-select').selectOption('net8');

    await page.getByTestId('dotnetgen-component-select').selectOption('mvc_controller');
    await expect(page.getByTestId('dotnetgen-route-pattern')).toBeVisible();
    await expect(page.getByTestId('dotnetgen-url-pattern')).toHaveCount(0);
    await page.getByTestId('dotnetgen-build-options-toggle').click();
    await expect(page.getByTestId('dotnetgen-action-name')).toBeVisible();
    await page.getByTestId('dotnetgen-component-select').selectOption('mvc_filter');
    await expect(page.getByTestId('dotnetgen-url-pattern')).toBeVisible();
    await expect(page.getByTestId('dotnetgen-route-pattern')).toHaveCount(0);
    await page.getByTestId('dotnetgen-component-select').selectOption('middleware');

    await page.getByTestId('dotnetgen-url-pattern').fill(HOST_ENDPOINT_PATH);
    await page.getByTestId('dotnetgen-auto-class-name-switch').click();
    await page.getByTestId('dotnetgen-namespace').fill(HOST_NAMESPACE);
    await page.getByTestId('dotnetgen-class-name').fill(HOST_CLASS_NAME);
    await page.getByTestId('generator-profile-select').selectOption('nnep-json-api-v1');

    const previewPromise = page.waitForResponse(
      (response) =>
        response.url().endsWith('/api/scripts/preview') && response.request().method() === 'POST'
    );
    const historyAppendPromise = page.waitForResponse(
      (response) =>
        response.url().endsWith('/api/generator/history') && response.request().method() === 'POST'
    );
    await page.getByTestId('dotnetgen-generate-btn').click();
    const previewResponse = await previewPromise;
    const previewResponseBody = await previewResponse.text();
    expect(
      previewResponse.ok(),
      `preview failed with ${previewResponse.status()}: ${previewResponseBody}`
    ).toBeTruthy();
    const previewRequest = previewResponse.request().postDataJSON();
    expect(previewRequest.runtime).toBe('dotnet');
    expect(previewRequest.traffic_profile_id).toBe('nnep-json-api-v1');
    expect(previewRequest.dotnet_options).toMatchObject({
      mode: 'advanced',
      container: 'aspnet_core',
      component: 'middleware',
      target_version: 'net8',
      packer: 'cs',
      url_pattern: HOST_ENDPOINT_PATH,
      namespace: HOST_NAMESPACE,
      class_name: HOST_CLASS_NAME,
    });
    const preview = JSON.parse(previewResponseBody) as ScriptPreviewPayload;
    expect(preview.draft_id).toBeTruthy();
    expect(preview.script.artifacts.map((artifact) => artifact.filename)).toEqual([
      `${HOST_CLASS_NAME}.cs`,
    ]);
    const singleArtifact = preview.script.artifacts[0];
    expect(singleArtifact.encoding).toBe('utf8');
    expect(singleArtifact.sha256).toMatch(/^[0-9a-f]{64}$/);
    expect(singleArtifact.content.length).toBeGreaterThan(0);
    expect(singleArtifact.content).toContain(`namespace ${HOST_NAMESPACE}`);
    expect(singleArtifact.content).toContain(`public sealed class ${HOST_CLASS_NAME}`);
    expect(singleArtifact.content).toContain(HOST_ENDPOINT_PATH);
    expect(singleArtifact.content).toContain(
      'public static RequestDelegate Register(RequestDelegate next)'
    );
    expect(singleArtifact.content).toContain('public static class NoOneManagementExtensions');
    const pskHex = extractHexConstant(singleArtifact.content, 'Secret');
    const siteBaseIDHex = extractHexConstant(singleArtifact.content, 'SiteID');
    expect(pskHex).toHaveLength(64);
    expect(siteBaseIDHex).toHaveLength(24);

    const historyAppendResponse = await historyAppendPromise;
    expect(historyAppendResponse.ok()).toBeTruthy();
    const historyAppendRequest = historyAppendResponse.request().postDataJSON();
    expect(historyAppendRequest).toMatchObject({
      runtime: 'dotnet',
      mode: 'dotnetgen',
      profile_id: 'aspnet_core/middleware/cs',
      dotnet_options: {
        mode: 'advanced',
        container: 'aspnet_core',
        component: 'middleware',
        target_version: 'net8',
        packer: 'cs',
      },
    });
    const savedHistory = (await historyAppendResponse.json()).entry as { id: string };

    await expect(page.getByTestId('dotnetgen-generate-btn')).toHaveAttribute('data-dirty', 'false');
    await expect(page.getByTestId('generator-multi-artifacts')).toHaveCount(0);
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      page.getByTestId('create-site-download-script').click(),
    ]);
    expect(download.suggestedFilename()).toBe(singleArtifact.filename);
    expect((await readDownload(download)).toString('utf8')).toBe(singleArtifact.content);

    await page.getByTestId('generator-history-toggle-btn').click();
    await expect(page.getByTestId(`generator-history-dotnetgen-${savedHistory.id}`)).toBeVisible();
    await page.getByTestId(`generator-history-item-${savedHistory.id}`).click();
    await expect(page.getByTestId('generator-artifact-preview')).toBeVisible();
    await expect(page.getByTestId('dotnetgen-mode-advanced')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('dotnetgen-container-select')).toHaveValue('aspnet_core');
    await expect(page.getByTestId('dotnetgen-class-name')).toHaveValue(HOST_CLASS_NAME);

    const builtHost = buildRealHost(preview.script.artifacts);
    hostWorkDir = builtHost.workDir;
    host = await startRealHost(builtHost.dllPath, pskHex, siteBaseIDHex);
    expect(
      await (await fetch(`${host.baseURL}/__state`, { signal: AbortSignal.timeout(15_000) })).text()
    ).toBe('enabled');

    await page.getByTestId('generator-pair-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-endpoint').fill(`${host.baseURL}${HOST_ENDPOINT_PATH}`);
    const siteName = 'Issue 18 ASP.NET Core E2E';
    await page.getByTestId('create-site-name').fill(siteName);

    const testDraftPromise = page.waitForResponse(
      (response) =>
        response.url().endsWith('/api/sites/test-draft') && response.request().method() === 'POST'
    );
    await page.getByTestId('create-site-test-btn').click();
    const testDraftResponse = await testDraftPromise;
    expect(testDraftResponse.ok()).toBeTruthy();
    expect(testDraftResponse.request().postDataJSON().draft_id).toBe(preview.draft_id);
    expect(testDraftResponse.request().postDataJSON().runtime).toBe('dotnet');
    await expect(page.getByTestId('create-site-test-result')).toContainText('dotnet');

    const createSitePromise = page.waitForResponse(
      (response) => response.url().endsWith('/api/sites') && response.request().method() === 'POST'
    );
    const [sitePage] = await Promise.all([
      context.waitForEvent('page'),
      page.getByTestId('create-site-submit-enter').click(),
    ]);
    const createSiteResponse = await createSitePromise;
    expect(createSiteResponse.status()).toBe(201);
    const createSiteRequest = createSiteResponse.request().postDataJSON();
    expect(createSiteRequest.draft_id).toBe(preview.draft_id);
    expect(createSiteRequest.runtime).toBe('dotnet');
    expect(createSiteRequest.endpoint).toBe(`${host.baseURL}${HOST_ENDPOINT_PATH}`);
    const siteId = (await createSiteResponse.json()).site.id as string;
    await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

    // Regression check: after pairing consumes draft_id, generating again must mint a fresh draft_id instead of 400
    const secondPreviewPromise = page.waitForResponse(
      (response) =>
        response.url().endsWith('/api/scripts/preview') && response.request().method() === 'POST'
    );
    await page.getByTestId('dotnetgen-generate-btn').click();
    const secondPreviewResponse = await secondPreviewPromise;
    expect(secondPreviewResponse.ok()).toBeTruthy();
    const secondPreview = (await secondPreviewResponse.json()) as ScriptPreviewPayload;
    expect(secondPreview.draft_id).toBeTruthy();
    expect(secondPreview.draft_id).not.toBe(preview.draft_id);

    await sitePage.waitForLoadState('domcontentloaded');
    await expect(sitePage).toHaveURL(new RegExp(`/sites/${siteId}(\\?tab=diagnostics)?$`));
    await expect(sitePage.getByTestId('site-window-name')).toHaveText(siteName);
    await expect(sitePage.getByTestId('site-nav-container')).toBeEnabled({ timeout: 30_000 });

    await sitePage.getByTestId('site-nav-container').click();
    await expect(sitePage.getByTestId('dotnet-container-view')).toBeVisible();
    await expect(sitePage.getByTestId('dotnet-container-history-select')).toHaveCount(0);
    const firstScanPromise = sitePage.waitForResponse(
      (response) =>
        response.url().endsWith(`/api/sites/${siteId}/dotnet-container`) &&
        response.request().method() === 'POST'
    );
    await sitePage.getByTestId('dotnet-container-scan-btn').click();
    const firstScanResponse = await firstScanPromise;
    expect(firstScanResponse.ok()).toBeTruthy();
    expect(firstScanResponse.request().postDataJSON()).toEqual({ application_path: '/' });
    const firstSnapshot = await firstScanResponse.json();
    expect(firstSnapshot.container_type).toBe('aspnet_core');
    expect(firstSnapshot.components.length).toBeGreaterThanOrEqual(6);
    expect(
      firstSnapshot.components.some(
        (component: { name: string; type: string }) =>
          component.type === 'middleware' && component.name === 'DotNetGeneratedMiddleware'
      )
    ).toBeTruthy();

    await expect(sitePage.getByTestId('dotnet-container-history-select')).toBeVisible();
    for (const name of [
      'MutableEndpoint',
      'LabManagedMiddleware',
      'DotNetGeneratedMiddleware',
      'LabController',
      'LabFilter',
      'LabStartupFilter',
    ]) {
      await expect(dotnetRow(sitePage, name).first()).toBeVisible();
    }

    await sitePage.getByTestId('dotnet-container-filter-endpoint').click();
    await expect(sitePage.getByTestId('dotnet-container-row')).toHaveCount(1);
    await expect(dotnetRow(sitePage, 'MutableEndpoint')).toBeVisible();
    await sitePage.getByTestId('dotnet-container-filter-all').click();
    await sitePage.getByTestId('dotnet-container-filter-middleware').click();
    await expect(dotnetRow(sitePage, 'LabManagedMiddleware')).toBeVisible();
    await expect(dotnetRow(sitePage, 'MutableEndpoint')).toHaveCount(0);
    await sitePage.getByTestId('dotnet-container-filter-all').click();

    await sitePage.getByTestId('dotnet-container-search-input').fill('MutableEndpoint');
    await expect(sitePage.getByTestId('dotnet-container-row')).toHaveCount(1);
    await sitePage.getByTestId('dotnet-container-search-input').fill('');
    await sitePage.getByTestId('dotnet-container-suspicious-toggle').click();
    await expect(sitePage.getByTestId('dotnet-container-suspicious-toggle')).toHaveAttribute(
      'aria-pressed',
      'true'
    );
    await expect(dotnetRow(sitePage, 'MutableEndpoint')).toBeVisible();
    await sitePage.getByTestId('dotnet-container-suspicious-toggle').click();

    await dotnetRow(sitePage, 'MutableEndpoint').click();
    await expect(sitePage.getByTestId('dotnet-container-detail-aside')).toContainText(
      'MutableEndpoint'
    );
    await expect(sitePage.getByTestId('dotnet-container-detail-aside')).toContainText(
      'api/mutable'
    );
    await sitePage
      .getByTestId('dotnet-container-detail-aside')
      .getByRole('button', { name: 'Close details' })
      .click();

    const controllerRow = sitePage
      .getByTestId('dotnet-container-row')
      .filter({ hasText: 'LabController' })
      .filter({ has: sitePage.getByTestId('dotnet-container-remove-mvc_controller') });
    await expect(controllerRow).toHaveCount(1);
    await expect(
      controllerRow.getByTestId('dotnet-container-remove-mvc_controller')
    ).toBeDisabled();
    const startupFilterRow = dotnetRow(sitePage, 'LabStartupFilter');
    await expect(
      startupFilterRow.getByTestId('dotnet-container-remove-startup_filter')
    ).toBeDisabled();

    const directRemove = await sitePage.evaluate(
      async ({ targetSiteId, endpointId }) => {
        const token =
          document.querySelector('meta[name="noone-token"]')?.getAttribute('content')?.trim() ||
          (
            window as unknown as {
              __NOONE__?: { token?: string };
            }
          ).__NOONE__?.token ||
          '';
        const response = await fetch(`/api/sites/${targetSiteId}/dotnet-container/remove`, {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            'X-NoOne-Token': token,
          },
          body: JSON.stringify({
            type: 'endpoint',
            application_path: '/',
            route_pattern: 'api/mutable',
            name: 'MutableEndpoint',
            force: true,
          }),
        });
        return {
          status: response.status,
          body: await response.json(),
          endpointId,
        };
      },
      { targetSiteId: siteId, endpointId: 'MutableEndpoint' }
    );
    expect(directRemove.status).toBe(200);
    expect(directRemove.body.removed).toBeTruthy();
    expect(directRemove.endpointId).toBe('MutableEndpoint');

    await dotnetRow(sitePage, 'MutableEndpoint')
      .getByTestId('dotnet-container-remove-endpoint')
      .click();
    await expect(sitePage.getByTestId('dotnet-container-confirm-force')).toBeVisible();
    await sitePage.getByTestId('dotnet-container-confirm-force').click();
    const staleRemovePromise = sitePage.waitForResponse(
      (response) =>
        response.url().endsWith(`/api/sites/${siteId}/dotnet-container/remove`) &&
        response.request().method() === 'POST'
    );
    await sitePage.getByTestId('dotnet-container-confirm-action').click();
    const staleRemoveResponse = await staleRemovePromise;
    expect(staleRemoveResponse.ok()).toBeFalsy();
    expect((await staleRemoveResponse.json()).error_code).toBe('component_not_found');
    await expect(sitePage.getByTestId('dotnet-container-error')).toBeVisible();
    await expect(sitePage.getByTestId('dotnet-container-rollback-guide')).toBeVisible();

    const rescanPromise = sitePage.waitForResponse(
      (response) =>
        response.url().endsWith(`/api/sites/${siteId}/dotnet-container`) &&
        response.request().method() === 'POST'
    );
    await sitePage.getByTestId('dotnet-container-scan-btn').click();
    expect((await rescanPromise).ok()).toBeTruthy();
    await expect(dotnetRow(sitePage, 'MutableEndpoint')).toHaveCount(0);

    await dotnetRow(sitePage, 'LabManagedMiddleware')
      .getByTestId('dotnet-container-remove-middleware')
      .click();
    await expect(sitePage.getByTestId('dotnet-container-confirm-action')).toBeDisabled();
    await sitePage.getByTestId('dotnet-container-confirm-force').click();
    await expect(sitePage.getByTestId('dotnet-container-confirm-action')).toBeEnabled();
    const disableManagedPromise = sitePage.waitForResponse(
      (response) =>
        response.url().endsWith(`/api/sites/${siteId}/dotnet-container/remove`) &&
        response.request().method() === 'POST'
    );
    await sitePage.getByTestId('dotnet-container-confirm-action').click();
    expect((await disableManagedPromise).ok()).toBeTruthy();
    await expect(dotnetRow(sitePage, 'LabManagedMiddleware')).toHaveCount(0);
    expect(
      await (await fetch(`${host.baseURL}/__state`, { signal: AbortSignal.timeout(15_000) })).text()
    ).toBe('disabled');

    await dotnetRow(sitePage, 'DotNetGeneratedMiddleware')
      .getByTestId('dotnet-container-remove-middleware')
      .click();
    await expect(sitePage.getByTestId('dotnet-container-confirm-action')).toBeDisabled();
    await sitePage.getByTestId('dotnet-container-confirm-force').click();
    const disableGeneratedPromise = sitePage.waitForResponse(
      (response) =>
        response.url().endsWith(`/api/sites/${siteId}/dotnet-container/remove`) &&
        response.request().method() === 'POST'
    );
    await sitePage.getByTestId('dotnet-container-confirm-action').click();
    expect((await disableGeneratedPromise).ok()).toBeTruthy();
    await expect(dotnetRow(sitePage, 'DotNetGeneratedMiddleware')).toHaveCount(0);
    const businessResponse = await fetch(`${host.baseURL}${HOST_ENDPOINT_PATH}`, {
      method: 'POST',
      signal: AbortSignal.timeout(15_000),
    });
    expect(businessResponse.ok).toBeTruthy();
    expect(await businessResponse.text()).toContain('"business_ok":true');

    const historySelect = sitePage.getByTestId('dotnet-container-history-select');
    await expect(historySelect).toBeVisible();
    await expect
      .poll(async () => historySelect.locator('option').count())
      .toBeGreaterThanOrEqual(5);

    await host.stop();
    host = null;

    const offlinePage = await context.newPage();
    try {
      await offlinePage.goto(`${server!.baseURL}/sites/${siteId}`);
      await expect(offlinePage.getByTestId('site-connect-failed')).toBeVisible({
        timeout: 30_000,
      });
      await offlinePage.getByTestId('enter-cached-mode-btn').click();
      await expect(offlinePage.getByTestId('cached-mode-banner')).toBeVisible();
      await expect(offlinePage.getByTestId('site-nav-container-cache-count')).toBeVisible();

      const latestHistoryPromise = offlinePage.waitForResponse(
        (response) =>
          response.url().includes(`/api/sites/${siteId}/dotnet-container/history`) &&
          response.url().includes('include_response=latest') &&
          response.request().method() === 'GET'
      );
      await offlinePage.getByTestId('site-nav-container').click();
      const latestHistoryResponse = await latestHistoryPromise;
      expect(latestHistoryResponse.ok()).toBeTruthy();
      await expect(offlinePage.getByTestId('dotnet-container-view')).toBeVisible();
      await expect(offlinePage.getByTestId('dotnet-container-scan-btn')).toBeDisabled();
      await expect(
        offlinePage
          .getByTestId('dotnet-container-row')
          .first()
          .locator('[data-testid^="dotnet-container-remove-"]')
      ).toBeDisabled();

      const offlineHistorySelect = offlinePage.getByTestId('dotnet-container-history-select');
      await expect(offlineHistorySelect).toBeVisible();
      const olderEntryId = await offlineHistorySelect.locator('option').evaluateAll((options) => {
        const enabled = options
          .map((option) => option as HTMLOptionElement)
          .filter((option) => !option.disabled && option.value);
        return enabled.at(-1)?.value || '';
      });
      expect(olderEntryId).not.toBe('');

      const oldHistoryPromise = offlinePage.waitForResponse(
        (response) =>
          response.url().includes(`/api/sites/${siteId}/dotnet-container/history`) &&
          response.url().includes(`entry_id=${encodeURIComponent(olderEntryId)}`) &&
          response.request().method() === 'GET'
      );
      await offlineHistorySelect.selectOption(olderEntryId);
      expect((await oldHistoryPromise).ok()).toBeTruthy();
      await expect(dotnetRow(offlinePage, 'MutableEndpoint')).toBeVisible();
      await expect(dotnetRow(offlinePage, 'DotNetGeneratedMiddleware')).toBeVisible();
    } finally {
      await offlinePage.close();
    }
  } finally {
    await host?.stop();
    if (hostWorkDir) {
      fs.rmSync(hostWorkDir, { recursive: true, force: true });
    }
  }
  await flushBrowserTasks(page);
});
