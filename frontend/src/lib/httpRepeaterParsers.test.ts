import assert from 'node:assert/strict';
import { describe, it } from 'node:test';

import {
  HTTP_REPEATER_METHODS,
  type RepeaterDraft,
  applyQueryParamsToUrl,
  buildClientRawRequestPreview,
  detectResponseFormat,
  extractQueryParamsFromUrl,
  formatXmlOrHtml,
  mergeUrlEditIntoQueryParams,
  parseBurpRawRequest,
  parseCurlCommand,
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

  interface DeterministicRng {
    nextFloat: () => number;
    int: (min: number, maxInclusive: number) => number;
    bool: (trueProb?: number) => boolean;
    pick: <T>(items: readonly T[]) => T;
    sampleChars: (pool: readonly string[], minLen: number, maxLen: number) => string;
  }

  function createMulberry32(seed: number): DeterministicRng {
    let state = seed >>> 0;
    const nextFloat = (): number => {
      state = (state + 0x6d2b79f5) >>> 0;
      let z = state;
      z = Math.imul(z ^ (z >>> 15), z | 1);
      z ^= z + Math.imul(z ^ (z >>> 7), z | 61);
      return ((z ^ (z >>> 14)) >>> 0) / 4294967296;
    };
    const int = (min: number, maxInclusive: number): number =>
      min + Math.floor(nextFloat() * (maxInclusive - min + 1));
    const bool = (trueProb = 0.5): boolean => nextFloat() < trueProb;
    const pick = <T>(items: readonly T[]): T => items[int(0, items.length - 1)];
    const sampleChars = (pool: readonly string[], minLen: number, maxLen: number): string => {
      const len = int(minLen, maxLen);
      let out = '';
      for (let i = 0; i < len; i += 1) {
        out += pool[int(0, pool.length - 1)];
      }
      return out;
    };
    return { nextFloat, int, bool, pick, sampleChars };
  }

  const CREDENTIAL_GLYPHS: readonly string[] = [
    ...'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789'.split(''),
    ':',
    "'",
    '"',
    '$',
    '%',
    '@',
    '!',
    '#',
    '&',
    '*',
    '+',
    '=',
    '?',
    '_',
    '-',
    '/',
    '~',
    '密',
    '钥',
    'α',
    'Ω',
    'é',
    '🔑',
    '[REDACTED]',
    '••••••••',
  ];
  const USERNAME_GLYPHS: readonly string[] = CREDENTIAL_GLYPHS.filter((g) => !g.includes(':'));
  const KEY_GLYPHS: readonly string[] =
    'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-'.split('');

  function generateHeaderSafeSecret(
    rng: DeterministicRng,
    glyphs: readonly string[] = CREDENTIAL_GLYPHS
  ): string {
    // Anchor both ends with non-whitespace glyphs so HTTP header trimming preserves interior spaces & all special bytes.
    const specialAnchors = glyphs.includes(':')
      ? ([':', "'", '"', '$', '%', '@'] as const)
      : (["'", '"', '$', '%', '@'] as const);
    const core = rng.sampleChars([...glyphs, ' '], 6, 18);
    return `k${rng.pick(specialAnchors)}${core}z`;
  }

  function shellQuoteArg(value: string, mode: number): string {
    if (mode === 0) {
      return `'${value.replace(/'/g, "'\\''")}'`;
    }
    if (mode === 1) {
      return `"${value.replace(/[\\"$`]/g, '\\$&')}"`;
    }
    const escaped = value
      .replace(/\\/g, '\\\\')
      .replace(/'/g, "\\'")
      .replace(/\n/g, '\\n')
      .replace(/\r/g, '\\r')
      .replace(/\t/g, '\\t');
    return `$'${escaped}'`;
  }

  it('property: parseCurlCommand preserves 240 generated special-character and Unicode plaintext credentials verbatim', () => {
    const rng = createMulberry32(0x4e6f4f6e);
    const sampleCount = 240;

    for (let i = 0; i < sampleCount; i += 1) {
      const method = HTTP_REPEATER_METHODS[i % HTTP_REPEATER_METHODS.length];
      const scheme = i % 2 === 0 ? 'https' : 'http';
      const port = rng.pick([8080, 8443, 9000, 18760]);
      const basePath = `/v${rng.int(1, 4)}/${rng.sampleChars(KEY_GLYPHS, 3, 8)}`;
      const qMode = i % 3;

      const queryPairs: Array<{ key: string; value: string }> = [];
      const qpCount = rng.int(1, 3);
      for (let q = 0; q < qpCount; q += 1) {
        queryPairs.push({
          key: `qp_${q}_${rng.sampleChars(KEY_GLYPHS, 2, 5)}`,
          value: `${generateHeaderSafeSecret(rng)}&v=${q}+%`,
        });
      }
      const encodedQuery = queryPairs
        .map((p) => `${encodeURIComponent(p.key)}=${encodeURIComponent(p.value)}`)
        .join('&');
      const fullUrl = `${scheme}://127.0.0.1:${port}${basePath}?${encodedQuery}`;

      const parts: string[] = ['curl', '-X', method, shellQuoteArg(fullUrl, qMode)];

      const authKind = i % 4; // 0: -u basic, 1: Basic header, 2: Bearer header, 3: custom header only
      const expectedUsername = generateHeaderSafeSecret(rng, USERNAME_GLYPHS);
      const expectedPassword = `${generateHeaderSafeSecret(rng)}:p'a"s$s%w@rd:🔑`;
      const expectedBearer = `${generateHeaderSafeSecret(rng)}.$%@:'"🔑`;

      if (authKind === 0) {
        parts.push('-u', shellQuoteArg(`${expectedUsername}:${expectedPassword}`, (qMode + 1) % 3));
      } else if (authKind === 1) {
        const b64 = Buffer.from(`${expectedUsername}:${expectedPassword}`, 'utf8').toString(
          'base64'
        );
        parts.push('-H', shellQuoteArg(`Authorization: Basic ${b64}`, (qMode + 1) % 3));
      } else if (authKind === 2) {
        parts.push('-H', shellQuoteArg(`Authorization: Bearer ${expectedBearer}`, (qMode + 1) % 3));
      }

      const cookieSecret = `sid=${generateHeaderSafeSecret(rng)}; tok=${generateHeaderSafeSecret(rng)}`;
      if (rng.bool(0.5)) {
        parts.push('-b', shellQuoteArg(cookieSecret, (qMode + 2) % 3));
      } else {
        parts.push('-H', shellQuoteArg(`Cookie: ${cookieSecret}`, (qMode + 2) % 3));
      }

      const proxySecret = `Basic ${generateHeaderSafeSecret(rng)}`;
      const customSecret = generateHeaderSafeSecret(rng);
      parts.push('-H', shellQuoteArg(`Proxy-Authorization: ${proxySecret}`, qMode));
      parts.push('-H', shellQuoteArg(`X-Plaintext-Canary: ${customSecret}`, (qMode + 1) % 3));

      const includeBody = method === 'POST' || method === 'PUT' || method === 'PATCH';
      let bodyFlavor: 'none' | 'json' | 'urlencoded' | 'raw' = 'none';
      let expectedJsonSecret = '';
      let expectedFormPairs: Array<{ key: string; value: string }> = [];
      let expectedRawBody = '';

      if (includeBody) {
        bodyFlavor = (['json', 'urlencoded', 'raw'] as const)[i % 3];
        if (bodyFlavor === 'json') {
          expectedJsonSecret = `${generateHeaderSafeSecret(rng)}:json'"$%@🔑`;
          const jsonText = JSON.stringify({ secret: expectedJsonSecret, iter: i });
          parts.push('-H', shellQuoteArg('Content-Type: application/json', qMode));
          parts.push('--data-raw', shellQuoteArg(jsonText, (qMode + 2) % 3));
        } else if (bodyFlavor === 'urlencoded') {
          expectedFormPairs = [
            { key: 'client_secret', value: `${generateHeaderSafeSecret(rng)}&x='"$%@:🔑` },
            { key: 'psk_canary', value: generateHeaderSafeSecret(rng) },
          ];
          const formBody = expectedFormPairs
            .map((p) => `${encodeURIComponent(p.key)}=${encodeURIComponent(p.value)}`)
            .join('&');
          parts.push('-H', shellQuoteArg('Content-Type: application/x-www-form-urlencoded', qMode));
          parts.push('-d', shellQuoteArg(formBody, (qMode + 1) % 3));
        } else {
          expectedRawBody = `RAW_CANARY:${generateHeaderSafeSecret(rng)}:'"$%@🔑`;
          parts.push('-H', shellQuoteArg('Content-Type: text/plain; charset=utf-8', qMode));
          parts.push('--data-binary', shellQuoteArg(expectedRawBody, 2));
        }
      }

      const cmd = parts.join(' ');
      const res = parseCurlCommand(cmd);
      assert.equal(res.error, undefined, `case ${i} unexpected error: ${res.error}`);
      assert.ok(res.draft, `case ${i} missing draft`);

      assert.equal(res.draft.method, method, `case ${i} method`);
      assert.equal(res.draft.url, fullUrl, `case ${i} url`);
      assert.deepEqual(
        res.draft.queryParams.map((p) => ({ key: p.key, value: p.value })),
        queryPairs,
        `case ${i} queryParams`
      );

      if (authKind === 0 || authKind === 1) {
        assert.equal(res.draft.auth.type, 'basic', `case ${i} basic auth type`);
        assert.equal(res.draft.auth.username, expectedUsername, `case ${i} basic username`);
        assert.equal(res.draft.auth.password, expectedPassword, `case ${i} basic password`);
      } else if (authKind === 2) {
        assert.equal(res.draft.auth.type, 'bearer', `case ${i} bearer auth type`);
        assert.equal(res.draft.auth.token, expectedBearer, `case ${i} bearer token`);
      } else {
        assert.equal(res.draft.auth.type, 'none', `case ${i} none auth type`);
      }

      const cookieHdr = res.draft.headers.find((h) => h.key.toLowerCase() === 'cookie');
      assert.equal(cookieHdr?.value, cookieSecret, `case ${i} Cookie header verbatim`);
      const proxyHdr = res.draft.headers.find((h) => h.key.toLowerCase() === 'proxy-authorization');
      assert.equal(proxyHdr?.value, proxySecret, `case ${i} Proxy-Authorization verbatim`);
      const canaryHdr = res.draft.headers.find((h) => h.key.toLowerCase() === 'x-plaintext-canary');
      assert.equal(canaryHdr?.value, customSecret, `case ${i} custom canary header verbatim`);

      if (bodyFlavor === 'json') {
        assert.equal(res.draft.bodyType, 'json', `case ${i} json bodyType`);
        const parsedJson = JSON.parse(res.draft.bodyText) as { secret: string; iter: number };
        assert.equal(parsedJson.secret, expectedJsonSecret, `case ${i} json secret verbatim`);
      } else if (bodyFlavor === 'urlencoded') {
        assert.equal(res.draft.bodyType, 'urlencoded', `case ${i} urlencoded bodyType`);
        assert.deepEqual(
          res.draft.urlencoded.map((u) => ({ key: u.key, value: u.value })),
          expectedFormPairs,
          `case ${i} urlencoded pairs verbatim`
        );
      } else if (bodyFlavor === 'raw') {
        assert.equal(res.draft.bodyType, 'raw', `case ${i} raw bodyType`);
        assert.equal(res.draft.bodyText, expectedRawBody, `case ${i} raw body verbatim`);
      } else {
        assert.equal(res.draft.bodyType, 'none', `case ${i} none bodyType`);
      }
    }
  });

  it('property: buildClientRawRequestPreview -> parseBurpRawRequest preserves 240 generated plaintext credentials verbatim', () => {
    const rng = createMulberry32(0x51ce0003);
    const sampleCount = 240;

    for (let i = 0; i < sampleCount; i += 1) {
      const method = HTTP_REPEATER_METHODS[i % HTTP_REPEATER_METHODS.length];
      const scheme: 'http' | 'https' = i % 2 === 0 ? 'http' : 'https';
      const port = scheme === 'https' ? 443 : 18080;
      const basePath = `/api/${rng.sampleChars(KEY_GLYPHS, 3, 9)}`;

      const queryParams = Array.from({ length: rng.int(0, 3) }, (_, q) => ({
        id: `qp-${i}-${q}`,
        key: `k_${q}_${rng.sampleChars(KEY_GLYPHS, 2, 5)}`,
        value: `${generateHeaderSafeSecret(rng)}&eq=='"$%@:🔑`,
        enabled: true,
      }));

      const authMode = i % 5; // 0: none, 1: basic, 2: bearer, 3: api_key header, 4: api_key query
      const basicUser = generateHeaderSafeSecret(rng, USERNAME_GLYPHS);
      const basicPass = `${generateHeaderSafeSecret(rng)}:p'a"s$s%w@rd:🔑`;
      const bearerToken = `${generateHeaderSafeSecret(rng)}.:'"$%@🔑`;
      const apiKeyName = `X-Api-Key-${rng.sampleChars(KEY_GLYPHS, 2, 5)}`;
      const apiKeyVal = generateHeaderSafeSecret(rng);

      const auth: RepeaterDraft['auth'] =
        authMode === 1
          ? { type: 'basic', username: basicUser, password: basicPass, in: 'header' }
          : authMode === 2
            ? { type: 'bearer', token: bearerToken, in: 'header' }
            : authMode === 3
              ? { type: 'api_key', key: apiKeyName, value: apiKeyVal, in: 'header' }
              : authMode === 4
                ? {
                    type: 'api_key',
                    key: `ak_${rng.sampleChars(KEY_GLYPHS, 2, 4)}`,
                    value: apiKeyVal,
                    in: 'query',
                  }
                : { type: 'none', in: 'header' };

      const cookieVal = `session=${generateHeaderSafeSecret(rng)}; gate=${generateHeaderSafeSecret(rng)}`;
      const customHdrVal = generateHeaderSafeSecret(rng);
      const headers = [
        { id: `h-ck-${i}`, key: 'Cookie', value: cookieVal, enabled: true },
        { id: `h-cx-${i}`, key: 'X-Secret-Header', value: customHdrVal, enabled: true },
      ];

      const canHaveBody = method === 'POST' || method === 'PUT' || method === 'PATCH';
      const bodyKind = canHaveBody
        ? (['json', 'xml', 'raw', 'urlencoded', 'form_data'] as const)[i % 5]
        : ('none' as const);

      let bodyText = '';
      let urlencoded: RepeaterDraft['urlencoded'] = [];
      let formData: RepeaterDraft['formData'] = [];
      if (bodyKind === 'json') {
        bodyText = JSON.stringify({
          psk: generateHeaderSafeSecret(rng),
          raw: `:'"$%@🔑[REDACTED]••••••••`,
        });
      } else if (bodyKind === 'xml') {
        const xmlSafe = generateHeaderSafeSecret(rng)
          .replace(/&/g, '_')
          .replace(/</g, '_')
          .replace(/>/g, '_');
        bodyText = `<?xml version="1.0"?><auth><secret>${xmlSafe}</secret></auth>`;
      } else if (bodyKind === 'raw') {
        bodyText = `PLAINTEXT_BODY:${generateHeaderSafeSecret(rng)}\nLINE2:'"$%@:🔑`;
      } else if (bodyKind === 'urlencoded') {
        urlencoded = [
          {
            id: `ue-1-${i}`,
            key: 'password',
            value: `${generateHeaderSafeSecret(rng)}&raw=:'"$%@🔑`,
            enabled: true,
          },
          { id: `ue-2-${i}`, key: 'token', value: generateHeaderSafeSecret(rng), enabled: true },
        ];
      } else if (bodyKind === 'form_data') {
        formData = [
          {
            id: `fd-1-${i}`,
            key: 'credential',
            type: 'text',
            value: `${generateHeaderSafeSecret(rng)}:'"$%@🔑`,
            enabled: true,
          },
        ];
      }

      const draft: RepeaterDraft = {
        method,
        url: `${scheme}://127.0.0.1:${port}${basePath}`,
        queryParams,
        headers,
        bodyType: bodyKind,
        bodyText,
        formData,
        urlencoded,
        auth,
        timeoutMs: 10000,
        followRedirects: false,
        insecureTls: true,
      };

      const rawPreview = buildClientRawRequestPreview(draft);
      const parsed = parseBurpRawRequest(rawPreview, scheme);
      assert.equal(parsed.error, undefined, `case ${i} Burp parse error: ${parsed.error}`);
      assert.ok(parsed.draft, `case ${i} missing parsed draft`);

      assert.equal(parsed.draft.method, method, `case ${i} method`);
      assert.equal(
        parsed.draft.headers.find((h) => h.key === 'Cookie')?.value,
        cookieVal,
        `case ${i} Cookie verbatim`
      );
      assert.equal(
        parsed.draft.headers.find((h) => h.key === 'X-Secret-Header')?.value,
        customHdrVal,
        `case ${i} custom header verbatim`
      );

      if (authMode === 1) {
        assert.equal(parsed.draft.auth.type, 'basic', `case ${i} basic auth`);
        assert.equal(parsed.draft.auth.username, basicUser, `case ${i} basic username`);
        assert.equal(parsed.draft.auth.password, basicPass, `case ${i} basic password`);
      } else if (authMode === 2) {
        assert.equal(parsed.draft.auth.type, 'bearer', `case ${i} bearer auth`);
        assert.equal(parsed.draft.auth.token, bearerToken, `case ${i} bearer token`);
      } else if (authMode === 3) {
        assert.equal(
          parsed.draft.headers.find((h) => h.key === apiKeyName)?.value,
          apiKeyVal,
          `case ${i} api_key header verbatim`
        );
      }

      const expectedQuery =
        authMode === 4 && auth.key
          ? [
              ...queryParams.map((p) => ({ key: p.key, value: p.value })),
              { key: auth.key, value: apiKeyVal },
            ]
          : queryParams.map((p) => ({ key: p.key, value: p.value }));
      assert.deepEqual(
        parsed.draft.queryParams.map((p) => ({ key: p.key, value: p.value })),
        expectedQuery,
        `case ${i} queryParams verbatim`
      );

      assert.equal(parsed.draft.bodyType, bodyKind, `case ${i} bodyType`);
      if (bodyKind === 'json' || bodyKind === 'xml' || bodyKind === 'raw') {
        assert.equal(parsed.draft.bodyText, bodyText, `case ${i} bodyText verbatim`);
      } else if (bodyKind === 'urlencoded') {
        assert.deepEqual(
          parsed.draft.urlencoded.map((u) => ({ key: u.key, value: u.value })),
          urlencoded.map((u) => ({ key: u.key, value: u.value })),
          `case ${i} urlencoded verbatim`
        );
      } else if (bodyKind === 'form_data') {
        assert.deepEqual(
          parsed.draft.formData.map((f) => ({ key: f.key, type: f.type, value: f.value })),
          formData.map((f) => ({ key: f.key, type: f.type, value: f.value })),
          `case ${i} form_data verbatim`
        );
      }

      const secondPreview = buildClientRawRequestPreview(parsed.draft);
      const reparsed = parseBurpRawRequest(secondPreview, scheme);
      assert.equal(reparsed.error, undefined, `case ${i} second Burp parse error`);
      assert.ok(reparsed.draft, `case ${i} missing second parsed draft`);
      assert.equal(
        buildClientRawRequestPreview(reparsed.draft),
        secondPreview,
        `case ${i} wire preview idempotence`
      );
    }
  });
});
