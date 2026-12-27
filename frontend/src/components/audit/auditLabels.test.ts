import assert from 'node:assert/strict';
import test from 'node:test';

import { EN_MESSAGES, type I18nKey, type TranslateFn } from '../../lib/i18n/en.ts';
import { ZH_MESSAGES } from '../../lib/i18n/zh.ts';
import {
  formatAuditActionLabel,
  formatAuditActorLabel,
  formatAuditDecisionLabel,
  formatAuditResultCodeLabel,
} from './auditLabels.ts';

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

test('formats canonical actor types in EN and ZH and preserves unknown actors', () => {
  assert.equal(formatAuditActorLabel('admin', tEn), 'Admin');
  assert.equal(formatAuditActorLabel('admin', tZh), '管理员');
  assert.equal(formatAuditActorLabel('mcp', tEn), 'MCP Client');
  assert.equal(formatAuditActorLabel('mcp', tZh), 'MCP 客户端');
  assert.equal(formatAuditActorLabel('custom_actor', tZh), 'custom_actor');
});

test('formats canonical decisions and result codes in EN and ZH with raw fallback', () => {
  assert.equal(formatAuditDecisionLabel('allow', tEn), 'Allow');
  assert.equal(formatAuditDecisionLabel('deny', tZh), '拒绝 (Deny)');
  assert.equal(formatAuditDecisionLabel('unknown_decision', tEn), 'unknown_decision');

  assert.equal(formatAuditResultCodeLabel('ok', tEn), 'Succeeded');
  assert.equal(formatAuditResultCodeLabel('ok', tZh), '成功');
  assert.equal(formatAuditResultCodeLabel('permission_denied', tEn), 'Permission Denied');
  assert.equal(formatAuditResultCodeLabel('permission_denied', tZh), '权限不足');
  assert.equal(formatAuditResultCodeLabel('path_not_allowed', tZh), '路径未授权');
  assert.equal(formatAuditResultCodeLabel('custom_code', tZh), 'custom_code');
});

test('formats known actions and MCP actions in EN and ZH with raw fallback', () => {
  assert.equal(formatAuditActionLabel('file.write', tEn), 'Write File');
  assert.equal(formatAuditActionLabel('file.write', tZh), '写入文件');
  assert.equal(formatAuditActionLabel('mcp.exec_command', tEn), 'MCP · Execute Command');
  assert.equal(formatAuditActionLabel('mcp.exec_command', tZh), 'MCP · 执行命令');
  assert.equal(formatAuditActionLabel('mcp.custom_tool', tZh), 'MCP · custom_tool');
  assert.equal(formatAuditActionLabel('future.custom.action', tEn), 'future.custom.action');
});
