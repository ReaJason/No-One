import assert from 'node:assert/strict';
import test from 'node:test';

import { resolveSiteRuntimeDisplay } from './siteRuntime.ts';

test('returns pure language label when site has no probed runtime info', () => {
  assert.deepEqual(resolveSiteRuntimeDisplay({ runtime: 'java' }, 'Java'), {
    runtime: 'java',
    label: 'Java',
    tooltip: undefined,
  });
});

test('formats probed versions cleanly across all five runtimes', () => {
  const javaRes = resolveSiteRuntimeDisplay(
    {
      runtime: 'java',
      runtime_info: { version: '17.0.12', container: 'Apache Tomcat/10.1.34' },
    },
    'Java'
  );
  assert.equal(javaRes.label, 'Java 17.0.12');
  assert.equal(javaRes.version, '17.0.12');
  assert.equal(javaRes.tooltip, 'Java 17.0.12 · Apache Tomcat/10.1.34');

  const dotnetFramework = resolveSiteRuntimeDisplay(
    {
      runtime: 'dotnet',
      runtime_info: { version: '.NET Framework 4.8.4775.0', sapi_or_host: 'iis-aspnet' },
    },
    '.NET'
  );
  assert.equal(dotnetFramework.label, '.NET Framework 4.8.4775.0');
  assert.equal(dotnetFramework.tooltip, '.NET Framework 4.8.4775.0 · iis-aspnet');

  const dotnetCore = resolveSiteRuntimeDisplay(
    {
      runtime: 'dotnet',
      runtime_info: { version: '.NET 8.0.10', container: 'dotnet', sapi_or_host: 'aspnet-core' },
    },
    '.NET'
  );
  assert.equal(dotnetCore.label, '.NET 8.0.10');
  assert.equal(dotnetCore.tooltip, '.NET 8.0.10 · aspnet-core');

  const nodeRes = resolveSiteRuntimeDisplay(
    {
      runtime: 'nodejs',
      runtime_info: { version: 'v22.14.0', sapi_or_host: 'node' },
    },
    'Node.js'
  );
  assert.equal(nodeRes.label, 'Node.js 22.14.0');
  assert.equal(nodeRes.tooltip, 'Node.js 22.14.0 · v22.14.0');

  const phpRes = resolveSiteRuntimeDisplay(
    {
      runtime: 'php',
      runtime_info: { version: '8.3.6-1ubuntu1', sapi_or_host: 'fpm-fcgi' },
    },
    'PHP'
  );
  assert.equal(phpRes.label, 'PHP 8.3.6');
  assert.equal(phpRes.tooltip, 'PHP 8.3.6 · 8.3.6-1ubuntu1 · fpm-fcgi');

  const aspRes = resolveSiteRuntimeDisplay(
    {
      runtime: 'asp',
      runtime_info: { version: 'JScript 5.8.16384', container: 'iis-asp' },
    },
    'ASP'
  );
  assert.equal(aspRes.label, 'ASP 5.8');
  assert.equal(aspRes.tooltip, 'ASP 5.8 · JScript 5.8.16384 · iis-asp');
});

test('falls back to capabilities.runtime when runtime_info is absent', () => {
  const res = resolveSiteRuntimeDisplay(
    {
      runtime: 'nodejs',
      capabilities: {
        status: 'ok',
        runtime: { language: 'nodejs', version: 'v20.18.0', container: 'node' },
        capabilities: {
          memory_resident: true,
          local_cache_store: 'process_mem',
          websocket_upgrade: true,
          http2_trailers: false,
          chunked_streaming: true,
        },
      },
    },
    'Node.js'
  );
  assert.equal(res.label, 'Node.js 20.18.0');
  assert.equal(res.version, '20.18.0');
});
