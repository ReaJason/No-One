import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { McpServerIcon, RefreshIcon } from '@hugeicons/core-free-icons';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { FailedState } from '@/components/empty/FailedState';
import { MCPClientTokensSection } from '@/components/mcp/MCPClientTokensSection';
import { MCPControlPlaneCard } from '@/components/mcp/MCPControlPlaneCard';
import { DEFAULT_MCP_NETWORK_SETTINGS } from '@/components/mcp/mcpNetworkHelpers';
import { MCPSiteAuthorizationsSection } from '@/components/mcp/MCPSiteAuthorizationsSection';
import { MCPSitePermissionDialogs } from '@/components/mcp/MCPSitePermissionDialogs';
import { MCPToolsCatalogSection } from '@/components/mcp/MCPToolsCatalogSection';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { pushToast } from '@/components/ui/toast';
import { ToolPageHeader } from '@/components/ui/tool-page-header';
import { useDelayedAction } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import { ensureEffectiveSiteGroups, resolveSiteGroupId } from '@/lib/mcpAuthorizations';
import { type MCPScopeDefinition, buildScopePresets, groupPluginScopes } from '@/lib/mcpScopes';
import { buildGroupPathMap } from '@/lib/site/siteGroups';
import { utcIsoToLocalDatetimeInput } from '@/lib/time';
import type {
  CreateMCPTokenPayload,
  MCPKeyConfig,
  MCPNetworkSettings,
  MCPSitePermission,
  MCPStatus,
  MCPTokenRecord,
  MCPToolInfo,
  Site,
  SiteGroup,
  UpdateMCPTokenPayload,
} from '@/types';

interface Props {
  sites: Site[];
  groups?: SiteGroup[];
  initialStatus?: MCPStatus;
  onRefreshSites?: () => Promise<void>;
  onCreateSite?: () => void;
}

type MCPBusyAction =
  | 'none'
  | 'toggle-server'
  | 'save-mcp-settings'
  | 'rotate-key'
  | 'toggle-key'
  | 'save-perm'
  | 'revoke-perm';

function resolveListenAddr(st?: MCPStatus, netCfg?: MCPNetworkSettings): string {
  if (st?.running && st.address) return st.address;
  if (st?.configured_addr) return st.configured_addr;
  if (netCfg?.listen_addr) return netCfg.listen_addr;
  if (st?.network_settings?.listen_addr) return st.network_settings.listen_addr;
  if (st?.address) return st.address;
  return '127.0.0.1:18765';
}

const HIGH_RISK_SCOPES = new Set([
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

const PLUGIN_SCOPES: MCPScopeDefinition[] = [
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

const MCP_SCOPE_GROUPS = groupPluginScopes(PLUGIN_SCOPES);
const MCP_SCOPE_PRESETS = buildScopePresets(PLUGIN_SCOPES);

const ALL_HIGH_RISK_MCP_SCOPES = new Set([
  ...HIGH_RISK_SCOPES,
  'site:manage',
  'site:share',
  'tunnel:manage',
  'mcp:token_issue',
]);

const FALLBACK_MCP_TOOLS: MCPToolInfo[] = [
  { name: 'list_sites', description: '', category: 'site_onboarding', required_scope: 'site:read' },
  { name: 'get_site', description: '', category: 'site_onboarding', required_scope: 'site:read' },
  {
    name: 'create_site',
    description: '',
    category: 'site_onboarding',
    required_scope: 'site:manage',
  },
  {
    name: 'update_site',
    description: '',
    category: 'site_onboarding',
    required_scope: 'site:manage',
  },
  {
    name: 'download_script',
    description: '',
    category: 'site_onboarding',
    required_scope: 'site:manage',
  },
  {
    name: 'confirm_deployment',
    description: '',
    category: 'site_onboarding',
    required_scope: 'site:manage',
  },
  {
    name: 'export_site_share_links',
    description: '',
    category: 'site_onboarding',
    required_scope: 'site:share',
  },
  {
    name: 'import_site_share_links',
    description: '',
    category: 'site_onboarding',
    required_scope: 'site:manage',
  },
  {
    name: 'list_traffic_profiles',
    description: '',
    category: 'traffic_profile',
    required_scope: 'traffic:read',
  },
  {
    name: 'preview_traffic_profile',
    description: '',
    category: 'traffic_profile',
    required_scope: 'traffic:read',
  },
  {
    name: 'connect_site',
    description: '',
    category: 'diagnostics',
    required_scope: 'site:connect',
  },
  {
    name: 'check_connection',
    description: '',
    category: 'diagnostics',
    required_scope: 'site:connect',
  },
  {
    name: 'upgrade_site_transport',
    description: '',
    category: 'diagnostics',
    required_scope: 'site:connect',
  },
  {
    name: 'downgrade_site_transport',
    description: '',
    category: 'diagnostics',
    required_scope: 'site:connect',
  },
  { name: 'list_snapshots', description: '', category: 'diagnostics', required_scope: 'site:read' },
  { name: 'get_snapshot', description: '', category: 'diagnostics', required_scope: 'site:read' },
  {
    name: 'collect_snapshot',
    description: '',
    category: 'diag_sys_info',
    required_scope: 'diag:read',
  },
  {
    name: 'scan_risk_ports',
    description: '',
    category: 'port_scan',
    required_scope: 'port:scan',
  },
  { name: 'dns_bulk', description: '', category: 'recon', required_scope: 'port:scan' },
  { name: 'dns_query', description: '', category: 'recon', required_scope: 'port:scan' },
  { name: 'tcp_probe', description: '', category: 'recon', required_scope: 'port:scan' },
  { name: 'icmp_probe', description: '', category: 'recon', required_scope: 'port:scan' },
  { name: 'udp_probe', description: '', category: 'recon', required_scope: 'port:scan' },
  { name: 'smb_probe', description: '', category: 'recon', required_scope: 'port:scan' },
  { name: 'netbios_probe', description: '', category: 'recon', required_scope: 'port:scan' },
  { name: 'oxid_probe', description: '', category: 'recon', required_scope: 'port:scan' },
  { name: 'ms17_probe', description: '', category: 'recon', required_scope: 'port:scan' },
  {
    name: 'inspect_process_ports',
    description: '',
    category: 'proc_net',
    required_scope: 'proc:read',
  },
  {
    name: 'send_http_request',
    description: '',
    category: 'http_repeater',
    required_scope: 'http:send',
  },
  {
    name: 'start_http_download',
    description: '',
    category: 'http_download',
    required_scope: 'file:write',
  },
  {
    name: 'probe_http_download',
    description: '',
    category: 'http_download',
    required_scope: 'plugin:manage',
  },
  {
    name: 'manage_http_download',
    description: '',
    category: 'http_download',
    required_scope: 'file:read',
  },
  {
    name: 'list_java_components',
    description: '',
    category: 'java_container',
    required_scope: 'container:read',
  },
  {
    name: 'remove_java_component',
    description: '',
    category: 'java_container',
    required_scope: 'container:manage',
  },
  {
    name: 'list_dotnet_components',
    description: '',
    category: 'dotnet_container',
    required_scope: 'container:read',
  },
  {
    name: 'remove_dotnet_component',
    description: '',
    category: 'dotnet_container',
    required_scope: 'container:manage',
  },
  {
    name: 'audit_dotnet_config',
    description: '',
    category: 'dotnet_config_audit',
    required_scope: 'plugin:manage',
  },
  {
    name: 'inspect_dotnet_native',
    description: '',
    category: 'dotnet_native',
    required_scope: 'codeexec:read',
  },
  {
    name: 'execute_dotnet_native_shellcode',
    description: '',
    category: 'dotnet_native',
    required_scope: 'native:execute',
  },
  {
    name: 'execute_dotnet_native_pe',
    description: '',
    category: 'dotnet_native',
    required_scope: 'native:execute',
  },
  {
    name: 'inspect_dotnet_code_exec',
    description: '',
    category: 'dotnet_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'inspect_dotnet_assembly',
    description: '',
    category: 'dotnet_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'run_dotnet_assembly',
    description: '',
    category: 'dotnet_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'run_dotnet_snippet',
    description: '',
    category: 'dotnet_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'manage_dotnet_compiler',
    description: '',
    category: 'dotnet_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'manage_dotnet_interop_tool',
    description: '',
    category: 'dotnet_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'invoke_dotnet_native',
    description: '',
    category: 'dotnet_code_exec',
    required_scope: 'native:execute',
  },
  {
    name: 'load_dotnet_bundle',
    description: '',
    category: 'dotnet_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'inspect_dotnet_bundle',
    description: '',
    category: 'dotnet_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'invoke_dotnet_bundle',
    description: '',
    category: 'dotnet_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'unload_dotnet_bundle',
    description: '',
    category: 'dotnet_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'inspect_java_code_exec',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'run_java_bytecode',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'run_java_snippet',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'list_java_script_plugins',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'run_java_script_plugin',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'manage_java_jna_tool',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'invoke_java_native',
    description: '',
    category: 'java_code_exec',
    required_scope: 'native:execute',
  },
  {
    name: 'load_java_jar',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'invoke_java_jar',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'unload_java_jar',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'execute_native_shellcode',
    description: '',
    category: 'java_code_exec',
    required_scope: 'native:execute',
  },
  {
    name: 'execute_native_pe',
    description: '',
    category: 'java_code_exec',
    required_scope: 'native:execute',
  },
  {
    name: 'java_exec_native_bof',
    description: '',
    category: 'java_code_exec',
    required_scope: 'native:execute',
  },
  {
    name: 'inspect_java_instrumentation',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'manage_java_instrumentation',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'harvest_java_secrets',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'inspect_java_redis',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:read',
  },
  {
    name: 'exec_java_redis',
    description: '',
    category: 'java_code_exec',
    required_scope: 'codeexec:manage',
  },
  {
    name: 'inspect_java_runtime',
    description: '',
    category: 'java_inspector',
    required_scope: 'inspector:read',
  },
  {
    name: 'inspect_java_threads',
    description: '',
    category: 'java_inspector',
    required_scope: 'inspector:read',
  },
  {
    name: 'interrupt_java_thread',
    description: '',
    category: 'java_inspector',
    required_scope: 'inspector:manage',
  },
  {
    name: 'search_java_objects',
    description: '',
    category: 'java_inspector',
    required_scope: 'inspector:read',
  },
  {
    name: 'search_java_classes',
    description: '',
    category: 'java_inspector',
    required_scope: 'inspector:read',
  },
  {
    name: 'inspect_java_classloaders',
    description: '',
    category: 'java_inspector',
    required_scope: 'inspector:read',
  },
  {
    name: 'inspect_java_heap',
    description: '',
    category: 'java_inspector',
    required_scope: 'inspector:read',
  },
  {
    name: 'histogram_java_heap',
    description: '',
    category: 'java_inspector',
    required_scope: 'inspector:manage',
  },
  {
    name: 'dump_java_heap',
    description: '',
    category: 'java_inspector',
    required_scope: 'inspector:manage',
  },
  {
    name: 'run_target_toolkit',
    description: '',
    category: 'target_toolkit',
    required_scope: 'plugin:manage',
  },
  {
    name: 'capture_desktop',
    description: '',
    category: 'plugin_manage',
    required_scope: 'plugin:manage',
  },
  { name: 'file_list', description: '', category: 'file_read', required_scope: 'file:read' },
  { name: 'file_read', description: '', category: 'file_read', required_scope: 'file:read' },
  { name: 'file_download', description: '', category: 'file_read', required_scope: 'file:read' },
  {
    name: 'file_archive_list',
    description: '',
    category: 'file_read',
    required_scope: 'file:read',
  },
  { name: 'file_write', description: '', category: 'file_write', required_scope: 'file:write' },
  { name: 'file_upload', description: '', category: 'file_write', required_scope: 'file:write' },
  { name: 'file_delete', description: '', category: 'file_write', required_scope: 'file:write' },
  { name: 'file_archive', description: '', category: 'file_write', required_scope: 'file:write' },
  { name: 'file_copy', description: '', category: 'file_write', required_scope: 'file:write' },
  {
    name: 'file_archive_extract',
    description: '',
    category: 'file_write',
    required_scope: 'file:write',
  },
  { name: 'exec_command', description: '', category: 'cmd_exec', required_scope: 'cmd:exec' },
  {
    name: 'get_site_privilege_status',
    description: '',
    category: 'privilege',
    required_scope: 'priv:read',
  },
  { name: 'elevate_site', description: '', category: 'privilege', required_scope: 'priv:manage' },
  { name: 'unelevate_site', description: '', category: 'privilege', required_scope: 'priv:manage' },
  {
    name: 'list_plugins',
    description: '',
    category: 'plugin_manage',
    required_scope: 'plugin:manage',
  },
  {
    name: 'load_plugin',
    description: '',
    category: 'plugin_manage',
    required_scope: 'plugin:manage',
  },
  {
    name: 'exec_plugin',
    description: '',
    category: 'plugin_manage',
    required_scope: 'plugin:manage',
  },
  {
    name: 'unload_plugin',
    description: '',
    category: 'plugin_manage',
    required_scope: 'plugin:manage',
  },
  {
    name: 'db_list_connections',
    description: '',
    category: 'database',
    required_scope: 'db:read',
  },
  { name: 'db_inspect', description: '', category: 'database', required_scope: 'db:read' },
  { name: 'db_query', description: '', category: 'database', required_scope: 'db:read' },
  { name: 'db_execute', description: '', category: 'database', required_scope: 'db:write' },
  {
    name: 'linux_priv_audit',
    description: '',
    category: 'diagnostics',
    required_scope: 'priv:read',
  },
  {
    name: 'tunnel_proxy_manage',
    description: '',
    category: 'tunnel',
    required_scope: 'tunnel:manage',
  },
  {
    name: 'reverse_tunnel_manage',
    description: '',
    category: 'tunnel',
    required_scope: 'tunnel:manage',
  },
  {
    name: 'mcp_subtoken_manage',
    description: '',
    category: 'mcp_admin',
    required_scope: 'mcp:token_issue',
  },
];

export const MCPView: React.FC<Props> = ({
  sites,
  groups = [],
  initialStatus,
  onRefreshSites,
  onCreateSite,
}) => {
  const { t, locale } = useI18n();
  const [status, setStatus] = useState<MCPStatus>(
    () =>
      initialStatus ?? {
        running: false,
        address: '127.0.0.1:18765',
        url: '',
      }
  );
  const [listenAddr, setListenAddr] = useState(() => resolveListenAddr(initialStatus));
  const [networkSettings, setNetworkSettings] = useState<MCPNetworkSettings>(
    () => initialStatus?.network_settings ?? DEFAULT_MCP_NETWORK_SETTINGS
  );
  const [keyConfig, setKeyConfig] = useState<MCPKeyConfig>({
    configured: false,
    status: 'disabled',
  });
  const [initialLoading, setInitialLoading] = useState(true);
  const [retrying, setRetrying] = useState(false);
  const [loadedOnce, setLoadedOnce] = useState(false);
  const [initialError, setInitialError] = useState<AppError | null>(null);
  const [keyActionConfirm, setKeyActionConfirm] = useState<'rotate' | 'disable' | null>(null);
  const [revokePermTarget, setRevokePermTarget] = useState<Site | null>(null);
  const [permissions, setPermissions] = useState<Record<string, MCPSitePermission>>({});
  const [clientTokens, setClientTokens] = useState<MCPTokenRecord[]>([]);

  const [editingSite, setEditingSite] = useState<Site | null>(null);
  const [selectedScopes, setSelectedScopes] = useState<string[]>([]);
  const [allowedRootsInput, setAllowedRootsInput] = useState('');
  const [allowUnrestrictedRoots, setAllowUnrestrictedRoots] = useState(false);
  const [suggestedRoots, setSuggestedRoots] = useState<string[]>([]);
  const [expiresAt, setExpiresAt] = useState('');
  const [permSaveError, setPermSaveError] = useState('');
  const [permSubmitted, setPermSubmitted] = useState(false);
  const [showConfigTemplate, setShowConfigTemplate] = useState(false);

  const [busyAction, setBusyAction] = useState<MCPBusyAction>('none');
  const spinnerAction = useDelayedAction<MCPBusyAction>(busyAction, 'none');
  const permModalSeqRef = useRef(0);

  async function loadAll(refreshSites = false) {
    if (!loadedOnce && !initialError) {
      setInitialLoading(true);
    } else {
      setRetrying(true);
    }
    try {
      const tasks: Promise<unknown>[] = [
        api.mcpStatus(),
        api.getMCPKey(),
        api.listMCPPermissions(),
        api.getMCPSettings(),
        api.listMCPTokens(),
      ];
      if (refreshSites && onRefreshSites) {
        tasks.push(onRefreshSites());
      }
      const [st, keyRes, permRes, netSettings, tokensRes] = (await Promise.all(tasks)) as [
        MCPStatus,
        { key: MCPKeyConfig },
        { permissions: MCPSitePermission[] },
        MCPNetworkSettings,
        { tokens: MCPTokenRecord[] },
      ];
      setStatus(st);
      setNetworkSettings(netSettings ?? st.network_settings ?? DEFAULT_MCP_NETWORK_SETTINGS);
      setListenAddr(resolveListenAddr(st, netSettings));
      setKeyConfig(keyRes.key);
      setClientTokens(tokensRes?.tokens || []);
      const map: Record<string, MCPSitePermission> = {};
      for (const p of permRes.permissions || []) {
        map[p.site_id] = p;
      }
      setPermissions(map);
      setInitialError(null);
      setLoadedOnce(true);
    } catch (err) {
      setInitialError(classifyError(err, locale));
    } finally {
      setInitialLoading(false);
      setRetrying(false);
    }
  }

  const loadAllRef = useRef(loadAll);
  loadAllRef.current = loadAll;

  useEffect(() => {
    void loadAllRef.current(true);
  }, []);

  async function handleToggleServer() {
    setBusyAction('toggle-server');
    try {
      if (status.running) {
        const st = await api.mcpStop();
        setStatus(st);
        pushToast(t('mcp.toast_stopped'), 'info');
      } else {
        const st = await api.mcpStart(listenAddr);
        setStatus(st);
        if (st.network_settings) {
          setNetworkSettings(st.network_settings);
        }
        pushToast(t('mcp.toast_started', { url: st.url }), 'success');
      }
      if (onRefreshSites) {
        await onRefreshSites();
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyAction('none');
    }
  }

  async function handleUpdateNetworkSettings(
    next: MCPNetworkSettings
  ): Promise<MCPNetworkSettings> {
    setBusyAction('save-mcp-settings');
    try {
      const saved = await api.updateMCPSettings(next);
      setNetworkSettings(saved);
      setStatus((prev) => ({
        ...prev,
        network_settings: saved,
        ...(!prev.running ? { configured_addr: saved.listen_addr } : {}),
      }));
      if (!status.running) {
        setListenAddr(saved.listen_addr);
      }
      return saved;
    } finally {
      setBusyAction('none');
    }
  }

  async function handleRotateKey() {
    setBusyAction('rotate-key');
    try {
      const hadKey = keyConfig.configured;
      const res = await api.rotateMCPKey();
      setKeyConfig({
        ...res.key,
        token: res.key.token || res.token,
      });
      if (api.listMCPTokens) {
        const tokList = await api.listMCPTokens().catch(() => ({ tokens: [] }));
        setClientTokens(tokList.tokens || []);
      }
      setShowConfigTemplate(true);
      pushToast(
        hadKey ? t('mcp.toast_key_rotated') : t('mcp.toast_key_generated'),
        'success',
        4500
      );
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyAction('none');
    }
  }

  async function handleToggleKeyStatus() {
    setBusyAction('toggle-key');
    try {
      const next = keyConfig.status === 'active' ? 'disabled' : 'active';
      const res = await api.setMCPKeyStatus(next);
      setKeyConfig(res.key);
      if (api.listMCPTokens) {
        const tokList = await api.listMCPTokens().catch(() => ({ tokens: [] }));
        setClientTokens(tokList.tokens || []);
      }
      pushToast(
        next === 'active' ? t('mcp.toast_key_enabled') : t('mcp.toast_key_disabled'),
        next === 'active' ? 'success' : 'info'
      );
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyAction('none');
    }
  }

  function openSitePermModal(site: Site) {
    const seq = ++permModalSeqRef.current;
    const existing = permissions[site.id];
    setEditingSite(site);
    setSelectedScopes([...(existing?.scopes || [])]);
    setAllowedRootsInput((existing?.allowed_roots || []).join(', '));
    setAllowUnrestrictedRoots(false);
    setExpiresAt(utcIsoToLocalDatetimeInput(existing?.expires_at));
    setSuggestedRoots([]);
    setPermSaveError('');
    setPermSubmitted(false);
    if (site.snapshot_count > 0) {
      api
        .listSnapshots(site.id)
        .then((res) => {
          if (seq !== permModalSeqRef.current) return;
          const latest = res.snapshots?.[0];
          if (!latest) return;
          return api.getSnapshot(site.id, latest.run_id);
        })
        .then((snapRes) => {
          if (seq !== permModalSeqRef.current) return;
          if (!snapRes?.snapshot?.body_json) return;
          const parsed = JSON.parse(snapRes.snapshot.body_json) as SysInfoSnapshotData;
          const candidates = [
            parsed.filesystem?.app_root,
            parsed.filesystem?.working_dir,
            parsed.filesystem?.temp_dir,
            ...(parsed.filesystem?.known_log_dirs || []),
          ]
            .map((p) => p?.trim())
            .filter((p): p is string => Boolean(p));
          setSuggestedRoots(Array.from(new Set(candidates)));
        })
        .catch(() => {});
    }
  }

  function appendSuggestedRoot(rootPath: string) {
    const existing = allowedRootsInput
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    if (!existing.includes(rootPath)) {
      setAllowedRootsInput([...existing, rootPath].join(', '));
    }
  }

  function closeSitePermModal() {
    permModalSeqRef.current++;
    setEditingSite(null);
    setSelectedScopes([]);
    setAllowedRootsInput('');
    setAllowUnrestrictedRoots(false);
    setSuggestedRoots([]);
    setExpiresAt('');
    setPermSaveError('');
    setPermSubmitted(false);
  }

  function setScopeChecked(sc: string, checked: boolean) {
    setSelectedScopes((prev) =>
      checked ? (prev.includes(sc) ? prev : [...prev, sc]) : prev.filter((x) => x !== sc)
    );
  }

  const parsedAllowedRoots = allowedRootsInput
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean);
  const needsFileRoots =
    selectedScopes.includes('file:read') || selectedScopes.includes('file:write');
  const isUnrestrictedRootsBlocked =
    needsFileRoots && parsedAllowedRoots.length === 0 && !allowUnrestrictedRoots;
  const expiresAtInPast = Boolean(expiresAt && Date.parse(expiresAt) <= Date.now());

  async function handleSaveSitePerm(e: React.FormEvent) {
    e.preventDefault();
    if (!editingSite) return;
    setPermSubmitted(true);
    setPermSaveError('');
    if (isUnrestrictedRootsBlocked || expiresAtInPast) {
      return;
    }
    setBusyAction('save-perm');
    try {
      const roots = parsedAllowedRoots;
      await api.setMCPSitePermission(editingSite.id, {
        scopes: selectedScopes,
        allowed_roots: roots,
        expires_at: expiresAt ? new Date(expiresAt).toISOString() : undefined,
        clear_expires_at: !expiresAt,
      });
      const siteName = editingSite.name;
      closeSitePermModal();
      pushToast(
        selectedScopes.length > 0
          ? t('mcp.toast_perm_updated', { name: siteName })
          : t('mcp.toast_perm_cleared', { name: siteName }),
        'success'
      );
      await loadAll();
    } catch (err) {
      setPermSaveError(formatErrorHint(err));
    } finally {
      setBusyAction('none');
    }
  }

  async function handleRevokeSitePerm(site: Site) {
    setBusyAction('revoke-perm');
    try {
      await api.revokeMCPSitePermission(site.id);
      pushToast(t('mcp.toast_perm_revoked', { name: site.name }), 'info');
      await loadAll();
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyAction('none');
    }
  }

  async function handleCreateClientToken(body: CreateMCPTokenPayload): Promise<MCPTokenRecord> {
    const res = await api.createMCPToken(body);
    await loadAll(false);
    return res.token;
  }

  async function handleUpdateClientToken(
    tokenId: string,
    body: UpdateMCPTokenPayload
  ): Promise<MCPTokenRecord> {
    const res = await api.updateMCPToken(tokenId, body);
    await loadAll(false);
    return res.token;
  }

  async function handleRotateClientToken(tokenId: string): Promise<MCPTokenRecord> {
    const res = await api.rotateMCPToken(tokenId);
    await loadAll(false);
    return res.token;
  }

  async function handleRevokeClientToken(tokenId: string): Promise<void> {
    await api.revokeMCPToken(tokenId);
    await loadAll(false);
  }

  const activeTools = status.tools && status.tools.length > 0 ? status.tools : FALLBACK_MCP_TOOLS;

  const editingSiteGroupLabel = useMemo(() => {
    if (!editingSite) return undefined;
    const effectiveGroups = ensureEffectiveSiteGroups(groups, sites);
    const knownIds = new Set(effectiveGroups.map((g) => g.id));
    const defaultLabel = t('groups.default_name');
    const pathMap = buildGroupPathMap(effectiveGroups, defaultLabel);
    const gid = resolveSiteGroupId(editingSite, knownIds);
    return pathMap.get(gid) || defaultLabel;
  }, [editingSite, groups, sites, t]);

  function setExpiryPresetHours(hours: number | null) {
    if (hours === null) {
      setExpiresAt('');
      return;
    }
    const target = new Date(Date.now() + hours * 3600 * 1000).toISOString();
    setExpiresAt(utcIsoToLocalDatetimeInput(target));
  }

  if (initialLoading) {
    return (
      <div className="flex flex-col gap-6" data-testid="mcp-loading">
        <Skeleton className="h-32 w-full rounded-xl" />
        <Skeleton className="h-72 w-full rounded-xl" />
        <Skeleton className="h-12 w-full rounded-xl" />
      </div>
    );
  }

  if (initialError && !loadedOnce) {
    return (
      <FailedState
        size="page"
        data-testid="mcp-error"
        error={initialError}
        title={t('empty.mcp_failed')}
        onRetry={() => void loadAll(true)}
        retrying={initialLoading || retrying}
      />
    );
  }

  return (
    <div className="flex flex-col gap-6" data-testid="mcp-view">
      <ToolPageHeader
        icon={McpServerIcon}
        title={t('nav.mcp')}
        badges={
          <Badge variant={status.running ? 'success' : 'secondary'}>
            {status.running ? t('nav.mcp_running') : t('nav.mcp_stopped')}
          </Badge>
        }
        actions={
          <Button
            size="sm"
            variant="outline"
            data-testid="mcp-refresh-perms-btn"
            onClick={() => void loadAll(true)}
            disabled={busyAction !== 'none'}
          >
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('common.refresh')}
          </Button>
        }
      />

      {initialError && loadedOnce && (
        <div className="flex flex-col gap-2" data-testid="mcp-refresh-error">
          <ErrorFeedbackPanel error={initialError} compact />
          <div className="flex justify-end">
            <Button type="button" size="xs" variant="outline" onClick={() => void loadAll(false)}>
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
              {t('common.retry')}
            </Button>
          </div>
        </div>
      )}

      {/* Unified equal-height Server & Platform Key Control Plane */}
      <MCPControlPlaneCard
        status={status}
        listenAddr={listenAddr}
        onChangeListenAddr={setListenAddr}
        keyConfig={keyConfig}
        showConfigTemplate={showConfigTemplate}
        onToggleConfigTemplate={() => setShowConfigTemplate((v) => !v)}
        togglingServer={busyAction === 'toggle-server'}
        showServerSpinner={spinnerAction === 'toggle-server'}
        keyBusy={busyAction === 'rotate-key' || busyAction === 'toggle-key'}
        showRotateSpinner={spinnerAction === 'rotate-key'}
        onToggleServer={() => void handleToggleServer()}
        networkSettings={networkSettings}
        savingNetworkSettings={busyAction === 'save-mcp-settings'}
        onUpdateNetworkSettings={handleUpdateNetworkSettings}
        onRotateKeyAction={() => {
          if (keyConfig.configured) {
            setKeyActionConfirm('rotate');
          } else {
            void handleRotateKey();
          }
        }}
        onToggleKeyStatusAction={() => {
          if (keyConfig.status === 'active') {
            setKeyActionConfirm('disable');
          } else {
            void handleToggleKeyStatus();
          }
        }}
      />

      {/* Named Client / Orchestrator Tokens & Attenuated Sub-Tokens */}
      <MCPClientTokensSection
        tokens={clientTokens}
        sites={sites}
        groups={groups}
        status={status}
        listenAddr={listenAddr}
        networkSettings={networkSettings}
        pluginScopes={PLUGIN_SCOPES}
        onCreateToken={handleCreateClientToken}
        onUpdateToken={handleUpdateClientToken}
        onRotateToken={handleRotateClientToken}
        onRevokeToken={handleRevokeClientToken}
      />

      {/* Per-Site Plugin Authorizations Workbench */}
      <MCPSiteAuthorizationsSection
        sites={sites}
        groups={groups}
        permissions={permissions}
        pluginScopes={PLUGIN_SCOPES}
        scopePresets={MCP_SCOPE_PRESETS}
        highRiskScopes={HIGH_RISK_SCOPES}
        busy={busyAction === 'save-perm' || busyAction === 'revoke-perm'}
        onCreateSite={onCreateSite}
        onEditSitePerm={openSitePermModal}
        onRequestRevokeSitePerm={setRevokePermTarget}
      />

      {/* Searchable Available MCP Tools Reference */}
      <MCPToolsCatalogSection
        tools={activeTools}
        fallbackTools={FALLBACK_MCP_TOOLS}
        highRiskScopes={ALL_HIGH_RISK_MCP_SCOPES}
      />

      {/* Authorization & Confirmation Dialogs */}
      <MCPSitePermissionDialogs
        editingSite={editingSite}
        editingSiteGroupLabel={editingSiteGroupLabel}
        selectedScopes={selectedScopes}
        allowedRootsInput={allowedRootsInput}
        allowUnrestrictedRoots={allowUnrestrictedRoots}
        suggestedRoots={suggestedRoots}
        expiresAt={expiresAt}
        permSaveError={permSaveError}
        permSubmitted={permSubmitted}
        needsFileRoots={needsFileRoots}
        parsedAllowedRoots={parsedAllowedRoots}
        isUnrestrictedRootsBlocked={isUnrestrictedRootsBlocked}
        expiresAtInPast={expiresAtInPast}
        savingPerm={busyAction === 'save-perm'}
        showSaveSpinner={spinnerAction === 'save-perm'}
        pluginScopes={PLUGIN_SCOPES}
        scopeGroups={MCP_SCOPE_GROUPS}
        scopePresets={MCP_SCOPE_PRESETS}
        onClosePermModal={closeSitePermModal}
        onChangeSelectedScopes={setSelectedScopes}
        onSetScopeChecked={setScopeChecked}
        onChangeAllowedRootsInput={(val) => {
          setAllowedRootsInput(val);
          if (val.trim()) setAllowUnrestrictedRoots(false);
        }}
        onChangeAllowUnrestrictedRoots={setAllowUnrestrictedRoots}
        onAppendSuggestedRoot={appendSuggestedRoot}
        onChangeExpiresAt={setExpiresAt}
        onSetExpiryPresetHours={setExpiryPresetHours}
        onSubmitPerm={handleSaveSitePerm}
        keyActionConfirm={keyActionConfirm}
        onCloseKeyConfirm={() => setKeyActionConfirm(null)}
        onConfirmKeyAction={(action) => {
          setKeyActionConfirm(null);
          if (action === 'rotate') {
            void handleRotateKey();
          } else {
            void handleToggleKeyStatus();
          }
        }}
        revokePermTarget={revokePermTarget}
        revokingPerm={busyAction === 'revoke-perm'}
        onCloseRevokeConfirm={() => setRevokePermTarget(null)}
        onConfirmRevokePerm={async (target) => {
          await handleRevokeSitePerm(target);
          setRevokePermTarget(null);
        }}
      />
    </div>
  );
};
