import assert from 'node:assert/strict';
import { describe, it } from 'node:test';

import {
  appendRepeaterHistory,
  applyQueryParamsToUrl,
  buildClientRawRequestPreview,
  createDefaultDraft,
  detectResponseFormat,
  extractQueryParamsFromUrl,
  formatXmlOrHtml,
  mergeUrlEditIntoQueryParams,
  parseBurpRawRequest,
  parseCurlCommand,
  parseRepeaterHistoryPayload,
  saveRepeaterHistory,
  tokenizeMarkup,
} from './httpRepeaterParsers.ts';

describe('httpRepeaterParsers', () => {
  it('parses cURL command with headers, bearer auth, query params, and JSON body', () => {
    const cmd = `curl -X PATCH "https://api.internal.local:8443/v1/users?active=true&role=admin" \\
      -H "Authorization: Bearer tok-secret-123" \\
      -H "Content-Type: application/json" \\
      -H "X-Trace: abc" \\
      -d '{"name":"alice","enabled":true}' \\
      -L -k`;
    const res = parseCurlCommand(cmd);
    assert.equal(res.error, undefined);
    assert.ok(res.draft);
    assert.equal(res.draft.method, 'PATCH');
    assert.equal(res.draft.url, 'https://api.internal.local:8443/v1/users?active=true&role=admin');
    assert.equal(res.draft.queryParams.length, 2);
    assert.equal(res.draft.queryParams[0].key, 'active');
    assert.equal(res.draft.queryParams[0].value, 'true');
    assert.equal(res.draft.auth.type, 'bearer');
    assert.equal(res.draft.auth.token, 'tok-secret-123');
    assert.equal(res.draft.bodyType, 'json');
    assert.equal(res.draft.bodyText, '{"name":"alice","enabled":true}');
    assert.equal(res.draft.followRedirects, true);
    assert.equal(res.draft.insecureTls, true);
    assert.equal(
      res.draft.headers.some((h) => h.key.toLowerCase() === 'authorization'),
      false
    );
    assert.equal(
      res.draft.headers.some((h) => h.key === 'X-Trace' && h.value === 'abc'),
      true
    );
  });

  it('parses cURL with -u basic auth and -G query data', () => {
    const cmd = `curl -G -u admin:p@ss https://127.0.0.1:9000/search -d 'q=hello' -d 'limit=10'`;
    const res = parseCurlCommand(cmd);
    assert.ok(res.draft);
    assert.equal(res.draft.method, 'GET');
    assert.equal(res.draft.auth.type, 'basic');
    assert.equal(res.draft.auth.username, 'admin');
    assert.equal(res.draft.auth.password, 'p@ss');
    assert.equal(res.draft.bodyType, 'none');
    assert.equal(res.draft.queryParams.length, 2);
    assert.equal(res.draft.queryParams[0].key, 'q');
    assert.equal(res.draft.queryParams[1].value, '10');
  });

  it('parses Burp raw HTTP request with Host, cookies, basic auth, and form-urlencoded body', () => {
    const raw = [
      'POST /api/login?next=%2Fhome HTTP/1.1',
      'Host: portal.internal:443',
      'Content-Type: application/x-www-form-urlencoded',
      'Authorization: Basic YWRtaW46czNjcjN0',
      'Cookie: sid=xyz',
      'Content-Length: 21',
      '',
      'user=alice&mode=audit',
    ].join('\r\n');
    const res = parseBurpRawRequest(raw, 'http');
    assert.equal(res.error, undefined);
    assert.ok(res.draft);
    assert.equal(res.draft.method, 'POST');
    assert.equal(res.draft.url, 'https://portal.internal:443/api/login?next=%2Fhome');
    assert.equal(res.draft.auth.type, 'basic');
    assert.equal(res.draft.auth.username, 'admin');
    assert.equal(res.draft.auth.password, 's3cr3t');
    assert.equal(res.draft.bodyType, 'urlencoded');
    assert.equal(res.draft.urlencoded.length, 2);
    assert.equal(res.draft.urlencoded[0].key, 'user');
    assert.equal(res.draft.urlencoded[0].value, 'alice');
    assert.equal(
      res.draft.headers.some((h) => h.key.toLowerCase() === 'content-length'),
      false
    );
  });

  it('rejects unsupported or malformed HTTP methods in cURL and Burp imports without rewriting to GET', () => {
    const curlUnsupported = parseCurlCommand('curl -X PROPFIND https://127.0.0.1:8080/dav');
    assert.equal(curlUnsupported.draft, undefined);
    assert.equal(curlUnsupported.error, 'unsupported_method');
    assert.equal(curlUnsupported.invalidMethod, 'PROPFIND');

    const curlAttached = parseCurlCommand('curl -XTRACE http://127.0.0.1:8080/debug');
    assert.equal(curlAttached.draft, undefined);
    assert.equal(curlAttached.error, 'unsupported_method');
    assert.equal(curlAttached.invalidMethod, 'TRACE');

    const curlEquals = parseCurlCommand('curl --request=CONNECT http://127.0.0.1:8080/');
    assert.equal(curlEquals.draft, undefined);
    assert.equal(curlEquals.error, 'unsupported_method');
    assert.equal(curlEquals.invalidMethod, 'CONNECT');

    const curlEmptyMethod = parseCurlCommand('curl -X "" http://127.0.0.1:8080/api');
    assert.equal(curlEmptyMethod.draft, undefined);
    assert.equal(curlEmptyMethod.error, 'unsupported_method');
    assert.equal(curlEmptyMethod.invalidMethod, '');

    const curlMissingMethodArg = parseCurlCommand('curl http://127.0.0.1:8080/api -X');
    assert.equal(curlMissingMethodArg.draft, undefined);
    assert.equal(curlMissingMethodArg.error, 'unsupported_method');
    assert.equal(curlMissingMethodArg.invalidMethod, '');

    const curlValidEquals = parseCurlCommand('curl --request=delete http://127.0.0.1:8080/item/1');
    assert.equal(curlValidEquals.error, undefined);
    assert.equal(curlValidEquals.draft?.method, 'DELETE');

    const burpUnsupported = parseBurpRawRequest(
      'PROPFIND /dav HTTP/1.1\r\nHost: 127.0.0.1:8080\r\n\r\n',
      'http'
    );
    assert.equal(burpUnsupported.draft, undefined);
    assert.equal(burpUnsupported.error, 'unsupported_method');
    assert.equal(burpUnsupported.invalidMethod, 'PROPFIND');

    const burpMalformed = parseBurpRawRequest(
      'G3T /api HTTP/1.1\r\nHost: 127.0.0.1:8080\r\n\r\n',
      'http'
    );
    assert.equal(burpMalformed.draft, undefined);
    assert.equal(burpMalformed.error, 'unsupported_method');
    assert.equal(burpMalformed.invalidMethod, 'G3T');
  });

  it('syncs URL and query params while preserving disabled rows', () => {
    const initial = [
      ...extractQueryParamsFromUrl('http://127.0.0.1/items?a=1&b=2'),
      { id: 'disabled-1', key: 'debug', value: 'true', enabled: false },
    ];
    const nextUrl = applyQueryParamsToUrl('http://127.0.0.1/items?a=1&b=2', [
      initial[0],
      { ...initial[1], enabled: false },
      initial[2],
    ]);
    assert.equal(nextUrl, 'http://127.0.0.1/items?a=1');

    const synced = mergeUrlEditIntoQueryParams('http://127.0.0.1/items?a=9&c=3', initial);
    assert.equal(synced.filter((p) => p.enabled).length, 2);
    assert.equal(synced.filter((p) => !p.enabled).length, 1);
    assert.equal(synced.find((p) => p.key === 'debug')?.enabled, false);
  });

  it('detects response formats, formats XML/HTML, and builds raw request preview', () => {
    assert.equal(detectResponseFormat('application/json; charset=utf-8', '{}'), 'json');
    assert.equal(detectResponseFormat('text/html', '<html><body>hi</body></html>'), 'html');
    assert.equal(detectResponseFormat('application/xml', '<root><item>1</item></root>'), 'xml');
    assert.equal(detectResponseFormat('text/plain', 'plain text'), 'text');

    const formatted = formatXmlOrHtml('<root><item id="1">hello</item></root>');
    assert.ok(formatted.includes('\n  <item id="1">hello</item>\n'));

    const tokens = tokenizeMarkup('<div class="box">hi</div>');
    assert.ok(tokens.some((t) => t.kind === 'tag' && t.value === '<div'));
    assert.ok(tokens.some((t) => t.kind === 'attrName' && t.value === 'class'));
    assert.ok(tokens.some((t) => t.kind === 'attrValue' && t.value === '"box"'));

    const parsed = parseCurlCommand('curl -X POST http://127.0.0.1:8080/echo -d \'{"a":1}\'');
    assert.ok(parsed.draft);
    const preview = buildClientRawRequestPreview(parsed.draft);
    assert.ok(preview.startsWith('POST /echo HTTP/1.1\r\nHost: 127.0.0.1:8080\r\n'));
    assert.ok(preview.includes('Content-Type: application/json'));
  });

  it('validates repeater history entries and reports corrupted payloads without silent assertion', () => {
    assert.deepEqual(parseRepeaterHistoryPayload('{not-json'), {
      entries: [],
      error: 'invalid_json',
      invalidCount: 0,
      corrupted: true,
    });

    assert.deepEqual(parseRepeaterHistoryPayload('{"entries":[]}'), {
      entries: [],
      error: 'invalid_root',
      invalidCount: 0,
      corrupted: true,
    });

    const validDraft = createDefaultDraft();
    const validEntry = {
      id: 'hist-1',
      timestamp: '2026-12-17T06:00:00.000Z',
      method: 'GET',
      url: 'http://127.0.0.1:8080/health',
      statusCode: 200,
      durationMs: 12,
      draft: validDraft,
    };

    const mixedPayload = JSON.stringify([
      validEntry,
      null,
      {
        id: 'hist-no-draft',
        timestamp: '2026-12-17T06:00:00.000Z',
        method: 'GET',
        url: 'http://x',
      },
      { ...validEntry, id: 'hist-1' }, // duplicate id
      { ...validEntry, id: 'hist-bad-method', method: 'BREW' },
      {
        ...validEntry,
        id: 'hist-bad-draft',
        draft: { ...validDraft, queryParams: 'not-an-array' },
      },
    ]);

    const parsed = parseRepeaterHistoryPayload(mixedPayload);
    assert.equal(parsed.corrupted, true);
    assert.equal(parsed.error, 'partial_invalid');
    assert.equal(parsed.invalidCount, 5);
    assert.equal(parsed.entries.length, 1);
    assert.equal(parsed.entries[0].id, 'hist-1');
  });

  it('returns explicit failure and marks entries memoryOnly when storage is unavailable', () => {
    const draft = createDefaultDraft();
    const saveRes = saveRepeaterHistory('site-1', []);
    assert.deepEqual(saveRes, {
      status: 'failed',
      persistedCount: 0,
      error: 'storage_unavailable',
    });

    const appended = appendRepeaterHistory('site-1', [], {
      method: 'GET',
      url: 'http://127.0.0.1:8080/ping',
      statusCode: 200,
      draft,
    });
    assert.equal(appended.save.status, 'failed');
    assert.equal(appended.entries.length, 1);
    assert.equal(appended.entries[0].memoryOnly, true);
  });
});
