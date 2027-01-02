import assert from 'node:assert/strict';
import test from 'node:test';

import { EN_MESSAGES } from './i18n/en.ts';
import { ZH_MESSAGES } from './i18n/zh.ts';
import {
  HIGH_RISK_SCOPES,
  PLUGIN_SCOPES,
  buildScopePresets,
  getActiveScopePreset,
  getSelectedRiskWarnings,
  groupPluginScopes,
} from './mcpScopes.ts';

test('every scope in HIGH_RISK_SCOPES defines a non-empty warningKey present in en.ts and zh.ts', () => {
  assert.equal(HIGH_RISK_SCOPES.size, 10);

  const scopeById = new Map(PLUGIN_SCOPES.map((sc) => [sc.id, sc]));
  for (const scopeId of HIGH_RISK_SCOPES) {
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

  for (const sc of PLUGIN_SCOPES) {
    if (!sc.highRisk) {
      assert.equal(HIGH_RISK_SCOPES.has(sc.id), false);
      assert.equal(sc.warningKey, undefined);
    }
  }
});

test('four domain groups partition all 19 PLUGIN_SCOPES without duplicates or omissions', () => {
  const groups = groupPluginScopes(PLUGIN_SCOPES);

  assert.equal(PLUGIN_SCOPES.length, 19);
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
  assert.equal(seen.size, PLUGIN_SCOPES.length);
});

test('Read-Only Audit preset selects only the 9 non-high-risk scopes and produces zero risk warnings', () => {
  const presets = buildScopePresets(PLUGIN_SCOPES);
  const readOnlyPreset = presets.find((p) => p.id === 'read_only_audit');
  assert.ok(readOnlyPreset);
  assert.equal(readOnlyPreset.scopes.length, 9);
  for (const scopeId of readOnlyPreset.scopes) {
    assert.equal(HIGH_RISK_SCOPES.has(scopeId), false, `${scopeId} must not be high-risk`);
  }
  assert.deepEqual(getSelectedRiskWarnings(PLUGIN_SCOPES, readOnlyPreset.scopes), []);
  assert.equal(getActiveScopePreset(presets, readOnlyPreset.scopes), 'read_only_audit');
});

test('Full Access and Standard Ops presets return expected warnings and active preset detection', () => {
  const presets = buildScopePresets(PLUGIN_SCOPES);

  const fullAccessPreset = presets.find((p) => p.id === 'full_access');
  assert.ok(fullAccessPreset);
  assert.equal(fullAccessPreset.scopes.length, 19);
  const fullWarnings = getSelectedRiskWarnings(PLUGIN_SCOPES, fullAccessPreset.scopes);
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
    getSelectedRiskWarnings(PLUGIN_SCOPES, standardOpsPreset.scopes).map((w) => w.id),
    ['file:write', 'db:write', 'cmd:exec', 'http:send']
  );

  assert.equal(getActiveScopePreset(presets, []), null);
  assert.equal(getActiveScopePreset(presets, ['diag:read']), null);
});
