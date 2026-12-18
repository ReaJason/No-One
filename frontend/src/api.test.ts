import assert from 'node:assert/strict';
import http from 'node:http';
import type { AddressInfo } from 'node:net';
import test from 'node:test';

import {
  api,
  ApiError,
  clearDevBrowserSessionToken,
  getSessionSource,
  requestJson,
  setDevBrowserSessionToken,
} from './api.ts';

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
    filename: 'noone-audit-test.json',
    count: 13,
    truncated: false,
    status: 'saved',
  });
  const savedDownload = await api.fileDownloadBrowser('s1', '/tmp/probe.txt');
  assert.deepEqual(savedDownload, { status: 'saved', path: '/tmp/exported.json' });
});
