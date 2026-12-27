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
  assert.equal(formatAuditActionLabel('dotnet.code_exec.snippet', tEn), 'Run .NET C# Snippet');
  assert.equal(formatAuditActionLabel('dotnet.code_exec.snippet', tZh), '执行 .NET C# 代码片段');
  assert.equal(formatAuditActionLabel('mcp.run_dotnet_assembly', tEn), 'MCP · Run .NET Assembly');
  assert.equal(formatAuditActionLabel('mcp.run_dotnet_assembly', tZh), 'MCP · 执行 .NET 程序集');
  assert.equal(formatAuditActionLabel('mcp.custom_tool', tZh), 'MCP · custom_tool');
  assert.equal(formatAuditActionLabel('future.custom.action', tEn), 'future.custom.action');
});

test('formats phase-3 PTY, Linux audit, native BOF, and reverse tunnel actions in EN and ZH', () => {
  assert.equal(formatAuditActionLabel('cmd.pty', tEn), 'Interactive PTY Session');
  assert.equal(formatAuditActionLabel('cmd.pty', tZh), '交互式 PTY 会话');
  assert.equal(formatAuditActionLabel('linux.priv_audit', tEn), 'Linux Privilege Audit');
  assert.equal(formatAuditActionLabel('linux.priv_audit', tZh), 'Linux 提权审计');
  assert.equal(formatAuditActionLabel('java.code_exec.native_bof', tEn), 'Execute Native BOF');
  assert.equal(formatAuditActionLabel('java.code_exec.native_bof', tZh), '执行 Native BOF');
  assert.equal(formatAuditActionLabel('reverse_tunnel.create', tEn), 'Create Reverse Tunnel');
  assert.equal(formatAuditActionLabel('reverse_tunnel.create', tZh), '创建反向隧道');
  assert.equal(formatAuditActionLabel('reverse_tunnel.delete', tEn), 'Delete Reverse Tunnel');
  assert.equal(formatAuditActionLabel('reverse_tunnel.delete', tZh), '删除反向隧道');
  assert.equal(formatAuditActionLabel('reverse_tunnel.start', tEn), 'Start Reverse Tunnel');
  assert.equal(formatAuditActionLabel('reverse_tunnel.start', tZh), '启动反向隧道');
  assert.equal(formatAuditActionLabel('reverse_tunnel.stop', tEn), 'Stop Reverse Tunnel');
  assert.equal(formatAuditActionLabel('reverse_tunnel.stop', tZh), '停止反向隧道');
  assert.equal(formatAuditActionLabel('mcp.linux_priv_audit', tEn), 'MCP · Linux Privilege Audit');
  assert.equal(formatAuditActionLabel('mcp.linux_priv_audit', tZh), 'MCP · Linux 提权审计');
  assert.equal(formatAuditActionLabel('mcp.java_exec_native_bof', tEn), 'MCP · Execute Native BOF');
  assert.equal(formatAuditActionLabel('mcp.java_exec_native_bof', tZh), 'MCP · 执行 Native BOF');
  assert.equal(
    formatAuditActionLabel('mcp.reverse_tunnel_manage', tEn),
    'MCP · Manage Reverse Tunnel'
  );
  assert.equal(formatAuditActionLabel('mcp.reverse_tunnel_manage', tZh), 'MCP · 管理反向隧道');
});
