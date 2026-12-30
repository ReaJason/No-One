import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

import { EN_MESSAGES, type I18nKey, type TranslateFn } from '../../lib/i18n/en.ts';
import { ZH_MESSAGES } from '../../lib/i18n/zh.ts';
import { MCP_TOOL_DESC_KEYS, resolveMcpToolDescription } from './mcpToolCatalog.ts';

function makeTranslator(messages: Record<I18nKey, string>): TranslateFn {
  return (key, params) => {
    const template = messages[key];
    if (!params) return template;
    return template.replace(/\{(\w+)\}/g, (_, k: string) =>
      params[k] !== undefined ? String(params[k]) : `{${k}}`
    );
  };
}

const tEn = makeTranslator(EN_MESSAGES);
const tZh = makeTranslator(ZH_MESSAGES);

const FORBIDDEN_INTERNAL_SYMBOLS = [
  'DiagnosticCommand.gcClassHistogram',
  'java.memory_dump',
  'v1.1.0',
  'RedisConnectionFactory',
  'JedisPool',
  'RedissonClient',
];

const CANONICAL_MCP_IDENT = /^[a-z][a-z0-9_]*$/;

function loadFallbackMcpToolsFromView(): Array<{ name: string; category: string }> {
  const here = path.dirname(fileURLToPath(import.meta.url));
  const src = fs.readFileSync(path.resolve(here, '../MCPView.tsx'), 'utf8');
  const startMarker = 'const FALLBACK_MCP_TOOLS: MCPToolInfo[] = [';
  const startIdx = src.indexOf(startMarker);
  assert.ok(startIdx >= 0, 'MCPView.tsx missing FALLBACK_MCP_TOOLS declaration');
  const endIdx = src.indexOf('];', startIdx);
  assert.ok(endIdx > startIdx, 'MCPView.tsx unterminated FALLBACK_MCP_TOOLS array');
  const block = src.slice(startIdx + startMarker.length, endIdx);

  const entries: Array<{ name: string; category: string }> = [];
  for (const match of block.matchAll(/\{[^}]*\}/g)) {
    const nameMatch = match[0].match(/name:\s*'([^']+)'/);
    const categoryMatch = match[0].match(/category:\s*'([^']*)'/);
    if (nameMatch) {
      entries.push({ name: nameMatch[1], category: categoryMatch?.[1] ?? '' });
    }
  }
  return entries;
}

test('all MCP tools match MCPView catalog and have plain-language EN and ZH descriptions without internal jargon', () => {
  const fallbackTools = loadFallbackMcpToolsFromView();
  const fallbackNames = fallbackTools.map((tool) => tool.name);
  const toolNames = Object.keys(MCP_TOOL_DESC_KEYS);

  assert.ok(toolNames.length >= 100, `expected >= 100 MCP tools, got ${toolNames.length}`);
  assert.deepEqual([...toolNames].sort(), [...fallbackNames].sort());

  for (const tool of fallbackTools) {
    assert.match(tool.name, CANONICAL_MCP_IDENT, `non-canonical MCP tool name: ${tool.name}`);
    assert.match(
      tool.category,
      CANONICAL_MCP_IDENT,
      `non-canonical MCP tool category for ${tool.name}: ${JSON.stringify(tool.category)}`
    );
  }

  for (const name of toolNames) {
    const enDesc = resolveMcpToolDescription({ name, description: 'raw wire desc' }, tEn);
    const zhDesc = resolveMcpToolDescription({ name, description: 'raw wire desc' }, tZh);

    assert.ok(
      enDesc.length > 0 && enDesc !== 'raw wire desc',
      `missing EN description for ${name}`
    );
    assert.ok(
      zhDesc.length > 0 && zhDesc !== 'raw wire desc',
      `missing ZH description for ${name}`
    );
    assert.notEqual(enDesc, zhDesc, `ZH description should be localized for ${name}`);

    for (const symbol of FORBIDDEN_INTERNAL_SYMBOLS) {
      assert.ok(!enDesc.includes(symbol), `EN description for ${name} contains ${symbol}`);
      assert.ok(!zhDesc.includes(symbol), `ZH description for ${name} contains ${symbol}`);
    }
  }
});

test('resolveMcpToolDescription falls back to tool.description for unrecognized future tools', () => {
  assert.equal(
    resolveMcpToolDescription(
      { name: 'future_unregistered_tool', description: 'Future wire description' },
      tZh
    ),
    'Future wire description'
  );
});
