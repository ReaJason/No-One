import { test, expect } from '@playwright/test';
import { execFileSync, spawn, spawnSync, ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import crypto from 'node:crypto';
import http from 'node:http';

import {
  ensureAdvancedOptionsExpanded,
  openGenerator,
  selectWizardRuntime,
} from './helpers/siteWizard';

const REPO_ROOT = path.resolve(__dirname, '../..');
const E2E_PORT = 18771;
const E2E_MCP_PORT = 18775;
const BASE_URL = `http://127.0.0.1:${E2E_PORT}`;

let serverProc: ChildProcess | null = null;
let workspaceDir = '';
let httpProxyServer: http.Server | null = null;
let httpProxyUrl = '';
let httpProxyHits = 0;

function startLocalHTTPProxy(): Promise<{ server: http.Server; url: string }> {
  return new Promise((resolve, reject) => {
    const srv = http.createServer((req, res) => {
      if (!req.url || !req.url.startsWith('http://')) {
        res.writeHead(400);
        res.end('expected absolute http url');
        return;
      }
      httpProxyHits++;
      const target = new URL(req.url);
      const fwdHeaders: Record<string, string | string[] | undefined> = { ...req.headers };
      delete fwdHeaders['proxy-connection'];
      delete fwdHeaders['proxy-authorization'];
      const upstream = http.request(
        {
          hostname: target.hostname,
          port: target.port || 80,
          path: target.pathname + target.search,
          method: req.method,
          headers: fwdHeaders,
        },
        (upRes) => {
          res.writeHead(upRes.statusCode || 502, upRes.headers);
          upRes.pipe(res);
        }
      );
      upstream.on('error', (err) => {
        res.writeHead(502);
        res.end(err.message);
      });
      req.pipe(upstream);
    });
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      if (!addr || typeof addr === 'string') {
        reject(new Error('unexpected proxy address'));
        return;
      }
      resolve({ server: srv, url: `http://127.0.0.1:${addr.port}` });
    });
  });
}

const tempDirsToClean: string[] = [];

function deployGeneratedScript(runtime: string, content: string) {
  const runtimeDir = path.join(REPO_ROOT, 'lab', 'runtime');
  if (runtime === 'php') {
    const dst = path.join(runtimeDir, 'php', 'web', 'noone.php');
    const tmp = `${dst}.tmp.${Date.now()}`;
    fs.writeFileSync(tmp, content, 'utf8');
    fs.renameSync(tmp, dst);
  } else if (runtime === 'java') {
    const dst = path.join(runtimeDir, 'java', 'web', 'noone.jsp');
    const tmp = `${dst}.tmp.${Date.now()}`;
    fs.writeFileSync(tmp, content, 'utf8');
    fs.renameSync(tmp, dst);
  } else if (runtime === 'nodejs') {
    const dst = path.join(runtimeDir, 'node', 'deploy', 'noone-middleware.js');
    const tmp = `${dst}.tmp.${Date.now()}`;
    fs.writeFileSync(tmp, content, 'utf8');
    fs.renameSync(tmp, dst);
  } else if (runtime === 'dotnet') {
    const csPath = path.join(runtimeDir, 'dotnet', 'deploy', 'NoOneMiddleware.cs');
    fs.writeFileSync(csPath, content, 'utf8');
    const tmpOut = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-dotnet-'));
    tempDirsToClean.push(tmpOut);
    const hasHostDotnet = spawnSync('dotnet', ['--version'], { stdio: 'ignore' }).status === 0;
    if (hasHostDotnet) {
      const proj = path.join(
        REPO_ROOT,
        'lab',
        'hosts',
        'dotnet-middleware',
        'NoOneMiddleware.csproj'
      );
      execFileSync('dotnet', [
        'build',
        proj,
        '-c',
        'Release',
        `-p:MiddlewareSource=${csPath}`,
        '-o',
        tmpOut,
        '--nologo',
        '-v',
        'quiet',
      ]);
    } else {
      execFileSync('docker', [
        'run',
        '--rm',
        '-v',
        'noone-dotnet-nuget-cache:/root/.nuget/packages',
        '-v',
        `${REPO_ROOT}:/repo`,
        '-v',
        `${csPath}:/tmp/NoOneMiddleware.cs:ro`,
        '-v',
        `${tmpOut}:/out`,
        '-w',
        '/repo',
        'mcr.microsoft.com/dotnet/sdk:8.0-alpine',
        'dotnet',
        'build',
        '/repo/lab/hosts/dotnet-middleware/NoOneMiddleware.csproj',
        '-c',
        'Release',
        '-p:MiddlewareSource=/tmp/NoOneMiddleware.cs',
        '-o',
        '/out',
        '--nologo',
        '-v',
        'quiet',
      ]);
    }
    const dstDll = path.join(runtimeDir, 'dotnet', 'deploy', 'NoOneMiddleware.dll');
    fs.copyFileSync(path.join(tmpOut, 'NoOneMiddleware.dll'), dstDll);
    const future = new Date(Date.now() + 2000);
    fs.utimesSync(dstDll, future, future);
  }
}

async function waitForServer(url: string, timeoutMs = 15_000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const r = await fetch(`${url}/api/workspace`);
      if (r.ok) return;
    } catch {
      // Server still booting; retry until deadline.
    }
    await new Promise((res) => setTimeout(res, 200));
  }
  throw new Error(`Timed out waiting for NoOne server at ${url}`);
}

let builtBinPath = '';

test.beforeAll(async () => {
  // Build Go desktop binary once for the suite
  builtBinPath = path.join(REPO_ROOT, 'bin', 'noone-desktop');
  execFileSync('go', ['build', '-o', builtBinPath, './cmd/noone-desktop'], {
    cwd: REPO_ROOT,
    env: { ...process.env, CGO_ENABLED: '0' },
    stdio: 'inherit',
  });

  const proxy = await startLocalHTTPProxy();
  httpProxyServer = proxy.server;
  httpProxyUrl = proxy.url;
});

test.beforeEach(async () => {
  // Isolate workspace, sandbox seed, and proxy counter per test
  httpProxyHits = 0;
  execFileSync(path.join(REPO_ROOT, 'scripts', 'seed-sandbox.sh'), { stdio: 'inherit' });

  workspaceDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-ws-'));
  serverProc = spawn(
    builtBinPath,
    [
      '-headless',
      '-static-dir',
      path.join(REPO_ROOT, 'frontend', 'dist'),
      '-workspace',
      workspaceDir,
      '-http-addr',
      `127.0.0.1:${E2E_PORT}`,
      '-mcp-addr',
      `127.0.0.1:${E2E_MCP_PORT}`,
    ],
    { cwd: REPO_ROOT, stdio: 'pipe' }
  );

  await waitForServer(BASE_URL);
});

test.afterEach(async () => {
  if (serverProc) {
    serverProc.kill('SIGTERM');
    await new Promise((res) => setTimeout(res, 300));
    serverProc = null;
  }
  if (workspaceDir) {
    fs.rmSync(workspaceDir, { recursive: true, force: true });
    workspaceDir = '';
  }
  try {
    execFileSync(path.join(REPO_ROOT, 'scripts', 'rollback-lab.sh'), { stdio: 'ignore' });
  } catch (err) {
    console.warn('rollback-lab.sh failed during cleanup:', err);
  }
});

test.afterAll(async () => {
  if (httpProxyServer) {
    httpProxyServer.close();
    httpProxyServer = null;
  }
  for (const d of tempDirsToClean) {
    fs.rmSync(d, { recursive: true, force: true });
  }
});

test('Full GUI E2E: Multi-window Site Onboarding -> Concurrent Site Management -> File Manager -> MCP -> Export & Archive', async ({
  page,
  context,
}) => {
  test.slow();
  const consoleErrors: string[] = [];
  const attachErrorListeners = (p: typeof page) => {
    p.on('pageerror', (e) => consoleErrors.push(e.message));
    p.on('console', (m) => {
      if (m.type() === 'error') consoleErrors.push(m.text());
    });
  };
  attachErrorListeners(page);

  // Verify P0 session token guard: unauthenticated direct API POST must be rejected with 401
  const unauthRes = await fetch(`${BASE_URL}/api/sites`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name: 'unauth', runtime: 'php' }),
  });
  expect(unauthRes.status).toBe(401);

  await page.goto(BASE_URL);
  await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

  const caCertPEM = fs.readFileSync(
    path.join(REPO_ROOT, 'lab', 'certs', 'generated', 'ca.crt'),
    'utf8'
  );

  // 1. Register all 4 runtime sites in Control Hub, then enter each in a dedicated site window
  const siteSpecs: Array<{
    name: string;
    runtime: 'php' | 'java' | 'dotnet' | 'nodejs';
    scriptProfile?: string;
    runtimeLabel: string;
    scriptFilename: string;
    scriptMarker: string;
    deployGuideKeyword: string;
    namePlaceholder: string;
    endpointPlaceholder: string;
    endpoint: string;
    tlsBadge: string;
    caPem?: string;
    expectedMemModel: string;
  }> = [
    {
      name: 'Lab PHP-FPM',
      runtime: 'php',
      runtimeLabel: 'PHP',
      scriptFilename: 'noone.php',
      scriptMarker: '<?php',
      deployGuideKeyword: 'PHP',
      namePlaceholder: 'e.g. Lab PHP Site',
      endpointPlaceholder: 'http://127.0.0.1:28081/noone.php',
      endpoint: 'http://127.0.0.1:28081/noone.php',
      tlsBadge: 'HTTP',
      expectedMemModel: 'Request-Scoped',
    },
    {
      name: 'Lab Tomcat HTTPS',
      runtime: 'java',
      runtimeLabel: 'Java',
      scriptFilename: 'noone.jsp',
      scriptMarker: 'NN_PSK_HEX',
      deployGuideKeyword: 'Java',
      namePlaceholder: 'e.g. Lab Tomcat Site',
      endpointPlaceholder: 'http://127.0.0.1:8080/noone.jsp',
      endpoint: 'https://127.0.0.1:28443/noone.jsp',
      tlsBadge: 'HTTPS (Skip Cert Verify)',
      expectedMemModel: 'process heap',
    },
    {
      name: 'Lab DotNet CA',
      runtime: 'dotnet',
      scriptProfile: 'aspnet-core',
      runtimeLabel: '.NET',
      scriptFilename: 'NoOneMiddleware.cs',
      scriptMarker: 'NoOneManagementExtensions',
      deployGuideKeyword: '.NET',
      namePlaceholder: 'e.g. Lab .NET Site',
      endpointPlaceholder: 'https://127.0.0.1:5001/',
      endpoint: 'https://127.0.0.1:28445/',
      tlsBadge: 'HTTPS (Custom CA Verified)',
      caPem: caCertPEM,
      expectedMemModel: 'process heap',
    },
    {
      name: 'Lab Node22',
      runtime: 'nodejs',
      runtimeLabel: 'Node.js',
      scriptFilename: 'noone-middleware.js',
      scriptMarker: 'NOONE_PSK_HEX',
      deployGuideKeyword: 'Node.js',
      namePlaceholder: 'e.g. Lab Node.js Site',
      endpointPlaceholder: 'http://127.0.0.1:3000/',
      endpoint: 'http://127.0.0.1:28084/',
      tlsBadge: 'HTTP',
      expectedMemModel: 'process heap',
    },
  ];

  const createdSiteIds: Record<string, string> = {};

  for (const spec of siteSpecs) {
    await openGenerator(page);
    await selectWizardRuntime(page, spec.runtime);
    if (spec.scriptProfile) {
      await page.getByTestId(`script-profile-option-${spec.scriptProfile}`).click();
      await expect(page.getByTestId(`script-profile-option-${spec.scriptProfile}`)).toHaveAttribute(
        'aria-checked',
        'true'
      );
    }

    const previewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('builtin-generate-btn').click();
    const previewResp = await previewPromise;
    expect(previewResp.ok()).toBeTruthy();
    const scriptPayload: { runtime: string; filename: string; content: string } = (
      await previewResp.json()
    ).script;
    await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();

    expect(scriptPayload.runtime).toBe(spec.runtime);
    expect(scriptPayload.filename).toBe(spec.scriptFilename);
    expect(scriptPayload.content).toContain(spec.scriptMarker);

    // Inspect deploy & rollback guides in Generator tabs (no inline source preview)
    await expect(page.getByTestId('wizard-inline-deploy-guide')).toContainText(
      spec.deployGuideKeyword
    );
    await expect(page.getByTestId('wizard-tab-script')).toHaveCount(0);
    await expect(page.getByTestId('wizard-inline-script-preview')).toHaveCount(0);
    await page.getByTestId('wizard-tab-rollback').click();
    await expect(page.getByTestId('wizard-inline-rollback-guide')).toContainText(
      spec.deployGuideKeyword
    );

    // Deploy the generated inline-PSK script to the live Docker container BEFORE pairing!
    deployGeneratedScript(spec.runtime, scriptPayload.content);

    // Pair site via single-step CreateSiteModal (runtime & profile pre-selected)
    await page.getByTestId('generator-pair-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await expect(page.getByTestId('create-site-name')).toHaveAttribute(
      'placeholder',
      spec.namePlaceholder
    );
    await page.getByTestId('create-site-name').fill(spec.name);
    await expect(page.getByTestId('create-site-endpoint')).toHaveAttribute(
      'placeholder',
      spec.endpointPlaceholder
    );
    await page.getByTestId('create-site-endpoint').fill(spec.endpoint);
    if (spec.runtime === 'php' || spec.caPem) {
      await ensureAdvancedOptionsExpanded(page);
    }
    if (spec.runtime === 'php') {
      await page.getByTestId('create-site-proxy').fill(httpProxyUrl);
    }
    if (spec.caPem) {
      await page.getByTestId('toggle-tls-options-btn').click();
      await page.getByTestId('create-site-ca-pem').fill(spec.caPem);
    }

    // Test Connection directly inside CreateSiteModal before saving
    const draftTestPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites/test-draft') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-test-btn').click();
    const draftTestResp = await draftTestPromise;
    expect(draftTestResp.ok(), await draftTestResp.text()).toBeTruthy();
    await expect(page.getByTestId('create-site-test-result')).toContainText('Handshake succeeded');

    // Save Site -> keeps user on Control Hub with exact runtime & TLS badges
    const createRespPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const createResp = await createRespPromise;
    expect(createResp.ok()).toBeTruthy();
    const created = await createResp.json();
    const siteId: string = created.site.id;
    createdSiteIds[spec.runtime] = siteId;

    await expect(page.getByTestId('create-site-modal')).toHaveCount(0);
    await expect(page.getByTestId('toast-container')).toContainText(spec.name);
    await page.getByTestId('nav-home').click();
    await expect(page.getByTestId('sites-view')).toBeVisible();
    await expect(page.getByTestId(`site-row-${siteId}`)).toBeVisible();
    await expect(page.getByTestId(`site-runtime-${siteId}`)).toHaveText(spec.runtimeLabel);
    await expect(page.getByTestId(`site-tls-${siteId}`)).toHaveText(spec.tlsBadge);

    // Click Enter Site -> opens dedicated Site Management window, runs Connection Gate & initial auto-diagnostics!
    const [sitePage] = await Promise.all([
      context.waitForEvent('page'),
      page.getByTestId(`enter-site-${siteId}`).click(),
    ]);
    attachErrorListeners(sitePage);
    await sitePage.waitForLoadState('domcontentloaded');
    expect(sitePage.url()).toContain(`/sites/${siteId}`);

    // Control Hub immediately reflects that this site window is open
    await expect(page.getByTestId(`site-window-open-${siteId}`)).toBeVisible();

    // Site Manager has NO Script & Connection tab (only Diagnostics & File Manager)
    await expect(sitePage.getByTestId('site-workspace-window')).toBeVisible();
    await expect(sitePage.getByTestId('site-nav-connect')).toHaveCount(0);
    await expect(sitePage).toHaveTitle(`${spec.name} [${spec.runtimeLabel}] — NoOne`);
    await expect(sitePage.getByTestId('site-window-name')).toHaveText(spec.name);
    await expect(sitePage.getByTestId('site-window-runtime')).toHaveText(spec.runtimeLabel);

    // Connection Gate connects & auto-collects initial diagnostic snapshot!
    await expect(sitePage.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
    await expect(sitePage.getByTestId(`site-status-${siteId}`)).toHaveCount(1);
    await expect(sitePage.getByTestId(`site-status-${siteId}`)).toHaveText('Connected');

    // Open Connection Inspector Popover to verify full plaintext Target & TLS metadata
    await sitePage.getByTestId('site-connection-trigger').click();
    await expect(sitePage.getByTestId('site-connection-popover')).toBeVisible();
    await expect(sitePage.getByTestId('site-target-runtime')).toHaveText(spec.runtimeLabel);
    await expect(sitePage.getByTestId(`site-tls-${siteId}`)).toHaveCount(1);
    await expect(sitePage.getByTestId(`site-tls-${siteId}`)).toHaveText(spec.tlsBadge);
    await expect(sitePage.getByTestId('site-target-endpoint')).toHaveText(spec.endpoint);

    if (spec.runtime === 'php') {
      expect(httpProxyHits).toBeGreaterThan(0);
      await expect(sitePage.getByTestId('site-target-proxy')).toHaveText(httpProxyUrl);
      await expect(page.getByTestId(`site-proxy-${siteId}`)).toHaveText('HTTP Proxy');
    }
    await sitePage.keyboard.press('Escape');
    await expect(sitePage.getByTestId('site-connection-popover')).toBeHidden();
    await expect(sitePage.getByTestId('site-nav-files')).toBeEnabled();
    await expect(sitePage.getByTestId('site-nav-diag-count')).toHaveText('1');

    // Cross-window live sync: Control Hub updates to Connected without manual refresh!
    await expect(page.getByTestId(`site-status-${siteId}`)).toHaveText('Connected');
    await expect(page.getByTestId(`site-tls-${siteId}`)).toHaveText(spec.tlsBadge);

    // Verify initial auto-collected diagnostic snapshot rendered cleanly
    await expect(sitePage.getByTestId('collect-snapshot-btn')).toBeEnabled();
    await expect(sitePage.getByTestId('snap-memory-model')).toContainText(spec.expectedMemModel);
    await expect(sitePage.getByTestId('ai-summary-box')).toContainText('run_id=');

    // Verify full environment variables are collected and displayed directly without allowlist restriction
    await sitePage.getByTestId('diag-tab-env').click();
    const envPanel = sitePage.getByTestId('snap-env-tags');
    await expect(envPanel).toBeVisible();
    await expect(envPanel).not.toContainText('Only allowlisted deployment tags');
    await expect(envPanel).toContainText('SERVICE_NAME');
    await expect(envPanel).toContainText('TEST_SECRET_CANARY');
    await expect(envPanel).toContainText('lab-secret-must-not-leak-');

    await sitePage.close();
  }

  // Verify persistence across full browser reload + protocol/TLS badges on Sites list
  await page.reload();
  await expect(page.getByTestId('sites-table')).toBeVisible();
  for (const spec of siteSpecs) {
    const id = createdSiteIds[spec.runtime];
    await expect(page.getByTestId(`site-status-${id}`)).toHaveText('Connected');
    await expect(page.getByTestId(`site-tls-${id}`)).toHaveText(spec.tlsBadge);
  }

  // 2. Concurrent Multi-Window Management: open PHP and Java site windows simultaneously!
  const [phpPage] = await Promise.all([
    context.waitForEvent('page'),
    page.getByTestId(`enter-site-${createdSiteIds.php}`).click(),
  ]);
  attachErrorListeners(phpPage);
  await phpPage.waitForLoadState('domcontentloaded');

  const [javaPage] = await Promise.all([
    context.waitForEvent('page'),
    page.getByTestId(`enter-site-${createdSiteIds.java}`).click(),
  ]);
  attachErrorListeners(javaPage);
  await javaPage.waitForLoadState('domcontentloaded');

  // Control Hub shows 2 site windows open simultaneously
  await expect(page.getByTestId('open-windows-count')).toContainText('2 site windows open');
  await expect(page.getByTestId(`site-window-open-${createdSiteIds.php}`)).toBeVisible();
  await expect(page.getByTestId(`site-window-open-${createdSiteIds.java}`)).toBeVisible();

  // Already-connected sites default directly to System Diagnostics when entered!
  await expect(phpPage.getByTestId('diagnostics-view')).toBeVisible();
  await expect(javaPage.getByTestId('diagnostics-view')).toBeVisible();

  // Manual Diagnostics Refresh on PHP window while Java window stays open
  await phpPage.getByTestId('collect-snapshot-btn').click();
  await expect(phpPage.getByTestId('toast-container')).toContainText(
    'Snapshot collected successfully'
  );
  await expect(phpPage.getByTestId('latest-succeeded-card')).toContainText('2 saved');

  // 3. File Manager GUI full flow across BOTH simultaneously open windows (PHP & Java)
  for (const { rt, sitePage } of [
    { rt: 'php' as const, sitePage: phpPage },
    { rt: 'java' as const, sitePage: javaPage },
  ]) {
    await sitePage.getByTestId('site-nav-files').click();
    await expect(sitePage.getByTestId('file-manager-view')).toBeVisible();

    // Browse /sandbox/many (>250 files) with pagination
    await sitePage.getByTestId('fs-path-input').fill('/sandbox/many');
    await sitePage.getByTestId('fs-go-btn').click();
    await expect(sitePage.getByTestId('fs-total-count')).toContainText('260 items');
    await expect(sitePage.getByTestId('fs-page-info')).toContainText('Page 1');
    await sitePage.getByTestId('fs-next-page').click();
    await expect(sitePage.getByTestId('fs-page-info')).toContainText('Page 2');

    // Navigate back to /sandbox
    await sitePage.getByTestId('fs-parent-btn').click();
    await expect(sitePage.getByTestId('fs-resolved-path')).toHaveText('/sandbox');

    // View large.log with byte pagination and line pagination
    await sitePage.getByTestId('fs-view-large.log').click();
    await expect(sitePage.getByTestId('fs-file-content')).toContainText('line=00001');
    await sitePage.getByTestId('fs-mode-lines').click();
    await expect(sitePage.getByTestId('fs-file-content')).toContainText('line=00001');
    await sitePage.getByTestId('fs-read-next-btn').click();
    await expect(sitePage.getByTestId('fs-file-content')).toContainText('line=00201');

    // View binary sample.png -> read-only binary warning
    await sitePage.getByTestId('fs-view-sample.png').click();
    await expect(sitePage.getByTestId('fs-binary-notice')).toContainText('is_binary=1');

    // Create new text file via modal & edit it online
    await sitePage.getByTestId('fs-new-file-btn').click();
    await sitePage.getByTestId('fs-new-file-path').fill(`gui_${rt}.txt`);
    await sitePage.getByTestId('fs-new-file-content').fill('initial gui content');
    await sitePage.getByTestId('fs-new-file-submit').click();
    await expect(sitePage.getByTestId('toast-container')).toContainText(`gui_${rt}.txt`);

    await sitePage.getByTestId(`fs-view-gui_${rt}.txt`).click();
    await sitePage.getByTestId('fs-edit-btn').click();
    await sitePage.getByTestId('fs-editor-textarea').fill('updated via gui editor!');
    await sitePage.getByTestId('fs-save-edit-btn').click();
    await expect(sitePage.getByTestId('fs-file-content')).toContainText('updated via gui editor!');

    // Verify P1 #3 anti-truncation: edit a 90 KiB text file (>64 KiB initial preview) and confirm tail marker survives!
    const largeTextName = `big_edit_${rt}.txt`;
    const tailMarker = `TAIL_PRESERVED_${rt}_END`;
    const bigText = 'HEADER_LINE\n' + 'A'.repeat(90 * 1024) + '\n' + tailMarker;
    const bigTextHostPath = path.join(REPO_ROOT, 'lab', 'runtime', rt, 'sandbox', largeTextName);
    fs.writeFileSync(bigTextHostPath, bigText, 'utf8');
    fs.chmodSync(bigTextHostPath, 0o666);
    await sitePage.getByTestId('fs-go-btn').click();
    await sitePage.getByTestId(`fs-view-${largeTextName}`).click();
    await expect(sitePage.getByTestId('fs-file-content')).toContainText('HEADER_LINE');
    await sitePage.getByTestId('fs-edit-btn').click();
    await expect(sitePage.getByTestId('fs-editor-textarea')).toHaveValue(bigText);
    await sitePage.getByTestId('fs-save-edit-btn').click();
    await expect(sitePage.getByTestId('toast-container')).toContainText(largeTextName);
    await expect(sitePage.getByTestId('fs-file-content')).toContainText('HEADER_LINE');
    expect(fs.readFileSync(bigTextHostPath, 'utf8')).toContain(tailMarker);
    fs.rmSync(bigTextHostPath, { force: true });

    // Chunked upload of >1.5 MiB binary file via GUI file input
    const uploadTmp = path.join(os.tmpdir(), `e2e_upload_${rt}.bin`);
    const bigBuf = crypto.randomBytes(1600 * 1024);
    const bigSha = crypto.createHash('sha256').update(bigBuf).digest('hex');
    fs.writeFileSync(uploadTmp, bigBuf);
    await sitePage.getByTestId('fs-upload-input').setInputFiles(uploadTmp);
    await expect(sitePage.getByTestId('toast-container')).toContainText(bigSha.slice(0, 16));
    fs.rmSync(uploadTmp, { force: true });

    // Chunked download to workspace downloads via GUI button
    await sitePage.getByTestId(`fs-save-dl-e2e_upload_${rt}.bin`).click();
    await expect(sitePage.getByTestId('toast-container')).toContainText(
      `downloads/e2e_upload_${rt}.bin`
    );
    await expect(sitePage.getByTestId('toast-container')).toContainText(bigSha.slice(0, 16));

    // Delete created file via confirmation modal
    await sitePage.getByTestId(`fs-delete-gui_${rt}.txt`).click();
    await expect(sitePage.getByTestId('fs-delete-modal')).toBeVisible();
    await sitePage.getByTestId('fs-confirm-delete-btn').click();
    await expect(sitePage.getByTestId('toast-container')).toContainText('Deleted');

    // Archive packing UI: enabled across PHP and Java via archive.pack
    await sitePage.getByTestId('fs-archive-sample.png').click();
    await expect(sitePage.getByTestId('fs-archive-modal')).toBeVisible();
    await sitePage.getByTestId('fs-archive-submit').click();
    await expect(sitePage.getByTestId('fs-entry-sample.png.zip')).toBeVisible({
      timeout: 20_000,
    });
    const packedZipPath = path.join(REPO_ROOT, 'lab', 'runtime', rt, 'sandbox', 'sample.png.zip');
    const packedZipBytes = fs.readFileSync(packedZipPath);
    expect(packedZipBytes.subarray(0, 4).equals(Buffer.from([0x50, 0x4b, 0x03, 0x04]))).toBe(true);
    await sitePage.getByTestId('fs-delete-sample.png.zip').click();
    await expect(sitePage.getByTestId('fs-delete-modal')).toBeVisible();
    await sitePage.getByTestId('fs-confirm-delete-btn').click();
    await expect(sitePage.getByTestId('fs-entry-sample.png.zip')).toHaveCount(0, {
      timeout: 15_000,
    });
  }

  // 3b. Java Container View & dynamic sidebar keyboard shortcuts verification on live Tomcat 10.1 vs PHP
  await expect(
    phpPage.getByTestId('site-nav-group-core').getByTestId('site-nav-database')
  ).toBeVisible();
  await expect(phpPage.getByTestId('site-nav-database')).toHaveAttribute(
    'aria-keyshortcuts',
    /(Meta|Control)\+4/
  );
  await expect(
    phpPage.getByTestId('site-nav-group-network').getByTestId('site-nav-recon')
  ).toHaveAttribute('aria-keyshortcuts', /(Meta|Control)\+8/);
  await expect(phpPage.getByTestId('site-nav-group-runtime')).toHaveCount(0);
  await expect(phpPage.getByTestId('site-nav-container')).toHaveCount(0);
  await expect(
    phpPage.getByTestId('site-nav-group-extensions').getByTestId('site-nav-plugins')
  ).toHaveAttribute('aria-keyshortcuts', /(Meta|Control)\+9/);
  await expect(
    javaPage.getByTestId('site-nav-group-core').getByTestId('site-nav-database')
  ).toBeVisible();
  await expect(javaPage.getByTestId('site-nav-database')).toHaveAttribute(
    'aria-keyshortcuts',
    /(Meta|Control)\+4/
  );
  await expect(
    javaPage.getByTestId('site-nav-group-network').getByTestId('site-nav-recon')
  ).toHaveAttribute('aria-keyshortcuts', /(Meta|Control)\+8/);
  await expect(
    javaPage.getByTestId('site-nav-group-runtime').getByTestId('site-nav-container')
  ).toBeVisible();
  await expect(javaPage.getByTestId('site-nav-container')).toHaveAttribute(
    'aria-keyshortcuts',
    /(Meta|Control)\+9/
  );
  await expect(javaPage.getByTestId('site-nav-java-exec')).not.toHaveAttribute('aria-keyshortcuts');
  await expect(javaPage.getByTestId('site-nav-java-inspector')).not.toHaveAttribute(
    'aria-keyshortcuts'
  );
  await expect(
    javaPage.getByTestId('site-nav-group-extensions').getByTestId('site-nav-plugins')
  ).not.toHaveAttribute('aria-keyshortcuts');

  await javaPage.getByTestId('site-nav-container').click();
  await expect(javaPage.getByTestId('java-container-scan-btn')).toBeVisible();
  await expect(javaPage.getByTestId('java-container-history-select')).toHaveCount(0);
  await javaPage.getByTestId('java-container-scan-btn').click();
  await expect(javaPage.getByTestId('java-container-history-select')).toBeVisible({
    timeout: 20_000,
  });
  await expect(javaPage.getByTestId('java-container-context-select')).toBeVisible();
  await expect(javaPage.getByTestId('java-container-context-details')).toBeVisible();
  await expect(javaPage.getByTestId('java-container-filter-valve')).toBeVisible();
  await javaPage.getByTestId('java-container-filter-valve').click();
  await expect(
    javaPage.locator('[data-testid^="java-container-row-valve-"]').first()
  ).toBeVisible();
  await javaPage.getByTestId('java-container-filter-all').click();
  await javaPage.getByTestId('java-container-scan-btn').click();
  await expect(javaPage.getByTestId('java-container-history-select').locator('option')).toHaveCount(
    2
  );
  await expect(javaPage.getByTestId('java-container-history-delete-btn')).toHaveCount(0);

  // 3c. Java Extension Plugins Workbench: built-ins hidden, extension forms execute & record non-deletable history
  await javaPage.getByTestId('site-nav-plugins').click();
  await expect(javaPage.getByTestId('plugins-view')).toBeVisible({ timeout: 15_000 });
  for (const builtinId of [
    'diag.sys_info',
    'fs.manager',
    'cmd.exec',
    'java.container',
    'db.manager',
  ]) {
    await expect(javaPage.getByTestId('plugins-view')).not.toContainText(builtinId);
  }
  for (const extId of ['java.shiro_key', 'net.http_download']) {
    await expect(javaPage.getByTestId(`extension-plugin-${extId}`)).toBeVisible();
  }
  for (const removedId of [
    'net.egress_probe',
    'net.recon',
    'java.memory_dump',
    'java.bytecode',
    'archive.pack',
    'dotnet.config_audit',
  ]) {
    await expect(javaPage.getByTestId(`extension-plugin-${removedId}`)).toHaveCount(0);
  }
  await expect(javaPage.getByTestId('plugins-cache-watermark')).toBeVisible();

  await javaPage.getByTestId('extension-plugin-java.shiro_key').click();
  await expect(javaPage.getByTestId('plugin-form-java.shiro_key')).toBeVisible();
  await expect(javaPage.getByTestId('plugin-schema-input-action')).toHaveValue('show');
  await expect(javaPage.getByTestId('plugin-schema-field-key')).toHaveCount(0);
  await javaPage.getByTestId('plugin-schema-input-action').selectOption('set');
  await expect(javaPage.getByTestId('plugin-schema-field-key')).toBeVisible();
  await expect(javaPage.getByTestId('plugin-shiro-generate-btn')).toBeVisible();
  await javaPage.getByTestId('plugin-schema-input-action').selectOption('show');
  await javaPage
    .getByTestId('plugin-form-java.shiro_key')
    .getByTestId('plugin-execute-btn')
    .click();
  await expect(javaPage.getByTestId('plugin-exec-result-card')).toBeVisible({ timeout: 20_000 });
  // Loading/executing an extension plugin must keep the left extension catalog visible.
  for (const extId of ['java.shiro_key', 'net.http_download']) {
    await expect(javaPage.getByTestId(`extension-plugin-${extId}`)).toBeVisible();
  }

  await javaPage.getByTestId('plugins-history-scope-all').click();
  await expect(javaPage.getByTestId('plugins-action-history')).toContainText('java.shiro_key');
  await expect(javaPage.getByTestId('plugins-clear-cache-btn')).toHaveCount(0);

  await javaPage.getByTestId('site-nav-recon').click();
  await expect(javaPage.getByTestId('recon-view')).toBeVisible({ timeout: 15_000 });
  await javaPage.getByTestId('plugin-recon-action').selectOption('tcp_probe');
  await javaPage.getByTestId('plugin-recon-tcp-host').fill('127.0.0.1');
  await javaPage.getByTestId('plugin-recon-tcp-port').fill('8080');
  await javaPage.getByTestId('plugin-recon-tcp-read-response').click();
  await javaPage.getByTestId('plugin-form-net.recon').getByTestId('plugin-execute-btn').click();
  await expect(javaPage.getByTestId('recon-result-card')).toBeVisible({ timeout: 20_000 });
  await expect(javaPage.getByTestId('recon-result-card')).toContainText('connected');

  await phpPage.close();
  await javaPage.close();

  // 3d. Verify archive.pack File Manager UI on live .NET 8 and Node.js 22 lab containers
  for (const extra of [
    { id: createdSiteIds.dotnet, hostSubdir: 'dotnet' },
    { id: createdSiteIds.nodejs, hostSubdir: 'node' },
  ]) {
    const extraPage = await context.newPage();
    await extraPage.goto(`${BASE_URL}/sites/${extra.id}?tab=files`);
    await expect(extraPage.getByTestId('file-manager-view')).toBeVisible({ timeout: 20_000 });
    await extraPage.getByTestId('fs-path-input').fill('/sandbox');
    await extraPage.getByTestId('fs-go-btn').click();
    await expect(extraPage.getByTestId('fs-resolved-path')).toHaveText('/sandbox', {
      timeout: 15_000,
    });
    await extraPage.getByTestId('fs-archive-sample.png').click();
    await expect(extraPage.getByTestId('fs-archive-modal')).toBeVisible();
    await extraPage.getByTestId('fs-archive-submit').click();
    await expect(extraPage.getByTestId('fs-entry-sample.png.zip')).toBeVisible({
      timeout: 20_000,
    });
    const extraZipBytes = fs.readFileSync(
      path.join(REPO_ROOT, 'lab', 'runtime', extra.hostSubdir, 'sandbox', 'sample.png.zip')
    );
    expect(extraZipBytes.subarray(0, 4).equals(Buffer.from([0x50, 0x4b, 0x03, 0x04]))).toBe(true);
    await extraPage.getByTestId('fs-delete-sample.png.zip').click();
    await expect(extraPage.getByTestId('fs-delete-modal')).toBeVisible();
    await extraPage.getByTestId('fs-confirm-delete-btn').click();
    await expect(extraPage.getByTestId('fs-entry-sample.png.zip')).toHaveCount(0, {
      timeout: 15_000,
    });
    await extraPage.close();
  }

  // 4. MCP GUI: Verify loopback server auto-started on launch, toggle stop/start, generate Platform Key, authorize per-site plugins & revoke
  await page.getByTestId('nav-mcp').click();
  await expect(page.getByTestId('mcp-view')).toBeVisible();
  await expect(page.getByTestId('mcp-listen-addr')).toHaveValue(`127.0.0.1:${E2E_MCP_PORT}`);
  await expect(page.getByTestId('mcp-listen-addr')).toBeDisabled();
  await expect(page.getByTestId('mcp-toggle-btn')).toHaveText('Stop Server');
  await expect(page.getByTestId('footer-mcp-status')).toHaveCount(0);
  await expect(page.getByTestId('nav-mcp')).toHaveAttribute('data-mcp-status', 'running');
  await expect(page.getByTestId('nav-mcp')).toHaveAttribute(
    'data-mcp-host',
    `127.0.0.1:${E2E_MCP_PORT}`
  );
  await page.getByTestId('mcp-toggle-btn').click();
  await expect(page.getByTestId('mcp-toggle-btn')).toHaveText('Start Server');
  await page.getByTestId('mcp-listen-addr').fill(`127.0.0.1:${E2E_MCP_PORT}`);
  await page.getByTestId('mcp-toggle-btn').click();
  await expect(page.getByTestId('toast-container')).toContainText(`127.0.0.1:${E2E_MCP_PORT}/mcp`);
  await expect(page.getByTestId('mcp-toggle-btn')).toHaveText('Stop Server');

  await expect(page.getByTestId('mcp-key-status')).toHaveText('Not Generated');
  const rotateKeyPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/mcp/key/rotate') && r.request().method() === 'POST'
  );
  await page.getByTestId('mcp-rotate-key-btn').click();
  const rotateKeyResp = await rotateKeyPromise;
  expect(rotateKeyResp.ok()).toBeTruthy();
  const rotateKeyData = (await rotateKeyResp.json()) as { token: string };
  expect(rotateKeyData.token.startsWith('noone_')).toBeTruthy();
  await expect(page.getByTestId('mcp-token-card')).toBeVisible();
  await expect(page.getByTestId('mcp-token-value')).toContainText(rotateKeyData.token);
  await expect(page.getByTestId('mcp-setup-preview')).toContainText(rotateKeyData.token);
  await expect(page.getByTestId('mcp-key-status')).toHaveText('Active');

  // By default, newly registered sites have no plugin permissions
  await expect(page.getByTestId(`mcp-site-scopes-${createdSiteIds.php}`)).toContainText('Denied');

  // Grant file:read + file:write with /sandbox root strictly on PHP site
  await page.getByTestId(`edit-mcp-site-perm-${createdSiteIds.php}`).click();
  await expect(page.getByTestId('mcp-site-perm-modal')).toBeVisible();
  await page.getByTestId('mcp-scope-file:read').check();
  await page.getByTestId('mcp-scope-file:write').check();
  await expect(page.getByTestId('file-write-risk-warning')).toBeVisible();
  await page.getByTestId('mcp-site-allowed-roots').fill('/sandbox');
  await page.getByTestId('mcp-site-perm-submit').click();
  await expect(page.getByTestId(`mcp-site-scopes-${createdSiteIds.php}`)).toContainText(
    'file:read'
  );
  await expect(page.getByTestId(`mcp-site-scopes-${createdSiteIds.php}`)).toContainText(
    'file:write'
  );
  // Other sites remain unaffected (denied by default)
  await expect(page.getByTestId(`mcp-site-scopes-${createdSiteIds.java}`)).toContainText('Denied');

  // Narrow PHP site permissions: remove file:write while retaining file:read
  await page.getByTestId(`edit-mcp-site-perm-${createdSiteIds.php}`).click();
  await page.getByTestId('mcp-scope-file:write').uncheck();
  await page.getByTestId('mcp-site-perm-submit').click();
  await expect(page.getByTestId(`mcp-site-scopes-${createdSiteIds.php}`)).not.toContainText(
    'file:write'
  );
  await expect(page.getByTestId(`mcp-site-scopes-${createdSiteIds.php}`)).toContainText(
    'file:read'
  );

  // Revoke PHP site plugin permissions via GUI (with confirmation dialog)
  await page.getByTestId(`revoke-mcp-site-perm-${createdSiteIds.php}`).click();
  await expect(page.getByTestId('mcp-revoke-site-perm-dialog')).toBeVisible();
  await page.getByTestId('mcp-confirm-revoke-site-perm-btn').click();
  await expect(page.getByTestId(`mcp-site-scopes-${createdSiteIds.php}`)).toContainText('Denied');

  // Disable & re-enable single Platform Key
  await page.getByTestId('mcp-key-toggle-btn').click();
  await expect(page.getByTestId('mcp-key-action-confirm-dialog')).toBeVisible();
  await page.getByTestId('mcp-key-action-confirm-btn').click();
  await expect(page.getByTestId('mcp-key-status')).toHaveText('Disabled');
  await page.getByTestId('mcp-key-toggle-btn').click();
  await expect(page.getByTestId('mcp-key-status')).toHaveText('Active');

  // 5. Settings Workspace & Audit Log GUI: export DB with VACUUM INTO in Settings & verify activity table
  await page.getByTestId('nav-settings').click();
  await expect(page.getByTestId('settings-view')).toBeVisible();
  await page.getByTestId('settings-tab-workspace').click();
  await expect(page.getByTestId('settings-pane-workspace')).toBeVisible();
  await page.getByTestId('settings-export-db-btn').click();
  await expect(page.getByTestId('toast-container')).toContainText(
    'Full SQLite VACUUM INTO snapshot including sites, credentials, and history'
  );
  await page.getByTestId('nav-local').click();
  await expect(page.getByTestId('local-data-view')).toBeVisible();
  await expect(page.getByTestId('activity-table')).toContainText('workspace.export_db');

  // 6. Endpoint rebind state transition (credential_unbound -> confirm -> re-enabled) via Settings modal & Archive site
  await page.getByTestId('nav-home').click();
  const [nodeRebindPage] = await Promise.all([
    context.waitForEvent('page'),
    page.getByTestId(`enter-site-${createdSiteIds.nodejs}`).click(),
  ]);
  attachErrorListeners(nodeRebindPage);
  await nodeRebindPage.waitForLoadState('domcontentloaded');
  await expect(nodeRebindPage.getByTestId('diagnostics-view')).toBeVisible({ timeout: 15_000 });
  await nodeRebindPage.getByTestId('site-settings-btn').click();
  await expect(nodeRebindPage.getByTestId('edit-site-modal')).toBeVisible();
  await nodeRebindPage.getByTestId('create-site-endpoint').fill('http://127.0.0.1:28084/rebound');
  await nodeRebindPage.getByTestId('create-site-submit').click();
  await expect(nodeRebindPage.getByTestId('unbound-credential-banner')).toBeVisible();
  await expect(nodeRebindPage.getByTestId(`site-status-${createdSiteIds.nodejs}`)).toHaveText(
    'Rebind Required'
  );
  await expect(nodeRebindPage.getByTestId('site-nav-files')).toBeDisabled();
  await expect(page.getByTestId(`site-status-${createdSiteIds.nodejs}`)).toHaveText(
    'Rebind Required'
  );
  await nodeRebindPage.getByTestId('confirm-credential-btn').click();
  await expect(nodeRebindPage.getByTestId('unbound-credential-banner')).toBeHidden();
  await expect(nodeRebindPage.getByTestId('site-nav-files')).toBeEnabled();
  // Verify SOCKS5 proxy configuration & full plaintext display on Node.js site before archiving
  await nodeRebindPage.getByTestId('site-settings-btn').click();
  await expect(nodeRebindPage.getByTestId('edit-site-modal')).toBeVisible();
  await nodeRebindPage
    .getByTestId('create-site-proxy')
    .fill('socks5://ops:supersecret@127.0.0.1:1080');
  await nodeRebindPage.getByTestId('create-site-submit').click();
  await nodeRebindPage.getByTestId('site-connection-trigger').click();
  await expect(nodeRebindPage.getByTestId('site-target-proxy')).toHaveText(
    'socks5://ops:supersecret@127.0.0.1:1080'
  );
  await expect(page.getByTestId(`site-proxy-${createdSiteIds.nodejs}`)).toHaveText('SOCKS5 Proxy');
  await nodeRebindPage.close();

  await page.mouse.move(0, 0);
  await expect(page.getByTestId('toast-container').locator('[data-sonner-toast]')).toHaveCount(0, {
    timeout: 6000,
  });
  await page.getByTestId(`site-actions-menu-${createdSiteIds.nodejs}`).click();
  await page.getByTestId(`archive-site-${createdSiteIds.nodejs}`).click();
  await expect(page.getByTestId(`site-status-${createdSiteIds.nodejs}`)).toHaveText('Archived');

  const [nodePage] = await Promise.all([
    context.waitForEvent('page'),
    page.getByTestId(`enter-site-${createdSiteIds.nodejs}`).click(),
  ]);
  attachErrorListeners(nodePage);
  await nodePage.waitForLoadState('domcontentloaded');
  await expect(nodePage.getByTestId('site-nav-files')).toBeDisabled();
  await expect(nodePage.getByTestId('snapshot-detail-panel')).toBeVisible();
  await expect(nodePage.getByTestId('collect-snapshot-btn')).toBeDisabled();

  // 7. Delete site with double confirmation: Cancel keeps site; Confirm removes site, closes its window, and logs audit
  await page.getByTestId(`site-actions-menu-${createdSiteIds.nodejs}`).click();
  await page.getByTestId(`delete-site-${createdSiteIds.nodejs}`).click();
  await expect(page.getByTestId('delete-site-modal')).toBeVisible();
  await expect(page.getByTestId('delete-site-modal')).toContainText('Lab Node22');
  await page.getByTestId('delete-site-cancel-btn').click();
  await expect(page.getByTestId('delete-site-modal')).toBeHidden();
  await expect(page.getByTestId(`site-row-${createdSiteIds.nodejs}`)).toBeVisible();

  await page.getByTestId(`site-actions-menu-${createdSiteIds.nodejs}`).click();
  await page.getByTestId(`delete-site-${createdSiteIds.nodejs}`).click();
  await expect(page.getByTestId('delete-site-modal')).toBeVisible();
  const nodeClosedPromise = nodePage.waitForEvent('close');
  await page.getByTestId('delete-site-confirm-btn').click();
  await nodeClosedPromise;
  await expect(page.getByTestId(`site-row-${createdSiteIds.nodejs}`)).toHaveCount(0);

  // Confirm deletion persists across reload and is recorded in activity audit log
  await page.reload();
  await expect(page.getByTestId('sites-table')).toBeVisible();
  await expect(page.getByTestId(`site-row-${createdSiteIds.nodejs}`)).toHaveCount(0);
  await page.getByTestId('nav-local').click();
  await expect(page.getByTestId('activity-table')).toContainText('site.delete');

  expect(consoleErrors).toEqual([]);
});

test('UX Upgrades E2E: Draft Script & Test Connection in New Site + Connection Gate & Cached Offline Mode + Hub/Diag/FS Tools', async ({
  page,
  context,
}) => {
  const consoleErrors: string[] = [];
  const attachErrorListeners = (p: typeof page) => {
    p.on('pageerror', (e) => consoleErrors.push(e.message));
    p.on('console', (m) => {
      if (m.type() === 'error') consoleErrors.push(m.text());
    });
  };
  attachErrorListeners(page);

  await page.goto(BASE_URL);

  // Verify 3-way theme segmented control inside Settings -> Appearance switches cleanly
  await page.getByTestId('nav-settings').click();
  await expect(page.getByTestId('settings-pane-appearance')).toBeVisible();
  const themeSwitch = page.getByTestId('theme-switcher');
  await expect(themeSwitch).toBeVisible();
  await page.getByTestId('theme-option-dark').click();
  await expect(page.locator('html')).toHaveClass(/dark/);
  await expect(themeSwitch).toHaveAttribute('data-theme-mode', 'dark');
  await page.getByTestId('theme-option-light').click();
  await expect(page.locator('html')).not.toHaveClass(/dark/);
  await expect(themeSwitch).toHaveAttribute('data-theme-mode', 'light');
  await page.getByTestId('theme-option-system').click();
  await expect(themeSwitch).toHaveAttribute('data-theme-mode', 'system');
  await page.getByTestId('nav-home').click();
  await expect(page.getByTestId('home-view')).toBeVisible();

  // 1. Generate PHP script via standalone Generator, then pair via CreateSiteModal
  await openGenerator(page);
  await selectWizardRuntime(page, 'php');

  const previewRespPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const previewResp = await previewRespPromise;
  expect(previewResp.ok()).toBeTruthy();
  const previewData = await previewResp.json();
  expect(previewData.draft_id).toMatch(/^draft_/);
  expect(previewData.psk_hex).toBeUndefined();
  expect(previewData.script.filename).toBe('noone.php');
  expect(previewData.script.content).toMatch(/[0-9a-f]{64}/);
  expect(previewData.script.content).toContain('<?php');
  expect(previewData.script.content).not.toContain('<SITE_PSK_REDACTED>');
  await expect(page.getByTestId('create-site-script-panel')).toContainText('noone.php');
  await expect(page.getByTestId('wizard-tab-script')).toHaveCount(0);
  await expect(page.getByTestId('wizard-inline-script-preview')).toHaveCount(0);
  await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();
  await expect(page.getByTestId('create-site-download-script')).toBeEnabled();

  // Deploy the generated script BEFORE pairing!
  deployGeneratedScript('php', previewData.script.content);

  await page.getByTestId('generator-pair-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('create-site-name').fill('Draft Onboarded PHP');
  await page.getByTestId('create-site-endpoint').fill('http://127.0.0.1:28081/noone.php');

  const draftTestPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/sites/test-draft') && r.request().method() === 'POST'
  );
  await page.getByTestId('create-site-test-btn').click();
  const draftTestResp = await draftTestPromise;
  expect(draftTestResp.ok(), await draftTestResp.text()).toBeTruthy();
  await expect(page.getByTestId('create-site-test-result')).toContainText('Handshake succeeded');
  await expect(page.getByTestId('create-site-test-result')).toContainText('ms');

  // Save & Enter Site -> opens site window directly, runs connection gate, and lands on Diagnostics!
  const [sitePage] = await Promise.all([
    context.waitForEvent('page'),
    page.getByTestId('create-site-submit-enter').click(),
  ]);
  attachErrorListeners(sitePage);
  await sitePage.waitForLoadState('domcontentloaded');

  // Site connects automatically via Connection Gate (which auto-collects snapshot #1); collect snapshot #2 for Diff
  await expect(sitePage.getByTestId('diagnostics-view')).toBeVisible({ timeout: 15_000 });
  await expect(sitePage.getByTestId('site-live-rtt')).toBeVisible();
  await expect(sitePage.getByTestId('latest-succeeded-card')).toContainText('1 saved');
  await sitePage.getByTestId('collect-snapshot-btn').click();
  await expect(sitePage.getByTestId('latest-succeeded-card')).toContainText('2 saved');

  // Verify Snapshot Compare / Diff panel opens cleanly
  await sitePage.getByTestId('diag-compare-btn').click();
  await expect(sitePage.getByTestId('diag-diff-panel')).toBeVisible();

  // Visit File Manager so directory metadata is cached & verify mtime column, clickable filename, header sort, mkdir, rename, multi-upload & dirty guard
  await sitePage.getByTestId('site-nav-files').click();
  await expect(sitePage.getByTestId('file-manager-view')).toBeVisible();
  await sitePage.getByTestId('fs-path-input').fill('/sandbox');
  await sitePage.getByTestId('fs-go-btn').click();
  await expect(sitePage.getByTestId('fs-mtime-large.log')).toBeVisible();

  // Sortable table header click (Size)
  await sitePage.getByTestId('fs-sort-header-size').click();
  await expect(sitePage.getByTestId('fs-sort-select')).toHaveValue('size');
  await sitePage.getByTestId('fs-sort-header-name').click();
  await expect(sitePage.getByTestId('fs-sort-select')).toHaveValue('name');

  // Clickable filename button opens file directly (consistent with directory button) + Tail 64K
  await sitePage.getByTestId('fs-name-btn-large.log').click();
  await expect(sitePage.getByTestId('fs-tail-btn')).toBeVisible();
  await sitePage.getByTestId('fs-tail-btn').click();
  await expect(sitePage.getByTestId('fs-file-content')).toContainText('line=');

  // New Folder (mkdir) + Rename / Move via GUI modals
  await sitePage.getByTestId('fs-mkdir-btn').click();
  await expect(sitePage.getByTestId('fs-mkdir-modal')).toBeVisible();
  await sitePage.getByTestId('fs-mkdir-path').fill('ux_folder');
  await sitePage.getByTestId('fs-mkdir-submit').click();
  await expect(sitePage.getByTestId('fs-entry-ux_folder')).toBeVisible();

  await sitePage.getByTestId('fs-rename-ux_folder').click();
  await expect(sitePage.getByTestId('fs-rename-modal')).toBeVisible();
  await sitePage.getByTestId('fs-rename-input').fill('ux_folder_renamed');
  await sitePage.getByTestId('fs-rename-submit').click();
  await expect(sitePage.getByTestId('fs-entry-ux_folder_renamed')).toBeVisible();

  // Multi-file upload via <input multiple>
  const multiA = path.join(os.tmpdir(), 'e2e_multi_a.txt');
  const multiB = path.join(os.tmpdir(), 'e2e_multi_b.txt');
  fs.writeFileSync(multiA, 'alpha-file', 'utf8');
  fs.writeFileSync(multiB, 'beta-file', 'utf8');
  await sitePage.getByTestId('fs-upload-input').setInputFiles([multiA, multiB]);
  await expect(sitePage.getByTestId('toast-container')).toContainText('2/2');
  await expect(sitePage.getByTestId('fs-entry-e2e_multi_a.txt')).toBeVisible();
  await expect(sitePage.getByTestId('fs-entry-e2e_multi_b.txt')).toBeVisible();
  fs.rmSync(multiA, { force: true });
  fs.rmSync(multiB, { force: true });

  // Editor dirty guard: unsaved edit blocks closing viewer until confirmed
  await sitePage.getByTestId('fs-name-btn-e2e_multi_a.txt').click();
  await sitePage.getByTestId('fs-edit-btn').click();
  await sitePage.getByTestId('fs-editor-textarea').fill('unsaved-dirty-change');
  await expect(sitePage.getByTestId('fs-editor-dirty-badge')).toBeVisible();
  await sitePage.getByTestId('fs-close-viewer-btn').click();
  await expect(sitePage.getByTestId('fs-unsaved-modal')).toBeVisible();
  await sitePage.getByTestId('fs-unsaved-keep-btn').click();
  await expect(sitePage.getByTestId('fs-editor-textarea')).toHaveValue('unsaved-dirty-change');
  await sitePage.getByTestId('fs-close-viewer-btn').click();
  await sitePage.getByTestId('fs-unsaved-discard-btn').click();
  await expect(sitePage.getByTestId('fs-file-viewer')).toHaveCount(0);

  // 2. Point site to an unreachable local port via Settings modal and confirm credential rebind
  await sitePage.getByTestId('site-settings-btn').click();
  await expect(sitePage.getByTestId('edit-site-modal')).toBeVisible();
  await sitePage.getByTestId('create-site-endpoint').fill('http://127.0.0.1:19999/dead.php');
  await sitePage.getByTestId('create-site-submit').click();
  await expect(sitePage.getByTestId('unbound-credential-banner')).toBeVisible();
  await sitePage.getByTestId('confirm-credential-btn').click();
  await expect(sitePage.getByTestId('unbound-credential-banner')).toBeHidden();
  const deadSiteUrl = sitePage.url().replace(/\?.*$/, '');
  await sitePage.close();

  // Reopen the unreachable site -> Connection Gate fails and offers Enter Cached Site (Read-Only)!
  const offlinePage = await context.newPage();
  attachErrorListeners(offlinePage);
  await offlinePage.goto(deadSiteUrl);
  await expect(offlinePage.getByTestId('site-connect-failed')).toBeVisible({ timeout: 15_000 });
  await expect(offlinePage.getByTestId('enter-cached-mode-btn')).toBeVisible();
  await offlinePage.getByTestId('enter-cached-mode-btn').click();

  // Verify Cached Offline Mode: banner shown, Diagnostics snapshots readable, Collect disabled
  await expect(offlinePage.getByTestId('cached-mode-banner')).toBeVisible();
  await expect(offlinePage.getByTestId('snapshot-detail-panel')).toBeVisible();
  await expect(offlinePage.getByTestId('collect-snapshot-btn')).toBeDisabled();

  // Verify File Manager cached directory view & cached file content replay (read-only)
  await offlinePage.getByTestId('site-nav-files').click();
  await expect(offlinePage.getByTestId('fs-cached-notice')).toBeVisible();
  await expect(offlinePage.getByTestId('fs-entry-large.log')).toBeVisible();
  await expect(offlinePage.getByTestId('fs-view-large.log')).toBeEnabled();
  await offlinePage.getByTestId('fs-view-large.log').click();
  await expect(offlinePage.getByTestId('fs-viewer-cached-banner')).toBeVisible();
  await expect(offlinePage.getByTestId('fs-file-content')).toContainText('line=');
  await expect(offlinePage.getByTestId('fs-view-e2e_multi_b.txt')).toBeDisabled();
  await offlinePage.close();

  // 3. Control Hub search, filter pills, and Cmd+K Quick Switcher
  await page.getByTestId('nav-home').click();
  await page.getByTestId('sites-search-input').fill('Draft Onboarded');
  await expect(page.getByTestId('sites-table')).toContainText('Draft Onboarded PHP');
  await page.getByTestId('sites-search-input').fill('');
  await page.getByTestId('quick-switcher-trigger').click();
  await expect(page.getByTestId('quick-switcher-modal')).toBeVisible();
  await page.getByTestId('quick-switcher-input').fill('Draft Onboarded');
  await expect(page.getByTestId('quick-switcher-modal')).toContainText('Draft Onboarded PHP');
  await page.keyboard.press('Escape');

  const unexpectedErrors = consoleErrors.filter((e) => !e.includes('status of 502'));
  expect(unexpectedErrors).toEqual([]);
});
