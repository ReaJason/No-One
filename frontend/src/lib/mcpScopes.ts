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

export const HIGH_RISK_SCOPES = new Set([
  'file:write',
  'cmd:exec',
  'http:send',
  'container:manage',
  'codeexec:manage',
  'native:execute',
  'inspector:manage',
  'plugin:manage',
  'priv:manage',
  'db:write',
]);

export const PLUGIN_SCOPES: MCPScopeDefinition[] = [
  // Diagnostics & Inspection
  {
    id: 'diag:read',
    label: 'diag:read',
    domain: 'diagnostics',
    descKey: 'mcp.scope_diag_read_desc',
    highRisk: false,
  },
  {
    id: 'proc:read',
    label: 'proc:read',
    domain: 'diagnostics',
    descKey: 'mcp.scope_proc_read_desc',
    highRisk: false,
  },
  {
    id: 'inspector:read',
    label: 'inspector:read',
    domain: 'diagnostics',
    descKey: 'mcp.scope_inspector_read_desc',
    highRisk: false,
  },
  {
    id: 'inspector:manage',
    label: 'inspector:manage',
    domain: 'diagnostics',
    descKey: 'mcp.scope_inspector_manage_desc',
    highRisk: true,
    warningKey: 'mcp.inspector_manage_warning',
    warningTestId: 'inspector-manage-risk-warning',
  },

  // Filesystem & Data
  {
    id: 'file:read',
    label: 'file:read',
    domain: 'filesystem_data',
    descKey: 'mcp.scope_file_read_desc',
    highRisk: false,
  },
  {
    id: 'file:write',
    label: 'file:write',
    domain: 'filesystem_data',
    descKey: 'mcp.scope_file_write_desc',
    highRisk: true,
    warningKey: 'mcp.file_write_warning',
    warningTestId: 'file-write-risk-warning',
  },
  {
    id: 'db:read',
    label: 'db:read',
    domain: 'filesystem_data',
    descKey: 'mcp.scope_db_read_desc',
    highRisk: false,
  },
  {
    id: 'db:write',
    label: 'db:write',
    domain: 'filesystem_data',
    descKey: 'mcp.scope_db_write_desc',
    highRisk: true,
    warningKey: 'mcp.db_write_warning',
    warningTestId: 'db-write-risk-warning',
  },

  // Execution & Runtime
  {
    id: 'cmd:exec',
    label: 'cmd:exec',
    domain: 'execution_runtime',
    descKey: 'mcp.scope_cmd_exec_desc',
    highRisk: true,
    warningKey: 'mcp.cmd_exec_warning',
    warningTestId: 'cmd-exec-risk-warning',
  },
  {
    id: 'native:execute',
    label: 'native:execute',
    domain: 'execution_runtime',
    descKey: 'mcp.scope_native_execute_desc',
    highRisk: true,
    warningKey: 'mcp.native_execute_warning',
    warningTestId: 'native-execute-risk-warning',
  },
  {
    id: 'codeexec:read',
    label: 'codeexec:read',
    domain: 'execution_runtime',
    descKey: 'mcp.scope_codeexec_read_desc',
    highRisk: false,
  },
  {
    id: 'codeexec:manage',
    label: 'codeexec:manage',
    domain: 'execution_runtime',
    descKey: 'mcp.scope_codeexec_manage_desc',
    highRisk: true,
    warningKey: 'mcp.codeexec_manage_warning',
    warningTestId: 'codeexec-manage-risk-warning',
  },
  {
    id: 'container:read',
    label: 'container:read',
    domain: 'execution_runtime',
    descKey: 'mcp.scope_container_read_desc',
    highRisk: false,
  },
  {
    id: 'container:manage',
    label: 'container:manage',
    domain: 'execution_runtime',
    descKey: 'mcp.scope_container_manage_desc',
    highRisk: true,
    warningKey: 'mcp.container_manage_warning',
    warningTestId: 'container-manage-risk-warning',
  },

  // Network & Privileges
  {
    id: 'port:scan',
    label: 'port:scan',
    domain: 'network_privileges',
    descKey: 'mcp.scope_port_scan_desc',
    highRisk: false,
  },
  {
    id: 'http:send',
    label: 'http:send',
    domain: 'network_privileges',
    descKey: 'mcp.scope_http_send_desc',
    highRisk: true,
    warningKey: 'mcp.http_send_warning',
    warningTestId: 'http-send-risk-warning',
  },
  {
    id: 'priv:read',
    label: 'priv:read',
    domain: 'network_privileges',
    descKey: 'mcp.scope_priv_read_desc',
    highRisk: false,
  },
  {
    id: 'priv:manage',
    label: 'priv:manage',
    domain: 'network_privileges',
    descKey: 'mcp.scope_priv_manage_desc',
    highRisk: true,
    warningKey: 'mcp.priv_manage_warning',
    warningTestId: 'priv-manage-risk-warning',
  },
  {
    id: 'plugin:manage',
    label: 'plugin:manage',
    domain: 'network_privileges',
    descKey: 'mcp.scope_plugin_manage_desc',
    highRisk: true,
    warningKey: 'mcp.plugin_manage_warning',
    warningTestId: 'plugin-manage-risk-warning',
  },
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
