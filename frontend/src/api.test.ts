import assert from 'node:assert/strict';
import http from 'node:http';
import type { AddressInfo } from 'node:net';
import test from 'node:test';

import {
  api,
  ApiError,
  clearDevBrowserSessionToken,
  getSessionSource,
  isJavaRecipesModuleLoadedForTest,
  requestJson,
  setDevBrowserSessionToken,
  setUnauthorizedHandler,
} from './api.ts';
import { copyText, readClipboardText } from './lib/clipboard.ts';
import {
  getDesktopNotificationPermissionState,
  resetDesktopNotificationStateForTest,
  sendDesktopSystemNotification,
  subscribeDesktopNotificationState,
} from './lib/desktopNotifications.ts';

function createMemoryStorage(): Storage {
  const data = new Map<string, string>();
  return {
    get length() {
      return data.size;
    },
    clear() {
      data.clear();
    },
    getItem(key: string) {
      return data.has(key) ? (data.get(key) ?? null) : null;
    },
    key(index: number) {
      return Array.from(data.keys())[index] ?? null;
    },
    removeItem(key: string) {
      data.delete(key);
    },
    setItem(key: string, value: string) {
      data.set(key, value);
    },
  };
}

test('api requestJson enforces JSON decoding, preserves structured errors, FormData boundary, explicit token, and session source precedence', async (t) => {
  const server = http.createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on('data', (chunk: Buffer) => chunks.push(chunk));
    req.on('end', () => {
      const bodyStr = Buffer.concat(chunks).toString('utf8');
      if (req.url === '/api/test-non-json') {
        res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
        res.end('<html><body>SPA fallback</body></html>');
        return;
      }
      if (req.url === '/api/test-error') {
        res.writeHead(422, { 'Content-Type': 'application/json' });
        res.end(
          JSON.stringify({
            error_code: 'invalid_endpoint',
            error_message: 'Endpoint query params are forbidden',
          })
        );
        return;
      }
      if (req.url === '/api/test-echo') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(
          JSON.stringify({
            token: req.headers['x-noone-token'] || '',
            content_type: req.headers['content-type'] || '',
            body: bodyStr,
          })
        );
        return;
      }
      res.writeHead(404, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ error_code: 'not_found', error_message: 'not found' }));
    });
  });

  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', () => resolve()));
  const { port } = server.address() as AddressInfo;
  const apiBaseURL = `http://127.0.0.1:${port}`;

  const prevWindow = (globalThis as { window?: unknown }).window;
  const prevDocument = (globalThis as { document?: unknown }).document;
  const prevSessionStorage = (globalThis as { sessionStorage?: unknown }).sessionStorage;

  let metaToken = '';
  const storage = createMemoryStorage();
  const fakeWindow = {
    location: { hostname: '127.0.0.1', hash: '', pathname: '/', search: '' },
    history: { replaceState: () => {} },
    __NOONE__: { apiBaseURL, token: '' },
  };
  const fakeDocument = {
    querySelector: (selector: string) => {
      if (selector === 'meta[name="noone-token"]' && metaToken) {
        return { getAttribute: () => metaToken };
      }
      return null;
    },
  };

  Object.defineProperty(globalThis, 'window', {
    value: fakeWindow,
    configurable: true,
    writable: true,
  });
  Object.defineProperty(globalThis, 'document', {
    value: fakeDocument,
    configurable: true,
    writable: true,
  });
  Object.defineProperty(globalThis, 'sessionStorage', {
    value: storage,
    configurable: true,
    writable: true,
  });

  t.after(async () => {
    clearDevBrowserSessionToken();
    if (prevWindow === undefined) delete (globalThis as { window?: unknown }).window;
    else
      Object.defineProperty(globalThis, 'window', {
        value: prevWindow,
        configurable: true,
        writable: true,
      });
    if (prevDocument === undefined) delete (globalThis as { document?: unknown }).document;
    else
      Object.defineProperty(globalThis, 'document', {
        value: prevDocument,
        configurable: true,
        writable: true,
      });
    if (prevSessionStorage === undefined)
      delete (globalThis as { sessionStorage?: unknown }).sessionStorage;
    else
      Object.defineProperty(globalThis, 'sessionStorage', {
        value: prevSessionStorage,
        configurable: true,
        writable: true,
      });
    await new Promise<void>((resolve) => server.close(() => resolve()));
  });

  // 1. Session source precedence: none -> dev_browser -> desktop -> meta
  assert.equal(getSessionSource(), 'none');
  setDevBrowserSessionToken('dev-tok-1');
  assert.equal(getSessionSource(), 'dev_browser');
  fakeWindow.__NOONE__.token = 'desktop-tok-2';
  assert.equal(getSessionSource(), 'desktop');
  metaToken = 'meta-tok-3';
  assert.equal(getSessionSource(), 'meta');

  // 2. Non-JSON 2xx must reject with ApiError('invalid_json', ..., 200)
  await assert.rejects(
    () => requestJson('/api/test-non-json'),
    (err: unknown) => {
      assert.ok(err instanceof ApiError);
      assert.equal(err.code, 'invalid_json');
      assert.equal(err.status, 200);
      return true;
    }
  );

  // 3. Structured 4xx preserves error_code, error_message, and HTTP status
  await assert.rejects(
    () => requestJson('/api/test-error'),
    (err: unknown) => {
      assert.ok(err instanceof ApiError);
      assert.equal(err.code, 'invalid_endpoint');
      assert.equal(err.message, 'Endpoint query params are forbidden');
      assert.equal(err.status, 422);
      return true;
    }
  );

  // 4. Default token header follows precedence (meta) and explicit X-NoOne-Token is preserved
  const defaultEcho = await requestJson<{ token: string; content_type: string }>('/api/test-echo', {
    method: 'POST',
    body: JSON.stringify({ ping: true }),
  });
  assert.equal(defaultEcho.token, 'meta-tok-3');
  assert.equal(defaultEcho.content_type, 'application/json');

  const overrideEcho = await requestJson<{ token: string }>('/api/test-echo', {
    method: 'POST',
    headers: { 'X-NoOne-Token': 'explicit-override-token' },
    body: JSON.stringify({ ping: true }),
  });
  assert.equal(overrideEcho.token, 'explicit-override-token');

  // 5. FormData preserves multipart/form-data Content-Type with boundary instead of forcing application/json
  const fd = new FormData();
  fd.append('field', 'hello');
  const formEcho = await requestJson<{ content_type: string; body: string }>('/api/test-echo', {
    method: 'POST',
    body: fd,
  });
  assert.match(formEcho.content_type, /^multipart\/form-data;\s*boundary=/i);
  assert.match(formEcho.body, /name="field"/);
  assert.match(formEcho.body, /hello/);
});

test('api.exportActivity and api.fileDownloadBrowser propagate save picker saved and canceled status', async (t) => {
  let saveDesktopBehavior: 'canceled' | 'saved' = 'canceled';
  const server = http.createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on('data', (chunk: Buffer) => chunks.push(chunk));
    req.on('end', () => {
      if (req.url?.startsWith('/api/activity/export')) {
        res.writeHead(200, {
          'Content-Type': 'application/json',
          'Content-Disposition': 'attachment; filename="noone-audit-test.json"',
          'X-Export-Count': '13',
          'X-Export-Truncated': 'false',
        });
        res.end('[{"id":"a1"}]');
        return;
      }
      if (req.url?.startsWith('/api/sites/s1/files/download')) {
        res.writeHead(200, { 'Content-Type': 'text/plain; charset=utf-8' });
        res.end('probe-payload');
        return;
      }
      if (req.url === '/api/desktop/save-file') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        if (saveDesktopBehavior === 'canceled') {
          res.end(JSON.stringify({ saved: false, canceled: true }));
        } else {
          res.end(JSON.stringify({ saved: true, canceled: false, path: '/tmp/exported.json' }));
        }
        return;
      }
      res.writeHead(404, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ error_code: 'not_found', error_message: 'not found' }));
    });
  });

  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', () => resolve()));
  const { port } = server.address() as AddressInfo;
  const apiBaseURL = `http://127.0.0.1:${port}`;

  const prevWindow = (globalThis as { window?: unknown }).window;
  const prevDocument = (globalThis as { document?: unknown }).document;
  const prevNavigator = (globalThis as { navigator?: unknown }).navigator;

  const fakeWindow: {
    location: { hostname: string; hash: string; pathname: string; search: string };
    history: { replaceState: () => void };
    __NOONE__?: { apiBaseURL: string; token: string };
    showSaveFilePicker?: () => Promise<never>;
  } = {
    location: { hostname: '127.0.0.1', hash: '', pathname: '/', search: '' },
    history: { replaceState: () => {} },
    __NOONE__: { apiBaseURL, token: 'tok-export' },
  };

  Object.defineProperty(globalThis, 'window', {
    value: fakeWindow,
    configurable: true,
    writable: true,
  });
  Object.defineProperty(globalThis, 'document', {
    value: { querySelector: () => null },
    configurable: true,
    writable: true,
  });
  Object.defineProperty(globalThis, 'navigator', {
    value: { webdriver: false },
    configurable: true,
    writable: true,
  });

  t.after(async () => {
    if (prevWindow === undefined) delete (globalThis as { window?: unknown }).window;
    else
      Object.defineProperty(globalThis, 'window', {
        value: prevWindow,
        configurable: true,
        writable: true,
      });
    if (prevDocument === undefined) delete (globalThis as { document?: unknown }).document;
    else
      Object.defineProperty(globalThis, 'document', {
        value: prevDocument,
        configurable: true,
        writable: true,
      });
    if (prevNavigator === undefined) delete (globalThis as { navigator?: unknown }).navigator;
    else
      Object.defineProperty(globalThis, 'navigator', {
        value: prevNavigator,
        configurable: true,
        writable: true,
      });
    await new Promise<void>((resolve) => server.close(() => resolve()));
  });

  // Desktop save dialog canceled
  saveDesktopBehavior = 'canceled';
  const canceledExport = await api.exportActivity('json', { action: 'mcp.start' });
  assert.deepEqual(canceledExport, {
    filename: 'noone-audit-test.json',
    count: 13,
    truncated: false,
    status: 'canceled',
  });
  const canceledDownload = await api.fileDownloadBrowser('s1', '/tmp/probe.txt');
  assert.deepEqual(canceledDownload, { status: 'canceled' });

  // Desktop save dialog confirmed
  saveDesktopBehavior = 'saved';
  const savedExport = await api.exportActivity('json', { action: 'mcp.start' });
  assert.deepEqual(savedExport, {
    filename: 'exported.json',
    path: '/tmp/exported.json',
    count: 13,
    truncated: false,
    status: 'saved',
  });
  const savedDownload = await api.fileDownloadBrowser('s1', '/tmp/probe.txt');
  assert.deepEqual(savedDownload, { status: 'saved', path: '/tmp/exported.json' });
});

test('api port scan enhancement, CIDR, history export, recon actions, OPSEC headers and error mapping', async (t) => {
  const { OPSEC_WARNING_EVENT } = await import('./lib/opsec.ts');
  const scanResponse: import('./types.ts').PortScanResponse = {
    ip: '127.0.0.1',
    open_ports: [80, 1900],
    findings: [
      {
        port: 80,
        service: 'http',
        category: 'web',
        risk_level: 'high',
        common_risk: true,
      },
    ],
    summary: {
      total_requested: 2,
      checked_count: 2,
      open_count: 2,
      critical_count: 0,
      high_count: 1,
      medium_count: 0,
      info_count: 0,
      banner_count: 1,
      fingerprint_count: 1,
      udp_probe_count: 1,
      udp_responded_count: 1,
    },
    backend: 'node',
    duration_ms: 12,
    enhanced: true,
    banners: [
      {
        port: 80,
        banner: 'Server: nginx/1.25.0',
        raw_hex: '6e67696e782f312e3235',
        bytes_read: 20,
        duration_ms: 2,
      },
    ],
    fingerprints: [
      {
        port: 80,
        service: 'http',
        product: 'nginx',
        version: '1.25.0',
        confidence: 'high',
        evidence: ['Server header'],
      },
    ],
    udp_probes: [
      {
        action: 'udp_probe',
        backend: 'node',
        host: '127.0.0.1',
        port: 1900,
        status: 'responded',
        sent_hex: '70696e67',
        sent_bytes: 4,
        response_hex: '706f6e67',
        response_bytes: 4,
        response_text: 'pong',
        source: 'udp',
        service: 'ssdp',
        duration_ms: 3,
      },
    ],
    responded_udp_ports: [1900],
  };
  const cidrTask: import('./types.ts').PortScanCIDRTask = {
    id: 'task/1',
    site_id: 's1',
    created_at: '2026-12-21T00:00:00Z',
    updated_at: '2026-12-21T00:00:02Z',
    finished_at: '2026-12-21T00:00:02Z',
    status: 'completed',
    cidr: '127.0.0.0/30',
    network: '127.0.0.0/30',
    host_count: 2,
    completed_hosts: 2,
    total_ports: 4,
    checked_ports: 4,
    open_host_count: 1,
    open_port_count: 2,
    request: {
      cidr: '127.0.0.0/30',
      ports: [80, 1900],
      grab_banners: true,
      fingerprint: true,
      udp_probe_ports: [1900],
    },
    results: [
      {
        host: '127.0.0.1',
        status: 'ok',
        open_ports: [80, 1900],
        open_count: 2,
        checked_count: 2,
        backend: 'node',
        duration_ms: 12,
        enhanced: true,
        banner_count: 1,
        fingerprint_count: 1,
        udp_probe_count: 1,
        udp_responded_count: 1,
        response: scanResponse,
      },
    ],
    history_entry_id: 'hist-1',
  };
  const historyEntry: import('./types.ts').PortScanHistoryEntry = {
    id: 'hist 1',
    site_id: 's1',
    created_at: '2026-12-21T00:00:00Z',
    target_ip: '127.0.0.1',
    target_cidr: '127.0.0.0/30',
    task_id: 'task/1',
    ports_expr: '80,1900',
    include_common: false,
    timeout_ms: 500,
    concurrency: 8,
    open_count: 2,
    checked_count: 2,
    duration_ms: 12,
    enhanced: true,
    banner_count: 1,
    fingerprint_count: 1,
    udp_probe_count: 1,
    udp_responded_count: 1,
    response: scanResponse,
  };
  const dnsBulkResult: import('./types.ts').DNSBulkResult = {
    action: 'dns_bulk',
    backend: 'node',
    record_type: 'A',
    resolver_mode: 'dns',
    method: 'dns_udp',
    server: '127.0.0.1',
    server_port: 53,
    total: 2,
    resolved: 1,
    failed: 1,
    duration_ms: 8,
    results: [
      {
        name: 'alpha.recon.test',
        status: 'ok',
        rcode: 0,
        rcode_name: 'NOERROR',
        answers: [{ name: 'alpha.recon.test', type: 'A', ttl: 60, data: '10.20.30.40' }],
        addresses: ['10.20.30.40'],
        address_count: 1,
        duration_ms: 2,
      },
      {
        name: 'missing.recon.test',
        status: 'nxdomain',
        rcode: 3,
        rcode_name: 'NXDOMAIN',
        duration_ms: 3,
      },
    ],
  };
  const dnsQueryResult: import('./types.ts').DNSQueryResult = {
    action: 'dns_query',
    backend: 'node',
    query: 'alpha.recon.test',
    record_type: 'A',
    resolver_mode: 'system',
    method: 'system_resolver',
    server: '',
    server_port: 0,
    status: 'noerror',
    rcode: 0,
    rcode_name: 'NOERROR',
    answers: [],
    addresses: ['10.20.30.40'],
    address_count: 1,
    authorities: [],
    additionals: [],
    truncated: false,
    duration_ms: 2,
  };
  const udpResult: import('./types.ts').UDPProbeResult = {
    action: 'udp_probe',
    backend: 'node',
    host: '127.0.0.1',
    port: 53,
    status: 'responded',
    expect_response: true,
    response_received: true,
    sent_hex: '68656c6c6f',
    sent_bytes: 5,
    response_hex: '6563686f3a68656c6c6f',
    response_bytes: 10,
    response_text: 'echo:hello',
    source: 'udp',
    service: 'echo',
    duration_ms: 3,
  };
  const tcpResult: import('./types.ts').TCPProbeResult = {
    action: 'tcp_probe',
    backend: 'node',
    host: '127.0.0.1',
    port: 8080,
    status: 'responded',
    reachable: true,
    connected: true,
    latency_ms: 4,
    local_address: '127.0.0.1:54321',
    sent_hex: '68656c6c6f',
    sent_bytes: 5,
    read_response: true,
    response_hex: '706f6e67',
    response_text: 'pong',
    response_bytes: 4,
    response_truncated: false,
    duration_ms: 5,
  };
  const icmpResult: import('./types.ts').ICMPProbeResult = {
    action: 'icmp_probe',
    backend: 'node',
    host: '127.0.0.1',
    status: 'reachable',
    reachable: true,
    method: 'system_ping',
    output: '1 packets transmitted, 1 packets received',
    output_truncated: false,
    exit_code: 0,
    latency_ms: 1,
    duration_ms: 3,
  };
  const smbResult: import('./types.ts').SMBProbeResult = {
    action: 'smb_probe',
    backend: 'node',
    host: '127.0.0.1',
    port: 445,
    status: 'ok',
    smb_version: 'SMB 3.0.2',
    dialect: 'SMB 3.0.2',
    dialect_id: 770,
    signing_enabled: true,
    signing_required: false,
    server_guid: '00112233-4455-6677-8899-aabbccddeeff',
    duration_ms: 5,
  };
  const netbiosResult: import('./types.ts').NetBIOSProbeResult = {
    action: 'netbios_probe',
    backend: 'node',
    host: '127.0.0.1',
    port: 137,
    status: 'ok',
    name_count: 2,
    netbios_name: 'RECON-FIXTURE',
    workgroup: 'WORKGROUP',
    names: [
      { name: 'RECON-FIXTURE', suffix: 0, flags: 1024, group: false },
      { name: 'WORKGROUP', suffix: 0, flags: 33792, group: true },
    ],
    mac_address: '02:11:22:33:44:55',
    statistics: [0, 100, 200, 300, 400, 500],
    duration_ms: 4,
  };
  const oxidResult: import('./types.ts').OXIDProbeResult = {
    action: 'oxid_probe',
    backend: 'node',
    host: '127.0.0.1',
    port: 135,
    status: 'ok',
    interface_uuid: '8a885d04-1ceb-11c9-9fe8-08002b104860',
    interface_version: '2.0',
    binding_ack_result: 0,
    server_alive: true,
    evidence: ['bind_ack'],
    duration_ms: 6,
  };
  const ms17Result: import('./types.ts').MS17ProbeResult = {
    action: 'ms17_probe',
    backend: 'node',
    host: '127.0.0.1',
    port: 445,
    status: 'vulnerable',
    vulnerable: true,
    access_denied: false,
    nt_status: -1073740283,
    nt_status_hex: '0xc0000205',
    nt_status_name: 'STATUS_INSUFF_SERVER_RESOURCES',
    smb1_negotiated: true,
    session_setup: true,
    tree_connect: true,
    pipe_probe_sent: true,
    duration_ms: 7,
  };

  const calls: Array<{
    method: string;
    path: string;
    search: string;
    token: string;
    json: unknown;
  }> = [];
  const server = http.createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on('data', (chunk: Buffer) => chunks.push(chunk));
    req.on('end', () => {
      const rawBody = Buffer.concat(chunks).toString('utf8');
      let parsedBody: unknown = null;
      if (rawBody) {
        try {
          parsedBody = JSON.parse(rawBody);
        } catch {
          parsedBody = rawBody;
        }
      }
      const parsedUrl = new URL(req.url ?? '/', 'http://127.0.0.1');
      const tokenHeader = Object.entries(req.headers).find(([key]) =>
        key.toLowerCase().endsWith('-token')
      )?.[1];
      calls.push({
        method: req.method ?? '',
        path: parsedUrl.pathname,
        search: parsedUrl.search,
        token: Array.isArray(tokenHeader) ? tokenHeader[0] : (tokenHeader ?? ''),
        json: parsedBody,
      });
      const sendJson = (status: number, body: unknown, headers: Record<string, string> = {}) => {
        res.writeHead(status, { 'Content-Type': 'application/json', ...headers });
        res.end(JSON.stringify(body));
      };
      const path = parsedUrl.pathname;

      if (path === '/api/desktop/save-file') {
        const payload = parsedBody as { filename?: string };
        sendJson(200, {
          saved: true,
          canceled: false,
          path: `/tmp/${payload.filename ?? 'download.bin'}`,
        });
        return;
      }
      if (path.startsWith('/api/sites/s-err/recon/')) {
        sendJson(422, {
          error_code: 'invalid_host',
          error_message: 'host is invalid',
        });
        return;
      }
      if (path === '/api/sites/s1/portscan' && req.method === 'POST') {
        sendJson(200, scanResponse);
        return;
      }
      if (path === '/api/sites/s1/portscan/history/export') {
        res.writeHead(200, {
          'Content-Type': 'application/json',
          'Content-Disposition': 'attachment; filename="portscan-history-s1.json"',
          'X-Export-Count': '3',
        });
        res.end('{"entries":[]}');
        return;
      }
      if (path === '/api/sites/s1/portscan/history/hist%201/export') {
        res.writeHead(200, {
          'Content-Type': 'text/csv',
          'Content-Disposition': 'attachment; filename="entry-report.csv"',
          'X-Export-Count': '1',
        });
        res.end('port,service\n80,http\n');
        return;
      }
      if (path === '/api/sites/s1/portscan/history/hist%201') {
        sendJson(200, { entry: historyEntry });
        return;
      }
      if (path === '/api/sites/s1/portscan/history') {
        sendJson(200, { entries: [historyEntry] });
        return;
      }
      if (path === '/api/sites/s1/portscan/cidr' && req.method === 'POST') {
        sendJson(200, { task: { ...cidrTask, status: 'queued', results: [] } });
        return;
      }
      if (path === '/api/sites/s1/portscan/cidr' && req.method === 'GET') {
        sendJson(200, { tasks: [cidrTask] });
        return;
      }
      if (path === '/api/sites/s1/portscan/cidr/task%2F1/cancel') {
        sendJson(200, { task: { ...cidrTask, status: 'cancelled' } });
        return;
      }
      if (path === '/api/sites/s1/portscan/cidr/task%2F1') {
        sendJson(200, { task: cidrTask });
        return;
      }
      if (path === '/api/sites/s1/recon/dns-bulk') {
        sendJson(200, dnsBulkResult);
        return;
      }
      if (path === '/api/sites/s1/recon/dns-query') {
        sendJson(200, dnsQueryResult);
        return;
      }
      if (path === '/api/sites/s1/recon/udp-probe') {
        sendJson(200, udpResult);
        return;
      }
      if (path === '/api/sites/s1/recon/tcp-probe') {
        sendJson(200, tcpResult, {
          'X-NoOne-OPSEC': 'no-opsec',
          'X-NoOne-OPSEC-Operation': 'net.tcp_probe',
        });
        return;
      }
      if (path === '/api/sites/s1/recon/icmp-probe') {
        sendJson(200, icmpResult, {
          'X-NoOne-OPSEC': 'no-opsec',
          'X-NoOne-OPSEC-Operation': 'net.icmp_probe',
        });
        return;
      }
      if (path === '/api/sites/s1/recon/smb-probe') {
        sendJson(200, smbResult);
        return;
      }
      if (path === '/api/sites/s1/recon/netbios-probe') {
        sendJson(200, netbiosResult);
        return;
      }
      if (path === '/api/sites/s1/recon/oxid-probe') {
        sendJson(200, oxidResult, {
          'X-NoOne-OPSEC': 'no-opsec',
          'X-NoOne-OPSEC-Operation': 'net.oxid_probe',
        });
        return;
      }
      if (path === '/api/sites/s1/recon/ms17-probe') {
        sendJson(200, ms17Result);
        return;
      }
      sendJson(404, { error_code: 'not_found', error_message: 'not found' });
    });
  });

  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', () => resolve()));
  const { port } = server.address() as AddressInfo;
  const apiBaseURL = `http://127.0.0.1:${port}`;

  const prevWindow = (globalThis as { window?: unknown }).window;
  const prevDocument = (globalThis as { document?: unknown }).document;
  const fakeWindow = Object.assign(new EventTarget(), {
    location: { hostname: '127.0.0.1', hash: '', pathname: '/', search: '' },
    history: { replaceState: () => {} },
    __NOONE__: { apiBaseURL, token: 'tok-net' },
  });
  Object.defineProperty(globalThis, 'window', {
    value: fakeWindow,
    configurable: true,
    writable: true,
  });
  Object.defineProperty(globalThis, 'document', {
    value: { querySelector: () => null },
    configurable: true,
    writable: true,
  });
  const opsecEvents: unknown[] = [];
  fakeWindow.addEventListener(OPSEC_WARNING_EVENT, (event) => {
    opsecEvents.push((event as CustomEvent).detail);
  });

  t.after(async () => {
    if (prevWindow === undefined) delete (globalThis as { window?: unknown }).window;
    else
      Object.defineProperty(globalThis, 'window', {
        value: prevWindow,
        configurable: true,
        writable: true,
      });
    if (prevDocument === undefined) delete (globalThis as { document?: unknown }).document;
    else
      Object.defineProperty(globalThis, 'document', {
        value: prevDocument,
        configurable: true,
        writable: true,
      });
    await new Promise<void>((resolve) => server.close(() => resolve()));
  });

  const enhancedRequest: import('./types.ts').PortScanRequest = {
    ip: '127.0.0.1',
    ports: [80, 1900],
    include_common_risk_ports: false,
    timeout_ms: 500,
    concurrency: 8,
    grab_banners: true,
    fingerprint: true,
    banner_timeout_ms: 200,
    banner_max_bytes: 1024,
    udp_probe_ports: [1900],
    udp_payload_text: 'ping',
    udp_timeout_ms: 300,
    udp_max_bytes: 512,
    enhanced_budget_ms: 3000,
  };
  const scanResult = await api.scanSitePorts('s1', enhancedRequest);
  assert.deepEqual(scanResult, scanResponse);
  const scanCall = calls.at(-1);
  assert.equal(scanCall?.method, 'POST');
  assert.equal(scanCall?.path, '/api/sites/s1/portscan');
  assert.equal(scanCall?.token, 'tok-net');
  assert.deepEqual(scanCall?.json, enhancedRequest);

  const filtered = await api.listSitePortScanHistoryFiltered('s1', {
    limit: 25,
    offset: 5,
    query: ' web ',
    status: 'error',
    mode: 'enhanced',
    task_id: ' task/1 ',
    from: '2026-12-01',
    to: '2026-12-21T00:00:00Z',
  });
  assert.deepEqual(filtered, { entries: [historyEntry] });
  const listCall = calls.at(-1);
  assert.equal(listCall?.method, 'GET');
  assert.equal(listCall?.path, '/api/sites/s1/portscan/history');
  const listParams = new URLSearchParams(listCall?.search);
  assert.equal(listParams.get('limit'), '25');
  assert.equal(listParams.get('offset'), '5');
  assert.equal(listParams.get('q'), 'web');
  assert.equal(listParams.get('status'), 'error');
  assert.equal(listParams.get('mode'), 'enhanced');
  assert.equal(listParams.get('task_id'), 'task/1');
  assert.equal(listParams.get('from'), '2026-12-01');
  assert.equal(listParams.get('to'), '2026-12-21T00:00:00Z');

  const entryDetail = await api.getSitePortScanHistoryEntry('s1', 'hist 1');
  assert.deepEqual(entryDetail, { entry: historyEntry });
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/portscan/history/hist%201');

  const cidrRequest: import('./types.ts').PortScanCIDRRequest = {
    cidr: '127.0.0.0/30',
    ports: [80, 1900],
    timeout_ms: 500,
    concurrency: 8,
    grab_banners: true,
    fingerprint: true,
    udp_probe_ports: [1900],
    udp_payload_hex: '70696e67',
  };
  const started = await api.startSitePortScanCIDR('s1', cidrRequest);
  assert.equal(started.task.id, 'task/1');
  assert.equal(started.task.status, 'queued');
  assert.equal(calls.at(-1)?.method, 'POST');
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/portscan/cidr');
  assert.deepEqual(calls.at(-1)?.json, cidrRequest);

  const taskList = await api.listSitePortScanCIDRTasks('s1', 5);
  assert.deepEqual(taskList, { tasks: [cidrTask] });
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/portscan/cidr');
  assert.equal(calls.at(-1)?.search, '?limit=5');

  const taskDetail = await api.getSitePortScanCIDRTask('s1', 'task/1');
  assert.deepEqual(taskDetail, { task: cidrTask });
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/portscan/cidr/task%2F1');

  const cancelled = await api.cancelSitePortScanCIDRTask('s1', 'task/1');
  assert.equal(cancelled.task.status, 'cancelled');
  assert.equal(calls.at(-1)?.method, 'POST');
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/portscan/cidr/task%2F1/cancel');

  const historyExport = await api.exportSitePortScanHistory(
    's1',
    { query: 'web', status: 'error', mode: 'cidr', task_id: 'task/1' },
    'json'
  );
  assert.deepEqual(historyExport, {
    filename: 'portscan-history-s1.json',
    count: 3,
    format: 'json',
    status: 'saved',
    path: '/tmp/portscan-history-s1.json',
  });
  const exportCall = calls.find((call) => call.path === '/api/sites/s1/portscan/history/export');
  assert.ok(exportCall);
  const exportParams = new URLSearchParams(exportCall.search);
  assert.equal(exportParams.get('format'), 'json');
  assert.equal(exportParams.get('q'), 'web');
  assert.equal(exportParams.get('status'), 'error');
  assert.equal(exportParams.get('mode'), 'cidr');
  assert.equal(exportParams.get('task_id'), 'task/1');
  const historySaveCall = calls.find((call) => call.path === '/api/desktop/save-file');
  assert.deepEqual(
    {
      filename: (historySaveCall?.json as { filename?: string } | undefined)?.filename,
      encoding: (historySaveCall?.json as { encoding?: string } | undefined)?.encoding,
      content: Buffer.from(
        (historySaveCall?.json as { content?: string } | undefined)?.content ?? '',
        'base64'
      ).toString('utf8'),
    },
    {
      filename: 'portscan-history-s1.json',
      encoding: 'base64',
      content: '{"entries":[]}',
    }
  );

  const beforeEntryExportCalls = calls.length;
  const entryExport = await api.exportSitePortScanHistoryEntry('s1', 'hist 1', 'csv');
  assert.deepEqual(entryExport, {
    filename: 'entry-report.csv',
    count: 1,
    format: 'csv',
    status: 'saved',
    path: '/tmp/entry-report.csv',
  });
  const entryExportCall = calls
    .slice(beforeEntryExportCalls)
    .find((call) => call.path === '/api/sites/s1/portscan/history/hist%201/export');
  assert.ok(entryExportCall);
  assert.equal(new URLSearchParams(entryExportCall.search).get('format'), 'csv');
  const entrySaveCall = calls
    .slice(beforeEntryExportCalls)
    .find((call) => call.path === '/api/desktop/save-file');
  assert.equal(
    Buffer.from(
      (entrySaveCall?.json as { content?: string } | undefined)?.content ?? '',
      'base64'
    ).toString('utf8'),
    'port,service\n80,http\n'
  );

  const dnsBulkReq: import('./types.ts').ReconDNSBulkRequest = {
    names: ['alpha.recon.test', 'missing.recon.test'],
    record_type: 'A',
    resolver_mode: 'dns',
    server: '127.0.0.1',
    server_port: 53,
    timeout_ms: 1500,
    concurrency: 4,
  };
  assert.deepEqual(await api.reconDNSBulk('s1', dnsBulkReq), dnsBulkResult);
  assert.equal(calls.at(-1)?.method, 'POST');
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/recon/dns-bulk');
  assert.deepEqual(calls.at(-1)?.json, dnsBulkReq);

  const dnsQueryReq: import('./types.ts').ReconDNSQueryRequest = {
    name: 'alpha.recon.test',
    record_type: 'A',
    resolver_mode: 'system',
    timeout_ms: 1500,
  };
  assert.deepEqual(await api.reconDNSQuery('s1', dnsQueryReq), dnsQueryResult);
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/recon/dns-query');
  assert.deepEqual(calls.at(-1)?.json, dnsQueryReq);

  const udpReq: import('./types.ts').ReconUDPProbeRequest = {
    host: '127.0.0.1',
    port: 53,
    payload_text: 'hello',
    expect_response: true,
    timeout_ms: 500,
    max_bytes: 1024,
  };
  assert.deepEqual(await api.reconUDPProbe('s1', udpReq), udpResult);
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/recon/udp-probe');
  assert.deepEqual(calls.at(-1)?.json, udpReq);

  const hostPortReq: import('./types.ts').ReconHostPortRequest = {
    host: '127.0.0.1',
    port: 445,
    timeout_ms: 1000,
  };
  assert.deepEqual(await api.reconSMBProbe('s1', hostPortReq), smbResult);
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/recon/smb-probe');
  assert.deepEqual(calls.at(-1)?.json, hostPortReq);

  const netbiosReq: import('./types.ts').ReconHostPortRequest = {
    host: '127.0.0.1',
    port: 137,
    timeout_ms: 1000,
  };
  assert.deepEqual(await api.reconNetBIOSProbe('s1', netbiosReq), netbiosResult);
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/recon/netbios-probe');
  assert.deepEqual(calls.at(-1)?.json, netbiosReq);

  assert.equal(opsecEvents.length, 0);
  const oxidReq: import('./types.ts').ReconHostPortRequest = {
    host: '127.0.0.1',
    port: 135,
    timeout_ms: 1000,
  };
  assert.deepEqual(await api.reconOXIDProbe('s1', oxidReq), oxidResult);
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/recon/oxid-probe');
  assert.deepEqual(calls.at(-1)?.json, oxidReq);
  assert.deepEqual(opsecEvents, [{ operation: 'net.oxid_probe' }]);

  const ms17Req: import('./types.ts').ReconHostPortRequest = {
    host: '127.0.0.1',
    port: 445,
    timeout_ms: 1000,
  };
  assert.deepEqual(await api.reconMS17Probe('s1', ms17Req), ms17Result);
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/recon/ms17-probe');
  assert.deepEqual(calls.at(-1)?.json, ms17Req);
  assert.equal(opsecEvents.length, 1);

  const tcpReq: import('./types.ts').ReconTCPProbeRequest = {
    host: '127.0.0.1',
    port: 8080,
    payload_text: 'hello',
    read_response: true,
    timeout_ms: 1000,
    max_bytes: 1024,
  };
  assert.deepEqual(await api.reconTCPProbe('s1', tcpReq), tcpResult);
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/recon/tcp-probe');
  assert.deepEqual(calls.at(-1)?.json, tcpReq);
  assert.deepEqual(opsecEvents, [{ operation: 'net.oxid_probe' }, { operation: 'net.tcp_probe' }]);

  const icmpReq: import('./types.ts').ReconICMPProbeRequest = {
    host: '127.0.0.1',
    timeout_ms: 1000,
  };
  assert.deepEqual(await api.reconICMPProbe('s1', icmpReq), icmpResult);
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/recon/icmp-probe');
  assert.deepEqual(calls.at(-1)?.json, icmpReq);
  assert.deepEqual(opsecEvents, [
    { operation: 'net.oxid_probe' },
    { operation: 'net.tcp_probe' },
    { operation: 'net.icmp_probe' },
  ]);

  await assert.rejects(
    () => api.reconMS17Probe('s-err', ms17Req),
    (err: unknown) => {
      assert.ok(err instanceof ApiError);
      assert.equal(err.code, 'invalid_host');
      assert.equal(err.message, 'host is invalid');
      assert.equal(err.status, 422);
      return true;
    }
  );

  assert.ok(calls.every((call) => call.token === 'tok-net'));
  assert.ok(calls.every((call) => call.path.startsWith('/api/')));
});

test('syncLegacyJavaScriptedPlugins skips loading javaRecipes when storage is empty and lazily imports it when populated', async (t) => {
  const importPayloads: unknown[] = [];
  const server = http.createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on('data', (chunk: Buffer) => chunks.push(chunk));
    req.on('end', () => {
      const bodyStr = Buffer.concat(chunks).toString('utf8');
      if (req.url === '/api/java-script-plugins/import' && req.method === 'POST') {
        const parsed = JSON.parse(bodyStr) as {
          plugins: Array<Record<string, unknown>>;
          overwrite: boolean;
        };
        importPayloads.push(parsed);
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(
          JSON.stringify({
            imported: parsed.plugins.length,
            skipped: 0,
            plugins: parsed.plugins.map((item) => ({
              ...item,
              args_schema: [{ key: 'target', type: 'string', label: 'Target' }],
            })),
          })
        );
        return;
      }
      res.writeHead(404, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ error_code: 'not_found', error_message: 'not found' }));
    });
  });

  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', () => resolve()));
  const { port } = server.address() as AddressInfo;
  const apiBaseURL = `http://127.0.0.1:${port}`;

  const prevWindow = (globalThis as { window?: unknown }).window;
  const prevLocalStorage = (globalThis as { localStorage?: unknown }).localStorage;
  const localStorage = createMemoryStorage();

  Object.defineProperty(globalThis, 'window', {
    value: {
      location: { hostname: '127.0.0.1', hash: '', pathname: '/', search: '' },
      history: { replaceState: () => {} },
      __NOONE__: { apiBaseURL, token: 'tok-java-legacy' },
    },
    configurable: true,
    writable: true,
  });
  Object.defineProperty(globalThis, 'localStorage', {
    value: localStorage,
    configurable: true,
    writable: true,
  });

  t.after(async () => {
    if (prevWindow === undefined) delete (globalThis as { window?: unknown }).window;
    else
      Object.defineProperty(globalThis, 'window', {
        value: prevWindow,
        configurable: true,
        writable: true,
      });
    if (prevLocalStorage === undefined)
      delete (globalThis as { localStorage?: unknown }).localStorage;
    else
      Object.defineProperty(globalThis, 'localStorage', {
        value: prevLocalStorage,
        configurable: true,
        writable: true,
      });
    await new Promise<void>((resolve) => server.close(() => resolve()));
  });

  // 1. Empty storage returns null immediately without loading javaRecipes.ts or calling the API.
  assert.equal(isJavaRecipesModuleLoadedForTest(), false);
  const emptyResult = await api.syncLegacyJavaScriptedPlugins();
  assert.equal(emptyResult, null);
  assert.equal(isJavaRecipesModuleLoadedForTest(), false);
  assert.equal(importPayloads.length, 0);

  // 2. Populated legacy storage dynamically loads javaRecipes.ts, imports plugins, and clears storage.
  localStorage.setItem(
    'noone:java_scripted_plugins:v1',
    JSON.stringify([
      {
        id: 'legacy-primary',
        name: 'Primary Plugin',
        description: 'From primary key',
        source: 'return "ok";',
        args_schema: [],
        created_at: '2026-01-01T00:00:00Z',
      },
    ])
  );
  localStorage.setItem(
    'noone:scripted_plugins:v1',
    JSON.stringify([
      {
        id: 'legacy-typo',
        name: 'Typo Plugin',
        description: 'From typo key',
        source: 'return "typo";',
        args_schema: [],
        created_at: '2026-01-01T00:00:00Z',
      },
    ])
  );

  const imported = await api.syncLegacyJavaScriptedPlugins();
  assert.equal(isJavaRecipesModuleLoadedForTest(), true);
  assert.ok(imported);
  assert.equal(imported.imported, 2);
  assert.equal(importPayloads.length, 1);
  assert.equal(localStorage.getItem('noone:java_scripted_plugins:v1'), null);
  assert.equal(localStorage.getItem('noone:scripted_plugins:v1'), null);
});

test('phase 3 API client calls BOF, FFM bridge, PTY, Linux Audit, and Reverse Tunnels over HTTP', async (t) => {
  const calls: Array<{ method: string; path: string; json: unknown }> = [];
  const server = http.createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on('data', (chunk: Buffer) => chunks.push(chunk));
    req.on('end', () => {
      const bodyStr = Buffer.concat(chunks).toString('utf8');
      let json: unknown = null;
      if (bodyStr) {
        try {
          json = JSON.parse(bodyStr);
        } catch {
          json = bodyStr;
        }
      }
      const path = req.url || '';
      calls.push({ method: req.method || 'GET', path, json });
      res.writeHead(200, { 'Content-Type': 'application/json' });
      if (path === '/api/sites/s1/java-exec/native/bof') {
        res.end(
          JSON.stringify({
            status: 'ok',
            panel: 'native',
            action: 'bof',
            data: { exit_code: 0, output: 'ok', load_method: 'memfd', noexec_bypassed: true },
          })
        );
        return;
      }
      if (path === '/api/sites/s1/java-exec/jna/runtime') {
        res.end(
          JSON.stringify({
            status: 'ok',
            panel: 'jna',
            action: 'bridge_invoke',
            data: { ok: '1', supported: '1' },
          })
        );
        return;
      }
      if (path === '/api/sites/s1/linux-audit') {
        res.end(
          JSON.stringify({
            plugin_id: 'linux.priv_audit',
            plugin_ver: '1.0.0',
            action: 'all',
            duration_ms: 12,
            summary: {
              overall_risk: 'high',
              risk_score: 70,
              finding_count: 1,
              critical_count: 0,
              high_count: 1,
              medium_count: 0,
              low_count: 0,
              info_count: 0,
              is_container: true,
              k8s_detected: false,
            },
            findings: [],
          })
        );
        return;
      }
      if (path.startsWith('/api/sites/s1/linux-audit/history')) {
        res.end(JSON.stringify({ entries: [] }));
        return;
      }
      if (path === '/api/reverse-tunnels' && req.method === 'GET') {
        res.end(
          JSON.stringify({
            reverse_tunnels: [
              {
                id: 'rt-1',
                site_id: 's1',
                name: 'cb',
                remote_bind_host: '0.0.0.0',
                remote_bind_port: 8443,
                bound_port: 8443,
                local_target_host: '127.0.0.1',
                local_target_port: 9000,
                running: false,
                active_conns: 0,
                total_conns: 0,
                bytes_in: 0,
                bytes_out: 0,
                last_error: '',
              },
            ],
          })
        );
        return;
      }
      if (path === '/api/reverse-tunnels' && req.method === 'POST') {
        res.end(
          JSON.stringify({
            reverse_tunnel: {
              id: 'rt-1',
              site_id: 's1',
              name: 'cb',
              remote_bind_host: '0.0.0.0',
              remote_bind_port: 8443,
              bound_port: 8443,
              local_target_host: '127.0.0.1',
              local_target_port: 9000,
              running: true,
              active_conns: 0,
              total_conns: 0,
              bytes_in: 0,
              bytes_out: 0,
              last_error: '',
            },
          })
        );
        return;
      }
      res.end(JSON.stringify({ ok: true }));
    });
  });

  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', () => resolve()));
  const { port } = server.address() as AddressInfo;
  const apiBaseURL = `http://127.0.0.1:${port}`;

  const prevWindow = (globalThis as { window?: unknown }).window;
  const prevDocument = (globalThis as { document?: unknown }).document;
  Object.defineProperty(globalThis, 'window', {
    value: {
      location: { hostname: '127.0.0.1', hash: '', pathname: '/', search: '' },
      history: { replaceState: () => {} },
      __NOONE__: { apiBaseURL, token: 'tok-p3' },
    },
    configurable: true,
    writable: true,
  });
  Object.defineProperty(globalThis, 'document', {
    value: { querySelector: () => null },
    configurable: true,
    writable: true,
  });

  t.after(async () => {
    if (prevWindow === undefined) delete (globalThis as { window?: unknown }).window;
    else
      Object.defineProperty(globalThis, 'window', {
        value: prevWindow,
        configurable: true,
        writable: true,
      });
    if (prevDocument === undefined) delete (globalThis as { document?: unknown }).document;
    else
      Object.defineProperty(globalThis, 'document', {
        value: prevDocument,
        configurable: true,
        writable: true,
      });
    await new Promise<void>((resolve) => server.close(() => resolve()));
  });

  const bofRes = await api.javaExecNativeBOF('s1', {
    bof_bytes_b64: 'AAAA',
    bof_entry: 'go',
    args: [{ type: 'z', value: 'arg1' }],
    memory_load_mode: 'memfd',
  });
  assert.equal(bofRes.data?.load_method, 'memfd');
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/java-exec/native/bof');

  await api.javaExecFFMProbe('s1');
  assert.deepEqual(calls.at(-1)?.json, {
    action: 'bridge_invoke',
    tool_id: 'ffm',
    tool_action: 'probe',
  });

  const ptyUrl = api.terminalPtyWebSocketURL('s1', {
    cols: 120,
    rows: 40,
    shell: 'bash',
    allow_pipe_fallback: true,
  });
  assert.match(ptyUrl, /^ws:\/\/127\.0\.0\.1:\d+\/api\/sites\/s1\/terminal\/pty\?/);
  assert.doesNotMatch(ptyUrl, /backend=/);

  await api.resizeTerminalPty('s1', 'pty-1', { cols: 120, rows: 40 });
  assert.equal(calls.at(-1)?.path, '/api/sites/s1/terminal/pty/pty-1/resize');
  await api.closeTerminalPty('s1', 'pty-1');
  assert.equal(calls.at(-1)?.method, 'DELETE');

  const audit = await api.runLinuxAudit('s1', { action: 'all', probe_k8s_api: true });
  assert.equal(audit.summary.overall_risk, 'high');
  await api.listLinuxAuditHistory('s1', 10);

  const list = await api.listReverseTunnels();
  assert.equal(list.length, 1);
  const created = await api.createReverseTunnel({
    name: 'cb',
    site_id: 's1',
    remote_bind_host: '0.0.0.0',
    remote_bind_port: 8443,
    local_target_host: '127.0.0.1',
    local_target_port: 9000,
    enabled: true,
  });
  assert.equal(created.running, true);
  await api.startReverseTunnel('rt-1');
  await api.stopReverseTunnel('rt-1');
  await api.deleteReverseTunnel('rt-1');
});

test('setUnauthorizedHandler triggers on 401 unauthorized except /api/dev/session', async (t) => {
  const server = http.createServer((req, res) => {
    res.statusCode = 401;
    res.setHeader('Content-Type', 'application/json');
    res.end(
      JSON.stringify({
        error: {
          code: 'unauthorized',
          message: `expired on ${req.url || ''}`,
        },
      })
    );
  });

  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', () => resolve()));
  const { port } = server.address() as AddressInfo;
  const apiBaseURL = `http://127.0.0.1:${port}`;
  const prevWindow = (globalThis as { window?: unknown }).window;
  Object.defineProperty(globalThis, 'window', {
    value: {
      location: { hostname: '127.0.0.1', hash: '', pathname: '/', search: '' },
      history: { replaceState: () => {} },
      __NOONE__: { apiBaseURL, token: 'tok-stale' },
    },
    configurable: true,
    writable: true,
  });

  const captured: ApiError[] = [];
  setUnauthorizedHandler((err) => {
    captured.push(err);
  });

  t.after(async () => {
    setUnauthorizedHandler(null);
    if (prevWindow === undefined) delete (globalThis as { window?: unknown }).window;
    else
      Object.defineProperty(globalThis, 'window', {
        value: prevWindow,
        configurable: true,
        writable: true,
      });
    await new Promise<void>((resolve) => server.close(() => resolve()));
  });

  await assert.rejects(() => api.createDevBrowserSession(), ApiError);
  assert.equal(captured.length, 0);

  await assert.rejects(() => api.listSites(), ApiError);
  assert.equal(captured.length, 1);
  assert.equal(captured[0].code, 'unauthorized');
  assert.equal(captured[0].status, 401);
});

test('readClipboardText and copyText use /api/desktop/clipboard in desktop runtime and fall back only when unavailable', async (t) => {
  let serverMode: 'ok' | 'unavailable' | 'io_error' = 'ok';
  let readHits = 0;
  let writeHits = 0;
  let lastToken = '';
  let storedDesktopClipboard = 'noone://site/v1/desktop-paste';
  const server = http.createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on('data', (chunk: Buffer) => chunks.push(chunk));
    req.on('end', () => {
      if (req.url === '/api/desktop/clipboard' && req.method === 'GET') {
        readHits += 1;
        lastToken = String(req.headers['x-noone-token'] || '');
        res.setHeader('Content-Type', 'application/json');
        if (serverMode === 'ok') {
          res.statusCode = 200;
          res.end(JSON.stringify({ text: storedDesktopClipboard }));
          return;
        }
        if (serverMode === 'unavailable') {
          res.statusCode = 501;
          res.end(
            JSON.stringify({
              error_code: 'desktop_unavailable',
              error_message: 'native clipboard is only available in desktop mode',
            })
          );
          return;
        }
        res.statusCode = 500;
        res.end(JSON.stringify({ error_code: 'io_error', error_message: 'pasteboard busy' }));
        return;
      }
      if (req.url === '/api/desktop/clipboard' && req.method === 'POST') {
        writeHits += 1;
        lastToken = String(req.headers['x-noone-token'] || '');
        res.setHeader('Content-Type', 'application/json');
        if (serverMode === 'ok') {
          const parsed = JSON.parse(Buffer.concat(chunks).toString('utf8')) as { text?: string };
          storedDesktopClipboard = parsed.text ?? '';
          res.statusCode = 200;
          res.end(JSON.stringify({ ok: true }));
          return;
        }
        if (serverMode === 'unavailable') {
          res.statusCode = 501;
          res.end(
            JSON.stringify({
              error_code: 'desktop_unavailable',
              error_message: 'native clipboard is only available in desktop mode',
            })
          );
          return;
        }
        res.statusCode = 500;
        res.end(JSON.stringify({ error_code: 'io_error', error_message: 'pasteboard locked' }));
        return;
      }
      res.statusCode = 404;
      res.setHeader('Content-Type', 'application/json');
      res.end(JSON.stringify({ error_code: 'not_found', error_message: 'not found' }));
    });
  });

  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', () => resolve()));
  const { port } = server.address() as AddressInfo;
  const apiBaseURL = `http://127.0.0.1:${port}`;

  const prevWindow = (globalThis as { window?: unknown }).window;
  const prevNavigator = (globalThis as { navigator?: unknown }).navigator;
  let browserReadHits = 0;
  let browserWriteHits = 0;
  let browserClipboard = 'noone://site/v1/browser-paste';

  const fakeWindow: {
    location: { hostname: string; hash: string; pathname: string; search: string };
    history: { replaceState: () => void };
    __NOONE__?: { apiBaseURL: string; token: string };
  } = {
    location: { hostname: '127.0.0.1', hash: '', pathname: '/', search: '' },
    history: { replaceState: () => {} },
    __NOONE__: { apiBaseURL, token: 'tok-clip' },
  };

  Object.defineProperty(globalThis, 'window', {
    value: fakeWindow,
    configurable: true,
    writable: true,
  });
  Object.defineProperty(globalThis, 'navigator', {
    value: {
      clipboard: {
        readText: async () => {
          browserReadHits += 1;
          return browserClipboard;
        },
        writeText: async (text: string) => {
          browserWriteHits += 1;
          browserClipboard = text;
        },
      },
    },
    configurable: true,
    writable: true,
  });

  t.after(async () => {
    if (prevWindow === undefined) delete (globalThis as { window?: unknown }).window;
    else
      Object.defineProperty(globalThis, 'window', {
        value: prevWindow,
        configurable: true,
        writable: true,
      });
    if (prevNavigator === undefined) delete (globalThis as { navigator?: unknown }).navigator;
    else
      Object.defineProperty(globalThis, 'navigator', {
        value: prevNavigator,
        configurable: true,
        writable: true,
      });
    await new Promise<void>((resolve) => server.close(() => resolve()));
  });

  assert.equal(await readClipboardText(), 'noone://site/v1/desktop-paste');
  assert.equal(await copyText('noone://site/v1/written-from-desktop'), true);
  assert.equal(await readClipboardText(), 'noone://site/v1/written-from-desktop');
  assert.equal(readHits, 2);
  assert.equal(writeHits, 1);
  assert.equal(lastToken, 'tok-clip');
  assert.equal(browserReadHits, 0);
  assert.equal(browserWriteHits, 0);

  serverMode = 'io_error';
  assert.equal(await readClipboardText(), null);
  assert.equal(await copyText('fail'), false);
  assert.equal(readHits, 3);
  assert.equal(writeHits, 2);
  assert.equal(browserReadHits, 0);
  assert.equal(browserWriteHits, 0);

  serverMode = 'unavailable';
  assert.equal(await readClipboardText(), 'noone://site/v1/browser-paste');
  assert.equal(await copyText('fallback-browser-write'), true);
  assert.equal(browserClipboard, 'fallback-browser-write');
  assert.equal(readHits, 4);
  assert.equal(writeHits, 3);
  assert.equal(browserReadHits, 1);
  assert.equal(browserWriteHits, 1);

  delete fakeWindow.__NOONE__;
  assert.equal(await readClipboardText(), 'fallback-browser-write');
  assert.equal(await copyText('direct-browser-write'), true);
  assert.equal(browserClipboard, 'direct-browser-write');
  assert.equal(readHits, 4);
  assert.equal(writeHits, 3);
  assert.equal(browserReadHits, 2);
  assert.equal(browserWriteHits, 2);
});

test('desktop notifications bridge and site window close-guard API sync workspace state cleanly', async (t) => {
  let nativeNotifications = false;
  let notifyMode: 'delivered' | 'denied' | 'unavailable' = 'delivered';
  const receivedNotifications: Array<{
    id?: string;
    title: string;
    body: string;
    site_id?: string;
  }> = [];
  const receivedCloseGuards: Array<{
    siteId: string;
    dirty: boolean;
    title?: string;
    detail?: string;
    keep_label?: string;
    discard_label?: string;
  }> = [];

  const server = http.createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on('data', (chunk: Buffer) => chunks.push(chunk));
    req.on('end', () => {
      const rawBody = Buffer.concat(chunks).toString('utf8');
      res.setHeader('Content-Type', 'application/json');
      if (req.url === '/api/workspace' && req.method === 'GET') {
        res.statusCode = 200;
        res.end(
          JSON.stringify({
            workspace_dir: '/tmp/ws',
            db_path: '/tmp/ws/noone.db',
            downloads_dir: '/tmp/ws/downloads',
            user_version: 1,
            mcp_status: { running: false, address: '', url: '' },
            desktop_mode: true,
            native_notifications: nativeNotifications,
          })
        );
        return;
      }
      if (req.url === '/api/desktop/notifications' && req.method === 'POST') {
        if (notifyMode === 'unavailable') {
          res.statusCode = 501;
          res.end(
            JSON.stringify({
              error_code: 'desktop_unavailable',
              error_message: 'native notifications are only available in desktop mode',
            })
          );
          return;
        }
        const body = JSON.parse(rawBody) as {
          id?: string;
          title: string;
          body: string;
          site_id?: string;
        };
        receivedNotifications.push(body);
        res.statusCode = 200;
        res.end(
          JSON.stringify({
            delivered: notifyMode === 'delivered',
            status: notifyMode,
          })
        );
        return;
      }
      const closeGuardMatch = req.url?.match(/^\/api\/windows\/site\/([^/]+)\/close-guard$/);
      if (closeGuardMatch && req.method === 'PUT') {
        const body = JSON.parse(rawBody) as {
          dirty: boolean;
          title?: string;
          detail?: string;
          keep_label?: string;
          discard_label?: string;
        };
        receivedCloseGuards.push({
          siteId: decodeURIComponent(closeGuardMatch[1]),
          ...body,
        });
        res.statusCode = 200;
        res.end(JSON.stringify({ ok: true, mode: 'desktop', dirty: body.dirty }));
        return;
      }
      res.statusCode = 404;
      res.end(JSON.stringify({ error_code: 'not_found', error_message: 'not found' }));
    });
  });

  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', () => resolve()));
  const { port } = server.address() as AddressInfo;
  const apiBaseURL = `http://127.0.0.1:${port}`;
  const prevWindow = (globalThis as { window?: unknown }).window;

  const fakeWindow: {
    location: { hostname: string; hash: string; pathname: string; search: string };
    history: { replaceState: () => void };
    __NOONE__?: { apiBaseURL: string; token: string };
  } = {
    location: { hostname: '127.0.0.1', hash: '', pathname: '/sites/site_1', search: '' },
    history: { replaceState: () => {} },
    __NOONE__: { apiBaseURL, token: 'tok-desktop' },
  };
  Object.defineProperty(globalThis, 'window', {
    value: fakeWindow,
    configurable: true,
    writable: true,
  });

  let stateChanges = 0;
  const unsubscribe = subscribeDesktopNotificationState(() => {
    stateChanges += 1;
  });

  t.after(async () => {
    unsubscribe();
    resetDesktopNotificationStateForTest();
    if (prevWindow === undefined) delete (globalThis as { window?: unknown }).window;
    else
      Object.defineProperty(globalThis, 'window', {
        value: prevWindow,
        configurable: true,
        writable: true,
      });
    await new Promise<void>((resolve) => server.close(() => resolve()));
  });

  resetDesktopNotificationStateForTest();
  await api.getWorkspace();
  assert.equal(getDesktopNotificationPermissionState(), 'unsupported');
  assert.equal(
    await sendDesktopSystemNotification({ id: 'n0', title: 'Ignored', body: 'unpackaged' }),
    'handled'
  );
  assert.equal(receivedNotifications.length, 0);

  nativeNotifications = true;
  await api.getWorkspace();
  assert.equal(getDesktopNotificationPermissionState(), 'granted');

  assert.equal(
    await sendDesktopSystemNotification({
      id: 'n1',
      title: 'Transfer done',
      body: 'archive.tar.gz',
      siteId: 'site_1',
    }),
    'handled'
  );
  assert.deepEqual(receivedNotifications[0], {
    id: 'n1',
    title: 'Transfer done',
    body: 'archive.tar.gz',
    site_id: 'site_1',
  });

  notifyMode = 'denied';
  assert.equal(
    await sendDesktopSystemNotification({ id: 'n2', title: 'Blocked', body: 'os denied' }),
    'handled'
  );
  assert.equal(getDesktopNotificationPermissionState(), 'denied');
  assert.ok(stateChanges >= 2);

  notifyMode = 'unavailable';
  assert.equal(
    await sendDesktopSystemNotification({ id: 'n3', title: 'Fallback', body: 'headless' }),
    'fallback'
  );

  const setRes = await api.setSiteWindowCloseGuard('site_1', {
    dirty: true,
    title: 'Discard?',
    detail: '/tmp/a.txt',
    keep_label: 'Keep',
    discard_label: 'Discard',
  });
  assert.deepEqual(setRes, { ok: true, mode: 'desktop', dirty: true });
  const clearRes = await api.setSiteWindowCloseGuard('site_1', { dirty: false });
  assert.deepEqual(clearRes, { ok: true, mode: 'desktop', dirty: false });
  assert.deepEqual(receivedCloseGuards, [
    {
      siteId: 'site_1',
      dirty: true,
      title: 'Discard?',
      detail: '/tmp/a.txt',
      keep_label: 'Keep',
      discard_label: 'Discard',
    },
    { siteId: 'site_1', dirty: false },
  ]);

  delete fakeWindow.__NOONE__;
  assert.equal(getDesktopNotificationPermissionState(), null);
  assert.equal(
    await sendDesktopSystemNotification({ id: 'n4', title: 'Browser', body: 'web mode' }),
    'fallback'
  );
});
