import type { I18nKey } from './i18n/en.ts';

export type MCPScopeDomainId =
  | 'diagnostics'
  | 'filesystem_data'
  | 'execution_runtime'
  | 'network_privileges';

export type MCPScopePresetId = 'read_only_audit' | 'standard_ops' | 'full_access';

export interface MCPScopeDefinition {
  id: string;
  label: string;
  domain: MCPScopeDomainId;
  descKey: I18nKey;
  highRisk: boolean;
  warningKey?: I18nKey;
  warningTestId?: string;
}

export interface MCPScopeWarningItem {
  id: string;
  warningKey: I18nKey;
  testId: string;
}

export interface MCPScopeDomainGroup {
  id: MCPScopeDomainId;
  titleKey: I18nKey;
  scopes: MCPScopeDefinition[];
}

export interface MCPScopePreset {
  id: MCPScopePresetId;
  labelKey: I18nKey;
  testId: string;
  scopes: string[];
}

export const MCP_SCOPE_DOMAIN_META: Array<{ id: MCPScopeDomainId; titleKey: I18nKey }> = [
  { id: 'diagnostics', titleKey: 'mcp.scope_group_diagnostics' },
  { id: 'filesystem_data', titleKey: 'mcp.scope_group_filesystem_data' },
  { id: 'execution_runtime', titleKey: 'mcp.scope_group_execution_runtime' },
  { id: 'network_privileges', titleKey: 'mcp.scope_group_network_privileges' },
];

export const STANDARD_OPS_SCOPES: readonly string[] = [
  'diag:read',
  'proc:read',
  'file:read',
  'file:write',
  'db:read',
  'db:write',
  'cmd:exec',
  'http:send',
];

export function groupPluginScopes(scopes: readonly MCPScopeDefinition[]): MCPScopeDomainGroup[] {
  return MCP_SCOPE_DOMAIN_META.map((group) => ({
    ...group,
    scopes: scopes.filter((sc) => sc.domain === group.id),
  }));
}

export function buildScopePresets(scopes: readonly MCPScopeDefinition[]): MCPScopePreset[] {
  const validIds = new Set(scopes.map((sc) => sc.id));
  return [
    {
      id: 'read_only_audit',
      labelKey: 'mcp.preset_read_only_audit',
      testId: 'mcp-preset-read-only',
      scopes: scopes.filter((sc) => !sc.highRisk).map((sc) => sc.id),
    },
    {
      id: 'standard_ops',
      labelKey: 'mcp.preset_standard_ops',
      testId: 'mcp-preset-standard-ops',
      scopes: STANDARD_OPS_SCOPES.filter((id) => validIds.has(id)),
    },
    {
      id: 'full_access',
      labelKey: 'mcp.preset_full_access',
      testId: 'mcp-preset-full-access',
      scopes: scopes.map((sc) => sc.id),
    },
  ];
}

export function getSelectedRiskWarnings(
  scopes: readonly MCPScopeDefinition[],
  selectedScopes: readonly string[]
): MCPScopeWarningItem[] {
  const selected = new Set(selectedScopes);
  const warnings: MCPScopeWarningItem[] = [];
  for (const sc of scopes) {
    if (sc.highRisk && sc.warningKey && sc.warningTestId && selected.has(sc.id)) {
      warnings.push({
        id: sc.id,
        warningKey: sc.warningKey,
        testId: sc.warningTestId,
      });
    }
  }
  return warnings;
}

export function getActiveScopePreset(
  presets: readonly MCPScopePreset[],
  selectedScopes: readonly string[]
): MCPScopePresetId | null {
  const selected = new Set(selectedScopes);
  for (const preset of presets) {
    if (
      selected.size === preset.scopes.length &&
      preset.scopes.every((scopeId) => selected.has(scopeId))
    ) {
      return preset.id;
    }
  }
  return null;
}
