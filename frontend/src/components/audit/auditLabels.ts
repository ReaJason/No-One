import type { I18nKey, TranslateFn } from '@/lib/i18n';

const AUDIT_ACTOR_KEYS: Readonly<Record<string, I18nKey>> = {
  admin: 'local.actor_admin',
  mcp: 'local.actor_mcp',
  system: 'local.actor_system',
};

const AUDIT_DECISION_KEYS: Readonly<Record<string, I18nKey>> = {
  allow: 'local.allow',
  deny: 'local.deny',
};

const AUDIT_RESULT_CODE_KEYS: Readonly<Record<string, I18nKey>> = {
  ok: 'local.result_ok',
  queued: 'local.result_queued',
  running: 'local.result_running',
  completed: 'local.result_completed',
  failed: 'local.result_failed',
  cancelled: 'local.result_cancelled',
  canceled: 'local.result_cancelled',
  partial: 'local.result_partial',
  denied: 'local.result_denied',
  permission_denied: 'local.result_permission_denied',
  unauthorized: 'local.result_unauthorized',
  forbidden: 'local.result_forbidden',
  path_not_allowed: 'local.result_path_not_allowed',
  scope_missing: 'local.result_scope_missing',
  site_not_authorized: 'local.result_site_not_authorized',
  key_disabled: 'local.result_key_disabled',
  key_expired: 'local.result_key_expired',
  not_found: 'local.result_not_found',
  invalid_request: 'local.result_invalid_request',
  invalid_argument: 'local.result_invalid_request',
  bad_request: 'local.result_invalid_request',
  timeout: 'local.result_timeout',
  conflict: 'local.result_conflict',
  rate_limited: 'local.result_rate_limited',
  exec_failed: 'local.result_exec_failed',
  network_error: 'local.result_network_error',
  internal_error: 'local.result_internal_error',
};

const AUDIT_ACTION_KEYS: Readonly<Record<string, I18nKey>> = {
  'file.write': 'local.action.file.write',
  'file.upload': 'local.action.file.upload',
  'file.delete': 'local.action.file.delete',
  'file.rename': 'local.action.file.rename',
  'file.copy': 'local.action.file.copy',
  'file.mkdir': 'local.action.file.mkdir',
  'file.setattr': 'local.action.file.setattr',
  'file.archive': 'local.action.file.archive',
  'file.archive.list': 'local.action.file.archive.list',
  'file.archive.extract': 'local.action.file.archive.extract',
  'file.read': 'local.action.file.read',
  'file.download': 'local.action.file.download',
  'file.list': 'local.action.file.list',
  'cmd.exec': 'local.action.cmd.exec',
  'cmd.pty': 'local.action.cmd.pty',
  'linux.priv_audit': 'local.action.linux.priv_audit',
  'java.code_exec.native_bof': 'local.action.java.code_exec.native_bof',
  'tunnel_proxy.create': 'local.action.tunnel_proxy.create',
  'tunnel_proxy.update': 'local.action.tunnel_proxy.update',
  'tunnel_proxy.delete': 'local.action.tunnel_proxy.delete',
  'tunnel_proxy.start': 'local.action.tunnel_proxy.start',
  'tunnel_proxy.stop': 'local.action.tunnel_proxy.stop',
  'reverse_tunnel.create': 'local.action.reverse_tunnel.create',
  'reverse_tunnel.delete': 'local.action.reverse_tunnel.delete',
  'reverse_tunnel.start': 'local.action.reverse_tunnel.start',
  'reverse_tunnel.stop': 'local.action.reverse_tunnel.stop',
  'net.port_scan': 'local.action.net.port_scan',
  'portscan.preset.create': 'local.action.portscan.preset.create',
  'portscan.preset.update': 'local.action.portscan.preset.update',
  'portscan.preset.delete': 'local.action.portscan.preset.delete',
  'portscan.preset.reset': 'local.action.portscan.preset.reset',
  'sys.proc_net': 'local.action.sys.proc_net',
  'net.http_repeater': 'local.action.net.http_repeater',
  'net.http_download': 'local.action.net.http_download',
  'java.container.list': 'local.action.java.container.list',
  'java.container.remove': 'local.action.java.container.remove',
  'dotnet.container.list': 'local.action.dotnet.container.list',
  'dotnet.container.remove': 'local.action.dotnet.container.remove',
  'dotnet.code_exec.inspect': 'local.action.dotnet.code_exec.inspect',
  'dotnet.code_exec.assembly': 'local.action.dotnet.code_exec.assembly',
  'dotnet.code_exec.snippet': 'local.action.dotnet.code_exec.snippet',
  'dotnet.code_exec.compiler_install': 'local.action.dotnet.code_exec.compiler_install',
  'dotnet.code_exec.interop_runtime': 'local.action.dotnet.code_exec.interop_runtime',
  'dotnet.code_exec.native_library': 'local.action.dotnet.code_exec.native_library',
  'dotnet.code_exec.bundle_load': 'local.action.dotnet.code_exec.bundle_load',
  'dotnet.code_exec.bundle_invoke': 'local.action.dotnet.code_exec.bundle_invoke',
  'dotnet.code_exec.bundle_unload': 'local.action.dotnet.code_exec.bundle_unload',
  'traffic_profile.create': 'local.action.traffic_profile.create',
  'traffic_profile.update': 'local.action.traffic_profile.update',
  'traffic_profile.update_password': 'local.action.traffic_profile.update_password',
  'traffic_profile.delete': 'local.action.traffic_profile.delete',
  'site.rotate_key': 'local.action.site.rotate_key',
  'site.share': 'local.action.site.share',
  'site.import': 'local.action.site.import',
  'site.delete': 'local.action.site.delete',
  'site.create': 'local.action.site.create',
  'site.update': 'local.action.site.update',
  'mcp_key.generate': 'local.action.mcp_key.generate',
  'mcp_key.rotate': 'local.action.mcp_key.rotate',
  'mcp_key.enable': 'local.action.mcp_key.enable',
  'mcp_key.disable': 'local.action.mcp_key.disable',
  'mcp_token.create': 'local.action.mcp_token.create',
  'mcp_token.update': 'local.action.mcp_token.update',
  'mcp_token.enable': 'local.action.mcp_token.enable',
  'mcp_token.disable': 'local.action.mcp_token.disable',
  'mcp_token.rotate': 'local.action.mcp_token.rotate',
  'mcp_token.revoke': 'local.action.mcp_token.revoke',
  'mcp_subtoken.create': 'local.action.mcp_subtoken.create',
  'mcp_subtoken.revoke': 'local.action.mcp_subtoken.revoke',
  'mcp_site_perm.update': 'local.action.mcp_site_perm.update',
  'mcp_site_perm.revoke': 'local.action.mcp_site_perm.revoke',
  'plugin.load': 'local.action.plugin.load',
  'plugin.unload': 'local.action.plugin.unload',
  'plugin.exec': 'local.action.plugin.exec',
  'privilege.status': 'local.action.privilege.status',
  'privilege.elevate': 'local.action.privilege.elevate',
  'privilege.unelevate': 'local.action.privilege.unelevate',
  'workspace.export_db': 'local.action.workspace.export_db',
  'activity.export': 'local.action.activity.export',
  'settings.opsec.update': 'local.action.settings.opsec.update',
  'settings.mcp_network.update': 'local.action.settings.mcp_network.update',
};

const MCP_ACTION_ALIAS_KEYS: Readonly<Record<string, I18nKey>> = {
  'mcp.file_write': 'local.action.file.write',
  'mcp.file_upload': 'local.action.file.upload',
  'mcp.file_delete': 'local.action.file.delete',
  'mcp.file_copy': 'local.action.file.copy',
  'mcp.file_archive': 'local.action.file.archive',
  'mcp.file_archive_list': 'local.action.file.archive.list',
  'mcp.file_archive_extract': 'local.action.file.archive.extract',
  'mcp.file_read': 'local.action.file.read',
  'mcp.file_download': 'local.action.file.download',
  'mcp.file_list': 'local.action.file.list',
  'mcp.exec_command': 'local.action.cmd.exec',
  'mcp.send_http_request': 'local.action.net.http_repeater',
  'mcp.start_http_download': 'local.action.net.http_download',
  'mcp.probe_http_download': 'local.action.net.http_download',
  'mcp.manage_http_download': 'local.action.net.http_download',
  'mcp.list_java_components': 'local.action.java.container.list',
  'mcp.remove_java_component': 'local.action.java.container.remove',
  'mcp.list_dotnet_components': 'local.action.dotnet.container.list',
  'mcp.remove_dotnet_component': 'local.action.dotnet.container.remove',
  'mcp.inspect_dotnet_code_exec': 'local.action.dotnet.code_exec.inspect',
  'mcp.inspect_dotnet_assembly': 'local.action.dotnet.code_exec.inspect',
  'mcp.run_dotnet_assembly': 'local.action.dotnet.code_exec.assembly',
  'mcp.run_dotnet_snippet': 'local.action.dotnet.code_exec.snippet',
  'mcp.manage_dotnet_compiler': 'local.action.dotnet.code_exec.compiler_install',
  'mcp.manage_dotnet_interop_tool': 'local.action.dotnet.code_exec.interop_runtime',
  'mcp.invoke_dotnet_native': 'local.action.dotnet.code_exec.native_library',
  'mcp.load_dotnet_bundle': 'local.action.dotnet.code_exec.bundle_load',
  'mcp.inspect_dotnet_bundle': 'local.action.dotnet.code_exec.inspect',
  'mcp.invoke_dotnet_bundle': 'local.action.dotnet.code_exec.bundle_invoke',
  'mcp.unload_dotnet_bundle': 'local.action.dotnet.code_exec.bundle_unload',
  'mcp.load_plugin': 'local.action.plugin.load',
  'mcp.unload_plugin': 'local.action.plugin.unload',
  'mcp.exec_plugin': 'local.action.plugin.exec',
  'mcp.get_site_privilege_status': 'local.action.privilege.status',
  'mcp.elevate_site': 'local.action.privilege.elevate',
  'mcp.unelevate_site': 'local.action.privilege.unelevate',
  'mcp.linux_priv_audit': 'local.action.linux.priv_audit',
  'mcp.java_exec_native_bof': 'local.action.java.code_exec.native_bof',
  'mcp.tunnel_proxy_manage': 'local.action.tunnel_proxy.manage',
  'mcp.reverse_tunnel_manage': 'local.action.reverse_tunnel.manage',
  'mcp.mcp_subtoken_manage': 'local.action.mcp_subtoken.manage',
};

export function formatAuditActorLabel(actorType: string, t: TranslateFn): string {
  const key = AUDIT_ACTOR_KEYS[actorType];
  return key ? t(key) : actorType;
}

export function formatAuditDecisionLabel(decision: string, t: TranslateFn): string {
  const key = AUDIT_DECISION_KEYS[decision];
  return key ? t(key) : decision;
}

export function formatAuditResultCodeLabel(resultCode: string, t: TranslateFn): string {
  const key = AUDIT_RESULT_CODE_KEYS[resultCode];
  return key ? t(key) : resultCode;
}

export function formatAuditActionLabel(action: string, t: TranslateFn): string {
  const directKey = AUDIT_ACTION_KEYS[action];
  if (directKey) {
    return t(directKey);
  }
  const mcpAliasKey = MCP_ACTION_ALIAS_KEYS[action];
  if (mcpAliasKey) {
    return t('local.action_mcp_call', { tool: t(mcpAliasKey) });
  }
  if (action.startsWith('mcp.') && action.length > 4) {
    return t('local.action_mcp_call', { tool: action.slice(4) });
  }
  return action;
}
