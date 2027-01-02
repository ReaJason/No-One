import assert from 'node:assert/strict';
import test from 'node:test';

import {
  buildClientConfig,
  DEFAULT_MCP_NETWORK_SETTINGS,
  extractListenPort,
  parseCommaSeparatedEntries,
  resolveClientTemplateUrl,
} from './mcpNetworkHelpers.ts';

test('DEFAULT_MCP_NETWORK_SETTINGS keeps safe loopback defaults', () => {
  assert.deepEqual(DEFAULT_MCP_NETWORK_SETTINGS, {
    listen_addr: '127.0.0.1:18765',
    auto_start: true,
    allow_container_hosts: false,
    allowed_hosts: [],
    allowed_origins: [],
    allow_non_loopback_bind: false,
  });
});

test('extractListenPort handles IPv4, bracketed IPv6, and invalid inputs', () => {
  assert.equal(extractListenPort('127.0.0.1:18765'), '18765');
  assert.equal(extractListenPort('[::1]:19876'), '19876');
  assert.equal(extractListenPort('0.0.0.0:18888'), '18888');
  assert.equal(extractListenPort('127.0.0.1:0', '18765'), '18765');
  assert.equal(extractListenPort('invalid'), '18765');
});

test('resolveClientTemplateUrl renders localhost and host.docker.internal targets cleanly', () => {
  assert.equal(
    resolveClientTemplateUrl('localhost', 'http://127.0.0.1:19111/mcp', '127.0.0.1:18765'),
    'http://127.0.0.1:19111/mcp'
  );
  assert.equal(
    resolveClientTemplateUrl('docker', 'http://127.0.0.1:19111/mcp', '127.0.0.1:18765'),
    'http://host.docker.internal:19111/mcp'
  );
  assert.equal(
    resolveClientTemplateUrl('docker', '', '0.0.0.0:18999'),
    'http://host.docker.internal:18999/mcp'
  );
  assert.equal(
    resolveClientTemplateUrl('localhost', 'http://0.0.0.0:18999/mcp', '0.0.0.0:18999'),
    'http://127.0.0.1:18999/mcp'
  );

  const snippet = buildClientConfig(
    'claude-code',
    resolveClientTemplateUrl('docker', 'http://0.0.0.0:18765/mcp', '0.0.0.0:18765'),
    'noone_testtoken123'
  );
  assert.ok(snippet.includes('http://host.docker.internal:18765/mcp'));
  assert.ok(snippet.includes('Bearer noone_testtoken123'));
});

test('parseCommaSeparatedEntries splits on commas and whitespace and drops empty tokens', () => {
  assert.deepEqual(parseCommaSeparatedEntries(' 172.17.0.1, my-bridge.local , \n fd00::1 '), [
    '172.17.0.1',
    'my-bridge.local',
    'fd00::1',
  ]);
  assert.deepEqual(parseCommaSeparatedEntries('   '), []);
});
