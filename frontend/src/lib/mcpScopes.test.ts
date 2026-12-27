import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

import { EN_MESSAGES, type I18nKey } from './i18n/en.ts';
import { ZH_MESSAGES } from './i18n/zh.ts';
import {
  type MCPScopeDefinition,
  type MCPScopeDomainId,
  buildScopePresets,
  getActiveScopePreset,
  getSelectedRiskWarnings,
  groupPluginScopes,
} from './mcpScopes.ts';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const MCP_VIEW_PATH = path.resolve(__dirname, '..', 'components', 'MCPView.tsx');

function loadMCPViewScopes(): {
  highRiskScopes: Set<string>;
  pluginScopes: MCPScopeDefinition[];
} {
  const src = fs.readFileSync(MCP_VIEW_PATH, 'utf8');

  const hrMatch = /const HIGH_RISK_SCOPES = new Set\(\[([\s\S]*?)\]\);/.exec(src);
  assert.ok(hrMatch, 'expected HIGH_RISK_SCOPES declaration in MCPView.tsx');
  const highRiskScopes = new Set<string>();
  for (const m of hrMatch[1].matchAll(/'([a-z0-9:_]+)'/g)) {
    highRiskScopes.add(m[1]);
  }

  const psMatch = /const PLUGIN_SCOPES\b[^=]*=\s*\[([\s\S]*?)\];/.exec(src);
  assert.ok(psMatch, 'expected PLUGIN_SCOPES declaration in MCPView.tsx');
  const pluginScopes: MCPScopeDefinition[] = [];
  for (const blockMatch of psMatch[1].matchAll(/\{([\s\S]*?)\}/g)) {
    const body = blockMatch[1];
    const id = /id:\s*'([^']+)'/.exec(body)?.[1];
    const label = /label:\s*'([^']+)'/.exec(body)?.[1];
    const domain = /domain:\s*'([^']+)'/.exec(body)?.[1] as MCPScopeDomainId | undefined;
    const descKey = /descKey:\s*'([^']+)'/.exec(body)?.[1] as I18nKey | undefined;
    const highRiskRaw = /highRisk:\s*(true|false)/.exec(body)?.[1];
    const warningKey = /warningKey:\s*'([^']+)'/.exec(body)?.[1] as I18nKey | undefined;
    const warningTestId = /warningTestId:\s*'([^']+)'/.exec(body)?.[1];
    if (!id || !label || !domain || !descKey || !highRiskRaw) continue;
    pluginScopes.push({
      id,
      label,
      domain,
      descKey,
      highRisk: highRiskRaw === 'true',
      warningKey,
      warningTestId,
    });
  }

  return { highRiskScopes, pluginScopes };
}

test('every scope in HIGH_RISK_SCOPES defines a non-empty warningKey present in en.ts and zh.ts', () => {
  const { highRiskScopes, pluginScopes } = loadMCPViewScopes();
  assert.equal(highRiskScopes.size, 10);

  const scopeById = new Map(pluginScopes.map((sc) => [sc.id, sc]));
  for (const scopeId of highRiskScopes) {
    const scope = scopeById.get(scopeId);
    assert.ok(scope, `expected ${scopeId} to exist in PLUGIN_SCOPES`);
    assert.equal(scope.highRisk, true, `expected ${scopeId} to have highRisk=true`);
    assert.ok(
      scope.warningKey && scope.warningKey.trim().length > 0,
      `expected ${scopeId} to define a non-empty warningKey`
    );
    assert.ok(
      scope.warningTestId && scope.warningTestId.trim().length > 0,
      `expected ${scopeId} to define a non-empty warningTestId`
    );

    const enWarning = EN_MESSAGES[scope.warningKey];
    const zhWarning = ZH_MESSAGES[scope.warningKey];
    assert.equal(typeof enWarning, 'string', `missing English translation for ${scope.warningKey}`);
    assert.ok(enWarning.trim().length > 0, `empty English translation for ${scope.warningKey}`);
    assert.equal(typeof zhWarning, 'string', `missing Chinese translation for ${scope.warningKey}`);
    assert.ok(zhWarning.trim().length > 0, `empty Chinese translation for ${scope.warningKey}`);
  }

  for (const sc of pluginScopes) {
    if (!sc.highRisk) {
      assert.equal(highRiskScopes.has(sc.id), false);
      assert.equal(sc.warningKey, undefined);
    }
  }
});

test('four domain groups partition all 19 PLUGIN_SCOPES without duplicates or omissions', () => {
  const { pluginScopes } = loadMCPViewScopes();
  const groups = groupPluginScopes(pluginScopes);

  assert.equal(pluginScopes.length, 19);
  assert.deepEqual(
    groups.map((g) => g.id),
    ['diagnostics', 'filesystem_data', 'execution_runtime', 'network_privileges']
  );

  const seen = new Set<string>();
  for (const group of groups) {
    assert.ok(EN_MESSAGES[group.titleKey].trim().length > 0);
    assert.ok(ZH_MESSAGES[group.titleKey].trim().length > 0);
    assert.ok(group.scopes.length > 0);
    for (const sc of group.scopes) {
      assert.equal(seen.has(sc.id), false, `duplicate scope ${sc.id} across domain groups`);
      seen.add(sc.id);
    }
  }
  assert.equal(seen.size, pluginScopes.length);
});

test('Read-Only Audit preset selects only the 9 non-high-risk scopes and produces zero risk warnings', () => {
  const { highRiskScopes, pluginScopes } = loadMCPViewScopes();
  const presets = buildScopePresets(pluginScopes);
  const readOnlyPreset = presets.find((p) => p.id === 'read_only_audit');
  assert.ok(readOnlyPreset);
  assert.equal(readOnlyPreset.scopes.length, 9);
  for (const scopeId of readOnlyPreset.scopes) {
    assert.equal(highRiskScopes.has(scopeId), false, `${scopeId} must not be high-risk`);
  }
  assert.deepEqual(getSelectedRiskWarnings(pluginScopes, readOnlyPreset.scopes), []);
  assert.equal(getActiveScopePreset(presets, readOnlyPreset.scopes), 'read_only_audit');
});

test('Full Access and Standard Ops presets return expected warnings and active preset detection', () => {
  const { pluginScopes } = loadMCPViewScopes();
  const presets = buildScopePresets(pluginScopes);

  const fullAccessPreset = presets.find((p) => p.id === 'full_access');
  assert.ok(fullAccessPreset);
  assert.equal(fullAccessPreset.scopes.length, 19);
  const fullWarnings = getSelectedRiskWarnings(pluginScopes, fullAccessPreset.scopes);
  assert.equal(fullWarnings.length, 10);
  assert.equal(fullWarnings.find((w) => w.id === 'file:write')?.testId, 'file-write-risk-warning');
  assert.equal(
    getActiveScopePreset(presets, [
      ...fullAccessPreset.scopes.slice(1),
      fullAccessPreset.scopes[0],
    ]),
    'full_access'
  );

  const standardOpsPreset = presets.find((p) => p.id === 'standard_ops');
  assert.ok(standardOpsPreset);
  assert.equal(getActiveScopePreset(presets, standardOpsPreset.scopes), 'standard_ops');
  assert.deepEqual(
    getSelectedRiskWarnings(pluginScopes, standardOpsPreset.scopes).map((w) => w.id),
    ['file:write', 'db:write', 'cmd:exec', 'http:send']
  );

  assert.equal(getActiveScopePreset(presets, []), null);
  assert.equal(getActiveScopePreset(presets, ['diag:read']), null);
});
