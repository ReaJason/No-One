import http from 'node:http';
import net from 'node:net';
import { expect, test, type Locator } from '@playwright/test';

import { createMCPClient, mcpStructured, mcpText } from './helpers/mcpClient';
import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';

let server: HeadlessServerHandle | null = null;

interface RawHTTPResponse {
  statusCode: number;
  headers: http.IncomingHttpHeaders;
  bodyText: string;
}

function parsePortFromAddr(addr: string): number {
  const idx = addr.lastIndexOf(':');
  const port = Number.parseInt(addr.slice(idx + 1), 10);
  if (!Number.isFinite(port) || port <= 0) {
    throw new Error(`Invalid host:port address: ${addr}`);
  }
  return port;
}

async function ensureAriaChecked(locator: Locator, expected: boolean): Promise<void> {
  await expect(locator).toBeVisible();
  const current = (await locator.getAttribute('aria-checked')) === 'true';
  if (current !== expected) {
    await locator.click();
  }
  await expect(locator).toHaveAttribute('aria-checked', String(expected));
}

async function postMCPWithCustomHeaders(
  mcpPort: number,
  token: string,
  payload: Record<string, unknown>,
  options: { hostHeader?: string; originHeader?: string } = {}
): Promise<RawHTTPResponse> {
  const body = Buffer.from(JSON.stringify(payload), 'utf8');
  const headers: Record<string, string | number> = {
    'Content-Type': 'application/json',
    'Content-Length': body.byteLength,
    Accept: 'application/json, text/event-stream',
  };
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }
  if (options.hostHeader) {
    headers.Host = options.hostHeader;
  }
  if (options.originHeader) {
    headers.Origin = options.originHeader;
  }

  return new Promise<RawHTTPResponse>((resolve, reject) => {
    const req = http.request(
      {
        hostname: '127.0.0.1',
        port: mcpPort,
        path: '/mcp',
        method: 'POST',
        agent: false,
        headers,
      },
      (res) => {
        const chunks: Buffer[] = [];
        res.on('data', (chunk: Buffer) => chunks.push(chunk));
        res.on('end', () => {
          resolve({
            statusCode: res.statusCode ?? 0,
            headers: res.headers,
            bodyText: Buffer.concat(chunks).toString('utf8'),
          });
        });
      }
    );
    req.on('error', reject);
    req.write(body);
    req.end();
  });
}

async function readExactBytes(socket: net.Socket, count: number): Promise<Buffer> {
  return new Promise<Buffer>((resolve, reject) => {
    const chunks: Buffer[] = [];
    let total = 0;

    function cleanup() {
      socket.off('data', onData);
      socket.off('error', onError);
      socket.off('close', onClose);
    }

    function onData(chunk: Buffer) {
      chunks.push(chunk);
      total += chunk.length;
      if (total >= count) {
        cleanup();
        const combined = Buffer.concat(chunks);
        if (combined.length > count) {
          socket.unshift(combined.subarray(count));
        }
        resolve(combined.subarray(0, count));
      }
    }

    function onError(err: Error) {
      cleanup();
      reject(err);
    }

    function onClose() {
      cleanup();
      reject(new Error(`Socket closed before reading ${count} bytes (got ${total})`));
    }

    socket.on('data', onData);
    socket.on('error', onError);
    socket.on('close', onClose);
  });
}

async function connectRawSocket(host: string, port: number): Promise<net.Socket> {
  return new Promise<net.Socket>((resolve, reject) => {
    const socket = net.createConnection({ host, port });
    socket.setTimeout(5_000);
    socket.once('connect', () => resolve(socket));
    socket.once('timeout', () => {
      socket.destroy();
      reject(new Error(`Timed out connecting to ${host}:${port}`));
    });
    socket.once('error', (err) => {
      socket.destroy();
      reject(err);
    });
  });
}

async function verifySOCKS5NoAuthRejectedAndRFC1929Accepted(
  host: string,
  port: number,
  username: string,
  password: string
): Promise<void> {
  const noAuthSocket = await connectRawSocket(host, port);
  try {
    noAuthSocket.write(Buffer.from([0x05, 0x01, 0x00]));
    const noAuthReply = await readExactBytes(noAuthSocket, 2);
    expect([...noAuthReply]).toEqual([0x05, 0xff]);
  } finally {
    noAuthSocket.destroy();
  }

  const authSocket = await connectRawSocket(host, port);
  try {
    authSocket.write(Buffer.from([0x05, 0x01, 0x02]));
    const methodReply = await readExactBytes(authSocket, 2);
    expect([...methodReply]).toEqual([0x05, 0x02]);

    const userBuf = Buffer.from(username, 'utf8');
    const passBuf = Buffer.from(password, 'utf8');
    const authPayload = Buffer.concat([
      Buffer.from([0x01, userBuf.length]),
      userBuf,
      Buffer.from([passBuf.length]),
      passBuf,
    ]);
    authSocket.write(authPayload);
    const authReply = await readExactBytes(authSocket, 2);
    expect([...authReply]).toEqual([0x01, 0x00]);
  } finally {
    authSocket.destroy();
  }
}

async function probeHTTPProxyUnauthenticated(
  host: string,
  port: number
): Promise<{ statusCode: number; proxyAuthenticate: string }> {
  return new Promise((resolve, reject) => {
    const req = http.request(
      {
        hostname: host,
        port,
        method: 'GET',
        path: 'http://example.invalid/',
        agent: false,
        headers: {
          Host: 'example.invalid',
        },
      },
      (res) => {
        res.resume();
        res.on('end', () => {
          const hdr = res.headers['proxy-authenticate'];
          resolve({
            statusCode: res.statusCode ?? 0,
            proxyAuthenticate: Array.isArray(hdr) ? hdr.join(', ') : (hdr ?? ''),
          });
        });
      }
    );
    req.on('error', reject);
    req.end();
  });
}

async function canConnectTCP(host: string, port: number): Promise<boolean> {
  return new Promise<boolean>((resolve) => {
    const socket = net.createConnection({ host, port });
    socket.setTimeout(350);
    socket.once('connect', () => {
      socket.destroy();
      resolve(true);
    });
    socket.once('timeout', () => {
      socket.destroy();
      resolve(false);
    });
    socket.once('error', () => {
      socket.destroy();
      resolve(false);
    });
  });
}

test.beforeAll(async () => {
  server = await startHeadlessServer('noone-e2e-mcp-external-agent-');
});

test.afterAll(async () => {
  await server?.stop();
  server = null;
});

test('External containerized AI agent MCP container bridge, attenuated sub-tokens, ephemeral tunnel proxy, and parent cascade cleanup', async ({
  page,
}) => {
  const pageErrors: string[] = [];
  const consoleErrors: string[] = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));
  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      consoleErrors.push(msg.text());
    }
  });

  const mcpPort = parsePortFromAddr(server!.mcpAddr);

  // =========================================================================
  // Batch 1 — Container Host Access & Network Settings UI
  // =========================================================================
  await page.goto(server!.baseURL);
  await expect(page.getByTestId('nav-mcp')).toBeVisible();
  await page.getByTestId('nav-mcp').click();
  await expect(page.getByTestId('mcp-view')).toBeVisible();
  await expect(page.getByTestId('mcp-listen-addr')).toHaveValue(server!.mcpAddr);
  await expect(page.getByTestId('nav-mcp')).toHaveAttribute('data-mcp-status', 'running');
  await expect(page.locator('input[type="password"]')).toHaveCount(0);

  const rotateKeyPromise = page.waitForResponse(
    (resp) => resp.url().endsWith('/api/mcp/key/rotate') && resp.request().method() === 'POST'
  );
  await page.getByTestId('mcp-rotate-key-btn').click();
  const rotateKeyResp = await rotateKeyPromise;
  expect(rotateKeyResp.ok()).toBeTruthy();

  await expect(page.getByTestId('mcp-token-value')).toBeVisible();
  const primaryToken = (await page.getByTestId('mcp-token-value').innerText()).trim();
  expect(primaryToken).toMatch(/^noone_[0-9a-f]{64}$/);

  const toolsListRpc = { jsonrpc: '2.0', id: 1, method: 'tools/list', params: {} };
  const containerHostHeader = `host.docker.internal:${mcpPort}`;

  // Before enabling container host access -> Host: host.docker.internal:<mcpPort> must return 403.
  const deniedBeforeToggle = await postMCPWithCustomHeaders(mcpPort, primaryToken, toolsListRpc, {
    hostHeader: containerHostHeader,
  });
  expect(deniedBeforeToggle.statusCode).toBe(403);
  expect(deniedBeforeToggle.bodyText).toContain('forbidden host');

  // Toggle mcp-allow-container-hosts in the browser UI -> takes effect live without server restart.
  const enableContainerHostsPromise = page.waitForResponse(
    (resp) => resp.url().endsWith('/api/mcp/settings') && resp.request().method() === 'PUT'
  );
  await page.getByTestId('mcp-allow-container-hosts').click();
  const enableContainerHostsResp = await enableContainerHostsPromise;
  expect(enableContainerHostsResp.ok()).toBeTruthy();
  await expect(page.getByTestId('mcp-allow-container-hosts')).toHaveAttribute(
    'aria-checked',
    'true'
  );

  // Verify Docker Container target selector renders container endpoint & plaintext key in setup preview.
  await expect(page.getByTestId('mcp-template-host-target')).toBeVisible();
  await page
    .getByTestId('mcp-template-host-target')
    .locator('[data-slot="segmented-control-item"]')
    .nth(1)
    .click();
  await expect(page.getByTestId('mcp-setup-preview')).toContainText(
    `http://host.docker.internal:${mcpPort}/mcp`
  );
  await expect(page.getByTestId('mcp-setup-preview')).toContainText(primaryToken);

  // Exact same HTTP POST with Host: host.docker.internal:<mcpPort> now returns 200 OK.
  const allowedAfterToggle = await postMCPWithCustomHeaders(mcpPort, primaryToken, toolsListRpc, {
    hostHeader: containerHostHeader,
  });
  expect(allowedAfterToggle.statusCode).toBe(200);
  const parsedPrimaryTools = JSON.parse(allowedAfterToggle.bodyText) as {
    result?: { tools?: Array<{ name: string }> };
  };
  const primaryToolNames = (parsedPrimaryTools.result?.tools ?? []).map((t) => t.name);
  expect(primaryToolNames).toContain('mcp_subtoken_manage');
  expect(primaryToolNames).toContain('tunnel_proxy_manage');

  // Open mcp-network-settings-toggle and verify mcp-network-settings-panel controls render and save cleanly.
  await page.getByTestId('mcp-network-settings-toggle').click();
  const netPanel = page.getByTestId('mcp-network-settings-panel');
  await expect(netPanel).toBeVisible();
  await expect(page.getByTestId('mcp-auto-start-toggle')).toHaveAttribute('aria-checked', 'true');
  await expect(page.getByTestId('mcp-allow-non-loopback')).toHaveAttribute('aria-checked', 'false');

  await page.getByTestId('mcp-allow-non-loopback').click();
  await expect(page.getByTestId('mcp-non-loopback-warning')).toBeVisible();
  await page.getByTestId('mcp-allow-non-loopback').click();
  await expect(page.getByTestId('mcp-non-loopback-warning')).toHaveCount(0);

  await page.getByTestId('mcp-allowed-hosts-input').fill('bridge.dev.local');
  await page.getByTestId('mcp-allowed-origins-input').fill('http://console.dev.local:8080');

  const saveNetPanelPromise = page.waitForResponse(
    (resp) => resp.url().endsWith('/api/mcp/settings') && resp.request().method() === 'PUT'
  );
  await page.getByTestId('mcp-network-settings-save').click();
  const saveNetPanelResp = await saveNetPanelPromise;
  expect(saveNetPanelResp.ok()).toBeTruthy();

  const customBridgeResp = await postMCPWithCustomHeaders(mcpPort, primaryToken, toolsListRpc, {
    hostHeader: `bridge.dev.local:${mcpPort}`,
    originHeader: 'http://console.dev.local:8080',
  });
  expect(customBridgeResp.statusCode).toBe(200);

  // =========================================================================
  // Batch 2 — Multi-Token UI, Auto-Preauth, Control Scopes & mcp_subtoken_manage
  // =========================================================================
  const tokensSection = page.getByTestId('mcp-client-tokens-section');
  await expect(tokensSection).toBeVisible();
  await expect(page.getByTestId('mcp-client-tokens-empty')).toBeVisible();

  await page.getByTestId('mcp-create-token-btn').click();
  const tokenDialog = page.getByTestId('mcp-token-dialog');
  await expect(tokenDialog).toBeVisible();
  await expect(tokenDialog.locator('input[type="password"]')).toHaveCount(0);

  await page.getByTestId('mcp-token-name-input').fill('Container-Orchestrator');
  await page.getByTestId('mcp-token-grant-mode-select').selectOption('token_direct');
  await page.getByTestId('mcp-token-site-scope-select').selectOption('sites');
  await ensureAriaChecked(page.getByTestId('mcp-token-auto-bind-switch'), true);

  // Control scopes: grant site:manage, site:connect, tunnel:manage, mcp:token_issue; omit site:share, site:read, traffic:read.
  await ensureAriaChecked(page.getByTestId('mcp-token-control-scope-site:manage'), true);
  await ensureAriaChecked(page.getByTestId('mcp-token-control-scope-site:connect'), true);
  await ensureAriaChecked(page.getByTestId('mcp-token-control-scope-tunnel:manage'), true);
  await ensureAriaChecked(page.getByTestId('mcp-token-control-scope-mcp:token_issue'), true);
  await ensureAriaChecked(page.getByTestId('mcp-token-control-scope-site:share'), false);
  await ensureAriaChecked(page.getByTestId('mcp-token-control-scope-site:read'), false);
  await ensureAriaChecked(page.getByTestId('mcp-token-control-scope-traffic:read'), false);

  // Plugin scopes: grant diag:read, cmd:exec, file:read; ensure file:write is NOT granted.
  await ensureAriaChecked(page.getByTestId('mcp-token-plugin-scope-diag:read'), true);
  await ensureAriaChecked(page.getByTestId('mcp-token-plugin-scope-cmd:exec'), true);
  await ensureAriaChecked(page.getByTestId('mcp-token-plugin-scope-file:read'), true);
  await ensureAriaChecked(page.getByTestId('mcp-token-plugin-scope-file:write'), false);

  await page.getByTestId('mcp-token-allowed-roots-input').fill('/sandbox');

  const createTokenPromise = page.waitForResponse(
    (resp) => resp.url().endsWith('/api/mcp/tokens') && resp.request().method() === 'POST'
  );
  await page.getByTestId('mcp-token-submit-btn').click();
  const createTokenResp = await createTokenPromise;
  expect(createTokenResp.ok()).toBeTruthy();
  const createdTokenBody = (await createTokenResp.json()) as {
    token: { id: string; token: string };
  };
  const orchestratorTokenId = createdTokenBody.token.id;
  expect(orchestratorTokenId).toBeTruthy();

  await expect(tokenDialog).toHaveCount(0);
  const orchestratorRow = page.getByTestId(`mcp-token-row-${orchestratorTokenId}`);
  await expect(orchestratorRow).toBeVisible();
  await expect(orchestratorRow).toContainText('Container-Orchestrator');
  await expect(page.locator('input[type="password"]')).toHaveCount(0);

  // Read the created Orchestrator Token's plaintext value directly from the UI (verifying zero masking).
  const orchestratorToken = (
    await page.getByTestId(`mcp-token-plaintext-${orchestratorTokenId}`).innerText()
  ).trim();
  expect(orchestratorToken).toMatch(/^noone_[0-9a-f]{64}$/);
  expect(orchestratorToken).toBe(createdTokenBody.token.token);

  const orchestratorMCP = createMCPClient(server!.mcpAddr, orchestratorToken);

  // 1) Call create_site for PHP site -> succeeds and auto-binds into orchestrator's allowed_site_ids.
  const createPhpResult = await orchestratorMCP.call('create_site', {
    name: 'Container-Onboarded-Site',
    runtime: 'php',
    endpoint: 'http://127.0.0.1:19999/shell.php',
  });
  expect(createPhpResult.isError).toBeFalsy();
  const createdPhpSite = (
    mcpStructured(createPhpResult) as {
      site: { id: string; name: string; runtime: string };
    }
  ).site;
  expect(createdPhpSite.id).toBeTruthy();
  expect(createdPhpSite.name).toBe('Container-Onboarded-Site');
  expect(createdPhpSite.runtime).toBe('php');

  // Prove auto-bind took effect under site_scope="sites": immediate update_site on createdPhpSite.id succeeds.
  const updatePhpResult = await orchestratorMCP.call('update_site', {
    site_id: createdPhpSite.id,
    custom_headers: { 'X-Agent-Onboarded': '1' },
  });
  expect(updatePhpResult.isError).toBeFalsy();

  // Also onboard a tunnel-capable Java outlet site (PHP is unary/stateless and excluded from tunnel proxy hops).
  const createOutletResult = await orchestratorMCP.call('create_site', {
    name: 'Container-Tunnel-Outlet',
    runtime: 'java',
    endpoint: 'http://127.0.0.1:19998/entry.jsp',
  });
  expect(createOutletResult.isError).toBeFalsy();
  const createdOutletSite = (
    mcpStructured(createOutletResult) as {
      site: { id: string; name: string; runtime: string };
    }
  ).site;
  expect(createdOutletSite.id).toBeTruthy();

  // 2) Call export_site_share_links with Orchestrator Token -> IsError: true (site:share was omitted!).
  const exportShareDenied = await orchestratorMCP.call('export_site_share_links', {
    site_ids: [createdPhpSite.id],
  });
  expect(exportShareDenied.isError).toBe(true);
  expect(mcpText(exportShareDenied)).toContain('authorization_required');

  // 3) Verify attenuation enforcement: unheld plugin_scope (file:write) or wider root (/etc) fails closed.
  const escalatePluginScope = await orchestratorMCP.call('mcp_subtoken_manage', {
    action: 'create',
    name: 'escalate-file-write',
    allowed_site_ids: [createdPhpSite.id],
    control_scopes: ['site:connect'],
    plugin_scopes: ['file:write'],
    allowed_roots: ['/sandbox/sub'],
    ttl_seconds: 600,
  });
  expect(escalatePluginScope.isError).toBe(true);
  expect(mcpText(escalatePluginScope)).toContain('exceeds parent');

  const escalateRootPrefix = await orchestratorMCP.call('mcp_subtoken_manage', {
    action: 'create',
    name: 'escalate-etc-root',
    allowed_site_ids: [createdPhpSite.id],
    control_scopes: ['site:connect'],
    plugin_scopes: ['file:read'],
    allowed_roots: ['/etc'],
    ttl_seconds: 600,
  });
  expect(escalateRootPrefix.isError).toBe(true);
  expect(mcpText(escalateRootPrefix)).toContain('escapes parent');

  // 4) Mint attenuated Worker Sub-Token via mcp_subtoken_manage -> returns plaintext noone_sub_... token.
  const mintWorkerResult = await orchestratorMCP.call('mcp_subtoken_manage', {
    action: 'create',
    name: 'worker-container-1',
    allowed_site_ids: [createdPhpSite.id, createdOutletSite.id],
    control_scopes: ['site:connect', 'tunnel:manage'],
    plugin_scopes: ['file:read'],
    allowed_roots: ['/sandbox/sub'],
    ttl_seconds: 600,
  });
  expect(mintWorkerResult.isError).toBeFalsy();
  const mintedWorker = mcpStructured(mintWorkerResult) as {
    token: string;
    subtoken: { id: string; name: string; parent_token_id: string };
  };
  const workerToken = mintedWorker.token;
  const workerTokenId = mintedWorker.subtoken.id;
  expect(workerToken).toMatch(/^noone_sub_[0-9a-f]+$/);
  expect(mintedWorker.subtoken.parent_token_id).toBe(orchestratorTokenId);

  // 5) Using Worker Sub-Token over /mcp: verify tools/list omits credential/management tools & get_site denies with zero psk_hex leak.
  const workerMCP = createMCPClient(server!.mcpAddr, workerToken);
  const workerTools = await workerMCP.tools();
  for (const forbiddenTool of [
    'list_sites',
    'get_site',
    'export_site_share_links',
    'download_script',
    'mcp_subtoken_manage',
  ]) {
    expect(workerTools).not.toContain(forbiddenTool);
  }
  expect(workerTools).toContain('connect_site');
  expect(workerTools).toContain('tunnel_proxy_manage');
  expect(workerTools).toContain('file_read');

  const getSiteDenied = await workerMCP.call('get_site', { site_id: createdPhpSite.id });
  expect(getSiteDenied.isError).toBe(true);
  expect(mcpText(getSiteDenied)).toContain('authorization_required');
  expect(JSON.stringify(getSiteDenied).toLowerCase()).not.toContain('psk_hex');

  // 6) Refresh mcp-client-tokens-section in browser UI -> verify worker-container-1 appears nested under Orchestrator Token in plaintext.
  const refreshTokensPromise = page.waitForResponse(
    (resp) => resp.url().endsWith('/api/mcp/tokens') && resp.request().method() === 'GET'
  );
  await page.getByTestId('mcp-refresh-perms-btn').click();
  await refreshTokensPromise;

  const workerRow = page.getByTestId(`mcp-token-row-${workerTokenId}`);
  await expect(workerRow).toBeVisible();
  await expect(workerRow).toContainText('worker-container-1');
  await expect(workerRow).toContainText('← Container-Orchestrator');
  const workerPlaintext = page.getByTestId(`mcp-token-plaintext-${workerTokenId}`);
  await expect(workerPlaintext).toHaveText(workerToken);
  const workerPlaintextBox = await workerPlaintext.boundingBox();
  expect(workerPlaintextBox).not.toBeNull();
  expect(workerPlaintextBox!.width).toBeGreaterThanOrEqual(180);
  expect(workerPlaintextBox!.height).toBeLessThanOrEqual(80);

  const tokenRows = tokensSection.locator('[data-testid^="mcp-token-row-"]');
  await expect(tokenRows).toHaveCount(2);
  await expect(tokenRows.nth(0)).toHaveAttribute(
    'data-testid',
    `mcp-token-row-${orchestratorTokenId}`
  );
  await expect(tokenRows.nth(1)).toHaveAttribute('data-testid', `mcp-token-row-${workerTokenId}`);

  // =========================================================================
  // Batch 3 — tunnel_proxy_manage & Automatic Cascading Cleanup on Parent Disable/Revoke
  // =========================================================================
  // Stateless PHP site cannot act as tunnel proxy hop; tunnel-capable Java outlet site succeeds.
  const phpProxyDenied = await workerMCP.call('tunnel_proxy_manage', {
    action: 'create',
    name: 'php-unsupported-proxy',
    outlet_site_id: createdPhpSite.id,
    listen_host: '127.0.0.1',
    listen_port: 0,
    generate_auth: true,
  });
  expect(phpProxyDenied.isError).toBe(true);

  const createProxyResult = await workerMCP.call('tunnel_proxy_manage', {
    action: 'create',
    name: 'worker-ephemeral-proxy',
    outlet_site_id: createdOutletSite.id,
    listen_host: '127.0.0.1',
    listen_port: 0,
    generate_auth: true,
  });
  expect(createProxyResult.isError).toBeFalsy();
  const createdProxy = (
    mcpStructured(createProxyResult) as {
      proxy: {
        id: string;
        name: string;
        running: boolean;
        bound_port: number;
        listen_addr: string;
        proxy_username: string;
        proxy_password: string;
        socks5_url: string;
        http_proxy_url: string;
        owner_token_id: string;
      };
    }
  ).proxy;

  expect(createdProxy.running).toBe(true);
  expect(createdProxy.bound_port).toBeGreaterThan(0);
  expect(createdProxy.owner_token_id).toBe(workerTokenId);
  expect(createdProxy.proxy_username).toMatch(/^noone_[0-9a-f]+$/);
  expect(createdProxy.proxy_password).toMatch(/^[0-9a-f]{32}$/);
  const expectedHostPort = `127.0.0.1:${createdProxy.bound_port}`;
  expect(createdProxy.listen_addr).toBe(expectedHostPort);
  expect(createdProxy.socks5_url).toBe(
    `socks5h://${createdProxy.proxy_username}:${createdProxy.proxy_password}@${expectedHostPort}`
  );
  expect(createdProxy.http_proxy_url).toBe(
    `http://${createdProxy.proxy_username}:${createdProxy.proxy_password}@${expectedHostPort}`
  );

  // Verify raw TCP SOCKS5 handshake (No-Auth rejected with 0xFF; RFC 1929 credentials accepted with 0x00)
  // AND HTTP request without Proxy-Authorization returns 407 Proxy Authentication Required.
  await verifySOCKS5NoAuthRejectedAndRFC1929Accepted(
    '127.0.0.1',
    createdProxy.bound_port,
    createdProxy.proxy_username,
    createdProxy.proxy_password
  );
  const unauthHttpProbe = await probeHTTPProxyUnauthenticated('127.0.0.1', createdProxy.bound_port);
  expect(unauthHttpProbe.statusCode).toBe(407);
  expect(unauthHttpProbe.proxyAuthenticate).toContain('Basic');

  // Navigate to TunnelProxiesView in browser UI -> verify worker-ephemeral-proxy and plaintext URLs + tunnel settings control.
  await page.getByTestId('nav-tunnel-proxies').click();
  await expect(page.getByTestId('tunnel-proxies-view')).toBeVisible();

  const proxyCard = page.getByTestId(`tunnel-proxy-card-${createdProxy.id}`);
  await expect(proxyCard).toBeVisible();
  await expect(proxyCard).toContainText('worker-ephemeral-proxy');
  await expect(page.getByTestId(`tunnel-proxy-auth-badge-${createdProxy.id}`)).toBeVisible();
  await expect(page.getByTestId(`tunnel-proxy-addr-${createdProxy.id}`)).toHaveText(
    expectedHostPort
  );
  await expect(page.getByTestId(`tunnel-proxy-socks5-url-${createdProxy.id}`)).toHaveText(
    createdProxy.socks5_url
  );
  await expect(page.getByTestId(`tunnel-proxy-http-url-${createdProxy.id}`)).toHaveText(
    createdProxy.http_proxy_url
  );
  await expect(page.locator('input[type="password"]')).toHaveCount(0);

  await page.getByTestId('tunnel-proxies-settings-btn').click();
  await expect(page.getByTestId('tunnel-settings-drawer')).toBeVisible();
  await expect(page.getByTestId('tunnel-allowed-listen-hosts-input')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('tunnel-settings-drawer')).toHaveCount(0);

  // Return to MCPView and disable the parent Orchestrator Token -> verify cascading 401 + automatic TCP port teardown.
  await page.getByTestId('nav-mcp').click();
  await expect(page.getByTestId('mcp-view')).toBeVisible();

  const disableParentPromise = page.waitForResponse(
    (resp) =>
      resp.url().endsWith(`/api/mcp/tokens/${orchestratorTokenId}`) &&
      resp.request().method() === 'PATCH'
  );
  await page.getByTestId(`mcp-token-toggle-${orchestratorTokenId}`).click();
  const disableParentResp = await disableParentPromise;
  expect(disableParentResp.ok()).toBeTruthy();

  // 1) Worker Sub-Token HTTP /mcp request immediately returns 401 Unauthorized.
  const workerAfterDisable = await postMCPWithCustomHeaders(mcpPort, workerToken, toolsListRpc);
  expect(workerAfterDisable.statusCode).toBe(401);

  // 2) worker-ephemeral-proxy TCP port 127.0.0.1:<bound_port> is automatically closed and cleaned up.
  await expect
    .poll(() => canConnectTCP('127.0.0.1', createdProxy.bound_port), {
      timeout: 5_000,
    })
    .toBe(false);

  // Also exercise parent Orchestrator Token Revoke UI -> cascades and removes parent + child rows cleanly.
  await page.getByTestId(`mcp-token-revoke-${orchestratorTokenId}`).click();
  await expect(page.getByTestId('mcp-token-confirm-dialog')).toBeVisible();
  const revokeParentPromise = page.waitForResponse(
    (resp) =>
      resp.url().endsWith(`/api/mcp/tokens/${orchestratorTokenId}`) &&
      resp.request().method() === 'DELETE'
  );
  await page.getByTestId('mcp-token-confirm-btn').click();
  const revokeParentResp = await revokeParentPromise;
  expect(revokeParentResp.ok()).toBeTruthy();
  await expect(page.getByTestId('mcp-client-tokens-empty')).toBeVisible();

  // Verify TunnelProxiesView is now empty after automatic cascading cleanup.
  await page.getByTestId('nav-tunnel-proxies').click();
  await expect(page.getByTestId('tunnel-proxies-view')).toBeVisible();
  await expect(page.getByTestId('tunnel-proxies-empty')).toBeVisible();

  expect(pageErrors).toEqual([]);
  expect(consoleErrors).toEqual([]);
});
