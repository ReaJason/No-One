import assert from 'node:assert/strict';
import test from 'node:test';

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

test('all 104 MCP tools have plain-language EN and ZH descriptions without internal jargon', () => {
  const toolNames = Object.keys(MCP_TOOL_DESC_KEYS);
  assert.equal(toolNames.length, 104);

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
