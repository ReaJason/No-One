import type { I18nKey } from '@/lib/i18n';
import type { ActivityEntry } from '@/types';

export type TimeRangePreset = 'all' | '15m' | '1h' | '24h' | '7d' | 'custom';

export const HIGH_RISK_ACTIONS = new Set([
  'file.write',
  'file.upload',
  'file.delete',
  'file.rename',
  'file.copy',
  'file.mkdir',
  'file.setattr',
  'file.archive',
  'file.archive.extract',
  'mcp.file_write',
  'mcp.file_upload',
  'mcp.file_delete',
  'mcp.file_copy',
  'mcp.file_archive',
  'mcp.file_archive_extract',
  'mcp.exec_command',
  'mcp.send_http_request',
  'mcp.start_http_download',
  'mcp.probe_http_download',
  'mcp.manage_http_download',
  'mcp.remove_java_component',
  'mcp.remove_dotnet_component',
  'java.container.remove',
  'dotnet.container.remove',
  'net.http_download',
  'traffic_profile.update_password',
  'mcp.load_plugin',
  'mcp.unload_plugin',
  'mcp.exec_plugin',
  'cmd.exec',
  'site.rotate_key',
  'site.share',
  'site.delete',
  'mcp_key.generate',
  'mcp_key.rotate',
  'mcp_key.enable',
  'mcp_key.disable',
  'mcp_token.create',
  'mcp_token.update',
  'mcp_token.enable',
  'mcp_token.disable',
  'mcp_token.rotate',
  'mcp_token.revoke',
  'mcp_subtoken.create',
  'mcp_subtoken.revoke',
  'mcp.mcp_subtoken_manage',
  'mcp_site_perm.update',
  'mcp_site_perm.revoke',
  'plugin.load',
  'plugin.unload',
  'plugin.exec',
  'privilege.elevate',
  'privilege.unelevate',
  'tunnel_proxy.create',
  'tunnel_proxy.update',
  'tunnel_proxy.delete',
  'tunnel_proxy.start',
  'tunnel_proxy.stop',
  'mcp.tunnel_proxy_manage',
]);

export const ACTION_CATEGORY_OPTIONS: Array<{ value: string; labelKey: I18nKey }> = [
  { value: 'file.*', labelKey: 'local.action_cat_file' },
  { value: 'cmd.*', labelKey: 'local.action_cat_cmd' },
  { value: 'site.*', labelKey: 'local.action_cat_site' },
  { value: 'mcp.*', labelKey: 'local.action_cat_mcp' },
  { value: 'mcp_key.*', labelKey: 'local.action_cat_mcp_key' },
  { value: 'mcp_token.*', labelKey: 'local.action_cat_mcp_token' },
  { value: 'mcp_subtoken.*', labelKey: 'local.action_cat_mcp_subtoken' },
  { value: 'mcp_site_perm.*', labelKey: 'local.action_cat_mcp_perm' },
  { value: 'plugin.*', labelKey: 'local.action_cat_plugin' },
  { value: 'privilege.*', labelKey: 'local.action_cat_privilege' },
  { value: 'tunnel_proxy.*', labelKey: 'local.action_cat_tunnel_proxy' },
  { value: 'traffic_profile.*', labelKey: 'local.action_cat_traffic' },
  { value: 'workspace.*', labelKey: 'local.action_cat_workspace' },
  { value: 'net.http_download*', labelKey: 'local.action_cat_http_download' },
];

const KNOWN_SPECIFIC_ACTIONS = [
  'file.write',
  'file.upload',
  'file.delete',
  'file.rename',
  'file.copy',
  'file.mkdir',
  'file.setattr',
  'file.archive',
  'file.archive.list',
  'file.archive.extract',
  'file.read',
  'file.download',
  'file.list',
  'cmd.exec',
  'net.port_scan',
  'portscan.preset.create',
  'portscan.preset.update',
  'portscan.preset.delete',
  'portscan.preset.reset',
  'sys.proc_net',
  'net.http_repeater',
  'net.http_download',
  'java.container.list',
  'java.container.remove',
  'dotnet.container.list',
  'dotnet.container.remove',
  'traffic_profile.create',
  'traffic_profile.update',
  'traffic_profile.update_password',
  'traffic_profile.delete',
  'site.rotate_key',
  'site.share',
  'site.import',
  'site.delete',
  'site.create',
  'site.update',
  'mcp_key.generate',
  'mcp_key.rotate',
  'mcp_key.enable',
  'mcp_key.disable',
  'mcp_token.create',
  'mcp_token.update',
  'mcp_token.enable',
  'mcp_token.disable',
  'mcp_token.rotate',
  'mcp_token.revoke',
  'mcp_subtoken.create',
  'mcp_subtoken.revoke',
  'mcp_site_perm.update',
  'mcp_site_perm.revoke',
  'plugin.load',
  'plugin.unload',
  'plugin.exec',
  'privilege.status',
  'privilege.elevate',
  'privilege.unelevate',
  'tunnel_proxy.create',
  'tunnel_proxy.update',
  'tunnel_proxy.delete',
  'tunnel_proxy.start',
  'tunnel_proxy.stop',
  'workspace.export_db',
  'activity.export',
  'settings.opsec.update',
  'settings.mcp_network.update',
];

export function isHighRiskActivity(entry: ActivityEntry): boolean {
  return entry.details?.high_risk || HIGH_RISK_ACTIONS.has(entry.action);
}

export function mergeAuditActions(observed: string[]): string[] {
  const merged = new Set<string>(KNOWN_SPECIFIC_ACTIONS);
  for (const action of observed) {
    const trimmed = action.trim();
    if (trimmed) merged.add(trimmed);
  }
  return Array.from(merged).sort((a, b) => a.localeCompare(b));
}

function localDatetimeInputToIso(raw: string, endOfMinute: boolean): string | undefined {
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const d = new Date(trimmed);
  if (Number.isNaN(d.getTime())) return undefined;
  if (endOfMinute && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(trimmed)) {
    d.setSeconds(59, 999);
  }
  return d.toISOString();
}

export function resolveTimeRangeBounds(
  preset: TimeRangePreset,
  customFrom: string,
  customTo: string
): { from?: string; to?: string; invalid?: boolean } {
  if (preset === 'all') {
    return {};
  }
  if (preset === 'custom') {
    const from = localDatetimeInputToIso(customFrom, false);
    const to = localDatetimeInputToIso(customTo, true);
    if (from && to && Date.parse(from) > Date.parse(to)) {
      return { from, to, invalid: true };
    }
    return { from, to };
  }
  const now = Date.now();
  const durationsMs: Record<Exclude<TimeRangePreset, 'all' | 'custom'>, number> = {
    '15m': 15 * 60 * 1000,
    '1h': 60 * 60 * 1000,
    '24h': 24 * 60 * 60 * 1000,
    '7d': 7 * 24 * 60 * 60 * 1000,
  };
  return {
    from: new Date(now - durationsMs[preset]).toISOString(),
  };
}

export function formatDetailValue(value: unknown): string {
  if (value === null || value === undefined || value === '') return '-';
  if (typeof value === 'boolean') return value ? 'true' : 'false';
  if (typeof value === 'number') return String(value);
  if (typeof value === 'string') return value;
  if (Array.isArray(value)) {
    if (value.length === 0) return '[]';
    if (value.every((item) => typeof item === 'string' || typeof item === 'number')) {
      return value.join(', ');
    }
  }
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return typeof value === 'bigint' ? value.toString() : Object.prototype.toString.call(value);
  }
}

export function hasNonEmptyRecord(record?: Record<string, unknown>): boolean {
  return Boolean(record && Object.keys(record).length > 0);
}
