import { expect, test, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';

import { requireRealJavaGenDir } from './helpers/javagen';
import { REPO_ROOT, startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import {
  attachConsoleErrorCollector,
  ensureAdvancedOptionsExpanded,
  ensureScriptOptionsExpanded,
  openGenerator,
} from './helpers/siteWizard';

const LAB_TOMCAT_BASE_URL = process.env.LAB_TOMCAT_BASE_URL || 'http://127.0.0.1:28082';
const LAB_TOMCAT_WEB_DIR = path.join(REPO_ROOT, 'tests', 'lab', 'runtime', 'java', 'web');
const LAB_COMPOSE_FILE = path.join(REPO_ROOT, 'tests', 'lab', 'compose.yaml');

async function isTomcatLabReachable(): Promise<boolean> {
  try {
    const res = await fetch(`${LAB_TOMCAT_BASE_URL}/index.jsp`, {
      signal: AbortSignal.timeout(2000),
    });
    if (!res.ok) return false;
    const body = await res.json();
    return body?.business_ok === true;
  } catch {
    return false;
  }
}

async function restartTomcatLabAndWait(timeoutMs = 20_000) {
  execFileSync('docker', ['compose', '-f', LAB_COMPOSE_FILE, 'restart', 'tomcat10'], {
    cwd: REPO_ROOT,
    stdio: 'pipe',
  });
  const deadline = Date.now() + timeoutMs;
  let lastErr: unknown;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`${LAB_TOMCAT_BASE_URL}/index.jsp`, {
        signal: AbortSignal.timeout(1500),
      });
      if (res.ok) {
        const body = await res.json();
        if (body?.business_ok === true) return;
      }
      lastErr = new Error(`HTTP ${res.status}`);
    } catch (err) {
      lastErr = err;
    }
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`Timed out waiting for Tomcat 10.1 lab after restart: ${String(lastErr)}`);
}

async function assertTomcatBusinessPostPassthrough(extra?: {
  headers?: Record<string, string>;
  query?: string;
}) {
  const url = extra?.query
    ? `${LAB_TOMCAT_BASE_URL}/index.jsp?${extra.query}`
    : `${LAB_TOMCAT_BASE_URL}/index.jsp`;
  const res = await fetch(url, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      ...extra?.headers,
    },
    body: JSON.stringify({ probe: 'ordinary-business-post', ts: Date.now() }),
  });
  expect(res.status).toBe(200);
  const body = await res.json();
  expect(body).toEqual({
    service: 'lab-tomcat10',
    business_ok: true,
    method: 'POST',
  });
}

async function openNewSiteJava(page: Page) {
  await openGenerator(page);
  await page.getByTestId('wizard-runtime-card-java').click();
  await expect(page.getByTestId('wizard-runtime-card-java')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await page.getByTestId('javagen-mode-builtin').click();
  const previewPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const previewResp = await previewPromise;
  expect(previewResp.ok()).toBeTruthy();
  await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();
  await ensureScriptOptionsExpanded(page);
  return previewResp.json();
}

async function ensureTrafficGateExpanded(page: Page) {
  const toggle = page.getByTestId('javagen-traffic-gate-toggle');
  await expect(toggle).toBeVisible();
  if ((await toggle.getAttribute('aria-expanded')) !== 'true') {
    await toggle.click();
  }
  await expect(page.getByTestId('javagen-traffic-gate-content')).toBeVisible();
}

async function selectPacker(page: Page, category: string, variant: string) {
  const categoryInput = page.getByTestId('javagen-packer-category');
  await categoryInput.click();
  await categoryInput.fill(category);
  await page.getByTestId(`javagen-packer-category-option-${category}`).click();

  const expectedLabel = variant === 'class' ? 'Class (.class)' : variant;
  const variantInput = page.getByTestId('javagen-packer-variant');
  if (!(await variantInput.isDisabled())) {
    await variantInput.click();
    await variantInput.fill(variant);
    await page.getByTestId(`javagen-packer-variant-option-${variant}`).click();
  }
  await expect(variantInput).toHaveValue(expectedLabel);
}

test.describe('Real Tomcat 10.1 Lab JavaGen E2E', () => {
  let server: HeadlessServerHandle;
  let cleanupJavaGenDir = () => {};

  test.beforeAll(async () => {
    const staged = requireRealJavaGenDir();
    cleanupJavaGenDir = staged.cleanup;
    server = await startHeadlessServer('noone-e2e-javagen-lab-', {
      env: {
        NOONE_JAVAGEN_DIR: staged.dir,
        MYGO_DEV: undefined,
        MYGO_DEV_URL: undefined,
        MYGO_ENV: undefined,
      },
    });
  });

  test.afterAll(async () => {
    if (server) {
      await server.stop();
    }
    cleanupJavaGenDir();
  });

  test('5. 真实 Tomcat 10.1 靶场端到端闭环 E2E：Filter(Header Gate) & Valve(req_param Gate) 内存注入、删盘、Sync、Test Connection、Diagnostics/File Manager/Terminal 及普通 POST 业务透传', async ({
    page,
    context,
  }) => {
    test.slow();
    const labReady = await isTomcatLabReachable();
    const requireLab =
      process.env.NOONE_REQUIRE_LAB === '1' || process.env.NOONE_REQUIRE_LAB === 'true';
    if (!labReady && requireLab) {
      throw new Error(
        `Tomcat 10.1 Docker lab not reachable at ${LAB_TOMCAT_BASE_URL}/index.jsp while NOONE_REQUIRE_LAB=1`
      );
    }
    test.skip(
      !labReady,
      `Tomcat 10.1 Docker lab not reachable at ${LAB_TOMCAT_BASE_URL}/index.jsp`
    );

    // Start from a clean Tomcat 10.1 JVM so Filter/Valve classes register cleanly across runs.
    await restartTomcatLabAndWait();

    const consoleErrors = attachConsoleErrorCollector(page);
    const deployedJspPaths: string[] = [];

    const scenarios: Array<{
      siteName: string;
      component: 'jakarta_filter' | 'jakarta_valve';
      trafficMode: 'header' | 'req_param';
      gateName: string;
      gateValue: string;
      wrongGateValue: string;
      marker: string;
    }> = [
      {
        siteName: 'Lab Tomcat10 Filter HeaderGate',
        component: 'jakarta_filter',
        trafficMode: 'header',
        gateName: 'X-NoOne-Lab-Filter',
        gateValue: `flt-${crypto.randomBytes(6).toString('hex')}`,
        wrongGateValue: 'wrong-filter-gate',
        marker: 'NOONE_TOMCAT_FILTER_OK',
      },
      {
        siteName: 'Lab Tomcat10 Valve QueryGate',
        component: 'jakarta_valve',
        trafficMode: 'req_param',
        gateName: 'nn_lab_valve',
        gateValue: `vlv-${crypto.randomBytes(6).toString('hex')}`,
        wrongGateValue: 'wrong-valve-gate',
        marker: 'NOONE_TOMCAT_VALVE_OK',
      },
    ];

    try {
      await page.goto(server.baseURL);

      for (const spec of scenarios) {
        await page.getByTestId('nav-home').click();
        await openNewSiteJava(page);
        await page.getByTestId('javagen-mode-advanced').click();
        await expect(page.getByTestId('javagen-advanced-form')).toBeVisible();

        await page.getByTestId('javagen-container').selectOption('tomcat');
        await page.getByTestId('javagen-component').selectOption(spec.component);
        await expect(page.getByTestId('javagen-target-jdk')).toHaveValue('17');
        await selectPacker(page, 'JSP', 'ClassLoaderJSP');
        if (spec.component === 'jakarta_filter') {
          await expect(page.getByTestId('javagen-url-pattern')).toHaveValue('/*');
        } else {
          await expect(page.getByTestId('javagen-url-pattern')).toHaveCount(0);
        }
        await ensureTrafficGateExpanded(page);
        await page.getByTestId(`javagen-traffic-mode-${spec.trafficMode}`).click();
        await page.getByTestId('javagen-traffic-name').fill(spec.gateName);
        await page.getByTestId('javagen-traffic-value').fill(spec.gateValue);

        const genPromise = page.waitForResponse(
          (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
        );
        await page.getByTestId('javagen-generate-btn').click();
        const genResp = await genPromise;
        expect(genResp.ok()).toBeTruthy();
        const genData = await genResp.json();
        const jspContent: string = genData.script.content;
        expect(jspContent).toContain('<%');

        const jspName = `e2e_inject_${spec.component}_${crypto.randomBytes(4).toString('hex')}.jsp`;
        const jspPath = path.join(LAB_TOMCAT_WEB_DIR, jspName);
        const tmpPath = `${jspPath}.tmp.${Date.now()}`;
        deployedJspPaths.push(jspPath);
        fs.writeFileSync(tmpPath, jspContent, 'utf8');
        fs.renameSync(tmpPath, jspPath);

        try {
          const injectResp = await fetch(`${LAB_TOMCAT_BASE_URL}/${jspName}`, { method: 'GET' });
          expect(injectResp.status, `Injector GET /${jspName} failed`).toBe(200);
        } finally {
          fs.rmSync(jspPath, { force: true });
        }

        expect(fs.existsSync(jspPath)).toBe(false);
        await expect
          .poll(
            async () =>
              (await fetch(`${LAB_TOMCAT_BASE_URL}/${jspName}`, { method: 'GET' })).status,
            { timeout: 10_000, intervals: [250, 500, 1000] }
          )
          .toBe(404);

        await page.getByTestId('generator-pair-site-btn').click();
        await expect(page.getByTestId('create-site-modal')).toBeVisible();
        await page.getByTestId('create-site-name').fill(spec.siteName);
        await ensureAdvancedOptionsExpanded(page);
        if (spec.trafficMode === 'header') {
          await expect(page.getByTestId('custom-headers-editor')).toBeVisible();
          await expect(page.getByTestId('custom-header-name-0')).toHaveValue(spec.gateName);
          await expect(page.getByTestId('custom-header-value-0')).toHaveValue(spec.gateValue);
        } else {
          await expect(page.getByTestId('custom-query-params-editor')).toBeVisible();
          await expect(page.getByTestId('custom-query-param-name-0')).toHaveValue(spec.gateName);
          await expect(page.getByTestId('custom-query-param-value-0')).toHaveValue(spec.gateValue);
        }

        await page.getByTestId('create-site-endpoint').fill(`${LAB_TOMCAT_BASE_URL}/index.jsp`);

        const testDraftPromise = page.waitForResponse(
          (r) => r.url().endsWith('/api/sites/test-draft') && r.request().method() === 'POST'
        );
        await page.getByTestId('create-site-test-btn').click();
        const testDraftResp = await testDraftPromise;
        expect(testDraftResp.ok(), await testDraftResp.text()).toBeTruthy();
        await expect(page.getByTestId('create-site-test-result')).toContainText(
          'Handshake succeeded'
        );
        await expect(page.getByTestId('create-site-test-result')).toContainText('17.');

        const [sitePage] = await Promise.all([
          context.waitForEvent('page'),
          page.getByTestId('create-site-submit-enter').click(),
        ]);
        const siteErrors = attachConsoleErrorCollector(sitePage);

        await expect(sitePage.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
        await expect(sitePage.getByTestId('site-nav-diag-count')).toHaveText('1');
        await expect(sitePage.getByTestId('snap-memory-model')).toContainText('process heap');
        await expect(sitePage.getByTestId('ai-summary-box')).toContainText('run_id=');
        await sitePage.getByTestId('diag-tab-env').click();
        await expect(sitePage.getByTestId('snap-env-tags')).toContainText('lab-tomcat10');

        await sitePage.getByTestId('site-nav-files').click();
        await expect(sitePage.getByTestId('file-manager-view')).toBeVisible();
        await sitePage.getByTestId('fs-path-input').fill('/sandbox');
        await sitePage.getByTestId('fs-go-btn').click();
        await expect(sitePage.getByTestId('fs-resolved-path')).toHaveText('/sandbox');
        await expect(sitePage.getByTestId('fs-entry-hello.txt')).toBeVisible();
        await sitePage.getByTestId('fs-view-hello.txt').click();
        await expect(sitePage.getByTestId('fs-file-content')).toBeVisible();
        await expect(sitePage.getByTestId('fs-file-content')).not.toBeEmpty();

        await sitePage.getByTestId('site-nav-terminal').click();
        await expect(sitePage.getByTestId('terminal-view')).toBeVisible();
        await sitePage.getByTestId('terminal-cmd-input').fill(`echo ${spec.marker} && uname -s`);
        await sitePage.getByTestId('terminal-run-btn').click();
        await expect(sitePage.getByTestId('terminal-transcript')).toContainText(spec.marker);
        await expect(sitePage.getByTestId('terminal-transcript')).toContainText('Linux');

        expect(siteErrors).toEqual([]);
        await sitePage.close();

        await assertTomcatBusinessPostPassthrough();
        if (spec.trafficMode === 'header') {
          await assertTomcatBusinessPostPassthrough({
            headers: { [spec.gateName]: spec.wrongGateValue },
          });
        } else {
          await assertTomcatBusinessPostPassthrough({
            query: `${encodeURIComponent(spec.gateName)}=${encodeURIComponent(spec.wrongGateValue)}`,
          });
        }
      }

      expect(consoleErrors).toEqual([]);
    } finally {
      for (const p of deployedJspPaths) {
        fs.rmSync(p, { force: true });
      }
      await restartTomcatLabAndWait();
    }
  });
});
