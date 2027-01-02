import { expect, test } from '@playwright/test';
import crypto from 'node:crypto';
import type http from 'node:http';

import { startInProcessNodeTarget, type InProcessNodeTarget } from './helpers/nodeMiddleware';
import {
  createSessionClient,
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';
import {
  attachConsoleErrorCollector,
  ensureAdvancedOptionsExpanded,
  openGenerator,
  selectWizardRuntime,
} from './helpers/siteWizard';

const BUILTIN_RELAY_PIPELINE_IDS = [
  'relay-html-form-token-v1',
  'relay-json-token-v1',
  'relay-cookie-header-sync-v1',
  'relay-rolling-token-v1',
  'relay-hmac-request-sign-v1',
] as const;

function parseCookies(headerValue: string | undefined): Record<string, string> {
  const out: Record<string, string> = {};
  if (!headerValue) return out;
  for (const part of headerValue.split(';')) {
    const idx = part.indexOf('=');
    if (idx <= 0) continue;
    const key = part.slice(0, idx).trim();
    const val = part.slice(idx + 1).trim();
    if (key) out[key] = val;
  }
  return out;
}

function readHeaderValue(req: http.IncomingMessage, headerName: string): string {
  const raw = req.headers[headerName.toLowerCase()];
  if (Array.isArray(raw)) return raw[0] ?? '';
  return raw ?? '';
}

interface SingleUseTokenGateState {
  requiredHeader: string;
  activeSessionId: string;
  activeToken: string;
  lastIssuedToken: string;
  tokensIssued: number;
  tokensConsumed: number;
  rejectedPosts: number;
  consumedTokens: Set<string>;
  consumedByHeader: Record<string, number>;
}

function createSingleUseTokenGateState(): SingleUseTokenGateState {
  return {
    requiredHeader: 'X-CSRF-Token',
    activeSessionId: '',
    activeToken: '',
    lastIssuedToken: '',
    tokensIssued: 0,
    tokensConsumed: 0,
    rejectedPosts: 0,
    consumedTokens: new Set<string>(),
    consumedByHeader: {},
  };
}

test.describe('Relay Pipelines E2E: Single-Use Token Gate, Hot-Reload, Delete Protection & SiteShare', () => {
  let server: HeadlessServerHandle | null = null;
  let target: InProcessNodeTarget | null = null;

  test.beforeAll(async () => {
    server = await startHeadlessServer('noone-e2e-relay-');
  });

  test.afterAll(async () => {
    await target?.stop();
    target = null;
    await server?.stop();
    server = null;
  });

  test('clone template, inline test run, bind site with single-use CSRF gate, delete protection, hot-reload header switch, and SiteShare round-trip', async ({
    page,
  }) => {
    const gate = createSingleUseTokenGateState();
    let expectConflict409 = false;
    const consoleErrors = attachConsoleErrorCollector(page, {
      ignore: (text) => expectConflict409 && /409|Conflict/i.test(text),
    });

    target = await startInProcessNodeTarget({
      pathname: '/connector',
      intercept: (req, res, next) => {
        const reqPath = new URL(req.url || '/', 'http://127.0.0.1').pathname;

        if (req.method === 'GET' && reqPath === '/token-page') {
          const freshSession = `sid_${crypto.randomBytes(8).toString('hex')}`;
          const freshToken = `tok_${crypto.randomBytes(12).toString('hex')}`;
          gate.activeSessionId = freshSession;
          gate.activeToken = freshToken;
          gate.lastIssuedToken = freshToken;
          gate.tokensIssued += 1;

          res.writeHead(200, {
            'Content-Type': 'text/html; charset=utf-8',
            'Set-Cookie': `sid=${freshSession}; Path=/; HttpOnly`,
            'Cache-Control': 'no-store',
          });
          res.end(
            `<!doctype html><html><body><form><input type="hidden" name="_token" value="${freshToken}"></form></body></html>`
          );
          return;
        }

        if (req.method === 'POST' && reqPath === '/connector') {
          const cookies = parseCookies(req.headers.cookie);
          const gotSession = cookies.sid ?? '';
          const headerKey = gate.requiredHeader.toLowerCase();
          const gotToken = readHeaderValue(req, headerKey);

          const isValid =
            gate.activeToken !== '' &&
            gotSession === gate.activeSessionId &&
            gotToken === gate.activeToken &&
            !gate.consumedTokens.has(gotToken);

          if (!isValid) {
            gate.rejectedPosts += 1;
            res.writeHead(403, { 'Content-Type': 'text/plain; charset=utf-8' });
            res.end('Forbidden: invalid, missing, or already consumed relay token');
            return;
          }

          gate.consumedTokens.add(gotToken);
          gate.activeToken = '';
          gate.tokensConsumed += 1;
          gate.consumedByHeader[headerKey] = (gate.consumedByHeader[headerKey] ?? 0) + 1;
          next();
          return;
        }

        res.writeHead(404, { 'Content-Type': 'text/plain; charset=utf-8' });
        res.end('not found');
      },
    });

    const client = await createSessionClient(server!.baseURL);

    // 1. Open Relay Pipelines Hub view, confirm 5 built-in templates, clone html-form-token-v1, run inline Test Run
    await page.goto(server!.baseURL);
    await expect(page.getByTestId('nav-relay-pipelines')).toBeVisible();
    await page.getByTestId('nav-relay-pipelines').click();
    await expect(page.getByTestId('relay-pipelines-view')).toBeVisible();
    expect(new URL(page.url()).search).toBe('?tab=relay-pipelines');

    for (const builtinId of BUILTIN_RELAY_PIPELINE_IDS) {
      await expect(page.getByTestId(`relay-pipeline-card-${builtinId}`)).toBeVisible();
    }

    await page.getByTestId('relay-pipeline-card-relay-html-form-token-v1').click();
    await expect(page.getByTestId('relay-builtin-readonly-banner')).toBeVisible();
    await expect(page.getByTestId('relay-pipeline-delete-btn')).toBeDisabled();

    await page.getByTestId('relay-pipeline-clone-btn').click();
    await expect(page.getByTestId('relay-name-dialog')).toBeVisible();
    const customPipelineName = 'Single-Use CSRF Gate E2E';
    await page.getByTestId('relay-dialog-name-input').fill(customPipelineName);
    await page
      .getByTestId('relay-dialog-desc-input')
      .fill('Cloned HTML form token gate for single-slot E2E verification');

    const cloneRespPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/relay-pipelines') && r.request().method() === 'POST'
    );
    await page.getByTestId('relay-dialog-submit-btn').click();
    const cloneResp = await cloneRespPromise;
    expect(cloneResp.ok()).toBeTruthy();
    const clonedBody = (await cloneResp.json()) as {
      relay_pipeline: { id: string; name: string };
    };
    const customPipelineId = clonedBody.relay_pipeline.id;
    expect(customPipelineId).toBeTruthy();
    await expect(page.getByTestId('relay-name-dialog')).toHaveCount(0);
    await expect(page.getByTestId(`relay-pipeline-card-${customPipelineId}`)).toBeVisible();

    await page.getByTestId('relay-pipeline-test-btn').click();
    await expect(page.getByTestId('relay-test-panel')).toBeVisible();
    await page.getByTestId('relay-test-endpoint-input').fill(target.url);
    await page.getByTestId('relay-test-var-token_path').fill('/token-page');
    await page.getByTestId('relay-test-var-input_name').fill('_token');
    await page.getByTestId('relay-test-var-target_header').fill('X-CSRF-Token');

    const testRunRespPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/relay-pipelines/test') && r.request().method() === 'POST'
    );
    await page.getByTestId('relay-test-run-btn').click();
    const testRunResp = await testRunRespPromise;
    expect(testRunResp.ok()).toBeTruthy();
    const testRunJson = (await testRunResp.json()) as {
      result: {
        ok: boolean;
        mutation?: { headers?: Record<string, string> };
        vars?: Record<string, string>;
      };
    };
    expect(testRunJson.result.ok).toBe(true);
    expect(testRunJson.result.vars?.token).toBe(gate.lastIssuedToken);
    expect(testRunJson.result.mutation?.headers?.['X-CSRF-Token']).toBe(gate.lastIssuedToken);

    const testResultBox = page.getByTestId('relay-test-result');
    await expect(testResultBox).toBeVisible();
    await expect(testResultBox).toContainText('Succeeded');
    await expect(testResultBox).toContainText('X-CSRF-Token');
    await expect(testResultBox).toContainText(gate.lastIssuedToken);
    await expect(page.getByTestId('relay-trace-step-0')).toBeVisible();
    await expect(page.getByTestId('relay-trace-step-1')).toBeVisible();
    await expect(page.getByTestId('relay-trace-step-2')).toBeVisible();

    // 2. Generate Node.js connector, bind new Site to custom pipeline with relay_vars, run Draft Connection Test & live RPCs
    await openGenerator(page);
    await selectWizardRuntime(page, 'nodejs');
    const previewRespPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('builtin-generate-btn').click();
    const previewResp = await previewRespPromise;
    expect(previewResp.ok()).toBeTruthy();
    const previewBody = (await previewResp.json()) as { script: { content: string } };
    target.setMiddlewareFromCode(previewBody.script.content, 'noone-relay-e2e.cjs');

    await page.getByTestId('generator-pair-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('Relay CSRF Site');
    await page.getByTestId('create-site-endpoint').fill(target.url);

    await ensureAdvancedOptionsExpanded(page);
    await expect(page.getByTestId('site-relay-binding-section')).toBeVisible();
    await page.getByTestId('site-relay-pipeline-select').selectOption(customPipelineId);
    await expect(page.getByTestId('site-relay-vars-fields')).toBeVisible();
    await page.getByTestId('site-relay-var-token_path').fill('/token-page');
    await page.getByTestId('site-relay-var-input_name').fill('_token');
    await page.getByTestId('site-relay-var-target_header').fill('X-CSRF-Token');

    const draftTestRespPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites/test-draft') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-test-btn').click();
    const draftTestResp = await draftTestRespPromise;
    expect(draftTestResp.ok()).toBeTruthy();
    await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 20_000 });
    expect(gate.tokensConsumed).toBeGreaterThanOrEqual(1);
    expect(gate.rejectedPosts).toBe(0);

    const createSiteRespPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const createSiteResp = await createSiteRespPromise;
    expect(createSiteResp.ok()).toBeTruthy();
    const createdSite = ((await createSiteResp.json()) as { site: { id: string } }).site;
    const siteId = createdSite.id;
    await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

    // Open the live site workspace and execute multiple real diagnostics RPC collections across distinct single-use tokens
    const tokensBeforeWorkspace = gate.tokensConsumed;
    await page.goto(`${server!.baseURL}/sites/${encodeURIComponent(siteId)}`);
    await expect(page.getByTestId('snapshot-detail-panel')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('collect-snapshot-btn')).toBeVisible();

    const tokensAfterInitialConnect = gate.tokensConsumed;
    expect(tokensAfterInitialConnect).toBeGreaterThan(tokensBeforeWorkspace);

    const collectRespPromise = page.waitForResponse(
      (r) =>
        r.url().endsWith(`/api/sites/${encodeURIComponent(siteId)}/collect`) &&
        r.request().method() === 'POST'
    );
    await page.getByTestId('collect-snapshot-btn').click();
    const collectResp = await collectRespPromise;
    expect(collectResp.ok()).toBeTruthy();
    await expect(page.getByTestId('snapshot-detail-panel')).toBeVisible();

    expect(gate.tokensConsumed).toBeGreaterThan(tokensAfterInitialConnect);
    expect(gate.tokensConsumed).toBeGreaterThanOrEqual(3);
    expect(gate.consumedTokens.size).toBe(gate.tokensConsumed);
    expect(gate.consumedByHeader['x-csrf-token']).toBe(gate.tokensConsumed);
    expect(gate.rejectedPosts).toBe(0);

    // 3. Bound pipeline delete protection (409 relay_pipeline_in_use) & live hot-reload on pipeline edit
    await page.goto(`${server!.baseURL}/?tab=relay-pipelines`);
    await expect(page.getByTestId('relay-pipelines-view')).toBeVisible();
    await page.getByTestId(`relay-pipeline-card-${customPipelineId}`).click();
    await expect(page.getByTestId('relay-pipeline-delete-btn')).toBeEnabled();

    expectConflict409 = true;
    await page.getByTestId('relay-pipeline-delete-btn').click();
    await expect(page.getByTestId('relay-delete-dialog')).toBeVisible();

    const deleteRespPromise = page.waitForResponse(
      (r) =>
        r.url().endsWith(`/api/relay-pipelines/${encodeURIComponent(customPipelineId)}`) &&
        r.request().method() === 'DELETE'
    );
    await page.getByTestId('relay-confirm-delete-btn').click();
    const deleteResp = await deleteRespPromise;
    expect(deleteResp.status()).toBe(409);
    const deleteBody = (await deleteResp.json()) as { error_code?: string };
    expect(deleteBody.error_code).toBe('relay_pipeline_in_use');
    await expect(page.getByTestId('relay-delete-dialog')).toHaveCount(0);
    await expect(page.getByTestId('relay-pipelines-view')).toContainText(
      `Cannot delete "${customPipelineName}": still bound to one or more sites.`
    );
    await expect(page.getByTestId(`relay-pipeline-card-${customPipelineId}`)).toBeVisible();
    expectConflict409 = false;

    // Hot-reload: switch custom pipeline header injection from {{inputs.target_header}} (X-CSRF-Token) to X-Relay-Token
    await page.getByTestId('relay-pipeline-mode-json').click();
    const jsonTextarea = page.getByTestId('relay-json-textarea');
    await expect(jsonTextarea).toBeVisible();
    const currentJSON = await jsonTextarea.inputValue();
    expect(currentJSON).toContain('"{{inputs.target_header}}": "{{vars.token}}"');
    const updatedJSON = currentJSON.replace(
      '"{{inputs.target_header}}": "{{vars.token}}"',
      '"X-Relay-Token": "{{vars.token}}"'
    );
    await jsonTextarea.fill(updatedJSON);
    await expect(page.getByTestId('relay-json-error')).toHaveCount(0);

    const savePipelineRespPromise = page.waitForResponse(
      (r) =>
        r.url().endsWith(`/api/relay-pipelines/${encodeURIComponent(customPipelineId)}`) &&
        r.request().method() === 'PUT'
    );
    await page.getByTestId('relay-pipeline-save-btn').click();
    const savePipelineResp = await savePipelineRespPromise;
    expect(savePipelineResp.ok()).toBeTruthy();

    // Update target gate to strictly enforce X-Relay-Token (X-CSRF-Token would now return 403)
    gate.requiredHeader = 'X-Relay-Token';
    const tokensBeforeHotReload = gate.tokensConsumed;

    await page.goto(`${server!.baseURL}/sites/${encodeURIComponent(siteId)}`);
    await expect(page.getByTestId('collect-snapshot-btn')).toBeVisible({ timeout: 20_000 });
    const hotReloadCollectPromise = page.waitForResponse(
      (r) =>
        r.url().endsWith(`/api/sites/${encodeURIComponent(siteId)}/collect`) &&
        r.request().method() === 'POST'
    );
    await page.getByTestId('collect-snapshot-btn').click();
    const hotReloadCollectResp = await hotReloadCollectPromise;
    expect(hotReloadCollectResp.ok()).toBeTruthy();
    await expect(page.getByTestId('snapshot-detail-panel')).toBeVisible();

    expect(gate.tokensConsumed).toBeGreaterThan(tokensBeforeHotReload);
    expect(gate.consumedByHeader['x-relay-token'] ?? 0).toBeGreaterThanOrEqual(1);
    expect(gate.rejectedPosts).toBe(0);

    // 4. SiteShare export/import round-trip preserves relay pipeline binding & relay_vars and connects live
    const shareRes = await client.json<{
      items: Array<{ site_id: string; share_link: string }>;
    }>('POST', '/api/sites/share-links', {
      site_ids: [siteId],
      include_proxy: false,
    });
    expect(shareRes.ok).toBeTruthy();
    const shareLink = shareRes.data.items[0]?.share_link;
    expect(shareLink).toMatch(/^noone:\/\/site\/v1\/[A-Za-z0-9_-]+$/);

    const parseRes = await client.json<{
      items: Array<{
        valid: boolean;
        payload?: {
          relay_pipeline?: { id?: string; name?: string };
          relay_vars?: Record<string, string>;
        };
      }>;
    }>('POST', '/api/sites/share-links/parse', { raw_text: shareLink });
    expect(parseRes.ok).toBeTruthy();
    expect(parseRes.data.items[0]?.valid).toBe(true);
    expect(parseRes.data.items[0]?.payload?.relay_pipeline?.name).toBe(customPipelineName);
    expect(parseRes.data.items[0]?.payload?.relay_vars).toMatchObject({
      token_path: '/token-page',
      input_name: '_token',
      target_header: 'X-CSRF-Token',
    });

    const importRes = await client.json<{
      created: Array<{
        id: string;
        name: string;
        relay_pipeline_id?: string;
        relay_vars?: Record<string, string>;
      }>;
    }>('POST', '/api/sites/share-links/import', {
      raw_text: shareLink,
      conflict_policy: 'create',
      proxy_mode: 'clear',
      name_override: 'Relay Shared Clone',
    });
    expect(importRes.ok).toBeTruthy();
    const importedSite = importRes.data.created[0];
    expect(importedSite).toBeDefined();
    expect(importedSite.name).toBe('Relay Shared Clone');
    expect(importedSite.relay_pipeline_id).toBe(customPipelineId);
    expect(importedSite.relay_vars).toMatchObject({
      token_path: '/token-page',
      input_name: '_token',
      target_header: 'X-CSRF-Token',
    });

    const tokensBeforeImportedCollect = gate.tokensConsumed;
    const importedCollectRes = await client.json(
      'POST',
      `/api/sites/${encodeURIComponent(importedSite.id)}/collect`
    );
    expect(importedCollectRes.ok).toBeTruthy();
    expect(gate.tokensConsumed).toBeGreaterThan(tokensBeforeImportedCollect);
    expect(gate.consumedTokens.size).toBe(gate.tokensConsumed);
    expect(gate.rejectedPosts).toBe(0);

    expect(consoleErrors).toEqual([]);
  });
});
